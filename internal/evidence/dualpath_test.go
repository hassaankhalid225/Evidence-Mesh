package evidence_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Dual official-path runs in signed packs (ADR-0017, rule set rs-1.5.0): the plan pre-registers
// the second path, the pack carries both collections, the verifier recomputes both paths and the
// comparison, and tampering with the second path is caught.

var exportRecipe = provider.Recipe{Name: "sim-export-all", Provider: "sim", EvidenceType: "sim-chat-core", Method: sim.MethodExport,
	IncludeDeleted: true, IncludeHistory: true, DownloadContent: true}

func dualPack(t *testing.T, after *sim.Profile) built {
	t.Helper()
	return buildPackAfterSeed(t, sim.DefaultProfile(), after, nil, fixedSigner(t), withPathB(exportRecipe))
}

func TestDualPathPackVerifies(t *testing.T) {
	t.Run("both paths agree: PASS", func(t *testing.T) {
		b := dualPack(t, nil)
		rep := evidence.Verify(b.dir, b.strict())
		if !rep.OK {
			t.Fatalf("does not verify:\n%s", strings.Join(failed(rep), "\n"))
		}
		res := rep.Recomputed
		if res.RuleSet != reconcile.RuleSetVersion || res.Verdict != reconcile.Pass || len(res.Paths) != 2 || res.CrossPath == nil {
			t.Fatalf("recomputed %s %s paths %+v cross %+v", res.RuleSet, res.Verdict, res.Paths, res.CrossPath)
		}
		if res.Paths[1].Method != sim.MethodExport || res.CrossPath.InBoth != res.CrossPath.ItemsCompared || res.CrossPath.Disagreements != 0 {
			t.Errorf("paths %+v cross %+v", res.Paths, res.CrossPath)
		}
		m := b.out.Manifest
		if m.PathB == nil || m.PathB.Recipe.Name != "sim-export-all" || m.PathB.CollectionItems == 0 || m.Fingerprint.Components["pathB"] == "" {
			t.Errorf("manifest pathB %+v fingerprint %v", m.PathB, m.Fingerprint.Components)
		}
		plan := readPlan(t, b.dir)
		if plan.PathB == nil || !slices.Contains(plan.Acceptance, evidence.DualPathAcceptance) {
			t.Errorf("plan pathB %+v acceptance %v", plan.PathB, plan.Acceptance)
		}
		ids := criterionIDs(plan)
		if !slices.Contains(ids, "AC-XPATH-001") || !slices.Contains(ids, "AC-XPATH-002") || plan.AssertionCriteria.Version != "ac-1.1.0" {
			t.Errorf("criteria %s %v", plan.AssertionCriteria.Version, ids)
		}
		if a := m.CriteriaAssessment; a == nil || a.Outcome != evidence.OutcomeAllMet {
			t.Errorf("criteria assessment %+v", a)
		}
	})
	t.Run("path B silently drops an item: FAIL, path A PASS", func(t *testing.T) {
		p := sim.NamedProfiles()[sim.ExportDropsProfile]
		b := dualPack(t, &p)
		rep := evidence.Verify(b.dir, b.strict())
		if !rep.OK {
			t.Fatalf("does not verify:\n%s", strings.Join(failed(rep), "\n"))
		}
		res := rep.Recomputed
		if res.Verdict != reconcile.Fail || res.Paths[0].Verdict != reconcile.Pass || res.Paths[1].Verdict != reconcile.Fail {
			t.Fatalf("verdict %s, paths %+v", res.Verdict, res.Paths)
		}
		x, missingB := 0, 0
		for _, f := range res.Findings {
			switch {
			case f.Rule == "XPATH-001":
				x++
			case f.Rule == "COMP-001" && f.Path == reconcile.PathB:
				missingB++
				if len(f.Requests) == 0 {
					t.Errorf("path B finding links no request rows: %+v", f)
				}
			case f.Path != reconcile.PathB:
				t.Errorf("unexpected finding %s", f.Signature())
			}
		}
		if x == 0 || x != missingB || res.CrossPath.OnlyA != x {
			t.Errorf("%d XPATH-001, %d path B COMP-001, cross %+v", x, missingB, res.CrossPath)
		}
		// The verifier's report states each recomputed path and the comparison (emverify output).
		if v14 := checkOf(rep, "V14"); !strings.Contains(v14.Detail, "path A sim-list-all (list): PASS; path B sim-export-all (export): FAIL") {
			t.Errorf("V14: %s", v14.Detail)
		}
		if txt := rep.Text(); !strings.Contains(txt, "Dual-path run: path A sim-list-all (list): PASS") || !strings.Contains(txt, "only by A") {
			t.Errorf("report text lacks the dual-path line:\n%s", txt)
		}
		if v18 := checkOf(rep, "V18"); !v18.OK {
			t.Errorf("V18: %s", v18.Detail)
		}
		if a := b.out.Manifest.CriteriaAssessment; a == nil || a.Outcome != evidence.OutcomeNotAllMet || !strings.Contains(a.Summary(), "AC-XPATH-001") {
			t.Errorf("criteria %+v", a)
		}
	})
}

