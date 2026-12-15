// Package evidence produces and verifies EvidenceMesh validation evidence: pre-registered test
// plans, signed run manifests, RFC 3161 timestamps and self-contained evidence packs that an
// independent expert can verify offline (ADR-0004, docs/methodology/VERIFYING_EVIDENCE.md).
package evidence

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Signer signs evidence. Implementations: FileSigner (dev / self-hosted); KMS/HSM signers later.
type Signer interface {
	KeyID() string
	Public() ed25519.PublicKey
	Sign(msg []byte) ([]byte, error)
}

// KeyID is the lowercase hex SHA-256 of the raw 32-byte Ed25519 public key.
func KeyID(pub ed25519.PublicKey) string {
	s := sha256.Sum256(pub)
	return hex.EncodeToString(s[:])
}

// FileSigner holds an Ed25519 private key loaded from a PKCS#8 PEM file.
type FileSigner struct{ priv ed25519.PrivateKey }

// KeyID implements Signer.
func (s *FileSigner) KeyID() string { return KeyID(s.Public()) }

// Public implements Signer.
func (s *FileSigner) Public() ed25519.PublicKey { return s.priv.Public().(ed25519.PublicKey) }

// Sign implements Signer. Ed25519 signatures are deterministic (RFC 8032).
func (s *FileSigner) Sign(msg []byte) ([]byte, error) { return ed25519.Sign(s.priv, msg), nil }

// GenerateKey creates a new key pair and writes <dir>/signing-key.pem (0600) and
// <dir>/signing-key.pub.pem. It refuses to overwrite an existing private key.
func GenerateKey(dir string) (*FileSigner, error) {
	privPath := filepath.Join(dir, "signing-key.pem")
	if _, err := os.Stat(privPath); err == nil {
		return nil, fmt.Errorf("evidence: %s already exists; refusing to overwrite a signing key", privPath)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(privPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return nil, err
	}
	s := &FileSigner{priv: priv}
	pubPEM, err := PublicKeyPEM(s.Public())
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "signing-key.pub.pem"), pubPEM, 0o600); err != nil {
		return nil, err
	}
	return s, nil
}

// LoadFileSigner reads a PKCS#8 PEM Ed25519 private key.
func LoadFileSigner(path string) (*FileSigner, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil || blk.Type != "PRIVATE KEY" {
		return nil, errors.New("evidence: signing key must be a PKCS#8 'PRIVATE KEY' PEM block")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	priv, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("evidence: signing key is not Ed25519")
	}
	return &FileSigner{priv: priv}, nil
}

// NewFileSignerFromSeed builds a signer from a 32-byte seed (tests and reproducible demos only).
func NewFileSignerFromSeed(seed []byte) (*FileSigner, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("evidence: seed must be %d bytes", ed25519.SeedSize)
	}
	return &FileSigner{priv: ed25519.NewKeyFromSeed(seed)}, nil
}

// PublicKeyPEM encodes an Ed25519 public key as a PKIX "PUBLIC KEY" PEM block.
func PublicKeyPEM(pub ed25519.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}

// ParsePublicKeyPEM decodes a PKIX Ed25519 public key.
func ParsePublicKeyPEM(b []byte) (ed25519.PublicKey, error) {
	blk, _ := pem.Decode(b)
	if blk == nil || blk.Type != "PUBLIC KEY" {
		return nil, errors.New("evidence: expected a 'PUBLIC KEY' PEM block")
	}
	k, err := x509.ParsePKIXPublicKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := k.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("evidence: public key is not Ed25519")
	}
	return pub, nil
}
