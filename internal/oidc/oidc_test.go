package oidc_test

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/oidc"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc/oidctest"
)

var t0 = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

// clock is a settable test clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func setup(t *testing.T) (*oidctest.IdP, *oidc.Provider, *clock) {
	t.Helper()
	idp := oidctest.New(t)
	clk := &clock{t: t0}
	idp.Now = clk.Now
	p, err := oidc.New(oidc.Config{Issuer: idp.Issuer, ClientID: idp.ClientID, ClientSecret: idp.ClientSecret,
		RedirectURL: "http://127.0.0.1:8080/auth/callback", Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	return idp, p, clk
}

func claims(idp *oidctest.IdP, now time.Time, nonce string) map[string]any {
	return map[string]any{"iss": idp.Issuer, "sub": "user-1", "aud": idp.ClientID, "iat": now.Unix(),
		"exp": now.Add(5 * time.Minute).Unix(), "nonce": nonce, "email": "alice@example.com", "email_verified": true}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func TestNewRejectsBadConfig(t *testing.T) {
	good := oidc.Config{Issuer: "https://idp.example", ClientID: "c", ClientSecret: "s", RedirectURL: "https://em.example/auth/callback"}
	if _, err := oidc.New(good); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(c *oidc.Config){
		"no issuer":         func(c *oidc.Config) { c.Issuer = "" },
		"http issuer":       func(c *oidc.Config) { c.Issuer = "http://idp.example" },
		"issuer query":      func(c *oidc.Config) { c.Issuer = "https://idp.example/?x=1" },
		"no client":         func(c *oidc.Config) { c.ClientID = "" },
		"no secret":         func(c *oidc.Config) { c.ClientSecret = "" },
		"http redirect":     func(c *oidc.Config) { c.RedirectURL = "http://em.example/auth/callback" },
		"redirect fragment": func(c *oidc.Config) { c.RedirectURL = "https://em.example/auth/callback#x" },
	} {
		c := good
		edit(&c)
		if _, err := oidc.New(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCheckURL(t *testing.T) {
	for _, ok := range []string{"https://idp.example/x", "http://127.0.0.1:9/x", "http://localhost/x", "http://[::1]:8080/"} {
		if _, err := oidc.CheckURL(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "idp.example", "/relative", "http://idp.example/", "ftp://idp.example/", "https://u:p@idp.example/",
		"mailto:x@idp.example", "http://127.0.0.1.evil.example/", "%zz"} {
		if _, err := oidc.CheckURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPKCEKnownAnswer(t *testing.T) {
	// RFC 7636 Appendix B.
	if got := oidc.S256("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatalf("S256 = %s", got)
	}
	v, c, err := oidc.PKCE()
	if err != nil || len(v) != 43 || c != oidc.S256(v) {
		t.Fatalf("PKCE: %q %q %v", v, c, err)
	}
}

func TestDiscoveryChecks(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		edit func(doc map[string]any)
		want string
	}{
		"issuer mismatch":     {func(d map[string]any) { d["issuer"] = d["issuer"].(string) + "/" }, "does not equal"},
		"http token endpoint": {func(d map[string]any) { d["token_endpoint"] = "http://idp.example/token" }, "token_endpoint"},
		"missing jwks":        {func(d map[string]any) { delete(d, "jwks_uri") }, "jwks_uri"},
		"HS256 only":          {func(d map[string]any) { d["id_token_signing_alg_values_supported"] = []string{"HS256"} }, "RS256 and ES256"},
		"no client_secret_basic": {func(d map[string]any) {
			d["token_endpoint_auth_methods_supported"] = []string{"private_key_jwt"}
		}, "client_secret_basic"},
		"no S256": {func(d map[string]any) { d["code_challenge_methods_supported"] = []string{"plain"} }, "S256"},
	} {
		idp, p, _ := setup(t)
		idp.Set(func(p *oidctest.IdP) { p.Discovery = c.edit })
		if _, err := p.Discover(ctx); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Optional lists may be absent.
	idp, p, _ := setup(t)
	idp.Set(func(p *oidctest.IdP) {
		p.Discovery = func(d map[string]any) {
			delete(d, "code_challenge_methods_supported")
			delete(d, "token_endpoint_auth_methods_supported")
			delete(d, "id_token_signing_alg_values_supported")
		}
	})
	if _, err := p.Discover(ctx); err != nil {
		t.Fatal(err)
	}
	if p.Issuer() != idp.Issuer {
		t.Fatal("issuer")
	}
}

func TestDiscoveryTransport(t *testing.T) {
	ctx := context.Background()
	serve := func(h http.HandlerFunc) string {
		s := httptest.NewServer(h)
		t.Cleanup(s.Close)
		return s.URL
	}
	newP := func(issuer string, clk *clock) *oidc.Provider {
		p, err := oidc.New(oidc.Config{Issuer: issuer, ClientID: "c", ClientSecret: "s", RedirectURL: "http://127.0.0.1/auth/callback", Now: clk.Now})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	other := serve(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	var hits int
	var mu sync.Mutex
	cases := map[string]http.HandlerFunc{
		"status": func(w http.ResponseWriter, _ *http.Request) {
			mu.Lock()
			hits++
			mu.Unlock()
			http.Error(w, "down", http.StatusServiceUnavailable)
		},
		"not json":  func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) },
		"too large": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(make([]byte, oidc.MaxBodyBytes+1)) },
		"cross-host redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other+"/.well-known/openid-configuration", http.StatusFound)
		},
	}
	for name, h := range cases {
		clk := &clock{t: t0}
		p := newP(serve(h), clk)
		if _, err := p.Discover(ctx); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if name == "status" {
			// A failure is cached for 10 s, then retried.
			_, _ = p.Discover(ctx)
			clk.Add(11 * time.Second)
			_, _ = p.Discover(ctx)
			if hits != 2 {
				t.Errorf("discovery retried %d times, want 2", hits)
			}
		}
	}
	// Same-host redirects are followed, a few times at most.
	var issuer string
	var n int
	issuer = serve(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/openid-configuration" {
			http.Redirect(w, r, "/moved", http.StatusFound)
			return
		}
		if r.URL.Path == "/loop" {
			n++
			http.Redirect(w, r, "/loop", http.StatusFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/a",
			"token_endpoint": issuer + "/t", "jwks_uri": issuer + "/loop"})
	})
	p := newP(issuer, &clock{t: t0})
	if _, err := p.Discover(ctx); err != nil {
		t.Fatalf("same-host redirect: %v", err)
	}
	if _, err := p.VerifyIDToken(ctx, "e30.e30.", "n"); err == nil {
		t.Fatal("token accepted")
	}
	tok := b64([]byte(`{"alg":"RS256","kid":"k"}`)) + ".e30." + b64([]byte("sig"))
	if _, err := p.VerifyIDToken(ctx, tok, "n"); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("redirect loop: %v", err)
	}
	if n > 3 {
		t.Fatalf("followed %d redirects", n)
	}
}

func TestAuthCodeURL(t *testing.T) {
	idp, p, _ := setup(t)
	u, err := p.AuthCodeURL(context.Background(), "st", "no", "ch")
	if err != nil {
		t.Fatal(err)
	}
	pu, _ := url.Parse(u)
	q := pu.Query()
	if !strings.HasPrefix(u, idp.Issuer+"/authorize?") || q.Get("response_type") != "code" || q.Get("client_id") != idp.ClientID ||
		q.Get("scope") != "openid email profile" || q.Get("state") != "st" || q.Get("nonce") != "no" ||
		q.Get("code_challenge") != "ch" || q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != "http://127.0.0.1:8080/auth/callback" {
		t.Fatalf("auth URL %s", u)
	}
	// Discovery failure propagates.
	bad, _ := oidc.New(oidc.Config{Issuer: "http://127.0.0.1:1", ClientID: "c", ClientSecret: "s", RedirectURL: "http://127.0.0.1/auth/callback"})
	if _, err := bad.AuthCodeURL(context.Background(), "s", "n", "c"); err == nil {
		t.Fatal("no error")
	}
	if _, err := bad.Exchange(context.Background(), "c", "v"); err == nil {
		t.Fatal("no error")
	}
	if _, err := bad.VerifyIDToken(context.Background(), b64([]byte(`{"alg":"RS256"}`))+".e30.", "n"); err == nil {
		t.Fatal("no error")
	}
}

// login runs the authorization request against the fake IdP and returns the code and verifier.
func login(t *testing.T, idp *oidctest.IdP, p *oidc.Provider, nonce string) (code, verifier string) {
	t.Helper()
	verifier, challenge, err := oidc.PKCE()
	if err != nil {
		t.Fatal(err)
	}
	u, err := p.AuthCodeURL(context.Background(), "state", nonce, challenge)
	if err != nil {
		t.Fatal(err)
	}
	back := idp.Authorize(t, u)
	return back.Query().Get("code"), verifier
}

func TestExchangeAndVerify(t *testing.T) {
	ctx := context.Background()
	for _, alg := range []string{"RS256", "ES256"} {
		idp, p, _ := setup(t)
		idp.Alg = alg
		code, verifier := login(t, idp, p, "nonce-1")
		raw, err := p.Exchange(ctx, code, verifier)
		if err != nil {
			t.Fatalf("%s: %v", alg, err)
		}
		c, err := p.VerifyIDToken(ctx, raw, "nonce-1")
		if err != nil {
			t.Fatalf("%s: %v", alg, err)
		}
		if c.Subject != "user-1" || c.Email != "alice@example.com" || !c.EmailVerified || c.Name != "Alice" || !c.Expiry.Equal(t0.Add(5*time.Minute)) {
			t.Fatalf("%s: claims %+v", alg, c)
		}
		// The code is single use.
		if _, err := p.Exchange(ctx, code, verifier); err == nil {
			t.Fatalf("%s: code reused", alg)
		}
	}
}

func TestExchangeFailures(t *testing.T) {
	ctx := context.Background()
	idp, p, _ := setup(t)
	code, verifier := login(t, idp, p, "n")
	// Wrong PKCE verifier: the IdP refuses the grant.
	var te *oidc.TokenError
	if _, err := p.Exchange(ctx, code, verifier+"x"); !errors.As(err, &te) || te.Code != "invalid_grant" {
		t.Fatalf("wrong verifier: %v", err)
	}
	// Wrong client secret.
	wrong, _ := oidc.New(oidc.Config{Issuer: idp.Issuer, ClientID: idp.ClientID, ClientSecret: "nope", RedirectURL: "http://127.0.0.1:8080/auth/callback"})
	code, verifier = login(t, idp, wrong, "n")
	if _, err := wrong.Exchange(ctx, code, verifier); !errors.As(err, &te) || te.Code != "invalid_client" || !strings.Contains(err.Error(), "401") {
		t.Fatalf("wrong secret: %v", err)
	}
	idp.Set(func(p *oidctest.IdP) { p.TokenStatus = http.StatusInternalServerError })
	if _, err := p.Exchange(ctx, "x", "y"); !errors.As(err, &te) || te.Status != 500 {
		t.Fatalf("500: %v", err)
	}
	// Bodies that are not acceptable token responses.
	for name, body := range map[string]string{
		"not json":     "<html>",
		"no id_token":  `{"token_type":"Bearer"}`,
		"wrong type":   `{"token_type":"mac","id_token":"x"}`,
		"evil error":   "",
		"oversize":     strings.Repeat(" ", oidc.MaxBodyBytes+1),
		"error code\n": "",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/.well-known/openid-configuration" {
				base := "http://" + r.Host
				_ = json.NewEncoder(w).Encode(map[string]any{"issuer": base, "authorization_endpoint": base + "/a", "token_endpoint": base + "/t", "jwks_uri": base + "/j"})
				return
			}
			if body == "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"bad\u0000code` + strings.Repeat("x", 100) + `"}`))
				return
			}
			_, _ = w.Write([]byte(body))
		}))
		p, _ := oidc.New(oidc.Config{Issuer: srv.URL, ClientID: "c", ClientSecret: "s", RedirectURL: "http://127.0.0.1/auth/callback"})
		_, err := p.Exchange(ctx, "code", "verifier")
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if body == "" && (!errors.As(err, &te) || strings.ContainsRune(te.Code, 0) || len(te.Code) > 64) {
			t.Errorf("%s: error code not sanitised: %q", name, te.Code)
		}
		srv.Close()
	}
}

