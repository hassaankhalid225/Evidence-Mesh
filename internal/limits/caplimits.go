package limits

import (
	"fmt"
	"sort"

	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// CapLimitation returns the known limitation that a registry cap of behaviour listing generates
// (PRD FR-ENG-04): rule COMP-001 for the cap's kind, covering only the items beyond the cap
// (BeyondListingPosition = Items), with the cap's source and access date. Under rule set rs-1.4.0
// and later the engine classes the COMP-001 finding of such an item as expected; an item missing
// before the cap stays a finding. The cap's API and first-observed date become the limitation's
// apiPath and firstObserved (PRD FR-ENG-05). A page cap generates none (ok=false): a capped page is followed
// by a continuation, so every item must still be returned.
func CapLimitation(c model.CountCap) (reconcile.Limitation, bool) {
	if c.Behaviour != model.CapListing || c.Items < 1 {
		return reconcile.Limitation{}, false
	}
	return reconcile.Limitation{
		ID: c.ID, Provider: c.Provider, Rule: "COMP-001", Kind: c.Kind,
		Reason: fmt.Sprintf("Documented listing cap of %d items per %s listing (%s): %s", c.Items, c.ContainerKind, c.API, c.Description),
		Source: c.Source, AccessDate: c.AccessDate, BeyondListingPosition: c.Items,
		APIPath: c.API, FirstObserved: c.FirstObserved,
	}, true
}

// CapLimitations returns the limitations a plan registers for a collection of the ground truth gt
// by the recipe method method: one (CapLimitation) per registry cap of behaviour listing whose
// provider is gt's, whose kind is an item kind of gt, and whose collection method (Recipe) is
// method. A cap no collector of this build reaches (Recipe "") generates none: no run sends its
// request. A simulator cap exists only under its behaviour profile (sim.CapProfiles), so it is
// registered only when simProfile names that profile. Sorted by ID; nil when none applies.
func CapLimitations(gt *provider.GroundTruth, method, simProfile string) []reconcile.Limitation {
	kinds := map[string]bool{}
	for _, it := range gt.Items {
		kinds[it.Kind] = true
		for _, ch := range it.Children {
			kinds[ch.Kind] = true
		}
	}
	profiles := sim.CapProfiles()
	var out []reconcile.Limitation
	for _, c := range Caps() {
		if c.Provider != gt.Provider || c.Recipe == "" || c.Recipe != method || !kinds[c.Kind] {
			continue
		}
		if c.Provider == simName && profiles[c.ID] != simProfile {
			continue
		}
		if l, ok := CapLimitation(c); ok {
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
