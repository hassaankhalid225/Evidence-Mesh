package evidence

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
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
)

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

// SignEnvelope signs payload with s.
func SignEnvelope(payloadType string, payload []byte, s Signer) (*Envelope, error) {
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
// payload type is the expected one. It returns the payload bytes and the verifying key ID.
func VerifyEnvelope(env *Envelope, wantType string, trusted map[string]ed25519.PublicKey) ([]byte, string, error) {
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
