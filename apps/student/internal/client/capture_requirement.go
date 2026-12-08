package client

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"time"
)

type CaptureTestResult struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type captureReport struct {
	id, kind, reason string
	at               time.Time
	incident         uint64
	// session is what had taken the student's session off screen when the capture failed, if anything had.
	session string
}

// detail is what the server is told of the report.
func (r *captureReport) detail() map[string]any {
	detail := map[string]any{"client_report_id": r.id, "client_time": r.at.Format(time.RFC3339Nano), "source": "capture_health", "reason": r.reason, "local_incident": r.incident}
	if r.session != "" {
		detail["session_reason"] = r.session
	}
	return detail
}

// setSessionAway takes what has taken the student's session off screen, and "" when it is back. It is a value kept apart from the
// manager's lock, as the monitor says it with its own lock held.
func (m *captureManager) setSessionAway(reason string) { m.sessionAway.Store(reason) }

// awayNow is what has taken the student's session off screen, and "" while it is on screen.
func (m *captureManager) awayNow() string {
	reason, _ := m.sessionAway.Load().(string)
	return reason
}

func (m *captureManager) reportLocked(kind, reason string) {
	if m.token == "" || m.closed {
		return
	}
	report := &captureReport{id: rand.Text(), kind: kind, reason: reason, at: time.Now().UTC(), incident: m.state.Incident}
	if kind == "capture_failed" {
		// A screen cannot be captured while another user's session has it: the record says so, as it is why the capture failed.
		report.session, _ = m.sessionAway.Load().(string)
	}
	m.reports = append(m.reports, report)
	signal(m.reportWake)
}

// Capture-health reports are not dropped after the ordinary focus FIFO's retry limit.
func (m *captureManager) reportLoop() {
	defer m.wg.Done()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.reportWake:
		}
		delay := m.retryMin
		for {
			m.mu.Lock()
			if len(m.reports) == 0 || m.closed {
				m.mu.Unlock()
				break
			}
			report, base, token := m.reports[0], m.base, m.token
			m.mu.Unlock()
			var reply eventAck
			err := requestJSON(m.ctx, m.http, base, token, http.MethodPost, "/event", struct {
				Type   string         `json:"event_type"`
				Detail map[string]any `json:"detail"`
			}{report.kind, report.detail()}, &reply)
			if err == nil && (reply.ID <= 0 || reply.ServerTime.IsZero()) {
				err = errors.New("invalid capture-log acknowledgment")
			}
			m.mu.Lock()
			if err == nil {
				m.reports = m.reports[1:]
				m.state.ReportError = ""
				delay = m.retryMin
			} else {
				m.state.ReportError = "Capture status has not been acknowledged by the server. Reporting will retry while this app remains open; editing stays locked."
			}
			m.mu.Unlock()
			if err != nil {
				timer := time.NewTimer(delay)
				select {
				case <-m.ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
				delay = min(delay*2, m.retryMax)
			}
		}
	}
}

// test is the retest of a running exam: a failure blocks editing until a later retest succeeds.
func (m *captureManager) test(ctx context.Context) (CaptureTestResult, error) {
	return m.verify(ctx, false)
}

// admit is the capture check of a login. It always takes a fresh real screenshot, whatever an earlier check found, and a
// failure only withholds readiness: nothing was admitted yet, so it is not a capture failure of the exam to log or count.
func (m *captureManager) admit(ctx context.Context) error {
	_, err := m.verify(ctx, true)
	return err
}

func (m *captureManager) verify(ctx context.Context, admission bool) (CaptureTestResult, error) {
	if err := m.beginVerify(admission); err != nil {
		return CaptureTestResult{}, err
	}
	defer m.wg.Done()
	request, cancel := context.WithTimeout(m.ctx, 2*time.Minute)
	stop := context.AfterFunc(ctx, cancel)
	if ctx.Err() != nil {
		cancel()
	}
	defer func() { stop(); cancel() }()
	result, permission, err := m.testCapture(request)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.verifiedLocked(ctx, request, admission, result, permission, err)
}

