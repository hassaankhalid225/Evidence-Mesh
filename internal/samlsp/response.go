package samlsp

import (
	"encoding/base64"
	"strings"
	"time"
	"unicode"

	"github.com/beevik/etree"
	dsig "github.com/russellhaering/goxmldsig"
	"github.com/russellhaering/goxmldsig/etreeutils"
)

// Expect is what one sign-in's Response must answer: the AuthnRequest this browser started.
type Expect struct {
	// RequestID is the ID of the AuthnRequest (AuthnRequestURL). The Response's and the bearer
	// confirmation's InResponseTo must equal it: unsolicited responses are refused.
	RequestID string
	// RequestIssued is when the AuthnRequest was sent. An assertion issued earlier (by more than
	// ClockSkew) cannot be its answer and is refused.
	RequestIssued time.Time
}

// Assertion is what a verified assertion says about the person, read only from the signed bytes.
type Assertion struct {
	ID           string
	NameID       string
	NameIDFormat string
	// Attributes are the AttributeStatement values by attribute Name, in document order.
	Attributes map[string][]string
	// SessionNotOnOrAfter is the earliest AuthnStatement SessionNotOnOrAfter (zero when none):
	// the session must end then (profiles §4.1.4.3).
	SessionNotOnOrAfter time.Time
}

