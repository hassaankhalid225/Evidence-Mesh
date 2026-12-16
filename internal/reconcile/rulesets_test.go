package reconcile

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
)

// The registry is append-only and ordered; its last entry is the rule set new packs are sealed
// with. When this fails after a rule-set change, follow EVIDENCE_PACK_SPEC.md §10 ("Adding a rule
// set").
func TestRuleSetRegistry(t *testing.T) {
	ids := ReleasedRuleSetIDs()
	if len(ids) < 3 || ids[0] != "rs-1.0.0" || ids[1] != "rs-1.1.0" || ids[2] != "rs-1.2.0" {
		t.Fatalf("released rule sets %v: rs-1.0.0, rs-1.1.0 and rs-1.2.0 were released and must stay first", ids)
	}
	if ids[len(ids)-1] != RuleSetVersion {
		t.Fatalf("RuleSetVersion %s is not the last released rule set %v: append it to the registry in rulesets.go", RuleSetVersion, ids)
	}
	if CurrentRuleSet().ID != RuleSetVersion {
		t.Fatalf("current rule set %s, want %s", CurrentRuleSet().ID, RuleSetVersion)
	}
	var prev [3]int
	for i, rs := range ReleasedRuleSets() {
		v, ok := parseRuleSetID(rs.ID)
		if !ok {
			t.Fatalf("rule set ID %q is not rs-MAJOR.MINOR.PATCH", rs.ID)
		}
		if i > 0 && compareVersions(v, prev) <= 0 {
			t.Errorf("rule set %s does not follow %s: the registry is in increasing version order", rs.ID, ids[i-1])
		}
		prev = v
		got, err := rs.ComputeCatalogueSHA256()
		if err != nil || got != rs.CatalogueSHA256 {
			t.Errorf("%s: catalogue hashes to %s (%v), frozen %s: a released catalogue must never change; "+
				"freeze the old rules for the older entries and add a new rule set", rs.ID, got, err, rs.CatalogueSHA256)
		}
		if len(rs.Rules()) == 0 || rs.Summary == "" || len(rs.Verdicts()) == 0 {
			t.Errorf("%s: empty catalogue, summary or verdicts", rs.ID)
		}
		for _, v := range rs.Verdicts() {
			if !slices.Contains(Verdicts, v) {
				t.Errorf("%s gives unknown verdict %s", rs.ID, v)
			}
		}
		if rs.SeedCheck != rs.Gives(SeedIncomplete) {
			t.Errorf("%s: SeedCheck %v but gives SEED_INCOMPLETE %v", rs.ID, rs.SeedCheck, rs.Gives(SeedIncomplete))
		}
	}
	// The current rule set gives every verdict this build knows, and its catalogue is Rules().
	cur := CurrentRuleSet()
	for _, v := range Verdicts {
		if !cur.Gives(v) {
			t.Errorf("current rule set %s does not give %s", cur.ID, v)
		}
	}
	if !reflect.DeepEqual(cur.Rules(), Rules()) {
		t.Error("the current rule set's catalogue is not Rules()")
	}
}

