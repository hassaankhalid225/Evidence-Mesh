package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

func check(t *testing.T, rep interface{ Text() string }, ok bool, wantOK bool, id string) {
	t.Helper()
	if ok != wantOK {
		t.Fatalf("verification OK=%v, want %v:\n%s", ok, wantOK, rep.Text())
	}
	if id != "" && !strings.Contains(rep.Text(), id) {
		t.Fatalf("report lacks %s:\n%s", id, rep.Text())
	}
}

// Rotation keeps old packs verifiable against the root key; revocation fails packs signed after
// the compromise time and refuses to sign more (FR-EVD-11 end to end through the CLI).
func TestKeyRotationAndRevocationThroughCLI(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	keys := filepath.Join(store, "keys")
	fx := oneFixtureDir(t, dir)
	demo := func() (int, string) {
		code, _, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--store", store)
		return code, e
	}
	if code, e := demo(); code != 0 {
		t.Fatalf("first demo: %s", e)
	}
	for _, f := range []string{fileHistory, fileRootPub, fileSigningPub} {
		if !exists(filepath.Join(keys, f)) {
			t.Fatalf("key directory lacks %s", f)
		}
	}
	rootPEM, err := os.ReadFile(filepath.Join(keys, fileRootPub)) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	root, err := evidence.ParsePublicKeyPEM(rootPEM)
	if err != nil {
		t.Fatal(err)
	}
	tsaRoot, err := os.ReadFile(filepath.Join(keys, "dev-tsa-root.pem")) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(tsaRoot)
	opts := func() evidence.VerifyOptions {
		h, err := os.ReadFile(filepath.Join(keys, fileHistory)) // #nosec G304 -- test temp dir
		if err != nil {
			t.Fatal(err)
		}
		return evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{root}, TSARoots: pool, KeyHistory: h}
	}

	// Time-stamps have one-second resolution (the development TSA; many real TSAs too), and a
	// signature stamped in the same second as the key's retirement counts as after it. Wait a
	// second so the first run is unambiguously before the rotation.
	time.Sleep(1100 * time.Millisecond)
	code, out, e := runCLI("keys", "rotate", "--dir", keys)
	if code != 0 || !strings.Contains(out, "rotated") {
		t.Fatalf("rotate: %d %s %s", code, out, e)
	}
	if code, e := demo(); code != 0 {
		t.Fatalf("demo after rotation: %s", e)
	}
	runs := runDirs(t, store)
	if len(runs) != 2 {
		t.Fatalf("runs = %v", runs)
	}
	// Both packs verify against the root key alone: the old one because the old key was valid
	// when it was stamped, the new one because the history carries the new key.
	for _, r := range runs {
		rep := evidence.Verify(r, opts())
		check(t, rep, rep.OK, true, "[PASS] V17")
	}
	period := filepath.Join(dir, "period")
	if code, _, e := runCLI("bundle", "--store", store, "--out", period); code != 0 {
		t.Fatalf("bundle: %s", e)
	}
	brep := bundle.Verify(period, opts())
	check(t, brep, brep.OK, true, "[PASS] P08")

	code, out, _ = runCLI("keys", "show", "--dir", keys)
	if code != 0 || !strings.Contains(out, "retired at") || !strings.Contains(out, "root") || !strings.Contains(out, "current") {
		t.Fatalf("show: %s", out)
	}

	// Revoke the current key as compromised since before the second run: that pack now fails
	// V17 against the independently supplied history; the first pack still verifies.
	newKey := currentKeyID(t, keys)
	since := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if code, _, _ := runCLI("keys", "revoke", "--dir", keys, "--key-id", newKey[:12], "--since", since); code != 2 {
		t.Fatalf("revoke without --reason: code %d, want 2", code)
	}
	code, out, e = runCLI("keys", "revoke", "--dir", keys, "--key-id", newKey[:12], "--since", since, "--reason", "test compromise")
	if code != 0 || !strings.Contains(out, "current signing key is now revoked") {
		t.Fatalf("revoke: %d %s %s", code, out, e)
	}
	results := map[bool]int{}
	for _, r := range runs {
		rep := evidence.Verify(r, opts())
		results[rep.OK]++
		if !rep.OK {
			check(t, rep, rep.OK, false, "[FAIL] V17")
		}
	}
	if results[true] != 1 || results[false] != 1 {
		t.Fatalf("after revocation: %v, want one pack passing (old key) and one failing (revoked key)", results)
	}
	brep = bundle.Verify(period, opts())
	check(t, brep, brep.OK, false, "")
	if code, e := demo(); code == 0 || !strings.Contains(e, "cannot sign now") {
		t.Fatalf("demo signed with a revoked key: code %d %s", code, e)
	}
	if code, out, _ := runCLI("keys", "show", "--dir", keys); code != 0 || !strings.Contains(out, "REVOKED") {
		t.Fatalf("show after revoke: %s", out)
	}
}

