package dashboard

import (
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const submissionRef = int64(7)

func workspaceRoster() WorkspaceRoster {
	last := at.Add(-time.Minute)
	cpu, memory := 12.5, 180
	return WorkspaceRoster{Students: []WorkspaceStudent{{SessionID: sessionID, Account: "0012", State: "ready", Connected: true, LastActivity: &last, CPUPercent: &cpu, MemoryMB: &memory,
		TodoDone: 2, TodoTotal: 3, Submissions: 1, LastSubmissionAt: &last}}}
}

func sessionsHandler(extra http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin/sessions" {
			reply(w, roster())
			return
		}
		extra(w, r)
	}
}

func TestTheWorkspaceRosterComesWithTheSessionsOfAWorkspaceExam(t *testing.T) {
	var asked atomic.Int32
	// The service polls the roster while the test changes it: the handler (in the server's goroutine) and the test take the lock.
	var mu sync.Mutex
	rosterToServe := workspaceRoster()
	s, _ := start(t, sessionsHandler(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin/workspace/exam/"+examID+"/roster" {
			asked.Add(1)
			mu.Lock()
			defer mu.Unlock()
			reply(w, rosterToServe)
			return
		}
		http.NotFound(w, r)
	}))
	wait(t, func() bool { return s.Snapshot().Workspace != nil })
	view := s.Snapshot().Workspace
	if len(view.Students) != 1 || view.Students[0].TodoDone != 2 || view.Students[0].TodoTotal != 3 || view.Students[0].CPUPercent == nil || *view.Students[0].CPUPercent != 12.5 {
		t.Errorf("workspace = %+v", view)
	}
	// It is read again on every pass: what the student ticks shows.
	mu.Lock()
	rosterToServe.Students[0].TodoDone = 3
	mu.Unlock()
	wait(t, func() bool { w := s.Snapshot().Workspace; return w != nil && w.Students[0].TodoDone == 3 })
	// Another exam clears it until its own roster is read.
	if _, err := s.SelectExam(otherExam); err != nil {
		t.Fatal(err)
	}
	if s.Snapshot().Workspace != nil {
		t.Error("the roster of the last exam stays after the exam changed")
	}
}

func TestAQuestionExamIsAskedAboutOnceAndNeverAgain(t *testing.T) {
	var asked atomic.Int32
	s, _ := start(t, sessionsHandler(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/admin/workspace/") {
			asked.Add(1)
		}
		http.NotFound(w, r)
	}))
	for range 6 {
		s.Refresh()
		time.Sleep(25 * time.Millisecond)
	}
	if got := asked.Load(); got != 1 {
		t.Errorf("a question exam asked %d times about its workspaces", got)
	}
	if view := s.Snapshot(); view.Workspace != nil || view.Error != "" || view.Stale {
		t.Errorf("a question exam's view = workspace %v, error %q, stale %v", view.Workspace, view.Error, view.Stale)
	}
}

func TestAWorkspaceRosterThatMakesNoSenseIsAnError(t *testing.T) {
	bad := workspaceRoster()
	bad.Students[0].TodoDone = 9
	s, _ := start(t, sessionsHandler(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/roster") {
			reply(w, bad)
			return
		}
		http.NotFound(w, r)
	}))
	wait(t, func() bool { return s.Snapshot().Error != "" })
	if view := s.Snapshot(); !view.Stale || view.Workspace != nil || !strings.Contains(view.Error, "workspace") {
		t.Errorf("view = %+v", view)
	}
}

