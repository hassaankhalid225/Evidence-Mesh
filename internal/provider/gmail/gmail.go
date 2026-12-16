// Package gmail is EvidenceMesh's Google Workspace Gmail provider, using only documented Gmail
// API v1 REST endpoints.
//
// It implements provider.Provider for three evidence kinds: mail.label (the container),
// mail.message and mail.attachment. Seeding creates one user label per fixture container and
// inserts RFC 2822 messages built from the fixture into one test mailbox with
// users.messages.insert (multipart upload, internalDateSource=receivedTime). Lifecycle steps use
// users.messages.trash / untrash (delete / restore) and users.messages.modify (move = swap the
// container label). Collection lists each label with users.messages.list, follows nextPageToken,
// reads every message with users.messages.get (format=full, or format=raw for the "list-raw"
// method) and downloads attachment content with users.messages.attachments.get, hashing it itself.
//
// Every behaviour relied on is cited in docs/providers/gmail-messages.md (all sources accessed
// 2026-12-15). Behaviour the documentation does not state is marked UNVERIFIED there and in
// comments here; it must be checked against a live tenant before results are relied on.
//
// Security: the bearer token comes from an injected TokenSource and is only ever placed in the
// Authorization request header. Request headers are never recorded; only allow-listed response
// headers (provider.SafeResponseHeaders) and raw response bodies are kept as evidence. Requests
// go only to the configured Gmail API origin, over https (plain http only to loopback, for tests).
package gmail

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

// DefaultBaseURL is the Gmail API root ("rootUrl" of the v1 Discovery document, DocDiscovery).
// REST paths start with /gmail/v1/ and media uploads with /upload/gmail/v1/ (DocInsert).
const DefaultBaseURL = "https://gmail.googleapis.com"

// Name is the provider name used in fixtures (metadata.provider) and ground truth.
const Name = "gmail"

// TokenSource supplies an OAuth 2.0 bearer access token for the Gmail API. ServiceAccount (token.go)
// implements it with the JWT bearer grant and domain-wide delegation; this package never stores,
// logs or records the token.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// TokenFunc adapts a function to TokenSource.
type TokenFunc func(ctx context.Context) (string, error)

// Token implements TokenSource.
func (f TokenFunc) Token(ctx context.Context) (string, error) { return f(ctx) }

// Provider is the Gmail seeder and collector.
type Provider struct {
	// BaseURL is the API root without a path, e.g. DefaultBaseURL.
	BaseURL string
	// Mailbox is the email address of the dedicated test mailbox. It is used as the {userId} path
	// parameter ("The user's email address", DocList) and must be the user the token impersonates.
	Mailbox string
	// Tenant is a label recorded in ground truth (never a secret).
	Tenant string
	// Tokens supplies the bearer token for every request.
	Tokens TokenSource
	// Client is the HTTP client; nil means http.DefaultClient.
	Client *http.Client
	// MaxRetries is the number of retries after the first attempt for rate-limited or unavailable
	// responses. 0 disables retries.
	MaxRetries int
	// MaxRetryAfter caps how long the provider is willing to wait for one Retry-After. A longer
	// Retry-After fails the run instead of waiting (it is still recorded as evidence).
	MaxRetryAfter time.Duration
	// Backoff is the wait before retry n (1-based) when the response carries no usable
	// Retry-After. The Gmail docs recommend exponential backoff (DocErrors, DocQuota).
	Backoff func(attempt int) time.Duration
	// Sleep waits for d or until ctx is done. Nil means a real timer. Tests inject a recorder.
	Sleep func(ctx context.Context, d time.Duration) error
	// LabelSuffix is appended to the name of every seeded label so that repeated seeding runs in
	// one mailbox do not collide (for example a run ID). Optional.
	LabelSuffix string
}

var _ provider.Provider = (*Provider)(nil)

// maxBackoff caps the exponential backoff: "maximum_backoff is typically 32 or 64 seconds" (DocQuota).
const maxBackoff = 32 * time.Second

