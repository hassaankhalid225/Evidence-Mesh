package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/limits"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/gmail"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/m365"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/slack"
	"github.com/hassaankhalid225/evidence-mesh/internal/version"
)

func cmdVersion(_ context.Context, _ []string, stdout, _ io.Writer) error {
	fmt.Fprintln(stdout, "emctl", version.Version)
	return nil
}

func cmdProfiles(_ context.Context, _ []string, stdout, _ io.Writer) error {
	for _, n := range sim.ProfileNames() {
		fmt.Fprintln(stdout, n)
	}
	return nil
}

const fixturesUsage = `usage: emctl fixtures validate [--tenant-domain D]... [--allow-number N]... PATH...   (files or directories)

Fixture content must be synthetic (PRD FR-FIX-06): addresses and hosts on reserved test domains
(RFC 2606, RFC 6761) only, IP addresses in the documentation ranges, no phone-number-like digit
runs, persona fields from the fabricated-persona list (FIXTURE_LANGUAGE.md §1.2).
  --tenant-domain D   also accept addresses on D, your own test tenant domain (repeatable); the
                      local part of such an address must be a fabricated persona
  --allow-number N    accept the digit run N although it looks like a phone number (repeatable)`

func cmdFixtures(_ context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) < 1 || args[0] != "validate" {
		fmt.Fprintln(stderr, fixturesUsage)
		return errUsage
	}
	fs := flag.NewFlagSet("fixtures validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, fixturesUsage) }
	var tenants, numbers stringList
	fs.Var(&tenants, "tenant-domain", "test tenant domain whose addresses are accepted (repeatable)")
	fs.Var(&numbers, "allow-number", "digit run accepted although it looks like a phone number (repeatable)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, fixturesUsage)
		return errUsage
	}
	policy := fixture.Policy{TenantDomains: tenants, AllowedNumbers: numbers}
	var sets []*fixture.Set
	for _, p := range fs.Args() {
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		if st.IsDir() {
			ss, err := fixture.LoadDirWithPolicy(p, policy)
			if err != nil {
				return err
			}
			sets = append(sets, ss...)
			continue
		}
		s, err := fixture.LoadFileWithPolicy(p, policy)
		if err != nil {
			return err
		}
		sets = append(sets, s)
	}
	sort.Slice(sets, func(i, j int) bool { return sets[i].Metadata.Name < sets[j].Metadata.Name })
	var problems []string
	for _, s := range sets {
		x, err := expandFor(s)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", s.Metadata.Name, err))
			continue
		}
		fmt.Fprintf(stdout, "ok  %-18s v%-6s %4d items  source %s  expected %s\n",
			s.Metadata.Name, s.Metadata.Version, len(x.Items), x.SourceHash[:16], x.ExpectedHash[:16])
	}
	if len(problems) > 0 {
		return fmt.Errorf("invalid fixtures:\n  %s", strings.Join(problems, "\n  "))
	}
	return nil
}

// expandFor expands a fixture set against the catalogue of the provider it names
// (metadata.provider) and applies that provider's own seeding checks, so a fixture is reported
// invalid here exactly when its provider would refuse to seed it. A caps generator (a cap probe)
// must also match the registry cap it names (limits.CheckProbeSet).
func expandFor(s *fixture.Set) (*fixture.Expanded, error) {
	if err := limits.CheckProbeSet(s); err != nil {
		return nil, err
	}
	switch s.Metadata.Provider {
	case "sim":
		return fixture.Expand(s, sim.Catalogue())
	case m365.Name:
		x, err := fixture.Expand(s, m365.Catalogue())
		if err != nil {
			return nil, err
		}
		if err := m365.Validate(x); err != nil {
			return nil, err
		}
		return x, nil
	case slack.Name:
		x, err := fixture.Expand(s, slack.Catalogue())
		if err != nil {
			return nil, err
		}
		if err := slack.Validate(x); err != nil {
			return nil, err
		}
		return x, nil
	case gmail.Name:
		x, err := fixture.Expand(s, gmail.Catalogue())
		if err != nil {
			return nil, err
		}
		if err := gmail.Validate(x); err != nil {
			return nil, err
		}
		return x, nil
	default:
		return nil, fmt.Errorf("unknown provider %q (have sim, %s, %s, %s)", s.Metadata.Provider, m365.Name, slack.Name, gmail.Name)
	}
}