func TestKeysCommandErrors(t *testing.T) {
	dir := t.TempDir()
	if code, _, _ := runCLI("keys"); code != 2 {
		t.Errorf("keys with no subcommand: %d", code)
	}
	if code, _, _ := runCLI("keys", "rotate"); code != 2 {
		t.Errorf("rotate without --dir: %d", code)
	}
	if code, _, _ := runCLI("keys", "init", "--dir", dir); code != 1 {
		t.Errorf("init without a key: %d", code)
	}
	// An existing key without a history (a store from before key histories): init starts one,
	// a second init is refused, and rotate needs the history.
	legacy := filepath.Join(dir, "legacy")
	if _, err := evidence.GenerateKey(legacy); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runCLI("keys", "show", "--dir", legacy); code != 0 || !strings.Contains(out, "no key history") {
		t.Errorf("show legacy: %s", out)
	}
	if code, _, e := runCLI("keys", "rotate", "--dir", legacy); code != 1 || !strings.Contains(e, "keys init") {
		t.Errorf("rotate without history: %d %s", code, e)
	}
	if code, _, e := runCLI("keys", "init", "--dir", legacy); code != 0 {
		t.Fatalf("init: %s", e)
	}
	if code, _, _ := runCLI("keys", "init", "--dir", legacy); code != 1 {
		t.Error("second init accepted")
	}
	if code, _, e := runCLI("keys", "revoke", "--dir", legacy, "--key-id", "abc", "--since", "2026-01-01T00:00:00Z", "--reason", "x"); code != 1 || !strings.Contains(e, "8 hex") {
		t.Errorf("short key id: %d %s", code, e)
	}
	if code, _, e := runCLI("keys", "revoke", "--dir", legacy, "--key-id", "00000000", "--since", "2026-01-01T00:00:00Z", "--reason", "x"); code != 1 || !strings.Contains(e, "no key") {
		t.Errorf("unknown key id: %d %s", code, e)
	}
	if code, _, _ := runCLI("keys", "revoke", "--dir", legacy, "--key-id", "00000000", "--since", "yesterday", "--reason", "x"); code != 1 {
		t.Error("bad --since accepted")
	}
	// A leftover from an interrupted rotation blocks a new one.
	if err := os.Mkdir(filepath.Join(legacy, dirNextKey), 0o700); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("keys", "rotate", "--dir", legacy); code != 1 || !strings.Contains(e, "did not finish") {
		t.Errorf("rotate over leftover: %d %s", code, e)
	}
}

func oneFixtureDir(t *testing.T, dir string) string {
	t.Helper()
	fx := filepath.Join(dir, "fixtures")
	src, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "sim", "sim-chat-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fx, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx, "sim-chat-core.yaml"), src, 0o600); err != nil {
		t.Fatal(err)
	}
	return fx
}

func runDirs(t *testing.T, store string) []string {
	t.Helper()
	es, err := os.ReadDir(filepath.Join(store, bundle.DirRuns))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, filepath.Join(store, bundle.DirRuns, e.Name()))
	}
	return out
}

func currentKeyID(t *testing.T, keys string) string {
	t.Helper()
	s, err := evidence.LoadFileSigner(filepath.Join(keys, fileSigningKey))
	if err != nil {
		t.Fatal(err)
	}
	return s.KeyID()
}
