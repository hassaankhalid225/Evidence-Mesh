package bundle

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

const p13Title = "Run manifests' drift transitions match the ledger"

// checkDriftRecords is P13. A run sealed under rule set rs-1.7.0 or later with a drift ledger
// records, in its signed manifest, the drift-state transitions it would cause (manifest.drift,
// PRD FR-EVD-01 #17), previewed against the ledger before sealing. For every run pack P08
// verified that carries one, P13 finds the run's ledger entry and:
//
//   - fails when the stream or policy differ from the entry's, when the record claims more ledger
//     entries than preceded the run's entry, or when its previousRun is not a run of the stream
//     recorded before the entry;
//   - when previousRun is the stream's run recorded right before the entry (no other run of the
//     stream was recorded in between), fails unless the transitions are exactly the entry's
//     events (signature, rule, from, to);
//   - otherwise warns: another run of the same stream was recorded between the preview and the
//     append, so the manifest's transitions describe the state the run was previewed against and
//     the ledger's are authoritative.
//
// In the exact case the record's planChanged (rule sets with plan-before-seed, ADR-0026) must also
// equal the plan change the tracker treated the entry as (drift.Ledger.ComparisonPlanChanges).
//
// Runs without a drift record are not checked (earlier rule sets, or runs sealed without a ledger).
func checkDriftRecords(rep *Report, l *drift.Ledger) {
	seq := map[string]int{}
	for i, e := range l.Entries {
		if e.Observation.Gap == nil {
			seq[e.Observation.RunID] = i
		}
	}
	planChanges := l.ComparisonPlanChanges()
	checked, stale := 0, []string{}
	var bad []string
	for _, r := range rep.Runs {
		if r.Report == nil || r.Report.Manifest == nil || r.Report.Manifest.Drift == nil {
			continue
		}
		m := r.Report.Manifest
		d := m.Drift
		i, ok := seq[m.RunID]
		if !ok {
			bad = append(bad, m.RunID+": not in the ledger")
			continue
		}
		e := l.Entries[i]
		checked++
		pol := evidence.DriftPolicy{Confirmations: e.Policy.Confirmations, FlakyWindow: e.Policy.FlakyWindow, FlakyFlips: e.Policy.FlakyFlips}
		prev, prevOK := "", true // the stream's run recorded right before the entry
		for k := i - 1; k >= 0; k-- {
			if o := l.Entries[k].Observation; o.Stream == e.Observation.Stream && o.Gap == nil {
				prev = o.RunID
				break
			}
		}
		if d.PreviousRun != "" {
			k, found := seq[d.PreviousRun]
			prevOK = found && k < i && l.Entries[k].Observation.Stream == e.Observation.Stream
		}
		switch {
		case d.Stream != e.Observation.Stream:
			bad = append(bad, fmt.Sprintf("%s: stream %q, ledger %q", m.RunID, d.Stream, e.Observation.Stream))
		case d.Policy != pol:
			bad = append(bad, fmt.Sprintf("%s: policy %+v, ledger %+v", m.RunID, d.Policy, pol))
		case d.LedgerEntries > i || !prevOK:
			bad = append(bad, fmt.Sprintf("%s: previewed against %d entries and previous run %q, which the ledger before entry %d does not hold", m.RunID, d.LedgerEntries, d.PreviousRun, i))
		case d.PreviousRun != prev:
			stale = append(stale, fmt.Sprintf("%s (previewed after %s, recorded after %s)", m.RunID, firstRun(d.PreviousRun), firstRun(prev)))
		default:
			got := []evidence.DriftTransition{}
			for _, ev := range e.Events {
				got = append(got, drift.TransitionOf(ev))
			}
			if !reflect.DeepEqual(got, d.Transitions) {
				bad = append(bad, fmt.Sprintf("%s: the manifest records %d transition(s), the ledger entry %d", m.RunID, len(d.Transitions), len(got)))
			}
			// The plan change the run's transitions were computed across (ADR-0026).
			var want *evidence.DriftPlanChange
			if c := planChanges[e.Seq]; c != nil {
				want = &evidence.DriftPlanChange{From: c.From, To: c.To}
			}
			if !reflect.DeepEqual(want, d.PlanChanged) {
				bad = append(bad, fmt.Sprintf("%s: the manifest records plan change %s, the ledger %s", m.RunID, planChangeText(d.PlanChanged), planChangeText(want)))
			}
		}
	}
	detail := fmt.Sprintf("%d run(s) record drift transitions", checked)
	switch {
	case len(bad) > 0:
		rep.add("P13", p13Title, false, detail+"; mismatched: "+strings.Join(bad, "; "))
	case len(stale) > 0:
		rep.warn("P13", p13Title, detail+"; another run of the same stream was recorded between preview and append, so the ledger's transitions apply for: "+strings.Join(stale, "; "))
	case checked == 0:
		rep.add("P13", p13Title, true, "not applicable: no run pack records drift transitions (rule sets before rs-1.7.0, or runs sealed without a ledger)")
	default:
		rep.add("P13", p13Title, true, detail+"; every one equals its ledger entry's events")
	}
}

// firstRun names a previous run, or the stream's start for none.
func firstRun(id string) string {
	if id == "" {
		return "no run"
	}
	return id
}

// planChangeText names a plan change, or none.
func planChangeText(c *evidence.DriftPlanChange) string {
	if c == nil {
		return "none"
	}
	return fmt.Sprintf("%q -> %q", c.From, c.To)
}
