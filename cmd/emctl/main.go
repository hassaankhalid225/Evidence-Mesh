// Command emctl is the EvidenceMesh operator CLI.
//
//	emctl version
//	emctl keygen   --out DIR [--tsa-url URL]
//	emctl keys     show|init|rotate|revoke|add-kms|retire-file-key --dir DIR [...]
//	emctl fixtures validate [--tenant-domain D] [--allow-number N] PATH... | expand [--out FILE] PATH | schema
//	emctl fixtures register (--store DIR | --registry-dsn-env NAME) PATH... | list (--store DIR | --registry-dsn-env NAME) [--json]
//	emctl seed     [--fixtures PATH] [--out DIR] [--drift PROFILE] [--tenant DIR] [--namespace NS | --rotate run|day|week|month] [--keep-namespaces N] [demo's signing, --store, --ledger, --path-b, --requirement-profile flags]
//	emctl collect  [--out DIR]
//	emctl reconcile [--out DIR]
//	emctl run      (the flags of seed)
//	emctl tenant   list|reset --tenant DIR [...]
//	emctl demo     [--fixtures DIR] [--out DIR] [--drift PROFILE] [--key FILE | --kms-key KEY] [--tsa-url URL] [--ledger FILE | --store DIR]
//	emctl defects  [--fixtures DIR] [--out DIR] [--trials N] [--min-rate 0.95]
//	emctl schedule --spec FILE --store DIR [--once | --until DURATION] [--now RFC3339] [--kms-key KEY]
//	emctl bundle   --store DIR --out DIR [--from T] [--to T] [--streams a,b] [--key FILE | --kms-key KEY] [--tsa-url URL]
//	emctl heads    [--store DIR] [--out FILE] [--key FILE | --kms-key KEY] [--tsa-url URL]
//	emctl alerts   [--store DIR] [--webhook URL] [--secret-env NAME] [--chat slack|teams] [--email-to ADDRS] [--min-severity low] [--retries 3]
//	emctl alerts   history [--store DIR] [--state delivered|pending|failed] [--attempts] | redeliver --delivery ID [...]
//	emctl watch    poll|list|suggest|link|feed [...]
//	emctl weekly   [--store DIR | --ledger FILE] [--week YYYY-Www] [--watch-dir DIR] [--out DIR]
//	emctl tokens   new --name NAME --file FILE | list --file FILE | revoke --name NAME --file FILE
//	emctl grants   new --name NAME --file FILE [--run ID]... [--audit-log] (--subject S | --email E | --token) [--expires 30d] [--store DIR] | list --file FILE | revoke --name NAME --file FILE
//	emctl audit    head|export (--log FILE | --dsn-env NAME) [--org ID] (--key FILE | --kms-key KEY) [--out FILE] | verify --key PUB.pem [--previous F] FILE | consistency --key PUB.pem OLD NEW
//	emctl orgs     check --config FILE
//	emctl drift    [--ledger FILE]
//	emctl profiles
//	emctl report   --pack DIR | --period DIR [--previous DIR] [--heads FILE] [--format html|json] [--out FILE] [--pdf] [--key PUB.pem] [--tsa-root ROOT.pem] [--key-history FILE] [--as-of RFC3339]
//	emctl proof    --pack DIR|ZIP (--item KEY | --provider-id ID | --index N)... [--tree collection|ground-truth] [--out FILE] [--key PUB.pem] [--tsa-root ROOT.pem] [--key-history FILE]
//	emctl archive  renew PACK (--tsa-url URL | --dev-tsa DIR) [--key PUB.pem] [--tsa-root ROOT.pem]... | status PACK [--tsa-root ROOT.pem]... [--json]
//	emctl rules    [--write docs/architecture/RULES.md]
//	emctl limitations [--json | --write docs/methodology/LIMITATIONS.md]
//	emctl probe    caps [--coverage] [--provider sim] [--drift PROFILE] [--root DIR] [--json]
//	emctl changelog [--store DIR | --ledger FILE] [--watch-dir DIR] [--out DIR] [--delay 168h] [--as-of RFC3339] [--site-url URL]
//	emctl public   [--docs DIR] [--out DIR] [--key-history FILE --key ROOT.pub.pem --tsa-root PEM]
//	emctl templates --out DIR [--pack DIR]... [--period DIR] [--stream S --signature SIG [--store DIR | --ledger FILE]] [--watch-dir DIR [--change-id ID]...]
//	emctl changeevent (--store DIR | --ledger FILE) --stream S --signature SIG [--watch-dir DIR] [--out DIR]
//
// Everything here runs offline against the built-in simulated provider unless --tsa-url is given.
// Real provider connectors (Microsoft 365 first) plug into the same campaign pipeline.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

type command struct {
	name, summary string
	run           func(ctx context.Context, args []string, stdout, stderr io.Writer) error
}

