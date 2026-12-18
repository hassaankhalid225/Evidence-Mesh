package samlsp

import (
	"bytes"
	"compress/flate"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/beevik/etree"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc"
)

// Config configures a service provider.
type Config struct {
	// EntityID is the service provider's entity ID (an absolute URI; by convention its metadata
	// URL). It is the Audience every assertion must name.
	EntityID string
	// ACSURL is the assertion consumer service URL (https, or http on a loopback host): where the
	// identity provider POSTs the Response, and the Recipient and Destination it must name.
	ACSURL string
	// Key signs AuthnRequests (HTTP-Redirect binding, RSA-SHA256). It is never logged or written.
	Key *rsa.PrivateKey
	// Cert is the certificate of Key, published in the SP metadata.
	Cert *x509.Certificate
	// IdP is the identity provider (ParseIdPMetadata).
	IdP *IdP
}

// SP is a SAML service provider for one identity provider. The caller keeps the request ID of
// each sign-in it starts and passes it back to ParseResponse; the SP keeps the replay cache of
// used assertion IDs, so no assertion is accepted twice. It is safe for concurrent use.
type SP struct {
	Config
	replay *ReplayCache
}

// New checks cfg and returns a service provider.
func New(cfg Config) (*SP, error) {
	switch {
	case cfg.EntityID == "" || len(cfg.EntityID) > 1024:
		return nil, errors.New("saml: the SP entity ID is required (at most 1024 characters)")
	case cfg.Key == nil || cfg.Cert == nil:
		return nil, errors.New("saml: the SP key and certificate are required")
	case cfg.IdP == nil:
		return nil, errors.New("saml: the identity provider's metadata is required")
	}
	if u, err := url.Parse(cfg.EntityID); err != nil || !u.IsAbs() {
		return nil, errors.New("saml: the SP entity ID must be an absolute URI")
	}
	if _, err := oidc.CheckURL(cfg.ACSURL); err != nil {
		return nil, fmt.Errorf("saml: ACS URL: %w", err)
	}
	if cfg.Key.N.BitLen() < MinRSABits {
		return nil, fmt.Errorf("saml: the SP key has %d bits, fewer than %d", cfg.Key.N.BitLen(), MinRSABits)
	}
	pub, ok := cfg.Cert.PublicKey.(*rsa.PublicKey)
	if !ok || !pub.Equal(&cfg.Key.PublicKey) {
		return nil, errors.New("saml: the SP certificate is not the certificate of the SP key")
	}
	return &SP{Config: cfg, replay: NewReplayCache()}, nil
}

// AuthnRequestURL returns the URL that sends the browser to the identity provider with a new
// AuthnRequest (SAML core §3.4.1, profiles §4.1.4.1) over the HTTP-Redirect binding, DEFLATE
// encoded and signed as SAML bindings §3.4.4.1 specifies, and the request's ID. No RelayState is
// sent: everything the sign-in needs to resume is kept by the caller, keyed to the browser.
func (sp *SP) AuthnRequestURL(now time.Time) (target, requestID string, err error) {
	if requestID, err = NewID(); err != nil {
		return "", "", err
	}
	doc := etree.NewDocument()
	ar := doc.CreateElement("samlp:AuthnRequest")
	ar.CreateAttr("xmlns:samlp", NSProtocol)
	ar.CreateAttr("xmlns:saml", NSAssertion)
	ar.CreateAttr("ID", requestID)
	ar.CreateAttr("Version", "2.0")
	ar.CreateAttr("IssueInstant", formatTime(now))
	ar.CreateAttr("Destination", sp.IdP.SSOURL)
	ar.CreateAttr("AssertionConsumerServiceURL", sp.ACSURL)
	ar.CreateAttr("ProtocolBinding", BindingHTTPPOST)
	ar.CreateElement("saml:Issuer").SetText(sp.EntityID)
	// AllowCreate="true" lets the IdP create an identifier for a first sign-in (profiles §4.1.4.1).
	ar.CreateElement("samlp:NameIDPolicy").CreateAttr("AllowCreate", "true")
	xmlBytes, err := doc.WriteToBytes()
	if err != nil {
		return "", "", fmt.Errorf("saml: AuthnRequest: %w", err)
	}
	var z bytes.Buffer
	fw, err := flate.NewWriter(&z, flate.BestCompression)
	if err != nil {
		return "", "", err
	}
	if _, err := fw.Write(xmlBytes); err != nil {
		return "", "", err
	}
	if err := fw.Close(); err != nil {
		return "", "", err
	}
	// The signed octets: SAMLRequest=value&SigAlg=value, each URL-encoded (bindings §3.4.4.1).
	signed := "SAMLRequest=" + url.QueryEscape(base64.StdEncoding.EncodeToString(z.Bytes())) +
		"&SigAlg=" + url.QueryEscape(AlgRSASHA256)
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, sp.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", "", fmt.Errorf("saml: signing the AuthnRequest: %w", err)
	}
	q := signed + "&Signature=" + url.QueryEscape(base64.StdEncoding.EncodeToString(sig))
	sep := "?"
	if strings.Contains(sp.IdP.SSOURL, "?") {
		sep = "&" // e.g. Google's SSO URL carries ?idpid=…
	}
	return sp.IdP.SSOURL + sep + q, requestID, nil
}
