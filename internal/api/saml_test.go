package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/samlsp/samltest"
)

// Tests of SAML 2.0 sign-in through the server (ADR-0025): the whole SP-initiated flow against
// the in-process test identity provider, every refusal with its audit reason, the browser
// binding of each sign-in, the role and organisation mapping, and what is never logged.

const (
	samlACS    = "https://em.example/auth/saml/acs"
	samlEntity = "https://em.example/auth/saml/metadata"
	samlIdPID  = "https://idp.example/saml"
	samlIdPSSO = "https://idp.example/sso"
)

// RSA key generation is slow: one test IdP and one SP key pair for the package's tests.
var (
	samlOnce   sync.Once
	samlIdP    *samltest.IdP
	samlSPKeys *samltest.KeyPair
	samlErr    error
)

func samlFixtures(t *testing.T) (*samltest.IdP, *samltest.KeyPair) {
	t.Helper()
	samlOnce.Do(func() {
		if samlIdP, samlErr = samltest.New(samlIdPID, samlIdPSSO); samlErr != nil {
			return
		}
		samlSPKeys, samlErr = samltest.NewKeyPair("EvidenceMesh test SP")
	})
	if samlErr != nil {
		t.Fatal(samlErr)
	}
	return samlIdP, samlSPKeys
}

// testSAML is SAML sign-in configuration against the test IdP; email comes from "email".
func testSAML(t *testing.T) *SAMLOptions {
	idp, sp := samlFixtures(t)
	return &SAMLOptions{IdPMetadata: idp.Metadata(), ACSURL: samlACS, Key: sp.Key, Cert: sp.Cert,
		EmailAttribute: "email", NameAttribute: "displayName"}
}

// samlRoles names alice by subject (Owner) and bob by email (Viewer); carol is not named.
const samlRoles = `{"version":1,"people":[{"subject":"saml:alice@example.com","role":"Owner"},{"email":"bob@example.com","role":"Viewer"}]}`

