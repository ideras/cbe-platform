package workspace

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"time"

	"exam-platform/internal/runner"
)

// Room is how much of the runner's memory budget for students' containers is in use, by what, and how many more workspaces fit
// (decision SLOT-5).
type Room struct {
	// Known is false when the runner could not be asked; Problem says why, and nothing else is filled in.
	Known   bool   `json:"known"`
	Problem string `json:"problem"`
	// BudgetMB is 0 when the runner keeps no budget: there is no limit to tell of.
	BudgetMB    int `json:"budget_mb"`
	CommittedMB int `json:"committed_mb"`
	// MemoryMB is what one workspace of Exam holds (the default when there is no exam), and Free how many more of them fit.
	MemoryMB int `json:"memory_mb"`
	Free     int `json:"free"`
	// Exam is the exam asked about, or else the published one when it is a workspace exam; nil when there is neither.
	Exam *RoomExam `json:"exam"`
	// Working, Failed, Finished and Leftover are the containers that hold memory, by what the database says of them. Finished are
	// those of sessions that are over and not yet retired. Leftover are those nothing wants: of exams that were deleted, and of
	// workspaces the server removed.
	Working  RoomShare `json:"working"`
	Failed   RoomShare `json:"failed"`
	Finished RoomShare `json:"finished"`
	Leftover RoomShare `json:"leftover"`
	// Uses are the exams whose containers hold memory, the ones that hold the most first.
	Uses []RoomUse `json:"uses"`
	// Unused are the failed and the left over containers that hold memory, each with whether the proctor may remove it (SLOT-6).
	Unused []Unused `json:"unused"`
}

// RoomExam is the exam the room is counted for.
type RoomExam struct {
	ExamID    string `json:"exam_id"`
	Title     string `json:"title"`
	ClassName string `json:"class_name"`
	// Needed is how many students of its class may still want a container for it: those who have none and have not finished.
	Needed int `json:"needed"`
}

// RoomShare is a number of containers and the memory they hold.
type RoomShare struct {
	Containers int `json:"containers"`
	MemoryMB   int `json:"memory_mb"`
}

func (s *RoomShare) add(memoryMB int) { s.Containers, s.MemoryMB = s.Containers+1, s.MemoryMB+memoryMB }

// RoomUse is what one exam's containers hold.
type RoomUse struct {
	ExamID    string `json:"exam_id"`
	Title     string `json:"title"`
	ClassName string `json:"class_name"`
	Working   int    `json:"working"`
	Failed    int    `json:"failed"`
	Finished  int    `json:"finished"`
	MemoryMB  int    `json:"memory_mb"`
}

// ContainerOwner is what the database says of the session a container was made for.
type ContainerOwner struct {
	ExamID, ExamTitle, ClassName string
	// Account and Student say whose session it is ("" for a name the database lacks).
	Account, Student string
	// Taking says the student may still be working: their session is open.
	Taking bool
	State  string
}

// ExamSeats are the students of an exam's class, each with the session they have of the exam, if any.
type ExamSeats struct {
	Title, ClassName string
	Seats            []Seat
}

// Seat is one student of the class: SessionID is "" for one who has not logged in, and Over says their session has ended.
type Seat struct {
	SessionID string
	Over      bool
}

// defaultWorkspaceMB is what a workspace holds when no exam says otherwise: the compiler's default (examdoc.DefaultMemoryMB; the
// server does not import that module).
const defaultWorkspaceMB = 1024

// roomTimeout is how long the runner has to list its containers before the room is said to be unknown.
const roomTimeout = 10 * time.Second

