// Command emverify verifies an EvidenceMesh Validation Evidence Pack completely offline.
//
//	emverify [--key publisher.pub.pem]... [--tsa-root root.pem] [--json] <pack-dir | period-pack-dir>
//
// Exit status: 0 verified, 1 verification failed, 2 usage or I/O error.
// It needs no network access and no EvidenceMesh account. The procedure is documented in
// docs/methodology/VERIFYING_EVIDENCE.md so it can be re-implemented independently.
package main

import (
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/version"
)

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("emverify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var keys, roots multi
	fs.Var(&keys, "key", "independently obtained publisher public key (PEM): the root key of its key history, or the signing key itself; repeatable")
	fs.Var(&roots, "tsa-root", "trusted RFC 3161 TSA root certificate (PEM); repeatable")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	keyHistory := fs.String("key-history", "", "the publisher's key history (history.jsonl) obtained independently; overrides the copy shipped in the pack (check V17 / P02)")
	previous := fs.String("previous", "", "period packs only: an earlier period pack from the same publisher; check P10 (this ledger continues the earlier one)")
	heads := fs.String("heads", "", "period packs only: the publisher's published ledger heads (heads.jsonl) obtained independently; check P11 (this ledger extends every head published before the pack)")
	showVersion := fs.Bool("version", false, "print version and exit")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: emverify [--key root.pub.pem]... [--tsa-root root.pem]... [--key-history history.jsonl] [--json] [--previous earlier-period-pack] [--heads heads.jsonl] <pack-dir | period-pack-dir>")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, "emverify", version.Version)
		return 0
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	opts := evidence.VerifyOptions{}
	for _, k := range keys {
		b, err := os.ReadFile(filepath.Clean(k))
		if err != nil {
			fmt.Fprintln(stderr, "emverify:", err)
			return 2
		}
		pub, err := evidence.ParsePublicKeyPEM(b)
		if err != nil {
			fmt.Fprintf(stderr, "emverify: %s: %v\n", k, err)
			return 2
		}
		opts.TrustedKeys = append(opts.TrustedKeys, pub)
	}
	if *keyHistory != "" {
		b, err := os.ReadFile(filepath.Clean(*keyHistory))
		if err != nil {
			fmt.Fprintln(stderr, "emverify:", err)
			return 2
		}
		opts.KeyHistory = b
	}
	if len(roots) > 0 {
		opts.TSARoots = x509.NewCertPool()
		for _, r := range roots {
			b, err := os.ReadFile(filepath.Clean(r))
			if err != nil {
				fmt.Fprintln(stderr, "emverify:", err)
				return 2
			}
			if !opts.TSARoots.AppendCertsFromPEM(b) {
				fmt.Fprintf(stderr, "emverify: %s: no certificates\n", r)
				return 2
			}
		}
	}
	dir := fs.Arg(0)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		fmt.Fprintf(stderr, "emverify: %s is not a pack directory\n", dir)
		return 2
	}
	if _, err := os.Stat(filepath.Join(dir, bundle.FileIndex)); err == nil {
		var headsData []byte
		if *heads != "" {
			b, err := os.ReadFile(filepath.Clean(*heads))
			if err != nil {
				fmt.Fprintln(stderr, "emverify:", err)
				return 2
			}
			headsData = b
		}
		return verifyBundle(dir, *previous, headsData, opts, *asJSON, stdout)
	}
	if *previous != "" || *heads != "" {
		fmt.Fprintln(stderr, "emverify: --previous and --heads apply to period packs only")
		return 2
	}
	rep := evidence.Verify(dir, opts)
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			return 2
		}
	} else {
		fmt.Fprint(stdout, rep.Text())
	}
	if !rep.OK {
		return 1
	}
	return 0
}

// verifyBundle verifies a period Validation Evidence Pack (detected by bundle.json).
func verifyBundle(dir, previous string, heads []byte, opts evidence.VerifyOptions, asJSON bool, stdout io.Writer) int {
	rep := bundle.Verify(dir, opts)
	if previous != "" {
		rep = bundle.VerifyAfter(dir, previous, opts)
	}
	if heads != nil {
		rep.CheckPublishedHeads(dir, heads, opts)
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			return 2
		}
	} else {
		fmt.Fprint(stdout, rep.Text())
	}
	if !rep.OK {
		return 1
	}
	return 0
}