// DefaultBackoff is 1 s, 2 s, 4 s … capped at 32 s ("retrying after one second, then two, then
// four", DocErrors). Google's formula adds random milliseconds; EvidenceMesh leaves jitter out so
// runs are reproducible (the provider is sequential, so there is no thundering herd to avoid).
func DefaultBackoff(n int) time.Duration {
	d := time.Duration(1<<min(max(n-1, 0), 5)) * time.Second
	return min(d, maxBackoff)
}

// New returns a provider with conservative defaults: 5 retries, at most 120 s per Retry-After,
// DefaultBackoff when no Retry-After is sent.
func New(baseURL, mailbox string, tokens TokenSource) *Provider {
	return &Provider{
		BaseURL: baseURL, Mailbox: mailbox, Tokens: tokens, MaxRetries: 5, MaxRetryAfter: 120 * time.Second,
		Backoff: DefaultBackoff,
	}
}

// Name implements provider.Provider.
func (p *Provider) Name() string { return Name }

// Catalogue implements provider.Provider.
func (p *Provider) Catalogue() model.Catalogue { return Catalogue() }

func (p *Provider) client() *http.Client { return noRedirects(p.Client) }

// noRedirects returns a copy of c (nil: http.DefaultClient) that never follows a redirect, so a
// bearer token or a signed assertion is only ever sent to the origin it was checked against. A
// 3xx response is then handled as an unexpected status.
func noRedirects(c *http.Client) *http.Client {
	if c == nil {
		c = http.DefaultClient
	}
	cp := *c
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &cp
}

// apiPath returns BaseURL + "/gmail/v1/users/{mailbox}" followed by escaped segments. Gmail IDs are
// opaque strings; each segment is path-escaped so no ID can change the path.
func (p *Provider) apiPath(segs ...string) string {
	return p.path("/gmail/v1/users/", segs...)
}

// uploadPath returns the media-upload URI root for messages (DocInsert, DocUploads).
func (p *Provider) uploadPath(segs ...string) string {
	return p.path("/upload/gmail/v1/users/", segs...)
}

