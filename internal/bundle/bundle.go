// Package bundle builds and verifies period Validation Evidence Packs: every run of the selected
// test streams within a period, the drift ledger that records them, and a signed, time-stamped
// index (PRD FR-EVD-05, FR-EVD-07).
//
// The completeness rule (FR-EVD-07) is enforced by the verifier, not just the builder: every
// ledger entry inside the period for the selected streams must be in the bundle, so failing,
// INCONCLUSIVE or flaky runs cannot be left out.
package bundle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// File layout of a bundle directory.
const (
	FileIndex         = "bundle.json"
	FileIndexEnvelope = "bundle.dsse.json"
	FileIndexTS       = "bundle.tsr"
	FileLedger        = "ledger.jsonl"
	DirRuns           = "runs"
	FileGuide         = "VERIFY.md"

	Schema      = "https://evidencemesh.io/schemas/period-pack/v1"
	PayloadType = "application/vnd.evidencemesh.period-pack+json; version=1"
)

var runIDRE = regexp.MustCompile(`^run_[0-9a-f]{32}$`)

// RunRef lists one run in the bundle.
type RunRef struct {
	RunID          string            `json:"runId"`
	Stream         string            `json:"stream"`
	At             string            `json:"at"`
	Verdict        reconcile.Verdict `json:"verdict"`
	ManifestSHA256 string            `json:"manifestSha256"`
	// Plan is the run's test plan version as the ledger records it (ADR-0026); absent for a run
	// whose plan was not pre-registered before seeding. P08 compares it with the run pack.
	Plan *evidence.PlanVersion `json:"plan,omitempty"`
}

// PlanChangeRef lists one plan change in the period (ADR-0026): a run whose test plan differs
// from that of its stream's previous run (in or before the period). Its drift transitions carry
// the same change (drift.Event.PlanChanged), so results on either side are never compared
// silently.
type PlanChangeRef struct {
	Stream string `json:"stream"`
	RunID  string `json:"runId"`
	At     string `json:"at"`
	drift.PlanChange
}

// StreamSummary counts verdicts per stream in the period.
type StreamSummary struct {
	Stream       string `json:"stream"`
	Runs         int    `json:"runs"`
	Pass         int    `json:"pass"`
	Warn         int    `json:"warn"`
	Fail         int    `json:"fail"`
	Inconclusive int    `json:"inconclusive"`
	FirstRun     string `json:"firstRun"`
	LastRun      string `json:"lastRun"`
	// GapSlots counts scheduled slots in the period with no run (recorded gaps).
	GapSlots int `json:"gapSlots,omitempty"`
}

// GapRef lists one recorded gap in the bundle: scheduled slots of a stream with no run
// (FR-DRF-07, FR-EVD-05 "anomalies … gaps"). RecordedAt is when the scheduler recorded it.
type GapRef struct {
	Stream     string `json:"stream"`
	RecordedAt string `json:"recordedAt"`
	drift.Gap
}

// LedgerRef pins the ledger shipped in the bundle.
type LedgerRef struct {
	Entries  int    `json:"entries"`
	HeadHash string `json:"headHash"`
	SHA256   string `json:"sha256"`
}

// Index is the signed bundle payload.
type Index struct {
	Schema      string          `json:"schema"`
	BundleID    string          `json:"bundleId"`
	CreatedAt   string          `json:"createdAt"`
	PeriodFrom  string          `json:"periodFrom"`
	PeriodTo    string          `json:"periodTo"`
	Streams     []string        `json:"streams"`
	Ledger      LedgerRef       `json:"ledger"`
	Runs        []RunRef        `json:"runs"`
	Summary     []StreamSummary `json:"summary"`
	DriftEvents []drift.Event   `json:"driftEvents"`
	OpenIssues  []drift.Issue   `json:"openIssuesAtPeriodEnd"`
	// Gaps are the recorded gaps in the period (absent when there are none).
	Gaps []GapRef `json:"gaps,omitempty"`
	// PlanChanges are the test plan changes in the period (ADR-0026; absent when there are none).
	PlanChanges []PlanChangeRef `json:"planChanges,omitempty"`
	Wording     string          `json:"wording"`
}

// Wording states what a period pack is.
const Wording = "Objective test results for the listed test streams and period, for use in the recipient's own " +
	"method validation or verification. Every recorded run in the period is included, whatever its result. " +
	"This is not a statement that any method is valid, and it makes no claim about admissibility."

// Store is a run store: <Root>/ledger.jsonl and <Root>/runs/<runId>/ (one evidence pack per run).
type Store struct{ Root string }

// LedgerPath returns the ledger file path.
func (s Store) LedgerPath() string { return filepath.Join(s.Root, FileLedger) }

// RunDir returns the pack directory of a run.
func (s Store) RunDir(runID string) string { return filepath.Join(s.Root, DirRuns, runID) }

