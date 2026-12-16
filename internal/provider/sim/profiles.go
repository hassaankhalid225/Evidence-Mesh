package sim

import (
	"sort"
	"time"
)

// NamedProfiles returns the baseline plus one profile per simulated provider regression, and
// "seed-item-lost" (tenant-side loss of seeded data). They are used by `emctl demo --drift <name>`
// and mirror internal/e2e/provider_change_test.go.
func NamedProfiles() map[string]Profile {
	mk := func(name string, f func(*Profile)) Profile {
		p := DefaultProfile()
		p.Name = name
		f(&p)
		return p
	}
	ps := []Profile{
		DefaultProfile(),
		mk("edit-flag-removed", func(p *Profile) { p.ExposeEditFlag = false }),
		mk("edit-history-removed", func(p *Profile) { p.ExposeHistory = false }),
		mk("reactions-dropped", func(p *Profile) { p.ReactionsDropped = true }),
		mk("deleted-hidden", func(p *Profile) { p.DeletedVisible = false }),
		mk("page-off-by-one", func(p *Profile) { p.DropLastOfFullPage = true }),
		mk("body-truncated", func(p *Profile) { p.BodyTruncateAt = 20 }),
		mk("timezone-shift", func(p *Profile) { p.TimezoneShiftHours = 1 }),
		mk("second-precision", func(p *Profile) { p.TimePrecision = time.Second }),
		mk("page-size-capped", func(p *Profile) { p.MaxPageSize = 5 }),
		// A silent cap: every listing stops after SilentCapItems items without saying so. The
		// registry documents it (Caps, sim-chat-listing-cap); its probe fixture
		// fixtures/probes/sim/sim-chat-listing-cap.yaml crosses it.
		mk(SilentCapProfile, func(p *Profile) { p.SilentListingCap = SilentCapItems }),
		// Not a provider regression: seeded data lost from the tenant after seeding. Seed
		// verification must catch it and the run must be SEED_INCOMPLETE, never PASS or FAIL.
		mk("seed-item-lost", func(p *Profile) { p.LostItemsPerContainer = 1 }),
		// Seeded data lost from the tenant after the seed read-back, while collecting. The stability
		// re-read (FR-SEED-05) must label it tenant-instability-suspected (SEED_INCOMPLETE), never
		// FAIL.
		mk("seed-item-lost-during-collection", func(p *Profile) { p.LostAtFirstListing = 1 }),
		// Eventual consistency: new items readable only some time after they were written. Inside
		// the simulator's settle window (SeedSettle) the read-back waits and the run is scored as
		// usual; beyond it the run is SEED_INCOMPLETE.
		mk("visibility-lag-within-settle", func(p *Profile) { p.VisibilityDelay = time.Second }),
		mk("visibility-lag-beyond-settle", func(p *Profile) { p.VisibilityDelay = time.Hour }),
		// One official path silently loses an item the other returns (dual-path runs, ADR-0017):
		// the export path omits the newest item of every container; the listing is correct.
		mk(ExportDropsProfile, func(p *Profile) { p.ExportDropsNewest = true }),
		// Not a provider regression: the collection identity holds more than it declares (a write
		// scope). The run records a SCOPE_EXCESS warning (PRD FR-SEED-04); the verdict is unchanged.
		mk("scope-excess", func(p *Profile) {
			p.ExtraScopes = map[string][]string{"collect": {ScopeItemsWrite, ScopeContainersWrite}}
		}),
	}
	out := make(map[string]Profile, len(ps))
	for _, p := range ps {
		out[p.Name] = p
	}
	return out
}

// ExportDropsProfile is the profile under which the export path drops an item the listing returns.
const ExportDropsProfile = "export-drops-item"

// ProfileNames returns the sorted profile names.
func ProfileNames() []string {
	m := NamedProfiles()
	out := make([]string, 0, len(m))
	for n := range m {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
