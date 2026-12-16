package gmail

// Service-account TokenSource with domain-wide delegation: the OAuth 2.0 JWT bearer grant
// (RFC 7523) against Google's token endpoint.
//
// Source (accessed 2026-12-15): https://developers.google.com/identity/protocols/oauth2/service-account
// ("Preparing to make an authorized API call" → HTTP/REST):
//   - JWT header: "alg" mandatory, only value RS256; "typ" mandatory, only value JWT; "kid"
//     optional, the ID of the service account key used to sign the JWT.
//   - Claims: iss = the service account's email address; scope = "A space-delimited list of the
//     permissions that the application requests"; aud = "When making an access token request this
//     value is always https://oauth2.googleapis.com/token"; exp "has a maximum of 1 hour after the
//     issued time"; iat = seconds since the epoch; sub = "The email address of the user for which
//     the application is requesting delegated access" (domain-wide delegation).
//   - Encoding: header, claim set and signature are base64url, joined with "."; the JWT "must be
//     Base64-encoded, without newlines or padding equal signs" (error table); signature is
//     SHA256withRSA over "{header}.{claims}".
//   - Token request: HTTPS POST to https://oauth2.googleapis.com/token, Content-Type
//     application/x-www-form-urlencoded, grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer,
//     assertion=<JWT>.
//   - Response: access_token, scope, token_type (Bearer), expires_in (seconds). "Access tokens can
//     be reused during the duration window specified by the expires_in value"; then a new JWT is
//     made and a new token requested. No refresh token.
//   - Errors: OAuth error codes such as invalid_grant, unauthorized_client, access_denied,
//     invalid_scope, admin_policy_enforced, with a description (JWT error table).
//
// UNVERIFIED (not stated on the page): the exact JSON shape of an error response (the provider
// reads "error" and "error_description", the RFC 6749 §5.2 names); whether expires_in can be a
// string (both are accepted); a minimum RSA key size (2048 bits required here, the documented
// default key size in https://docs.cloud.google.com/iam/docs/keys-create-delete).
//
// Security: the private key is reached only through crypto.Signer, so it can live in a key vault,
// HSM or remote signer. The JWT and the access token are never logged, never put in an error, and
// never recorded as evidence. The token endpoint must be https (loopback is allowed for tests).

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
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// DefaultTokenURL is Google's OAuth 2.0 token endpoint; it is also the required "aud" claim.
const DefaultTokenURL = "https://oauth2.googleapis.com/token" //nolint:gosec // G101: a public endpoint URL, not a credential

// Scopes (DocScopes, DocDiscovery). The defaults are the least-privileged scopes listed on the
// Gmail scopes page that cover every method each role calls:
//   - Seeder: insert, labels.create, trash, untrash, modify, get, getProfile. ScopeModify is the
//     only scope on the scopes page accepted by all of them; unlike https://mail.google.com/ it
//     "does not allow immediate, permanent deletion, bypassing the trash".
//   - Collector: list, get (full/raw), attachments.get, labels.get, getProfile, history.list.
//     ScopeReadonly ("View your email messages and settings") is accepted by all of them.
//
// The v1 Discovery document (revision 20261210) also lists narrower scopes (gmail.messages,
// gmail.messages.readonly, gmail.labels.create, gmail.labels.readonly, …) that are not on the
// scopes page; whether they can be granted through domain-wide delegation is UNVERIFIED, so they
// are not the default.
const (
	ScopeModify   = "https://www.googleapis.com/auth/gmail.modify"
	ScopeReadonly = "https://www.googleapis.com/auth/gmail.readonly"
)

// SeederScopes and CollectorScopes are the default scope sets of the two roles.
var (
	SeederScopes    = []string{ScopeModify}
	CollectorScopes = []string{ScopeReadonly}
)

const (
	jwtBearerGrant    = "urn:ietf:params:oauth:grant-type:jwt-bearer" //nolint:gosec // G101: the RFC 7523 grant-type name, not a credential
	assertionLifetime = time.Hour                                     // documented maximum: "a maximum of 1 hour after the issued time"
	defaultRefreshGap = 5 * time.Minute
	maxTokenResponse  = 64 << 10
	minRSABits        = 2048
)

// ServiceAccount is a TokenSource that acquires Gmail access tokens for one impersonated user
// with the JWT bearer grant and domain-wide delegation. It caches the token and renews it
// RefreshBefore its expiry. It is safe for concurrent use.
type ServiceAccount struct {
	// Email is the service account's email address (the "iss" claim). Required.
	Email string
	// Subject is the Workspace user to impersonate (the "sub" claim): the test mailbox. Required.
	Subject string
	// Scopes are requested in the "scope" claim, space-delimited. Required.
	Scopes []string
	// Key signs the JWT (RS256). It must be an RSA key of at least 2048 bits.
	Key crypto.Signer
	// KeyID is the optional "kid" header: the service account key ID.
	KeyID string
	// TokenURL defaults to DefaultTokenURL. The "aud" claim is always DefaultTokenURL, as
	// documented, whatever endpoint the request goes to (tests use a loopback server).
	TokenURL string
	// Client is the HTTP client for the token endpoint; nil means http.DefaultClient.
	Client *http.Client
	// RefreshBefore is how long before expiry a cached token is renewed (default 5 minutes).
	RefreshBefore time.Duration
	// Now is injectable for tests; nil means time.Now.
	Now func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
	// granted is the scope field of the last token response (grantedFromResponse: it was present).
	granted             []string
	grantedFromResponse bool
}

