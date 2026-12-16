package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry/pgregistry"
)

// registryFlags adds --store and --registry-dsn-env to fs; call the result after fs.Parse.
func registryFlags(fs *flag.FlagSet) func(ctx context.Context) (registry.Registry, func(), error) {
	store := fs.String("store", "", "run store whose fixture registry (<store>/fixtures.jsonl) to use")
	dsnEnv := fs.String("registry-dsn-env", "", "use the PostgreSQL fixture registry instead: name of the environment variable holding the connection string (never a flag, never printed)")
	return func(ctx context.Context) (registry.Registry, func(), error) {
		switch {
		case (*store == "") == (*dsnEnv == ""):
			return nil, nil, fmt.Errorf("%w: give exactly one of --store and --registry-dsn-env", errUsage)
		case *store != "":
			if st, err := os.Stat(*store); err != nil || !st.IsDir() {
				return nil, nil, fmt.Errorf("--store %s is not a directory", *store)
			}
			return registry.InStore(*store), func() {}, nil
		}
		if !envName.MatchString(*dsnEnv) {
			return nil, nil, errors.New("--registry-dsn-env takes the NAME of an environment variable (letters, digits, _), not a connection string")
		}
		dsn := os.Getenv(*dsnEnv)
		if dsn == "" {
			return nil, nil, fmt.Errorf("--registry-dsn-env: environment variable %s is empty or not set", *dsnEnv)
		}
		r, err := pgregistry.Open(ctx, dsn)
		if err != nil {
			return nil, nil, fmt.Errorf("registry database from $%s: %w", *dsnEnv, err)
		}
		if err := r.Migrate(ctx); err != nil {
			r.Close()
			return nil, nil, fmt.Errorf("registry database from $%s: %w", *dsnEnv, err)
		}
		return r, r.Close, nil
	}
}

// fixturesRegister is `emctl fixtures register`; args[0] is "register".
func fixturesRegister(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("fixtures register", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, fixturesUsage) }
	policy := policyFlags(fs)
	open := registryFlags(fs)
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, fixturesUsage)
		return errUsage
	}
	reg, done, err := open(ctx)
	if err != nil {
		return err
	}
	defer done()
	sets, err := loadFixturePaths(fs.Args(), policy())
	if err != nil {
		return err
	}
	return registerSets(ctx, reg, sets, stdout, true)
}

// registerSets validates and expands each set (expandFor) and registers it. Every set is tried;
// the error lists the ones refused (invalid, or registered with other content: immutable).
// verbose prints a line for every set; otherwise only for newly registered ones.
func registerSets(ctx context.Context, reg registry.Registry, sets []*fixture.Set, stdout io.Writer, verbose bool) error {
	var problems []string
	for _, s := range sets {
		id := s.Metadata.Name + "@" + s.Metadata.Version
		x, err := expandFor(s)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", id, err))
			continue
		}
		e := registry.For(x)
		_, created, err := reg.Register(ctx, e)
		switch {
		case err != nil:
			problems = append(problems, err.Error())
		case created:
			fmt.Fprintf(stdout, "registered  %-36s source %s  expected %s\n", id, e.SourceHash[:16], e.ExpectedHash[:16])
		case verbose:
			fmt.Fprintf(stdout, "unchanged   %-36s already registered with the same content\n", id)
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("fixture registry refused:\n  %s", strings.Join(problems, "\n  "))
	}
	return nil
}

// registerInStore registers the sets a command is about to run into the run store at dir, so
// a set used in a signed run is immutable (PRD FR-FIX-04). A changed set under a registered
// version stops the command before anything is seeded or signed.
func registerInStore(ctx context.Context, dir string, sets []*fixture.Set, stdout io.Writer) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	if err := registerSets(ctx, registry.InStore(dir), sets, stdout, false); err != nil {
		return fmt.Errorf("run store %s: %w", dir, err)
	}
	return nil
}

// fixturesList is `emctl fixtures list`; args[0] is "list".
func fixturesList(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("fixtures list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, fixturesUsage) }
	open := registryFlags(fs)
	asJSON := fs.Bool("json", false, "print the entries as a JSON array")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, fixturesUsage)
		return errUsage
	}
	reg, done, err := open(ctx)
	if err != nil {
		return err
	}
	defer done()
	es, err := reg.List(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		if es == nil {
			es = []registry.Entry{}
		}
		b, err := json.MarshalIndent(es, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "%s\n", b)
		return err
	}
	for _, e := range es {
		fmt.Fprintf(stdout, "%-36s %-6s %-14s source %s  expected %s\n", e.ID(), e.Provider, e.EvidenceType, e.SourceHash, e.ExpectedHash)
	}
	return nil
}
