package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/publicpages"
)

const publicUsage = "usage: emctl public [--docs DIR] [--out DIR] [--key-history history.jsonl --key root.pub.pem --tsa-root tsa-root.pem]"

// cmdPublic writes the public, read-only methodology and known-limitations pages (PRD F-WEB-08,
// ADR-0016) as static HTML files: methodology.html from METHODOLOGY.md, limitations.html from
// LIMITATIONS.md and the registry of this build. With --key-history, --key and --tsa-root it also
// writes the publisher key history page keys.html (PRD F-EVD-10) and a byte-for-byte copy of the
// history (history.jsonl) next to it, after checking the history against that root key and TSA
// root with the verifier's code; a history that does not verify writes nothing. The same inputs
// give the same bytes. It only writes files: publishing them on a web site is the founder's decision.
func cmdPublic(_ context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("public", flag.ContinueOnError)
	flags.SetOutput(stderr)
	docs := flags.String("docs", "docs/methodology", "directory holding METHODOLOGY.md and LIMITATIONS.md")
	out := flags.String("out", "public", "directory for methodology.html and limitations.html (and keys.html, history.jsonl)")
	history := flags.String("key-history", "", "the publisher key history (history.jsonl) to publish as keys.html; needs --key and --tsa-root")
	rootKey := flags.String("key", "", "the publisher's root public key (PEM), obtained independently of the history")
	tsaRoot := flags.String("tsa-root", "", "the TSA root certificate(s) (PEM) the history's time-stamps chain to")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if given := countSet(*history, *rootKey, *tsaRoot); flags.NArg() != 0 || (given != 0 && given != 3) {
		fmt.Fprintln(stderr, publicUsage)
		if given != 0 && given != 3 {
			fmt.Fprintln(stderr, "--key-history, --key and --tsa-root go together: the page is only generated for a history checked against both")
		}
		return errUsage
	}
	var keys *publicpages.KeyHistoryInput
	if *history != "" {
		in, err := readKeyHistoryInput(*history, *rootKey, *tsaRoot)
		if err != nil {
			return err
		}
		keys = in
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
	pages, err := publicpages.Build(m, l, reg, keys)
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
	if keys != nil {
		// The exact bytes the page was generated from, so a reader checks the file, not the page.
		path := filepath.Join(*out, publicpages.KeyHistoryFile)
		if err := writeFileAtomic(path, keys.History); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "wrote %s (%d bytes, the history keys.html shows)\n", path, len(keys.History))
	}
	fmt.Fprintf(stdout, "registry %s; not published: publishing the pages is the founder's decision\n", reg.Version)
	return nil
}

func countSet(vals ...string) int {
	n := 0
	for _, v := range vals {
		if v != "" {
			n++
		}
	}
	return n
}

// readKeyHistoryInput reads the history and the independently obtained trust it is checked with.
func readKeyHistoryInput(historyPath, keyPath, tsaRootPath string) (*publicpages.KeyHistoryInput, error) {
	h, err := os.ReadFile(historyPath) // #nosec G304 -- operator-chosen input file
	if err != nil {
		return nil, err
	}
	kb, err := os.ReadFile(keyPath) // #nosec G304 -- operator-chosen input file
	if err != nil {
		return nil, err
	}
	pub, err := evidence.ParsePublicKeyPEM(kb)
	if err != nil {
		return nil, fmt.Errorf("--key %s: %w", keyPath, err)
	}
	tsa, err := os.ReadFile(tsaRootPath) // #nosec G304 -- operator-chosen input file
	if err != nil {
		return nil, err
	}
	return &publicpages.KeyHistoryInput{History: h, RootKey: pub, TSARootPEM: tsa}, nil
}
