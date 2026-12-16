package m365

// Client-credentials TokenSource with a certificate credential (a signed client assertion), for
// app-only access to Microsoft Graph.
//
// Sources (accessed 2026-12-15, both pages updated 2026-12-05):
//   - https://learn.microsoft.com/en-us/entra/identity-platform/v2-oauth2-client-creds-grant-flow
//     token request: POST https://login.microsoftonline.com/{tenant}/oauth2/v2.0/token,
//     form-encoded; parameters scope, client_id, client_assertion_type
//     (urn:ietf:params:oauth:client-assertion-type:jwt-bearer), client_assertion and
//     grant_type=client_credentials; scope https://graph.microsoft.com/.default; success fields
//     token_type, expires_in, access_token; 400 error fields error, error_description,
//     error_codes, timestamp, trace_id, correlation_id; "When the token expires, repeat the
//     request"; no refresh token is issued in this flow.
//   - https://learn.microsoft.com/en-us/entra/identity-platform/certificate-credentials
//     assertion header alg "Should be PS256", typ JWT, x5t#S256 = base64url SHA-256 thumbprint of
//     the certificate's DER encoding; claims aud = the token endpoint, iss = sub = application
//     (client) ID, jti a GUID, nbf the current time, exp "5-10 minutes after nbf at most", iat.
//
// UNVERIFIED (not stated by the pages): whether RS256 or EC keys are accepted (we send PS256 with
// an RSA key only); whether a jti is checked for replay (we never reuse one); minimum RSA key size
// (we require 2048 bits); whether expires_in can be a string (we accept a number or a numeric
// string).
//
// Security: the private key is reached only through crypto.Signer, so it can live in a key vault
// or HSM. The assertion and the access token are never logged, never put in an error, and never
// recorded as evidence. The token endpoint must be https (loopback is allowed for tests only).

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// DefaultAuthority is the Microsoft Entra ID login host of the global cloud.
const DefaultAuthority = "https://login.microsoftonline.com"

// GraphDefaultScope requests every application permission admin-consented for the app on Graph.
const GraphDefaultScope = "https://graph.microsoft.com/.default"

const (
	assertionType     = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"
	assertionLifetime = 5 * time.Minute // the documented recommendation is 5-10 minutes at most
	defaultRefreshGap = 5 * time.Minute // renew this long before expires_in runs out
	maxTokenResponse  = 64 << 10
	minRSABits        = 2048
)

// ClientCredentials is a TokenSource that acquires app-only Graph tokens with the OAuth 2.0
// client-credentials grant and a certificate credential. It caches the token and renews it
// RefreshBefore its expiry. It is safe for concurrent use.
type ClientCredentials struct {
	// TenantID is the directory tenant (GUID or domain name). Required.
	TenantID string
	// ClientID is the application (client) ID. Required.
	ClientID string
	// Certificate is the registered X.509 certificate; its SHA-256 thumbprint goes in x5t#S256.
	Certificate *x509.Certificate
	// Key signs the assertion. It must hold the RSA private key matching Certificate.
	Key crypto.Signer
	// Authority defaults to DefaultAuthority. Scope defaults to GraphDefaultScope.
	Authority, Scope string
	// Client is the HTTP client for the token endpoint; nil means http.DefaultClient.
	Client *http.Client
	// RefreshBefore is how long before expiry a cached token is renewed (default 5 minutes).
	RefreshBefore time.Duration
	// Now and Rand are injectable for tests; nil means time.Now and crypto/rand.Reader.
	Now  func() time.Time
	Rand io.Reader

	mu      sync.Mutex
	token   string
	expires time.Time
}

var _ TokenSource = (*ClientCredentials)(nil)

// NewClientCredentials checks the configuration and returns a token source for Graph.
func NewClientCredentials(tenantID, clientID string, cert *x509.Certificate, key crypto.Signer) (*ClientCredentials, error) {
	c := &ClientCredentials{TenantID: tenantID, ClientID: clientID, Certificate: cert, Key: key}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *ClientCredentials) validate() error {
	if strings.TrimSpace(c.TenantID) == "" || strings.ContainsAny(c.TenantID, "/?#") {
		return errors.New("m365 auth: TenantID must be a tenant GUID or domain name")
	}
	if strings.TrimSpace(c.ClientID) == "" {
		return errors.New("m365 auth: ClientID is required")
	}
	if c.Certificate == nil || c.Key == nil {
		return errors.New("m365 auth: Certificate and Key are required")
	}
	pub, ok := c.Key.Public().(*rsa.PublicKey)
	if !ok {
		return errors.New("m365 auth: the key must be RSA (assertions are signed PS256)")
	}
	if pub.N.BitLen() < minRSABits {
		return fmt.Errorf("m365 auth: RSA key has %d bits; at least %d are required", pub.N.BitLen(), minRSABits)
	}
	certPub, ok := c.Certificate.PublicKey.(*rsa.PublicKey)
	if !ok || !certPub.Equal(pub) {
		return errors.New("m365 auth: the key does not match the certificate")
	}
	if _, err := c.tokenURL(); err != nil {
		return err
	}
	return nil
}

