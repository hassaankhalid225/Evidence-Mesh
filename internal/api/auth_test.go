package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc/oidctest"
)

// testClock is a settable clock shared by the server and the fake IdP.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// syncBuffer collects log output from concurrent handlers.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

const testRedirect = "https://em.example/auth/callback"

// oidcServer is a server with OIDC sign-in against a fake IdP; alice@example.com is allowed.
func oidcServer(t *testing.T, root string, edit func(o *Options)) (*Server, *oidctest.IdP, *testClock) {
	t.Helper()
	idp := oidctest.New(t)
	clk := &testClock{t: fixedNow}
	idp.Now = clk.Now
	opts := Options{Now: clk.Now, OIDC: &OIDCOptions{Issuer: idp.Issuer, ClientID: idp.ClientID, ClientSecret: idp.ClientSecret,
		RedirectURL: testRedirect, AllowEmails: []string{"alice@example.com"}}}
	if edit != nil {
		edit(&opts)
	}
	return newServer(t, root, opts), idp, clk
}

// tokenServer is a server with API tokens only, and one valid token named "ci".
func tokenServer(t *testing.T, root string) (*Server, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "tokens.jsonl")
	tok, err := apitoken.Add(file, "ci", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	return newServer(t, root, Options{APITokensFile: file}), tok
}

// addSession creates a session directly and returns its cookie value.
func addSession(t *testing.T, s *Server, sub, email, name string) string {
	t.Helper()
	id, err := oidc.RandomString(32)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := sessionKey(id)
	now := s.opts.Now()
	s.auth.mu.Lock()
	s.auth.sessions[key] = &session{org: s.orgs[0].id, subject: sub, email: email, name: name, created: now, lastSeen: now}
	s.auth.mu.Unlock()
	return id
}

