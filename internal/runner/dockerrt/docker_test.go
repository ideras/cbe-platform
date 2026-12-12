package dockerrt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"exam-platform/internal/runner"
	"github.com/moby/moby/api/types/container"
)

// The spec reaches the runtime as it is: the translation to the SDK adds nothing and drops nothing.
func TestTheDockerTranslationKeepsTheHardening(t *testing.T) {
	cfg := runner.DefaultConfig()
	req := runner.CreateRequest{Session: "s1", Exam: "exam1", Image: "cbe/cpp20", Resources: runner.Resources{CPU: 1, MemoryMB: 512, DiskMB: 50}}
	resources, ref, err := cfg.Check(req)
	if err != nil {
		t.Fatal(err)
	}
	spec := runner.BuildSpec(cfg, req, resources, ref)
	config, host := hostConfig(spec)
	if host.NetworkMode != container.NetworkMode("none") || !host.ReadonlyRootfs || len(host.CapDrop) != 1 || host.CapDrop[0] != "ALL" || host.Privileged ||
		len(host.CapAdd) != 0 || len(host.SecurityOpt) != 1 || *host.PidsLimit != 256 || host.Memory != 512<<20 || host.MemorySwap != host.Memory || host.NanoCPUs != 1e9 ||
		len(host.Binds) != 2 || len(host.Tmpfs) != 1 || host.PidMode != "" || host.IpcMode != "" || host.UsernsMode != "" || len(host.Devices) != 0 || len(host.ExtraHosts) != 0 {
		t.Errorf("host config = %+v", host)
	}
	if config.User != "1000:1000" || config.Image != ref || config.WorkingDir != "/work" || len(config.Entrypoint) != 0 || len(config.Env) != 0 || len(config.Cmd) != 0 {
		t.Errorf("config = %+v", config)
	}
}

// Removing an image asks the runtime to remove the untagged images it was made from too (no "noprune"): the image a build finished from has no
// name once the exam's image is gone, and stays with all its layers (hundreds of MB) unless the runtime is asked.
func TestRemovingAnImageAsksTheRuntimeToRemoveItsUntaggedParents(t *testing.T) {
	var mu sync.Mutex
	var removed []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			mu.Lock()
			removed = append(removed, r.URL.Path+"?"+r.URL.RawQuery)
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	}))
	defer server.Close()
	d, err := New("tcp://" + strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.ImageRemove(context.Background(), "localhost/cbe-exam/e:0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(removed) != 1 || !strings.Contains(removed[0], "/images/localhost/cbe-exam/e:0123456789abcdef") || strings.Contains(removed[0], "noprune") {
		t.Errorf("the runtime was asked %v", removed)
	}
}
