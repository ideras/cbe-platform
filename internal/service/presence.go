package service

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"exam-platform/internal/domain"
)

type HeartbeatResult struct{ ServerTime time.Time }

func (s *Sessions) ensureGap(ctx context.Context, tx SessionTransaction, session domain.Session, now time.Time) (domain.Session, bool, error) {
	if terminal(session) || session.LastSeen == nil || session.NetworkGapSince != nil {
		return session, false, nil
	}
	policy := session.Policy
	_, grace := session.EffectiveTimes()
	observedUntil := now
	if observedUntil.After(grace) {
		observedUntil = grace
	}
	age := domain.NonnegativeElapsed(observedUntil, *session.LastSeen)
	if age <= policy.OverdueThreshold {
		return session, false, nil
	}
	since := session.LastSeen.Add(policy.OverdueThreshold)
	if err := tx.SetNetworkGap(ctx, session.ID, since); err != nil {
		return domain.Session{}, false, err
	}
	detail, err := json.Marshal(struct {
		LastSeen        time.Time `json:"last_seen"`
		OverdueAfter    time.Time `json:"overdue_after"`
		ObservedUntil   time.Time `json:"observed_until"`
		AgeMillis       int64     `json:"observed_age_ms"`
		ThresholdMillis int64     `json:"overdue_threshold_ms"`
		IntervalMillis  int64     `json:"heartbeat_interval_ms"`
	}{*session.LastSeen, since, observedUntil, age.Milliseconds(), policy.OverdueThreshold.Milliseconds(), policy.HeartbeatInterval.Milliseconds()})
	if err != nil {
		return domain.Session{}, false, err
	}
	if err := tx.AddEvent(ctx, domain.Event{SessionID: session.ID, Type: "network_gap", OccurredAt: now, Detail: detail}); err != nil {
		return domain.Session{}, false, err
	}
	session.NetworkGapSince = &since
	return session, true, nil
}

// Heartbeat records that the student application is alive: the computer's name, its address, the application's release
// (empty when it did not say) and the sound level.
func (s *Sessions) Heartbeat(ctx context.Context, token, hostname, remoteAddr, appVersion string, sound domain.Sound) (HeartbeatResult, error) {
	hostname = strings.TrimSpace(hostname)
	if !validHeartbeat(hostname, remoteAddr, appVersion, sound) {
		return HeartbeatResult{}, ErrInvalidInput
	}
	var result HeartbeatResult
	err := s.withStudent(ctx, token, false, true, func(tx SessionTransaction, principal Principal) error {
		session, _, err := s.ensureGap(ctx, tx, principal.Session, principal.ServerTime)
		if err != nil {
			return err
		}
		now := principal.ServerTime
		if err := recordConnection(ctx, tx, session, hostname, remoteAddr, now); err != nil {
			return err
		}
		if err := tx.TouchHeartbeat(ctx, session.ID, hostname, remoteAddr, appVersion, sound, now); err != nil {
			return err
		}
		result.ServerTime = now
		return nil
	})
	if err != nil {
		return HeartbeatResult{}, err
	}
	return result, nil
}

// validHeartbeat says whether what a heartbeat reports can be stored: short texts without control characters, a release
// in the expected form (or none) and a volume from 0 to 100.
func validHeartbeat(hostname, remoteAddr, appVersion string, sound domain.Sound) bool {
	return validText(hostname, 255) && validText(remoteAddr, 128) && ValidAppVersion(appVersion) &&
		!strings.ContainsFunc(hostname, unicode.IsControl) && !strings.ContainsFunc(remoteAddr, unicode.IsControl) &&
		(sound.VolumePercent == nil || *sound.VolumePercent >= 0 && *sound.VolumePercent <= 100)
}

// recordConnection records what a heartbeat says about the connection: the first contact, contact back after a network
// gap, or another computer name or address than the last heartbeat's.
func recordConnection(ctx context.Context, tx SessionTransaction, session domain.Session, hostname, remoteAddr string, now time.Time) error {
	var eventType string
	var detail any
	switch {
	case session.LastSeen == nil:
		eventType = "network_connected"
		detail = struct {
			Hostname   string `json:"hostname"`
			RemoteAddr string `json:"remote_addr"`
		}{hostname, remoteAddr}
	case session.NetworkGapSince != nil:
		eventType = "network_reconnected"
		detail = struct {
			LastSeen      *time.Time `json:"last_seen_before_gap"`
			OverdueAfter  time.Time  `json:"overdue_after"`
			GapMillis     int64      `json:"gap_duration_ms"`
			OverdueMillis int64      `json:"overdue_duration_ms"`
			Hostname      string     `json:"hostname"`
			RemoteAddr    string     `json:"remote_addr"`
		}{session.LastSeen, *session.NetworkGapSince, domain.NonnegativeElapsed(now, *session.LastSeen).Milliseconds(), domain.NonnegativeElapsed(now, *session.NetworkGapSince).Milliseconds(), hostname, remoteAddr}
	case session.Hostname != hostname || session.RemoteAddr != remoteAddr:
		eventType = "connection_changed"
		detail = struct {
			PreviousHostname   string `json:"previous_hostname"`
			PreviousRemoteAddr string `json:"previous_remote_addr"`
			Hostname           string `json:"hostname"`
			RemoteAddr         string `json:"remote_addr"`
		}{session.Hostname, session.RemoteAddr, hostname, remoteAddr}
	default:
		return nil
	}
	data, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	return tx.AddEvent(ctx, domain.Event{SessionID: session.ID, Type: eventType, OccurredAt: now, Detail: data})
}

