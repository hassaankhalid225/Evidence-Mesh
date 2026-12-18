package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/campaign"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/limits"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

const probeUsage = `usage: emctl probe caps [--coverage] [--provider sim] [--drift PROFILE] [--root DIR] [--json]

Silent-cap probes (PRD F-FIX-04, FR-FIX-05). Every registry entry of type cap names a probe
fixture that seeds cap-1, cap and cap+1 items into separate containers.
  --coverage   check that every cap has a probe crossing it and print the coverage report
  --provider   run the probes of this provider; only "sim" runs offline (default sim)
  --drift      simulated behaviour after seeding (default ` + sim.SilentCapProfile + `, the profile whose
               cap the registry documents; see emctl profiles)
The exit status is 1 when a probe container does not return the count the registry documents.`

// probeReport is what `emctl probe caps` prints with --json. It holds no time, ID or path that
// changes between runs, so two runs of the same registry, fixtures and profile are byte-identical.
type probeReport struct {
	Registry string               `json:"registry"`
	Provider string               `json:"provider,omitempty"`
	Drift    string               `json:"drift,omitempty"`
	Coverage []limits.CapCoverage `json:"coverage,omitempty"`
	Probes   []limits.ProbeResult `json:"probes,omitempty"`
}

func cmdProbe(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) < 1 || args[0] != "caps" {
		fmt.Fprintln(stderr, probeUsage)
		return errUsage
	}
	fs := flag.NewFlagSet("probe caps", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, probeUsage) }
	coverage := fs.Bool("coverage", false, "check probe coverage of every registry cap and print the report")
	prov := fs.String("provider", "sim", "provider whose cap probes to run (only sim runs offline)")
	driftName := fs.String("drift", sim.SilentCapProfile, "simulated provider behaviour after seeding")
	root := fs.String("root", ".", "repository root (probe fixture paths in the registry are relative to it)")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, probeUsage)
		return errUsage
	}
	if err := limits.Check(); err != nil {
		return fmt.Errorf("the registry does not pass its checks:\n%w", err)
	}
	rep := probeReport{Registry: limits.Version}
	if *coverage {
		cov, err := limits.Coverage(*root)
		if err != nil {
			return fmt.Errorf("probe coverage incomplete (PRD FR-FIX-05):\n%w", err)
		}
		rep.Coverage = cov
		return printProbeReport(stdout, rep, *asJSON)
	}
	if *prov != "sim" {
		return fmt.Errorf("the %s cap probes need a live test tenant: run their fixture sets (see emctl limitations) through the %s connector at the page size the registry gives", *prov, *prov)
	}
	profile, ok := sim.NamedProfiles()[*driftName]
	if !ok {
		return fmt.Errorf("unknown --drift %q (have %s)", *driftName, strings.Join(sim.ProfileNames(), ", "))
	}
	rep.Provider, rep.Drift = *prov, *driftName
	failed := false
	for _, c := range limits.Caps() {
		if c.Provider != *prov {
			continue
		}
		res, err := runSimCapProbe(ctx, *root, c, profile)
		if err != nil {
			return fmt.Errorf("probe %s: %w", c.ID, err)
		}
		failed = failed || !res.AsDocumented
		rep.Probes = append(rep.Probes, res)
	}
	if err := printProbeReport(stdout, rep, *asJSON); err != nil {
		return err
	}
	if failed {
		return errors.New("a probe did not return the count the registry documents (drift detected)")
	}
	return nil
}

func printProbeReport(w io.Writer, rep probeReport, asJSON bool) error {
	if asJSON {
		e := json.NewEncoder(w)
		e.SetIndent("", "  ")
		return e.Encode(rep)
	}
	for _, c := range rep.Coverage {
		run := "a collector of this build reaches it"
		if !c.Runnable {
			run = "defined, no collector yet"
		}
		var parts []string
		keys := slices.Sorted(maps.Keys(c.Containers))
		sort.SliceStable(keys, func(i, j int) bool { return c.Containers[keys[i]] < c.Containers[keys[j]] })
		for _, ck := range keys {
			parts = append(parts, fmt.Sprintf("%s=%d", ck, c.Containers[ck]))
		}
		fmt.Fprintf(w, "covered  %-32s %-58s %s (%s)\n", c.Cap, c.Probe, strings.Join(parts, " "), run)
	}
	for _, p := range rep.Probes {
		fmt.Fprintf(w, "probe    %s (%s cap of %d; simulated behaviour %s): run verdict %s\n", p.Cap, p.Behaviour, p.Items, rep.Drift, p.Verdict)
		for _, c := range p.Containers {
			fmt.Fprintf(w, "  %-12s seeded %5d  expected %5d  collected %5d  %s\n", c.Container, c.Seeded, c.Expected, c.Collected, c.Outcome)
		}
	}
	return nil
}

// runSimCapProbe seeds the cap's probe fixture into a fresh simulated tenant under the baseline
// behaviour, switches to profile, collects at the probe page size (model.CountCap.ProbePageSize,
// else the demo recipe's) and reconciles with the cap's own limitation (limits.CapLimitation; a
// listing cap only), then applies the count check. The limitation is the registry's claim under
// test, so it is applied whatever the profile: with the cap absent or moved, the count check
// reports the difference.
func runSimCapProbe(ctx context.Context, root string, c model.CountCap, profile sim.Profile) (limits.ProbeResult, error) {
	s, err := fixture.LoadFile(filepath.Join(root, filepath.FromSlash(c.Probe)))
	if err != nil {
		return limits.ProbeResult{}, err
	}
	if err := limits.CheckProbeSet(s); err != nil {
		return limits.ProbeResult{}, err
	}
	env, err := startSim("probe-"+c.ID, sim.DefaultProfile())
	if err != nil {
		return limits.ProbeResult{}, err
	}
	defer env.stop()
	store := capture.NewMemory()
	_, gt, err := campaign.Seed(ctx, env.prov, s, store, time.Now)
	if err != nil {
		return limits.ProbeResult{}, err
	}
	env.srv.SetProfile(profile)
	r, err := simRecipe(s)
	if err != nil {
		return limits.ProbeResult{}, err
	}
	if ps := c.ProbePageSize(); ps > 0 {
		r.PageSize = ps
	}
	col, err := env.prov.Collect(ctx, gt, r, store)
	if err != nil {
		return limits.ProbeResult{}, err
	}
	var opts reconcile.Options
	if l, ok := limits.CapLimitation(c); ok {
		opts.Limitations = []reconcile.Limitation{l}
	}
	res := reconcile.Reconcile(gt, col, opts)
	return limits.EvaluateProbe(c, s, gt, col, res), nil
}
