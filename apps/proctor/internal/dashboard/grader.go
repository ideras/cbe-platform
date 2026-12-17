package dashboard

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"time"
	"unicode/utf8"

	"exam-platform/shared/clientwire"
)

// Replacing the grader of an exam that is already in its class (decision GRADE-1). The proctor chooses the corrected package's workspace.md;
// it is compiled here, the server says what its grading folder would meet, and after a confirmation the exam is given that folder. Nothing
// else of the package is sent.

// graderDraft is the package chosen for an exam, kept until the exam has it, another is chosen or the dialog is closed.
type graderDraft struct {
	id, examID string
	workspace  *pendingWorkspace
}

// GraderUse is what the exam's gradings are: the runs waiting or going, which stand in the way of replacing its grader, the students with a
// finished run, and those with a confirmed one.
type GraderUse struct {
	Running   int `json:"running"`
	Graded    int `json:"graded"`
	Confirmed int `json:"confirmed"`
}

func (u GraderUse) valid() bool { return min(u.Running, u.Graded, u.Confirmed) >= 0 }

// GraderChoice is the package chosen. ID is only there when its grader can replace the exam's; else Problems says why it cannot, or Same that
// the exam already has it. HasGrader is false for an exam that was imported with no grading folder.
type GraderChoice struct {
	GraderUse
	Cancelled bool     `json:"cancelled"`
	ID        string   `json:"id"`
	Folder    string   `json:"folder"`
	Title     string   `json:"title"`
	Files     int      `json:"files"`
	HasGrader bool     `json:"has_grader"`
	Same      bool     `json:"same"`
	Problems  []string `json:"problems"`
}

// ChooseGrader picks a package and says what replacing the exam's grader with its grading folder would meet. It changes nothing.
func (s *Service) ChooseGrader(examID string) (GraderChoice, error) {
	ctx, base, token, link, err := s.linkState()
	if err != nil {
		return GraderChoice{}, err
	}
	if !validID(examID) {
		return GraderChoice{}, errors.New("Choose an exam.")
	}
	path, err := s.choose(FileDialog{Title: "Choose the package’s workspace.md", FilterName: "Workspace package (workspace.md)", Pattern: "*.md"})
	if err != nil || path == "" {
		return GraderChoice{Cancelled: err == nil}, err
	}
	preview, pending, err := prepareWorkspaceExam(path)
	choice := GraderChoice{Folder: preview.Folder, Title: preview.Title, Files: preview.GradingFiles, Problems: preview.Problems}
	if err != nil || pending == nil {
		return choice, err
	}
	document, err := json.Marshal(pending.exam)
	if err != nil {
		return GraderChoice{}, errors.New("The package could not be prepared for the server.")
	}
	var check struct {
		GraderUse
		HasGrader bool     `json:"has_grader"`
		Same      bool     `json:"same"`
		Problems  []string `json:"problems"`
	}
	if err := adminSend(ctx, s.client, base, token, http.MethodPost, "/admin/workspace/exam/"+examID+"/grader/check", "application/json", document, &check); err != nil {
		if refused(err, http.StatusNotFound) {
			return GraderChoice{}, errors.New("The server does not have this exam, or it is too old to replace a grader. Update the server.")
		}
		return GraderChoice{}, err
	}
	if !check.valid() || len(check.Problems) > 50 || !allText(check.Problems) {
		return GraderChoice{}, errors.New("The server's answer was invalid; nothing was changed.")
	}
	choice.GraderUse, choice.HasGrader, choice.Same = check.GraderUse, check.HasGrader, check.Same
	choice.Problems = append(choice.Problems, check.Problems...)
	if err := s.stillLinked(link); err != nil {
		return GraderChoice{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.grader = nil
	if len(choice.Problems) == 0 && !choice.Same {
		choice.ID = rand.Text()
		s.grader = &graderDraft{id: choice.ID, examID: examID, workspace: pending}
	}
	return choice, nil
}

// allText says whether every one of the texts is short and valid.
func allText(texts []string) bool {
	for _, text := range texts {
		if len(text) > 2048 || !utf8.ValidString(text) {
			return false
		}
	}
	return true
}

// ReplaceGrader gives the exam the grading folder of the package chosen for it. The server checks everything again and changes nothing when it
// refuses, so the package stays chosen until the exam has it. The answer counts the gradings made with the grader the exam had.
func (s *Service) ReplaceGrader(examID, selectionID string, confirmed bool) (GraderUse, error) {
	if !confirmed {
		return GraderUse{}, errors.New("Explicit confirmation is required; nothing was sent.")
	}
	s.mu.Lock()
	draft := s.grader
	s.mu.Unlock()
	if draft == nil || draft.examID != examID || draft.id != selectionID {
		return GraderUse{}, errors.New("Choose the package again; nothing was sent.")
	}
	ctx, base, token, err := s.beginAdmin()
	if err != nil {
		return GraderUse{}, err
	}
	defer s.endAction()
	document, err := json.Marshal(draft.workspace.exam)
	if err != nil {
		return GraderUse{}, errors.New("The package could not be prepared for the server.")
	}
	body, contentType, err := multipartForm([]formPart{{"document", document}, {"grading", draft.workspace.bundles.Grading.Data}})
	if err != nil {
		return GraderUse{}, errors.New("The package could not be prepared for the server.")
	}
	// Hidden tests can be tens of megabytes, which the usual few seconds of a request are too short for.
	client := clientwire.NewHTTPClient(5 * time.Minute)
	var use GraderUse
	if err := adminSend(ctx, client, base, token, http.MethodPut, "/admin/workspace/exam/"+examID+"/grader", contentType, body, &use); err != nil {
		if definite(err) {
			return GraderUse{}, err
		}
		// Once more does no harm: the server refuses the grader that the exam already has.
		return GraderUse{}, errors.New(err.Error() + " You can press the button again: if the exam already has this grader, the server says so.")
	}
	if !use.valid() {
		return GraderUse{}, errors.New("The server's answer was invalid. Choose the package again to see whether the exam has its grader.")
	}
	s.DiscardGrader(selectionID)
	return use, nil
}

// DiscardGrader forgets this chosen package, without touching a newer one.
func (s *Service) DiscardGrader(selectionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.grader != nil && s.grader.id == selectionID {
		s.grader = nil
	}
}