var _ TokenSource = (*ServiceAccount)(nil)

// NewServiceAccount checks the configuration and returns a token source.
func NewServiceAccount(email, subject string, scopes []string, key crypto.Signer, keyID string) (*ServiceAccount, error) {
	s := &ServiceAccount{Email: email, Subject: subject, Scopes: scopes, Key: key, KeyID: keyID}
	if err := s.validate(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *ServiceAccount) validate() error {
	if !isAddress(s.Email) {
		return errors.New("gmail auth: Email must be the service account's email address")
	}
	if !isAddress(s.Subject) {
		return errors.New("gmail auth: Subject must be the email address of the user to impersonate")
	}
	if len(s.Scopes) == 0 {
		return errors.New("gmail auth: at least one scope is required")
	}
	for _, sc := range s.Scopes {
		if sc == "" || strings.ContainsAny(sc, " ,\t\r\n") {
			return fmt.Errorf("gmail auth: scope %q must be one non-empty token (scopes are joined with spaces)", sc)
		}
	}
	if s.Key == nil {
		return errors.New("gmail auth: Key is required")
	}
	pub, ok := s.Key.Public().(*rsa.PublicKey)
	if !ok {
		return errors.New("gmail auth: the key must be RSA (the JWT is signed RS256)")
	}
	if pub.N.BitLen() < minRSABits {
		return fmt.Errorf("gmail auth: RSA key has %d bits; at least %d are required", pub.N.BitLen(), minRSABits)
	}
	_, err := s.tokenURL()
	return err
}

func isAddress(a string) bool {
	p, err := mail.ParseAddress(a)
	return err == nil && p.Name == "" && p.Address == a
}

func (s *ServiceAccount) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *ServiceAccount) tokenURL() (string, error) {
	raw := s.TokenURL
	if raw == "" {
		raw = DefaultTokenURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("gmail auth: TokenURL is not an absolute URL")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !isLoopback(u.Hostname())) {
		return "", errors.New("gmail auth: TokenURL must use https")
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", errors.New("gmail auth: TokenURL must not carry a query, fragment or user info")
	}
	return u.String(), nil
}

// Token implements TokenSource. A cached token is returned until RefreshBefore its expiry.
func (s *ServiceAccount) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	gap := s.RefreshBefore
	if gap <= 0 {
		gap = defaultRefreshGap
	}
	if s.token != "" && s.now().Add(gap).Before(s.expires) {
		return s.token, nil
	}
	tok, exp, scope, err := s.fetch(ctx)
	if err != nil {
		return "", err
	}
	s.token, s.expires = tok, exp
	s.granted, s.grantedFromResponse = nil, scope != nil
	if scope != nil {
		s.granted = splitGranted(*scope)
	}
	return tok, nil
}

// Invalidate drops the cached token, for example after the Gmail API answered 401.
func (s *ServiceAccount) Invalidate() {
	s.mu.Lock()
	s.token, s.expires = "", time.Time{}
	s.mu.Unlock()
}