// BuildInput selects what goes into a bundle.
type BuildInput struct {
	Store      Store
	From, To   time.Time
	Streams    []string // empty = every stream with a run in the period
	OutDir     string
	Signer     evidence.Signer
	TSA        evidence.Timestamper
	TSARootPEM []byte
	KeyHistory []byte // publisher key history to ship (keys/history.jsonl), optional
	Now        time.Time
	// BundleID, when set, is the pack's bundleId ("bundle_" and 32 lowercase hex digits); empty
	// means a random one. emserver derives it from the generation job's ID (ADR-0024), so the same
	// job always names the same pack and a rebuild with the same inputs gives the same index.
	BundleID string
}

// BundleIDRE is the form of a bundle ID.
var BundleIDRE = regexp.MustCompile(`^bundle_[0-9a-f]{32}$`)

func inPeriod(at string, from, to time.Time) (bool, error) {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return false, err
	}
	return !t.Before(from) && !t.After(to), nil
}

// ErrUnknownStream is returned (wrapped) when a requested stream has no entry in the ledger up to
// the period end.
var ErrUnknownStream = errors.New("stream has no runs in the ledger up to the period end")

// selectRuns returns the ledger entries that the bundle must contain, and the streams it covers.
//
// With no streams requested, the bundle covers every stream the ledger has seen up to the end of the
// period — including streams with no run inside the period. A test that stopped running therefore
// shows up as a stream with zero runs instead of silently disappearing (FR-EVD-07: failing or
// awkward results cannot be dropped by simply no longer running them). A requested stream that the
// ledger has never seen is an error.
func selectRuns(l *drift.Ledger, from, to time.Time, streams []string) ([]drift.Entry, []string, error) {
	want := map[string]bool{}
	for _, s := range streams {
		want[s] = true
	}
	var out []drift.Entry
	known := map[string]bool{}
	for _, e := range l.Entries {
		ok, err := inPeriod(e.Observation.At, time.Time{}, to)
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			continue
		}
		known[e.Observation.Stream] = true
		if inP, _ := inPeriod(e.Observation.At, from, to); !inP || (len(want) > 0 && !want[e.Observation.Stream]) {
			continue
		}
		out = append(out, e)
	}
	if len(want) == 0 {
		for s := range known {
			streams = append(streams, s)
		}
	}
	for _, s := range streams {
		if !known[s] {
			return nil, nil, fmt.Errorf("bundle: stream %q: %w", s, ErrUnknownStream)
		}
	}
	streams = append([]string(nil), streams...)
	sort.Strings(streams)
	return out, streams, nil
}

// derived is everything in the index that follows from the ledger.
type derived struct {
	Entries []drift.Entry // the selected ledger entries (runs and gaps), in ledger order
	Runs    []RunRef
	Summary []StreamSummary
	Events  []drift.Event
	Open    []drift.Issue
	Gaps    []GapRef // nil when the period has none
	Streams []string
	// PlanChanges are the plan changes in the period (nil when none).
	PlanChanges []PlanChangeRef
}

// derive computes everything in the index that follows from the ledger: run list, summary, gaps,
// drift events in the period and open issues at period end. The verifier calls it too.
func derive(l *drift.Ledger, from, to time.Time, streams []string) (*derived, error) {
	entries, streams, err := selectRuns(l, from, to, streams)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, s := range streams {
		want[s] = true
	}
	sums := map[string]*StreamSummary{}
	runs := []RunRef{}
	events := []drift.Event{}
	var gaps []GapRef
	gapSlots := map[string]int{}
	for _, e := range entries {
		o := e.Observation
		if o.Gap != nil {
			gaps = append(gaps, GapRef{Stream: o.Stream, RecordedAt: o.At, Gap: *o.Gap})
			gapSlots[o.Stream] += o.Gap.Slots
			continue
		}
		runs = append(runs, RunRef{RunID: o.RunID, Stream: o.Stream, At: o.At, Verdict: o.Verdict, ManifestSHA256: o.ManifestSHA256, Plan: o.Plan})
		s := sums[o.Stream]
		if s == nil {
			s = &StreamSummary{Stream: o.Stream, FirstRun: o.At}
			sums[o.Stream] = s
		}
		s.Runs++
		s.LastRun = o.At
		switch o.Verdict {
		case reconcile.Pass:
			s.Pass++
		case reconcile.Warn:
			s.Warn++
		case reconcile.Fail:
			s.Fail++
		case reconcile.Inconclusive, reconcile.SeedIncomplete:
			// SEED_INCOMPLETE is counted as inconclusive: no PASS/FAIL was given. The run
			// list shows each run's own verdict.
			s.Inconclusive++
		}
		events = append(events, e.Events...)
	}
	summary := []StreamSummary{}
	for _, st := range streams {
		s := StreamSummary{Stream: st}
		if p := sums[st]; p != nil {
			s = *p
		}
		s.GapSlots = gapSlots[st]
		summary = append(summary, s)
	}
	// Replay the ledger up to the end of the period to get the state at period end.
	replay, err := drift.NewLedger(l.Tracker.Policy)
	if err != nil {
		return nil, err
	}
	for _, e := range l.Entries {
		if ok, _ := inPeriod(e.Observation.At, time.Time{}, to); ok {
			if _, err := replay.Append(e.Observation); err != nil {
				return nil, err
			}
		}
	}
	open := []drift.Issue{}
	for _, i := range replay.Tracker.Open() {
		if want[i.Stream] {
			open = append(open, i)
		}
	}
	return &derived{Entries: entries, Runs: runs, Summary: summary, Events: events, Open: open, Gaps: gaps, Streams: streams,
		PlanChanges: planChanges(l, entries)}, nil
}

