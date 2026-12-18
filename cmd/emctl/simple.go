package main

import (
	"context"
	"encoding/json"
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
       emctl fixtures expand [--out FILE] [--tenant-domain D]... [--allow-number N]... FILE
       emctl fixtures schema                 print the FDL v1 JSON Schema (for editors)
       emctl fixtures register (--store DIR | --registry-dsn-env NAME) [--tenant-domain D]... [--allow-number N]... PATH...
       emctl fixtures list (--store DIR | --registry-dsn-env NAME) [--json]

expand validates one fixture set as validate does and prints its expansion as canonical JSON (RFC
8785): every item's expected final state with its marker, the seeding steps in order, and the
sourceHash / expectedHash pinned in the golden tests (FIXTURE_LANGUAGE.md §4). It runs offline and
seeds nothing; --out writes the JSON to FILE instead of stdout.

register validates each set as validate does and records name@version with its content and
expected-state hashes in the fixture registry (PRD FR-FIX-04): the run store's fixtures.jsonl, or
PostgreSQL with the DSN in the named environment variable. A registered version is immutable:
the same content again is a no-op, other content is refused (exit 1). emctl demo --store and
emctl schedule register the sets they run in the store's registry first.

Fixture content must be synthetic (PRD FR-FIX-06): addresses and hosts on reserved test domains
(RFC 2606, RFC 6761) only, IP addresses in the documentation ranges, no phone-number-like digit
runs, persona fields from the fabricated-persona list (FIXTURE_LANGUAGE.md §1.2).
  --tenant-domain D   also accept addresses on D, your own test tenant domain (repeatable); the
                      local part of such an address must be a fabricated persona
  --allow-number N    accept the digit run N although it looks like a phone number (repeatable)`

func cmdFixtures(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) < 1 {
		fmt.Fprintln(stderr, fixturesUsage)
		return errUsage
	}
	switch args[0] {
	case "validate":
		return fixturesValidate(args, stdout, stderr)
	case "schema":
		if len(args) != 1 {
			fmt.Fprintln(stderr, fixturesUsage)
			return errUsage
		}
		_, err := stdout.Write(fixture.Schema())
		return err
	case "expand":
		return fixturesExpand(args, stdout, stderr)
	case "register":
		return fixturesRegister(ctx, args, stdout, stderr)
	case "list":
		return fixturesList(ctx, args, stdout, stderr)
	}
	fmt.Fprintln(stderr, fixturesUsage)
	return errUsage
}

// fixturesValidate is `emctl fixtures validate`; args[0] is "validate".
func fixturesValidate(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("fixtures validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, fixturesUsage) }
	policy := policyFlags(fs)
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, fixturesUsage)
		return errUsage
	}
	sets, err := loadFixturePaths(fs.Args(), policy())
	if err != nil {
		return err
	}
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

// fixturesExpand is `emctl fixtures expand`; args[0] is "expand".
func fixturesExpand(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("fixtures expand", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, fixturesUsage) }
	policy := policyFlags(fs)
	out := fs.String("out", "", "write the expanded set to this file instead of stdout")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, fixturesUsage)
		return errUsage
	}
	if st, err := os.Stat(fs.Arg(0)); err == nil && st.IsDir() {
		return fmt.Errorf("fixtures expand takes one fixture set file, not a directory (%s)", fs.Arg(0))
	}
	sets, err := loadFixturePaths(fs.Args(), policy())
	if err != nil {
		return err
	}
	s := sets[0]
	x, err := expandFor(s)
	if err != nil {
		return fmt.Errorf("%s: %w", s.Metadata.Name, err)
	}
	b, err := json.Marshal(x) // canonical JSON (Expanded.MarshalJSON)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if *out == "" {
		_, err = stdout.Write(b)
		return err
	}
	if err := os.WriteFile(*out, b, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "expanded %s v%s: %d items, %d steps, source %s, expected %s -> %s\n",
		s.Metadata.Name, s.Metadata.Version, len(x.Items), len(x.Steps), x.SourceHash, x.ExpectedHash, *out)
	return nil
}

// policyFlags adds the synthetic-content policy flags to fs; call the result after fs.Parse.
func policyFlags(fs *flag.FlagSet) func() fixture.Policy {
	var tenants, numbers stringList
	fs.Var(&tenants, "tenant-domain", "test tenant domain whose addresses are accepted (repeatable)")
	fs.Var(&numbers, "allow-number", "digit run accepted although it looks like a phone number (repeatable)")
	return func() fixture.Policy { return fixture.Policy{TenantDomains: tenants, AllowedNumbers: numbers} }
}

// loadFixturePaths loads fixture files and directories (non-recursive), sorted by set name.
func loadFixturePaths(paths []string, policy fixture.Policy) ([]*fixture.Set, error) {
	var sets []*fixture.Set
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if st.IsDir() {
			ss, err := fixture.LoadDirWithPolicy(p, policy)
			if err != nil {
				return nil, err
			}
			sets = append(sets, ss...)
			continue
		}
		s, err := fixture.LoadFileWithPolicy(p, policy)
		if err != nil {
			return nil, err
		}
		sets = append(sets, s)
	}
	sort.Slice(sets, func(i, j int) bool { return sets[i].Metadata.Name < sets[j].Metadata.Name })
	return sets, nil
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
