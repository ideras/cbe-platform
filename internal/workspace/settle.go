package workspace

import (
	"context"
	"errors"
	"time"

	"exam-platform/internal/runner"
)

// settleRetry is how long the supervisor waits before it tries again to end a failed workspace that it could not end.
const settleRetry = time.Minute

// settle ends a workspace that is not running, one that failed or whose making nobody finished, once its student's time is over
// (decision SLOT-7; the caller holds the session's lock). Nothing else would: its container would hold memory for good, and a
// student who had worked in it would have no final submission.
func (m *Manager) settle(ctx context.Context, info SessionInfo, now time.Time) {
	session := info.SessionID
	if m.isRetired(session) || now.Before(m.settleAfter(session)) {
		return
	}
	m.setSettleAfter(session, now.Add(settleRetry))
	log := m.opts.Logger.With("session", session)
	if info.ReadyAt == nil {
		// The student never got in: the container holds the starter and nothing of theirs. The session stays failed, to say why.
		if err := m.opts.Runner.Remove(ctx, session); err != nil {
			log.Error("workspace: removing the container of a workspace that never started failed", "error", err)
			return
		}
		m.setRetired(session, true)
		return
	}
	status, err := m.opts.Runner.Status(ctx, session)
	switch {
	case errors.Is(err, runner.ErrNotFound) || err == nil && status.State == runner.StateMissing:
		log.Warn("workspace: there is no container to copy the student's files from; the last snapshot is what the server has")
		m.setRetired(session, true)
	case err != nil:
		log.Warn("workspace: the runner did not answer", "error", err)
	default:
		m.freeze(ctx, info)
	}
}

func (m *Manager) settleAfter(session string) time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settling[session]
}

func (m *Manager) setSettleAfter(session string, after time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settling[session] = after
}
