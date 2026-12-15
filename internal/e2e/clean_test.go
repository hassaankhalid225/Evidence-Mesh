package e2e

import (
	"context"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// M2 acceptance: zero false alarms on 10 clean repeat runs, for every fixture set.
func TestCleanRuns_NoFalseAlarms(t *testing.T) {
	e := seedAll(t, sim.DefaultProfile())
	total := 0
	for name, gt := range e.gt {
		total += len(gt.Items)
		for run := 0; run < 10; run++ {
			col, err := e.prov.Collect(context.Background(), gt, recipe(name), e.store)
			if err != nil {
				t.Fatal(err)
			}
			res := reconcile.Reconcile(gt, col, reconcile.Options{})
			if res.Verdict != reconcile.Pass || len(res.Findings) != 0 {
				for _, f := range res.Findings {
					t.Logf("%s %s %s/%s %s: %s (want %q got %q)", f.Rule, f.Severity, f.Container, f.Key, f.Field, f.Explanation, f.Expected, f.Observed)
				}
				t.Fatalf("%s run %d: verdict %s with %d findings", name, run, res.Verdict, len(res.Findings))
			}
		}
	}
	if total < 200 {
		t.Fatalf("M1 requires 200+ seeded items, got %d", total)
	}
	t.Logf("seeded %d top-level items across %d sets", total, len(e.gt))
}