// planChanges lists the selected runs whose test plan differs from that of their stream's
// previous run in the ledger (ADR-0026). A stream's first run is no change.
func planChanges(l *drift.Ledger, selected []drift.Entry) []PlanChangeRef {
	all := l.PlanChanges()
	var out []PlanChangeRef
	for _, e := range selected {
		if c := all[e.Seq]; c != nil {
			o := e.Observation
			out = append(out, PlanChangeRef{Stream: o.Stream, RunID: o.RunID, At: o.At, PlanChange: *c})
		}
	}
	return out
}

// Selection is what a period pack for a period and a set of streams contains, computed from a
// ledger by the same code that Build uses to write the index and that Verify uses to check it
// (P05, P06). It lets a caller show what a pack would contain without building or signing it.
type Selection struct {
	// From and To are the period, both ends inclusive, in UTC.
	From, To time.Time
	// Entries are the selected ledger entries (runs and gaps) in ledger order.
	Entries []drift.Entry
	Runs    []RunRef
	Summary []StreamSummary
	Events  []drift.Event
	Open    []drift.Issue
	Gaps    []GapRef // nil when the period has none
	// Streams are the streams the pack covers: the requested ones, or, with none requested, every
	// stream the ledger records up to the period end (including streams with no run in the period).
	Streams []string
	// PlanChanges are the test plan changes in the period (ADR-0026; nil when none).
	PlanChanges []PlanChangeRef
}

// Select computes what a period pack built from ledger l for [from, to] (both inclusive) and the
// given streams (empty = all) would contain. It applies the same rules as Build: the end must be
// after the start, and a requested stream the ledger has not recorded up to the end is an error
// (wrapping ErrUnknownStream). An empty selection is not an error here; Build refuses it.
func Select(l *drift.Ledger, from, to time.Time, streams []string) (*Selection, error) {
	if !to.After(from) {
		return nil, errPeriod
	}
	if from.Nanosecond() != 0 || to.Nanosecond() != 0 {
		return nil, errPeriodSeconds
	}
	from, to = from.UTC(), to.UTC()
	d, err := derive(l, from, to, streams)
	if err != nil {
		return nil, err
	}
	return &Selection{From: from, To: to, Entries: d.Entries, Runs: d.Runs, Summary: d.Summary, Events: d.Events,
		Open: d.Open, Gaps: d.Gaps, Streams: d.Streams, PlanChanges: d.PlanChanges}, nil
}

var errPeriod = errors.New("bundle: period end must be after period start")

// errPeriodSeconds: the index records the period to the second (RFC 3339 without fractions), so a
// fractional bound would make the recorded period and the selection disagree, and P05 would fail.
var errPeriodSeconds = errors.New("bundle: period bounds must be whole seconds")

