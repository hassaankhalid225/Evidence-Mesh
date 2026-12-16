package api

import (
	"reflect"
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

// PRD FR-EVD-04 / FR-DRF-06: the drift issue's configuration comparison names a changed build
// digest or dependency list, and not a TSA identity change alone.
func TestCompareConfigAttribution(t *testing.T) {
	cfg := func(build, deps, tsa string) map[string]string {
		return map[string]string{"recipe": "r", "build": build, "dependencies": deps, "tsa": tsa}
	}
	for name, c := range map[string]struct {
		first map[string]string
		want  []string
	}{
		"build digest":        {cfg("b2", "d1", "t1"), []string{"build"}},
		"dependency versions": {cfg("b1", "d2", "t1"), []string{"dependencies"}},
		"TSA only":            {cfg("b1", "d1", "t2"), []string{}},
	} {
		got := compareConfig("run_a", "run_b", map[string]map[string]string{"run_a": cfg("b1", "d1", "t1"), "run_b": c.first})
		if !got.Compared || !reflect.DeepEqual(got.Changed, c.want) {
			t.Errorf("%s: compared %v changed %v, want %v", name, got.Compared, got.Changed, c.want)
		}
	}
}
