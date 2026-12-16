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
	"regexp"
	"syscall"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/alert"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue/pgqueue"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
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
	alerts := fs.Bool("alerts", false, "after every job, send alerts for new drift transitions and gaps (see emctl alerts)")
	alertCfg := addAlertFlags(fs, "alert-")
	watchSources := fs.String("watch-sources", "", "also poll these provider change sources (kind WatchSources) after jobs, at most every --watch-interval")
	watchDir := fs.String("watch-dir", "", "change watcher directory (default <store>/watch)")
	watchInterval := fs.Duration("watch-interval", 24*time.Hour, "minimum time between change-watcher polls")
	weeklyOut := fs.String("weekly-out", "", "after jobs, write the Weekly Drift Report of the last complete ISO week into this directory once (see emctl weekly)")
	weeklyEmailTo := fs.String("weekly-email-to", "", "email each weekly report once to these comma-separated addresses (needs --weekly-out; uses the --alert-email-from and --alert-smtp-* settings)")
	changelogOut := fs.String("changelog-out", "", "after jobs, write the public provider changelog (changelog.html, changelog.json; see emctl changelog) into this directory when its content changed. Writes files only; it never publishes")
	changelogDelay := fs.Duration("changelog-delay", report.DefaultChangelogDelay, "publication delay of the changelog (needs --changelog-out)")
	queueDSNEnv := fs.String("queue-dsn-env", "", "keep the job queue in PostgreSQL (ADR-0002): name of the environment variable holding the connection string; the DSN itself is never a flag and never printed. Default: the queue lives in the state file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *specPath == "" || *storeDir == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: emctl schedule --spec FILE --store DIR [--once | --until DURATION] [--now RFC3339] [--alerts] [--alert-webhook URL] [--alert-chat slack|teams] [--alert-email-to ADDRS] [--weekly-out DIR [--weekly-email-to ADDRS]] [--changelog-out DIR [--changelog-delay 168h]] [--queue-dsn-env NAME]")
		return errUsage
	}
	if *weeklyEmailTo != "" && *weeklyOut == "" {
		return errors.New("--weekly-email-to needs --weekly-out")
	}
	if *changelogOut == "" {
		var delaySet bool
		fs.Visit(func(f *flag.Flag) { delaySet = delaySet || f.Name == "changelog-delay" })
		if delaySet {
			return errors.New("--changelog-delay needs --changelog-out")
		}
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
	runner, err := newStoreRunner(ctx, spec, *storeDir, stdout)
	if err != nil {
		return err
	}
	statePath := filepath.Join(*storeDir, scheduleDir, spec.Name+".state.json")
	sq, err := openScheduleQueue(ctx, *queueDSNEnv, statePath, spec.Name)
	if err != nil {
		return err
	}
	defer sq.close()
	s, err := scheduler.New(scheduler.Config{Spec: spec, Queue: sq.queue, Runner: runner.run, Gaps: runner.recordGap, Log: stdout}, sq.prior)
	if err != nil {
		return err
	}
	var wp *watchPoller
	if *watchSources != "" {
		if *watchDir == "" {
			*watchDir = filepath.Join(*storeDir, "watch")
		}
		if wp, err = newWatchPoller(*watchSources, *watchDir, *watchInterval, stdout); err != nil {
			return err
		}
	}
	var cw *changelogWriter
	if *changelogOut != "" {
		dir := *watchDir
		if dir == "" {
			dir = filepath.Join(*storeDir, "watch")
		}
		if cw, err = newChangelogWriter(runner.ledgerPath, dir, *changelogOut, *changelogDelay, stdout); err != nil {
			return err
		}
	}
	var weeklyMail *alert.Email
	if *weeklyEmailTo != "" {
		if weeklyMail, err = alertCfg.smtp.email(*weeklyEmailTo); err != nil {
			return fmt.Errorf("weekly email: %w", err)
		}
	}
	var al *alerter
	if *alerts || alertCfg.enabled() {
		if al, err = newAlerter(*storeDir, alertCfg, stdout); err != nil {
			return err
		}
	}
	persist := func() error {
		if err := scheduler.SaveState(statePath, s, sq.memory); err != nil {
			return err
		}
		if al != nil {
			// Alerts are best effort here: evidence collection never stops because a receiver is
			// down. Undelivered alerts stay behind the cursor and go out on the next attempt.
			if _, err := al.dispatch(ctx); err != nil {
				fmt.Fprintf(stdout, "alerts   not delivered (will retry): %v\n", err)
			}
		}
		if wp != nil {
			wp.maybePoll(ctx, clock.Now()) // best effort, like alerts: never stops collection
		}
		if *weeklyOut != "" {
			maybeWeekly(ctx, *storeDir, *watchDir, *weeklyOut, clock.Now(), weeklyMail, stdout) // best effort too
		}
		if cw != nil {
			cw.maybeWrite(clock.Now()) // best effort too; after the poll, so new change entries are in
		}
		return nil
	}
	opts := scheduler.LoopOptions{Persist: persist}
	fmt.Fprintf(stdout, "schedule %s: %d stream(s), clock %s, state %s, queue %s\n", spec.Name, len(spec.Streams), clockName(clock), statePath, sq.name)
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

// scheduleQueue is the job queue of `emctl schedule` and the stream state that goes with it.
type scheduleQueue struct {
	queue  scheduler.JobQueue
	memory *queue.Memory // the file-backed queue saved with the stream state; nil for PostgreSQL
	prior  map[string]scheduler.StreamState
	name   string // for the log: never contains the DSN
	close  func()
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// openScheduleQueue opens the file-backed in-memory queue (dsnEnv empty) or the PostgreSQL queue
// whose DSN is in the environment variable dsnEnv. The DSN is a credential: it is read only from
// the environment, and no message or error here or in pgqueue contains it.
func openScheduleQueue(ctx context.Context, dsnEnv, statePath, schedule string) (*scheduleQueue, error) {
	if dsnEnv == "" {
		prior, q, err := scheduler.LoadState(statePath, schedule, queue.DefaultBackoff)
		if err != nil {
			return nil, err
		}
		return &scheduleQueue{queue: q, memory: q, prior: prior, name: "file (in the state file)", close: func() {}}, nil
	}
	if !envName.MatchString(dsnEnv) {
		return nil, errors.New("--queue-dsn-env takes the NAME of an environment variable (letters, digits, _), not a connection string")
	}
	dsn := os.Getenv(dsnEnv)
	if dsn == "" {
		return nil, fmt.Errorf("--queue-dsn-env: environment variable %s is empty or not set", dsnEnv)
	}
	prior, err := scheduler.LoadStreams(statePath, schedule)
	if err != nil {
		return nil, err
	}
	pq, err := pgqueue.Open(ctx, dsn, queue.DefaultBackoff)
	if err != nil {
		return nil, fmt.Errorf("queue database from $%s: %w", dsnEnv, err)
	}
	if err := pq.Migrate(ctx); err != nil {
		pq.Close()
		return nil, fmt.Errorf("queue database from $%s: %w", dsnEnv, err)
	}
	return &scheduleQueue{queue: pq, prior: prior, name: "postgres (DSN from $" + dsnEnv + ")", close: pq.Close}, nil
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
	pub        *publisher
	ledger     *drift.Ledger
	ledgerPath string
	stdout     io.Writer
}

func newStoreRunner(ctx context.Context, spec *scheduler.Spec, store string, stdout io.Writer) (*storeRunner, error) {
	sets, err := loadStreamSets(spec)
	if err != nil {
		return nil, err
	}
	ledgerPath, err := openStore(store)
	if err != nil {
		return nil, err
	}
	pub, err := openSigningPublisher(ctx, "", filepath.Join(store, "keys"), "")
	if err != nil {
		return nil, err
	}
	ledger, err := drift.LoadFile(ledgerPath, drift.DefaultPolicy)
	if err != nil {
		return nil, fmt.Errorf("ledger: %w", err)
	}
	return &storeRunner{store: store, sets: sets, pub: pub,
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
		Pub: r.pub, Store: r.store, Ledger: r.ledger}, r.stdout)
	if err != nil {
		return scheduler.RunOutcome{}, err
	}
	if err := r.ledger.SaveFile(r.ledgerPath); err != nil {
		return scheduler.RunOutcome{}, err
	}
	return scheduler.RunOutcome{RunID: res.Outcome.Manifest.RunID, Verdict: string(res.Outcome.Result.Verdict), Events: res.Events}, nil
}

// streamID is the ledger stream of a schedule stream's runs (bundle.StreamOf of their manifests).
func (r *storeRunner) streamID(st scheduler.StreamSpec) string {
	set := r.sets[st.Name]
	rec := simRecipe(set)
	return bundle.StreamID(rec.Provider, set.Metadata.EvidenceType, set.Metadata.Name, rec.Name)
}

// recordGap appends a scheduler gap to the store's ledger and saves it before returning, so a
// crash cannot lose it. Slots the ledger already records as gaps (the scheduler state was lost
// after the ledger was saved) are left out rather than refused, so recording is idempotent.
func (r *storeRunner) recordGap(_ context.Context, st scheduler.StreamSpec, g drift.Gap) error {
	stream := r.streamID(st)
	parts, err := uncoveredGaps(g, st.Interval, r.ledger.Gaps(stream))
	if err != nil {
		return err
	}
	if len(parts) == 0 {
		fmt.Fprintf(r.stdout, "gap      %s..%s of %s is already in the ledger\n", g.From, g.To, stream)
		return nil
	}
	for _, p := range parts {
		if _, err := r.ledger.Append(drift.GapObservation(stream, ledgerNow(r.ledger, stream), p)); err != nil {
			return err
		}
	}
	return r.ledger.SaveFile(r.ledgerPath)
}

// ledgerNow is the wall-clock time for a new entry of stream, never before the stream's latest
// entry (run entries carry the time-stamp authority's time, which may run slightly ahead). It is
// cut to whole seconds like time-stamp tokens, or a run stamped later in the same second would
// look older than the gap and be refused as a backfill.
func ledgerNow(l *drift.Ledger, stream string) string {
	now := time.Now().UTC().Truncate(time.Second)
	for k := len(l.Entries) - 1; k >= 0; k-- {
		if o := l.Entries[k].Observation; o.Stream == stream {
			if t, err := time.Parse(time.RFC3339Nano, o.At); err == nil && t.After(now) {
				now = t
			}
			break
		}
	}
	return now.Format(time.RFC3339Nano)
}

// uncoveredGaps splits gap g (slots interval apart) into the runs of slots that no recorded gap
// covers, keeping its reason and detail.
func uncoveredGaps(g drift.Gap, interval time.Duration, recorded []drift.Gap) ([]drift.Gap, error) {
	from, err := time.Parse(time.RFC3339, g.From)
	if err != nil {
		return nil, fmt.Errorf("gap: %w", err)
	}
	type span struct{ from, to time.Time }
	var spans []span
	for _, p := range recorded {
		f, err1 := time.Parse(time.RFC3339, p.From)
		t, err2 := time.Parse(time.RFC3339, p.To)
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("ledger gap %+v is malformed", p)
		}
		spans = append(spans, span{f, t})
	}
	covered := func(t time.Time) bool {
		for _, sp := range spans {
			if !t.Before(sp.from) && !t.After(sp.to) {
				return true
			}
		}
		return false
	}
	var out []drift.Gap
	var cur *drift.Gap
	for i := 0; i < g.Slots; i++ {
		t := from.Add(time.Duration(i) * interval)
		if covered(t) {
			cur = nil
			continue
		}
		if cur == nil {
			out = append(out, drift.Gap{From: stamp(t), Reason: g.Reason, Detail: g.Detail})
			cur = &out[len(out)-1]
		}
		cur.To, cur.Slots = stamp(t), cur.Slots+1
	}
	return out, nil
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }
