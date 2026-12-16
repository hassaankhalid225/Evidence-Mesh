package scheduler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
)

func testSpec(streams ...StreamSpec) *Spec {
	sort.Slice(streams, func(i, j int) bool { return streams[i].Name < streams[j].Name })
	return &Spec{Name: "test", ConfirmDelay: 10 * time.Minute, Streams: streams}
}

func stream(name, lock string, interval time.Duration) StreamSpec {
	return StreamSpec{Name: name, Fixture: name + ".yaml", Provider: "sim", Profile: "baseline",
		Interval: interval, LockKey: lock, MaxAttempts: 3}
}

// fakeRunner records calls and returns scripted outcomes per stream (the last one repeats).
type fakeRunner struct {
	calls   []string
	script  map[string][]RunOutcome
	errs    map[string]error
	during  func(StreamSpec)
	counter int
}

func (f *fakeRunner) run(_ context.Context, s StreamSpec) (RunOutcome, error) {
	f.calls = append(f.calls, s.Name)
	if f.during != nil {
		f.during(s)
	}
	if err := f.errs[s.Name]; err != nil {
		return RunOutcome{}, err
	}
	f.counter++
	o := RunOutcome{RunID: fmt.Sprintf("run-%03d", f.counter), Verdict: "PASS"}
	if sc := f.script[s.Name]; len(sc) > 0 {
		o.Verdict, o.Events = sc[0].Verdict, sc[0].Events
		if len(sc) > 1 {
			f.script[s.Name] = sc[1:]
		}
	}
	return o, nil
}

func suspected(stream string) RunOutcome {
	return RunOutcome{Verdict: "FAIL", Events: []drift.Event{{Stream: stream, Signature: "COMP-004|x", From: drift.None, To: drift.Suspected}}}
}

func confirmed(stream string) RunOutcome {
	return RunOutcome{Verdict: "FAIL", Events: []drift.Event{{Stream: stream, Signature: "COMP-004|x", From: drift.Suspected, To: drift.Confirmed}}}
}

func newTest(t *testing.T, spec *Spec, r *fakeRunner) (*Scheduler, *queue.Memory, *bytes.Buffer) {
	t.Helper()
	q := queue.NewMemory(queue.Backoff{Base: time.Minute, Max: time.Hour})
	var log bytes.Buffer
	s, err := New(Config{Spec: spec, Queue: q, Runner: r.run, Log: &log}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, q, &log
}

func ids(jobs []queue.Job) []string {
	var out []string
	for _, j := range jobs {
		out = append(out, j.ID)
	}
	return out
}

func TestNewValidation(t *testing.T) {
	if _, err := New(Config{}, nil); err == nil {
		t.Error("empty config accepted")
	}
}

func TestTickIdempotent(t *testing.T) {
	r := &fakeRunner{}
	s, q, _ := newTest(t, testSpec(stream("b", "t1", time.Hour), stream("a", "t2", time.Hour)), r)
	jobs, err := s.Tick(ctx, t0)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"run:a:2026-12-15T09:00:00Z", "run:b:2026-12-15T09:00:00Z"}
	if !reflect.DeepEqual(ids(jobs), want) {
		t.Fatalf("first tick %v, want %v", ids(jobs), want)
	}
	for _, at := range []time.Time{t0, t0.Add(30 * time.Minute)} {
		if jobs, _ := s.Tick(ctx, at); len(jobs) != 0 {
			t.Errorf("tick at %s enqueued %v", at, ids(jobs))
		}
	}
	// The next slot arrives while the first run is still pending: no duplicate job.
	if jobs, _ := s.Tick(ctx, t0.Add(time.Hour)); len(jobs) != 0 {
		t.Errorf("duplicate pending run enqueued: %v", ids(jobs))
	}
	if st := s.States()["a"]; st.Coalesced != 1 || !st.NextRun.Equal(t0.Add(2*time.Hour)) {
		t.Errorf("state after coalesced slot: %+v", st)
	}
	if n := len(q.Jobs()); n != 2 {
		t.Errorf("%d jobs in queue, want 2", n)
	}
}

