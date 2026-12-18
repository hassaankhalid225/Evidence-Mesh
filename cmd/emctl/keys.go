package main

// Publisher key directory and key history commands (PRD FR-EVD-11, ADR-0007).
//
// A key directory holds:
//
//	signing-key.pem       the current Ed25519 private key (0600)
//	signing-key.pub.pem   its public key
//	root-key.pub.pem      the root (first) public key: the one verifiers pin with emverify --key
//	history.jsonl         the signed, time-stamped key history
//	retired/              private keys replaced by `emctl keys rotate` (destroy them when no longer
//	                      needed; a retired key can no longer sign anything verifiers accept)
//	dev-tsa-*.pem         the development TSA, when no --tsa-url is given
//
// A key held in AWS KMS (ADR-0020) has no file here: commands that sign take --kms-key (a key
// ID, key ARN, alias name or alias ARN), and the key must first be added to history.jsonl with
// `emctl keys add-kms`. Its AWS credentials come from the standard AWS credential chain only.
// Once every signer uses KMS, `emctl keys retire-file-key` retires the file key with a retire
// event signed by the KMS key and moves the private key file to retired/ (ADR-0024 §8).

import (
	"context"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
	"github.com/hassaankhalid225/evidence-mesh/internal/kmssign"
)

const (
	fileSigningKey = "signing-key.pem"
	fileSigningPub = "signing-key.pub.pem"
	fileRootPub    = "root-key.pub.pem"
	fileHistory    = "history.jsonl"
	fileKeysLock   = "keys.lock" // serialises creating the first key and the dev TSA (ADR-0014)
	dirRetired     = "retired"
	dirNextKey     = ".next-key"
)

// publisher is the signing identity of a key directory: the current key, the TSA that stamps its
// signatures, and the key history shipped in every pack it signs.
type publisher struct {
	Dir     string
	Signer  evidence.Signer // a file key, or a KMS key (*kmssign.Signer) with --kms-key
	TSA     evidence.Timestamper
	TSARoot []byte         // development TSA root PEM; nil for a real TSA
	Roots   *x509.CertPool // TSA roots for checking the history; nil for a real TSA
	History []byte         // contents of history.jsonl; nil when the directory has none
}

