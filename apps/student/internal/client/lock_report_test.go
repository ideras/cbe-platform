package client

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// holdStatus has the fake server hold the status requests from now on until release is closed: each answers the status as it was
// when the request arrived, as a status the server made before something changed. entered is closed once the first is held.
func holdStatus(t *testing.T, f *fixture) (entered, release chan struct{}) {
	t.Helper()
	entered, release = make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	f.mu.Lock()
	f.onStatus = func(r *http.Request) {
		if first.CompareAndSwap(false, true) {
			close(entered)
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}
	f.mu.Unlock()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	return entered, release
}

// networkLockReported locks the exam at the student's request with the server out of reach, and brings the connection back while
// a status is on its way, held by the fake server: the lock is reported and recorded, and the application has had no status
// since. It returns the release of the held status, which says nothing of the lock, and the count of the lock reports the server
// got.
func networkLockReported(t *testing.T, f *fixture) (*Service, chan struct{}, *atomic.Int64) {
	t.Helper()
	f.status.Policy = networkPolicy(60000)
	f.status.NetworkLocksLeft = 2
	var link connection
	link.install(f)
	reports := &atomic.Int64{}
	installed := f.onTelemetry
	f.onTelemetry = func(w http.ResponseWriter, r *http.Request, record telemetryRecord) bool {
		if record.kind == "away_lock" && !link.down.Load() {
			reports.Add(1)
		}
		return installed(w, r, record)
	}
	s := monitorClient(t, f, nil)
	ReportNativeFocus(s, true)
	loginClient(t, s, f)
	waitMonitor(t, s, func(v MonitoringView) bool { return v.HeartbeatAt != nil })
	link.down.Store(true)
	waitMonitor(t, s, func(v MonitoringView) bool { return v.NetworkLockAvailable })
	if _, err := s.RequestNetworkLock(); err != nil {
		t.Fatal(err)
	}
	entered, release := holdStatus(t, f)
	<-entered
	link.down.Store(false)
	waitUntil(t, func() bool { return reports.Load() >= 1 && s.Snapshot().Monitoring.Queued == 0 })
	return s, release, reports
}

// The answer to the report of a lock is the server's record of it: a proctor who unlocks the exam before the application has had
// a status since ends the lock, and the application does not report it again, which would lock the exam again and take the
// student's second request.
func TestAnUnlockBeforeTheNextStatusEndsALockTheServerAcknowledged(t *testing.T) {
	f := newFixture(t)
	s, release, reports := networkLockReported(t, f)
	setServerLock(f, "")
	close(release)
	waitUntil(t, func() bool { return s.Snapshot().Locked == nil })
	if v := s.Snapshot(); v.UnlockNote == "" || v.Monitoring.NetworkLocksLeft != 1 {
		t.Fatalf("after the unlock: note %q, requests left %d", v.UnlockNote, v.Monitoring.NetworkLocksLeft)
	}
	stays(t, s, 200*time.Millisecond, func(View) bool { return reports.Load() == 1 }, "the lock was reported again after the server had it")
	f.mu.Lock()
	locked, left := f.status.Locked, f.status.NetworkLocksLeft
	f.mu.Unlock()
	if locked != nil || left != 1 {
		t.Fatalf("the server's session: locked %+v, requests left %d", locked, left)
	}
}

// A status the application asked for before the answer to its report came may have been made before the server recorded the lock:
// that it reports no lock does not end it, nor give the student's request back.
func TestAStatusAskedForBeforeTheLockWasRecordedDoesNotEndIt(t *testing.T) {
	f := newFixture(t)
	s, release, reports := networkLockReported(t, f)
	close(release)
	stays(t, s, 200*time.Millisecond, func(v View) bool {
		return v.Locked != nil && v.UnlockNote == "" && v.Monitoring.NetworkLocksLeft == 1
	}, "a status older than the lock's record ended it")
	if v := s.Snapshot(); v.Locked == nil || v.Locked.EventID != lockRecordID || reports.Load() != 1 {
		t.Fatalf("the lock = %+v after %d reports, want the server's record of the one report", v.Locked, reports.Load())
	}
}