func (c *ClientCredentials) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *ClientCredentials) rand() io.Reader {
	if c.Rand != nil {
		return c.Rand
	}
	return rand.Reader
}

func (c *ClientCredentials) tokenURL() (string, error) {
	auth := c.Authority
	if auth == "" {
		auth = DefaultAuthority
	}
	u, err := url.Parse(strings.TrimRight(auth, "/"))
	if err != nil || u.Host == "" {
		return "", errors.New("m365 auth: Authority is not an absolute URL")
	}
	plainLoopback := u.Scheme == "http" && isLoopback(u.Hostname())
	if u.Scheme != "https" && !plainLoopback {
		return "", errors.New("m365 auth: Authority must use https")
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", errors.New("m365 auth: Authority must not carry a query, fragment or user info")
	}
	return u.String() + "/" + url.PathEscape(c.TenantID) + "/oauth2/v2.0/token", nil
}

// Token implements TokenSource. A cached token is returned until RefreshBefore its expiry.
func (c *ClientCredentials) Token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	gap := c.RefreshBefore
	if gap <= 0 {
		gap = defaultRefreshGap
	}
	if c.token != "" && c.now().Add(gap).Before(c.expires) {
		return c.token, nil
	}
	tok, exp, err := c.fetch(ctx)
	if err != nil {
		return "", err
	}
	c.token, c.expires = tok, exp
	return tok, nil
}

// Invalidate drops the cached token, for example after Graph answered 401.
func (c *ClientCredentials) Invalidate() {
	c.mu.Lock()
	c.token, c.expires = "", time.Time{}
	c.mu.Unlock()
}

func (c *ClientCredentials) fetch(ctx context.Context) (string, time.Time, error) {
	if err := c.validate(); err != nil {
		return "", time.Time{}, err
	}
	endpoint, _ := c.tokenURL()
	authority, _ := url.Parse(strings.TrimRight(firstNonEmptyString(c.Authority, DefaultAuthority), "/")) // checked by tokenURL
	if err := Endpoints().CheckURL(provider.RoleAuth, provider.OriginAuth, http.MethodPost, endpoint, authority.EscapedPath()); err != nil {
		return "", time.Time{}, err
	}
	issued := c.now()
	assertion, err := c.assertion(endpoint, issued)
	if err != nil {
		return "", time.Time{}, err
	}
	scope := c.Scope
	if scope == "" {
		scope = GraphDefaultScope
	}
	form := url.Values{
		"scope":                 {scope},
		"client_id":             {c.ClientID},
		"client_assertion_type": {assertionType},
		"client_assertion":      {assertion},
		"grant_type":            {"client_credentials"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("m365 auth: build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := noRedirects(c.Client).Do(req)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("m365 auth: token request: %w", redactURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponse+1))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("m365 auth: read token response: %w", err)
	}
	if len(body) > maxTokenResponse {
		return "", time.Time{}, errors.New("m365 auth: token response too large")
	}
	if resp.StatusCode != http.StatusOK {
		return "", time.Time{}, tokenError(resp.StatusCode, body)
	}
	var ok struct {
		TokenType   string          `json:"token_type"`
		ExpiresIn   json.RawMessage `json:"expires_in"`
		AccessToken string          `json:"access_token"`
	}
	if err := json.Unmarshal(body, &ok); err != nil {
		return "", time.Time{}, errors.New("m365 auth: token response is not JSON")
	}
	if !strings.EqualFold(ok.TokenType, "bearer") {
		return "", time.Time{}, fmt.Errorf("m365 auth: unexpected token_type %q", ok.TokenType)
	}
	if ok.AccessToken == "" {
		return "", time.Time{}, errors.New("m365 auth: token response has no access_token")
	}
	secs, err := parseExpiresIn(ok.ExpiresIn)
	if err != nil {
		return "", time.Time{}, err
	}
	return ok.AccessToken, issued.Add(time.Duration(secs) * time.Second), nil
}

// parseExpiresIn accepts a JSON number (as documented) or a numeric string.
func parseExpiresIn(raw json.RawMessage) (int64, error) {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("m365 auth: token response has no positive expires_in")
	}
	return n, nil
}

// tokenError reports the documented error fields only. error_description is cut short: it is
// server text and goes into logs.
func tokenError(status int, body []byte) error {
	var e struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
		Codes       []int  `json:"error_codes"`
		TraceID     string `json:"trace_id"`
		Correlation string `json:"correlation_id"`
	}
	if json.Unmarshal(body, &e) != nil || e.Error == "" {
		return fmt.Errorf("m365 auth: token endpoint answered HTTP %d", status)
	}
	desc := e.Description
	if i := strings.IndexAny(desc, "\r\n"); i >= 0 {
		desc = desc[:i]
	}
	if len(desc) > 200 {
		desc = desc[:200] + "…"
	}
	return fmt.Errorf("m365 auth: token endpoint answered HTTP %d: %s %v (trace %s, correlation %s): %s",
		status, e.Error, e.Codes, e.TraceID, e.Correlation, desc)
}

