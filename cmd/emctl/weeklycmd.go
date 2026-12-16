package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/alert"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// cmdWeekly writes the Weekly Drift Report (FR-ALR-04) for one ISO week: per-stream status, drift
// transitions, open issues, gaps and the provider changes the watcher flagged that week. The
// ledger (and the change log, when there is one) is verified before anything is written.
func cmdWeekly(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("weekly", flag.ContinueOnError)
	flags.SetOutput(stderr)
	store := flags.String("store", ".em/store", "run store whose drift ledger is reported")
	ledgerPath := flags.String("ledger", "", "drift ledger file (instead of --store)")
	week := flags.String("week", "", "ISO week, e.g. 2026-W50 (default: the last complete week, UTC)")
	watchDir := flags.String("watch-dir", "", "change watcher directory (default: <store>/watch when it exists)")
	out := flags.String("out", ".", "directory for weekly-<week>.html, .json and .pdf")
	emailTo := flags.String("email-to", "", "also email the report (PDF and JSON attached) to these comma-separated addresses (needs --email-from and --smtp-addr)")
	smtp := addSMTPFlags(flags, "", "the report email")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: emctl weekly [--store DIR | --ledger FILE] [--week YYYY-Www] [--watch-dir DIR] [--out DIR] [--email-to ADDRS --email-from ADDR --smtp-addr HOST:PORT]")
		return errUsage
	}
	var em *alert.Email
	if *emailTo != "" {
		var err error
		if em, err = smtp.email(*emailTo); err != nil {
			return err
		}
	}
	if *week == "" {
		*week = report.LastCompleteWeek(time.Now())
	}
	path := *ledgerPath
	if path == "" {
		path = bundle.Store{Root: *store}.LedgerPath()
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	dir := *watchDir
	if dir == "" && *ledgerPath == "" {
		d, err := storeWatchDir(*store)
		if err != nil {
			return err
		}
		dir = d
	}
	w, base, err := writeWeekly(path, dir, *week, *out)
	if err != nil {
		return err
	}
	s := w.Summary
	fmt.Fprintf(stdout, "weekly drift report %s: %d stream(s): %d drift detected, %d under confirmation, %d pass, %d inconclusive, %d not tested; %d provider change(s)\n",
		w.Week, s.Streams, s.DriftDetected, s.UnderConfirmation, s.Pass, s.Inconclusive, s.NotTested, len(w.Changes))
	fmt.Fprintf(stdout, "wrote %s.html, %s.json and %s.pdf\n", base, base, base)
	if em != nil {
		// An explicit command sends every time it is run; the scheduler sends each week once.
		id, err := sendWeekly(ctx, em, base, time.Now())
		if err != nil {
			return fmt.Errorf("report written, email not sent: %w", err)
		}
		fmt.Fprintf(stdout, "emailed to %d recipient(s), Message-ID <%s@...>; record in %s\n", em.Recipients(), id, sentPath(base))
	}
	return nil
}

// storeWatchDir returns <store>/watch when it holds a change log, else "".
func storeWatchDir(store string) (string, error) {
	def := filepath.Join(store, "watch")
	_, err := os.Stat(watch.ChangeLogPath(def))
	switch {
	case err == nil:
		return def, nil
	case errors.Is(err, fs.ErrNotExist):
		return "", nil
	default:
		return "", fmt.Errorf("watch: %w", err)
	}
}

// writeWeekly verifies the ledger (and the change log in watchDir, when given), builds the report
// for week and writes <out>/weekly-<week>.html, .json and .pdf. It returns the report and the
// path without extension.
func writeWeekly(ledgerPath, watchDir, week, out string) (*report.Weekly, string, error) {
	l, err := drift.LoadFile(ledgerPath, drift.DefaultPolicy)
	if err != nil {
		return nil, "", fmt.Errorf("ledger: %w", err)
	}
	var changes []report.WeeklyChangeInput
	if watchDir != "" {
		cs, err := watch.LoadChanges(watchDir)
		if err != nil {
			return nil, "", fmt.Errorf("change log: %w", err)
		}
		for _, c := range cs {
			changes = append(changes, report.WeeklyChangeInput{ID: c.ID, Source: c.Source, Title: c.Title, Link: c.Link,
				Published: c.Published, ObservedAt: c.ObservedAt, Providers: c.Providers, Candidate: c.Candidate})
		}
	}
	w, err := report.BuildWeekly(l, week, changes, watchDir != "")
	if err != nil {
		return nil, "", err
	}
	j, err := report.WeeklyJSON(w)
	if err != nil {
		return nil, "", err
	}
	h, err := report.RenderWeeklyHTML(w)
	if err != nil {
		return nil, "", err
	}
	p, err := report.RenderWeeklyPDF(w)
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(out, 0o750); err != nil {
		return nil, "", err
	}
	base := filepath.Join(out, "weekly-"+w.Week)
	// Everything is rendered before anything is written. HTML first, then the JSON, which marks
	// the week as done for `emctl schedule --weekly-out`, then the PDF (if the PDF write fails,
	// maybeWeekly renders it again from the JSON).
	for _, f := range []struct {
		name string
		b    []byte
	}{{base + ".html", h}, {base + ".json", j}, {base + ".pdf", p}} {
		if err := os.WriteFile(f.name, f.b, 0o600); err != nil {
			return nil, "", err
		}
	}
	return w, base, nil
}

