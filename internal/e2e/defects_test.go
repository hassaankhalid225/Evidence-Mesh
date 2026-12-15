package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/faults"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// M2 acceptance: the seeded defect suite must detect ≥95% of injected defect instances, and no
// control mutation may produce a finding.
func TestDefectSuite(t *testing.T) {
	e := seedAll(t, sim.DefaultProfile())
	var trials []faults.Trial
	names := make([]string, 0, len(e.gt))
	for n := range e.gt {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		gt := e.gt[name]
		r := recipe(name)
		clean, err := e.prov.Collect(context.Background(), gt, r, e.store)
		if err != nil {
			t.Fatal(err)
		}
		trials = append(trials, faults.RunItemSuite(name, gt, clean, 5)...)
		tt, err := faults.RunTransportSuite(name, gt, clean, faults.SimShape, reconcile.Options{}, func(w provider.TransportWrapper) (*provider.Collection, error) {
			return e.providerWith(w).Collect(context.Background(), gt, r, e.store)
		})
		if err != nil {
			t.Fatal(err)
		}
		trials = append(trials, tt...)
	}
	rep := faults.Summarise(trials)
	t.Log("\n" + rep.Markdown())
	for _, tr := range trials {
		if !tr.Control && tr.Detected < tr.Instances {
			t.Logf("MISSED %s/%s trial %d: %d/%d detected; fired %v; subjects %+v", tr.Set, tr.Defect, tr.Trial, tr.Detected, tr.Instances, tr.FiredRules, tr.Injection.Subjects)
		}
		if tr.Control && len(tr.FiredRules) > 0 {
			t.Logf("FALSE ALARM %s/%s: fired %v", tr.Set, tr.Defect, tr.FiredRules)
		}
	}
	if out := os.Getenv("EM_DEFECT_REPORT"); out != "" {
		b, _ := json.MarshalIndent(rep, "", "  ")
		_ = os.WriteFile(filepath.Clean(out), b, 0o600)
	}
	if rep.DetectionRate < 0.95 {
		t.Fatalf("detection rate %.2f%% < 95%%", 100*rep.DetectionRate)
	}
	if rep.FalseAlarms > 0 {
		t.Fatalf("%d control false alarms", rep.FalseAlarms)
	}
}
