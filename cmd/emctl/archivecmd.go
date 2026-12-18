package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/packzip"
)

const archiveUsage = `usage: emctl archive renew PACK (--tsa-url URL | --dev-tsa DIR) [--key PUB.pem] [--tsa-root ROOT.pem]... [--key-history FILE]
       emctl archive status PACK [--tsa-root ROOT.pem]... [--json]

Long-term archive of evidence packs (PRD F-EVD-13, NFR-LTV-02, ADR-0022).

renew   adds an RFC 3161 archive timestamp to a run pack or period pack directory: a new
        timestamp over the pack digest (every file) and every earlier timestamp token, in
        archive-timestamps/NNNN.json and NNNN.tsr. Sealed files are only read. The pack must
        verify first. Renew before the TSA certificate of the newest timestamp expires
        (see "renew before" in status) and before its algorithms weaken.
status  checks the archive timestamp chain and prints when the next renewal is due.

Verify a renewed pack with emverify and the root of every TSA used (repeat --tsa-root).
`

// cmdArchive renews and inspects the archive timestamps of a pack (ADR-0022).
func cmdArchive(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, archiveUsage)
		return errUsage
	}
	switch args[0] {
	case "renew":
		return archiveRenew(ctx, args[1:], stdout, stderr)
	case "status":
		return archiveStatus(args[1:], stdout, stderr)
	}
	fmt.Fprint(stderr, archiveUsage)
	return errUsage
}

// parseWithPack parses flags placed before or after the one positional argument (the pack), so
// both `emctl archive renew PACK --tsa-url URL` and `emctl archive renew --tsa-url URL PACK` work.
func parseWithPack(fl *flag.FlagSet, args []string, stderr io.Writer) (string, error) {
	var pack []string
	for {
		if err := fl.Parse(args); err != nil {
			return "", err
		}
		if fl.NArg() == 0 {
			break
		}
		pack = append(pack, fl.Arg(0))
		args = fl.Args()[1:]
	}
	if len(pack) != 1 {
		fmt.Fprint(stderr, archiveUsage)
		return "", errUsage
	}
	return pack[0], nil
}

// rootsOption adds repeated --tsa-root files to opts.
func rootsOption(opts *evidence.VerifyOptions, roots []string) error {
	if len(roots) == 0 {
		return nil
	}
	opts.TSARoots = x509.NewCertPool()
	for _, r := range roots {
		b, err := os.ReadFile(r) // #nosec G304 -- operator-supplied path
		if err != nil {
			return err
		}
		if !opts.TSARoots.AppendCertsFromPEM(b) {
			return fmt.Errorf("%s: no certificates", r)
		}
	}
	return nil
}

func isPeriodPack(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, bundle.FileIndex))
	return err == nil
}

func archiveRenew(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fl := flag.NewFlagSet("archive renew", flag.ContinueOnError)
	fl.SetOutput(stderr)
	tsaURL := fl.String("tsa-url", "", "RFC 3161 TSA URL for the archive timestamp")
	fl.StringVar(tsaURL, "tsa", "", "alias of --tsa-url")
	devTSA := fl.String("dev-tsa", "", "use the development TSA kept in this directory instead (tests and demos only; not trusted by third parties)")
	key := fl.String("key", "", "independently obtained publisher (root) public key (PEM), to verify the pack first")
	history := fl.String("key-history", "", "independently obtained publisher key history (history.jsonl)")
	var roots stringList
	fl.Var(&roots, "tsa-root", "trusted TSA root certificate (PEM) of the pack's TSAs, to verify the pack first; repeatable")
	pack, err := parseWithPack(fl, args, stderr)
	if err != nil {
		return err
	}
	if (*tsaURL == "") == (*devTSA == "") {
		fmt.Fprintln(stderr, "emctl archive renew: give exactly one of --tsa-url URL and --dev-tsa DIR")
		return errUsage
	}
	st, err := os.Stat(pack)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s: renew a pack directory (a ZIP archive cannot be added to; unzip it, renew, and zip it again)", pack)
	}
	opts, err := verifyOptions(*key, "", *history)
	if err != nil {
		return err
	}
	if err := rootsOption(&opts, roots); err != nil {
		return err
	}
	opts.Now = time.Now()
	// Only a pack that verifies is renewed: a renewal would otherwise preserve a broken pack.
	var bad []string
	if isPeriodPack(pack) {
		for _, c := range bundle.Verify(pack, opts).Checks {
			if !c.OK {
				bad = append(bad, c.ID+" "+c.Title)
			}
		}
	} else {
		for _, c := range evidence.Verify(pack, opts).Checks {
			if !c.OK {
				bad = append(bad, c.ID+" "+c.Title)
			}
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("%s does not verify (%s); not renewed (with earlier renewals by another TSA, pass every TSA root with --tsa-root)", pack, strings.Join(bad, ", "))
	}
	var tsa evidence.Timestamper
	if *tsaURL != "" {
		tsa = &evidence.HTTPTSA{URL: *tsaURL, Client: &http.Client{Timeout: 30 * time.Second}}
	} else {
		if err := os.MkdirAll(*devTSA, 0o700); err != nil {
			return err
		}
		if tsa, err = evidence.LoadOrCreateLocalTSA(*devTSA, nil); err != nil {
			return err
		}
	}
	r, err := evidence.RenewArchive(ctx, pack, tsa)
	if err != nil {
		return err
	}
	last := r.Chain.Renewals[len(r.Chain.Renewals)-1]
	fmt.Fprintf(stdout, "archive timestamp %04d added: %s, %s\n", r.Seq, r.StatementPath, r.TokenPath)
	fmt.Fprintf(stdout, "  time %s by %q\n", last.Time.Format(time.RFC3339), last.SignerSubject)
	fmt.Fprintf(stdout, "  covers pack digest %s (%d files) and %d earlier timestamp(s)\n", r.Statement.PackDigest, r.Statement.PackFiles, len(r.Statement.CoveredTokens))
	fmt.Fprintf(stdout, "  renew before %s (this TSA certificate's end of validity)\n", r.Chain.RenewBy.Format(time.RFC3339))
	if opts.TSARoots != nil {
		if ch := evidence.CheckArchiveChain(os.DirFS(pack), evidence.ArchiveTrust{Roots: opts.TSARoots}); len(ch.Problems) > 0 {
			fmt.Fprintf(stdout, "note: with the --tsa-root given the chain does not check (%s); verifiers need the root of the TSA that made this timestamp\n",
				strings.Join(ch.Problems, "; "))
		}
	}
	fmt.Fprintf(stdout, "verify: emverify --tsa-root <root of each TSA used> %s\n", pack)
	return nil
}