func cookieOf(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// startLogin calls /auth/login and returns the authorization URL and the login cookie.
func startLogin(t *testing.T, s *Server, next string) (string, *http.Cookie) {
	t.Helper()
	target := PathLogin
	if next != "" {
		target += "?next=" + url.QueryEscape(next)
	}
	rec := get(t, s, target)
	if rec.Code != http.StatusFound {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	c := cookieOf(t, rec, loginCookie)
	if c == nil || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge != 600 {
		t.Fatalf("login cookie %+v", c)
	}
	return rec.Header().Get("Location"), c
}

// callback sends the IdP's redirect to /auth/callback with the given cookies.
func callback(t *testing.T, s *Server, back *url.URL, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, PathCallback+"?"+back.RawQuery, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// signIn runs the whole flow and returns the callback response.
func signIn(t *testing.T, s *Server, idp *oidctest.IdP, next string) *httptest.ResponseRecorder {
	t.Helper()
	authURL, lc := startLogin(t, s, next)
	return callback(t, s, idp.Authorize(t, authURL), lc)
}

func withCookie(t *testing.T, s *Server, target, cookie string) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, s, http.MethodGet, target, "Cookie", SessionCookie+"="+cookie)
}

func TestAuthConfigErrors(t *testing.T) {
	root := t.TempDir()
	bad := filepath.Join(root, "bad-tokens")
	if err := os.WriteFile(bad, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := func() *OIDCOptions {
		return &OIDCOptions{Issuer: "https://idp.example", ClientID: "c", ClientSecret: "s", RedirectURL: testRedirect, AllowSubjects: []string{"u"}}
	}
	if _, err := New(root, Options{OIDC: base()}); err != nil {
		t.Fatal(err)
	}
	for name, o := range map[string]Options{
		"no allow rule":       {OIDC: func() *OIDCOptions { o := base(); o.AllowSubjects = nil; return o }()},
		"redirect path":       {OIDC: func() *OIDCOptions { o := base(); o.RedirectURL = "https://em.example/callback"; return o }()},
		"redirect http":       {OIDC: func() *OIDCOptions { o := base(); o.RedirectURL = "http://em.example/auth/callback"; return o }()},
		"bad email rule":      {OIDC: func() *OIDCOptions { o := base(); o.AllowEmails = []string{"alice"}; return o }()},
		"email rule no local": {OIDC: func() *OIDCOptions { o := base(); o.AllowEmails = []string{"@example.com"}; return o }()},
		"bad domain rule":     {OIDC: func() *OIDCOptions { o := base(); o.AllowDomains = []string{"@example.com"}; return o }()},
		"empty subject rule":  {OIDC: func() *OIDCOptions { o := base(); o.AllowSubjects = []string{""}; return o }()},
		"saml: subject rule":  {OIDC: func() *OIDCOptions { o := base(); o.AllowSubjects = []string{"saml:alice@example.com"}; return o }()},
		"http issuer":         {OIDC: func() *OIDCOptions { o := base(); o.Issuer = "http://idp.example"; return o }()},
		"no client secret":    {OIDC: func() *OIDCOptions { o := base(); o.ClientSecret = ""; return o }()},
		"malformed tokens":    {APITokensFile: bad},
		"missing tokens":      {APITokensFile: filepath.Join(root, "missing")},
	} {
		if _, err := New(root, o); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Without OIDC there are no /auth routes and DiscoverOIDC is a no-op.
	s, _ := tokenServer(t, root)
	if !s.AuthEnabled() || s.DiscoverOIDC(context.Background()) != nil {
		t.Fatal("token server")
	}
	if rec := get(t, s, PathLogin); rec.Code != http.StatusNotFound {
		t.Fatalf("login without OIDC: %d", rec.Code)
	}
	if newServer(t, root, Options{}).AuthEnabled() {
		t.Fatal("auth enabled with no method")
	}
}

// TestLoginFlowBrowser drives the flow like a browser: a cookie jar, redirects followed, the
// server on TLS (Secure cookies are only sent over https), ending in GET /api/v1/me.
func TestLoginFlowBrowser(t *testing.T) {
	var h http.Handler
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	srv.StartTLS()
	defer srv.Close()
	idp := oidctest.New(t)
	idp.Alg = "ES256"
	logs := &syncBuffer{}
	s, err := New(t.TempDir(), Options{Logger: slog.New(slog.NewTextHandler(logs, nil)), AllowedHosts: []string{srv.Listener.Addr().String()},
		OIDC: &OIDCOptions{Issuer: idp.Issuer, ClientID: idp.ClientID, ClientSecret: idp.ClientSecret,
			RedirectURL: srv.URL + PathCallback, AllowDomains: []string{"EXAMPLE.com"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DiscoverOIDC(context.Background()); err != nil {
		t.Fatal(err)
	}
	h = s.Handler()
	client := srv.Client()
	client.Jar, _ = cookiejar.New(nil)

	// Unauthenticated: 401 with WWW-Authenticate.
	resp, err := client.Get(srv.URL + "/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != "Bearer" {
		t.Fatalf("before sign-in: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	// Sign in; the callback redirects to next, which is /api/v1/me.
	resp, err = client.Get(srv.URL + PathLogin + "?next=" + url.QueryEscape("/api/v1/me"))
	if err != nil {
		t.Fatal(err)
	}
	var me MeResponse
	err = json.NewDecoder(resp.Body).Decode(&me)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/api/v1/me" {
		t.Fatalf("after sign-in: %d %s %v", resp.StatusCode, resp.Request.URL, err)
	}
	if me.Method != "session" || me.Subject != "user-1" || me.Email != "alice@example.com" || me.Name != "Alice" || me.ExpiresAt == "" ||
		me.Role != "" || !reflect.DeepEqual(me.Permissions, []string{"read", "feed:read"}) {
		t.Fatalf("me %+v", me)
	}
	// The browser holds the opaque session cookie only: no token in any cookie.
	u, _ := url.Parse(srv.URL)
	cookies := client.Jar.Cookies(u)
	if len(cookies) != 1 || cookies[0].Name != SessionCookie || len(cookies[0].Value) != 43 {
		t.Fatalf("cookies %v", cookies)
	}
	// Sign out with the right Origin; the session is gone.
	req, _ := http.NewRequest(http.MethodPost, srv.URL+PathLogout, nil)
	req.Header.Set("Origin", srv.URL)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout: %d", resp.StatusCode)
	}
	resp, err = client.Get(srv.URL + "/api/v1/streams")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("after logout: %d", resp.StatusCode)
	}
	l := logs.String()
	for _, want := range []string{"sign-in succeeded", "rule=domain", "signed out"} {
		if !strings.Contains(l, want) {
			t.Errorf("log lacks %q:\n%s", want, l)
		}
	}
	if strings.Contains(l, idp.ClientSecret) || strings.Contains(l, cookies[0].Value) {
		t.Fatal("secret or cookie value in the log")
	}
}

func TestLoginFlowDetails(t *testing.T) {
	logs := &syncBuffer{}
	s, idp, clk := oidcServer(t, t.TempDir(), func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(logs, nil)) })
	authURL, lc := startLogin(t, s, "/runs?stream=a")
	au, _ := url.Parse(authURL)
	q := au.Query()
	if q.Get("code_challenge_method") != "S256" || len(q.Get("state")) != 43 || len(q.Get("nonce")) != 43 || q.Get("redirect_uri") != testRedirect {
		t.Fatalf("authorization request %s", authURL)
	}
	back := idp.Authorize(t, authURL)
	rec := callback(t, s, back, lc)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/runs?stream=a" {
		t.Fatalf("callback: %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	sc := cookieOf(t, rec, SessionCookie)
	if sc == nil || !sc.Secure || !sc.HttpOnly || sc.SameSite != http.SameSiteLaxMode || sc.Path != "/" || sc.Domain != "" || sc.MaxAge != 12*3600 {
		t.Fatalf("session cookie %+v", sc)
	}
	if c := cookieOf(t, rec, loginCookie); c == nil || c.MaxAge >= 0 {
		t.Fatalf("login cookie not cleared: %+v", c)
	}
	me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", sc.Value))
	if me.Method != "session" || me.ExpiresAt != clk.Now().Add(time.Hour).UTC().Format(time.RFC3339) {
		t.Fatalf("me %+v", me)
	}
	// The same state cannot be used twice, even with the right cookie.
	if rec := callback(t, s, back, lc); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Sign-in failed") {
		t.Fatalf("reused state: %d", rec.Code)
	}
	// Signing in again in the same browser ends the earlier session (no fixation of an old ID).
	authURL, lc = startLogin(t, s, "")
	req := httptest.NewRequest(http.MethodGet, PathCallback+"?"+idp.Authorize(t, authURL).RawQuery, nil)
	req.AddCookie(lc)
	req.AddCookie(sc)
	rec2 := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec2, req)
	if rec2.Code != http.StatusSeeOther || rec2.Header().Get("Location") != "/" {
		t.Fatalf("second sign-in: %d", rec2.Code)
	}
	if withCookie(t, s, "/api/v1/me", sc.Value).Code != http.StatusUnauthorized {
		t.Fatal("old session still valid after a new sign-in")
	}
	if nc := cookieOf(t, rec2, SessionCookie); nc == nil || nc.Value == sc.Value {
		t.Fatal("session ID not renewed")
	}
	// Nothing secret reaches the log.
	l := logs.String()
	for _, secret := range []string{idp.ClientSecret, back.Query().Get("code"), back.Query().Get("state"), sc.Value, lc.Value, q.Get("nonce")} {
		if strings.Contains(l, secret) {
			t.Fatalf("log contains a secret %q:\n%s", secret, l)
		}
	}
	if !strings.Contains(l, "sign-in succeeded") || !strings.Contains(l, "rule=email") || !strings.Contains(l, "unknown or already used state") {
		t.Fatalf("audit log:\n%s", l)
	}
}

func TestCallbackStateErrors(t *testing.T) {
	s, idp, clk := oidcServer(t, t.TempDir(), nil)
	other, _ := oidc.RandomString(32)
	for name, run := range map[string]func() *httptest.ResponseRecorder{
		"wrong state": func() *httptest.ResponseRecorder {
			authURL, lc := startLogin(t, s, "")
			back := idp.Authorize(t, authURL)
			q := back.Query()
			q.Set("state", other)
			back.RawQuery = q.Encode()
			return callback(t, s, back, lc)
		},
		"expired state": func() *httptest.ResponseRecorder {
			authURL, lc := startLogin(t, s, "")
			back := idp.Authorize(t, authURL)
			clk.Add(PendingLoginTTL)
			return callback(t, s, back, lc)
		},
		"no login cookie": func() *httptest.ResponseRecorder {
			authURL, _ := startLogin(t, s, "")
			return callback(t, s, idp.Authorize(t, authURL))
		},
		"another browser's login cookie": func() *httptest.ResponseRecorder {
			authURL, _ := startLogin(t, s, "")
			_, lc2 := startLogin(t, s, "")
			return callback(t, s, idp.Authorize(t, authURL), lc2)
		},
		"iss mismatch (mix-up)": func() *httptest.ResponseRecorder {
			authURL, lc := startLogin(t, s, "")
			back := idp.Authorize(t, authURL)
			q := back.Query()
			q.Set("iss", "https://evil.example")
			back.RawQuery = q.Encode()
			return callback(t, s, back, lc)
		},
		"error from IdP": func() *httptest.ResponseRecorder {
			authURL, lc := startLogin(t, s, "")
			back := idp.Authorize(t, authURL)
			q := back.Query()
			q.Del("code")
			q.Set("error", "access_denied\n<script>")
			back.RawQuery = q.Encode()
			return callback(t, s, back, lc)
		},
		"no code": func() *httptest.ResponseRecorder {
			authURL, lc := startLogin(t, s, "")
			back := idp.Authorize(t, authURL)
			q := back.Query()
			q.Del("code")
			back.RawQuery = q.Encode()
			return callback(t, s, back, lc)
		},
		"repeated state": func() *httptest.ResponseRecorder {
			authURL, lc := startLogin(t, s, "")
			back := idp.Authorize(t, authURL)
			back.RawQuery += "&state=x"
			return callback(t, s, back, lc)
		},
		"malformed query": func() *httptest.ResponseRecorder {
			return callback(t, s, &url.URL{RawQuery: "state=%zz"})
		},
		"forged code": func() *httptest.ResponseRecorder {
			authURL, lc := startLogin(t, s, "")
			back := idp.Authorize(t, authURL)
			q := back.Query()
			q.Set("code", "forged")
			back.RawQuery = q.Encode()
			return callback(t, s, back, lc)
		},
	} {
		rec := run()
		if rec.Code < 400 || cookieOf(t, rec, SessionCookie) != nil || !strings.Contains(rec.Body.String(), "Sign-in failed") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "script") {
			t.Errorf("%s: input reflected", name)
		}
	}
}

func TestCallbackIDTokenErrors(t *testing.T) {
	cases := map[string]func(header, claims map[string]any){
		"nonce mismatch":                func(_, c map[string]any) { c["nonce"] = "other" },
		"wrong iss":                     func(_, c map[string]any) { c["iss"] = "https://evil.example" },
		"wrong aud":                     func(_, c map[string]any) { c["aud"] = "another-client" },
		"expired":                       func(_, c map[string]any) { c["exp"] = fixedNow.Add(-3 * time.Minute).Unix() },
		"alg none":                      func(h, _ map[string]any) { h["alg"] = "none"; delete(h, "kid") },
		"HS256 with the RSA public key": func(h, _ map[string]any) { h["alg"] = "HS256" },
		"unknown kid":                   func(h, _ map[string]any) { h["kid"] = "not-in-jwks" },
	}
	for name, edit := range cases {
		s, idp, _ := oidcServer(t, t.TempDir(), nil)
		idp.Set(func(p *oidctest.IdP) { p.Token = edit })
		rec := signIn(t, s, idp, "")
		if rec.Code != http.StatusBadRequest || cookieOf(t, rec, SessionCookie) != nil {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	// A failing token endpoint gives 502.
	s, idp, _ := oidcServer(t, t.TempDir(), nil)
	idp.Set(func(p *oidctest.IdP) { p.TokenStatus = http.StatusInternalServerError })
	if rec := signIn(t, s, idp, ""); rec.Code != http.StatusBadGateway {
		t.Fatalf("token endpoint failure: %d", rec.Code)
	}
}

func TestAllowList(t *testing.T) {
	for name, c := range map[string]struct {
		allow func(o *OIDCOptions)
		user  map[string]any
		ok    bool
	}{
		"email, other case": {func(o *OIDCOptions) {}, map[string]any{"sub": "u", "email": "Alice@Example.COM", "email_verified": true}, true},
		"email unverified":  {func(o *OIDCOptions) {}, map[string]any{"sub": "u", "email": "alice@example.com", "email_verified": false}, false},
		"email_verified as string": {func(o *OIDCOptions) {},
			map[string]any{"sub": "u", "email": "alice@example.com", "email_verified": "true"}, false},
		"not on the list": {func(o *OIDCOptions) {}, map[string]any{"sub": "u", "email": "mallory@example.com", "email_verified": true}, false},
		"no email":        {func(o *OIDCOptions) {}, map[string]any{"sub": "u"}, false},
		"Kelvin sign look-alike": {func(o *OIDCOptions) { o.AllowEmails = []string{"kate@example.com"} },
			map[string]any{"sub": "u", "email": "\u212Aate@example.com", "email_verified": true}, false},
		"domain": {func(o *OIDCOptions) { o.AllowEmails = nil; o.AllowDomains = []string{"example.com"} },
			map[string]any{"sub": "u", "email": "bob@EXAMPLE.com", "email_verified": true}, true},
		"domain, subdomain is not the domain": {func(o *OIDCOptions) { o.AllowEmails = nil; o.AllowDomains = []string{"example.com"} },
			map[string]any{"sub": "u", "email": "bob@evil.example.com", "email_verified": true}, false},
		"domain unverified": {func(o *OIDCOptions) { o.AllowEmails = nil; o.AllowDomains = []string{"example.com"} },
			map[string]any{"sub": "u", "email": "bob@example.com"}, false},
		"subject, no email needed": {func(o *OIDCOptions) { o.AllowEmails = nil; o.AllowSubjects = []string{"0f1e2d"} },
			map[string]any{"sub": "0f1e2d"}, true},
		"subject is exact": {func(o *OIDCOptions) { o.AllowEmails = nil; o.AllowSubjects = []string{"0f1e2d"} },
			map[string]any{"sub": "0F1E2D"}, false},
	} {
		logs := &syncBuffer{}
		s, idp, _ := oidcServer(t, t.TempDir(), func(o *Options) {
			c.allow(o.OIDC)
			o.Logger = slog.New(slog.NewTextHandler(logs, nil))
		})
		idp.Set(func(p *oidctest.IdP) { p.User = c.user })
		rec := signIn(t, s, idp, "")
		switch {
		case c.ok && rec.Code != http.StatusSeeOther:
			t.Errorf("%s: refused: %d", name, rec.Code)
		case !c.ok && (rec.Code != http.StatusForbidden || cookieOf(t, rec, SessionCookie) != nil):
			t.Errorf("%s: %d", name, rec.Code)
		case !c.ok:
			body := rec.Body.String()
			if !strings.Contains(body, "Not allowed") || strings.Contains(body, "allow-list") || strings.Contains(body, "verified") ||
				rec.Header().Get("Content-Type") != mediaHTML || rec.Header().Get(headerContentSecurityPolicy) != cspReport {
				t.Errorf("%s: page reveals details or lacks headers: %s", name, body)
			}
			if !strings.Contains(logs.String(), "sign-in refused") {
				t.Errorf("%s: refusal not logged", name)
			}
		}
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"":                                    "/",
		"/":                                   "/",
		"/runs?stream=a#x":                    "/runs?stream=a#x",
		"/%2F%2Fevil.example":                 "/%2F%2Fevil.example", // a path segment, not a host
		"//evil.example":                      "/",
		"///evil.example":                     "/",
		"/\\evil.example":                     "/",
		"\\\\evil.example":                    "/",
		"https://evil.example/":               "/",
		"javascript:alert(1)":                 "/",
		"evil.example":                        "/",
		"/\t/evil.example":                    "/",
		"/\n/evil.example":                    "/",
		"/x\x7f":                              "/",
		"/%zz":                                "/",
		"/" + strings.Repeat("a", maxNextLen): "/",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
	// End to end: an open-redirect attempt ends on "/".
	s, idp, _ := oidcServer(t, t.TempDir(), nil)
	if rec := signIn(t, s, idp, "//evil.example/phish"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("open redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	for _, target := range []string{PathLogin + "?next=/a&next=/b", PathLogin + "?x=1", PathLogin + "?next=%zz"} {
		problem(t, get(t, s, target), http.StatusBadRequest, ProblemBadRequest)
	}
}

func TestLogout(t *testing.T) {
	logs := &syncBuffer{}
	s, _, _ := oidcServer(t, t.TempDir(), func(o *Options) {
		o.AllowedHosts = []string{"127.0.0.1:8080", "em.internal:8443"}
		o.Logger = slog.New(slog.NewTextHandler(logs, nil))
	})
	cookie := addSession(t, s, "user-1", "alice@example.com", "Alice")
	post := func(origin string) *httptest.ResponseRecorder {
		h := []string{"Host", "127.0.0.1:8080", "Cookie", SessionCookie + "=" + cookie}
		if origin != "" {
			h = append(h, "Origin", origin)
		}
		return do(t, s, http.MethodPost, PathLogout, h...)
	}
	for _, origin := range []string{"", "null", "https://evil.example", "https://em.example.evil", "http://em.example", "https://em.example:8443", "%zz"} {
		problem(t, post(origin), http.StatusForbidden, ProblemOriginNotAllowed)
	}
	me := func() *httptest.ResponseRecorder {
		return do(t, s, http.MethodGet, "/api/v1/me", "Host", "127.0.0.1:8080", "Cookie", SessionCookie+"="+cookie)
	}
	if me().Code != http.StatusOK {
		t.Fatal("refused logout ended the session")
	}
	problem(t, do(t, s, http.MethodGet, PathLogout, "Host", "127.0.0.1:8080"), http.StatusMethodNotAllowed, ProblemMethodNotAllowed)
	// Allowed: the redirect URL's origin (default port implied), and the allowed Hosts.
	for _, origin := range []string{"https://em.example", "https://EM.example:443", "http://127.0.0.1:8080", "https://em.internal:8443"} {
		if rec := post(origin); rec.Code != http.StatusNoContent {
			t.Fatalf("origin %s: %d", origin, rec.Code)
		}
	}
	rec := me()
	problem(t, rec, http.StatusUnauthorized, ProblemUnauthenticated)
	if c := cookieOf(t, rec, SessionCookie); c == nil || c.MaxAge >= 0 {
		t.Fatal("stale cookie not cleared")
	}
	if !strings.Contains(logs.String(), "signed out") || !strings.Contains(logs.String(), "sign-out refused") {
		t.Fatalf("audit log:\n%s", logs.String())
	}
	// Non-loopback allowed hosts do not get an http origin.
	if s.auth.origins["http://em.internal:8443"] {
		t.Fatal("http origin allowed for a non-loopback host")
	}
}

func TestSessionExpiry(t *testing.T) {
	s, _, clk := oidcServer(t, t.TempDir(), nil)
	// Idle: an hour without a request ends the session.
	idle := addSession(t, s, "u", "", "")
	clk.Add(59 * time.Minute)
	if withCookie(t, s, "/api/v1/streams", idle).Code != http.StatusOK {
		t.Fatal("session ended before the idle timeout")
	}
	clk.Add(SessionIdleTimeout)
	problem(t, withCookie(t, s, "/api/v1/streams", idle), http.StatusUnauthorized, ProblemUnauthenticated)
	// Absolute: activity every 50 minutes keeps it alive until 12 hours after sign-in.
	abs := addSession(t, s, "u", "", "")
	start := clk.Now()
	for clk.Now().Sub(start) < SessionAbsoluteTimeout-50*time.Minute {
		clk.Add(50 * time.Minute)
		rec := withCookie(t, s, "/api/v1/me", abs)
		if rec.Code != http.StatusOK {
			t.Fatalf("active session ended after %s", clk.Now().Sub(start))
		}
		me := decode[MeResponse](t, rec)
		want := clk.Now().Add(SessionIdleTimeout)
		if lim := start.Add(SessionAbsoluteTimeout); lim.Before(want) {
			want = lim
		}
		if me.ExpiresAt != want.UTC().Format(time.RFC3339) {
			t.Fatalf("expiresAt %s, want %s", me.ExpiresAt, want.UTC().Format(time.RFC3339))
		}
	}
	clk.Add(start.Add(SessionAbsoluteTimeout).Sub(clk.Now()))
	problem(t, withCookie(t, s, "/api/v1/me", abs), http.StatusUnauthorized, ProblemUnauthenticated)
	// Malformed and unknown cookies.
	for _, v := range []string{"x", strings.Repeat("A", 43), "!!"} {
		problem(t, withCookie(t, s, "/api/v1/me", v), http.StatusUnauthorized, ProblemUnauthenticated)
	}
}

func TestBearerTokens(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tokens.jsonl")
	tok, err := apitoken.Add(file, "ci", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	other, err := apitoken.Add(file, "backup", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	expired, err := apitoken.AddExpiring(file, "old", time.Now().Add(-48*time.Hour), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	ts := newTestStore(t)
	// Both methods on one server.
	s, _, _ := oidcServer(t, ts.root, func(o *Options) {
		o.APITokensFile = file
		o.Logger = slog.New(slog.NewTextHandler(logs, nil))
	})
	bearer := func(target, value string) *httptest.ResponseRecorder {
		return do(t, s, http.MethodGet, target, "Authorization", value)
	}
	me := decode[MeResponse](t, bearer("/api/v1/me", "Bearer "+tok))
	if !reflect.DeepEqual(me, MeResponse{Method: "token", Subject: "token:ci", TokenName: "ci", Scopes: []string{"read"}, Permissions: []string{"read", "feed:read"}}) {
		t.Fatalf("me %+v", me)
	}
	if rec := bearer("/api/v1/streams", "bearer "+tok); rec.Code != http.StatusOK {
		t.Fatalf("lower-case scheme: %d", rec.Code)
	}
	unknown, _ := apitoken.Generate()
	cookie := addSession(t, s, "u", "", "")
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"unknown":        bearer("/api/v1/streams", "Bearer "+unknown),
		"expired":        bearer("/api/v1/streams", "Bearer "+expired),
		"malformed":      bearer("/api/v1/streams", "Bearer abc"),
		"no token":       bearer("/api/v1/streams", "Bearer"),
		"basic":          bearer("/api/v1/streams", "Basic "+tok),
		"bad token wins": do(t, s, http.MethodGet, "/api/v1/streams", "Authorization", "Bearer "+unknown, "Cookie", SessionCookie+"="+cookie),
	} {
		problem(t, rec, http.StatusUnauthorized, ProblemUnauthenticated)
		if rec.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%s: WWW-Authenticate %q", name, rec.Header().Get("WWW-Authenticate"))
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/streams", nil)
	req.Header.Add("Authorization", "Bearer "+tok)
	req.Header.Add("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	problem(t, rec, http.StatusUnauthorized, ProblemUnauthenticated)
	// Revocation takes effect without a restart; other tokens keep working.
	if err := apitoken.Remove(file, "ci"); err != nil {
		t.Fatal(err)
	}
	problem(t, bearer("/api/v1/streams", "Bearer "+tok), http.StatusUnauthorized, ProblemUnauthenticated)
	if rec := bearer("/api/v1/streams", "Bearer "+other); rec.Code != http.StatusOK {
		t.Fatalf("remaining token: %d", rec.Code)
	}
	// A corrupted token file refuses every token.
	if err := os.WriteFile(file, []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	problem(t, bearer("/api/v1/streams", "Bearer "+other), http.StatusUnauthorized, ProblemUnauthenticated)
	l := logs.String()
	if !strings.Contains(l, "api token used") || !strings.Contains(l, "token=ci") || !strings.Contains(l, "reason=\"unknown token\"") || !strings.Contains(l, "reason=\"expired token\"") ||
		!strings.Contains(l, "token file unavailable") {
		t.Fatalf("audit log:\n%s", l)
	}
	if strings.Contains(l, tok) || strings.Contains(l, other) || strings.Contains(l, unknown) || strings.Contains(l, expired) {
		t.Fatal("token value in the log")
	}
	// A server with OIDC only refuses bearer tokens.
	oidcOnly, _, _ := oidcServer(t, ts.root, nil)
	problem(t, do(t, oidcOnly, http.MethodGet, "/api/v1/streams", "Authorization", "Bearer "+other), http.StatusUnauthorized, ProblemUnauthenticated)
}

func TestPublicAndProtectedRoutes(t *testing.T) {
	ts := newTestStore(t)
	s, tok := tokenServer(t, ts.root)
	for _, p := range []string{"/api/v1/health", "/api/v1/openapi.yaml"} {
		if rec := get(t, s, p); rec.Code != http.StatusOK {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	// The drift feed is not public, and neither are unknown routes (no route enumeration).
	for _, p := range []string{"/api/v1/feed.atom", "/api/v1/feed.json", "/api/v1/feed.rss", "/api/v1/me", "/api/v1/nope", "/", "/index.html"} {
		problem(t, get(t, s, p), http.StatusUnauthorized, ProblemUnauthenticated)
	}
	problem(t, do(t, s, http.MethodPost, "/api/v1/runs"), http.StatusUnauthorized, ProblemUnauthenticated)
	if rec := do(t, s, http.MethodGet, "/api/v1/feed.atom", "Authorization", "Bearer "+tok); rec.Code != http.StatusOK {
		t.Fatalf("feed with token: %d", rec.Code)
	}
	problem(t, do(t, s, http.MethodGet, "/api/v1/nope", "Authorization", "Bearer "+tok), http.StatusNotFound, ProblemNotFound)
	problem(t, do(t, s, http.MethodPost, "/api/v1/runs", "Authorization", "Bearer "+tok), http.StatusMethodNotAllowed, ProblemMethodNotAllowed)
	// The Host check still comes first.
	hs := newServer(t, ts.root, Options{APITokensFile: s.orgs[0].creds.tokens.Path(), AllowedHosts: []string{"127.0.0.1:8080"}})
	problem(t, do(t, hs, http.MethodGet, "/api/v1/streams", "Host", "evil.example"), http.StatusForbidden, ProblemHostNotAllowed)
	// No auth configured: /me says so.
	if me := decode[MeResponse](t, get(t, newServer(t, ts.root, Options{}), "/api/v1/me")); !reflect.DeepEqual(me, MeResponse{Method: "none", Permissions: []string{"read", "feed:read"}}) {
		t.Fatalf("me %+v", me)
	}
}

func TestPendingLoginLimit(t *testing.T) {
	logs := &syncBuffer{}
	s, idp, clk := oidcServer(t, t.TempDir(), func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(logs, nil)) })
	// From many addresses (one address is stopped long before, see TestLoginStartLimits).
	for i := 0; i < MaxPendingLogins; i++ {
		from := fmt.Sprintf("198.51.%d.%d:1234", i/LoginBurst/250, i/LoginBurst%250)
		if rec := getFrom(t, s, PathLogin, from); rec.Code != http.StatusFound {
			t.Fatalf("login %d: %d", i, rec.Code)
		}
	}
	problem(t, get(t, s, PathLogin), http.StatusServiceUnavailable, ProblemBusy)
	if !strings.Contains(logs.String(), "too many sign-ins") {
		t.Fatal("not logged")
	}
	// Expired ones are purged when the limit is reached.
	clk.Add(PendingLoginTTL)
	if rec := signIn(t, s, idp, ""); rec.Code != http.StatusSeeOther {
		t.Fatalf("after expiry: %d", rec.Code)
	}
	s.auth.mu.Lock()
	n := len(s.auth.pending)
	s.auth.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d pending logins left", n)
	}
}

func TestSessionLimit(t *testing.T) {
	s, idp, clk := oidcServer(t, t.TempDir(), nil)
	for i := 0; i < MaxSessions; i++ {
		addSession(t, s, "u", "", "")
	}
	if rec := signIn(t, s, idp, ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("over the limit: %d", rec.Code)
	}
	clk.Add(SessionIdleTimeout)
	if rec := signIn(t, s, idp, ""); rec.Code != http.StatusSeeOther {
		t.Fatalf("after expiry: %d", rec.Code)
	}
}

func TestIdPUnavailable(t *testing.T) {
	logs := &syncBuffer{}
	s, idp, _ := oidcServer(t, t.TempDir(), func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(logs, nil)) })
	idp.Server.Close()
	if err := s.DiscoverOIDC(context.Background()); err == nil {
		t.Fatal("discovery of a closed IdP succeeded")
	}
	problem(t, get(t, s, PathLogin), http.StatusServiceUnavailable, ProblemIdPUnavailable)
	if !strings.Contains(logs.String(), "discovery failed") {
		t.Fatal("not logged")
	}
}

func TestNormOriginAndSanitize(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"HTTPS", "EM.example"}:     "https://em.example:443",
		{"http", "127.0.0.1"}:       "http://127.0.0.1:80",
		{"http", "[::1]:8080"}:      "http://[::1]:8080",
		{"https", "em.example:443"}: "https://em.example:443",
	} {
		if got := normOrigin(in[0], in[1]); got != want {
			t.Errorf("normOrigin(%v) = %s, want %s", in, got, want)
		}
	}
	if got := sanitize("a\nb\u00e9" + strings.Repeat("x", 100)); got != "a?b?"+strings.Repeat("x", 59) {
		t.Errorf("sanitize = %q", got)
	}
}

// An OIDC subject that starts with "saml:" is refused, so it can never match a roles-file or
// grant entry meant for a SAML NameID (security review, 2026-12-18; ADR-0025 §5). Bare OIDC
// subjects are unchanged.
func TestOIDCSubjectSAMLPrefixRefused(t *testing.T) {
	logs := &syncBuffer{}
	s, idp, _ := oidcServer(t, t.TempDir(), func(o *Options) {
		o.OIDC.AllowDomains = []string{"example.com"}
		o.RolesFile = writeRoles(t, `{"version":1,"people":[{"subject":"saml:alice@example.com","role":"Owner"}]}`)
		o.Logger = slog.New(slog.NewTextHandler(logs, nil))
	})
	idp.User = map[string]any{"sub": "saml:alice@example.com", "email": "mallory@example.com", "email_verified": true}
	rec := signIn(t, s, idp, "")
	if rec.Code != http.StatusForbidden || len(rec.Result().Cookies()) == 0 || rec.Result().Cookies()[0].Name != loginCookie {
		t.Fatalf("status %d", rec.Code)
	}
	if e := lastEntry(t, s.audit); e.Action != "auth.sign-in" || e.Outcome != auditlog.OutcomeRefused || e.Subject != "saml:alice@example.com" {
		t.Fatalf("audit %+v", e)
	}
	if !strings.Contains(logs.String(), "names SAML sign-ins") {
		t.Fatal("not logged")
	}
	// A bare subject still signs in.
	idp.User = map[string]any{"sub": "user-1", "email": "alice@example.com", "email_verified": true}
	if rec := signIn(t, s, idp, ""); rec.Code != http.StatusSeeOther {
		t.Fatalf("bare subject: %d", rec.Code)
	}
}
