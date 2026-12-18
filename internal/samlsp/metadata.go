package samlsp

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/beevik/etree"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc"
)

// IdP is what the service provider needs from the identity provider's metadata.
type IdP struct {
	// EntityID is the identity provider's entity ID: the Issuer of its responses and assertions.
	EntityID string
	// SSOURL is its SingleSignOnService endpoint for the HTTP-Redirect binding (https, or http on
	// a loopback host for tests).
	SSOURL string
	// Certs are the certificates its signatures must verify with (KeyDescriptor use="signing", or
	// no use, SAML metadata §2.4.1.1). Only an RSA key of at least 2048 bits is accepted.
	Certs []*x509.Certificate
}

// MinRSABits is the smallest RSA key accepted for the identity provider and the service provider.
const MinRSABits = 2048

// ParseIdPMetadata reads an identity provider's metadata document (SAML metadata §2.3.2 and
// §2.4.3): one EntityDescriptor with one IDPSSODescriptor that supports SAML 2.0, an
// HTTP-Redirect SingleSignOnService and at least one signing certificate. A validUntil that has
// passed at now is refused. The metadata's own signature, if any, is not checked: the operator
// obtains the document over https from the provider, or as a file (ADR-0025 §4).
func ParseIdPMetadata(b []byte, now time.Time) (*IdP, error) {
	root, err := parseTree(b)
	if err != nil {
		return nil, fmt.Errorf("saml: IdP metadata: %w", err)
	}
	if is(root, NSMetadata, "EntitiesDescriptor") {
		return nil, errors.New("saml: IdP metadata: this is an EntitiesDescriptor (a federation list); give the EntityDescriptor of the one identity provider")
	}
	if !is(root, NSMetadata, "EntityDescriptor") {
		return nil, errors.New("saml: IdP metadata: the root element is not a SAML metadata EntityDescriptor")
	}
	if err := checkValidUntil(root, now); err != nil {
		return nil, err
	}
	idp := &IdP{}
	id, _ := attr(root, "entityID")
	if idp.EntityID = strings.TrimSpace(id); idp.EntityID == "" || len(idp.EntityID) > 1024 {
		return nil, errors.New("saml: IdP metadata: entityID is missing or longer than 1024 characters")
	}
	sso, err := oneChild(root, NSMetadata, "IDPSSODescriptor")
	if err != nil {
		return nil, fmt.Errorf("saml: IdP metadata: %w", err)
	}
	if err := checkValidUntil(sso, now); err != nil {
		return nil, err
	}
	if p, _ := attr(sso, "protocolSupportEnumeration"); !containsWord(p, NSProtocol) {
		return nil, errors.New("saml: IdP metadata: the IDPSSODescriptor does not list SAML 2.0 in protocolSupportEnumeration")
	}
	for _, s := range children(sso, NSMetadata, "SingleSignOnService") {
		if b, _ := attr(s, "Binding"); b != BindingHTTPRedirect {
			continue
		}
		loc, _ := attr(s, "Location")
		if _, err := oidc.CheckURL(loc); err != nil {
			return nil, fmt.Errorf("saml: IdP metadata: single sign-on URL: %w", err)
		}
		idp.SSOURL = loc
		break
	}
	if idp.SSOURL == "" {
		return nil, errors.New("saml: IdP metadata: no SingleSignOnService with the HTTP-Redirect binding")
	}
	for _, kd := range children(sso, NSMetadata, "KeyDescriptor") {
		if use, ok := attr(kd, "use"); ok && use != "signing" {
			continue // an encryption key: not used (encrypted assertions are not supported)
		}
		certs, err := keyDescriptorCerts(kd)
		if err != nil {
			return nil, fmt.Errorf("saml: IdP metadata: %w", err)
		}
		idp.Certs = append(idp.Certs, certs...)
	}
	if len(idp.Certs) == 0 {
		return nil, errors.New("saml: IdP metadata: no signing certificate (KeyDescriptor use=\"signing\")")
	}
	return idp, nil
}

