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
// period pack (--period), and with --pdf also the same report as PDF (ADR-0011). For a period
// pack, --format json writes the same report as JSON (schema period-report/v1) instead. The pack is
// verified first; no report is produced for a pack that does not verify. The report is written
// outside the pack (a pack may contain only its documented files).
func cmdReport(_ context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pack := fs.String("pack", "", "run evidence pack directory")
	period := fs.String("period", "", "period pack directory (from `emctl bundle`)")
	previous := fs.String("previous", "", "with --period: the earlier period pack, to show continuity (P10)")
	heads := fs.String("heads", "", "with --period: the publisher's published ledger heads (heads.jsonl), to show P11")
	out := fs.String("out", "", "output file (default: <pack>.report.html, or .report.json with --format json, next to the pack)")
	withPDF := fs.Bool("pdf", false, "also write the report as PDF, next to the HTML file (same name, .pdf)")
	format := fs.String("format", "html", "html, or json (with --period only: the period report as JSON, schema period-report/v1)")
	key := fs.String("key", "", "independently obtained publisher (root) public key (PEM)")
	root := fs.String("tsa-root", "", "trusted TSA root certificate (PEM)")
	history := fs.String("key-history", "", "independently obtained publisher key history (history.jsonl)")
	asOfFlag := fs.String("as-of", "", "report time, RFC 3339 in UTC (e.g. 2026-12-16T00:00:00Z), for byte-identical reports (default: now)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	now := time.Now()
	if *asOfFlag != "" {
		t, err := parseAsOfUTC(*asOfFlag)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return errUsage
		}
		now = t
	}
	if (*pack == "") == (*period == "") || ((*previous != "" || *heads != "") && *period == "") {
		fmt.Fprintln(stderr, "give exactly one of --pack or --period (--previous and --heads only with --period)")
		fs.Usage()
		return errUsage
	}
	if *format != "html" && *format != "json" {
		fmt.Fprintf(stderr, "--format %q: use html or json\n", *format)
		return errUsage
	}
	asJSON := *format == "json"
	if asJSON && (*period == "" || *withPDF) {
		fmt.Fprintln(stderr, "--format json is for --period only, and not with --pdf (render the PDF in a separate call)")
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
		if asJSON {
			dst = filepath.Clean(src) + ".report.json"
		}
	}
	var doc, pdfBytes []byte // doc: the HTML, or the JSON with --format json
	var summary string
	if *period != "" {
		checks := report.PeriodChecks{Previous: *previous}
		if *heads != "" {
			if checks.Heads, err = os.ReadFile(filepath.Clean(*heads)); err != nil {
				return err
			}
		}
		d, err := report.BuildPeriod(*period, checks, opts, now)
		if err != nil {
			return err
		}
		render := report.RenderPeriodHTML
		if asJSON {
			render = report.RenderPeriodJSON
		}
		if doc, err = render(d); err != nil {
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
		d, err := report.Build(*pack, opts, now)
		if err != nil {
			return err
		}
		if doc, err = report.RenderHTML(d); err != nil {
			return err
		}
		if *withPDF {
			if pdfBytes, err = report.RenderPDF(d); err != nil {
				return err
			}
		}
		summary = fmt.Sprintf("verdict %s, %d trust warnings", d.Manifest.Results.Verdict, len(d.Warnings))
	}
	// Everything is rendered before anything is written; HTML (or JSON) first, then the PDF.
	if err := os.WriteFile(dst, doc, 0o600); err != nil {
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

// parseAsOfUTC reads a --as-of report time. Only the form the report prints is accepted: RFC 3339
// in UTC with a "Z" suffix and whole seconds (2026-12-16T00:00:00Z). An offset such as +05:00, or
// fractional seconds, would be changed silently when the report prints the time, so both are
// refused rather than converted.
func parseAsOfUTC(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("--as-of %q: not an RFC 3339 time (use e.g. 2026-12-16T00:00:00Z)", s)
	}
	if t = t.UTC(); t.Format(time.RFC3339) != s {
		return time.Time{}, fmt.Errorf("--as-of %q: give the time in UTC with a Z suffix and whole seconds, e.g. %s",
			s, t.Truncate(time.Second).Format(time.RFC3339))
	}
	return t, nil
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
