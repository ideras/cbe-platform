//go:build linux

package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"exam-platform/internal/runner"
	"exam-platform/internal/service"
	"exam-platform/internal/workspace"
	"exam-platform/internal/workspace/workspacetest"
)

func (f *workspaceFixture) get(t *testing.T, path string) (int, []byte) {
	t.Helper()
	w := request(f.router, "GET", path, "", "Bearer "+testAdminToken)
	return w.Code, w.Body.Bytes()
}

func (f *workspaceFixture) preview(t *testing.T, examID string) workspace.ErasePreview {
	t.Helper()
	code, body := f.get(t, "/admin/workspace/exam/"+examID+"/erase")
	if code != http.StatusOK {
		t.Fatalf("preview = %d %s", code, body)
	}
	return decoded[workspace.ErasePreview](t, body)
}

func (f *workspaceFixture) erase(t *testing.T, examID string, students int) (int, []byte) {
	t.Helper()
	return f.post(t, "/admin/workspace/exam/"+examID+"/erase", fmt.Sprintf(`{"students":%d}`, students))
}

// finish ends a student's exam and has the supervisor save their work.
func (f *workspaceFixture) finish(t *testing.T, login loginResponse) {
	t.Helper()
	if w := request(f.router, "POST", "/submit", `{"answers":{}}`, "Bearer "+login.SessionToken); w.Code != http.StatusOK {
		t.Fatalf("final submit = %d %s", w.Code, w.Body.String())
	}
	f.manager.SuperviseOnce(context.Background())
}

func (f *workspaceFixture) unpublish(t *testing.T, examID string) {
	t.Helper()
	if _, err := f.publisher.Unpublish(context.Background(), examID, true); err != nil {
		t.Fatal(err)
	}
}