// Attribute returns the first value of the attribute name, or "".
func (a *Assertion) Attribute(name string) string {
	if v := a.Attributes[name]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// MaxAssertionElements is the most elements an Assertion may contain, itself included.
// goxmldsig v1.6.1 resolves the assertion's namespaces with a traversal limit of 1000 nodes
// (etreeutils.NewDefaultNSContext), so a larger assertion would fail there with a less helpful
// error; this bound keeps clear of it and says what was wrong (ADR-0025 §3).
const MaxAssertionElements = 900

// Limits on what an assertion may carry.
const (
	maxNameID       = 512
	maxAttributes   = 256
	maxValues       = 800 // per attribute; MaxAssertionElements is the tighter bound in practice
	maxValueBytes   = 4096
	maxResponseB64  = MaxMessageBytes/3*4 + 4096 // base64 of MaxMessageBytes, with room for line breaks
	maxStatusDetail = 80
)

var (
	signatureAlgs = map[string]bool{AlgRSASHA256: true, AlgRSASHA384: true, AlgRSASHA512: true}
	digestAlgs    = map[string]bool{AlgSHA256: true, AlgSHA512: true}
)

// ParseResponse decodes the SAMLResponse form value of an HTTP-POST binding (bindings §3.5.4)
// and checks it, in this order; the first failure is returned as an *Error with its Reason:
//
//  1. base64, at most MaxMessageBytes, well-formed UTF-8 XML within the prescan limits (no
//     DOCTYPE, comment or processing instruction; no repeated attribute; every ID unique);
//  2. the root is a SAML 2.0 Response, its Status is Success, and it carries no
//     EncryptedAssertion (unsupported);
//  3. structure (signature wrapping defence): exactly one Assertion in the whole document, and it
//     is a child of the Response; the only ds:Signature elements are at most one child of the
//     Response and at most one child of the Assertion;
//  4. the Assertion has its own signature (a signed Response alone is not enough, ADR-0025 §3);
//  5. each signature present has the shape SAML core §5.4 asks for (one Reference, to "#" + the
//     signed element's ID; exclusive canonicalization; enveloped-signature transform) with an
//     allowed algorithm (RSA with SHA-256/384/512, digest SHA-256/512), and verifies with one of
//     the identity provider's certificates from its metadata (goxmldsig, which also checks the
//     certificate's validity period at now). A signed Response is verified first, and the
//     Assertion is then taken from the verified Response;
//  6. from the verified Assertion only (the bytes the signature covers, re-parsed): version 2.0;
//     Issuer is the identity provider; IssueInstant not in the future and not before the request;
//     a NameID; every bearer SubjectConfirmationData has Recipient = our ACS URL, no NotBefore, a
//     NotOnOrAfter not passed, and InResponseTo = the request ID; Conditions has
//     NotBefore/NotOnOrAfter satisfied, an AudienceRestriction naming our entity ID in every
//     AudienceRestriction, and no condition we do not understand; at least one AuthnStatement,
//     whose SessionNotOnOrAfter has not passed;
//  7. on the Response (verified when signed): version 2.0; Destination, when present, is our ACS
//     URL (required when the Response is signed, bindings §3.5.5.2); InResponseTo, when present,
//     is the request ID; Issuer, when present, is the identity provider;
//  8. the assertion ID has not been used before (profiles §4.1.4.5); it is remembered until its
//     bearer NotOnOrAfter (plus ClockSkew, at most MaxAssertionLifetime).
//
// Every time check allows ClockSkew.
func (sp *SP) ParseResponse(samlResponse string, exp Expect, now time.Time) (*Assertion, error) {
	if exp.RequestID == "" {
		return nil, fail(ReasonInResponseTo, "no request ID to match: unsolicited responses are not accepted")
	}
	if len(samlResponse) > maxResponseB64 {
		return nil, fail(ReasonMalformed, "SAMLResponse is longer than %d characters", maxResponseB64)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.Map(dropXMLSpace, samlResponse))
	if err != nil {
		return nil, fail(ReasonMalformed, "SAMLResponse is not base64")
	}
	root, err := parseTree(raw)
	if err != nil {
		return nil, fail(ReasonMalformed, "%v", err)
	}
	if !is(root, NSProtocol, "Response") {
		return nil, fail(ReasonMalformed, "the root element is not a SAML 2.0 protocol Response")
	}
	if err := checkStatus(root); err != nil {
		return nil, err
	}
	if len(descendants(root, NSAssertion, "EncryptedAssertion")) > 0 {
		return nil, fail(ReasonUnsupported, "encrypted assertions are not supported; turn off assertion encryption at the identity provider")
	}
	assertion, err := checkStructure(root)
	if err != nil {
		return nil, err
	}
	assertionSig, _ := optChild(assertion, NSDSig, "Signature")
	if assertionSig == nil {
		return nil, fail(ReasonUnsigned, "the assertion is not signed (a signed assertion is required)")
	}
	responseSig, _ := optChild(root, NSDSig, "Signature")
	response := root
	responseSigned := responseSig != nil
	if responseSigned {
		id, _ := attr(root, "ID")
		if err := checkSignatureShape(responseSig, id); err != nil {
			return nil, err
		}
		if response, err = sp.verify(root, now); err != nil {
			return nil, fail(ReasonSignature, "the Response signature does not verify: %s", dsigDetail(err))
		}
		if !is(response, NSProtocol, "Response") {
			return nil, fail(ReasonStructure, "the signed Response is not a Response")
		}
		if assertion, err = checkStructure(response); err != nil {
			return nil, err
		}
		if assertionSig, _ = optChild(assertion, NSDSig, "Signature"); assertionSig == nil {
			return nil, fail(ReasonUnsigned, "the assertion is not signed (a signed assertion is required)")
		}
	}
	assertionID, _ := attr(assertion, "ID")
	if err := checkSignatureShape(assertionSig, assertionID); err != nil {
		return nil, err
	}
	if n := countElements(assertion, MaxAssertionElements+1); n > MaxAssertionElements {
		return nil, fail(ReasonMalformed, "the assertion has more than %d elements", MaxAssertionElements)
	}
	// The assertion may rely on namespace prefixes declared on the Response: detach it with every
	// namespace in scope declared on it, then verify. Only the verified copy is read from here on.
	ctx, err := etreeutils.NSBuildParentContext(assertion)
	if err != nil {
		return nil, fail(ReasonMalformed, "the assertion's namespace declarations cannot be resolved")
	}
	detached, err := etreeutils.NSDetatch(ctx, assertion)
	if err != nil {
		return nil, fail(ReasonMalformed, "the assertion's namespace declarations cannot be resolved")
	}
	verified, err := sp.verify(detached, now)
	if err != nil {
		return nil, fail(ReasonSignature, "the assertion signature does not verify: %s", dsigDetail(err))
	}
	if !is(verified, NSAssertion, "Assertion") {
		return nil, fail(ReasonStructure, "the signed element is not an Assertion")
	}
	if id, _ := attr(verified, "ID"); id != assertionID || id == "" {
		return nil, fail(ReasonStructure, "the signed assertion's ID is not the assertion's ID")
	}
	a, until, err := sp.checkAssertion(verified, exp, now)
	if err != nil {
		return nil, err
	}
	if err := sp.checkResponse(response, responseSigned, exp); err != nil {
		return nil, err
	}
	if !sp.replay.Use(a.ID, until, now) {
		return nil, fail(ReasonReplay, "this assertion was already used to sign in")
	}
	return a, nil
}

// dsigMessages are goxmldsig v1.6.1's fixed error texts (validate.go). Only these are passed to
// the detail; any other error (some quote the message, e.g. an undeclared prefix) becomes a fixed
// phrase.
var dsigMessages = map[string]bool{
	"Missing signature referencing the top-level element": true, "Invalid Signature": true,
	"Missing SignedInfo": true, "Could not obtain canonical signed info bytes": true,
	"Signature could not be verified": true, "Could not decode signature": true, "Missing reference": true,
	"missing X509Certificate within KeyInfo": true, "Failed to parse certificate": true, "Missing x509 Element": true,
	"Could not verify certificate against trusted certs": true, "Cert is not valid at this time": true,
	"missing CanonicalizationMethod on Signature": true,
}

func dsigDetail(err error) string {
	if dsigMessages[err.Error()] {
		return err.Error()
	}
	return "(XML signature library error not shown)"
}

func dropXMLSpace(r rune) rune {
	if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
		return -1
	}
	return r
}

