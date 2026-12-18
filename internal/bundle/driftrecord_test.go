package bundle_test

import (
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

func checkByID(rep *bundle.Report, id string) (evidence.Check, bool) {
	for _, c := range rep.Checks {
		if c.ID == id {
			return c, true
		}
	}
	return evidence.Check{}, false
}

// Every run of the standard store records its drift transitions, and P13 finds each equal to its
// ledger entry's events (untracked → suspected → confirmed → resolved).
func TestP13DriftTransitionsMatchLedger(t *testing.T) {
	e := bundletest.Standard(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour))
	rep := bundle.Verify(dir, e.Strict())
	c, ok := checkByID(rep, "P13")
	if !rep.OK || !ok || !c.OK || c.Warning || !strings.Contains(c.Detail, "4 run(s) record drift transitions; every one equals") {
		t.Fatalf("P13 %+v\n%s", c, rep.Text())
	}
	statuses := map[string]bool{}
	for _, r := range rep.Runs {
		for _, tr := range r.Report.Manifest.Drift.Transitions {
			statuses[tr.From+">"+tr.To] = true
		}
	}
	for _, want := range []string{">suspected", "suspected>confirmed", "confirmed>resolved"} {
		if !statuses[want] {
			t.Errorf("no %s transition in the manifests: %v", want, statuses)
		}
	}
}

// Two runs of one stream previewed before either is recorded: the later one's manifest describes
// a state the ledger moved past, so P13 warns (the ledger's transitions apply) instead of failing.
func TestP13WarnsOnConcurrentRunsOfAStream(t *testing.T) {
	e := bundletest.New(t)
	drifted := sim.NamedProfiles()["edit-flag-removed"]
	e.Run(t, bundletest.T0, drifted)
	a := e.Prepare(t, bundletest.T0.Add(time.Hour), drifted)
	b := e.Prepare(t, bundletest.T0.Add(2*time.Hour), drifted)
	a.Record(t)
	b.Record(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(3*time.Hour))
	rep := bundle.Verify(dir, e.Strict())
	c, _ := checkByID(rep, "P13")
	if !rep.OK || !c.Warning || !strings.Contains(c.Detail, e.Runs[2]) || strings.Contains(c.Detail, e.Runs[1]+" (") {
		t.Fatalf("P13 %+v\n%s", c, rep.Text())
	}
}

// A plan change inside a period (ADR-0026, rs-1.8.0): the first run under the new plan seals the
// change in its drift record, and the period pack lists it (P06), matches every run pack's plan
// version with the ledger (P08) and matches the sealed change with the ledger replay (P13).
func TestPeriodPackWithPlanChange(t *testing.T) {
	e := bundletest.New(t)
	drifted := sim.NamedProfiles()["edit-flag-removed"]
	e.Run(t, bundletest.T0, drifted)
	e.Run(t, bundletest.T0.Add(time.Hour), drifted)
	e.Limitations = []reconcile.Limitation{{ID: "sim-edit-flag", Provider: "sim", Rule: "MEAN-002", Kind: "chat.message", Field: "edited",
		Reason: "Test limitation: the edit flag is not exposed.", Source: "https://example.invalid/sim/edit-flag"}}
	e.Run(t, bundletest.T0.Add(2*time.Hour), drifted)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(3*time.Hour))
	rep := bundle.Verify(dir, e.Strict())
	if !rep.OK {
		t.Fatalf("period pack does not verify:\n%s", rep.Text())
	}
	for _, id := range []string{"P06", "P08", "P13"} {
		if c, ok := checkByID(rep, id); !ok || !c.OK || c.Warning {
			t.Errorf("%s %+v", id, c)
		}
	}
	var changes []string
	for _, r := range rep.Runs {
		m := r.Report.Manifest
		if m.Results.RuleSet != reconcile.RuleSetVersion || m.PlanVersion == nil || m.Drift == nil {
			t.Fatalf("run %s: rule set %s plan %+v drift %+v", m.RunID, m.Results.RuleSet, m.PlanVersion, m.Drift)
		}
		if c := m.Drift.PlanChanged; c != nil {
			changes = append(changes, m.RunID+":"+c.From+">"+c.To)
		}
	}
	if want := []string{e.Runs[2] + ":1.0.0>1.1.0"}; strings.Join(changes, ",") != strings.Join(want, ",") {
		t.Fatalf("sealed plan changes %v, want %v", changes, want)
	}
}