// fileWeeklyLock in a weekly report directory serialises the scheduler's report writing.
const fileWeeklyLock = ".weekly.lock"

// maybeWeekly writes the report of the last complete week (UTC) into out unless it is already
// there: run from `emctl schedule --weekly-out`, it produces one report each Monday (FR-ALR-04).
// With em it then emails that report once (`--weekly-email-to`). Failures are printed and retried
// after the next job; they never stop test collection.
func maybeWeekly(ctx context.Context, store, watchDir, out string, now time.Time, em *alert.Email, stdout io.Writer) {
	week := report.LastCompleteWeek(now)
	base := filepath.Join(out, "weekly-"+week)
	// Two schedulers writing into one report directory would write and email the same week
	// twice (ADR-0014). Whoever holds the lock does it; the other skips this time.
	if err := os.MkdirAll(out, 0o750); err != nil {
		fmt.Fprintf(stdout, "weekly   %s not written (will retry): %v\n", week, err)
		return
	}
	lock, ok, err := filelock.TryAcquire(filepath.Join(out, fileWeeklyLock))
	if err != nil || !ok {
		if err == nil {
			err = errors.New("another process is writing reports into " + out)
		}
		fmt.Fprintf(stdout, "weekly   %s skipped (will retry): %v\n", week, err)
		return
	}
	defer func() { _ = lock.Release() }()
	if !ensureWeekly(store, watchDir, out, week, base, stdout) || em == nil {
		return
	}
	switch _, err := os.Stat(sentPath(base)); {
	case err == nil:
		return // already sent
	case !errors.Is(err, fs.ErrNotExist):
		fmt.Fprintf(stdout, "weekly   %s email not sent (will retry): %v\n", week, err)
		return
	}
	id, err := sendWeekly(ctx, em, base, now)
	if err != nil {
		fmt.Fprintf(stdout, "weekly   %s email not sent (will retry): %v\n", week, err)
		return
	}
	fmt.Fprintf(stdout, "weekly   %s: emailed to %d recipient(s), Message-ID <%s@...>\n", week, em.Recipients(), id)
}

// ensureWeekly makes sure <base>.json and <base>.pdf exist for week, writing them when needed.
// It reports whether both are there.
func ensureWeekly(store, watchDir, out, week, base string, stdout io.Writer) bool {
	if _, err := os.Stat(base + ".json"); err == nil {
		if _, err := os.Stat(base + ".pdf"); err == nil {
			return true
		}
		// The JSON is there but the PDF is not (an interrupted write, or a report written before
		// PDF output existed): render the PDF from that JSON, so the two always agree.
		if err := weeklyPDFFromJSON(base); err != nil {
			fmt.Fprintf(stdout, "weekly   %s PDF not written (will retry): %v\n", week, err)
			return false
		}
		fmt.Fprintf(stdout, "weekly   %s: PDF written from the existing JSON -> %s.pdf\n", week, base)
		return true
	}
	if watchDir == "" {
		d, err := storeWatchDir(store)
		if err != nil {
			fmt.Fprintf(stdout, "weekly   %s not written (will retry): %v\n", week, err)
			return false
		}
		watchDir = d
	}
	w, base, err := writeWeekly(bundle.Store{Root: store}.LedgerPath(), watchDir, week, out)
	if err != nil {
		fmt.Fprintf(stdout, "weekly   %s not written (will retry): %v\n", week, err)
		return false
	}
	fmt.Fprintf(stdout, "weekly   %s: %d drift detected, %d under confirmation, %d not tested -> %s.html\n",
		week, w.Summary.DriftDetected, w.Summary.UnderConfirmation, w.Summary.NotTested, base)
	return true
}

// weeklyPDFFromJSON renders <base>.pdf from the report in <base>.json.
func weeklyPDFFromJSON(base string) error {
	b, err := os.ReadFile(base + ".json")
	if err != nil {
		return err
	}
	var w report.Weekly
	if err := json.Unmarshal(b, &w); err != nil {
		return fmt.Errorf("%s.json: %w", base, err)
	}
	if w.Schema != report.WeeklySchema {
		return fmt.Errorf("%s.json: schema %q, want %q", base, w.Schema, report.WeeklySchema)
	}
	p, err := report.RenderWeeklyPDF(&w)
	if err != nil {
		return err
	}
	return os.WriteFile(base+".pdf", p, 0o600)
}
