// Package m365 is EvidenceMesh's Microsoft 365 provider for Exchange Online mail, using only
// documented Microsoft Graph v1.0 endpoints.
//
// It implements provider.Provider for three evidence kinds: mail.folder, mail.message and
// mail.attachment. Seeding creates messages (drafts) in dedicated folders of one test mailbox;
// collection lists every folder with $top paging, follows @odata.nextLink exactly as returned,
// fetches attachments and hashes their content itself.
//
// Every behaviour relied on is cited in docs/providers/m365-mail.md (all sources accessed
// 2026-12-15). Behaviour the documentation does not state is marked UNVERIFIED there and in
// comments here; it must be checked against a live tenant before results are relied on.
//
// Security: the bearer token comes from an injected TokenSource and is only ever placed in the
// Authorization request header. Request headers are never recorded; only allow-listed response
// headers (provider.SafeResponseHeaders) and raw response bodies are kept as evidence.
// @odata.nextLink URLs are followed only when they point at the configured Graph origin, so a
// token is never sent to another host.
package m365

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// DefaultBaseURL is the Microsoft Graph v1.0 endpoint of the global service.
const DefaultBaseURL = "https://graph.microsoft.com/v1.0"

// Name is the provider name used in fixtures (metadata.provider) and ground truth.
const Name = "m365"

// TokenSource supplies an OAuth 2.0 bearer access token for Microsoft Graph. Acquiring the token
// (for example with the client-credentials flow and admin-consented application permissions) is
// the caller's job; this package never stores, logs or records the token.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// TokenFunc adapts a function to TokenSource.
type TokenFunc func(ctx context.Context) (string, error)

// Token implements TokenSource.
func (f TokenFunc) Token(ctx context.Context) (string, error) { return f(ctx) }

// Provider is the Microsoft Graph mail seeder and collector.
type Provider struct {
	// BaseURL is the Graph root including the version segment, e.g. DefaultBaseURL.
	BaseURL string
	// Mailbox is the user id or userPrincipalName of the dedicated test mailbox.
	Mailbox string
	// Tenant is a label recorded in ground truth (never a secret).
	Tenant string
	// Tokens supplies the bearer token for every request.
	Tokens TokenSource
	// Client is the HTTP client; nil means http.DefaultClient.
	Client *http.Client
	// MaxRetries is the number of retries after the first attempt for throttled (429) or
	// unavailable responses. 0 disables retries.
	MaxRetries int
	// MaxRetryAfter caps how long the provider is willing to wait for one Retry-After. A longer
	// Retry-After fails the run instead of waiting (it is still recorded as evidence).
	MaxRetryAfter time.Duration
	// Backoff is used when a retryable response carries no usable Retry-After header
	// (https://learn.microsoft.com/graph/throttling recommends exponential backoff then).
	Backoff func(attempt int) time.Duration
	// Sleep waits for d or until ctx is done. Nil means a real timer. Tests inject a recorder.
	Sleep func(ctx context.Context, d time.Duration) error
	// FolderSuffix is appended to the display name of every seeded folder so that repeated
	// seeding runs in one mailbox do not collide (for example a run ID). Optional.
	FolderSuffix string
}

var _ provider.Provider = (*Provider)(nil)

// New returns a provider with conservative defaults: 5 retries, at most 120 s per Retry-After,
// exponential backoff from 1 s when no Retry-After is sent.
func New(baseURL, mailbox string, tokens TokenSource) *Provider {
	return &Provider{
		BaseURL: baseURL, Mailbox: mailbox, Tokens: tokens, MaxRetries: 5, MaxRetryAfter: 120 * time.Second,
		Backoff: func(n int) time.Duration { return time.Duration(1<<min(n-1, 6)) * time.Second },
	}
}

// Name implements provider.Provider.
func (p *Provider) Name() string { return Name }

// Catalogue implements provider.Provider.
func (p *Provider) Catalogue() model.Catalogue { return Catalogue() }

func (p *Provider) client() *http.Client { return noRedirects(p.Client) }

// noRedirects returns a copy of c (nil: http.DefaultClient) that never follows a redirect, so a
// bearer token or a client assertion is only ever sent to the origin it was checked against
// (nextLink is followed only after the same-origin check). A 3xx is an unexpected status.
func noRedirects(c *http.Client) *http.Client {
	if c == nil {
		c = http.DefaultClient
	}
	cp := *c
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &cp
}

// userPath returns "/users/{mailbox}" followed by escaped segments. Graph IDs are opaque and may
// contain characters such as '/', '+' or '=' (UNVERIFIED for every ID form), so each segment is
// path-escaped.
func (p *Provider) userPath(segs ...string) string {
	var b strings.Builder
	b.WriteString(strings.TrimRight(p.BaseURL, "/"))
	b.WriteString("/users/")
	b.WriteString(url.PathEscape(p.Mailbox))
	for _, s := range segs {
		b.WriteByte('/')
		if s == "$value" {
			b.WriteString(s)
			continue
		}
		b.WriteString(url.PathEscape(s))
	}
	return b.String()
}

// exchange is one HTTP request/response pair, as recorded.
type exchange struct {
	method   string
	endpoint string // path + query, never credentials or host
	status   int
	body     []byte
	header   http.Header
	started  time.Time
	elapsed  time.Duration
}

