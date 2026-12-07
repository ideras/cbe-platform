package service_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"exam-platform/internal/domain"
	"exam-platform/internal/service"
)

func TestAnExamsTimesAndSlotLinesAreRefusedWithWhatIsWrong(t *testing.T) {
	f := newFixture(t, 0)
	exams := service.NewExams(f.store, f.clock, f.sessions)
	maxSeconds := int64(math.MaxInt64 / int64(time.Second))
	half := maxSeconds/2 + 1
	for name, c := range map[string]struct {
		mutate func(*service.CreateExamInput)
		want   string
	}{
		"a grace no clock can hold": {func(i *service.CreateExamInput) { g := maxSeconds + 1; i.GraceSeconds = &g }, "grace_seconds is too large"},
		"a duration and grace that overflow together": {func(i *service.CreateExamInput) {
			i.DurationSeconds = half
			i.GraceSeconds = &half
		}, "duration_seconds plus grace_seconds is too large"},
		"a text answer with too many lines":      {func(i *service.CreateExamInput) { i.Content.Exercises[0].Slots[0].Lines = 101 }, "lines must be between 0 and 100"},
		"a text answer with fewer than no lines": {func(i *service.CreateExamInput) { i.Content.Exercises[0].Slots[0].Lines = -1 }, "lines must be between 0 and 100"},
	} {
		input := service.CreateExamInput{Title: "Final", PIN: "p", DurationSeconds: 60, Content: examContent([]string{"q1"})}
		c.mutate(&input)
		_, err := exams.Create(t.Context(), testClassID, input)
		var invalid *service.ValidationError
		if !errors.As(err, &invalid) || !strings.Contains(strings.Join(invalid.Problems, "\n"), c.want) {
			t.Errorf("%s: create = %v, want a problem saying %q", name, err, c.want)
		}
	}
	slot := domain.Slot{ID: "q1", Kind: domain.TextSlot, Lines: 100}
	input := service.CreateExamInput{Title: "Final", PIN: "p", DurationSeconds: 60, Content: examContent([]string{"q1"})}
	input.Content.Exercises[0].Slots[0] = slot
	if _, err := exams.Create(t.Context(), testClassID, input); err != nil {
		t.Fatalf("a text answer of 100 lines: %v", err)
	}
}

func TestASubmissionThatDoesNotAddUpIsNotShownToTheProctor(t *testing.T) {
	for name, tamper := range map[string]string{
		"its final answers are another session's": `UPDATE sessions SET final_version_id = (SELECT final_version_id FROM sessions WHERE session_id = ?2) WHERE session_id = ?1`,
		"it has no record of how it ended":        `DELETE FROM event_log WHERE session_id = ?1 AND event_type = 'submitted'`,
	} {
		t.Run(name, func(t *testing.T) {
			f := answerFixture(t)
			mine, other := f.login(t, "0012"), f.login(t, "0034")
			for _, login := range []service.LoginResult{mine, other} {
				if _, err := f.sessions.Submit(t.Context(), login.Token, domain.Answers{"q1": "answer of " + login.AccountNumber}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := f.sessions.Submission(t.Context(), mine.SessionID); err != nil {
				t.Fatalf("before tampering: %v", err)
			}
			if _, err := f.raw.Exec(tamper, mine.SessionID, other.SessionID); err != nil {
				t.Skipf("the database refuses the change: %v", err)
			}
			if got, err := f.sessions.Submission(t.Context(), mine.SessionID); err == nil {
				t.Fatalf("submission = %+v, want it refused", got)
			}
		})
	}
}
