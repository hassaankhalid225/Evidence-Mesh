package main

import (
	"context"
	"crypto/x509"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
)

// cmdReport renders a human-readable HTML validation report from a pack. The pack is verified
// first; no report is produced for a pack that does not verify. The report is written outside the
// pack (a pack may contain only its documented files).
func cmdReport(_ context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pack := fs.String("pack", "", "evidence pack directory")
	out := fs.String("out", "", "output HTML file (default: <pack>.report.html next to the pack)")
	key := fs.String("key", "", "independently obtained publisher public key (PEM)")
	root := fs.String("tsa-root", "", "trusted TSA root certificate (PEM)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *pack == "" {
		fs.Usage()
		return errUsage
	}
	opts := evidence.VerifyOptions{}
	if *key != "" {
		b, err := os.ReadFile(*key)
		if err != nil {
			return err
		}
		pub, err := evidence.ParsePublicKeyPEM(b)
		if err != nil {
			return err
		}
		opts.TrustedKeys = append(opts.TrustedKeys, pub)
	}
	if *root != "" {
		b, err := os.ReadFile(*root)
		if err != nil {
			return err
		}
		opts.TSARoots = x509.NewCertPool()
		if !opts.TSARoots.AppendCertsFromPEM(b) {
			return fmt.Errorf("%s: no certificates", *root)
		}
	}
	d, err := report.Build(*pack, opts, time.Now())
	if err != nil {
		return err
	}
	html, err := report.RenderHTML(d)
	if err != nil {
		return err
	}
	dst := *out
	if dst == "" {
		dst = filepath.Clean(*pack) + ".report.html"
	}
	if err := os.WriteFile(dst, html, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %s (verdict %s, %d trust warnings)\n", dst, d.Manifest.Results.Verdict, len(d.Warnings))
	return nil
}
