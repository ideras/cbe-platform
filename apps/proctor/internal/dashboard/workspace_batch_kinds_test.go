package dashboard

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// A batch that cannot start refuses before the folder dialog opens or the server is asked anything, and leaves no batch
// running.
func TestWorkspaceBatchRefusesBeforeTheFolderDialog(t *testing.T) {
	picked := 0
	s, _ := batchTestService(t, func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected request %s", req.URL)
		http.NotFound(w, req)
	}, func(FolderDialog) (string, error) { picked++; return t.TempDir(), nil })
	server := s.view.Server
	cases := []struct {
		name, exam, server, kind string
		overwrite                bool
		want                     string
	}{
		{"an unknown kind", examID, server, "pictures", false, "Invalid workspace download selection."},
		{"overwritten files", examID, server, "files", true, "Only evaluation reports can be overwritten."},
		{"an exam that is not listed", otherExam, server, "reports", false, "That workspace exam is not on the server's list; nothing was downloaded."},
		{"another server", examID, "http://127.0.0.1:1", "reports-json", false, "That workspace exam is not on the server's list; nothing was downloaded."},
	}
	for _, c := range cases {
		result, err := s.DownloadWorkspaceBatch(c.exam, c.server, c.kind, c.overwrite)
		if err == nil || err.Error() != c.want || result.Cancelled || result.Folder != "" {
			t.Errorf("%s: result = %+v, %v", c.name, result, err)
		}
	}
	s.mu.Lock()
	s.view.Workspace = nil
	s.mu.Unlock()
	if _, err := s.DownloadWorkspaceBatch(examID, server, "reports", false); err == nil || err.Error() != "That workspace exam is not on the server's list; nothing was downloaded." {
		t.Errorf("a question exam: %v", err)
	}
	s.mu.Lock()
	running := s.workspaceBatchRunning
	s.mu.Unlock()
	if picked != 0 || running {
		t.Fatalf("folder dialogs = %d, running = %t", picked, running)
	}
}

// The delete dialog downloads from the exam list, with nothing monitored.
func TestWorkspaceBatchTakesAListedWorkspaceExamThatIsNotMonitored(t *testing.T) {
	picked := 0
	s, _ := batchTestService(t, func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected request %s", req.URL)
		http.NotFound(w, req)
	}, func(FolderDialog) (string, error) { picked++; return "", nil })
	s.mu.Lock()
	s.view.ExamID, s.view.Workspace, s.view.Loaded = "", nil, false
	s.view.Catalog.Exams = []ExamEntry{{ID: examID, Kind: "workspace"}, {ID: otherExam}}
	s.mu.Unlock()
	result, err := s.DownloadWorkspaceBatch(examID, s.view.Server, "files", false)
	if err != nil || !result.Cancelled || picked != 1 {
		t.Fatalf("a listed workspace exam: %+v, %v (folder dialogs %d)", result, err, picked)
	}
	if _, err := s.DownloadWorkspaceBatch(otherExam, s.view.Server, "files", false); err == nil || picked != 1 {
		t.Fatalf("a listed question exam: %v (folder dialogs %d)", err, picked)
	}
}

// A JSON report is written with its own suffix and names the exam and the class as the exam list has them.
func TestWorkspaceBatchJSONReportsNameTheExamFromTheList(t *testing.T) {
	dir := t.TempDir()
	r := batchTestRoster("One Student")
	s, _ := batchTestService(t, func(w http.ResponseWriter, req *http.Request) {
		if batchTestCompletedMetadata(w, req, r.Sessions[0]) {
			return
		}
		if req.URL.Path == "/admin/sessions" && req.URL.Query().Get("exam_id") == examID {
			reply(w, r)
			return
		}
		t.Errorf("unexpected request %s", req.URL)
		http.NotFound(w, req)
	}, func(dialog FolderDialog) (string, error) {
		if dialog.Title != "Download all evaluation reports" {
			t.Errorf("wrong picker: %+v", dialog)
		}
		return dir, nil
	})
	s.view.Catalog.Exams = []ExamEntry{{ID: otherExam, Title: "Another exam", ClassName: "Another class"}, {ID: examID, Title: "Exam one", ClassName: "Mathematics 10A"}}
	out, err := s.DownloadWorkspaceBatch(examID, s.view.Server, "reports-json", false)
	if err != nil || out.Folder != dir || out.Written != 1 || out.Skipped != 1 || out.Failed != 0 || len(out.Issues) != 1 ||
		out.Issues[0] != (WorkspaceBatchIssue{Student: Student{"9999", "Never Joined"}, Status: "skipped", Reason: "No session for this exam."}) {
		t.Fatalf("result = %+v, %v", out, err)
	}
	if progress := s.WorkspaceDownloadProgress(); progress != (WorkspaceBatchProgress{Done: 2, Total: 2}) || s.downloadParent != dir {
		t.Fatalf("progress = %+v, remembered folder = %q", progress, s.downloadParent)
	}
	data, err := os.ReadFile(filepath.Join(dir, "One_Student-report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var report evaluationReport
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if report.Exam.Name == nil || *report.Exam.Name != "Exam one" || report.Exam.Course != "Mathematics 10A" || report.Student.Name != "One Student" {
		t.Fatalf("report = %s", data)
	}
	batchCheckAbsent(t, dir, "One_Student-report.md")
}
