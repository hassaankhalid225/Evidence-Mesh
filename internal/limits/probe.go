package limits

import (
	"fmt"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// ProbeContainer is the count check of one probe container (PRD FR-FIX-05): how many items were
// seeded, how many the cap says a collection returns, how many it did return, and the
// reconciliation findings about the container.
type ProbeContainer struct {
	Container string `json:"container"`
	Seeded    int    `json:"seeded"`
	Expected  int    `json:"expected"`
	Collected int    `json:"collected"`
	// Findings counts the reconciliation findings about the container, by rule, whatever their
	// class (a COMP-001 classed expected is counted too).
	Findings map[string]int `json:"findings"`
	// Covered counts the COMP-001 findings about the container classed expected under the cap's
	// own limitation (CapLimitation; rule sets with listing caps, from rs-1.4.0).
	Covered int `json:"covered"`
	// AsDocumented: the collection returned exactly Expected items, and the items it did not
	// return are exactly the COMP-001 findings, with no other finding about the container. Under
	// a rule set with listing caps, each of those COMP-001 findings must also be classed
	// expected under the cap (Covered), which proves that the items not returned are the ones
	// beyond the cap, not others.
	AsDocumented bool   `json:"asDocumented"`
	Outcome      string `json:"outcome"`
}

// ProbeResult is the outcome of one cap probe run.
type ProbeResult struct {
	Cap        string             `json:"cap"`
	Items      int                `json:"items"`
	Behaviour  model.CapBehaviour `json:"behaviour"`
	Verdict    reconcile.Verdict  `json:"verdict"` // the reconciliation verdict of the whole probe set
	Containers []ProbeContainer   `json:"containers"`
	// AsDocumented is true when every probe container is.
	AsDocumented bool `json:"asDocumented"`
}

// ProbeContainers returns the keys of the containers that the caps generators of s create for
// the cap capID, in the order the generators create them.
func ProbeContainers(s *fixture.Set, capID string) []string {
	var out []string
	for _, g := range s.Spec.Generators {
		if g.Caps == nil || g.Caps.Cap != capID {
			continue
		}
		for _, off := range g.Caps.Offsets {
			out = append(out, fmt.Sprintf("%s-n%d", g.Key, g.Caps.Items+off))
		}
	}
	return out
}

// EvaluateProbe is the deterministic count check of a cap probe: for each probe container of s
// it compares the number of top-level items the collection returned with c.ExpectedCount of the
// number seeded (ground truth items expected present), and checks that every item not returned
// is a COMP-001 finding of the reconciliation res. It is a pure function of its inputs; it
// changes no finding and no verdict.
//
// Expected findings: when res was computed under a rule set with listing caps (rs-1.4.0 and
// later) and c is a listing cap, res must have been reconciled with the cap's own limitation
// (CapLimitation), and every item not returned must be a COMP-001 finding classed expected under
// it: the crossed cap then gives a PASS run whose finding is listed, not dropped
// (docs/methodology/METHODOLOGY.md §3c). An item missing before the cap is not covered, so the
// container is not as documented and the run is FAIL. Under an earlier rule set a crossed
// listing cap stays a COMP-001 FAIL and the count alone decides.
func EvaluateProbe(c model.CountCap, s *fixture.Set, gt *provider.GroundTruth, col *provider.Collection, res *reconcile.Result) ProbeResult {
	out := ProbeResult{Cap: c.ID, Items: c.Items, Behaviour: c.Behaviour, Verdict: res.Verdict, AsDocumented: true}
	rs, err := reconcile.LookupRuleSet(res.RuleSet)
	capAware := err == nil && rs.ListingCaps && c.Behaviour == model.CapListing
	for _, ck := range ProbeContainers(s, c.ID) {
		pc := ProbeContainer{Container: ck, Findings: map[string]int{}}
		for _, it := range gt.Items {
			if it.Container == ck && it.Parent == "" && !it.Deleted {
				pc.Seeded++
			}
		}
		for _, it := range col.Items {
			if it.Container == ck && it.Parent == "" {
				pc.Collected++
			}
		}
		for _, f := range res.Findings {
			if f.Container == ck {
				pc.Findings[f.Rule]++
				if f.Rule == "COMP-001" && f.Class == reconcile.Expected && f.Limitation == c.ID {
					pc.Covered++
				}
			}
		}
		pc.Expected = c.ExpectedCount(pc.Seeded)
		others := 0
		for r, n := range pc.Findings {
			if r != "COMP-001" {
				others += n
			}
		}
		pc.AsDocumented = pc.Collected == pc.Expected && pc.Findings["COMP-001"] == pc.Seeded-pc.Expected && others == 0 &&
			(!capAware || pc.Covered == pc.Seeded-pc.Expected)
		pc.Outcome = probeOutcome(c, pc)
		out.AsDocumented = out.AsDocumented && pc.AsDocumented
		out.Containers = append(out.Containers, pc)
	}
	if len(out.Containers) == 0 {
		out.AsDocumented = false
	}
	return out
}

func probeOutcome(c model.CountCap, pc ProbeContainer) string {
	missing := pc.Seeded - pc.Collected
	switch {
	case pc.AsDocumented && missing == 0:
		return fmt.Sprintf("as documented: all %d returned", pc.Seeded)
	case pc.AsDocumented && pc.Covered > 0:
		return fmt.Sprintf("as documented: %d of %d returned, %d not returned (COMP-001 classed expected), the %s cap of %d", pc.Collected, pc.Seeded, missing, c.Behaviour, c.Items)
	case pc.AsDocumented:
		return fmt.Sprintf("as documented: %d of %d returned, %d not returned (COMP-001), the %s cap of %d", pc.Collected, pc.Seeded, missing, c.Behaviour, c.Items)
	case pc.Collected > pc.Expected:
		return fmt.Sprintf("differs: %d returned, the registry documents at most %d (cap not observed)", pc.Collected, pc.Expected)
	case pc.Collected < pc.Expected:
		return fmt.Sprintf("differs: %d returned, %d expected: %d missing below the documented cap", pc.Collected, pc.Expected, pc.Expected-pc.Collected)
	case len(pc.Findings) == 1 && pc.Findings["COMP-001"] == missing: // only the cap coverage is wrong
		return fmt.Sprintf("differs: count as expected, but %d of the %d items not returned are not beyond the documented cap",
			pc.Seeded-pc.Expected-pc.Covered, pc.Seeded-pc.Expected)
	default:
		return fmt.Sprintf("differs: count as expected, but findings %s", formatRules(pc.Findings))
	}
}

func formatRules(m map[string]int) string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	parts := make([]string, 0, len(ks))
	for _, k := range ks {
		parts = append(parts, fmt.Sprintf("%s×%d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}
