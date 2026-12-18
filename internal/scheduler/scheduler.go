// Package scheduler runs test streams on a cadence through the ADR-0002 job queue.
//
// Tick enqueues one "run" job per stream whose next run is due. A worker (RunNext, Drain, Loop)
// leases jobs and calls the injected Runner. When a regular run reports a drift transition to
// suspected, one "confirm" job for the same stream is enqueued ConfirmDelay later, so a suspected
// drift is re-tested soon instead of a whole interval later.
//
// Guarantees:
//
//   - Tick is idempotent: a stream never has more than one active (pending or leased) run job,
//     and job IDs are derived from (kind, stream, scheduled time), so re-enqueueing after a crash
//     is rejected as a duplicate by the queue.
//   - At most one active confirmation job per stream. Confirmation runs never trigger further
//     confirmations, which bounds the load on a tenant whose behaviour flaps.
//   - A canary stream (StreamSpec.CanaryFor, PRD F-DRF-06) whose regular run raises a suspected
//     drift also gets each stream it guards run early, ConfirmDelay later: at most one unfinished
//     early run per guarded stream, none while it has an unfinished run or confirmation. An early
//     run is an ordinary run of the full stream; it is not a scheduled slot (no gap when it fails)
//     and does not move the stream's schedule. A canary never decides a drift status or verdict.
//   - Runs of streams that share a lock key (one tenant) never overlap (queue lock keys).
//   - Missed slots (the scheduler was down) are never replayed in a burst: the latest due slot
//     runs, and the earlier ones are recorded as a gap (FR-DRF-07, NFR-REL-01). A slot skipped
//     because the stream's previous run had not finished, and a run that failed permanently, are
//     recorded as gaps too. Gaps go to Config.Gaps (the drift ledger in emctl).
//
// The scheduler never reads the wall clock: every method takes the time or a Clock.
package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
)

const (
	// KindRun is a regular scheduled run.
	KindRun = "run"
	// KindConfirm is a confirmation re-collection after a suspected drift.
	KindConfirm = "confirm"
	// KindEarly is an extra run of a full stream, brought forward because a canary guarding it
	// raised a suspected drift (PRD F-DRF-06).
	KindEarly = "early"
	// DefaultLeaseTTL bounds how long one run may hold its tenant lock before it is presumed dead.
	DefaultLeaseTTL = 30 * time.Minute
	// DefaultWorker is the worker ID used when Config.Worker is empty.
	DefaultWorker = "worker-1"
)

// RunOutcome is what a Runner reports about one completed run.
type RunOutcome struct {
	RunID   string
	Verdict string
	// Events are the drift transitions the run produced in the drift ledger.
	Events []drift.Event
}

// Suspected reports whether the run raised at least one new suspected drift.
func (o RunOutcome) Suspected() bool {
	for _, e := range o.Events {
		if e.To == drift.Suspected {
			return true
		}
	}
	return false
}

// Runner executes one run of a stream. An error makes the queue retry the job with backoff.
type Runner func(ctx context.Context, s StreamSpec) (RunOutcome, error)

// GapRecorder records scheduled slots of a stream that got no run. It must be durable before it
// returns (the gap is evidence) and should tolerate a gap it has already recorded (after a crash
// the scheduler may report the same slots again).
type GapRecorder func(ctx context.Context, s StreamSpec, g drift.Gap) error

// JobQueue is the queue the scheduler needs: the ADR-0002 interface plus read access.
type JobQueue interface {
	queue.Queue
	queue.Inspector
}

// Config wires a Scheduler.
type Config struct {
	Spec   *Spec
	Queue  JobQueue
	Runner Runner
	// Worker identifies this worker in leases. Default DefaultWorker.
	Worker string
	// LeaseTTL is the lease length per job. Default DefaultLeaseTTL.
	LeaseTTL time.Duration
	// Log receives one line per scheduling decision. Default: discarded.
	Log io.Writer
	// Gaps receives every gap (missed, skipped or failed slots). Nil: gaps are only logged.
	Gaps GapRecorder
}