// assertion builds the signed client-assertion JWT (header alg PS256, typ JWT, x5t#S256).
func (c *ClientCredentials) assertion(aud string, now time.Time) (string, error) {
	thumb := sha256.Sum256(c.Certificate.Raw)
	header, err := json.Marshal(map[string]string{
		"alg": "PS256", "typ": "JWT", "x5t#S256": base64.RawURLEncoding.EncodeToString(thumb[:]),
	})
	if err != nil {
		return "", err
	}
	jti, err := newGUID(c.rand())
	if err != nil {
		return "", fmt.Errorf("m365 auth: jti: %w", err)
	}
	claims, err := json.Marshal(map[string]any{
		"aud": aud, "iss": c.ClientID, "sub": c.ClientID, "jti": jti,
		"nbf": now.Unix(), "iat": now.Unix(), "exp": now.Add(assertionLifetime).Unix(),
	})
	if err != nil {
		return "", err
	}
	signing := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	// PS256 (RFC 7518 §3.5): RSASSA-PSS with SHA-256, MGF1 SHA-256, salt length = hash length.
	sig, err := c.Key.Sign(c.rand(), digest[:], &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: crypto.SHA256})
	if err != nil {
		return "", fmt.Errorf("m365 auth: sign assertion: %w", err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// newGUID returns a random (version 4) GUID string.
func newGUID(r io.Reader) (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// ParseCertificateAndKey reads a PEM bundle holding one CERTIFICATE block and one RSA private key
// (PKCS #8 "PRIVATE KEY" or PKCS #1 "RSA PRIVATE KEY"), for example as fetched from a secrets
// manager. Encrypted PEM blocks are refused. The bytes are not retained.
func ParseCertificateAndKey(pemBytes []byte) (*x509.Certificate, crypto.Signer, error) {
	var cert *x509.Certificate
	var key crypto.Signer
	for rest := pemBytes; ; {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		if _, enc := blk.Headers["Proc-Type"]; enc {
			return nil, nil, errors.New("m365 auth: encrypted PEM is not supported")
		}
		switch blk.Type {
		case "CERTIFICATE":
			if cert != nil {
				continue // a chain may follow; the first certificate is the app's
			}
			c, err := x509.ParseCertificate(blk.Bytes)
			if err != nil {
				return nil, nil, fmt.Errorf("m365 auth: certificate: %w", err)
			}
			cert = c
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
			if err != nil {
				return nil, nil, errors.New("m365 auth: private key is not valid PKCS #8")
			}
			rk, ok := k.(*rsa.PrivateKey)
			if !ok {
				return nil, nil, errors.New("m365 auth: private key is not RSA")
			}
			key = rk
		case "RSA PRIVATE KEY":
			rk, err := x509.ParsePKCS1PrivateKey(blk.Bytes)
			if err != nil {
				return nil, nil, errors.New("m365 auth: private key is not valid PKCS #1")
			}
			key = rk
		}
	}
	if cert == nil || key == nil {
		return nil, nil, errors.New("m365 auth: PEM must contain a CERTIFICATE and an RSA private key")
	}
	return cert, key, nil
}

func firstNonEmptyString(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
