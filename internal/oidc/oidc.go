// Package oidc is a small OpenID Connect relying-party client for the authorization code flow
// with PKCE, written on the standard library only (ADR-0010).
//
// It does what emserver needs and nothing more:
//   - discovery from <issuer>/.well-known/openid-configuration (OpenID Connect Discovery 1.0 §4),
//     where the document's issuer must equal the configured issuer exactly (§4.3);
//   - endpoints must be https, except on loopback hosts (used by tests);
//   - the JWKS is fetched once and cached; an unknown key ID triggers at most one refetch a minute;
//   - the token request authenticates with client_secret_basic (RFC 6749 §2.3.1) and sends the
//     PKCE code_verifier (RFC 7636);
//   - ID tokens are validated per OpenID Connect Core 1.0 §3.1.3.7, with an algorithm allow-list
//     of RS256 and ES256 only (see VerifyIDToken).
//
// Every response body read is capped (MaxBodyBytes), every request has a timeout, and redirects to
// another host (or scheme) are not followed. The client keeps no access or refresh token.
package oidc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Limits.
const (
	MaxBodyBytes       = 1 << 20          // any response body from the IdP
	DefaultTimeout     = 10 * time.Second // per HTTP request to the IdP
	JWKSRefetchMinimum = time.Minute      // at most one JWKS refetch per minute on an unknown kid
	ClockSkew          = 2 * time.Minute  // tolerance for exp and iat
	discoveryRetry     = 10 * time.Second // after a failed discovery, callers get the cached error
	maxRedirects       = 3
)

// DefaultScopes are requested at sign-in.
var DefaultScopes = []string{"openid", "email", "profile"}

// Config configures a Provider.
type Config struct {
	Issuer       string // exact issuer identifier, e.g. https://accounts.google.com
	ClientID     string
	ClientSecret string // sent with client_secret_basic; never logged
	RedirectURL  string // registered redirect URI (…/auth/callback)
	Scopes       []string
	// HTTPClient is copied; its CheckRedirect is replaced by a same-host policy and a zero
	// Timeout becomes DefaultTimeout. Default: a new client.
	HTTPClient *http.Client
	// Now is the clock used for token validation and the JWKS refetch limit (default time.Now).
	Now func() time.Time
}

// Metadata is the subset of the provider configuration document the client uses.
type Metadata struct {
	Issuer                  string   `json:"issuer"`
	AuthorizationEndpoint   string   `json:"authorization_endpoint"`
	TokenEndpoint           string   `json:"token_endpoint"`
	JWKSURI                 string   `json:"jwks_uri"`
	SigningAlgs             []string `json:"id_token_signing_alg_values_supported"`
	TokenEndpointAuthMethod []string `json:"token_endpoint_auth_methods_supported"`
	CodeChallengeMethods    []string `json:"code_challenge_methods_supported"`
}

// Provider is a relying-party client for one issuer. It is safe for concurrent use.
type Provider struct {
	cfg    Config
	client *http.Client

	mu          sync.Mutex
	meta        *Metadata
	discErr     error
	discAt      time.Time
	keys        map[string]*jwk
	keysAt      time.Time
	keysFetched int
}

// New checks cfg and returns a provider. It does not contact the issuer; Discover does.
func New(cfg Config) (*Provider, error) {
	if _, err := CheckURL(cfg.Issuer); err != nil {
		return nil, fmt.Errorf("oidc: issuer: %w", err)
	}
	if u, _ := url.Parse(cfg.Issuer); u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("oidc: issuer must not have a query or fragment")
	}
	if cfg.ClientID == "" {
		return nil, errors.New("oidc: client ID is required")
	}
	if cfg.ClientSecret == "" {
		return nil, errors.New("oidc: client secret is required")
	}
	ru, err := CheckURL(cfg.RedirectURL)
	if err != nil {
		return nil, fmt.Errorf("oidc: redirect URL: %w", err)
	}
	if ru.RawQuery != "" || ru.Fragment != "" {
		return nil, errors.New("oidc: redirect URL must not have a query or fragment")
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = DefaultScopes
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	c := &http.Client{}
	if cfg.HTTPClient != nil {
		cp := *cfg.HTTPClient
		c = &cp
	}
	if c.Timeout == 0 {
		c.Timeout = DefaultTimeout
	}
	c.CheckRedirect = sameHostRedirect
	return &Provider{cfg: cfg, client: c}, nil
}