func (s *ServiceAccount) fetch(ctx context.Context) (string, time.Time, *string, error) {
	if err := s.validate(); err != nil {
		return "", time.Time{}, nil, err
	}
	endpoint, _ := s.tokenURL()
	if err := Endpoints().CheckURL(provider.RoleAuth, provider.OriginAuth, http.MethodPost, endpoint, ""); err != nil {
		return "", time.Time{}, nil, err
	}
	issued := s.now()
	assertion, err := s.assertion(issued)
	if err != nil {
		return "", time.Time{}, nil, err
	}
	form := url.Values{"grant_type": {jwtBearerGrant}, "assertion": {assertion}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", time.Time{}, nil, fmt.Errorf("gmail auth: build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := noRedirects(s.Client).Do(req)
	if err != nil {
		return "", time.Time{}, nil, fmt.Errorf("gmail auth: token request: %w", redactURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponse+1))
	if err != nil {
		return "", time.Time{}, nil, fmt.Errorf("gmail auth: read token response: %w", err)
	}
	if len(body) > maxTokenResponse {
		return "", time.Time{}, nil, errors.New("gmail auth: token response too large")
	}
	if resp.StatusCode != http.StatusOK {
		return "", time.Time{}, nil, tokenError(resp.StatusCode, body)
	}
	var ok struct {
		AccessToken string          `json:"access_token"`
		TokenType   string          `json:"token_type"`
		ExpiresIn   json.RawMessage `json:"expires_in"`
		Scope       *string         `json:"scope"`
	}
	if err := json.Unmarshal(body, &ok); err != nil {
		return "", time.Time{}, nil, errors.New("gmail auth: token response is not JSON")
	}
	if !strings.EqualFold(ok.TokenType, "bearer") {
		return "", time.Time{}, nil, fmt.Errorf("gmail auth: unexpected token_type %q", clip(ok.TokenType, 20))
	}
	if ok.AccessToken == "" {
		return "", time.Time{}, nil, errors.New("gmail auth: token response has no access_token")
	}
	secs, err := parseExpiresIn(ok.ExpiresIn)
	if err != nil {
		return "", time.Time{}, nil, err
	}
	return ok.AccessToken, issued.Add(time.Duration(secs) * time.Second), ok.Scope, nil
}

// parseExpiresIn accepts a JSON number (as in the documented example) or a numeric string.
func parseExpiresIn(raw json.RawMessage) (int64, error) {
	str := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	n, err := strconv.ParseInt(str, 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("gmail auth: token response has no positive expires_in")
	}
	return n, nil
}

// tokenError reports the OAuth error code and the first line of its description, cut short: it is
// server text and goes into logs.
func tokenError(status int, body []byte) error {
	var e struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if json.Unmarshal(body, &e) != nil || e.Error == "" {
		return fmt.Errorf("gmail auth: token endpoint answered HTTP %d", status)
	}
	return fmt.Errorf("gmail auth: token endpoint answered HTTP %d: %s: %s", status, clip(oneLine(e.Error), 60), clip(oneLine(e.Description), 200))
}

// assertion builds the signed JWT: header {alg RS256, typ JWT[, kid]}, claims {iss, sub, scope,
// aud, iat, exp}, all base64url without padding.
func (s *ServiceAccount) assertion(now time.Time) (string, error) {
	h := map[string]string{"alg": "RS256", "typ": "JWT"}
	if s.KeyID != "" {
		h["kid"] = s.KeyID
	}
	header, err := json.Marshal(h)
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{
		"iss": s.Email, "sub": s.Subject, "scope": strings.Join(s.Scopes, " "), "aud": DefaultTokenURL,
		"iat": now.Unix(), "exp": now.Add(assertionLifetime).Unix(),
	})
	if err != nil {
		return "", err
	}
	signing := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	// RS256 (RFC 7518 §3.3): RSASSA-PKCS1-v1_5 with SHA-256.
	sig, err := s.Key.Sign(rand.Reader, digest[:], crypto.SHA256)
	if err != nil {
		return "", fmt.Errorf("gmail auth: sign assertion: %w", err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// ServiceAccountKey is what ParseServiceAccountKey extracts from a JSON key file. It holds no
// private key bytes, only a signer.
type ServiceAccountKey struct {
	Email string
	KeyID string
	Key   crypto.Signer
}

// ParseServiceAccountKey reads a service account JSON key file (fields "type", "private_key_id",
// "private_key", "client_email", "token_uri", …, per
// https://docs.cloud.google.com/iam/docs/keys-create-delete), for example as fetched from a
// secrets manager. The private key must be an unencrypted PKCS #8 RSA key in PEM form (UNVERIFIED:
// the page shows the field but not its encoding; Google's key files carry "BEGIN PRIVATE KEY").
// A token_uri other than DefaultTokenURL is refused so a tampered file cannot redirect the
// assertion. The input bytes are not retained, and no error repeats any of them.
func ParseServiceAccountKey(jsonKey []byte) (*ServiceAccountKey, error) {
	var f struct {
		Type         string `json:"type"`
		PrivateKeyID string `json:"private_key_id"`
		PrivateKey   string `json:"private_key"`
		ClientEmail  string `json:"client_email"`
		TokenURI     string `json:"token_uri"`
	}
	if err := json.Unmarshal(jsonKey, &f); err != nil {
		return nil, errors.New("gmail auth: key file is not JSON")
	}
	if f.Type != "service_account" {
		return nil, errors.New("gmail auth: key file type is not service_account")
	}
	if f.TokenURI != "" && f.TokenURI != DefaultTokenURL {
		return nil, errors.New("gmail auth: key file token_uri is not " + DefaultTokenURL)
	}
	if !isAddress(f.ClientEmail) {
		return nil, errors.New("gmail auth: key file has no valid client_email")
	}
	blk, _ := pem.Decode([]byte(f.PrivateKey))
	if blk == nil || blk.Type != "PRIVATE KEY" {
		return nil, errors.New("gmail auth: private_key is not a PEM \"PRIVATE KEY\" block")
	}
	if _, enc := blk.Headers["Proc-Type"]; enc {
		return nil, errors.New("gmail auth: encrypted PEM is not supported")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, errors.New("gmail auth: private_key is not valid PKCS #8")
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("gmail auth: private_key is not RSA")
	}
	return &ServiceAccountKey{Email: f.ClientEmail, KeyID: f.PrivateKeyID, Key: rk}, nil
}
