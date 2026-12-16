package m365

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

var (
	testKeyOnce sync.Once
	testKey     *rsa.PrivateKey
	testCert    *x509.Certificate
)

func testCredential(t *testing.T) (*x509.Certificate, *rsa.PrivateKey) {
	t.Helper()
	testKeyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "evidencemesh-test-app"},
			NotBefore: time.Unix(0, 0), NotAfter: time.Unix(1<<33, 0),
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
		if err != nil {
			panic(err)
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			panic(err)
		}
		testKey, testCert = k, c
	})
	return testCert, testKey
}

type tokenServer struct {
	t       *testing.T
	calls   atomic.Int32
	status  int
	body    string
	lastJWT string
	mu      sync.Mutex
}

func (s *tokenServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.calls.Add(1)
	if r.Method != http.MethodPost || r.URL.Path != "/contoso.example/oauth2/v2.0/token" {
		http.Error(w, "bad route "+r.Method+" "+r.URL.Path, http.StatusNotFound)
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
	want := map[string]string{
		"scope": GraphDefaultScope, "client_id": "app-123", "grant_type": "client_credentials",
		"client_assertion_type": "urn:ietf:params:oauth:client-assertion-type:jwt-bearer",
	}
	for k, v := range want {
		if got := r.PostForm.Get(k); got != v {
			http.Error(w, k+"="+got, http.StatusBadRequest)
			return
		}
	}
	if _, ok := r.PostForm["client_secret"]; ok {
		http.Error(w, "client_secret must not be sent", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.lastJWT = r.PostForm.Get("client_assertion")
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if s.status != 0 {
		w.WriteHeader(s.status)
	}
	_, _ = w.Write([]byte(s.body))
}

func newTestCC(t *testing.T, srv *httptest.Server, now *time.Time) *ClientCredentials {
	t.Helper()
	cert, key := testCredential(t)
	cc, err := NewClientCredentials("contoso.example", "app-123", cert, key)
	if err != nil {
		t.Fatal(err)
	}
	cc.Authority = srv.URL
	cc.Client = srv.Client()
	cc.Now = func() time.Time { return *now }
	return cc
}

func TestClientCredentialsAssertionAndCaching(t *testing.T) {
	ts := &tokenServer{t: t, body: `{"token_type":"Bearer","expires_in":3599,"access_token":"tok-1"}`}
	srv := httptest.NewServer(ts)
	defer srv.Close()
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	cc := newTestCC(t, srv, &now)

	tok, err := cc.Token(context.Background())
	if err != nil || tok != "tok-1" {
		t.Fatalf("Token = %q, %v", tok, err)
	}

	// Check the assertion exactly as the documentation describes it.
	parts := strings.Split(ts.lastJWT, ".")
	if len(parts) != 3 {
		t.Fatalf("assertion has %d parts", len(parts))
	}
	var hdr map[string]string
	var claims map[string]any
	decode := func(s string, v any) {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	decode(parts[0], &hdr)
	decode(parts[1], &claims)
	thumb := sha256.Sum256(testCert.Raw)
	if hdr["alg"] != "PS256" || hdr["typ"] != "JWT" || hdr["x5t#S256"] != base64.RawURLEncoding.EncodeToString(thumb[:]) {
		t.Fatalf("header = %v", hdr)
	}
	if claims["aud"] != srv.URL+"/contoso.example/oauth2/v2.0/token" || claims["iss"] != "app-123" || claims["sub"] != "app-123" {
		t.Fatalf("claims = %v", claims)
	}
	nbf, exp := int64(claims["nbf"].(float64)), int64(claims["exp"].(float64))
	if nbf != now.Unix() || exp-nbf != 300 || int64(claims["iat"].(float64)) != now.Unix() {
		t.Fatalf("times nbf=%d exp=%d", nbf, exp)
	}
	if jti, _ := claims["jti"].(string); len(jti) != 36 || jti[14] != '4' {
		t.Fatalf("jti = %q", jti)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPSS(&testKey.PublicKey, crypto.SHA256, digest[:], sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}); err != nil {
		t.Fatalf("PS256 signature does not verify: %v", err)
	}
	first := ts.lastJWT

	// Cached until 5 minutes before expiry.
	now = now.Add(50 * time.Minute)
	if tok, _ := cc.Token(context.Background()); tok != "tok-1" || ts.calls.Load() != 1 {
		t.Fatalf("expected cached token, calls=%d", ts.calls.Load())
	}
	now = now.Add(5 * time.Minute)
	ts.body = `{"token_type":"bearer","expires_in":"3600","access_token":"tok-2"}`
	if tok, _ := cc.Token(context.Background()); tok != "tok-2" || ts.calls.Load() != 2 {
		t.Fatalf("expected renewal, got %q calls=%d", tok, ts.calls.Load())
	}
	if ts.lastJWT == first {
		t.Fatal("an assertion (and its jti) was reused")
	}
	cc.Invalidate()
	if _, err := cc.Token(context.Background()); err != nil || ts.calls.Load() != 3 {
		t.Fatalf("Invalidate did not force a new request: calls=%d err=%v", ts.calls.Load(), err)
	}
}

func TestClientCredentialsErrorsNeverLeakSecrets(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
		want   string
	}{
		"entra error":    {400, `{"error":"invalid_client","error_description":"AADSTS700027: Client assertion failed.\r\nTrace ID: x","error_codes":[700027],"trace_id":"t-1","correlation_id":"c-1"}`, "invalid_client [700027] (trace t-1, correlation c-1): AADSTS700027: Client assertion failed."},
		"non-json error": {503, `<html>down</html>`, "HTTP 503"},
		"wrong type":     {200, `{"token_type":"pop","expires_in":3599,"access_token":"x"}`, `unexpected token_type "pop"`},
		"no token":       {200, `{"token_type":"Bearer","expires_in":3599}`, "no access_token"},
		"bad expiry":     {200, `{"token_type":"Bearer","expires_in":0,"access_token":"x"}`, "expires_in"},
		"not json":       {200, `nope`, "not JSON"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ts := &tokenServer{t: t, status: tc.status, body: tc.body}
			srv := httptest.NewServer(ts)
			defer srv.Close()
			now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
			_, err := newTestCC(t, srv, &now).Token(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), ts.lastJWT) || strings.Contains(err.Error(), "eyJ") {
				t.Fatal("error contains the client assertion")
			}
			if strings.Contains(err.Error(), "Trace ID: x") {
				t.Fatal("multi-line server text was not cut")
			}
		})
	}
}

func TestClientCredentialsConfigChecks(t *testing.T) {
	cert, key := testCredential(t)
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	small, err := rsa.GenerateKey(rand.Reader, 1024) //nolint:gosec // deliberately weak, to test the refusal
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(c *ClientCredentials){
		"no tenant":          func(c *ClientCredentials) { c.TenantID = "" },
		"tenant path":        func(c *ClientCredentials) { c.TenantID = "a/../b" },
		"no client":          func(c *ClientCredentials) { c.ClientID = " " },
		"no cert":            func(c *ClientCredentials) { c.Certificate = nil },
		"mismatched key":     func(c *ClientCredentials) { c.Key = other },
		"small key":          func(c *ClientCredentials) { c.Key = small },
		"http authority":     func(c *ClientCredentials) { c.Authority = "http://login.example.com" },
		"authority query":    func(c *ClientCredentials) { c.Authority = "https://login.example.com?x=1" },
		"relative authority": func(c *ClientCredentials) { c.Authority = "login.example.com" },
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			c := &ClientCredentials{TenantID: "contoso.example", ClientID: "app", Certificate: cert, Key: key}
			mut(c)
			if _, err := c.Token(context.Background()); err == nil {
				t.Fatal("expected a configuration error")
			}
		})
	}
	if _, err := NewClientCredentials("contoso.example", "app", cert, key); err != nil {
		t.Fatalf("valid config refused: %v", err)
	}
}

