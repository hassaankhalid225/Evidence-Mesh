package evidence_test

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// kmsLikeSigner behaves like AWS KMS Sign with ED25519_SHA_512 / RAW: it refuses messages over
// 4096 bytes and declares that limit (ADR-0008).
type kmsLikeSigner struct {
	*evidence.FileSigner
	calls int
}

func (k *kmsLikeSigner) MaxMessageSize() int { return 4096 }

func (k *kmsLikeSigner) Sign(msg []byte) ([]byte, error) {
	k.calls++
	if len(msg) > 4096 {
		return nil, fmt.Errorf("message of %d bytes exceeds 4096", len(msg))
	}
	return k.FileSigner.Sign(msg)
}

func readEnv(t *testing.T, path string) *evidence.Envelope {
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

func TestDigestStatementPackVerifies(t *testing.T) {
	ks := &kmsLikeSigner{FileSigner: fixedSigner(t)}
	b := buildPackSigned(t, sim.NamedProfiles()["edit-flag-removed"], nil, ks)
	man := readEnv(t, filepath.Join(b.dir, evidence.FileManifestEnvelope))
	if man.PayloadType != evidence.PayloadTypeDigestStatement {
		t.Fatalf("manifest envelope type %q: the manifest should exceed 4096 bytes and be signed via a digest statement", man.PayloadType)
	}
	rep := evidence.Verify(b.dir, b.strict())
	if !rep.OK {
		t.Fatalf("pack signed via digest statements does not verify:\n%s", rep.Text())
	}
	if !strings.Contains(rep.Text(), "digest statement") {
		t.Fatalf("report does not say the signature covers a digest statement:\n%s", rep.Text())
	}
	// The plain DSSE API refuses a statement it cannot check against the pack's files.
	if _, _, err := evidence.VerifyEnvelope(man, evidence.PayloadTypeManifest, map[string]ed25519.PublicKey{ks.KeyID(): ks.Public()}); err == nil {
		t.Fatal("VerifyEnvelope accepted a digest statement without the pack's files")
	}
}

func TestDigestStatementTampering(t *testing.T) {
	ks := &kmsLikeSigner{FileSigner: fixedSigner(t)}
	b := buildPackSigned(t, sim.NamedProfiles()["edit-flag-removed"], nil, ks)
	manPath := filepath.Join(b.dir, evidence.FileManifest)
	orig, err := os.ReadFile(manPath) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(b.dir, evidence.FileManifestEnvelope)
	origEnv, err := os.ReadFile(envPath) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	restore := func() {
		if err := os.WriteFile(manPath, orig, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(envPath, origEnv, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// resign replaces the manifest envelope with a correctly signed statement (as a key holder
	// could), to show the verifier checks the statement's content, not only its signature.
	resign := func(stmt []byte) {
		env, err := evidence.SignEnvelope(evidence.PayloadTypeDigestStatement, stmt, ks.FileSigner)
		if err != nil {
			t.Fatal(err)
		}
		js, err := evidence.MarshalEnvelope(env)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(envPath, js, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stmtFor := func(file, typ string, payload []byte) []byte {
		st := evidence.DigestStatement{File: file, PayloadType: typ, SHA256: sha256Hex(payload), Size: len(payload)}
		c, err := canon.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	cases := map[string]struct {
		tamper func()
		want   string
	}{
		"manifest byte changed": {func() {
			mod := []byte(strings.Replace(string(orig), `"FAIL"`, `"PASS"`, 1))
			if err := os.WriteFile(manPath, mod, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "SHA-256"},
		"manifest extended": {func() {
			if err := os.WriteFile(manPath, append(append([]byte{}, orig...), ' '), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "bytes"},
		"statement names another file":       {func() { resign(stmtFor("../manifest.json", evidence.PayloadTypeManifest, orig)) }, "invalid file path"},
		"statement for another payload type": {func() { resign(stmtFor(evidence.FileManifest, evidence.PayloadTypePlan, orig)) }, "payload type"},
		"statement not canonical": {func() {
			resign([]byte(strings.Replace(string(stmtFor(evidence.FileManifest, evidence.PayloadTypeManifest, orig)), ",", ", ", 1)))
		}, "canonical"},
		"statement with an unknown field": {func() {
			s := string(stmtFor(evidence.FileManifest, evidence.PayloadTypeManifest, orig))
			resign([]byte(`{"extra":1,` + s[1:]))
		}, "unknown field"},
		"statement signature changed": {func() {
			env := readEnv(t, envPath)
			sig, _ := base64.StdEncoding.DecodeString(env.Signatures[0].Sig)
			sig[0] ^= 1
			env.Signatures[0].Sig = base64.StdEncoding.EncodeToString(sig)
			js, _ := evidence.MarshalEnvelope(env)
			if err := os.WriteFile(envPath, js, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "no valid signature"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			defer restore()
			tc.tamper()
			rep := evidence.Verify(b.dir, b.strict())
			if rep.OK {
				t.Fatalf("tampered pack verified:\n%s", rep.Text())
			}
			var v03 string
			for _, c := range rep.Checks {
				if c.ID == "V03" {
					v03 = c.Detail
				}
			}
			if !strings.Contains(v03, tc.want) {
				t.Fatalf("V03 detail %q does not mention %q\n%s", v03, tc.want, rep.Text())
			}
		})
	}
	restore()
	if rep := evidence.Verify(b.dir, b.strict()); !rep.OK {
		t.Fatalf("restored pack no longer verifies:\n%s", rep.Text())
	}
}

func TestSignEnvelopeLimits(t *testing.T) {
	ks := &kmsLikeSigner{FileSigner: fixedSigner(t)}
	big := []byte(`{"a":"` + strings.Repeat("x", 5000) + `"}`)
	if _, err := evidence.SignEnvelope(evidence.PayloadTypeManifest, big, ks); err == nil || ks.calls != 0 {
		t.Fatalf("a payload over the limit with no file was signed (err %v, sign calls %d)", err, ks.calls)
	}
	small := []byte(`{"a":1}`)
	env, err := evidence.SignEnvelopeFile(evidence.PayloadTypeManifest, small, evidence.FileManifest, ks)
	if err != nil || env.PayloadType != evidence.PayloadTypeManifest {
		t.Fatalf("small payload: %v %v (should stay inline)", env, err)
	}
	// An unlimited signer never uses a statement, whatever the size.
	env, err = evidence.SignEnvelopeFile(evidence.PayloadTypeManifest, big, evidence.FileManifest, fixedSigner(t))
	if err != nil || env.PayloadType != evidence.PayloadTypeManifest {
		t.Fatalf("unlimited signer: %v %v", env, err)
	}
	// DirResolver refuses anything but a clean relative path inside the pack.
	r := evidence.DirResolver(t.TempDir())
	for _, p := range []string{"../x", "/etc/passwd", ".", "", `a\b`, "a/../b"} {
		if _, err := r(p); err == nil || errors.Is(err, os.ErrNotExist) {
			t.Errorf("DirResolver(%q) = %v, want a path error", p, err)
		}
	}
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
