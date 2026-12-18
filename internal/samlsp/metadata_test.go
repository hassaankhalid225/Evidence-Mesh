package samlsp_test

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/samlsp"
	"github.com/hassaankhalid225/evidence-mesh/internal/samlsp/samltest"
)

func TestParseIdPMetadata(t *testing.T) {
	idp, _ := fixtures(t)
	md, err := samlsp.ParseIdPMetadata(idp.Metadata(), now)
	if err != nil {
		t.Fatal(err)
	}
	if md.EntityID != idpID || md.SSOURL != idpSSO || len(md.Certs) != 1 || !md.Certs[0].Equal(idp.Keys.Cert) {
		t.Fatalf("metadata %+v", md)
	}
	good := string(idp.Metadata())
	for name, doc := range map[string]string{
		"entities descriptor": `<md:EntitiesDescriptor xmlns:md="` + samlsp.NSMetadata + `">` + good[strings.Index(good, "<md:EntityDescriptor"):] + `</md:EntitiesDescriptor>`,
		"not metadata":        `<x/>`,
		"no redirect binding": strings.Replace(good, samlsp.BindingHTTPRedirect, "urn:example:other", 1),
		"http SSO URL":        strings.ReplaceAll(good, idpSSO, "http://idp.example/sso"),
		"no SAML 2.0":         strings.Replace(good, `protocolSupportEnumeration="`+samlsp.NSProtocol, `protocolSupportEnumeration="urn:example`, 1),
		"no signing key":      strings.Replace(good, `use="signing"`, `use="encryption"`, 1),
		"expired":             strings.Replace(good, `entityID=`, `validUntil="2026-01-01T00:00:00Z" entityID=`, 1),
		"no entity ID":        strings.Replace(good, `entityID="`+idpID+`"`, ``, 1),
		"bad certificate":     good[:strings.Index(good, "<ds:X509Certificate>")+len("<ds:X509Certificate>")] + "AAAA" + good[strings.Index(good, "</ds:X509Certificate>"):],
		"DOCTYPE":             `<!DOCTYPE x>` + good,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := samlsp.ParseIdPMetadata([]byte(doc), now); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	// A validUntil in the future is fine.
	if _, err := samlsp.ParseIdPMetadata([]byte(strings.Replace(good, `entityID=`, `validUntil="2027-01-01T00:00:00Z" entityID=`, 1)), now); err != nil {
		t.Fatal(err)
	}
}

func TestWeakIdPKeyRefused(t *testing.T) {
	k, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	if err := samlsp.CheckCertKey(c); err == nil {
		t.Fatal("a 1024-bit RSA key was accepted")
	}
	weak := &samltest.IdP{EntityID: idpID, SSOURL: idpSSO, Keys: &samltest.KeyPair{Key: k, Cert: c}}
	if _, err := samlsp.ParseIdPMetadata(weak.Metadata(), now); err == nil {
		t.Fatal("metadata with a 1024-bit signing key was accepted")
	}
}

func TestNewChecksConfig(t *testing.T) {
	_, sp := fixtures(t)
	md := sp.IdP
	other, err := samltest.NewKeyPair("other")
	if err != nil {
		t.Fatal(err)
	}
	for name, cfg := range map[string]samlsp.Config{
		"no entity ID":       {ACSURL: spACS, Key: spKeys.Key, Cert: spKeys.Cert, IdP: md},
		"relative entity ID": {EntityID: "em", ACSURL: spACS, Key: spKeys.Key, Cert: spKeys.Cert, IdP: md},
		"http ACS":           {EntityID: spEntity, ACSURL: "http://em.example/auth/saml/acs", Key: spKeys.Key, Cert: spKeys.Cert, IdP: md},
		"no key":             {EntityID: spEntity, ACSURL: spACS, Cert: spKeys.Cert, IdP: md},
		"key and cert apart": {EntityID: spEntity, ACSURL: spACS, Key: spKeys.Key, Cert: other.Cert, IdP: md},
		"no IdP":             {EntityID: spEntity, ACSURL: spACS, Key: spKeys.Key, Cert: spKeys.Cert},
	} {
		if _, err := samlsp.New(cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSPMetadata(t *testing.T) {
	_, sp := fixtures(t)
	a, b := sp.Metadata(), sp.Metadata()
	if !bytes.Equal(a, b) {
		t.Fatal("SP metadata is not stable")
	}
	for _, want := range []string{`entityID="` + spEntity + `"`, `AuthnRequestsSigned="true"`, `WantAssertionsSigned="true"`,
		`Binding="` + samlsp.BindingHTTPPOST + `"`, `Location="` + spACS + `"`, `<ds:X509Certificate>`} {
		if !bytes.Contains(a, []byte(want)) {
			t.Errorf("SP metadata lacks %s:\n%s", want, a)
		}
	}
	if bytes.Contains(a, []byte("PRIVATE")) {
		t.Fatal("SP metadata contains key material")
	}
}

func TestAuthnRequestURL(t *testing.T) {
	_, sp := fixtures(t)
	target, id, err := sp.AuthnRequestURL(now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(target, idpSSO+"?SAMLRequest=") || len(id) != 41 || id[0] != '_' {
		t.Fatalf("target %s id %s", target, id)
	}
	r, err := samltest.ReadRequest(target, spKeys.Cert)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Verified || r.ID != id || r.ACSURL != spACS || r.Issuer != spEntity || !r.Issued.Equal(now) {
		t.Fatalf("request %+v", r)
	}
	// A different SP certificate does not verify the request's signature.
	if _, err := samltest.ReadRequest(target, evilKeys.Cert); err == nil {
		t.Fatal("signature verified with the wrong certificate")
	}
	_, id2, _ := sp.AuthnRequestURL(now)
	if id2 == id {
		t.Fatal("request IDs repeat")
	}
	// An SSO URL with its own query string (Google's carries ?idpid=…) gets the parameters after "&".
	sp.IdP.SSOURL = idpSSO + "?idpid=abc"
	target, _, err = sp.AuthnRequestURL(now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(target, idpSSO+"?idpid=abc&SAMLRequest=") {
		t.Fatalf("target %s", target)
	}
	if _, err := samltest.ReadRequest(target, spKeys.Cert); err != nil {
		t.Fatal(err)
	}
	sp.IdP.SSOURL = idpSSO
}

func TestReplayCacheBounded(t *testing.T) {
	c := samlsp.NewReplayCache()
	if !c.Use("a", now.Add(time.Minute), now) || c.Use("a", now.Add(time.Minute), now) {
		t.Fatal("replay not detected")
	}
	// After the remembered time the ID may be used again (the assertion is no longer valid anyway).
	if !c.Use("a", now.Add(3*time.Minute), now.Add(2*time.Minute)) {
		t.Fatal("expired entry still blocks")
	}
}
