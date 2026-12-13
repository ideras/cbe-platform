package storage

import (
	"context"
	"database/sql"
	"time"

	"exam-platform/internal/workspace"
)

// examSessions selects the sessions of the exam that is the first argument.
const examSessions = `(SELECT session_id FROM sessions WHERE exam_id = ?1)`

// rowQueryer is a database or a transaction.
type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// EraseState reads what erasing the exam's student work would meet; ErrNotFound when it is not a workspace exam.
func (w Workspaces) EraseState(ctx context.Context, examID string) (workspace.EraseState, error) {
	return eraseState(ctx, w.db, examID)
}

func eraseState(ctx context.Context, q rowQueryer, examID string) (workspace.EraseState, error) {
	var state workspace.EraseState
	var exists bool
	err := q.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM workspace_exams WHERE exam_id = ?1),
		EXISTS(SELECT 1 FROM current_exam WHERE exam_id = ?1),
		(SELECT count(*) FROM sessions WHERE exam_id = ?1 AND status IN ('active', 'grace')),
		(SELECT count(*) FROM workspace_gradings WHERE state IN ('queued', 'running') AND session_id IN `+examSessions+`),
		(SELECT count(*) FROM workspace_sessions WHERE exam_id = ?1 AND (state IN ('provisioning', 'ready') OR state = 'failed' AND ready_at IS NOT NULL)),
		(SELECT count(*) FROM sessions s WHERE s.exam_id = ?1 AND (
			EXISTS(SELECT 1 FROM workspace_snapshots p WHERE p.session_id = s.session_id AND p.manifest_hash <> '')
			OR EXISTS(SELECT 1 FROM workspace_submissions b WHERE b.session_id = s.session_id AND b.manifest_hash <> '')
			OR EXISTS(SELECT 1 FROM workspace_terminals t WHERE t.session_id = s.session_id))),
		(SELECT COALESCE(sum(files), 0) FROM workspace_submissions WHERE submission_id IN
			(SELECT max(submission_id) FROM workspace_submissions WHERE manifest_hash <> '' AND session_id IN `+examSessions+` GROUP BY session_id)),
		(SELECT count(*) FROM workspace_snapshots WHERE manifest_hash <> '' AND session_id IN `+examSessions+`),
		(SELECT count(*) FROM workspace_terminals WHERE session_id IN `+examSessions+`),
		(SELECT count(DISTINCT session_id) FROM workspace_submissions b WHERE b.manifest_hash <> '' AND b.session_id IN `+examSessions+`
			AND NOT EXISTS(SELECT 1 FROM workspace_gradings g WHERE g.session_id = b.session_id AND g.state = 'done')),
		(SELECT count(DISTINCT session_id) FROM workspace_submissions b WHERE b.manifest_hash <> '' AND b.session_id IN `+examSessions+`
			AND EXISTS(SELECT 1 FROM workspace_gradings g WHERE g.session_id = b.session_id AND g.state = 'done')
			AND NOT EXISTS(SELECT 1 FROM workspace_gradings g WHERE g.session_id = b.session_id AND g.confirmed_at IS NOT NULL))`, examID).
		Scan(&exists, &state.Published, &state.Working, &state.Grading, &state.Unsaved, &state.Students, &state.Files, &state.Snapshots, &state.Recordings, &state.Ungraded, &state.Unconfirmed)
	if err == nil && !exists {
		err = workspace.ErrNotFound
	}
	return state, err
}

// EraseWork takes the exam's student work out of the database and lists what is outside it to be removed, in one transaction.
// The containers, transcripts and stored files are listed where those of deleted exams are.
func (w Workspaces) EraseWork(ctx context.Context, examID string, students int, now time.Time) error {
	return w.withTx(ctx, func(tx *sql.Tx) error {
		state, err := eraseState(ctx, tx, examID)
		switch {
		case err != nil:
			return err
		case state.Blocked():
			return workspace.ErrEraseBlocked
		case state.Students != students:
			return workspace.ErrEraseChanged
		case students == 0:
			return workspace.ErrNothingToErase
		}
		for _, statement := range []string{
			`INSERT OR IGNORE INTO deleted_workspace_sessions(session_id) SELECT session_id FROM workspace_sessions WHERE exam_id = ?1`,
			`INSERT OR IGNORE INTO deleted_workspace_blobs(hash, manifest)
				SELECT manifest_hash, 1 FROM workspace_snapshots WHERE manifest_hash <> '' AND session_id IN ` + examSessions + `
				UNION SELECT manifest_hash, 1 FROM workspace_submissions WHERE manifest_hash <> '' AND session_id IN ` + examSessions,
			// A grading hangs from its submission, and a submission from its snapshot: those two stay, with nothing to read.
			`UPDATE workspace_submissions SET manifest_hash = '' WHERE session_id IN ` + examSessions,
			`DELETE FROM workspace_snapshots WHERE session_id IN ` + examSessions + `
				AND snapshot_id NOT IN (SELECT snapshot_id FROM workspace_submissions)`,
			`UPDATE workspace_snapshots SET manifest_hash = '' WHERE session_id IN ` + examSessions,
			`DELETE FROM workspace_terminals WHERE session_id IN ` + examSessions,
		} {
			if _, err := tx.ExecContext(ctx, statement, examID); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE workspace_sessions SET erased_at = ?, state = CASE state WHEN 'frozen' THEN 'removed' ELSE state END
			WHERE exam_id = ?`, timestamp(now), examID)
		return err
	})
}

// WorkRefs lists the stored files of the exam's student work, those that anything else uses, and the exam's sessions.
func (w Workspaces) WorkRefs(ctx context.Context, examID string) (workspace.WorkRefs, error) {
	var out workspace.WorkRefs
	var err error
	if out.Work, err = w.blobRefs(ctx, `SELECT manifest_hash, 1 FROM workspace_snapshots WHERE manifest_hash <> '' AND session_id IN `+examSessions+`
		UNION SELECT manifest_hash, 1 FROM workspace_submissions WHERE manifest_hash <> '' AND session_id IN `+examSessions, examID); err != nil {
		return out, err
	}
	if out.Others, err = w.blobRefs(ctx, `SELECT manifest_hash, 1 FROM workspace_snapshots WHERE manifest_hash <> '' AND session_id NOT IN `+examSessions+`
		UNION SELECT manifest_hash, 1 FROM workspace_submissions WHERE manifest_hash <> '' AND session_id NOT IN `+examSessions+`
		UNION SELECT starter_hash, 0 FROM workspace_exams
		UNION SELECT grading_hash, 0 FROM workspace_exams WHERE grading_hash <> ''
		UNION SELECT image_hash, 0 FROM workspace_exams WHERE image_hash <> ''
		UNION SELECT bundle_hash, 0 FROM workspace_image_builds`, examID); err != nil {
		return out, err
	}
	out.Sessions, err = w.texts(ctx, `SELECT session_id FROM sessions WHERE exam_id = ?1`, examID)
	return out, err
}