// openPublisher loads (or, when the directory has no key and keyPath is empty, creates) the
// publisher of keyDir. A newly created key gets a root-key event in a new history. keyPath, when
// given, overrides the key and its directory. kmsKey, when given, makes a key held in AWS KMS the
// signer instead (ADR-0020): no key file is read or created, and the directory must already have
// a key history, because a KMS key is trusted only through it.
func openPublisher(ctx context.Context, keyPath, keyDir, tsaURL, kmsKey string) (*publisher, error) {
	if keyPath != "" && kmsKey != "" {
		return nil, errors.New("use either --key or --kms-key, not both")
	}
	if keyPath != "" {
		keyDir = filepath.Dir(filepath.Clean(keyPath))
	}
	if kmsKey != "" && !exists(filepath.Join(keyDir, fileHistory)) {
		return nil, fmt.Errorf("%s has no key history; a KMS key signs only once `emctl keys add-kms --dir %s --kms-key ...` has added it to one", keyDir, keyDir)
	}
	p := &publisher{Dir: keyDir}
	// Creating the first key or the development TSA must happen once, even when several emctl
	// processes start on a fresh store together (ADR-0014): under the key directory's lock, where
	// the creating functions check again for what another process created first. A directory
	// that already has both is only read, without the lock.
	if keyPath == "" && (!exists(filepath.Join(keyDir, fileSigningKey)) || (tsaURL == "" && !exists(filepath.Join(keyDir, "dev-tsa-key.pem")))) {
		if err := os.MkdirAll(keyDir, 0o700); err != nil {
			return nil, err
		}
		lock, err := filelock.Acquire(filepath.Join(keyDir, fileKeysLock))
		if err != nil {
			return nil, fmt.Errorf("key directory %s: %w", keyDir, err)
		}
		defer func() { _ = lock.Release() }()
	}
	var err error
	if p.TSA, p.TSARoot, err = devOrRealTSA(tsaURL, keyDir); err != nil {
		return nil, err
	}
	if p.TSARoot != nil {
		p.Roots = x509.NewCertPool()
		if !p.Roots.AppendCertsFromPEM(p.TSARoot) {
			return nil, errors.New("development TSA root is not valid PEM")
		}
	}
	switch {
	case kmsKey != "":
		p.Signer, err = openKMSSigner(ctx, kmsKey)
	case keyPath != "":
		p.Signer, err = evidence.LoadFileSigner(filepath.Clean(keyPath))
	case exists(filepath.Join(keyDir, fileSigningKey)):
		p.Signer, err = evidence.LoadFileSigner(filepath.Join(keyDir, fileSigningKey))
	default:
		p.Signer, err = createRootKey(ctx, keyDir, p.TSA, p.Roots)
	}
	if err != nil {
		return nil, err
	}
	if err := p.loadHistory(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *publisher) historyPath() string { return filepath.Join(p.Dir, fileHistory) }

// loadHistory reads and checks the history.
func (p *publisher) loadHistory() error {
	b, err := os.ReadFile(p.historyPath())
	if errors.Is(err, os.ErrNotExist) {
		p.History = nil
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := evidence.EvaluateKeyHistory(b, nil, p.Roots); err != nil {
		return fmt.Errorf("%s: %w", p.historyPath(), err)
	}
	p.History = b
	return nil
}

// openSigningPublisher is openPublisher for commands that sign packs: it refuses a key that the
// history does not allow to sign now, because every pack it signed would fail V17. For a KMS key
// this is also the check that the key KMS answers with is the one the history added: a key
// re-pointed alias or another key's ARN gives another key ID, which the history does not hold.
func openSigningPublisher(ctx context.Context, keyPath, keyDir, tsaURL, kmsKey string) (*publisher, error) {
	p, err := openPublisher(ctx, keyPath, keyDir, tsaURL, kmsKey)
	if err != nil || p.History == nil {
		return p, err
	}
	h, err := evidence.EvaluateKeyHistory(p.History, nil, p.Roots)
	if err != nil {
		return nil, err
	}
	if err := h.ValidAt(p.Signer.KeyID(), time.Now()); err != nil {
		return nil, fmt.Errorf("signing key cannot sign now according to %s: %w", p.historyPath(), err)
	}
	return p, nil
}

// openKMSSigner connects to AWS KMS with the standard AWS credential chain (never a flag or a
// file of ours) and opens the Ed25519 key kmsKey (ADR-0020).
func openKMSSigner(ctx context.Context, kmsKey string) (*kmssign.Signer, error) {
	client, err := kmssign.NewClient(ctx, kmsKey)
	if err != nil {
		return nil, err
	}
	return kmssign.Open(ctx, client, kmsKey)
}

// verifyKey is the public key a verifier should pin: the root key when there is a history.
func (p *publisher) verifyKey() string {
	if root := filepath.Join(p.Dir, fileRootPub); exists(root) {
		return root
	}
	return filepath.Join(p.Dir, fileSigningPub)
}

// devOrRealTSA returns the RFC 3161 TSA at url, or else the development TSA persisted in dir (so
// that every signature and key event made with this directory chains to one TSA root).
func devOrRealTSA(url, dir string) (evidence.Timestamper, []byte, error) {
	if url != "" {
		return &evidence.HTTPTSA{URL: url, Client: &http.Client{Timeout: 30 * time.Second}}, nil, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	lt, err := evidence.LoadOrCreateLocalTSA(dir, nil)
	if err != nil {
		return nil, nil, err
	}
	return lt, lt.RootPEM, nil
}

// createRootKey generates the first key of a directory and starts its history with it.
func createRootKey(ctx context.Context, dir string, tsa evidence.Timestamper, roots *x509.CertPool) (*evidence.FileSigner, error) {
	if exists(filepath.Join(dir, fileHistory)) {
		return nil, fmt.Errorf("%s has a key history but no %s (a retired file key? sign with --kms-key); refusing to start a second history", dir, fileSigningKey)
	}
	s, err := evidence.GenerateKey(dir)
	if err != nil {
		return nil, err
	}
	if err := copyFile(filepath.Join(dir, fileSigningPub), filepath.Join(dir, fileRootPub)); err != nil {
		return nil, err
	}
	ev := evidence.AddKeyEvent(s.Public(), "root key created by emctl")
	if err := evidence.AppendKeyEvent(ctx, filepath.Join(dir, fileHistory), ev, s, tsa, roots); err != nil {
		return nil, fmt.Errorf("key history: %w", err)
	}
	return s, nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from) // #nosec G304 -- operator-chosen key directory
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o600)
}

func cmdKeygen(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "key directory: signing-key.pem (0600), signing-key.pub.pem, root-key.pub.pem, history.jsonl")
	tsaURL := fs.String("tsa-url", "", "RFC 3161 TSA for the history's first event (default: a development TSA kept in the directory)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *out == "" {
		fs.Usage()
		return errUsage
	}
	if exists(filepath.Join(*out, fileSigningKey)) {
		return fmt.Errorf("%s already exists; refusing to overwrite a signing key (use `emctl keys rotate`)", filepath.Join(*out, fileSigningKey))
	}
	p, err := openPublisher(ctx, "", *out, *tsaURL, "")
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "created %s (key id %s) and its key history %s\n", filepath.Join(*out, fileSigningKey), p.Signer.KeyID(), p.historyPath())
	fmt.Fprintf(stdout, "Keep the private key offline or in a KMS. Publish %s out of band: verifiers pin it with emverify --key.\n", filepath.Join(*out, fileRootPub))
	return nil
}