// beginVerify starts a check, which takes the adapters and no other capture or check in progress. The check of a login drops
// an earlier success first. A check that begins is counted in the manager's wait group.
func (m *captureManager) beginVerify(admission bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx.Err() != nil || m.options.Test == nil || m.options.Capture == nil {
		return errors.New("Native screenshot verification is unavailable.")
	}
	if m.capturing || m.state.Testing || len(m.reports) > 0 {
		return errors.New("Wait for the current capture or server log acknowledgment before retesting.")
	}
	m.state.Testing = true
	if admission {
		// A cached success must not stand in for this check: readiness returns only when this screenshot succeeds.
		m.state.Ready = false
		m.state.Error = ""
	}
	m.wg.Add(1)
	return nil
}

// testCapture takes the test screenshot and reads the capture permission. A screenshot of a size no screen has, or a
// permission that does not allow automatic capture, is a failure.
func (m *captureManager) testCapture(request context.Context) (CaptureTestResult, CapturePermission, error) {
	result, err := m.options.Test(request)
	if err == nil {
		err = request.Err()
	}
	if err == nil && (result.Width <= 0 || result.Height <= 0 || result.Width > 16384 || result.Height > 16384 || int64(result.Width)*int64(result.Height) > 40000000) {
		err = errors.New("invalid screenshot test result")
	}
	var permission CapturePermission
	if err == nil && m.options.Permission != nil {
		permission = m.options.Permission(false)
		if !permission.Supported || (!permission.Granted && !permission.TestRequired) {
			err = errors.New("automatic capture access is unavailable")
		}
	}
	return result, permission, err
}

// verifiedLocked ends a check with what it found. The check also fails when it was cancelled or timed out, or when the
// capture status changed meanwhile. A failed login check only withholds readiness; a failed retest blocks editing. A
// retest that succeeds is reported to the server.
func (m *captureManager) verifiedLocked(ctx, request context.Context, admission bool, result CaptureTestResult, permission CapturePermission, err error) (CaptureTestResult, error) {
	m.state.Testing = false
	if m.closed {
		return CaptureTestResult{}, errors.New("Screenshot test cancelled during shutdown.")
	}
	timedOut := errors.Is(request.Err(), context.DeadlineExceeded) && ctx.Err() == nil
	if err == nil {
		err = request.Err()
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && len(m.reports) > 0 {
		err = errors.New("capture status changed during verification")
	}
	if err != nil && admission {
		m.state.Permission.Granted = false
		return CaptureTestResult{}, admissionError(ctx.Err() != nil, timedOut)
	}
	if err != nil {
		m.failLocked("Screenshot verification failed or was cancelled. Editing requires a successful retest; current answers are preserved.")
		return CaptureTestResult{}, errors.New("Screenshot verification failed or was cancelled. Check permission/display support and retry.")
	}
	m.state.Ready = true
	m.state.Permission = permission
	m.state.Error = ""
	if !admission {
		m.reportLocked("capture_restored", "successful_screenshot_retest")
	}
	return result, nil
}

// admissionError says what the student can do about a failed login capture check. The native error is not shown: it names
// the platform's tools and paths.
func admissionError(cancelled, timedOut bool) error {
	switch {
	case cancelled:
		return errors.New("The screen capture check was cancelled, so the exam did not start. Click Login / resume to try again.")
	case timedOut:
		return errors.New("The screen capture check timed out, so the exam did not start. Approve the screen capture permission dialog when it appears, then click Login / resume again.")
	}
	return errors.New("The app could not capture your screen, so the exam did not start. Allow screen recording for this app in your system settings, check that a display is connected, then click Login / resume again.")
}

func (s *Service) TestScreenshot(ctx context.Context) (CaptureTestResult, error) {
	if !s.loginMu.TryLock() {
		return CaptureTestResult{}, errors.New("A login, load or screenshot test is already running.")
	}
	defer s.loginMu.Unlock()
	s.mu.Lock()
	allowed := s.phase != "complete" && s.pendingSubmit == nil
	s.mu.Unlock()
	if !allowed {
		return CaptureTestResult{}, errors.New("Screenshot retesting is unavailable for a finalized or submitting exam.")
	}
	return s.capture.test(ctx)
}
