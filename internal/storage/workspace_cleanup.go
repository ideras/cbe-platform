package storage

import (
	"context"
	"database/sql"

	"exam-platform/internal/workspace"
)

// recordDeletedWorkspace lists what an exam about to be deleted leaves outside the database.
func recordDeletedWorkspace(ctx context.Context, tx *sql.Tx, examID string) error {
	for _, statement := range []string{
		`INSERT OR IGNORE INTO deleted_workspace_sessions(session_id) SELECT session_id FROM workspace_sessions WHERE exam_id = ?1`,
		`INSERT OR IGNORE INTO deleted_workspace_blobs(hash, manifest)
			SELECT manifest_hash, 1 FROM workspace_snapshots WHERE manifest_hash <> '' AND session_id IN (SELECT session_id FROM sessions WHERE exam_id = ?1)
			UNION SELECT manifest_hash, 1 FROM workspace_submissions WHERE manifest_hash <> '' AND session_id IN (SELECT session_id FROM sessions WHERE exam_id = ?1)`,
		`INSERT OR IGNORE INTO deleted_workspace_blobs(hash, manifest)
			SELECT hash, 0 FROM (
				SELECT starter_hash AS hash FROM workspace_exams WHERE exam_id = ?1
				UNION SELECT grading_hash FROM workspace_exams WHERE exam_id = ?1
				UNION SELECT image_hash FROM workspace_exams WHERE exam_id = ?1
				UNION SELECT bundle_hash FROM workspace_image_builds WHERE exam_id = ?1
			) WHERE hash <> ''`,
		`INSERT OR IGNORE INTO deleted_workspace_images(image)
			SELECT DISTINCT 'cbe-exam/' || exam_id || ':' || hash FROM workspace_image_builds WHERE exam_id = ?1 AND state = 'ok' AND hash <> ''`,
	} {
		if _, err := tx.ExecContext(ctx, statement, examID); err != nil {
			return err
		}
	}
	return nil
}

// DeletedSessions lists the sessions of deleted exams whose container and transcripts are still to be removed.
func (w Workspaces) DeletedSessions(ctx context.Context) ([]string, error) {
	return w.texts(ctx, `SELECT session_id FROM deleted_workspace_sessions ORDER BY session_id`)
}

// texts reads the one column of text a query gives.
func (w Workspaces) texts(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := w.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var texts []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		texts = append(texts, text)
	}
	return texts, rows.Err()
}

// ForgetDeletedSession takes a session off that list.
func (w Workspaces) ForgetDeletedSession(ctx context.Context, session string) error {
	_, err := w.db.ExecContext(ctx, `DELETE FROM deleted_workspace_sessions WHERE session_id = ?`, session)
	return err
}

// DeletedBlobs lists the stored files that deleted exams used and that are still to be looked at.
func (w Workspaces) DeletedBlobs(ctx context.Context) ([]workspace.BlobRef, error) {
	return w.blobRefs(ctx, `SELECT hash, manifest FROM deleted_workspace_blobs`)
}

// LiveBlobs lists the stored files that the exams there are still use.
func (w Workspaces) LiveBlobs(ctx context.Context) ([]workspace.BlobRef, error) {
	return w.blobRefs(ctx, `SELECT manifest_hash, 1 FROM workspace_snapshots WHERE manifest_hash <> ''
		UNION SELECT manifest_hash, 1 FROM workspace_submissions WHERE manifest_hash <> ''
		UNION SELECT starter_hash, 0 FROM workspace_exams
		UNION SELECT grading_hash, 0 FROM workspace_exams WHERE grading_hash <> ''
		UNION SELECT image_hash, 0 FROM workspace_exams WHERE image_hash <> ''
		UNION SELECT bundle_hash, 0 FROM workspace_image_builds`)
}

func (w Workspaces) blobRefs(ctx context.Context, query string, args ...any) ([]workspace.BlobRef, error) {
	rows, err := w.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []workspace.BlobRef
	for rows.Next() {
		var ref workspace.BlobRef
		if err := rows.Scan(&ref.Hash, &ref.Manifest); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

// ForgetDeletedBlobs takes files off the list of those to look at.
func (w Workspaces) ForgetDeletedBlobs(ctx context.Context, refs []workspace.BlobRef) error {
	return w.withTx(ctx, func(tx *sql.Tx) error {
		for _, ref := range refs {
			if _, err := tx.ExecContext(ctx, `DELETE FROM deleted_workspace_blobs WHERE hash = ? AND manifest = ?`, ref.Hash, ref.Manifest); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeletedImages lists the images the runner built for deleted exams, which are still to be removed.
func (w Workspaces) DeletedImages(ctx context.Context) ([]string, error) {
	return w.texts(ctx, `SELECT image FROM deleted_workspace_images ORDER BY image`)
}

// ForgetDeletedImage takes an image off that list.
func (w Workspaces) ForgetDeletedImage(ctx context.Context, image string) error {
	_, err := w.db.ExecContext(ctx, `DELETE FROM deleted_workspace_images WHERE image = ?`, image)
	return err
}
