package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
	"github.com/hassaankhalid225/evidence-mesh/internal/scheduler"
)

// scheduleDir holds the scheduler state (stream slots and the job queue) inside a run store.
const scheduleDir = "schedule"

func cmdSchedule(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("schedule", flag.ContinueOnError)
	fs.SetOutput(stderr)
	specPath := fs.String("spec", "", "schedule file (YAML), e.g. fixtures/schedules/sim-daily.yaml")
	storeDir := fs.String("store", "", "run store: packs in <store>/runs, ledger in <store>/ledger.jsonl, scheduler state in <store>/schedule")
	once := fs.Bool("once", false, "run one tick, run every job that is due, then exit")
	until := fs.Duration("until", 0, "keep scheduling for this long (e.g. 72h), then exit")
	nowFlag := fs.String("now", "", "start the scheduler clock at this RFC 3339 time; time is then simulated (for tests and demos)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *specPath == "" || *storeDir == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: emctl schedule --spec FILE --store DIR [--once | --until DURATION] [--now RFC3339]")
		return errUsage
	}
	if *once && *until != 0 {
		return errors.New("use either --once or --until, not both")
	}
	if *until < 0 {
		return errors.New("--until must be positive")
	}
	clock, err := scheduleClock(*nowFlag)
	if err != nil {
		return err
	}
	if _, simulated := clock.(*scheduler.FakeClock); simulated && !*once && *until == 0 {
		return errors.New("--now needs --once or --until (simulated time never waits)")
	}
	spec, err := scheduler.LoadSpec(*specPath)
	if err != nil {
		return err
	}
	runner, err := newStoreRunner(spec, *storeDir, stdout)
	if err != nil {
		return err
	}
	statePath := filepath.Join(*storeDir, scheduleDir, spec.Name+".state.json")
	prior, q, err := scheduler.LoadState(statePath, spec.Name, queue.DefaultBackoff)
	if err != nil {
		return err
	}
	s, err := scheduler.New(scheduler.Config{Spec: spec, Queue: q, Runner: runner.run, Log: stdout}, prior)
	if err != nil {
		return err
	}
	persist := func() error { return scheduler.SaveState(statePath, s, q) }
	opts := scheduler.LoopOptions{Persist: persist}
	fmt.Fprintf(stdout, "schedule %s: %d stream(s), clock %s, state %s\n", spec.Name, len(spec.Streams), clockName(clock), statePath)
	switch {
	case *once:
		_, err = s.Once(ctx, clock, opts)
	default:
		if *until != 0 {
			opts.Until = clock.Now().Add(*until)
			opts.MaxSleep = *until // a simulated clock need not wake up early
		}
		if _, simulated := clock.(*scheduler.FakeClock); !simulated {
			opts.MaxSleep = 0 // default cap for the wall clock
			var stop context.CancelFunc
			ctx, stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
			defer stop()
		}
		err = s.Loop(ctx, clock, opts)
		if errors.Is(err, context.Canceled) {
			err = nil // interrupted: state is saved below
		}
	}
	if perr := persist(); err == nil {
		err = perr
	}
	if err != nil {
		return err
	}
	printScheduleState(stdout, spec, s.States())
	return nil
}

func scheduleClock(now string) (scheduler.Clock, error) {
	if now == "" {
		return scheduler.RealClock{}, nil
	}
	t, err := time.Parse(time.RFC3339, now)
	if err != nil {
		return nil, fmt.Errorf("--now: %w", err)
	}
	return scheduler.NewFakeClock(t), nil
}

func clockName(c scheduler.Clock) string {
	if _, ok := c.(*scheduler.FakeClock); ok {
		return "simulated from " + c.Now().Format(time.RFC3339)
	}
	return "wall clock"
}

func printScheduleState(w io.Writer, spec *scheduler.Spec, states map[string]scheduler.StreamState) {
	fmt.Fprintf(w, "\n%-18s %-21s %5s %8s %-8s %s\n", "stream", "next run", "runs", "confirms", "last", "pending confirmation")
	for _, st := range spec.Streams {
		ss := states[st.Name]
		pending := "-"
		if ss.ActiveConfirm != "" {
			pending = ss.ActiveConfirm
		}
		last := ss.LastVerdict
		if last == "" {
			last = "-"
		}
		fmt.Fprintf(w, "%-18s %-21s %5d %8d %-8s %s\n", st.Name, ss.NextRun.Format(time.RFC3339), ss.Runs, ss.Confirmations, last, pending)
	}
}