// cmdKeys dispatches `emctl keys show|init|rotate|revoke|add-kms|retire-file-key`.
func cmdKeys(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	sub := map[string]func(context.Context, []string, io.Writer, io.Writer) error{
		"show": keysShow, "init": keysInit, "rotate": keysRotate, "revoke": keysRevoke, "add-kms": keysAddKMS,
		"retire-file-key": keysRetireFileKey,
	}
	if len(args) == 0 || sub[args[0]] == nil {
		fmt.Fprintln(stderr, "usage: emctl keys show|init|rotate|revoke|add-kms|retire-file-key --dir DIR [flags]")
		return errUsage
	}
	return sub[args[0]](ctx, args[1:], stdout, stderr)
}

func keysFlags(name string, stderr io.Writer) (*flag.FlagSet, *string, *string) {
	fs := flag.NewFlagSet("keys "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "key directory (for a run store: <store>/keys)")
	tsaURL := fs.String("tsa-url", "", "RFC 3161 TSA URL (default: the directory's development TSA)")
	return fs, dir, tsaURL
}

func keysShow(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs, dir, tsaURL := keysFlags("show", stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		fs.Usage()
		return errUsage
	}
	var p *publisher
	var err error
	switch {
	case exists(filepath.Join(*dir, fileSigningKey)):
		if p, err = openPublisher(ctx, "", *dir, *tsaURL, ""); err != nil {
			return err
		}
	case exists(filepath.Join(*dir, fileHistory)):
		// No file key (retired by `keys retire-file-key`): show the history, with no current key.
		if p, err = openHistoryOnly(*dir, *tsaURL); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%s has no %s", *dir, fileSigningKey)
	}
	if p.History == nil {
		fmt.Fprintf(stdout, "%s has no key history; packs it signs warn on V17. Start one with `emctl keys init --dir %s`.\n", *dir, *dir)
		return nil
	}
	h, err := evidence.EvaluateKeyHistory(p.History, nil, p.Roots)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "key history %s: %d event(s), head %s\n", p.historyPath(), h.Events, short(h.Head))
	for _, id := range h.SortedKeyIDs() {
		k := h.Keys[id]
		state := "valid"
		switch {
		case k.CompromisedSince != nil:
			state = "REVOKED, compromised since " + k.CompromisedSince.UTC().Format(time.RFC3339)
		case k.RetiredAt != nil:
			state = "retired at " + k.RetiredAt.UTC().Format(time.RFC3339)
		}
		tags := []string{}
		if id == h.Root {
			tags = append(tags, "root")
		}
		if p.Signer != nil && id == p.Signer.KeyID() {
			tags = append(tags, "current")
		}
		fmt.Fprintf(stdout, "  %s  added %s  %-40s %s\n", id, k.AddedAt.UTC().Format(time.RFC3339), state, strings.Join(tags, ","))
	}
	if len(h.Ignored) > 0 {
		fmt.Fprintf(stdout, "  ignored events (signed by a key not valid at the time): %v\n", h.Ignored)
	}
	return nil
}

