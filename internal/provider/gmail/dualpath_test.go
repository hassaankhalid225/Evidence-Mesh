package gmail

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/campaign"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Dual official-path runs for Gmail (PRD F-REC-04, FR-REC-05; ADR-0017): path A reads every
// listed message with messages.get format=full (MethodList), path B with format=raw
// (MethodListRaw), in one run, against the same ground truth. Both paths are documented official
// reads of the same message (docs/providers/gmail-messages.md §6). These tests run against the
// contract fake only: whether the live service returns the same messages and values through both
// formats is UNVERIFIED (docs/providers/gmail-messages.md §9).

func rawRecipe() *provider.Recipe {
	r := recipe()
	r.Name, r.Method = "gmail-messages-list-raw", MethodListRaw
	return &r
}

// dualRun runs a sealed campaign with both paths and verifies the pack offline.
func dualRun(t *testing.T, r *rig, gt *provider.GroundTruth) (*campaign.Outcome, *evidence.Report) {
	t.Helper()
	tsa, err := evidence.NewLocalTSA(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := evidence.NewFileSignerFromSeed(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	out, err := campaign.Run(context.Background(), campaign.Config{Provider: r.p, GroundTruth: gt, Recipe: recipe(), PathB: rawRecipe(),
		Store: r.store, Signer: signer, TSA: tsa, TSARootPEM: tsa.RootPEM, PackDir: dir, Limitations: Limitations(),
		Sleep: func(context.Context, time.Duration) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	return out, evidence.Verify(dir, evidence.VerifyOptions{})
}

func TestDualPathListAndRawAgree(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	out, rep := dualRun(t, r, gt)
	if !rep.OK {
		t.Fatalf("pack does not verify:\n%s", rep.Text())
	}
	res := out.Result
	if res.Verdict != reconcile.Pass || len(res.Paths) != 2 || res.CrossPath == nil {
		logFindings(t, res)
		t.Fatalf("verdict %s paths %+v", res.Verdict, res.Paths)
	}
	a, b, x := res.Paths[0], res.Paths[1], res.CrossPath
	if a.Method != MethodList || b.Method != MethodListRaw || a.Verdict != reconcile.Pass || b.Verdict != reconcile.Pass {
		t.Fatalf("paths %+v", res.Paths)
	}
	if x.InBoth != a.Stats.ExpectedItems || x.OnlyA != 0 || x.OnlyB != 0 || x.ChildrenCompared != 2 || x.ValuesCompared == 0 || x.Disagreements != 0 {
		t.Fatalf("cross-path %+v", x)
	}
	// Both paths issued their own messages.get reads: format=full for A, format=raw for B.
	if !hasFormat(out.Collection.Telemetry.Requests, "full") || !hasFormat(out.Collection.PathB.Telemetry.Requests, "raw") ||
		hasFormat(out.Collection.PathB.Telemetry.Requests, "full") {
		t.Error("the two paths did not read through their own formats")
	}
}

// format=full drops attachment parts (a provider regression on one path only): path A misses the
// attachments, path B (format=raw) returns them, and each missing attachment is also a cross-path
// disagreement (XPATH-001).
func TestDualPathCatchesFormatFullRegression(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	r.g.mu.Lock()
	r.g.stripAtts = true
	r.g.mu.Unlock()
	out, rep := dualRun(t, r, gt)
	if !rep.OK {
		t.Fatalf("pack does not verify:\n%s", rep.Text())
	}
	res := out.Result
	a, b := res.Paths[0], res.Paths[1]
	if res.Verdict != reconcile.Fail || a.Verdict != reconcile.Fail || b.Verdict != reconcile.Pass {
		logFindings(t, res)
		t.Fatalf("verdict %s, A %s, B %s", res.Verdict, a.Verdict, b.Verdict)
	}
	missA, xpath := 0, 0
	for _, f := range res.Findings {
		switch {
		case f.Rule == "COMP-004" && f.Path == reconcile.PathA:
			missA++
		case f.Rule == "XPATH-001":
			xpath++
			if f.ChildKey == "" || f.Expected != "not returned" || f.Observed != "returned" || !strings.Contains(f.Explanation, "list-raw") {
				t.Errorf("XPATH-001 %+v", f)
			}
		}
	}
	if missA == 0 || xpath != missA || res.CrossPath.Disagreements != xpath {
		logFindings(t, res)
		t.Fatalf("%d path-A COMP-004, %d XPATH-001, cross %+v", missA, xpath, res.CrossPath)
	}
}

func hasFormat(rows []provider.RequestRecord, format string) bool {
	for _, r := range rows {
		if strings.Contains(r.Endpoint, "/messages/") && strings.Contains(r.Endpoint, "format="+format) {
			return true
		}
	}
	return false
}
