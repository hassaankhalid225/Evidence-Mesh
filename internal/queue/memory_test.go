package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
)

func mustEnqueue(t *testing.T, q *Memory, j Job) Job {
	t.Helper()
	got, err := q.Enqueue(ctx, j)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func mustLease(t *testing.T, q *Memory, worker string, now time.Time) Job {
	t.Helper()
	j, ok, err := q.Lease(ctx, worker, now, time.Minute)
	if err != nil || !ok {
		t.Fatalf("lease at %s: ok=%v err=%v", now, ok, err)
	}
	return j
}

func expectNone(t *testing.T, q *Memory, now time.Time) {
	t.Helper()
	if j, ok, err := q.Lease(ctx, "w", now, time.Minute); err != nil || ok {
		t.Fatalf("expected no leasable job at %s, got %s (err %v)", now, j.ID, err)
	}
}

func TestEnqueueValidation(t *testing.T) {
	q := NewMemory(DefaultBackoff)
	bad := []Job{
		{RunAt: t0},
		{Kind: "run"},
		{Kind: "run", RunAt: t0, MaxAttempts: -1},
		{Kind: "run", RunAt: t0, Payload: json.RawMessage("{not json")},
	}
	for i, j := range bad {
		if _, err := q.Enqueue(ctx, j); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	j := mustEnqueue(t, q, Job{Kind: "run", RunAt: t0, State: Done, Attempts: 7})
	if j.ID != "job-000000001" || j.State != Pending || j.Attempts != 0 || j.MaxAttempts != DefaultMaxAttempts {
		t.Errorf("enqueued job not normalised: %+v", j)
	}
	if _, err := q.Enqueue(ctx, Job{ID: j.ID, Kind: "run", RunAt: t0}); !errors.Is(err, ErrDuplicate) {
		t.Errorf("duplicate ID: %v", err)
	}
	if _, err := q.Get(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get unknown: %v", err)
	}
	if _, _, err := q.Lease(ctx, "", t0, time.Minute); err == nil {
		t.Error("lease without worker accepted")
	}
	if _, _, err := q.Lease(ctx, "w", t0, 0); err == nil {
		t.Error("lease with zero ttl accepted")
	}
}

func TestLeaseOrder(t *testing.T) {
	q := NewMemory(DefaultBackoff)
	mustEnqueue(t, q, Job{ID: "c", Kind: "run", RunAt: t0.Add(time.Minute)})
	mustEnqueue(t, q, Job{ID: "b", Kind: "run", RunAt: t0})
	mustEnqueue(t, q, Job{ID: "a", Kind: "run", RunAt: t0})
	mustEnqueue(t, q, Job{ID: "future", Kind: "run", RunAt: t0.Add(time.Hour)})
	var got []string
	for {
		j, ok, err := q.Lease(ctx, "w", t0.Add(2*time.Minute), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		got = append(got, j.ID)
	}
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("lease order %v, want %v (future job must wait)", got, want)
	}
	for _, id := range got {
		j, _ := q.Get(ctx, id)
		if err := q.Complete(ctx, id, j.LeaseToken, t0.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	next, ok, _ := q.NextDue(ctx)
	if !ok || !next.Equal(t0.Add(time.Hour)) {
		t.Errorf("NextDue = %s %v, want the future job's runAt", next, ok)
	}
}

func TestNextDueIncludesLeaseExpiry(t *testing.T) {
	q := NewMemory(DefaultBackoff)
	if _, ok, _ := q.NextDue(ctx); ok {
		t.Fatal("empty queue has a next due time")
	}
	mustEnqueue(t, q, Job{ID: "a", Kind: "run", RunAt: t0, LockKey: "k"})
	mustEnqueue(t, q, Job{ID: "b", Kind: "run", RunAt: t0, LockKey: "k"})
	mustLease(t, q, "w", t0)
	// b is due at t0 but blocked by a's lease on the same lock key until t0+1m.
	if next, ok, _ := q.NextDue(ctx); !ok || !next.Equal(t0.Add(time.Minute)) {
		t.Errorf("NextDue = %s, want lease expiry", next)
	}
}

func TestLockKeyExclusion(t *testing.T) {
	q := NewMemory(DefaultBackoff)
	mustEnqueue(t, q, Job{ID: "a1", Kind: "run", RunAt: t0, LockKey: "tenant-a"})
	mustEnqueue(t, q, Job{ID: "a2", Kind: "run", RunAt: t0, LockKey: "tenant-a"})
	mustEnqueue(t, q, Job{ID: "b1", Kind: "run", RunAt: t0.Add(time.Second), LockKey: "tenant-b"})
	first := mustLease(t, q, "w1", t0.Add(time.Second))
	second := mustLease(t, q, "w2", t0.Add(time.Second))
	if first.ID != "a1" || second.ID != "b1" {
		t.Fatalf("leased %s then %s, want a1 then b1 (a2 blocked by tenant-a)", first.ID, second.ID)
	}
	expectNone(t, q, t0.Add(time.Second))
	if err := q.Complete(ctx, first.ID, first.LeaseToken, t0.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if j := mustLease(t, q, "w1", t0.Add(2*time.Second)); j.ID != "a2" {
		t.Errorf("after a1 completed leased %s, want a2", j.ID)
	}
}

func TestLeaseExpiryAndStaleComplete(t *testing.T) {
	q := NewMemory(DefaultBackoff)
	mustEnqueue(t, q, Job{ID: "a", Kind: "run", RunAt: t0, LockKey: "tenant"})
	mustEnqueue(t, q, Job{ID: "b", Kind: "run", RunAt: t0, LockKey: "tenant"})
	crashed := mustLease(t, q, "crashed", t0)
	expectNone(t, q, t0.Add(59*time.Second)) // lease still held: the lock key blocks b
	again := mustLease(t, q, "w2", t0.Add(time.Minute))
	if again.ID != "a" || again.Attempts != 2 || again.LeaseToken == crashed.LeaseToken {
		t.Fatalf("re-lease after expiry: %+v", again)
	}
	if again.LastError == "" {
		t.Error("expired lease not recorded in lastError")
	}
	if err := q.Complete(ctx, "a", crashed.LeaseToken, t0.Add(61*time.Second)); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("stale holder Complete: %v", err)
	}
	if err := q.Fail(ctx, "a", crashed.LeaseToken, t0.Add(61*time.Second), errors.New("x")); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("stale holder Fail: %v", err)
	}
	// The current holder whose lease has itself expired is rejected too.
	if err := q.Complete(ctx, "a", again.LeaseToken, t0.Add(2*time.Minute)); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("expired holder Complete: %v", err)
	}
	if err := q.Complete(ctx, "missing", "t", t0); !errors.Is(err, ErrNotFound) {
		t.Errorf("Complete unknown: %v", err)
	}
	if err := q.Complete(ctx, "b", "", t0); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("Complete of a pending job: %v", err)
	}
}

func TestExpiredLeaseOnLastAttemptFails(t *testing.T) {
	q := NewMemory(DefaultBackoff)
	mustEnqueue(t, q, Job{ID: "a", Kind: "run", RunAt: t0, MaxAttempts: 1})
	mustLease(t, q, "crashed", t0)
	expectNone(t, q, t0.Add(time.Hour))
	if j, _ := q.Get(ctx, "a"); j.State != Failed || j.FinishedAt.IsZero() {
		t.Errorf("job after its only lease expired: %+v", j)
	}
}

func TestFailBackoffAndMaxAttempts(t *testing.T) {
	b := Backoff{Base: time.Minute, Max: 3 * time.Minute}
	q := NewMemory(b)
	mustEnqueue(t, q, Job{ID: "flaky", Kind: "run", RunAt: t0, MaxAttempts: 4})
	now := t0
	var delays []time.Duration
	for attempt := 1; attempt <= 4; attempt++ {
		j := mustLease(t, q, "w", now)
		if j.Attempts != attempt {
			t.Fatalf("attempt %d reported as %d", attempt, j.Attempts)
		}
		if err := q.Fail(ctx, j.ID, j.LeaseToken, now, fmt.Errorf("boom %d", attempt)); err != nil {
			t.Fatal(err)
		}
		got, _ := q.Get(ctx, "flaky")
		if attempt == 4 {
			if got.State != Failed || got.LastError != "boom 4" {
				t.Fatalf("after last attempt: %+v", got)
			}
			break
		}
		d := got.RunAt.Sub(now)
		if d != b.Delay("flaky", attempt) {
			t.Fatalf("attempt %d: delay %s, policy says %s", attempt, d, b.Delay("flaky", attempt))
		}
		expectNone(t, q, got.RunAt.Add(-time.Millisecond))
		delays = append(delays, d)
		now = got.RunAt
	}
	floors := []time.Duration{time.Minute, 2 * time.Minute, 3 * time.Minute}
	for i, d := range delays {
		if d < floors[i] || d > floors[i]+floors[i]/2 {
			t.Errorf("delay %d = %s, want in [%s, %s]", i+1, d, floors[i], floors[i]+floors[i]/2)
		}
	}
}

func TestBackoffDeterministic(t *testing.T) {
	b := DefaultBackoff
	// Golden values pin the algorithm: retry times must be reproducible across versions.
	got := []time.Duration{b.Delay("job-a", 1), b.Delay("job-a", 2), b.Delay("job-a", 3), b.Delay("job-b", 1), b.Delay("job-a", 30)}
	again := []time.Duration{b.Delay("job-a", 1), b.Delay("job-a", 2), b.Delay("job-a", 3), b.Delay("job-b", 1), b.Delay("job-a", 30)}
	if !reflect.DeepEqual(got, again) {
		t.Fatalf("backoff not reproducible: %v vs %v", got, again)
	}
	if got[0] == got[3] {
		t.Error("different jobs should get different jitter")
	}
	if got[4] < time.Hour || got[4] > 90*time.Minute {
		t.Errorf("capped delay %s outside [1h, 1h30m]", got[4])
	}
	want := goldenDelays
	if !reflect.DeepEqual(got, want) {
		t.Errorf("backoff changed: got %#v want %#v", got, want)
	}
	if d := (Backoff{}).Delay("x", 0); d < time.Minute || d > 90*time.Second {
		t.Errorf("zero policy delay %s, want default base", d)
	}
}

func TestPermanentFailure(t *testing.T) {
	q := NewMemory(DefaultBackoff)
	mustEnqueue(t, q, Job{ID: "a", Kind: "run", RunAt: t0, MaxAttempts: 5})
	j := mustLease(t, q, "w", t0)
	if err := q.Fail(ctx, j.ID, j.LeaseToken, t0, Permanent(errors.New("bad spec"))); err != nil {
		t.Fatal(err)
	}
	if got, _ := q.Get(ctx, "a"); got.State != Failed || got.Attempts != 1 {
		t.Errorf("permanent failure retried: %+v", got)
	}
	mustEnqueue(t, q, Job{ID: "b", Kind: "run", RunAt: t0})
	j = mustLease(t, q, "w", t0)
	if err := q.Fail(ctx, j.ID, j.LeaseToken, t0, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := q.Get(ctx, "b"); got.State != Pending || got.LastError != "failed" {
		t.Errorf("nil cause: %+v", got)
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "queue.json")
	q, err := LoadFile(path, DefaultBackoff) // missing file → empty queue
	if err != nil {
		t.Fatal(err)
	}
	mustEnqueue(t, q, Job{Kind: "run", RunAt: t0, LockKey: "t", Payload: json.RawMessage(`{"stream":"s"}`)})
	mustEnqueue(t, q, Job{Kind: "run", RunAt: t0.Add(time.Hour)})
	leased := mustLease(t, q, "crashed", t0)
	if err := q.SaveFile(path); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := LoadFile(path, DefaultBackoff)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(q.Jobs(), r.Jobs()) {
		t.Fatalf("round trip changed jobs:\n%+v\n%+v", q.Jobs(), r.Jobs())
	}
	if err := r.SaveFile(path); err != nil {
		t.Fatal(err)
	}
	if second, _ := os.ReadFile(path); string(first) != string(second) {
		t.Error("snapshot bytes not stable")
	}
	// After a restart the crashed worker's lease expires and the job runs again.
	j := mustLease(t, r, "w2", t0.Add(time.Hour))
	if j.ID != leased.ID || j.Attempts != 2 {
		t.Errorf("after restart leased %+v", j)
	}
	if j := mustEnqueue(t, r, Job{Kind: "run", RunAt: t0}); j.ID != "job-000000003" {
		t.Errorf("sequence not restored: %s", j.ID)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

func TestLoadFileRejectsBadSnapshots(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"unknown-field": `{"version":1,"seq":0,"jobs":[],"extra":1}`,
		"version":       `{"version":2,"seq":0,"jobs":[]}`,
		"state":         `{"version":1,"seq":0,"jobs":[{"id":"a","kind":"run","runAt":"2026-12-15T09:00:00Z","maxAttempts":1,"state":"weird"}]}`,
		"no-id":         `{"version":1,"seq":0,"jobs":[{"kind":"run","runAt":"2026-12-15T09:00:00Z","maxAttempts":1,"state":"pending"}]}`,
		"attempts":      `{"version":1,"seq":0,"jobs":[{"id":"a","kind":"run","runAt":"2026-12-15T09:00:00Z","maxAttempts":0,"state":"pending"}]}`,
		"duplicate":     `{"version":1,"seq":0,"jobs":[{"id":"a","kind":"run","runAt":"2026-12-15T09:00:00Z","maxAttempts":1,"state":"pending"},{"id":"a","kind":"run","runAt":"2026-12-15T09:00:00Z","maxAttempts":1,"state":"pending"}]}`,
		"not-json":      `{`,
	}
	for name, body := range cases {
		p := filepath.Join(dir, name+".json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFile(p, DefaultBackoff); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := LoadFile(dir, DefaultBackoff); err == nil {
		t.Error("directory accepted as snapshot")
	}
}

// TestConcurrentWorkers runs many workers against one queue under -race and checks that no job
// is run twice at the same time, no two jobs with one lock key overlap, and every job finishes.
func TestConcurrentWorkers(t *testing.T) {
	q := NewMemory(Backoff{Base: time.Millisecond, Max: 4 * time.Millisecond})
	const jobs, keys, workers = 120, 5, 12
	for i := 0; i < jobs; i++ {
		mustEnqueue(t, q, Job{ID: fmt.Sprintf("j%03d", i), Kind: "run", RunAt: t0, LockKey: fmt.Sprintf("tenant-%d", i%keys), MaxAttempts: 10})
	}
	var (
		mu         sync.Mutex
		runningJob = map[string]bool{}
		runningKey = map[string]bool{}
		completed  = map[string]int{}
		violations atomic.Int32
		wg         sync.WaitGroup
	)
	enter := func(j Job) {
		mu.Lock()
		defer mu.Unlock()
		if runningJob[j.ID] || runningKey[j.LockKey] {
			violations.Add(1)
		}
		runningJob[j.ID], runningKey[j.LockKey] = true, true
	}
	leave := func(j Job, done bool) {
		mu.Lock()
		defer mu.Unlock()
		delete(runningJob, j.ID)
		delete(runningKey, j.LockKey)
		if done {
			completed[j.ID]++
		}
	}
	start := time.Now()
	now := func() time.Time { return t0.Add(time.Since(start)) }
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker string) {
			defer wg.Done()
			idle := 0
			for idle < 200 {
				j, ok, err := q.Lease(ctx, worker, now(), time.Hour)
				if err != nil {
					violations.Add(1)
					return
				}
				if !ok {
					idle++
					time.Sleep(time.Millisecond)
					continue
				}
				idle = 0
				enter(j)
				time.Sleep(100 * time.Microsecond)
				fail := j.Attempts == 1 && j.ID[len(j.ID)-1] == '7' // some jobs fail once, then retry
				leave(j, !fail)
				if fail {
					err = q.Fail(ctx, j.ID, j.LeaseToken, now(), errors.New("transient"))
				} else {
					err = q.Complete(ctx, j.ID, j.LeaseToken, now())
				}
				if err != nil {
					violations.Add(1)
				}
			}
		}(fmt.Sprintf("worker-%02d", w))
	}
	wg.Wait()
	if v := violations.Load(); v != 0 {
		t.Fatalf("%d exclusion violations or queue errors", v)
	}
	for _, j := range q.Jobs() {
		if j.State != Done || completed[j.ID] != 1 {
			t.Errorf("job %s: state %s, completed %d times", j.ID, j.State, completed[j.ID])
		}
	}
}

var goldenDelays = []time.Duration{
	89740 * time.Millisecond, 134892 * time.Millisecond, 334889 * time.Millisecond,
	88033 * time.Millisecond, 5154072 * time.Millisecond,
}
