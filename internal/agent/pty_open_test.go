//go:build linux

package agent

import (
	"testing"

	"exam-platform/internal/agentproto"
)

// A terminal whose program cannot be started is refused, and the agent goes on.
func TestATerminalWhoseShellCannotBeStartedIsRefused(t *testing.T) {
	r := startAgent(t, func(c *Config) { c.Shell = "/nonexistent/shell" })
	c := r.dial(t)
	doFails(t, c, &agentproto.PTYOpen{Header: agentproto.Header{Type: agentproto.TypePTYOpen}, Cols: 80, Rows: 24}, agentproto.CodeUnavailable)
	open(t, c, "true")
}
