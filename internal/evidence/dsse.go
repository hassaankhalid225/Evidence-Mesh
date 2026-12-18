package evidence

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
)

// Envelope is a DSSE (Dead Simple Signing Envelope, as used by in-toto/Sigstore) envelope.
// Spec: https://github.com/secure-systems-lab/dsse/blob/master/envelope.md
type Envelope struct {
	PayloadType string      `json:"payloadType"`
	Payload     string      `json:"payload"` // standard base64 of the payload bytes
	Signatures  []Signature `json:"signatures"`
}

// Signature is one DSSE signature.
type Signature struct {
	KeyID string `json:"keyid"`
	Sig   string `json:"sig"` // standard base64
}

// Payload types used by EvidenceMesh.
const (
	PayloadTypeManifest = "application/vnd.evidencemesh.run-manifest+json; version=1"
	PayloadTypePlan     = "application/vnd.evidencemesh.test-plan+json; version=1"
	// PayloadTypePreRegistration is the payload type of the pre-registration signed before
	// seeding (ADR-0026, rule sets with PlanBeforeSeed).
	PayloadTypePreRegistration = "application/vnd.evidencemesh.pre-registration+json; version=1"
	// PayloadTypeDigestStatement is the payload type of a digest statement (ADR-0008).
	PayloadTypeDigestStatement = "application/vnd.evidencemesh.digest-statement+json; version=1"
)

// DigestStatement is signed instead of a payload that is too large for the signer (ADR-0008): it
// names the real payload's type, SHA-256 and size, and the pack file that holds it byte for byte.
type DigestStatement struct {
	File        string `json:"file"`
	PayloadType string `json:"payloadType"`
	SHA256      string `json:"sha256"`
	Size        int    `json:"size"`
}

// MessageLimiter is implemented by signers that can sign at most MaxMessageSize bytes (for
// example AWS KMS Sign with Ed25519: 4096 bytes). 0 means no limit.
type MessageLimiter interface {
	MaxMessageSize() int
}

// PayloadResolver returns the bytes of a pack file named by a digest statement.
type PayloadResolver func(file string) ([]byte, error)

// DirResolver resolves digest-statement files inside the pack directory dir. Only clean relative
// paths inside the pack are accepted (no "..", no absolute paths, no backslashes).
func DirResolver(dir string) PayloadResolver { return FSResolver(os.DirFS(dir)) }

// FSResolver resolves digest-statement files inside the pack held by fsys (a directory, or the
// in-memory copy of a ZIP archive). Only clean relative paths inside the pack are accepted (no
// "..", no absolute paths, no backslashes).
func FSResolver(fsys fs.FS) PayloadResolver {
	return func(file string) ([]byte, error) {
		if !fs.ValidPath(file) || file == "." || bytes.ContainsRune([]byte(file), '\\') {
			return nil, fmt.Errorf("evidence: digest statement names an invalid file path %q", file)
		}
		return fs.ReadFile(fsys, file)
	}
}

// PAE is the DSSE Pre-Authentication Encoding:
//
//	"DSSEv1" SP LEN(type) SP type SP LEN(body) SP body
//
// where LEN is the ASCII decimal byte length. Signing PAE (not the raw payload) binds the payload
// type, so a plan signature can never be replayed as a manifest signature.
func PAE(payloadType string, payload []byte) []byte {
	out := []byte("DSSEv1 " + strconv.Itoa(len(payloadType)) + " " + payloadType + " " + strconv.Itoa(len(payload)) + " ")
	return append(out, payload...)
}

// SignEnvelope signs payload with s. It fails if the payload is too large for s; use
// SignEnvelopeFile when the payload is also stored as a pack file.
func SignEnvelope(payloadType string, payload []byte, s Signer) (*Envelope, error) {
	return SignEnvelopeFile(payloadType, payload, "", s)
}

// SignEnvelopeFile signs payload with s. If PAE(payloadType, payload) is larger than the signer's
// MaxMessageSize, it signs a DigestStatement for the pack file `file` instead (ADR-0008); the
// caller must store payload at that path byte for byte.
func SignEnvelopeFile(payloadType string, payload []byte, file string, s Signer) (*Envelope, error) {
	limit := 0
	if l, ok := s.(MessageLimiter); ok {
		limit = l.MaxMessageSize()
	}
	if limit > 0 && len(PAE(payloadType, payload)) > limit {
		if file == "" {
			return nil, fmt.Errorf("evidence: payload (%d bytes) exceeds the signer's %d-byte limit and is not stored as a file", len(payload), limit)
		}
		sum := sha256.Sum256(payload)
		stmt, err := canon.Marshal(DigestStatement{File: file, PayloadType: payloadType, SHA256: hex.EncodeToString(sum[:]), Size: len(payload)})
		if err != nil {
			return nil, err
		}
		if len(PAE(PayloadTypeDigestStatement, stmt)) > limit {
			return nil, fmt.Errorf("evidence: digest statement exceeds the signer's %d-byte limit", limit)
		}
		payloadType, payload = PayloadTypeDigestStatement, stmt
	}
	sig, err := s.Sign(PAE(payloadType, payload))
	if err != nil {
		return nil, fmt.Errorf("evidence: sign: %w", err)
	}
	return &Envelope{
		PayloadType: payloadType,
		Payload:     base64.StdEncoding.EncodeToString(payload),
		Signatures:  []Signature{{KeyID: s.KeyID(), Sig: base64.StdEncoding.EncodeToString(sig)}},
	}, nil
}

