// Package oidctest is a fake OpenID Connect provider for tests (ADR-0010). It is never used
// outside tests and talks to no real identity provider.
//
// It serves discovery, a JWKS with one RSA (2048-bit) and one EC P-256 key, an authorization
// endpoint that signs the user in at once and redirects back with a code, and a token endpoint
// that checks client_secret_basic, the code (single use, bound to the redirect URI) and the PKCE
// S256 verifier before it issues a signed ID token. Hooks let a test change the discovery
// document, the JWKS, the ID token header and claims, and the signing key.
package oidctest

import (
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
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

// Key IDs of the provider's keys.
const (
	KidRSA = "rsa-1"
	KidEC  = "ec-1"
)

// IdP is a running fake provider.
type IdP struct {
	Server       *httptest.Server
	Issuer       string
	ClientID     string
	ClientSecret string
	RSAKey       *rsa.PrivateKey
	ECKey        *ecdsa.PrivateKey

	mu sync.Mutex
	// Alg selects the signing key: "RS256" (default) or "ES256".
	Alg string
	// Now is the provider's clock for iat and exp (default time.Now).
	Now func() time.Time
	// User returns the claims of the user who signs in (besides iss, aud, exp, iat and nonce).
	// Default: sub "user-1", alice@example.com, verified, name "Alice".
	User map[string]any
	// Discovery, if set, edits the discovery document before it is served.
	Discovery func(doc map[string]any)
	// JWKS, if set, edits the key set before it is served.
	JWKS func(keys []map[string]any) []map[string]any
	// Token, if set, edits the ID token header and claims before signing.
	Token func(header, claims map[string]any)
	// TokenStatus, if non-zero, makes the token endpoint fail with this status.
	TokenStatus int

	codes       map[string]grant
	JWKSHits    int
	TokenHits   int
	LastAuthReq url.Values
}

type grant struct {
	redirect, nonce, challenge string
}

// New starts a fake provider on a loopback http listener. It is closed when the test ends. All
// providers in one test binary share the same keys.
func New(t testing.TB) *IdP {
	t.Helper()
	rk, ek, err := keys()
	if err != nil {
		t.Fatal(err)
	}
	p := &IdP{ClientID: "evidencemesh-test", ClientSecret: "s3cret value/+&", RSAKey: rk, ECKey: ek,
		Alg: "RS256", Now: time.Now, codes: map[string]grant{},
		User: map[string]any{"sub": "user-1", "email": "alice@example.com", "email_verified": true, "name": "Alice"}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("GET /jwks", p.jwks)
	mux.HandleFunc("GET /authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	p.Server = httptest.NewServer(mux)
	p.Issuer = p.Server.URL
	t.Cleanup(p.Server.Close)
	return p
}

var (
	keysOnce sync.Once
	rsaKey   *rsa.PrivateKey
	ecKey    *ecdsa.PrivateKey
	keysErr  error
)

// keys generates the provider keys once per test binary (RSA generation is slow under -race).
func keys() (*rsa.PrivateKey, *ecdsa.PrivateKey, error) {
	keysOnce.Do(func() {
		if rsaKey, keysErr = rsa.GenerateKey(rand.Reader, 2048); keysErr != nil {
			return
		}
		ecKey, keysErr = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	})
	return rsaKey, ecKey, keysErr
}

// Set runs f with the provider locked, for changing hooks while servers are running.
func (p *IdP) Set(f func(p *IdP)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f(p)
}

// Hits returns how many times the JWKS and token endpoints were called.
func (p *IdP) Hits() (jwks, token int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.JWKSHits, p.TokenHits
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (p *IdP) discovery(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	doc := map[string]any{
		"issuer":                                p.Issuer,
		"authorization_endpoint":                p.Issuer + "/authorize",
		"token_endpoint":                        p.Issuer + "/token",
		"jwks_uri":                              p.Issuer + "/jwks",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256", "ES256"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic"},
		"code_challenge_methods_supported":      []string{"S256"},
	}
	if p.Discovery != nil {
		p.Discovery(doc)
	}
	writeJSON(w, http.StatusOK, doc)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// RSAJWK returns the JWK of an RSA public key.
func RSAJWK(kid string, k *rsa.PublicKey) map[string]any {
	return map[string]any{"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256",
		"n": b64(k.N.Bytes()), "e": b64(big.NewInt(int64(k.E)).Bytes())}
}

// ECJWK returns the JWK of a P-256 public key.
func ECJWK(kid string, k *ecdsa.PublicKey) map[string]any {
	x, y := make([]byte, 32), make([]byte, 32)
	k.X.FillBytes(x)
	k.Y.FillBytes(y)
	return map[string]any{"kty": "EC", "kid": kid, "use": "sig", "alg": "ES256", "crv": "P-256", "x": b64(x), "y": b64(y)}
}

func (p *IdP) jwks(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.JWKSHits++
	keys := []map[string]any{RSAJWK(KidRSA, &p.RSAKey.PublicKey), ECJWK(KidEC, &p.ECKey.PublicKey)}
	if p.JWKS != nil {
		keys = p.JWKS(keys)
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (p *IdP) authorize(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	q := r.URL.Query()
	p.LastAuthReq = q
	if q.Get("response_type") != "code" || q.Get("client_id") != p.ClientID || q.Get("code_challenge_method") != "S256" ||
		q.Get("state") == "" || q.Get("nonce") == "" || len(q.Get("code_challenge")) != 43 || q.Get("redirect_uri") == "" {
		http.Error(w, "bad authorization request", http.StatusBadRequest)
		return
	}
	code := b64(random(16))
	p.codes[code] = grant{redirect: q.Get("redirect_uri"), nonce: q.Get("nonce"), challenge: q.Get("code_challenge")}
	back, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	bq := back.Query()
	bq.Set("code", code)
	bq.Set("state", q.Get("state"))
	bq.Set("iss", p.Issuer)
	back.RawQuery = bq.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

func random(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func (p *IdP) token(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.TokenHits++
	if p.TokenStatus != 0 {
		writeJSON(w, p.TokenStatus, map[string]string{"error": "server_error", "error_description": "forced failure"})
		return
	}
	id, secret, ok := r.BasicAuth()
	if ok {
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
	}
	if !ok || id != p.ClientID || secret != p.ClientSecret {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	g, found := p.codes[r.PostForm.Get("code")]
	delete(p.codes, r.PostForm.Get("code")) // single use
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if r.PostForm.Get("grant_type") != "authorization_code" || !found || g.redirect != r.PostForm.Get("redirect_uri") || b64(sum[:]) != g.challenge {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	now := p.Now()
	claims := map[string]any{"iss": p.Issuer, "aud": p.ClientID, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "nonce": g.nonce}
	for k, v := range p.User {
		claims[k] = v
	}
	header := map[string]any{"alg": p.Alg, "typ": "JWT"}
	if p.Alg == "ES256" {
		header["kid"] = KidEC
	} else {
		header["kid"] = KidRSA
	}
	if p.Token != nil {
		p.Token(header, claims)
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_token": "at-" + b64(random(8)), "token_type": "Bearer",
		"expires_in": 300, "id_token": p.sign(header, claims)})
}

// Sign signs header and claims with the provider's keys; see SignWith.
func (p *IdP) Sign(header, claims map[string]any) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sign(header, claims)
}

func (p *IdP) sign(header, claims map[string]any) string {
	return SignWith(header, claims, p.RSAKey, p.ECKey)
}

// SignWith signs a JWS with the given keys, choosing by header["alg"]. "HS256" is an HMAC keyed
// with the PEM of the RSA public key (the key-confusion attack a verifier must refuse); any other
// alg, including "none", gives an empty signature.
func SignWith(header, claims map[string]any, rk *rsa.PrivateKey, ek *ecdsa.PrivateKey) string {
	hb, _ := json.Marshal(header)
	cb, _ := json.Marshal(claims)
	input := b64(hb) + "." + b64(cb)
	sum := sha256.Sum256([]byte(input))
	var sig []byte
	switch header["alg"] {
	case "RS256":
		sig, _ = rsa.SignPKCS1v15(rand.Reader, rk, crypto.SHA256, sum[:])
	case "ES256":
		r, s, _ := ecdsa.Sign(rand.Reader, ek, sum[:])
		sig = make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
	case "HS256":
		// The key-confusion attack: an HMAC keyed with the RSA public key, which is public.
		der, _ := x509.MarshalPKIXPublicKey(&rk.PublicKey)
		mac := hmac.New(sha256.New, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
		mac.Write([]byte(input))
		sig = mac.Sum(nil)
	}
	return input + "." + b64(sig)
}

// Authorize simulates the browser leg: it sends the authorization request URL to the provider
// and returns the redirect back to the client (with code, state and iss).
func (p *IdP) Authorize(t testing.TB, authURL string) *url.URL {
	t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get(authURL) // #nosec G107 -- test helper; URL built by the code under test
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize: HTTP %d", resp.StatusCode)
	}
	u, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return u
}
