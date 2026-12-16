package gmail

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

const (
	saEmail = "evidencemesh-collector@test-project.iam.gserviceaccount.com"
	saKeyID = "0123456789abcdef0123456789abcdef01234567"
)

var (
	testKeyOnce sync.Once
	testKey     *rsa.PrivateKey
)

// testRSAKey is generated per test run: no key material is stored in the repository.
func testRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	testKeyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		testKey = k
	})
	return testKey
}

type tokenServer struct {
	calls   atomic.Int32
	status  int
	body    string
	mu      sync.Mutex
	lastJWT string
}

func (s *tokenServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.calls.Add(1)
	if r.Method != http.MethodPost || r.URL.Path != "/token" {
		http.Error(w, "bad route", http.StatusNotFound)
		return
	}
	if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
		http.Error(w, "content type "+ct, http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || len(r.PostForm) != 2 {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.lastJWT = r.PostForm.Get("assertion")
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if s.status != 0 {
		w.WriteHeader(s.status)
	}
	_, _ = w.Write([]byte(s.body))
}

func newTestSA(t *testing.T, srv *httptest.Server, now *time.Time) *ServiceAccount {
	t.Helper()
	sa, err := NewServiceAccount(saEmail, testMailbox, CollectorScopes, testRSAKey(t), saKeyID)
	if err != nil {
		t.Fatal(err)
	}
	sa.TokenURL = srv.URL + "/token"
	sa.Client = srv.Client()
	sa.Now = func() time.Time { return *now }
	return sa
}

func TestServiceAccountAssertionAndCaching(t *testing.T) {
	ts := &tokenServer{body: `{"access_token":"tok-1","scope":"` + ScopeReadonly + `","token_type":"Bearer","expires_in":3599}`}
	srv := httptest.NewServer(ts)
	defer srv.Close()
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	sa := newTestSA(t, srv, &now)
	sa.Scopes = []string{ScopeReadonly, "https://www.googleapis.com/auth/gmail.labels"}

	tok, err := sa.Token(context.Background())
	if err != nil || tok != "tok-1" {
		t.Fatalf("Token = %q, %v", tok, err)
	}
	// The JWT exactly as the service-account page describes it.
	if strings.Contains(ts.lastJWT, "=") || strings.ContainsAny(ts.lastJWT, "\r\n+/") {
		t.Fatal("JWT must be base64url without padding or newlines")
	}
	parts := strings.Split(ts.lastJWT, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT has %d parts", len(parts))
	}
	var hdr map[string]string
	var claims map[string]any
	for i, v := range []any{&hdr, &claims} {
		b, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	if hdr["alg"] != "RS256" || hdr["typ"] != "JWT" || hdr["kid"] != saKeyID || len(hdr) != 3 {
		t.Fatalf("header = %v", hdr)
	}
	if claims["iss"] != saEmail || claims["sub"] != testMailbox || claims["aud"] != DefaultTokenURL ||
		claims["scope"] != ScopeReadonly+" https://www.googleapis.com/auth/gmail.labels" || len(claims) != 6 {
		t.Fatalf("claims = %v", claims)
	}
	iat, exp := int64(claims["iat"].(float64)), int64(claims["exp"].(float64))
	if iat != now.Unix() || exp-iat != 3600 {
		t.Fatalf("iat=%d exp=%d (max lifetime is 1 hour)", iat, exp)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&testRSAKey(t).PublicKey, crypto.SHA256, digest[:], sig); err != nil {
		t.Fatalf("RS256 signature does not verify: %v", err)
	}

	// Cached until 5 minutes before expiry, then renewed with a new JWT.
	now = now.Add(50 * time.Minute)
	if tok, _ := sa.Token(context.Background()); tok != "tok-1" || ts.calls.Load() != 1 {
		t.Fatalf("expected cached token, calls=%d", ts.calls.Load())
	}
	first := ts.lastJWT
	now = now.Add(5 * time.Minute)
	ts.body = `{"access_token":"tok-2","token_type":"bearer","expires_in":"3600"}`
	if tok, _ := sa.Token(context.Background()); tok != "tok-2" || ts.calls.Load() != 2 {
		t.Fatalf("expected renewal, got %q calls=%d", tok, ts.calls.Load())
	}
	if ts.lastJWT == first {
		t.Fatal("JWT not re-signed for the renewal")
	}
	sa.Invalidate()
	if _, err := sa.Token(context.Background()); err != nil || ts.calls.Load() != 3 {
		t.Fatalf("Invalidate did not force a new request: calls=%d err=%v", ts.calls.Load(), err)
	}
}

func TestServiceAccountErrorsNeverLeakSecrets(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
		want   string
	}{
		"oauth error":    {400, `{"error":"unauthorized_client","error_description":"Client is unauthorized to retrieve access tokens using this method.\nmore"}`, "HTTP 400: unauthorized_client: Client is unauthorized to retrieve access tokens using this method."},
		"non-json error": {503, `<html>down</html>`, "HTTP 503"},
		"wrong type":     {200, `{"token_type":"mac","expires_in":3599,"access_token":"x"}`, `unexpected token_type "mac"`},
		"no token":       {200, `{"token_type":"Bearer","expires_in":3599}`, "no access_token"},
		"bad expiry":     {200, `{"token_type":"Bearer","expires_in":0,"access_token":"x"}`, "expires_in"},
		"not json":       {200, `nope`, "not JSON"},
		"too large":      {200, `{"x":"` + strings.Repeat("a", maxTokenResponse) + `"}`, "too large"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ts := &tokenServer{status: tc.status, body: tc.body}
			srv := httptest.NewServer(ts)
			defer srv.Close()
			now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
			_, err := newTestSA(t, srv, &now).Token(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if ts.lastJWT != "" && strings.Contains(err.Error(), ts.lastJWT) || strings.Contains(err.Error(), "eyJ") {
				t.Fatal("error contains the JWT")
			}
			if strings.Contains(err.Error(), "more") {
				t.Fatal("multi-line server text was not cut")
			}
		})
	}
	// A transport error does not echo the endpoint URL with any query or credential.
	sa, _ := NewServiceAccount(saEmail, testMailbox, CollectorScopes, testRSAKey(t), "")
	sa.TokenURL = "http://127.0.0.1:1/token"
	if _, err := sa.Token(context.Background()); err == nil || !strings.HasPrefix(err.Error(), "gmail auth: token request:") {
		t.Fatalf("err = %v", err)
	}
}

func TestServiceAccountConfigChecks(t *testing.T) {
	key := testRSAKey(t)
	small, err := rsa.GenerateKey(rand.Reader, 1024) //nolint:gosec // deliberately weak, to test the refusal
	if err != nil {
		t.Fatal(err)
	}
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(s *ServiceAccount){
		"no email":          func(s *ServiceAccount) { s.Email = "" },
		"named email":       func(s *ServiceAccount) { s.Email = "SA <" + saEmail + ">" },
		"no subject":        func(s *ServiceAccount) { s.Subject = "" },
		"no scopes":         func(s *ServiceAccount) { s.Scopes = nil },
		"comma scopes":      func(s *ServiceAccount) { s.Scopes = []string{ScopeReadonly + "," + ScopeModify} },
		"no key":            func(s *ServiceAccount) { s.Key = nil },
		"ec key":            func(s *ServiceAccount) { s.Key = ec },
		"small key":         func(s *ServiceAccount) { s.Key = small },
		"http token url":    func(s *ServiceAccount) { s.TokenURL = "http://oauth2.example.com/token" },
		"token url query":   func(s *ServiceAccount) { s.TokenURL = "https://oauth2.example.com/token?x=1" },
		"relative tokenurl": func(s *ServiceAccount) { s.TokenURL = "oauth2.example.com/token" },
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			s := &ServiceAccount{Email: saEmail, Subject: testMailbox, Scopes: SeederScopes, Key: key}
			mut(s)
			if _, err := s.Token(context.Background()); err == nil {
				t.Fatal("expected a configuration error")
			}
		})
	}
	if _, err := NewServiceAccount(saEmail, testMailbox, SeederScopes, key, ""); err != nil {
		t.Fatalf("valid config refused: %v", err)
	}
	if _, err := NewServiceAccount(saEmail, "", SeederScopes, key, ""); err == nil {
		t.Fatal("invalid config accepted")
	}
}