// StreamState is the persistent scheduling state of one stream.
type StreamState struct {
	// NextRun is the next scheduled slot. Zero means "due at the first tick".
	NextRun time.Time `json:"nextRun,omitzero"`
	// ActiveRun and ActiveConfirm are the IDs of the stream's unfinished run and confirmation
	// jobs (empty once the job is done or failed permanently).
	ActiveRun     string `json:"activeRun,omitempty"`
	ActiveConfirm string `json:"activeConfirm,omitempty"`
	// ActiveEarly is the ID of the stream's unfinished early run (a canary asked for it).
	ActiveEarly string `json:"activeEarly,omitempty"`
	// Runs and Confirmations count completed jobs; Coalesced counts slots merged into a run that
	// was still pending; Failures counts failed attempts.
	Runs          int `json:"runs"`
	Confirmations int `json:"confirmations"`
	Coalesced     int `json:"coalesced"`
	Failures      int `json:"failures"`
	// EarlyRuns counts completed early runs (KindEarly).
	EarlyRuns int `json:"earlyRuns,omitempty"`
	// LastRunID and LastVerdict describe the latest completed run.
	LastRunID   string    `json:"lastRunId,omitempty"`
	LastVerdict string    `json:"lastVerdict,omitempty"`
	LastDone    time.Time `json:"lastDone,omitzero"`
	LastError   string    `json:"lastError,omitempty"`
}

// Result describes one job a worker processed.
type Result struct {
	Job     queue.Job // as leased
	Stream  string
	Outcome RunOutcome
	// Err is the runner's error (the job was failed and may be retried).
	Err error
	// Confirm is the confirmation job enqueued because of this run, if any.
	Confirm *queue.Job
	// Early are the early runs of guarded streams enqueued because this canary run raised a
	// suspected drift.
	Early []queue.Job
}

// payload is the JSON payload of scheduler jobs.
type payload struct {
	Stream  string    `json:"stream"`
	Slot    time.Time `json:"slot"`
	Trigger string    `json:"trigger,omitempty"` // run ID that raised the suspicion (confirm and early jobs)
}

// Scheduler enqueues and runs scheduled jobs. It is safe for concurrent use.
type Scheduler struct {
	cfg     Config
	mu      sync.Mutex
	streams map[string]*StreamState
}

// New returns a scheduler. prior is the persisted state (nil for a fresh start); state for
// streams no longer in the spec is dropped.
func New(cfg Config, prior map[string]StreamState) (*Scheduler, error) {
	if cfg.Spec == nil || cfg.Queue == nil || cfg.Runner == nil {
		return nil, errors.New("scheduler: spec, queue and runner are required")
	}
	if cfg.Worker == "" {
		cfg.Worker = DefaultWorker
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = DefaultLeaseTTL
	}
	if cfg.Log == nil {
		cfg.Log = io.Discard
	}
	s := &Scheduler{cfg: cfg, streams: map[string]*StreamState{}}
	for _, st := range cfg.Spec.Streams {
		ps := prior[st.Name]
		s.streams[st.Name] = &ps
	}
	return s, nil
}

// States returns a copy of every stream's state.
func (s *Scheduler) States() map[string]StreamState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]StreamState, len(s.streams))
	for n, st := range s.streams {
		out[n] = *st
	}
	return out
}

func (s *Scheduler) logf(format string, args ...any) {
	fmt.Fprintf(s.cfg.Log, format+"\n", args...)
}

// jobID derives the job ID from kind, stream and scheduled time, so enqueueing is idempotent.
func jobID(kind, stream string, at time.Time) string {
	return kind + ":" + stream + ":" + at.UTC().Format(time.RFC3339)
}