// checkStatus refuses a Response whose top-level status is not Success. The detail names the
// status code only when it is one of the SAML core §3.2.2.2 codes.
func checkStatus(root *etree.Element) error {
	st, err := oneChild(root, NSProtocol, "Status")
	if err != nil {
		return fail(ReasonMalformed, "%v", err)
	}
	sc, err := oneChild(st, NSProtocol, "StatusCode")
	if err != nil {
		return fail(ReasonMalformed, "%v", err)
	}
	v, _ := attr(sc, "Value")
	if v == StatusSuccess {
		return nil
	}
	code := "(not a SAML status code)"
	if rest, ok := strings.CutPrefix(v, "urn:oasis:names:tc:SAML:2.0:status:"); ok && len(rest) <= maxStatusDetail && isAlpha(rest) {
		code = rest
	}
	return fail(ReasonStatus, "the identity provider answered with status %s", code)
}

func isAlpha(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII || !unicode.IsLetter(r) {
			return false
		}
	}
	return s != ""
}

// checkStructure returns the Response's one Assertion, refusing every arrangement signature
// wrapping relies on: a second Assertion anywhere (CVE-2022-41912 was several assertions), an
// assertion that is not a child of the Response, or a ds:Signature anywhere but as the one
// signature child of the Response or of the Assertion.
func checkStructure(root *etree.Element) (*etree.Element, error) {
	all := descendants(root, NSAssertion, "Assertion")
	direct := children(root, NSAssertion, "Assertion")
	if len(all) != 1 || len(direct) != 1 {
		return nil, fail(ReasonStructure, "the Response must hold exactly one Assertion, as its child (it holds %d, %d as children)", len(all), len(direct))
	}
	a := direct[0]
	for _, s := range descendants(root, NSDSig, "Signature") {
		if p := s.Parent(); p != root && p != a {
			return nil, fail(ReasonStructure, "a signature is neither the Response's nor the Assertion's")
		}
	}
	if len(children(root, NSDSig, "Signature")) > 1 || len(children(a, NSDSig, "Signature")) > 1 {
		return nil, fail(ReasonStructure, "more than one signature on one element")
	}
	return a, nil
}

// checkSignatureShape checks a ds:Signature before it is verified: one SignedInfo with exclusive
// canonicalization and an allowed RSA signature method, exactly one Reference whose URI is "#"
// and the signed element's ID (SAML core §5.4.2), only the enveloped-signature and exclusive
// canonicalization transforms (§5.4.3, §5.4.4), and an allowed digest.
func checkSignatureShape(sig *etree.Element, id string) error {
	bad := func(what string) error { return fail(ReasonSignature, "signature: %s", what) }
	if id == "" {
		return fail(ReasonStructure, "a signed element has no ID")
	}
	si, err := oneChild(sig, NSDSig, "SignedInfo")
	if err != nil {
		return bad("SignedInfo")
	}
	cm, err := oneChild(si, NSDSig, "CanonicalizationMethod")
	if err != nil {
		return bad("CanonicalizationMethod")
	}
	if alg, _ := attr(cm, "Algorithm"); alg != AlgExcC14N {
		return bad("canonicalization is not exclusive XML canonicalization (without comments)")
	}
	sm, err := oneChild(si, NSDSig, "SignatureMethod")
	if err != nil {
		return bad("SignatureMethod")
	}
	if alg, _ := attr(sm, "Algorithm"); !signatureAlgs[alg] {
		return bad("the signature algorithm is not RSA with SHA-256, SHA-384 or SHA-512")
	}
	refs := children(si, NSDSig, "Reference")
	if len(refs) != 1 {
		return fail(ReasonStructure, "a signature must have exactly one Reference (SAML core §5.4.2)")
	}
	if uri, _ := attr(refs[0], "URI"); uri != "#"+id {
		return fail(ReasonStructure, "the signature's Reference does not point at the signed element")
	}
	enveloped := false
	if ts, _ := optChild(refs[0], NSDSig, "Transforms"); ts != nil {
		for _, t := range ts.ChildElements() {
			alg, _ := attr(t, "Algorithm")
			switch {
			case !is(t, NSDSig, "Transform"):
				return bad("Transforms holds something other than Transform")
			case alg == AlgEnveloped:
				enveloped = true
			case alg == AlgExcC14N:
			default:
				return bad("a transform other than enveloped-signature and exclusive canonicalization")
			}
		}
	}
	if !enveloped {
		return bad("no enveloped-signature transform")
	}
	dm, err := oneChild(refs[0], NSDSig, "DigestMethod")
	if err != nil {
		return bad("DigestMethod")
	}
	if alg, _ := attr(dm, "Algorithm"); !digestAlgs[alg] {
		return bad("the digest is not SHA-256 or SHA-512")
	}
	if len(children(sig, NSDSig, "SignatureValue")) != 1 {
		return bad("SignatureValue")
	}
	return nil
}

