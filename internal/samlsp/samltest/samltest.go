// Package samltest is a SAML 2.0 identity provider for tests only (ADR-0025 §6): it signs
// Responses and assertions with goxmldsig the way the identity providers ADR-0025 documents do
// (RSA-SHA256, exclusive canonicalization, enveloped signature placed after the Issuer), and lets
// a test change any part of a Response to check that the service provider refuses it. It is
// never part of a release binary (only tests and internal/samlsp/samltest/emtestidp import it).
package samltest

import (
	"bytes"
	"compress/flate"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/url"
	"strings"
	"time"

	"github.com/beevik/etree"
	dsig "github.com/russellhaering/goxmldsig"

	"github.com/hassaankhalid225/evidence-mesh/internal/samlsp"
)

// KeyPair is an RSA key and its self-signed certificate.
type KeyPair struct {
	Key  *rsa.PrivateKey
	Cert *x509.Certificate
}

// NewKeyPair makes a 2048-bit RSA key and a self-signed certificate valid from 2020 to 2099 (so
// tests at fixed dates and the wall clock both fall inside it).
func NewKeyPair(commonName string) (*KeyPair, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:     time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &KeyPair{Key: key, Cert: cert}, nil
}

// PEM returns the key (PKCS #8) and the certificate as PEM.
func (k *KeyPair) PEM() (keyPEM, certPEM []byte, err error) {
	der, err := x509.MarshalPKCS8PrivateKey(k.Key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: k.Cert.Raw}), nil
}

// IdP is a test identity provider.
type IdP struct {
	EntityID string
	SSOURL   string
	Keys     *KeyPair
}

// New returns an identity provider with a fresh key.
func New(entityID, ssoURL string) (*IdP, error) {
	kp, err := NewKeyPair("EvidenceMesh test IdP (not for production)")
	if err != nil {
		return nil, err
	}
	return &IdP{EntityID: entityID, SSOURL: ssoURL, Keys: kp}, nil
}

// Metadata returns the identity provider's metadata (an EntityDescriptor with its signing
// certificate and an HTTP-Redirect single sign-on endpoint).
func (idp *IdP) Metadata() []byte {
	doc := etree.NewDocument()
	ed := doc.CreateElement("md:EntityDescriptor")
	ed.CreateAttr("xmlns:md", samlsp.NSMetadata)
	ed.CreateAttr("xmlns:ds", samlsp.NSDSig)
	ed.CreateAttr("entityID", idp.EntityID)
	d := ed.CreateElement("md:IDPSSODescriptor")
	d.CreateAttr("WantAuthnRequestsSigned", "true")
	d.CreateAttr("protocolSupportEnumeration", samlsp.NSProtocol)
	kd := d.CreateElement("md:KeyDescriptor")
	kd.CreateAttr("use", "signing")
	kd.CreateElement("ds:KeyInfo").CreateElement("ds:X509Data").CreateElement("ds:X509Certificate").
		SetText(base64.StdEncoding.EncodeToString(idp.Keys.Cert.Raw))
	for _, b := range []string{samlsp.BindingHTTPPOST, samlsp.BindingHTTPRedirect} {
		s := d.CreateElement("md:SingleSignOnService")
		s.CreateAttr("Binding", b)
		s.CreateAttr("Location", idp.SSOURL)
	}
	doc.Indent(2)
	b, _ := doc.WriteToBytes()
	return b
}

// Request is what the identity provider reads from an AuthnRequest.
type Request struct {
	ID       string
	ACSURL   string
	Issuer   string
	Issued   time.Time
	Raw      []byte // the inflated XML
	SigAlg   string
	Verified bool // the HTTP-Redirect signature verified with the SP certificate given
}

// ReadRequest decodes the AuthnRequest of an HTTP-Redirect URL (SAML bindings §3.4.4.1). With
// spCert, the query-string signature must verify with it.
func ReadRequest(redirectURL string, spCert *x509.Certificate) (*Request, error) {
	u, err := url.Parse(redirectURL)
	if err != nil {
		return nil, err
	}
	return ReadRequestQuery(u.RawQuery, spCert)
}

