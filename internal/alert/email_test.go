package alert

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"math/big"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"sync"
	"testing"
	"time"
)

// smtpServer is a minimal SMTP server for tests: EHLO, STARTTLS, AUTH PLAIN, MAIL, RCPT, DATA,
// QUIT. It records what it received.
type smtpServer struct {
	addr     string
	tls      *tls.Config
	startTLS bool // offer STARTTLS
	implicit bool // TLS from the first byte
	rejectTo string

	mu     sync.Mutex
	auth   []string // decoded AUTH PLAIN credentials
	rcpts  []string
	msgs   []string
	tlsMsg []bool // whether each message arrived over TLS
}

func testCert(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test smtp"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, DNSNames: []string{"localhost"},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}, pool
}

func startSMTP(t *testing.T, s *smtpServer) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if s.implicit {
		ln = tls.NewListener(ln, s.tls)
	}
	s.addr = ln.Addr().String()
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
}

func (s *smtpServer) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	secure := s.implicit
	r := bufio.NewReader(c)
	say := func(l string) { _, _ = io.WriteString(c, l+"\r\n") }
	say("220 test ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		switch cmd {
		case "EHLO":
			if s.startTLS && !secure {
				say("250-test")
				say("250 STARTTLS")
			} else {
				say("250-test")
				say("250 AUTH PLAIN")
			}
		case "STARTTLS":
			say("220 go ahead")
			tc := tls.Server(c, s.tls)
			if err := tc.Handshake(); err != nil {
				return
			}
			c, r, secure = tc, bufio.NewReader(tc), true
		case "AUTH":
			parts := strings.Fields(line)
			b, _ := base64.StdEncoding.DecodeString(parts[len(parts)-1])
			s.mu.Lock()
			s.auth = append(s.auth, string(b))
			s.mu.Unlock()
			say("235 ok")
		case "MAIL":
			say("250 ok")
		case "RCPT":
			if s.rejectTo != "" && strings.Contains(line, s.rejectTo) {
				say("550 no such user")
				continue
			}
			s.mu.Lock()
			s.rcpts = append(s.rcpts, line)
			s.mu.Unlock()
			say("250 ok")
		case "DATA":
			say("354 send")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			s.mu.Lock()
			s.msgs = append(s.msgs, b.String())
			s.tlsMsg = append(s.tlsMsg, secure)
			s.mu.Unlock()
			say("250 queued")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("502 unknown")
		}
	}
}

