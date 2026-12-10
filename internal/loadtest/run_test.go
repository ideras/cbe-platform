package loadtest

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// A class whose students each stop at a different step before the work: each one's reason is in the log, and none of them is counted ready.
func TestStudentsWhoCannotWorkAreSaidAndNotCounted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			var login struct {
				Account string `json:"account_number"`
			}
			_ = json.NewDecoder(r.Body).Decode(&login)
			if login.Account == "A1" {
				http.Error(w, "refused", http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"session_token": "tok-" + login.Account, "session_id": "s-" + login.Account})
		case "/heartbeat":
		case "/workspace/ws":
			workspace(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	var mu sync.Mutex
	var logs []string
	result, err := Run(context.Background(), Config{Server: server.URL, PIN: "1234", Accounts: []string{"A1", "B1", "C1", "D1", "E1"},
		Duration: 100 * time.Millisecond, Ramp: 10 * time.Millisecond, ReadyWait: 5 * time.Second, Heartbeat: 10 * time.Millisecond,
		Logf: func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, strings.TrimSpace(fmt.Sprintf(format, args...)))
			mu.Unlock()
		}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Students != 5 || result.Ready != 0 {
		t.Errorf("%d students, %d ready; want 5 and 0", result.Students, result.Ready)
	}
	mu.Lock()
	said := strings.Join(logs, "\n")
	mu.Unlock()
	for _, want := range []string{"A1: /login: 403 refused", "B1: ", "C1: the workspace is failed", "D1: the workspace is ended",
		"E1: the connection ended", "0 of 5 students are working; the steady state starts"} {
		if !strings.Contains(said, want) {
			t.Errorf("the log has no %q:\n%s", want, said)
		}
	}
}

// workspace is the WebSocket of a student's workspace, as each account of the test has it: B1's is refused, C1's has failed, D1's says a
// few things and then that it has ended, and E1's ends at once.
func workspace(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "tok-B1" {
		http.NotFound(w, r)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ctx := r.Context()
	send := func(message map[string]any) {
		data, _ := json.Marshal(message)
		_ = conn.Write(ctx, websocket.MessageText, data)
	}
	switch token {
	case "tok-C1":
		send(map[string]any{"type": "ws.status", "state": "failed"})
	case "tok-D1":
		_ = conn.Write(ctx, websocket.MessageBinary, []byte{0, 1})
		_ = conn.Write(ctx, websocket.MessageBinary, append(binary.BigEndian.AppendUint32(nil, 1), "$ "...))
		_ = conn.Write(ctx, websocket.MessageText, []byte("not JSON"))
		send(map[string]any{"id": 99, "ok": true})
		send(map[string]any{"type": "ws.agent_restarted"})
		send(map[string]any{"type": "agent.error", "code": "RATE"})
		send(map[string]any{"type": "ws.status", "state": "ended"})
	case "tok-E1":
		_ = conn.Close(websocket.StatusNormalClosure, "gone")
		return
	}
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			return
		}
	}
}
