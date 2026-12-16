package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
)

// cmdBundle builds a period Validation Evidence Pack from a run store.
func cmdBundle(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("bundle", flag.ContinueOnError)
	fs.SetOutput(stderr)
	store := fs.String("store", ".em/store", "run store written by `emctl demo --store`")
	out := fs.String("out", "", "output directory for the period pack (must not exist)")
	from := fs.String("from", "", "period start, RFC 3339 (default: 30 days before --to)")
	to := fs.String("to", "", "period end, RFC 3339 (default: now)")
	streams := fs.String("streams", "", "comma-separated stream names (default: every stream the ledger records up to --to, including streams with no run in the period)")
	keyPath := fs.String("key", "", "Ed25519 signing key (PEM). Default: <store>/keys/signing-key.pem, created if missing")
	kmsKey := fs.String("kms-key", "", "sign with this AWS KMS Ed25519 key instead (key ID, ARN or alias; added by `emctl keys add-kms`; credentials from the standard AWS chain)")
	tsaURL := fs.String("tsa-url", "", "RFC 3161 TSA URL. Default: the store's development TSA (<store>/keys/dev-tsa-root.pem)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *out == "" {
		fs.Usage()
		return errUsage
	}
	// The pack index records its period to the second, so the period is in whole seconds.
	now := time.Now().UTC().Truncate(time.Second)
	end, start := now, now.AddDate(0, 0, -30)
	var err error
	if *to != "" {
		if end, err = parseWholeSecond("--to", *to); err != nil {
			return err
		}
		start = end.AddDate(0, 0, -30)
	}
	if *from != "" {
		if start, err = parseWholeSecond("--from", *from); err != nil {
			return err
		}
	}
	pub, err := openSigningPublisher(ctx, *keyPath, filepath.Join(*store, "keys"), *tsaURL, *kmsKey)
	if err != nil {
		return err
	}
	var sel []string
	if *streams != "" {
		sel = strings.Split(*streams, ",")
	}
	idx, err := bundle.Build(ctx, bundle.BuildInput{Store: bundle.Store{Root: *store}, From: start, To: end, Streams: sel,
		OutDir: *out, Signer: pub.Signer, TSA: pub.TSA, TSARootPEM: pub.TSARoot, KeyHistory: pub.History, Now: now})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "period pack %s: %s → %s, %d runs, %d drift events, %d open issues at period end\n",
		*out, idx.PeriodFrom, idx.PeriodTo, len(idx.Runs), len(idx.DriftEvents), len(idx.OpenIssues))
	for _, s := range idx.Summary {
		fmt.Fprintf(stdout, "  %-40s runs %-3d PASS %-3d WARN %-3d FAIL %-3d INCONCLUSIVE %d\n", s.Stream, s.Runs, s.Pass, s.Warn, s.Fail, s.Inconclusive)
	}
	return nil
}

// parseWholeSecond parses an RFC 3339 period bound and refuses fractional seconds: the pack index
// records its period to the second, and a fraction would make the index and the run selection
// disagree (the pack would then fail P05).
func parseWholeSecond(flagName, v string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s: %w", flagName, err)
	}
	if t.Nanosecond() != 0 {
		return time.Time{}, fmt.Errorf("%s %s: use whole seconds (a period pack records its period to the second)", flagName, v)
	}
	return t, nil
}
