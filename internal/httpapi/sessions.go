package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"exam-platform/internal/domain"
	"exam-platform/internal/service"
)

type SessionAPI interface {
	Login(context.Context, string, string) (service.LoginResult, error)
	Authenticate(context.Context, string) (service.Principal, error)
	GetExam(context.Context, string) (service.ExamView, error)
	Autosave(context.Context, string, domain.Answers) (service.SaveResult, error)
	Submit(context.Context, string, domain.Answers) (service.SubmitResult, error)
	Advance(context.Context, string, int, domain.Answers) (service.AdvanceResult, error)
	Heartbeat(context.Context, string, string, string, string, domain.Sound) (service.HeartbeatResult, error)
	ClientEvent(context.Context, string, service.EventInput) (service.EventResult, error)
}

type loginRequest struct {
	AccountNumber string `json:"account_number"`
	ExamPIN       string `json:"exam_pin"`
}

type loginResponse struct {
	Policy        service.ClientPolicy `json:"telemetry_policy"`
	SessionToken  string               `json:"session_token"`
	SessionID     string               `json:"session_id"`
	AccountNumber string               `json:"account_number"`
	StudentName   string               `json:"student_name"`
	DeadlineAt    time.Time            `json:"deadline_at"`
	ServerTime    time.Time            `json:"server_time"`
	// MinVolumePercent is the exam's minimum system volume for the student application; 0 means leave it alone.
	MinVolumePercent int `json:"min_volume_percent"`
	// Locked says that the exam is locked, since when and why; null while it is not.
	Locked *service.LockInfo `json:"locked"`
	// NetworkLocksLeft is how many more times the student may lock the exam themselves to reconnect to the network.
	NetworkLocksLeft int `json:"network_locks_left"`
	// RemoteTools are the names of the programs the application looks for while the exam runs.
	RemoteTools []string `json:"remote_tools,omitempty"`
}

type statusResponse struct {
	Reason string `json:"reason,omitempty"`
	// Uncapped entitlements are for change notices only; displays and admission use
	// DeadlineAt/GraceUntil. A cap must not hide a grace extension or unlock.
	OwnDeadlineAt       time.Time            `json:"own_deadline_at"`
	OwnGraceUntil       time.Time            `json:"own_grace_until"`
	Policy              service.ClientPolicy `json:"telemetry_policy"`
	Status              domain.SessionStatus `json:"status"`
	ServerTime          time.Time            `json:"server_time"`
	DeadlineAt          time.Time            `json:"deadline_at"`
	GraceUntil          time.Time            `json:"grace_until"`
	EndsAt              *time.Time           `json:"ends_at"`
	SecondsRemaining    int64                `json:"seconds_remaining"`
	FinalizationPending bool                 `json:"finalization_pending,omitempty"`
	// CurrentExercise is the exercise a forward-only student is on; earlier ones are closed to them.
	CurrentExercise int `json:"current_exercise"`
	// Locked says that the exam is locked, since when and why; null while it is not.
	Locked *service.LockInfo `json:"locked"`
	// NetworkLocksLeft is how many more times the student may lock the exam themselves to reconnect to the network.
	NetworkLocksLeft int `json:"network_locks_left"`
}

func loginHandler(sessions SessionAPI, logger *slog.Logger, workspaces WorkspaceAPI, throttle *loginThrottle) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		input, ok := decodeBody[loginRequest](w, r, 8<<10)
		if !ok {
			return
		}
		address := peerAddress(r)
		// An address that has run out of attempts is not let near the PIN (login_throttle.go). The attempt is spent only when the
		// account or the PIN was wrong.
		allowed, wait, first := throttle.take(address)
		if !allowed {
			if first {
				logger.Warn("login refused: too many wrong account numbers or PINs from this address", "remote_addr", address)
			}
			w.Header().Set("Retry-After", strconv.FormatInt(retryAfterSeconds(wait), 10))
			writeError(w, http.StatusTooManyRequests, "too many logins with a wrong account number or PIN from this address; wait and try again")
			return
		}
		result, err := sessions.Login(service.WithRemoteAddr(r.Context(), address), input.AccountNumber, input.ExamPIN)
		if !errors.Is(err, service.ErrInvalidCredentials) {
			throttle.refund(address)
		}
		if err != nil {
			serviceError(w, logger, "login", err)
			return
		}
		if workspaces != nil {
			// A workspace exam's container is made now, while the student reads the rules, not when they first need it.
			workspaces.OnLogin(result.SessionID)
		}
		writeJSON(w, http.StatusOK, loginResponse{Policy: result.Policy, SessionToken: result.Token, SessionID: result.SessionID,
			AccountNumber: result.AccountNumber, StudentName: result.StudentName, DeadlineAt: result.DeadlineAt, ServerTime: result.ServerTime,
			MinVolumePercent: result.MinVolumePercent, Locked: result.Locked, NetworkLocksLeft: result.NetworkLocksLeft, RemoteTools: result.RemoteTools})
	}
}

