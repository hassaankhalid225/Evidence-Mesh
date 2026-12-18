package scheduler

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
)

const canarySpec = `apiVersion: evidencemesh.io/v1
kind: Schedule
metadata:
  name: test
spec:
  streams:
    - name: full
      fixture: full.yaml
      provider: sim
      interval: 24h
      lockKey: tenant-a
    - name: full2
      fixture: full2.yaml
      provider: sim
      interval: 12h
      lockKey: tenant-a
    - name: canary
      fixture: canary.yaml
      provider: sim
      interval: 1h
      lockKey: tenant-a
      canaryFor: [full2, full]
`

func TestParseSpecCanary(t *testing.T) {
	s, err := ParseSpec([]byte(canarySpec), "/base")
	if err != nil {
		t.Fatal(err)
	}
	c, _ := s.Stream("canary")
	f, _ := s.Stream("full")
	if !c.Canary() || f.Canary() || !reflect.DeepEqual(c.CanaryFor, []string{"full", "full2"}) {
		t.Errorf("canary %+v full %+v", c, f)
	}
	for name, r := range map[string][2]string{
		"self":        {"canaryFor: [full2, full]", "canaryFor: [canary]"},
		"unknown":     {"canaryFor: [full2, full]", "canaryFor: [nope]"},
		"empty":       {"canaryFor: [full2, full]", "canaryFor: []"},
		"duplicate":   {"canaryFor: [full2, full]", "canaryFor: [full, full]"},
		"not faster":  {"interval: 1h", "interval: 12h"},
		"of a canary": {"      lockKey: tenant-a\n    - name: full2", "      lockKey: tenant-a\n      canaryFor: [canary]\n    - name: full2"},
	} {
		doc := strings.Replace(canarySpec, r[0], r[1], 1)
		if doc == canarySpec {
			t.Fatalf("%s: replacement did not apply", name)
		}
		if _, err := ParseSpec([]byte(doc), "/base"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// canaryTest is a scheduler over the canary spec whose full streams are not due until t0 + 1 day,
// so only the canary runs at t0.
func canaryTest(t *testing.T, r *fakeRunner) (*Scheduler, *queue.Memory, *bytes.Buffer) {
	t.Helper()
	spec, err := ParseSpec([]byte(canarySpec), "/base")
	if err != nil {
		t.Fatal(err)
	}
	q := queue.NewMemory(queue.Backoff{Base: time.Minute, Max: time.Hour})
	var log bytes.Buffer
	later := t0.Add(24 * time.Hour)
	s, err := New(Config{Spec: spec, Queue: q, Runner: r.run, Log: &log},
		map[string]StreamState{"full": {NextRun: later}, "full2": {NextRun: later}})
	if err != nil {
		t.Fatal(err)
	}
	return s, q, &log
}

// Positive (F-DRF-06): a canary run that suspects drift gets its own confirmation and an early
// run of every stream it guards, ConfirmDelay later. An early run is an ordinary run of the full
// stream: its own suspicion gets the full stream's confirmation; it leaves the full stream's
// schedule alone. The canary's confirmation never triggers anything.
func TestCanarySuspicionRunsGuardedStreamsEarly(t *testing.T) {
	r := &fakeRunner{script: map[string][]RunOutcome{"canary": {suspected("canary")}, "full": {suspected("full")}}}
	s, q, log := canaryTest(t, r)
	res, err := s.Once(ctx, NewFakeClock(t0), LoopOptions{})
	if err != nil || len(res) != 1 || res[0].Stream != "canary" {
		t.Fatalf("first pass: %+v %v", res, err)
	}
	at := t0.Add(DefaultConfirmDelay)
	if c := res[0].Confirm; c == nil || c.Kind != KindConfirm || c.ID != jobID(KindConfirm, "canary", at) {
		t.Fatalf("canary confirmation %+v", c)
	}
	want := []string{jobID(KindEarly, "full", at), jobID(KindEarly, "full2", at)}
	if got := ids(res[0].Early); !reflect.DeepEqual(got, want) {
		t.Fatalf("early jobs %v, want %v", got, want)
	}
	for _, j := range res[0].Early {
		if j.Kind != KindEarly || !strings.Contains(string(j.Payload), `"trigger":"run-001"`) {
			t.Errorf("early job %+v", j)
		}
	}
	if !strings.Contains(log.String(), "canary canary suspects drift in run run-001, run the full stream early") {
		t.Errorf("log:\n%s", log)
	}

	res, err = s.Once(ctx, NewFakeClock(at), LoopOptions{})
	if err != nil || len(res) != 3 {
		t.Fatalf("second pass: %+v %v", res, err)
	}
	byStream := map[string]Result{}
	for _, x := range res {
		byStream[x.Stream] = x
	}
	if c := byStream["canary"]; c.Job.Kind != KindConfirm || c.Confirm != nil || c.Early != nil {
		t.Errorf("canary confirmation run triggered more: %+v", c)
	}
	if f := byStream["full"]; f.Job.Kind != KindEarly || f.Confirm == nil || f.Confirm.ID != jobID(KindConfirm, "full", at.Add(DefaultConfirmDelay)) || f.Early != nil {
		t.Errorf("early run of full: %+v", f)
	}
	if f := byStream["full2"]; f.Job.Kind != KindEarly || f.Confirm != nil {
		t.Errorf("early run of full2 (no suspicion): %+v", f)
	}
	st := s.States()["full"]
	if st.EarlyRuns != 1 || st.Runs != 0 || st.ActiveEarly != "" || !st.NextRun.Equal(t0.Add(24*time.Hour)) {
		t.Errorf("full state %+v", st)
	}
	if n := len(q.Jobs()); n != 5 {
		t.Errorf("%d jobs, want 5 (canary run and confirmation, 2 early runs, full's confirmation)", n)
	}
}

// Negative: no early run while the guarded stream has an unfinished early run, run or
// confirmation; a non-canary's suspicion runs nothing early; a failed early run is not a gap.
func TestCanaryEarlyRunsBounded(t *testing.T) {
	// The canary suspects drift in its first three runs, then passes.
	r := &fakeRunner{script: map[string][]RunOutcome{"canary": {suspected("canary"), suspected("canary"), suspected("canary"), {Verdict: "PASS"}}},
		errs: map[string]error{"full": errors.New("tenant down")}}
	s, q, log := canaryTest(t, r)
	gaps := recordGaps(s)
	s.cfg.Spec.ConfirmDelay = 3 * time.Hour
	clock := NewFakeClock(t0)
	for i := 0; i < 3; i++ { // three canary runs an hour apart, all before the early runs are due
		if _, err := s.Once(ctx, clock, LoopOptions{}); err != nil {
			t.Fatal(err)
		}
		clock.Advance(time.Hour)
	}
	early := 0
	for _, j := range q.Jobs() {
		if j.Kind == KindEarly {
			early++
		}
	}
	if early != 2 {
		t.Errorf("%d early jobs, want one per guarded stream", early)
	}
	if !strings.Contains(log.String(), "suspects drift; job early:full:") {
		t.Errorf("log lacks the skipped early run:\n%s", log)
	}
	// Let every early run of full fail for good: no gap is recorded (not a scheduled slot).
	for i := 0; i < 10; i++ {
		clock.Advance(time.Hour)
		if _, err := s.Once(ctx, clock, LoopOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	var fullEarly []queue.Job
	for _, j := range q.Jobs() {
		if j.Kind == KindEarly && strings.HasPrefix(j.ID, "early:full:") {
			fullEarly = append(fullEarly, j)
		}
	}
	if len(fullEarly) != 1 || fullEarly[0].State != queue.Failed {
		t.Fatalf("early runs of full: %+v", fullEarly)
	}
	for _, g := range *gaps {
		if strings.Contains(g.Detail, "early") {
			t.Errorf("failed early run recorded as a gap: %+v", g)
		}
	}
	if st := s.States()["full"]; st.ActiveEarly != "" {
		t.Errorf("failed early run still active: %+v", st)
	}

	// A regular stream's suspicion schedules no early run.
	r2 := &fakeRunner{script: map[string][]RunOutcome{"a": {suspected("a")}}}
	s2, _, _ := newTest(t, testSpec(stream("a", "t", time.Hour), stream("b", "t", 24*time.Hour)), r2)
	res, err := s2.Once(ctx, NewFakeClock(t0), LoopOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range res {
		if len(x.Early) != 0 {
			t.Errorf("non-canary run scheduled early runs: %+v", x)
		}
	}
}