// Issuer returns the configured issuer.
func (p *Provider) Issuer() string { return p.cfg.Issuer }

// sameHostRedirect follows at most maxRedirects redirects, and only to the same scheme and host.
func sameHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return errors.New("oidc: too many redirects")
	}
	if req.URL.Scheme != via[0].URL.Scheme || !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		return fmt.Errorf("oidc: refusing redirect to another host or scheme (%s)", req.URL.Redacted())
	}
	return nil
}

// IsLoopbackHost reports whether host (without port) is localhost or a loopback IP address.
func IsLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	return ip != nil && ip.IsLoopback()
}

// CheckURL parses an absolute URL that must be https, or http on a loopback host. It refuses
// user information in the URL.
func CheckURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, errors.New("URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("malformed URL: %w", err)
	}
	if u.Host == "" || u.Opaque != "" {
		return nil, fmt.Errorf("%q is not an absolute URL", raw)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%q must not contain user information", raw)
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && IsLoopbackHost(u.Hostname()):
	default:
		return nil, fmt.Errorf("%q must use https (http is allowed on loopback hosts only)", raw)
	}
	return u, nil
}

// Discover fetches and checks the provider configuration if it has not been loaded yet. After a
// failure, calls within 10 seconds return the same error without contacting the issuer.
func (p *Provider) Discover(ctx context.Context) (*Metadata, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.meta != nil {
		return p.meta, nil
	}
	if p.discErr != nil && p.cfg.Now().Sub(p.discAt) < discoveryRetry {
		return nil, p.discErr
	}
	m, err := p.discover(ctx)
	p.discAt = p.cfg.Now()
	if err != nil {
		p.discErr = err
		return nil, err
	}
	p.meta, p.discErr = m, nil
	return m, nil
}

func (p *Provider) discover(ctx context.Context) (*Metadata, error) {
	wellKnown := strings.TrimSuffix(p.cfg.Issuer, "/") + "/.well-known/openid-configuration"
	b, err := p.get(ctx, wellKnown)
	if err != nil {
		return nil, fmt.Errorf("oidc: discovery: %w", err)
	}
	var m Metadata
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("oidc: discovery: malformed document: %w", err)
	}
	if m.Issuer != p.cfg.Issuer {
		return nil, fmt.Errorf("oidc: discovery: issuer %q does not equal the configured issuer %q", m.Issuer, p.cfg.Issuer)
	}
	for name, v := range map[string]string{"authorization_endpoint": m.AuthorizationEndpoint, "token_endpoint": m.TokenEndpoint, "jwks_uri": m.JWKSURI} {
		if _, err := CheckURL(v); err != nil {
			return nil, fmt.Errorf("oidc: discovery: %s: %w", name, err)
		}
	}
	if len(m.SigningAlgs) > 0 && !contains(m.SigningAlgs, AlgRS256) && !contains(m.SigningAlgs, AlgES256) {
		return nil, fmt.Errorf("oidc: discovery: the provider signs ID tokens with %v; only RS256 and ES256 are accepted", m.SigningAlgs)
	}
	// OpenID Connect Discovery 1.0 §3: when omitted, the default is client_secret_basic.
	if len(m.TokenEndpointAuthMethod) > 0 && !contains(m.TokenEndpointAuthMethod, "client_secret_basic") {
		return nil, errors.New("oidc: discovery: the token endpoint does not support client_secret_basic")
	}
	// Many providers omit code_challenge_methods_supported (Microsoft Entra ID does); when it is
	// present it must include S256.
	if len(m.CodeChallengeMethods) > 0 && !contains(m.CodeChallengeMethods, "S256") {
		return nil, errors.New("oidc: discovery: the provider does not support PKCE S256")
	}
	return &m, nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// get fetches a JSON document with a bounded body.
