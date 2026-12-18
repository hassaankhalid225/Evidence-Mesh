package samlsp_test

import (
	"crypto"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/samlsp"
	"github.com/hassaankhalid225/evidence-mesh/internal/samlsp/samltest"
)

const (
	spEntity = "https://em.example/auth/saml/metadata"
	spACS    = "https://em.example/auth/saml/acs"
	idpID    = "https://idp.example/saml"
	idpSSO   = "https://idp.example/sso"
)

var now = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

// Key generation is slow; one IdP and one SP key pair serve every test (each test builds its own
// SP, so replay caches are not shared).
var (
	keysOnce sync.Once
	testIdP  *samltest.IdP
	spKeys   *samltest.KeyPair
	evilKeys *samltest.KeyPair
	keysErr  error
)

func fixtures(t *testing.T) (*samltest.IdP, *samlsp.SP) {
	t.Helper()
	keysOnce.Do(func() {
		if testIdP, keysErr = samltest.New(idpID, idpSSO); keysErr != nil {
			return
		}
		if spKeys, keysErr = samltest.NewKeyPair("sp"); keysErr != nil {
			return
		}
		evilKeys, keysErr = samltest.NewKeyPair("attacker")
	})
	if keysErr != nil {
		t.Fatal(keysErr)
	}
	md, err := samlsp.ParseIdPMetadata(testIdP.Metadata(), now)
	if err != nil {
		t.Fatal(err)
	}
	sp, err := samlsp.New(samlsp.Config{EntityID: spEntity, ACSURL: spACS, Key: spKeys.Key, Cert: spKeys.Cert, IdP: md})
	if err != nil {
		t.Fatal(err)
	}
	return testIdP, sp
}

const reqID = "_0123456789abcdef0123456789abcdef01234567"

var exp = samlsp.Expect{RequestID: reqID, RequestIssued: now.Add(-30 * time.Second)}

func validSpec(idp *samltest.IdP) samltest.Spec {
	s := idp.Valid(spEntity, spACS, reqID, "alice@example.com", now)
	s.Attributes = []samltest.Attribute{{Name: "email", Values: []string{"alice@example.com"}}, {Name: "groups", Values: []string{"a", "b"}}}
	return s
}

