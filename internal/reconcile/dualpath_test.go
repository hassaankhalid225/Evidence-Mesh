package reconcile

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// Dual official-path reconciliation (ADR-0017, rs-1.5.0). The rule cases in reconcile_test.go
// cover XPATH-001 and XPATH-002 one by one; these tests cover the verdict policy, the per-path
// results, limitations, evidence links and the rule-set switch.

func dualRun(t *testing.T, mutate func(gt *provider.GroundTruth, a, b *provider.Collection, o *Options)) *Result {
	t.Helper()
	gt := groundTruth()
	col := collectionFor(gt)
	b := withPathB(gt, col)
	var o Options
	if mutate != nil {
		mutate(gt, col, b, &o)
	}
	return Reconcile(gt, col, o)
}

func pathResult(t *testing.T, res *Result, path string) PathResult {
	t.Helper()
	for _, p := range res.Paths {
		if p.Path == path {
			return p
		}
	}
	t.Fatalf("no path %s in %+v", path, res.Paths)
	return PathResult{}
}

func TestDualPathPerPathResults(t *testing.T) {
	res := dualRun(t, func(_ *provider.GroundTruth, _, b *provider.Collection, _ *Options) { drop(b, "p-m1") })
	if len(res.Paths) != 2 || res.Paths[0].Path != PathA || res.Paths[1].Path != PathB {
		t.Fatalf("paths %+v", res.Paths)
	}
	a, b := res.Paths[0], res.Paths[1]
	if a.Recipe != "unit" || a.Method != "list" || a.Verdict != Pass || b.Recipe != "unit-b" || b.Method != "export" || b.Verdict != Fail {
		t.Errorf("per-path results %+v %+v", a, b)
	}
	if a.Stats.MatchedItems != b.Stats.MatchedItems+1 || len(a.Stats.FindingsByRule) != 0 || b.Stats.FindingsByRule["COMP-001"] != 1 {
		t.Errorf("per-path stats A %+v B %+v", a.Stats, b.Stats)
	}
	// Top-level stats are path A's, findingsByRule counts every finding of the result.
	if res.Stats.MatchedItems != a.Stats.MatchedItems || res.Stats.FindingsByRule["COMP-001"] != 1 || res.Stats.FindingsByRule["XPATH-001"] != 1 {
		t.Errorf("top-level stats %+v", res.Stats)
	}
	x := res.CrossPath
	if x == nil || x.ItemsCompared != 8 || x.InBoth != 7 || x.OnlyA != 1 || x.OnlyB != 0 || x.Disagreements != 1 || x.Verdict != Fail || x.ValuesCompared == 0 || x.ChildrenCompared == 0 {
		t.Errorf("cross-path summary %+v", x)
	}
	if res.Verdict != Fail {
		t.Errorf("verdict %s", res.Verdict)
	}
}

// The run's verdict is the worst of the two paths' and the comparison's, FAIL before INCONCLUSIVE.
func TestDualPathVerdictPolicy(t *testing.T) {
	cases := []struct {
		name          string
		mutate        func(gt *provider.GroundTruth, a, b *provider.Collection, o *Options)
		want, wa, wb  Verdict
		wantCrossPath Verdict
	}{
		{"both paths agree with ground truth", nil, Pass, Pass, Pass, Pass},
		{"a value disagreement alone warns", func(gt *provider.GroundTruth, _, b *provider.Collection, _ *Options) {
			for i := range b.Items {
				if b.Items[i].ProviderID == "p-m1" {
					b.Items[i].Fields["body"] = "Line one\r\nLine two"
				}
			}
		}, Warn, Pass, Pass, Warn},
		{"a conclusive FAIL on path A is not hidden by degraded transport on path B", func(_ *provider.GroundTruth, a, b *provider.Collection, _ *Options) {
			drop(a, "p-m1")
			drop(b, "p-f1")
			b.Telemetry.Throttled = 1
		}, Fail, Fail, Inconclusive, Inconclusive},
		{"path A passes, path B fails under degraded transport", func(_ *provider.GroundTruth, _, b *provider.Collection, _ *Options) {
			drop(b, "p-f1")
			b.Telemetry.ServerErrors = 1
		}, Inconclusive, Pass, Inconclusive, Inconclusive},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := dualRun(t, tc.mutate)
			if res.Verdict != tc.want || pathResult(t, res, PathA).Verdict != tc.wa || pathResult(t, res, PathB).Verdict != tc.wb || res.CrossPath.Verdict != tc.wantCrossPath {
				t.Errorf("verdict %s (A %s, B %s, cross %s), want %s (A %s, B %s, cross %s); findings %v",
					res.Verdict, pathResult(t, res, PathA).Verdict, pathResult(t, res, PathB).Verdict, res.CrossPath.Verdict,
					tc.want, tc.wa, tc.wb, tc.wantCrossPath, sigs(res))
			}
		})
	}
}

// A path's miss covered by a documented known limitation is expected on that path and is no
// disagreement between the paths (negative case for XPATH-001).
func TestDualPathMissCoveredByLimitationIsNoDisagreement(t *testing.T) {
	res := dualRun(t, func(_ *provider.GroundTruth, _, b *provider.Collection, o *Options) {
		drop(b, "p-m1")
		o.Limitations = []Limitation{{ID: "doc-lim", Provider: "sim", Rule: "COMP-001", Kind: "mail.message", Reason: "documented", Source: "https://example.test/doc"}}
	})
	if got := sigs(res); !reflect.DeepEqual(got, []string{"COMP-001|inbox|m1|||B"}) || res.Findings[0].Class != Expected {
		t.Fatalf("findings %v (%+v)", got, res.Findings)
	}
	if res.Verdict != Pass || res.CrossPath.Disagreements != 0 || res.CrossPath.OnlyA != 1 {
		t.Errorf("verdict %s cross-path %+v", res.Verdict, res.CrossPath)
	}
}

