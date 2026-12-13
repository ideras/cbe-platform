package workspace

import (
	"context"
	"io"
	"net/http"
	"time"
)

// Service is what the HTTP layer uses: the importer and the manager together.
type Service struct {
	Manager  *Manager
	Importer *Importer
	Repo     Repository
	// Grader runs the gradings of the exam's hidden tests (Phase 6).
	Grader *Grader
	// Images builds the exams' own images (Phase 7).
	Images *ImageBuilder
}

// OnLogin is called when a student has logged in.
func (s *Service) OnLogin(session string) { s.Manager.OnLogin(session) }

// Serve is the student's WebSocket.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, session string) {
	s.Manager.Serve(w, r, session)
}

// Import stores a package as a new exam of the class.
func (s *Service) Import(ctx context.Context, classID string, document, starter, grading, image []byte) (string, error) {
	return s.Importer.Import(ctx, classID, document, starter, grading, image)
}

// StudentView is what a student's application reads before it opens the workspace: the instructions, the TODO list with what is
// ticked, and what the workspace allows. It holds nothing the student must not have (no image, no limits, no commands, no grading).
type StudentView struct {
	Kind      string          `json:"kind"`
	ExamID    string          `json:"exam_id"`
	Title     string          `json:"title"`
	Terminal  bool            `json:"terminal"`
	CanRun    bool            `json:"can_run"`
	CanCheck  bool            `json:"can_check"`
	Content   Content         `json:"content"`
	Done      map[string]bool `json:"done"`
	Status    ClientStatus    `json:"status"`
	SessionID string          `json:"session_id"`
}

// Student describes a session's workspace to its student.
func (s *Service) Student(ctx context.Context, session string) (StudentView, error) {
	info, err := s.Repo.Session(ctx, session)
	if err != nil {
		return StudentView{}, err
	}
	if info.LockedAt != nil {
		return StudentView{}, ErrLocked
	}
	exam, err := s.Repo.Exam(ctx, info.ExamID)
	if err != nil {
		return StudentView{}, err
	}
	done := map[string]bool{}
	if info.State != StateNew {
		if done, err = s.Repo.Todo(ctx, session); err != nil {
			return StudentView{}, err
		}
	}
	status, err := s.Manager.Status(ctx, session)
	if err != nil {
		return StudentView{}, err
	}
	w := exam.Document.Workspace
	return StudentView{Kind: "workspace", ExamID: exam.ExamID, Title: exam.Title, Terminal: w.Terminal, CanRun: w.Run != "", CanCheck: w.Check != "",
		Content: exam.Document.Content, Done: done, Status: status, SessionID: session}, nil
}

// AdminSession is what a proctor reads about one student's workspace.
type AdminSession struct {
	SessionID      string            `json:"session_id"`
	ExamID         string            `json:"exam_id"`
	State          string            `json:"state"`
	AgentRestarts  int               `json:"agent_restarts"`
	LastSnapshotAt *time.Time        `json:"last_snapshot_at,omitempty"`
	Failure        string            `json:"failure,omitempty"`
	Snapshots      []AdminSnap       `json:"snapshots"`
	Submissions    []AdminSubmission `json:"submissions"`
	Terminals      []AdminTerminal   `json:"terminals"`
	Done           map[string]bool   `json:"done"`
	// ErasedAt is when the files, saved history and recordings were erased; what was erased is in none of the lists above.
	ErasedAt *time.Time `json:"erased_at,omitempty"`
}

// AdminSubmission is a row of a student's submission list; Final says it was made at the end of the exam.
type AdminSubmission struct {
	ID         int64     `json:"id"`
	SnapshotID int64     `json:"snapshot"`
	Final      bool      `json:"final"`
	At         time.Time `json:"submitted_at"`
	Files      int       `json:"files"`
	Bytes      int64     `json:"bytes"`
}

