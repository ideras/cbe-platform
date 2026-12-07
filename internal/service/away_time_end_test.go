package service_test

import (
	"strconv"
	"testing"
	"time"

	"exam-platform/internal/domain"
)

// The time the proctor sees a student away from the exam window is counted no further than the end of the exam: the submission,
// or the end of the grace period.
func TestTheAwayTimeStopsAtTheEndOfTheExam(t *testing.T) {
	t.Run("the submission", func(t *testing.T) {
		f := newFixture(t, 0)
		login := f.login(t, "0012")
		heartbeat(t, f, login.Token)
		clientEvent(t, f, login.Token, "focus_lost")
		f.clock.Set(epoch.Add(10 * time.Second))
		if _, err := f.sessions.Submit(t.Context(), login.Token, domain.Answers{}); err != nil {
			t.Fatal(err)
		}
		f.clock.Set(epoch.Add(20 * time.Second))
		view := proctorList(t, f).Sessions[0]
		if view.LastKnownUnfocusedMillis == nil || *view.LastKnownUnfocusedMillis != 10000 {
			t.Fatalf("away for %s ms, want 10000 (until the submission)", millis(view.LastKnownUnfocusedMillis))
		}
	})
	t.Run("the end of the grace period", func(t *testing.T) {
		f := newFixture(t, 0)
		login := f.login(t, "0012")
		grace := f.storedSession(t, login.Token).GraceUntil
		heartbeat(t, f, login.Token)
		clientEvent(t, f, login.Token, "focus_lost")
		// Heard from throughout, so the network does not cut the count first.
		for at := 25 * time.Second; epoch.Add(at).Before(grace); at += 25 * time.Second {
			f.clock.Set(epoch.Add(at))
			heartbeat(t, f, login.Token)
		}
		f.clock.Set(grace.Add(5 * time.Second))
		view := proctorList(t, f).Sessions[0]
		want := grace.Sub(epoch).Milliseconds()
		if view.LastKnownUnfocusedMillis == nil || *view.LastKnownUnfocusedMillis != want {
			t.Fatalf("away for %s ms, want %d (until the end of the grace period)", millis(view.LastKnownUnfocusedMillis), want)
		}
	})
}

// millis shows a count the proctor's view may leave out.
func millis(n *int64) string {
	if n == nil {
		return "no count"
	}
	return strconv.FormatInt(*n, 10)
}
