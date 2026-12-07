package service_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"exam-platform/internal/service"
)

// eventCount is how many events the server has recorded, of every session.
func eventCount(t *testing.T, f *fixture) int {
	t.Helper()
	var n int
	if err := f.raw.QueryRow(`SELECT COUNT(*) FROM event_log`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// An event's detail is a JSON object of valid text and at most MaxEventDetailBytes, whichever kind of event it is: anything else is
// refused before the session is looked at, and nothing is recorded.
func TestAnEventsDetailMustBeASmallJSONObject(t *testing.T) {
	f := newFixture(t, 0)
	login := f.login(t, "0012")
	heartbeat(t, f, login.Token)
	sized := func(n int) string { return `{"x":"` + strings.Repeat("a", n-8) + `"}` }
	for _, kind := range []string{"focus_lost", "capture_ready"} {
		before := eventCount(t, f)
		for _, test := range []struct {
			name, detail string
			want         error
		}{
			{"text that is not UTF-8", "{\"x\":\"\xff\"}", service.ErrInvalidInput},
			{"an array", `[]`, service.ErrInvalidInput},
			{"null", `null`, service.ErrInvalidInput},
			{"a string", `"away"`, service.ErrInvalidInput},
			{"not JSON", `{`, service.ErrInvalidInput},
			{"one byte too many", sized(service.MaxEventDetailBytes + 1), service.ErrTelemetryTooLarge},
		} {
			_, err := f.sessions.ClientEvent(t.Context(), login.Token, service.EventInput{Type: kind, Detail: json.RawMessage(test.detail)})
			if !errors.Is(err, test.want) {
				t.Errorf("%s with %s: err = %v, want %v", kind, test.name, err, test.want)
			}
		}
		if after := eventCount(t, f); after != before {
			t.Fatalf("%s: %d events were recorded for refused details", kind, after-before)
		}
		// The largest detail, and none at all, are taken.
		if len(sized(service.MaxEventDetailBytes)) != service.MaxEventDetailBytes {
			t.Fatal("the test's detail is not the largest one")
		}
		for _, detail := range []json.RawMessage{json.RawMessage(sized(service.MaxEventDetailBytes)), nil} {
			if _, err := f.sessions.ClientEvent(t.Context(), login.Token, service.EventInput{Type: kind, Detail: detail}); err != nil {
				t.Fatalf("%s with a detail of %d bytes: %v", kind, len(detail), err)
			}
		}
	}
}

// A modified application cannot fill the record of an exam without a calculator with calculator events.
func TestACalculatorEventIsRefusedForAnExamWithoutOne(t *testing.T) {
	f := newFixture(t, 0)
	login := f.login(t, "0012")
	before := eventCount(t, f)
	_, err := f.sessions.ClientEvent(t.Context(), login.Token, service.EventInput{Type: "calc_opened", Detail: json.RawMessage(`{"mode":"scientific"}`)})
	var invalid *service.ValidationError
	if !errors.As(err, &invalid) || !slices.Contains(invalid.Problems, "the exam has no calculator") {
		t.Fatalf("err = %v, want the exam has no calculator", err)
	}
	if after := eventCount(t, f); after != before {
		t.Fatalf("%d events were recorded for a refused calculator event", after-before)
	}
}
