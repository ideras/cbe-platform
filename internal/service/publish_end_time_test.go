package service_test

import (
	"errors"
	"testing"
	"time"

	"exam-platform/internal/domain"
	"exam-platform/internal/service"
)

// An end time less than a minute away, or more than a day, is refused with the publish, which then changes nothing.
func TestAnEndTimeOutsideItsRangeIsRefusedWithThePublish(t *testing.T) {
	f := newUnpublishedFixture(t, 0)
	p := service.NewPublisher(f.store, f.clock)
	for _, end := range []time.Time{epoch.Add(59 * time.Second), epoch.Add(24*time.Hour + time.Second)} {
		if _, err := p.PublishWithEndTime(t.Context(), testExamID, "", false, &end); !errors.Is(err, service.ErrInvalidInput) {
			t.Fatalf("an end %v away: err = %v, want ErrInvalidInput", end.Sub(epoch), err)
		}
	}
	catalog, err := p.Catalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if catalog.CurrentExamID != "" || len(catalog.Exams) != 1 || catalog.Exams[0].EndsAt != nil {
		t.Fatalf("a refused publish changed the catalog: %+v", catalog)
	}
	// The limits themselves are allowed: a day away, then a minute.
	day, minute := epoch.Add(24*time.Hour), epoch.Add(time.Minute)
	if _, err := p.PublishWithEndTime(t.Context(), testExamID, "", false, &day); err != nil {
		t.Fatal(err)
	}
	if _, err := p.PublishWithEndTime(t.Context(), testExamID, testExamID, false, &minute); err != nil {
		t.Fatal(err)
	}
	catalog, err = p.Catalog(t.Context())
	if err != nil || catalog.CurrentExamID != testExamID || catalog.Exams[0].EndsAt == nil || !catalog.Exams[0].EndsAt.Equal(minute) {
		t.Fatalf("catalog = %+v, %v", catalog, err)
	}
}

// Publishing an end time caps the sessions still running; a session that has finished keeps the end it had.
func TestAFinishedSessionKeepsItsEndWhenAnEndTimeIsPublished(t *testing.T) {
	f := newFixture(t, 0)
	done, running := f.login(t, "0012"), f.login(t, "0034")
	if _, err := f.sessions.Submit(t.Context(), done.Token, domain.Answers{}); err != nil {
		t.Fatal(err)
	}
	end := epoch.Add(30 * time.Minute)
	if _, err := service.NewPublisher(f.store, f.clock).PublishWithEndTime(t.Context(), testExamID, testExamID, false, &end); err != nil {
		t.Fatal(err)
	}
	if finished := f.storedSession(t, done.Token); finished.Status != domain.Submitted || finished.EndsAt != nil {
		t.Fatalf("the finished session changed: %s, ends %v", finished.Status, finished.EndsAt)
	}
	if still := f.storedSession(t, running.Token); still.Status != domain.Active || still.EndsAt == nil || !still.EndsAt.Equal(end) {
		t.Fatalf("the running session: %s, ends %v", still.Status, still.EndsAt)
	}
}
