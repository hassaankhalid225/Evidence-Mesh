package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hassaankhalid225/evidence-mesh/internal/changeevent"
)

const changeEventUsage = `usage: emctl changeevent (--store DIR | --ledger FILE) --stream S --signature SIG
                         [--watch-dir DIR] [--out DIR]
                         [--key PUB.pem] [--tsa-root ROOT.pem] [--key-history FILE]

Writes the Change Event of one drift issue (PRD FR-DRF-08) as change-event-<id>.json (schema
change-event/v1) and change-event-<id>.html, for the customer's own change impact assessment.
Built only from verified input: the drift ledger (hash chain and replay), with --store the run
pack of every run that recorded a transition of the issue (offline verifier checks, matched to the
ledger), and with --watch-dir the change watcher's change log and link log. Anything that does not
verify is refused and nothing is written. Every customer-decision field is empty.

  --store DIR      run store: its ledger.jsonl and run packs
  --ledger FILE    a ledger file alone (run packs are not checked; the event says so)
  --watch-dir DIR  change watcher directory: adds the provider change entries linked to the issue
  --out DIR        output directory (default .); the two files are replaced if present`

// cmdChangeEvent writes the Change Event of one drift issue (F-DRF-07, FR-DRF-08).
func cmdChangeEvent(_ context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("changeevent", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, changeEventUsage) }
	store := fs.String("store", "", "run store holding the issue's ledger and run packs")
	ledger := fs.String("ledger", "", "drift ledger holding the issue (instead of --store)")
	stream := fs.String("stream", "", "drift stream of the issue")
	signature := fs.String("signature", "", "drift signature of the issue")
	watchDir := fs.String("watch-dir", "", "change watcher directory")
	out := fs.String("out", ".", "directory for change-event-<id>.json and .html")
	key := fs.String("key", "", "independently obtained publisher (root) public key (PEM)")
	root := fs.String("tsa-root", "", "trusted TSA root certificate (PEM)")
	history := fs.String("key-history", "", "independently obtained publisher key history (history.jsonl)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	usageErr := func(msg string) error {
		fmt.Fprintln(stderr, "emctl changeevent: "+msg)
		fmt.Fprintln(stderr, changeEventUsage)
		return errUsage
	}
	switch {
	case fs.NArg() != 0:
		return usageErr("unexpected arguments")
	case (*store == "") == (*ledger == ""):
		return usageErr("give exactly one of --store and --ledger")
	case *stream == "" || *signature == "":
		return usageErr("--stream and --signature are required")
	case *ledger != "" && (*key != "" || *root != "" || *history != ""):
		return usageErr("--key, --tsa-root and --key-history verify run packs; they need --store")
	case *out == "":
		return usageErr("--out must not be empty")
	}
	if *watchDir != "" {
		// A mistyped directory must not read as "no links recorded".
		if st, err := os.Stat(*watchDir); err != nil || !st.IsDir() {
			return fmt.Errorf("--watch-dir %s: not a directory", *watchDir)
		}
	}
	var ev *changeevent.ChangeEvent
	if *store != "" {
		opts, err := verifyOptions(*key, *root, *history)
		if err != nil {
			return err
		}
		if ev, err = changeevent.FromStore(*store, *stream, *signature, *watchDir, opts); err != nil {
			return err
		}
	} else {
		var err error
		if ev, err = changeevent.FromLedgerFile(*ledger, *stream, *signature, *watchDir); err != nil {
			return err
		}
	}
	// Both renderings are made (and checked) before anything is written.
	js, err := changeevent.JSON(ev)
	if err != nil {
		return err
	}
	page, err := changeevent.RenderHTML(ev)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o750); err != nil {
		return err
	}
	base := filepath.Join(*out, changeevent.FileStem(ev))
	for _, f := range []struct {
		ext string
		b   []byte
	}{{".json", js}, {".html", page}} {
		if err := writeFileAtomic(base+f.ext, f.b); err != nil {
			return err
		}
	}
	fmt.Fprintf(stdout, "change event %s: %s %s, status %s, open since %s (%s), %d transition(s), %d verified run pack(s), %d linked provider change(s)\n",
		ev.ID, ev.WhatChanged.Rule.ID, ev.WhatChanged.Rule.Name, ev.Status.Current, ev.Status.OpenSince, ev.Status.Age,
		len(ev.History), len(ev.Runs), len(ev.ProviderChanges.Links))
	fmt.Fprintf(stdout, "wrote %s.json and %s.html\n", base, base)
	fmt.Fprintln(stdout, "Every customer-decision field is empty: the assessment and the decision are the customer's.")
	return nil
}
