//go:build linux

package agent

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"exam-platform/internal/agentproto"
	"golang.org/x/sys/unix"
)

// What the kernel says that is not about a folder the watcher knows, or names nothing, is not an event; a queue the kernel let
// overflow is an overflow.
func TestWhatTheKernelSaysOfNothingKnownIsNotAnEvent(t *testing.T) {
	w := &Watcher{dirs: map[int32]string{1: "src"}, wds: map[string]int32{"src": 1}, lastModify: map[string]int{}, moves: map[uint32]move{}}
	w.event(7, unix.IN_CREATE, 0, "a.txt")
	w.event(1, unix.IN_CREATE, 0, "")
	if len(w.pending) != 0 || w.overflow {
		t.Fatalf("pending %v, overflow %v", w.pending, w.overflow)
	}
	w.event(-1, unix.IN_Q_OVERFLOW, 0, "")
	if !w.overflow || len(w.pending) != 0 {
		t.Fatalf("pending %v, overflow %v", w.pending, w.overflow)
	}
}

// A file or a folder moved into /work from outside it is created there, and what the folder holds is announced and watched.
func TestWhatIsMovedInFromOutsideIsCreated(t *testing.T) {
	r := startAgent(t, nil)
	c := r.dial(t)
	outside := filepath.Join(filepath.Dir(r.work), "outside")
	write(t, filepath.Join(outside, "one.txt"), "x")
	write(t, filepath.Join(outside, "folder", "inner.txt"), "y")
	if err := os.Rename(filepath.Join(outside, "one.txt"), filepath.Join(r.work, "one.txt")); errors.Is(err, syscall.EXDEV) {
		t.Skip("the folders are on two file systems")
	} else if err != nil {
		t.Fatal(err)
	}
	event(t, c, "create one.txt", func(m agentproto.Message) bool { return m.Kind == "create" && m.Path == "one.txt" && !m.IsDir })
	if err := os.Rename(filepath.Join(outside, "folder"), filepath.Join(r.work, "folder")); err != nil {
		t.Fatal(err)
	}
	event(t, c, "create folder", func(m agentproto.Message) bool { return m.Kind == "create" && m.Path == "folder" && m.IsDir })
	event(t, c, "create folder/inner.txt", fsEvent("create", "folder/inner.txt"))
	write(t, filepath.Join(r.work, "folder", "later.txt"), "z")
	event(t, c, "create folder/later.txt", fsEvent("create", "folder/later.txt"))
}