func (p *Provider) path(prefix string, segs ...string) string {
	var b strings.Builder
	b.WriteString(strings.TrimRight(p.BaseURL, "/"))
	b.WriteString(prefix)
	b.WriteString(url.PathEscape(p.Mailbox))
	for _, s := range segs {
		b.WriteByte('/')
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

// checkOrigin reports whether raw has the scheme and host of the configured BaseURL and is https
// (plain http only to a loopback address, the contract-test fake).
func (p *Provider) checkOrigin(raw string) error {
	base, err := url.Parse(p.BaseURL)
	if err != nil || base.Host == "" {
		return errors.New("gmail: bad BaseURL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("gmail: bad URL: %w", err)
	}
	if !strings.EqualFold(u.Scheme, base.Scheme) || !strings.EqualFold(u.Host, base.Host) {
		return fmt.Errorf("gmail: refusing to send credentials to %s://%s (configured Gmail API origin is %s://%s)", u.Scheme, u.Host, base.Scheme, base.Host)
	}
	if !strings.EqualFold(u.Scheme, "https") && !isLoopback(u.Hostname()) {
		return fmt.Errorf("gmail: refusing to send credentials over %s to %s (https required)", u.Scheme, u.Host)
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
// truncated: a truncated page or attachment would be recorded as if it were complete. Gmail's
// largest message is 150 MB (insert/import maxSize 157286400, DocDiscovery); format=raw returns it
// base64url-encoded, so the bound is set above 4/3 of that.
var maxResponseBytes int64 = 256 << 20 // a variable only so tests can lower it

// send performs one request for role with the bearer token. It is refused before anything is sent
// unless it is on the allow-list for role (FR-REC-02).
func (p *Provider) send(ctx context.Context, role provider.Role, method, rawURL string, body []byte, contentType string) (*exchange, error) {
	if p.Tokens == nil {
		return nil, errors.New("gmail: no TokenSource configured")
	}
	if err := p.checkOrigin(rawURL); err != nil {
		return nil, err
	}
	base, _ := url.Parse(p.BaseURL) // parsed by checkOrigin
	if err := Endpoints().CheckURL(role, provider.OriginAPI, method, rawURL, base.EscapedPath()); err != nil {
		return nil, err
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
	if err != nil {
		return nil, fmt.Errorf("gmail: build request: %w", err)
	}
	tok, err := p.Tokens.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("gmail: token source: %w", err) // the token itself is never in an error
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	ex := &exchange{method: method, endpoint: req.URL.RequestURI(), started: time.Now()}
	resp, err := p.client().Do(req)
	ex.elapsed = time.Since(ex.started)
	if err != nil {
		return nil, fmt.Errorf("gmail: %s %s: %w", method, ex.endpoint, redactURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	ex.status, ex.header = resp.StatusCode, resp.Header
	ex.body, err = io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("gmail: read %s: %w", ex.endpoint, err)
	}
	if int64(len(ex.body)) > maxResponseBytes {
		return nil, fmt.Errorf("gmail: %s: response larger than %d bytes; refusing to record a truncated body", ex.endpoint, maxResponseBytes)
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

// apiError is the documented error body (DocErrors):
// {"error":{"errors":[{"domain","reason","message"}],"code","message"}}.
type apiError struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Errors  []struct {
			Domain  string `json:"domain"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"errors"`
	} `json:"error"`
}

func parseAPIError(body []byte) (apiError, bool) {
	var e apiError
	if json.Unmarshal(body, &e) != nil || (e.Error.Message == "" && len(e.Error.Errors) == 0) {
		return apiError{}, false
	}
	return e, true
}

// reasons returns the error reasons of a response body ("" entries dropped).
func reasons(body []byte) []string {
	e, ok := parseAPIError(body)
	if !ok {
		return nil
	}
	var out []string
	for _, x := range e.Error.Errors {
		if x.Reason != "" {
			out = append(out, x.Reason)
		}
	}
	return out
}

// rateLimited reports a documented rate-limit response: HTTP 429 (per-user sending, bandwidth or
// concurrent-request limits) or HTTP 403 with reason rateLimitExceeded / userRateLimitExceeded.
// Both are to be retried with exponential backoff (DocErrors; DocQuota: "403: User rate limit
// exceeded"). 403 dailyLimitExceeded is not retried: it needs a quota change, not a wait.
func rateLimited(ex *exchange) bool {
	if ex.status == http.StatusTooManyRequests {
		return true
	}
	if ex.status != http.StatusForbidden {
		return false
	}
	for _, r := range reasons(ex.body) {
		if r == "rateLimitExceeded" || r == "userRateLimitExceeded" {
			return true
		}
	}
	return false
}

// serverError reports 500, 502, 503 or 504 ("server errors from unexpected failures"; backendError
// is to be retried with exponential backoff, DocErrors).
func serverError(status int) bool {
	return status == http.StatusInternalServerError || status == http.StatusBadGateway ||
		status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

// describeError renders a non-2xx response for an error message. Only the documented code,
// reasons and message are used; the body is not echoed (it is in the capture store).
func describeError(ex *exchange) string {
	e, ok := parseAPIError(ex.body)
	if !ok {
		return fmt.Sprintf("HTTP %d", ex.status)
	}
	rs := reasons(ex.body)
	r := ""
	if len(rs) > 0 {
		r = " " + strings.Join(rs, ",")
	}
	return fmt.Sprintf("HTTP %d%s: %s", ex.status, r, clip(oneLine(e.Error.Message), 200))
}

// retryDelay returns how long to wait before retry n: a Retry-After in seconds or as an HTTP-date
// when the response carries one (the Gmail docs say 429s "come with a retry time" without naming
// the header, so this is UNVERIFIED and accepted defensively), else Backoff(n).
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

// waitRetry sleeps before retry n, refusing a Retry-After above MaxRetryAfter.
func (p *Provider) waitRetry(ctx context.Context, ex *exchange, attempt int) error {
	d := p.retryDelay(ex.header, attempt)
	if p.MaxRetryAfter > 0 && d > p.MaxRetryAfter {
		return fmt.Errorf("gmail: %s: retry delay %s exceeds limit %s", ex.endpoint, d, p.MaxRetryAfter)
	}
	return p.sleep(ctx, d)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func oneLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}
