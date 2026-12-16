package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/kmssign"
	"github.com/hassaankhalid225/evidence-mesh/internal/kmssign/kmsfake"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// kmsEnv is a run store whose root key, every run pack and the period pack are signed by an
// Ed25519 key in the KMS contract fake, through the real AWS SDK client (ADR-0020).
func kmsEnv(t *testing.T) (*bundletest.Env, *kmsfake.Fake, string) {
	t.Helper()
	f := kmsfake.New(t)
	s, err := kmssign.Open(context.Background(), f.Client(), kmsfake.AliasRef)
	if err != nil {
		t.Fatal(err)
	}
	e := bundletest.NewWithSigner(t, s)
	e.Run(t, bundletest.T0, sim.DefaultProfile())
	e.Run(t, bundletest.T0.Add(time.Hour), sim.NamedProfiles()["edit-flag-removed"])
	period, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(2*time.Hour))
	return e, f, period
}

// A KMS-signed run pack and period pack verify with emverify against the root key, the TSA root
// and the key history obtained independently, with no change to the verifier: a KMS Ed25519
// signature is an ordinary Ed25519 signature, and large payloads use digest statements.
func TestKMSSignedPacksVerify(t *testing.T) {
	e, f, period := kmsEnv(t)
	flags := trustFiles(t, e)
	for _, pack := range []string{e.Store.RunDir(e.Runs[1]), period} {
		var out, errb bytes.Buffer
		if code := run(append(append([]string{}, flags...), pack), &out, &errb); code != 0 {
			t.Fatalf("%s: exit %d\n%s%s", pack, code, out.String(), errb.String())
		}
	}
	// The run manifest is far over 4096 bytes, so its signature covers a digest statement.
	var out, errb bytes.Buffer
	if run(append(append([]string{}, flags...), e.Store.RunDir(e.Runs[1])), &out, &errb); !strings.Contains(out.String(), "digest statement") {
		t.Errorf("the run pack report does not say a digest statement was signed:\n%s", out.String())
	}
	// The period index is signed inline or through a statement, depending on its size.
	idx, err := os.ReadFile(filepath.Join(period, bundle.FileIndex)) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	envJSON, err := os.ReadFile(filepath.Join(period, bundle.FileIndexEnvelope)) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	env, err := evidence.UnmarshalEnvelope(envJSON)
	if err != nil {
		t.Fatal(err)
	}
	if big := len(evidence.PAE(bundle.PayloadType, idx)) > kmssign.MaxMessageSize; big != (env.PayloadType == evidence.PayloadTypeDigestStatement) {
		t.Errorf("period index of %d bytes signed as %q", len(idx), env.PayloadType)
	}
	// Every KMS request was a RAW ED25519_SHA_512 message within the 4096-byte limit.
	if f.Count("Sign") == 0 {
		t.Fatal("nothing was signed through the fake")
	}
	for _, r := range f.Requests() {
		if r.Operation == "Sign" && (r.MessageType != "RAW" || r.SigningAlgorithm != "ED25519_SHA_512" || r.MessageLen > 4096) {
			t.Errorf("Sign request %+v", r)
		}
	}
}

