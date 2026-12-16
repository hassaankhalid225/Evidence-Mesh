package alert

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"
)

var mailNow = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)

func testMail() Mail {
	pdf := bytes.Repeat([]byte("%PDF-1.7 binary \x00\xff\n"), 40) // longer than one base64 line
	return Mail{
		Subject: "Weekly report 2026-W50: ünïcode\r\nBcc: evil@example.com",
		Text:    "Line one\n.leading dot\nNo stream needs attention.\n",
		ID:      "weekly-2026-W50-0123456789abcdef",
		Headers: [][2]string{{"X-EvidenceMesh-Weekly-Report", "2026-W50"}},
		Attachments: []Attachment{
			{Name: "weekly-2026-W50.pdf", ContentType: "application/pdf", Data: pdf},
			{Name: "weekly-2026-W50.json", ContentType: "application/json", Data: []byte(`{"week":"2026-W50"}`)},
		},
	}
}

func TestMailMessageParts(t *testing.T) {
	m := testMail()
	raw, err := MailMessage(m, "reports@lab.example", []string{"dfir@lab.example", "qa@lab.example"}, mailNow)
	if err != nil {
		t.Fatal(err)
	}
	// Deterministic: same input, same bytes.
	again, _ := MailMessage(m, "reports@lab.example", []string{"dfir@lab.example", "qa@lab.example"}, mailNow)
	if !bytes.Equal(raw, again) {
		t.Fatal("MailMessage is not deterministic")
	}
	for _, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Fatalf("line longer than RFC 5322 allows: %d", len(line))
		}
	}
	if strings.Contains(string(raw), "\nBcc:") {
		t.Fatal("subject started a new header")
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	h := msg.Header
	if h.Get("Message-Id") != "<weekly-2026-W50-0123456789abcdef@lab.example>" || h.Get("X-Evidencemesh-Weekly-Report") != "2026-W50" ||
		h.Get("Auto-Submitted") != "auto-generated" || h.Get("To") != "dfir@lab.example, qa@lab.example" {
		t.Errorf("headers: %v", h)
	}
	subj, err := new(mime.WordDecoder).DecodeHeader(h.Get("Subject"))
	if err != nil || subj != "Weekly report 2026-W50: ünïcode  Bcc: evil@example.com" {
		t.Errorf("subject %q %v", subj, err)
	}
	mt, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || mt != "multipart/mixed" || !strings.HasPrefix(params["boundary"], "=_em_") {
		t.Fatalf("content type %q %v", h.Get("Content-Type"), err)
	}
	r := multipart.NewReader(msg.Body, params["boundary"])
	// Text part. (multipart.Reader decodes quoted-printable itself.)
	p, err := r.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	text, _ := io.ReadAll(p)
	if string(text) != strings.ReplaceAll(m.Text, "\n", "\r\n") {
		t.Errorf("text %q", text)
	}
	for _, want := range m.Attachments {
		p, err := r.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		if p.FileName() != want.Name || !strings.HasPrefix(p.Header.Get("Content-Type"), want.ContentType+";") {
			t.Errorf("part %q %q", p.FileName(), p.Header.Get("Content-Type"))
		}
		got, err := io.ReadAll(base64Reader(p))
		if err != nil || !bytes.Equal(got, want.Data) {
			t.Errorf("%s: content differs (%v)", want.Name, err)
		}
	}
	if _, err := r.NextPart(); err != io.EOF {
		t.Errorf("extra part: %v", err)
	}
	// A different attachment gives a different boundary.
	m.Attachments[1].Data = []byte(`{"week":"2026-W51"}`)
	other, _ := MailMessage(m, "reports@lab.example", []string{"dfir@lab.example"}, mailNow)
	_, p2, _ := mime.ParseMediaType(mustHeader(t, other, "Content-Type"))
	if p2["boundary"] == params["boundary"] {
		t.Error("boundary does not depend on the content")
	}
}

func TestMailMessageValidation(t *testing.T) {
	for name, mut := range map[string]func(*Mail){
		"message id":   func(m *Mail) { m.ID = "a b@c" },
		"empty id":     func(m *Mail) { m.ID = "" },
		"file name":    func(m *Mail) { m.Attachments[0].Name = `x".pdf` },
		"content type": func(m *Mail) { m.Attachments[0].ContentType = "application/pdf\r\nX: y" },
		"header":       func(m *Mail) { m.Headers = [][2]string{{"Bcc", "evil@example.com"}} },
	} {
		m := testMail()
		mut(&m)
		if _, err := MailMessage(m, "r@lab.example", []string{"d@lab.example"}, mailNow); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Header values cannot break lines.
	m := testMail()
	m.Headers = [][2]string{{"X-EvidenceMesh-Weekly-Report", "2026-W50\r\nBcc: evil@example.com"}}
	raw, err := MailMessage(m, "r@lab.example", []string{"d@lab.example"}, mailNow)
	if err != nil || strings.Contains(string(raw), "\r\nBcc:") {
		t.Errorf("header value injection: %v", err)
	}
	// No attachments: still a valid message.
	m = testMail()
	m.Attachments = nil
	if raw, err := MailMessage(m, "r@lab.example", []string{"d@lab.example"}, mailNow); err != nil || !strings.HasSuffix(string(raw), "--\r\n") {
		t.Errorf("no attachments: %v", err)
	}
}

func TestSendMail(t *testing.T) {
	srvTLS, pool := testCert(t)
	s := &smtpServer{tls: srvTLS, startTLS: true}
	startSMTP(t, s)
	e, err := NewEmail(EmailConfig{Addr: s.addr, From: "reports@lab.example", To: []string{"dfir@lab.example", "qa@lab.example"}})
	if err != nil {
		t.Fatal(err)
	}
	e.rootCAs = pool
	e.now = func() time.Time { return mailNow }
	if e.Recipients() != 2 {
		t.Errorf("recipients %d", e.Recipients())
	}
	if err := e.SendMail(ctx, testMail()); err != nil {
		t.Fatal(err)
	}
	want, _ := MailMessage(testMail(), "reports@lab.example", []string{"dfir@lab.example", "qa@lab.example"}, mailNow)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.msgs) != 1 || len(s.rcpts) != 2 || !s.tlsMsg[0] {
		t.Fatalf("%d messages, %d recipients", len(s.msgs), len(s.rcpts))
	}
	// The server received exactly the rendered message, once SMTP dot-stuffing is undone (the
	// test server keeps it; the text part has a line starting with a dot).
	got := strings.ReplaceAll(s.msgs[0], "\r\n..", "\r\n.")
	if strings.TrimSuffix(got, "\r\n") != strings.TrimSuffix(string(want), "\r\n") {
		t.Errorf("received message differs from the rendered one")
	}
	bad := testMail()
	bad.ID = ""
	if err := e.SendMail(ctx, bad); err == nil {
		t.Error("invalid mail sent")
	}
}

func base64Reader(p *multipart.Part) io.Reader {
	return base64.NewDecoder(base64.StdEncoding, p)
}

func mustHeader(t *testing.T, raw []byte, k string) string {
	t.Helper()
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return m.Header.Get(k)
}