// Build writes a bundle to in.OutDir (which must not exist) and returns its index.
func Build(ctx context.Context, in BuildInput) (*Index, error) {
	if !in.To.After(in.From) {
		return nil, errPeriod
	}
	bundleID := in.BundleID
	switch {
	case bundleID == "":
		bundleID = evidence.NewID("bundle_")
	case !BundleIDRE.MatchString(bundleID):
		return nil, fmt.Errorf("bundle: bundle ID %q is not \"bundle_\" and 32 lowercase hex digits", bundleID)
	}
	if _, err := os.Stat(in.OutDir); err == nil {
		return nil, fmt.Errorf("bundle: %s already exists", in.OutDir)
	}
	l, err := drift.LoadFile(in.Store.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		return nil, fmt.Errorf("bundle: ledger: %w", err)
	}
	if len(l.Entries) == 0 {
		return nil, errors.New("bundle: the ledger is empty")
	}
	d, err := Select(l, in.From, in.To, in.Streams)
	if err != nil {
		return nil, err
	}
	runs, summary, events, open, streams := d.Runs, d.Summary, d.Events, d.Open, d.Streams
	if len(runs) == 0 {
		return nil, errors.New("bundle: no runs in the selected period and streams")
	}
	if err := os.MkdirAll(filepath.Join(in.OutDir, DirRuns), 0o750); err != nil {
		return nil, err
	}
	for _, r := range runs {
		// A cancelled context (a cancelled server-side job, ADR-0024) stops the copy between runs.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !runIDRE.MatchString(r.RunID) {
			return nil, fmt.Errorf("bundle: unexpected run id %q", r.RunID)
		}
		if err := copyTree(in.Store.RunDir(r.RunID), filepath.Join(in.OutDir, DirRuns, r.RunID)); err != nil {
			return nil, fmt.Errorf("bundle: run %s: %w (every run in the period must be available)", r.RunID, err)
		}
	}
	var lb strings.Builder
	if err := l.WriteJSONL(&lb); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(in.OutDir, FileLedger), []byte(lb.String()), 0o600); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(lb.String()))
	idx := &Index{
		Schema: Schema, BundleID: bundleID, CreatedAt: in.Now.UTC().Format(time.RFC3339),
		PeriodFrom: in.From.UTC().Format(time.RFC3339), PeriodTo: in.To.UTC().Format(time.RFC3339), Streams: streams,
		Ledger: LedgerRef{Entries: len(l.Entries), HeadHash: l.Entries[len(l.Entries)-1].Hash, SHA256: hex.EncodeToString(sum[:])},
		Runs:   runs, Summary: summary, DriftEvents: events, OpenIssues: open, Gaps: d.Gaps, PlanChanges: d.PlanChanges, Wording: Wording,
	}
	payload, _, err := evidence.CanonicalSHA256(idx)
	if err != nil {
		return nil, err
	}
	envJSON, tok, err := evidence.SignAndStampFile(ctx, in.Signer, in.TSA, PayloadType, payload, FileIndex)
	if err != nil {
		return nil, err
	}
	pub, err := evidence.PublicKeyPEM(in.Signer.Public())
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{FileIndex: payload, FileIndexEnvelope: envJSON, FileIndexTS: tok,
		evidence.DirKeys + "/" + in.Signer.KeyID() + ".pub.pem": pub, FileGuide: []byte(guide(idx))}
	if len(in.KeyHistory) > 0 {
		files[evidence.FileKeyHistory] = in.KeyHistory
	}
	if len(in.TSARootPEM) > 0 {
		files[evidence.FileTSARoot] = in.TSARootPEM
	}
	for name, b := range files {
		p := filepath.Join(in.OutDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			return nil, err
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			return nil, err
		}
	}
	return idx, nil
}

func guide(idx *Index) string {
	return "# Verifying this EvidenceMesh period Validation Evidence Pack\n\n" + idx.Wording + "\n\n" +
		"Run `emverify --key <publisher-key.pem> --tsa-root <tsa-root.pem> <this-directory>`\n" +
		"(emverify recognises a period pack by its bundle.json). Obtain the key and the TSA root independently\n" +
		"of this pack; the copies in keys/ and tsa/ prove integrity, not authorship.\n" +
		"It checks the signed index, the drift ledger (hash chain and replay), that every recorded run in the period is\n" +
		"present (none can be left out), and verifies every run pack in runs/ independently.\n" +
		"See docs/methodology/VERIFYING_EVIDENCE.md (period packs).\n"
}

func copyTree(src, dst string) error {
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s is not a directory", src)
	}
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("refusing to copy non-regular file %s", p)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

// StreamOf names the stream a run belongs to: provider/evidenceType/fixture/recipe. Runs of the
// same stream are compared with each other by the drift tracker.
func StreamOf(m *evidence.Manifest) string {
	return StreamID(m.Provider, m.EvidenceType, m.Fixture.Name, m.Recipe.Name)
}

// StreamID is the drift-ledger stream of runs with these coordinates. Gap recorders use it to
// file gaps under the same stream as the runs (StreamOf) before any run exists.
func StreamID(provider, evidenceType, fixture, recipe string) string {
	return evidence.StreamID(provider, evidenceType, fixture, recipe)
}

// Observation builds the drift-ledger observation for a sealed and verified run. at must be the
// manifest's verified time-stamp time (so the ledger order matches independently provable time),
// and manifestJSON the readable manifest.json bytes (pinned by hash so P08 can match the pack).
func Observation(m *evidence.Manifest, manifestJSON []byte, at time.Time, res *reconcile.Result) drift.Observation {
	sum := sha256.Sum256(manifestJSON)
	ob := drift.ObservationFromResult(StreamOf(m), m.RunID, at.UTC().Format(time.RFC3339Nano), hex.EncodeToString(sum[:]), res)
	ob.Config = m.Fingerprint.Components
	if m.PlanVersion != nil {
		pv := *m.PlanVersion
		ob.Plan = &pv
	}
	return ob
}