// keysInit starts a history for an existing key. Packs the key signed before now predate the
// history and fail V17 if they are verified against it, so this is for keys with no packs yet or
// for a deliberate fresh start.
func keysInit(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs, dir, tsaURL := keysFlags("init", stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		fs.Usage()
		return errUsage
	}
	if exists(filepath.Join(*dir, fileHistory)) {
		return fmt.Errorf("%s already exists", filepath.Join(*dir, fileHistory))
	}
	if !exists(filepath.Join(*dir, fileSigningKey)) {
		return fmt.Errorf("%s has no %s (create one with `emctl keygen --out %s`)", *dir, fileSigningKey, *dir)
	}
	p, err := openPublisher(ctx, "", *dir, *tsaURL, "")
	if err != nil {
		return err
	}
	ev := evidence.AddKeyEvent(p.Signer.Public(), "root key: history started by emctl keys init")
	if err := evidence.AppendKeyEvent(ctx, p.historyPath(), ev, p.Signer, p.TSA, p.Roots); err != nil {
		return err
	}
	if err := copyFile(filepath.Join(*dir, fileSigningPub), filepath.Join(*dir, fileRootPub)); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "started %s with root key %s\n", p.historyPath(), p.Signer.KeyID())
	fmt.Fprintln(stdout, "Packs this key signed before now predate the history: verify them without it (they warn on V17).")
	return nil
}

// keysRotate adds a new key (signed by the current key), retires the current key (signed by the
// new one) and makes the new key current. Packs signed before the rotation still verify: the old
// key was valid when they were time-stamped.
func keysRotate(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs, dir, tsaURL := keysFlags("rotate", stderr)
	reason := fs.String("reason", "scheduled rotation", "reason recorded in the history")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		fs.Usage()
		return errUsage
	}
	p, err := openSigningPublisher(ctx, "", *dir, *tsaURL, "")
	if err != nil {
		return err
	}
	if p.History == nil {
		return fmt.Errorf("%s has no key history; start one with `emctl keys init --dir %s` first", *dir, *dir)
	}
	next := filepath.Join(*dir, dirNextKey)
	if exists(next) {
		return fmt.Errorf("%s exists: an earlier rotation did not finish. Check `emctl keys show`, then move or remove it", next)
	}
	ns, err := evidence.GenerateKey(next)
	if err != nil {
		return err
	}
	old := p.Signer
	if err := evidence.AppendKeyEvent(ctx, p.historyPath(), evidence.AddKeyEvent(ns.Public(), *reason), old, p.TSA, p.Roots); err != nil {
		return fmt.Errorf("add new key: %w", err)
	}
	retire := evidence.KeyEvent{Type: evidence.KeyRetire, KeyID: old.KeyID(), Reason: *reason}
	if err := evidence.AppendKeyEvent(ctx, p.historyPath(), retire, ns, p.TSA, p.Roots); err != nil {
		return fmt.Errorf("retire old key (the new key is already added; rerun is not safe, see %s): %w", next, err)
	}
	retired := filepath.Join(*dir, dirRetired)
	if err := os.MkdirAll(retired, 0o700); err != nil {
		return err
	}
	base := filepath.Join(retired, old.KeyID()[:16])
	moves := [][2]string{
		{filepath.Join(*dir, fileSigningKey), base + ".pem"},
		{filepath.Join(*dir, fileSigningPub), base + ".pub.pem"},
		{filepath.Join(next, fileSigningKey), filepath.Join(*dir, fileSigningKey)},
		{filepath.Join(next, fileSigningPub), filepath.Join(*dir, fileSigningPub)},
	}
	for _, m := range moves {
		if err := os.Rename(m[0], m[1]); err != nil {
			return err
		}
	}
	if err := os.Remove(next); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "rotated: new signing key %s; %s retired (private key moved to %s.pem; destroy it when no longer needed)\n",
		ns.KeyID(), old.KeyID(), base)
	fmt.Fprintf(stdout, "Verifiers keep pinning the root key %s; the history carries the new key.\n", filepath.Join(*dir, fileRootPub))
	return nil
}

