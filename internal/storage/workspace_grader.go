package storage

import (
	"context"
	"database/sql"
	"encoding/json"

	"exam-platform/internal/workspace"
)

// GraderUse reads what the exam's gradings would meet if its grader were replaced; ErrNotFound when it is not a workspace exam.
func (w Workspaces) GraderUse(ctx context.Context, examID string) (workspace.GraderUse, error) {
	return graderUse(ctx, w.db, examID)
}

func graderUse(ctx context.Context, q rowQueryer, examID string) (workspace.GraderUse, error) {
	var use workspace.GraderUse
	var exists bool
	err := q.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM workspace_exams WHERE exam_id = ?1),
		(SELECT count(*) FROM workspace_gradings WHERE state IN ('queued', 'running') AND session_id IN `+examSessions+`),
		(SELECT count(DISTINCT session_id) FROM workspace_gradings WHERE state = 'done' AND session_id IN `+examSessions+`),
		(SELECT count(*) FROM workspace_gradings WHERE confirmed_at IS NOT NULL AND session_id IN `+examSessions+`)`, examID).
		Scan(&exists, &use.Running, &use.Graded, &use.Confirmed)
	if err == nil && !exists {
		err = workspace.ErrNotFound
	}
	return use, err
}

// ReplaceGrader makes document, which names the new grading bundle and its time limit, the exam's, and hash the bundle its next gradings
// run. The rules are asked again here, in the same transaction. The bundle it had is listed where those of deleted exams are.
func (w Workspaces) ReplaceGrader(ctx context.Context, examID, hash string, document workspace.Document) (workspace.GraderUse, error) {
	encoded, err := json.Marshal(document)
	if err != nil {
		return workspace.GraderUse{}, err
	}
	var use workspace.GraderUse
	err = w.withTx(ctx, func(tx *sql.Tx) error {
		var err error
		if use, err = graderUse(ctx, tx, examID); err != nil {
			return err
		}
		if use.Running > 0 {
			return workspace.ErrGraderBusy
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO deleted_workspace_blobs(hash, manifest)
			SELECT grading_hash, 0 FROM workspace_exams WHERE exam_id = ? AND grading_hash NOT IN ('', ?)`, examID, hash); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE workspace_exams SET document_json = ?, grading_hash = ? WHERE exam_id = ?`, string(encoded), hash, examID)
		return err
	})
	return use, err
}