// AdminTerminal is a row of a student's transcript list.
type AdminTerminal struct {
	ID        int64      `json:"id"`
	Kind      string     `json:"kind"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	ExitCode  *int       `json:"exit_code,omitempty"`
	Bytes     int64      `json:"bytes"`
	Truncated bool       `json:"truncated,omitempty"`
}

// AdminSnap is a row of a student's snapshot list.
type AdminSnap struct {
	ID     int64     `json:"id"`
	Reason string    `json:"reason"`
	At     time.Time `json:"taken_at"`
	Files  int       `json:"files"`
	Bytes  int64     `json:"bytes"`
	Hash   string    `json:"manifest"`
}

// Admin describes one session's workspace to a proctor.
func (s *Service) Admin(ctx context.Context, session string) (AdminSession, error) {
	info, err := s.Repo.Session(ctx, session)
	if err != nil {
		return AdminSession{}, err
	}
	snapshots, err := s.Repo.Snapshots(ctx, session)
	if err != nil {
		return AdminSession{}, err
	}
	out := AdminSession{SessionID: session, ExamID: info.ExamID, State: info.State, AgentRestarts: info.AgentRestarts, LastSnapshotAt: info.LastSnapshotAt, Failure: info.Failure, Snapshots: []AdminSnap{}, Submissions: []AdminSubmission{}, Terminals: []AdminTerminal{}, Done: map[string]bool{}}
	out.ErasedAt = info.ErasedAt
	for _, snap := range snapshots {
		if snap.ManifestHash == "" {
			continue
		}
		out.Snapshots = append(out.Snapshots, AdminSnap{ID: snap.ID, Reason: snap.Reason, At: snap.TakenAt, Files: snap.Files, Bytes: snap.Bytes, Hash: snap.ManifestHash})
	}
	submissions, err := s.Repo.Submissions(ctx, session)
	if err != nil {
		return AdminSession{}, err
	}
	for _, item := range submissions {
		if item.ManifestHash == "" {
			continue
		}
		out.Submissions = append(out.Submissions, AdminSubmission{ID: item.ID, SnapshotID: item.SnapshotID, Final: item.Kind == SubmissionFinal, At: item.SubmittedAt, Files: item.Files, Bytes: item.Bytes})
	}
	terminals, err := s.Repo.Terminals(ctx, session)
	if err != nil {
		return AdminSession{}, err
	}
	for _, item := range terminals {
		out.Terminals = append(out.Terminals, AdminTerminal{ID: item.ID, Kind: item.Kind, StartedAt: item.StartedAt, EndedAt: item.EndedAt, ExitCode: item.ExitCode, Bytes: item.Bytes, Truncated: item.Truncated})
	}
	if info.State != StateNew {
		if out.Done, err = s.Repo.Todo(ctx, session); err != nil {
			return AdminSession{}, err
		}
	}
	return out, nil
}

// SnapshotTar writes a snapshot as a tar archive.
func (s *Service) SnapshotTar(ctx context.Context, id int64, w io.Writer) error {
	return s.Manager.Snapshots.WriteTar(ctx, id, w)
}

// StartImageBuild queues a build of an exam's own image (Phase 7). ErrNoImage when the exam has no image folder, ErrBuildBusy when a build of it
// is waiting or going.
func (s *Service) StartImageBuild(ctx context.Context, examID string, rebuild bool) (ImageView, error) {
	if _, err := s.Images.Start(ctx, examID, rebuild); err != nil {
		return ImageView{}, err
	}
	return s.Images.View(ctx, examID, false, 0)
}

// ImageView is the state of an exam's own image with its builds, and the log of the latest build when withLog; the log of a build that is going is
// read from the offset logFrom.
func (s *Service) ImageView(ctx context.Context, examID string, withLog bool, logFrom int64) (ImageView, error) {
	return s.Images.View(ctx, examID, withLog, logFrom)
}

// ImageBuildLog is one build with its log.
func (s *Service) ImageBuildLog(ctx context.Context, examID string, id int64) (ImageBuildView, error) {
	record, err := s.Repo.ImageBuild(ctx, id)
	if err != nil {
		return ImageBuildView{}, err
	}
	if record.ExamID != examID {
		return ImageBuildView{}, ErrNotFound
	}
	return buildView(record, true), nil
}

// ImageStates gives every workspace exam's TODO count and the state of its own image, by exam, for the exam list.
func (s *Service) ImageStates(ctx context.Context) (map[string]ExamImage, error) {
	return s.Images.States(ctx)
}

// CheckPublishable is the gate the publisher asks: nil, or *PublishBlocked saying why the exam's image stops it.
func (s *Service) CheckPublishable(ctx context.Context, examID string) error {
	return s.Images.CheckPublishable(ctx, examID)
}