// keysRevoke marks a key compromised since a given time, signed by the current key (or by the
// revoked key itself). Every signature by that key time-stamped from then on fails V17, and so
// does every key event it signed from then on.
func keysRevoke(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs, dir, tsaURL := keysFlags("revoke", stderr)
	keyID := fs.String("key-id", "", "key ID to revoke (full hex, or a unique prefix of at least 8 characters)")
	since := fs.String("since", "", "RFC 3339 time from which the key must be treated as compromised (required; not after now)")
	reason := fs.String("reason", "", "reason recorded in the history (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" || *keyID == "" || *since == "" || *reason == "" {
		fs.Usage()
		return errUsage
	}
	t, err := time.Parse(time.RFC3339, *since)
	if err != nil {
		return fmt.Errorf("--since: %w", err)
	}
	p, err := openPublisher(ctx, "", *dir, *tsaURL, "")
	if err != nil {
		return err
	}
	if p.History == nil {
		return fmt.Errorf("%s has no key history", *dir)
	}
	h, err := evidence.EvaluateKeyHistory(p.History, nil, p.Roots)
	if err != nil {
		return err
	}
	id, err := matchKeyID(h, *keyID)
	if err != nil {
		return err
	}
	ev := evidence.KeyEvent{Type: evidence.KeyRevoke, KeyID: id, CompromisedSince: t.UTC().Format(time.RFC3339), Reason: *reason}
	if err := evidence.AppendKeyEvent(ctx, p.historyPath(), ev, p.Signer, p.TSA, p.Roots); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "revoked %s as compromised since %s\n", id, ev.CompromisedSince)
	if id == p.Signer.KeyID() {
		fmt.Fprintln(stdout, "The current signing key is now revoked: it can sign nothing verifiers accept. Create a new key directory with `emctl keygen` and publish its root key.")
	}
	return nil
}

