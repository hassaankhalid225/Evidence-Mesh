package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Each case simulates the provider shipping a behaviour change *after* seeding, with the
// collector unchanged — exactly the gap the FSR Code does not cover. The expected rule must fire
// and the verdict must not be PASS.
func TestProviderChangesAreDetected(t *testing.T) {
	cases := []struct {
		name    string
		set     string
		mutate  func(*sim.Profile)
		rule    string
		verdict reconcile.Verdict
	}{
		{"edit flag no longer exposed", "sim-chat-core", func(p *sim.Profile) { p.ExposeEditFlag = false }, "MEAN-002", reconcile.Fail},
		{"edit history no longer exposed", "sim-chat-core", func(p *sim.Profile) { p.ExposeHistory = false }, "MEAN-002", reconcile.Fail},
		{"reactions dropped", "sim-chat-core", func(p *sim.Profile) { p.ReactionsDropped = true }, "COMP-004", reconcile.Fail},
		{"deleted items no longer returned", "sim-chat-core", func(p *sim.Profile) { p.DeletedVisible = false }, "COMP-001", reconcile.Fail},
		{"off-by-one at page boundary", "sim-mail-core", func(p *sim.Profile) { p.DropLastOfFullPage = true }, "COMP-005", reconcile.Fail},
		{"mail body truncated", "sim-mail-core", func(p *sim.Profile) { p.BodyTruncateAt = 20 }, "MEAN-001", reconcile.Fail},
		{"timezone offset bug", "sim-mail-core", func(p *sim.Profile) { p.TimezoneShiftHours = 1 }, "TIME-001", reconcile.Fail},
		{"timestamp precision reduced to seconds", "sim-mail-core", func(p *sim.Profile) { p.TimePrecision = time.Second }, "TIME-002", reconcile.Warn},
		{"page size capped", "sim-mail-core", func(p *sim.Profile) { p.MaxPageSize = 5 }, "", reconcile.Pass},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := seedAll(t, sim.DefaultProfile())
			p := sim.DefaultProfile()
			tc.mutate(&p)
			e.srv.SetProfile(p)
			col, err := e.prov.Collect(context.Background(), e.gt[tc.set], recipe(tc.set), e.store)
			if err != nil {
				t.Fatal(err)
			}
			res := reconcile.Reconcile(e.gt[tc.set], col, reconcile.Options{})
			if res.Verdict != tc.verdict {
				t.Errorf("verdict %s, want %s (findings by rule: %v)", res.Verdict, tc.verdict, res.Stats.FindingsByRule)
			}
			if tc.rule == "" {
				if len(res.Findings) != 0 {
					t.Errorf("expected no findings, got %v", res.Stats.FindingsByRule)
				}
				return
			}
			if res.Stats.FindingsByRule[tc.rule] == 0 {
				t.Errorf("rule %s did not fire; got %v", tc.rule, res.Stats.FindingsByRule)
			}
		})
	}
}

// Eventual consistency: items seeded last are not yet listable. The first collection shows them
// missing; a confirmation re-collection after settling does not. The drift tracker must treat
// this as transient, never as confirmed drift (see internal/drift).
func TestEventualConsistencyIsTransient(t *testing.T) {
	p := sim.DefaultProfile()
	p.SettleOps = 40
	e := seedAll(t, p)
	gt := e.gt["sim-mail-core"] // seeded last, so its newest items are still settling
	first, err := e.prov.Collect(context.Background(), gt, recipe("sim-mail-core"), e.store)
	if err != nil {
		t.Fatal(err)
	}
	r1 := reconcile.Reconcile(gt, first, reconcile.Options{})
	if r1.Stats.FindingsByRule["COMP-001"] == 0 {
		t.Fatalf("expected transient missing items on first collection, got %v", r1.Stats.FindingsByRule)
	}
	var r2 *reconcile.Result
	for i := 0; i < 10; i++ { // each collection advances the simulated index
		second, err := e.prov.Collect(context.Background(), gt, recipe("sim-mail-core"), e.store)
		if err != nil {
			t.Fatal(err)
		}
		r2 = reconcile.Reconcile(gt, second, reconcile.Options{})
		if r2.Verdict == reconcile.Pass {
			break
		}
	}
	if r2.Verdict != reconcile.Pass {
		t.Fatalf("expected PASS once settled, got %s %v", r2.Verdict, r2.Stats.FindingsByRule)
	}
}

// A provider-side page-size cap combined with an off-by-one regression must still be recognised
// as a page-boundary pattern: the collector records the page size the provider actually applied.
func TestPageBoundaryUsesProviderPageSize(t *testing.T) {
	e := seedAll(t, sim.DefaultProfile())
	p := sim.DefaultProfile()
	p.MaxPageSize, p.DropLastOfFullPage = 5, true
	e.srv.SetProfile(p)
	col, err := e.prov.Collect(context.Background(), e.gt["sim-mail-core"], recipe("sim-mail-core"), e.store)
	if err != nil {
		t.Fatal(err)
	}
	if col.PageSize != 5 {
		t.Fatalf("collection page size %d, want provider-applied 5", col.PageSize)
	}
	res := reconcile.Reconcile(e.gt["sim-mail-core"], col, reconcile.Options{})
	if res.Stats.FindingsByRule["COMP-005"] == 0 {
		t.Errorf("COMP-005 not raised with capped page size; got %v", res.Stats.FindingsByRule)
	}
}

// A documented limitation scoped to a child kind (reactions) must cover child findings, and must
// not cover the same rule on other child kinds.
func TestLimitationMatchesChildKind(t *testing.T) {
	e := seedAll(t, sim.DefaultProfile())
	p := sim.DefaultProfile()
	p.ReactionsDropped = true
	e.srv.SetProfile(p)
	gt := e.gt["sim-chat-core"]
	col, err := e.prov.Collect(context.Background(), gt, recipe("sim-chat-core"), e.store)
	if err != nil {
		t.Fatal(err)
	}
	lim := func(kind string) []reconcile.Limitation {
		return []reconcile.Limitation{{ID: "KL-TEST", Provider: "sim", Rule: "COMP-004", Kind: kind, Reason: "reactions not exported", Source: "test"}}
	}
	res := reconcile.Reconcile(gt, col, reconcile.Options{Limitations: lim("chat.reaction")})
	if res.Stats.FindingsByRule["COMP-004"] == 0 {
		t.Fatal("expected COMP-004 findings (reclassified, never dropped)")
	}
	for _, f := range res.Findings {
		if f.Rule == "COMP-004" && f.Class != reconcile.Expected {
			t.Errorf("child-kind limitation did not cover %s/%s", f.Key, f.ChildKey)
		}
	}
	if res.Verdict == reconcile.Fail {
		t.Errorf("verdict FAIL although all findings are documented limitations: %v", res.Stats.FindingsByRule)
	}
	res = reconcile.Reconcile(gt, col, reconcile.Options{Limitations: lim("chat.message")})
	if res.Verdict != reconcile.Fail {
		t.Errorf("limitation for the parent kind must not cover child findings; verdict %s", res.Verdict)
	}
}
