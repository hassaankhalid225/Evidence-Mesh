package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
)

// cmdDrift verifies a drift ledger (hash chain + replay) and lists open issues.
func cmdDrift(_ context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("drift", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("ledger", ".em/ledger.jsonl", "drift ledger file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	l, err := drift.LoadFile(*path, drift.DefaultPolicy)
	if err != nil {
		return err
	}
	p := l.Tracker.Policy
	fmt.Fprintf(stdout, "ledger %s: %d entries, hash chain and replay verified (policy: confirm after %d runs, flaky at %d flips in %d runs)\n",
		*path, len(l.Entries), p.Confirmations, p.FlakyFlips, p.FlakyWindow)
	open := l.Tracker.Open()
	if len(open) == 0 {
		fmt.Fprintln(stdout, "no open drift issues")
		return nil
	}
	fmt.Fprintf(stdout, "%-10s %-9s %-40s %s\n", "STATUS", "RULE", "STREAM", "SUBJECT")
	for _, i := range open {
		fmt.Fprintf(stdout, "%-10s %-9s %-40s %s\n", i.Status, i.Rule, i.Stream, i.Signature)
	}
	return nil
}