// Negative cases: the wrong publisher key, a tampered statement or payload, and a signature of
// another algorithm (an ECDSA P-256 signature in place of the Ed25519 one) all fail.
func TestKMSSignedPackTampering(t *testing.T) {
	e, _, _ := kmsEnv(t)
	pack := e.Store.RunDir(e.Runs[1])
	flags := trustFiles(t, e)
	verify := func(args []string, dir string) (int, string) {
		var out, errb bytes.Buffer
		code := run(append(append([]string{}, args...), dir), &out, &errb)
		return code, out.String() + errb.String()
	}

	t.Run("wrong key", func(t *testing.T) {
		_, other, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		pem, err := evidence.PublicKeyPEM(other.Public().(ed25519.PublicKey))
		if err != nil {
			t.Fatal(err)
		}
		keyFile := filepath.Join(t.TempDir(), "other.pub.pem")
		if err := os.WriteFile(keyFile, pem, 0o600); err != nil {
			t.Fatal(err)
		}
		args := append([]string{}, flags...)
		args[1] = keyFile // --key <other root>
		if code, out := verify(args, pack); code != 1 {
			t.Fatalf("pack verified against another key: exit %d\n%s", code, out)
		}
	})

	cases := map[string]struct {
		file   string
		tamper func(t *testing.T, b []byte) []byte
		check  string
	}{
		"manifest payload changed": {evidence.FileManifest, func(_ *testing.T, b []byte) []byte {
			return bytes.Replace(b, []byte(`"FAIL"`), []byte(`"PASS"`), 1)
		}, "V03"},
		"statement size changed": {evidence.FileManifestEnvelope, func(t *testing.T, b []byte) []byte {
			return editStatement(t, b, func(s string) string {
				i := strings.Index(s, `"size":`)
				return s[:i] + `"size":1` + s[i+len(`"size":`):]
			})
		}, "V03"},
		"statement payload type changed": {evidence.FileManifestEnvelope, func(t *testing.T, b []byte) []byte {
			return editStatement(t, b, func(s string) string {
				return strings.Replace(s, evidence.PayloadTypeManifest, evidence.PayloadTypePlan, 1)
			})
		}, "V03"},
		"ECDSA P-256 signature in place of Ed25519": {evidence.FileManifestEnvelope, func(t *testing.T, b []byte) []byte {
			env, err := evidence.UnmarshalEnvelope(b)
			if err != nil {
				t.Fatal(err)
			}
			k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			payload, _ := base64.StdEncoding.DecodeString(env.Payload)
			sum := sha256.Sum256(evidence.PAE(env.PayloadType, payload))
			sig, err := ecdsa.SignASN1(rand.Reader, k, sum[:])
			if err != nil {
				t.Fatal(err)
			}
			env.Signatures[0].Sig = base64.StdEncoding.EncodeToString(sig)
			out, err := evidence.MarshalEnvelope(env)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}, "V03"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := copyDir(t, pack)
			p := filepath.Join(dir, tc.file)
			b, err := os.ReadFile(p) // #nosec G304 -- test temp dir
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, tc.tamper(t, b), 0o600); err != nil {
				t.Fatal(err)
			}
			code, out := verify(flags, dir)
			if code != 1 || !strings.Contains(out, "[FAIL] "+tc.check) {
				t.Fatalf("tampered pack: exit %d, want 1 with %s failing\n%s", code, tc.check, out)
			}
		})
	}

	// The period index statement: editing bundle.json fails P02.
	_, _, period := kmsEnv(t)
	dir := copyDir(t, period)
	p := filepath.Join(dir, bundle.FileIndex)
	b, err := os.ReadFile(p) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(b, ' '), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := verify(flags, dir); code != 1 || !strings.Contains(out, "[FAIL] P02") {
		t.Fatalf("tampered period index: exit %d\n%s", code, out)
	}
}

// editStatement rewrites the digest statement inside a manifest envelope, leaving the KMS
// signature as it was (so the signature no longer covers the statement).
func editStatement(t *testing.T, envJSON []byte, edit func(string) string) []byte {
	t.Helper()
	env, err := evidence.UnmarshalEnvelope(envJSON)
	if err != nil {
		t.Fatal(err)
	}
	if env.PayloadType != evidence.PayloadTypeDigestStatement {
		t.Fatalf("manifest envelope is %q, want a digest statement", env.PayloadType)
	}
	stmt, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		t.Fatal(err)
	}
	env.Payload = base64.StdEncoding.EncodeToString([]byte(edit(string(stmt))))
	out, err := evidence.MarshalEnvelope(env)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func copyDir(t *testing.T, src string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), filepath.Base(src))
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	return dst
}