func TestParseCertificateAndKey(t *testing.T) {
	cert, key := testCredential(t)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for name, keyPEM := range map[string][]byte{
		"pkcs8": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}),
		"pkcs1": pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}),
	} {
		t.Run(name, func(t *testing.T) {
			c, k, err := ParseCertificateAndKey(append(append([]byte{}, keyPEM...), certPEM...))
			if err != nil {
				t.Fatal(err)
			}
			if !c.Equal(cert) || !k.Public().(*rsa.PublicKey).Equal(&key.PublicKey) {
				t.Fatal("parsed credential differs")
			}
		})
	}
	bad := map[string][]byte{
		"cert only": certPEM,
		"encrypted": pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Headers: map[string]string{"Proc-Type": "4,ENCRYPTED"}, Bytes: []byte{1}}),
		"garbage":   []byte("not pem"),
	}
	for name, in := range bad {
		if _, _, err := ParseCertificateAndKey(in); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// The provider uses the token source for every Graph request.
func TestProviderUsesClientCredentials(t *testing.T) {
	ts := &tokenServer{t: t, body: `{"token_type":"Bearer","expires_in":3599,"access_token":"graph-token"}`}
	login := httptest.NewServer(ts)
	defer login.Close()
	var seen atomic.Value
	graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"value":[]}`))
	}))
	defer graph.Close()
	now := time.Now()
	cc := newTestCC(t, login, &now)
	p := New(graph.URL+"/v1.0", "mailbox@contoso.example", cc)
	if _, err := p.send(context.Background(), provider.RoleCollect, http.MethodGet, p.userPath("mailFolders", "f"), nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := seen.Load().(string); got != "Bearer graph-token" {
		t.Fatalf("Authorization = %q", got)
	}
}