func TestAStudentsWorkspaceIsReadForTheReviewWindow(t *testing.T) {
	cast := `{"version":2,"width":80,"height":24,"timestamp":1}` + "\n" + `[0.5,"o","hello\r\n"]` + "\n"
	s, _ := start(t, sessionsHandler(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin/workspace/session/" + sessionID:
			reply(w, WorkspaceSession{SessionID: sessionID, State: "ready", Snapshots: []WorkspaceSnapshot{{ID: 3, Reason: "submit", At: at, Files: 4}}, Submissions: []WorkspaceSubmission{{ID: 7, SnapshotID: 3, At: at, Files: 3}},
				Terminals: []WorkspaceTerminal{{ID: 5, Kind: "run", StartedAt: at, Bytes: 6}}, Done: map[string]bool{"t1": true}})
		case "/admin/workspace/submission/7/tree":
			reply(w, map[string]any{"entries": []WorkspaceEntry{{Path: "src", Type: "dir"}, {Path: "src/a.c", Type: "file", Size: 5}}})
		case "/admin/workspace/snapshot/3/file":
			if r.URL.Query().Get("path") != "src/a.c" {
				http.NotFound(w, r)
				return
			}
			reply(w, WorkspaceFile{Path: "src/a.c", Size: 5, Content: "int x;"})
		case "/admin/workspace/submission/7/bytes":
			switch r.URL.Query().Get("path") {
			case "out/a b.png":
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write([]byte("\x89PNG\x00\xff"))
			case "out/huge.png":
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(make([]byte, maxWorkspacePicture+1))
			case "out/page.png":
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<p>"))
			default:
				http.NotFound(w, r)
			}
		case "/admin/workspace/terminal/5/cast":
			w.Header().Set("Content-Type", "application/x-asciicast")
			_, _ = w.Write([]byte(cast))
		case "/admin/workspace/terminal/6/cast":
			_, _ = w.Write([]byte("not a transcript"))
		default:
			http.NotFound(w, r)
		}
	}))
	session, err := s.WorkspaceSession(sessionID)
	if err != nil || len(session.Snapshots) != 1 || len(session.Submissions) != 1 || session.Terminals[0].Kind != "run" || !session.Done["t1"] {
		t.Fatalf("session = %+v, %v", session, err)
	}
	tree, err := s.WorkspaceTree("submission", 7)
	if err != nil || len(tree) != 2 || tree[1].Path != "src/a.c" {
		t.Fatalf("tree = %+v, %v", tree, err)
	}
	file, err := s.WorkspaceFile("snapshot", 3, "src/a.c")
	if err != nil || file.Content != "int x;" {
		t.Fatalf("file = %+v, %v", file, err)
	}
	// A picture comes as its bytes, whatever they are, in base64; its name is asked for as it is.
	if picture, err := s.WorkspacePicture("submission", 7, "out/a b.png"); err != nil || picture.Path != "out/a b.png" || picture.Size != 6 || picture.Data != base64.StdEncoding.EncodeToString([]byte("\x89PNG\x00\xff")) {
		t.Fatalf("picture = %+v, %v", picture, err)
	}
	if text, err := s.WorkspaceTranscript(5); err != nil || text != cast {
		t.Fatalf("transcript = %q, %v", text, err)
	}
	// What is not a transcript, a file that is not there and a selection that makes no sense are refused here, before or after the server.
	for name, call := range map[string]func() error{
		"not a transcript":     func() error { _, err := s.WorkspaceTranscript(6); return err },
		"a missing file":       func() error { _, err := s.WorkspaceFile("snapshot", 3, "nothing"); return err },
		"a missing picture":    func() error { _, err := s.WorkspacePicture("submission", 7, "nothing.png"); return err },
		"a huge picture":       func() error { _, err := s.WorkspacePicture("submission", 7, "out/huge.png"); return err },
		"not bytes":            func() error { _, err := s.WorkspacePicture("submission", 7, "out/page.png"); return err },
		"a picture of no kind": func() error { _, err := s.WorkspacePicture("download", 7, "out/a b.png"); return err },
		"no picture path":      func() error { _, err := s.WorkspacePicture("submission", 7, ""); return err },
		"a bad kind":           func() error { _, err := s.WorkspaceTree("download", 7); return err },
		"a bad id":             func() error { _, err := s.WorkspaceTree("snapshot", 0); return err },
		"no path":              func() error { _, err := s.WorkspaceFile("snapshot", 3, ""); return err },
		"a bad session":        func() error { _, err := s.WorkspaceSession("../x"); return err },
		"a bad transcript":     func() error { _, err := s.WorkspaceTranscript(-1); return err },
		"another session":      func() error { _, err := s.WorkspaceSession(strings.Replace(sessionID, "2", "9", -1)); return err },
		"a path that exits":    func() error { _, err := s.WorkspaceTree("submission", 8); return err },
	} {
		if call() == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestAnEntryThatLeavesTheProjectIsRefused(t *testing.T) {
	s, _ := start(t, sessionsHandler(func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"entries": []WorkspaceEntry{{Path: "../etc/passwd", Type: "file"}}})
	}))
	if _, err := s.WorkspaceTree("snapshot", 1); err == nil {
		t.Error("a tree with ../ in it was taken")
	}
}

