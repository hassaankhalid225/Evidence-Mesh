package alert

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
)

// Webhook headers. The signature is HMAC-SHA256 over "<timestamp>.<body>" with the shared secret,
// hex encoded and prefixed with "v1=". Receivers recompute it, compare in constant time, reject
// timestamps outside a tolerance (replay protection) and deduplicate by alert ID.
const (
	HeaderID        = "X-EvidenceMesh-Alert-Id"
	HeaderTimestamp = "X-EvidenceMesh-Timestamp"
	HeaderSignature = "X-EvidenceMesh-Signature"
	// HeaderIdempotencyKey carries the delivery ID (DeliveryKey: the alert ID and this
	// destination), the same on every retry, as an RFC 9651 String (in double quotes), following
	// the IETF draft "The Idempotency-Key HTTP Header Field" (draft-ietf-httpapi-idempotency-key-
	// header). It is not covered by the signature; the signed body's "id" is.
	HeaderIdempotencyKey = "Idempotency-Key"
	// MinSecretBytes is the shortest accepted shared secret.
	MinSecretBytes = 32
)

// Webhook POSTs alerts as canonical JSON to one URL.
type Webhook struct {
	url    string
	secret []byte
	client *http.Client
	now    func() time.Time
}

// NewWebhook validates the endpoint and secret. The URL must use https, except plain http to a
// loopback host (for local receivers and tests). Redirects are not followed: a signed alert is
// sent only to the configured endpoint. client may be nil: Destinations{}.Client(), which reaches
// public addresses only (use Destinations{AllowLoopback: true}.Client() for a local receiver);
// now may be nil (time.Now).
func NewWebhook(endpoint string, secret []byte, client *http.Client, now func() time.Time) (*Webhook, error) {
	u, err := checkEndpoint(endpoint, "webhook")
	if err != nil {
		return nil, err
	}
	if len(secret) < MinSecretBytes {
		return nil, fmt.Errorf("alert: webhook secret must be at least %d bytes", MinSecretBytes)
	}
	if now == nil {
		now = time.Now
	}
	return &Webhook{url: u.String(), secret: append([]byte(nil), secret...), client: noRedirectClient(client), now: now}, nil
}

// checkEndpoint accepts an absolute https URL, or plain http to a loopback host (local receivers
// and tests), without user info or a fragment. Errors never repeat the URL.
func checkEndpoint(endpoint, what string) (*url.URL, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("alert: %s URL is not an absolute URL", what)
	}
	loopback := u.Scheme == "http" && isLoopback(u.Hostname())
	if u.Scheme != "https" && !loopback {
		return nil, fmt.Errorf("alert: %s URL must use https (plain http only to a loopback host)", what)
	}
	if u.User != nil || u.Fragment != "" {
		return nil, fmt.Errorf("alert: %s URL must not carry user info or a fragment", what)
	}
	return u, nil
}

// noRedirectClient copies client and stops it following redirects: an alert is sent only to the
// configured endpoint, and a redirect (to a private address or anywhere else) is the delivery's
// answer, never followed. A nil client is Destinations{}.Client(): public addresses only, checked
// at dial time, a 10-second timeout (destination.go).
func noRedirectClient(client *http.Client) *http.Client {
	if client == nil {
		return Destinations{}.Client()
	}
	cc := *client
	c := &cc
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Name implements Sink. It names the host only: paths can carry tokens.
func (w *Webhook) Name() string {
	u, _ := url.Parse(w.url)
	return "webhook " + u.Host
}

// Sign returns the signature header value for body sent at timestamp ts.
func Sign(secret []byte, ts string, body []byte) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(ts))
	m.Write([]byte("."))
	m.Write(body)
	return "v1=" + hex.EncodeToString(m.Sum(nil))
}

// VerifySignature is the receiver-side check: a valid v1 signature and a timestamp within
// tolerance of now.
func VerifySignature(secret []byte, ts, sig string, body []byte, now time.Time, tolerance time.Duration) error {
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return errors.New("alert: malformed timestamp")
	}
	if d := now.Sub(time.Unix(sec, 0)); d > tolerance || d < -tolerance {
		return errors.New("alert: timestamp outside tolerance")
	}
	if !hmac.Equal([]byte(sig), []byte(Sign(secret, ts, body))) {
		return errors.New("alert: signature mismatch")
	}
	return nil
}

// Send implements Sink. Any 2xx status is success. An alert whose text breaks the wording rules
// (Lint) is refused before anything is sent.
func (w *Webhook) Send(ctx context.Context, a Alert) error {
	if err := checkWording(a, ChannelJSON); err != nil {
		return err
	}
	body, err := canon.Marshal(a)
	if err != nil {
		return Permanent(err)
	}
	ts := strconv.FormatInt(w.now().Unix(), 10)
	return postJSON(ctx, w.client, w.url, body, map[string]string{
		HeaderID:             a.ID,
		HeaderTimestamp:      ts,
		HeaderSignature:      Sign(w.secret, ts, body),
		HeaderIdempotencyKey: `"` + deliveryKeyFrom(ctx, a.ID, w.Name()) + `"`,
	})
}

// postJSON POSTs body as application/json and treats any 2xx status as success; another status
// is an *HTTPError carrying the Retry-After header. Errors never repeat the URL (it may carry a
// token in its path or query), even when the receiver echoes it, and quote at most 200 printable
// bytes of the receiver's answer.
func postJSON(ctx context.Context, client *http.Client, endpoint string, body []byte, headers map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Permanent(errors.New("delivery failed: cannot build the request"))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "EvidenceMesh-alert/1")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		var de *DestinationError
		if errors.As(err, &de) {
			// Only the kind of address: not the resolved IP, which would map the server's network.
			return fmt.Errorf("delivery failed: %w", &DestinationError{Kind: de.Kind})
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL may carry a token in its path or query: do not repeat it
		}
		return fmt.Errorf("delivery failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &HTTPError{Status: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After"),
			Detail: strings.TrimSpace(withoutEndpoint(sanitize(snippet), endpoint))}
	}
	return nil
}

// withoutEndpoint removes the endpoint, and its path and query when they could carry a token,
// from a receiver's answer.
func withoutEndpoint(s, endpoint string) string {
	parts := []string{endpoint}
	if u, err := url.Parse(endpoint); err == nil {
		if len(u.EscapedPath()) > 1 {
			parts = append(parts, u.EscapedPath(), u.Path)
		}
		if u.RawQuery != "" {
			parts = append(parts, u.RawQuery)
		}
	}
	for _, p := range parts {
		if p != "" {
			s = strings.ReplaceAll(s, p, "[redacted]")
		}
	}
	return Redact(s)
}

// sanitize keeps printable ASCII from a receiver's error body.
func sanitize(b []byte) string {
	out := make([]byte, 0, len(b))
	for _, c := range b {
		if c >= 0x20 && c < 0x7f {
			out = append(out, c)
		}
	}
	return string(out)
}
