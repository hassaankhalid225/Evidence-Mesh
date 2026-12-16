package api

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// simExportRecipe is the simulator's second official path (ADR-0017): one export request per
// container, the same scope as the list recipe bundletest runs as path A.
func simExportRecipe(evidenceType string) *provider.Recipe {
	return &provider.Recipe{Name: "sim-export-all", Provider: "sim", EvidenceType: evidenceType, Method: sim.MethodExport,
		IncludeDeleted: true, IncludeHistory: true, DownloadContent: true}
}

// The run detail of a dual-path run shows each path's verdict, counts and signatures, and the
// comparison of the two paths (PRD FR-REC-05); a single-path run shows none.
func TestRunDetailDualPath(t *testing.T) {
	ts := newTestStore(t)
	ts.env.Set = bundletest.LoadSet(t, "sim-chat-core")
	ts.env.PathB = simExportRecipe(ts.env.Set.Metadata.EvidenceType)
	ts.env.Run(t, bundletest.T0.Add(5*time.Hour), sim.DefaultProfile())
	agree := ts.env.Runs[len(ts.env.Runs)-1]
	ts.env.Run(t, bundletest.T0.Add(6*time.Hour), sim.NamedProfiles()[sim.ExportDropsProfile])
	drops := ts.env.Runs[len(ts.env.Runs)-1]
	s := newServer(t, ts.root, Options{})

	if m := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[0])).Manifest; m == nil || m.DualPath != nil {
		t.Fatalf("single-path run: dualPath %+v", m)
	}

	rd := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+agree))
	if !rd.Verification.OK || rd.Manifest == nil || rd.Manifest.DualPath == nil {
		t.Fatalf("agreeing run: %+v", rd)
	}
	d := rd.Manifest.DualPath
	if len(d.Paths) != 2 || d.Paths[0].Path != reconcile.PathA || d.Paths[1].Path != reconcile.PathB ||
		d.Paths[0].Method != "list" || d.Paths[1].Method != sim.MethodExport || d.Paths[1].Recipe != "sim-export-all" {
		t.Fatalf("paths %+v", d.Paths)
	}
	if d.CrossPath.OnlyA != 0 || d.CrossPath.OnlyB != 0 || d.CrossPath.Disagreements != 0 || d.CrossPath.InBoth != d.CrossPath.ItemsCompared ||
		d.CrossPath.Verdict != string(reconcile.Pass) || len(d.CrossPath.Signatures) != 0 {
		t.Fatalf("agreeing paths compared %+v", d.CrossPath)
	}
	if !slices.ContainsFunc(rd.Manifest.FingerprintComponents, func(c FingerprintComponent) bool { return c.Name == "pathB" && c.Described }) {
		t.Errorf("no described pathB component: %+v", rd.Manifest.FingerprintComponents)
	}

	rd = decode[RunDetail](t, get(t, s, "/api/v1/runs/"+drops))
	if !rd.Verification.OK || rd.Manifest == nil || rd.Manifest.DualPath == nil {
		t.Fatalf("drops run: %+v", rd)
	}
	d = rd.Manifest.DualPath
	a, b, x := d.Paths[0], d.Paths[1], d.CrossPath
	if rd.Manifest.Verdict != string(reconcile.Fail) || a.Verdict != string(reconcile.Pass) || b.Verdict != string(reconcile.Fail) ||
		x.Verdict != string(reconcile.Fail) || x.OnlyA == 0 || x.OnlyB != 0 {
		t.Fatalf("verdict %s, path A %+v, path B %+v, cross %+v", rd.Manifest.Verdict, a, b, x)
	}
	// Divergent signatures, shown separately: path B's end in |B, the cross-path ones name XPATH.
	if len(a.Signatures) != 0 || len(b.Signatures) == 0 || len(x.Signatures) != x.Disagreements {
		t.Fatalf("signatures A %v B %v cross %v", a.Signatures, b.Signatures, x.Signatures)
	}
	for _, sig := range b.Signatures {
		if !strings.HasSuffix(sig, "|"+reconcile.PathB) {
			t.Errorf("path B signature %s", sig)
		}
	}
	for _, sig := range x.Signatures {
		if !strings.HasPrefix(sig, "XPATH-") {
			t.Errorf("cross-path signature %s", sig)
		}
	}
	if !slices.IsSorted(b.Signatures) || !slices.IsSorted(x.Signatures) {
		t.Error("signatures not sorted")
	}
	sum := 0
	for _, rc := range b.FindingsByRule {
		sum += rc.Count
	}
	if sum != b.Findings || b.Findings == 0 {
		t.Errorf("path B findings %d, by rule %+v", b.Findings, b.FindingsByRule)
	}
}