// keysAddKMS adds an Ed25519 key held in AWS KMS to the key history (FR-EVD-11, ADR-0020): an
// add event with the KMS key's public key, signed by the directory's current key and
// time-stamped like every other event. From then on `--kms-key` can sign packs, which verify
// against the same root key. The KMS key's AWS credentials come from the standard AWS credential
// chain; the private key never leaves KMS.
func keysAddKMS(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs, dir, tsaURL := keysFlags("add-kms", stderr)
	kmsKey := fs.String("kms-key", "", "AWS KMS key: key ID, key ARN, alias name (alias/NAME) or alias ARN of an ECC_NIST_EDWARDS25519 signing key (required)")
	reason := fs.String("reason", "AWS KMS signing key", "reason recorded in the history")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" || *kmsKey == "" {
		fs.Usage()
		return errUsage
	}
	p, err := openSigningPublisher(ctx, "", *dir, *tsaURL, "")
	if err != nil {
		return err
	}
	if p.History == nil {
		return fmt.Errorf("%s has no key history; start one with `emctl keys init --dir %s` first", *dir, *dir)
	}
	ks, err := openKMSSigner(ctx, *kmsKey)
	if err != nil {
		return err
	}
	h, err := evidence.EvaluateKeyHistory(p.History, nil, p.Roots)
	if err != nil {
		return err
	}
	if _, ok := h.Keys[ks.KeyID()]; ok {
		return fmt.Errorf("KMS key %s (key id %s) is already in %s", ks.KeyARN(), ks.KeyID(), p.historyPath())
	}
	if err := evidence.AppendKeyEvent(ctx, p.historyPath(), evidence.AddKeyEvent(ks.Public(), *reason), p.Signer, p.TSA, p.Roots); err != nil {
		return fmt.Errorf("add KMS key: %w", err)
	}
	fmt.Fprintf(stdout, "added KMS key %s (key id %s) to %s, signed by %s\n", ks.KeyARN(), ks.KeyID(), p.historyPath(), p.Signer.KeyID())
	fmt.Fprintf(stdout, "Sign with --kms-key %s; verifiers keep pinning the root key %s.\n", *kmsKey, filepath.Join(*dir, fileRootPub))
	return nil
}

// openHistoryOnly reads a key directory's history and TSA root without any signing key: for a
// directory whose file key was retired and whose signer is now in KMS.
func openHistoryOnly(dir, tsaURL string) (*publisher, error) {
	p := &publisher{Dir: dir}
	if tsaURL == "" && !exists(filepath.Join(dir, "dev-tsa-root.pem")) {
		return nil, fmt.Errorf("%s has no development TSA root; give --tsa-url", dir)
	}
	var err error
	if p.TSA, p.TSARoot, err = devOrRealTSA(tsaURL, dir); err != nil {
		return nil, err
	}
	if p.TSARoot != nil {
		p.Roots = x509.NewCertPool()
		if !p.Roots.AppendCertsFromPEM(p.TSARoot) {
			return nil, errors.New("development TSA root is not valid PEM")
		}
	}
	return p, p.loadHistory()
}

