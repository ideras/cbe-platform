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
	// Taking says the student may still be working: their session is open (active, or in its grace period).
	Taking bool
	// State is the workspace state of the session: new, provisioning, ready, frozen, removed or failed.
	State string
}

// KnownWorkspaceSessions reads the workspace sessions of the database at path, changing nothing: it does not apply migrations, make a
// backup or take a write lock, so it can run beside the exam server, and on a database of any version that has workspace sessions.
func KnownWorkspaceSessions(ctx context.Context, path string) (map[string]KnownSession, error) {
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
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT w.session_id, w.exam_id, e.title, w.state,
			s.status IN ('active', 'grace')
		FROM workspace_sessions w
		JOIN sessions s ON s.session_id = w.session_id
		JOIN exams e ON e.exam_id = w.exam_id`)
	if err != nil {
		return nil, fmt.Errorf("read the workspace sessions of %s: %w", path, err)
	}
	defer rows.Close()
	known := map[string]KnownSession{}
	for rows.Next() {
		var id string
		var session KnownSession
		if err := rows.Scan(&id, &session.ExamID, &session.ExamTitle, &session.State, &session.Taking); err != nil {
			return nil, err
		}
		known[id] = session
	}
	return known, rows.Err()
}
