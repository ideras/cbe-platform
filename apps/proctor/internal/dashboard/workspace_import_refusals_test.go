package dashboard

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// importWorkspaceFixture previews the sample package for classID, with the server answering an import with answer.
func importWorkspaceFixture(t *testing.T, answer func(http.ResponseWriter)) *publishFixture {
	t.Helper()
	f := newPublishFixture(t, "")
	f.chosen = filepath.Join(copyPackage(t), "workspace.md")
	f.server.setReply(func(w http.ResponseWriter, r *http.Request, body []byte) bool {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/workspace-exam") {
			answer(w)
			return true
		}
		return false
	})
	if preview, err := f.previewWorkspaceFixture(classID); err != nil || !preview.Valid {
		t.Fatalf("%+v %v", preview, err)
	}
	return f
}

// Whatever the server answers, the import says what became of the exam, and the package is used up.
func TestAnImportSaysWhatBecameOfTheExam(t *testing.T) {
	created := func(id string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusCreated)
			reply(w, map[string]string{"exam_id": id})
		}
	}
	refusal := func(status int, message string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) { problemsReply(w, status, message) }
	}
	// An unclear failure keeps the server's words and adds the advice: the says field is the message's end.
	cases := []struct {
		name   string
		answer func(http.ResponseWriter)
		says   string
	}{
		{"the class is gone", refusal(http.StatusNotFound, "class not found"), "The class is no longer on the server. Look at the class list."},
		{"a server failure", refusal(http.StatusInternalServerError, "database is locked"), " Look at the exam list before importing again."},
		{"an answer without an exam", created("not-an-exam"), "The server's answer was invalid. Look at the exam list before importing again."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := importWorkspaceFixture(t, c.answer)
			if result, err := f.ImportWorkspaceExam(classID, f.importFixtureID(), "pin-1234"); err == nil || !strings.HasSuffix(err.Error(), c.says) || result.ExamID != "" {
				t.Fatalf("%+v, %v", result, err)
			}
			if _, err := f.ImportWorkspaceExam(classID, f.importFixtureID(), "pin-1234"); err == nil || !strings.Contains(err.Error(), "Choose a workspace package") {
				t.Errorf("the package was kept: %v", err)
			}
			if sent := f.server.seen("POST", "/admin/class/"+classID+"/workspace-exam"); len(sent) != 1 {
				t.Errorf("the import was sent %d times", len(sent))
			}
		})
	}
}

// A class that is not an ID is refused before anything is sent, and the previewed package is kept for the right class.
func TestAnImportIntoAClassThatIsNotAnIDSendsNothing(t *testing.T) {
	f := importWorkspaceFixture(t, func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusCreated)
		reply(w, map[string]string{"exam_id": otherExam})
	})
	for _, class := range []string{"", "  ", "not a class"} {
		if _, err := f.ImportWorkspaceExam(class, f.importFixtureID(), "pin-1234"); err == nil || err.Error() != "Class ID must be a canonical lowercase UUID." {
			t.Errorf("class %q: %v", class, err)
		}
	}
	if sent := f.server.seen("POST", "/admin/class/"+classID+"/workspace-exam"); len(sent) != 0 {
		t.Fatalf("a refused class sent the exam %d times", len(sent))
	}
	if result, err := f.ImportWorkspaceExam(" "+classID+" ", f.importFixtureID(), "pin-1234"); err != nil || result.ExamID != otherExam {
		t.Fatalf("the package was not kept: %+v, %v", result, err)
	}
}
