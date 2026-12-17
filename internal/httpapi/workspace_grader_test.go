//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"exam-platform/internal/runner"
	"exam-platform/internal/workspace"
	"exam-platform/internal/workspace/workspacetest"
)

// Replacing the grader of an exam that is already in its class (decision GRADE-1).

// newGrader is the fixture's package after its teacher corrected the grading folder: the compiled document and the new bundle.
func newGrader(t *testing.T, f *workspaceFixture, change func(*workspace.Document)) (workspace.Document, []byte) {
	t.Helper()
	bundle := tarOf(t, map[string]string{"grade": "#!/bin/sh\necho corrected\n"})
	doc := document(f.starter, bundle)
	// A compiled document has no PIN: the proctor gives it when the exam is imported, and a new grader needs none.
	doc.PIN = ""
	if change != nil {
		change(&doc)
	}
	return doc, bundle
}

func (f *workspaceFixture) checkGrader(t *testing.T, doc workspace.Document) workspace.GraderCheck {
	t.Helper()
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	code, answer := f.post(t, "/admin/workspace/exam/"+f.examID+"/grader/check", string(body))
	if code != http.StatusOK {
		t.Fatalf("check = %d %s", code, answer)
	}
	return decoded[workspace.GraderCheck](t, answer)
}

func (f *workspaceFixture) replaceGrader(t *testing.T, examID string, doc workspace.Document, bundle []byte) (int, []byte) {
	t.Helper()
	encoded, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for name, data := range map[string][]byte{"document": encoded, "grading": bundle} {
		field, err := form.CreateFormField(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = field.Write(data)
	}
	_ = form.Close()
	w := requestWithType(f.router, "PUT", "/admin/workspace/exam/"+examID+"/grader", body.String(), form.FormDataContentType(), "Bearer "+testAdminToken)
	return w.Code, w.Body.Bytes()
}

// The next gradings run the new bundle with its own time limit. What was graded before stays, confirmed as it was, and says that an earlier
// grader made it; the rest of the exam is as it was imported, and the bundle nobody uses any more goes.
func TestAReplacedGraderGradesFromThenOnAndEarlierGradesStay(t *testing.T) {
	f := newWorkspaceFixture(t, withPoints)
	var used []workspacetest.GradeCall
	f.runner.GradeHook = func(_ context.Context, call workspacetest.GradeCall) (runner.GradeResult, error) {
		used = append(used, call)
		return runner.GradeResult{Stdout: goodOutput}, nil
	}
	login := f.submitted(t, "0012", "x\n")
	f.gradeAndConfirm(t, login.SessionID, true)
	before, err := f.repo.Exam(context.Background(), f.examID)
	if err != nil {
		t.Fatal(err)
	}

	minutes := int64(180)
	doc, bundle := newGrader(t, f, func(d *workspace.Document) {
		withPoints(d)
		d.Workspace.GradeTimeoutSeconds = &minutes
		// Changes of the rest of the package are not taken.
		d.Content.Instructions, d.Content.Todos[0].TextHTML, d.Workspace.Run = "<p>Other.</p>", "Other", "other"
	})
	check := f.checkGrader(t, doc)
	if !check.HasGrader || check.Same || len(check.Problems) != 0 || check.Running != 0 || check.Graded != 1 || check.Confirmed != 1 {
		t.Fatalf("check = %+v", check)
	}
	code, body := f.replaceGrader(t, f.examID, doc, bundle)
	if code != http.StatusOK {
		t.Fatalf("replace = %d %s", code, body)
	}
	if use := decoded[workspace.GraderUse](t, body); use != (workspace.GraderUse{Graded: 1, Confirmed: 1}) {
		t.Errorf("use = %+v", use)
	}

	after, err := f.repo.Exam(context.Background(), f.examID)
	if err != nil {
		t.Fatal(err)
	}
	want := before
	want.GradingHash, want.Document.GradingBundle, want.Document.Workspace.GradeTimeoutSeconds = blobOf(bundle), hashOf(bundle), &minutes
	if got, expected := asJSON(t, after), asJSON(t, want); got != expected {
		t.Errorf("the exam is\n%s\nwant\n%s", got, expected)
	}
	old := f.gradingsOf(t, login.SessionID).Gradings
	if len(old) != 1 || !old[0].EarlierGrader || !old[0].Confirmed || *old[0].Points != 16 {
		t.Errorf("the earlier grading = %+v", old)
	}
	if grade := f.rosterGrade(t); !grade.EarlierGrader || !grade.Confirmed {
		t.Errorf("the roster says %+v", grade)
	}
	if !f.blobs.Has(blobOf(f.grading)) {
		t.Error("the earlier bundle went before the clean-up")
	}
	f.manager.CleanDeleted(context.Background())
	if f.blobs.Has(blobOf(f.grading)) || !f.blobs.Has(blobOf(bundle)) || !f.blobs.Has(blobOf(f.starter)) {
		t.Error("the clean-up left the earlier bundle or took one in use")
	}

	f.gradeAndConfirm(t, login.SessionID, true)
	if len(used) != 2 || used[1].Bundle["grade"] != "#!/bin/sh\necho corrected\n" || used[1].Request.TimeoutSeconds != 180 {
		t.Errorf("the second grading ran %+v", used)
	}
	runs := f.gradingsOf(t, login.SessionID).Gradings
	if len(runs) != 2 || runs[0].EarlierGrader || !runs[0].Confirmed || !runs[1].EarlierGrader || runs[1].Confirmed {
		t.Errorf("the gradings = %+v", runs)
	}
	if grade := f.rosterGrade(t); grade.EarlierGrader || !grade.Confirmed {
		t.Errorf("the roster says %+v", grade)
	}
}

func asJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// rosterGrade is the grade of the exam's only student in the roster.
func (f *workspaceFixture) rosterGrade(t *testing.T) workspace.RosterGrade {
	t.Helper()
	rows, err := f.service.Roster(context.Background(), f.examID)
	if err != nil || len(rows) != 1 || rows[0].Grade == nil {
		t.Fatalf("the roster = %+v, %v", rows, err)
	}
	return *rows[0].Grade
}

// A package that could not grade this exam is refused with everything that is wrong with it, by the look before and by the replacement.
func TestAGraderThatDoesNotFitTheExamIsRefused(t *testing.T) {
	f := newWorkspaceFixture(t, withPoints)
	seconds := int64(1)
	doc, bundle := newGrader(t, f, func(d *workspace.Document) {
		d.Content.Todos[0].Points = points(12)[0]
		d.Content.Todos[1].ID = "t3"
		d.Workspace.GradeTimeoutSeconds = &seconds
	})
	want := []string{
		"workspace.grade_timeout_seconds must be 10 to 1800",
		`the TODO item "t1" is worth 10 points in the exam and 12 points in the package`,
		`the exam has the TODO item "t2" and the package does not`,
		`the package has the TODO item "t3" and the exam does not`,
	}
	if got := f.checkGrader(t, doc).Problems; asJSON(t, got) != asJSON(t, want) {
		t.Errorf("the look says %q", got)
	}
	code, body := f.replaceGrader(t, f.examID, doc, bundle)
	if got := decoded[problemResponse](t, body); code != http.StatusBadRequest || asJSON(t, got.Problems) != asJSON(t, want) {
		t.Errorf("the replacement says %d %s", code, body)
	}

	good, bundle := newGrader(t, f, withPoints)
	for name, c := range map[string]struct {
		change func(*workspace.Document) []byte
		says   string
	}{
		"no grading folder": {func(d *workspace.Document) []byte { d.GradingBundle = ""; return nil }, "the package has no grading folder"},
		"another bundle":    {func(*workspace.Document) []byte { return f.grading }, "the grading bundle does not match the hash in the document"},
		"no grade program": {func(d *workspace.Document) []byte {
			data := tarOf(t, map[string]string{"tests.txt": "x"})
			d.GradingBundle = hashOf(data)
			return data
		}, "grading bundle: "},
		"another kind": {func(d *workspace.Document) []byte { d.Kind = "question"; return bundle }, `kind must be \"workspace\"`},
	} {
		doc := good
		data := c.change(&doc)
		if code, body := f.replaceGrader(t, f.examID, doc, data); code != http.StatusBadRequest || !strings.Contains(string(body), c.says) {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	if code, body := f.post(t, "/admin/workspace/exam/"+f.examID+"/grader/check", "not JSON"); code != http.StatusBadRequest {
		t.Errorf("a document that is not one = %d %s", code, body)
	}
	if code, _ := f.replaceGrader(t, "no-such-exam", good, bundle); code != http.StatusNotFound {
		t.Errorf("an exam that does not exist = %d", code)
	}
	whole, contentType := importBody(t, good, f.starter, bundle, nil)
	if w := requestWithType(f.router, "PUT", "/admin/workspace/exam/"+f.examID+"/grader", whole, contentType, "Bearer "+testAdminToken); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "document and grading") {
		t.Errorf("a whole package = %d %s", w.Code, w.Body.String())
	}
	if exam, err := f.repo.Exam(context.Background(), f.examID); err != nil || exam.GradingHash != blobOf(f.grading) {
		t.Errorf("the exam's grader changed: %+v, %v", exam, err)
	}
}

// While a run is waiting or going it would be unclear which grader made it, and the same grader again is nothing to replace.
func TestAGraderIsNotReplacedDuringAGradingOrByItself(t *testing.T) {
	f := newWorkspaceFixture(t, nil)
	started, release := make(chan struct{}), make(chan struct{})
	f.runner.GradeHook = func(context.Context, workspacetest.GradeCall) (runner.GradeResult, error) {
		close(started)
		<-release
		return runner.GradeResult{Stdout: goodOutput}, nil
	}
	same := document(f.starter, f.grading)
	if check := f.checkGrader(t, same); !check.Same || len(check.Problems) != 0 {
		t.Errorf("the same grader = %+v", check)
	}
	if code, body := f.replaceGrader(t, f.examID, same, f.grading); code != http.StatusConflict || !strings.Contains(string(body), "already has this grader") {
		t.Errorf("the same grader = %d %s", code, body)
	}

	login := f.submitted(t, "0012", "x\n")
	if code, body := f.post(t, "/admin/workspace/session/"+login.SessionID+"/grade", ""); code != http.StatusAccepted {
		t.Fatalf("grade = %d %s", code, body)
	}
	<-started
	doc, bundle := newGrader(t, f, nil)
	if check := f.checkGrader(t, doc); check.Running != 1 {
		t.Errorf("a run is going and the look says %+v", check)
	}
	if code, body := f.replaceGrader(t, f.examID, doc, bundle); code != http.StatusConflict || !strings.Contains(string(body), "waiting or running") {
		t.Errorf("during a run = %d %s", code, body)
	}
	close(release)
	if run := f.gradedWith(t, login.SessionID); run.EarlierGrader {
		t.Errorf("the run is of the exam's grader: %+v", run)
	}
	if code, body := f.replaceGrader(t, f.examID, doc, bundle); code != http.StatusOK {
		t.Errorf("after the run = %d %s", code, body)
	}
}

// An exam that was imported without a grading folder is graded once it is given one.
func TestAnExamWithoutAGraderIsGivenOne(t *testing.T) {
	f := newWorkspaceFixture(t, func(d *workspace.Document) { d.GradingBundle = "" })
	f.runner.GradeHook = func(context.Context, workspacetest.GradeCall) (runner.GradeResult, error) {
		return runner.GradeResult{Stdout: goodOutput}, nil
	}
	login := f.submitted(t, "0012", "x\n")
	doc, bundle := newGrader(t, f, nil)
	if check := f.checkGrader(t, doc); check.HasGrader || check.Same {
		t.Errorf("check = %+v", check)
	}
	if code, body := f.replaceGrader(t, f.examID, doc, bundle); code != http.StatusOK {
		t.Fatalf("replace = %d %s", code, body)
	}
	f.gradeAndConfirm(t, login.SessionID, false)
	if run := f.gradedWith(t, login.SessionID); run.State != workspace.GradingDone || run.EarlierGrader {
		t.Errorf("run = %+v", run)
	}
}