// keysRetireFileKey retires the directory's file key once signing has moved to AWS KMS (ADR-0020
// follow-up, ADR-0024 §8): a retire event for the file key, in the ADR-0007 key history format,
// signed by the KMS key (which the history must hold as valid now) and time-stamped like every
// other event. Packs the file key signed before the event still verify (it was valid when they
// were time-stamped); a signature it makes afterwards fails V17. The private key file is then
// moved to retired/ (destroy it when no longer needed), so no command signs with it by accident.
// It is the KMS key that signs, not the file key: the operator shows control of the key that
// takes over, and the event still counts if the file key is later found compromised (a revoke of
// the file key does not undo an event its successor signed).
func keysRetireFileKey(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs, dir, tsaURL := keysFlags("retire-file-key", stderr)
	kmsKey := fs.String("kms-key", "", "AWS KMS key that signs the retire event: key ID, key ARN, alias name or alias ARN, already in the key history (required)")
	reason := fs.String("reason", "signing moved to AWS KMS", "reason recorded in the history")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" || *kmsKey == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: emctl keys retire-file-key --dir DIR --kms-key KEY [--reason TEXT] [--tsa-url URL]")
		return errUsage
	}
	keyFile := filepath.Join(*dir, fileSigningKey)
	if !exists(keyFile) {
		return fmt.Errorf("%s has no %s: no file key to retire", *dir, fileSigningKey)
	}
	file, err := evidence.LoadFileSigner(keyFile)
	if err != nil {
		return err
	}
	// The KMS publisher: refuses a KMS key the history does not hold as valid now.
	p, err := openSigningPublisher(ctx, "", *dir, *tsaURL, *kmsKey)
	if err != nil {
		return err
	}
	if p.History == nil {
		return fmt.Errorf("%s has no key history", *dir)
	}
	h, err := evidence.EvaluateKeyHistory(p.History, nil, p.Roots)
	if err != nil {
		return err
	}
	fileID := file.KeyID()
	st, ok := h.Keys[fileID]
	switch {
	case !ok:
		return fmt.Errorf("the file key %s is not in %s", fileID, p.historyPath())
	case st.CompromisedSince != nil:
		return fmt.Errorf("the file key %s is revoked (compromised since %s); it needs no retirement", fileID, st.CompromisedSince.UTC().Format(time.RFC3339))
	case st.RetiredAt != nil:
		return fmt.Errorf("the file key %s is already retired (at %s)", fileID, st.RetiredAt.UTC().Format(time.RFC3339))
	case fileID == p.Signer.KeyID():
		return errors.New("--kms-key names the file key itself")
	}
	// A key is valid until strictly before its retirement time, and RFC 3161 times here are whole
	// seconds: a pack the file key had time-stamped in the same second as the retire event would
	// fail V17. Wait for the next second, so every time-stamp obtained before this command started
	// is earlier than the event's (stop every process that signs with the file key first).
	select {
	case <-time.After(time.Until(time.Now().Truncate(time.Second).Add(time.Second))):
	case <-ctx.Done():
		return ctx.Err()
	}
	ev := evidence.KeyEvent{Type: evidence.KeyRetire, KeyID: fileID, Reason: *reason}
	if err := evidence.AppendKeyEvent(ctx, p.historyPath(), ev, p.Signer, p.TSA, p.Roots); err != nil {
		return fmt.Errorf("retire file key: %w", err)
	}
	// Read the history back as a verifier would: the event must count (signed by a key valid then).
	if err := p.loadHistory(); err != nil {
		return err
	}
	if h, err = evidence.EvaluateKeyHistory(p.History, nil, p.Roots); err != nil {
		return err
	}
	if st := h.Keys[fileID]; st == nil || st.RetiredAt == nil {
		return fmt.Errorf("the retire event was appended to %s but does not count; check `emctl keys show --dir %s`", p.historyPath(), *dir)
	}
	retired := filepath.Join(*dir, dirRetired)
	if err := os.MkdirAll(retired, 0o700); err != nil {
		return err
	}
	base := filepath.Join(retired, fileID[:16])
	for _, m := range [][2]string{{keyFile, base + ".pem"}, {filepath.Join(*dir, fileSigningPub), base + ".pub.pem"}} {
		if !exists(m[0]) {
			continue
		}
		if exists(m[1]) {
			return fmt.Errorf("%s already exists; the retire event is recorded, move %s yourself", m[1], m[0])
		}
		if err := os.Rename(m[0], m[1]); err != nil {
			return err
		}
	}
	arn := *kmsKey
	if ks, ok := p.Signer.(*kmssign.Signer); ok {
		arn = ks.KeyARN()
	}
	fmt.Fprintf(stdout, "retired file key %s at %s, signed by KMS key %s (key id %s)\n", fileID,
		h.Keys[fileID].RetiredAt.UTC().Format(time.RFC3339), arn, p.Signer.KeyID())
	fmt.Fprintf(stdout, "Private key moved to %s.pem: destroy it when no longer needed. Sign with --kms-key %s from now on;\n", base, *kmsKey)
	fmt.Fprintf(stdout, "verifiers keep pinning the root key %s, and packs signed before now still verify.\n", filepath.Join(*dir, fileRootPub))
	return nil
}

func matchKeyID(h *evidence.KeyHistory, prefix string) (string, error) {
	prefix = strings.ToLower(prefix)
	if len(prefix) < 8 {
		return "", errors.New("--key-id needs at least 8 hex characters")
	}
	var found []string
	for id := range h.Keys {
		if strings.HasPrefix(id, prefix) {
			found = append(found, id)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no key %s… in the history", prefix)
	case 1:
		return found[0], nil
	default:
		return "", fmt.Errorf("key ID prefix %s is ambiguous", prefix)
	}
}
