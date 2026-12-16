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
		// Not a provider regression: seeded data lost from the tenant after seeding. Seed
		// verification must catch it and the run must be SEED_INCOMPLETE, never PASS or FAIL.
		mk("seed-item-lost", func(p *Profile) { p.LostItemsPerContainer = 1 }),
	}
	out := make(map[string]Profile, len(ps))
	for _, p := range ps {
		out[p.Name] = p
	}
	return out
}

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
