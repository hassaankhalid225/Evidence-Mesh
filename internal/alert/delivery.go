package alert

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Delivery retries (PRD FR-ALR-03: "retried with backoff, and their delivery history visible").
//
// A delivery is one alert to one destination. Its ID (DeliveryKey) is derived from the alert ID
// and the destination's name, so it is the same for every attempt, in every dispatch and after a
// restart: the signed webhook sends it as the Idempotency-Key header. Within one dispatch a
// delivery is attempted up to RetryPolicy.MaxAttempts times with exponential backoff and jitter;
// a Retry-After answer is honoured. Errors that retrying cannot fix (HTTP 4xx other than 408 and
// 429, a refused redirect, an SMTP 5xx answer, a message the destination cannot take) end the
// delivery at once in the terminal state "failed"; so does a delivery still failing GiveUpAfter
// after its first attempt. Every attempt is recorded in the delivery history (history.go).

// Error classes recorded in the delivery history.
const (
	ClassNetwork     = "network"      // connection refused, DNS, reset: retried
	ClassTimeout     = "timeout"      // no answer in time: retried
	ClassHTTP408     = "http-408"     // the receiver timed out reading the request: retried
	ClassRateLimited = "rate-limited" // HTTP 429: retried, Retry-After honoured
	ClassHTTP5xx     = "http-5xx"     // retried, Retry-After honoured (503)
	ClassHTTP4xx     = "http-4xx"     // refused (bad signature, unknown hook, ...): not retried
	ClassHTTPOther   = "http-other"   // 1xx/3xx (redirects are not followed): not retried
	ClassSMTPTemp    = "smtp-transient"
	ClassSMTPPerm    = "smtp-permanent"
	ClassRejected    = "rejected" // the message cannot be sent as it is (too large, bad config): not retried
	// ClassDestinationRefused: the destination resolves to an address alerts may not reach
	// (private, loopback, link-local, …; destination.go): not retried.
	ClassDestinationRefused = "destination-refused"
	ClassOther              = "other" // anything else: retried
)

// HTTPError is a non-2xx answer from a receiver.
type HTTPError struct {
	Status int
	// RetryAfter is the raw Retry-After header value, if any.
	RetryAfter string
	// Detail is at most 200 printable bytes of the answer, with the endpoint removed.
	Detail string
}

func (e *HTTPError) Error() string {
	return strings.TrimSpace(fmt.Sprintf("receiver answered %d %s", e.Status, e.Detail))
}

// PermanentError marks an error that retrying cannot fix.
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

// Permanent wraps err so that it is not retried.
func Permanent(err error) error { return &PermanentError{Err: err} }

// Classify returns an error's class, the HTTP status (0 when none), whether a retry can help,
// and the raw Retry-After value of an HTTP answer.
func Classify(err error) (class string, status int, retryable bool, retryAfter string) {
	var he *HTTPError
	var pe *PermanentError
	var te *textproto.Error
	var ne net.Error
	switch {
	case errors.Is(err, ErrDestinationRefused):
		return ClassDestinationRefused, 0, false, ""
	case errors.As(err, &pe):
		return ClassRejected, 0, false, ""
	case errors.As(err, &he):
		switch s := he.Status; {
		case s == http.StatusRequestTimeout:
			return ClassHTTP408, s, true, he.RetryAfter
		case s == http.StatusTooManyRequests:
			return ClassRateLimited, s, true, he.RetryAfter
		case s >= 500 && s <= 599:
			return ClassHTTP5xx, s, true, he.RetryAfter
		case s >= 400 && s <= 499:
			return ClassHTTP4xx, s, false, ""
		default:
			return ClassHTTPOther, s, false, ""
		}
	case errors.As(err, &te):
		if te.Code >= 500 {
			return ClassSMTPPerm, 0, false, ""
		}
		return ClassSMTPTemp, 0, true, ""
	case errors.Is(err, context.DeadlineExceeded):
		return ClassTimeout, 0, true, ""
	case errors.As(err, &ne):
		if ne.Timeout() {
			return ClassTimeout, 0, true, ""
		}
		return ClassNetwork, 0, true, ""
	}
	return ClassOther, 0, true, ""
}

