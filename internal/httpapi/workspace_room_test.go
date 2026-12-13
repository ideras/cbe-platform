//go:build linux

package httpapi

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"exam-platform/internal/runner"
	"exam-platform/internal/workspace"
)

func (f *workspaceFixture) room(t *testing.T, query string) workspace.Room {
	t.Helper()
	w := request(f.router, "GET", "/admin/workspace/room"+query, "", "Bearer "+testAdminToken)
	if w.Code != http.StatusOK {
		t.Fatalf("room%s = %d %s", query, w.Code, w.Body.String())
	}
	return decoded[workspace.Room](t, w.Body.Bytes())
}

// stray makes a container that no session of the database has, as one of a deleted exam is.
func (f *workspaceFixture) stray(t *testing.T, session string, memoryMB int) {
	t.Helper()
	req := runner.CreateRequest{Session: session, Exam: "gone", Image: "cbe/cpp20", Resources: runner.Resources{CPU: 1, MemoryMB: memoryMB, DiskMB: 64}}
	if _, err := f.runner.Create(context.Background(), req); err != nil {
		t.Fatal(err)
	}
}

func TestTheRoomForWorkspacesFollowsTheContainersThatHoldMemory(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	f.runner.BudgetMB = 8192
	empty := f.room(t, "")
	if !empty.Known || empty.Exam == nil || empty.Exam.ExamID != f.examID || empty.Exam.Title != "Lab 1" || empty.Exam.ClassName != "Test class" || empty.Exam.Needed != 2 {
		t.Fatalf("before anyone logs in: %+v, exam %+v", empty, empty.Exam)
	}
	each := empty.MemoryMB
	if each <= 0 || empty.Free != 8192/each || empty.CommittedMB != 0 || len(empty.Uses) != 0 {
		t.Fatalf("an empty runner: %+v", empty)
	}

	ada := f.loginReady(t, "0012")
	one := f.room(t, "")
	if one.Working != (workspace.RoomShare{Containers: 1, MemoryMB: each}) || one.Free != (8192-each)/each || one.Exam.Needed != 1 {
		t.Errorf("one at work: %+v, exam %+v", one, one.Exam)
	}
	if len(one.Uses) != 1 || one.Uses[0].Title != "Lab 1" || one.Uses[0].ClassName != "Test class" || one.Uses[0].Working != 1 || one.Uses[0].MemoryMB != each {
		t.Errorf("what is using it: %+v", one.Uses)
	}

	// A student who finished gives the memory back once the supervisor retired the container, and needs no other.
	if w := request(f.router, "POST", "/submit", `{"answers":{}}`, "Bearer "+ada.SessionToken); w.Code != 200 {
		t.Fatalf("submit = %d %s", w.Code, w.Body.String())
	}
	f.manager.SuperviseOnce(context.Background())
	eventually(t, "the finished container is retired", func() bool { return f.room(t, "").CommittedMB == 0 })
	if done := f.room(t, ""); done.Exam.Needed != 1 || done.Finished.Containers != 0 || len(done.Uses) != 0 {
		t.Errorf("after the first finished: %+v, exam %+v", done, done.Exam)
	}

	// A failed workspace and a container the database knows nothing of hold memory too.
	grace := f.loginReady(t, "0034")
	if err := f.repo.SetState(context.Background(), grace.SessionID, workspace.StateFailed, "boom", f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.stray(t, "3f2a9c1e-5b7d-4e08-9a41-0c6d2b8e7f10", 2048)
	mixed := f.room(t, "?exam="+f.examID)
	if mixed.Failed.Containers != 1 || mixed.Leftover != (workspace.RoomShare{Containers: 1, MemoryMB: 2048}) || mixed.Working.Containers != 0 || mixed.Exam.Needed != 0 {
		t.Errorf("failed and left over: %+v, exam %+v", mixed, mixed.Exam)
	}
	if mixed.CommittedMB != each+2048 || mixed.Free != (8192-each-2048)/each {
		t.Errorf("the sum: %+v", mixed)
	}

	// More is held than the budget allows (it was lowered): no room, not a negative number.
	f.runner.BudgetMB = 1024
	if over := f.room(t, ""); over.Free != 0 {
		t.Errorf("over the budget: %+v", over)
	}
	f.runner.BudgetMB = 0
	if unlimited := f.room(t, ""); !unlimited.Known || unlimited.BudgetMB != 0 || unlimited.Free != 0 {
		t.Errorf("no budget: %+v", unlimited)
	}
}

func TestTheRoomIsUnknownWhenTheRunnerCannotBeAsked(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	f.runner.FailList = errors.New("connection refused")
	if room := f.room(t, ""); room.Known || room.Problem == "" || room.Exam != nil || room.Uses == nil {
		t.Errorf("a runner that is away: %+v", room)
	}
	f.runner.FailList = &runner.APIError{Status: http.StatusMethodNotAllowed}
	if room := f.room(t, ""); room.Known || room.Problem != `The workspace runner is of an older release. On the server, "sudo cbe-portalctl restart" runs the one installed.` {
		t.Errorf("an older runner: %+v", room)
	}
}

func TestTheRoomRouteRefusesWhatItCannotAnswer(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	for query, want := range map[string]int{"?exam=3f2a9c1e-5b7d-4e08-9a41-0c6d2b8e7f10": 404, "?other=1": 400, "?exam=": 400} {
		if w := request(f.router, "GET", "/admin/workspace/room"+query, "", "Bearer "+testAdminToken); w.Code != want {
			t.Errorf("%s = %d %s, want %d", query, w.Code, w.Body.String(), want)
		}
	}
	if w := request(f.router, "GET", "/admin/workspace/room", "", ""); w.Code != 401 {
		t.Errorf("without the token = %d", w.Code)
	}
}

func TestWithNoWorkspaceExamPublishedTheRoomIsCountedForTheDefaultSize(t *testing.T) {
	f := imageFixture(t)
	f.runner.BudgetMB = 4096
	if room := f.room(t, ""); !room.Known || room.Exam != nil || room.MemoryMB != 1024 || room.Free != 4 {
		t.Errorf("nothing published: %+v", room)
	}
}
