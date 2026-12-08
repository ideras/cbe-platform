package service_test

import (
	"errors"
	"testing"

	"exam-platform/internal/domain"
)

func TestGraceIsExtendedOnlyForASessionOrExamThatExists(t *testing.T) {
	f := newFixture(t, 0)
	login := f.login(t, "0012")
	before := f.storedSession(t, login.Token).GraceUntil
	unknown := "00000000-0000-4000-8000-0000000000ff"
	if _, err := f.sessions.ExtendGrace(t.Context(), unknown, 5, "interruption"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("extending an unknown session = %v, want not found", err)
	}
	if _, err := f.sessions.ExtendExamGrace(t.Context(), unknown, 5, "interruption"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("extending an unknown exam = %v, want not found", err)
	}
	if after := f.storedSession(t, login.Token).GraceUntil; !after.Equal(before) {
		t.Fatalf("grace moved from %v to %v", before, after)
	}
	if n := f.count(t, `SELECT count(*) FROM event_log WHERE event_type='grace_extended'`); n != 0 {
		t.Fatalf("%d grace extensions recorded", n)
	}
}
