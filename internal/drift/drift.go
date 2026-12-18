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
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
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
	// TenantInstability lists the keys of the items the collection missed (COMP-001) that were
	// also absent, or changed, on the stability re-read after collection (PRD FR-SEED-05,
	// label tenant-instability-suspected), sorted. Such a run is SEED_INCOMPLETE, so it confirms
	// nothing; the items stay unconfirmed until a later run reads them back (after a re-seed).
	TenantInstability []string `json:"tenantInstability,omitempty"`
	// StabilityVerified lists the keys of the items the collection missed (COMP-001) that the
	// stability re-read found still present as planted, sorted: for those, the tenant held the
	// item and only the collection missed it. Events on their COMP-001 signatures carry
	// stabilityVerified.
	StabilityVerified []string `json:"stabilityVerified,omitempty"`
	// Gap, when set, makes this entry a record of scheduled slots with no run instead of a run
	// (FR-DRF-07, NFR-REL-01). A gap has no run ID, verdict, manifest or signatures, and changes
	// no drift state; it is kept so that missing days are visible and cannot be removed later.
	Gap *Gap `json:"gap,omitempty"`
	// Plan is the version of the stream's test plan the run followed (manifest.planVersion,
	// ADR-0026); absent for runs whose plan was not pre-registered before seeding. When it differs
	// from the plan of the stream's previous run, the run is a plan change: the ledger checks the
	// supersedes chain (evidence.CheckPlanSuccession), and the tracker never compares across it
	// silently (Tracker.Observe).
	Plan *evidence.PlanVersion `json:"plan,omitempty"`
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
	if o.RunID != "" || o.Verdict != "" || o.ManifestSHA256 != "" || len(o.Signatures) > 0 || len(o.Rules) > 0 || o.Config != nil || o.Plan != nil ||
		len(o.SeedIncomplete) > 0 || len(o.TenantInstability) > 0 || len(o.StabilityVerified) > 0 {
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
		o.SeedIncomplete = union(r.SeedCheck.IncompleteKeys(), r.StabilityCheck.IncompleteKeys())
	}
	if st := r.StabilityCheck; st != nil {
		o.TenantInstability = st.IncompleteKeys()
		o.StabilityVerified = st.VerifiedKeys()
	}
	// The same signatures a sealed manifest's drift record is checked against (V22).
	sigs, rules := evidence.DriftSignatures(r)
	if len(sigs) > 0 {
		o.Signatures, o.Rules = sigs, rules
	}
	return o
}

// union returns the sorted, unique strings of a and b (nil when both are empty).
func union(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, xs := range [][]string{a, b} {
		for _, x := range xs {
			if !seen[x] {
				seen[x] = true
				out = append(out, x)
			}
		}
	}
	sort.Strings(out)
	return out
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
	// StabilityVerified is set on a COMP-001 event when the run's stability re-read (PRD
	// FR-SEED-05) found the item still present as planted, so the tenant, not only the
	// collection, was checked before the transition. Unset when no re-read covered the item
	// (for example a provider without seed verification, or a ledger entry from before it).
	StabilityVerified bool `json:"stabilityVerified,omitempty"`
	// PlanChanged is set on every transition of the first conclusive run after the stream's test
	// plan changed (ADR-0026): the run is compared with runs of another plan version, so the
	// transition may come from the plan change and not from the provider. Unset otherwise.
	PlanChanged *PlanChange `json:"planChanged,omitempty"`
}

// PlanChange names the plan versions on either side of a plan change ("" for a run whose plan was
// not pre-registered, ADR-0026) and the definition the new plan supersedes, if it names one.
type PlanChange struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Supersedes string `json:"supersedes,omitempty"`
}

// planKey identifies a plan for change detection: its definition hash, "" for none.
func planKey(p *evidence.PlanVersion) string {
	if p == nil {
		return ""
	}
	return p.DefinitionSHA256
}

func planVersionOf(p *evidence.PlanVersion) string {
	if p == nil {
		return ""
	}
	return p.Version
}

// ChangeOf returns the plan change from prev to next, or nil when both name the same plan (or
// neither names one).
func ChangeOf(prev, next *evidence.PlanVersion) *PlanChange {
	if planKey(prev) == planKey(next) {
		return nil
	}
	c := &PlanChange{From: planVersionOf(prev), To: planVersionOf(next)}
	if next != nil {
		c.Supersedes = next.Supersedes
	}
	return c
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
	// LastPlan is the plan version of each stream's previous conclusive run (nil entry: a run
	// without one; absent: no conclusive run yet). ADR-0026.
	LastPlan map[string]*evidence.PlanVersion `json:"lastPlan,omitempty"`
}

