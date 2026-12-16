package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

const changelogUsage = "usage: emctl changelog [--store DIR | --ledger FILE] [--watch-dir DIR] [--out DIR] [--delay 168h] [--as-of RFC3339]"

// cmdChangelog writes the public provider changelog (F-FEED-01, FR-FEED-01): confirmed drift that a
// named person attributed to the provider, after a publication delay, as changelog.html and
// changelog.json. The ledger, change log and link log are verified first. It only writes files:
// publishing them is the founder's decision (docs/legal/OPEN_QUESTIONS.md #12).
func cmdChangelog(_ context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("changelog", flag.ContinueOnError)
	flags.SetOutput(stderr)
	store := flags.String("store", ".em/store", "run store whose drift ledger is used")
	ledgerPath := flags.String("ledger", "", "drift ledger file (instead of --store)")
	watchDir := flags.String("watch-dir", "", "change watcher directory with the link log (default: <store>/watch)")
	out := flags.String("out", ".", "directory for changelog.html and changelog.json")
	delay := flags.Duration("delay", report.DefaultChangelogDelay, "publication delay: list a drift only this long after its confirmation")
	asOfFlag := flags.String("as-of", "", "compute the changelog as of this RFC 3339 time (default: now)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, changelogUsage)
		return errUsage
	}
	asOf := time.Now()
	if *asOfFlag != "" {
		t, err := time.Parse(time.RFC3339, *asOfFlag)
		if err != nil {
			return fmt.Errorf("--as-of: %w", err)
		}
		asOf = t
	}
	path := *ledgerPath
	if path == "" {
		path = bundle.Store{Root: *store}.LedgerPath()
	}
	dir := *watchDir
	if dir == "" {
		dir = filepath.Join(*store, "watch")
	}
	// Attribution comes only from the link log, so a changelog without one would always be empty.
	if _, err := os.Stat(watch.LinkLogPath(dir)); err != nil {
		return fmt.Errorf("the changelog needs the change watcher's link log (emctl watch link), %w", err)
	}
	l, err := drift.LoadFile(path, drift.DefaultPolicy)
	if err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	cs, err := watch.LoadChanges(dir)
	if err != nil {
		return fmt.Errorf("change log: %w", err)
	}
	ls, err := watch.LoadLinks(dir)
	if err != nil {
		return fmt.Errorf("link log: %w", err)
	}
	var changes []report.WeeklyChangeInput
	for _, c := range cs {
		changes = append(changes, report.WeeklyChangeInput{ID: c.ID, Source: c.Source, Title: c.Title, Link: c.Link,
			Published: c.Published, ObservedAt: c.ObservedAt, Providers: c.Providers, Candidate: c.Candidate})
	}
	var links []report.ChangelogLinkInput
	for _, x := range ls {
		links = append(links, report.ChangelogLinkInput{ChangeID: x.ChangeID, Type: x.Type, Stream: x.Stream, Signature: x.Signature, Linker: x.Linker, At: x.At})
	}
	c, held, err := report.BuildChangelog(l, changes, links, asOf, *delay)
	if err != nil {
		return err
	}
	j, err := report.ChangelogJSON(c)
	if err != nil {
		return err
	}
	h, err := report.RenderChangelogHTML(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o750); err != nil {
		return err
	}
	for name, b := range map[string][]byte{"changelog.json": j, "changelog.html": h} {
		if err := os.WriteFile(filepath.Join(*out, name), b, 0o600); err != nil {
			return err
		}
	}
	fmt.Fprintf(stdout, "provider changelog as of %s: %d entr%s (confirmations up to %s)\n", c.AsOf, len(c.Entries), map[bool]string{true: "y", false: "ies"}[len(c.Entries) == 1], c.Cutoff)
	fmt.Fprintf(stdout, "withheld: %d internal change(s), %d not attributed by a person, %d within the publication delay\n",
		held.InternalChange, held.NotAttributed, held.Delayed)
	fmt.Fprintf(stdout, "wrote %s and %s (not published: publishing is the founder's decision, legal question #12)\n",
		filepath.Join(*out, "changelog.html"), filepath.Join(*out, "changelog.json"))
	return nil
}
