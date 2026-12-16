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

	"github.com/hassaankhalid225/evidence-mesh/internal/limits"
)

// cmdLimitations prints the known-limitations registry (F-ENG-04) after checking it, as Markdown
// (the table in docs/methodology/LIMITATIONS.md) or JSON.
func cmdLimitations(_ context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("limitations", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print the registry as JSON (version, hash, entries)")
	write := fs.String("write", "", "rewrite the generated registry inside this Markdown file (e.g. docs/methodology/LIMITATIONS.md)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || (*asJSON && *write != "") {
		fmt.Fprintln(stderr, "usage: emctl limitations [--json | --write FILE]")
		return errUsage
	}
	if err := limits.Check(); err != nil {
		return fmt.Errorf("the registry does not pass its checks:\n%w", err)
	}
	if *asJSON {
		h, err := limits.Hash()
		if err != nil {
			return err
		}
		e := json.NewEncoder(stdout)
		e.SetIndent("", "  ")
		return e.Encode(map[string]any{"version": limits.Version, "hash": h, "limitations": limits.All(), "caps": limits.Caps()})
	}
	md, err := limits.Markdown()
	if err != nil {
		return err
	}
	if *write == "" {
		fmt.Fprint(stdout, md)
		return nil
	}
	b, err := os.ReadFile(*write)
	if err != nil {
		return err
	}
	s := string(b)
	i, j := strings.Index(s, limits.DocBegin), strings.Index(s, limits.DocEnd)
	if i < 0 || j < i {
		return errors.New("markers not found in " + *write)
	}
	if err := os.WriteFile(*write, []byte(s[:i+len(limits.DocBegin)]+"\n"+md+s[j:]), 0o600); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "updated", *write)
	return nil
}
