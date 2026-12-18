package main

import (
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
)

// auditUsage is the usage of `emverify audit`.
const auditUsage = `usage: emverify audit --key PUB.pem [--key PUB.pem]... [--key-history history.jsonl] [--tsa-root root.pem]... [--previous EARLIER] [--json] EXPORT

Verifies an EvidenceMesh audit log export (GET /api/v1/audit/export, emctl audit export) or a
signed tree head (emctl audit head) offline (ADR-0021): the format and every entry (A01, A02), the
tree head signature against a key you obtained independently (A03), the key's validity at the
head's issue time when a key history is given (A04), the RFC 6962 Merkle root of the entries
against the signed one, so an edited, removed, added or reordered entry fails (A05), every
entry's inclusion proof (A06) and, with --previous (an earlier export or head of the same
organisation), that this log extends the earlier one: nothing it covered was changed or removed
(A07, an RFC 6962 consistency proof).

The head's issue time is the signer's clock, not a trusted time stamp.

Exit status: 0 verified, 1 verification failed, 2 usage or I/O error.
`

// runAudit is `emverify audit`.
func runAudit(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("emverify audit", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var keys, roots multi
	flags.Var(&keys, "key", "independently obtained public key (PEM) that signs the tree heads, or the root key of --key-history; repeatable")
	flags.Var(&roots, "tsa-root", "trusted RFC 3161 TSA root certificate (PEM) for a time-stamped key history; repeatable")
	keyHistory := flags.String("key-history", "", "the publisher's key history (history.jsonl) obtained independently (check A04)")
	previous := flags.String("previous", "", "an earlier export or head of the same organisation (check A07: this log extends it)")
	asJSON := flags.Bool("json", false, "print the report as JSON")
	flags.Usage = func() {
		fmt.Fprint(stderr, auditUsage)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	trust, err := auditTrust(keys, *keyHistory, roots)
	if err != nil {
		fmt.Fprintln(stderr, "emverify:", err)
		return 2
	}
	data, err := auditlog.ReadFile(flags.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "emverify:", err)
		return 2
	}
	var prev []byte
	if *previous != "" {
		if prev, err = auditlog.ReadFile(*previous); err != nil {
			fmt.Fprintln(stderr, "emverify: --previous:", err)
			return 2
		}
	}
	rep, _ := auditlog.Verify(data, trust, prev)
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

// auditTrust reads the trust material of `emverify audit`.
func auditTrust(keys []string, keyHistory string, roots []string) (auditlog.Trust, error) {
	var pems [][]byte
	for _, k := range keys {
		b, err := os.ReadFile(filepath.Clean(k))
		if err != nil {
			return auditlog.Trust{}, err
		}
		pems = append(pems, b)
	}
	var history []byte
	if keyHistory != "" {
		b, err := os.ReadFile(filepath.Clean(keyHistory))
		if err != nil {
			return auditlog.Trust{}, err
		}
		history = b
	}
	var pool *x509.CertPool
	if len(roots) > 0 {
		pool = x509.NewCertPool()
		for _, r := range roots {
			b, err := os.ReadFile(filepath.Clean(r))
			if err != nil {
				return auditlog.Trust{}, err
			}
			if !pool.AppendCertsFromPEM(b) {
				return auditlog.Trust{}, fmt.Errorf("%s: no certificates", r)
			}
		}
	}
	return auditlog.LoadTrust(pems, history, pool)
}