// NewTracker returns an empty tracker.
func NewTracker(p Policy) (*Tracker, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &Tracker{Policy: p, Issues: map[string]map[string]*Issue{}, Runs: map[string]int{}, LastConfig: map[string]map[string]string{},
		LastPlan: map[string]*evidence.PlanVersion{}}, nil
}

// Clone returns a deep copy of the tracker: observing on the copy never changes t.
func (t *Tracker) Clone() *Tracker {
	c := &Tracker{Policy: t.Policy, Issues: make(map[string]map[string]*Issue, len(t.Issues)),
		Runs: make(map[string]int, len(t.Runs)), LastConfig: make(map[string]map[string]string, len(t.LastConfig)),
		LastPlan: make(map[string]*evidence.PlanVersion, len(t.LastPlan))}
	for stream, p := range t.LastPlan {
		var cp *evidence.PlanVersion
		if p != nil {
			v := *p
			cp = &v
		}
		c.LastPlan[stream] = cp
	}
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

// PlanChangeFor is the plan change Observe would treat o as (ADR-0026): the change from the plan
// version of the stream's previous conclusive run to o's, nil when there is none, when o is a gap
// or an INCONCLUSIVE or SEED_INCOMPLETE run (which compare nothing), or when o is the stream's
// first conclusive run.
func (t *Tracker) PlanChangeFor(o Observation) *PlanChange {
	if o.Gap != nil || !o.Verdict.Conclusive() {
		return nil
	}
	prev, ok := t.LastPlan[o.Stream]
	if !ok {
		return nil
	}
	return ChangeOf(prev, o.Plan)
}

// Observe applies one run and returns the resulting transitions in a stable order.
func (t *Tracker) Observe(o Observation) []Event {
	if o.Gap != nil || !o.Verdict.Conclusive() {
		return nil // INCONCLUSIVE and SEED_INCOMPLETE runs change no drift state (FR-DRF-03)
	}
	t.Runs[o.Stream]++
	var changed []string
	if prev, ok := t.LastConfig[o.Stream]; ok && o.Config != nil {
		// Components that cannot change a result (evidence.NotAttributableComponents: the TSA
		// identity) are left out; a build digest or dependency change is ours (FR-DRF-06).
		changed = evidence.AttributableChanges(prev, o.Config)
	}
	if o.Config != nil {
		t.LastConfig[o.Stream] = o.Config
	}
	// A plan change (ADR-0026) is a comparison boundary: runs of different plan versions are not
	// compared silently. Every issue's consecutive count and flaky window restart, a confirmed
	// issue seen again goes back to suspected (it must be confirmed again under the new plan), one
	// not seen is resolved, and every transition of this run is flagged with the change.
	planChange := t.PlanChangeFor(o)
	if t.LastPlan == nil {
		t.LastPlan = map[string]*evidence.PlanVersion{}
	}
	t.LastPlan[o.Stream] = o.Plan
	iss := t.Issues[o.Stream]
	if iss == nil {
		iss = map[string]*Issue{}
		t.Issues[o.Stream] = iss
	}
	if planChange != nil {
		for _, i := range iss {
			i.Consecutive, i.Window = 0, nil
		}
	}
	present := map[string]bool{}
	for _, s := range o.Signatures {
		present[s] = true
	}
	stable := map[string]bool{}
	for _, k := range o.StabilityVerified {
		stable[k] = true
	}
	var events []Event
	emit := func(i *Issue, to Status) {
		if i.Status == to {
			return
		}
		events = append(events, Event{Stream: o.Stream, Signature: i.Signature, Rule: i.Rule, From: i.Status, To: to, RunID: o.RunID, At: o.At, ConfigChanged: changed,
			StabilityVerified: present[i.Signature] && i.Rule == "COMP-001" && stable[signatureKey(i.Signature)], PlanChanged: planChange})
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
		case here && (i.Status == None || i.Status == Resolved || i.Status == Flaky || (planChange != nil && i.Status == Confirmed)):
			emit(i, Suspected)
		case !here && i.Status != Resolved:
			emit(i, Resolved)
		}
	}
	return events
}

// signatureKey returns the item key of a finding signature (rule|container|key|childKey|field).
func signatureKey(sig string) string {
	parts := strings.SplitN(sig, "|", 4)
	if len(parts) < 3 {
		return ""
	}
	return parts[2]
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
