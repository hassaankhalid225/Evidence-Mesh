package main

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
)

// cmdReport renders a human-readable HTML validation report from a run pack (--pack) or from a
// period pack (--period), and with --pdf also the same report as PDF (ADR-0011). The pack is
// verified first; no report is produced for a pack that does not verify. The report is written
// outside the pack (a pack may contain only its documented files).
func cmdReport(_ context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pack := fs.String("pack", "", "run evidence pack directory")
	period := fs.String("period", "", "period pack directory (from `emctl bundle`)")
	previous := fs.String("previous", "", "with --period: the earlier period pack, to show continuity (P10)")
	heads := fs.String("heads", "", "with --period: the publisher's published ledger heads (heads.jsonl), to show P11")
	out := fs.String("out", "", "output HTML file (default: <pack>.report.html next to the pack)")
	withPDF := fs.Bool("pdf", false, "also write the report as PDF, next to the HTML file (same name, .pdf)")
	key := fs.String("key", "", "independently obtained publisher (root) public key (PEM)")
	root := fs.String("tsa-root", "", "trusted TSA root certificate (PEM)")
	history := fs.String("key-history", "", "independently obtained publisher key history (history.jsonl)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*pack == "") == (*period == "") || ((*previous != "" || *heads != "") && *period == "") {
		fmt.Fprintln(stderr, "give exactly one of --pack or --period (--previous and --heads only with --period)")
		fs.Usage()
		return errUsage
	}
	opts, err := verifyOptions(*key, *root, *history)
	if err != nil {
		return err
	}
	src := *pack + *period
	dst := *out
	if dst == "" {
		dst = filepath.Clean(src) + ".report.html"
	}
	var html, pdfBytes []byte
	var summary string
	if *period != "" {
		checks := report.PeriodChecks{Previous: *previous}
		if *heads != "" {
			if checks.Heads, err = os.ReadFile(filepath.Clean(*heads)); err != nil {
				return err
			}
		}
		d, err := report.BuildPeriod(*period, checks, opts, time.Now())
		if err != nil {
			return err
		}
		if html, err = report.RenderPeriodHTML(d); err != nil {
			return err
		}
		if *withPDF {
			if pdfBytes, err = report.RenderPeriodPDF(d); err != nil {
				return err
			}
		}
		summary = fmt.Sprintf("%d runs, %d drift events, %d open issues at period end, %d trust warnings",
			len(d.Runs), len(d.Events), len(d.Open), len(d.Warnings))
	} else {
		d, err := report.Build(*pack, opts, time.Now())
		if err != nil {
			return err
		}
		if html, err = report.RenderHTML(d); err != nil {
			return err
		}
		if *withPDF {
			if pdfBytes, err = report.RenderPDF(d); err != nil {
				return err
			}
		}
		summary = fmt.Sprintf("verdict %s, %d trust warnings", d.Manifest.Results.Verdict, len(d.Warnings))
	}
	// Everything is rendered before anything is written; HTML first, then the PDF.
	if err := os.WriteFile(dst, html, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %s (%s)\n", dst, summary)
	if pdfBytes != nil {
		p := pdfPath(dst)
		if err := os.WriteFile(p, pdfBytes, 0o600); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "wrote %s (sha256 %s)\n", p, sha256Hex(pdfBytes))
	}
	return nil
}

// pdfPath is the PDF file next to an HTML report: report.html -> report.pdf.
func pdfPath(html string) string {
	return strings.TrimSuffix(strings.TrimSuffix(html, ".html"), ".htm") + ".pdf"
}

// sha256Hex is the lowercase hex SHA-256 of b (printed so a PDF can be recorded by its hash).
func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// verifyOptions loads the independently obtained trust inputs a verifier is given.
func verifyOptions(key, root, history string) (evidence.VerifyOptions, error) {
	opts := evidence.VerifyOptions{}
	if key != "" {
		b, err := os.ReadFile(key) // #nosec G304 -- operator-supplied path
		if err != nil {
			return opts, err
		}
		pub, err := evidence.ParsePublicKeyPEM(b)
		if err != nil {
			return opts, err
		}
		opts.TrustedKeys = append(opts.TrustedKeys, pub)
	}
	if root != "" {
		b, err := os.ReadFile(root) // #nosec G304 -- operator-supplied path
		if err != nil {
			return opts, err
		}
		opts.TSARoots = x509.NewCertPool()
		if !opts.TSARoots.AppendCertsFromPEM(b) {
			return opts, fmt.Errorf("%s: no certificates", root)
		}
	}
	if history != "" {
		b, err := os.ReadFile(history) // #nosec G304 -- operator-supplied path
		if err != nil {
			return opts, err
		}
		opts.KeyHistory = b
	}
	return opts, nil
}
