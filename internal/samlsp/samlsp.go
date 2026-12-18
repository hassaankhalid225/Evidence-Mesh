// Package samlsp is EvidenceMesh's SAML 2.0 service provider for web browser single sign-on
// (ADR-0025, PRD F-ADM-02). It does what emserver needs and nothing more:
//
//   - reads the identity provider's metadata (entity ID, HTTP-Redirect single sign-on endpoint,
//     signing certificates);
//   - writes the service provider's own metadata;
//   - starts SP-initiated sign-in with an AuthnRequest sent over the HTTP-Redirect binding, signed
//     with the SP key as that binding specifies (SAML bindings §3.4.4.1);
//   - checks the Response the identity provider POSTs back (HTTP-POST binding) against every rule
//     of the browser SSO profile (SAML profiles §4.1.4.2, §4.1.4.3, §4.1.4.5), with a signed
//     assertion required. ParseResponse lists the checks.
//
// IdP-initiated (unsolicited) sign-in, encrypted assertions, single logout and the artifact
// binding are not supported (ADR-0025 §2). XML signature verification and exclusive XML
// canonicalization come from github.com/russellhaering/goxmldsig; the XML tree from
// github.com/beevik/etree. Everything else is here, on the standard library.
//
// Specifications (OASIS SAML 2.0, 15 March 2005, accessed 2026-12-18):
// https://docs.oasis-open.org/security/saml/v2.0/saml-core-2.0-os.pdf,
// https://docs.oasis-open.org/security/saml/v2.0/saml-bindings-2.0-os.pdf,
// https://docs.oasis-open.org/security/saml/v2.0/saml-profiles-2.0-os.pdf,
// https://docs.oasis-open.org/security/saml/v2.0/saml-metadata-2.0-os.pdf.
package samlsp

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// XML namespaces and URIs used by the profile.
const (
	NSAssertion = "urn:oasis:names:tc:SAML:2.0:assertion"
	NSProtocol  = "urn:oasis:names:tc:SAML:2.0:protocol"
	NSMetadata  = "urn:oasis:names:tc:SAML:2.0:metadata"
	NSDSig      = "http://www.w3.org/2000/09/xmldsig#"

	BindingHTTPRedirect = "urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect"
	BindingHTTPPOST     = "urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST"

	StatusSuccess   = "urn:oasis:names:tc:SAML:2.0:status:Success"
	MethodBearer    = "urn:oasis:names:tc:SAML:2.0:cm:bearer" //nolint:gosec // a SAML confirmation method URI, not a credential
	NameIDEntity    = "urn:oasis:names:tc:SAML:2.0:nameid-format:entity"
	NameIDTransient = "urn:oasis:names:tc:SAML:2.0:nameid-format:transient"

	// Signature, digest, canonicalization and transform algorithms accepted on a signed
	// assertion or response (ADR-0025 §3). SHA-1 and inclusive canonicalization are refused.
	// RSA only: the identity providers ADR-0025 documents sign with RSA, and XML signatures
	// carry ECDSA values in a form (r||s) that differs from crypto/x509's, so ECDSA is refused
	// rather than half supported.
	AlgRSASHA256 = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"
	AlgRSASHA384 = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha384"
	AlgRSASHA512 = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha512"
	AlgSHA256    = "http://www.w3.org/2001/04/xmlenc#sha256"
	AlgSHA512    = "http://www.w3.org/2001/04/xmlenc#sha512"
	AlgExcC14N   = "http://www.w3.org/2001/10/xml-exc-c14n#"
	AlgEnveloped = "http://www.w3.org/2000/09/xmldsig#enveloped-signature"
)

// Timing (ADR-0025 §3).
const (
	// ClockSkew is the tolerance between the identity provider's clock and ours, applied to every
	// time check (the same two minutes ADR-0010 allows for OIDC).
	ClockSkew = 2 * time.Minute
	// MaxAssertionLifetime caps how long an assertion is remembered as used, whatever its own
	// NotOnOrAfter says, so the replay cache stays bounded.
	MaxAssertionLifetime = 24 * time.Hour
)

// Reason is the category of a refused Response: a fixed word that goes into the audit log and
// the server log. It never carries anything from the message itself.
type Reason string

// Reasons a Response is refused.
const (
	ReasonMalformed    Reason = "malformed"      // not base64, not well-formed XML, over a limit, not a Response
	ReasonUnsupported  Reason = "unsupported"    // an encrypted assertion or another unsupported feature
	ReasonStatus       Reason = "status"         // the identity provider answered with a status other than Success
	ReasonDestination  Reason = "destination"    // the Response's Destination is not our ACS URL
	ReasonIssuer       Reason = "issuer"         // the Issuer is not the configured identity provider
	ReasonUnsigned     Reason = "unsigned"       // the assertion carries no signature
	ReasonSignature    Reason = "signature"      // a signature does not verify, or uses a refused algorithm or key
	ReasonStructure    Reason = "structure"      // not exactly one assertion, a signature out of place (wrapping)
	ReasonAudience     Reason = "audience"       // no AudienceRestriction naming our entity ID
	ReasonRecipient    Reason = "recipient"      // the bearer confirmation's Recipient is not our ACS URL
	ReasonExpired      Reason = "expired"        // a NotOnOrAfter has passed, or the assertion predates the request
	ReasonNotYetValid  Reason = "not-yet-valid"  // a NotBefore or IssueInstant is in the future
	ReasonInResponseTo Reason = "in-response-to" // InResponseTo is missing or not the request we sent
	ReasonReplay       Reason = "replay"         // the assertion ID was used before
	ReasonSubject      Reason = "subject"        // no usable NameID, bearer confirmation or AuthnStatement
	ReasonConditions   Reason = "conditions"     // a condition we do not understand (SAML core §2.5.1.1, rule 3)
)

// Error is a refused Response: a reason category and a detail for the server log. The detail
// names which check failed. It never quotes the assertion's content: element and attribute names
// from the message are not interpolated (a position or count is), and whatever a library error
// adds is cut to printable ASCII and at most MaxDetailBytes.
type Error struct {
	Reason Reason
	Detail string
}

// MaxDetailBytes bounds Error.Detail.
const MaxDetailBytes = 200

func (e *Error) Error() string { return "saml: " + string(e.Reason) + ": " + e.Detail }

func fail(r Reason, format string, args ...any) *Error {
	return &Error{Reason: r, Detail: boundDetail(fmt.Sprintf(format, args...), MaxDetailBytes)}
}

// boundDetail keeps printable ASCII only (anything else becomes '?') and at most n bytes.
func boundDetail(s string, n int) string {
	b := make([]byte, 0, min(len(s), n))
	for i := 0; i < len(s) && len(b) < n; i++ {
		c := s[i]
		if c < 0x20 || c > 0x7e {
			c = '?'
		}
		b = append(b, c)
	}
	if len(s) > n {
		b = append(b[:n-3], "..."...)
	}
	return string(b)
}

// NewID returns a fresh SAML ID: "_" and 40 hex digits (160 random bits, SAML core §1.3.4, which
// asks for a collision probability of at most 2^-160; the leading "_" makes it an xs:ID).
func NewID() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("saml: random: %w", err)
	}
	return "_" + hex.EncodeToString(b), nil
}

// formatTime renders t as a SAML time value (UTC, SAML core §1.3.3), to the second.
func formatTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// parseTime reads a SAML time value: xs:dateTime in UTC with a trailing "Z" (SAML core §1.3.3).
func parseTime(s string) (time.Time, bool) {
	if len(s) < 20 || s[len(s)-1] != 'Z' {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
