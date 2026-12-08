package client

import (
	"net/http"
	"testing"
)

// A heartbeat answered without the server's time was not acknowledged: presence cannot be confirmed, and nothing counts as
// contact with the server.
func TestAHeartbeatAnsweredWithoutTheServersTimeIsNotContact(t *testing.T) {
	f := newFixture(t)
	f.onTelemetry = func(w http.ResponseWriter, _ *http.Request, record telemetryRecord) bool {
		if record.path != "/heartbeat" {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
		return true
	}
	s := monitorClient(t, f, nil)
	loginClient(t, s, f)
	waitMonitor(t, s, func(v MonitoringView) bool { return v.HeartbeatError != "" })
	if v := s.Snapshot().Monitoring; v.HeartbeatAt != nil {
		t.Errorf("a heartbeat was taken as acknowledged at %v", v.HeartbeatAt)
	}
}