// verify checks el's enveloped signature against the identity provider's certificates and
// returns the verified element: the canonical bytes the signature covers, parsed again. The
// certificate must be valid at now.
func (sp *SP) verify(el *etree.Element, now time.Time) (*etree.Element, error) {
	vc := dsig.NewDefaultValidationContext(&dsig.MemoryX509CertificateStore{Roots: sp.IdP.Certs})
	vc.Clock = dsig.NewFakeClockAt(now)
	return vc.Validate(el)
}

// trimmedText is text() with XML white space removed at both ends (Issuer and Audience are
// URIs, whose schema type collapses white space; a NameID is compared as the IdP sends it, less
// surrounding white space).
func trimmedText(el *etree.Element) (string, error) {
	s, err := text(el)
	return strings.Trim(s, " \t\r\n"), err
}

// checkIssuer checks an Issuer element: Format omitted or entity, value the IdP's entity ID
// (profiles §4.1.4.2).
func (sp *SP) checkIssuer(el *etree.Element) error {
	if f, ok := attr(el, "Format"); ok && f != NameIDEntity {
		return fail(ReasonIssuer, "the Issuer's Format is not the entity format")
	}
	v, err := trimmedText(el)
	if err != nil || v != sp.IdP.EntityID {
		return fail(ReasonIssuer, "the Issuer is not the configured identity provider")
	}
	return nil
}

func timeAttr(el *etree.Element, name string) (time.Time, bool, error) {
	v, ok := attr(el, name)
	if !ok {
		return time.Time{}, false, nil
	}
	t, ok := parseTime(v)
	if !ok {
		return time.Time{}, true, fail(ReasonMalformed, "%s %s is not a SAML time", safeName(el.Tag), name)
	}
	return t, true, nil
}

