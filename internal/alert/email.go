package alert

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

// TLS modes for the email sink.
const (
	// TLSStartTLS connects in plain text and upgrades with STARTTLS (usually port 587). A server
	// that does not offer STARTTLS is refused, except on a loopback address.
	TLSStartTLS = "starttls"
	// TLSImplicit speaks TLS from the first byte (usually port 465).
	TLSImplicit = "implicit"
)

// EmailConfig configures the email sink.
type EmailConfig struct {
	Addr     string   // SMTP server host:port
	TLS      string   // TLSStartTLS (default) or TLSImplicit
	From     string   // envelope and header sender, a bare address
	To       []string // recipients, bare addresses
	Username string   // empty: no SMTP AUTH
	Password string   // from an environment variable; never logged
	Timeout  time.Duration
}

// Email sends one plain-text message per alert over SMTP. TLS is required except to a loopback
// address; authentication (AUTH PLAIN) is only ever sent over TLS or to a loopback address, as
// net/smtp enforces. The Message-ID is derived from the alert ID, so mail tools can drop the
// duplicates that at-least-once delivery can produce.
type Email struct {
	cfg  EmailConfig
	host string
	// rootCAs overrides the system roots (tests).
	rootCAs   *x509.CertPool
	localName string
	now       func() time.Time
}

// NewEmail validates the configuration.
func NewEmail(cfg EmailConfig) (*Email, error) {
	host, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil || host == "" || port == "" {
		return nil, errors.New("alert: SMTP address must be host:port")
	}
	switch cfg.TLS {
	case "":
		cfg.TLS = TLSStartTLS
	case TLSStartTLS, TLSImplicit:
	default:
		return nil, fmt.Errorf("alert: unknown SMTP TLS mode %q (use %s or %s)", cfg.TLS, TLSStartTLS, TLSImplicit)
	}
	if err := bareAddress(cfg.From); err != nil {
		return nil, fmt.Errorf("alert: sender: %w", err)
	}
	if len(cfg.To) == 0 {
		return nil, errors.New("alert: email needs at least one recipient")
	}
	cfg.To = append([]string(nil), cfg.To...)
	for _, to := range cfg.To {
		if err := bareAddress(to); err != nil {
			return nil, fmt.Errorf("alert: recipient: %w", err)
		}
	}
	if cfg.Username != "" && cfg.Password == "" {
		return nil, errors.New("alert: SMTP user given without a password")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 30 * time.Second
	}
	return &Email{cfg: cfg, host: host, localName: "localhost", now: time.Now}, nil
}

// bareAddress accepts a plain addr-spec (no display name, no CR or LF).
func bareAddress(s string) error {
	a, err := mail.ParseAddress(s)
	if err != nil || a.Name != "" || a.Address != s || strings.ContainsAny(s, "\r\n<>") {
		return fmt.Errorf("%q is not a plain email address", s)
	}
	return nil
}

// Name implements Sink.
func (e *Email) Name() string { return "email " + e.cfg.Addr }

// Send implements Sink.
func (e *Email) Send(ctx context.Context, a Alert) error {
	msg, err := EmailMessage(a, e.cfg.From, e.cfg.To, e.now())
	if err != nil {
		return Permanent(err)
	}
	return e.deliver(ctx, msg)
}

// SendMail sends m (with its attachments) to the configured recipients, over the same TLS and
// authentication rules as alerts. It is used for the Weekly Drift Report.
func (e *Email) SendMail(ctx context.Context, m Mail) error {
	msg, err := MailMessage(m, e.cfg.From, e.cfg.To, e.now())
	if err != nil {
		return err
	}
	return e.deliver(ctx, msg)
}

// Recipients returns the number of configured recipients.
func (e *Email) Recipients() int { return len(e.cfg.To) }

