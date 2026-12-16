package evidence

import (
	"crypto/ed25519"
	"crypto/x509"
	"fmt"
	"io/fs"
	"os"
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
	// History is the evaluated key history (supplied or shipped); its keys are included in Keys.
	History       *KeyHistory
	HistorySource string // "supplied", "shipped" or "" (none)
	HistoryErr    error
}

// SignerValidAt checks, against the key history, that keyID could sign at time at. With no
// history it returns nil (the caller reports that rotation and revocation were not checked).
func (t Trust) SignerValidAt(keyID string, at time.Time) error {
	if t.HistoryErr != nil {
		return fmt.Errorf("%s key history rejected: %w", t.HistorySource, t.HistoryErr)
	}
	if t.History == nil {
		return nil
	}
	return t.History.ValidAt(keyID, at)
}

// ResolveTrust applies the same rules as Verify (V01, V04) to a directory with keys/ and tsa/.
func ResolveTrust(dir string, opts VerifyOptions) Trust { return ResolveTrustFS(os.DirFS(dir), opts) }

// ResolveTrustFS is ResolveTrust for a pack held by fsys (a directory, or the in-memory copy of a
// ZIP archive).
func ResolveTrustFS(fsys fs.FS, opts VerifyOptions) Trust {
	t := Trust{Keys: map[string]ed25519.PublicKey{}}
	shipped := map[string]ed25519.PublicKey{}
	entries, _ := fs.ReadDir(fsys, DirKeys)
	for _, e := range entries {
		if DirKeys+"/"+e.Name() == FileKeyHistory {
			continue
		}
		b, err := fs.ReadFile(fsys, DirKeys+"/"+e.Name())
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
	if b, err := fs.ReadFile(fsys, FileTSARoot); err == nil {
		pool, perr := PoolFromPEM(b)
		if perr != nil {
			t.RootErr = perr
		} else if t.Roots == nil {
			t.Roots, t.RootsShipped = pool, true
		}
	}
	anchors := t.Keys
	if t.KeysShipped {
		anchors = nil
	}
	t.History, t.HistorySource, t.HistoryErr = resolveKeyHistory(fsys, opts, anchors, t.Roots)
	if t.History != nil {
		merged := map[string]ed25519.PublicKey{}
		for id, k := range t.Keys {
			merged[id] = k
		}
		for id, k := range t.History.PublicKeys() {
			merged[id] = k
		}
		t.Keys = merged
	}
	return t
}

// VerifySigned checks a DSSE envelope (payload type, trusted signature, canonical payload) and its
// RFC 3161 token, returning the payload and the token time.
func VerifySigned(envJSON, token []byte, payloadType string, keys map[string]ed25519.PublicKey, roots *x509.CertPool, resolve PayloadResolver) ([]byte, time.Time, error) {
	env, err := UnmarshalEnvelope(envJSON)
	if err != nil {
		return nil, time.Time{}, err
	}
	payload, _, err := VerifyEnvelopeResolved(env, payloadType, keys, resolve)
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
