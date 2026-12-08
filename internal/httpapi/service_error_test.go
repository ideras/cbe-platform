package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"exam-platform/internal/domain"
	"exam-platform/internal/service"
)

// TestEveryServiceErrorHasItsStatusAndMessage pins what a client gets for each error a service refuses a request with,
// also when the error comes wrapped.
func TestEveryServiceErrorHasItsStatusAndMessage(t *testing.T) {
	cases := []struct {
		err     error
		status  int
		message string
		header  [2]string
	}{
		{&service.PublishBlockedError{Reason: "the exam has no PIN"}, http.StatusConflict, "the exam has no PIN", [2]string{}},
		{&service.SessionOpenError{Seconds: 42}, http.StatusConflict, "this account is open on another computer", [2]string{"Retry-After", "42"}},
		{&service.ValidationError{Problems: []string{"title is required"}}, http.StatusBadRequest, "invalid request", [2]string{}},
		{&service.ActiveSessionsError{Count: 3}, http.StatusConflict, "students are still working in the current exam", [2]string{}},
		{domain.ErrClassExists, http.StatusConflict, "a class with this name already exists", [2]string{}},
		{domain.ErrClassHasExams, http.StatusConflict, "the class has exams; delete its exams first", [2]string{}},
		{domain.ErrExamInUse, http.StatusConflict, "the exam is published or students are still working in it, so it cannot be deleted", [2]string{}},
		{domain.ErrSubmissionsChanged, http.StatusConflict, "the exam's submissions are not the ones you confirmed deleting; look at the exam again", [2]string{}},
		{service.ErrSelectionChanged, http.StatusConflict, "the current exam changed; refresh and retry", [2]string{}},
		{service.ErrSettingsChanged, http.StatusConflict, "the settings changed; reload them and try again", [2]string{}},
		{service.ErrLockChanged, http.StatusConflict, "the session was locked again; reload it and try again", [2]string{}},
		{service.ErrNotLocked, http.StatusConflict, "the session is not locked", [2]string{}},
		{&service.ScreenshotWait{Seconds: 7}, 425, "screenshot threshold has not elapsed", [2]string{"Retry-After", "7"}},
		{service.ErrInvalidCredentials, http.StatusUnauthorized, "invalid credentials", [2]string{}},
		{service.ErrInvalidToken, http.StatusUnauthorized, "unauthorized", [2]string{"WWW-Authenticate", `Bearer realm="student"`}},
		{service.ErrExamEnded, http.StatusGone, "This exam has ended", [2]string{}},
		{service.ErrAdmissionClosed, http.StatusForbidden, "exam admission is closed", [2]string{}},
		{service.ErrAlreadySubmitted, http.StatusConflict, "session already submitted", [2]string{}},
		{service.ErrExerciseChanged, http.StatusConflict, "the student is no longer on that exercise", [2]string{}},
		{service.ErrSessionLocked, http.StatusForbidden, "session is locked", [2]string{}},
		{service.ErrSessionOnHold, http.StatusLocked, "the exam is locked until your instructor unlocks it", [2]string{}},
		{service.ErrScreenshotIneligible, http.StatusForbidden, "screenshot incident is not eligible or retention has ended", [2]string{}},
		{service.ErrScreenshotsPurged, http.StatusForbidden, "screenshot incident is not eligible or retention has ended", [2]string{}},
		{service.ErrScreenshotTooLarge, http.StatusRequestEntityTooLarge, "screenshot size or dimensions exceed limits", [2]string{}},
		{service.ErrScreenshotUnavailable, http.StatusGone, "screenshot is unavailable", [2]string{}},
		{service.ErrInvalidInput, http.StatusBadRequest, "invalid request", [2]string{}},
		{service.ErrTelemetryTooLarge, http.StatusRequestEntityTooLarge, "telemetry detail size limit exceeded", [2]string{}},
		{service.ErrAnswerTooLarge, http.StatusRequestEntityTooLarge, "answer size limit exceeded", [2]string{}},
		{domain.ErrNotFound, http.StatusNotFound, "not found", [2]string{}},
		{service.ErrNoCurrentExam, http.StatusServiceUnavailable, "no current exam is available", [2]string{}},
	}
	for _, c := range cases {
		for _, err := range []error{c.err, fmt.Errorf("while serving: %w", c.err)} {
			var logged bytes.Buffer
			w := httptest.NewRecorder()
			serviceError(w, slog.New(slog.NewTextHandler(&logged, nil)), "test", err)
			var body struct {
				Error          string   `json:"error"`
				Problems       []string `json:"problems"`
				ActiveSessions int      `json:"active_sessions"`
			}
			if decodeErr := json.Unmarshal(w.Body.Bytes(), &body); decodeErr != nil {
				t.Fatalf("%v: body %q: %v", err, w.Body.String(), decodeErr)
			}
			if w.Code != c.status || body.Error != c.message {
				t.Errorf("%v: %d %q, want %d %q", err, w.Code, body.Error, c.status, c.message)
			}
			if c.header[0] != "" && w.Header().Get(c.header[0]) != c.header[1] {
				t.Errorf("%v: %s = %q, want %q", err, c.header[0], w.Header().Get(c.header[0]), c.header[1])
			}
			if logged.Len() != 0 {
				t.Errorf("%v: a refusal was logged as a failure: %s", err, logged.String())
			}
			var invalid *service.ValidationError
			if errors.As(err, &invalid) && strings.Join(body.Problems, "|") != "title is required" {
				t.Errorf("%v: problems %q", err, body.Problems)
			}
			var active *service.ActiveSessionsError
			if errors.As(err, &active) && body.ActiveSessions != 3 {
				t.Errorf("%v: active_sessions %d", err, body.ActiveSessions)
			}
		}
	}
}

func TestAnErrorNoServiceRefusesWithIsAnInternalErrorThatIsLogged(t *testing.T) {
	var logged bytes.Buffer
	w := httptest.NewRecorder()
	serviceError(w, slog.New(slog.NewTextHandler(&logged, nil)), "read exam", errors.New("disk on fire"))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "internal server error") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "disk on fire") {
		t.Fatal("the cause was sent to the client")
	}
	if !strings.Contains(logged.String(), "read exam") || !strings.Contains(logged.String(), "disk on fire") {
		t.Fatalf("log %q does not name the operation and the cause", logged.String())
	}
}
