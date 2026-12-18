package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/hassaankhalid225/evidence-mesh/internal/alert"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
)

// cmdAlertsHistory prints the delivery history (PRD FR-ALR-03): one line per delivery (alert ×
// destination) with its state, or with --attempts one line per attempt. It reads only; it sends
// nothing.
func cmdAlertsHistory(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("alerts history", flag.ContinueOnError)
	fs.SetOutput(stderr)
	store := fs.String("store", ".em/store", "run store whose delivery history to show")
	state := fs.String("state", "", "only deliveries in this state: delivered, pending or failed")
	delivery := fs.String("delivery", "", "only this delivery ID")
	attempts := fs.Bool("attempts", false, "one line per attempt, oldest first, instead of one per delivery")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: emctl alerts history [--store DIR] [--state delivered|pending|failed] [--delivery ID] [--attempts] [--json]")
		return errUsage
	}
	switch *state {
	case "", alert.StateDelivered, alert.StatePending, alert.StateFailed:
	default:
		return fmt.Errorf("unknown state %q (use delivered, pending or failed)", *state)
	}
	all, bad, err := alert.NewHistory(filepath.Join(*store, alert.FileHistory)).Read(nil)
	if err != nil {
		return err
	}
	deliveries := alert.Summarize(all)
	keep := map[string]bool{}
	var shown []alert.Delivery
	for _, d := range deliveries {
		if (*state == "" || d.State == *state) && (*delivery == "" || d.DeliveryID == *delivery) {
			keep[d.DeliveryID] = true
			shown = append(shown, d)
		}
	}
	var lines []alert.Attempt
	for _, a := range all {
		if keep[a.DeliveryID] {
			lines = append(lines, a)
		}
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if *attempts {
			return enc.Encode(map[string]any{"attempts": nonNil(lines), "unreadableLines": bad})
		}
		return enc.Encode(map[string]any{"deliveries": nonNil(shown), "unreadableLines": bad})
	}
	if *attempts {
		for _, a := range lines {
			detail := ""
			if a.Outcome != alert.OutcomeDelivered {
				detail = "  " + attemptDetail(a) + retryNote(a)
			}
			fmt.Fprintf(stdout, "%s  %s  attempt %d  %-9s  %s  alert %s (%s, ledger entry %d)%s\n",
				a.At, a.DeliveryID, a.Attempt, a.Outcome, a.Destination, a.AlertID, a.Kind, a.LedgerSeq, detail)
		}
	} else {
		for _, d := range shown {
			detail := ""
			if d.State != alert.StateDelivered {
				detail = "  last: " + d.Last.Outcome + " (" + attemptDetail(d.Last) + ")" + retryNote(d.Last)
			}
			fmt.Fprintf(stdout, "%s  %-9s  %d attempt(s)  last %s  %s  alert %s (%s, ledger entry %d)%s\n",
				d.DeliveryID, d.State, d.Attempts, d.LastAt, d.Destination, d.AlertID, d.Kind, d.LedgerSeq, detail)
		}
	}
	counts := map[string]int{}
	for _, d := range shown {
		counts[d.State]++
	}
	fmt.Fprintf(stdout, "alerts history: %d delivery(ies) shown: %d delivered, %d pending, %d failed\n",
		len(shown), counts[alert.StateDelivered], counts[alert.StatePending], counts[alert.StateFailed])
	if bad > 0 {
		fmt.Fprintf(stdout, "alerts history: %d unreadable line(s) skipped (a write cut short by a crash)\n", bad)
	}
	return nil
}

func nonNil[T any](xs []T) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}

// cmdAlertsRedeliver sends one delivery that failed for good again, to the destination of the
// same name configured by the usual flags, with a fresh retry budget.
func cmdAlertsRedeliver(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("alerts redeliver", flag.ContinueOnError)
	fs.SetOutput(stderr)
	store := fs.String("store", ".em/store", "run store whose alert to redeliver")
	id := fs.String("delivery", "", "the delivery ID (emctl alerts history --state failed)")
	watchDir := fs.String("watch-dir", "", "change watcher directory, for a watch-source alert (default <store>/watch when it exists)")
	cfg := addAlertFlags(fs, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *id == "" {
		fmt.Fprintln(stderr, "usage: emctl alerts redeliver --delivery ID [--store DIR] [--watch-dir DIR] [--webhook URL | --chat slack|teams | --email-to ADDRS ... | --routes FILE]")
		return errUsage
	}
	a, err := newAlerter(*store, cfg, stdout)
	if err != nil {
		return err
	}
	a.watchDir = defaultWatchDir(*store, *watchDir)
	l, err := drift.LoadFile(bundle.Store{Root: *store}.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	evs, err := a.watchEvents()
	if err != nil {
		return err
	}
	lock, err := a.lock()
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()
	disp := a.dispatcher()
	disp.WatchEvents = evs
	d, err := disp.Redeliver(ctx, l, *id)
	if err != nil {
		if d.DeliveryID != "" && d.State != "" {
			return fmt.Errorf("%s: %w", d.Destination, err)
		}
		return err
	}
	if d.State != alert.StateDelivered {
		return errors.New("redelivery did not succeed")
	}
	fmt.Fprintf(stdout, "alerts: delivery %s of alert %s to %s delivered (attempt %d)\n", d.DeliveryID, d.AlertID, d.Destination, d.Attempts)
	return nil
}