func TestMissedSlotsCoalesced(t *testing.T) {
	r := &fakeRunner{}
	s, q, _ := newTest(t, testSpec(stream("a", "t", time.Hour)), r)
	gaps := recordGaps(s)
	if _, err := s.Once(ctx, NewFakeClock(t0), LoopOptions{}); err != nil {
		t.Fatal(err)
	}
	// The scheduler was down for five hours and a half: one run for the latest due slot (09+5h),
	// the four slots before it are recorded as one missed gap, then back on the grid.
	late := t0.Add(5*time.Hour + 30*time.Minute)
	jobs, err := s.Tick(ctx, late)
	if err != nil || len(jobs) != 1 || !jobs[0].RunAt.Equal(t0.Add(5*time.Hour)) {
		t.Fatalf("catch-up tick: %v %v", ids(jobs), err)
	}
	if st := s.States()["a"]; !st.NextRun.Equal(t0.Add(6 * time.Hour)) {
		t.Errorf("next run %s, want %s", st.NextRun, t0.Add(6*time.Hour))
	}
	if n := len(q.Jobs()); n != 2 {
		t.Errorf("%d jobs, want 2 (no burst of missed runs)", n)
	}
	want := []drift.Gap{{From: "2026-12-15T10:00:00Z", To: "2026-12-15T13:00:00Z", Slots: 4, Reason: drift.GapMissed,
		Detail: "the scheduler was not running at these slot times"}}
	if !reflect.DeepEqual(*gaps, want) {
		t.Errorf("gaps %+v, want %+v", *gaps, want)
	}
}

// recordGaps installs a recorder that collects the scheduler's gaps.
func recordGaps(s *Scheduler) *[]drift.Gap {
	var out []drift.Gap
	s.cfg.Gaps = func(_ context.Context, _ StreamSpec, g drift.Gap) error {
		out = append(out, g)
		return nil
	}
	return &out
}

func TestOnTimeTicksRecordNoGap(t *testing.T) {
	s, _, _ := newTest(t, testSpec(stream("a", "t", time.Hour)), &fakeRunner{})
	gaps := recordGaps(s)
	clock := NewFakeClock(t0)
	for i := 0; i < 5; i++ {
		if _, err := s.Once(ctx, clock, LoopOptions{}); err != nil {
			t.Fatal(err)
		}
		clock.Advance(time.Hour + time.Second) // a little late, still within the slot
	}
	if len(*gaps) != 0 {
		t.Errorf("gaps on an on-time schedule: %+v", *gaps)
	}
}

func TestSkippedSlotGap(t *testing.T) {
	s, _, _ := newTest(t, testSpec(stream("a", "t", time.Hour)), &fakeRunner{})
	gaps := recordGaps(s)
	if _, err := s.Tick(ctx, t0); err != nil {
		t.Fatal(err)
	}
	// The 09:00 run never ran (still pending) when the 10:00 slot came: 10:00 is skipped.
	if jobs, err := s.Tick(ctx, t0.Add(time.Hour)); err != nil || len(jobs) != 0 {
		t.Fatalf("tick: %v %v", ids(jobs), err)
	}
	if len(*gaps) != 1 {
		t.Fatalf("gaps %+v", *gaps)
	}
	g := (*gaps)[0]
	if g.Reason != drift.GapSkipped || g.From != "2026-12-15T10:00:00Z" || g.To != g.From || g.Slots != 1 ||
		!strings.Contains(g.Detail, "run:a:2026-12-15T09:00:00Z") {
		t.Errorf("skipped gap %+v", g)
	}
}