// ReadRequestQuery is ReadRequest for the raw query string.
func ReadRequestQuery(rawQuery string, spCert *x509.Certificate) (*Request, error) {
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, err
	}
	enc := q.Get("SAMLRequest")
	z, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return nil, fmt.Errorf("SAMLRequest is not base64: %w", err)
	}
	raw, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(z)), 1<<20))
	if err != nil {
		return nil, fmt.Errorf("SAMLRequest does not inflate: %w", err)
	}
	r := &Request{Raw: raw, SigAlg: q.Get("SigAlg")}
	if spCert != nil {
		// The signed octets are the parameters exactly as they appear in the query string.
		var parts []string
		for _, name := range []string{"SAMLRequest", "RelayState", "SigAlg"} {
			for _, kv := range strings.Split(rawQuery, "&") {
				if strings.HasPrefix(kv, name+"=") {
					parts = append(parts, kv)
				}
			}
		}
		sig, err := base64.StdEncoding.DecodeString(q.Get("Signature"))
		if err != nil {
			return nil, errors.New("signature is not base64")
		}
		if r.SigAlg != samlsp.AlgRSASHA256 {
			return nil, fmt.Errorf("unexpected SigAlg %q", r.SigAlg)
		}
		sum := sha256.Sum256([]byte(strings.Join(parts, "&")))
		if err := rsa.VerifyPKCS1v15(spCert.PublicKey.(*rsa.PublicKey), crypto.SHA256, sum[:], sig); err != nil {
			return nil, fmt.Errorf("the AuthnRequest signature does not verify: %w", err)
		}
		r.Verified = true
	}
	doc := etree.NewDocument()
	if err := doc.ReadFromBytes(raw); err != nil {
		return nil, err
	}
	ar := doc.Root()
	if ar == nil || ar.Tag != "AuthnRequest" || ar.NamespaceURI() != samlsp.NSProtocol {
		return nil, errors.New("not an AuthnRequest")
	}
	r.ID = ar.SelectAttrValue("ID", "")
	r.ACSURL = ar.SelectAttrValue("AssertionConsumerServiceURL", "")
	if t, err := time.Parse(time.RFC3339, ar.SelectAttrValue("IssueInstant", "")); err == nil {
		r.Issued = t
	}
	for _, c := range ar.ChildElements() {
		if c.Tag == "Issuer" {
			r.Issuer = c.Text()
		}
	}
	return r, nil
}

// Attribute is one SAML attribute of the assertion.
type Attribute struct {
	Name   string
	Values []string
}

// Spec describes the Response to build. Valid fills in a valid one; tests change fields.
type Spec struct {
	ResponseID, AssertionID string
	Issuer                  string // both Issuers; ResponseIssuer overrides the Response's
	ResponseIssuer          *string
	Destination             *string // nil: no Destination attribute
	InResponseTo            string  // the Response's and the bearer confirmation's
	ResponseInResponseTo    *string // overrides the Response's
	Status                  string
	IssueInstant            time.Time
	NameID, NameIDFormat    string
	Recipient               string
	BearerNotOnOrAfter      time.Time
	BearerNotBefore         time.Time // zero: absent (it must be, profiles §4.1.4.2)
	NotBefore, NotOnOrAfter time.Time // Conditions; zero: absent
	Audiences               []string  // one AudienceRestriction; empty: no AudienceRestriction
	ExtraCondition          bool      // adds a condition the SP does not understand
	NoAuthnStatement        bool
	SessionNotOnOrAfter     time.Time
	Attributes              []Attribute
	SignAssertion           bool
	SignResponse            bool
	// NamespacesOnResponseOnly removes the assertion's own xmlns declarations after signing, so
	// it depends on the Response's (exclusive canonicalization makes the signature still valid).
	NamespacesOnResponseOnly bool
	// SigningKeys signs instead of the IdP's own keys (an attacker's key).
	SigningKeys *KeyPair
	// SignatureMethod, DigestMethod override the algorithms (e.g. SHA-1, refused).
	SignatureMethod string
	Hash            crypto.Hash
}

