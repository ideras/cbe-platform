package client

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// The calculator's events travel on a queue of their own (D12), never the monitor's focus queue: a burst of
// calculations cannot delay a focus loss or its screenshots. The queue holds at most 1,000 events and retries
// with the monitor's backoff; like the monitor it gives an event up after its attempts (counted as dropped) and
// does not retry 401 or 403. The queue is memory only, like all calculator state: an evaluation is never shown
// without being queued, but a crash or a forced close while offline loses what was queued (Appendix B).
const toolQueueLimit = 1000

type toolEvent struct {
	kind   string
	detail map[string]any
}

type toolQueue struct {
	ctx                context.Context
	http               *http.Client
	mu                 sync.Mutex
	queue              []*toolEvent
	base, token        string
	active             bool
	wake               chan struct{}
	retryMin, retryMax time.Duration
	dropped            int
}

func newToolQueue(ctx context.Context, httpClient *http.Client, retryMin, retryMax time.Duration) *toolQueue {
	return &toolQueue{ctx: ctx, http: httpClient, wake: make(chan struct{}, 1), retryMin: retryMin, retryMax: retryMax}
}

// start aims the queue at the session the student logged in to; a later login re-aims it.
func (q *toolQueue) start(base, token string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.base, q.token, q.active = base, token, true
	signal(q.wake)
}

// enqueue appends an event, or answers false when the queue is full: the caller refuses the evaluation instead
// of dropping the record (D12).
func (q *toolQueue) enqueue(kind string, detail map[string]any) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.queue) >= toolQueueLimit {
		return false
	}
	q.queue = append(q.queue, &toolEvent{kind: kind, detail: detail})
	signal(q.wake)
	return true
}

// full says the queue cannot take another record, so evaluations are refused until it drains.
func (q *toolQueue) full() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.queue) >= toolQueueLimit
}

// queued is how many events wait to be sent.
func (q *toolQueue) queued() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.queue)
}

func (q *toolQueue) run() {
	for {
		select {
		case <-q.ctx.Done():
			return
		case <-q.wake:
		}
		for {
			event, base, token, ok := q.next()
			if !ok {
				break
			}
			stopped, err := q.send(event, base, token)
			if stopped {
				return
			}
			q.sent(event, err)
		}
	}
}

// next is the oldest event to send, with where to send it; false while the queue is not aimed at a session, or is empty.
func (q *toolQueue) next() (*toolEvent, string, string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.active || len(q.queue) == 0 {
		return nil, "", "", false
	}
	return q.queue[0], q.base, q.token, true
}

// send tries to send an event three times, with a growing wait between tries, while the failure is worth retrying. stopped
// says that the application closed meanwhile, so the event was neither sent nor given up.
func (q *toolQueue) send(event *toolEvent, base, token string) (stopped bool, err error) {
	backoff := q.retryMin
	for attempt := 0; attempt < 3; attempt++ {
		if q.ctx.Err() != nil {
			return true, err
		}
		err = q.deliver(event, base, token)
		if err == nil || !retryable(err) || attempt+1 == 3 {
			break
		}
		timer := time.NewTimer(backoff)
		select {
		case <-q.ctx.Done():
			timer.Stop()
			return true, err
		case <-timer.C:
		}
		backoff = min(backoff*2, q.retryMax)
	}
	return false, err
}

// deliver sends an event once. The server must acknowledge it with its record and time.
func (q *toolQueue) deliver(event *toolEvent, base, token string) error {
	var reply eventAck
	err := requestJSON(q.ctx, q.http, base, token, http.MethodPost, "/event", struct {
		Type   string         `json:"event_type"`
		Detail map[string]any `json:"detail"`
	}{event.kind, event.detail}, &reply)
	if err == nil && (reply.ID <= 0 || reply.ServerTime.IsZero()) {
		err = &apiFailure{message: "Event acknowledgment is invalid."}
	}
	return err
}

// sent takes the event off the queue: sent, or given up and counted as dropped.
func (q *toolQueue) sent(event *toolEvent, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.queue) > 0 && q.queue[0] == event {
		q.queue = q.queue[1:]
	}
	if err != nil {
		q.dropped++
	}
}