func (p *Provider) get(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := readBounded(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", req.URL.Redacted(), resp.StatusCode)
	}
	return b, nil
}

func readBounded(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxBodyBytes {
		return nil, fmt.Errorf("response body larger than %d bytes", MaxBodyBytes)
	}
	return b, nil
}

// RandomString returns the unpadded base64url encoding of n random bytes.
func RandomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("oidc: random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// PKCE returns a new code verifier (32 random bytes, 43 characters, RFC 7636 §4.1) and its S256
// code challenge (BASE64URL(SHA256(verifier)), §4.2).
func PKCE() (verifier, challenge string, err error) {
	verifier, err = RandomString(32)
	if err != nil {
		return "", "", err
	}
	return verifier, S256(verifier), nil
}

// S256 is the RFC 7636 S256 transformation.
func S256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthCodeURL returns the authorization request URL (OpenID Connect Core 1.0 §3.1.2.1).
func (p *Provider) AuthCodeURL(ctx context.Context, state, nonce, challenge string) (string, error) {
	m, err := p.Discover(ctx)
	if err != nil {
		return "", err
	}
	u, _ := url.Parse(m.AuthorizationEndpoint) // checked by discover
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", p.cfg.ClientID)
	q.Set("redirect_uri", p.cfg.RedirectURL)
	q.Set("scope", strings.Join(p.cfg.Scopes, " "))
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// TokenError is an error response from the token endpoint (RFC 6749 §5.2). Code is reduced to a
// safe character set so it can be logged; the description is not kept.
type TokenError struct {
	Status int
	Code   string
}

func (e *TokenError) Error() string {
	return fmt.Sprintf("oidc: token endpoint answered HTTP %d (error %q)", e.Status, e.Code)
}

// Exchange redeems an authorization code at the token endpoint with client_secret_basic and the
// PKCE verifier, and returns the raw ID token. Access and refresh tokens are discarded.
func (p *Provider) Exchange(ctx context.Context, code, verifier string) (string, error) {
	m, err := p.Discover(ctx)
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {p.cfg.RedirectURL},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	// RFC 6749 §2.3.1: both values are form-urlencoded before HTTP Basic.
	req.SetBasicAuth(url.QueryEscape(p.cfg.ClientID), url.QueryEscape(p.cfg.ClientSecret))
	resp, err := p.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("oidc: token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := readBounded(resp.Body)
	if err != nil {
		return "", fmt.Errorf("oidc: token response: %w", err)
	}
	var tr struct {
		IDToken   string `json:"id_token"`
		TokenType string `json:"token_type"`
		Error     string `json:"error"`
	}
	jerr := json.Unmarshal(b, &tr)
	if resp.StatusCode != http.StatusOK {
		return "", &TokenError{Status: resp.StatusCode, Code: safeCode(tr.Error)}
	}
	if jerr != nil {
		return "", fmt.Errorf("oidc: token response is not JSON: %w", jerr)
	}
	if tr.IDToken == "" {
		return "", errors.New("oidc: token response has no id_token")
	}
	if !strings.EqualFold(tr.TokenType, "Bearer") {
		return "", fmt.Errorf("oidc: token response has token_type %q, want Bearer", safeCode(tr.TokenType))
	}
	return tr.IDToken, nil
}

// safeCode keeps an OAuth error code loggable: RFC 6749 error codes are short ASCII words.
func safeCode(s string) string {
	if len(s) > 64 {
		s = s[:64]
	}
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.' {
			return r
		}
		return '?'
	}, s)
}
