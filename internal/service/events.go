package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"exam-platform/internal/domain"
)

const MaxEventDetailBytes = 4 << 10

var ErrTelemetryTooLarge = errors.New("telemetry detail size limit exceeded")

type EventInput struct {
	Type   string          `json:"event_type"`
	Detail json.RawMessage `json:"detail,omitempty"`
}
type EventResult struct {
	EventLogID int64
	ServerTime time.Time
	Duplicate  bool
}

func (s *Sessions) ClientEvent(ctx context.Context, token string, input EventInput) (EventResult, error) {
	report, err := checkEventInput(input)
	if err != nil {
		return EventResult{}, err
	}
	var result EventResult
	err = s.withStudent(ctx, token, report, true, func(tx SessionTransaction, principal Principal) error {
		var err error
		if report {
			result, err = recordClientReport(ctx, tx, principal, input)
			return err
		}
		session, _, err := s.ensureGap(ctx, tx, principal.Session, principal.ServerTime)
		if err != nil {
			return err
		}
		if input.Type == "away_lock" {
			result, err = recordAwayLock(ctx, tx, session, principal.ServerTime, input.Detail)
		} else {
			result, err = recordFocusEvent(ctx, tx, session, principal.ServerTime, input)
		}
		return err
	})
	if err != nil {
		return EventResult{}, err
	}
	return result, nil
}

// checkEventInput refuses an event of a name the server does not know, and a detail that is not a JSON object of valid text and
// at most MaxEventDetailBytes. It says whether the event is a report the server records as the application says it (clientReport).
func checkEventInput(input EventInput) (bool, error) {
	switch input.Type {
	case "focus_lost", "focus_regained", "app_started", "app_closed", "capture_ready", "capture_failed", "capture_restored", "away_lock", "remote_changed":
	case "calc_opened", "calc_closed", "calc_mode_changed", "calc_tab_changed", "calc_evaluated", "calc_inspected":
	default:
		return false, ErrInvalidInput
	}
	if len(input.Detail) > MaxEventDetailBytes {
		return false, ErrTelemetryTooLarge
	}
	if input.Detail != nil {
		if !utf8.Valid(input.Detail) {
			return false, ErrInvalidInput
		}
		var object map[string]json.RawMessage
		if err := json.Unmarshal(input.Detail, &object); err != nil || object == nil {
			return false, ErrInvalidInput
		}
	}
	return clientReport(input.Type), nil
}

// calculatorEvent says whether an event is one of the calculator's (D12).
func calculatorEvent(eventType string) bool { return strings.HasPrefix(eventType, "calc_") }

// clientReport says whether an event is recorded as the application says it, permitted while the exam is locked and after its
// end. The capture events are; so are the calculator's, because closing the calculator at either moment is worth recording; and so
// is what the application found that shows the computer is watched or controlled from elsewhere, which matters while the exam is
// locked, and after it has ended.
func clientReport(eventType string) bool {
	switch eventType {
	case "capture_ready", "capture_failed", "capture_restored", "remote_changed":
		return true
	}
	return calculatorEvent(eventType)
}

// recordClientReport records an event the application reports, with its detail under "client".
func recordClientReport(ctx context.Context, tx SessionTransaction, principal Principal, input EventInput) (EventResult, error) {
	if calculatorEvent(input.Type) {
		// A modified application cannot fill the record of an exam without a calculator: the event is
		// refused when the session's exam names none (plan Phase 4).
		exam, err := tx.Exam(ctx, principal.Session.ExamID)
		if err != nil {
			return EventResult{}, err
		}
		if !exam.Tools.On() {
			return EventResult{}, &ValidationError{Problems: []string{"the exam has no calculator"}}
		}
	}
	encoded, err := json.Marshal(struct {
		Client json.RawMessage `json:"client,omitempty"`
	}{Client: input.Detail})
	if err != nil {
		return EventResult{}, err
	}
	id, err := tx.RecordEvent(ctx, domain.Event{SessionID: principal.Session.ID, Type: input.Type, OccurredAt: principal.ServerTime, Detail: encoded})
	if err != nil {
		return EventResult{}, err
	}
	return EventResult{EventLogID: id, ServerTime: principal.ServerTime}, nil
}

