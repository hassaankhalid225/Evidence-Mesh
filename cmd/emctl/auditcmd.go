package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog/pgaudit"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// emctl audit: the operator side of emserver's tamper-evident audit log (ADR-0021).
//
//	head        sign the log's current tree head now (on demand) and write it: publish heads
//	            where they cannot be quietly rewritten, and later exports are checked against them
//	export      write the whole log with a tree head signed over it (as GET /api/v1/audit/export)
//	verify      verify an export or head offline (the same checks as `emverify audit`)
//	consistency prove that a later export extends an earlier export or head (RFC 6962)
//
// head and export read the log where emserver keeps it: --log FILE (the file emserver --audit-log
// or an organisation's auditLog names) or --dsn-env NAME (emserver --audit-dsn-env), with --org
// naming the organisation ("default" for a single store, "_server" for a multi-organisation
// server's own log). They only read the log; nothing is appended.

const auditCmdUsage = `usage: emctl audit head    (--log FILE | --dsn-env NAME) [--org ID] (--key FILE | --kms-key KEY) [--out FILE]
       emctl audit export  (--log FILE | --dsn-env NAME) [--org ID] (--key FILE | --kms-key KEY) [--out FILE]
       emctl audit verify  --key PUB.pem [--key-history FILE] [--tsa-root ROOT.pem]... [--previous EARLIER] [--json] FILE
       emctl audit consistency --key PUB.pem [--key-history FILE] [--out FILE] OLD NEW`

func cmdAudit(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprintln(stderr, auditCmdUsage)
		return errUsage
	}
	switch args[0] {
	case "head", "export":
		return auditSign(ctx, args[0], args[1:], stdout, stderr)
	case "verify":
		return auditVerify(args[1:], stdout, stderr)
	case "consistency":
		return auditConsistency(args[1:], stdout, stderr)
	}
	fmt.Fprintln(stderr, auditCmdUsage)
	return errUsage
}

// auditSign is `emctl audit head` and `emctl audit export`.
func auditSign(ctx context.Context, sub string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("audit "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	logFile := fs.String("log", "", "the audit log file (emserver --audit-log, or an organisation's auditLog)")
	dsnEnv := fs.String("dsn-env", "", "read the log from PostgreSQL instead: name of the environment variable holding the connection string (emserver --audit-dsn-env; never a flag, never printed)")
	org := fs.String("org", "default", `the organisation whose log it is ("default" for a single store; "`+auditlog.ServerOrg+`" for a multi-organisation server's own log)`)
	keyPath := fs.String("key", "", "Ed25519 private key (PEM) that signs the tree head (emserver --audit-key)")
	kmsKey := fs.String("kms-key", "", "sign with this AWS KMS Ed25519 key instead (key ID, ARN or alias; credentials from the standard AWS chain)")
	out := fs.String("out", "", "write here (default: standard output)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || (*logFile == "") == (*dsnEnv == "") || (*keyPath == "") == (*kmsKey == "") {
		fmt.Fprintln(stderr, auditCmdUsage)
		return errUsage
	}
	if !auditlog.ValidOrg(*org) {
		return fmt.Errorf("--org %q is not an organisation ID", *org)
	}
	var store auditlog.Store
	if *logFile != "" {
		// OpenFile creates a missing file; a reader must not.
		if _, err := os.Stat(*logFile); err != nil {
			return fmt.Errorf("--log: %w", err)
		}
		f, err := auditlog.OpenFile(*logFile, *org)
		if err != nil {
			return err
		}
		store = f
	} else {
		if !envName.MatchString(*dsnEnv) {
			return errors.New("--dsn-env takes the NAME of an environment variable (letters, digits, _), not a connection string")
		}
		dsn := os.Getenv(*dsnEnv)
		if dsn == "" {
			return fmt.Errorf("--dsn-env: environment variable %s is empty or not set", *dsnEnv)
		}
		db, err := pgaudit.Open(ctx, dsn)
		if err != nil {
			return fmt.Errorf("audit database from $%s: %w", *dsnEnv, err)
		}
		defer db.Close()
		s, err := db.Log(*org)
		if err != nil {
			return err
		}
		store = s
	}
	var signer evidence.Signer
	var err error
	if *kmsKey != "" {
		signer, err = openKMSSigner(ctx, *kmsKey)
	} else {
		signer, err = evidence.LoadFileSigner(filepath.Clean(*keyPath))
	}
	if err != nil {
		return err
	}
	l := auditlog.New(store)
	var data []byte
	var th auditlog.TreeHead
	if sub == "head" {
		var h *auditlog.Head
		if h, th, err = l.SignedHead(ctx, signer, time.Now()); err == nil {
			data, err = auditlog.MarshalHead(h)
		}
	} else {
		var x *auditlog.Export
		if x, th, err = l.Export(ctx, signer, time.Now()); err == nil {
			data, err = auditlog.MarshalExport(x)
		}
	}
	if err != nil {
		return err
	}
	if *out == "" {
		_, err = stdout.Write(data)
		return err
	}
	if err := writeFileAtomic(*out, data); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "audit %s of organisation %s written to %s: %d entries, root %s, key %s\n", sub, th.Organisation, *out, th.TreeSize, th.RootHash, signer.KeyID())
	if sub == "head" {
		fmt.Fprintln(stdout, "Keep or publish it where it cannot be quietly rewritten; a later export is checked against it with: emverify audit --previous HEAD --key PUB.pem EXPORT")
	}
	return nil
}

