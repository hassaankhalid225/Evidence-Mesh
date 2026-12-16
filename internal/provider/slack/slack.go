// Package slack is EvidenceMesh's Slack provider for channel messages, using only documented Slack
// Web API methods.
//
// It implements provider.Provider for four evidence kinds: chat.channel (a pre-provisioned public
// test channel), chat.message (top-level messages and threaded replies), chat.reaction and
// chat.file. Seeding posts, edits and deletes messages, adds and removes reactions and uploads files
// with the documented three-step upload flow. Collection reads conversations.history with cursor
// pagination, reads each thread with conversations.replies, and downloads and hashes every
// Slack-hosted file itself.
//
// Every behaviour relied on is cited in docs/providers/slack-messages.md (all sources accessed
// 2026-12-15). Behaviour the documentation does not state is marked UNVERIFIED there and in
// comments here; it must be checked against a live test workspace before results are relied on.
//
// Security: tokens come from injected TokenSources (one for seeding, one for collection) and are
// only ever placed in the Authorization request header ("Tokens cannot be sent as a query
// parameter", https://docs.slack.dev/apis/web-api). Request headers are never recorded; only
// allow-listed response headers (provider.SafeResponseHeaders) and raw response bodies are kept as
// evidence. A token is sent only to the configured Web API origin or, for file downloads, to an
// allow-listed Slack file host over https; redirects are never followed with a token.
package slack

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

// DefaultBaseURL is the Web API root: "all with URLs in the form
// https://slack.com/api/METHOD_FAMILY.method" (DocWebAPI).
const DefaultBaseURL = "https://slack.com/api"

// DefaultFileHost is the Slack file host named in the download guidance ("confirm that the scheme
// is https and that the host exactly matches a Slack file host your app expects, such as
// files.slack.com", DocWorkingWithFiles). Upload URLs in the documented examples use it too.
const DefaultFileHost = "files.slack.com"

// Name is the provider name used in fixtures (metadata.provider) and ground truth.
const Name = "slack"

// TokenSource supplies a Slack OAuth token (a user token "xoxp-…" or bot token "xoxb-…"). Obtaining
// and storing the token is the caller's job; this package never stores, logs or records it.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// TokenFunc adapts a function to TokenSource.
type TokenFunc func(ctx context.Context) (string, error)

// Token implements TokenSource.
func (f TokenFunc) Token(ctx context.Context) (string, error) { return f(ctx) }

// Provider is the Slack channel-message seeder and collector.
type Provider struct {
	// BaseURL is the Web API root, e.g. DefaultBaseURL.
	BaseURL string
	// Channels maps fixture container keys to the IDs of pre-provisioned public test channels
	// (for example "test-channel" → "C0123ABCDEF"). The seeder never creates channels.
	Channels map[string]string
	// Workspace is a label recorded in ground truth (never a secret).
	Workspace string
	// SeedTokens supplies the seeding token. Recommended: a user token of a dedicated test user
	// with chat:write, reactions:write, files:write, channels:read and channels:history (see the
	// provider doc §3 for why a user token).
	SeedTokens TokenSource
	// CollectTokens supplies the read-only collection token: channels:history and files:read.
	CollectTokens TokenSource
	// FileHosts are the hosts ("host" or "host:port") to which a file upload may be sent and to
	// which the collection token may be sent for a file download. Empty means DefaultFileHost.
	FileHosts []string
	// Client is the HTTP client; nil means http.DefaultClient. Redirects are never followed.
	Client *http.Client
	// MaxRetries is the number of retries after the first attempt for rate-limited (HTTP 429 or
	// error "ratelimited") or unavailable responses. 0 disables retries.
	MaxRetries int
	// MaxRetryAfter caps how long the provider waits for one Retry-After. A longer value fails the
	// run instead of waiting (it is still recorded as evidence).
	MaxRetryAfter time.Duration
	// Backoff is used when a retryable response carries no usable Retry-After header.
	Backoff func(attempt int) time.Duration
	// Sleep waits for d or until ctx is done. Nil means a real timer. Tests inject a recorder.
	Sleep func(ctx context.Context, d time.Duration) error
	// PostInterval is the pause between two message-creating calls (chat.postMessage,
	// files.completeUploadExternal): "apps may post no more than one message per second per
	// channel" (DocRateLimits).
	PostInterval time.Duration
	// ShareLookups is how many times the seeder asks files.info for the message timestamp of a
	// shared file when files.completeUploadExternal did not return it (UNVERIFIED whether the
	// share is synchronous). 0 means no lookup: the seed fails.
	ShareLookups int

	// scopes records the x-oauth-scopes header per role (GrantedScopes, PRD FR-SEED-04).
	// It is a pointer, created on first use, so a Provider value can still be copied.
	scopes *scopeObservations
}

var _ provider.Provider = (*Provider)(nil)

