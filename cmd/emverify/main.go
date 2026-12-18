// Command emverify verifies an EvidenceMesh Validation Evidence Pack completely offline.
//
//	emverify [--key publisher.pub.pem]... [--tsa-root root.pem] [--json] <pack-dir | period-pack-dir | pack.zip>
//	emverify [--key publisher.pub.pem]... [--tsa-root root.pem] [--json] --proof item.proof.json [--item KEY] [--run RUNID]
//	emverify --rule-sets
//	emverify audit --key PUB.pem [--key-history history.jsonl] [--previous EARLIER] [--json] EXPORT
//
// `emverify audit` verifies an audit log export or signed tree head from emserver's
// tamper-evident audit log (ADR-0021; checks A01–A07): see auditUsage.
//
// A run pack's results are recomputed under the rule set the pack names (plan.ruleSet), which
// must be one of the released rule sets this build keeps (--rule-sets lists them); a pack naming
// any other rule set fails check V10 with the reason.
//
// A pack renewed with `emctl archive renew` also gets check V21 (run pack) or P12 (period pack):
// its archive timestamp chain (ADR-0022). Supply the root of every TSA used, original and
// renewals, with --tsa-root. A run pack of rule set rs-1.7.0 or later also gets V22 (its run
// record), and a period pack P13 (its runs' drift transitions against the ledger).
//
// With --proof it verifies an item inclusion proof (from `emctl proof`): one item record of a run
// shown to be committed to by that run's signed manifest, without the rest of the pack (checks
// I01–I12).
//
// A pack may be given as its directory or as a ZIP archive (recognised by its signature, not its
// name), such as the file GET /api/v1/runs/{runId}/pack serves. An archive is read into memory
// under the rules and limits of internal/packzip and verified there; nothing is extracted to disk.
//
// Exit status: 0 verified, 1 verification failed, 2 usage or I/O error, or an archive refused
// before verification (unsafe, malformed, over a limit or not laid out as a pack).
// It needs no network access and no EvidenceMesh account. The procedure is documented in
// docs/methodology/VERIFYING_EVIDENCE.md so it can be re-implemented independently.
package main

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/packzip"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/version"
)

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "audit" {
		return runAudit(args[1:], stdout, stderr)
	}
	flags := flag.NewFlagSet("emverify", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var keys, roots multi
	flags.Var(&keys, "key", "independently obtained publisher public key (PEM): the root key of its key history, or the signing key itself; repeatable")
	flags.Var(&roots, "tsa-root", "trusted RFC 3161 TSA root certificate (PEM); repeatable")
	asJSON := flags.Bool("json", false, "print the report as JSON")
	keyHistory := flags.String("key-history", "", "the publisher's key history (history.jsonl) obtained independently; overrides the copy shipped in the pack (check V17 / P02)")
	previous := flags.String("previous", "", "period packs only: an earlier period pack (directory or ZIP) from the same publisher; check P10 (this ledger continues the earlier one)")
	heads := flags.String("heads", "", "period packs only: the publisher's published ledger heads (heads.jsonl) obtained independently; check P11 (this ledger extends every head published before the pack)")
	proof := flags.String("proof", "", "verify an item inclusion proof (from `emctl proof`) instead of a pack; checks I01-I12")
	item := flags.String("item", "", "with --proof: the fixture key of the item you expect the proof to be about (check I12)")
	runID := flags.String("run", "", "with --proof: the run ID you expect the proof to be about (check I12)")
	showVersion := flags.Bool("version", false, "print version and exit")
	showRuleSets := flags.Bool("rule-sets", false, "list the released rule sets this verifier recomputes results under, and exit")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: emverify [--key root.pub.pem]... [--tsa-root root.pem]... [--key-history history.jsonl] [--json] [--previous earlier-period-pack] [--heads heads.jsonl] <pack-dir | period-pack-dir | pack.zip>")
		fmt.Fprintln(stderr, "       emverify [--key root.pub.pem]... [--tsa-root root.pem]... [--key-history history.jsonl] [--json] --proof item.proof.json [--item KEY] [--run RUNID]")
		fmt.Fprintln(stderr, "       emverify audit --key PUB.pem [--key-history history.jsonl] [--previous EARLIER] [--json] EXPORT   (emverify audit -h)")
		fmt.Fprintf(stderr, `
A pack is a directory or a ZIP archive of one (a run pack or a period pack). An archive is
recognised by its ZIP signature and verified in memory. It is refused, with exit status 2 and
nothing verified, if any entry is not a regular file under one top-level directory and inside the
pack layout; if a name is absolute, contains "..", a backslash or a colon, or repeats another
name (also ignoring letter case); if an entry is encrypted or compressed other than Store or
Deflate; or if it is over a limit: %d entries, %d MiB per file, %d MiB in all (uncompressed),
%d MiB of central directory. Over a limit, unzip the archive and verify the directory.
--previous also accepts a directory or a ZIP archive.

Exit status: 0 verified, 1 verification failed, 2 usage or I/O error or archive refused.

`, packzip.MaxEntries, packzip.MaxFileBytes>>20, packzip.MaxTotalBytes>>20, packzip.MaxDirectoryBytes>>20)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, "emverify", version.Version)
		return 0
	}
	if *showRuleSets {
		printRuleSets(stdout)
		return 0
	}
	if *proof == "" && (*item != "" || *runID != "") {
		fmt.Fprintln(stderr, "emverify: --item and --run apply to --proof only (export a proof with `emctl proof`)")
		return 2
	}
	if (*proof == "" && flags.NArg() != 1) || (*proof != "" && (flags.NArg() != 0 || *previous != "" || *heads != "")) {
		flags.Usage()
		return 2
	}
	// Now is used only by the archive timestamp check (V21, P12) of a renewed pack, to warn when
	// its newest renewal's TSA certificate has expired (ADR-0022).
	opts := evidence.VerifyOptions{Now: time.Now()}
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
	if *proof != "" {
		return verifyProof(*proof, opts, evidence.ProofExpect{Key: *item, RunID: *runID}, *asJSON, stdout, stderr)
	}
	pk, err := openPack(flags.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "emverify: %s: %v\n", flags.Arg(0), err)
		return 2
	}
	if pk.period {
		var headsData []byte
		if *heads != "" {
			b, err := os.ReadFile(filepath.Clean(*heads))
			if err != nil {
				fmt.Fprintln(stderr, "emverify:", err)
				return 2
			}
			headsData = b
		}
		var prev fs.FS
		if *previous != "" {
			pp, err := openPack(*previous)
			if err != nil {
				fmt.Fprintf(stderr, "emverify: --previous %s: %v\n", *previous, err)
				return 2
			}
			prev = pp.fsys
		}
		return verifyBundle(pk, prev, headsData, opts, *asJSON, stdout)
	}
	if *previous != "" || *heads != "" {
		fmt.Fprintln(stderr, "emverify: --previous and --heads apply to period packs only")
		return 2
	}
	rep := evidence.VerifyFS(pk.fsys, opts)
	if c, ok := pk.archiveCheck(); ok {
		rep.Checks = append(rep.Checks, c)
		rep.OK = rep.OK && c.OK
	}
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

