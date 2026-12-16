package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/digitorus/pkcs7"
	"github.com/digitorus/timestamp"
)

// TSAIdentity identifies the time-stamp authority that stamped a run (PRD FR-EVD-04 "TSA
// identity"), as observed in the plan's RFC 3161 token (plan.tsr), the first token of the run and
// the only one that exists before the manifest is sealed. The certificate fields are those of the
// certificate that actually signed the token's CMS SignedData (RFC 3161 §2.4.2: a TimeStampToken
// is a ContentInfo whose content is SignedData; RFC 5652 §5.3: the SignerInfo's sid identifies
// the signer's certificate; RFC 3161 and RFC 5652, accessed 2026-12-16), the same certificate
// VerifyToken chain-checks. The policy is TSTInfo.policy, which "MUST indicate the TSA's policy
// under which the response was produced" (RFC 3161 §2.4.2).
//
// The record is signed with the manifest and hashed into the configuration fingerprint
// (component "tsa"). V16 derives it again from plan.tsr. A TSA identity change never changes
// findings, the verdict or the result hash, and drift attribution does not count it as our
// change (NotAttributableComponents).
type TSAIdentity struct {
	// Name is how the run named its TSA (Timestamper.Name: the URL of an RFC 3161 TSA, or
	// local-development-tsa); equal to the manifest's tsa field.
	Name string `json:"name"`
	// Subject and Issuer are the signer certificate's distinguished names (Go's
	// pkix.Name.String, RFC 2253 style).
	Subject string `json:"subject"`
	Issuer  string `json:"issuer"`
	// Serial is the signer certificate's serial number in lowercase hex.
	Serial string `json:"serial"`
	// CertSHA256 is the SHA-256 (hex) of the signer certificate's DER encoding.
	CertSHA256 string `json:"certSha256"`
	// Policy is the TSA policy OID from TSTInfo, dotted.
	Policy string `json:"policy"`
}

// TSAIdentityFromToken reads the TSA identity from a DER TimeStampToken. It checks structure
// only (exactly one signer, its certificate embedded); VerifyToken checks the signature, the
// imprint and the trust chain.
func TSAIdentityFromToken(name string, token []byte) (*TSAIdentity, error) {
	ts, err := timestamp.Parse(token)
	if err != nil {
		return nil, fmt.Errorf("evidence: timestamp token: %w", err)
	}
	p7, err := pkcs7.Parse(token)
	if err != nil {
		return nil, fmt.Errorf("evidence: timestamp token: %w", err)
	}
	signer := p7.GetOnlySigner()
	if signer == nil {
		return nil, errors.New("evidence: timestamp token must have exactly one signer whose certificate is embedded")
	}
	fp := sha256.Sum256(signer.Raw)
	serial := ""
	if signer.SerialNumber != nil {
		serial = signer.SerialNumber.Text(16)
	}
	return &TSAIdentity{Name: name, Subject: signer.Subject.String(), Issuer: signer.Issuer.String(), Serial: serial,
		CertSHA256: hex.EncodeToString(fp[:]), Policy: ts.Policy.String()}, nil
}

// Summary is a one-line description of the identity.
func (t *TSAIdentity) Summary() string {
	return fmt.Sprintf("%s: certificate %q serial %s, sha256 %s, policy %s", t.Name, t.Subject, t.Serial, t.CertSHA256, t.Policy)
}
