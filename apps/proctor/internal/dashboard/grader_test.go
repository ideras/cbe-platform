package dashboard

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const graderRoute = "/admin/workspace/exam/" + otherExam + "/grader"

// graderServer answers the look at a grader with check, and its replacement with status and answer.
func graderServer(f *publishFixture, check map[string]any, status int, answer any) {
	f.server.setReply(func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
		switch {
		case r.Method == "POST" && r.URL.Path == graderRoute+"/check":
			if check == nil {
				http.NotFound(w, r)
				return true
			}
			reply(w, check)
		case r.Method == "PUT" && r.URL.Path == graderRoute:
			w.WriteHeader(status)
			reply(w, answer)
		default:
			return false
		}
		return true
	})
}

var graderFits = map[string]any{"running": 0, "graded": 8, "confirmed": 5, "has_grader": true, "same": false, "problems": []string{}}

// The chosen package is looked at first, and only its document and grading folder are sent, after a confirmation.
func TestAGraderIsReplacedWithTheGradingFolderOfAPackage(t *testing.T) {
	f := newPublishFixture(t, "")
	dir := copyPackage(t)
	f.chosen = filepath.Join(dir, "workspace.md")
	graderServer(f, graderFits, http.StatusOK, map[string]int{"graded": 8, "confirmed": 5})
	choice, err := f.ChooseGrader(otherExam)
	if err != nil || choice.ID == "" || choice.Cancelled || choice.Folder != filepath.Base(dir) || !strings.HasPrefix(choice.Title, "Laboratory") || choice.Files != 1 ||
		!choice.HasGrader || choice.Same || choice.Graded != 8 || choice.Confirmed != 5 || len(choice.Problems) != 0 {
		t.Fatalf("%+v %v", choice, err)
	}
	if _, err := f.ReplaceGrader(otherExam, choice.ID, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Errorf("not confirmed: %v", err)
	}
	for _, wrong := range [][2]string{{examID, choice.ID}, {otherExam, "another"}, {otherExam, ""}} {
		if _, err := f.ReplaceGrader(wrong[0], wrong[1], true); err == nil || !strings.Contains(err.Error(), "Choose the package again") {
			t.Errorf("%v: %v", wrong, err)
		}
	}
	if sent := f.server.seen("PUT", graderRoute); len(sent) != 0 {
		t.Fatalf("something was sent: %+v", sent)
	}
	use, err := f.ReplaceGrader(otherExam, choice.ID, true)
	if err != nil || use != (GraderUse{Graded: 8, Confirmed: 5}) {
		t.Fatalf("%+v %v", use, err)
	}
	sent := f.server.seen("PUT", graderRoute)
	if len(sent) != 1 {
		t.Fatalf("sent %d times", len(sent))
	}
	got := parts(t, sent[0].ContentType, sent[0].Body)
	var document map[string]any
	if err := json.Unmarshal(got["document"], &document); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got["grading"]) == 0 || document["grading_bundle"] != sha(got["grading"]) || document["pin"] != nil && document["pin"] != "" {
		t.Errorf("what was sent: %v %v", got, document)
	}
	// The exam has it: nothing is left to send.
	if _, err := f.ReplaceGrader(otherExam, choice.ID, true); err == nil || len(f.server.seen("PUT", graderRoute)) != 1 {
		t.Errorf("a second replacement: %v", err)
	}
}

// What cannot replace the exam's grader is said, and leaves nothing to send.
func TestAPackageWhoseGraderDoesNotFitIsNotKept(t *testing.T) {
	f := newPublishFixture(t, "")
	dir := copyPackage(t)
	f.chosen = filepath.Join(dir, "workspace.md")
	refusal := `the exam has the TODO item "t9" and the package does not`
	for name, check := range map[string]map[string]any{
		"another exam's":  {"graded": 0, "has_grader": true, "problems": []string{refusal}},
		"the same grader": {"graded": 0, "has_grader": true, "same": true, "problems": []string{}},
	} {
		graderServer(f, check, http.StatusOK, nil)
		choice, err := f.ChooseGrader(otherExam)
		if err != nil || choice.ID != "" || choice.Same != (name == "the same grader") || !choice.Same && (len(choice.Problems) != 1 || choice.Problems[0] != refusal) {
			t.Errorf("%s: %+v %v", name, choice, err)
		}
	}
	graderServer(f, map[string]any{"graded": -1}, http.StatusOK, nil)
	if _, err := f.ChooseGrader(otherExam); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Errorf("a wrong answer: %v", err)
	}
	graderServer(f, nil, http.StatusOK, nil)
	if _, err := f.ChooseGrader(otherExam); err == nil || !strings.Contains(err.Error(), "Update the server") {
		t.Errorf("an old server: %v", err)
	}

	// A package that does not compile is not asked about.
	graderServer(f, graderFits, http.StatusOK, nil)
	asked := len(f.server.seen("POST", graderRoute+"/check"))
	if err := os.WriteFile(filepath.Join(dir, "workspace.md"), []byte("---\nkind: workspace\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if choice, err := f.ChooseGrader(otherExam); err != nil || choice.ID != "" || len(choice.Problems) == 0 {
		t.Errorf("a broken package: %+v %v", choice, err)
	}
	f.chosen = ""
	if choice, err := f.ChooseGrader(otherExam); err != nil || !choice.Cancelled {
		t.Errorf("a cancelled picker: %+v %v", choice, err)
	}
	if got := len(f.server.seen("POST", graderRoute+"/check")); got != asked {
		t.Errorf("the server was asked %d times more", got-asked)
	}
}

// A refusal changes nothing on the server, so the package stays chosen and can be sent again once the run that was going has ended.
func TestARefusedGraderCanBeSentAgain(t *testing.T) {
	f := newPublishFixture(t, "")
	f.chosen = filepath.Join(copyPackage(t), "workspace.md")
	graderServer(f, graderFits, http.StatusConflict, map[string]string{"error": "a grading of this exam is waiting or running"})
	choice, err := f.ChooseGrader(otherExam)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ReplaceGrader(otherExam, choice.ID, true); err == nil || !strings.Contains(err.Error(), "waiting or running") {
		t.Errorf("during a run: %v", err)
	}
	graderServer(f, graderFits, http.StatusBadGateway, nil)
	if _, err := f.ReplaceGrader(otherExam, choice.ID, true); err == nil || !strings.Contains(err.Error(), "press the button again") {
		t.Errorf("an unclear failure: %v", err)
	}
	graderServer(f, graderFits, http.StatusOK, map[string]int{"graded": 8, "confirmed": 5})
	if _, err := f.ReplaceGrader(otherExam, choice.ID, true); err != nil {
		t.Errorf("after the run: %v", err)
	}

	choice, err = f.ChooseGrader(otherExam)
	if err != nil {
		t.Fatal(err)
	}
	f.DiscardGrader("another")
	if f.grader == nil {
		t.Error("another selection's discard forgot this one")
	}
	f.DiscardGrader(choice.ID)
	if _, err := f.ReplaceGrader(otherExam, choice.ID, true); err == nil || !strings.Contains(err.Error(), "Choose the package again") {
		t.Errorf("after closing the dialog: %v", err)
	}
}
