package storage

import (
	"path/filepath"
	"testing"
)

// The gradings there are when the server learns to replace graders were made with the grader their exam still has: none of them is an
// earlier grader's.
func TestTheGraderMigrationGivesExistingRunsTheirExamsGrader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "before-028.db")
	legacy := openLegacyThrough(t, path, "027_grading_details.sql")
	seed(t, legacy)
	for _, statement := range []string{
		`INSERT INTO workspace_exams(exam_id, document_json, image, starter_hash, grading_hash, created_at) VALUES ('` + examID + `', '{}', '', 's', 'the-grader', '2026-01-01T00:00:00Z')`,
		`INSERT INTO workspace_gradings(session_id, submission_id, state, queued_at) VALUES ('` + sessionID + `', 1, 'done', '2026-01-01T00:00:00Z')`,
	} {
		if _, err := legacy.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := legacy.db.Close(); err != nil {
		t.Fatal(err)
	}
	current, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	runs, err := current.Workspaces().Gradings(t.Context(), sessionID)
	if err != nil || len(runs) != 1 || runs[0].GradingHash != "the-grader" {
		t.Fatalf("the runs = %+v, %v", runs, err)
	}
	grades, err := current.Workspaces().gradesOf(t.Context(), examID)
	if err != nil || grades[sessionID] == nil || grades[sessionID].Earlier {
		t.Fatalf("the grades = %+v, %v", grades, err)
	}
}
