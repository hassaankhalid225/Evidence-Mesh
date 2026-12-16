// Package kmssign is an evidence.Signer whose Ed25519 private key is held in AWS KMS (ADR-0006,
// ADR-0008, ADR-0019). The key never leaves KMS; this package only asks KMS to sign and checks
// every answer before it is used.
//
// What AWS documents, and what this package relies on (all pages accessed 2026-12-16):
//
//   - Key spec ECC_NIST_EDWARDS25519 with signing algorithm ED25519_SHA_512 ("NIST FIPS 186-5,
//     Section 7.6, EdDSA signature ... KMS requires MessageType:RAW with this algorithm"),
//     https://docs.aws.amazon.com/kms/latest/developerguide/symm-asymm-choose-key-spec.html.
//     That is pure Ed25519, the scheme every EvidenceMesh pack already uses (ADR-0004), so a KMS
//     signature verifies with the same code and the same procedure as a file-key signature.
//   - Sign: "Messages can be 0-4096 bytes" (Message length constraints: 1 to 4096), MessageType
//     RAW means KMS "uses the standard signing algorithm, which begins with a hash function", and
//     ED25519_SHA_512 "requires AWS KMS MessageType:RAW". The response carries KeyId (the key
//     ARN), Signature and SigningAlgorithm,
//     https://docs.aws.amazon.com/kms/latest/APIReference/API_Sign.html.
//   - GetPublicKey: the public key is "a DER-encoded X.509 public key, also known as
//     SubjectPublicKeyInfo (SPKI), as defined in RFC 5280", and the response names KeySpec,
//     KeyUsage, SigningAlgorithms and KeyId (the key ARN),
//     https://docs.aws.amazon.com/kms/latest/APIReference/API_GetPublicKey.html.
//
// NOT STATED by AWS, so checked here at run time and failing closed (ADR-0008):
//
//   - the encoding of an Ed25519 signature in the Sign response: anything other than a 64-byte
//     RFC 8032 signature that verifies locally is refused (UNVERIFIED against a live key);
//   - the SPKI algorithm identifier of an Ed25519 public key: it is parsed with Go's x509 parser,
//     which accepts only the RFC 8410 identifier (UNVERIFIED against a live key).
//
// The private key cannot sign anything this package has not checked, but this package does not
// decide which keys are trusted: the caller must check that KeyID() is valid in the publisher's
// signed key history (ADR-0007), exactly as for a file key.
package kmssign

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/kms/types"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

const (
	// MaxMessageSize is the largest message KMS Sign accepts, in bytes ("Messages can be 0-4096
	// bytes", API_Sign, accessed 2026-12-16). Larger DSSE payloads are signed through a digest
	// statement (ADR-0008); evidence.SignEnvelopeFile reads this limit through MaxMessageSize.
	MaxMessageSize = 4096

	// KeySpec is the only KMS key spec this signer accepts: Ed25519.
	KeySpec = types.KeySpecEccNistEdwards25519

	// SigningAlgorithm is pure Ed25519 (FIPS 186-5 §7.6, RFC 8032). The pre-hash variant
	// ED25519_PH_SHA_512 is deliberately not used: it would be a second signature scheme for
	// every verifier, and AWS documents that it hashes the input twice (ADR-0008 option A).
	SigningAlgorithm = types.SigningAlgorithmSpecEd25519Sha512

	// DefaultTimeout bounds one Sign or GetPublicKey call, retries included.
	DefaultTimeout = 30 * time.Second

	// maxKeyRefLen is the documented length limit of KeyId (1 to 2048 characters).
	maxKeyRefLen = 2048
)

// API is the part of the KMS client the signer uses. *kms.Client implements it.
type API interface {
	GetPublicKey(ctx context.Context, in *kms.GetPublicKeyInput, optFns ...func(*kms.Options)) (*kms.GetPublicKeyOutput, error)
	Sign(ctx context.Context, in *kms.SignInput, optFns ...func(*kms.Options)) (*kms.SignOutput, error)
}

// Signer signs with an Ed25519 key held in AWS KMS. It implements evidence.Signer and
// evidence.MessageLimiter. It is safe for concurrent use.
type Signer struct {
	api     API
	keyARN  string // the key ARN GetPublicKey returned; every Sign call names this, not an alias
	pub     ed25519.PublicKey
	keyID   string // evidence.KeyID(pub)
	timeout time.Duration
}

var (
	_ evidence.Signer         = (*Signer)(nil)
	_ evidence.MessageLimiter = (*Signer)(nil)
)