// The frozen semantics of the two released rule sets, as their engines applied them.
func TestReleasedRuleSetSemantics(t *testing.T) {
	r0, err := LookupRuleSet("rs-1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	r1, err := LookupRuleSet("rs-1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if r0.SeedCheck || r0.Gives(SeedIncomplete) {
		t.Error("rs-1.0.0 had no seed verification and no SEED_INCOMPLETE verdict")
	}
	if !r1.SeedCheck || !r1.Gives(SeedIncomplete) {
		t.Error("rs-1.1.0 added seed verification and SEED_INCOMPLETE")
	}
	if r0.SettleWindow || r0.StabilityReRead || r1.SettleWindow || r1.StabilityReRead {
		t.Error("the settle window and the stability re-read arrived with rs-1.2.0")
	}
	r2, err := LookupRuleSet("rs-1.2.0")
	if err != nil || !r2.SeedCheck || !r2.SettleWindow || !r2.StabilityReRead || r2.CatalogueSHA256 != r1.CatalogueSHA256 {
		t.Errorf("rs-1.2.0: %+v %v", r2, err)
	}
	// The value recorded in plan.ruleCatalogueHash by the builds that sealed rs-1.0.0 packs.
	const sealed = "36431f61edcd9ad511b896fa8ad06652af0da68e29ed58615a94cdc7b03f226d"
	if r0.CatalogueSHA256 != sealed || r1.CatalogueSHA256 != sealed {
		t.Errorf("catalogue hashes %s / %s, want %s for both", r0.CatalogueSHA256, r1.CatalogueSHA256, sealed)
	}
	// Copies: a caller cannot change a released rule set.
	rs := r0.Rules()
	rs[0].Severity = Info
	vs := r0.Verdicts()
	vs[0] = SeedIncomplete
	if again, _ := LookupRuleSet("rs-1.0.0"); again.Rules()[0].Severity == Info || again.Verdicts()[0] == SeedIncomplete {
		t.Error("a released rule set was modified through a returned slice")
	}
}

func TestLookupUnknownRuleSet(t *testing.T) {
	latest, _ := parseRuleSetID(RuleSetVersion)
	next := func(i int) string { // the next MAJOR, MINOR or PATCH version after the current one
		v := latest
		v[i]++
		for j := i + 1; j < len(v); j++ {
			v[j] = 0
		}
		return "rs-" + strconv.Itoa(v[0]) + "." + strconv.Itoa(v[1]) + "." + strconv.Itoa(v[2])
	}
	cases := []struct {
		id    string
		newer bool
	}{
		{next(0), true}, {next(1), true}, {next(2), true}, {"rs-99.0.0", true},
		{"rs-0.9.0", false}, {"rs-1.0.5", false}, {"rs-1.1", false}, {"rs-01.2.0", false},
		{"rs-1.2.0-beta", false}, {"RS-1.2.0", false}, {"", false}, {"rs-+1.2.0", false},
	}
	for _, tc := range cases {
		_, err := LookupRuleSet(tc.id)
		var ue *UnknownRuleSetError
		if !errors.As(err, &ue) {
			t.Errorf("%q: error %v, want *UnknownRuleSetError", tc.id, err)
			continue
		}
		if ue.Newer != tc.newer {
			t.Errorf("%q: newer %v, want %v", tc.id, ue.Newer, tc.newer)
		}
		msg := err.Error()
		if !strings.Contains(msg, "\""+tc.id+"\"") || !strings.Contains(msg, RuleSetVersion) {
			t.Errorf("%q: message does not name the rule set and the known ones: %s", tc.id, msg)
		}
		if tc.newer != strings.Contains(msg, "newer than this verifier") {
			t.Errorf("%q: message %q", tc.id, msg)
		}
	}
}

// The same inputs give different, frozen results under rs-1.0.0 and rs-1.1.0 exactly where their
// semantics differ (seed verification), and identical findings otherwise.
func TestReconcileUnderOlderRuleSet(t *testing.T) {
	r0, _ := LookupRuleSet("rs-1.0.0")
	r1, _ := LookupRuleSet("rs-1.1.0")
	gt := groundTruth()
	col := collectionFor(gt)
	col.SeedReadBack = readBackFor(gt)
	readOf(col.SeedReadBack, "m1").Found = false
	readOf(col.SeedReadBack, "m1").Status = 404
	drop(col, gtItem(t, gt, "m1").ProviderID)
	opts := Options{SeedVerification: true}

	old := ReconcileUnder(r0, gt, col, opts)
	if old.RuleSet != "rs-1.0.0" || old.SeedCheck != nil || old.Verdict != Fail {
		t.Fatalf("rs-1.0.0: rule set %s, seed check %v, verdict %s; want rs-1.0.0, none, FAIL", old.RuleSet, old.SeedCheck, old.Verdict)
	}
	cur := ReconcileUnder(r1, gt, col, opts)
	if cur.RuleSet != "rs-1.1.0" || cur.SeedCheck == nil || cur.Verdict != SeedIncomplete {
		t.Fatalf("rs-1.1.0: rule set %s, verdict %s; want rs-1.1.0, SEED_INCOMPLETE", cur.RuleSet, cur.Verdict)
	}
	if !reflect.DeepEqual(old.Findings, cur.Findings) || !reflect.DeepEqual(old.Stats, cur.Stats) {
		t.Error("the 20 rules are the same in both rule sets, but the findings differ")
	}
	// Deterministic: the same rule set and inputs give byte-identical canonical results.
	a, _ := canon.Marshal(ReconcileUnder(r0, gt, col, opts))
	b, _ := canon.Marshal(ReconcileUnder(r0, gt, col, opts))
	if string(a) != string(b) {
		t.Error("rs-1.0.0 recomputation is not deterministic")
	}
	if c, _ := canon.Marshal(Reconcile(gt, col, opts)); string(c) == string(a) {
		t.Error("Reconcile must use the current rule set, not rs-1.0.0")
	}
}

// A rule that a later catalogue adds cannot fire under a rule set that does not have it.
func TestRuleOutsideTheRuleSetDoesNotFire(t *testing.T) {
	narrow := RuleSet{ID: "rs-test", catalogue: rules[:1]}
	e := &engine{rs: narrow}
	e.add(Finding{Rule: rules[0].ID})
	e.add(Finding{Rule: rules[1].ID})
	if len(e.findings) != 1 || e.findings[0].Rule != rules[0].ID {
		t.Errorf("findings %v, want only %s", e.findings, rules[0].ID)
	}
}
