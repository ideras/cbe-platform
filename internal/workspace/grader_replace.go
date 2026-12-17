package workspace

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"exam-platform/internal/runner"
)

// Replacing the grader of an exam that is already in its class (decision GRADE-1): a teacher corrects the package's grading folder after the
// exam was taken, gives the exam the new one and grades again. Only the grading bundle and grade_timeout change. The rest of the exam is what
// the students worked with, and the runs and confirmations there are stay as they were made.

var (
	// ErrGraderBusy says that a run of the exam is waiting or going: it would be unclear which grader made it.
	ErrGraderBusy = errors.New("workspace: a grading of the exam is waiting or going")
	// ErrSameGrader says that the exam already has the grader it was given.
	ErrSameGrader = errors.New("workspace: the exam already has this grader")
)

// GraderUse is what the exam's gradings are when its grader is replaced: the runs waiting or going, which stand in the way, the students with
// a finished run, and those with a confirmed one.
type GraderUse struct {
	Running   int `json:"running"`
	Graded    int `json:"graded"`
	Confirmed int `json:"confirmed"`
}

// GraderCheck is what replacing an exam's grader with a package's would meet. HasGrader says that the exam has one now, Same that it is the
// package's, and Problems why the package's cannot grade the exam.
type GraderCheck struct {
	GraderUse
	HasGrader bool     `json:"has_grader"`
	Same      bool     `json:"same"`
	Problems  []string `json:"problems"`
}

// CheckGrader looks at a package's compiled document, without its bundle, and says what replacing the exam's grader would meet.
func (s *Service) CheckGrader(ctx context.Context, examID string, documentJSON []byte) (GraderCheck, error) {
	use, err := s.Repo.GraderUse(ctx, examID)
	if err != nil {
		return GraderCheck{}, err
	}
	exam, err := s.Repo.Exam(ctx, examID)
	if err != nil {
		return GraderCheck{}, err
	}
	doc, err := decodeDocument(documentJSON)
	if err != nil {
		return GraderCheck{}, err
	}
	problems := &ValidationError{Problems: []string{}}
	checkGrader(exam.Document, doc, problems)
	return GraderCheck{GraderUse: use, HasGrader: exam.GradingHash != "", Same: sameGrader(exam.Document, doc), Problems: problems.Problems}, nil
}

// ReplaceGrader gives the exam the grading bundle of a package, whose compiled document comes with it. It returns the gradings that were made
// with the grader the exam had; or a *ValidationError, ErrSameGrader or ErrGraderBusy, and then nothing was changed.
func (s *Service) ReplaceGrader(ctx context.Context, examID string, documentJSON, grading []byte) (GraderUse, error) {
	exam, err := s.Repo.Exam(ctx, examID)
	if err != nil {
		return GraderUse{}, err
	}
	doc, err := decodeDocument(documentJSON)
	if err != nil {
		return GraderUse{}, err
	}
	problems := &ValidationError{}
	checkGrader(exam.Document, doc, problems)
	hash := ""
	if doc.GradingBundle != "" {
		hash = s.Importer.checkGradingBundle(grading, doc.GradingBundle, problems)
	}
	if len(problems.Problems) > 0 {
		return GraderUse{}, problems
	}
	if sameGrader(exam.Document, doc) {
		return GraderUse{}, ErrSameGrader
	}
	defer s.Importer.Blobs.Keep()()
	if _, err := s.Importer.Blobs.PutBytes(grading); err != nil {
		return GraderUse{}, err
	}
	changed := exam.Document
	changed.GradingBundle, changed.Workspace.GradeTimeoutSeconds = doc.GradingBundle, doc.Workspace.GradeTimeoutSeconds
	use, err := s.Repo.ReplaceGrader(ctx, examID, hash, changed)
	if err != nil {
		return GraderUse{}, err
	}
	s.Manager.opts.Logger.Info("grader of an exam replaced", "exam", examID, "graded", use.Graded, "confirmed", use.Confirmed)
	return use, nil
}

// sameGrader says whether the package would change nothing: the same bundle, with the same time to run.
func sameGrader(exam, doc Document) bool {
	a, b := exam.Workspace.GradeTimeoutSeconds, doc.Workspace.GradeTimeoutSeconds
	return exam.GradingBundle != "" && exam.GradingBundle == doc.GradingBundle && (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// checkGrader checks that the package's grader can grade the exam: there is one, and what it gives results of, the TODO items and what each
// is worth, is the exam's own.
func checkGrader(exam, doc Document, problems *ValidationError) {
	if doc.Kind != "workspace" {
		problems.add(`kind must be "workspace"`)
	}
	if doc.GradingBundle == "" {
		problems.add("the package has no grading folder")
	}
	checkGradeTimeout(doc.Workspace.GradeTimeoutSeconds, problems)
	for _, todo := range exam.Content.Todos {
		i := slices.IndexFunc(doc.Content.Todos, func(other Todo) bool { return other.ID == todo.ID })
		switch {
		case i < 0:
			problems.add("the exam has the TODO item %q and the package does not", todo.ID)
		case pointsOf(todo) != pointsOf(doc.Content.Todos[i]):
			problems.add("the TODO item %q is worth %s in the exam and %s in the package", todo.ID, pointsOf(todo), pointsOf(doc.Content.Todos[i]))
		}
	}
	for _, todo := range doc.Content.Todos {
		if !slices.ContainsFunc(exam.Content.Todos, func(other Todo) bool { return other.ID == todo.ID }) {
			problems.add("the package has the TODO item %q and the exam does not", todo.ID)
		}
	}
}

// pointsOf says in words what a TODO item is worth.
func pointsOf(todo Todo) string {
	if todo.Points == nil {
		return "no points"
	}
	if *todo.Points == 1 {
		return "1 point"
	}
	return strconv.FormatFloat(*todo.Points, 'f', -1, 64) + " points"
}

// checkGradingBundle checks a grading bundle against the hash the document gives it, and that the runner can grade with it. It returns the
// hash in hex.
func (im *Importer) checkGradingBundle(grading []byte, declared string, problems *ValidationError) string {
	hash := im.checkBundle("grading", grading, declared, false, problems)
	if err := runner.CheckGrading(bytes.NewReader(grading)); err != nil {
		problems.add("grading bundle: %v", strings.TrimPrefix(err.Error(), "bad request: "))
	}
	return hash
}