// pack is the pack to verify: a directory, or the in-memory copy of a ZIP archive.
type pack struct {
	fsys   fs.FS
	period bool          // bundle.json at the root
	zip    *packzip.Pack // nil for a directory
}

// openPack opens a pack directory, or reads a ZIP archive (recognised by its signature, whatever
// its name) under packzip's rules and limits.
func openPack(target string) (*pack, error) {
	st, err := os.Stat(target)
	if err != nil {
		return nil, fmt.Errorf("not a pack directory or ZIP archive: %w", err)
	}
	if st.IsDir() {
		fsys := os.DirFS(target)
		_, err := fs.Stat(fsys, bundle.FileIndex)
		return &pack{fsys: fsys, period: err == nil}, nil
	}
	zp, err := packzip.Open(target, packzip.Limits{})
	if errors.Is(err, packzip.ErrNotZip) {
		return nil, errors.New("neither a pack directory nor a ZIP archive (no ZIP signature)")
	}
	if err != nil {
		return nil, err
	}
	return &pack{fsys: zp.FS, period: zp.Kind == packzip.KindPeriod, zip: zp}, nil
}

// archiveCheck reports, for a pack read from a ZIP archive, check Z01: every entry's data
// matches the CRC-32 the archive records. A mismatch fails verification even if every evidence
// check passes; the evidence checks still run on the bytes read, so the report says which file
// was changed.
func (p *pack) archiveCheck() (evidence.Check, bool) {
	if p.zip == nil {
		return evidence.Check{}, false
	}
	z := p.zip
	c := evidence.Check{ID: "Z01", Title: "ZIP archive read safely; entries match their CRC-32", OK: len(z.ChecksumMismatch) == 0}
	c.Detail = fmt.Sprintf("%s under %s/: %d files, %d bytes uncompressed, %d entries", z.Kind, z.Prefix, z.Files, z.Bytes, z.Entries)
	if !c.OK {
		c.Detail += fmt.Sprintf("; CRC-32 mismatch in %d entr%s: %s", len(z.ChecksumMismatch), plural(len(z.ChecksumMismatch)),
			strings.Join(z.ChecksumMismatch, ", "))
	}
	return c, true
}

func plural(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}

// verifyBundle verifies a period Validation Evidence Pack (detected by bundle.json).
func verifyBundle(pk *pack, previous fs.FS, heads []byte, opts evidence.VerifyOptions, asJSON bool, stdout io.Writer) int {
	rep := bundle.VerifyFS(pk.fsys, opts)
	if previous != nil {
		rep = bundle.VerifyAfterFS(pk.fsys, previous, opts)
	}
	if heads != nil {
		rep.CheckPublishedHeadsFS(pk.fsys, heads, opts)
	}
	if c, ok := pk.archiveCheck(); ok {
		rep.Checks = append(rep.Checks, c)
		rep.OK = rep.OK && c.OK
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

// verifyProof verifies an item inclusion proof file (checks I01–I12).
func verifyProof(path string, opts evidence.VerifyOptions, want evidence.ProofExpect, asJSON bool, stdout, stderr io.Writer) int {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		fmt.Fprintln(stderr, "emverify:", err)
		return 2
	}
	rep := evidence.VerifyItemProof(data, opts, want)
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

// printRuleSets lists every released rule set this build knows, oldest first: a pack naming one
// of them is recomputed under it (check V10/V14); a pack naming any other fails V10.
func printRuleSets(w io.Writer) {
	fmt.Fprintf(w, "emverify %s recomputes results under these released rule sets (check V10/V14):\n", version.Version)
	for _, rs := range reconcile.ReleasedRuleSets() {
		fmt.Fprintf(w, "%s  catalogue %s\n    %s\n", rs.ID, rs.CatalogueSHA256, rs.Summary)
	}
}
