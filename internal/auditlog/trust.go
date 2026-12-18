package auditlog

import (
	"crypto/ed25519"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// LoadTrust builds a verifier's Trust from public keys (PEM) it obtained independently and,
// optionally, the publisher's key history. Without a history the keys themselves are trusted to
// sign tree heads. With one, the keys are its anchors (root keys, as for packs): the history must
// verify against them (and against roots, the trusted TSA roots, when the history is
// time-stamped), every key it holds is trusted, and A04 checks the signing key was valid when the
// head was issued.
func LoadTrust(keysPEM [][]byte, history []byte, roots *x509.CertPool) (Trust, error) {
	var pubs []ed25519.PublicKey
	for _, b := range keysPEM {
		pub, err := evidence.ParsePublicKeyPEM(b)
		if err != nil {
			return Trust{}, err
		}
		pubs = append(pubs, pub)
	}
	if len(pubs) == 0 {
		return Trust{}, errors.New("auditlog: no public key given (--key): a tree head is only checked against a key obtained independently of the export")
	}
	t := TrustKeys(pubs...)
	if history == nil {
		return t, nil
	}
	h, err := evidence.EvaluateKeyHistory(history, t.Keys, roots)
	if err != nil {
		return Trust{}, fmt.Errorf("auditlog: key history: %w", err)
	}
	return Trust{Keys: h.PublicKeys(), History: h}, nil
}

// ReadFile reads an export or head file for verification, refusing one over MaxExportBytes.
func ReadFile(path string) ([]byte, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() > MaxExportBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, int64(MaxExportBytes))
	}
	return os.ReadFile(filepath.Clean(path))
}

// Text renders the report for a terminal: one line per check, then the result.
func (r *Report) Text() string {
	var b strings.Builder
	for _, c := range r.Checks {
		mark := "PASS"
		if !c.OK {
			mark = "FAIL"
		}
		fmt.Fprintf(&b, "[%s] %s %s — %s\n", mark, c.ID, c.Name, c.Detail)
	}
	if r.OK {
		fmt.Fprintf(&b, "\nRESULT: audit %s verified: organisation %s, %d entries, root %s, signed by %s at %s (the signer's clock).\n",
			r.Kind, r.Organisation, r.TreeSize, r.RootHash, r.KeyID, r.IssuedAt)
	} else {
		b.WriteString("\nRESULT: VERIFICATION FAILED.\n")
	}
	return b.String()
}
