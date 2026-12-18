package bundle_test

import (
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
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