// ErrBadSignature is returned when no signature verifies with a trusted key.
var ErrBadSignature = errors.New("evidence: no valid signature from a trusted key")

// VerifyEnvelope checks that at least one signature verifies with a trusted key and that the
// payload type is the expected one. It returns the payload bytes and the verifying key ID. A
// digest-statement envelope is refused: use VerifyEnvelopeResolved with the pack's files.
func VerifyEnvelope(env *Envelope, wantType string, trusted map[string]ed25519.PublicKey) ([]byte, string, error) {
	return VerifyEnvelopeResolved(env, wantType, trusted, nil)
}

// VerifyEnvelopeResolved is VerifyEnvelope that also accepts a digest statement (ADR-0008): the
// statement's signature is verified, then its payload type must be wantType, and the file it
// names (read with resolve) must have exactly its size and SHA-256. The file's bytes are returned
// as the payload. Any mismatch is a verification failure.
func VerifyEnvelopeResolved(env *Envelope, wantType string, trusted map[string]ed25519.PublicKey, resolve PayloadResolver) ([]byte, string, error) {
	if env.PayloadType == PayloadTypeDigestStatement && wantType != PayloadTypeDigestStatement {
		stmtBytes, kid, err := verifyInline(env, PayloadTypeDigestStatement, trusted)
		if err != nil {
			return nil, "", err
		}
		if resolve == nil {
			return nil, "", errors.New("evidence: digest-statement envelope, but the pack's files are not available to check it")
		}
		payload, err := checkStatement(stmtBytes, wantType, resolve)
		if err != nil {
			return nil, "", err
		}
		return payload, kid, nil
	}
	return verifyInline(env, wantType, trusted)
}

func checkStatement(stmtBytes []byte, wantType string, resolve PayloadResolver) ([]byte, error) {
	c, err := canon.Canonicalize(stmtBytes)
	if err != nil || !bytes.Equal(c, stmtBytes) {
		return nil, errors.New("evidence: digest statement is not RFC 8785 canonical JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(stmtBytes))
	dec.DisallowUnknownFields()
	var st DigestStatement
	if err := dec.Decode(&st); err != nil {
		return nil, fmt.Errorf("evidence: digest statement: %w", err)
	}
	if st.PayloadType != wantType {
		return nil, fmt.Errorf("evidence: digest statement is for payload type %q, want %q", st.PayloadType, wantType)
	}
	payload, err := resolve(st.File)
	if err != nil {
		return nil, fmt.Errorf("evidence: digest statement file %q: %w", st.File, err)
	}
	if len(payload) != st.Size {
		return nil, fmt.Errorf("evidence: %s is %d bytes; the signed digest statement says %d", st.File, len(payload), st.Size)
	}
	sum := sha256.Sum256(payload)
	if hex.EncodeToString(sum[:]) != st.SHA256 {
		return nil, fmt.Errorf("evidence: SHA-256 of %s does not match the signed digest statement", st.File)
	}
	return payload, nil
}

func verifyInline(env *Envelope, wantType string, trusted map[string]ed25519.PublicKey) ([]byte, string, error) {
	if env.PayloadType != wantType {
		return nil, "", fmt.Errorf("evidence: payload type %q, want %q", env.PayloadType, wantType)
	}
	payload, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		return nil, "", fmt.Errorf("evidence: payload base64: %w", err)
	}
	pae := PAE(env.PayloadType, payload)
	for _, s := range env.Signatures {
		pub, ok := trusted[s.KeyID]
		if !ok || KeyID(pub) != s.KeyID {
			continue
		}
		sig, err := base64.StdEncoding.DecodeString(s.Sig)
		if err != nil {
			continue
		}
		if ed25519.Verify(pub, pae, sig) {
			return payload, s.KeyID, nil
		}
	}
	return nil, "", ErrBadSignature
}

// MarshalEnvelope renders an envelope as indented JSON (the envelope itself is not signed, so
// its formatting does not matter; the payload bytes inside are canonical).
func MarshalEnvelope(env *Envelope) ([]byte, error) { return json.MarshalIndent(env, "", "  ") }

// UnmarshalEnvelope parses an envelope.
func UnmarshalEnvelope(b []byte) (*Envelope, error) {
	var env Envelope
	if err := json.Unmarshal(b, &env); err != nil {
		return nil, fmt.Errorf("evidence: envelope: %w", err)
	}
	return &env, nil
}

// SignatureBytes returns the first signature's raw bytes (what RFC 3161 timestamps cover).
func SignatureBytes(env *Envelope) ([]byte, error) {
	if len(env.Signatures) == 0 {
		return nil, errors.New("evidence: envelope has no signatures")
	}
	return base64.StdEncoding.DecodeString(env.Signatures[0].Sig)
}
