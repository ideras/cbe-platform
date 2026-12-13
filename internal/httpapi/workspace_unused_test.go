//go:build linux

package httpapi

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"exam-platform/internal/runner"
	"exam-platform/internal/workspace"
)

const strayID = "3f2a9c1e-5b7d-4e08-9a41-0c6d2b8e7f10"

func (f *workspaceFixture) remove(t *testing.T, session string) workspace.Removal {
	t.Helper()
	w := request(f.router, "POST", "/admin/workspace/room/remove", `{"session":"`+session+`"}`, "Bearer "+testAdminToken)
	if w.Code != http.StatusOK {
		t.Fatalf("remove %s = %d %s", session, w.Code, w.Body.String())
	}
	return decoded[workspace.Removal](t, w.Body.Bytes())
}

// fail leaves a session's workspace failed, its container still there.
func (f *workspaceFixture) fail(t *testing.T, session string) {
	t.Helper()
	if err := f.repo.SetState(context.Background(), session, workspace.StateFailed, "boom", f.clock.Now()); err != nil {
		t.Fatal(err)
	}
}

// outOfTime moves the clocks past every session's time.
func (f *workspaceFixture) outOfTime() { f.clock.Set(f.clock.Now().Add(24 * time.Hour)) }

func (f *workspaceFixture) kinds(t *testing.T) map[string]string {
	t.Helper()
	kinds := map[string]string{}
	for _, unused := range f.room(t, "").Unused {
		kinds[unused.Session] = unused.Kind
	}
	return kinds
}

func (f *workspaceFixture) state(t *testing.T, session string) string {
	t.Helper()
	info, err := f.repo.Session(context.Background(), session)
	if err != nil {
		t.Fatal(err)
	}
	return info.State
}

func (f *workspaceFixture) holds(t *testing.T, session string) bool {
	t.Helper()
	status, err := f.runner.Status(context.Background(), session)
	return err == nil && status.State != runner.StateMissing
}

func TestOnlyContainersNobodyCanUseAreRemoved(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	f.runner.BudgetMB = 16384
	ada, grace := f.loginReady(t, "0012"), f.loginReady(t, "0034")
	f.stray(t, strayID, 2048)

	if got := f.kinds(t); len(got) != 1 || got[strayID] != workspace.UnusedLeftover {
		t.Fatalf("with two at work: %v", got)
	}
	if got := f.remove(t, ada.SessionID); got.Outcome != workspace.RemovalKept || got.Reason == "" || !f.holds(t, ada.SessionID) {
		t.Errorf("one at work: %+v", got)
	}

	// Failed with time left: the student can try again, so it is listed and kept.
	f.fail(t, ada.SessionID)
	f.fail(t, grace.SessionID)
	if got := f.kinds(t); got[ada.SessionID] != workspace.UnusedRetryable || got[grace.SessionID] != workspace.UnusedRetryable {
		t.Fatalf("failed with time left: %v", got)
	}
	if got := f.remove(t, ada.SessionID); got.Outcome != workspace.RemovalKept || !f.holds(t, ada.SessionID) {
		t.Errorf("failed with time left: %+v", got)
	}

	// Out of time, having worked: the files are saved first, and a container whose files cannot be copied stays.
	f.outOfTime()
	listed := f.room(t, "").Unused
	if len(listed) != 3 || listed[1].Kind != workspace.UnusedWorked || listed[1].Account != "0012" || listed[1].Student == "" || listed[1].ExamTitle != "Lab 1" || listed[1].MemoryMB <= 0 {
		t.Fatalf("listed: %+v", listed)
	}
	f.runner.FailArchive = errors.New("no copy")
	if got := f.remove(t, grace.SessionID); got.Outcome != workspace.RemovalKept || got.Reason != "The server could not copy its files." {
		t.Errorf("no copy: %+v", got)
	}
	if !f.holds(t, grace.SessionID) || f.state(t, grace.SessionID) != workspace.StateFailed {
		t.Error("a container whose files were not saved is gone")
	}
	f.runner.FailArchive = nil
	if got := f.remove(t, ada.SessionID); got.Outcome != workspace.RemovalSaved {
		t.Fatalf("saved: %+v", got)
	}
	if f.holds(t, ada.SessionID) || f.state(t, ada.SessionID) != workspace.StateRemoved {
		t.Error("the container is still there")
	}
	admin, err := f.service.Admin(context.Background(), ada.SessionID)
	if err != nil || len(admin.Submissions) != 1 || !admin.Submissions[0].Final || admin.Submissions[0].Files == 0 {
		t.Errorf("the final submission: %+v %v", admin.Submissions, err)
	}

	f.runner.FailRemove = errors.New("busy")
	if got := f.remove(t, strayID); got.Outcome != workspace.RemovalKept || got.Reason != "The workspace runner could not remove it." {
		t.Errorf("a runner that refuses: %+v", got)
	}
	f.runner.FailRemove = nil
	for range 2 { // one that is gone already is removed
		if got := f.remove(t, strayID); got.Outcome != workspace.RemovalRemoved {
			t.Errorf("left over: %+v", got)
		}
	}
	if got := f.kinds(t); len(got) != 1 || got[grace.SessionID] != workspace.UnusedWorked {
		t.Errorf("what is left: %v", got)
	}
}

func TestAWorkspaceThatNeverStartedIsRemovedWithoutACopy(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	f.runner.BudgetMB = 8192
	f.runner.Images = map[string]bool{}
	login := f.login(t, "0012")
	eventually(t, "the workspace fails", func() bool { return f.state(t, login.SessionID) == workspace.StateFailed })
	f.runner.Images = map[string]bool{"cbe/cpp20": true}
	f.stray(t, login.SessionID, 1024) // a container that was made and never started
	f.outOfTime()
	if got := f.kinds(t); got[login.SessionID] != workspace.UnusedUnstarted {
		t.Fatalf("kinds: %v", got)
	}
	f.runner.FailArchive = errors.New("there is nothing to copy")
	if got := f.remove(t, login.SessionID); got.Outcome != workspace.RemovalRemoved || f.holds(t, login.SessionID) {
		t.Errorf("never started: %+v", got)
	}
}

// A database that knows no workspace is more likely the wrong one, so no container is taken for left over.
func TestWithADatabaseThatKnowsNoWorkspaceNothingIsRemoved(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	f.runner.BudgetMB = 8192
	f.stray(t, strayID, 1024)
	if room := f.room(t, ""); room.Leftover.Containers != 1 || len(room.Unused) != 0 {
		t.Errorf("listed: %+v", room)
	}
	if got := f.remove(t, strayID); got.Outcome != workspace.RemovalKept || !f.holds(t, strayID) {
		t.Errorf("removed: %+v", got)
	}
}

func TestTheRemovalRouteTakesOneSessionFromTheProctor(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	const route = "/admin/workspace/room/remove"
	for name, body := range map[string]string{"not an ID": `{"session":"../x"}`, "nothing": `{}`, "an unknown field": `{"session":"` + strayID + `","force":true}`} {
		if w := request(f.router, "POST", route, body, "Bearer "+testAdminToken); w.Code != 400 {
			t.Errorf("%s = %d %s", name, w.Code, w.Body.String())
		}
	}
	if w := request(f.router, "POST", route, `{"session":"`+strayID+`"}`, ""); w.Code != 401 {
		t.Errorf("without the token = %d", w.Code)
	}
}
