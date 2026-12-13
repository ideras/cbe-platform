//go:build linux

package httpapi

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"exam-platform/internal/runner"
	"exam-platform/internal/workspace"
)

func (f *workspaceFixture) setState(t *testing.T, session, state string) {
	t.Helper()
	if err := f.repo.SetState(context.Background(), session, state, "boom", f.clock.Now()); err != nil {
		t.Fatal(err)
	}
}

func (f *workspaceFixture) sessionState(t *testing.T, session string) string {
	t.Helper()
	info, err := f.repo.Session(context.Background(), session)
	if err != nil {
		t.Fatal(err)
	}
	return info.State
}

// round is one round of the supervisor, later by d.
func (f *workspaceFixture) round(d time.Duration) {
	f.clock.Set(f.clock.Now().Add(d))
	f.manager.SuperviseOnce(context.Background())
}

func (f *workspaceFixture) finals(t *testing.T, session string) int {
	t.Helper()
	admin, err := f.service.Admin(context.Background(), session)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, submission := range admin.Submissions {
		if submission.Final && submission.Files > 0 {
			count++
		}
	}
	return count
}

func (f *workspaceFixture) asked(call string) int {
	return len(slices.DeleteFunc(slices.Clone(f.runner.Calls), func(c string) bool { return c != call }))
}

func (f *workspaceFixture) containerState(session string) string {
	status, err := f.runner.Status(context.Background(), session)
	if err != nil {
		return runner.StateMissing
	}
	return status.State
}

func TestAFailedWorkspaceIsEndedWhenItsStudentsTimeIsOver(t *testing.T) {
	for _, state := range []string{workspace.StateFailed, workspace.StateProvisioning} {
		t.Run(state, func(t *testing.T) {
			f := newWorkspaceFixture(t, nil)
			f.runner.BudgetMB = 8192
			login := f.loginReady(t, "0012")
			f.setState(t, login.SessionID, state)
			if state == workspace.StateFailed {
				f.round(time.Second)
				if f.sessionState(t, login.SessionID) != state || f.finals(t, login.SessionID) != 0 {
					t.Fatal("ended with time left")
				}
			}
			f.round(24 * time.Hour)
			if got := f.sessionState(t, login.SessionID); got != workspace.StateFrozen || f.finals(t, login.SessionID) != 1 {
				t.Fatalf("state %s, %d final submissions", got, f.finals(t, login.SessionID))
			}
			// Its files stay for the retention period, and it holds no memory.
			if f.containerState(login.SessionID) == runner.StateMissing || f.room(t, "").CommittedMB != 0 {
				t.Errorf("container %s, %d MB counted", f.containerState(login.SessionID), f.room(t, "").CommittedMB)
			}
		})
	}
}

func TestAFailedWorkspaceWhoseFilesCannotBeCopiedIsKeptAndTriedAgain(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	login := f.loginReady(t, "0012")
	f.setState(t, login.SessionID, workspace.StateFailed)
	f.runner.FailArchive = errors.New("no copy")
	f.round(24 * time.Hour)
	asked := f.asked("archive " + login.SessionID)
	if f.sessionState(t, login.SessionID) != workspace.StateFailed || f.containerState(login.SessionID) == runner.StateMissing {
		t.Fatal("a workspace whose files were not saved is gone")
	}
	f.runner.FailArchive = nil
	f.round(2 * time.Second)
	if got := f.asked("archive " + login.SessionID); got != asked {
		t.Errorf("tried again at once: %d times, then %d", asked, got)
	}
	f.round(2 * time.Minute)
	if f.sessionState(t, login.SessionID) != workspace.StateFrozen || f.finals(t, login.SessionID) != 1 {
		t.Errorf("state %s", f.sessionState(t, login.SessionID))
	}
}

func TestAContainerThatNeverStartedIsRemovedWhenTheTimeIsOver(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	images := f.runner.Images
	f.runner.Images = map[string]bool{}
	login := f.login(t, "0012")
	eventually(t, "the workspace fails", func() bool { return f.sessionState(t, login.SessionID) == workspace.StateFailed })
	f.runner.Images = images
	f.stray(t, login.SessionID, 1024) // a container that was made and never started
	f.round(24 * time.Hour)
	f.round(2 * time.Minute)
	if f.containerState(login.SessionID) != runner.StateMissing || f.sessionState(t, login.SessionID) != workspace.StateFailed {
		t.Errorf("container %s, state %s", f.containerState(login.SessionID), f.sessionState(t, login.SessionID))
	}
	if got := f.asked("remove " + login.SessionID); got != 1 || f.finals(t, login.SessionID) != 0 {
		t.Errorf("removed %d times, %d final submissions", got, f.finals(t, login.SessionID))
	}
}

func TestAFailedWorkspaceWithNoContainerIsLeftAlone(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	login := f.loginReady(t, "0012")
	f.setState(t, login.SessionID, workspace.StateFailed)
	if err := f.runner.Remove(context.Background(), login.SessionID); err != nil {
		t.Fatal(err)
	}
	f.round(24 * time.Hour)
	f.round(2 * time.Minute)
	if f.sessionState(t, login.SessionID) != workspace.StateFailed || f.asked("archive "+login.SessionID) != 0 {
		t.Errorf("state %s, %d copies asked", f.sessionState(t, login.SessionID), f.asked("archive "+login.SessionID))
	}
}