// active reports whether the job with this ID is pending or leased.
func (s *Scheduler) active(ctx context.Context, id string) (bool, error) {
	if id == "" {
		return false, nil
	}
	j, err := s.cfg.Queue.Get(ctx, id)
	if errors.Is(err, queue.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return j.Active(), nil
}

// Tick enqueues a run for every stream whose next run is due at now and returns the new jobs.
func (s *Scheduler) Tick(ctx context.Context, now time.Time) ([]queue.Job, error) {
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []queue.Job
	for _, spec := range s.cfg.Spec.Streams { // sorted by name: stable order
		j, err := s.tickStream(ctx, spec, now)
		if err != nil {
			return out, err
		}
		if j != nil {
			out = append(out, *j)
		}
	}
	return out, nil
}

func (s *Scheduler) tickStream(ctx context.Context, spec StreamSpec, now time.Time) (*queue.Job, error) {
	st := s.streams[spec.Name]
	if st.NextRun.IsZero() {
		st.NextRun = now
	}
	if now.Before(st.NextRun) {
		return nil, nil
	}
	first := st.NextRun
	missed := int(now.Sub(first) / spec.Interval) // slots before the latest due one
	slot := first.Add(time.Duration(missed) * spec.Interval)
	if missed > 0 {
		g := drift.Gap{From: stamp(first), To: stamp(slot.Add(-spec.Interval)), Slots: missed, Reason: drift.GapMissed,
			Detail: "the scheduler was not running at these slot times"}
		if err := s.recordGap(ctx, spec, g); err != nil {
			return nil, err
		}
	}
	busy, err := s.active(ctx, st.ActiveRun)
	if err != nil {
		return nil, err
	}
	if busy {
		g := drift.Gap{From: stamp(slot), To: stamp(slot), Slots: 1, Reason: drift.GapSkipped,
			Detail: "the previous run (job " + st.ActiveRun + ") had not finished"}
		if err := s.recordGap(ctx, spec, g); err != nil {
			return nil, err
		}
		st.NextRun = slot.Add(spec.Interval)
		st.Coalesced++
		s.logf("skip     %-8s %-18s slot %s: job %s is still pending", KindRun, spec.Name, stamp(slot), st.ActiveRun)
		return nil, nil
	}
	st.NextRun = slot.Add(spec.Interval)
	j, err := s.enqueue(ctx, KindRun, spec, slot, slot, "")
	if errors.Is(err, queue.ErrDuplicate) { // enqueued before a restart that lost the stream state
		id := jobID(KindRun, spec.Name, slot)
		if busy, err = s.active(ctx, id); err == nil && busy {
			st.ActiveRun = id
		}
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	st.ActiveRun = j.ID
	s.logf("enqueue  %-8s %-18s at %s (next %s)", KindRun, spec.Name, stamp(slot), stamp(st.NextRun))
	return &j, nil
}

// recordGap logs a gap and hands it to the configured recorder.
func (s *Scheduler) recordGap(ctx context.Context, spec StreamSpec, g drift.Gap) error {
	s.logf("gap      %-8s %-18s %s %s..%s (%d slot(s)): %s", KindRun, spec.Name, g.Reason, g.From, g.To, g.Slots, g.Detail)
	if s.cfg.Gaps == nil {
		return nil
	}
	if err := s.cfg.Gaps(ctx, spec, g); err != nil {
		return fmt.Errorf("scheduler: record gap for %s: %w", spec.Name, err)
	}
	return nil
}

func (s *Scheduler) enqueue(ctx context.Context, kind string, spec StreamSpec, runAt, slot time.Time, trigger string) (queue.Job, error) {
	p, err := json.Marshal(payload{Stream: spec.Name, Slot: slot.UTC(), Trigger: trigger})
	if err != nil {
		return queue.Job{}, err
	}
	return s.cfg.Queue.Enqueue(ctx, queue.Job{ID: jobID(kind, spec.Name, runAt), Kind: kind, Payload: p,
		RunAt: runAt, MaxAttempts: spec.MaxAttempts, LockKey: spec.LockKey})
}

// RunNext leases one due job at clock.Now(), runs it and records the result. ok is false when no
// job was leasable. Losing the lease while running is not an error: the run's evidence is kept
// and the queue will hand the job out again.
func (s *Scheduler) RunNext(ctx context.Context, clock Clock) (r Result, ok bool, err error) {
	j, ok, err := s.cfg.Queue.Lease(ctx, s.cfg.Worker, clock.Now(), s.cfg.LeaseTTL)
	if err != nil || !ok {
		return Result{}, false, err
	}
	r = Result{Job: j}
	var p payload
	if err := json.Unmarshal(j.Payload, &p); err != nil {
		r.Err = queue.Permanent(fmt.Errorf("bad payload: %w", err))
		return r, true, s.fail(ctx, clock, j, r.Err)
	}
	r.Stream = p.Stream
	spec, found := s.cfg.Spec.Stream(p.Stream)
	if !found {
		r.Err = queue.Permanent(fmt.Errorf("stream %q is not in schedule %s", p.Stream, s.cfg.Spec.Name))
		return r, true, s.fail(ctx, clock, j, r.Err)
	}
	s.logf("start    %-8s %-18s job %s attempt %d/%d", j.Kind, spec.Name, j.ID, j.Attempts, j.MaxAttempts)
	r.Outcome, r.Err = s.cfg.Runner(ctx, spec)
	if r.Err != nil {
		s.recordFailure(spec.Name, r.Err)
		return r, true, s.fail(ctx, clock, j, r.Err)
	}
	done := clock.Now()
	completed := true
	if err := s.cfg.Queue.Complete(ctx, j.ID, j.LeaseToken, done); err != nil {
		if !errors.Is(err, queue.ErrLeaseLost) {
			return r, true, err
		}
		completed = false
		s.logf("lease    %-8s %-18s job %s: lease lost while running; the queue will run it again", j.Kind, spec.Name, j.ID)
	}
	s.logf("done     %-8s %-18s run %s verdict %s, %d drift event(s)", j.Kind, spec.Name, r.Outcome.RunID, r.Outcome.Verdict, len(r.Outcome.Events))
	r.Confirm, r.Early, err = s.recordSuccess(ctx, spec, j, r.Outcome, done, completed)
	return r, true, err
}

// release forgets a finished job as the stream's active run or confirmation.
func (st *StreamState) release(jobID string) {
	if st.ActiveRun == jobID {
		st.ActiveRun = ""
	}
	if st.ActiveConfirm == jobID {
		st.ActiveConfirm = ""
	}
	if st.ActiveEarly == jobID {
		st.ActiveEarly = ""
	}
}

func (s *Scheduler) fail(ctx context.Context, clock Clock, j queue.Job, cause error) error {
	err := s.cfg.Queue.Fail(ctx, j.ID, j.LeaseToken, clock.Now(), cause)
	if errors.Is(err, queue.ErrLeaseLost) {
		s.logf("lease    %-8s job %s: lease lost while running; the queue will run it again", j.Kind, j.ID)
		return nil
	}
	if err != nil {
		return err
	}
	after, gerr := s.cfg.Queue.Get(ctx, j.ID)
	if gerr != nil {
		return gerr
	}
	if after.State == queue.Failed {
		s.logf("failed   %-8s job %s permanently after %d attempt(s): %v", j.Kind, j.ID, after.Attempts, cause)
		s.mu.Lock()
		for _, st := range s.streams {
			st.release(j.ID)
		}
		s.mu.Unlock()
		// A scheduled run that failed for good leaves its slot without a run: a gap. (Failed
		// confirmation runs are extra runs, not scheduled slots; they are only logged.)
		var p payload
		if j.Kind == KindRun && json.Unmarshal(j.Payload, &p) == nil {
			if spec, ok := s.cfg.Spec.Stream(p.Stream); ok {
				detail := cause.Error()
				if r := []rune(detail); len(r) > 300 { // cut on a rune boundary: the ledger is UTF-8 JSON
					detail = string(r[:300]) + "…"
				}
				return s.recordGap(ctx, spec, drift.Gap{From: stamp(p.Slot), To: stamp(p.Slot), Slots: 1, Reason: drift.GapFailed,
					Detail: fmt.Sprintf("failed permanently after %d attempt(s): %s", after.Attempts, detail)})
			}
		}
	} else {
		s.logf("retry    %-8s job %s at %s: %v", j.Kind, j.ID, stamp(after.RunAt), cause)
	}
	return nil
}

func (s *Scheduler) recordFailure(stream string, cause error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.streams[stream]
	st.Failures++
	st.LastError = cause.Error()
}

// recordSuccess updates the stream state and enqueues a confirmation when a regular or early run
// raised a suspected drift and the stream has no active confirmation. When the stream is a
// canary and a regular run raised the suspicion, it also enqueues an early run of every stream
// the canary guards (enqueueEarly).
func (s *Scheduler) recordSuccess(ctx context.Context, spec StreamSpec, j queue.Job, o RunOutcome, done time.Time, completed bool) (*queue.Job, []queue.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.streams[spec.Name]
	if completed {
		st.release(j.ID)
	}
	switch j.Kind {
	case KindConfirm:
		st.Confirmations++
	case KindEarly:
		st.EarlyRuns++
	default:
		st.Runs++
	}
	st.LastRunID, st.LastVerdict, st.LastDone, st.LastError = o.RunID, o.Verdict, done.UTC(), ""
	// An early run is a full run of its stream, so its suspicion is confirmed like a regular
	// run's. Confirmation runs never trigger anything (bounded load).
	if (j.Kind != KindRun && j.Kind != KindEarly) || !o.Suspected() {
		return nil, nil, nil
	}
	confirm, err := s.enqueueConfirm(ctx, spec, st, o, done)
	if err != nil || j.Kind != KindRun || !spec.Canary() {
		return confirm, nil, err
	}
	early, err := s.enqueueEarly(ctx, spec, o, done)
	return confirm, early, err
}

// enqueueConfirm enqueues the stream's confirmation run ConfirmDelay after done, unless one is
// already pending. Called with s.mu held.
func (s *Scheduler) enqueueConfirm(ctx context.Context, spec StreamSpec, st *StreamState, o RunOutcome, done time.Time) (*queue.Job, error) {
	busy, err := s.active(ctx, st.ActiveConfirm)
	if err != nil {
		return nil, err
	}
	if busy {
		s.logf("skip     %-8s %-18s drift suspected again; job %s is already pending", KindConfirm, spec.Name, st.ActiveConfirm)
		return nil, nil
	}
	at := done.UTC().Add(s.cfg.Spec.ConfirmDelay)
	c, err := s.enqueue(ctx, KindConfirm, spec, at, at, o.RunID)
	dup := errors.Is(err, queue.ErrDuplicate) // enqueued before a restart: already pending
	if err != nil && !dup {
		return nil, err
	}
	st.ActiveConfirm = jobID(KindConfirm, spec.Name, at)
	if dup {
		return nil, nil
	}
	s.logf("enqueue  %-8s %-18s at %s: drift suspected in run %s, re-collect to confirm", KindConfirm, spec.Name, stamp(at), o.RunID)
	return &c, nil
}

// enqueueEarly enqueues, ConfirmDelay after done, an early run of every stream the canary spec
// guards that has no unfinished run, confirmation or early run (any of them tests the stream
// soon enough). Called with s.mu held.
func (s *Scheduler) enqueueEarly(ctx context.Context, canary StreamSpec, o RunOutcome, done time.Time) ([]queue.Job, error) {
	var out []queue.Job
	at := done.UTC().Add(s.cfg.Spec.ConfirmDelay)
	for _, name := range canary.CanaryFor { // sorted: stable order
		full, ok := s.cfg.Spec.Stream(name)
		if !ok {
			continue // checked by ParseSpec; a spec built by hand may still name nothing
		}
		gst := s.streams[name]
		pending := ""
		for _, id := range []string{gst.ActiveEarly, gst.ActiveRun, gst.ActiveConfirm} {
			busy, err := s.active(ctx, id)
			if err != nil {
				return out, err
			}
			if busy {
				pending = id
				break
			}
		}
		if pending != "" {
			s.logf("skip     %-8s %-18s canary %s suspects drift; job %s is already pending", KindEarly, name, canary.Name, pending)
			continue
		}
		e, err := s.enqueue(ctx, KindEarly, full, at, at, o.RunID)
		dup := errors.Is(err, queue.ErrDuplicate)
		if err != nil && !dup {
			return out, err
		}
		gst.ActiveEarly = jobID(KindEarly, name, at)
		if dup {
			continue
		}
		s.logf("enqueue  %-8s %-18s at %s: canary %s suspects drift in run %s, run the full stream early", KindEarly, name, stamp(at), canary.Name, o.RunID)
		out = append(out, e)
	}
	return out, nil
}

// Drain runs due jobs until none is leasable at clock.Now(). after, when not nil, is called after
// every job (for example to persist state).
func (s *Scheduler) Drain(ctx context.Context, clock Clock, after func(Result) error) ([]Result, error) {
	var out []Result
	for {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		r, ok, err := s.RunNext(ctx, clock)
		if err != nil {
			return out, err
		}
		if !ok {
			return out, nil
		}
		out = append(out, r)
		if after != nil {
			if err := after(r); err != nil {
				return out, err
			}
		}
	}
}

// NextWake returns the earliest time at which there may be work: a stream's next slot or a queued
// job becoming leasable.
func (s *Scheduler) NextWake(ctx context.Context) (time.Time, bool, error) {
	t, ok, err := s.cfg.Queue.NextDue(ctx)
	if err != nil {
		return time.Time{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, st := range s.streams { // a minimum: iteration order does not matter
		if !ok || st.NextRun.Before(t) {
			t, ok = st.NextRun, true
		}
	}
	return t, ok, nil
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }
