package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/kmssign/kmsfake"
)

// storeTrust reads a key directory's root key, TSA root and history as a verifier gets them.
func storeTrust(t *testing.T, keys string) evidence.VerifyOptions {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(keys, name)) // #nosec G304 -- test temp dir
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	root, err := evidence.ParsePublicKeyPEM(read(fileRootPub))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(read("dev-tsa-root.pem"))
	return evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{root}, TSARoots: pool, KeyHistory: read(fileHistory)}
}

// runSignedBy lists the run packs whose manifest envelope keyID signed.
func runSignedBy(t *testing.T, store, keyID string) []string {
	t.Helper()
	var out []string
	for _, r := range runDirs(t, store) {
		if readEnvelope(t, filepath.Join(r, evidence.FileManifestEnvelope)).Signatures[0].KeyID == keyID {
			out = append(out, r)
		}
	}
	return out
}

// `emctl schedule --kms-key` signs scheduled runs with the KMS key once the history holds it, and
// refuses (without asking KMS to sign) before then. `emctl keys retire-file-key` then retires the
// file key with a KMS-signed retire event: runs the file key signed before still verify, the file
// key cannot sign afterwards, and an edited retire event fails the history.
func TestScheduleKMSAndRetireFileKey(t *testing.T) {
	f := kmsEnvironment(t)
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	keys := filepath.Join(store, "keys")
	spec := writeSpec(t, dir, "kms", "{name: chat, fixture: FIXTURES/sim/sim-chat-core.yaml, provider: sim, interval: 24h, lockKey: t1}")
	schedule := func(now time.Time, extra ...string) (int, string, string) {
		return runCLI(append([]string{"schedule", "--spec", spec, "--store", store, "--once", "--now", now.UTC().Format(time.RFC3339)}, extra...)...)
	}
	t0 := time.Now().Add(time.Hour).Truncate(time.Second)

	// The first run: the store's file key (created by this first signing command).
	if code, out, e := schedule(t0); code != 0 {
		t.Fatalf("first schedule: %d %s %s", code, out, e)
	}
	file, err := evidence.LoadFileSigner(filepath.Join(keys, fileSigningKey))
	if err != nil {
		t.Fatal(err)
	}
	// --kms-key before the history holds the key: refused, KMS never asked to sign.
	if code, _, e := schedule(t0.Add(25*time.Hour), "--kms-key", kmsfake.AliasRef); code != 1 || !strings.Contains(e, "cannot sign now") {
		t.Fatalf("schedule --kms-key outside the history: %d %s", code, e)
	}
	if f.Count("Sign") != 0 {
		t.Fatal("a KMS key outside the history was asked to sign")
	}
	// retire-file-key before the history holds the KMS key: refused, the history unchanged.
	before := storeTrust(t, keys).KeyHistory
	if code, _, e := runCLI("keys", "retire-file-key", "--dir", keys, "--kms-key", kmsfake.AliasRef); code != 1 || !strings.Contains(e, "cannot sign now") {
		t.Fatalf("retire-file-key with a KMS key outside the history: %d %s", code, e)
	}
	if !bytes.Equal(before, storeTrust(t, keys).KeyHistory) {
		t.Fatal("a refused retire-file-key changed the history")
	}
	if code, _, e := runCLI("keys", "add-kms", "--dir", keys, "--kms-key", kmsfake.AliasRef); code != 0 {
		t.Fatalf("add-kms: %s", e)
	}
	// The second run: signed by KMS through the scheduler.
	if code, out, e := schedule(t0.Add(25*time.Hour), "--kms-key", kmsfake.AliasRef); code != 0 {
		t.Fatalf("schedule --kms-key: %d %s %s", code, out, e)
	}
	kmsID := evidence.KeyID(f.Public())
	fileRuns, kmsRuns := runSignedBy(t, store, file.KeyID()), runSignedBy(t, store, kmsID)
	if len(fileRuns) != 1 || len(kmsRuns) != 1 {
		t.Fatalf("%d runs signed by the file key and %d by KMS, want 1 and 1", len(fileRuns), len(kmsRuns))
	}

	// Retire the file key, signed by KMS.
	signsBefore := f.Count("Sign")
	code, out, e := runCLI("keys", "retire-file-key", "--dir", keys, "--kms-key", kmsfake.AliasRef)
	if code != 0 || !strings.Contains(out, "retired file key "+file.KeyID()) || !strings.Contains(out, kmsfake.KeyARN) {
		t.Fatalf("retire-file-key: %d %s %s", code, out, e)
	}
	if f.Count("Sign") != signsBefore+1 {
		t.Errorf("the retire event took %d KMS signatures, want 1", f.Count("Sign")-signsBefore)
	}
	if exists(filepath.Join(keys, fileSigningKey)) || !exists(filepath.Join(keys, dirRetired, file.KeyID()[:16]+".pem")) {
		t.Error("the file key was not moved to retired/")
	}
	opts := storeTrust(t, keys)
	h, err := evidence.EvaluateKeyHistory(opts.KeyHistory, nil, opts.TSARoots)
	if err != nil {
		t.Fatal(err)
	}
	if st := h.Keys[file.KeyID()]; st == nil || st.RetiredAt == nil || len(h.Ignored) != 0 {
		t.Fatalf("history after retirement: %+v ignored %v", st, h.Ignored)
	}
	if err := h.ValidAt(kmsID, time.Now()); err != nil {
		t.Errorf("the KMS key cannot sign after the retirement: %v", err)
	}
	// Packs signed before the retirement still verify against the new history (V17).
	for _, r := range append(fileRuns, kmsRuns...) {
		rep := evidence.Verify(r, opts)
		check(t, rep, rep.OK, true, "[PASS] V17")
	}
	// A period pack signed by KMS after the retirement holds both runs and verifies (P02, P08).
	period := filepath.Join(dir, "period")
	if code, _, e := runCLI("bundle", "--store", store, "--out", period, "--kms-key", kmsfake.AliasRef); code != 0 {
		t.Fatalf("bundle --kms-key: %s", e)
	}
	brep := bundle.Verify(period, opts)
	check(t, brep, brep.OK, true, "[PASS] P02")
	// The file key can no longer sign: not by default (no key file; no second history), not when
	// named explicitly.
	if code, _, e := schedule(t0.Add(49 * time.Hour)); code != 1 || !strings.Contains(e, "retired file key") {
		t.Errorf("schedule without --kms-key after the retirement: %d %s", code, e)
	}
	if err := h.ValidAt(file.KeyID(), time.Now()); err == nil {
		t.Error("the history lets the retired file key sign now")
	}
	// Retiring again is refused; `keys show` still works without a file key.
	if code, _, e := runCLI("keys", "retire-file-key", "--dir", keys, "--kms-key", kmsfake.AliasRef); code != 1 || !strings.Contains(e, "no file key") {
		t.Errorf("second retire-file-key: %d %s", code, e)
	}
	if code, out, e := runCLI("keys", "show", "--dir", keys); code != 0 || !strings.Contains(out, "retired at") || strings.Contains(out, "current") {
		t.Errorf("keys show after the retirement: %d %s %s", code, out, e)
	}

	// Tampering. The retire event edited (another reason, the signature left as it was): the
	// history no longer verifies, so no pack verifies with it.
	lines := bytes.Split(bytes.TrimSpace(opts.KeyHistory), []byte("\n"))
	last := lines[len(lines)-1]
	for name, edited := range map[string][]byte{
		"reason":  editEventPayload(t, last, `signing moved to AWS KMS`, `signing moved to AWS KMX`),
		"key ID":  editEventPayload(t, last, file.KeyID(), kmsID),
		"removed": nil,
	} {
		var hist []byte
		if edited != nil {
			if bytes.Equal(edited, last) {
				t.Fatalf("%s: the edit changed nothing", name)
			}
			hist = append(bytes.Join(append(append([][]byte{}, lines[:len(lines)-1]...), edited), []byte("\n")), '\n')
			if _, err := evidence.EvaluateKeyHistory(hist, nil, opts.TSARoots); err == nil {
				t.Errorf("%s: an edited retire event verifies", name)
			}
		} else {
			// Dropping the event (a rollback): the file key is valid again, so a verifier that
			// pins the newer history (or its head) is needed to see the retirement.
			hist = append(bytes.Join(lines[:len(lines)-1], []byte("\n")), '\n')
			h2, err := evidence.EvaluateKeyHistory(hist, nil, opts.TSARoots)
			if err != nil || h2.Keys[file.KeyID()].RetiredAt != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		bad := opts
		bad.KeyHistory = hist
		if rep := evidence.Verify(fileRuns[0], bad); rep.OK {
			t.Errorf("%s: a run pack verifies with an edited key history", name)
		}
	}
	// A retire event signed by a key the history never added is refused when written (a verifier
	// would ignore it: internal/evidence keyhistory tests).
	stranger, err := evidence.GenerateKey(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	forged := filepath.Join(dir, "forged.jsonl")
	if err := os.WriteFile(forged, before, 0o600); err != nil {
		t.Fatal(err)
	}
	pub, err := openPublisher(context.Background(), "", keys, "", kmsfake.AliasRef) // the store's dev TSA
	if err != nil {
		t.Fatal(err)
	}
	ev := evidence.KeyEvent{Type: evidence.KeyRetire, KeyID: file.KeyID(), Reason: "forged"}
	if err := evidence.AppendKeyEvent(context.Background(), forged, ev, stranger, pub.TSA, pub.Roots); err == nil {
		t.Error("a retire event signed by a key outside the history was written")
	}
	if code, _, _ := runCLI("keys", "retire-file-key", "--dir", keys); code != 2 {
		t.Errorf("retire-file-key without --kms-key: %d", code)
	}
}

// editEventPayload rewrites text inside a key history line's signed payload, leaving the
// signature and time-stamp as they were.
func editEventPayload(t *testing.T, line []byte, from, to string) []byte {
	t.Helper()
	var l struct {
		Envelope  *evidence.Envelope `json:"envelope"`
		Timestamp []byte             `json:"timestamp"`
	}
	if err := json.Unmarshal(line, &l); err != nil {
		t.Fatal(err)
	}
	payload, err := base64.StdEncoding.DecodeString(l.Envelope.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(payload, []byte(from)) {
		t.Fatalf("payload has no %q: %s", from, payload)
	}
	l.Envelope.Payload = base64.StdEncoding.EncodeToString(bytes.Replace(payload, []byte(from), []byte(to), 1))
	out, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