func TestVerifyIDTokenRejects(t *testing.T) {
	ctx := context.Background()
	idp, p, clk := setup(t)
	now := clk.Now()
	sign := func(h, c map[string]any) string { return idp.Sign(h, c) }
	rs := func() map[string]any { return map[string]any{"alg": "RS256", "kid": oidctest.KidRSA} }
	valid := sign(rs(), claims(idp, now, "n"))
	if _, err := p.VerifyIDToken(ctx, valid, "n"); err != nil {
		t.Fatalf("valid token: %v", err)
	}
	// HS256 "signed" with the RSA public key bytes (the classic key-confusion attack).
	pubDER, _ := x509.MarshalPKIXPublicKey(&idp.RSAKey.PublicKey)
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	hsInput := b64([]byte(`{"alg":"HS256","kid":"`+oidctest.KidRSA+`"}`)) + "." + b64(mustJSON(claims(idp, now, "n")))
	mac := hmac.New(sha256.New, pubPEM)
	mac.Write([]byte(hsInput))
	hs256 := hsInput + "." + b64(mac.Sum(nil))
	// RS256 header but the EC key's kid, and the reverse.
	ecAsRS := sign(map[string]any{"alg": "RS256", "kid": oidctest.KidEC}, claims(idp, now, "n"))
	rsAsES := sign(map[string]any{"alg": "ES256", "kid": oidctest.KidRSA}, claims(idp, now, "n"))
	// Signed by a key the IdP does not publish, under its kid.
	stranger, _ := rsa.GenerateKey(rand.Reader, 2048)
	forged := oidctest.SignWith(rs(), claims(idp, now, "n"), stranger, nil)
	parts := strings.Split(valid, ".")
	with := func(edit func(c map[string]any)) string {
		c := claims(idp, now, "n")
		edit(c)
		return sign(rs(), c)
	}
	cases := map[string]string{
		"alg none":             b64([]byte(`{"alg":"none"}`)) + "." + parts[1] + ".",
		"alg none with kid":    b64([]byte(`{"alg":"none","kid":"`+oidctest.KidRSA+`"}`)) + "." + parts[1] + ".",
		"HS256 with RSA key":   hs256,
		"RS384":                b64([]byte(`{"alg":"RS384","kid":"`+oidctest.KidRSA+`"}`)) + "." + parts[1] + "." + parts[2],
		"RS256 with EC kid":    ecAsRS,
		"ES256 with RSA kid":   rsAsES,
		"unknown kid":          sign(map[string]any{"alg": "RS256", "kid": "nope"}, claims(idp, now, "n")),
		"forged signature":     forged,
		"tampered payload":     parts[0] + "." + b64(mustJSON(with2(claims(idp, now, "n"), "sub", "admin"))) + "." + parts[2],
		"crit":                 sign(map[string]any{"alg": "RS256", "kid": oidctest.KidRSA, "crit": []string{"exp"}}, claims(idp, now, "n")),
		"wrong iss":            with(func(c map[string]any) { c["iss"] = "https://evil.example" }),
		"wrong aud":            with(func(c map[string]any) { c["aud"] = "someone-else" }),
		"aud list, no azp":     with(func(c map[string]any) { c["aud"] = []string{idp.ClientID, "other"} }),
		"azp mismatch":         with(func(c map[string]any) { c["azp"] = "other" }),
		"aud wrong type":       with(func(c map[string]any) { c["aud"] = 7 }),
		"expired":              with(func(c map[string]any) { c["exp"] = now.Add(-3 * time.Minute).Unix() }),
		"no exp":               with(func(c map[string]any) { delete(c, "exp") }),
		"exp string":           with(func(c map[string]any) { c["exp"] = "tomorrow" }),
		"exp negative":         with(func(c map[string]any) { c["exp"] = -5 }),
		"iat in future":        with(func(c map[string]any) { c["iat"] = now.Add(3 * time.Minute).Unix() }),
		"no iat":               with(func(c map[string]any) { delete(c, "iat") }),
		"nonce mismatch":       with(func(c map[string]any) { c["nonce"] = "other" }),
		"no nonce":             with(func(c map[string]any) { delete(c, "nonce") }),
		"no sub":               with(func(c map[string]any) { delete(c, "sub") }),
		"two parts":            parts[0] + "." + parts[1],
		"JWE (5 parts)":        "a.b.c.d.e",
		"header not base64":    "!!." + parts[1] + "." + parts[2],
		"header not JSON":      b64([]byte("nope")) + "." + parts[1] + "." + parts[2],
		"sig not base64":       parts[0] + "." + parts[1] + ".!!",
		"sig padded":           parts[0] + "." + parts[1] + "." + parts[2] + "==",
		"short sig":            parts[0] + "." + parts[1] + "." + b64([]byte("x")),
		"payload not base64":   parts[0] + ".!!." + parts[2],
		"payload not object":   sign(rs(), nil),
		"huge":                 strings.Repeat("a", 70<<10),
		"ES256 bad sig length": sign(map[string]any{"alg": "ES256", "kid": oidctest.KidEC}, claims(idp, now, "n")) + "AAAA",
	}
	for name, tok := range cases {
		if _, err := p.VerifyIDToken(ctx, tok, "n"); err == nil {
			t.Errorf("%s: accepted", name)
		} else if testing.Verbose() {
			t.Logf("%s: %v", name, err)
		}
	}
	if _, err := p.VerifyIDToken(ctx, valid, ""); err == nil {
		t.Error("empty expected nonce accepted")
	}
	// The payload-not-base64 case can only be reached with a valid signature over it.
	badPayload := b64([]byte(`{"alg":"RS256","kid":"`+oidctest.KidRSA+`"}`)) + ".!!"
	sum := sha256.Sum256([]byte(badPayload))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, idp.RSAKey, crypto.SHA256, sum[:])
	if _, err := p.VerifyIDToken(ctx, badPayload+"."+b64(sig), "n"); err == nil {
		t.Error("signed non-base64 payload accepted")
	}
	// Accepted edge cases: inside the skew, several audiences with azp, string email_verified is not verified.
	for name, tok := range map[string]string{
		"exp within skew":  with(func(c map[string]any) { c["exp"] = now.Add(-time.Minute).Unix() }),
		"iat within skew":  with(func(c map[string]any) { c["iat"] = now.Add(time.Minute).Unix() }),
		"aud list and azp": with(func(c map[string]any) { c["aud"] = []string{"other", idp.ClientID}; c["azp"] = idp.ClientID }),
		"fractional exp":   with(func(c map[string]any) { c["exp"] = float64(now.Add(time.Minute).Unix()) + 0.5 }),
	} {
		if _, err := p.VerifyIDToken(ctx, tok, "n"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	c, err := p.VerifyIDToken(ctx, with(func(c map[string]any) { c["email_verified"] = "true" }), "n")
	if err != nil || c.EmailVerified {
		t.Errorf("string email_verified: %+v %v", c, err)
	}
}

func with2(c map[string]any, k string, v any) map[string]any { c[k] = v; return c }

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestJWKSRefetchAndKeyChecks(t *testing.T) {
	ctx := context.Background()
	idp, p, clk := setup(t)
	now := clk.Now()
	rs := map[string]any{"alg": "RS256", "kid": oidctest.KidRSA}
	if _, err := p.VerifyIDToken(ctx, idp.Sign(rs, claims(idp, now, "n")), "n"); err != nil {
		t.Fatal(err)
	}
	// Unknown kids within a minute of the last fetch do not refetch (no amplification).
	unknown := idp.Sign(map[string]any{"alg": "RS256", "kid": "rotated"}, claims(idp, now, "n"))
	for i := 0; i < 5; i++ {
		if _, err := p.VerifyIDToken(ctx, unknown, "n"); err == nil {
			t.Fatal("unknown kid accepted")
		}
	}
	if p.JWKSFetches() != 1 {
		t.Fatalf("JWKS fetched %d times within a minute, want 1", p.JWKSFetches())
	}
	// After a minute, a key rotated in at the IdP is found by one refetch.
	rotated, _ := rsa.GenerateKey(rand.Reader, 2048)
	idp.Set(func(p *oidctest.IdP) {
		p.JWKS = func(keys []map[string]any) []map[string]any {
			return append(keys, oidctest.RSAJWK("rotated", &rotated.PublicKey))
		}
	})
	clk.Add(time.Minute)
	tok := oidctest.SignWith(map[string]any{"alg": "RS256", "kid": "rotated"}, claims(idp, clk.Now(), "n"), rotated, nil)
	if _, err := p.VerifyIDToken(ctx, tok, "n"); err != nil {
		t.Fatalf("rotated key: %v", err)
	}
	if p.JWKSFetches() != 2 {
		t.Fatalf("JWKS fetches %d, want 2", p.JWKSFetches())
	}

	weak, _ := rsa.GenerateKey(rand.Reader, 1024)
	p256, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	for name, c := range map[string]struct {
		jwks func(keys []map[string]any) []map[string]any
		tok  func(idp *oidctest.IdP, now time.Time) string
		ok   bool
	}{
		"1024-bit RSA": {
			func([]map[string]any) []map[string]any {
				return []map[string]any{oidctest.RSAJWK("weak", &weak.PublicKey)}
			},
			func(idp *oidctest.IdP, now time.Time) string {
				return oidctest.SignWith(map[string]any{"alg": "RS256", "kid": "weak"}, claims(idp, now, "n"), weak, nil)
			}, false},
		"RSA key with alg RS512": {
			func(keys []map[string]any) []map[string]any { keys[0]["alg"] = "RS512"; return keys },
			func(idp *oidctest.IdP, now time.Time) string {
				return idp.Sign(map[string]any{"alg": "RS256", "kid": oidctest.KidRSA}, claims(idp, now, "n"))
			}, false},
		"RSA even exponent": {
			func(keys []map[string]any) []map[string]any { keys[0]["e"] = b64([]byte{2}); return keys },
			func(idp *oidctest.IdP, now time.Time) string {
				return idp.Sign(map[string]any{"alg": "RS256", "kid": oidctest.KidRSA}, claims(idp, now, "n"))
			}, false},
		"RSA malformed n": {
			func(keys []map[string]any) []map[string]any { keys[0]["n"] = "!!"; return keys },
			func(idp *oidctest.IdP, now time.Time) string {
				return idp.Sign(map[string]any{"alg": "RS256", "kid": oidctest.KidRSA}, claims(idp, now, "n"))
			}, false},
		"EC P-384": {
			func([]map[string]any) []map[string]any {
				k := oidctest.ECJWK("p384", &p256.PublicKey)
				k["crv"] = "P-384"
				_ = p384
				return []map[string]any{k}
			},
			func(idp *oidctest.IdP, now time.Time) string {
				return oidctest.SignWith(map[string]any{"alg": "ES256", "kid": "p384"}, claims(idp, now, "n"), nil, p256)
			}, false},
		"EC point not on curve": {
			func(keys []map[string]any) []map[string]any { keys[1]["y"] = b64(make([]byte, 32)); return keys },
			func(idp *oidctest.IdP, now time.Time) string {
				return idp.Sign(map[string]any{"alg": "ES256", "kid": oidctest.KidEC}, claims(idp, now, "n"))
			}, false},
		"EC short coordinate": {
			func(keys []map[string]any) []map[string]any { keys[1]["x"] = b64([]byte{1}); return keys },
			func(idp *oidctest.IdP, now time.Time) string {
				return idp.Sign(map[string]any{"alg": "ES256", "kid": oidctest.KidEC}, claims(idp, now, "n"))
			}, false},
		"oct key": {
			func([]map[string]any) []map[string]any {
				return []map[string]any{{"kty": "oct", "kid": "k", "k": "c2VjcmV0"}}
			},
			func(idp *oidctest.IdP, now time.Time) string {
				return idp.Sign(map[string]any{"alg": "RS256", "kid": "k"}, claims(idp, now, "n"))
			}, false},
		"duplicate kid": {
			func(keys []map[string]any) []map[string]any { return append(keys, keys[0]) },
			func(idp *oidctest.IdP, now time.Time) string {
				return idp.Sign(map[string]any{"alg": "RS256", "kid": oidctest.KidRSA}, claims(idp, now, "n"))
			}, false},
		"no kid, one key": {
			func(keys []map[string]any) []map[string]any { return keys[:1] },
			func(idp *oidctest.IdP, now time.Time) string {
				return idp.Sign(map[string]any{"alg": "RS256"}, claims(idp, now, "n"))
			}, true},
		"no kid, two keys": {
			nil,
			func(idp *oidctest.IdP, now time.Time) string {
				return idp.Sign(map[string]any{"alg": "RS256"}, claims(idp, now, "n"))
			}, false},
		"encryption key skipped": {
			func(keys []map[string]any) []map[string]any { keys[0]["use"] = "enc"; return keys },
			func(idp *oidctest.IdP, now time.Time) string {
				return idp.Sign(map[string]any{"alg": "RS256", "kid": oidctest.KidRSA}, claims(idp, now, "n"))
			}, false},
	} {
		idp, p, clk := setup(t)
		idp.Set(func(p *oidctest.IdP) { p.JWKS = c.jwks })
		_, err := p.VerifyIDToken(ctx, c.tok(idp, clk.Now()), "n")
		if (err == nil) != c.ok {
			t.Errorf("%s: err %v, want ok=%v", name, err, c.ok)
		}
	}
	// A JWKS that is not JSON, or an unreachable JWKS.
	idp2, p2, clk2 := setup(t)
	idp2.Set(func(p *oidctest.IdP) {
		p.Discovery = func(d map[string]any) {
			d["jwks_uri"] = d["issuer"].(string) + "/.well-known/openid-configuration-not-here"
		}
	})
	if _, err := p2.VerifyIDToken(ctx, idp2.Sign(rs, claims(idp2, clk2.Now(), "n")), "n"); err == nil {
		t.Error("missing JWKS accepted")
	}
	idp3, p3, clk3 := setup(t)
	idp3.Set(func(p *oidctest.IdP) {
		p.Discovery = func(d map[string]any) { d["jwks_uri"] = d["authorization_endpoint"] }
	})
	if _, err := p3.VerifyIDToken(ctx, idp3.Sign(rs, claims(idp3, clk3.Now(), "n")), "n"); err == nil {
		t.Error("non-JSON JWKS accepted")
	}
	// A failing refetch is reported.
	idp4, p4, clk4 := setup(t)
	if _, err := p4.VerifyIDToken(ctx, idp4.Sign(rs, claims(idp4, clk4.Now(), "n")), "n"); err != nil {
		t.Fatal(err)
	}
	idp4.Server.Close()
	clk4.Add(2 * time.Minute)
	if _, err := p4.VerifyIDToken(ctx, idp4.Sign(map[string]any{"alg": "RS256", "kid": "x"}, claims(idp4, clk4.Now(), "n")), "n"); err == nil {
		t.Error("refetch failure ignored")
	}
}