// checkAssertion applies step 6 of ParseResponse to the verified assertion. until is how long the
// assertion's ID must be remembered.
func (sp *SP) checkAssertion(a *etree.Element, exp Expect, now time.Time) (*Assertion, time.Time, error) {
	out := &Assertion{Attributes: map[string][]string{}}
	out.ID, _ = attr(a, "ID")
	if v, _ := attr(a, "Version"); v != "2.0" {
		return nil, time.Time{}, fail(ReasonMalformed, "the assertion's Version is not 2.0")
	}
	iss, err := oneChild(a, NSAssertion, "Issuer")
	if err != nil {
		return nil, time.Time{}, fail(ReasonIssuer, "the assertion must have one Issuer")
	}
	if err := sp.checkIssuer(iss); err != nil {
		return nil, time.Time{}, err
	}
	issued, ok, err := timeAttr(a, "IssueInstant")
	switch {
	case err != nil:
		return nil, time.Time{}, err
	case !ok:
		return nil, time.Time{}, fail(ReasonMalformed, "the assertion has no IssueInstant")
	case issued.After(now.Add(ClockSkew)):
		return nil, time.Time{}, fail(ReasonNotYetValid, "the assertion was issued in the future")
	case issued.Before(exp.RequestIssued.Add(-ClockSkew)):
		return nil, time.Time{}, fail(ReasonExpired, "the assertion was issued before this sign-in started")
	}
	// Subject and its bearer confirmations (profiles §4.1.4.2, §4.1.4.3).
	subj, err := oneChild(a, NSAssertion, "Subject")
	if err != nil {
		return nil, time.Time{}, fail(ReasonSubject, "the assertion must have one Subject")
	}
	if len(children(subj, NSAssertion, "EncryptedID")) > 0 {
		return nil, time.Time{}, fail(ReasonUnsupported, "encrypted name identifiers are not supported")
	}
	nid, err := oneChild(subj, NSAssertion, "NameID")
	if err != nil {
		return nil, time.Time{}, fail(ReasonSubject, "the Subject must have one NameID")
	}
	if out.NameID, err = trimmedText(nid); err != nil || out.NameID == "" || len(out.NameID) > maxNameID || !printable(out.NameID) {
		return nil, time.Time{}, fail(ReasonSubject, "the NameID is empty, too long or not printable")
	}
	out.NameIDFormat, _ = attr(nid, "Format")
	until, bearers := time.Time{}, 0
	for _, sc := range children(subj, NSAssertion, "SubjectConfirmation") {
		if m, _ := attr(sc, "Method"); m != MethodBearer {
			continue
		}
		bearers++
		scd, err := oneChild(sc, NSAssertion, "SubjectConfirmationData")
		if err != nil {
			return nil, time.Time{}, fail(ReasonSubject, "a bearer SubjectConfirmation must have one SubjectConfirmationData")
		}
		if r, _ := attr(scd, "Recipient"); r != sp.ACSURL {
			return nil, time.Time{}, fail(ReasonRecipient, "the bearer confirmation's Recipient is not this server's ACS URL")
		}
		if _, ok := attr(scd, "NotBefore"); ok {
			return nil, time.Time{}, fail(ReasonSubject, "a bearer SubjectConfirmationData must not have NotBefore (profiles §4.1.4.2)")
		}
		noa, ok, err := timeAttr(scd, "NotOnOrAfter")
		switch {
		case err != nil:
			return nil, time.Time{}, err
		case !ok:
			return nil, time.Time{}, fail(ReasonSubject, "the bearer confirmation has no NotOnOrAfter")
		case !now.Before(noa.Add(ClockSkew)):
			return nil, time.Time{}, fail(ReasonExpired, "the bearer confirmation's NotOnOrAfter has passed")
		}
		if irt, _ := attr(scd, "InResponseTo"); irt != exp.RequestID {
			return nil, time.Time{}, fail(ReasonInResponseTo, "the bearer confirmation's InResponseTo is not this sign-in's request")
		}
		if noa.After(until) {
			until = noa
		}
	}
	if bearers == 0 {
		return nil, time.Time{}, fail(ReasonSubject, "no bearer SubjectConfirmation")
	}
	// Conditions (core §2.5.1): required, because the AudienceRestriction is (profiles §4.1.4.2).
	cond, err := oneChild(a, NSAssertion, "Conditions")
	if err != nil {
		return nil, time.Time{}, fail(ReasonAudience, "the assertion must have one Conditions with an AudienceRestriction")
	}
	nb, hasNB, err := timeAttr(cond, "NotBefore")
	if err != nil {
		return nil, time.Time{}, err
	}
	noa, hasNOA, err := timeAttr(cond, "NotOnOrAfter")
	if err != nil {
		return nil, time.Time{}, err
	}
	switch {
	case hasNB && hasNOA && !nb.Before(noa):
		return nil, time.Time{}, fail(ReasonConditions, "Conditions NotBefore is not before NotOnOrAfter")
	case hasNB && nb.After(now.Add(ClockSkew)):
		return nil, time.Time{}, fail(ReasonNotYetValid, "the assertion's Conditions NotBefore is in the future")
	case hasNOA && !now.Before(noa.Add(ClockSkew)):
		return nil, time.Time{}, fail(ReasonExpired, "the assertion's Conditions NotOnOrAfter has passed")
	}
	if hasNOA && noa.Before(until) {
		until = noa
	}
	restrictions := 0
	for _, c := range cond.ChildElements() {
		switch {
		case is(c, NSAssertion, "AudienceRestriction"):
			restrictions++
			found := false
			for _, au := range children(c, NSAssertion, "Audience") {
				if v, err := trimmedText(au); err == nil && v == sp.EntityID {
					found = true
				}
			}
			if !found {
				return nil, time.Time{}, fail(ReasonAudience, "an AudienceRestriction does not name this server's entity ID")
			}
		case is(c, NSAssertion, "OneTimeUse"), is(c, NSAssertion, "ProxyRestriction"):
			// OneTimeUse: the replay cache already allows one use. ProxyRestriction limits what a
			// relying party may issue on the strength of this assertion; this server issues none.
		default:
			return nil, time.Time{}, fail(ReasonConditions, "a condition this server does not understand (SAML core §2.5.1.1)")
		}
	}
	if restrictions == 0 {
		return nil, time.Time{}, fail(ReasonAudience, "no AudienceRestriction")
	}
	// AuthnStatement (profiles §4.1.4.2): at least one; SessionNotOnOrAfter bounds the session.
	stmts := children(a, NSAssertion, "AuthnStatement")
	if len(stmts) == 0 {
		return nil, time.Time{}, fail(ReasonSubject, "no AuthnStatement")
	}
	for _, s := range stmts {
		t, ok, err := timeAttr(s, "SessionNotOnOrAfter")
		if err != nil {
			return nil, time.Time{}, err
		}
		if ok && (out.SessionNotOnOrAfter.IsZero() || t.Before(out.SessionNotOnOrAfter)) {
			out.SessionNotOnOrAfter = t
		}
	}
	if !out.SessionNotOnOrAfter.IsZero() && !now.Before(out.SessionNotOnOrAfter) {
		return nil, time.Time{}, fail(ReasonExpired, "the AuthnStatement's SessionNotOnOrAfter has passed")
	}
	if err := readAttributes(a, out); err != nil {
		return nil, time.Time{}, err
	}
	until = until.Add(ClockSkew)
	if max := now.Add(MaxAssertionLifetime); until.After(max) {
		until = max
	}
	return out, until, nil
}

