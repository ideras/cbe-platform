package runner

import (
	"context"
	"os"
	"strings"
	"time"
)

// Container is one line of container.list: a container of a student's workspace, or a note of the runner's whose container is gone
// (State "missing"; its /work folder may still be there).
type Container struct {
	Session  string `json:"session"`
	Exam     string `json:"exam,omitempty"`
	State    string `json:"state"`
	Image    string `json:"image,omitempty"`
	MemoryMB int    `json:"memory_mb"`
	// Counted says that the container holds part of the memory budget now.
	Counted   bool      `json:"counted"`
	Retired   bool      `json:"retired,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`
}

// Listing is container.list: the containers, and the memory budget they are counted against (0: there is none).
type Listing struct {
	Containers  []Container `json:"containers"`
	BudgetMB    int         `json:"budget_mb"`
	CommittedMB int         `json:"committed_mb"`
}

// List is container.list. It changes nothing.
func (s *Service) List(ctx context.Context) (Listing, error) {
	found, err := s.rt.List(ctx, LabelManaged, "1")
	if err != nil {
		return Listing{}, err
	}
	listing := Listing{Containers: []Container{}, BudgetMB: s.budgetMB}
	seen := map[string]bool{}
	for _, c := range found {
		session := c.Labels[LabelSession]
		m, noted := s.readMeta(session)
		memory, counted := s.holdsMB(c.State, m, noted == nil)
		listing.CommittedMB += memory
		if !ValidID(session) {
			continue
		}
		seen[session] = true
		line := Container{Session: session, Exam: c.Labels[LabelExam], State: c.State, Image: c.Labels[LabelImage], MemoryMB: m.Resources.MemoryMB, Counted: counted}
		if noted == nil {
			line.Retired, line.CreatedAt = m.Retired, m.CreatedAt
		}
		listing.Containers = append(listing.Containers, line)
	}
	return listing, s.addNotesWithoutContainer(&listing, seen)
}

// addNotesWithoutContainer lists the runner's notes whose container is not there any more (one removed by hand, say): the note and the
// /work folder are all that is left of it.
func (s *Service) addNotesWithoutContainer(listing *Listing, seen map[string]bool) error {
	entries, err := os.ReadDir(s.cfg.StateRoot)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		session, isNote := strings.CutSuffix(entry.Name(), ".json")
		if !isNote || seen[session] || !ValidID(session) {
			continue
		}
		m, err := s.readMeta(session)
		if err != nil {
			continue
		}
		listing.Containers = append(listing.Containers, Container{Session: session, Exam: m.Exam, State: StateMissing, Image: m.Image, MemoryMB: m.Resources.MemoryMB, Retired: m.Retired, CreatedAt: m.CreatedAt})
	}
	return nil
}
