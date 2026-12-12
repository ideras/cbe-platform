package storage

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
)

// KnownSession is what the database says of a workspace session, for the command that looks at the runner's containers.
type KnownSession struct {
	ExamID    string
	ExamTitle string
	// Account and Student say whose session it is: the account number and the name of the class list ("" for a name the database lacks).
	Account string
	Student string
	// Taking says the student may still be working: their session is open (active, or in its grace period).
	Taking bool
	// State is the workspace state of the session: new, provisioning, ready, frozen, removed or failed.
	State string
}

// KnownWorkspaceSessions reads the workspace sessions of the database at path, changing nothing: it does not apply migrations, make a
// backup or take a write lock, so it can run beside the exam server, and on a database of any version that has workspace sessions.
func KnownWorkspaceSessions(ctx context.Context, path string) (map[string]KnownSession, error) {
	db, err := openReadOnly(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	// The student is a LEFT JOIN: a session left out of this answer would have its container taken for a leftover.
	rows, err := db.QueryContext(ctx, `SELECT w.session_id, w.exam_id, e.title, s.account_number, COALESCE(st.name, ''), w.state,
			s.status IN ('active', 'grace')
		FROM workspace_sessions w
		JOIN sessions s ON s.session_id = w.session_id
		JOIN exams e ON e.exam_id = w.exam_id
		LEFT JOIN students st ON st.account_number = s.account_number`)
	if err != nil {
		return nil, fmt.Errorf("read the workspace sessions of %s: %w", path, err)
	}
	defer rows.Close()
	known := map[string]KnownSession{}
	for rows.Next() {
		var id string
		var session KnownSession
		if err := rows.Scan(&id, &session.ExamID, &session.ExamTitle, &session.Account, &session.Student, &session.State, &session.Taking); err != nil {
			return nil, err
		}
		known[id] = session
	}
	return known, rows.Err()
}

// openReadOnly opens the database at path so that nothing can be written to it.
func openReadOnly(path string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: sqliteURLPath(filepath.ToSlash(absolute))}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "query_only(1)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	return db, nil
}

// KnownImages is what the database says of the images the runner built for exams.
type KnownImages struct {
	// Current is the build each exam's containers are made from now, by exam: the latest good build of its image bundle ("" for an exam
	// with no image of its own). An exam that is not here does not exist.
	Current map[string]string
	// Building says that an image is being built, or is waiting to be.
	Building bool
}

// KnownExamImages reads which exams there are and which build of each is the current one, changing nothing (as KnownWorkspaceSessions).
func KnownExamImages(ctx context.Context, path string) (KnownImages, error) {
	db, err := openReadOnly(path)
	if err != nil {
		return KnownImages{}, err
	}
	defer db.Close()
	known := KnownImages{Current: map[string]string{}}
	rows, err := db.QueryContext(ctx, `SELECT e.exam_id, COALESCE((SELECT b.hash FROM workspace_image_builds b
			WHERE b.exam_id = e.exam_id AND b.bundle_hash = w.image_hash AND b.state = 'ok' ORDER BY b.build_id DESC LIMIT 1), '')
		FROM exams e LEFT JOIN workspace_exams w ON w.exam_id = e.exam_id`)
	if err != nil {
		return KnownImages{}, fmt.Errorf("read the exams of %s: %w", path, err)
	}
	defer rows.Close()
	for rows.Next() {
		var exam, hash string
		if err := rows.Scan(&exam, &hash); err != nil {
			return KnownImages{}, err
		}
		known.Current[exam] = hash
	}
	if err := rows.Err(); err != nil {
		return KnownImages{}, err
	}
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_image_builds WHERE state IN ('queued', 'running'))`).Scan(&known.Building)
	return known, err
}
