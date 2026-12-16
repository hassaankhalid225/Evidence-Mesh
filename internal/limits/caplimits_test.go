package limits

import (
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// PRD FR-ENG-04: a listing cap generates a COMP-001 limitation for the items beyond it, with its
// source and access date; a page cap generates none.
func TestCapLimitation(t *testing.T) {
	for _, c := range Caps() {
		l, ok := CapLimitation(c)
		if ok != (c.Behaviour == model.CapListing) {
			t.Errorf("%s (%s): generated %v", c.ID, c.Behaviour, ok)
			continue
		}
		if !ok {
			continue
		}
		if l.ID != c.ID || l.Provider != c.Provider || l.Rule != "COMP-001" || l.Kind != c.Kind || l.Field != "" ||
			l.BeyondListingPosition != c.Items || l.Source != c.Source || l.AccessDate != c.AccessDate ||
			!strings.Contains(l.Reason, c.Description) || !strings.Contains(l.Reason, c.API) {
			t.Errorf("%s: limitation %+v", c.ID, l)
		}
		if _, ok := reconcile.CurrentRuleSet().Rule(l.Rule); !ok {
			t.Errorf("%s: rule %s not in the current rule set", c.ID, l.Rule)
		}
	}
	// The M365 delta cap is the PRD's example: a listing cap with a cited source and access date.
	c, _ := CapByID("m365-mail-delta-filter")
	if l, ok := CapLimitation(c); !ok || l.BeyondListingPosition != 5000 || !strings.HasPrefix(l.Cite(), "https://") || l.AccessDate == "" {
		t.Errorf("m365 delta cap: %+v", l)
	}
}

func TestCapLimitations(t *testing.T) {
	chat := &provider.GroundTruth{Provider: "sim", Items: []model.Item{{Key: "a", Kind: "chat.message"}}}
	mail := &provider.GroundTruth{Provider: "sim", Items: []model.Item{{Key: "a", Kind: "mail.message"}}}
	m365 := &provider.GroundTruth{Provider: "m365", Items: []model.Item{{Key: "a", Kind: "mail.message"}}}
	gmail := &provider.GroundTruth{Provider: "gmail", Items: []model.Item{{Key: "a", Kind: "mail.message"}}}
	for _, tc := range []struct {
		name    string
		gt      *provider.GroundTruth
		method  string
		profile string
		want    []string
	}{
		{"simulator under the cap's profile", chat, "list", sim.SilentCapProfile, []string{sim.SilentCapID}},
		{"simulator baseline has no cap", chat, "list", "baseline", nil},
		{"simulator under another profile", chat, "list", "seed-item-lost", nil},
		{"kind not in the ground truth", mail, "list", sim.SilentCapProfile, nil},
		{"another collection method", chat, "history", sim.SilentCapProfile, nil},
		// M365's listing caps (delta $filter, $search) have no collector yet: no run sends their
		// request, so no plan registers them; its page cap ($top) never generates one.
		{"m365 list", m365, "list", "", nil},
		{"gmail page cap only", gmail, "list", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, l := range CapLimitations(tc.gt, tc.method, tc.profile) {
				got = append(got, l.ID)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("limitations %v, want %v", got, tc.want)
			}
		})
	}
	// Every simulator cap names the profile under which it exists.
	for _, c := range Caps() {
		if c.Provider == simName && sim.CapProfiles()[c.ID] == "" {
			t.Errorf("simulator cap %s has no profile", c.ID)
		}
	}
}

// Under a rule set with listing caps the probe also requires every item not returned to be
// classed expected under the cap: the right count with the wrong item missing is drift.
func TestEvaluateProbeWithListingCaps(t *testing.T) {
	listing := model.CountCap{ID: "sim-chat-listing-cap", Items: 5, Behaviour: model.CapListing}
	sizes := []int{4, 5, 6}
	cover := func(res *reconcile.Result) {
		for i := range res.Findings {
			res.Findings[i].Class, res.Findings[i].Limitation = reconcile.Expected, listing.ID
		}
		res.Verdict = reconcile.Pass
	}
	for _, tc := range []struct {
		name    string
		ruleSet string
		covered bool
		want    bool
	}{
		{"rs-1.4.0, covered", "rs-1.4.0", true, true},
		{"rs-1.4.0, not covered", "rs-1.4.0", false, false},
		{"rs-1.3.0, count alone", "rs-1.3.0", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, gt, col, res := probeInputs(sizes, []int{4, 5, 5})
			res.RuleSet = tc.ruleSet
			if tc.covered {
				cover(res)
			}
			r := EvaluateProbe(listing, s, gt, col, res)
			n6 := r.Containers[2]
			if n6.AsDocumented != tc.want || r.AsDocumented != tc.want {
				t.Errorf("as documented %v, want %v: %+v", n6.AsDocumented, tc.want, n6)
			}
			if tc.covered && (n6.Covered != 1 || !strings.Contains(n6.Outcome, "classed expected")) {
				t.Errorf("cap+1: %+v", n6)
			}
			if !tc.covered && tc.ruleSet == "rs-1.4.0" && !strings.Contains(n6.Outcome, "not beyond the documented cap") {
				t.Errorf("outcome %q", n6.Outcome)
			}
		})
	}
}
