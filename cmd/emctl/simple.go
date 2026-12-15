package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/m365"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/version"
)

func cmdVersion(_ context.Context, _ []string, stdout, _ io.Writer) error {
	fmt.Fprintln(stdout, "emctl", version.Version)
	return nil
}

func cmdKeygen(_ context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "directory for signing-key.pem (0600) and signing-key.pub.pem")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *out == "" {
		fs.Usage()
		return errUsage
	}
	s, err := evidence.GenerateKey(*out)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "created %s (key id %s)\n", filepath.Join(*out, "signing-key.pem"), s.KeyID())
	fmt.Fprintln(stdout, "Keep the private key offline or in a KMS; publish signing-key.pub.pem out of band so verifiers can pin it.")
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
	default:
		return nil, fmt.Errorf("unknown provider %q (have sim, %s)", s.Metadata.Provider, m365.Name)
	}
}