func commands() []command {
	return []command{
		{"version", "print version", cmdVersion},
		{"keygen", "create an Ed25519 publisher key directory with a signed key history (refuses to overwrite)", cmdKeygen},
		{"keys", "show, start, rotate or revoke keys in a key directory's signed history, add an AWS KMS key to it, or retire the file key once KMS signs", cmdKeys},
		{"fixtures", "validate, register or list fixture sets: emctl fixtures validate|register|list|schema", cmdFixtures},
		{"profiles", "list simulated provider behaviour profiles (for demo --drift)", cmdProfiles},
		{"demo", "offline end-to-end run: seed -> plan -> collect -> reconcile -> signed pack", cmdDemo},
		{"seed", "step 1 of a run: seed fixture sets into the simulated tenant and sign each plan, into a run directory (--out)", cmdSeed},
		{"collect", "step 2 of a run: read the seed back and collect every set of a seeded run directory (--out)", cmdCollect},
		{"reconcile", "step 3 of a run: reconcile, seal and verify the signed packs of a collected run directory (--out)", cmdReconcile},
		{"run", "seed, collect and reconcile (sign) in one go, through a run directory (--out); same flags as seed", cmdRun},
		{"tenant", "list or reset the seed namespaces of a simulated tenant directory: emctl tenant list|reset", cmdTenant},
		{"defects", "run the seeded defect suite and report detection metrics", cmdDefects},
		{"schedule", "run test streams on a cadence into a run store, with confirmation re-collection", cmdSchedule},
		{"bundle", "build a signed period Validation Evidence Pack from a run store (every run in the period)", cmdBundle},
		{"heads", "sign and append the run store's current ledger head to its heads file (publish it daily)", cmdHeads},
		{"alerts", "send alerts for drift transitions and gaps recorded since the last delivery (text, signed webhook, Slack, Teams, email), with retries; history, redeliver", cmdAlerts},
		{"watch", "change watcher: poll provider changelogs and API descriptions, suggest and record links to drift, write the drift feed", cmdWatch},
		{"weekly", "write the Weekly Drift Report (HTML, JSON and PDF) for an ISO week from a verified ledger and change log", cmdWeekly},
		{"tokens", "create, list or revoke API tokens for emserver --api-tokens (the file holds hashes; a token is shown once)", cmdTokens},
		{"grants", "create, list or revoke External Auditor grants for emserver --auditor-grants: named runs, read-only, until an expiry", cmdGrants},
		{"audit", "emserver's tamper-evident audit log (ADR-0021): sign a tree head or export now, verify an export, prove one export extends another", cmdAudit},
		{"orgs", "check an organisations file for emserver --orgs: separate stores and credential files, no token in two organisations", cmdOrgs},
		{"drift", "verify a drift ledger and list open drift issues (--ledger FILE)", cmdDrift},
		{"report", "render an HTML validation report from a verified run pack (--pack) or period pack (--period); --pdf also writes it as PDF; --format json writes a period report as JSON", cmdReport},
		{"archive", "long-term archive: add an RFC 3161 archive timestamp over a pack and its earlier timestamps (renew), or check the chain and when renewal is due (status)", cmdArchive},
		{"proof", "export the inclusion proof of one item of a verified run pack, for `emverify --proof` (the other items are not disclosed)", cmdProof},
		{"rules", "print the reconciliation rule catalogue (--write FILE updates RULES.md)", cmdRules},
		{"recipes", "list, show or validate collection recipe documents (recipe/v1), or print their JSON Schema", cmdRecipes},
		{"limitations", "print the known-limitations registry (--json, or --write FILE updates LIMITATIONS.md)", cmdLimitations},
		{"probe", "silent-cap probes: run the simulator's (probe caps), or check that every registry cap has a probe (probe caps --coverage)", cmdProbe},
		{"changelog", "write the public provider changelog (HTML, JSON and its JSON Feed / RSS feeds): confirmed, person-attributed drift after a publication delay", cmdChangelog},
		{"public", "write the public methodology and known-limitations pages, and optionally the publisher key history page (static HTML, F-WEB-08, F-EVD-10); publishing them is the founder's decision", cmdPublic},
		{"templates", "write the customer templates (DOCX + Markdown), pre-filled with facts from verified packs, to be completed and signed by the customer", cmdTemplates},
		{"changeevent", "write the Change Event of one drift issue (JSON + HTML) from a verified ledger and run packs, for the customer's impact assessment", cmdChangeEvent},
	}
}

// errUsage marks errors that should exit with status 2.
var errUsage = errors.New("usage")

func main() { os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr)) }

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		usage(stderr)
		return 2
	}
	for _, c := range commands() {
		if c.name == args[0] {
			err := c.run(ctx, args[1:], stdout, stderr)
			switch {
			case err == nil:
				return 0
			case errors.Is(err, flag.ErrHelp), errors.Is(err, errUsage):
				return 2
			default:
				fmt.Fprintln(stderr, "emctl:", err)
				return 1
			}
		}
	}
	fmt.Fprintf(stderr, "emctl: unknown command %q\n\n", args[0])
	usage(stderr)
	return 2
}

func usage(w io.Writer) {
	var b strings.Builder
	b.WriteString("usage: emctl <command> [flags]\n\ncommands:\n")
	for _, c := range commands() {
		fmt.Fprintf(&b, "  %-9s %s\n", c.name, c.summary)
	}
	fmt.Fprint(w, b.String())
}
