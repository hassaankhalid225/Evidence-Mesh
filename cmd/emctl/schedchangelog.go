package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/report"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// changelogWriter keeps the public provider changelog (F-FEED-01, `emctl changelog`) current from
// `emctl schedule --changelog-out` (docs/architecture/SCHEDULER.md §6). After a job it computes
// the changelog as of the scheduler clock and writes changelog.html and changelog.json only when
// they would say something other than the files already there, apart from the as-of time and the
// cutoff. It only writes files: publishing them is the founder's decision (legal question #12).
// Failures are printed and retried after the next job; they never stop test collection.
type changelogWriter struct {
	ledgerPath, watchDir, out string
	delay                     time.Duration
	stdout                    io.Writer
}

func newChangelogWriter(ledgerPath, watchDir, out string, delay time.Duration, stdout io.Writer) (*changelogWriter, error) {
	if delay < 0 {
		return nil, errors.New("--changelog-delay must not be negative")
	}
	// Checked at start-up so a wrong --watch-dir is a usage error, not a line in every pass.
	switch _, err := os.Stat(watch.LinkLogPath(watchDir)); {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("--changelog-out: %w; %s does not exist (or pass the watcher directory with --watch-dir)", errNoLinkLog, watch.LinkLogPath(watchDir))
	case err != nil:
		return nil, fmt.Errorf("--changelog-out: link log: %w", err)
	}
	return &changelogWriter{ledgerPath: ledgerPath, watchDir: watchDir, out: out, delay: delay, stdout: stdout}, nil
}

// maybeWrite computes the changelog as of now and writes it when its content changed. It reports
// whether it wrote the files.
func (w *changelogWriter) maybeWrite(now time.Time) bool {
	f, err := buildChangelogFiles(w.ledgerPath, w.watchDir, now, w.delay)
	if err != nil {
		fmt.Fprintf(w.stdout, "changelog not written (will retry): %v\n", err)
		return false
	}
	if w.unchanged(f) {
		return false
	}
	if err := f.write(w.out); err != nil {
		fmt.Fprintf(w.stdout, "changelog not written (will retry): %v\n", err)
		return false
	}
	c, held := f.c, f.held
	fmt.Fprintf(w.stdout, "changelog as of %s: %d entr%s; withheld %d internal change(s), %d not attributed by a person, %d within the publication delay -> %s (not published: publishing is the founder's decision, legal question #12)\n",
		c.AsOf, len(c.Entries), map[bool]string{true: "y", false: "ies"}[len(c.Entries) == 1],
		held.InternalChange, held.NotAttributed, held.Delayed, filepath.Join(w.out, "changelog.{html,json}"))
	return true
}

// unchanged reports whether the files in w.out already hold f apart from its as-of time and cutoff:
// f, given the as-of time and cutoff of the JSON on disk, renders to the bytes on disk. Anything
// else that changed (a ledger or link entry, an entry let through by the publication delay, a
// matrix cell that went stale, the delay, the renderer) makes the files differ, so they are
// rewritten. Unreadable or foreign files are rewritten too.
func (w *changelogWriter) unchanged(f *changelogFiles) bool {
	oldJSON, err := os.ReadFile(filepath.Join(w.out, "changelog.json")) // #nosec G304 -- operator-chosen output directory
	if err != nil {
		return false
	}
	oldHTML, err := os.ReadFile(filepath.Join(w.out, "changelog.html")) // #nosec G304 -- operator-chosen output directory
	if err != nil {
		return false
	}
	var prev report.Changelog
	if json.Unmarshal(oldJSON, &prev) != nil || prev.Schema != report.ChangelogSchema {
		return false
	}
	c := *f.c
	c.AsOf, c.Cutoff = prev.AsOf, prev.Cutoff
	j, err := report.ChangelogJSON(&c)
	if err != nil || !bytes.Equal(j, oldJSON) {
		return false
	}
	h, err := report.RenderChangelogHTML(&c)
	return err == nil && bytes.Equal(h, oldHTML)
}
