package httpapi

import (
	"math"
	"net/netip"
	"sync"
	"time"

	"exam-platform/internal/clock"
)

// The exam PIN is shared by the whole class and is often six digits, so the server must not let anyone try PINs as fast as it can
// answer. Each address the logins come from has a bucket of attempts: a login with a wrong PIN or an account that is not on the
// roster takes one, and one comes back every loginRefill. An address whose bucket is empty is told to wait (429, Retry-After) and
// the server does not even look at the PIN.
//
// The numbers are for a classroom. A lab whose students all reach the server from one address (a school's NAT in front of the
// cloud server) can mistype 30 PINs at once; if all 40 of them type a PIN written wrong on the board, the last ten wait up to 40
// seconds to be told so, and the first login with the right PIN waits at most 4 seconds (a login that works gives its attempt
// back, so the next one does not wait). Guessing a six-digit PIN from one address takes about three weeks on average.
const (
	loginBurst  = 30
	loginRefill = 4 * time.Second
	// loginAddresses is how many addresses are remembered; past it, the buckets that are full again are forgotten, and if all are
	// still in use the new addresses share one bucket, so that a flood of addresses cannot grow the memory without end.
	loginAddresses = 1 << 16
)

type loginThrottle struct {
	clock   clock.Clock
	burst   float64
	refill  time.Duration
	limit   int
	mu      sync.Mutex
	buckets map[string]*loginBucket
}

type loginBucket struct {
	tokens float64
	at     time.Time
	// warned says the address was already logged as stopped, so a long run of refused attempts is one line in the log.
	warned bool
}

func newLoginThrottle(clock clock.Clock) *loginThrottle {
	return &loginThrottle{clock: clock, burst: loginBurst, refill: loginRefill, limit: loginAddresses, buckets: map[string]*loginBucket{}}
}

// throttleKey is the bucket an address belongs to: the address itself, or for IPv6 its /64, which one computer can fill with
// addresses of its own.
func throttleKey(address string) string {
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return address
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is6() {
		prefix, _ := ip.Prefix(64)
		return prefix.String()
	}
	return ip.String()
}

// take reserves an attempt for address. It answers whether there was one and, when there was not, how long until there is;
// first says this is the first refusal since the address last had attempts left (for the log). A reserved attempt is spent:
// the caller gives it back with refund when the login did not fail on the account or the PIN.
func (t *loginThrottle) take(address string) (ok bool, wait time.Duration, first bool) {
	key := throttleKey(address)
	now := t.clock.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	bucket := t.bucket(key, now)
	if bucket.tokens >= 1 {
		bucket.tokens--
		bucket.warned = false
		return true, 0, false
	}
	first = !bucket.warned
	bucket.warned = true
	return false, time.Duration((1 - bucket.tokens) * float64(t.refill)), first
}

// refund gives back the attempt take reserved, for a login that succeeded or failed for a reason other than the credentials.
func (t *loginThrottle) refund(address string) {
	key := throttleKey(address)
	now := t.clock.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	bucket := t.bucket(key, now)
	bucket.tokens = math.Min(t.burst, bucket.tokens+1)
}

// bucket is the address's bucket, filled up to now. The caller holds the lock.
func (t *loginThrottle) bucket(key string, now time.Time) *loginBucket {
	bucket, found := t.buckets[key]
	if !found {
		if len(t.buckets) >= t.limit {
			t.forgetFull(now)
		}
		if len(t.buckets) >= t.limit {
			key = ""
			if bucket, found = t.buckets[key]; found {
				t.fill(bucket, now)
				return bucket
			}
		}
		bucket = &loginBucket{tokens: t.burst, at: now}
		t.buckets[key] = bucket
		return bucket
	}
	t.fill(bucket, now)
	return bucket
}

func (t *loginThrottle) fill(bucket *loginBucket, now time.Time) {
	if elapsed := now.Sub(bucket.at); elapsed > 0 {
		bucket.tokens = math.Min(t.burst, bucket.tokens+float64(elapsed)/float64(t.refill))
		bucket.at = now
	}
}

// forgetFull drops the buckets that have filled up again: such an address is in the same state as one never seen.
func (t *loginThrottle) forgetFull(now time.Time) {
	for key, bucket := range t.buckets {
		t.fill(bucket, now)
		if bucket.tokens >= t.burst {
			delete(t.buckets, key)
		}
	}
}

// retryAfterSeconds is wait in whole seconds, rounded up, for the Retry-After header.
func retryAfterSeconds(wait time.Duration) int64 {
	return max(1, int64(math.Ceil(wait.Seconds())))
}
