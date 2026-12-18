package bundle

import (
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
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
