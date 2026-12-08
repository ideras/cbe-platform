package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// toolServer answers the calculator's events with answer, which is told which request it is (from 1), and counts them.
func toolServer(t *testing.T, answer func(w http.ResponseWriter, n int32)) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer(w, requests.Add(1))
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// runToolQueue runs a queue aimed at server, with retry waits from retryMin, until the test ends or stop is called.
func runToolQueue(t *testing.T, server *httptest.Server, retryMin time.Duration) (q *toolQueue, stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	q = newToolQueue(ctx, server.Client(), retryMin, 4*retryMin)
	done := make(chan struct{})
	go func() { defer close(done); q.run() }()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	q.start(server.URL, "token")
	return q, stop
}

func acknowledge(w http.ResponseWriter, id int64) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"event_log_id": id, "server_time": "2035-01-02T03:04:05Z"})
}

func toolDropped(q *toolQueue) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.dropped
}

// An event the server could not take is tried three times, with a wait between tries; one still not taken is given up and
// counted as dropped. An acknowledgment without the record's number is no acknowledgment. A refusal is not retried.
func TestACalculatorEventIsTriedThreeTimesThenDropped(t *testing.T) {
	for name, c := range map[string]struct {
		answer            func(w http.ResponseWriter, n int32)
		requests, dropped int32
	}{
		"taken on the third try": {func(w http.ResponseWriter, n int32) {
			if n < 3 {
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			acknowledge(w, 7)
		}, 3, 0},
		"never taken":                   {func(w http.ResponseWriter, _ int32) { http.Error(w, "busy", http.StatusServiceUnavailable) }, 3, 1},
		"acknowledged without a record": {func(w http.ResponseWriter, _ int32) { acknowledge(w, 0) }, 3, 1},
		"refused":                       {func(w http.ResponseWriter, _ int32) { http.Error(w, "no", http.StatusForbidden) }, 1, 1},
	} {
		t.Run(name, func(t *testing.T) {
			server, requests := toolServer(t, c.answer)
			q, _ := runToolQueue(t, server, 5*time.Millisecond)
			if !q.enqueue("calc_evaluated", map[string]any{"expression": "1+1"}) {
				t.Fatal("the queue refused the event")
			}
			waitFor(t, "the queue to empty", func() bool { return q.queued() == 0 })
			if got := requests.Load(); got != c.requests {
				t.Errorf("%d requests, want %d", got, c.requests)
			}
			if got := toolDropped(q); got != int(c.dropped) {
				t.Errorf("%d dropped, want %d", got, c.dropped)
			}
		})
	}
}

// The application closing while an event waits to be tried again keeps the event: it is neither sent nor counted as dropped.
func TestAQueueStoppedDuringARetryWaitKeepsItsEvent(t *testing.T) {
	server, requests := toolServer(t, func(w http.ResponseWriter, _ int32) { http.Error(w, "busy", http.StatusServiceUnavailable) })
	q, stop := runToolQueue(t, server, time.Hour)
	q.enqueue("calc_evaluated", map[string]any{"expression": "1+1"})
	waitFor(t, "the first try", func() bool { return requests.Load() == 1 })
	stop()
	if q.queued() != 1 || toolDropped(q) != 0 || requests.Load() != 1 {
		t.Errorf("queued %d, dropped %d, requests %d", q.queued(), toolDropped(q), requests.Load())
	}
}