// Presence observes committed signals without changing lifecycle or incident history.
func (s *Sessions) Presence(ctx context.Context, sessionID string) (domain.Presence, error) {
	var result domain.Presence
	err := s.repository.WithSessionTransaction(ctx, func(tx SessionTransaction) error {
		now := s.clock.Now().UTC()
		session, err := tx.SessionByID(ctx, sessionID)
		if err != nil {
			return err
		}
		result, err = s.presence(ctx, tx, session, now)
		return err
	})
	if err != nil {
		return domain.Presence{}, err
	}
	return result, nil
}

func (s *Sessions) presence(ctx context.Context, tx SessionTransaction, session domain.Session, now time.Time) (domain.Presence, error) {
	ever, err := tx.EverOverdue(ctx, session.ID)
	if err != nil {
		return domain.Presence{}, err
	}
	lifecycle := domain.EvaluateSession(session, now)
	monitoring := lifecycle.Status == domain.Active || lifecycle.Status == domain.Grace
	result := domain.Presence{SessionID: session.ID, ServerTime: now, Monitoring: monitoring, Connectivity: "no_heartbeat", Hostname: session.Hostname, RemoteAddr: session.RemoteAddr, AppVersion: session.AppVersion, LastSeen: session.LastSeen, EverOverdue: ever, Focus: domain.Focus{State: domain.FocusUnknown}, VolumePercent: session.Sound.VolumePercent, VolumeMuted: session.Sound.Muted, Remote: []domain.RemoteFinding{}}
	if session.LastSeen != nil {
		heartbeatAge(&result, session, monitoring, now)
	}
	if !monitoring {
		result.Connectivity = "terminal"
		return result, nil
	}
	if session.LastSeen == nil {
		return result, nil
	}
	if !result.Overdue {
		if result.Focus, err = latestFocus(ctx, tx, session, now); err != nil {
			return domain.Presence{}, err
		}
	}
	// What the application last said it found stays the last word, even while contact is lost: it is the latest there is.
	if result.Remote, err = latestRemote(ctx, tx, session); err != nil {
		return domain.Presence{}, err
	}
	return result, nil
}

// heartbeatAge fills in result what the last heartbeat says: how old it is, how many heartbeats were missed since, and
// whether contact is lost.
func heartbeatAge(result *domain.Presence, session domain.Session, monitoring bool, now time.Time) {
	// Monitoring ends with the session: a finished one is measured up to its submission (or the end of grace, when
	// it expired), so its heartbeat age and missed intervals stop growing.
	until := now
	if !monitoring {
		_, end := session.EffectiveTimes()
		if session.SubmittedAt != nil && session.SubmittedAt.Before(end) {
			end = *session.SubmittedAt
		}
		if end.Before(until) {
			until = end
		}
	}
	age := domain.NonnegativeElapsed(until, *session.LastSeen)
	millis := age.Milliseconds()
	result.HeartbeatAgeMillis = &millis
	result.MissedIntervals = int64(age / session.Policy.HeartbeatInterval)
	result.Overdue = monitoring && (session.NetworkGapSince != nil || age > session.Policy.OverdueThreshold)
	result.Connectivity = "healthy"
	if result.Overdue {
		result.Connectivity = "overdue"
		result.EverOverdue = true
	}
}

// latestFocus is the focus the application last reported: focused since it came back, or away since the loss. It is unknown
// before the first report.
func latestFocus(ctx context.Context, tx SessionTransaction, session domain.Session, now time.Time) (domain.Focus, error) {
	unknown := domain.Focus{State: domain.FocusUnknown}
	event, err := tx.LatestFocusEvent(ctx, session.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return unknown, nil
	}
	if err != nil {
		return domain.Focus{}, err
	}
	switch event.Type {
	case "focus_regained":
		return domain.Focus{State: domain.FocusFocused, Since: &event.OccurredAt}, nil
	case "focus_lost":
		elapsed := domain.NonnegativeElapsed(now, event.OccurredAt)
		duration := elapsed.Milliseconds()
		return domain.Focus{State: domain.FocusUnfocused, Since: &event.OccurredAt, IncidentID: &event.ID, DurationMillis: &duration, ThresholdExceeded: elapsed > session.Policy.FocusThreshold}, nil
	}
	return unknown, nil
}

// latestRemote is what the application last reported finding that shows the computer is watched or controlled from
// elsewhere; none before the first report.
func latestRemote(ctx context.Context, tx SessionTransaction, session domain.Session) ([]domain.RemoteFinding, error) {
	event, err := tx.LatestRemoteEvent(ctx, session.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return []domain.RemoteFinding{}, nil
	}
	if err != nil {
		return nil, err
	}
	return remoteFindings(event.Detail), nil
}

func (s *Sessions) StudentsWithoutSession(ctx context.Context, examID string) ([]domain.Student, error) {
	var students []domain.Student
	err := s.repository.WithSessionTransaction(ctx, func(tx SessionTransaction) error {
		if _, err := tx.Exam(ctx, examID); err != nil {
			return err
		}
		var err error
		students, err = tx.StudentsWithoutSession(ctx, examID)
		return err
	})
	return students, err
}

// appVersionPattern is a release as the build stamps it: v0.15.0, v0.15.0-3-g9f707df, a commit hash, dev.
var appVersionPattern = regexp.MustCompile(`^[\w.+-]{1,64}$`)

// ValidAppVersion says the release a student application gave is empty (it gave none) or a plain version word.
func ValidAppVersion(version string) bool {
	return version == "" || appVersionPattern.MatchString(version)
}