// Valid returns a Spec for a valid Response to the request reqID from the SP (entityID, acsURL)
// at now, for nameID.
func (idp *IdP) Valid(entityID, acsURL, reqID, nameID string, now time.Time) Spec {
	dest := acsURL
	return Spec{
		ResponseID: "_resp" + randHex(), AssertionID: "_assert" + randHex(), Issuer: idp.EntityID, Destination: &dest,
		InResponseTo: reqID, Status: samlsp.StatusSuccess, IssueInstant: now, NameID: nameID,
		NameIDFormat: "urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress", Recipient: acsURL,
		BearerNotOnOrAfter: now.Add(5 * time.Minute), NotBefore: now.Add(-time.Minute), NotOnOrAfter: now.Add(time.Hour),
		Audiences: []string{entityID}, SignAssertion: true,
	}
}

func randHex() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x", b)
}

// Response builds the Response for spec and returns it as the SAMLResponse form value (base64).
func (idp *IdP) Response(spec Spec) (string, error) {
	b, err := idp.ResponseXML(spec)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// ResponseXML builds the Response for spec as XML.
func (idp *IdP) ResponseXML(spec Spec) ([]byte, error) {
	a, err := idp.Assertion(spec)
	if err != nil {
		return nil, err
	}
	doc := etree.NewDocument()
	r := doc.CreateElement("samlp:Response")
	r.CreateAttr("xmlns:samlp", samlsp.NSProtocol)
	r.CreateAttr("xmlns:saml", samlsp.NSAssertion)
	r.CreateAttr("ID", spec.ResponseID)
	r.CreateAttr("Version", "2.0")
	r.CreateAttr("IssueInstant", ts(spec.IssueInstant))
	if spec.Destination != nil {
		r.CreateAttr("Destination", *spec.Destination)
	}
	irt := spec.InResponseTo
	if spec.ResponseInResponseTo != nil {
		irt = *spec.ResponseInResponseTo
	}
	if irt != "" {
		r.CreateAttr("InResponseTo", irt)
	}
	iss := spec.Issuer
	if spec.ResponseIssuer != nil {
		iss = *spec.ResponseIssuer
	}
	r.CreateElement("saml:Issuer").SetText(iss)
	r.CreateElement("samlp:Status").CreateElement("samlp:StatusCode").CreateAttr("Value", spec.Status)
	if spec.Status == samlsp.StatusSuccess {
		r.AddChild(a)
		if spec.NamespacesOnResponseOnly {
			a.RemoveAttr("xmlns:saml")
		}
	}
	if spec.SignResponse {
		if err := idp.sign(r, spec); err != nil {
			return nil, err
		}
	}
	return doc.WriteToBytes()
}

// Assertion builds the (signed, unless spec says otherwise) Assertion element on its own, with
// its own namespace declaration.
func (idp *IdP) Assertion(spec Spec) (*etree.Element, error) {
	a := etree.NewElement("saml:Assertion")
	a.CreateAttr("xmlns:saml", samlsp.NSAssertion)
	a.CreateAttr("ID", spec.AssertionID)
	a.CreateAttr("Version", "2.0")
	a.CreateAttr("IssueInstant", ts(spec.IssueInstant))
	a.CreateElement("saml:Issuer").SetText(spec.Issuer)
	s := a.CreateElement("saml:Subject")
	n := s.CreateElement("saml:NameID")
	if spec.NameIDFormat != "" {
		n.CreateAttr("Format", spec.NameIDFormat)
	}
	n.SetText(spec.NameID)
	sc := s.CreateElement("saml:SubjectConfirmation")
	sc.CreateAttr("Method", samlsp.MethodBearer)
	scd := sc.CreateElement("saml:SubjectConfirmationData")
	if spec.InResponseTo != "" {
		scd.CreateAttr("InResponseTo", spec.InResponseTo)
	}
	if !spec.BearerNotBefore.IsZero() {
		scd.CreateAttr("NotBefore", ts(spec.BearerNotBefore))
	}
	if !spec.BearerNotOnOrAfter.IsZero() {
		scd.CreateAttr("NotOnOrAfter", ts(spec.BearerNotOnOrAfter))
	}
	scd.CreateAttr("Recipient", spec.Recipient)
	c := a.CreateElement("saml:Conditions")
	if !spec.NotBefore.IsZero() {
		c.CreateAttr("NotBefore", ts(spec.NotBefore))
	}
	if !spec.NotOnOrAfter.IsZero() {
		c.CreateAttr("NotOnOrAfter", ts(spec.NotOnOrAfter))
	}
	if len(spec.Audiences) > 0 {
		ar := c.CreateElement("saml:AudienceRestriction")
		for _, au := range spec.Audiences {
			ar.CreateElement("saml:Audience").SetText(au)
		}
	}
	if spec.ExtraCondition {
		c.CreateElement("saml:Condition")
	}
	if !spec.NoAuthnStatement {
		st := a.CreateElement("saml:AuthnStatement")
		st.CreateAttr("AuthnInstant", ts(spec.IssueInstant))
		st.CreateAttr("SessionIndex", spec.AssertionID)
		if !spec.SessionNotOnOrAfter.IsZero() {
			st.CreateAttr("SessionNotOnOrAfter", ts(spec.SessionNotOnOrAfter))
		}
		st.CreateElement("saml:AuthnContext").CreateElement("saml:AuthnContextClassRef").
			SetText("urn:oasis:names:tc:SAML:2.0:ac:classes:PasswordProtectedTransport")
	}
	if len(spec.Attributes) > 0 {
		as := a.CreateElement("saml:AttributeStatement")
		for _, at := range spec.Attributes {
			e := as.CreateElement("saml:Attribute")
			e.CreateAttr("Name", at.Name)
			for _, v := range at.Values {
				e.CreateElement("saml:AttributeValue").SetText(v)
			}
		}
	}
	if spec.SignAssertion {
		if err := idp.sign(a, spec); err != nil {
			return nil, err
		}
	}
	return a, nil
}

// sign adds an enveloped signature to el, placed right after its Issuer (SAML core §2.3.3 and
// §3.2.2 put ds:Signature there).
func (idp *IdP) sign(el *etree.Element, spec Spec) error {
	kp := idp.Keys
	if spec.SigningKeys != nil {
		kp = spec.SigningKeys
	}
	ctx, err := dsig.NewSigningContext(kp.Key, [][]byte{kp.Cert.Raw})
	if err != nil {
		return err
	}
	ctx.Canonicalizer = dsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList("")
	if spec.Hash != 0 {
		ctx.Hash = spec.Hash
	}
	if spec.SignatureMethod != "" {
		if err := ctx.SetSignatureMethod(spec.SignatureMethod); err != nil {
			return err
		}
	}
	sig, err := ctx.ConstructSignature(el, true)
	if err != nil {
		return err
	}
	at := 0
	for i, c := range el.Child {
		if e, ok := c.(*etree.Element); ok && e.Tag == "Issuer" {
			at = i + 1
		}
	}
	el.InsertChildAt(at, sig)
	return nil
}

func ts(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// SignElement signs el with kp (enveloped, after its Issuer) and returns its XML.
func SignElement(kp *KeyPair, el *etree.Element) (string, error) {
	idp := &IdP{Keys: kp}
	if err := idp.sign(el, Spec{}); err != nil {
		return "", err
	}
	doc := etree.NewDocument()
	doc.SetRoot(el)
	return doc.WriteToString()
}
