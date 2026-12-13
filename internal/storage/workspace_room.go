package storage

import (
	"context"
	"database/sql"
	"errors"

	"exam-platform/internal/workspace"
)

// ContainerOwners says, for every workspace session, what a container made for it belongs to.
func (s Workspaces) ContainerOwners(ctx context.Context) (map[string]workspace.ContainerOwner, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT w.session_id, w.exam_id, e.title, COALESCE(c.name, ''), s.account_number, COALESCE(st.name, ''),
			w.state, s.status IN ('active', 'grace')
		FROM workspace_sessions w
		JOIN sessions s ON s.session_id = w.session_id
		JOIN exams e ON e.exam_id = w.exam_id
		LEFT JOIN classes c ON c.class_id = e.class_id
		LEFT JOIN students st ON st.account_number = s.account_number`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	owners := map[string]workspace.ContainerOwner{}
	for rows.Next() {
		var session string
		var owner workspace.ContainerOwner
		if err := rows.Scan(&session, &owner.ExamID, &owner.ExamTitle, &owner.ClassName, &owner.Account, &owner.Student, &owner.State, &owner.Taking); err != nil {
			return nil, err
		}
		owners[session] = owner
	}
	return owners, rows.Err()
}

// PublishedWorkspaceExam is the published exam when it is a workspace exam, and "" otherwise.
func (s Workspaces) PublishedWorkspaceExam(ctx context.Context) (string, error) {
	var examID string
	err := s.db.QueryRowContext(ctx, `SELECT c.exam_id FROM current_exam c JOIN workspace_exams w ON w.exam_id = c.exam_id`).Scan(&examID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return examID, err
}

// ExamSeats lists the students of the exam's class, each with their session of the exam.
func (s Workspaces) ExamSeats(ctx context.Context, examID string) (workspace.ExamSeats, error) {
	var seats workspace.ExamSeats
	err := s.db.QueryRowContext(ctx, `SELECT e.title, COALESCE(c.name, '') FROM exams e LEFT JOIN classes c ON c.class_id = e.class_id WHERE e.exam_id = ?`, examID).
		Scan(&seats.Title, &seats.ClassName)
	if errors.Is(err, sql.ErrNoRows) {
		return seats, workspace.ErrNotFound
	}
	if err != nil {
		return seats, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(s.session_id, ''), COALESCE(s.status NOT IN ('active', 'grace'), 0)
		FROM exams e
		JOIN class_students cs ON cs.class_id = e.class_id
		LEFT JOIN sessions s ON s.exam_id = e.exam_id AND s.account_number = cs.account_number
		WHERE e.exam_id = ?`, examID)
	if err != nil {
		return seats, err
	}
	defer rows.Close()
	for rows.Next() {
		var seat workspace.Seat
		if err := rows.Scan(&seat.SessionID, &seat.Over); err != nil {
			return seats, err
		}
		seats.Seats = append(seats.Seats, seat)
	}
	return seats, rows.Err()
}