// New returns a provider with conservative defaults: 5 retries, at most 120 s per Retry-After,
// exponential backoff from 1 s when no Retry-After is sent, 1 s between posts, 5 share lookups.
func New(baseURL string, channels map[string]string, seed, collect TokenSource) *Provider {
	return &Provider{
		BaseURL: baseURL, Channels: channels, SeedTokens: seed, CollectTokens: collect,
		MaxRetries: 5, MaxRetryAfter: 120 * time.Second, PostInterval: time.Second, ShareLookups: 5,
		Backoff: func(n int) time.Duration { return time.Duration(1<<min(n-1, 6)) * time.Second },
	}
}

// Name implements provider.Provider.
func (p *Provider) Name() string { return Name }

// Catalogue implements provider.Provider.
func (p *Provider) Catalogue() model.Catalogue { return Catalogue() }

// noRedirectClient returns a copy of the configured client that never follows redirects, so a
// token is never forwarded to a redirect target (DocWorkingWithFiles: "Handle redirects
// deliberately").
func (p *Provider) noRedirectClient() *http.Client {
	c := http.DefaultClient
	if p.Client != nil {
		c = p.Client
	}
	cp := *c
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &cp
}

func (p *Provider) fileHosts() []string {
	if len(p.FileHosts) == 0 {
		return []string{DefaultFileHost}
	}
	return p.FileHosts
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
	env      envelope // decoded Web API envelope (zero for non-JSON bodies)
}

// envelope is the part every Web API response has: "a top-level boolean property ok", an "error"
// code on failure and an optional "warning" (DocWebAPI).
type envelope struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error"`
	Warning string `json:"warning"`
}

// checkSecure requires https, except to a loopback address (the contract-test fake).
func checkSecure(u *url.URL) error {
	if !strings.EqualFold(u.Scheme, "https") && !isLoopback(u.Hostname()) {
		return fmt.Errorf("slack: refusing to send to %s://%s (https required)", u.Scheme, u.Host)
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

// apiURL builds the URL of a Web API method and checks it stays on the configured origin.
func (p *Provider) apiURL(method string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(p.BaseURL, "/") + "/" + method)
	if err != nil {
		return nil, fmt.Errorf("slack: bad BaseURL: %w", err)
	}
	if err := checkSecure(u); err != nil {
		return nil, err
	}
	return u, nil
}

// allowedFileURL checks that raw is https (or loopback) and that its host exactly matches an
// allow-listed file host: "Compare the parsed host, not a prefix or substring" (DocWorkingWithFiles).
func (p *Provider) allowedFileURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("slack: bad file URL: %w", err)
	}
	if err := checkSecure(u); err != nil {
		return nil, err
	}
	for _, h := range p.fileHosts() {
		if strings.EqualFold(u.Host, h) {
			return u, nil
		}
	}
	return nil, fmt.Errorf("slack: refusing file URL on host %q (allowed: %s)", u.Host, strings.Join(p.fileHosts(), ", "))
}

// maxResponseBytes bounds one response body. A larger response is an error, never silently
// truncated: a truncated page or file would be recorded as if it were complete.
var maxResponseBytes int64 = 64 << 20 // a variable only so tests can lower it

// callAPI performs one Web API call. GET arguments go in the query string and never in a body
// ("Send GET arguments in the query string", DocGetBody); POST arguments are form-encoded
// (every method used lists application/x-www-form-urlencoded).
// The call is refused before anything is sent unless it is on the allow-list for role (FR-REC-02).
func (p *Provider) callAPI(ctx context.Context, role provider.Role, tokens TokenSource, httpMethod, method string, args url.Values) (*exchange, error) {
	u, err := p.apiURL(method)
	if err != nil {
		return nil, err
	}
	base, _ := url.Parse(p.BaseURL) // parsed by apiURL
	if err := Endpoints().CheckURL(role, provider.OriginAPI, httpMethod, u.String(), base.EscapedPath()); err != nil {
		return nil, err
	}
	var body []byte
	ctype := ""
	if httpMethod == http.MethodGet {
		u.RawQuery = args.Encode()
	} else {
		body = []byte(args.Encode())
		ctype = "application/x-www-form-urlencoded"
	}
	ex, err := p.do(ctx, tokens, httpMethod, u, body, ctype)
	if err != nil {
		return nil, err
	}
	p.scopeObs().observe(role, ex.header)
	_ = json.Unmarshal(ex.body, &ex.env) // a non-JSON body leaves ok=false and is reported below
	return ex, nil
}

// download fetches a Slack-hosted file with the collection token after the host check.
func (p *Provider) download(ctx context.Context, raw string) (*exchange, error) {
	u, err := p.allowedFileURL(raw)
	if err != nil {
		return nil, err
	}
	if err := Endpoints().Check(provider.RoleCollect, provider.OriginFiles, http.MethodGet, u.EscapedPath()); err != nil {
		return nil, err
	}
	return p.do(ctx, p.CollectTokens, http.MethodGet, u, nil, "")
}

// upload posts file bytes to an upload URL returned by files.getUploadURLExternal. No token is
// sent: the documented example request carries none (DocWorkingWithFiles step 2).
func (p *Provider) upload(ctx context.Context, raw string, data []byte) (*exchange, error) {
	u, err := p.allowedFileURL(raw)
	if err != nil {
		return nil, err
	}
	if err := Endpoints().Check(provider.RoleSeed, provider.OriginFiles, http.MethodPost, u.EscapedPath()); err != nil {
		return nil, err
	}
	return p.do(ctx, nil, http.MethodPost, u, data, "application/octet-stream")
}

