package httpapi

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"exam-platform/internal/service"
)

const throttleStart = "2026-12-03T10:00:00Z"

func throttleClock(t *testing.T) *apiClock {
	t.Helper()
	start, err := time.Parse(time.RFC3339, throttleStart)
	if err != nil {
		t.Fatal(err)
	}
	return &apiClock{now: start}
}

// loginFrom posts a login as if it came from address (a peer, or through the local proxy with forwarded set).
func loginFrom(t *testing.T, router http.Handler, address, forwarded, pin string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"account_number":"20260001","exam_pin":"`+pin+`"}`))
	request.Header.Set("Content-Type", "application/json")
	request.RemoteAddr = address
	if forwarded != "" {
		request.Header.Set("X-Forwarded-For", forwarded)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

// pinSessions accepts the PIN "right" and refuses any other as wrong credentials; it counts the logins it was asked for.
func pinSessions(asked *atomic.Int64) stubSessions {
	return stubSessions{login: func(_ context.Context, account, pin string) (service.LoginResult, error) {
		asked.Add(1)
		if pin != "right" {
			return service.LoginResult{}, service.ErrInvalidCredentials
		}
		now := time.Now()
		return service.LoginResult{Token: "t", SessionID: "s", AccountNumber: account, DeadlineAt: now.Add(time.Hour), ServerTime: now}, nil
	}}
}

func TestWrongPINsFromOneAddressAreStoppedAndComeBackWithTime(t *testing.T) {
	clock := throttleClock(t)
	var asked atomic.Int64
	var logs bytes.Buffer
	router := New(clock, pinSessions(&asked), slog.New(slog.NewTextHandler(&logs, nil)))
	const student = "192.0.2.10:5000"
	for i := range loginBurst {
		if got := loginFrom(t, router, student, "", "wrong").Code; got != http.StatusUnauthorized {
			t.Fatalf("wrong PIN %d: status %d, want 401", i+1, got)
		}
	}
	refused := loginFrom(t, router, student, "", "right")
	if refused.Code != http.StatusTooManyRequests {
		t.Fatalf("after %d wrong PINs the status is %d, want 429", loginBurst, refused.Code)
	}
	if got := refused.Header().Get("Retry-After"); got != "4" {
		t.Fatalf("Retry-After %q, want 4", got)
	}
	if !strings.Contains(refused.Body.String(), "too many logins with a wrong account number or PIN") {
		t.Fatalf("body %s", refused.Body.String())
	}
	if asked.Load() != loginBurst {
		t.Fatalf("the service was asked %d times; a refused login must not reach the PIN", asked.Load())
	}
	// A run of refusals is one line in the log, and it never holds the PIN.
	loginFrom(t, router, student, "", "wrong")
	if n := strings.Count(logs.String(), "login refused"); n != 1 {
		t.Fatalf("logged %d refusals, want 1:\n%s", n, logs.String())
	}
	if strings.Contains(logs.String(), "wrong\"") || strings.Contains(logs.String(), "right") {
		t.Fatalf("the log holds a PIN:\n%s", logs.String())
	}

	// Another address is not held back.
	if got := loginFrom(t, router, "192.0.2.11:5000", "", "right").Code; got != http.StatusOK {
		t.Fatalf("another student's login: status %d", got)
	}

	// Half the wait is not enough; the whole of it gives one attempt back, and a login that works keeps it.
	clock.Set(clock.Now().Add(2 * time.Second))
	if got := loginFrom(t, router, student, "", "right"); got.Code != http.StatusTooManyRequests || got.Header().Get("Retry-After") != "2" {
		t.Fatalf("after 2 s: status %d, Retry-After %q", got.Code, got.Header().Get("Retry-After"))
	}
	clock.Set(clock.Now().Add(2 * time.Second))
	for i := range 5 {
		if got := loginFrom(t, router, student, "", "right").Code; got != http.StatusOK {
			t.Fatalf("right PIN %d after the wait: status %d", i+1, got)
		}
	}
	// The attempt a working login gave back is there for a wrong one, and then the address waits again.
	if got := loginFrom(t, router, student, "", "wrong").Code; got != http.StatusUnauthorized {
		t.Fatalf("wrong PIN after the wait: status %d", got)
	}
	if got := loginFrom(t, router, student, "", "right").Code; got != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429 again", got)
	}

	// A full refill gives the whole burst back.
	clock.Set(clock.Now().Add(loginBurst * loginRefill))
	for i := range loginBurst {
		if got := loginFrom(t, router, student, "", "wrong").Code; got != http.StatusUnauthorized {
			t.Fatalf("after the refill, wrong PIN %d: status %d", i+1, got)
		}
	}
}

func TestOnlyWrongCredentialsSpendAttempts(t *testing.T) {
	clock := throttleClock(t)
	for _, failure := range []error{service.ErrNoCurrentExam, service.ErrAdmissionClosed, service.ErrExamEnded, io.ErrUnexpectedEOF} {
		router := New(clock, stubSessions{login: func(context.Context, string, string) (service.LoginResult, error) {
			return service.LoginResult{}, failure
		}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
		for i := range loginBurst * 2 {
			if got := loginFrom(t, router, "192.0.2.20:1", "", "x").Code; got == http.StatusTooManyRequests {
				t.Fatalf("%v: login %d was throttled", failure, i+1)
			}
		}
	}
	// A request that is not even a login (bad JSON) spends nothing either.
	router := New(clock, stubSessions{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for range loginBurst * 2 {
		request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{`))
		request.Header.Set("Content-Type", "application/json")
		request.RemoteAddr = "192.0.2.21:1"
		router.ServeHTTP(httptest.NewRecorder(), request)
	}
	if got := loginFrom(t, router, "192.0.2.21:1", "", "x").Code; got != http.StatusUnauthorized {
		t.Fatalf("status %d after bad requests, want 401", got)
	}
}