func TestFailedRunGap(t *testing.T) {
	long := strings.Repeat("é", 400) // multi-byte: the detail must be cut on a rune boundary
	r := &fakeRunner{errs: map[string]error{"a": queue.Permanent(errors.New("consent revoked " + long))}}
	s, _, _ := newTest(t, testSpec(stream("a", "t", time.Hour)), r)
	gaps := recordGaps(s)
	if _, err := s.Once(ctx, NewFakeClock(t0), LoopOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(*gaps) != 1 {
		t.Fatalf("gaps %+v", *gaps)
	}
	g := (*gaps)[0]
	if g.Reason != drift.GapFailed || g.From != "2026-12-15T09:00:00Z" || g.Slots != 1 ||
		!strings.HasPrefix(g.Detail, "failed permanently after 1 attempt(s):") || !strings.Contains(g.Detail, "consent revoked") {
		t.Errorf("failed gap %+v", g)
	}
	if !utf8.ValidString(g.Detail) || utf8.RuneCountInString(g.Detail) > 400 {
		t.Errorf("detail not truncated cleanly (%d runes)", utf8.RuneCountInString(g.Detail))
	}
	// The stream is free again: the next slot is enqueued normally.
	if jobs, err := s.Tick(ctx, t0.Add(time.Hour)); err != nil || len(jobs) != 1 {
		t.Errorf("next slot after a failed run: %v %v", ids(jobs), err)
	}
}

func TestFailedConfirmationIsNotAGap(t *testing.T) {
	r := &fakeRunner{script: map[string][]RunOutcome{"a": {suspected("a")}}}
	s, q, _ := newTest(t, testSpec(stream("a", "t", 24*time.Hour)), r)
	gaps := recordGaps(s)
	if _, err := s.Once(ctx, NewFakeClock(t0), LoopOptions{}); err != nil {
		t.Fatal(err)
	}
	r.errs = map[string]error{"a": queue.Permanent(errors.New("boom"))}
	if _, err := s.Drain(ctx, NewFakeClock(t0.Add(time.Hour)), nil); err != nil {
		t.Fatal(err)
	}
	var failed int
	for _, j := range q.Jobs() {
		if j.Kind == KindConfirm && j.State == queue.Failed {
			failed++
		}
	}
	if failed != 1 || len(*gaps) != 0 {
		t.Errorf("failed confirmations %d, gaps %+v", failed, *gaps)
	}
}

func TestGapRecorderErrorStopsTick(t *testing.T) {
	s, q, _ := newTest(t, testSpec(stream("a", "t", time.Hour)), &fakeRunner{})
	s.cfg.Gaps = func(context.Context, StreamSpec, drift.Gap) error { return errors.New("disk full") }
	if _, err := s.Once(ctx, NewFakeClock(t0), LoopOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Tick(ctx, t0.Add(3*time.Hour)); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("recorder error not returned: %v", err)
	}
	// Nothing was enqueued past the unrecorded gap: the next tick will try again.
	if n := len(q.Jobs()); n != 1 {
		t.Errorf("%d jobs after a failed gap record", n)
	}
}

func TestRestartDoesNotDuplicate(t *testing.T) {
	r := &fakeRunner{}
	spec := testSpec(stream("a", "t", time.Hour))
	s, q, _ := newTest(t, spec, r)
	if _, err := s.Tick(ctx, t0); err != nil {
		t.Fatal(err)
	}
	// Crash after the job was enqueued but before the stream state was saved: a new scheduler
	// starts from empty stream state over the same queue.
	s2, err := New(Config{Spec: spec, Queue: q, Runner: r.run}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if jobs, err := s2.Tick(ctx, t0); err != nil || len(jobs) != 0 {
		t.Fatalf("restart re-enqueued %v (%v)", ids(jobs), err)
	}
	if st := s2.States()["a"]; st.ActiveRun != "run:a:2026-12-15T09:00:00Z" {
		t.Errorf("active run not recovered: %+v", st)
	}
}

func TestConfirmationRun(t *testing.T) {
	r := &fakeRunner{script: map[string][]RunOutcome{"a": {suspected("a"), confirmed("a"), {Verdict: "FAIL"}}}}
	s, q, log := newTest(t, testSpec(stream("a", "t", 24*time.Hour)), r)
	clock := NewFakeClock(t0)
	res, err := s.Once(ctx, clock, LoopOptions{})
	if err != nil || len(res) != 1 {
		t.Fatalf("first pass: %d results, %v", len(res), err)
	}
	c := res[0].Confirm
	if c == nil || c.Kind != KindConfirm || !c.RunAt.Equal(t0.Add(10*time.Minute)) || c.LockKey != "t" {
		t.Fatalf("confirmation job %+v", c)
	}
	if !strings.Contains(string(c.Payload), `"trigger":"run-001"`) {
		t.Errorf("confirmation payload %s does not name the triggering run", c.Payload)
	}
	// Not due yet.
	if res, _ := s.Once(ctx, NewFakeClock(t0.Add(9*time.Minute)), LoopOptions{}); len(res) != 0 {
		t.Fatalf("confirmation ran early: %+v", res)
	}
	res, err = s.Once(ctx, NewFakeClock(t0.Add(10*time.Minute)), LoopOptions{})
	if err != nil || len(res) != 1 || res[0].Job.Kind != KindConfirm || res[0].Confirm != nil {
		t.Fatalf("confirmation pass: %+v %v", res, err)
	}
	st := s.States()["a"]
	if st.Runs != 1 || st.Confirmations != 1 || st.LastRunID != "run-002" || st.ActiveConfirm != "" || st.ActiveRun != "" {
		t.Errorf("state %+v", st)
	}
	if !strings.Contains(log.String(), "drift suspected in run run-001") {
		t.Errorf("log lacks the confirmation decision:\n%s", log)
	}
	if n := len(q.Jobs()); n != 2 {
		t.Errorf("%d jobs, want 2", n)
	}
}

func TestAtMostOneConfirmation(t *testing.T) {
	r := &fakeRunner{script: map[string][]RunOutcome{"a": {suspected("a")}}} // every run suspects
	s, q, log := newTest(t, testSpec(stream("a", "t", time.Minute)), r)
	s.cfg.Spec.ConfirmDelay = time.Hour
	clock := NewFakeClock(t0)
	for i := 0; i < 3; i++ { // three regular runs, one minute apart, before the confirmation is due
		if _, err := s.Once(ctx, clock, LoopOptions{}); err != nil {
			t.Fatal(err)
		}
		clock.Advance(time.Minute)
	}
	confirms := 0
	for _, j := range q.Jobs() {
		if j.Kind == KindConfirm {
			confirms++
		}
	}
	if confirms != 1 {
		t.Errorf("%d confirmation jobs, want 1", confirms)
	}
	if !strings.Contains(log.String(), "already pending") {
		t.Errorf("log lacks the skipped confirmation:\n%s", log)
	}
	// The confirmation itself suspects again but never schedules a further confirmation.
	clock.Advance(time.Hour)
	res, err := s.Once(ctx, clock, LoopOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Job.Kind == KindConfirm && r.Confirm != nil {
			t.Error("a confirmation run scheduled another confirmation")
		}
	}
}

func TestRunnerErrorRetries(t *testing.T) {
	r := &fakeRunner{errs: map[string]error{"a": errors.New("tenant throttled")}}
	s, q, log := newTest(t, testSpec(stream("a", "t", 24*time.Hour)), r)
	clock := NewFakeClock(t0)
	for i := 0; i < 3; i++ {
		res, err := s.Once(ctx, clock, LoopOptions{})
		if err != nil || len(res) != 1 || res[0].Err == nil {
			t.Fatalf("attempt %d: %+v %v", i+1, res, err)
		}
		j, _ := q.Get(ctx, res[0].Job.ID)
		if i < 2 {
			if j.State != queue.Pending || !j.RunAt.After(clock.Now()) {
				t.Fatalf("attempt %d: not rescheduled: %+v", i+1, j)
			}
			clock = NewFakeClock(j.RunAt)
		} else if j.State != queue.Failed {
			t.Fatalf("after the last attempt: %+v", j)
		}
	}
	if st := s.States()["a"]; st.Failures != 3 || st.LastError != "tenant throttled" {
		t.Errorf("state %+v", st)
	}
	if !strings.Contains(log.String(), "retry") || !strings.Contains(log.String(), "permanently") {
		t.Errorf("log:\n%s", log)
	}
}

func TestUnknownStreamFailsPermanently(t *testing.T) {
	r := &fakeRunner{}
	s, q, _ := newTest(t, testSpec(stream("a", "t", time.Hour)), r)
	if _, err := q.Enqueue(ctx, queue.Job{ID: "run:gone:x", Kind: KindRun, RunAt: t0, Payload: []byte(`{"stream":"gone"}`), MaxAttempts: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Enqueue(ctx, queue.Job{ID: "run:junk:x", Kind: KindRun, RunAt: t0, MaxAttempts: 3}); err != nil {
		t.Fatal(err)
	}
	res, err := s.Drain(ctx, NewFakeClock(t0), nil)
	if err != nil || len(res) != 2 {
		t.Fatalf("drain: %+v %v", res, err)
	}
	for _, id := range []string{"run:gone:x", "run:junk:x"} {
		if j, _ := q.Get(ctx, id); j.State != queue.Failed || j.Attempts != 1 {
			t.Errorf("%s: %+v", id, j)
		}
	}
	if len(r.calls) != 0 {
		t.Errorf("runner called for unknown streams: %v", r.calls)
	}
}

func TestLockKeySerialisesStreams(t *testing.T) {
	r := &fakeRunner{}
	s, _, _ := newTest(t, testSpec(stream("a", "tenant", time.Hour), stream("b", "tenant", time.Hour), stream("c", "other", time.Hour)), r)
	var leasedDuringA []string
	r.during = func(sp StreamSpec) {
		if sp.Name != "a" {
			return
		}
		// While a runs, a second worker may take c (other tenant) but never b (same tenant).
		other, _ := New(Config{Spec: s.cfg.Spec, Queue: s.cfg.Queue, Runner: func(context.Context, StreamSpec) (RunOutcome, error) {
			return RunOutcome{RunID: "x"}, nil
		}, Worker: "worker-2"}, nil)
		res, err := other.Drain(ctx, NewFakeClock(t0), nil)
		if err != nil {
			t.Error(err)
		}
		for _, x := range res {
			leasedDuringA = append(leasedDuringA, x.Stream)
		}
	}
	if _, err := s.Once(ctx, NewFakeClock(t0), LoopOptions{}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(leasedDuringA, []string{"c"}) {
		t.Errorf("second worker ran %v while a held the tenant lock, want [c]", leasedDuringA)
	}
	if !reflect.DeepEqual(r.calls, []string{"a", "b"}) {
		t.Errorf("first worker ran %v, want [a b]", r.calls)
	}
}

func TestLeaseLostWhileRunning(t *testing.T) {
	r := &fakeRunner{}
	clock := NewFakeClock(t0)
	r.during = func(StreamSpec) {
		if len(r.calls) == 1 {
			clock.Advance(2 * time.Hour) // the first run outlives its lease
		}
	}
	q := queue.NewMemory(queue.DefaultBackoff)
	var log bytes.Buffer
	s, err := New(Config{Spec: testSpec(stream("a", "t", 24*time.Hour)), Queue: q, Runner: r.run, LeaseTTL: time.Hour, Log: &log}, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Once(ctx, clock, LoopOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// The expired lease makes the job leasable again, so the drain runs it a second time.
	if len(res) != 2 || len(r.calls) != 2 || !strings.Contains(log.String(), "lease lost") {
		t.Fatalf("results %d, calls %v, log:\n%s", len(res), r.calls, log.String())
	}
	if j, _ := q.Get(ctx, res[0].Job.ID); j.State != queue.Done || j.Attempts != 2 {
		t.Errorf("job after re-run: %+v", j)
	}
}

func TestLoopReplaysPeriod(t *testing.T) {
	r := &fakeRunner{script: map[string][]RunOutcome{"a": {suspected("a"), confirmed("a"), {Verdict: "FAIL"}}}}
	s, _, _ := newTest(t, testSpec(stream("a", "t", 24*time.Hour), stream("b", "u", 12*time.Hour)), r)
	clock := NewFakeClock(t0)
	persisted, seen := 0, 0
	err := s.Loop(ctx, clock, LoopOptions{Until: t0.Add(48 * time.Hour), MaxSleep: 7 * time.Hour,
		Persist: func() error { persisted++; return nil }, OnResult: func(Result) { seen++ }})
	if err != nil {
		t.Fatal(err)
	}
	// a: t0, confirm t0+10m, +24h, +48h; b: every 12h from t0 to t0+48h.
	want := []string{"a", "b", "a", "b", "a", "b", "b", "a", "b"}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("calls %v, want %v", r.calls, want)
	}
	if seen != len(want) || persisted < seen {
		t.Errorf("OnResult %d, Persist %d", seen, persisted)
	}
	st := s.States()
	if st["a"].Runs != 3 || st["a"].Confirmations != 1 || st["b"].Runs != 5 {
		t.Errorf("states %+v", st)
	}
	if !clock.Now().Equal(t0.Add(48 * time.Hour)) {
		t.Errorf("clock stopped at %s", clock.Now())
	}
}

func TestLoopStopsOnContext(t *testing.T) {
	r := &fakeRunner{}
	s, _, _ := newTest(t, testSpec(stream("a", "t", time.Hour)), r)
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.Loop(cctx, NewFakeClock(t0), LoopOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("loop with cancelled context: %v", err)
	}
	if err := (RealClock{}).Sleep(cctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("RealClock.Sleep with cancelled context: %v", err)
	}
	if err := (RealClock{}).Sleep(ctx, time.Millisecond); err != nil {
		t.Error(err)
	}
	if RealClock.Now(RealClock{}).Location() != time.UTC {
		t.Error("RealClock is not UTC")
	}
}

func TestStateRoundTrip(t *testing.T) {
	r := &fakeRunner{script: map[string][]RunOutcome{"a": {suspected("a")}}}
	spec := testSpec(stream("a", "t", 24*time.Hour))
	s, q, _ := newTest(t, spec, r)
	if _, err := s.Once(ctx, NewFakeClock(t0), LoopOptions{}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "schedule", "state.json")
	if err := SaveState(path, s, q); err != nil {
		t.Fatal(err)
	}
	streams, q2, err := LoadState(path, "test", queue.DefaultBackoff)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(streams, s.States()) || !reflect.DeepEqual(q2.Jobs(), q.Jobs()) {
		t.Fatalf("round trip changed state:\n%+v\n%+v", streams, s.States())
	}
	// A restarted scheduler continues: no new run before the next slot, the confirmation runs.
	s2, err := New(Config{Spec: spec, Queue: q2, Runner: r.run}, streams)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s2.Once(ctx, NewFakeClock(t0.Add(15*time.Minute)), LoopOptions{})
	if err != nil || len(res) != 1 || res[0].Job.Kind != KindConfirm {
		t.Fatalf("after restart: %+v %v", res, err)
	}
	if _, _, err := LoadState(path, "other", queue.DefaultBackoff); err == nil {
		t.Error("state of another schedule accepted")
	}
	if fresh, fq, err := LoadState(filepath.Join(t.TempDir(), "none.json"), "test", queue.DefaultBackoff); err != nil || len(fresh) != 0 || len(fq.Jobs()) != 0 {
		t.Errorf("missing state file: %v %v %v", fresh, fq, err)
	}
	for name, body := range map[string]string{
		"version": `{"version":9,"schedule":"test","streams":{},"queue":{"version":1,"seq":0,"jobs":[]}}`,
		"unknown": `{"version":1,"schedule":"test","streams":{},"queue":{"version":1,"seq":0,"jobs":[]},"x":1}`,
		"queue":   `{"version":1,"schedule":"test","streams":{},"queue":{"version":2,"seq":0,"jobs":[]}}`,
	} {
		p := filepath.Join(t.TempDir(), name+".json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadState(p, "test", queue.DefaultBackoff); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	p := filepath.Join(t.TempDir(), "nil-streams.json")
	if err := os.WriteFile(p, []byte(`{"version":1,"schedule":"test","queue":{"version":1,"seq":0,"jobs":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, _, err := LoadState(p, "test", queue.DefaultBackoff); err != nil || st == nil {
		t.Errorf("state without streams: %v %v", st, err)
	}
}

// With an external queue (PostgreSQL) the state file holds only the stream state; the two modes
// refuse each other's files rather than lose or orphan jobs.
func TestExternalQueueState(t *testing.T) {
	r := &fakeRunner{script: map[string][]RunOutcome{"a": {suspected("a")}}}
	spec := testSpec(stream("a", "t", 24*time.Hour))
	s, q, _ := newTest(t, spec, r)
	if _, err := s.Once(ctx, NewFakeClock(t0), LoopOptions{}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	external := filepath.Join(dir, "external.json")
	if err := SaveState(external, s, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(external); strings.Contains(string(b), `"queue"`) {
		t.Errorf("external-queue state embeds a queue:\n%s", b)
	}
	streams, err := LoadStreams(external, "test")
	if err != nil || !reflect.DeepEqual(streams, s.States()) {
		t.Fatalf("LoadStreams: %+v %v", streams, err)
	}
	if _, _, err := LoadState(external, "test", queue.DefaultBackoff); err == nil || !strings.Contains(err.Error(), "external") {
		t.Errorf("file-backed load of an external-queue state: %v", err)
	}
	if _, err := LoadStreams(external, "other"); err == nil {
		t.Error("state of another schedule accepted")
	}
	if fresh, err := LoadStreams(filepath.Join(dir, "none.json"), "test"); err != nil || len(fresh) != 0 {
		t.Errorf("missing state file: %v %v", fresh, err)
	}
	// A file-backed state with an unfinished job (the pending confirmation) is refused.
	fileBacked := filepath.Join(dir, "file.json")
	if err := SaveState(fileBacked, s, q); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadStreams(fileBacked, "test"); err == nil || !strings.Contains(err.Error(), "unfinished") {
		t.Errorf("external load of a file-backed state with active jobs: %v", err)
	}
	// Once every job is finished, switching to the external queue keeps the stream state.
	if _, err := s.Once(ctx, NewFakeClock(t0.Add(15*time.Minute)), LoopOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := SaveState(fileBacked, s, q); err != nil {
		t.Fatal(err)
	}
	if streams, err := LoadStreams(fileBacked, "test"); err != nil || streams["a"].Confirmations != 1 {
		t.Errorf("external load of a drained file-backed state: %+v %v", streams, err)
	}
}

// A WorkOnly scheduler (emctl schedule --worker) shares the queue with the scheduler that ticks:
// it runs jobs that scheduler enqueued, never enqueues regular runs itself, and its Loop waits
// for jobs instead of ending when its own (empty) stream state has nothing due.
func TestWorkOnlyRunsSharedQueueWithoutTicking(t *testing.T) {
	spec := testSpec(stream("a", "ta", time.Hour), stream("b", "tb", time.Hour))
	q := queue.NewMemory(queue.Backoff{Base: time.Minute, Max: time.Hour})
	leaderRun := &fakeRunner{}
	leader, err := New(Config{Spec: spec, Queue: q, Runner: leaderRun.run, Worker: "leader"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	workerRun := &fakeRunner{script: map[string][]RunOutcome{"a": {suspected("a")}}}
	worker, err := New(Config{Spec: spec, Queue: q, Runner: workerRun.run, Worker: "worker-2"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := leader.Tick(ctx, t0); err != nil {
		t.Fatal(err)
	}
	res, err := worker.Once(ctx, NewFakeClock(t0), LoopOptions{WorkOnly: true})
	if err != nil || len(res) != 2 {
		t.Fatalf("worker pass: %d results, %v", len(res), err)
	}
	if res[0].Confirm == nil {
		t.Error("the worker should enqueue the confirmation of the run it ran")
	}
	for n, st := range worker.States() {
		if !st.NextRun.IsZero() {
			t.Errorf("worker ticked stream %s: %+v", n, st)
		}
	}
	if len(q.Jobs()) != 3 { // two runs and one confirmation; no regular run from the worker
		t.Errorf("jobs %v", ids(q.Jobs()))
	}
	// Loop with WorkOnly: it runs the confirmation when due, then waits (simulated) until Until.
	clock := NewFakeClock(t0)
	if err := worker.Loop(ctx, clock, LoopOptions{WorkOnly: true, Until: t0.Add(30 * time.Minute), MaxSleep: 5 * time.Minute}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(workerRun.calls, ","); got != "a,b,a" {
		t.Errorf("worker calls %s, want a,b,a", got)
	}
	if len(leaderRun.calls) != 0 {
		t.Errorf("leader ran %v", leaderRun.calls)
	}
	if clock.Now().Before(t0.Add(30 * time.Minute)) {
		t.Errorf("worker loop ended at %s, before Until", clock.Now())
	}
	if len(q.Jobs()) != 3 {
		t.Errorf("worker loop enqueued: %v", ids(q.Jobs()))
	}
}
