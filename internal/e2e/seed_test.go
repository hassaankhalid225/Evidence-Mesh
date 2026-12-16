package e2e

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// verifyAndReconcile runs seed verification, collection and reconciliation the way a campaign
// does (seed verification pre-registered).
func (e *env) verifyAndReconcile(t *testing.T, set string) *reconcile.Result {
	t.Helper()
	gt := e.gt[set]
	rb, err := e.prov.VerifySeed(context.Background(), gt, e.store)
	if err != nil {
		t.Fatal(err)
	}
	col, err := e.prov.Collect(context.Background(), gt, recipe(set), e.store)
	if err != nil {
		t.Fatal(err)
	}
	col.SeedReadBack = rb
	return reconcile.Reconcile(gt, col, reconcile.Options{SeedVerification: true})
}

// Positive: with every seeded item present, seed verification is complete for every fixture set
// and the verdict is the normal one, including under provider regressions (which change what
// the collector sees, not what exists in the tenant).
func TestSeedVerificationCompleteKeepsNormalVerdict(t *testing.T) {
	for _, name := range []string{"baseline", "edit-flag-removed", "reactions-dropped", "deleted-hidden", "body-truncated", "timezone-shift"} {
		t.Run(name, func(t *testing.T) {
			e := seedAll(t, sim.DefaultProfile())
			e.srv.SetProfile(sim.NamedProfiles()[name])
			for set, gt := range e.gt {
				res := e.verifyAndReconcile(t, set)
				if !res.SeedCheck.Complete() || res.SeedCheck.Verified != len(gt.Items) {
					t.Errorf("%s: seed check incomplete: missing %v mismatched %v", set, res.SeedCheck.Missing, res.SeedCheck.Mismatched)
				}
				if res.Verdict == reconcile.SeedIncomplete {
					t.Errorf("%s: SEED_INCOMPLETE with every seeded item present", set)
				}
				if name == "baseline" && res.Verdict != reconcile.Pass {
					t.Errorf("%s: baseline verdict %s", set, res.Verdict)
				}
			}
		})
	}
}

// Negative: one seeded item lost from the tenant after seeding. Without seed verification the
// run would FAIL on COMP-001 and blame the collection; with it the run is SEED_INCOMPLETE and
// names exactly that item.
func TestLostSeedItemIsSeedIncomplete(t *testing.T) {
	e := seedAll(t, sim.DefaultProfile())
	const set = "sim-mail-core"
	gt := e.gt[set]
	lost := gt.Items[len(gt.Items)/2]
	p := sim.DefaultProfile()
	p.LostItemID = lost.ProviderID
	e.srv.SetProfile(p)

	col, err := e.prov.Collect(context.Background(), gt, recipe(set), e.store)
	if err != nil {
		t.Fatal(err)
	}
	if v := reconcile.Reconcile(gt, col, reconcile.Options{}).Verdict; v != reconcile.Fail {
		t.Fatalf("without seed verification: verdict %s, want FAIL", v)
	}
	res := e.verifyAndReconcile(t, set)
	if res.Verdict != reconcile.SeedIncomplete {
		t.Fatalf("verdict %s, want SEED_INCOMPLETE", res.Verdict)
	}
	sc := res.SeedCheck
	if len(sc.Missing) != 1 || sc.Missing[0].Key != lost.Key || sc.Missing[0].ProviderID != lost.ProviderID ||
		sc.Missing[0].Status != 404 || len(sc.Mismatched) != 0 || sc.Verified != len(gt.Items)-1 {
		t.Fatalf("seed check %+v, want only %s (%s) missing", sc, lost.Key, lost.ProviderID)
	}
	if res.Stats.FindingsByRule["COMP-001"] == 0 {
		t.Error("the collection's COMP-001 finding must still be recorded")
	}
}

// The seed-item-lost profile loses the first item created in every container (the container it
// was created in, which for a moved item is not the one it ends up in).
func TestSeedItemLostProfile(t *testing.T) {
	e := seedAll(t, sim.DefaultProfile())
	e.srv.SetProfile(sim.NamedProfiles()["seed-item-lost"])
	for set := range e.gt {
		first := map[string]string{} // creation container → first key created in it
		for _, st := range e.exp[set].Steps {
			if _, ok := first[st.Container]; st.Action == "create" && !ok {
				first[st.Container] = st.Key
			}
		}
		var want []string
		for _, k := range first {
			want = append(want, k)
		}
		sort.Strings(want)
		res := e.verifyAndReconcile(t, set)
		if res.Verdict != reconcile.SeedIncomplete || !reflect.DeepEqual(res.SeedCheck.IncompleteKeys(), want) {
			t.Errorf("%s: verdict %s, incomplete %v, want %v", set, res.Verdict, res.SeedCheck.IncompleteKeys(), want)
		}
	}
}

// Determinism: the same tenant state gives the same seed check and result, byte for byte.
func TestSeedVerificationDeterministic(t *testing.T) {
	results := make([]*reconcile.Result, 2)
	for i := range results {
		e := seedAll(t, sim.DefaultProfile())
		e.srv.SetProfile(sim.NamedProfiles()["seed-item-lost"])
		results[i] = e.verifyAndReconcile(t, "sim-chat-core")
	}
	if !reflect.DeepEqual(results[0], results[1]) {
		t.Error("two identical runs gave different results")
	}
	if results[0].SeedCheck == nil || results[0].SeedCheck.Method != sim.SeedReadMethod {
		t.Errorf("seed check %+v", results[0].SeedCheck)
	}
	var _ provider.SeedVerifier = (*sim.Provider)(nil)
}
