package api

import (
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// FR-SEED-04: the run detail shows a SCOPE_EXCESS warning as a verifier check with a caveat
// (V19), its report shows the scope table, and the verdict is unaffected.
func TestRunDetailShowsScopeExcess(t *testing.T) {
	ts := newTestStore(t)
	ts.env.Set = bundletest.LoadSet(t, "sim-chat-core")
	ts.env.Run(t, bundletest.T0.Add(5*time.Hour), sim.NamedProfiles()["scope-excess"])
	id := ts.env.Runs[len(ts.env.Runs)-1]
	s := newServer(t, ts.root, Options{})

	d := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+id))
	if !d.Verification.OK || d.Manifest == nil || d.Manifest.Verdict != "PASS" {
		t.Fatalf("verification %+v manifest %+v", d.Verification, d.Manifest)
	}
	var v19 *Check
	for i, c := range d.Verification.Checks {
		if c.ID == "V19" {
			v19 = &d.Verification.Checks[i]
		}
	}
	if v19 == nil || !v19.OK || !v19.Warning || !strings.Contains(v19.Detail, "SCOPE_EXCESS collect: sim.containers.write, sim.items.write") {
		t.Fatalf("V19 %+v", v19)
	}
	clean := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[0]))
	for _, c := range clean.Verification.Checks {
		if c.ID == "V19" && (c.Warning || !c.OK) {
			t.Errorf("clean run V19 %+v", c)
		}
	}
	rec := get(t, s, "/api/v1/runs/"+id+"/report")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "SCOPE_EXCESS: sim.containers.write, sim.items.write") {
		t.Errorf("report: %d, scope warning missing", rec.Code)
	}
}
