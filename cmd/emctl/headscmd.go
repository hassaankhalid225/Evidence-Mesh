package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
)

// cmdHeads signs the current head of a run store's drift ledger and appends it to the store's
// heads file (NFR-REL-01, ADR-0009). Run it daily (cron) and publish the heads file somewhere you
// cannot quietly rewrite: verifiers check period packs against it with `emverify --heads` (P11).
func cmdHeads(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("heads", flag.ContinueOnError)
	fs.SetOutput(stderr)
	store := fs.String("store", ".em/store", "run store whose ledger head is published")
	out := fs.String("out", "", "heads file to append to (default: <store>/"+bundle.FileHeads+")")
	keyPath := fs.String("key", "", "Ed25519 signing key (PEM). Default: <store>/keys/signing-key.pem")
	kmsKey := fs.String("kms-key", "", "sign with this AWS KMS Ed25519 key instead (key ID, ARN or alias; added by `emctl keys add-kms`; credentials from the standard AWS chain)")
	tsaURL := fs.String("tsa-url", "", "RFC 3161 TSA URL. Default: the store's development TSA")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: emctl heads [--store DIR] [--out FILE] [--key FILE | --kms-key KEY] [--tsa-url URL]")
		return errUsage
	}
	path := *out
	if path == "" {
		path = filepath.Join(*store, bundle.FileHeads)
	}
	l, err := drift.LoadFile(bundle.Store{Root: *store}.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	pub, err := openSigningPublisher(ctx, *keyPath, filepath.Join(*store, "keys"), *tsaURL, *kmsKey)
	if err != nil {
		return err
	}
	h, err := bundle.AppendHead(ctx, path, l, pub.Signer, pub.TSA, time.Now())
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "ledger head published to %s: %d entries, head %s\n", path, h.Entries, h.HeadHash)
	fmt.Fprintln(stdout, "Publish this file where you cannot quietly rewrite it (for example a public Git repository); verifiers use it with: emverify --heads FILE <period-pack>")
	return nil
}
