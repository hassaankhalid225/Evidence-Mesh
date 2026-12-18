package evidence_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/limits"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Documented listing caps (rule set rs-1.4.0, PRD FR-ENG-04) in signed packs: the plan registers
// the cap, V14 recomputes the classification under the pack's own rule set, V10 rejects the cap
// in a pack of an older rule set, and a changed cap is caught.

var silentCap = func() *sim.Profile { p := sim.NamedProfiles()[sim.SilentCapProfile]; return &p }()

func capLimitation(t *testing.T) reconcile.Limitation {
	t.Helper()
	c, ok := limits.CapByID(sim.SilentCapID)
	if !ok {
		t.Fatal("no simulator cap")
	}
	l, ok := limits.CapLimitation(c)
	if !ok {
		t.Fatal("the simulator cap generates no limitation")
	}
	return l
}

func withCap(l reconcile.Limitation) func(*evidence.Plan) {
	return func(p *evidence.Plan) { p.Limitations = []reconcile.Limitation{l} }
}

const capProbe = "probes/sim/sim-chat-listing-cap.yaml"

func TestListingCapPackVerifies(t *testing.T) {
	lim := capLimitation(t)
	t.Run("cap registered: PASS with the item beyond the cap listed as expected", func(t *testing.T) {
		b := sealUnder(t, sealSpec{semantics: "rs-1.4.0", fixture: capProbe, after: silentCap, plan: withCap(lim)})
		rep := evidence.Verify(b.dir, b.strict())
		if !rep.OK {
			t.Fatalf("does not verify:\n%s", strings.Join(failed(rep), "\n"))
		}
		res := rep.Recomputed
		if res.Verdict != reconcile.Pass || len(res.Findings) != 1 {
			t.Fatalf("recomputed %s with %d findings", res.Verdict, len(res.Findings))
		}
		if f := res.Findings[0]; f.Rule != "COMP-001" || f.Class != reconcile.Expected || f.Limitation != sim.SilentCapID || f.Key != "cap-n26-0025" {
			t.Errorf("finding %+v", f)
		}
		// Acceptance criteria count only findings outside documented limitations (V20).
		if a := b.out.Manifest.CriteriaAssessment; a == nil || a.Outcome != "all-met" {
			t.Errorf("criteria %+v", a)
		}
	})
	t.Run("cap not registered: FAIL", func(t *testing.T) {
		b := sealUnder(t, sealSpec{semantics: "rs-1.4.0", fixture: capProbe, after: silentCap})
		rep := evidence.Verify(b.dir, b.strict())
		if !rep.OK || rep.Recomputed.Verdict != reconcile.Fail {
			t.Fatalf("verified %v, verdict %v: %v", rep.OK, rep.Recomputed.Verdict, failed(rep))
		}
		if a := b.out.Manifest.CriteriaAssessment; a == nil || a.Outcome != "not-all-met" {
			t.Errorf("criteria %+v", a)
		}
	})
	t.Run("item lost before the cap: FAIL although the cap is registered", func(t *testing.T) {
		lost := *silentCap
		lost.Name, lost.LostItemsPerContainer = "cap-and-lost", 1
		b := sealUnder(t, sealSpec{semantics: "rs-1.4.0", fixture: capProbe, after: &lost, plan: withCap(lim)})
		rep := evidence.Verify(b.dir, b.strict())
		if !rep.OK || rep.Recomputed.Verdict != reconcile.Fail {
			t.Fatalf("verified %v, verdict %v: %v", rep.OK, rep.Recomputed.Verdict, failed(rep))
		}
		for _, f := range rep.Recomputed.Findings {
			if f.Class == reconcile.Expected {
				t.Errorf("covered %s: the cap+1 channel lost its oldest message and returned the newest", f.Signature())
			}
		}
	})
}

// A listing cap is not part of rs-1.0.0 to rs-1.3.0: a pack of those rule sets whose plan carries
// one fails V10, and the cap does not change its recomputation (still FAIL).
func TestListingCapUnderOlderRuleSetsIsRejected(t *testing.T) {
	lim := capLimitation(t)
	for _, id := range []string{"rs-1.0.0", "rs-1.3.0"} {
		t.Run(id, func(t *testing.T) {
			b := sealUnder(t, sealSpec{semantics: id, fixture: capProbe, after: silentCap, plan: withCap(lim)})
			if b.out.Result.Verdict != reconcile.Fail {
				t.Fatalf("sealed %s under %s", b.out.Result.Verdict, id)
			}
			rep := evidence.Verify(b.dir, b.strict())
			v10 := checkOf(rep, "V10")
			if rep.OK || v10.OK || !strings.Contains(v10.Detail, "has beyondListingPosition or accessDate, but listing caps are not part of "+id) {
				t.Fatalf("V10 %v: %s", v10.OK, v10.Detail)
			}
			if !checkOf(rep, "V14").OK || rep.Recomputed.Verdict != reconcile.Fail {
				t.Errorf("V14: %s", checkOf(rep, "V14").Detail)
			}
		})
	}
	// A malformed cap fails V10 under rs-1.4.0 too.
	for name, mutate := range map[string]func(*reconcile.Limitation){
		"negative position": func(l *reconcile.Limitation) { l.BeyondListingPosition = -1 },
		"other rule":        func(l *reconcile.Limitation) { l.Rule = "COMP-006" },
	} {
		t.Run(name, func(t *testing.T) {
			l := lim
			mutate(&l)
			b := sealUnder(t, sealSpec{semantics: "rs-1.4.0", fixture: capProbe, after: silentCap, plan: withCap(l)})
			if v10 := checkOf(evidence.Verify(b.dir, b.strict()), "V10"); v10.OK {
				t.Errorf("V10 accepted %+v: %s", l, v10.Detail)
			}
		})
	}
}

