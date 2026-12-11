package runner

import (
	"context"
	"testing"
)

// startSessions makes, seeds and starts a container for each session.
func (r *rig) startSessions(t *testing.T, sessions ...string) {
	t.Helper()
	ctx := context.Background()
	for _, session := range sessions {
		if _, err := r.svc.Create(ctx, r.request(session)); err != nil {
			t.Fatalf("%s: %v", session, err)
		}
		if _, err := r.svc.Seed(ctx, session, tarOf(t, nil, nil)); err != nil {
			t.Fatalf("seed %s: %v", session, err)
		}
		if _, err := r.svc.Start(ctx, session); err != nil {
			t.Fatalf("start %s: %v", session, err)
		}
	}
}

func TestTheListShowsWhatHoldsTheBudgetAndNotesWhoseContainerWasRemovedByHand(t *testing.T) {
	r := newRig(t)
	r.svc.budgetMB = 4096
	ctx := context.Background()
	r.startSessions(t, "s1", "s2", "s3")
	client := r.api(t)
	if _, err := client.Retire(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	// Somebody removed the container of s3 with the runtime's own command: its note stays.
	r.rt.mu.Lock()
	delete(r.rt.containers, ContainerName("exam1", "s3"))
	r.rt.mu.Unlock()

	listing, err := client.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Container{}
	for _, c := range listing.Containers {
		got[c.Session] = c
	}
	if len(got) != 3 {
		t.Fatalf("the list has %d lines: %+v", len(got), listing.Containers)
	}
	if c := got["s1"]; c.State != StateExited || c.Counted || !c.Retired || c.Exam != "exam1" {
		t.Errorf("a retired container = %+v", c)
	}
	if c := got["s2"]; c.State != StateRunning || !c.Counted || c.MemoryMB == 0 {
		t.Errorf("a running container = %+v", c)
	}
	if c := got["s3"]; c.State != StateMissing || c.Counted || c.Exam != "exam1" {
		t.Errorf("a note with no container = %+v", c)
	}
	if want := got["s2"].MemoryMB; listing.CommittedMB != want || listing.BudgetMB != 4096 {
		t.Errorf("the budget = %d of %d, want %d of 4096", listing.CommittedMB, listing.BudgetMB, want)
	}
	// What the list says is committed is what the runner refuses new containers with.
	if committed, err := r.svc.committedMB(ctx); err != nil || committed != listing.CommittedMB {
		t.Errorf("committedMB = %d, %v; the list says %d", committed, err, listing.CommittedMB)
	}
	if err := r.svc.Remove(ctx, "s3"); err != nil {
		t.Fatal(err)
	}
	if after, _ := client.List(ctx); len(after.Containers) != 2 {
		t.Errorf("removing the note left %+v", after.Containers)
	}
}
