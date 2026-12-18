package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

const watchUsage = `usage:
  emctl watch poll    [--sources FILE] [--dir DIR] [--backfill 720h]
  emctl watch list    [--dir DIR] [--candidates]
  emctl watch suggest [--dir DIR] --ledger FILE [--window 168h]
  emctl watch link    [--dir DIR] --change ID --stream S --signature SIG --type documented|undocumented|candidate --linker NAME --rationale TEXT
  emctl watch feed    [--dir DIR] --ledger FILE --out FILE [--name NAME] [--format atom|json|rss] [--link URL] [--self URL] [--app-url URL]`

// cmdWatch is the change watcher (M6): poll provider change publications, list change entries,
// suggest and record links to drift, and render the drift feed.
func cmdWatch(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprintln(stderr, watchUsage)
		return errUsage
	}
	fs := flag.NewFlagSet("watch "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".em/watch", "watch directory (change log, link log, per-source state)")
	switch args[0] {
	case "poll":
		sources := fs.String("sources", "fixtures/watch/sources.yaml", "sources file (kind WatchSources)")
		backfill := fs.Duration("backfill", 30*24*time.Hour, "on a source's first poll, record feed items published within this long")
		if err := parseNoArgs(fs, args[1:], stderr); err != nil {
			return err
		}
		srcs, err := watch.LoadSources(*sources)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(*dir, 0o700); err != nil {
			return err
		}
		w := &watch.Watcher{Dir: *dir, Fetcher: watch.HTTPFetcher{}, Backfill: *backfill}
		res, err := w.Poll(ctx, srcs, time.Now())
		if err != nil {
			return err
		}
		failed := 0
		for _, r := range res {
			switch {
			case r.Err != "":
				failed++
				fmt.Fprintf(stdout, "%-22s FAILED  %s\n", r.Source, r.Err)
			case r.NotModified:
				fmt.Fprintf(stdout, "%-22s not modified\n", r.Source)
			default:
				note := ""
				if r.Baseline {
					note = " (first poll: baseline)"
				}
				fmt.Fprintf(stdout, "%-22s %d new, %d drift candidate(s)%s\n", r.Source, r.New, r.Candidates, note)
			}
		}
		if failed > 0 {
			// The start of each failure episode is in the source-event log once; `emctl alerts`
			// (or `emctl schedule --alerts --watch-sources`) sends it as an ops alert (FR-WAT-01).
			fmt.Fprintf(stdout, "failure episodes are recorded in %s; emctl alerts --watch-dir %s sends them as ops alerts\n",
				watch.SourceEventLogPath(*dir), *dir)
			return fmt.Errorf("%d source(s) could not be polled; the others were recorded", failed)
		}
		return nil
	case "list":
		cand := fs.Bool("candidates", false, "only drift candidates")
		if err := parseNoArgs(fs, args[1:], stderr); err != nil {
			return err
		}
		changes, err := watch.LoadChanges(*dir)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "change log %s: %d entries, hash chain verified\n", watch.ChangeLogPath(*dir), len(changes))
		for _, c := range changes {
			if *cand && len(c.Candidate) == 0 {
				continue
			}
			date := c.Published
			if date == "" {
				date = c.ObservedAt
			}
			fmt.Fprintf(stdout, "%s  %-10s %-20s %s\n", c.ID, day(date), c.Source, c.Title)
			for _, r := range c.Candidate {
				fmt.Fprintf(stdout, "    candidate: %s\n", r)
			}
		}
		return nil
	case "suggest":
		ledger := fs.String("ledger", "", "drift ledger whose events are matched")
		window := fs.Duration("window", 7*24*time.Hour, "match change entries dated within this long of a drift event")
		if err := parseNoArgs(fs, args[1:], stderr); err != nil {
			return err
		}
		changes, events, err := changesAndEvents(*dir, *ledger)
		if err != nil {
			return err
		}
		sug := watch.Suggest(changes, events, *window)
		fmt.Fprintf(stdout, "%d machine suggestion(s) (%s). A suggestion is not a link: confirm with `emctl watch link`.\n", len(sug), watch.SuggestionRule)
		for _, s := range sug {
			fmt.Fprintf(stdout, "%s  %s  %s\n    change: %s\n    %s\n", s.ChangeID, s.Stream, s.Signature, s.Change, s.Basis)
		}
		return nil
	case "link":
		var l watch.Link
		fs.StringVar(&l.ChangeID, "change", "", "change entry ID")
		fs.StringVar(&l.Stream, "stream", "", "drift stream")
		fs.StringVar(&l.Signature, "signature", "", "drift signature")
		fs.StringVar(&l.Type, "type", "", "documented, undocumented or candidate")
		fs.StringVar(&l.Linker, "linker", "", "your name (recorded)")
		fs.StringVar(&l.Rationale, "rationale", "", "why the change relates to the drift (recorded)")
		fs.BoolVar(&l.FromSuggestion, "from-suggestion", false, "the link confirms a machine suggestion")
		if err := parseNoArgs(fs, args[1:], stderr); err != nil {
			return err
		}
		changes, err := watch.LoadChanges(*dir)
		if err != nil {
			return err
		}
		l.At = time.Now().UTC().Format(time.RFC3339)
		if err := watch.RecordLink(*dir, l, changes); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "link recorded in %s: change %s %s %s/%s by %s\n", watch.LinkLogPath(*dir), l.ChangeID, l.Type, l.Stream, l.Signature, l.Linker)
		return nil
	case "feed":
		ledger := fs.String("ledger", "", "drift ledger")
		out := fs.String("out", "", "feed file to write")
		name := fs.String("name", "default", "feed name (part of its ID)")
		format := fs.String("format", "atom", "atom (Atom 1.0), json (JSON Feed 1.1) or rss (RSS 2.0); all hold the same items")
		var site watch.FeedSite
		fs.StringVar(&site.Home, "link", "", "absolute URL of the web site the feed belongs to (required for rss)")
		fs.StringVar(&site.Self, "self", "", "absolute URL the feed will be published at (its self link)")
		fs.StringVar(&site.App, "app-url", "", "base URL of the EvidenceMesh web app: each drift item links to its issue page there")
		if err := parseNoArgs(fs, args[1:], stderr); err != nil {
			return err
		}
		site.App = strings.TrimRight(site.App, "/")
		var render func(string, []drift.Event, []watch.Change, []watch.Link) ([]byte, error)
		switch *format {
		case "atom":
			render = func(n string, ev []drift.Event, ch []watch.Change, l []watch.Link) ([]byte, error) {
				return watch.RenderDriftFeed(n, site, ev, ch, l)
			}
		case "json":
			render = func(n string, ev []drift.Event, ch []watch.Change, l []watch.Link) ([]byte, error) {
				return watch.RenderDriftJSONFeed(n, site, ev, ch, l)
			}
		case "rss":
			if site.Home == "" {
				fmt.Fprintln(stderr, "--format rss needs --link (RSS requires the web site's URL)")
				return errUsage
			}
			render = func(n string, ev []drift.Event, ch []watch.Change, l []watch.Link) ([]byte, error) {
				return watch.RenderDriftRSS(n, site, ev, ch, l)
			}
		default:
			fmt.Fprintf(stderr, "unknown --format %q (atom, json or rss)\n", *format)
			return errUsage
		}
		if *out == "" {
			fmt.Fprintln(stderr, watchUsage)
			return errUsage
		}
		changes, events, err := changesAndEvents(*dir, *ledger)
		if err != nil {
			return err
		}
		links, err := watch.LoadLinks(*dir)
		if err != nil {
			return err
		}
		b, err := render(*name, events, changes, links)
		if err != nil {
			return err
		}
		if err := os.WriteFile(*out, b, 0o600); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "drift feed (%s) written to %s (%d bytes)\n", *format, *out, len(b))
		return nil
	}
	fmt.Fprintln(stderr, watchUsage)
	return errUsage
}

func parseNoArgs(fs *flag.FlagSet, args []string, stderr io.Writer) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, watchUsage)
		return errUsage
	}
	return nil
}

func day(s string) string {
	if d, _, ok := strings.Cut(s, "T"); ok {
		return d
	}
	return s
}

// changesAndEvents loads the change log and every drift event of a ledger (both verified).
func changesAndEvents(dir, ledger string) ([]watch.Change, []drift.Event, error) {
	if ledger == "" {
		return nil, nil, errors.New("--ledger is required")
	}
	changes, err := watch.LoadChanges(dir)
	if err != nil {
		return nil, nil, err
	}
	l, err := drift.LoadFile(ledger, drift.DefaultPolicy)
	if err != nil {
		return nil, nil, fmt.Errorf("ledger: %w", err)
	}
	var events []drift.Event
	for _, e := range l.Entries {
		events = append(events, e.Events...)
	}
	return changes, events, nil
}
