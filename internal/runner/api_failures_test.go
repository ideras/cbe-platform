package runner

import (
	"context"
	"errors"
	"testing"
)

// A call about a session the runner does not have is answered 404, and one about a name that is not an ID 400; status says the
// container is missing, and an exam with no container has no stats.
func TestCallsAboutASessionThatIsNotThere(t *testing.T) {
	r := newRig(t)
	client := r.api(t)
	ctx := context.Background()
	calls := map[string]func() error{
		"start":   func() error { _, err := client.Start(ctx, "nobody"); return err },
		"pause":   func() error { _, err := client.Pause(ctx, "nobody"); return err },
		"unpause": func() error { _, err := client.Unpause(ctx, "nobody"); return err },
		"stop":    func() error { _, err := client.Stop(ctx, "nobody"); return err },
		"stats":   func() error { _, err := client.Stats(ctx, "nobody"); return err },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := client.Remove(ctx, "not.an.id"); !errors.Is(err, ErrBadRequest) {
		t.Errorf("remove: %v", err)
	}
	if _, err := client.Status(ctx, "not.an.id"); !errors.Is(err, ErrBadRequest) {
		t.Errorf("status: %v", err)
	}
	if status, err := client.Status(ctx, "nobody"); err != nil || status.State != StateMissing {
		t.Errorf("the status of a session with no container: %+v %v", status, err)
	}
	if stats, err := client.ExamStats(ctx, "exam1"); err != nil || len(stats) != 0 {
		t.Errorf("the stats of an exam with no container: %v %v", stats, err)
	}
}
