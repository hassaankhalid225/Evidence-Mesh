package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/kmssign/kmsfake"
)

// kmsEnvironment points the standard AWS credential chain and the KMS endpoint at the contract
// fake, the way an operator's environment would point at AWS: emctl reads nothing AWS-related
// from its own flags or files.
func kmsEnvironment(t *testing.T) *kmsfake.Fake {
	t.Helper()
	f := kmsfake.New(t)
	dir := t.TempDir()
	for k, v := range map[string]string{
		"AWS_CONFIG_FILE": filepath.Join(dir, "config"), "AWS_SHARED_CREDENTIALS_FILE": filepath.Join(dir, "credentials"),
		"AWS_PROFILE": "", "AWS_DEFAULT_REGION": "", "AWS_SESSION_TOKEN": "", "AWS_ENDPOINT_URL": "",
		"AWS_EC2_METADATA_DISABLED": "true", "AWS_WEB_IDENTITY_TOKEN_FILE": "", "AWS_ROLE_ARN": "", "AWS_MAX_ATTEMPTS": "",
		"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI": "", "AWS_CONTAINER_CREDENTIALS_FULL_URI": "",
		"AWS_REGION": kmsfake.Region, "AWS_ACCESS_KEY_ID": kmsfake.TestAccessKeyID, "AWS_SECRET_ACCESS_KEY": kmsfake.TestSecretAccessKey,
		"AWS_ENDPOINT_URL_KMS": f.URL,
	} {
		t.Setenv(k, v)
	}
	return f
}

