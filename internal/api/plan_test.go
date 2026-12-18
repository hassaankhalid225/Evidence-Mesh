package api

import (
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// The run detail shows the pre-registered plan version and check V23 "Plan precedes seed"
// (ADR-0026), and flags a run whose plan version differs from the stream's previous run; the drift
// events that run caused carry the plan change too.
func TestRunDetailPlanBeforeSeed(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})

	first := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[0]))
	p := first.Plan
	if !first.Verification.OK || p == nil || p.Version == nil || p.Version.Version != "1.0.0" || p.Version.Supersedes != nil ||
		p.Version.Stream != "sim/chat/sim-chat-core/sim-list-all" || p.PlanPrecedesSeed.Status != "pass" ||
		!strings.Contains(p.PlanPrecedesSeed.Detail, "pre-registered") || p.PreRegisteredAt == nil || p.FirstSeedRequestAt == nil {
		t.Fatalf("first run plan %+v", p)
	}
	if first.PlanChanged != nil {
		t.Fatalf("a stream's first run is no plan change: %+v", first.PlanChanged)
	}
	if same := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[1])); same.PlanChanged != nil || *same.Plan.Version != *p.Version {
		t.Fatalf("same plan: %+v %+v", same.PlanChanged, same.Plan.Version)
	}

	// A second path changes the plan's subject: the next MAJOR version, superseding 1.0.0.
	ts.env.Set = bundletest.LoadSet(t, "sim-chat-core")
	ts.env.PathB = simExportRecipe(ts.env.Set.Metadata.EvidenceType)
	ts.env.Run(t, bundletest.T0.Add(5*time.Hour), sim.NamedProfiles()["edit-flag-removed"])
	changed := ts.env.Runs[len(ts.env.Runs)-1]
	s = newServer(t, ts.root, Options{})
	rd := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+changed))
	if !rd.Verification.OK || rd.Plan == nil || rd.Plan.Version == nil || rd.Plan.Version.Version != "2.0.0" ||
		rd.Plan.Version.Supersedes == nil || *rd.Plan.Version.Supersedes != p.Version.DefinitionSHA256 || rd.Plan.PlanPrecedesSeed.Status != "pass" {
		t.Fatalf("changed plan %+v", rd.Plan)
	}
	if rd.PlanChanged == nil || rd.PlanChanged.From != "1.0.0" || rd.PlanChanged.To != "2.0.0" {
		t.Fatalf("planChanged %+v", rd.PlanChanged)
	}
	ev := decode[DriftEventsResponse](t, get(t, s, "/api/v1/drift/events?limit=100"))
	var flagged int
	for _, e := range ev.Events {
		switch {
		case e.RunID == changed && (e.PlanChanged == nil || e.PlanChanged.From != "1.0.0" || e.PlanChanged.To != "2.0.0"):
			t.Errorf("event of the changed run not flagged: %+v", e)
		case e.RunID == changed:
			flagged++
		case e.PlanChanged != nil:
			t.Errorf("event of run %s flagged: %+v", e.RunID, e)
		}
	}
	if flagged == 0 {
		t.Fatal("the plan-change run caused no drift event")
	}
}

// A report without V23 and without a plan version (a pack sealed under an older rule set) has no
// plan; a plan version without V23 is shown as not checked.
func TestRunPlanOlderRuleSet(t *testing.T) {
	s := &orgServer{}
	if p := s.runPlan(&evidence.Report{}); p != nil {
		t.Fatalf("older pack: %+v", p)
	}
	pv := evidence.PlanVersion{Stream: "a/b/c/d", Version: "1.0.0"}
	p := s.runPlan(&evidence.Report{Manifest: &evidence.Manifest{PlanVersion: &pv}})
	if p == nil || p.PlanPrecedesSeed.Status != "not-checked" || p.Version == nil || p.Version.Version != "1.0.0" {
		t.Fatalf("unchecked: %+v", p)
	}
	p = s.runPlan(&evidence.Report{Checks: []evidence.Check{{ID: "V23", Detail: "PLAN AFTER SEED: x"}}})
	if p == nil || p.PlanPrecedesSeed.Status != "fail" || p.Version != nil {
		t.Fatalf("failed: %+v", p)
	}
}
