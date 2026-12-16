package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

const changelogUsage = "usage: emctl changelog [--store DIR | --ledger FILE] [--watch-dir DIR] [--out DIR] [--delay 168h] [--as-of RFC3339] [--site-url URL]"

// cmdChangelog writes the public provider changelog (F-FEED-01, FR-FEED-01): confirmed drift that a
// named person attributed to the provider, after a publication delay, as changelog.html and
// changelog.json, and its public feeds (F-FEED-02): changelog.feed.json (JSON Feed 1.1) and, with
// --site-url, changelog.rss (RSS 2.0 needs the channel link). The ledger, change log and link log
// are verified first. It only writes files: publishing them is the founder's decision
// (docs/legal/OPEN_QUESTIONS.md #12).
func cmdChangelog(_ context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("changelog", flag.ContinueOnError)
	flags.SetOutput(stderr)
	store := flags.String("store", ".em/store", "run store whose drift ledger is used")
	ledgerPath := flags.String("ledger", "", "drift ledger file (instead of --store)")
	watchDir := flags.String("watch-dir", "", "change watcher directory with the link log (default: <store>/watch)")
	out := flags.String("out", ".", "directory for changelog.html and changelog.json")
	delay := flags.Duration("delay", report.DefaultChangelogDelay, "publication delay: list a drift only this long after its confirmation")
	asOfFlag := flags.String("as-of", "", "compute the changelog as of this RFC 3339 time (default: now)")
	site := flags.String("site-url", "", "URL of the directory the files will be published in (ending in /): links in the feeds, and the RSS feed (needs it)")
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
	cl, err := buildChangelogFiles(path, dir, asOf, *delay)
	if err != nil {
		return err
	}
	if err := cl.feeds(*site); err != nil {
		return err
	}
	if err := cl.write(*out); err != nil {
		return err
	}
	if cl.rss == nil {
		// No stale RSS feed may stay next to the new files: remove one an earlier run with
		// --site-url left.
		if err := os.Remove(filepath.Join(*out, report.ChangelogRSSFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	c, held := cl.c, cl.held
	fmt.Fprintf(stdout, "provider changelog as of %s: %d entr%s (confirmations up to %s)\n", c.AsOf, len(c.Entries), map[bool]string{true: "y", false: "ies"}[len(c.Entries) == 1], c.Cutoff)
	fmt.Fprintf(stdout, "withheld: %d internal change(s), %d not attributed by a person, %d within the publication delay\n",
		held.InternalChange, held.NotAttributed, held.Delayed)
	fmt.Fprintf(stdout, "wrote %s and %s (not published: publishing is the founder's decision, legal question #12)\n",
		filepath.Join(*out, "changelog.html"), filepath.Join(*out, "changelog.json"))
	if cl.rss == nil {
		fmt.Fprintf(stdout, "feeds: %s (no RSS feed: it needs --site-url)\n", filepath.Join(*out, report.ChangelogJSONFeedFile))
	} else {
		fmt.Fprintf(stdout, "feeds: %s and %s\n", filepath.Join(*out, report.ChangelogJSONFeedFile), filepath.Join(*out, report.ChangelogRSSFile))
	}
	return nil
}

// changelogFiles is a computed changelog and its files, rendered but not yet written. The feeds
// are set by feeds; rss stays nil without a site URL.
type changelogFiles struct {
	c             *report.Changelog
	held          report.ChangelogWithheld
	json, html    []byte
	feedJSON, rss []byte
}

// feeds renders the public feeds of the changelog (F-FEED-02): the JSON Feed always, the RSS feed
// only with a site URL (RSS requires the channel link).
func (f *changelogFiles) feeds(site string) error {
	j, err := report.ChangelogJSONFeed(f.c, site)
	if err != nil {
		return err
	}
	f.feedJSON, f.rss = j, nil
	if site != "" {
		if f.rss, err = report.ChangelogRSS(f.c, site); err != nil {
			return err
		}
	}
	return nil
}

// errNoLinkLog is returned when the change watcher has no link log yet.
var errNoLinkLog = errors.New("the changelog needs the change watcher's link log: record a link with `emctl watch link` (the first link creates it)")

// buildChangelogFiles verifies the ledger, change log and link log and renders the changelog as
// of asOf. It writes nothing. The same inputs, asOf and delay give the same bytes.
func buildChangelogFiles(ledgerPath, watchDir string, asOf time.Time, delay time.Duration) (*changelogFiles, error) {
	// Attribution comes only from the link log, so a changelog without one would always be empty.
	if _, err := os.Stat(watch.LinkLogPath(watchDir)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w; %s does not exist", errNoLinkLog, watch.LinkLogPath(watchDir))
		}
		return nil, fmt.Errorf("link log: %w", err)
	}
	l, err := drift.LoadFile(ledgerPath, drift.DefaultPolicy)
	if err != nil {
		return nil, fmt.Errorf("ledger: %w", err)
	}
	cs, err := watch.LoadChanges(watchDir)
	if err != nil {
		return nil, fmt.Errorf("change log: %w", err)
	}
	ls, err := watch.LoadLinks(watchDir)
	if err != nil {
		return nil, fmt.Errorf("link log: %w", err)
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
	c, held, err := report.BuildChangelog(l, changes, links, asOf, delay)
	if err != nil {
		return nil, err
	}
	j, err := report.ChangelogJSON(c)
	if err != nil {
		return nil, err
	}
	h, err := report.RenderChangelogHTML(c)
	if err != nil {
		return nil, err
	}
	return &changelogFiles{c: c, held: held, json: j, html: h}, nil
}

// write writes changelog.html, the feeds (when rendered), then changelog.json, into out, each
// atomically. The JSON goes last: when it is there, the files next to it were written from the
// same changelog.
func (f *changelogFiles) write(out string) error {
	if err := os.MkdirAll(out, 0o750); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(out, "changelog.html"), f.html); err != nil {
		return err
	}
	if f.feedJSON != nil {
		if err := writeFileAtomic(filepath.Join(out, report.ChangelogJSONFeedFile), f.feedJSON); err != nil {
			return err
		}
	}
	if f.rss != nil {
		if err := writeFileAtomic(filepath.Join(out, report.ChangelogRSSFile), f.rss); err != nil {
			return err
		}
	}
	return writeFileAtomic(filepath.Join(out, "changelog.json"), f.json)
}

// writeFileAtomic writes data to a temporary file in path's directory, syncs it and renames it
// over path, so a reader sees the old or the new content, never a partial file.
func writeFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // no-op after a successful rename
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
