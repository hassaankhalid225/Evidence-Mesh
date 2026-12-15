package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

func cmdRules(_ context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rules", flag.ContinueOnError)
	fs.SetOutput(stderr)
	write := fs.String("write", "", "rewrite the generated table inside this Markdown file (e.g. docs/architecture/RULES.md)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	md := reconcile.CatalogueMarkdown()
	if *write == "" {
		fmt.Fprint(stdout, md)
		return nil
	}
	b, err := os.ReadFile(*write)
	if err != nil {
		return err
	}
	s := string(b)
	i, j := strings.Index(s, reconcile.DocBegin), strings.Index(s, reconcile.DocEnd)
	if i < 0 || j < i {
		return errors.New("markers not found in " + *write)
	}
	out := s[:i+len(reconcile.DocBegin)] + "\n" + md + s[j:]
	if err := os.WriteFile(*write, []byte(out), 0o600); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "updated", *write)
	return nil
}
