package templates

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// TestFactsFromVerifiedRecords builds a real run store (baseline, drift confirmed over two runs,
// resolved) and checks that every fact is copied from records that verify, and that a record that
// does not verify is refused.
func TestFactsFromVerifiedRecords(t *testing.T) {
	e := bundletest.Standard(t)
	opts := e.Strict()
	l, err := drift.LoadFile(e.Store.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	var ev drift.Event
	for _, en := range l.Entries {
		for _, x := range en.Events {
			if x.To == drift.Confirmed {
				ev = x
			}
		}
	}
	if ev.Signature == "" {
		t.Fatal("no confirmed drift in the standard store")
	}

	// Run pack.
	rf, err := RunFromPack(e.Store.RunDir(e.Runs[1]), opts)
	if err != nil {
		t.Fatal(err)
	}
	if rf.RunID != e.Runs[1] || rf.Verdict != "FAIL" || rf.Findings == 0 || len(rf.FindingRules) == 0 || rf.RuleSet == "" ||
		len(rf.ManifestSHA256) != 64 || len(rf.FingerprintSHA256) != 64 || rf.PlanTime > rf.ManifestTime || len(rf.TrustWarnings) != 0 {
		t.Errorf("run facts: %+v", rf)
	}
	if loose, err := RunFromPack(e.Store.RunDir(e.Runs[1]), evidence.VerifyOptions{}); err != nil || len(loose.TrustWarnings) == 0 {
		t.Errorf("shipped-trust verification should pass with caveats: %v %+v", err, loose.TrustWarnings)
	}

	// Issue from the store: the ledger and the run packs of its transitions are verified.
	is, err := IssueFromStore(e.Store.Root, ev.Stream, ev.Signature, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(is.Events) != 3 || is.Events[0].To != "suspected" || is.Events[1].To != "confirmed" || is.Events[2].To != "resolved" ||
		is.Status != "resolved" || is.Rule != ev.Rule || is.RuleName == "" || len(is.Runs) != 3 || !strings.Contains(is.Source, "hash chain and replay verified") {
		t.Errorf("issue from store: %+v", is)
	}
	for i, x := range is.Events {
		if x.ManifestSHA256 == "" || x.RunID != e.Runs[i+1] {
			t.Errorf("event %d: %+v", i, x)
		}
	}
	if is.Runs[0].ManifestSHA256 != is.Events[0].ManifestSHA256 {
		t.Error("run pack and ledger entry disagree")
	}
	byLedger, err := IssueFromLedgerFile(e.Store.LedgerPath(), ev.Stream, ev.Signature)
	if err != nil || len(byLedger.Events) != 3 || len(byLedger.Runs) != 0 {
		t.Errorf("issue from ledger: %v %+v", err, byLedger)
	}
	if _, err := IssueFromStore(e.Store.Root, ev.Stream, "COMP-999|x|y||", opts); err == nil {
		t.Error("unknown signature accepted")
	}

	// Period pack.
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(3*time.Hour+30*time.Minute))
	pf, idx, err := PeriodFromPack(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	if pf.Runs != 4 || pf.Fail != 2 || pf.Pass != 2 || pf.DriftEvents == 0 || pf.DriftEvents != len(idx.DriftEvents) || pf.OpenIssues != 0 || len(pf.IndexSHA256) != 64 || pf.BundleID != idx.BundleID {
		t.Errorf("period facts: %+v", pf)
	}
	byPeriod, err := IssueFromPeriod(idx, ev.Stream, ev.Signature)
	if err != nil || len(byPeriod.Events) != 3 || byPeriod.Status != "resolved" || byPeriod.Events[1].ManifestSHA256 != is.Events[1].ManifestSHA256 {
		t.Errorf("issue from period: %v %+v", err, byPeriod)
	}

	// The full set renders, and the impact assessment carries the facts.
	files, _, err := Render(Inputs{Runs: []RunFacts{rf}, Period: &pf, Issue: is})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Name == IDImpact+".md" {
			for _, s := range []string{mdText(ev.Signature), mdText(e.Runs[2]), "| suspected | confirmed |", mdText(pf.BundleID)} {
				if !strings.Contains(string(f.Data), s) {
					t.Errorf("impact assessment lacks %q", s)
				}
			}
		}
	}

	// Tampering: a run pack whose collection changed is refused, and so is a store whose run pack
	// for a transition does not verify.
	col := filepath.Join(e.Store.RunDir(e.Runs[2]), evidence.FileCollection)
	b, err := os.ReadFile(col) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(col, append(b, ' '), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RunFromPack(e.Store.RunDir(e.Runs[2]), opts); !errors.Is(err, ErrNotVerified) {
		t.Errorf("tampered run pack: %v", err)
	}
	if _, err := IssueFromStore(e.Store.Root, ev.Stream, ev.Signature, opts); !errors.Is(err, ErrNotVerified) {
		t.Errorf("store with a tampered run pack: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bundle.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PeriodFromPack(dir, opts); !errors.Is(err, ErrNotVerified) {
		t.Errorf("tampered period pack: %v", err)
	}
	lb, err := os.ReadFile(e.Store.LedgerPath())
	if err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "ledger.jsonl")
	if err := os.WriteFile(bad, []byte(strings.Replace(string(lb), `"verdict":"FAIL"`, `"verdict":"PASS"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := IssueFromLedgerFile(bad, ev.Stream, ev.Signature); !errors.Is(err, ErrNotVerified) {
		t.Errorf("edited ledger: %v", err)
	}
}

func TestFromWatch(t *testing.T) {
	dir := t.TempDir()
	c, err := watch.LoadChain(watch.ChangeLogPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range []watch.Change{
		{ID: "bbb", Source: "notes", Providers: []string{"sim"}, Kind: "feed", Title: "Second", ObservedAt: "2026-12-01T00:00:00Z"},
		{ID: "aaa", Source: "notes", Providers: []string{"sim"}, Kind: "feed", Title: "First", ObservedAt: "2026-12-01T00:00:00Z"},
		{ID: "ccc", Source: "notes", Providers: []string{"sim"}, Kind: "feed", Title: "Unrelated", ObservedAt: "2026-12-01T00:00:00Z"},
	} {
		if _, err := c.Append(ch); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Save(watch.ChangeLogPath(dir)); err != nil {
		t.Fatal(err)
	}
	changes, _ := watch.LoadChanges(dir)
	issue := &IssueFacts{Stream: "sim/chat/f/r", Signature: "COMP-001|c|k||"}
	if err := watch.RecordLink(dir, watch.Link{ChangeID: "bbb", Stream: issue.Stream, Signature: issue.Signature, Type: watch.LinkCandidate,
		Linker: "Ann", Rationale: "Same provider, same day.", At: "2026-12-02T00:00:00Z"}, changes); err != nil {
		t.Fatal(err)
	}
	got, links, err := FromWatch(dir, []string{"aaa"}, issue)
	if err != nil || len(got) != 2 || got[0].ID != "aaa" || got[1].ID != "bbb" || len(links) != 1 || links[0].Linker != "Ann" {
		t.Fatalf("FromWatch: %v %+v %+v", err, got, links)
	}
	if got, links, err := FromWatch(dir, []string{"ccc"}, nil); err != nil || len(got) != 1 || len(links) != 0 {
		t.Errorf("without an issue: %v %+v %+v", err, got, links)
	}
	if _, _, err := FromWatch(dir, []string{"zzz"}, nil); err == nil {
		t.Error("unknown change ID accepted")
	}
	b, _ := os.ReadFile(watch.ChangeLogPath(dir)) // #nosec G304 -- test temp dir
	if err := os.WriteFile(watch.ChangeLogPath(dir), []byte(strings.Replace(string(b), "Second", "Changed", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := FromWatch(dir, []string{"aaa"}, nil); !errors.Is(err, ErrNotVerified) {
		t.Errorf("edited change log: %v", err)
	}
}