// recordAwayLock locks the session as the student application did. The application locked itself because its own measurement
// reached a limit. Only the sender can be hurt by this, so the server takes it at face value and locks the session too. The
// acknowledgment is the record of the lock, whether this report made it or the server had locked the session first.
func recordAwayLock(ctx context.Context, tx SessionTransaction, session domain.Session, now time.Time, detail json.RawMessage) (EventResult, error) {
	reason, ageMillis := awayLockReport(detail)
	since := now
	if lockWatchedByScreenshots(reason) && ageMillis > 0 {
		var err error
		if since, err = clientLockSince(ctx, tx, session, now, time.Duration(ageMillis)*time.Millisecond); err != nil {
			return EventResult{}, err
		}
	}
	id, _, err := lockSession(ctx, tx, session, reason, now, since, "client")
	if err != nil {
		return EventResult{}, err
	}
	return EventResult{EventLogID: id, ServerTime: now}, nil
}

// awayLockReport is what the application says of its lock: the reason, an absence unless it names one of the network's, and how
// long ago it locked the exam, when it reports the lock later than that.
func awayLockReport(detail json.RawMessage) (reason string, ageMillis int64) {
	reason = LockReasonAway
	var reported struct {
		Reason    string `json:"reason"`
		AgeMillis int64  `json:"lock_age_ms"`
	}
	if len(detail) > 0 && json.Unmarshal(detail, &reported) == nil &&
		(reported.Reason == LockReasonNoContact || reported.Reason == LockReasonNetwork) {
		reason = reported.Reason
	}
	return reason, reported.AgeMillis
}

// focusEventDetail is what the server records with a focus event: the application's own detail, and what the server can tell.
type focusEventDetail struct {
	Client                json.RawMessage `json:"client,omitempty"`
	LostEventID           *int64          `json:"focus_lost_event_log_id,omitempty"`
	DurationMillis        *int64          `json:"unfocused_duration_ms,omitempty"`
	ThresholdExceeded     bool            `json:"threshold_exceeded,omitempty"`
	Unmatched             bool            `json:"unmatched,omitempty"`
	ConnectionUnconfirmed bool            `json:"connection_unconfirmed,omitempty"`
}

// recordFocusEvent records the other events: the exam window losing or regaining the focus, and the application starting or
// closing. A focus change the session already has is answered with the record it has, not recorded again.
func recordFocusEvent(ctx context.Context, tx SessionTransaction, session domain.Session, now time.Time, input EventInput) (EventResult, error) {
	previous, err := tx.LatestFocusEvent(ctx, session.ID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return EventResult{}, err
	}
	if (input.Type == "focus_lost" || input.Type == "focus_regained") && previous.Type == input.Type {
		return EventResult{EventLogID: previous.ID, ServerTime: now, Duplicate: true}, nil
	}
	encoded, err := json.Marshal(focusDetail(session, previous, input, now))
	if err != nil {
		return EventResult{}, err
	}
	id, err := tx.RecordEvent(ctx, domain.Event{SessionID: session.ID, Type: input.Type, OccurredAt: now, Detail: encoded})
	if err != nil {
		return EventResult{}, err
	}
	return EventResult{EventLogID: id, ServerTime: now}, nil
}

// focusDetail is the detail of a focus event. The connection is unconfirmed while the server has not heard from the application
// or is in a network gap. A regained focus is matched to the loss before it, and says how long the focus was away, only when the
// server heard the application throughout; otherwise it is unmatched.
func focusDetail(session domain.Session, previous domain.Event, input EventInput, now time.Time) focusEventDetail {
	detail := focusEventDetail{Client: input.Detail, ConnectionUnconfirmed: session.LastSeen == nil || session.NetworkGapSince != nil}
	if input.Type != "focus_regained" {
		return detail
	}
	if previous.Type == "focus_lost" && session.LastSeen != nil && session.NetworkGapSince == nil {
		elapsed := domain.NonnegativeElapsed(now, previous.OccurredAt)
		duration := elapsed.Milliseconds()
		detail.LostEventID, detail.DurationMillis = &previous.ID, &duration
		detail.ThresholdExceeded = elapsed > session.Policy.FocusThreshold
	} else {
		detail.Unmatched = true
	}
	return detail
}
