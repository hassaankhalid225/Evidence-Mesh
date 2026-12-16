package queue

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The functions in this file are the queue rules that do not depend on storage. Memory uses
// them, and so does every other implementation (internal/queue/pgqueue), so that validation, job
// IDs, lease tokens, error texts and retry decisions cannot drift apart. The shared conformance
// suite (internal/queue/queuetest) checks the rest of the behaviour.

var (
	// MinTime and MaxTime bound every time a queue accepts or stores: the range of int64
	// nanoseconds since the Unix epoch (1677-09-21 to 2262-04-11), which every implementation
	// stores exactly.
	MinTime = time.Unix(0, math.MinInt64).UTC()
	MaxTime = time.Unix(0, math.MaxInt64).UTC()
)

// InRange reports whether t lies within [MinTime, MaxTime].
func InRange(t time.Time) bool { return !t.Before(MinTime) && !t.After(MaxTime) }

// checkText rejects strings that a database text column cannot hold: invalid UTF-8 and NUL.
func checkText(what, s string) error {
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return fmt.Errorf("queue: %s must be valid UTF-8 without NUL characters", what)
	}
	return nil
}

// PrepareNew validates a job for Enqueue and returns it normalised: MaxAttempts 0 becomes
// DefaultMaxAttempts, the lease and outcome fields are cleared, the state is Pending, RunAt is in
// UTC and the payload is compact JSON (nil when empty). The ID is left as given; an empty ID is
// assigned by the implementation with FormatID.
func PrepareNew(j Job) (Job, error) {
	switch {
	case j.Kind == "":
		return Job{}, errors.New("queue: job kind is required")
	case j.RunAt.IsZero():
		return Job{}, errors.New("queue: job runAt is required")
	case !InRange(j.RunAt):
		return Job{}, errors.New("queue: job runAt is outside the supported range (years 1678 to 2262)")
	case j.MaxAttempts < 0:
		return Job{}, errors.New("queue: maxAttempts must not be negative")
	case j.MaxAttempts > math.MaxInt32:
		return Job{}, errors.New("queue: maxAttempts is too large")
	case len(j.Payload) > 0 && !json.Valid(j.Payload):
		return Job{}, errors.New("queue: payload is not valid JSON")
	}
	for _, f := range []struct{ what, s string }{{"job ID", j.ID}, {"job kind", j.Kind}, {"lock key", j.LockKey}} {
		if err := checkText(f.what, f.s); err != nil {
			return Job{}, err
		}
	}
	if j.MaxAttempts == 0 {
		j.MaxAttempts = DefaultMaxAttempts
	}
	j.State, j.Attempts, j.LeaseUntil, j.LeaseHolder, j.LeaseToken = Pending, 0, time.Time{}, "", ""
	j.LastError, j.FinishedAt = "", time.Time{}
	j.RunAt = j.RunAt.UTC()
	j.Payload = compact(j.Payload)
	return j, nil
}

// CheckLease validates the arguments of Lease.
func CheckLease(worker string, now time.Time, ttl time.Duration) error {
	switch {
	case worker == "":
		return errors.New("queue: worker ID is required")
	case ttl <= 0:
		return errors.New("queue: lease ttl must be positive")
	case !InRange(now) || !InRange(now.Add(ttl)) || now.Add(ttl).Before(now):
		return errors.New("queue: lease time is outside the supported range (years 1678 to 2262)")
	}
	return checkText("worker ID", worker)
}

// FormatID is the ID of the n-th job enqueued without an ID.
func FormatID(n int64) string { return fmt.Sprintf("job-%09d", n) }

// LeaseToken is deterministic: one token per (worker, job, attempt). attempt increases with every
// lease, so a re-lease after expiry always gets a new token.
func LeaseToken(worker, id string, attempt int) string {
	return worker + "/" + id + "/" + strconv.Itoa(attempt)
}

// ExpiredLeaseText is the LastError recorded when a lease runs out.
func ExpiredLeaseText(holder string, until time.Time, attempt int) string {
	return fmt.Sprintf("lease held by %s expired at %s (attempt %d)", holder, until.UTC().Format(time.RFC3339), attempt)
}

// FailureText is the LastError recorded by Fail: the cause's message ("failed" for a nil cause),
// with invalid UTF-8 and NUL characters replaced by U+FFFD so every implementation can store it.
func FailureText(cause error) string {
	if cause == nil {
		return "failed"
	}
	s := strings.ToValidUTF8(cause.Error(), "�")
	return strings.ReplaceAll(s, "\x00", "�")
}

// GivesUp reports whether Fail ends the job for good: its attempts are used up or the cause wraps
// ErrPermanent.
func GivesUp(attempts, maxAttempts int, cause error) bool {
	return attempts >= maxAttempts || errors.Is(cause, ErrPermanent)
}

// CheckTime rejects a time outside [MinTime, MaxTime] passed to Complete or Fail.
func CheckTime(now time.Time) error {
	if !InRange(now) {
		return errors.New("queue: time is outside the supported range (years 1678 to 2262)")
	}
	return nil
}

// RetryAt is when Fail schedules the next attempt of job id after attempt number attempts:
// now plus the backoff delay.
func RetryAt(b Backoff, id string, attempts int, now time.Time) (time.Time, error) {
	t := now.Add(b.Delay(id, attempts))
	if !InRange(t) {
		return time.Time{}, errors.New("queue: retry time is outside the supported range (years 1678 to 2262)")
	}
	return t, nil
}
