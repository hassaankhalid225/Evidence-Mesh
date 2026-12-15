package evidence

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Files used by LoadOrCreateLocalTSA. The directory holds a private key: it is created 0700 and
// the key file 0600. This is a DEVELOPMENT TSA only — its root is trusted by nobody unless a
// verifier passes it explicitly — so it exists to let a run store (`emctl demo --store`) stamp
// every run under one root, making the period pack verifiable with a single --tsa-root.
const (
	localTSARootFile = "dev-tsa-root.pem"
	localTSACertFile = "dev-tsa-cert.pem"
	localTSAKeyFile  = "dev-tsa-key.pem"
)

// LoadOrCreateLocalTSA loads the development TSA persisted in dir, or creates and persists one.
func LoadOrCreateLocalTSA(dir string, clock func() time.Time) (*LocalTSA, error) {
	if clock == nil {
		clock = time.Now
	}
	rootPEM, errR := os.ReadFile(filepath.Join(dir, localTSARootFile)) // #nosec G304 -- operator-chosen store
	certPEM, errC := os.ReadFile(filepath.Join(dir, localTSACertFile)) // #nosec G304
	keyPEM, errK := os.ReadFile(filepath.Join(dir, localTSAKeyFile))   // #nosec G304
	switch {
	case errR == nil && errC == nil && errK == nil:
		return parseLocalTSA(rootPEM, certPEM, keyPEM, clock)
	case errors.Is(errR, os.ErrNotExist) && errors.Is(errC, os.ErrNotExist) && errors.Is(errK, os.ErrNotExist):
	default:
		return nil, fmt.Errorf("evidence: development TSA in %s is incomplete or unreadable; remove the dev-tsa-*.pem files to recreate it", dir)
	}
	t, err := NewLocalTSA(clock)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(t.key)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	files := []struct {
		name string
		data []byte
	}{
		{localTSAKeyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})},
		{localTSACertFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: t.cert.Raw})},
		{localTSARootFile, t.RootPEM},
	}
	for _, f := range files {
		fh, err := os.OpenFile(filepath.Join(dir, f.name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304
		if err != nil {
			return nil, err
		}
		if _, err := fh.Write(f.data); err != nil {
			_ = fh.Close()
			return nil, err
		}
		if err := fh.Close(); err != nil {
			return nil, err
		}
	}
	return t, nil
}

func parseLocalTSA(rootPEM, certPEM, keyPEM []byte, clock func() time.Time) (*LocalTSA, error) {
	cb, _ := pem.Decode(certPEM)
	kb, _ := pem.Decode(keyPEM)
	rb, _ := pem.Decode(rootPEM)
	if cb == nil || kb == nil || rb == nil {
		return nil, errors.New("evidence: development TSA files are not PEM")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, err
	}
	root, err := x509.ParseCertificate(rb.Bytes)
	if err != nil {
		return nil, err
	}
	if err := cert.CheckSignatureFrom(root); err != nil {
		return nil, fmt.Errorf("evidence: development TSA certificate does not chain to its root: %w", err)
	}
	key, err := x509.ParseECPrivateKey(kb.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok || !pub.Equal(&key.PublicKey) {
		return nil, errors.New("evidence: development TSA key does not match its certificate")
	}
	return &LocalTSA{RootPEM: rootPEM, cert: cert, key: key, clock: clock}, nil
}