func checkValidUntil(el *etree.Element, now time.Time) error {
	v, ok := attr(el, "validUntil")
	if !ok {
		return nil
	}
	t, ok := parseTime(v)
	if !ok {
		return fmt.Errorf("saml: IdP metadata: %s validUntil is not a SAML time", el.Tag)
	}
	if !now.Before(t) {
		return fmt.Errorf("saml: IdP metadata: %s expired at %s (validUntil); fetch the current metadata", el.Tag, formatTime(t))
	}
	return nil
}

func keyDescriptorCerts(kd *etree.Element) ([]*x509.Certificate, error) {
	ki, err := oneChild(kd, NSDSig, "KeyInfo")
	if err != nil {
		return nil, err
	}
	var out []*x509.Certificate
	for _, xd := range children(ki, NSDSig, "X509Data") {
		for _, xc := range children(xd, NSDSig, "X509Certificate") {
			txt, err := text(xc)
			if err != nil {
				return nil, err
			}
			c, err := ParseCertBase64(txt)
			if err != nil {
				return nil, err
			}
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("a KeyDescriptor has no X509Certificate")
	}
	return out, nil
}

// ParseCertBase64 decodes a base64 DER certificate (whitespace ignored), as metadata and KeyInfo
// carry it, and checks its key (CheckCertKey).
func ParseCertBase64(s string) (*x509.Certificate, error) {
	der, err := base64.StdEncoding.DecodeString(strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, s))
	if err != nil {
		return nil, errors.New("a certificate is not base64")
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("a certificate does not parse: %w", err)
	}
	return c, CheckCertKey(c)
}

// CheckCertKey accepts a certificate whose key is RSA with at least MinRSABits bits.
func CheckCertKey(c *x509.Certificate) error {
	k, ok := c.PublicKey.(*rsa.PublicKey)
	if !ok {
		return errors.New("a certificate's key is not RSA (only RSA signatures are accepted)")
	}
	if k.N.BitLen() < MinRSABits {
		return fmt.Errorf("a certificate's RSA key has %d bits, fewer than %d", k.N.BitLen(), MinRSABits)
	}
	return nil
}

func containsWord(list, w string) bool {
	for _, f := range strings.Fields(list) {
		if f == w {
			return true
		}
	}
	return false
}

// Metadata returns the service provider's metadata document (SAML metadata §2.4.4): its entity
// ID, its signing certificate (AuthnRequests are signed), WantAssertionsSigned="true", and one
// AssertionConsumerService for the HTTP-POST binding. The output depends only on the
// configuration (no time, no random ID), so it is byte-for-byte stable.
func (sp *SP) Metadata() []byte {
	doc := etree.NewDocument()
	doc.CreateProcInst("xml", `version="1.0" encoding="UTF-8"`)
	ed := doc.CreateElement("md:EntityDescriptor")
	ed.CreateAttr("xmlns:md", NSMetadata)
	ed.CreateAttr("xmlns:ds", NSDSig)
	ed.CreateAttr("entityID", sp.EntityID)
	d := ed.CreateElement("md:SPSSODescriptor")
	d.CreateAttr("AuthnRequestsSigned", "true")
	d.CreateAttr("WantAssertionsSigned", "true")
	d.CreateAttr("protocolSupportEnumeration", NSProtocol)
	kd := d.CreateElement("md:KeyDescriptor")
	kd.CreateAttr("use", "signing")
	kd.CreateElement("ds:KeyInfo").CreateElement("ds:X509Data").CreateElement("ds:X509Certificate").
		SetText(base64.StdEncoding.EncodeToString(sp.Cert.Raw))
	acs := d.CreateElement("md:AssertionConsumerService")
	acs.CreateAttr("Binding", BindingHTTPPOST)
	acs.CreateAttr("Location", sp.ACSURL)
	acs.CreateAttr("index", "0")
	acs.CreateAttr("isDefault", "true")
	doc.Indent(2)
	b, _ := doc.WriteToBytes() // writing to memory cannot fail
	return b
}
