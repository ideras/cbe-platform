package workspace

import (
	"context"
	"sort"
	"time"

	"exam-platform/internal/runner"
)

// Unused containers: those that hold memory and that the proctor may remove from the dashboard (decision SLOT-6). One rule says which
// they are, for the list the dashboard shows and again for each removal.

// The kinds of an Unused container.
const (
	// UnusedLeftover is a container nothing wants: of an exam that was deleted, or of a workspace the server removed.
	UnusedLeftover = "leftover"
	// UnusedUnstarted failed before its student ever got in: there is no work of theirs in it.
	UnusedUnstarted = "unstarted"
	// UnusedWorked failed after its student had got in: its files are saved as the final submission before it is removed.
	UnusedWorked = "worked"
	// UnusedRetryable failed while its student can still try again: it is listed to say so, and is not removed.
	UnusedRetryable = "retryable"
)

// What became of a container that was to be removed.
const (
	RemovalRemoved = "removed"
	RemovalSaved   = "saved" // removed, after its files were saved
	RemovalKept    = "kept"
)

// removalTimeout is how long one removal may take, the saving of the files included. It goes on when the proctor's program goes away.
const removalTimeout = 2 * time.Minute

// Unused is a failed or left over container that holds memory. A left over one has no student that is known.
type Unused struct {
	Session   string `json:"session"`
	Kind      string `json:"kind"`
	ExamTitle string `json:"exam_title"`
	Account   string `json:"account_number"`
	Student   string `json:"student"`
	MemoryMB  int    `json:"memory_mb"`
}

// Removal is what became of one container; Reason says why one was kept.
type Removal struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
}

// unusedKind says what kind of unused container a session's is, or "" for one that is wanted. A database that knows no workspace at
// all is more likely the wrong one than a server whose exams were all deleted, so nothing is taken for left over then (as
// "cbe-portalctl container prune" does).
func (m *Manager) unusedKind(ctx context.Context, session string, owners map[string]ContainerOwner) (string, error) {
	owner, known := owners[session]
	switch {
	case !known && len(owners) == 0:
		return "", nil
	case !known || owner.State == StateRemoved:
		return UnusedLeftover, nil
	case owner.State != StateFailed:
		return "", nil
	}
	info, err := m.opts.Repo.Session(ctx, session)
	switch {
	case err != nil:
		return "", err
	case !info.Over(m.opts.Now()):
		return UnusedRetryable, nil
	case info.ReadyAt == nil:
		return UnusedUnstarted, nil
	}
	return UnusedWorked, nil
}

// unused lists the failed and the left over containers that hold memory, by exam and account.
func (m *Manager) unused(ctx context.Context, containers []runner.Container, owners map[string]ContainerOwner) ([]Unused, error) {
	out := []Unused{}
	for _, c := range containers {
		if !c.Counted {
			continue
		}
		kind, err := m.unusedKind(ctx, c.Session, owners)
		if err != nil {
			return nil, err
		}
		if kind == "" {
			continue
		}
		owner := owners[c.Session]
		out = append(out, Unused{Session: c.Session, Kind: kind, ExamTitle: owner.ExamTitle, Account: owner.Account, Student: owner.Student, MemoryMB: c.MemoryMB})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.ExamTitle != b.ExamTitle {
			return a.ExamTitle < b.ExamTitle
		}
		if a.Account != b.Account {
			return a.Account < b.Account
		}
		return a.Session < b.Session
	})
	return out, nil
}

// RemoveUnused removes one unused container, with its /work folder. The rule is asked again, under the session's lock: a container that
// is wanted by now is kept. One whose student had worked is removed only once its files are saved as the final submission.
func (m *Manager) RemoveUnused(ctx context.Context, session string) (Removal, error) {
	defer m.lock(session)()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removalTimeout)
	defer cancel()
	log := m.opts.Logger.With("session", session)
	owners, err := m.opts.Repo.ContainerOwners(ctx)
	if err != nil {
		return Removal{}, err
	}
	kind, err := m.unusedKind(ctx, session, owners)
	if err != nil {
		return Removal{}, err
	}
	outcome := RemovalRemoved
	switch kind {
	case "", UnusedRetryable:
		return Removal{Outcome: RemovalKept, Reason: "Its student may still use it."}, nil
	case UnusedWorked:
		if _, err := m.Submit(ctx, session, SubmissionFinal); err != nil {
			log.Error("workspace: the files of a failed workspace could not be saved; its container is kept", "error", err)
			return Removal{Outcome: RemovalKept, Reason: "The server could not copy its files."}, nil
		}
		outcome = RemovalSaved
	}
	if err := m.opts.Runner.Remove(ctx, session); err != nil {
		log.Error("workspace: removing an unused container failed", "error", err)
		return Removal{Outcome: RemovalKept, Reason: "The workspace runner could not remove it."}, nil
	}
	m.stopRecorder(session)
	m.setRetired(session, false)
	if _, known := owners[session]; known {
		if err := m.opts.Repo.SetState(ctx, session, StateRemoved, "", m.opts.Now()); err != nil {
			return Removal{}, err
		}
	}
	log.Info("unused container removed", "kind", kind)
	return Removal{Outcome: outcome}, nil
}

// RemoveUnused removes one unused container, as the proctor asked.
func (s *Service) RemoveUnused(ctx context.Context, session string) (Removal, error) {
	return s.Manager.RemoveUnused(ctx, session)
}
