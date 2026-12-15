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
// sent only to the configured endpoint. client may be nil (a 10-second timeout is used); now may
// be nil (time.Now).
func NewWebhook(endpoint string, secret []byte, client *http.Client, now func() time.Time) (*Webhook, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return nil, errors.New("alert: webhook URL is not an absolute URL")
	}
	loopback := u.Scheme == "http" && isLoopback(u.Hostname())
	if u.Scheme != "https" && !loopback {
		return nil, errors.New("alert: webhook URL must use https (plain http only to a loopback host)")
	}
	if u.User != nil || u.Fragment != "" {
		return nil, errors.New("alert: webhook URL must not carry user info or a fragment")
	}
	if len(secret) < MinSecretBytes {
		return nil, fmt.Errorf("alert: webhook secret must be at least %d bytes", MinSecretBytes)
	}
	c := &http.Client{Timeout: 10 * time.Second}
	if client != nil {
		cc := *client
		c = &cc
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if now == nil {
		now = time.Now
	}
	return &Webhook{url: u.String(), secret: append([]byte(nil), secret...), client: c, now: now}, nil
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

// Send implements Sink. Any 2xx status is success.
func (w *Webhook) Send(ctx context.Context, a Alert) error {
	body, err := canon.Marshal(a)
	if err != nil {
		return err
	}
	ts := strconv.FormatInt(w.now().Unix(), 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "EvidenceMesh-alert/1")
	req.Header.Set(HeaderID, a.ID)
	req.Header.Set(HeaderTimestamp, ts)
	req.Header.Set(HeaderSignature, Sign(w.secret, ts, body))
	resp, err := w.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL may carry a token in its path or query: do not repeat it
		}
		return fmt.Errorf("delivery failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("receiver answered %d %s", resp.StatusCode, strings.TrimSpace(sanitize(snippet)))
	}
	return nil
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