func statusHandler(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	deadline, grace := principal.Session.EffectiveTimes()
	writeJSON(w, http.StatusOK, statusResponse{
		Policy: principal.Policy, Reason: principal.FinalReason, OwnDeadlineAt: principal.Session.DeadlineAt, OwnGraceUntil: principal.Session.GraceUntil,
		Status: principal.Lifecycle.Status, ServerTime: principal.ServerTime, DeadlineAt: deadline,
		GraceUntil: grace, EndsAt: principal.Session.EndsAt, SecondsRemaining: principal.Lifecycle.SecondsRemaining,
		FinalizationPending: principal.Lifecycle.FinalizationPending, CurrentExercise: principal.Session.CurrentExercise,
		Locked: principal.Locked, NetworkLocksLeft: principal.NetworkLocksLeft,
	})
}

type principalKey struct{}

func PrincipalFromContext(ctx context.Context) (service.Principal, bool) {
	principal, ok := ctx.Value(principalKey{}).(service.Principal)
	return principal, ok
}

// StudentAuth identifies the token's session; mutating services recheck time in their write transaction.
func StudentAuth(sessions SessionAPI, logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values("Authorization")
		if len(values) != 1 {
			serviceError(w, logger, "authenticate", service.ErrInvalidToken)
			return
		}
		parts := strings.Fields(values[0])
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			serviceError(w, logger, "authenticate", service.ErrInvalidToken)
			return
		}
		principal, err := sessions.Authenticate(r.Context(), parts[1])
		if err != nil {
			serviceError(w, logger, "authenticate", err)
			return
		}
		terminal := principal.Lifecycle.Status == domain.Submitted || principal.Lifecycle.Status == domain.ForceSubmitted
		if terminal && !terminalAccess(r) {
			writeError(w, http.StatusForbidden, "session is locked")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, principal)))
	})
}

func terminalAccess(r *http.Request) bool {
	if r.Method == http.MethodPost && r.URL.Path == "/event" {
		if r.Body == nil {
			return false
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, (8<<10)+1))
		if err != nil || len(body) > 8<<10 {
			return false
		}
		r.Body = struct {
			io.Reader
			io.Closer
		}{bytes.NewReader(body), r.Body}
		var input struct {
			Type string `json:"event_type"`
		}
		if json.Unmarshal(body, &input) != nil {
			return false
		}
		// The capture reports, and what the application found that shows the computer is used remotely, are recorded after the end
		// too (the service allows them): refusing one would make the application take its authorization to have ended.
		return input.Type == "capture_ready" || input.Type == "capture_failed" || input.Type == "capture_restored" || input.Type == "remote_changed"
	}
	return ((r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == "/session-status") ||
		(r.Method == http.MethodPost && (r.URL.Path == "/submit" || r.URL.Path == "/screenshot"))
}

// serviceError writes how a service refused a request: a refusal whose error carries data (detailedRefusal), one of
// serviceRefusals, or an internal error, which is logged.
func serviceError(w http.ResponseWriter, logger *slog.Logger, operation string, err error) {
	if detailedRefusal(w, err) {
		return
	}
	for _, refusal := range serviceRefusals {
		if errors.Is(err, refusal.err) {
			if refusal.header != "" {
				w.Header().Set(refusal.header, refusal.value)
			}
			writeError(w, refusal.status, refusal.message)
			return
		}
	}
	logger.Error("API request failed", "operation", operation, "error", err)
	writeError(w, http.StatusInternalServerError, "internal server error")
}

