//go:build linux

package httpapi

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"exam-platform/internal/workspace"
)

// The report lists the session's terminals, how each ended or that it has not, and how much each wrote. It leaves out, by name,
// a file it cannot read and the files past its size limit, and shows the files after them that fit.
func TestTheReportListsTheTerminalsAndTheFilesItLeavesOut(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	login := f.loginReady(t, "0012")
	c := f.dial(t, login.SessionToken)
	big := strings.Repeat(strings.Repeat("a", 999)+"\n", 1000)
	for i := range 9 {
		writeWork(t, f, login.SessionID, fmt.Sprintf("big%d.txt", i), big)
	}
	const lost = "a file whose stored copy is gone\n"
	writeWork(t, f, login.SessionID, "lost.txt", lost)
	if reply := c.Call(map[string]any{"type": "submit"}); !ok(reply) {
		t.Fatal(reply)
	}
	hash := strings.TrimPrefix(hashOf([]byte(lost)), "sha256:")
	if err := os.Remove(filepath.Join(f.dir, "blobs", hash[:2], hash[2:])); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	start := f.clock.Now().UTC().Truncate(time.Second)
	run, err := f.repo.RecordTerminal(ctx, workspace.TerminalRecord{SessionID: login.SessionID, Term: 1, Kind: workspace.TerminalRun, StartedAt: start, CastFile: "1.cast"})
	if err != nil {
		t.Fatal(err)
	}
	exit := 3
	if err := f.repo.EndTerminal(ctx, run, start.Add(90*time.Second), &exit, 2048, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.RecordTerminal(ctx, workspace.TerminalRecord{SessionID: login.SessionID, Term: 2, Kind: workspace.TerminalShell, StartedAt: start.Add(time.Minute), CastFile: "2.cast"}); err != nil {
		t.Fatal(err)
	}
	report := request(f.router, "GET", "/admin/workspace/session/"+login.SessionID+"/report", "", "Bearer "+testAdminToken).Body.String()
	stamp := func(at time.Time) string { return at.UTC().Format("2006-01-02 15:04:05 UTC") }
	terminals := "## Terminals\n\n| Kind | Started | Ended | Exit | Output |\n| --- | --- | --- | --- | --- |\n" +
		fmt.Sprintf("| run | %s | %s | 3 | 2048 bytes (cut) |\n", stamp(start), stamp(start.Add(90*time.Second))) +
		fmt.Sprintf("| shell | %s | - | - | 0 bytes |\n\n## Files\n", stamp(start.Add(time.Minute)))
	if !strings.Contains(report, terminals) {
		t.Errorf("the report does not list the terminals as\n%s\nreport:\n%.3000s", terminals, report)
	}
	for _, want := range []string{"### `big7.txt`", "### `notes.txt`", "### Not shown\n\n",
		"- `big8.txt` (1000000 bytes) is left out: the report holds at most 8 MiB\n", "- `lost.txt` could not be read\n"} {
		if !strings.Contains(report, want) {
			t.Errorf("the report does not have %q", want)
		}
	}
	if strings.Contains(report, "### `big8.txt`") || strings.Contains(report, "### `lost.txt`") {
		t.Error("the report shows a file it should leave out")
	}
}