func response(t *testing.T, idp *samltest.IdP, s samltest.Spec) string {
	t.Helper()
	r, err := idp.Response(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func wantReason(t *testing.T, err error, want samlsp.Reason) {
	t.Helper()
	var e *samlsp.Error
	if !errors.As(err, &e) {
		t.Fatalf("error %v, want reason %s", err, want)
	}
	if e.Reason != want {
		t.Fatalf("reason %s (%s), want %s", e.Reason, e.Detail, want)
	}
}

func TestValidResponse(t *testing.T) {
	idp, sp := fixtures(t)
	for name, edit := range map[string]func(*samltest.Spec){
		"assertion signed":               func(*samltest.Spec) {},
		"assertion and response signed":  func(s *samltest.Spec) { s.SignResponse = true },
		"namespaces on the Response":     func(s *samltest.Spec) { s.NamespacesOnResponseOnly = true },
		"both, namespaces on Response":   func(s *samltest.Spec) { s.SignResponse, s.NamespacesOnResponseOnly = true, true },
		"no Conditions times":            func(s *samltest.Spec) { s.NotBefore, s.NotOnOrAfter = time.Time{}, time.Time{} },
		"skew: issued 1 min ahead":       func(s *samltest.Spec) { s.IssueInstant = now.Add(time.Minute) },
		"SHA-512":                        func(s *samltest.Spec) { s.SignatureMethod, s.Hash = samlsp.AlgRSASHA512, crypto.SHA512 },
		"no Destination (unsigned resp)": func(s *samltest.Spec) { s.Destination = nil },
		"no Response InResponseTo":       func(s *samltest.Spec) { e := ""; s.ResponseInResponseTo = &e },
	} {
		t.Run(name, func(t *testing.T) {
			s := validSpec(idp)
			edit(&s)
			a, err := sp.ParseResponse(response(t, idp, s), exp, now)
			if err != nil {
				t.Fatal(err)
			}
			if a.NameID != "alice@example.com" || a.Attribute("email") != "alice@example.com" || len(a.Attributes["groups"]) != 2 || a.ID != s.AssertionID {
				t.Fatalf("assertion %+v", a)
			}
		})
	}
}

func TestSessionNotOnOrAfter(t *testing.T) {
	idp, sp := fixtures(t)
	s := validSpec(idp)
	s.SessionNotOnOrAfter = now.Add(2 * time.Hour)
	a, err := sp.ParseResponse(response(t, idp, s), exp, now)
	if err != nil {
		t.Fatal(err)
	}
	if !a.SessionNotOnOrAfter.Equal(now.Add(2 * time.Hour)) {
		t.Fatalf("SessionNotOnOrAfter %v", a.SessionNotOnOrAfter)
	}
	s = validSpec(idp)
	s.SessionNotOnOrAfter = now.Add(-time.Second)
	_, err = sp.ParseResponse(response(t, idp, s), exp, now)
	wantReason(t, err, samlsp.ReasonExpired)
}

// TestRefused is the negative suite ADR-0025 §6 lists: each Response breaks one rule.
func TestRefused(t *testing.T) {
	idp, sp := fixtures(t)
	other := "https://other.example/acs"
	wrongID := "_ffffffffffffffffffffffffffffffffffffffff"
	for name, tc := range map[string]struct {
		edit func(*samltest.Spec)
		want samlsp.Reason
	}{
		"unsigned assertion":             {func(s *samltest.Spec) { s.SignAssertion = false }, samlsp.ReasonUnsigned},
		"only the Response signed":       {func(s *samltest.Spec) { s.SignAssertion, s.SignResponse = false, true }, samlsp.ReasonUnsigned},
		"signed by another key":          {func(s *samltest.Spec) { s.SigningKeys = evilKeys }, samlsp.ReasonSignature},
		"Response signed by another key": {func(s *samltest.Spec) { s.SignResponse = true; s.SigningKeys = evilKeys }, samlsp.ReasonSignature},
		"SHA-1 signature": {func(s *samltest.Spec) {
			s.SignatureMethod, s.Hash = "http://www.w3.org/2000/09/xmldsig#rsa-sha1", crypto.SHA1
		}, samlsp.ReasonSignature},
		"wrong audience":                   {func(s *samltest.Spec) { s.Audiences = []string{"https://someone-else.example"} }, samlsp.ReasonAudience},
		"no audience restriction":          {func(s *samltest.Spec) { s.Audiences = nil }, samlsp.ReasonAudience},
		"expired bearer confirmation":      {func(s *samltest.Spec) { s.BearerNotOnOrAfter = now.Add(-3 * time.Minute) }, samlsp.ReasonExpired},
		"expired conditions":               {func(s *samltest.Spec) { s.NotBefore, s.NotOnOrAfter = now.Add(-time.Hour), now.Add(-3*time.Minute) }, samlsp.ReasonExpired},
		"conditions not yet valid":         {func(s *samltest.Spec) { s.NotBefore = now.Add(5 * time.Minute) }, samlsp.ReasonNotYetValid},
		"issued in the future":             {func(s *samltest.Spec) { s.IssueInstant = now.Add(5 * time.Minute) }, samlsp.ReasonNotYetValid},
		"issued before the request":        {func(s *samltest.Spec) { s.IssueInstant = now.Add(-time.Hour) }, samlsp.ReasonExpired},
		"wrong InResponseTo":               {func(s *samltest.Spec) { s.InResponseTo = wrongID }, samlsp.ReasonInResponseTo},
		"unsolicited (no InResponseTo)":    {func(s *samltest.Spec) { s.InResponseTo = "" }, samlsp.ReasonInResponseTo},
		"wrong Response InResponseTo":      {func(s *samltest.Spec) { s.ResponseInResponseTo = &wrongID }, samlsp.ReasonInResponseTo},
		"wrong recipient":                  {func(s *samltest.Spec) { s.Recipient = other }, samlsp.ReasonRecipient},
		"wrong destination":                {func(s *samltest.Spec) { s.Destination = &other }, samlsp.ReasonDestination},
		"signed Response, no destination":  {func(s *samltest.Spec) { s.SignResponse = true; s.Destination = nil }, samlsp.ReasonDestination},
		"wrong assertion issuer":           {func(s *samltest.Spec) { s.Issuer = "https://evil.example" }, samlsp.ReasonIssuer},
		"wrong Response issuer":            {func(s *samltest.Spec) { e := "https://evil.example"; s.ResponseIssuer = &e }, samlsp.ReasonIssuer},
		"error status":                     {func(s *samltest.Spec) { s.Status = "urn:oasis:names:tc:SAML:2.0:status:Requester" }, samlsp.ReasonStatus},
		"unknown condition":                {func(s *samltest.Spec) { s.ExtraCondition = true }, samlsp.ReasonConditions},
		"no AuthnStatement":                {func(s *samltest.Spec) { s.NoAuthnStatement = true }, samlsp.ReasonSubject},
		"bearer NotBefore":                 {func(s *samltest.Spec) { s.BearerNotBefore = now.Add(-time.Minute) }, samlsp.ReasonSubject},
		"bearer without NotOnOrAfter":      {func(s *samltest.Spec) { s.BearerNotOnOrAfter = time.Time{} }, samlsp.ReasonSubject},
		"empty NameID":                     {func(s *samltest.Spec) { s.NameID = "" }, samlsp.ReasonSubject},
		"NotBefore after NotOnOrAfter":     {func(s *samltest.Spec) { s.NotBefore = now.Add(time.Hour); s.NotOnOrAfter = now }, samlsp.ReasonConditions},
		"bearer confirmation already over": {func(s *samltest.Spec) { s.BearerNotOnOrAfter = now.Add(-2 * time.Minute) }, samlsp.ReasonExpired},
	} {
		t.Run(name, func(t *testing.T) {
			s := validSpec(idp)
			tc.edit(&s)
			_, err := sp.ParseResponse(response(t, idp, s), exp, now)
			wantReason(t, err, tc.want)
		})
	}
}

func TestExpiredLater(t *testing.T) {
	idp, sp := fixtures(t)
	r := response(t, idp, validSpec(idp))
	// Delivered 10 minutes later: the bearer confirmation (5 minutes) has passed, beyond the skew.
	_, err := sp.ParseResponse(r, exp, now.Add(10*time.Minute))
	wantReason(t, err, samlsp.ReasonExpired)
}

func TestReplay(t *testing.T) {
	idp, sp := fixtures(t)
	r := response(t, idp, validSpec(idp))
	if _, err := sp.ParseResponse(r, exp, now); err != nil {
		t.Fatal(err)
	}
	_, err := sp.ParseResponse(r, exp, now.Add(time.Minute))
	wantReason(t, err, samlsp.ReasonReplay)
}

func TestNoRequestID(t *testing.T) {
	idp, sp := fixtures(t)
	_, err := sp.ParseResponse(response(t, idp, validSpec(idp)), samlsp.Expect{}, now)
	wantReason(t, err, samlsp.ReasonInResponseTo)
}

// xmlOf returns the Response XML of a valid spec (after edit).
func xmlOf(t *testing.T, idp *samltest.IdP, edit func(*samltest.Spec)) string {
	t.Helper()
	s := validSpec(idp)
	if edit != nil {
		edit(&s)
	}
	b, err := idp.ResponseXML(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// assertionOf cuts the <saml:Assertion …>…</saml:Assertion> element out of a Response's XML.
func assertionOf(t *testing.T, x string) string {
	t.Helper()
	i, j := strings.Index(x, "<saml:Assertion"), strings.LastIndex(x, "</saml:Assertion>")
	if i < 0 || j < 0 {
		t.Fatal("no assertion")
	}
	return x[i : j+len("</saml:Assertion>")]
}

// TestTamperedAndWrapped edits signed XML: the signature must catch content changes, and the
// structure rules must catch every way of hiding a signed assertion next to a forged one
// (XML signature wrapping).
func TestTamperedAndWrapped(t *testing.T) {
	idp, sp := fixtures(t)
	signed := xmlOf(t, idp, nil)
	signedAssertion := assertionOf(t, signed)
	// A forged assertion: the same, with another NameID, and its signature removed.
	forged := strings.Replace(signedAssertion, "alice@example.com</saml:NameID>", "mallory@example.com</saml:NameID>", 1)
	forgedUnsigned := forged[:strings.Index(forged, "<ds:Signature")] + forged[strings.Index(forged, "</ds:Signature>")+len("</ds:Signature>"):]
	forgedOtherID := strings.Replace(forgedUnsigned, `ID="`, `ID="_x`, 1)
	cases := map[string]struct {
		xml  string
		want []samlsp.Reason
	}{
		"NameID changed after signing": {
			strings.Replace(signed, "alice@example.com</saml:NameID>", "mallory@example.com</saml:NameID>", 1),
			[]samlsp.Reason{samlsp.ReasonSignature}},
		"attribute added after signing": {
			strings.Replace(signed, "</saml:AttributeStatement>", `<saml:Attribute Name="role"><saml:AttributeValue>Owner</saml:AttributeValue></saml:Attribute></saml:AttributeStatement>`, 1),
			[]samlsp.Reason{samlsp.ReasonSignature}},
		"audience changed after signing": {
			strings.Replace(signed, spEntity+"</saml:Audience>", "https://other.example</saml:Audience>", 1),
			[]samlsp.Reason{samlsp.ReasonSignature}},
		// The forged assertion first, the genuine signed one second (two assertions, CVE-2022-41912).
		"forged assertion before the signed one": {
			strings.Replace(signed, signedAssertion, forgedOtherID+signedAssertion, 1),
			[]samlsp.Reason{samlsp.ReasonStructure}},
		"forged assertion after the signed one": {
			strings.Replace(signed, signedAssertion, signedAssertion+forgedOtherID, 1),
			[]samlsp.Reason{samlsp.ReasonStructure}},
		// The signed assertion hidden in the Response's Extensions, a forged one in its place.
		"signed assertion moved into Extensions": {
			strings.Replace(signed, signedAssertion, `<samlp:Extensions>`+signedAssertion+`</samlp:Extensions>`+forgedOtherID, 1),
			[]samlsp.Reason{samlsp.ReasonStructure}},
		// The signed assertion nested inside the forged one (in Advice), forged one with the same ID.
		"signed assertion inside the forged one's Advice": {
			strings.Replace(signed, signedAssertion, strings.Replace(forgedUnsigned, "</saml:Assertion>", "<saml:Advice>"+signedAssertion+"</saml:Advice></saml:Assertion>", 1), 1),
			[]samlsp.Reason{samlsp.ReasonMalformed, samlsp.ReasonStructure}},
		// A forged unsigned assertion and the genuine signature placed inside its Subject.
		"signature placed deeper": {
			strings.Replace(signed, signedAssertion, strings.Replace(forgedUnsigned, "<saml:Subject>",
				"<saml:Subject>"+signedAssertion[strings.Index(signedAssertion, "<ds:Signature"):strings.Index(signedAssertion, "</ds:Signature>")+len("</ds:Signature>")], 1), 1),
			[]samlsp.Reason{samlsp.ReasonStructure}},
		"forged assertion only, unsigned": {
			strings.Replace(signed, signedAssertion, forgedUnsigned, 1),
			[]samlsp.Reason{samlsp.ReasonUnsigned}},
		"comment inside the NameID": {
			strings.Replace(signed, "alice@example.com</saml:NameID>", "alice@example.com<!---->.evil.example</saml:NameID>", 1),
			[]samlsp.Reason{samlsp.ReasonMalformed}},
		"DOCTYPE": {
			`<!DOCTYPE r [<!ENTITY x "y">]>` + signed,
			[]samlsp.Reason{samlsp.ReasonMalformed}},
		"encrypted assertion": {
			strings.Replace(signed, signedAssertion, `<saml:EncryptedAssertion></saml:EncryptedAssertion>`, 1),
			[]samlsp.Reason{samlsp.ReasonUnsupported}},
		// GO-2026-6909: a NameID in a foreign namespace must not count as the SAML NameID.
		"foreign-namespace NameID": {
			strings.Replace(signed, signedAssertion, strings.Replace(strings.Replace(forgedUnsigned, "<saml:NameID", `<x:NameID xmlns:x="urn:example:not-saml"`, 1), "</saml:NameID>", "</x:NameID>", 1), 1),
			[]samlsp.Reason{samlsp.ReasonUnsigned}},
		"not a Response": {
			`<samlp:AuthnRequest xmlns:samlp="` + samlsp.NSProtocol + `"/>`,
			[]samlsp.Reason{samlsp.ReasonMalformed}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if tc.xml == signed {
				t.Fatal("the edit did not change the XML")
			}
			_, err := sp.ParseResponse(b64(tc.xml), exp, now)
			var e *samlsp.Error
			if !errors.As(err, &e) {
				t.Fatalf("accepted or wrong error: %v", err)
			}
			for _, w := range tc.want {
				if e.Reason == w {
					return
				}
			}
			t.Fatalf("reason %s (%s), want one of %v", e.Reason, e.Detail, tc.want)
		})
	}
	// The unedited Response is accepted (so the cases above fail for their edit only).
	if _, err := sp.ParseResponse(b64(signed), exp, now); err != nil {
		t.Fatal(err)
	}
}

// TestForeignNameIDSigned: a signed assertion whose only NameID is in a foreign namespace
// (GO-2026-6909, part 2) is refused for its subject, even though the signature verifies.
func TestForeignNameIDSigned(t *testing.T) {
	idp, sp := fixtures(t)
	s := validSpec(idp)
	s.SignAssertion = false
	a, err := idp.Assertion(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range a.ChildElements() {
		if c.Tag == "Subject" {
			n := c.ChildElements()[0]
			n.Space = "x"
			n.CreateAttr("xmlns:x", "urn:example:not-saml")
		}
	}
	signedA, err := samltest.SignElement(idp.Keys, a)
	if err != nil {
		t.Fatal(err)
	}
	x := xmlOf(t, idp, func(s *samltest.Spec) { s.SignAssertion = false })
	i, j := strings.Index(x, "<saml:Assertion"), strings.LastIndex(x, "</saml:Assertion>")+len("</saml:Assertion>")
	x = x[:i] + signedA + x[j:]
	_, err = sp.ParseResponse(b64(x), exp, now)
	wantReason(t, err, samlsp.ReasonSubject)
}

func TestMalformedInput(t *testing.T) {
	_, sp := fixtures(t)
	for name, in := range map[string]string{
		"not base64": "%%%",
		"too long":   strings.Repeat("A", samlsp.MaxMessageBytes*2),
		"not XML":    b64("hello"),
		"two roots":  b64(`<a/><b/>`),
		"latin-1":    b64(`<?xml version="1.0" encoding="ISO-8859-1"?><a/>`),
		"PI":         b64(`<a><?x y?></a>`),
		"deep":       b64(strings.Repeat("<a>", samlsp.MaxDepth+1) + strings.Repeat("</a>", samlsp.MaxDepth+1)),
		"dup attr":   b64(`<a x="1" x="2"/>`),
		"dup ID":     b64(`<a><b ID="i"/><c ID="i"/></a>`),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sp.ParseResponse(in, exp, now)
			wantReason(t, err, samlsp.ReasonMalformed)
		})
	}
}

// A refusal's detail (logged by the server) never echoes element or attribute names, encodings
// or library errors quoting the message, and is at most MaxDetailBytes (security review,
// 2026-12-18).
func TestErrorDetailBounded(t *testing.T) {
	idp, sp := fixtures(t)
	const marker = "ZqMARKER"
	long := marker + strings.Repeat("x", 100<<10)
	attrs := ""
	for i := 0; i <= samlsp.MaxAttrs; i++ {
		attrs += fmt.Sprintf(` %s%d="v"`, marker, i)
	}
	valid := xmlOf(t, idp, nil)
	for name, doc := range map[string]string{
		"repeated attribute":   `<` + marker + ` ` + marker + `="1" ` + marker + `="2"/>`,
		"too many attributes":  `<` + marker + attrs + `/>`,
		"mismatched end tag":   `<` + long + `></` + marker + `b>`,
		"encoding":             `<?xml version="1.0" encoding="` + marker + `"?><a/>`,
		"undeclared prefix":    strings.Replace(valid, "</saml:Assertion>", "<"+marker+":Foo/></saml:Assertion>", 1),
		"long unknown element": strings.Replace(valid, "</saml:Assertion>", "<"+long+"/></saml:Assertion>", 1),
	} {
		_, err := sp.ParseResponse(b64(doc), exp, now)
		var se *samlsp.Error
		if !errors.As(err, &se) {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(se.Detail, marker) || len(se.Detail) > samlsp.MaxDetailBytes {
			t.Errorf("%s: detail (%d bytes) echoes the message: %.120q", name, len(se.Detail), se.Detail)
		}
	}
}

// TestAssertionElementLimit: an assertion of up to MaxAssertionElements elements is read; one
// element more is refused as malformed with that limit named, before goxmldsig's own namespace
// traversal limit (1000 nodes in v1.6.1) can give a less clear error.
func TestAssertionElementLimit(t *testing.T) {
	idp, sp := fixtures(t)
	// withValues adds k AttributeValue elements, 50 to an attribute (plus one Attribute
	// element per 50), so neither maxValues nor maxAttributes is reached.
	withValues := func(k int) string {
		s := validSpec(idp)
		for a := 0; k > 0; a++ {
			vals := make([]string, min(k, 50))
			for i := range vals {
				vals[i] = fmt.Sprint(i)
			}
			k -= len(vals)
			s.Attributes = append(s.Attributes, samltest.Attribute{Name: fmt.Sprintf("x%d", a), Values: vals})
		}
		return response(t, idp, s)
	}
	// The rest of the assertion has under 50 elements and 820 values add at most 837.
	k := 820
	if _, err := sp.ParseResponse(withValues(k), exp, now); err != nil {
		t.Fatalf("%d values: %v", k, err)
	}
	var err error
	for ; err == nil && k < samlsp.MaxAssertionElements; k++ {
		_, err = sp.ParseResponse(withValues(k+1), exp, now)
	}
	wantReason(t, err, samlsp.ReasonMalformed)
	var e *samlsp.Error
	if errors.As(err, &e); !strings.Contains(e.Detail, fmt.Sprintf("more than %d elements", samlsp.MaxAssertionElements)) {
		t.Fatalf("detail %q", e.Detail)
	}
}
