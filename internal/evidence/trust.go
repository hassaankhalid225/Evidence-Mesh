package evidence

import (
	"crypto/ed25519"
	"crypto/x509"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Trust is the resolved set of keys and TSA roots used to verify one directory, plus how they
// were obtained (independently supplied, or shipped inside the directory).
type Trust struct {
	Keys          map[string]ed25519.PublicKey
	Roots         *x509.CertPool
	KeysShipped   bool // keys came from the directory itself (integrity only, not authorship)
	RootsShipped  bool // TSA root came from the directory itself (development TSA)
	ShippedKeyErr []string
	RootErr       error
}

// ResolveTrust applies the same rules as Verify (V01, V04) to a directory with keys/ and tsa/.
func ResolveTrust(dir string, opts VerifyOptions) Trust {
	t := Trust{Keys: map[string]ed25519.PublicKey{}}
	shipped := map[string]ed25519.PublicKey{}
	entries, _ := os.ReadDir(filepath.Join(dir, DirKeys))
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, DirKeys, e.Name()))
		var pub ed25519.PublicKey
		if err == nil {
			pub, err = ParsePublicKeyPEM(b)
		}
		if err != nil || e.Name() != KeyID(pub)+".pub.pem" {
			t.ShippedKeyErr = append(t.ShippedKeyErr, e.Name())
			continue
		}
		shipped[KeyID(pub)] = pub
	}
	for _, k := range opts.TrustedKeys {
		t.Keys[KeyID(k)] = k
	}
	if len(t.Keys) == 0 {
		t.Keys, t.KeysShipped = shipped, true
	}
	t.Roots = opts.TSARoots
	if b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(FileTSARoot))); err == nil {
		pool, perr := PoolFromPEM(b)
		if perr != nil {
			t.RootErr = perr
		} else if t.Roots == nil {
			t.Roots, t.RootsShipped = pool, true
		}
	}
	return t
}

// VerifySigned checks a DSSE envelope (payload type, trusted signature, canonical payload) and its
// RFC 3161 token, returning the payload and the token time.
func VerifySigned(envJSON, token []byte, payloadType string, keys map[string]ed25519.PublicKey, roots *x509.CertPool) ([]byte, time.Time, error) {
	env, err := UnmarshalEnvelope(envJSON)
	if err != nil {
		return nil, time.Time{}, err
	}
	payload, _, err := VerifyEnvelope(env, payloadType, keys)
	if err != nil {
		return nil, time.Time{}, err
	}
	if !isCanonical(payload) {
		return nil, time.Time{}, fmt.Errorf("evidence: payload is not RFC 8785 canonical JSON")
	}
	sig, err := SignatureBytes(env)
	if err != nil {
		return nil, time.Time{}, err
	}
	info, err := VerifyToken(token, sig, roots)
	if err != nil {
		return nil, time.Time{}, err
	}
	return payload, info.Time, nil
}
