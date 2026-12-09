//go:build linux

package agent

import (
	"os"
	"path/filepath"
	"testing"

	"exam-platform/internal/agentproto"
)

// A write the agent is not allowed to make (a file it cannot read, a folder it cannot write the new content in) is refused, and the
// file is left as it was, with no temporary file next to it.
func TestAWriteTheAgentIsNotAllowedToMakeLeavesTheFileAsItWas(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root is allowed everything")
	}
	files, work, _ := newFS(t, true)
	unreadable := filepath.Join(work, "unreadable.txt")
	write(t, unreadable, "kept")
	if err := os.Chmod(unreadable, 0o200); err != nil {
		t.Fatal(err)
	}
	_, _, err := files.Write("unreadable.txt", "new", version2("kept"))
	code(t, err, agentproto.CodeDenied)

	locked := filepath.Join(work, "locked")
	write(t, filepath.Join(locked, "a.txt"), "kept")
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	_, _, err = files.Write("locked/a.txt", "new", version2("kept"))
	code(t, err, agentproto.CodeDenied)
	if data, _ := os.ReadFile(filepath.Join(locked, "a.txt")); string(data) != "kept" {
		t.Errorf("the file is %q", data)
	}
	if entries, _ := os.ReadDir(locked); len(entries) != 1 {
		t.Errorf("the folder has %v", entries)
	}
	if err := os.Chmod(unreadable, 0o600); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(unreadable); string(data) != "kept" {
		t.Errorf("the unreadable file is %q", data)
	}
}