func criterionIDs(p *evidence.Plan) []string {
	var ids []string
	for _, c := range p.AssertionCriteria.Criteria {
		ids = append(ids, c.ID)
	}
	return ids
}

func readCollection(t *testing.T, dir string) *provider.Collection {
	t.Helper()
	c := readJSON[provider.Collection](t, dir, evidence.FileCollection)
	return &c
}

// Tampering with the second path after the fact is caught.
func TestDualPathTamperingIsCaught(t *testing.T) {
	p := sim.NamedProfiles()[sim.ExportDropsProfile]
	cases := []struct {
		name   string
		mutate func(t *testing.T, dir string, b built, plan *evidence.Plan, m *evidence.Manifest, col *provider.Collection)
		want   []string // failing checks
	}{
		{"path B's lost item put back (collection and manifest re-signed)", func(t *testing.T, dir string, b built, _ *evidence.Plan, m *evidence.Manifest, col *provider.Collection) {
			col.PathB.Items = append(col.PathB.Items, col.Items[len(col.Items)-1])
			root, _ := evidence.ItemsRoot(col.PathB.Items)
			m.PathB.CollectionRoot, m.PathB.CollectionItems = root, len(col.PathB.Items)
			writeCollection(t, dir, col, m)
			resign(t, dir, b, m)
		}, []string{"V14"}},
		{"second path removed from the pack", func(t *testing.T, dir string, b built, _ *evidence.Plan, m *evidence.Manifest, col *provider.Collection) {
			col.PathB = nil
			writeCollection(t, dir, col, m)
			resign(t, dir, b, m)
		}, []string{"V10", "V12", "V14"}},
		{"another second path than the pre-registered one", func(t *testing.T, dir string, b built, plan *evidence.Plan, m *evidence.Manifest, _ *provider.Collection) {
			plan.PathB.IncludeHistory = false
			resignPlan(t, dir, b, plan, m)
			resign(t, dir, b, m)
		}, []string{"V09"}},
		{"a path-B finding relabelled as path A", func(t *testing.T, dir string, b built, _ *evidence.Plan, m *evidence.Manifest, _ *provider.Collection) {
			for i, f := range m.Results.Findings {
				if f.Path == reconcile.PathB {
					m.Results.Findings[i].Path = reconcile.PathA
				}
			}
			m.ResultHash, _ = evidence.ResultHash(&m.Results)
			resign(t, dir, b, m)
		}, []string{"V14"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := dualPack(t, &p)
			plan, m, col := readPlan(t, b.dir), readManifest(t, b.dir), readCollection(t, b.dir)
			tc.mutate(t, b.dir, b, plan, m, col)
			rep := evidence.Verify(b.dir, b.strict())
			if rep.OK {
				t.Fatal("tampered dual-path pack verified")
			}
			got := strings.Join(failed(rep), "\n")
			for _, id := range tc.want {
				if !strings.Contains(got, id+" ") {
					t.Errorf("want %s to fail; failed:\n%s", id, got)
				}
			}
		})
	}
}

