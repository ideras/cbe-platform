package client

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// holdEvents has the fake server hold every report of the given kind until release is closed, and closes entered once the
// first of them has arrived.
func holdEvents(t *testing.T, f *fixture, kind string) (entered, release chan struct{}) {
	t.Helper()
	entered, release = make(chan struct{}), make(chan struct{})
	first := true
	f.onTelemetry = func(_ http.ResponseWriter, r *http.Request, record telemetryRecord) bool {
		if record.path == "/event" && record.kind == kind {
			f.mu.Lock()
			if first {
				first = false
				close(entered)
			}
			f.mu.Unlock()
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		return false
	}
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	return entered, release
}

// monitorState reads the monitor under its lock.
func monitorState(s *Service, read func(*monitor) bool) bool {
	s.monitor.mu.Lock()
	defer s.monitor.mu.Unlock()
	return read(s.monitor)
}

func isLockReport(event *clientEvent) bool { return event.kind == "away_lock" }

// A lock report still waiting in the queue when the server reports the lock itself is not sent: it would only lock the exam again.
func TestALockReportTheServerNoLongerNeedsIsDropped(t *testing.T) {
	f := newFixture(t)
	f.status.Policy = lockPolicy(200, 0)
	// The report held below must stay on its way until the test lets it go. With the usual 500 ms the application gives up on it
	// after three tries, and on a slow machine that can come before the server's status has reported the lock: the lock report
	// is then sent, as it should be.
	s := monitorClient(t, f, func(o *Options) { o.RequestTimeout = time.Minute })
	ReportNativeFocus(s, true)
	loginClient(t, s, f)
	waitMonitor(t, s, func(v MonitoringView) bool { return v.HeartbeatAt != nil && v.Queued == 0 })
	// The report of the absence is held on its way, so the lock report made meanwhile waits behind it.
	entered, release := holdEvents(t, f, "focus_lost")
	ReportNativeFocus(s, false)
	<-entered
	waitUntil(t, func() bool {
		return monitorState(s, func(m *monitor) bool { return m.locked && slices.ContainsFunc(m.queue, isLockReport) })
	})
	// The server's status reports the lock before the report's turn comes.
	setServerLock(f, "away")
	waitUntil(t, func() bool { return monitorState(s, func(m *monitor) bool { return m.lockConfirmed }) })
	close(release)
	waitMonitor(t, s, func(v MonitoringView) bool { return v.Queued == 0 })
	stays(t, s, 150*time.Millisecond, func(View) bool { return !containsEvent(telemetryTypes(f), "away_lock") }, "the lock was reported after the server had it")
}

// An acknowledgment without the record's number or the server's time is no acknowledgment: the event counts as lost.
func TestAnInvalidAcknowledgmentIsALostEvent(t *testing.T) {
	f := newFixture(t)
	f.onTelemetry = func(w http.ResponseWriter, _ *http.Request, record telemetryRecord) bool {
		if record.path == "/event" && record.kind == "focus_lost" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"event_log_id":0,"server_time":"2026-12-07T10:00:00Z"}`))
			return true
		}
		return false
	}
	s := monitorClient(t, f, nil)
	ReportNativeFocus(s, true)
	loginClient(t, s, f)
	waitMonitor(t, s, func(v MonitoringView) bool { return v.HeartbeatAt != nil && v.Queued == 0 })
	ReportNativeFocus(s, false)
	v := waitMonitor(t, s, func(v MonitoringView) bool { return v.Dropped == 1 && v.Queued == 0 })
	if !strings.Contains(v.EventError, "could not be confirmed") {
		t.Fatalf("event error = %q", v.EventError)
	}
	if v.Incident == nil || v.Incident.LossEventID != 0 {
		t.Fatalf("the loss took a record the server never gave: %+v", v.Incident)
	}
}

// Reports lost to a full queue are made good once it empties: the server is told the student's state as it is now, so it does
// not go on believing the last report that got through.
func TestAfterTheQueueOverflowsTheCurrentStateIsSentAgain(t *testing.T) {
	f := newFixture(t)
	entered, release := holdEvents(t, f, "focus_regained")
	s := monitorClient(t, f, func(o *Options) { o.Monitoring.QueueLimit = 2 })
	ReportNativeFocus(s, true)
	loginClient(t, s, f)
	// The state at the login is held on its way: it and one more report fill the queue, and the student's return is lost.
	<-entered
	ReportNativeFocus(s, false)
	ReportNativeFocus(s, true)
	if v := s.Snapshot().Monitoring; v.Dropped != 1 {
		t.Fatalf("dropped = %d, want the return lost", v.Dropped)
	}
	close(release)
	waitUntil(t, func() bool {
		kinds := telemetryTypes(f)
		return len(kinds) > 0 && kinds[len(kinds)-1] == "focus_regained" && containsEvent(kinds, "focus_lost") && s.Snapshot().Monitoring.Queued == 0
	})
}
