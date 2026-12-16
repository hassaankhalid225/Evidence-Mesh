// Package queuetest is the conformance suite of the ADR-0002 job queue. Every implementation
// (queue.Memory, pgqueue.Queue) runs the same behavioural cases, so their semantics cannot drift:
// lease order, lease expiry, per-lock-key exclusion, holder checks, deterministic backoff, max
// attempts, permanent failures, NextDue, and a long differential transcript compared step by step
// with queue.Memory. The concurrency cases are meant to run under -race.
package queuetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/detrand"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
)

// Queue is what the suite tests: the ADR-0002 interface plus read access.
type Queue interface {
	queue.Queue
	queue.Inspector
}

// Factory returns a new, empty queue that retries with backoff b. It is called once per case.
type Factory func(t *testing.T, b queue.Backoff) Queue

var (
	ctx = context.Background()
	// T0 is the start of simulated time in every case.
	T0 = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
)

// Run runs every conformance case against queues made by newQueue.
func Run(t *testing.T, newQueue Factory) {
	cases := []struct {
		name string
		fn   func(*testing.T, Factory)
	}{
		{"EnqueueValidation", testEnqueueValidation},
		{"LeaseOrder", testLeaseOrder},
		{"NextDueIncludesLeaseExpiry", testNextDueIncludesLeaseExpiry},
		{"LockKeyExclusion", testLockKeyExclusion},
		{"LeaseExpiryAndStaleComplete", testLeaseExpiryAndStaleComplete},
		{"ExpiredLeaseOnLastAttemptFails", testExpiredLeaseOnLastAttemptFails},
		{"FailBackoffAndMaxAttempts", testFailBackoffAndMaxAttempts},
		{"PermanentFailure", testPermanentFailure},
		{"StoredExactly", testStoredExactly},
		{"Transcript", testTranscript},
		{"ConcurrentLeaseOnce", testConcurrentLeaseOnce},
		{"ConcurrentLockKey", testConcurrentLockKey},
		{"ConcurrentWorkers", testConcurrentWorkers},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.fn(t, newQueue) })
	}
}