// recorded gives a session a terminal transcript, in the database and on disk.
func (f *workspaceFixture) recorded(t *testing.T, session string) string {
	t.Helper()
	dir := filepath.Join(f.dir, "transcripts", session)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1-1.cast"), []byte("typed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.RecordTerminal(context.Background(), workspace.TerminalRecord{SessionID: session, Term: 1, Kind: workspace.TerminalShell, StartedAt: f.clock.Now(), CastFile: session + "/1-1.cast"}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func (f *workspaceFixture) gradeAndConfirm(t *testing.T, session string, confirm bool) {
	t.Helper()
	if code, body := f.post(t, "/admin/workspace/session/"+session+"/grade", ""); code != http.StatusAccepted {
		t.Fatalf("grade = %d %s", code, body)
	}
	grading := f.gradedWith(t, session)
	if !confirm {
		return
	}
	if code, body := f.post(t, fmt.Sprintf("/admin/workspace/grading/%d/confirm", grading.ID), ""); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("confirm = %d %s", code, body)
	}
}

func TestErasingStudentWorkKeepsTheGradesAndNothingElseOfIt(t *testing.T) {
	f := newWorkspaceFixture(t, withPoints)
	f.runner.GradeHook = func(context.Context, workspacetest.GradeCall) (runner.GradeResult, error) {
		return runner.GradeResult{Stdout: goodOutput}, nil
	}
	login := f.submitted(t, "0012", "only this student wrote this")
	session := login.SessionID
	f.gradeAndConfirm(t, session, false)
	f.finish(t, login)
	transcripts := f.recorded(t, session)
	own, starter := blobOf([]byte("only this student wrote this")), blobOf(f.starter)
	submission := submissionsOf(t, f, session)[0]

	if got := f.preview(t, f.examID); !got.Published || got.Students != 1 {
		t.Fatalf("preview of a published exam = %+v", got)
	}
	if code, body := f.erase(t, f.examID, 1); code != http.StatusConflict || !f.blobs.Has(own) {
		t.Fatalf("erasing a published exam = %d %s", code, body)
	}
	f.unpublish(t, f.examID)
	got := f.preview(t, f.examID)
	if got.Blocked() || got.Students != 1 || got.Files == 0 || got.Snapshots == 0 || got.Recordings != 1 || got.Ungraded != 0 || got.Unconfirmed != 1 || got.Bytes == 0 {
		t.Fatalf("preview = %+v", got)
	}
	if code, body := f.erase(t, f.examID, 2); code != http.StatusConflict || !f.blobs.Has(own) {
		t.Fatalf("erasing with another count = %d %s", code, body)
	}

	code, body := f.erase(t, f.examID, 1)
	if code != http.StatusOK {
		t.Fatalf("erase = %d %s", code, body)
	}
	if erased := decoded[workspace.Erased](t, body); erased.Students != 1 || erased.Pending != 0 || erased.Bytes != got.Bytes {
		t.Fatalf("erased = %+v", erased)
	}
	if f.blobs.Has(own) || !f.blobs.Has(starter) {
		t.Errorf("the student's file is stored: %t; the starter: %t", f.blobs.Has(own), f.blobs.Has(starter))
	}
	if _, err := os.Stat(transcripts); !os.IsNotExist(err) {
		t.Errorf("the transcripts are still there: %v", err)
	}
	if f.containerState(session) != runner.StateMissing {
		t.Errorf("container %s", f.containerState(session))
	}

	admin, err := f.service.Admin(context.Background(), session)
	if err != nil || admin.ErasedAt == nil || len(admin.Snapshots)+len(admin.Submissions)+len(admin.Terminals) != 0 {
		t.Errorf("admin view = %+v, %v", admin, err)
	}
	if grading := f.gradedWith(t, session); grading.Points == nil || *grading.Points != 16 {
		t.Errorf("grading = %+v", grading)
	}
	if code, body := f.get(t, "/admin/workspace/exam/"+f.examID+"/grades.csv"); code != http.StatusOK || !strings.Contains(string(body), "0012") || !strings.Contains(string(body), "16") {
		t.Errorf("grades = %d %s", code, body)
	}
	for _, path := range []string{"tree", "zip", "file?path=src/answer.c"} {
		if code, body := f.get(t, fmt.Sprintf("/admin/workspace/submission/%d/%s", submission.ID, path)); code != http.StatusGone {
			t.Errorf("%s = %d %s", path, code, body)
		}
	}
	if code, body := f.get(t, "/admin/workspace/session/"+session+"/report"); code != http.StatusGone {
		t.Errorf("report = %d %s", code, body)
	}
	if code, body := f.post(t, "/admin/workspace/session/"+session+"/grade", ""); code != http.StatusGone {
		t.Errorf("grading again = %d %s", code, body)
	}
	catalog, err := f.publisher.Catalog(context.Background())
	listed := slices.IndexFunc(catalog.Exams, func(e service.ExamEntry) bool { return e.ID == f.examID })
	if err != nil || listed < 0 || catalog.Exams[listed].ErasedAt == nil {
		t.Errorf("catalog = %+v, %v", catalog.Exams, err)
	}
	if after := f.preview(t, f.examID); after.Students != 0 || after.Bytes != 0 {
		t.Errorf("preview after = %+v", after)
	}
	if code, body := f.erase(t, f.examID, 0); code != http.StatusConflict {
		t.Errorf("erasing again = %d %s", code, body)
	}
	// The exam can still be deleted, and nothing is left listed.
	f.deleteExam(t, f.examID, 1)
	f.manager.CleanDeleted(context.Background())
	if left, err := f.repo.DeletedBlobs(context.Background()); err != nil || len(left) != 0 {
		t.Errorf("left to remove: %v, %v", left, err)
	}
}

func TestErasingKeepsAFileAnotherExamsStudentAlsoWrote(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	const shared = "both wrote this"
	first := f.submitted(t, "0012", shared)
	f.finish(t, first)
	f.unpublish(t, f.examID)
	other := f.importAgain(t)
	f.publish(t, other)
	second := f.submitted(t, "0012", shared)
	f.finish(t, second)

	if code, body := f.erase(t, f.examID, 1); code != http.StatusOK {
		t.Fatalf("erase = %d %s", code, body)
	}
	if !f.blobs.Has(blobOf([]byte(shared))) {
		t.Fatal("a file the other exam uses was removed")
	}
	submission := submissionsOf(t, f, second.SessionID)[0]
	if code, body := f.get(t, fmt.Sprintf("/admin/workspace/submission/%d/file?path=src/answer.c", submission.ID)); code != http.StatusOK {
		t.Errorf("the other exam's file = %d %s", code, body)
	}
}

func TestStudentWorkIsNotErasedWhileAnythingIsUnfinished(t *testing.T) {
	f := newWorkspaceFixture(t, withPoints)
	release := make(chan struct{})
	f.runner.GradeHook = func(context.Context, workspacetest.GradeCall) (runner.GradeResult, error) {
		<-release
		return runner.GradeResult{Stdout: goodOutput}, nil
	}
	login := f.submitted(t, "0012", "work")
	f.unpublish(t, f.examID)
	if got := f.preview(t, f.examID); got.Working != 1 || got.Unsaved != 1 || got.Ungraded != 1 {
		t.Fatalf("while the student works: %+v", got)
	}
	if code, body := f.erase(t, f.examID, 1); code != http.StatusConflict {
		t.Fatalf("erase = %d %s", code, body)
	}
	f.finish(t, login)
	if code, body := f.post(t, "/admin/workspace/session/"+login.SessionID+"/grade", ""); code != http.StatusAccepted {
		t.Fatalf("grade = %d %s", code, body)
	}
	if got := f.preview(t, f.examID); got.Grading != 1 || got.Working != 0 || got.Unsaved != 0 {
		t.Errorf("while a grading goes: %+v", got)
	}
	if code, body := f.erase(t, f.examID, 1); code != http.StatusConflict {
		t.Errorf("erase while grading = %d %s", code, body)
	}
	close(release)
	f.gradedWith(t, login.SessionID)
	if code, body := f.erase(t, f.examID, 1); code != http.StatusOK {
		t.Errorf("erase when all is done = %d %s", code, body)
	}
	if code, _ := f.get(t, "/admin/workspace/exam/"+apiClassID+"/erase"); code != http.StatusNotFound {
		t.Errorf("not a workspace exam = %d", code)
	}
}