func TestSubmissionsAreSavedWhereTheProctorChoosesAndNowhereElse(t *testing.T) {
	zipData := "PK-not-really-a-zip-but-bytes"
	var cancelled bool
	s, _ := start(t, sessionsHandler(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin/workspace/submission/7/zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write([]byte(zipData))
		case "/admin/workspace/session/" + sessionID + "/report":
			w.Header().Set("Content-Type", "text/markdown")
			_, _ = w.Write([]byte("# Report\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	wait(t, func() bool { return len(s.Snapshot().Roster.Sessions) > 0 })
	dir := t.TempDir()
	var asked []SaveDialog
	s.opts.Save = func(dialog SaveDialog) (string, error) {
		asked = append(asked, dialog)
		if cancelled {
			return "", nil
		}
		return filepath.Join(dir, dialog.Filename), nil
	}
	zipPath, err := s.SaveWorkspaceZip(sessionID, 7)
	if err != nil || filepath.Base(zipPath) != "Ada_untrusted_-files.zip" && !strings.HasSuffix(zipPath, "-files.zip") {
		t.Fatalf("zip = %q, %v", zipPath, err)
	}
	if data, err := os.ReadFile(zipPath); err != nil || string(data) != zipData {
		t.Errorf("the zip file holds %q, %v", data, err)
	}
	if info, _ := os.Stat(zipPath); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode())
	}
	reportPath, err := s.SaveWorkspaceReport(sessionID)
	if err != nil || !strings.HasSuffix(reportPath, "-report.md") {
		t.Fatalf("report = %q, %v", reportPath, err)
	}
	if data, _ := os.ReadFile(reportPath); string(data) != "# Report\n" {
		t.Errorf("the report file holds %q", data)
	}
	if len(asked) != 2 || asked[0].Pattern != "*.zip" || asked[1].Pattern != "*.md" || strings.ContainsAny(asked[0].Filename, `/\`) {
		t.Errorf("dialogs = %+v", asked)
	}
	// Cancelling writes nothing; a download that fails leaves no half file; nothing stays beside the files.
	cancelled = true
	if path, err := s.SaveWorkspaceReport(sessionID); path != "" || err != nil {
		t.Errorf("cancelled = %q, %v", path, err)
	}
	cancelled = false
	if _, err := s.SaveWorkspaceZip(sessionID, 8); err == nil {
		t.Error("a zip the server does not have was saved")
	}
	if _, err := s.SaveWorkspaceZip(sessionID, 0); err == nil {
		t.Error("a zip of submission 0 was asked for")
	}
	if _, err := s.SaveWorkspaceReport("../x"); err == nil {
		t.Error("a report of a bad session was asked for")
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".download-") {
			t.Errorf("a temporary file was left: %s", entry.Name())
		}
	}
	// Without a dialog in the build nothing is written.
	s.opts.Save = nil
	if _, err := s.SaveWorkspaceReport(sessionID); err == nil {
		t.Error("saved without a dialog")
	}
}

// Phase 8: the grade sheet of the exam being monitored is saved where the proctor chooses, as the server made it, and a question exam has none.
func TestTheGradeSheetIsSavedWhereTheProctorChoosesAndNowhereElse(t *testing.T) {
	sheet := "\xef\xbb\xbfaccount_number,name,status\r\n0012,Ada,confirmed\r\n"
	var cancelled bool
	var asked []SaveDialog
	s, _ := start(t, sessionsHandler(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin/workspace/exam/" + examID + "/roster":
			reply(w, workspaceRoster())
		case "/admin/workspace/exam/" + examID + "/grades.csv":
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			_, _ = w.Write([]byte(sheet))
		default:
			http.NotFound(w, r)
		}
	}))
	wait(t, func() bool { return s.Snapshot().Workspace != nil })
	dir := t.TempDir()
	s.opts.Save = func(dialog SaveDialog) (string, error) {
		asked = append(asked, dialog)
		if cancelled {
			return "", nil
		}
		return filepath.Join(dir, dialog.Filename), nil
	}
	path, err := s.SaveWorkspaceGrades(examID)
	if err != nil || !strings.HasSuffix(path, "-grades.csv") {
		t.Fatalf("grades = %q, %v", path, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != sheet {
		t.Errorf("the file holds %q, %v", data, err)
	}
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode())
	}
	if len(asked) != 1 || asked[0].Pattern != "*.csv" || strings.ContainsAny(asked[0].Filename, `/\`) {
		t.Errorf("the dialog = %+v", asked)
	}
	// Cancelling writes nothing, and nothing is left beside the file.
	cancelled = true
	if path, err := s.SaveWorkspaceGrades(examID); path != "" || err != nil {
		t.Errorf("cancelled = %q, %v", path, err)
	}
	cancelled = false
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".download-") {
			t.Errorf("a temporary file was left: %s", entry.Name())
		}
	}
	// A question exam has no sheet (the server answers 404), and an ID that is not one is refused before the server is asked.
	if path, err := s.SaveWorkspaceGrades(otherExam); path != "" || err == nil {
		t.Errorf("a sheet of an exam that is not a workspace exam: %q, %v", path, err)
	}
	if _, err := s.SaveWorkspaceGrades("../x"); err == nil {
		t.Error("a bad exam ID was taken")
	}
	s.opts.Save = nil
	if _, err := s.SaveWorkspaceGrades(examID); err == nil {
		t.Error("saved without a dialog")
	}
}