// do sends one request. tokens == nil sends no Authorization header.
func (p *Provider) do(ctx context.Context, tokens TokenSource, method string, u *url.URL, body []byte, ctype string) (*exchange, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rdr)
	if err != nil {
		return nil, fmt.Errorf("slack: build request: %w", err)
	}
	if tokens != nil {
		tok, err := tokens.Token(ctx)
		if err != nil {
			return nil, fmt.Errorf("slack: token source: %w", err) // the token itself is never in an error
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	ex := &exchange{method: method, endpoint: req.URL.RequestURI(), started: time.Now()}
	resp, err := p.noRedirectClient().Do(req)
	ex.elapsed = time.Since(ex.started)
	if err != nil {
		return nil, fmt.Errorf("slack: %s %s: %w", method, ex.endpoint, redactURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	ex.status, ex.header = resp.StatusCode, resp.Header
	ex.body, err = io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("slack: read %s: %w", ex.endpoint, err)
	}
	if int64(len(ex.body)) > maxResponseBytes {
		return nil, fmt.Errorf("slack: %s: response larger than %d bytes; refusing to record a truncated body", ex.endpoint, maxResponseBytes)
	}
	return ex, nil
}

// redactURLError strips the URL from *url.Error to keep messages short.
func redactURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// rateLimited reports a documented rate-limit response: HTTP 429 with Retry-After (DocRateLimits)
// or the error code "ratelimited" ("Refer to the Retry-After header for when to retry",
// DocHistory errors table).
func rateLimited(ex *exchange) bool {
	return ex.status == http.StatusTooManyRequests || (!ex.env.OK && ex.env.Error == "ratelimited")
}

// unavailable reports a transient server-side failure: HTTP 5xx, or the documented error codes
// "service_unavailable" and "internal_error" ("likely due to a transient issue", DocHistory).
func unavailable(ex *exchange) bool {
	switch ex.status {
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return ex.status == http.StatusOK && !ex.env.OK && (ex.env.Error == "service_unavailable" || ex.env.Error == "internal_error")
}

// retryDelay returns the Retry-After value in seconds ("a Retry-After HTTP header containing the
// number of seconds until you can retry", DocRateLimits), an HTTP-date Retry-After (RFC 9110
// form; not shown in Slack docs, accepted defensively), or Backoff when absent or unusable.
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

// waitRetry sleeps before a retry, refusing a Retry-After above MaxRetryAfter.
func (p *Provider) waitRetry(ctx context.Context, ex *exchange, attempt int) error {
	d := p.retryDelay(ex.header, attempt)
	if p.MaxRetryAfter > 0 && d > p.MaxRetryAfter {
		return fmt.Errorf("slack: %s: Retry-After %s exceeds limit %s", ex.endpoint, d, p.MaxRetryAfter)
	}
	return p.sleep(ctx, d)
}

// describe renders a failed response for an error message: HTTP status and the documented error
// code only; the body is not echoed (it is in the capture store).
func describe(ex *exchange) string {
	if ex.env.Error != "" {
		return fmt.Sprintf("HTTP %d error %q", ex.status, clip(ex.env.Error, 100))
	}
	return fmt.Sprintf("HTTP %d", ex.status)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Text escaping. "Slack uses &, <, and > as control characters ... if you want to use one of these
// characters in a text string, you should replace the character with its corresponding HTML
// entity" and "only the specific characters shown above will be decoded" (DocFormatting).
var (
	escaper   = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	unescaper = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")
)

// EscapeText converts canonical text to the form sent to Slack.
func EscapeText(s string) string { return escaper.Replace(s) }

// UnescapeText converts message text returned by Slack back to canonical text. Only the three
// documented entities are decoded. That Slack returns stored text with these entities is
// UNVERIFIED (doc §9).
func UnescapeText(s string) string { return unescaper.Replace(s) }

// tsTime converts a message ts ("1512085950.000216", DocHistory examples) to canonical time.
// Only the form seconds "." six digits is accepted; the form is shown in every example but not
// specified (UNVERIFIED), so any other form yields ok=false and no time is recorded.
func tsTime(ts string) (string, bool) {
	sec, frac, found := strings.Cut(ts, ".")
	if !found || len(frac) != 6 || sec == "" {
		return "", false
	}
	s, err1 := strconv.ParseInt(sec, 10, 64)
	us, err2 := strconv.ParseInt(frac, 10, 64)
	if err1 != nil || err2 != nil || s < 0 || us < 0 || strings.HasPrefix(frac, "-") || strings.HasPrefix(sec, "-") || strings.HasPrefix(sec, "+") {
		return "", false
	}
	return model.FormatTime(time.Unix(s, us*1000)), true
}

// messageID is the provider ID of a message: channel ID and ts. A ts is "the unique (per-channel)
// timestamp" (DocMessageEvent), so the channel is part of the ID.
func messageID(channel, ts string) string { return channel + "/" + ts }