// Room says how much room there is for workspaces, for the exam named or, with "", for the published one. A runner that cannot be
// asked is not an error: the answer says that the room is not known.
func (s *Service) Room(ctx context.Context, examID string) (Room, error) {
	exam, memoryMB, err := s.roomExam(ctx, examID)
	if err != nil {
		return Room{}, err
	}
	asking, cancel := context.WithTimeout(ctx, roomTimeout)
	defer cancel()
	listing, err := s.Manager.opts.Runner.List(asking)
	if err != nil {
		s.Manager.opts.Logger.Debug("the runner did not list its containers", "error", err)
		return Room{Problem: roomProblem(err), Uses: []RoomUse{}, Unused: []Unused{}}, nil
	}
	// The database is read after the runner, so that a container made in between is not taken for a leftover.
	owners, err := s.Repo.ContainerOwners(ctx)
	if err != nil {
		return Room{}, err
	}
	room := Room{Known: true, BudgetMB: listing.BudgetMB, CommittedMB: listing.CommittedMB, MemoryMB: memoryMB}
	if listing.BudgetMB > 0 {
		room.Free = max(0, listing.BudgetMB-listing.CommittedMB) / memoryMB
	}
	held := room.count(listing.Containers, owners)
	if room.Unused, err = s.Manager.unused(ctx, listing.Containers, owners); err != nil {
		return Room{}, err
	}
	if exam != "" {
		if room.Exam, err = s.roomNeed(ctx, exam, held); err != nil {
			return Room{}, err
		}
	}
	return room, nil
}

func roomProblem(err error) string {
	var failure *runner.APIError
	if errors.As(err, &failure) && failure.Status == http.StatusMethodNotAllowed {
		return "The workspace runner is of an older release. On the server, \"sudo cbe-portalctl restart\" runs the one installed."
	}
	return "The workspace runner is not answering. On the server, \"sudo cbe-portalctl status\" says why."
}

// roomExam is which exam the room is for, "" for none, and the memory one of its workspaces holds. An exam that was named has to be a
// workspace exam (ErrNotFound).
func (s *Service) roomExam(ctx context.Context, examID string) (string, int, error) {
	if examID == "" {
		published, err := s.Repo.PublishedWorkspaceExam(ctx)
		if err != nil || published == "" {
			return "", defaultWorkspaceMB, err
		}
		examID = published
	}
	record, err := s.Repo.Exam(ctx, examID)
	if err != nil {
		return "", 0, err
	}
	memory := record.Document.Workspace.Resources.MemoryMB
	if memory <= 0 {
		memory = defaultWorkspaceMB
	}
	return examID, memory, nil
}

// count sorts the containers that hold memory by what the database says of each, and returns the sessions that have one.
func (r *Room) count(containers []runner.Container, owners map[string]ContainerOwner) map[string]bool {
	held := map[string]bool{}
	uses := map[string]*RoomUse{}
	for _, c := range containers {
		if !c.Counted {
			continue
		}
		owner, known := owners[c.Session]
		if !known || owner.State == StateRemoved {
			r.Leftover.add(c.MemoryMB)
			continue
		}
		held[c.Session] = true
		use := uses[owner.ExamID]
		if use == nil {
			use = &RoomUse{ExamID: owner.ExamID, Title: owner.ExamTitle, ClassName: owner.ClassName}
			uses[owner.ExamID] = use
		}
		use.MemoryMB += c.MemoryMB
		switch {
		case owner.State == StateFailed:
			use.Failed++
			r.Failed.add(c.MemoryMB)
		case owner.Taking:
			use.Working++
			r.Working.add(c.MemoryMB)
		default:
			use.Finished++
			r.Finished.add(c.MemoryMB)
		}
	}
	r.Uses = make([]RoomUse, 0, len(uses))
	for _, use := range uses {
		r.Uses = append(r.Uses, *use)
	}
	sort.Slice(r.Uses, func(i, j int) bool {
		a, b := r.Uses[i], r.Uses[j]
		return a.MemoryMB > b.MemoryMB || a.MemoryMB == b.MemoryMB && a.ExamID < b.ExamID
	})
	return held
}

// roomNeed counts the students of the exam's class who may still want a container for it.
func (s *Service) roomNeed(ctx context.Context, examID string, held map[string]bool) (*RoomExam, error) {
	seats, err := s.Repo.ExamSeats(ctx, examID)
	if err != nil {
		return nil, err
	}
	exam := &RoomExam{ExamID: examID, Title: seats.Title, ClassName: seats.ClassName}
	for _, seat := range seats.Seats {
		if !seat.Over && !held[seat.SessionID] {
			exam.Needed++
		}
	}
	return exam, nil
}