func mustEnqueue(t *testing.T, q Queue, j queue.Job) queue.Job {
	t.Helper()
	got, err := q.Enqueue(ctx, j)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func mustLease(t *testing.T, q Queue, worker string, now time.Time) queue.Job {
	t.Helper()
	j, ok, err := q.Lease(ctx, worker, now, time.Minute)
	if err != nil || !ok {
		t.Fatalf("lease at %s: ok=%v err=%v", now, ok, err)
	}
	return j
}

func mustGet(t *testing.T, q Queue, id string) queue.Job {
	t.Helper()
	j, err := q.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func expectNone(t *testing.T, q Queue, now time.Time) {
	t.Helper()
	if j, ok, err := q.Lease(ctx, "w", now, time.Minute); err != nil || ok {
		t.Fatalf("expected no leasable job at %s, got %s (err %v)", now, j.ID, err)
	}
}

func testEnqueueValidation(t *testing.T, newQueue Factory) {
	q := newQueue(t, queue.DefaultBackoff)
	bad := []queue.Job{
		{RunAt: T0},
		{Kind: "run"},
		{Kind: "run", RunAt: T0, MaxAttempts: -1},
		{Kind: "run", RunAt: T0, Payload: json.RawMessage("{not json")},
		{Kind: "run", RunAt: time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC)},
		{Kind: "run", RunAt: time.Date(1600, 1, 1, 0, 0, 0, 0, time.UTC)},
		{ID: "nul\x00id", Kind: "run", RunAt: T0},
		{Kind: "r\xffun", RunAt: T0},
		{Kind: "run", RunAt: T0, LockKey: "k\x00"},
	}
	for i, j := range bad {
		if _, err := q.Enqueue(ctx, j); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	j := mustEnqueue(t, q, queue.Job{Kind: "run", RunAt: T0, State: queue.Done, Attempts: 7, LeaseToken: "x", LastError: "e"})
	if j.ID != "job-000000001" || j.State != queue.Pending || j.Attempts != 0 || j.MaxAttempts != queue.DefaultMaxAttempts ||
		j.LeaseToken != "" || j.LastError != "" {
		t.Errorf("enqueued job not normalised: %+v", j)
	}
	if got := mustGet(t, q, j.ID); !reflect.DeepEqual(got, j) {
		t.Errorf("Get after Enqueue:\n got %+v\nwant %+v", got, j)
	}
	if j2 := mustEnqueue(t, q, queue.Job{Kind: "run", RunAt: T0}); j2.ID != "job-000000002" {
		t.Errorf("second assigned ID %s", j2.ID)
	}
	if _, err := q.Enqueue(ctx, queue.Job{ID: j.ID, Kind: "run", RunAt: T0}); !errors.Is(err, queue.ErrDuplicate) {
		t.Errorf("duplicate ID: %v", err)
	}
	if _, err := q.Get(ctx, "nope"); !errors.Is(err, queue.ErrNotFound) {
		t.Errorf("Get unknown: %v", err)
	}
	if _, _, err := q.Lease(ctx, "", T0, time.Minute); err == nil {
		t.Error("lease without worker accepted")
	}
	if _, _, err := q.Lease(ctx, "w", T0, 0); err == nil {
		t.Error("lease with zero ttl accepted")
	}
	if _, _, err := q.Lease(ctx, "w\x00", T0, time.Minute); err == nil {
		t.Error("lease with a NUL in the worker ID accepted")
	}
	if _, _, err := q.Lease(ctx, "w", queue.MaxTime, time.Minute); err == nil {
		t.Error("lease ending after MaxTime accepted")
	}
}

func testLeaseOrder(t *testing.T, newQueue Factory) {
	q := newQueue(t, queue.DefaultBackoff)
	mustEnqueue(t, q, queue.Job{ID: "c", Kind: "run", RunAt: T0.Add(time.Minute)})
	mustEnqueue(t, q, queue.Job{ID: "b", Kind: "run", RunAt: T0})
	mustEnqueue(t, q, queue.Job{ID: "a", Kind: "run", RunAt: T0})
	// Ties are broken by byte order of the ID, as Go compares strings: "Z" < "a" < "é".
	mustEnqueue(t, q, queue.Job{ID: "é", Kind: "run", RunAt: T0})
	mustEnqueue(t, q, queue.Job{ID: "Z", Kind: "run", RunAt: T0})
	mustEnqueue(t, q, queue.Job{ID: "future", Kind: "run", RunAt: T0.Add(time.Hour)})
	var got []string
	for {
		j, ok, err := q.Lease(ctx, "w", T0.Add(2*time.Minute), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		got = append(got, j.ID)
	}
	if want := []string{"Z", "a", "b", "é", "c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("lease order %v, want %v (future job must wait)", got, want)
	}
	for _, id := range got {
		j := mustGet(t, q, id)
		if err := q.Complete(ctx, id, j.LeaseToken, T0.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	next, ok, _ := q.NextDue(ctx)
	if !ok || !next.Equal(T0.Add(time.Hour)) {
		t.Errorf("NextDue = %s %v, want the future job's runAt", next, ok)
	}
}

func testNextDueIncludesLeaseExpiry(t *testing.T, newQueue Factory) {
	q := newQueue(t, queue.DefaultBackoff)
	if _, ok, err := q.NextDue(ctx); ok || err != nil {
		t.Fatalf("empty queue has a next due time (err %v)", err)
	}
	mustEnqueue(t, q, queue.Job{ID: "a", Kind: "run", RunAt: T0, LockKey: "k"})
	mustEnqueue(t, q, queue.Job{ID: "b", Kind: "run", RunAt: T0, LockKey: "k"})
	mustLease(t, q, "w", T0)
	// b is due at T0 but blocked by a's lease on the same lock key until T0+1m.
	if next, ok, _ := q.NextDue(ctx); !ok || !next.Equal(T0.Add(time.Minute)) {
		t.Errorf("NextDue = %s, want lease expiry", next)
	}
}

func testLockKeyExclusion(t *testing.T, newQueue Factory) {
	q := newQueue(t, queue.DefaultBackoff)
	mustEnqueue(t, q, queue.Job{ID: "a1", Kind: "run", RunAt: T0, LockKey: "tenant-a"})
	mustEnqueue(t, q, queue.Job{ID: "a2", Kind: "run", RunAt: T0, LockKey: "tenant-a"})
	mustEnqueue(t, q, queue.Job{ID: "b1", Kind: "run", RunAt: T0.Add(time.Second), LockKey: "tenant-b"})
	first := mustLease(t, q, "w1", T0.Add(time.Second))
	second := mustLease(t, q, "w2", T0.Add(time.Second))
	if first.ID != "a1" || second.ID != "b1" {
		t.Fatalf("leased %s then %s, want a1 then b1 (a2 blocked by tenant-a)", first.ID, second.ID)
	}
	expectNone(t, q, T0.Add(time.Second))
	if err := q.Complete(ctx, first.ID, first.LeaseToken, T0.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if j := mustLease(t, q, "w1", T0.Add(2*time.Second)); j.ID != "a2" {
		t.Errorf("after a1 completed leased %s, want a2", j.ID)
	}
}

func testLeaseExpiryAndStaleComplete(t *testing.T, newQueue Factory) {
	q := newQueue(t, queue.DefaultBackoff)
	mustEnqueue(t, q, queue.Job{ID: "a", Kind: "run", RunAt: T0, LockKey: "tenant"})
	mustEnqueue(t, q, queue.Job{ID: "b", Kind: "run", RunAt: T0, LockKey: "tenant"})
	crashed := mustLease(t, q, "crashed", T0)
	expectNone(t, q, T0.Add(59*time.Second)) // lease still held: the lock key blocks b
	again := mustLease(t, q, "w2", T0.Add(time.Minute))
	if again.ID != "a" || again.Attempts != 2 || again.LeaseToken == crashed.LeaseToken {
		t.Fatalf("re-lease after expiry: %+v", again)
	}
	if want := queue.ExpiredLeaseText("crashed", T0.Add(time.Minute), 1); again.LastError != want {
		t.Errorf("expired lease recorded as %q, want %q", again.LastError, want)
	}
	if err := q.Complete(ctx, "a", crashed.LeaseToken, T0.Add(61*time.Second)); !errors.Is(err, queue.ErrLeaseLost) {
		t.Errorf("stale holder Complete: %v", err)
	}
	if err := q.Fail(ctx, "a", crashed.LeaseToken, T0.Add(61*time.Second), errors.New("x")); !errors.Is(err, queue.ErrLeaseLost) {
		t.Errorf("stale holder Fail: %v", err)
	}
	// The current holder whose lease has itself expired is rejected too.
	if err := q.Complete(ctx, "a", again.LeaseToken, T0.Add(2*time.Minute)); !errors.Is(err, queue.ErrLeaseLost) {
		t.Errorf("expired holder Complete: %v", err)
	}
	if err := q.Complete(ctx, "missing", "t", T0); !errors.Is(err, queue.ErrNotFound) {
		t.Errorf("Complete unknown: %v", err)
	}
	if err := q.Fail(ctx, "missing", "t", T0, nil); !errors.Is(err, queue.ErrNotFound) {
		t.Errorf("Fail unknown: %v", err)
	}
	if err := q.Complete(ctx, "b", "", T0); !errors.Is(err, queue.ErrLeaseLost) {
		t.Errorf("Complete of a pending job: %v", err)
	}
}

func testExpiredLeaseOnLastAttemptFails(t *testing.T, newQueue Factory) {
	q := newQueue(t, queue.DefaultBackoff)
	mustEnqueue(t, q, queue.Job{ID: "a", Kind: "run", RunAt: T0, MaxAttempts: 1})
	mustLease(t, q, "crashed", T0)
	expectNone(t, q, T0.Add(time.Hour))
	if j := mustGet(t, q, "a"); j.State != queue.Failed || !j.FinishedAt.Equal(T0.Add(time.Hour)) {
		t.Errorf("job after its only lease expired: %+v", j)
	}
	if _, ok, _ := q.NextDue(ctx); ok {
		t.Error("NextDue reports a failed job")
	}
}

func testFailBackoffAndMaxAttempts(t *testing.T, newQueue Factory) {
	b := queue.Backoff{Base: time.Minute, Max: 3 * time.Minute}
	q := newQueue(t, b)
	mustEnqueue(t, q, queue.Job{ID: "flaky", Kind: "run", RunAt: T0, MaxAttempts: 4})
	now := T0
	var delays []time.Duration
	for attempt := 1; attempt <= 4; attempt++ {
		j := mustLease(t, q, "w", now)
		if j.Attempts != attempt {
			t.Fatalf("attempt %d reported as %d", attempt, j.Attempts)
		}
		if err := q.Fail(ctx, j.ID, j.LeaseToken, now, fmt.Errorf("boom %d", attempt)); err != nil {
			t.Fatal(err)
		}
		got := mustGet(t, q, "flaky")
		if attempt == 4 {
			if got.State != queue.Failed || got.LastError != "boom 4" || !got.FinishedAt.Equal(now) {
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

func testPermanentFailure(t *testing.T, newQueue Factory) {
	q := newQueue(t, queue.DefaultBackoff)
	mustEnqueue(t, q, queue.Job{ID: "a", Kind: "run", RunAt: T0, MaxAttempts: 5})
	j := mustLease(t, q, "w", T0)
	if err := q.Fail(ctx, j.ID, j.LeaseToken, T0, queue.Permanent(errors.New("bad spec"))); err != nil {
		t.Fatal(err)
	}
	if got := mustGet(t, q, "a"); got.State != queue.Failed || got.Attempts != 1 || got.LastError != "permanent failure: bad spec" {
		t.Errorf("permanent failure retried: %+v", got)
	}
	mustEnqueue(t, q, queue.Job{ID: "b", Kind: "run", RunAt: T0})
	j = mustLease(t, q, "w", T0)
	if err := q.Fail(ctx, j.ID, j.LeaseToken, T0, nil); err != nil {
		t.Fatal(err)
	}
	if got := mustGet(t, q, "b"); got.State != queue.Pending || got.LastError != "failed" {
		t.Errorf("nil cause: %+v", got)
	}
	j = mustLease(t, q, "w", T0.Add(time.Hour))
	if err := q.Fail(ctx, j.ID, j.LeaseToken, T0.Add(time.Hour), errors.New("bad \xff byte and \x00 NUL")); err != nil {
		t.Fatal(err)
	}
	if got := mustGet(t, q, "b"); got.LastError != "bad � byte and � NUL" {
		t.Errorf("unstorable error text kept as %q", got.LastError)
	}
}

// testStoredExactly checks that a job comes back from Get exactly as Enqueue returned it:
// nanosecond times, compact payload, UTC.
func testStoredExactly(t *testing.T, newQueue Factory) {
	q := newQueue(t, queue.DefaultBackoff)
	local := time.FixedZone("PKT", 5*3600)
	cases := []queue.Job{
		{ID: "ns", Kind: "run", RunAt: T0.Add(123456789 * time.Nanosecond).In(local), LockKey: "k",
			Payload: json.RawMessage("{ \"stream\" : \"s\",\n \"n\": [1, 2] }"), MaxAttempts: 7},
		{ID: "empty", Kind: "confirm", RunAt: queue.MinTime, Payload: json.RawMessage("")},
		{ID: "max", Kind: "run", RunAt: queue.MaxTime},
	}
	for _, c := range cases {
		j := mustEnqueue(t, q, c)
		if got := mustGet(t, q, c.ID); !reflect.DeepEqual(got, j) {
			t.Errorf("%s: stored\n %+v\nenqueued\n %+v", c.ID, got, j)
		}
	}
	if j := mustGet(t, q, "ns"); string(j.Payload) != `{"stream":"s","n":[1,2]}` || j.RunAt.Location() != time.UTC {
		t.Errorf("payload %s, location %s", j.Payload, j.RunAt.Location())
	}
	if j := mustGet(t, q, "empty"); j.Payload != nil {
		t.Errorf("empty payload stored as %q", j.Payload)
	}
	leased := mustLease(t, q, "w", T0.Add(time.Second+987*time.Nanosecond))
	if got := mustGet(t, q, leased.ID); !reflect.DeepEqual(got, leased) {
		t.Errorf("Get after Lease:\n got %+v\nwant %+v", got, leased)
	}
}

// step is one operation of the differential transcript and what it returned.
type step struct {
	Op      string
	Job     queue.Job
	OK      bool
	Err     string
	NextDue time.Time
	HasNext bool
}

// transcript runs a fixed pseudo-random sequence of operations (derived from detrand, so the
// same on every run) and records every result.
func transcript(q Queue, n int) ([]step, []queue.Job) {
	src := detrand.NewFromStrings("queuetest-transcript", "v1")
	now := T0
	ids := []string{"", "j00", "j01", "j02", "j03", "j04", "j05", "j06", "j07"}
	keys := []string{"", "tenant-1", "tenant-2"}
	workers := []string{"w1", "w2", "w3"}
	ttls := []time.Duration{30 * time.Second, time.Minute, 5 * time.Minute}
	var tokens []string
	known := map[string]bool{}
	errText := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	causes := []error{nil, errors.New("transient"), queue.Permanent(errors.New("bad"))}
	var steps []step
	for i := 0; i < n; i++ {
		now = now.Add(time.Duration(src.IntN(40))*time.Second + time.Duration(src.IntN(1000))*time.Nanosecond)
		var s step
		switch op := src.IntN(10); {
		case op < 3:
			id := detrand.Pick(src, ids)
			j := queue.Job{ID: id, Kind: "run", RunAt: now.Add(time.Duration(src.IntN(150)-30) * time.Second),
				LockKey: detrand.Pick(src, keys), MaxAttempts: src.IntN(4)}
			if src.IntN(2) == 0 {
				j.Payload = json.RawMessage(fmt.Sprintf(`{ "step": %d }`, i))
			}
			s.Op = fmt.Sprintf("enqueue %q key %q runAt %s max %d", id, j.LockKey, j.RunAt.Format(time.RFC3339Nano), j.MaxAttempts)
			got, err := q.Enqueue(ctx, j)
			s.Job, s.Err = got, errText(err)
			if err == nil {
				known[got.ID] = true
			}
		case op < 6:
			w, ttl := detrand.Pick(src, workers), detrand.Pick(src, ttls)
			s.Op = fmt.Sprintf("lease %s ttl %s at %s", w, ttl, now.Format(time.RFC3339Nano))
			j, ok, err := q.Lease(ctx, w, now, ttl)
			s.Job, s.OK, s.Err = j, ok, errText(err)
			if ok {
				tokens = append(tokens, j.LeaseToken)
			}
		default:
			if len(tokens) == 0 {
				continue
			}
			tok := tokens[len(tokens)-1-src.IntN(min(len(tokens), 3))] // mostly recent, sometimes stale
			id := strings.Split(tok, "/")[1]
			if op < 8 {
				s.Op = fmt.Sprintf("complete %s at %s", tok, now.Format(time.RFC3339Nano))
				s.Err = errText(q.Complete(ctx, id, tok, now))
			} else {
				cause := detrand.Pick(src, causes)
				s.Op = fmt.Sprintf("fail %s (%v) at %s", tok, cause, now.Format(time.RFC3339Nano))
				s.Err = errText(q.Fail(ctx, id, tok, now, cause))
			}
		}
		next, ok, err := q.NextDue(ctx)
		if err != nil {
			s.Err += " / NextDue: " + err.Error()
		}
		s.NextDue, s.HasNext = next, ok
		steps = append(steps, s)
	}
	var final []queue.Job
	ordered := make([]string, 0, len(known))
	for id := range known {
		ordered = append(ordered, id)
	}
	sort.Strings(ordered)
	for _, id := range ordered {
		j, err := q.Get(ctx, id)
		if err != nil {
			j = queue.Job{ID: id, LastError: "Get: " + err.Error()}
		}
		final = append(final, j)
	}
	return steps, final
}

// testTranscript runs the same operations against the queue under test and against queue.Memory
// and requires identical results at every step.
func testTranscript(t *testing.T, newQueue Factory) {
	b := queue.Backoff{Base: 10 * time.Second, Max: 2 * time.Minute}
	const n = 400
	got, gotJobs := transcript(newQueue(t, b), n)
	want, wantJobs := transcript(queue.NewMemory(b), n)
	if len(got) != len(want) {
		t.Fatalf("%d steps, reference has %d", len(got), len(want))
	}
	leases := 0
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("step %d differs from queue.Memory:\n got %+v\nwant %+v", i, got[i], want[i])
		}
		if want[i].OK {
			leases++
		}
	}
	if !reflect.DeepEqual(gotJobs, wantJobs) {
		t.Fatalf("final jobs differ from queue.Memory:\n got %+v\nwant %+v", gotJobs, wantJobs)
	}
	if leases < 20 || len(wantJobs) < 8 {
		t.Fatalf("transcript too thin: %d leases, %d jobs", leases, len(wantJobs))
	}
}

// testConcurrentLeaseOnce: many goroutines lease at the same instant; every job is handed out
// exactly once and nothing is lost.
func testConcurrentLeaseOnce(t *testing.T, newQueue Factory) {
	q := newQueue(t, queue.DefaultBackoff)
	const jobs, workers = 60, 10
	for i := 0; i < jobs; i++ {
		mustEnqueue(t, q, queue.Job{ID: fmt.Sprintf("once-%03d", i), Kind: "run", RunAt: T0})
	}
	var (
		mu     sync.Mutex
		leased = map[string]int{}
		errs   atomic.Int32
		wg     sync.WaitGroup
		start  = make(chan struct{})
	)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker string) {
			defer wg.Done()
			<-start
			for misses := 0; misses < 20; {
				j, ok, err := q.Lease(ctx, worker, T0, time.Hour)
				if err != nil {
					errs.Add(1)
					return
				}
				if !ok {
					misses++ // another worker may hold the only remaining rows for a moment
					time.Sleep(time.Millisecond)
					continue
				}
				mu.Lock()
				leased[j.ID]++
				mu.Unlock()
			}
		}(fmt.Sprintf("w%02d", w))
	}
	close(start)
	wg.Wait()
	if errs.Load() != 0 {
		t.Fatalf("%d lease errors", errs.Load())
	}
	if len(leased) != jobs {
		t.Errorf("%d distinct jobs leased, want %d", len(leased), jobs)
	}
	for id, n := range leased {
		if n != 1 {
			t.Errorf("job %s leased %d times", id, n)
		}
	}
}

// testConcurrentLockKey: many goroutines race for jobs of one lock key; exactly one wins each
// round, and the next job of the key is leasable only after the winner completes.
func testConcurrentLockKey(t *testing.T, newQueue Factory) {
	q := newQueue(t, queue.DefaultBackoff)
	const jobs, workers = 5, 10
	for i := 0; i < jobs; i++ {
		mustEnqueue(t, q, queue.Job{ID: fmt.Sprintf("key-%d", i), Kind: "run", RunAt: T0, LockKey: "tenant"})
	}
	now := T0
	for round := 0; round < jobs; round++ {
		var (
			wg   sync.WaitGroup
			wins = make(chan queue.Job, workers)
			errs atomic.Int32
		)
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func(worker string) {
				defer wg.Done()
				j, ok, err := q.Lease(ctx, worker, now, time.Hour)
				if err != nil {
					errs.Add(1)
				}
				if ok {
					wins <- j
				}
			}(fmt.Sprintf("w%02d", w))
		}
		wg.Wait()
		close(wins)
		var won []queue.Job
		for j := range wins {
			won = append(won, j)
		}
		if errs.Load() != 0 || len(won) != 1 {
			t.Fatalf("round %d: %d winners, %d errors (want exactly one lease per lock key)", round, len(won), errs.Load())
		}
		if want := fmt.Sprintf("key-%d", round); won[0].ID != want {
			t.Errorf("round %d leased %s, want %s (earliest, then ID)", round, won[0].ID, want)
		}
		now = now.Add(time.Second)
		if err := q.Complete(ctx, won[0].ID, won[0].LeaseToken, now); err != nil {
			t.Fatal(err)
		}
	}
}

// testConcurrentWorkers runs many workers against one queue and checks that no job is run twice
// at the same time, no two jobs with one lock key overlap, and every job finishes exactly once.
func testConcurrentWorkers(t *testing.T, newQueue Factory) {
	q := newQueue(t, queue.Backoff{Base: time.Millisecond, Max: 4 * time.Millisecond})
	const jobs, keys, workers = 120, 5, 12
	for i := 0; i < jobs; i++ {
		mustEnqueue(t, q, queue.Job{ID: fmt.Sprintf("j%03d", i), Kind: "run", RunAt: T0, LockKey: fmt.Sprintf("tenant-%d", i%keys), MaxAttempts: 10})
	}
	var (
		mu         sync.Mutex
		runningJob = map[string]bool{}
		runningKey = map[string]bool{}
		completed  = map[string]int{}
		violations atomic.Int32
		wg         sync.WaitGroup
	)
	enter := func(j queue.Job) {
		mu.Lock()
		defer mu.Unlock()
		if runningJob[j.ID] || runningKey[j.LockKey] {
			violations.Add(1)
		}
		runningJob[j.ID], runningKey[j.LockKey] = true, true
	}
	leave := func(j queue.Job, done bool) {
		mu.Lock()
		defer mu.Unlock()
		delete(runningJob, j.ID)
		delete(runningKey, j.LockKey)
		if done {
			completed[j.ID]++
		}
	}
	start := time.Now()
	now := func() time.Time { return T0.Add(time.Since(start)) }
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
	for i := 0; i < jobs; i++ {
		id := fmt.Sprintf("j%03d", i)
		if j := mustGet(t, q, id); j.State != queue.Done || completed[id] != 1 {
			t.Errorf("job %s: state %s, completed %d times", id, j.State, completed[id])
		}
	}
}
