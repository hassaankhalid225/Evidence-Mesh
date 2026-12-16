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
	// Findings counts the reconciliation findings about the container, by rule.
	Findings map[string]int `json:"findings"`
	// AsDocumented: the collection returned exactly Expected items, and the items it did not
	// return are exactly the COMP-001 findings, with no other finding about the container.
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
// changes no finding and no verdict (a crossed listing cap stays a COMP-001 FAIL under the
// rule set; see docs/methodology/METHODOLOGY.md).
func EvaluateProbe(c model.CountCap, s *fixture.Set, gt *provider.GroundTruth, col *provider.Collection, res *reconcile.Result) ProbeResult {
	out := ProbeResult{Cap: c.ID, Items: c.Items, Behaviour: c.Behaviour, Verdict: res.Verdict, AsDocumented: true}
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
			}
		}
		pc.Expected = c.ExpectedCount(pc.Seeded)
		others := 0
		for r, n := range pc.Findings {
			if r != "COMP-001" {
				others += n
			}
		}
		pc.AsDocumented = pc.Collected == pc.Expected && pc.Findings["COMP-001"] == pc.Seeded-pc.Expected && others == 0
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
	case pc.AsDocumented:
		return fmt.Sprintf("as documented: %d of %d returned, %d not returned (COMP-001), the %s cap of %d", pc.Collected, pc.Seeded, missing, c.Behaviour, c.Items)
	case pc.Collected > pc.Expected:
		return fmt.Sprintf("differs: %d returned, the registry documents at most %d (cap not observed)", pc.Collected, pc.Expected)
	case pc.Collected < pc.Expected:
		return fmt.Sprintf("differs: %d returned, %d expected: %d missing below the documented cap", pc.Collected, pc.Expected, pc.Expected-pc.Collected)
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
