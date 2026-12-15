package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Memory is an in-memory Queue and Inspector. It is safe for concurrent use. The zero value is
// not usable; call NewMemory.
type Memory struct {
	mu      sync.Mutex
	jobs    map[string]*Job
	seq     int
	backoff Backoff
}

var (
	_ Queue     = (*Memory)(nil)
	_ Inspector = (*Memory)(nil)
)

// NewMemory returns an empty queue that retries with the given backoff policy.
func NewMemory(b Backoff) *Memory {
	return &Memory{jobs: map[string]*Job{}, backoff: b}
}

// Enqueue implements Queue.
func (m *Memory) Enqueue(_ context.Context, j Job) (Job, error) {
	if err := validateNew(&j); err != nil {
		return Job{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if j.ID == "" {
		m.seq++
		j.ID = fmt.Sprintf("job-%09d", m.seq)
	}
	if _, dup := m.jobs[j.ID]; dup {
		return Job{}, fmt.Errorf("%w: %s", ErrDuplicate, j.ID)
	}
	j.State, j.Attempts, j.LeaseUntil, j.LeaseHolder, j.LeaseToken = Pending, 0, time.Time{}, "", ""
	j.LastError, j.FinishedAt = "", time.Time{}
	j.RunAt = j.RunAt.UTC()
	j.Payload = compact(j.Payload)
	stored := j
	m.jobs[j.ID] = &stored
	return j, nil
}

func validateNew(j *Job) error {
	switch {
	case j.Kind == "":
		return errors.New("queue: job kind is required")
	case j.RunAt.IsZero():
		return errors.New("queue: job runAt is required")
	case j.MaxAttempts < 0:
		return errors.New("queue: maxAttempts must not be negative")
	case len(j.Payload) > 0 && !json.Valid(j.Payload):
		return errors.New("queue: payload is not valid JSON")
	}
	if j.MaxAttempts == 0 {
		j.MaxAttempts = DefaultMaxAttempts
	}
	return nil
}

// Lease implements Queue.
func (m *Memory) Lease(_ context.Context, worker string, now time.Time, ttl time.Duration) (Job, bool, error) {
	if worker == "" {
		return Job{}, false, errors.New("queue: worker ID is required")
	}
	if ttl <= 0 {
		return Job{}, false, errors.New("queue: lease ttl must be positive")
	}
	now = now.UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLeases(now)
	held := m.heldLockKeys()
	var best *Job
	for _, j := range m.jobs {
		if j.State != Pending || j.RunAt.After(now) || (j.LockKey != "" && held[j.LockKey]) {
			continue
		}
		if best == nil || before(j, best) {
			best = j
		}
	}
	if best == nil {
		return Job{}, false, nil
	}
	best.Attempts++
	best.State = Leased
	best.LeaseUntil = now.Add(ttl)
	best.LeaseHolder = worker
	best.LeaseToken = leaseToken(worker, best.ID, best.Attempts)
	return copyJob(best), true, nil
}

// before orders due jobs: earliest RunAt first, then job ID.
func before(a, b *Job) bool {
	if !a.RunAt.Equal(b.RunAt) {
		return a.RunAt.Before(b.RunAt)
	}
	return a.ID < b.ID
}

// expireLeases returns jobs whose lease ran out to Pending (their attempt is already counted),
// or fails them when that was the last attempt.
func (m *Memory) expireLeases(now time.Time) {
	for _, j := range m.jobs {
		if j.State != Leased || now.Before(j.LeaseUntil) {
			continue
		}
		j.LastError = fmt.Sprintf("lease held by %s expired at %s (attempt %d)", j.LeaseHolder,
			j.LeaseUntil.Format(time.RFC3339), j.Attempts)
		j.LeaseToken = ""
		if j.Attempts >= j.MaxAttempts {
			j.State, j.FinishedAt = Failed, now
			continue
		}
		j.State = Pending
	}
}

func (m *Memory) heldLockKeys() map[string]bool {
	held := map[string]bool{}
	for _, j := range m.jobs {
		if j.State == Leased && j.LockKey != "" {
			held[j.LockKey] = true
		}
	}
	return held
}

// holder returns the job if token names its current, unexpired lease.
func (m *Memory) holder(id, token string, now time.Time) (*Job, error) {
	j, ok := m.jobs[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if j.State != Leased || token == "" || j.LeaseToken != token || !now.Before(j.LeaseUntil) {
		return nil, fmt.Errorf("%w: %s", ErrLeaseLost, id)
	}
	return j, nil
}

// Complete implements Queue.
func (m *Memory) Complete(_ context.Context, id, token string, now time.Time) error {
	now = now.UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	j, err := m.holder(id, token, now)
	if err != nil {
		return err
	}
	j.State, j.FinishedAt, j.LeaseToken, j.LastError = Done, now, "", ""
	return nil
}

// Fail implements Queue.
func (m *Memory) Fail(_ context.Context, id, token string, now time.Time, cause error) error {
	now = now.UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	j, err := m.holder(id, token, now)
	if err != nil {
		return err
	}
	j.LeaseToken = ""
	j.LastError = "failed"
	if cause != nil {
		j.LastError = cause.Error()
	}
	if j.Attempts >= j.MaxAttempts || errors.Is(cause, ErrPermanent) {
		j.State, j.FinishedAt = Failed, now
		return nil
	}
	j.State = Pending
	j.RunAt = now.Add(m.backoff.Delay(j.ID, j.Attempts))
	return nil
}

// Get implements Inspector.
func (m *Memory) Get(_ context.Context, id string) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return Job{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return copyJob(j), nil
}

// NextDue implements Inspector. A pending job whose lock key is held becomes leasable when that
// lease ends, so its due time is the later of its RunAt and the holder's LeaseUntil.
func (m *Memory) NextDue(_ context.Context) (time.Time, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	heldUntil := map[string]time.Time{}
	for _, j := range m.jobs {
		if j.State == Leased && j.LockKey != "" && j.LeaseUntil.After(heldUntil[j.LockKey]) {
			heldUntil[j.LockKey] = j.LeaseUntil
		}
	}
	var next time.Time
	found := false
	for _, j := range m.jobs {
		var t time.Time
		switch j.State {
		case Pending:
			t = j.RunAt
			if h := heldUntil[j.LockKey]; j.LockKey != "" && h.After(t) {
				t = h
			}
		case Leased:
			t = j.LeaseUntil
		default:
			continue
		}
		if !found || t.Before(next) {
			next, found = t, true
		}
	}
	return next, found, nil
}

// Jobs returns copies of all jobs sorted by RunAt, then ID.
func (m *Memory) Jobs() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sortedLocked()
}

func (m *Memory) sortedLocked() []Job {
	out := make([]Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, copyJob(j))
	}
	sort.Slice(out, func(a, b int) bool { return before(&out[a], &out[b]) })
	return out
}

// compact stores payloads in compact form so a snapshot round trip is byte-for-byte stable.
func compact(p json.RawMessage) json.RawMessage {
	if len(p) == 0 {
		return nil
	}
	var b bytes.Buffer
	if err := json.Compact(&b, p); err != nil {
		return append(json.RawMessage(nil), p...)
	}
	return b.Bytes()
}

func copyJob(j *Job) Job {
	c := *j
	c.Payload = append(json.RawMessage(nil), j.Payload...)
	return c
}