// storeRunner runs scheduled streams the way `emctl demo --store` runs a fixture set: seed a
// fresh simulated tenant, switch its behaviour to the stream's profile, run the campaign into the
// store, verify the pack and append it to the store's drift ledger.
type storeRunner struct {
	store      string
	sets       map[string]*fixture.Set // by stream name
	signer     evidence.Signer
	tsa        evidence.Timestamper
	tsaRoot    []byte
	ledger     *drift.Ledger
	ledgerPath string
	stdout     io.Writer
}

func newStoreRunner(spec *scheduler.Spec, store string, stdout io.Writer) (*storeRunner, error) {
	sets, err := loadStreamSets(spec)
	if err != nil {
		return nil, err
	}
	ledgerPath, err := openStore(store)
	if err != nil {
		return nil, err
	}
	signer, err := demoSigner("", filepath.Join(store, "keys"))
	if err != nil {
		return nil, err
	}
	tsa, tsaRoot, err := demoTSA("", store)
	if err != nil {
		return nil, err
	}
	ledger, err := drift.LoadFile(ledgerPath, drift.DefaultPolicy)
	if err != nil {
		return nil, fmt.Errorf("ledger: %w", err)
	}
	return &storeRunner{store: store, sets: sets, signer: signer, tsa: tsa, tsaRoot: tsaRoot,
		ledger: ledger, ledgerPath: ledgerPath, stdout: stdout}, nil
}

// loadStreamSets loads every stream's fixture set. Two streams may not use the same fixture set:
// they would share one drift stream in the ledger and mix their histories.
func loadStreamSets(spec *scheduler.Spec) (map[string]*fixture.Set, error) {
	sets := map[string]*fixture.Set{}
	owner := map[string]string{}
	for _, st := range spec.Streams {
		s, err := fixture.LoadFile(st.Fixture)
		if err != nil {
			return nil, fmt.Errorf("stream %s: %w", st.Name, err)
		}
		if s.Metadata.Provider != st.Provider {
			return nil, fmt.Errorf("stream %s: fixture %s is for provider %q, the stream names %q", st.Name, st.Fixture, s.Metadata.Provider, st.Provider)
		}
		if prev, dup := owner[s.Metadata.Name]; dup {
			return nil, fmt.Errorf("streams %s and %s both use fixture set %s (their drift histories would mix)", prev, st.Name, s.Metadata.Name)
		}
		owner[s.Metadata.Name] = st.Name
		sets[st.Name] = s
	}
	return sets, nil
}

func (r *storeRunner) run(ctx context.Context, st scheduler.StreamSpec) (scheduler.RunOutcome, error) {
	profile, ok := sim.NamedProfiles()[st.Profile]
	if !ok {
		return scheduler.RunOutcome{}, queue.Permanent(fmt.Errorf("unknown profile %q", st.Profile))
	}
	set := r.sets[st.Name]
	env, err := startSim(st.LockKey, sim.DefaultProfile())
	if err != nil {
		return scheduler.RunOutcome{}, err
	}
	defer env.stop()
	captures := capture.NewMemory()
	gt, err := seedSet(ctx, env.prov, set, captures, r.stdout)
	if err != nil {
		return scheduler.RunOutcome{}, err
	}
	switchBehaviour(env, profile, r.stdout)
	res, err := runSet(ctx, setRun{Prov: env.prov, Set: set, GroundTruth: gt, Captures: captures,
		Signer: r.signer, TSA: r.tsa, TSARoot: r.tsaRoot, Store: r.store, Ledger: r.ledger}, r.stdout)
	if err != nil {
		return scheduler.RunOutcome{}, err
	}
	if err := r.ledger.SaveFile(r.ledgerPath); err != nil {
		return scheduler.RunOutcome{}, err
	}
	return scheduler.RunOutcome{RunID: res.Outcome.Manifest.RunID, Verdict: string(res.Outcome.Result.Verdict), Events: res.Events}, nil
}