func TestEmailStartTLSAuth(t *testing.T) {
	srvTLS, pool := testCert(t)
	s := &smtpServer{tls: srvTLS, startTLS: true}
	startSMTP(t, s)
	e, err := NewEmail(EmailConfig{Addr: s.addr, From: "alerts@lab.example", To: []string{"dfir@lab.example", "qa@lab.example"},
		Username: "alerts", Password: "test-only-password"})
	if err != nil {
		t.Fatal(err)
	}
	e.rootCAs = pool
	if e.Name() != "email "+s.addr {
		t.Errorf("name %q", e.Name())
	}
	res, err := Dispatch(ctx, history(t), &State{Version: 1}, Info, []Sink{e})
	if err != nil || res.Sent != 4 {
		t.Fatalf("dispatch: %+v %v", res, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.msgs) != 4 || len(s.rcpts) != 8 || len(s.auth) != 4 || s.auth[0] != "\x00alerts\x00test-only-password" {
		t.Fatalf("%d messages, %d recipients, auth %q", len(s.msgs), len(s.rcpts), s.auth)
	}
	for i, secure := range s.tlsMsg {
		if !secure {
			t.Errorf("message %d sent without TLS", i)
		}
	}
	m, err := mail.ReadMessage(strings.NewReader(s.msgs[1]))
	if err != nil {
		t.Fatal(err)
	}
	a := FromEntry(history(t).Entries[2])[0]
	if m.Header.Get("Message-Id") != "<"+a.ID+"@lab.example>" || m.Header.Get("X-Evidencemesh-Alert-Id") != a.ID {
		t.Errorf("ids: %v", m.Header)
	}
	if subj := m.Header.Get("Subject"); subj != "[EvidenceMesh] HIGH drift alert: "+stream {
		t.Errorf("subject %q", subj)
	}
	body, _ := io.ReadAll(quotedprintable.NewReader(m.Body))
	for _, want := range []string{"EvidenceMesh HIGH drift alert", a.Summary, "Alert ID: " + a.ID, "Test results"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
}

func TestEmailImplicitTLSAndPlainLoopback(t *testing.T) {
	srvTLS, pool := testCert(t)
	s := &smtpServer{tls: srvTLS, implicit: true}
	startSMTP(t, s)
	e, _ := NewEmail(EmailConfig{Addr: s.addr, TLS: TLSImplicit, From: "a@lab.example", To: []string{"b@lab.example"}})
	e.rootCAs = pool
	a := FromEntry(history(t).Entries[1])[0]
	if err := e.Send(ctx, a); err != nil {
		t.Fatal(err)
	}
	// Without our test root the server's certificate is refused.
	e.rootCAs = nil
	if err := e.Send(ctx, a); err == nil {
		t.Error("untrusted certificate accepted")
	}
	// A loopback server without STARTTLS is allowed (local relay, tests)...
	plain := &smtpServer{}
	startSMTP(t, plain)
	p, _ := NewEmail(EmailConfig{Addr: plain.addr, From: "a@lab.example", To: []string{"b@lab.example"}})
	if err := p.Send(ctx, a); err != nil {
		t.Fatal(err)
	}
	// ...but not a remote one: no plain-text fallback.
	p.host = "mail.lab.example"
	if err := p.Send(ctx, a); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("remote server without STARTTLS: %v", err)
	}
	// A refused recipient is an error (the cursor stays).
	rej := &smtpServer{rejectTo: "gone@"}
	startSMTP(t, rej)
	r, _ := NewEmail(EmailConfig{Addr: rej.addr, From: "a@lab.example", To: []string{"gone@lab.example"}})
	if err := r.Send(ctx, a); err == nil || !strings.Contains(err.Error(), "550") {
		t.Errorf("refused recipient: %v", err)
	}
	down, _ := NewEmail(EmailConfig{Addr: "127.0.0.1:1", From: "a@lab.example", To: []string{"b@lab.example"}, Timeout: time.Second})
	if err := down.Send(ctx, a); err == nil {
		t.Error("unreachable server: no error")
	}
}

func TestEmailMessageHeadersCannotBeInjected(t *testing.T) {
	a := FromEntry(history(t).Entries[1])[0]
	a.Stream = "evil\r\nBcc: victim@example.com"
	msg, err := EmailMessage(a, "a@lab.example", []string{"b@lab.example"}, time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	m, err := mail.ReadMessage(strings.NewReader(string(msg)))
	if err != nil {
		t.Fatal(err)
	}
	if m.Header.Get("Bcc") != "" || m.Header.Get("Date") != "Tue, 15 Dec 2026 09:00:00 +0000" {
		t.Errorf("headers: %v", m.Header)
	}
	a.Stream = "café/mail"
	msg, _ = EmailMessage(a, "a@lab.example", []string{"b@lab.example"}, time.Now())
	if !strings.Contains(string(msg), "Subject: =?utf-8?q?") {
		t.Errorf("non-ASCII subject not encoded:\n%s", msg)
	}
}

func TestNewEmailValidation(t *testing.T) {
	ok := EmailConfig{Addr: "smtp.lab.example:587", From: "a@lab.example", To: []string{"b@lab.example"}}
	if _, err := NewEmail(ok); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*EmailConfig){
		"no port":      func(c *EmailConfig) { c.Addr = "smtp.lab.example" },
		"tls mode":     func(c *EmailConfig) { c.TLS = "none" },
		"display name": func(c *EmailConfig) { c.From = "Alerts <a@lab.example>" },
		"bad from":     func(c *EmailConfig) { c.From = "nobody" },
		"no recipient": func(c *EmailConfig) { c.To = nil },
		"bad to":       func(c *EmailConfig) { c.To = []string{"b@lab.example\r\nBcc: x@y"} },
		"no password":  func(c *EmailConfig) { c.Username = "u" },
	} {
		c := ok
		mut(&c)
		if _, err := NewEmail(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