// A second path is not part of rule sets before rs-1.5.0: a dual-path pack relabelled as rs-1.4.0
// fails V10 with the reason.
func TestDualPathUnderOlderRuleSetIsRejected(t *testing.T) {
	b := dualPack(t, nil)
	plan, m := readPlan(t, b.dir), readManifest(t, b.dir)
	rs, _ := reconcile.LookupRuleSet("rs-1.4.0")
	plan.RuleSet, plan.RuleCatalogueHash = rs.ID, rs.CatalogueSHA256
	m.Versions.RuleSet, m.Results.RuleSet = rs.ID, rs.ID
	resignPlan(t, b.dir, b, plan, m)
	m.ResultHash, _ = evidence.ResultHash(&m.Results)
	m.Fingerprint, _ = evidence.ComputeFingerprint(m)
	resign(t, b.dir, b, m)
	rep := evidence.Verify(b.dir, b.strict())
	v10 := checkOf(rep, "V10")
	if rep.OK || v10.OK || !strings.Contains(v10.Detail, "dual-path reconciliation is not part of rs-1.4.0") {
		t.Fatalf("V10 %v: %s", v10.OK, v10.Detail)
	}
}

func TestSetPathBRefusesWhatCannotBeCompared(t *testing.T) {
	gt := &provider.GroundTruth{Provider: "sim", Tenant: "t", Cat: sim.Catalogue()}
	base := provider.Recipe{Name: "sim-list-all", Provider: "sim", EvidenceType: "x", Method: "list", PageSize: 10, IncludeDeleted: true}
	newPlan := func(t *testing.T) *evidence.Plan {
		t.Helper()
		p, err := evidence.BuildPlan(gt, base, nil, "test", t0)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	other := base
	other.Name, other.Method = "sim-export-all", sim.MethodExport
	for name, tc := range map[string]struct {
		b    provider.Recipe
		plan func(*evidence.Plan)
		want string
	}{
		"same method":          {b: func() provider.Recipe { r := other; r.Method = "list"; return r }(), want: "both use method"},
		"other containers":     {b: func() provider.Recipe { r := other; r.Containers = []string{"general"}; return r }(), want: "containers"},
		"other includeDeleted": {b: func() provider.Recipe { r := other; r.IncludeDeleted = false; return r }(), want: "includeDeleted"},
		"other provider":       {b: func() provider.Recipe { r := other; r.Provider = "gmail"; return r }(), want: "provider"},
		"listing cap in plan": {b: other, plan: func(p *evidence.Plan) {
			p.Limitations = []reconcile.Limitation{{ID: "cap", Rule: "COMP-001", BeyondListingPosition: 5}}
		}, want: "listing cap"},
		"rule set before 1.5.0": {b: other, plan: func(p *evidence.Plan) { p.RuleSet = "rs-1.4.0" }, want: "no dual-path reconciliation"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPlan(t)
			if tc.plan != nil {
				tc.plan(p)
			}
			err := p.SetPathB(tc.b)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("SetPathB: %v, want an error about %q", err, tc.want)
			}
			if p.PathB != nil {
				t.Error("refused path recorded")
			}
		})
	}
	p := newPlan(t)
	if err := p.SetPathB(other); err != nil {
		t.Fatal(err)
	}
	if err := p.SetPathB(other); err == nil {
		t.Error("a second SetPathB was accepted")
	}
}

// The committed rs-1.5.0 dual-path pack (sealed by a real build, EVIDENCE_PACK_SPEC.md §10) shows
// the per-path results: the export path drops one item per container, the listing does not.
func TestCommittedDualPathPack(t *testing.T) {
	dir, opts := committedPack(t, "rs-1.5.0", "dual-path")
	rep := evidence.Verify(dir, opts)
	if !rep.OK {
		t.Fatalf("committed dual-path pack does not verify:\n%s", strings.Join(failed(rep), "\n"))
	}
	res := rep.Recomputed
	if res.Verdict != reconcile.Fail || len(res.Paths) != 2 || res.Paths[0].Verdict != reconcile.Pass || res.Paths[1].Verdict != reconcile.Fail ||
		res.CrossPath == nil || res.CrossPath.OnlyA == 0 || res.Stats.FindingsByRule["XPATH-001"] != res.CrossPath.OnlyA {
		t.Fatalf("recomputed %s paths %+v cross %+v", res.Verdict, res.Paths, res.CrossPath)
	}
	if _, err := os.Stat(filepath.Join(dir, "..", "root-key.pub.pem")); err != nil {
		t.Fatal(err)
	}
}
