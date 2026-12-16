package api

import (
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// A SEED_INCOMPLETE run is listed and filterable, its detail names the seeded items that were not
// read back, the verifier recomputes the same verdict, and stream summaries count it as
// inconclusive.
func TestSeedIncompleteRun(t *testing.T) {
	ts := newTestStore(t)
	ts.env.Set = bundletest.LoadSet(t, "sim-chat-core")
	ts.env.Run(t, bundletest.T0.Add(5*time.Hour), sim.NamedProfiles()["seed-item-lost"])
	id := ts.env.Runs[len(ts.env.Runs)-1]
	s := newServer(t, ts.root, Options{})

	runs := decode[RunsResponse](t, get(t, s, "/api/v1/runs?verdict=SEED_INCOMPLETE"))
	if len(runs.Runs) != 1 || runs.Runs[0].RunID != id || runs.Runs[0].Verdict != "SEED_INCOMPLETE" {
		t.Fatalf("verdict filter: %+v", runs.Runs)
	}
	d := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+id))
	if !d.Verification.OK || d.Verification.RecomputedVerdict == nil || *d.Verification.RecomputedVerdict != "SEED_INCOMPLETE" {
		t.Fatalf("verification: %+v", d.Verification)
	}
	sc := d.Manifest.SeedCheck
	if sc == nil || sc.Complete || len(sc.Missing) == 0 || sc.Verified != sc.Items-len(sc.Missing) || sc.Method != sim.SeedReadMethod {
		t.Fatalf("seedCheck %+v", sc)
	}
	clean := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[0]))
	if c := clean.Manifest.SeedCheck; c == nil || !c.Complete || len(c.Missing) != 0 {
		t.Errorf("clean run seedCheck %+v", c)
	}
	streams := decode[StreamsResponse](t, get(t, s, "/api/v1/streams"))
	for _, ss := range streams.Streams {
		if strings.HasPrefix(ss.Stream, "sim/chat/") {
			if ss.Inconclusive != 1 || ss.Runs != ss.Pass+ss.Warn+ss.Fail+ss.Inconclusive {
				t.Errorf("chat stream counts %+v", ss)
			}
			if ss.LastRun == nil || ss.LastRun.Verdict != "SEED_INCOMPLETE" {
				t.Errorf("last run %+v", ss.LastRun)
			}
		}
	}
	rec := get(t, s, "/api/v1/runs/"+id+"/report")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Seed verification") || !strings.Contains(rec.Body.String(), sc.Missing[0]) {
		t.Errorf("report: %d, seed section or item missing", rec.Code)
	}
}
