package dashboard

import (
	"net/http"
	"strings"
	"sync"
	"testing"
)

func TestTheRoomForWorkspacesIsReadFromTheServerAndCheckedBeforeItIsShown(t *testing.T) {
	f := newPublishFixture(t, "")
	var status int
	var answer map[string]any
	var asked []string
	var mu sync.Mutex // for what the handler and the test both touch (see adminServer)
	f.server.setReply(func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
		if r.URL.Path != "/admin/workspace/room" {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, r.URL.RequestURI())
		if status != 0 {
			w.WriteHeader(status)
			return true
		}
		reply(w, answer)
		return true
	})
	say := func(code int, body map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		status, answer = code, body
	}
	say(0, map[string]any{"known": true, "budget_mb": 45875, "committed_mb": 34816, "memory_mb": 1024, "free": 10,
		"exam": map[string]any{"exam_id": otherExam, "title": "Lexer lab", "class_name": "Compiladores", "needed": 14},
		"uses": []any{map[string]any{"exam_id": otherExam, "title": "Lexer lab", "class_name": "Compiladores", "working": 28, "memory_mb": 28672}}})
	room, err := f.WorkspaceRoom("")
	if err != nil || !room.Supported || !room.Known || room.Free != 10 || room.Exam.Needed != 14 || len(room.Uses) != 1 || room.Uses[0].Working != 28 {
		t.Fatalf("%+v %v", room, err)
	}
	if _, err := f.WorkspaceRoom(otherExam); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if got := strings.Join(asked, " "); got != "/admin/workspace/room /admin/workspace/room?exam="+otherExam {
		t.Errorf("asked %s", got)
	}
	mu.Unlock()
	if _, err := f.WorkspaceRoom("not-an-exam"); err == nil {
		t.Error("an ID that is none was sent")
	}

	say(0, map[string]any{"known": false, "problem": "The workspace runner is not answering."})
	if room, err := f.WorkspaceRoom(""); err != nil || !room.Supported || room.Known || room.Problem == "" || room.Uses == nil {
		t.Errorf("unknown room: %+v %v", room, err)
	}
	for name, bad := range map[string]map[string]any{
		"a negative number": {"known": true, "memory_mb": 1024, "free": -1},
		"no size":           {"known": true, "free": 1},
		"a bad exam":        {"known": true, "memory_mb": 1024, "exam": map[string]any{"exam_id": "x"}},
		"a bad container":   {"known": true, "memory_mb": 1024, "unused": []any{map[string]any{"session": otherExam, "kind": "working"}}},
	} {
		say(0, bad)
		if _, err := f.WorkspaceRoom(""); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// A server with no such route is not a failure: there is nothing to show.
	say(http.StatusNotFound, nil)
	if room, err := f.WorkspaceRoom(""); err != nil || room.Supported {
		t.Errorf("an older server: %+v %v", room, err)
	}
	say(http.StatusInternalServerError, nil)
	if _, err := f.WorkspaceRoom(""); err == nil {
		t.Error("a failing server was taken for an answer")
	}
}

func TestAContainerIsRemovedAndWhatTheServerSaysOfItIsChecked(t *testing.T) {
	f := newPublishFixture(t, "")
	var answer map[string]any
	var sent []string
	var mu sync.Mutex // for what the handler and the test both touch (see adminServer)
	f.server.setReply(func(w http.ResponseWriter, r *http.Request, body []byte) bool {
		if r.URL.Path != "/admin/workspace/room/remove" {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, r.Method+" "+string(body))
		reply(w, answer)
		return true
	})
	say := func(body map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		answer = body
	}
	say(map[string]any{"outcome": "kept", "reason": "The server could not copy its files."})
	if removal, err := f.RemoveWorkspaceContainer(otherExam); err != nil || removal.Outcome != "kept" || removal.Reason == "" {
		t.Fatalf("%+v %v", removal, err)
	}
	mu.Lock()
	if got := strings.Join(sent, " "); got != `POST {"session":"`+otherExam+`"}` {
		t.Errorf("sent %s", got)
	}
	mu.Unlock()
	say(map[string]any{"outcome": "burned"})
	if _, err := f.RemoveWorkspaceContainer(otherExam); err == nil {
		t.Error("an outcome that is none was accepted")
	}
	if _, err := f.RemoveWorkspaceContainer("not-a-session"); err == nil {
		t.Error("an ID that is none was sent")
	}
}
