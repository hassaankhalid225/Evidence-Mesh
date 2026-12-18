package drift

import (
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// Preview is what recording an observation would do to a ledger, computed without changing it:
// the drift record a run's manifest carries (PRD FR-EVD-01 #17, rule set rs-1.7.0). A run is
// previewed before its manifest is sealed and recorded after it is verified, so the two match
// unless another run of the same stream was recorded in between; a period pack's P13 checks that.
type Preview struct {
	// Entries is the number of ledger entries the preview was computed after.
	Entries int
	// PreviousRun is the run ID of the stream's latest run in the ledger ("" for none). Gap
	// entries are not runs.
	PreviousRun string
	// Events are the transitions Append would record for the observation.
	Events []Event
	// PlanChanged is the plan change the tracker treats the observation as (Tracker.PlanChangeFor,
	// ADR-0026): the transitions are not a comparison under one test plan. Nil: none.
	PlanChanged *PlanChange
}

// Preview computes the transitions recording o would cause, on a copy of the tracker: l is not
// changed. The observation's time, manifest hash and configuration do not change the
// transitions (only an event's at and configChanged), so a run can be previewed before sealing.
func (l *Ledger) Preview(o Observation) Preview {
	p := Preview{Entries: len(l.Entries)}
	for k := len(l.Entries) - 1; k >= 0; k-- {
		if prev := l.Entries[k].Observation; prev.Stream == o.Stream && prev.Gap == nil {
			p.PreviousRun = prev.RunID
			break
		}
	}
	t := l.Tracker.Clone()
	p.PlanChanged = t.PlanChangeFor(o)
	p.Events = t.Observe(o)
	return p
}

// Preview reads the ledger file under its lock (see Update) and previews o against it.
func (f *LedgerFile) Preview(o Observation) (Preview, error) {
	var p Preview
	_, err := f.Update(func(l *Ledger) error {
		p = l.Preview(o)
		return nil
	})
	return p, err
}

// Record is the manifest form of the preview for stream under policy pol.
func (p Preview) Record(stream string, pol Policy) *evidence.DriftRecord {
	d := &evidence.DriftRecord{Stream: stream, LedgerEntries: p.Entries, PreviousRun: p.PreviousRun,
		Policy:      evidence.DriftPolicy{Confirmations: pol.Confirmations, FlakyWindow: pol.FlakyWindow, FlakyFlips: pol.FlakyFlips},
		Transitions: []evidence.DriftTransition{}}
	for _, e := range p.Events {
		d.Transitions = append(d.Transitions, TransitionOf(e))
	}
	if c := p.PlanChanged; c != nil {
		d.PlanChanged = &evidence.DriftPlanChange{From: c.From, To: c.To}
	}
	return d
}

// TransitionOf is the manifest form of a ledger event: its signature, rule and statuses.
func TransitionOf(e Event) evidence.DriftTransition {
	return evidence.DriftTransition{Signature: e.Signature, Rule: e.Rule, From: string(e.From), To: string(e.To)}
}
