package limits

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/gmail"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/m365"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/slack"
)

// simName is the simulated provider's name (sim.Provider.Name).
const simName = "sim"

// maxCapItems keeps one probe container within the fixture caps generator's bound (cap+1 items).
const maxCapItems = 9999

// Caps returns every registry entry of type cap (PRD F-FIX-04, FR-FIX-05), sorted by ID: the
// documented count caps of each provider (declared next to its catalogue) and the simulator's own
// silent cap. A cap says what a probe collection must return (model.CountCap.ExpectedCount) and
// which fixture probes it; a listing cap also generates a limitation for the items beyond it
// (CapLimitation, rule set rs-1.4.0 and later).
func Caps() []model.CountCap {
	var out []model.CountCap
	out = append(out, gmail.Caps()...)
	out = append(out, m365.Caps()...)
	out = append(out, slack.Caps()...)
	out = append(out, sim.Caps()...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// CapByID returns the registry cap called id.
func CapByID(id string) (model.CountCap, bool) {
	for _, c := range Caps() {
		if c.ID == id {
			return c, true
		}
	}
	return model.CountCap{}, false
}

func catalogues() map[string]model.Catalogue {
	cats := map[string]model.Catalogue{simName: sim.Catalogue()}
	for _, p := range Providers() {
		cats[p.Name] = p.Catalogue
	}
	return cats
}

// checkCaps validates cap entries: a unique ID (also among limitation IDs) starting with the
// provider's name; a provider with a catalogue declaring the kind and the container kind; a
// number a probe can cross; a known behaviour; an API, a description and a probe under
// fixtures/probes/<provider>/; and a source: the provider's https documentation with an access
// date, or for the simulator, a repository path.
func checkCaps(caps []model.CountCap, cats map[string]model.Catalogue, taken map[string]bool) error {
	var errs []error
	seen := map[string]bool{}
	for _, c := range caps {
		bad := func(format string, a ...any) {
			errs = append(errs, fmt.Errorf("cap %q: %s", c.ID, fmt.Sprintf(format, a...)))
		}
		if !idRE.MatchString(c.ID) || !strings.HasPrefix(c.ID, c.Provider+"-") {
			bad("ID must be lower-case words joined by '-', starting with %q", c.Provider+"-")
		}
		if seen[c.ID] || taken[c.ID] {
			bad("duplicate ID")
		}
		seen[c.ID] = true
		cat, ok := cats[c.Provider]
		switch {
		case !ok:
			bad("unknown provider %q", c.Provider)
		default:
			if _, ok := cat[c.Kind]; !ok {
				bad("kind %q is not in the %s catalogue", c.Kind, c.Provider)
			}
			if _, ok := cat[c.ContainerKind]; !ok {
				bad("container kind %q is not in the %s catalogue", c.ContainerKind, c.Provider)
			}
		}
		if c.Items < 1 || c.Items > maxCapItems {
			bad("items %d out of range [1,%d]", c.Items, maxCapItems)
		}
		if c.Behaviour != model.CapPage && c.Behaviour != model.CapListing {
			bad("behaviour %q is not %q or %q", c.Behaviour, model.CapPage, model.CapListing)
		}
		if strings.TrimSpace(c.API) == "" || strings.TrimSpace(c.Description) == "" {
			bad("no API or no description")
		}
		if want := "fixtures/probes/" + c.Provider + "/"; !strings.HasPrefix(c.Probe, want) || filepath.Ext(c.Probe) != ".yaml" || strings.Contains(c.Probe, "..") {
			bad("probe %q must be a .yaml file under %s", c.Probe, want)
		}
		// PRD FR-ENG-05: every entry says when the behaviour was first observed in a live tenant, or
		// that it was not (a simulator cap is specified by us, never observed in a tenant).
		if !validFirstObserved(c.FirstObserved) {
			bad("first-observed %q is not YYYY-MM-DD or %q (PRD FR-ENG-05)", c.FirstObserved, model.NotObserved)
		}
		if c.Provider == simName {
			if strings.Contains(c.Source, "://") || c.Source == "" || strings.Contains(c.Source, "..") {
				bad("a simulator cap's source must be the repository file that specifies it")
			}
			continue
		}
		if u, err := url.Parse(c.Source); err != nil || u.Scheme != "https" || u.Host == "" || strings.HasSuffix(u.Host, "evidencemesh.io") {
			bad("source %q must be the provider's https documentation", c.Source)
		}
		if _, err := time.Parse(time.DateOnly, c.AccessDate); err != nil {
			bad("access date %q is not YYYY-MM-DD", c.AccessDate)
		}
	}
	return errors.Join(errs...)
}

// CheckProbeSet checks every caps generator of a fixture set against the registry: the cap it
// names exists, belongs to the set's provider, and has the generator's kind, container kind and
// number of items. `emctl fixtures validate` runs it, so a probe cannot silently drift from the
// cap it claims to cross.
func CheckProbeSet(s *fixture.Set) error {
	var errs []error
	for _, g := range s.Spec.Generators {
		if g.Caps == nil {
			continue
		}
		c, ok := CapByID(g.Caps.Cap)
		bad := func(format string, a ...any) {
			errs = append(errs, fmt.Errorf("generator %q: %s", g.Key, fmt.Sprintf(format, a...)))
		}
		switch {
		case !ok:
			bad("caps.cap %q is not in the known-limitations registry %s", g.Caps.Cap, Version)
		case c.Provider != s.Metadata.Provider:
			bad("cap %q is a %s cap, the set is for %s", c.ID, c.Provider, s.Metadata.Provider)
		case c.Kind != g.Kind || c.ContainerKind != g.ContainerKind:
			bad("cap %q is for %s in %s, the generator makes %s in %s", c.ID, c.Kind, c.ContainerKind, g.Kind, g.ContainerKind)
		case c.Items != g.Caps.Items:
			bad("cap %q is %d items, the generator says %d", c.ID, c.Items, g.Caps.Items)
		}
	}
	return errors.Join(errs...)
}

// CapCoverage is one line of the probe coverage report (PRD FR-FIX-05: every registry entry of
// type cap has a probe fixture with item counts at cap-1, cap and cap+1).
type CapCoverage struct {
	Cap   string `json:"cap"`
	Probe string `json:"probe"`
	// Containers maps each probe container key to the number of items seeded into it.
	Containers map[string]int `json:"containers"`
	// Runnable is false when no collector of this build reaches the capped API (no Recipe).
	Runnable bool `json:"runnable"`
}

// Coverage loads and expands the probe fixture of every cap, with the repository root root, and
// reports which containers cross it. It fails unless every cap has a probe whose caps generator
// names it and holds containers of exactly Items-1, Items and Items+1 items.
func Coverage(root string) ([]CapCoverage, error) {
	var (
		out  []CapCoverage
		errs []error
	)
	cats := catalogues()
	for _, c := range Caps() {
		cov, err := coverageOf(root, c, cats[c.Provider])
		if err != nil {
			errs = append(errs, fmt.Errorf("cap %q: %w", c.ID, err))
			continue
		}
		out = append(out, cov)
	}
	return out, errors.Join(errs...)
}

func coverageOf(root string, c model.CountCap, cat model.Catalogue) (CapCoverage, error) {
	cov := CapCoverage{Cap: c.ID, Probe: c.Probe, Containers: map[string]int{}, Runnable: c.Recipe != ""}
	s, err := fixture.LoadFile(filepath.Join(root, filepath.FromSlash(c.Probe)))
	if err != nil {
		return cov, err
	}
	if s.Metadata.Provider != c.Provider {
		return cov, fmt.Errorf("probe %s is for provider %q", c.Probe, s.Metadata.Provider)
	}
	if err := CheckProbeSet(s); err != nil {
		return cov, err
	}
	var prefixes []string
	for _, g := range s.Spec.Generators {
		if g.Caps != nil && g.Caps.Cap == c.ID {
			prefixes = append(prefixes, g.Key+"-n")
		}
	}
	if len(prefixes) == 0 {
		return cov, fmt.Errorf("probe %s has no caps generator for this cap", c.Probe)
	}
	x, err := fixture.Expand(s, cat)
	if err != nil {
		return cov, err
	}
	inProbe := func(ck string) bool {
		return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(ck, p) })
	}
	for _, ct := range x.Containers {
		if inProbe(ct.Key) {
			cov.Containers[ct.Key] = 0
		}
	}
	for _, it := range x.Items {
		if inProbe(it.Container) && it.Parent == "" {
			cov.Containers[it.Container]++
		}
	}
	counts := map[int]bool{}
	for _, n := range cov.Containers {
		counts[n] = true
	}
	var missing []string
	for _, n := range []int{c.Items - 1, c.Items, c.Items + 1} {
		if !counts[n] {
			missing = append(missing, fmt.Sprint(n))
		}
	}
	if len(missing) > 0 {
		return cov, fmt.Errorf("probe %s has no container of %s items (it must cross the cap: cap-1, cap, cap+1)", c.Probe, strings.Join(missing, ", "))
	}
	return cov, nil
}