// readAttributes collects the AttributeStatement values (text only) by attribute Name.
func readAttributes(a *etree.Element, out *Assertion) error {
	n := 0
	for _, st := range children(a, NSAssertion, "AttributeStatement") {
		if len(children(st, NSAssertion, "EncryptedAttribute")) > 0 {
			return fail(ReasonUnsupported, "encrypted attributes are not supported")
		}
		for _, at := range children(st, NSAssertion, "Attribute") {
			if n++; n > maxAttributes {
				return fail(ReasonMalformed, "more than %d attributes", maxAttributes)
			}
			name, _ := attr(at, "Name")
			if name == "" {
				return fail(ReasonMalformed, "an Attribute has no Name")
			}
			vals := children(at, NSAssertion, "AttributeValue")
			if len(out.Attributes[name])+len(vals) > maxValues {
				return fail(ReasonMalformed, "an attribute has more than %d values", maxValues)
			}
			for _, v := range vals {
				s, err := text(v)
				if err != nil || len(s) > maxValueBytes {
					return fail(ReasonMalformed, "an attribute value is not plain text of at most %d bytes", maxValueBytes)
				}
				out.Attributes[name] = append(out.Attributes[name], s)
			}
		}
	}
	return nil
}

// checkResponse applies step 7 of ParseResponse to the Response element.
func (sp *SP) checkResponse(r *etree.Element, signed bool, exp Expect) error {
	if v, _ := attr(r, "Version"); v != "2.0" {
		return fail(ReasonMalformed, "the Response's Version is not 2.0")
	}
	dest, ok := attr(r, "Destination")
	switch {
	case ok && dest != sp.ACSURL:
		return fail(ReasonDestination, "the Response's Destination is not this server's ACS URL")
	case !ok && signed:
		return fail(ReasonDestination, "a signed Response must name its Destination (bindings §3.5.5.2)")
	}
	if irt, ok := attr(r, "InResponseTo"); ok && irt != exp.RequestID {
		return fail(ReasonInResponseTo, "the Response's InResponseTo is not this sign-in's request")
	}
	iss, err := optChild(r, NSAssertion, "Issuer")
	if err != nil {
		return fail(ReasonIssuer, "the Response has more than one Issuer")
	}
	if iss != nil {
		return sp.checkIssuer(iss)
	}
	return nil
}

func printable(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == unicode.ReplacementChar {
			return false
		}
	}
	return true
}

// countElements counts el and its descendant elements, stopping once the count reaches stop.
func countElements(el *etree.Element, stop int) int {
	n := 1
	for _, c := range el.ChildElements() {
		if n >= stop {
			break
		}
		n += countElements(c, stop-n)
	}
	return n
}
