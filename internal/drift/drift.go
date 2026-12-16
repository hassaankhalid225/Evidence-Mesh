// Package drift turns per-run test results into drift state across runs.
//
// A finding's Signature (rule|container|key|childKey|field) identifies "the same problem". For
// each test stream (provider + evidence type + fixture + recipe) the tracker applies these
// deterministic rules (docs/architecture/RULES.md, "Drift"):
//
//   - a signature not present in the previous run      → suspected
//   - present in Confirmations consecutive runs         → confirmed (alerts fire)
//   - absent after being suspected/confirmed            → resolved
//   - presence flips ≥ FlakyFlips times in FlakyWindow  → flaky (tracked, never dropped)
//
// INCONCLUSIVE runs (degraded transport) and SEED_INCOMPLETE runs (seeded ground truth not proven
// intact) neither confirm nor resolve anything. Findings classed
// as documented known limitations and transport telemetry are not drift.
package drift

import (
	"fmt"
	"sort"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Status of a tracked issue.
type Status string

const (
	None      Status = ""
	Suspected Status = "suspected"
	Confirmed Status = "confirmed"
	Resolved  Status = "resolved"
	Flaky     Status = "flaky"
)

// Policy parameters. They are recorded in the ledger so history is interpretable later.
type Policy struct {
	Confirmations int `json:"confirmations"`
	FlakyWindow   int `json:"flakyWindow"`
	FlakyFlips    int `json:"flakyFlips"`
}

// DefaultPolicy matches RULES.md.
var DefaultPolicy = Policy{Confirmations: 2, FlakyWindow: 10, FlakyFlips: 3}

// Validate checks the policy is usable.
func (p Policy) Validate() error {
	if p.Confirmations < 1 || p.FlakyWindow < 2 || p.FlakyFlips < 2 || p.FlakyFlips >= p.FlakyWindow {
		return fmt.Errorf("drift: invalid policy %+v", p)
	}
	return nil
}

// Observation is one completed run of a stream.
type Observation struct {
	Stream         string            `json:"stream"`
	RunID          string            `json:"runId"`
	At             string            `json:"at"` // RFC 3339 UTC, from the manifest time-stamp
	Verdict        reconcile.Verdict `json:"verdict"`
	ManifestSHA256 string            `json:"manifestSha256"`
	Signatures     []string          `json:"signatures"` // sorted, unique
	Rules          map[string]string `json:"rules"`      // signature → rule ID
	// Config is the run's configuration fingerprint components (evidence.ConfigFingerprint).
	// When it differs from the stream's previous conclusive run, the run's events name the
	// changed components so drift caused by our own changes is not blamed on the provider.
	Config map[string]string `json:"config,omitempty"`
	// SeedIncomplete lists, for a SEED_INCOMPLETE run, the keys of the seeded items that seed
	// verification could not prove present as planted (sorted). It feeds the ops alert.
	SeedIncomplete []string `json:"seedIncomplete,omitempty"`
	// Gap, when set, makes this entry a record of scheduled slots with no run instead of a run
	// (FR-DRF-07, NFR-REL-01). A gap has no run ID, verdict, manifest or signatures, and changes
	// no drift state; it is kept so that missing days are visible and cannot be removed later.
	Gap *Gap `json:"gap,omitempty"`
}

// Gap reasons.
const (
	// GapMissed: the scheduler was not running at the slot time.
	GapMissed = "missed"
	// GapSkipped: the previous run of the stream had not finished when the slot came.
	GapSkipped = "skipped"
	// GapFailed: the slot's run failed permanently (its attempts were used up).
	GapFailed = "failed"
)

// Gap is a contiguous range of scheduled slots of one stream for which no run happened.
type Gap struct {
	From   string `json:"from"`  // first missed slot, RFC 3339 UTC
	To     string `json:"to"`    // last missed slot, RFC 3339 UTC (equal to From for one slot)
	Slots  int    `json:"slots"` // number of scheduled slots in [From, To]
	Reason string `json:"reason"`
	// Detail is optional human-readable context (for example the last error of a failed run).
	Detail string `json:"detail,omitempty"`
}

// GapObservation builds the ledger observation for a gap recorded at time at (RFC 3339 UTC).
func GapObservation(stream, at string, g Gap) Observation {
	return Observation{Stream: stream, At: at, Gap: &g, Signatures: []string{}, Rules: map[string]string{}}
}

// validGap checks a gap observation's own fields.
func validGap(o Observation) error {
	g := o.Gap
	if o.RunID != "" || o.Verdict != "" || o.ManifestSHA256 != "" || len(o.Signatures) > 0 || len(o.Rules) > 0 || o.Config != nil ||
		len(o.SeedIncomplete) > 0 {
		return fmt.Errorf("drift: a gap entry carries run data")
	}
	if g.Reason != GapMissed && g.Reason != GapSkipped && g.Reason != GapFailed {
		return fmt.Errorf("drift: unknown gap reason %q", g.Reason)
	}
	from, err1 := time.Parse(time.RFC3339, g.From)
	to, err2 := time.Parse(time.RFC3339, g.To)
	if err1 != nil || err2 != nil || to.Before(from) || g.Slots < 1 || (g.Slots == 1 && !to.Equal(from)) {
		return fmt.Errorf("drift: malformed gap %+v", *g)
	}
	return nil
}

// ObservationFromResult extracts the drift-relevant signatures of a result.
func ObservationFromResult(stream, runID, at, manifestSHA256 string, r *reconcile.Result) Observation {
	o := Observation{Stream: stream, RunID: runID, At: at, Verdict: r.Verdict, ManifestSHA256: manifestSHA256, Rules: map[string]string{}}
	if r.Verdict == reconcile.SeedIncomplete {
		o.SeedIncomplete = r.SeedCheck.IncompleteKeys()
	}
	seen := map[string]bool{}
	for _, f := range r.Findings {
		if f.Class == reconcile.Expected || f.Class == reconcile.Transport {
			continue
		}
		s := f.Signature()
		if !seen[s] {
			seen[s] = true
			o.Signatures = append(o.Signatures, s)
			o.Rules[s] = f.Rule
		}
	}
	sort.Strings(o.Signatures)
	return o
}

// Event is a status transition.
type Event struct {
	Stream    string `json:"stream"`
	Signature string `json:"signature"`
	Rule      string `json:"rule"`
	From      Status `json:"from"`
	To        Status `json:"to"`
	RunID     string `json:"runId"`
	At        string `json:"at"`
	// ConfigChanged lists our configuration components that changed since the stream's previous
	// conclusive run (empty = only the provider side can explain the transition).
	ConfigChanged []string `json:"configChanged,omitempty"`
}

// Issue is the tracked state of one signature in one stream.
type Issue struct {
	Stream      string `json:"stream"`
	Signature   string `json:"signature"`
	Rule        string `json:"rule"`
	Status      Status `json:"status"`
	FirstSeen   string `json:"firstSeen"` // run ID
	LastSeen    string `json:"lastSeen"`
	ConfirmedIn string `json:"confirmedIn,omitempty"`
	Consecutive int    `json:"consecutive"`
	Window      []bool `json:"window"` // presence in the last FlakyWindow conclusive runs, oldest first
}

func (i *Issue) flips() int {
	n := 0
	for k := 1; k < len(i.Window); k++ {
		if i.Window[k] != i.Window[k-1] {
			n++
		}
	}
	return n
}

// Tracker holds drift state. It is deterministic: the same observations in the same order always
// give the same events and state.
type Tracker struct {
	Policy Policy                       `json:"policy"`
	Issues map[string]map[string]*Issue `json:"issues"` // stream → signature → issue
	Runs   map[string]int               `json:"runs"`   // conclusive runs per stream
	// LastConfig is the configuration fingerprint of each stream's previous conclusive run.
	LastConfig map[string]map[string]string `json:"lastConfig"`
}

// NewTracker returns an empty tracker.
func NewTracker(p Policy) (*Tracker, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &Tracker{Policy: p, Issues: map[string]map[string]*Issue{}, Runs: map[string]int{}, LastConfig: map[string]map[string]string{}}, nil
}

// Clone returns a deep copy of the tracker: observing on the copy never changes t.
func (t *Tracker) Clone() *Tracker {
	c := &Tracker{Policy: t.Policy, Issues: make(map[string]map[string]*Issue, len(t.Issues)),
		Runs: make(map[string]int, len(t.Runs)), LastConfig: make(map[string]map[string]string, len(t.LastConfig))}
	for stream, iss := range t.Issues {
		m := make(map[string]*Issue, len(iss))
		for s, i := range iss {
			cp := *i
			if i.Window != nil {
				cp.Window = append([]bool(nil), i.Window...)
			}
			m[s] = &cp
		}
		c.Issues[stream] = m
	}
	for k, v := range t.Runs {
		c.Runs[k] = v
	}
	for stream, cfg := range t.LastConfig {
		var m map[string]string
		if cfg != nil {
			m = make(map[string]string, len(cfg))
			for k, v := range cfg {
				m[k] = v
			}
		}
		c.LastConfig[stream] = m
	}
	return c
}

// Observe applies one run and returns the resulting transitions in a stable order.
func (t *Tracker) Observe(o Observation) []Event {
	if o.Gap != nil || !o.Verdict.Conclusive() {
		return nil // INCONCLUSIVE and SEED_INCOMPLETE runs change no drift state (FR-DRF-03)
	}
	t.Runs[o.Stream]++
	var changed []string
	if prev, ok := t.LastConfig[o.Stream]; ok && o.Config != nil {
		changed = diffKeys(prev, o.Config)
	}
	if o.Config != nil {
		t.LastConfig[o.Stream] = o.Config
	}
	iss := t.Issues[o.Stream]
	if iss == nil {
		iss = map[string]*Issue{}
		t.Issues[o.Stream] = iss
	}
	present := map[string]bool{}
	for _, s := range o.Signatures {
		present[s] = true
	}
	var events []Event
	emit := func(i *Issue, to Status) {
		if i.Status == to {
			return
		}
		events = append(events, Event{Stream: o.Stream, Signature: i.Signature, Rule: i.Rule, From: i.Status, To: to, RunID: o.RunID, At: o.At, ConfigChanged: changed})
		i.Status = to
		if to == Confirmed && i.ConfirmedIn == "" {
			i.ConfirmedIn = o.RunID
		}
	}
	for _, s := range o.Signatures {
		if iss[s] == nil {
			iss[s] = &Issue{Stream: o.Stream, Signature: s, Rule: o.Rules[s], FirstSeen: o.RunID}
		}
	}
	keys := make([]string, 0, len(iss))
	for s := range iss {
		keys = append(keys, s)
	}
	sort.Strings(keys)
	for _, s := range keys {
		i := iss[s]
		here := present[s]
		i.Window = append(i.Window, here)
		if len(i.Window) > t.Policy.FlakyWindow {
			i.Window = i.Window[len(i.Window)-t.Policy.FlakyWindow:]
		}
		if here {
			i.Consecutive++
			i.LastSeen = o.RunID
		} else {
			i.Consecutive = 0
		}
		if i.flips() >= t.Policy.FlakyFlips {
			emit(i, Flaky)
			continue
		}
		switch {
		case here && i.Consecutive >= t.Policy.Confirmations:
			emit(i, Confirmed)
		case here && (i.Status == None || i.Status == Resolved || i.Status == Flaky):
			emit(i, Suspected)
		case !here && i.Status != Resolved:
			emit(i, Resolved)
		}
	}
	return events
}

func diffKeys(a, b map[string]string) []string {
	var out []string
	for k, v := range b {
		if a[k] != v {
			out = append(out, k)
		}
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// Open returns issues that are not resolved, sorted by stream then signature.
func (t *Tracker) Open() []Issue {
	var out []Issue
	for _, iss := range t.Issues {
		for _, i := range iss {
			if i.Status != Resolved {
				out = append(out, *i)
			}
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Stream != out[b].Stream {
			return out[a].Stream < out[b].Stream
		}
		return out[a].Signature < out[b].Signature
	})
	return out
}
