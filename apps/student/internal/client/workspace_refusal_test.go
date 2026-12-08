package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A dial the server refuses because the exam is over, or is not the student's, is not retried: retrying would change nothing.
func TestADialRefusedBecauseTheExamIsOverIsNotRetried(t *testing.T) {
	for _, status := range []int{http.StatusGone, http.StatusNotFound, http.StatusForbidden} {
		f := newFakeWorkspace(t)
		f.status = status
		link, _ := newLink(t, f, nil)
		view := waitConnection(t, link, connEnded)
		if !strings.Contains(view.Note, "over") {
			t.Errorf("%d: note = %q", status, view.Note)
		}
		time.Sleep(150 * time.Millisecond)
		if n := f.count(); n != 1 {
			t.Errorf("%d: %d attempts after the exam ended", status, n)
		}
	}
}

// A connection the server closes because the exam was locked is made again after a wait, with the lock screen shown
// meanwhile, and stays once the exam is unlocked.
func TestAConnectionClosedForALockIsMadeAgainAfterAWait(t *testing.T) {
	f := newFakeWorkspace(t)
	var locked atomic.Bool
	locked.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/workspace/ws" && locked.Load() {
			f.mu.Lock()
			f.closeWith = "the exam is locked"
			f.mu.Unlock()
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	// A wait long enough to see the lock screen in.
	link := newWorkspaceLink(ctx, server.Client(), WorkspaceOptions{CallTimeout: 400 * time.Millisecond}, 300*time.Millisecond, time.Second)
	t.Cleanup(link.close)
	link.setAllowed(true)
	link.configure(server.URL, "private-token", &f.view)
	view := waitConnection(t, link, connLocked)
	if !strings.Contains(view.Note, "locked") {
		t.Errorf("note = %q", view.Note)
	}
	waitFor(t, "a dial after the wait", func() bool { return f.count() >= 2 })
	locked.Store(false)
	// A dial after the unlock: the connection before it may still be the one the server closes for the lock.
	unlockedAt := f.count()
	waitFor(t, "a connection made after the unlock", func() bool {
		v := link.view()
		return f.count() > unlockedAt && v != nil && v.Connection == connConnected
	})
	dials := f.count()
	time.Sleep(150 * time.Millisecond)
	if n := f.count(); n != dials {
		t.Errorf("%d dials after the unlock, want the connection to stay", n-dials)
	}
}