// errVerifyFailed makes emctl exit 1 after printing a failed report.
var errVerifyFailed = errors.New("audit verification failed")

// auditVerifyFlags are the trust flags of verify and consistency.
type auditVerifyFlags struct {
	keys, roots stringList
	history     *string
}

func newAuditVerifyFlags(fs *flag.FlagSet) *auditVerifyFlags {
	f := &auditVerifyFlags{}
	fs.Var(&f.keys, "key", "independently obtained public key (PEM) that signs the tree heads, or the root key of --key-history; repeatable")
	fs.Var(&f.roots, "tsa-root", "trusted RFC 3161 TSA root certificate (PEM) for a time-stamped key history; repeatable")
	f.history = fs.String("key-history", "", "the publisher's key history (history.jsonl), obtained independently (check A04)")
	return f
}

func (f *auditVerifyFlags) trust() (auditlog.Trust, error) {
	var pems [][]byte
	for _, k := range f.keys {
		b, err := os.ReadFile(filepath.Clean(k))
		if err != nil {
			return auditlog.Trust{}, err
		}
		pems = append(pems, b)
	}
	var history []byte
	if *f.history != "" {
		b, err := os.ReadFile(filepath.Clean(*f.history))
		if err != nil {
			return auditlog.Trust{}, err
		}
		history = b
	}
	var pool *x509.CertPool
	if len(f.roots) > 0 {
		pool = x509.NewCertPool()
		for _, r := range f.roots {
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

// auditVerify is `emctl audit verify`: emverify audit's checks, for operators who have emctl.
func auditVerify(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("audit verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	tf := newAuditVerifyFlags(fs)
	previous := fs.String("previous", "", "an earlier export or head of the same organisation (check A07: this log extends it)")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, auditCmdUsage)
		return errUsage
	}
	trust, err := tf.trust()
	if err != nil {
		return err
	}
	data, err := auditlog.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	var prev []byte
	if *previous != "" {
		if prev, err = auditlog.ReadFile(*previous); err != nil {
			return fmt.Errorf("--previous: %w", err)
		}
	}
	rep, _ := auditlog.Verify(data, trust, prev)
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			return err
		}
	} else {
		fmt.Fprint(stdout, rep.Text())
	}
	if !rep.OK {
		return errVerifyFailed
	}
	return nil
}

// auditConsistency is `emctl audit consistency OLD NEW`: both files must verify; then the RFC
// 6962 consistency proof from OLD's tree head to NEW's is built from NEW's entries, checked
// against both signed roots, and written (it can be re-checked without the entries).
func auditConsistency(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("audit consistency", flag.ContinueOnError)
	fs.SetOutput(stderr)
	tf := newAuditVerifyFlags(fs)
	out := fs.String("out", "", "write the consistency proof here (default: standard output)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		fmt.Fprintln(stderr, auditCmdUsage)
		return errUsage
	}
	trust, err := tf.trust()
	if err != nil {
		return err
	}
	var vs [2]*auditlog.Verified
	for i, p := range fs.Args() {
		data, err := auditlog.ReadFile(p)
		if err != nil {
			return err
		}
		rep, v := auditlog.Verify(data, trust, nil)
		if !rep.OK {
			fmt.Fprintf(stderr, "%s does not verify:\n%s", p, rep.Text())
			return errVerifyFailed
		}
		vs[i] = v
	}
	cp, err := auditlog.Consistency(vs[0], vs[1])
	if err != nil {
		return fmt.Errorf("%w: %w", errVerifyFailed, err)
	}
	b, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if *out == "" {
		_, err = stdout.Write(b)
		return err
	}
	if err := writeFileAtomic(*out, b); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "consistent: the log of %s (%d entries) is a prefix of %s (%d entries); proof written to %s\n",
		fs.Arg(0), cp.FirstSize, fs.Arg(1), cp.SecondSize, *out)
	return nil
}
