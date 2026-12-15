package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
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

func cmdFixtures(_ context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) < 2 || args[0] != "validate" {
		fmt.Fprintln(stderr, "usage: emctl fixtures validate PATH...   (files or directories)")
		return errUsage
	}
	var sets []*fixture.Set
	for _, p := range args[1:] {
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		if st.IsDir() {
			ss, err := fixture.LoadDir(p)
			if err != nil {
				return err
			}
			sets = append(sets, ss...)
			continue
		}
		s, err := fixture.LoadFile(p)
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
// invalid here exactly when its provider would refuse to seed it.
func expandFor(s *fixture.Set) (*fixture.Expanded, error) {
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
