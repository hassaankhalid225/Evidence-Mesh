package reconcile

import "testing"

// Rule set rs-1.8.0 (PlanBeforeSeed, ADR-0026) changes no rule and no verdict: it only requires a
// plan pre-registered before seeding. A run seeded without one is sealed under the newest rule set
// without the switch, so it never claims an order it cannot prove.
func TestSealingRuleSet(t *testing.T) {
	cur := CurrentRuleSet()
	if !cur.PlanBeforeSeed {
		t.Fatalf("current rule set %s has no PlanBeforeSeed", cur.ID)
	}
	if got := SealingRuleSet(true); got.ID != cur.ID {
		t.Errorf("pre-registered run sealed under %s, want %s", got.ID, cur.ID)
	}
	legacy := SealingRuleSet(false)
	if legacy.PlanBeforeSeed || legacy.ID == cur.ID {
		t.Fatalf("legacy run sealed under %s (PlanBeforeSeed %v)", legacy.ID, legacy.PlanBeforeSeed)
	}
	// The legacy rule set is the newest one without the switch, and the two differ in nothing
	// else: same catalogue, same verdicts, same behaviour switches.
	after := false
	for _, rs := range ReleasedRuleSets() { // oldest first
		if after && !rs.PlanBeforeSeed {
			t.Errorf("%s is newer than %s and has no PlanBeforeSeed", rs.ID, legacy.ID)
		}
		after = after || rs.ID == legacy.ID
	}
	a, b := cur, legacy
	a.ID, b.ID, a.Summary, b.Summary, a.PlanBeforeSeed = "", "", "", "", false
	if a.CatalogueSHA256 != b.CatalogueSHA256 || a.SeedCheck != b.SeedCheck || a.SettleWindow != b.SettleWindow ||
		a.StabilityReRead != b.StabilityReRead || a.FindingTrace != b.FindingTrace || a.ListingCaps != b.ListingCaps ||
		a.DualPath != b.DualPath || a.DeletedNotObservable != b.DeletedNotObservable || a.RunRecord != b.RunRecord {
		t.Errorf("%s differs from %s in more than PlanBeforeSeed", cur.ID, legacy.ID)
	}
}

// rs-1.8.0 keeps the run record of rs-1.7.0 (V22), and a legacy run, which can record it too, is
// sealed under rs-1.7.0.
func TestPlanBeforeSeedKeepsRunRecord(t *testing.T) {
	if cur := CurrentRuleSet(); cur.ID != "rs-1.8.0" || !cur.RunRecord || !cur.PlanBeforeSeed {
		t.Fatalf("current rule set %+v", cur)
	}
	if legacy := SealingRuleSet(false); legacy.ID != "rs-1.7.0" || !legacy.RunRecord {
		t.Fatalf("legacy rule set %s (RunRecord %v)", legacy.ID, legacy.RunRecord)
	}
}
