//go:build linux

package loadtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The host's readings come from the real /proc of the machine the test runs on, and from a control group's folder the test makes: what is
// there is read, what is not is left out, and a CPU figure needs a reading before it.
func TestTheHostIsReadFromProcAndTheControlGroups(t *testing.T) {
	group, empty := t.TempDir(), t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(group, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("cpu.stat", "usage_usec 1000000\nuser_usec 600000\n")
	write("memory.current", "2097152\n")
	write("pids.current", "5\n")
	self := strings.TrimSpace(readFile("/proc/self/comm"))
	h := &Host{
		Pids:   map[string]int{"self": os.Getpid(), "gone": -1},
		Names:  map[string]string{"named": self, "nobody": "no-such-program"},
		Groups: map[string]string{"slice": group, "empty": empty},
		Extra:  func() map[string]float64 { return map[string]float64{"extra": 7} },
	}
	first := h.Sample()
	for name, want := range map[string]float64{"extra": 7, "slice_mem_mb": 2, "slice_pids": 5} {
		if first[name] != want {
			t.Errorf("first reading: %s = %v, want %v", name, first[name], want)
		}
	}
	for _, name := range []string{"self_rss_mb", "named_rss_mb", "mem_available_mb"} {
		if first[name] <= 0 {
			t.Errorf("first reading: %s = %v, want more than 0", name, first[name])
		}
	}
	if _, ok := first["load1"]; !ok {
		t.Error("first reading: no load1")
	}
	if strings.Contains(readFile("/proc/pressure/cpu"), "some ") {
		if _, ok := first["cpu_pressure_some_avg10"]; !ok {
			t.Error("first reading: no cpu_pressure_some_avg10, and the machine has /proc/pressure/cpu")
		}
	}
	for name := range first {
		if strings.HasSuffix(name, "_cpu_percent") || name == "machine_cpu_busy_percent" {
			t.Errorf("first reading: %s, and there is no reading before it", name)
		}
		for _, absent := range []string{"gone_", "nobody_", "empty_"} {
			if strings.HasPrefix(name, absent) {
				t.Errorf("first reading: %s, of something that is not there", name)
			}
		}
	}

	busy(50 * time.Millisecond)
	write("cpu.stat", "usage_usec 1500000\n")
	second := h.Sample()
	for _, name := range []string{"machine_cpu_busy_percent", "self_cpu_percent", "named_cpu_percent"} {
		if _, ok := second[name]; !ok {
			t.Errorf("second reading: no %s", name)
		}
	}
	if second["slice_cpu_percent"] <= 0 {
		t.Errorf("second reading: slice_cpu_percent = %v, want more than 0", second["slice_cpu_percent"])
	}

	// A control group whose usage went down (it was made again) has no CPU figure for that reading.
	write("cpu.stat", "usage_usec 10\n")
	third := h.Sample()
	if _, ok := third["slice_cpu_percent"]; ok {
		t.Errorf("third reading: slice_cpu_percent = %v for a usage that went down", third["slice_cpu_percent"])
	}
	if third["slice_pids"] != 5 {
		t.Errorf("third reading: slice_pids = %v", third["slice_pids"])
	}
}

// busy keeps the processor busy for a while, so that the machine and this process have ticks to count.
func busy(d time.Duration) {
	until := time.Now().Add(d)
	n := 0
	for time.Now().Before(until) {
		n++
	}
	_ = n
}