// Each path's findings link the request rows of its own collection (V18 resolves path B's rows
// against collection.pathB); cross-path findings link none.
func TestDualPathFindingsLinkTheirOwnRequestRows(t *testing.T) {
	res := dualRun(t, func(_ *provider.GroundTruth, a, b *provider.Collection, _ *Options) {
		a.Telemetry.Requests = []provider.RequestRecord{{Seq: 0, Container: "inbox", Status: 200, CaptureRef: "page-a"}}
		b.Telemetry.Requests = []provider.RequestRecord{{Seq: 0, Container: "general", Status: 200}, {Seq: 1, Container: "inbox", Status: 200, CaptureRef: "page-b"}}
		drop(b, "p-m1")
	})
	for _, f := range res.Findings {
		switch f.Rule {
		case "COMP-001":
			if f.Path != PathB || !reflect.DeepEqual(f.Requests, []int{1}) {
				t.Errorf("path B COMP-001 links %v (path %q), want path B row 1", f.Requests, f.Path)
			}
		case "XPATH-001":
			if f.Requests != nil || f.Path != "" || f.Category != Incompleteness {
				t.Errorf("XPATH-001 %+v", f)
			}
		}
	}
}

// A shared seed check that is not complete makes the run and both paths SEED_INCOMPLETE.
func TestDualPathSeedIncompleteAppliesToBothPaths(t *testing.T) {
	res := dualRun(t, func(_ *provider.GroundTruth, _, b *provider.Collection, o *Options) {
		o.SeedVerification = true // pre-registered, but no read-back recorded
		drop(b, "p-m1")
	})
	if res.Verdict != SeedIncomplete || res.SeedCheck == nil {
		t.Fatalf("verdict %s seed check %+v", res.Verdict, res.SeedCheck)
	}
	for _, p := range res.Paths {
		if p.Verdict != SeedIncomplete {
			t.Errorf("path %s verdict %s", p.Path, p.Verdict)
		}
	}
	if res.CrossPath.Verdict != SeedIncomplete {
		t.Errorf("cross-path verdict %s", res.CrossPath.Verdict)
	}
}

// The stability re-read covers the items either path missed: one re-read, recorded on the
// top-level collection, serves both paths.
func TestDualPathStabilityKeysComeFromBothPaths(t *testing.T) {
	res := dualRun(t, func(_ *provider.GroundTruth, a, b *provider.Collection, o *Options) {
		o.StabilityReRead = true
		drop(a, "p-f1")
		drop(b, "p-m1")
	})
	if res.StabilityCheck == nil || !reflect.DeepEqual(res.StabilityCheck.Keys, []string{"f1", "m1"}) || res.Verdict != SeedIncomplete {
		t.Fatalf("stability check %+v verdict %s", res.StabilityCheck, res.Verdict)
	}
}

// Under a rule set before rs-1.5.0 a second path's collection is not part of the method: the
// result is exactly the single-path result (and the verifier's V10 rejects such a pack).
func TestDualPathIgnoredBeforeRS150(t *testing.T) {
	gt := groundTruth()
	single := collectionFor(gt)
	dual := collectionFor(gt)
	drop(withPathB(gt, dual), "p-m1")
	for _, id := range []string{"rs-1.0.0", "rs-1.4.0"} {
		rs, err := LookupRuleSet(id)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(ReconcileUnder(rs, gt, single, Options{}))
		got, _ := json.Marshal(ReconcileUnder(rs, gt, dual, Options{}))
		if string(got) != string(want) {
			t.Errorf("%s: dual-path collection changed the result:\n got  %s\n want %s", id, got, want)
		}
	}
}

func TestDualPathIsDeterministic(t *testing.T) {
	mut := func(_ *provider.GroundTruth, a, b *provider.Collection, _ *Options) {
		drop(a, "p-c2")
		drop(b, "p-m1")
		b.Items[0].Fields["author"] = "someone-else"
	}
	x, _ := json.Marshal(dualRun(t, mut))
	y, _ := json.Marshal(dualRun(t, mut))
	if string(x) != string(y) {
		t.Fatal("dual-path reconciliation is not deterministic")
	}
}

func TestSignatureParts(t *testing.T) {
	for _, tc := range []struct {
		sig  string
		path string
		ok   bool
	}{
		{"COMP-001|inbox|m1||", "", true},
		{"COMP-001|inbox|m1|||B", PathB, true},
		{"COMP-001|inbox|m1|||A", PathA, true},
		{"COMP-001|inbox|m1|||C", "", false},
		{"COMP-001|inbox", "", false},
	} {
		rule, _, key, _, _, path, ok := SignatureParts(tc.sig)
		if ok != tc.ok || path != tc.path || (ok && (rule != "COMP-001" || key != "m1")) {
			t.Errorf("%q: rule %q key %q path %q ok %v", tc.sig, rule, key, path, ok)
		}
	}
	f := Finding{Rule: "COMP-001", Container: "inbox", Key: "m1", Path: PathB}
	if f.Signature() != "COMP-001|inbox|m1|||B" {
		t.Errorf("signature %q", f.Signature())
	}
}
