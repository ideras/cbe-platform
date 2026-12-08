package client

import (
	"strings"
	"testing"
	"time"
)

// What the application shows when the exam it loads is already over, or locked: the questions are loaded either way.
func TestAnExamAlreadyOverOrLockedWhenItLoadsShowsSo(t *testing.T) {
	for name, c := range map[string]struct {
		workspace bool
		state     string
		locked    bool
		want      string
	}{
		"a question exam already submitted":       {state: "submitted", want: "complete"},
		"a question exam already force-submitted": {state: "force_submitted", want: "complete"},
		"a workspace exam already submitted":      {workspace: true, state: "submitted", want: "complete"},
		"a workspace exam locked":                 {workspace: true, state: "active", locked: true, want: "locked"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.status.State = c.state
			if c.state != "active" {
				f.status.SecondsRemaining = 0 // as the server reports a session that is over
			}
			if c.locked {
				f.status.Locked = &Lock{Since: time.Now(), Reason: "away"}
			}
			var s *Service
			if c.workspace {
				f.emptyExam = true
				f.workspace = newFakeWorkspace(t)
				s = workspaceClient(t, f, &recorder{})
			} else {
				s = newClient(t, f, nil)
			}
			view := loginClient(t, s, f)
			if view.Phase != c.want || view.Exam == nil {
				t.Fatalf("phase %q, exam %v; want %q with the exam loaded", view.Phase, view.Exam, c.want)
			}
			if c.workspace != (view.Workspace != nil) {
				t.Errorf("workspace = %+v", view.Workspace)
			}
		})
	}
}

// The server locked the exam after the application asked for the status, so the status does not say so but the exam is
// refused as locked: the lock screen is shown until the next status says since when and why.
func TestAnExamLockedBetweenItsTwoRequestsShowsTheLockScreen(t *testing.T) {
	f := newFixture(t)
	f.examCode = 423
	s := newClient(t, f, nil)
	before := time.Now()
	view := loginClient(t, s, f)
	if view.Phase != "locked" || view.Locked == nil || view.Locked.Since.Before(before) || view.Exam != nil {
		t.Fatalf("phase %q, locked %+v, exam %v", view.Phase, view.Locked, view.Exam)
	}
}

func TestAnExamWhoseAnswersCannotBeToldApartIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		content Content
		want    string
	}{
		"an answer field without a name": {Content{Exercises: []Exercise{{ID: "1", Slots: []Slot{{ID: "", Kind: "text"}}}}}, "identity is invalid"},
		"two answer fields of one name": {Content{Exercises: []Exercise{
			{ID: "1", Slots: []Slot{{ID: "q1", Kind: "text"}}},
			{ID: "2", Items: []Item{{ID: "2a", Slots: []Slot{{ID: "q1", Kind: "code"}}}}},
		}}, "identity is duplicated"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.content = &c.content
			s := newClient(t, f, nil)
			view, err := s.Login(t.Context(), f.server.URL, " 00123 ", f.pin)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to say %q", err, c.want)
			}
			if view.Phase != "loading" || view.Exam != nil {
				t.Errorf("phase %q, exam %v: the exam was taken", view.Phase, view.Exam)
			}
		})
	}
}

func TestASavedVersionThatMakesNoSenseIsRefused(t *testing.T) {
	for name, saved := range map[string]*Saved{
		"no sequence": {Sequence: 0, SavedAt: time.Now()},
		"no time":     {Sequence: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.saved = saved
			s := newClient(t, f, nil)
			if _, err := s.Login(t.Context(), f.server.URL, " 00123 ", f.pin); err == nil || !strings.Contains(err.Error(), "Saved version metadata is invalid") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestALoginWithoutWhatItNeedsIsRefusedBeforeAskingTheServer(t *testing.T) {
	f := newFixture(t)
	s := newClient(t, f, nil)
	for name, c := range map[string]struct{ server, account, pin, want string }{
		"a server that is not a web address": {"ftp://example.org", "00123", f.pin, ""},
		"a blank account":                    {f.server.URL, "  ", f.pin, "required"},
		"a blank PIN":                        {f.server.URL, "00123", " ", "required"},
		"an account that is not text":        {f.server.URL, "00\xff123", f.pin, "required"},
		"a PIN that is not text":             {f.server.URL, "00123", "\xff", "required"},
	} {
		if _, err := s.Login(t.Context(), c.server, c.account, c.pin); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.mu.Lock()
	logins := f.logins
	f.mu.Unlock()
	if logins != 0 {
		t.Errorf("%d logins reached the server", logins)
	}
}

// A login reply without a token is no session: the student is told to log in again, which resumes the session if the server
// started one.
func TestALoginReplyWithoutASessionIsRefused(t *testing.T) {
	f := newFixture(t)
	f.token = ""
	s := newClient(t, f, nil)
	view, err := s.Login(t.Context(), f.server.URL, " 00123 ", f.pin)
	if err == nil || !strings.Contains(err.Error(), "Login response is invalid") {
		t.Fatalf("err = %v", err)
	}
	if view.Phase != "" {
		t.Errorf("phase %q", view.Phase)
	}
	if after := s.Snapshot(); after.Phase != "login" {
		t.Errorf("the service is in phase %q, want login", after.Phase)
	}
}
