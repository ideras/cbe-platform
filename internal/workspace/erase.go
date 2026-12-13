package workspace

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Erasing a finished exam's student work (decision SLOT-8): the files, saved history and terminal recordings go, and so do the
// containers; the grades and their test output, the events, the screenshots and the exam stay. It cannot be undone.

var (
	// ErrErased says that the files asked for were erased.
	ErrErased = errors.New("workspace: the student work was erased")
	// ErrEraseBlocked says that the exam is published, or a student or a grading is not finished.
	ErrEraseBlocked = errors.New("workspace: the student work cannot be erased yet")
	// ErrEraseChanged says that the students with work are not as many as the proctor confirmed.
	ErrEraseChanged = errors.New("workspace: the students with work are not the ones confirmed")
	// ErrNothingToErase says that no student of the exam has work.
	ErrNothingToErase = errors.New("workspace: there is no student work to erase")
)

// EraseState is what erasing an exam's student work would meet: what stands in the way, what would go, and the grades that
// could not be had afterwards.
type EraseState struct {
	// Published, Working (sessions still active or in grace), Grading (runs waiting or going) and Unsaved (workspaces whose
	// files the server has not saved yet) stand in the way while any of them is set.
	Published bool `json:"published"`
	Working   int  `json:"working"`
	Grading   int  `json:"grading"`
	Unsaved   int  `json:"unsaved"`
	// Students have work; Files are those of each one's latest submission.
	Students   int `json:"students"`
	Files      int `json:"files"`
	Snapshots  int `json:"snapshots"`
	Recordings int `json:"recordings"`
	// Ungraded students submitted and have no finished grading; Unconfirmed have one that was not confirmed.
	Ungraded    int `json:"ungraded"`
	Unconfirmed int `json:"unconfirmed"`
}

// Blocked says whether something stands in the way.
func (s EraseState) Blocked() bool {
	return s.Published || s.Working > 0 || s.Grading > 0 || s.Unsaved > 0
}

// WorkRefs are the stored files of one exam's student work, those anything else uses, and the exam's sessions.
type WorkRefs struct {
	Work, Others []BlobRef
	Sessions     []string
}

// ErasePreview is what the proctor is shown before erasing: Bytes is what the server's disk gets back.
type ErasePreview struct {
	EraseState
	Bytes int64 `json:"bytes"`
}

// Erased is what was done. Pending counts what could not be removed yet; the server keeps trying.
type Erased struct {
	Students int   `json:"students"`
	Bytes    int64 `json:"bytes"`
	Pending  int   `json:"pending"`
}

// ErasePreview reads what erasing the exam's student work would do; ErrNotFound when it is not a workspace exam.
func (s *Service) ErasePreview(ctx context.Context, examID string) (ErasePreview, error) {
	state, err := s.Repo.EraseState(ctx, examID)
	if err != nil {
		return ErasePreview{}, err
	}
	bytes, err := s.Manager.erasableBytes(ctx, examID)
	return ErasePreview{EraseState: state, Bytes: bytes}, err
}

// EraseWork erases the exam's student work. students is the number the proctor confirmed (ErrEraseChanged otherwise), and the
// rules are asked again in the same transaction that records the erasure. What is outside the database goes right after; what
// cannot be removed then stays listed for the supervisor.
func (s *Service) EraseWork(ctx context.Context, examID string, students int) (Erased, error) {
	bytes, err := s.Manager.erasableBytes(ctx, examID)
	if err != nil {
		return Erased{}, err
	}
	if err := s.Repo.EraseWork(ctx, examID, students, s.Manager.opts.Now()); err != nil {
		return Erased{}, err
	}
	// The erasure is recorded: the cleaning goes on though the proctor's request does not.
	ctx = context.WithoutCancel(ctx)
	s.Manager.opts.Logger.Info("student work of an exam erased", "exam", examID, "students", students)
	s.Manager.CleanDeleted(ctx)
	out := Erased{Students: students, Bytes: bytes}
	sessions, err := s.Repo.DeletedSessions(ctx)
	if err != nil {
		return out, err
	}
	blobs, err := s.Repo.DeletedBlobs(ctx)
	out.Pending = len(sessions) + len(blobs)
	return out, err
}

// erasableBytes is what the exam's student work takes on the server's disk: its stored files that nothing else uses, and the
// transcripts of its sessions.
func (m *Manager) erasableBytes(ctx context.Context, examID string) (int64, error) {
	refs, err := m.opts.Repo.WorkRefs(ctx, examID)
	if err != nil {
		return 0, err
	}
	used, err := m.opts.Blobs.all(refs.Others)
	if err != nil {
		return 0, err
	}
	work, err := m.opts.Blobs.all(refs.Work)
	if err != nil {
		return 0, err
	}
	var total int64
	for hash := range work {
		if !used[hash] {
			total += m.opts.Blobs.size(hash)
		}
	}
	for _, session := range refs.Sessions {
		if m.opts.TranscriptDir != "" && filepath.IsLocal(session) {
			total += folderBytes(filepath.Join(m.opts.TranscriptDir, session))
		}
	}
	return total, nil
}

// all is the files the references name, and the references' own.
func (b Blobs) all(refs []BlobRef) (map[string]bool, error) {
	out := map[string]bool{}
	for _, ref := range refs {
		named, err := b.named(ref)
		if err != nil {
			return nil, err
		}
		out[ref.Hash] = true
		for _, hash := range named {
			out[hash] = true
		}
	}
	return out, nil
}

// size is a stored file's size; zero when it is not there.
func (b Blobs) size(hash string) int64 {
	if !b.Has(hash) {
		return 0
	}
	info, err := os.Stat(b.path(hash))
	if err != nil {
		return 0
	}
	return info.Size()
}

// folderBytes is the size of the files under a folder; one that is not there has none.
func folderBytes(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
