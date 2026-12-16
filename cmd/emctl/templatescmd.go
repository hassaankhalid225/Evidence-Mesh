package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/templates"
)

const templatesUsage = `usage: emctl templates --out DIR [--pack DIR]... [--period DIR]
                       [--stream S --signature SIG [--store DIR | --ledger FILE]]
                       [--watch-dir DIR [--change-id ID]...]
                       [--key PUB.pem] [--tsa-root ROOT.pem] [--key-history FILE]

Writes the customer templates (FR-EVD-10) as DOCX and Markdown, plus templates.json with the
SHA-256 of each file: end-user requirements, statement of validation/verification completion
(FSR Code 24.13), change impact assessment (24.9.18) and reviewer attestation. Facts are copied
only from input that verifies; every assessment, decision and signature field is left empty.

  --pack, --period          validation data packs (verified; a pack that does not verify is refused)
  --stream, --signature     the drift issue that pre-fills the impact assessment; its transitions
                            come from --store (ledger and run packs verified), --ledger, or the
                            --period pack
  --watch-dir, --change-id  provider change entries from the change watcher's verified log; with
                            --stream, the entries linked to the issue are added`

// stringList is a repeatable string flag.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// cmdTemplates writes the customer templates (FR-EVD-10, F-DRF-07).
func cmdTemplates(_ context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("templates", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, templatesUsage) }
	out := fs.String("out", "", "directory to write the templates into (existing files are never overwritten)")
	var packs, changeIDs stringList
	fs.Var(&packs, "pack", "run evidence pack used as validation data (repeatable)")
	period := fs.String("period", "", "period pack used as validation data (from `emctl bundle`)")
	stream := fs.String("stream", "", "drift stream of the issue for the impact assessment")
	signature := fs.String("signature", "", "drift signature of the issue for the impact assessment")
	store := fs.String("store", "", "run store holding the issue's ledger and run packs")
	ledger := fs.String("ledger", "", "drift ledger holding the issue (instead of --store)")
	watchDir := fs.String("watch-dir", "", "change watcher directory")
	fs.Var(&changeIDs, "change-id", "change entry ID to include (repeatable; needs --watch-dir)")
	key := fs.String("key", "", "independently obtained publisher (root) public key (PEM)")
	root := fs.String("tsa-root", "", "trusted TSA root certificate (PEM)")
	history := fs.String("key-history", "", "independently obtained publisher key history (history.jsonl)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	usageErr := func(msg string) error {
		fmt.Fprintln(stderr, "emctl templates: "+msg)
		fmt.Fprintln(stderr, templatesUsage)
		return errUsage
	}
	switch {
	case fs.NArg() != 0:
		return usageErr("unexpected arguments")
	case *out == "":
		return usageErr("--out is required")
	case (*stream == "") != (*signature == ""):
		return usageErr("give --stream and --signature together")
	case *store != "" && *ledger != "":
		return usageErr("give at most one of --store and --ledger")
	case (*store != "" || *ledger != "") && *stream == "":
		return usageErr("--store and --ledger name where the drift issue is recorded; give --stream and --signature")
	case *stream != "" && *store == "" && *ledger == "" && *period == "":
		return usageErr("--stream needs --store, --ledger or --period")
	case len(changeIDs) > 0 && *watchDir == "":
		return usageErr("--change-id needs --watch-dir")
	case *watchDir != "" && len(changeIDs) == 0 && *stream == "":
		return usageErr("--watch-dir needs --change-id or --stream")
	}
	opts, err := verifyOptions(*key, *root, *history)
	if err != nil {
		return err
	}
	var in templates.Inputs
	for _, p := range packs {
		rf, err := templates.RunFromPack(p, opts)
		if err != nil {
			return err
		}
		in.Runs = append(in.Runs, rf)
	}
	var idx *bundle.Index
	if *period != "" {
		pf, x, err := templates.PeriodFromPack(*period, opts)
		if err != nil {
			return err
		}
		in.Period, idx = &pf, x
	}
	if *stream != "" {
		switch {
		case *store != "":
			in.Issue, err = templates.IssueFromStore(*store, *stream, *signature, opts)
		case *ledger != "":
			in.Issue, err = templates.IssueFromLedgerFile(*ledger, *stream, *signature)
		default:
			in.Issue, err = templates.IssueFromPeriod(idx, *stream, *signature)
		}
		if err != nil {
			return err
		}
	}
	if *watchDir != "" {
		if in.Changes, in.Links, err = templates.FromWatch(*watchDir, changeIDs, in.Issue); err != nil {
			return err
		}
	}
	ix, err := templates.Write(*out, in)
	if err != nil {
		return err
	}
	facts := fmt.Sprintf("%d run pack(s)", len(ix.Inputs.RunPacks))
	if ix.Inputs.Period != nil {
		facts += ", period pack " + ix.Inputs.Period.BundleID
	}
	if in.Issue != nil {
		facts += fmt.Sprintf(", drift issue with %d recorded transition(s)", len(in.Issue.Events))
	}
	facts += fmt.Sprintf(", provider change entries: %d", len(in.Changes))
	fmt.Fprintf(stdout, "wrote %d files to %s (4 templates as DOCX and Markdown, and %s)\n", len(ix.Files)+1, *out, templates.IndexFileName)
	fmt.Fprintf(stdout, "facts from verified input: %s\n", facts)
	fmt.Fprintln(stdout, "To be completed and signed by the customer: every assessment, decision and signature field is empty.")
	return nil
}
