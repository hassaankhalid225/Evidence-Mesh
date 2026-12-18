package bundle

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// P13's decisions on hand-made ledgers and drift records.
func TestCheckDriftRecords(t *testing.T) {
	const stream, sig = "sim/chat/set/sim-list-all", "MEAN-002|c|k1||edited"
	run := func(n string) string { return "run_" + strings.Repeat(n, 32) }
	obs := func(id, at string, sigs ...string) drift.Observation {
		o := drift.Observation{Stream: stream, RunID: id, At: at, Verdict: reconcile.Pass, Rules: map[string]string{}}
		for _, s := range sigs {
			o.Signatures, o.Rules[s], o.Verdict = append(o.Signatures, s), "MEAN-002", reconcile.Fail
		}
		return o
	}
	l, _ := drift.NewLedger(drift.DefaultPolicy)
	for _, o := range []drift.Observation{obs(run("1"), "2026-12-01T00:00:00Z", sig), obs(run("2"), "2026-12-01T01:00:00Z", sig)} {
		if _, err := l.Append(o); err != nil {
			t.Fatal(err)
		}
	}
	pol := evidence.DriftPolicy{Confirmations: 2, FlakyWindow: 10, FlakyFlips: 3}
	good := func() *evidence.DriftRecord { // run 2 as previewed after run 1
		return &evidence.DriftRecord{Stream: stream, Policy: pol, LedgerEntries: 1, PreviousRun: run("1"),
			Transitions: []evidence.DriftTransition{{Signature: sig, Rule: "MEAN-002", From: "suspected", To: "confirmed"}}}
	}
	for name, tc := range map[string]struct {
		mutate func(d *evidence.DriftRecord, m *evidence.Manifest)
		ok     bool
		warn   bool
		detail string
	}{
		"matches":             {func(*evidence.DriftRecord, *evidence.Manifest) {}, true, false, "every one equals"},
		"no record":           {func(_ *evidence.DriftRecord, m *evidence.Manifest) { m.Drift = nil }, true, false, "not applicable"},
		"other transitions":   {func(d *evidence.DriftRecord, _ *evidence.Manifest) { d.Transitions[0].To = "flaky" }, false, false, "the manifest records 1 transition(s)"},
		"no transitions":      {func(d *evidence.DriftRecord, _ *evidence.Manifest) { d.Transitions = nil }, false, false, "mismatched"},
		"stream":              {func(d *evidence.DriftRecord, _ *evidence.Manifest) { d.Stream += "x" }, false, false, "stream"},
		"policy":              {func(d *evidence.DriftRecord, _ *evidence.Manifest) { d.Policy.Confirmations = 3 }, false, false, "policy"},
		"more entries":        {func(d *evidence.DriftRecord, _ *evidence.Manifest) { d.LedgerEntries = 2 }, false, false, "previewed against 2 entries"},
		"unknown previous":    {func(d *evidence.DriftRecord, _ *evidence.Manifest) { d.PreviousRun = run("9") }, false, false, "does not hold"},
		"not in ledger":       {func(_ *evidence.DriftRecord, m *evidence.Manifest) { m.RunID = run("8") }, false, false, "not in the ledger"},
		"stale (no previous)": {func(d *evidence.DriftRecord, _ *evidence.Manifest) { d.PreviousRun, d.LedgerEntries = "", 0 }, true, true, "recorded after " + run("1")},
	} {
		t.Run(name, func(t *testing.T) {
			m := &evidence.Manifest{RunID: run("2"), Drift: good()}
			tc.mutate(m.Drift, m)
			rep := &Report{Runs: []RunResult{{RunID: m.RunID, Report: &evidence.Report{Manifest: m}}}}
			checkDriftRecords(rep, l)
			c := rep.Checks[0]
			if c.ID != "P13" || c.OK != tc.ok || c.Warning != tc.warn || !strings.Contains(c.Detail, tc.detail) {
				t.Errorf("P13 %+v", c)
			}
		})
	}
}

// P13 also checks the plan change a run's drift record names against the ledger replay
// (ADR-0026): a run first compared under a new plan version must say so, and no other run may.
func TestCheckDriftRecordsPlanChange(t *testing.T) {
	const stream = "sim/chat/set/sim-list-all"
	run := func(n string) string { return "run_" + strings.Repeat(n, 32) }
	def := func(fixtureVersion string) evidence.PlanDefinition {
		return evidence.PlanDefinition{
			Subject: evidence.PlanSubject{Provider: "sim", EvidenceType: "chat", Fixture: evidence.FixtureRef{Name: "set", Version: fixtureVersion},
				Recipe: provider.Recipe{Name: "sim-list-all"}},
			Judgement: evidence.PlanJudgement{RuleSet: "rs-1.8.0"},
		}
	}
	v1, err := evidence.NextPlanVersion(nil, def("1.0.0"))
	if err != nil {
		t.Fatal(err)
	}
	v2, err := evidence.NextPlanVersion(&v1, def("2.0.0"))
	if err != nil {
		t.Fatal(err)
	}
	l, _ := drift.NewLedger(drift.DefaultPolicy)
	var records []*evidence.DriftRecord
	for i, pv := range []evidence.PlanVersion{v1, v2} {
		o := drift.Observation{Stream: stream, RunID: run(fmt.Sprint(i + 1)), At: fmt.Sprintf("2026-12-01T0%d:00:00Z", i),
			Verdict: reconcile.Pass, Rules: map[string]string{}, Plan: &pv}
		records = append(records, l.Preview(o).Record(stream, drift.DefaultPolicy))
		if _, err := l.Append(o); err != nil {
			t.Fatal(err)
		}
	}
	if c := records[1].PlanChanged; c == nil || c.From != "1.0.0" || c.To != "2.0.0" {
		t.Fatalf("second run's record names plan change %+v", c)
	}
	for name, tc := range map[string]struct {
		mutate func(rs []*evidence.DriftRecord)
		ok     bool
		detail string
	}{
		"matches":               {func([]*evidence.DriftRecord) {}, true, "every one equals"},
		"change left out":       {func(rs []*evidence.DriftRecord) { rs[1].PlanChanged = nil }, false, `plan change none, the ledger "1.0.0" -> "2.0.0"`},
		"other versions":        {func(rs []*evidence.DriftRecord) { rs[1].PlanChanged.From = "1.1.0" }, false, `plan change "1.1.0" -> "2.0.0"`},
		"change on another run": {func(rs []*evidence.DriftRecord) { rs[0].PlanChanged = &evidence.DriftPlanChange{From: "", To: "1.0.0"} }, false, "the ledger none"},
	} {
		t.Run(name, func(t *testing.T) {
			rep := &Report{}
			for i, r := range records {
				d := *r
				if r.PlanChanged != nil {
					c := *r.PlanChanged
					d.PlanChanged = &c
				}
				rep.Runs = append(rep.Runs, RunResult{RunID: run(fmt.Sprint(i + 1)), Report: &evidence.Report{Manifest: &evidence.Manifest{RunID: run(fmt.Sprint(i + 1)), Drift: &d}}})
			}
			rs := []*evidence.DriftRecord{rep.Runs[0].Report.Manifest.Drift, rep.Runs[1].Report.Manifest.Drift}
			tc.mutate(rs)
			checkDriftRecords(rep, l)
			c := rep.Checks[0]
			if c.ID != "P13" || c.OK != tc.ok || !strings.Contains(c.Detail, tc.detail) {
				t.Errorf("P13 %+v", c)
			}
		})
	}
}