// ParseRetryAfter reads a Retry-After value (RFC 9110 §10.2.3: delay-seconds or an HTTP-date)
// relative to now. It returns false for an absent or malformed value; a date in the past is 0.
func ParseRetryAfter(v string, now time.Time) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		if n < 0 {
			return 0, false
		}
		if n > int64(24*time.Hour/time.Second) {
			n = int64(24 * time.Hour / time.Second) // cap absurd values; the delivery is deferred anyway
		}
		return time.Duration(n) * time.Second, true
	}
	t, err := http.ParseTime(v)
	if err != nil {
		return 0, false
	}
	return max(t.Sub(now), 0), true
}

// RetryPolicy bounds the retries of one delivery.
type RetryPolicy struct {
	// MaxAttempts per delivery per dispatch, the first included (1: no retry).
	MaxAttempts int
	// BaseDelay is the backoff before the second attempt; it doubles per attempt up to MaxDelay.
	BaseDelay, MaxDelay time.Duration
	// MaxRetryAfter is the longest Retry-After waited for within a dispatch. A longer one ends
	// the dispatch's attempts ("deferred"); the next dispatch does not try before it has passed.
	MaxRetryAfter time.Duration
	// GiveUpAfter: a delivery still failing this long after its first attempt becomes "failed"
	// (terminal) and stops holding back the alert cursor. 0: never.
	GiveUpAfter time.Duration
}

// DefaultRetryPolicy: 4 attempts per dispatch (waits of about 1, 2 and 4 seconds), Retry-After up
// to 2 minutes honoured in place, terminal after 24 hours.
var DefaultRetryPolicy = RetryPolicy{MaxAttempts: 4, BaseDelay: time.Second, MaxDelay: 30 * time.Second,
	MaxRetryAfter: 2 * time.Minute, GiveUpAfter: 24 * time.Hour}

// NoRetry makes one attempt per dispatch and never gives up (the behaviour before retries).
var NoRetry = RetryPolicy{MaxAttempts: 1}

// Backoff returns the wait after failed attempt n (1-based): an exponential step
// d = min(MaxDelay, BaseDelay·2^(n-1)) with "equal jitter", d/2 + r·d/2 for r in [0, 1).
func (p RetryPolicy) Backoff(n int, r float64) time.Duration {
	d := p.BaseDelay
	for i := 1; i < n && (p.MaxDelay <= 0 || d < p.MaxDelay); i++ {
		d *= 2
	}
	if p.MaxDelay > 0 && d > p.MaxDelay {
		d = p.MaxDelay
	}
	half := d / 2
	return half + time.Duration(r*float64(d-half))
}

// Clock is the time source of a Dispatcher (a fake one in tests).
type Clock interface {
	Now() time.Time
	// Sleep waits d or until ctx is done.
	Sleep(ctx context.Context, d time.Duration) error
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }
func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// RealClock is the wall clock.
var RealClock Clock = realClock{}

// defaultRand is the jitter source outside tests. Jitter only spreads retries in time; it
// decides nothing (ground rule 5).
func defaultRand() float64 { return rand.Float64() } // #nosec G404 -- retry jitter, not a secret

// DeliveryKey is the ID of the delivery of alert alertID to destination: the first 16 bytes
// (hex) of SHA-256("delivery:v1:" + alertID + NUL + destination). It is the same for every
// attempt, so receivers can deduplicate on it (the webhook's Idempotency-Key).
func DeliveryKey(alertID, destination string) string {
	sum := sha256.Sum256([]byte("delivery:v1:" + alertID + "\x00" + destination))
	return hex.EncodeToString(sum[:16])
}

type deliveryKeyCtx struct{}

// WithDeliveryKey passes a delivery's key to the sink that sends it.
func WithDeliveryKey(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, deliveryKeyCtx{}, key)
}

// deliveryKeyFrom returns the key set by WithDeliveryKey, or DeliveryKey(alertID, name).
func deliveryKeyFrom(ctx context.Context, alertID, name string) string {
	if k, ok := ctx.Value(deliveryKeyCtx{}).(string); ok && k != "" {
		return k
	}
	return DeliveryKey(alertID, name)
}

var urlRE = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>]+`)

// maxErrorText caps the error text kept in the delivery history.
const maxErrorText = 300

// Redact makes an error text safe for the delivery history and logs: every URL is replaced by
// "[url]" (a webhook or chat URL can carry its credential in the path or query), control
// characters are dropped and the text is capped.
func Redact(s string) string {
	s = urlRE.ReplaceAllString(s, "[url]")
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x20 && c != 0x7f {
			b = append(b, c)
		}
	}
	s = string(b)
	if len(s) > maxErrorText {
		s = strings.ToValidUTF8(s[:maxErrorText], "") + "..."
	}
	return s
}