// Open reads the public key of keyRef (a key ID, key ARN, alias name "alias/…" or alias ARN)
// with GetPublicKey and returns a signer for it. It refuses any key that is not an Ed25519
// signing key (KeySpec ECC_NIST_EDWARDS25519, KeyUsage SIGN_VERIFY, ED25519_SHA_512 among its
// signing algorithms) and any public key that is not a 32-byte Ed25519 key in SPKI form.
//
// The key ARN in the response is pinned: later Sign calls name the ARN, so re-pointing an alias
// while the signer is in use cannot switch keys silently.
func Open(ctx context.Context, api API, keyRef string) (*Signer, error) {
	if err := checkKeyRef(keyRef); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	out, err := api.GetPublicKey(ctx, &kms.GetPublicKeyInput{KeyId: &keyRef})
	if err != nil {
		return nil, fmt.Errorf("kms: GetPublicKey %s: %w", keyRef, err)
	}
	arn := deref(out.KeyId)
	switch {
	case !strings.HasPrefix(arn, "arn:"):
		return nil, fmt.Errorf("kms: GetPublicKey %s: the response does not name the key ARN (got %q)", keyRef, arn)
	case strings.Contains(keyRef, ":key/") && arn != keyRef,
		!strings.Contains(keyRef, "alias/") && !strings.HasPrefix(keyRef, "arn:") && !strings.HasSuffix(arn, ":key/"+keyRef):
		// A key ARN must come back unchanged, and a bare key ID must be the ARN's key ID. An
		// alias can point at any key, so it is pinned to the ARN returned here instead.
		return nil, fmt.Errorf("kms: GetPublicKey %s answered for another key (%s)", keyRef, arn)
	case out.KeySpec != KeySpec:
		return nil, fmt.Errorf("kms: key %s has key spec %q; EvidenceMesh signs only with Ed25519 (%s with %s), see ADR-0019",
			arn, out.KeySpec, KeySpec, SigningAlgorithm)
	case out.KeyUsage != types.KeyUsageTypeSignVerify:
		return nil, fmt.Errorf("kms: key %s has key usage %q, want %s", arn, out.KeyUsage, types.KeyUsageTypeSignVerify)
	case !hasAlgorithm(out.SigningAlgorithms, SigningAlgorithm):
		return nil, fmt.Errorf("kms: key %s does not offer signing algorithm %s (offers %v)", arn, SigningAlgorithm, out.SigningAlgorithms)
	}
	k, err := x509.ParsePKIXPublicKey(out.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("kms: key %s: public key is not a DER SubjectPublicKeyInfo: %w", arn, err)
	}
	pub, ok := k.(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("kms: key %s: public key is %T, not Ed25519, although its key spec says %s", arn, k, KeySpec)
	}
	pub = bytes.Clone(pub)
	return &Signer{api: api, keyARN: arn, pub: pub, keyID: evidence.KeyID(pub), timeout: DefaultTimeout}, nil
}

// KeyID implements evidence.Signer: the SHA-256 of the raw Ed25519 public key, as for any key.
func (s *Signer) KeyID() string { return s.keyID }

// Public implements evidence.Signer.
func (s *Signer) Public() ed25519.PublicKey { return bytes.Clone(s.pub) }

// KeyARN is the KMS key ARN the signer signs with (not secret; useful in operator messages).
func (s *Signer) KeyARN() string { return s.keyARN }

// MaxMessageSize implements evidence.MessageLimiter: the KMS Sign message limit.
func (s *Signer) MaxMessageSize() int { return MaxMessageSize }

// Sign implements evidence.Signer. It sends msg to KMS Sign as a RAW message with
// ED25519_SHA_512 and returns the signature only if KMS answered for the pinned key and
// algorithm, the signature is 64 bytes, and it verifies locally against the public key read by
// Open. A message over MaxMessageSize is refused before any request (callers sign a digest
// statement instead, ADR-0008).
//
// Throttling and server errors are retried by the client's bounded retryer (NewClient: at most
// MaxAttempts attempts in all) and then returned as errors; nothing is retried forever.
func (s *Signer) Sign(msg []byte) ([]byte, error) {
	if len(msg) == 0 {
		return nil, errors.New("kms: Sign: empty message (KMS requires at least 1 byte)")
	}
	if len(msg) > MaxMessageSize {
		return nil, fmt.Errorf("kms: Sign: message of %d bytes exceeds the KMS limit of %d bytes", len(msg), MaxMessageSize)
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()
	out, err := s.api.Sign(ctx, &kms.SignInput{
		KeyId:            &s.keyARN,
		Message:          msg,
		MessageType:      types.MessageTypeRaw,
		SigningAlgorithm: SigningAlgorithm,
	})
	if err != nil {
		return nil, fmt.Errorf("kms: Sign with %s: %w", s.keyARN, err)
	}
	if got := deref(out.KeyId); got != s.keyARN {
		return nil, fmt.Errorf("kms: Sign answered for key %q, not the pinned key %s", got, s.keyARN)
	}
	if out.SigningAlgorithm != SigningAlgorithm {
		return nil, fmt.Errorf("kms: Sign answered with algorithm %q, want %s", out.SigningAlgorithm, SigningAlgorithm)
	}
	if len(out.Signature) != ed25519.SignatureSize {
		return nil, fmt.Errorf("kms: Sign returned a %d-byte signature; an Ed25519 signature is %d bytes", len(out.Signature), ed25519.SignatureSize)
	}
	if !ed25519.Verify(s.pub, msg, out.Signature) {
		return nil, fmt.Errorf("kms: the signature from %s does not verify with its public key; refusing it", s.keyARN)
	}
	return bytes.Clone(out.Signature), nil
}

// checkKeyRef refuses an empty or over-long key reference and one with spaces or control
// characters, so that nothing odd reaches a request or an error message.
func checkKeyRef(ref string) error {
	if ref == "" || len(ref) > maxKeyRefLen {
		return fmt.Errorf("kms: key reference must be 1 to %d characters", maxKeyRefLen)
	}
	for _, r := range ref {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return errors.New("kms: key reference contains a space or control character")
		}
	}
	return nil
}

func hasAlgorithm(list []types.SigningAlgorithmSpec, want types.SigningAlgorithmSpec) bool {
	for _, a := range list {
		if a == want {
			return true
		}
	}
	return false
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
