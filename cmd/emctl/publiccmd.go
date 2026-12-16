package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hassaankhalid225/evidence-mesh/internal/publicpages"
)

const publicUsage = "usage: emctl public [--docs DIR] [--out DIR]"

// cmdPublic writes the public, read-only methodology and known-limitations pages (PRD F-WEB-08,
// ADR-0016) as static HTML files: methodology.html from METHODOLOGY.md, limitations.html from
// LIMITATIONS.md and the registry of this build. The same documents and registry give the same
// bytes. It only writes files: publishing them on a web site is the founder's decision.
func cmdPublic(_ context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("public", flag.ContinueOnError)
	flags.SetOutput(stderr)
	docs := flags.String("docs", "docs/methodology", "directory holding METHODOLOGY.md and LIMITATIONS.md")
	out := flags.String("out", "public", "directory for methodology.html and limitations.html")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, publicUsage)
		return errUsage
	}
	m, err := os.ReadFile(filepath.Join(*docs, filepath.Base(publicpages.MethodologySource)))
	if err != nil {
		return err
	}
	l, err := os.ReadFile(filepath.Join(*docs, filepath.Base(publicpages.LimitationsSource)))
	if err != nil {
		return err
	}
	reg, err := publicpages.CurrentRegistry()
	if err != nil {
		return err
	}
	pages, err := publicpages.Build(m, l, reg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o750); err != nil {
		return err
	}
	for _, p := range pages {
		path := filepath.Join(*out, p.File)
		if err := writeFileAtomic(path, p.HTML); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "wrote %s (%d bytes)\n", path, len(p.HTML))
	}
	fmt.Fprintf(stdout, "registry %s; not published: publishing the pages is the founder's decision\n", reg.Version)
	return nil
}