// samlServer is a single-store server with SAML sign-in, the roles above, a captured log and a
// settable clock.
func samlServer(t *testing.T, edit func(*Options)) (*Server, *syncBuffer, *testClock) {
	t.Helper()
	clk := &testClock{t: fixedNow}
	logs := &syncBuffer{}
	opts := Options{Now: clk.Now, SAML: testSAML(t), RolesFile: writeRoles(t, samlRoles),
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	if edit != nil {
		edit(&opts)
	}
	return newServer(t, t.TempDir(), opts), logs, clk
}

// startSAML calls /auth/saml/login and returns the AuthnRequest (checked with the SP certificate)
// and the binding cookie.
func startSAML(t *testing.T, s *Server, query string) (*samltest.Request, *http.Cookie) {
	t.Helper()
	target := PathSAMLLogin
	if query != "" {
		target += "?" + query
	}
	rec := get(t, s, target)
	if rec.Code != http.StatusFound {
		t.Fatalf("saml login: %d %s", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, samlIdPSSO+"?SAMLRequest=") {
		t.Fatalf("redirect to %s", loc)
	}
	_, spKeys := samlFixtures(t)
	req, err := samltest.ReadRequest(loc, spKeys.Cert)
	if err != nil {
		t.Fatal(err)
	}
	c := cookieOf(t, rec, samlCookie)
	if c == nil || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteNoneMode || c.Path != "/" || c.MaxAge != 600 || c.Domain != "" {
		t.Fatalf("SAML cookie %+v", c)
	}
	return req, c
}

// postACS posts a SAMLResponse to the ACS with the given cookies.
func postACS(t *testing.T, s *Server, samlResponse string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	body := url.Values{"SAMLResponse": {samlResponse}}.Encode()
	req := httptest.NewRequest(http.MethodPost, PathSAMLACS, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "192.0.2.10:1234"
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// samlSpec is a valid Response to req for nameID, with email and display name attributes.
func samlSpec(req *samltest.Request, nameID, email string, now time.Time) samltest.Spec {
	s := samlIdP.Valid(samlEntity, samlACS, req.ID, nameID, now)
	s.Attributes = []samltest.Attribute{{Name: "email", Values: []string{email}}, {Name: "displayName", Values: []string{"Test Person"}}}
	return s
}

func samlResponse(t *testing.T, spec samltest.Spec) string {
	t.Helper()
	idp, _ := samlFixtures(t)
	r, err := idp.Response(spec)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSAMLSignIn(t *testing.T) {
	s, logs, clk := samlServer(t, nil)
	req, c := startSAML(t, s, "next="+url.QueryEscape("/runs?stream=x"))
	rec := postACS(t, s, samlResponse(t, samlSpec(req, "alice@example.com", "alice@example.com", clk.Now())), c)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/runs?stream=x" {
		t.Fatalf("acs: %d %s %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	sc := cookieOf(t, rec, SessionCookie)
	if sc == nil || !sc.Secure || !sc.HttpOnly || sc.SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookie %+v", sc)
	}
	if cl := cookieOf(t, rec, samlCookie); cl == nil || cl.MaxAge >= 0 {
		t.Fatalf("SAML cookie not cleared: %+v", cl)
	}
	// startSession made the session's CSRF token (ADR-0023 §1) at sign-in, not on first use.
	key, _ := sessionKey(sc.Value)
	if ss := s.auth.sessions[key]; ss == nil || len(ss.csrf) != 43 {
		t.Fatal("the SAML session has no CSRF token from startSession")
	}
	me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", sc.Value))
	if me.Method != "session" || me.Subject != "saml:alice@example.com" || me.Email != "alice@example.com" || me.Name != "Test Person" || me.Role != "Owner" ||
		me.CSRFToken != s.auth.sessions[key].csrf {
		t.Fatalf("me %+v", me)
	}
	if r := withCookie(t, s, "/api/v1/streams", sc.Value); r.Code != http.StatusOK {
		t.Fatalf("streams with the SAML session: %d", r.Code)
	}
	// The sign-in is one audit entry: a session, the subject, no reason.
	var signIn *auditlog.Entry
	for _, e := range entriesOf(t, s.audit) {
		if e.Action == "auth.saml-sign-in" {
			signIn = &e
		}
	}
	if signIn == nil || signIn.Outcome != auditlog.OutcomeOK || signIn.AuthMethod != auditlog.AuthSession ||
		signIn.Subject != "saml:alice@example.com" || signIn.Reason != "" || signIn.Status != http.StatusSeeOther || signIn.Route != PathSAMLACS {
		t.Fatalf("audit entry %+v", signIn)
	}
	if !strings.Contains(logs.String(), "sign-in succeeded") {
		t.Fatal("no sign-in log line")
	}
	// Sign-out works for a SAML session (POST /auth/logout with this server's Origin).
	out := do(t, s, http.MethodPost, PathLogout, "Origin", "https://em.example", "Cookie", SessionCookie+"="+sc.Value)
	if out.Code != http.StatusNoContent {
		t.Fatalf("logout: %d %s", out.Code, out.Body.String())
	}
	if r := withCookie(t, s, "/api/v1/streams", sc.Value); r.Code != http.StatusUnauthorized {
		t.Fatalf("after logout: %d", r.Code)
	}
}

func TestSAMLEmailRole(t *testing.T) {
	s, _, clk := samlServer(t, nil)
	req, c := startSAML(t, s, "")
	rec := postACS(t, s, samlResponse(t, samlSpec(req, "00u1bob", "bob@example.com", clk.Now())), c)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("acs: %d %s", rec.Code, rec.Body.String())
	}
	me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", cookieOf(t, rec, SessionCookie).Value))
	if me.Subject != "saml:00u1bob" || me.Role != "Viewer" {
		t.Fatalf("me %+v", me)
	}
	// Without the email attribute configured, the same person has no role and cannot sign in.
	s2, _, clk2 := samlServer(t, func(o *Options) { o.SAML.EmailAttribute = "" })
	req, c = startSAML(t, s2, "")
	rec = postACS(t, s2, samlResponse(t, samlSpec(req, "00u1bob", "bob@example.com", clk2.Now())), c)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("without the email attribute: %d", rec.Code)
	}
}

// lastSAMLEntry is the newest auth.saml-sign-in entry of the server's log.
func lastSAMLEntry(t *testing.T, s *Server) auditlog.Entry {
	t.Helper()
	es := entriesOf(t, s.audit)
	for i := len(es) - 1; i >= 0; i-- {
		if es[i].Action == "auth.saml-sign-in" {
			return es[i]
		}
	}
	t.Fatal("no auth.saml-sign-in entry")
	return auditlog.Entry{}
}

// TestSAMLRefusals is the negative suite through the server: each attempt is refused with a fixed
// page, no session, and an audit entry with the right outcome and reason category.
func TestSAMLRefusals(t *testing.T) {
	idp, _ := samlFixtures(t)
	attacker, err := samltest.NewKeyPair("attacker")
	if err != nil {
		t.Fatal(err)
	}
	type attempt func(t *testing.T, s *Server, clk *testClock) *httptest.ResponseRecorder
	valid := func(edit func(*samltest.Spec)) attempt {
		return func(t *testing.T, s *Server, clk *testClock) *httptest.ResponseRecorder {
			req, c := startSAML(t, s, "")
			spec := samlSpec(req, "alice@example.com", "alice@example.com", clk.Now())
			edit(&spec)
			return postACS(t, s, samlResponse(t, spec), c)
		}
	}
	for name, tc := range map[string]struct {
		do      attempt
		status  int
		outcome string
		reason  string
	}{
		"unsigned assertion":    {valid(func(s *samltest.Spec) { s.SignAssertion = false }), 400, auditlog.OutcomeFailed, "unsigned"},
		"signed by another key": {valid(func(s *samltest.Spec) { s.SigningKeys = attacker }), 400, auditlog.OutcomeFailed, "signature"},
		"wrong audience":        {valid(func(s *samltest.Spec) { s.Audiences = []string{"https://other.example/sp"} }), 400, auditlog.OutcomeFailed, "audience"},
		"expired assertion": {valid(func(s *samltest.Spec) {
			s.IssueInstant, s.BearerNotOnOrAfter = s.IssueInstant.Add(-time.Minute), s.IssueInstant.Add(-3*time.Minute)
		}), 400, auditlog.OutcomeFailed, "expired"},
		"wrong recipient":  {valid(func(s *samltest.Spec) { s.Recipient = "https://evil.example/acs" }), 400, auditlog.OutcomeFailed, "recipient"},
		"wrong issuer":     {valid(func(s *samltest.Spec) { s.Issuer = "https://evil.example" }), 400, auditlog.OutcomeFailed, "issuer"},
		"wrong request ID": {valid(func(s *samltest.Spec) { s.InResponseTo = "_" + strings.Repeat("0", 40) }), 400, auditlog.OutcomeFailed, "in-response-to"},
		"unknown person":   {valid(func(s *samltest.Spec) { s.NameID, s.Attributes = "carol@example.com", nil }), 403, auditlog.OutcomeRefused, "not-allowed"},
		"unverifiable role email": {valid(func(s *samltest.Spec) {
			s.NameID, s.Attributes = "carol@example.com", []samltest.Attribute{{Name: "mail", Values: []string{"bob@example.com"}}}
		}), 403, auditlog.OutcomeRefused, "not-allowed"},
		// Signature wrapping: a forged assertion for mallory before the genuine signed one.
		"signature wrapping": {func(t *testing.T, s *Server, clk *testClock) *httptest.ResponseRecorder {
			req, c := startSAML(t, s, "")
			x, err := idp.ResponseXML(samlSpec(req, "alice@example.com", "alice@example.com", clk.Now()))
			if err != nil {
				t.Fatal(err)
			}
			doc := string(x)
			i, j := strings.Index(doc, "<saml:Assertion"), strings.LastIndex(doc, "</saml:Assertion>")+len("</saml:Assertion>")
			genuine := doc[i:j]
			forged := strings.Replace(strings.Replace(genuine, "alice@example.com</saml:NameID>", "mallory@example.com</saml:NameID>", 1), `ID="`, `ID="_f`, 1)
			forged = forged[:strings.Index(forged, "<ds:Signature")] + forged[strings.Index(forged, "</ds:Signature>")+len("</ds:Signature>"):]
			return postACS(t, s, base64.StdEncoding.EncodeToString([]byte(doc[:i]+forged+genuine+doc[j:])), c)
		}, 400, auditlog.OutcomeFailed, "structure"},
		"no binding cookie (IdP-initiated)": {func(t *testing.T, s *Server, clk *testClock) *httptest.ResponseRecorder {
			req, _ := startSAML(t, s, "")
			return postACS(t, s, samlResponse(t, samlSpec(req, "alice@example.com", "alice@example.com", clk.Now())))
		}, 400, auditlog.OutcomeFailed, "no-request"},
		"another browser's cookie": {func(t *testing.T, s *Server, clk *testClock) *httptest.ResponseRecorder {
			req, _ := startSAML(t, s, "")
			_, other := startSAML(t, s, "")
			return postACS(t, s, samlResponse(t, samlSpec(req, "alice@example.com", "alice@example.com", clk.Now())), other)
		}, 400, auditlog.OutcomeFailed, "in-response-to"},
		"sign-in older than 10 minutes": {func(t *testing.T, s *Server, clk *testClock) *httptest.ResponseRecorder {
			req, c := startSAML(t, s, "")
			clk.Add(PendingLoginTTL)
			return postACS(t, s, samlResponse(t, samlSpec(req, "alice@example.com", "alice@example.com", clk.Now())), c)
		}, 400, auditlog.OutcomeFailed, "no-request"},
		"not a form": {func(t *testing.T, s *Server, clk *testClock) *httptest.ResponseRecorder {
			_, c := startSAML(t, s, "")
			req := httptest.NewRequest(http.MethodPost, PathSAMLACS, strings.NewReader(`{"SAMLResponse":"x"}`))
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(c)
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			return rec
		}, 415, auditlog.OutcomeFailed, "bad-form"},
	} {
		t.Run(name, func(t *testing.T) {
			s, logs, clk := samlServer(t, nil)
			rec := tc.do(t, s, clk)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if cookieOf(t, rec, SessionCookie) != nil {
				t.Fatal("a session cookie was set")
			}
			if !strings.Contains(rec.Body.String(), "<h1>") || strings.Contains(rec.Body.String(), "SAMLResponse") {
				t.Fatalf("body %s", rec.Body.String())
			}
			e := lastSAMLEntry(t, s)
			if e.Outcome != tc.outcome || e.Reason != tc.reason || e.AuthMethod != auditlog.AuthNone || e.Status != tc.status {
				t.Fatalf("audit entry %+v, want outcome %s reason %s", e, tc.outcome, tc.reason)
			}
			if tc.outcome == auditlog.OutcomeFailed && !strings.Contains(logs.String(), "reason="+tc.reason) {
				t.Fatalf("log lacks the reason: %s", logs.String())
			}
		})
	}
}

// TestSAMLReplay: the same Response posted twice. The second post finds no pending sign-in (the
// first used it up); a Response replayed into a new sign-in fails InResponseTo; and if a pending
// sign-in did carry the old request ID, the replay cache refuses the assertion's ID.
func TestSAMLReplay(t *testing.T) {
	s, _, clk := samlServer(t, nil)
	req, c := startSAML(t, s, "")
	resp := samlResponse(t, samlSpec(req, "alice@example.com", "alice@example.com", clk.Now()))
	if rec := postACS(t, s, resp, c); rec.Code != http.StatusSeeOther {
		t.Fatalf("first: %d", rec.Code)
	}
	if rec := postACS(t, s, resp, c); rec.Code != http.StatusBadRequest || lastSAMLEntry(t, s).Reason != "no-request" {
		t.Fatalf("same cookie again: %d %+v", rec.Code, lastSAMLEntry(t, s))
	}
	_, c2 := startSAML(t, s, "")
	if rec := postACS(t, s, resp, c2); rec.Code != http.StatusBadRequest || lastSAMLEntry(t, s).Reason != "in-response-to" {
		t.Fatalf("new sign-in: %d %+v", rec.Code, lastSAMLEntry(t, s))
	}
	// A pending sign-in that (impossibly) reuses the first request ID: the replay cache answers.
	_, c3 := startSAML(t, s, "")
	key := hashCookie(c3.Value)
	s.auth.mu.Lock()
	s.auth.saml.pending[key].requestID = req.ID
	s.auth.mu.Unlock()
	if rec := postACS(t, s, resp, c3); rec.Code != http.StatusBadRequest || lastSAMLEntry(t, s).Reason != "replay" {
		t.Fatalf("replay: %d %+v", rec.Code, lastSAMLEntry(t, s))
	}
}

func hashCookie(v string) [32]byte { return sha256.Sum256([]byte(v)) }

// TestSAMLSessionNotOnOrAfter: the IdP's SessionNotOnOrAfter ends the session.
func TestSAMLSessionNotOnOrAfter(t *testing.T) {
	s, _, clk := samlServer(t, nil)
	req, c := startSAML(t, s, "")
	spec := samlSpec(req, "alice@example.com", "alice@example.com", clk.Now())
	spec.SessionNotOnOrAfter = clk.Now().Add(30 * time.Minute)
	rec := postACS(t, s, samlResponse(t, spec), c)
	sc := cookieOf(t, rec, SessionCookie)
	if sc == nil {
		t.Fatalf("no session: %d %s", rec.Code, rec.Body.String())
	}
	me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", sc.Value))
	if me.ExpiresAt != clk.Now().Add(30*time.Minute).UTC().Format(time.RFC3339) {
		t.Fatalf("expires %s", me.ExpiresAt)
	}
	clk.Add(20 * time.Minute)
	if r := withCookie(t, s, "/api/v1/me", sc.Value); r.Code != http.StatusOK {
		t.Fatalf("at 20 minutes: %d", r.Code)
	}
	clk.Add(10 * time.Minute)
	if r := withCookie(t, s, "/api/v1/me", sc.Value); r.Code != http.StatusUnauthorized {
		t.Fatalf("at SessionNotOnOrAfter: %d", r.Code)
	}
}

// TestSAMLNothingSecretLogged: neither the SAMLResponse, its signature, the cookies nor the SP key
// appear in the server log or the audit log.
func TestSAMLNothingSecretLogged(t *testing.T) {
	s, logs, clk := samlServer(t, nil)
	idp, spKeys := samlFixtures(t)
	req, c := startSAML(t, s, "")
	x, err := idp.ResponseXML(samlSpec(req, "alice@example.com", "alice@example.com", clk.Now()))
	if err != nil {
		t.Fatal(err)
	}
	resp := base64.StdEncoding.EncodeToString(x)
	sigValue := string(x[strings.Index(string(x), "<ds:SignatureValue>")+len("<ds:SignatureValue>") : strings.Index(string(x), "</ds:SignatureValue>")])
	rec := postACS(t, s, resp, c)
	sc := cookieOf(t, rec, SessionCookie)
	// And a failed one, with a tampered response.
	_, c2 := startSAML(t, s, "")
	postACS(t, s, base64.StdEncoding.EncodeToString([]byte(strings.Replace(string(x), "Test Person", "Someone Else", 1))), c2)
	keyPEM, _, err := spKeys.PEM()
	if err != nil {
		t.Fatal(err)
	}
	var audit strings.Builder
	for _, e := range entriesOf(t, s.audit) {
		b, _ := json.Marshal(e)
		audit.Write(b)
	}
	for _, where := range []string{logs.String(), audit.String()} {
		for name, secret := range map[string]string{"SAMLResponse": resp[:60], "signature value": sigValue[:40],
			"binding cookie": c.Value, "session cookie": sc.Value, "SP key": string(keyPEM[40:100]), "request ID": req.ID,
			"attribute value": "Test Person"} {
			if strings.Contains(where, secret) {
				t.Errorf("%s appears in a log", name)
			}
		}
	}
}

func TestSAMLMetadataAndMethods(t *testing.T) {
	s, _, _ := samlServer(t, nil)
	rec := get(t, s, PathSAMLMetadata)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/samlmetadata+xml" {
		t.Fatalf("metadata: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	body := rec.Body.String()
	for _, want := range []string{`entityID="` + samlEntity + `"`, `Location="` + samlACS + `"`, `WantAssertionsSigned="true"`} {
		if !strings.Contains(body, want) {
			t.Errorf("metadata lacks %s", want)
		}
	}
	if strings.Contains(body, "PRIVATE KEY") {
		t.Fatal("metadata holds key material")
	}
	if rec := get(t, s, PathSAMLMetadata+"?x=1"); rec.Code != http.StatusBadRequest {
		t.Fatalf("metadata with a query: %d", rec.Code)
	}
	m := decode[AuthMethods](t, get(t, s, PathAuthMethods))
	if len(m.Methods) != 1 || m.Methods[0] != (AuthMethod{Method: "saml", LoginPath: PathSAMLLogin, EntityID: samlEntity, MetadataURL: samlEntity, ACSURL: samlACS}) {
		t.Fatalf("methods %+v", m)
	}
	// With OIDC too: both, OIDC first. Without people sign-in: none.
	both, _, _ := samlServer(t, func(o *Options) { o.OIDC = testOIDC(nil); o.SAML.EntityID = "urn:example:em" })
	m = decode[AuthMethods](t, get(t, both, PathAuthMethods))
	if len(m.Methods) != 2 || m.Methods[0].Method != "oidc" || m.Methods[1].EntityID != "urn:example:em" {
		t.Fatalf("methods %+v", m)
	}
	m = decode[AuthMethods](t, get(t, newServer(t, t.TempDir(), Options{}), PathAuthMethods))
	if len(m.Methods) != 0 {
		t.Fatalf("methods %+v", m)
	}
	// The SAML routes exist only with SAML; the OIDC ones only with OIDC.
	if rec := get(t, s, PathLogin); rec.Code != http.StatusNotFound {
		t.Fatalf("/auth/login without OIDC: %d", rec.Code)
	}
	if rec := get(t, newServer(t, t.TempDir(), Options{OIDC: testOIDC(nil)}), PathSAMLLogin); rec.Code != http.StatusNotFound {
		t.Fatalf("/auth/saml/login without SAML: %d", rec.Code)
	}
	// An unauthenticated API call names the SAML sign-in.
	if rec := get(t, s, "/api/v1/streams"); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), PathSAMLLogin) {
		t.Fatalf("401: %d %s", rec.Code, rec.Body.String())
	}
	// The login start checks its query as /auth/login does.
	for _, q := range []string{"x=1", "next=/a&next=/b", "org=alpha"} {
		if rec := get(t, s, PathSAMLLogin+"?"+q); rec.Code != http.StatusBadRequest {
			t.Errorf("login ?%s: %d", q, rec.Code)
		}
	}
	// An unsafe next is replaced by "/".
	req, c := startSAML(t, s, "next="+url.QueryEscape("//evil.example/"))
	rec = postACS(t, s, samlResponse(t, samlSpec(req, "alice@example.com", "alice@example.com", fixedNow)), c)
	if rec.Header().Get("Location") != "/" {
		t.Fatalf("next: %s", rec.Header().Get("Location"))
	}
}

func TestSAMLConfigErrors(t *testing.T) {
	root := t.TempDir()
	roles := writeRoles(t, samlRoles)
	for name, edit := range map[string]func(*Options){
		"no roles file":      func(o *Options) { o.RolesFile = "" },
		"ACS path":           func(o *Options) { o.SAML.ACSURL = "https://em.example/acs" },
		"ACS http":           func(o *Options) { o.SAML.ACSURL = "http://em.example/auth/saml/acs" },
		"bad metadata":       func(o *Options) { o.SAML.IdPMetadata = []byte("<x/>") },
		"no key":             func(o *Options) { o.SAML.Key = nil },
		"relative entity ID": func(o *Options) { o.SAML.EntityID = "em" },
	} {
		opts := Options{Now: func() time.Time { return fixedNow }, SAML: testSAML(t), RolesFile: roles}
		edit(&opts)
		if _, err := New(root, opts); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestSAMLOrganisations: on a multi-organisation server the session is bound to an organisation
// whose roles file names the person (ADR-0018 §3): the one asked for, or the first.
func TestSAMLOrganisations(t *testing.T) {
	mk := func(id, roles string) OrgOptions {
		f := filepath.Join(t.TempDir(), "roles.json")
		if err := os.WriteFile(f, []byte(roles), 0o600); err != nil {
			t.Fatal(err)
		}
		return OrgOptions{ID: id, Name: strings.ToUpper(id), Store: t.TempDir(), RolesFile: f}
	}
	clk := &testClock{t: fixedNow}
	s, err := NewMulti([]OrgOptions{
		mk("alpha", `{"version":1,"people":[{"subject":"saml:alice@example.com","role":"Owner"}]}`),
		mk("beta", `{"version":1,"people":[{"subject":"saml:alice@example.com","role":"Viewer"},{"subject":"saml:bob@example.com","role":"Viewer"}]}`),
	}, Options{Now: clk.Now, SAML: testSAML(t)})
	if err != nil {
		t.Fatal(err)
	}
	signIn := func(query, who string) *httptest.ResponseRecorder {
		req, c := startSAML(t, s, query)
		return postACS(t, s, samlResponse(t, samlSpec(req, who, who, clk.Now())), c)
	}
	for _, tc := range []struct {
		query, who, org string
	}{{"", "alice@example.com", "alpha"}, {"org=beta", "alice@example.com", "beta"}, {"", "bob@example.com", "beta"}, {"org=alpha", "bob@example.com", ""}, {"org=gamma", "bob@example.com", ""}} {
		rec := signIn(tc.query, tc.who)
		if tc.org == "" {
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s: %d, want 403", tc.query, tc.who, rec.Code)
			}
			continue
		}
		sc := cookieOf(t, rec, SessionCookie)
		if sc == nil {
			t.Fatalf("%s %s: %d %s", tc.query, tc.who, rec.Code, rec.Body.String())
		}
		// The sign-in is recorded in the organisation's own log.
		if e := lastEntry(t, s.byID[tc.org].audit); e.Action != "auth.saml-sign-in" || e.Outcome != auditlog.OutcomeOK {
			t.Errorf("%s %s: entry %+v", tc.query, tc.who, e)
		}
		me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", sc.Value))
		if me.Organisation == nil || me.Organisation.ID != tc.org {
			t.Errorf("%s %s: organisation %+v, want %s", tc.query, tc.who, me.Organisation, tc.org)
		}
	}
	// Refusals go to the server's own log, with their reason.
	if e := lastSAMLEntry(t, s); e.Org != auditlog.ServerOrg || e.Reason != "not-allowed" {
		t.Fatalf("refusal entry %+v", e)
	}
}

// TestSAMLLoginLimits: the binding cookie is per sign-in; too many sign-ins in progress are refused.
func TestSAMLLoginLimits(t *testing.T) {
	s, _, _ := samlServer(t, nil)
	s.auth.mu.Lock()
	for i := 0; i < MaxPendingLogins; i++ {
		var k [32]byte
		k[0], k[1] = byte(i), byte(i>>8)
		s.auth.saml.pending[k] = &samlPending{requestID: "x", next: "/", created: fixedNow}
	}
	s.auth.mu.Unlock()
	if rec := get(t, s, PathSAMLLogin); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("full: %d", rec.Code)
	}
}

// A refused Response's detail reaches the server log bounded and without the message's element
// names (security review, 2026-12-18).
func TestSAMLLogDetailBounded(t *testing.T) {
	s, logs, _ := samlServer(t, nil)
	const marker = "ZqMARKER"
	for _, doc := range []string{
		`<` + marker + strings.Repeat("y", 200<<10) + `></` + marker + `>`,
		`<` + marker + ` a="1" a="2"/>`,
	} {
		_, c := startSAML(t, s, "")
		if rec := postACS(t, s, base64.StdEncoding.EncodeToString([]byte(doc)), c); rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d", rec.Code)
		}
	}
	l := logs.String()
	if strings.Contains(l, marker) || !strings.Contains(l, "sign-in failed") {
		t.Fatalf("log: %.300s", l)
	}
	for _, line := range strings.Split(l, "\n") {
		if len(line) > 1000 {
			t.Fatalf("log line of %d bytes", len(line))
		}
	}
}