// The whole M8 path through the CLI: a store's key history gets the KMS key (`keys add-kms`,
// signed by the file root key), run packs and a period pack are signed by KMS (`--kms-key`), and
// all of them verify against the root key alone (FR-EVD-11). A KMS key the history does not hold
// cannot sign.
func TestKMSKeyThroughCLI(t *testing.T) {
	f := kmsEnvironment(t)
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	keys := filepath.Join(store, "keys")
	fx := oneFixtureDir(t, dir)
	demo := func(extra ...string) (int, string) {
		code, _, e := runCLI(append([]string{"demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--store", store}, extra...)...)
		return code, e
	}

	// Before the store has a key history, --kms-key is refused and KMS is never called.
	if code, e := demo("--kms-key", kmsfake.AliasRef); code != 1 || !strings.Contains(e, "no key history") {
		t.Fatalf("demo --kms-key without a history: code %d %s", code, e)
	}
	if f.Count("GetPublicKey")+f.Count("Sign") != 0 {
		t.Fatal("KMS was called for a store without a key history")
	}
	if code, e := demo(); code != 0 { // file root key and history
		t.Fatalf("first demo: %s", e)
	}
	// A KMS key that is not in the history cannot sign (V17 would fail every pack).
	if code, e := demo("--kms-key", kmsfake.AliasRef); code != 1 || !strings.Contains(e, "cannot sign now") {
		t.Fatalf("demo with a KMS key outside the history: code %d %s", code, e)
	}
	if f.Count("Sign") != 0 {
		t.Fatal("a KMS key outside the history was asked to sign")
	}
	if code, _, _ := runCLI("demo", "--out", filepath.Join(dir, "o"), "--key", filepath.Join(keys, fileSigningKey), "--kms-key", kmsfake.AliasRef); code != 1 {
		t.Errorf("--key with --kms-key: code %d", code)
	}

	// Add the KMS key to the history, signed by the file root key. A second add is refused.
	code, out, e := runCLI("keys", "add-kms", "--dir", keys, "--kms-key", kmsfake.AliasRef)
	if code != 0 || !strings.Contains(out, kmsfake.KeyARN) || !strings.Contains(out, evidence.KeyID(f.Public())) {
		t.Fatalf("keys add-kms: %d %s %s", code, out, e)
	}
	if code, _, e := runCLI("keys", "add-kms", "--dir", keys, "--kms-key", kmsfake.KeyARN); code != 1 || !strings.Contains(e, "already in") {
		t.Fatalf("second add-kms: %d %s", code, e)
	}
	if code, _, _ := runCLI("keys", "add-kms", "--dir", keys); code != 2 {
		t.Errorf("add-kms without --kms-key: code %d", code)
	}
	if f.Count("Sign") != 0 {
		t.Fatal("add-kms must not use the KMS key to sign: the file key signs the add event")
	}

	if code, e := demo("--kms-key", kmsfake.AliasRef); code != 0 {
		t.Fatalf("demo --kms-key: %s", e)
	}
	runs := runDirs(t, store)
	if len(runs) != 2 {
		t.Fatalf("runs = %v", runs)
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
	hist, err := os.ReadFile(filepath.Join(keys, fileHistory)) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	opts := evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{root}, TSARoots: pool, KeyHistory: hist}
	kmsSigned := 0
	for _, r := range runs {
		rep := evidence.Verify(r, opts)
		check(t, rep, rep.OK, true, "[PASS] V17")
		env := readEnvelope(t, filepath.Join(r, evidence.FileManifestEnvelope))
		if env.Signatures[0].KeyID == evidence.KeyID(f.Public()) {
			kmsSigned++
			if env.PayloadType != evidence.PayloadTypeDigestStatement {
				t.Errorf("KMS-signed manifest envelope is %q, want a digest statement (manifest > 4096 bytes)", env.PayloadType)
			}
		}
	}
	if kmsSigned != 1 {
		t.Fatalf("%d run packs signed by the KMS key, want 1", kmsSigned)
	}

	// Period pack and published head signed by KMS; the pack holds runs of both keys.
	period := filepath.Join(dir, "period")
	if code, _, e := runCLI("bundle", "--store", store, "--out", period, "--kms-key", kmsfake.AliasRef); code != 0 {
		t.Fatalf("bundle --kms-key: %s", e)
	}
	brep := bundle.Verify(period, opts)
	check(t, brep, brep.OK, true, "[PASS] P02")
	if env := readEnvelope(t, filepath.Join(period, bundle.FileIndexEnvelope)); env.Signatures[0].KeyID != evidence.KeyID(f.Public()) {
		t.Errorf("period index signed by %s, want the KMS key", env.Signatures[0].KeyID)
	}
	if code, _, e := runCLI("heads", "--store", store, "--kms-key", kmsfake.AliasRef); code != 0 {
		t.Fatalf("heads --kms-key: %s", e)
	}

	// Every request was RAW ED25519_SHA_512 on the pinned ARN, within the 4096-byte limit, and
	// the secret access key was never sent.
	for _, r := range f.Requests() {
		if r.Operation == "Sign" && (r.KeyID != kmsfake.KeyARN || r.MessageType != "RAW" || r.SigningAlgorithm != "ED25519_SHA_512" || r.MessageLen > 4096) {
			t.Errorf("Sign request %+v", r)
		}
		if strings.Contains(r.Authorization+r.Body, kmsfake.TestSecretAccessKey) {
			t.Error("the secret access key was sent")
		}
	}

	// The alias now points at another Ed25519 key (public key mismatch with the key history):
	// emctl refuses to sign with it.
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f.SetKey(t, other)
	before := f.Count("Sign")
	if code, _, e := runCLI("bundle", "--store", store, "--out", filepath.Join(dir, "period2"), "--kms-key", kmsfake.AliasRef); code != 1 || !strings.Contains(e, "cannot sign now") {
		t.Fatalf("bundle with a re-pointed alias: code %d %s", code, e)
	}
	if f.Count("Sign") != before {
		t.Error("a key outside the history was asked to sign")
	}

	// KMS refusing (access denied) fails the command; nothing is written.
	f.SetKey(t, other)
	f.SetFault(func(string, int) *kmsfake.APIError { e := kmsfake.ErrAccessDenied; return &e })
	if code, _, e := runCLI("heads", "--store", store, "--kms-key", kmsfake.AliasRef); code != 1 || !strings.Contains(e, "AccessDeniedException") ||
		strings.Contains(e, kmsfake.TestSecretAccessKey) {
		t.Fatalf("heads with access denied: code %d %s", code, e)
	}
}

func readEnvelope(t *testing.T, path string) *evidence.Envelope {
	t.Helper()
	b, err := os.ReadFile(path) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	env, err := evidence.UnmarshalEnvelope(b)
	if err != nil {
		t.Fatal(err)
	}
	return env
}