func keyFile(t *testing.T, mut func(m map[string]string)) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(testRSAKey(t))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{
		"type": "service_account", "project_id": "test-project", "private_key_id": saKeyID,
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": saEmail, "client_id": "1234567890", "token_uri": DefaultTokenURL,
	}
	if mut != nil {
		mut(m)
	}
	b, _ := json.Marshal(m)
	return b
}

func TestParseServiceAccountKey(t *testing.T) {
	k, err := ParseServiceAccountKey(keyFile(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if k.Email != saEmail || k.KeyID != saKeyID || !k.Key.Public().(*rsa.PublicKey).Equal(&testRSAKey(t).PublicKey) {
		t.Fatalf("parsed %+v", k)
	}
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecDER, _ := x509.MarshalPKCS8PrivateKey(ec)
	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(testRSAKey(t))})
	bad := map[string][]byte{
		"not json":      []byte("nope"),
		"wrong type":    keyFile(t, func(m map[string]string) { m["type"] = "authorized_user" }),
		"foreign token": keyFile(t, func(m map[string]string) { m["token_uri"] = "https://attacker.example/token" }),
		"bad email":     keyFile(t, func(m map[string]string) { m["client_email"] = "not an email" }),
		"not pem":       keyFile(t, func(m map[string]string) { m["private_key"] = "garbage" }),
		"pkcs1 block":   keyFile(t, func(m map[string]string) { m["private_key"] = string(pkcs1) }),
		"bad pkcs8": keyFile(t, func(m map[string]string) {
			m["private_key"] = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte{1, 2}}))
		}),
		"ec key": keyFile(t, func(m map[string]string) {
			m["private_key"] = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER}))
		}),
		"encrypted pem": keyFile(t, func(m map[string]string) {
			m["private_key"] = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Headers: map[string]string{"Proc-Type": "4,ENCRYPTED"}, Bytes: []byte{1}}))
		}),
	}
	for name, in := range bad {
		t.Run(name, func(t *testing.T) {
			_, err := ParseServiceAccountKey(in)
			if err == nil {
				t.Fatal("expected an error")
			}
			if strings.Contains(err.Error(), "PRIVATE KEY-----") || strings.Contains(err.Error(), "MII") {
				t.Fatal("error repeats key material")
			}
		})
	}
}

// The provider uses the service-account token for every Gmail request.
func TestProviderUsesServiceAccount(t *testing.T) {
	ts := &tokenServer{body: `{"access_token":"gmail-token","token_type":"Bearer","expires_in":3599}`}
	login := httptest.NewServer(ts)
	defer login.Close()
	var seen atomic.Value
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"historyId":"1"}`))
	}))
	defer api.Close()
	now := time.Now()
	p := New(api.URL, testMailbox, newTestSA(t, login, &now))
	p.Client = api.Client()
	if _, err := p.send(context.Background(), provider.RoleCollect, http.MethodGet, p.apiPath("profile"), nil, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := seen.Load().(string); got != "Bearer gmail-token" {
		t.Fatalf("Authorization = %q", got)
	}
	failing := New(api.URL, testMailbox, TokenFunc(func(context.Context) (string, error) { return "", context.Canceled }))
	if _, err := failing.send(context.Background(), provider.RoleCollect, http.MethodGet, failing.apiPath("profile"), nil, ""); err == nil || !strings.Contains(err.Error(), "token source") {
		t.Fatalf("err = %v", err)
	}
}
