package queue

import (
	"bytes"
	"context"
	"encoding/json"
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
	j, err := PrepareNew(j)
	if err != nil {
		return Job{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if j.ID == "" {
		m.seq++
		j.ID = FormatID(int64(m.seq))
	}
	if _, dup := m.jobs[j.ID]; dup {
		return Job{}, fmt.Errorf("%w: %s", ErrDuplicate, j.ID)
	}
	stored := j
	m.jobs[j.ID] = &stored
	return j, nil
}

// Lease implements Queue.
func (m *Memory) Lease(_ context.Context, worker string, now time.Time, ttl time.Duration) (Job, bool, error) {
	if err := CheckLease(worker, now, ttl); err != nil {
		return Job{}, false, err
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
	best.LeaseToken = LeaseToken(worker, best.ID, best.Attempts)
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
		j.LastError = ExpiredLeaseText(j.LeaseHolder, j.LeaseUntil, j.Attempts)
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
	if err := CheckTime(now); err != nil {
		return err
	}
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
	if err := CheckTime(now); err != nil {
		return err
	}
	now = now.UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	j, err := m.holder(id, token, now)
	if err != nil {
		return err
	}
	if GivesUp(j.Attempts, j.MaxAttempts, cause) {
		j.State, j.FinishedAt, j.LeaseToken, j.LastError = Failed, now, "", FailureText(cause)
		return nil
	}
	runAt, err := RetryAt(m.backoff, j.ID, j.Attempts, now)
	if err != nil {
		return err
	}
	j.State, j.RunAt, j.LeaseToken, j.LastError = Pending, runAt, "", FailureText(cause)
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
