// Package queue is the durable job queue of ADR-0002: scheduled test runs are enqueued as jobs,
// leased by workers, and completed or failed with deterministic, reproducible retries.
//
// Guarantees of every implementation:
//
//   - Lease hands out the earliest due job (RunAt <= now), ties broken by job ID, so the order is
//     stable and testable.
//   - A job is held by at most one unexpired lease. A lease that expires (a crashed or stalled
//     worker) makes the job leasable again, and that lease still counts as an attempt.
//   - Jobs that share a non-empty LockKey (one tenant) never hold unexpired leases at the same
//     time, so two campaigns never interfere with each other's ground truth.
//   - Complete and Fail are accepted only from the current lease holder, before its lease expires.
//   - Fail retries with exponential backoff plus jitter derived from (job ID, attempt), so the
//     retry times are the same on every replay. After MaxAttempts the job fails permanently.
//
// Time is always passed in by the caller; nothing here reads the wall clock.
//
// Memory is the in-process implementation used by the CLI, tests and a customer-run worker
// without a database. A Postgres implementation (SELECT … FOR UPDATE SKIP LOCKED) can implement
// the same interfaces.
package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/detrand"
)

// State is the lifecycle state of a job.
type State string

const (
	// Pending jobs wait for RunAt and a free lock key.
	Pending State = "pending"
	// Leased jobs are held by a worker until LeaseUntil.
	Leased State = "leased"
	// Done jobs completed successfully.
	Done State = "done"
	// Failed jobs used up their attempts or failed with a permanent error.
	Failed State = "failed"
)

// DefaultMaxAttempts is used when a job is enqueued with MaxAttempts 0.
const DefaultMaxAttempts = 3

// Job is one unit of work. The field set follows ADR-0002.
type Job struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	Payload     json.RawMessage `json:"payload,omitempty"`
	RunAt       time.Time       `json:"runAt"`
	Attempts    int             `json:"attempts"`
	MaxAttempts int             `json:"maxAttempts"`
	LeaseUntil  time.Time       `json:"leaseUntil,omitzero"`
	LockKey     string          `json:"lockKey,omitempty"`
	State       State           `json:"state"`
	LastError   string          `json:"lastError,omitempty"`
	// LeaseHolder is the worker holding the current or last lease.
	LeaseHolder string `json:"leaseHolder,omitempty"`
	// LeaseToken identifies one lease. Complete and Fail must present it.
	LeaseToken string `json:"leaseToken,omitempty"`
	// FinishedAt is set when the job reaches Done or Failed.
	FinishedAt time.Time `json:"finishedAt,omitzero"`
}

// Active reports whether the job may still run (pending or leased).
func (j Job) Active() bool { return j.State == Pending || j.State == Leased }

// Queue is the ADR-0002 job queue interface.
type Queue interface {
	// Enqueue adds a job in state Pending. An empty ID is assigned by the queue. A job ID that
	// already exists is rejected with ErrDuplicate, which makes enqueueing idempotent for callers
	// that derive IDs deterministically.
	Enqueue(ctx context.Context, j Job) (Job, error)
	// Lease gives worker the earliest due job for ttl, or ok=false when none is leasable.
	Lease(ctx context.Context, worker string, now time.Time, ttl time.Duration) (j Job, ok bool, err error)
	// Complete marks a leased job done. token is the LeaseToken returned by Lease.
	Complete(ctx context.Context, id, token string, now time.Time) error
	// Fail records a failed attempt and schedules a retry, or fails the job permanently when its
	// attempts are used up or cause wraps ErrPermanent.
	Fail(ctx context.Context, id, token string, now time.Time, cause error) error
}

// Inspector reads job state without changing it.
type Inspector interface {
	// Get returns a copy of the job, or ErrNotFound.
	Get(ctx context.Context, id string) (Job, error)
	// NextDue returns the earliest time at which a job may become leasable: the RunAt of a
	// pending job or the LeaseUntil of a leased one. ok is false when no job is active.
	NextDue(ctx context.Context) (t time.Time, ok bool, err error)
}

var (
	// ErrDuplicate is returned by Enqueue for an ID that already exists.
	ErrDuplicate = errors.New("queue: job ID already exists")
	// ErrNotFound is returned for an unknown job ID.
	ErrNotFound = errors.New("queue: job not found")
	// ErrLeaseLost is returned by Complete and Fail when the caller does not hold an unexpired
	// lease on the job (wrong token, lease expired, or the job is no longer leased).
	ErrLeaseLost = errors.New("queue: caller does not hold an unexpired lease on the job")
	// ErrPermanent marks a failure that retrying cannot fix. Wrap it with Permanent.
	ErrPermanent = errors.New("permanent failure")
)

// Permanent wraps err so that Fail does not retry the job.
func Permanent(err error) error { return fmt.Errorf("%w: %w", ErrPermanent, err) }

// Backoff is the retry policy: the delay after attempt n (n >= 1) is
// min(Base·2^(n-1), Max) plus a jitter in [0, delay/2] whole milliseconds, drawn from
// detrand seeded by (job ID, n).
type Backoff struct {
	Base time.Duration `json:"base"`
	Max  time.Duration `json:"max"`
}

// DefaultBackoff retries after about 1, 2, 4 … minutes, at most one hour (before jitter).
var DefaultBackoff = Backoff{Base: time.Minute, Max: time.Hour}

// Delay returns the retry delay after the given attempt of job id. It is a pure function.
func (b Backoff) Delay(id string, attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := b.Base
	if d <= 0 {
		d = DefaultBackoff.Base
	}
	limit := b.Max
	if limit < d {
		limit = d
	}
	for i := 1; i < attempt && d < limit; i++ {
		d *= 2
	}
	if d > limit {
		d = limit
	}
	src := detrand.NewFromStrings("queue-backoff", id, strconv.Itoa(attempt))
	jitterMS := src.IntN(int(d/2/time.Millisecond) + 1)
	return d + time.Duration(jitterMS)*time.Millisecond
}

// leaseToken is deterministic: one token per (worker, job, attempt). attempt increases with every
// lease, so a re-lease after expiry always gets a new token.
func leaseToken(worker, id string, attempt int) string {
	return worker + "/" + id + "/" + strconv.Itoa(attempt)
}
