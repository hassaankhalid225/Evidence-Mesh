package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
)

const grantsUsage = /* #nosec G101 -- usage text, not a credential */ `usage: emctl grants new    --name NAME --file FILE [--run RUN_ID]... [--audit-log] (--subject SUB | --email ADDR | --token) [--expires 30d] [--store DIR]
       emctl grants list   --file FILE
       emctl grants revoke --name NAME --file FILE`

// cmdGrants manages External Auditor grants for emserver --auditor-grants (ADR-0013 §4, PRD
// FR-ADM-05): read-only access to the named runs (detail, report, PDF and pack) until an expiry.
// The holder is a signed-in person whose role is External Auditor (--subject or --email) or a
// grant token (--token), printed once; the file holds its SHA-256 only. Every grant expires
// (default 30 days, at most 365). Revoking records the time and keeps the line, so list shows it.
func cmdGrants(_ context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprintln(stderr, grantsUsage)
		return errUsage
	}
	sub := args[0]
	fs := flag.NewFlagSet("grants "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "", "grants file (JSON Lines; created with mode 0600)")
	name := fs.String("name", "", "grant name (1-64 of A-Z a-z 0-9 . _ -), shown in the server's log; kept after revocation")
	var runs stringList
	fs.Var(&runs, "run", "new: a run the auditor may read (run_ + 32 hex digits); repeatable")
	subject := fs.String("subject", "", "new: the auditor's ID token subject (sub claim); the roles file must give them External Auditor")
	email := fs.String("email", "", "new: the auditor's email address (matched only when the identity provider marks it verified)")
	token := fs.Bool("token", false, "new: mint a grant token (Bearer ema_…) instead of naming a signed-in person; printed once")
	auditLog := fs.Bool("audit-log", false, "new: also let the auditor view and export the organisation's audit log (audit:read, ADR-0021); --run is then optional")
	expires := fs.String("expires", "30d", "new: lifetime, in days (30d, at most 365d) or a Go duration (72h)")
	store := fs.String("store", "", "new: run store whose verified ledger must record every --run (recommended)")
	if err := fs.Parse(args[1:]); err != nil {
		return errors.Join(errUsage, err) // flag has printed the problem
	}
	newOnly := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "run", "subject", "email", "token", "expires", "store", "audit-log":
			newOnly = true
		}
	})
	needName := sub != "list"
	if fs.NArg() != 0 || *file == "" || needName != (*name != "") || (newOnly && sub != "new") {
		fmt.Fprintln(stderr, grantsUsage)
		return errUsage
	}
	switch sub {
	case "new":
		usage := func(err error) error {
			fmt.Fprintf(stderr, "emctl grants new: %v\n%s\n", err, grantsUsage)
			return errUsage
		}
		holders := 0
		for _, set := range []bool{*subject != "", *email != "", *token} {
			if set {
				holders++
			}
		}
		if holders != 1 {
			return usage(errors.New("give exactly one of --subject, --email and --token"))
		}
		norm, err := grant.NormalizeRuns(runs)
		// A grant with --audit-log may name no run; any other run list must normalise.
		if err != nil && (!*auditLog || len(runs) > 0) {
			return usage(err)
		}
		d, err := parseLifetime(*expires)
		if err == nil && d > grant.MaxLifetime {
			err = fmt.Errorf("--expires %q: a grant may last at most 365d", *expires)
		}
		if err != nil {
			return usage(err)
		}
		if *store != "" {
			if err := ledgerRecordsRuns(*store, norm); err != nil {
				return err
			}
		}
		now := time.Now()
		g, tok, err := grant.Add(*file, grant.Request{Name: *name, Subject: *subject, Email: *email, Token: *token,
			Runs: norm, AuditLog: *auditLog, Now: now, Expires: now.Add(d)})
		if err != nil {
			return err
		}
		if tok != "" {
			fmt.Fprintln(stdout, tok)
		}
		what := fmt.Sprintf("%d run(s)", len(g.Runs))
		if g.AuditLog {
			what += " and the organisation's audit log"
		}
		fmt.Fprintf(stderr, "Auditor grant %q created for %s: read-only access to %s until %s; recorded in %s.\n",
			g.Name, holderText(g), what, g.Expires, *file)
		if tok != "" {
			fmt.Fprintln(stderr, "Give the token above to the auditor over a secure channel now. It is shown only once and cannot be recovered; if it is lost, revoke the grant and create a new one.")
		} else {
			fmt.Fprintln(stderr, "The grant applies only while the server's roles file (--roles) gives this person the role External Auditor.")
		}
		if *store == "" && len(g.Runs) > 0 {
			fmt.Fprintln(stderr, "The runs were not checked against a store (--store); a run the ledger does not record answers 404.")
		}
		fmt.Fprintln(stderr, "Every view is recorded in emserver's tamper-evident audit log (ADR-0021).")
		return nil
	case "list":
		grants, err := grant.ReadFile(*file)
		if err != nil {
			return err
		}
		now := time.Now()
		for _, g := range grants {
			revoked := ""
			if g.Revoked != "" {
				revoked = "\trevoked " + g.Revoked
			}
			audit := ""
			if g.AuditLog {
				audit = "\taudit log"
			}
			fmt.Fprintf(stdout, "%s\t%s\t%s\tcreated %s\texpires %s%s\truns %s%s\n",
				g.Name, g.Status(now), holderText(g), g.Created, g.Expires, revoked, strings.Join(g.Runs, ","), audit)
		}
		return nil
	case "revoke":
		g, err := grant.Revoke(*file, *name, time.Now())
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Auditor grant %q revoked at %s; a running emserver refuses it on its next request.\n", g.Name, g.Revoked)
		return nil
	}
	fmt.Fprintf(stderr, "emctl grants: unknown subcommand %q\n%s\n", sub, grantsUsage)
	return errUsage
}

// holderText says who holds a grant, for the operator (the token itself is never shown).
func holderText(g grant.Grant) string {
	switch g.Holder() {
	case grant.HolderSubject:
		return "subject " + g.Subject
	case grant.HolderEmail:
		return "email " + g.Email
	default:
		return "grant token"
	}
}

// ledgerRecordsRuns checks that the store's ledger verifies and records every run.
func ledgerRecordsRuns(root string, runs []string) error {
	b, err := os.ReadFile(bundle.Store{Root: root}.LedgerPath())
	if err != nil {
		return fmt.Errorf("grants: store: %w", err)
	}
	l, err := drift.ReadJSONL(bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("grants: store: the ledger does not verify: %w", err)
	}
	recorded := map[string]bool{}
	for _, e := range l.Entries {
		if e.Observation.RunID != "" {
			recorded[e.Observation.RunID] = true
		}
	}
	for _, r := range runs {
		if !recorded[r] {
			return fmt.Errorf("grants: the store's ledger records no run %s", r)
		}
	}
	return nil
}