// deliver sends one rendered message over SMTP. Errors never contain the password.
func (e *Email) deliver(ctx context.Context, msg []byte) error {
	var err error
	ctx, cancel := context.WithTimeout(ctx, e.cfg.Timeout)
	defer cancel()
	tlsConf := &tls.Config{ServerName: e.host, MinVersion: tls.VersionTLS12}
	tlsConf.RootCAs = e.rootCAs // nil: the system roots
	d := net.Dialer{}
	var conn net.Conn
	if e.cfg.TLS == TLSImplicit {
		conn, err = (&tls.Dialer{NetDialer: &d, Config: tlsConf}).DialContext(ctx, "tcp", e.cfg.Addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", e.cfg.Addr)
	}
	if err != nil {
		return fmt.Errorf("delivery failed: %w", err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	c, err := smtp.NewClient(conn, e.host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("delivery failed: %w", err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello(e.localName); err != nil {
		return fmt.Errorf("delivery failed: %w", err)
	}
	if e.cfg.TLS == TLSStartTLS {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(tlsConf); err != nil {
				return fmt.Errorf("delivery failed: STARTTLS: %w", err)
			}
		} else if !isLoopback(e.host) {
			return Permanent(errors.New("delivery failed: the SMTP server does not offer STARTTLS; refusing to send in plain text"))
		}
	}
	if e.cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", e.cfg.Username, e.cfg.Password, e.host)); err != nil {
			return fmt.Errorf("delivery failed: authentication: %w", err)
		}
	}
	if err := c.Mail(e.cfg.From); err != nil {
		return fmt.Errorf("delivery failed: %w", err)
	}
	for _, to := range e.cfg.To {
		if err := c.Rcpt(to); err != nil {
			return fmt.Errorf("delivery failed: %w", err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("delivery failed: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("delivery failed: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("delivery failed: %w", err)
	}
	_ = c.Quit()
	return nil
}

// EmailMessage renders an alert as an RFC 5322 message: a Q-encoded subject, a Message-ID
// derived from the alert ID, and a quoted-printable UTF-8 plain-text body with CRLF line ends.
// It refuses an alert whose text breaks the wording rules (Lint).
func EmailMessage(a Alert, from string, to []string, now time.Time) ([]byte, error) {
	if err := checkWording(a, ChannelEmail); err != nil {
		return nil, err
	}
	domain := from[strings.LastIndexByte(from, '@')+1:]
	subject, body := emailText(a)
	var h bytes.Buffer
	for _, kv := range [][2]string{
		{"From", from},
		{"To", strings.Join(to, ", ")},
		{"Subject", mime.QEncoding.Encode("utf-8", subject)},
		{"Date", now.UTC().Format(time.RFC1123Z)},
		{"Message-ID", "<" + a.ID + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
		{"Auto-Submitted", "auto-generated"},
		{"X-EvidenceMesh-Alert-Id", a.ID},
	} {
		h.WriteString(kv[0] + ": " + kv[1] + "\r\n")
	}
	h.WriteString("\r\n")

	qp := quotedprintable.NewWriter(&h)
	if _, err := qp.Write([]byte(strings.ReplaceAll(body, "\n", "\r\n"))); err != nil {
		return nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, err
	}
	return h.Bytes(), nil
}

// emailText is an alert's email subject and plain-text body (\n line ends).
func emailText(a Alert) (subject, body string) {
	subject = fmt.Sprintf("[EvidenceMesh] %s %s alert: %s", strings.ToUpper(a.Severity), a.Kind, oneLine(clip(a.Stream)))
	var text strings.Builder
	fmt.Fprintf(&text, "EvidenceMesh %s %s alert\n\n%s\n\n", strings.ToUpper(a.Severity), a.Kind, clip(a.Summary))
	for _, f := range facts(a) {
		fmt.Fprintf(&text, "%s: %s\n", f[0], f[1])
	}
	text.WriteString("\n" + a.Note + "\n")
	return subject, text.String()
}

// oneLine removes CR and LF so a value cannot start a new header.
func oneLine(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}