// detailedRefusal writes the refusals whose errors carry what the client is told: why a publish is blocked, when an account
// open on another computer may log in, every problem of a document, how many students are still working, and when a
// screenshot may be sent. It says whether err was one of them.
func detailedRefusal(w http.ResponseWriter, err error) bool {
	var blocked *service.PublishBlockedError
	var open *service.SessionOpenError
	var invalid *service.ValidationError
	var active *service.ActiveSessionsError
	var wait *service.ScreenshotWait
	switch {
	case errors.As(err, &blocked):
		writeError(w, http.StatusConflict, blocked.Reason)
	case errors.As(err, &open):
		// The account is open on another computer. Retry-After says when that is no longer assumed, which is how the
		// student application tells this refusal from the other conflicts.
		w.Header().Set("Retry-After", strconv.FormatInt(open.Seconds, 10))
		writeError(w, http.StatusConflict, "this account is open on another computer")
	case errors.As(err, &invalid):
		writeJSON(w, http.StatusBadRequest, problemResponse{Error: "invalid request", Problems: invalid.Problems})
	case errors.As(err, &active):
		writeJSON(w, http.StatusConflict, struct {
			Error          string `json:"error"`
			ActiveSessions int    `json:"active_sessions"`
		}{"students are still working in the current exam", active.Count})
	case errors.As(err, &wait):
		w.Header().Set("Retry-After", strconv.FormatInt(wait.Seconds, 10))
		writeError(w, 425, "screenshot threshold has not elapsed")
	default:
		return false
	}
	return true
}

// serviceRefusal is what a client is told for one error a service refuses a request with: a status, a message and, for
// some, a header.
type serviceRefusal struct {
	err           error
	status        int
	message       string
	header, value string
}

// serviceRefusals are checked in this order: the first one err matches is written.
var serviceRefusals = []serviceRefusal{
	{err: domain.ErrClassExists, status: http.StatusConflict, message: "a class with this name already exists"},
	{err: domain.ErrClassHasExams, status: http.StatusConflict, message: "the class has exams; delete its exams first"},
	{err: domain.ErrExamInUse, status: http.StatusConflict, message: "the exam is published or students are still working in it, so it cannot be deleted"},
	{err: domain.ErrSubmissionsChanged, status: http.StatusConflict, message: "the exam's submissions are not the ones you confirmed deleting; look at the exam again"},
	{err: service.ErrSelectionChanged, status: http.StatusConflict, message: "the current exam changed; refresh and retry"},
	{err: service.ErrSettingsChanged, status: http.StatusConflict, message: "the settings changed; reload them and try again"},
	{err: service.ErrLockChanged, status: http.StatusConflict, message: "the session was locked again; reload it and try again"},
	{err: service.ErrNotLocked, status: http.StatusConflict, message: "the session is not locked"},
	{err: service.ErrInvalidCredentials, status: http.StatusUnauthorized, message: "invalid credentials"},
	{err: service.ErrInvalidToken, status: http.StatusUnauthorized, message: "unauthorized", header: "WWW-Authenticate", value: `Bearer realm="student"`},
	{err: service.ErrExamEnded, status: http.StatusGone, message: "This exam has ended"},
	{err: service.ErrAdmissionClosed, status: http.StatusForbidden, message: "exam admission is closed"},
	{err: service.ErrAlreadySubmitted, status: http.StatusConflict, message: "session already submitted"},
	{err: service.ErrExerciseChanged, status: http.StatusConflict, message: "the student is no longer on that exercise"},
	{err: service.ErrSessionLocked, status: http.StatusForbidden, message: "session is locked"},
	{err: service.ErrSessionOnHold, status: http.StatusLocked, message: "the exam is locked until your instructor unlocks it"},
	{err: service.ErrScreenshotIneligible, status: http.StatusForbidden, message: "screenshot incident is not eligible or retention has ended"},
	{err: service.ErrScreenshotsPurged, status: http.StatusForbidden, message: "screenshot incident is not eligible or retention has ended"},
	{err: service.ErrScreenshotTooLarge, status: http.StatusRequestEntityTooLarge, message: "screenshot size or dimensions exceed limits"},
	{err: service.ErrScreenshotUnavailable, status: http.StatusGone, message: "screenshot is unavailable"},
	{err: service.ErrInvalidInput, status: http.StatusBadRequest, message: "invalid request"},
	{err: service.ErrTelemetryTooLarge, status: http.StatusRequestEntityTooLarge, message: "telemetry detail size limit exceeded"},
	{err: service.ErrAnswerTooLarge, status: http.StatusRequestEntityTooLarge, message: "answer size limit exceeded"},
	{err: domain.ErrNotFound, status: http.StatusNotFound, message: "not found"},
	{err: service.ErrNoCurrentExam, status: http.StatusServiceUnavailable, message: "no current exam is available"},
}

func bodyError(w http.ResponseWriter, err error) {
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	writeError(w, http.StatusBadRequest, "invalid JSON request")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

// problemResponse is a rejected administrator document with everything wrong in it.
type problemResponse struct {
	Error    string   `json:"error"`
	Problems []string `json:"problems"`
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, struct {
		Error string `json:"error"`
	}{message})
}