// Someone holding the signing key moves the cap after the run (to cover an item before the
// documented cap, or to drop it) and re-signs: the plan no longer matches the manifest (V08), and
// when the manifest is re-signed too, the recomputation under the changed plan differs (V14).
func TestTamperedListingCapIsCaught(t *testing.T) {
	lim := capLimitation(t)
	b := sealUnder(t, sealSpec{semantics: "rs-1.4.0", fixture: capProbe, after: silentCap, plan: withCap(lim)})
	for name, mutate := range map[string]func(*evidence.Plan){
		"cap raised":  func(p *evidence.Plan) { p.Limitations[0].BeyondListingPosition = 26 },
		"cap removed": func(p *evidence.Plan) { p.Limitations = []reconcile.Limitation{} },
		"cap source":  func(p *evidence.Plan) { p.Limitations[0].Source = "internal/provider/sim/other.go" },
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyDir(t, b.dir)
			raw, err := os.ReadFile(filepath.Join(dir, evidence.FilePlan))
			if err != nil {
				t.Fatal(err)
			}
			var p evidence.Plan
			if err := json.Unmarshal(raw, &p); err != nil {
				t.Fatal(err)
			}
			mutate(&p)
			w := &evidence.Writer{Dir: dir, Signer: b.signer, TSA: b.tsa}
			planHash, err := w.CommitPlan(context.Background(), &p)
			if err != nil {
				t.Fatal(err)
			}
			rep := evidence.Verify(dir, b.strict())
			if rep.OK || checkOf(rep, "V08").OK {
				t.Fatalf("re-signed plan accepted: %v", failed(rep))
			}
			// The manifest re-signed to reference the changed plan, results unchanged.
			m := readManifest(t, dir)
			m.PlanPayloadSHA256 = planHash
			resign(t, dir, b, m)
			rep = evidence.Verify(dir, b.strict())
			if rep.OK || !checkOf(rep, "V08").OK || checkOf(rep, "V14").OK {
				t.Errorf("re-signed plan and manifest: V08 %v V14 %v; failed %v", checkOf(rep, "V08").OK, checkOf(rep, "V14").OK, failed(rep))
			}
		})
	}
}

// The committed rs-1.4.0 listing-cap pack, sealed by a real build: the plan registers the
// simulator's documented cap with its source, the item beyond it is classed expected, the run is
// PASS, the criteria are all met, and it verifies strictly, recomputed under rs-1.4.0.
func TestCommittedListingCapPack(t *testing.T) {
	dir, opts := committedPack(t, "rs-1.4.0", "listing-cap")
	rep := evidence.Verify(dir, opts)
	if !rep.OK {
		t.Fatalf("does not verify:\n%s", strings.Join(failed(rep), "\n"))
	}
	for _, c := range rep.Checks {
		if c.Warning {
			t.Errorf("warning with independently supplied trust: %s %s", c.ID, c.Detail)
		}
	}
	res := rep.Recomputed
	if res.RuleSet != "rs-1.4.0" || res.Verdict != reconcile.Pass || len(res.Findings) != 1 {
		t.Fatalf("recomputed %s %s with %d findings", res.RuleSet, res.Verdict, len(res.Findings))
	}
	f := res.Findings[0]
	if f.Rule != "COMP-001" || f.Class != reconcile.Expected || f.Limitation != sim.SilentCapID || f.Category == "" || len(f.Requests) == 0 {
		t.Errorf("finding %+v", f)
	}
	raw, err := os.ReadFile(filepath.Join(dir, evidence.FilePlan))
	if err != nil {
		t.Fatal(err)
	}
	var p evidence.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	// The pack was sealed with registry lr-1.1.0; lr-1.2.0 added the API path and first-observed
	// date to every entry (PRD FR-ENG-05), which the committed plan predates.
	want := capLimitation(t)
	want.APIPath, want.FirstObserved = "", ""
	if len(p.Limitations) != 1 || p.Limitations[0] != want {
		t.Errorf("plan limitations %+v, want %+v", p.Limitations, want)
	}
	if c := checkOf(rep, "V20"); !strings.Contains(c.Detail, "all-met") {
		t.Errorf("V20 %s", c.Detail)
	}
	// Recomputed under rs-1.3.0 instead, the same evidence has the missing item as a completeness
	// finding and no PASS: the cap changes the classification only under rs-1.4.0 and later.
	rs13, _ := reconcile.LookupRuleSet("rs-1.3.0")
	gt, col := readJSON[provider.GroundTruth](t, dir, evidence.FileGroundTruth), readJSON[provider.Collection](t, dir, evidence.FileCollection)
	old := reconcile.ReconcileUnder(rs13, &gt, &col, reconcile.Options{Limitations: p.Limitations, SeedVerification: true, SeedSettle: p.SeedSettle})
	if old.Verdict != reconcile.Fail || len(old.Findings) != 1 || old.Findings[0].Class != reconcile.Completeness {
		t.Errorf("under rs-1.3.0: %s %+v", old.Verdict, old.Findings)
	}
}

func readJSON[T any](t *testing.T, dir, name string) T {
	t.Helper()
	var v T
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}