func archiveStatus(args []string, stdout, stderr io.Writer) error {
	fl := flag.NewFlagSet("archive status", flag.ContinueOnError)
	fl.SetOutput(stderr)
	var roots stringList
	fl.Var(&roots, "tsa-root", "trusted TSA root certificate (PEM); repeatable")
	asJSON := fl.Bool("json", false, "print the chain as JSON")
	pack, err := parseWithPack(fl, args, stderr)
	if err != nil {
		return err
	}
	opts := evidence.VerifyOptions{Now: time.Now()}
	if err := rootsOption(&opts, roots); err != nil {
		return err
	}
	fsys, err := openPackFS(pack)
	if err != nil {
		return err
	}
	tr := evidence.ArchiveTrustFor(fsys, opts)
	ch := evidence.CheckArchiveChain(fsys, tr)
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(ch); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(stdout, "pack digest %s (%d files)\n", ch.PackDigest, ch.PackFiles)
		for _, t := range ch.Sealed {
			fmt.Fprintf(stdout, "sealed   %-40s %s  TSA certificate valid until %s\n", t.Path, t.Time.Format(time.RFC3339), t.ValidUntil.Format(time.RFC3339))
		}
		for _, t := range ch.Renewals {
			fmt.Fprintf(stdout, "renewal  %-40s %s  TSA certificate valid until %s\n", t.Path, t.Time.Format(time.RFC3339), t.ValidUntil.Format(time.RFC3339))
		}
		if !ch.RenewBy.IsZero() {
			fmt.Fprintf(stdout, "renew before %s\n", ch.RenewBy.Format(time.RFC3339))
		}
		for _, w := range ch.Warnings {
			fmt.Fprintln(stdout, "warning:", w)
		}
		for _, p := range ch.Problems {
			fmt.Fprintln(stdout, "problem:", p)
		}
	}
	if len(ch.Problems) > 0 {
		return fmt.Errorf("%s: the archive timestamp chain does not check", pack)
	}
	if !tr.Now.IsZero() && !ch.RenewBy.IsZero() && tr.Now.After(ch.RenewBy) {
		return fmt.Errorf("%s: renewal overdue: the newest timestamp's TSA certificate expired on %s", pack, ch.RenewBy.Format(time.RFC3339))
	}
	return nil
}

// openPackFS opens a run or period pack directory, or a ZIP archive of either, for reading.
func openPackFS(target string) (fs.FS, error) {
	st, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return os.DirFS(target), nil
	}
	zp, err := packzip.Open(target, packzip.Limits{})
	if errors.Is(err, packzip.ErrNotZip) {
		return nil, fmt.Errorf("%s: neither a pack directory nor a ZIP archive", target)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", target, err)
	}
	if len(zp.ChecksumMismatch) > 0 {
		return nil, fmt.Errorf("%s: CRC-32 mismatch in %s", target, strings.Join(zp.ChecksumMismatch, ", "))
	}
	return zp.FS, nil
}