func TestTheProxysForwardedAddressIsTheOneHeldBack(t *testing.T) {
	clock := throttleClock(t)
	var asked atomic.Int64
	router := New(clock, pinSessions(&asked), slog.New(slog.NewTextHandler(io.Discard, nil)))
	// Behind Caddy every request comes from 127.0.0.1; the student is the address the proxy forwarded.
	for range loginBurst {
		loginFrom(t, router, "127.0.0.1:40000", "198.51.100.7", "wrong")
	}
	if got := loginFrom(t, router, "127.0.0.1:40001", "198.51.100.7", "right").Code; got != http.StatusTooManyRequests {
		t.Fatalf("the forwarded address: status %d, want 429", got)
	}
	if got := loginFrom(t, router, "127.0.0.1:40002", "198.51.100.8", "right").Code; got != http.StatusOK {
		t.Fatalf("another student behind the same proxy: status %d", got)
	}
	// A client that is not the proxy cannot pick its own bucket with the header.
	for range loginBurst {
		loginFrom(t, router, "192.0.2.30:1", "203.0.113.1", "wrong")
	}
	if got := loginFrom(t, router, "192.0.2.30:1", "203.0.113.2", "right").Code; got != http.StatusTooManyRequests {
		t.Fatalf("a forged header changed the bucket: status %d", got)
	}
}

func TestConcurrentWrongPINsCannotPassTheBurst(t *testing.T) {
	clock := throttleClock(t)
	var asked atomic.Int64
	router := New(clock, pinSessions(&asked), slog.New(slog.NewTextHandler(io.Discard, nil)))
	var wait sync.WaitGroup
	for range 200 {
		wait.Go(func() { loginFrom(t, router, "192.0.2.40:1", "", "wrong") })
	}
	wait.Wait()
	if asked.Load() != loginBurst {
		t.Fatalf("%d of 200 simultaneous logins reached the PIN, want %d", asked.Load(), loginBurst)
	}
}

func TestThrottleKeys(t *testing.T) {
	for address, want := range map[string]string{
		"192.0.2.1":                 "192.0.2.1",
		"::ffff:192.0.2.1":          "192.0.2.1",
		"2001:db8:1:2:3:4:5:6":      "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff::1":      "2001:db8:1:2::/64",
		"fe80::1%eth0":              "fe80::/64",
		"not an address":            "not an address",
		"2001:db8:1:3:3:4:5:6":      "2001:db8:1:3::/64",
		"2001:0db8:0001:0002::0001": "2001:db8:1:2::/64",
	} {
		if got := throttleKey(address); got != want {
			t.Errorf("throttleKey(%q) = %q, want %q", address, got, want)
		}
	}
}

func TestTheThrottleForgetsIdleAddressesAndSharesOneBucketWhenFull(t *testing.T) {
	clock := throttleClock(t)
	throttle := newLoginThrottle(clock)
	throttle.limit = 3
	for _, address := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"} {
		if ok, _, _ := throttle.take(address); !ok {
			t.Fatalf("%s refused", address)
		}
	}
	// All three are still spending: a fourth address goes into the shared bucket.
	throttle.take("192.0.2.4")
	if _, found := throttle.buckets[""]; !found || len(throttle.buckets) != 4 {
		t.Fatalf("buckets %v", throttle.buckets)
	}
	// Once they have filled up again they are forgotten, and the next address gets a bucket of its own.
	clock.Set(clock.Now().Add(loginRefill))
	throttle.take("192.0.2.5")
	if _, found := throttle.buckets["192.0.2.5"]; !found || len(throttle.buckets) != 1 {
		t.Fatalf("buckets after the refill %v", throttle.buckets)
	}
}