// Prefer header values sent by this provider.
const (
	// preferImmutableID keeps message and attachment IDs stable across folder moves
	// (https://learn.microsoft.com/graph/outlook-immutable-id). It applies only to the request
	// that carries it, so it is sent on every request.
	preferImmutableID = `IdType="ImmutableId"`
	// preferTextBody asks for body content as text
	// (https://learn.microsoft.com/graph/outlook-create-send-messages); a successful response
	// echoes it in Preference-Applied.
	preferTextBody = `outlook.body-content-type="text"`
)

// sameOrigin reports whether raw has the scheme and host of the configured BaseURL.
func (p *Provider) sameOrigin(raw string) error {
	base, err := url.Parse(p.BaseURL)
	if err != nil {
		return fmt.Errorf("m365: bad BaseURL: %w", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("m365: bad URL: %w", err)
	}
	if !strings.EqualFold(u.Scheme, base.Scheme) || !strings.EqualFold(u.Host, base.Host) {
		return fmt.Errorf("m365: refusing to send credentials to %s://%s (configured Graph origin is %s://%s)", u.Scheme, u.Host, base.Scheme, base.Host)
	}
	// A bearer token must never travel unencrypted. Plain http is allowed only to a loopback
	// address (the contract-test fake).
	if !strings.EqualFold(u.Scheme, "https") && !isLoopback(u.Hostname()) {
		return fmt.Errorf("m365: refusing to send credentials over %s to %s (https required)", u.Scheme, u.Host)
	}
	return nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// maxResponseBytes bounds one response body. A larger response is an error, never silently
// truncated: a truncated page or attachment would be recorded as if it were complete.
var maxResponseBytes int64 = 64 << 20 // a variable only so tests can lower it

// send performs one request for role. rawURL is used verbatim (it may be an @odata.nextLink).
// It is refused before anything is sent unless it is on the allow-list for role (FR-REC-02).
func (p *Provider) send(ctx context.Context, role provider.Role, method, rawURL string, body []byte, prefer ...string) (*exchange, error) {
	if p.Tokens == nil {
		return nil, errors.New("m365: no TokenSource configured")
	}
	if err := p.sameOrigin(rawURL); err != nil {
		return nil, err
	}
	base, _ := url.Parse(p.BaseURL) // parsed by sameOrigin
	if err := Endpoints().CheckURL(role, provider.OriginAPI, method, rawURL, base.EscapedPath()); err != nil {
		return nil, err
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
	if err != nil {
		return nil, fmt.Errorf("m365: build request: %w", err)
	}
	tok, err := p.Tokens.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("m365: token source: %w", err) // the token itself is never in an error
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Add("Prefer", preferImmutableID)
	for _, v := range prefer {
		req.Header.Add("Prefer", v)
	}
	ex := &exchange{method: method, endpoint: req.URL.RequestURI(), started: time.Now()}
	resp, err := p.client().Do(req)
	ex.elapsed = time.Since(ex.started)
	if err != nil {
		return nil, fmt.Errorf("m365: %s %s: %w", method, ex.endpoint, redactURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	ex.status, ex.header = resp.StatusCode, resp.Header
	ex.body, err = io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return ex, fmt.Errorf("m365: read %s: %w", ex.endpoint, err)
	}
	if int64(len(ex.body)) > maxResponseBytes {
		return nil, fmt.Errorf("m365: %s: response larger than %d bytes; refusing to record a truncated body", ex.endpoint, maxResponseBytes)
	}
	return ex, nil
}

// redactURLError strips the URL from *url.Error (it holds no credentials, but keeps messages short
// and avoids echoing query strings twice).
func redactURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// retryDelay returns how long to wait before the next attempt: the Retry-After value in seconds
// (https://learn.microsoft.com/graph/throttling: "Wait the number of seconds specified in the
// Retry-After header"), an HTTP-date Retry-After (RFC 9110 form; not shown in Graph docs, accepted
// defensively), or Backoff when the header is absent or unusable.
// Whether Retry-After was present stays visible in the recorded response headers.
func (p *Provider) retryDelay(h http.Header, attempt int) time.Duration {
	if v := strings.TrimSpace(h.Get("Retry-After")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return time.Duration(n) * time.Second
		}
		if t, err := http.ParseTime(v); err == nil {
			return max(time.Until(t), 0)
		}
	}
	if p.Backoff != nil {
		return p.Backoff(attempt)
	}
	return 0
}

func (p *Provider) sleep(ctx context.Context, d time.Duration) error {
	if p.Sleep != nil {
		return p.Sleep(ctx, d)
	}
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// graphError is the documented error body: {"error":{"code","message"}}
// (https://learn.microsoft.com/graph/errors).
type graphError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// describeError renders a non-2xx response for an error message. Only the documented code and
// message are used; the body is not echoed (it is in the capture store).
func describeError(ex *exchange) string {
	var ge graphError
	if json.Unmarshal(ex.body, &ge) == nil && ge.Error.Code != "" {
		return fmt.Sprintf("HTTP %d %s: %s", ex.status, ge.Error.Code, clip(ge.Error.Message, 200))
	}
	return fmt.Sprintf("HTTP %d", ex.status)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
