package gmail

// RFC 2822 / RFC 5322 message building (seeding) and parsing (format=raw collection, header
// decoding for format=full). Only the Go standard library is used. The seeder writes a small,
// conservative MIME subset: UTF-8 text/plain body and attachments, both base64-encoded, so no
// line-length or 8-bit transport question arises.

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
)

// markerDomain is the right-hand side of seeded Message-IDs. ".invalid" is reserved (RFC 2606), so a
// seeded Message-ID can never collide with real mail.
const markerDomain = "evidencemesh.invalid"

var (
	// markerValueRE is the canonical messageId value the fixture expander writes: "[EM1-hash8-key]".
	markerValueRE = regexp.MustCompile(`^\[(EM1-[0-9a-f]{8}-[a-z0-9][a-z0-9-]*)\]$`)
	// markerMsgIDRE recognises a seeded Message-ID header value.
	markerMsgIDRE = regexp.MustCompile(`^<(EM1-[0-9a-f]{8}-[a-z0-9][a-z0-9-]*)@` + regexp.QuoteMeta(markerDomain) + `>$`)
)

// messageIDHeader turns the canonical marker value "[EM1-…]" into "<EM1-…@evidencemesh.invalid>".
func messageIDHeader(markerValue string) (string, error) {
	m := markerValueRE.FindStringSubmatch(markerValue)
	if m == nil {
		return "", fmt.Errorf("messageId %q is not an EvidenceMesh marker", markerValue)
	}
	return "<" + m[1] + "@" + markerDomain + ">", nil
}

// canonMessageID maps a Message-ID header back onto the canonical field value and marker. A
// header that is not a seeded Message-ID is kept verbatim (trimmed), so a rewrite shows up as
// MEAN-001 with the observed value.
func canonMessageID(h string) (value, marker string) {
	h = strings.TrimSpace(h)
	if m := markerMsgIDRE.FindStringSubmatch(h); m != nil {
		return "[" + m[1] + "]", m[1]
	}
	return h, ""
}

// outAttachment is one file attachment to write.
type outAttachment struct {
	name, contentType string
	content           []byte
}

// outMessage is the content of one seeded message.
type outMessage struct {
	messageID  string // header value, e.g. <EM1-…@evidencemesh.invalid>
	from       string
	to         []string
	subject    *string
	body       string
	date       time.Time
	inReplyTo  string // Message-ID header value of the parent, for replies
	references string
	atts       []outAttachment
}

// rfc5322Date is the Date header layout (RFC 5322 §3.3), always written in UTC ("+0000").
const rfc5322Date = "Mon, 02 Jan 2006 15:04:05 -0700"

// buildMessage renders m as RFC 5322 bytes with CRLF line endings. The output is a pure function
// of m (the MIME boundary is derived from the Message-ID), so seeding is reproducible.
func buildMessage(m outMessage) []byte {
	var b bytes.Buffer
	hdr := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	hdr("From", m.from)
	if len(m.to) > 0 {
		hdr("To", strings.Join(m.to, ", "))
	}
	if m.subject != nil {
		hdr("Subject", encodeSubject(*m.subject))
	}
	hdr("Date", m.date.UTC().Format(rfc5322Date))
	hdr("Message-ID", m.messageID)
	if m.inReplyTo != "" {
		hdr("In-Reply-To", m.inReplyTo)
		hdr("References", m.references)
	}
	hdr("MIME-Version", "1.0")
	textHeaders := func() {
		hdr("Content-Type", "text/plain; charset=UTF-8")
		hdr("Content-Transfer-Encoding", "base64")
		b.WriteString("\r\n")
		writeBase64(&b, []byte(m.body))
	}
	if len(m.atts) == 0 {
		textHeaders()
		return b.Bytes()
	}
	boundary := "=_em_" + capture.Digest([]byte(m.messageID))[:24]
	hdr("Content-Type", mime.FormatMediaType("multipart/mixed", map[string]string{"boundary": boundary}))
	b.WriteString("\r\nThis is a multi-part message in MIME format.\r\n")
	b.WriteString("--" + boundary + "\r\n")
	textHeaders()
	for _, a := range m.atts {
		b.WriteString("--" + boundary + "\r\n")
		hdr("Content-Type", a.contentType)
		hdr("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.name}))
		hdr("Content-Transfer-Encoding", "base64")
		b.WriteString("\r\n")
		writeBase64(&b, a.content)
	}
	b.WriteString("--" + boundary + "--\r\n")
	return b.Bytes()
}

// writeBase64 writes data as base64 in lines of 76 characters (RFC 2045 §6.8).
func writeBase64(b *bytes.Buffer, data []byte) {
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	if enc != "" {
		b.WriteString(enc + "\r\n")
	}
}

// encodeSubject returns s unchanged when it is short printable ASCII that a header parser returns
// as is; otherwise RFC 2047 "B" encoded-words of at most 75 characters, folded onto continuation
// lines. Leading/trailing spaces survive only inside encoded-words, so such subjects are encoded.
func encodeSubject(s string) string {
	if plainHeaderSafe(s) {
		return s
	}
	var words []string
	for len(s) > 0 {
		n := 0
		for n < len(s) {
			_, size := utf8.DecodeRuneInString(s[n:])
			if n+size > 45 { // 45 bytes → 60 base64 chars → 72-char encoded-word
				break
			}
			n += size
		}
		words = append(words, "=?UTF-8?B?"+base64.StdEncoding.EncodeToString([]byte(s[:n]))+"?=")
		s = s[n:]
	}
	return strings.Join(words, "\r\n ")
}

func plainHeaderSafe(s string) bool {
	if len(s) > 900 || strings.TrimSpace(s) != s || strings.Contains(s, "=?") || strings.Contains(s, "  ") {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// headerFields maps the RFC 5322 headers of a message onto canonical mail.message fields. get
// returns the first header of a name (case-insensitive). Values that do not parse are kept raw so
// reconciliation reports them instead of silently dropping them.
func headerFields(get func(string) (string, bool)) (fields map[string]string, marker, inReplyTo string) {
	f := map[string]string{}
	if v, ok := get("Message-ID"); ok {
		f[fMessageID], marker = canonMessageID(v)
	}
	if v, ok := get("Subject"); ok {
		f[fSubject] = decodeHeader(v)
	}
	if v, ok := get("From"); ok {
		if a, err := mail.ParseAddress(v); err == nil {
			f[fFrom] = a.Address
		} else {
			f[fFrom] = strings.TrimSpace(v)
		}
	}
	if v, ok := get("To"); ok {
		var addrs []string
		if list, err := mail.ParseAddressList(v); err == nil {
			for _, a := range list {
				addrs = append(addrs, a.Address)
			}
		} else {
			addrs = []string{strings.TrimSpace(v)}
		}
		if b, err := canon.Marshal(addrs); err == nil {
			f[fTo] = string(b)
		}
	}
	if v, ok := get("Date"); ok {
		if t, err := mail.ParseDate(v); err == nil {
			f[fSentAt] = model.FormatTime(t)
		} else {
			f[fSentAt] = strings.TrimSpace(v)
		}
	}
	if v, ok := get("In-Reply-To"); ok {
		inReplyTo = strings.TrimSpace(v)
	}
	return f, marker, inReplyTo
}

func decodeHeader(v string) string {
	d, err := new(mime.WordDecoder).DecodeHeader(v)
	if err != nil {
		return v
	}
	return d
}

// rawPart is one leaf MIME part found in a raw message.
type rawPart struct {
	path        string // 1-based dotted position, e.g. "2" or "1.3"
	contentType string // lower-case type/subtype
	filename    string // "" when the part is not an attachment
	content     []byte // transfer-decoded bytes
}

// parsedRaw is a message parsed from format=raw bytes.
type parsedRaw struct {
	header mail.Header
	body   *string
	atts   []rawPart
}

// maxMIMEDepth bounds multipart nesting so a hostile message cannot exhaust the stack.
const maxMIMEDepth = 16

// parseRaw parses RFC 5322 bytes: headers, the first non-attachment text/plain part as the body,
// and every part with a filename as an attachment.
func parseRaw(raw []byte) (*parsedRaw, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("parse RFC 5322 message: %w", err)
	}
	pr := &parsedRaw{header: msg.Header}
	if err := pr.walk(textproto.MIMEHeader(msg.Header), msg.Body, "", 0); err != nil {
		return nil, err
	}
	return pr, nil
}

func (pr *parsedRaw) walk(h textproto.MIMEHeader, body io.Reader, path string, depth int) error {
	if depth > maxMIMEDepth {
		return errors.New("MIME nesting too deep")
	}
	ct := h.Get("Content-Type")
	mt, params, err := mime.ParseMediaType(ct)
	if ct == "" || err != nil {
		mt, params = "text/plain", map[string]string{} // RFC 2045 §5.2 default
	}
	if strings.HasPrefix(mt, "multipart/") {
		mr := multipart.NewReader(body, params["boundary"])
		for i := 1; ; i++ {
			p, err := mr.NextRawPart()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("MIME part %s.%d: %w", path, i, err)
			}
			sub := fmt.Sprint(i)
			if path != "" {
				sub = path + "." + sub
			}
			if err := pr.walk(p.Header, p, sub, depth+1); err != nil {
				return err
			}
		}
	}
	content, err := decodeTransfer(h.Get("Content-Transfer-Encoding"), body)
	if err != nil {
		return fmt.Errorf("MIME part %q: %w", path, err)
	}
	name := ""
	if _, dp, err := mime.ParseMediaType(h.Get("Content-Disposition")); err == nil {
		name = dp["filename"]
	}
	if name == "" {
		name = params["name"]
	}
	if name != "" {
		pr.atts = append(pr.atts, rawPart{path: path, contentType: mt, filename: name, content: content})
		return nil
	}
	if mt == "text/plain" && pr.body == nil {
		s := string(content)
		pr.body = &s
	}
	return nil
}

func decodeTransfer(cte string, r io.Reader) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(cte)) {
	case "base64":
		b, err := io.ReadAll(r)
		if err != nil {
			return nil, err
		}
		clean := strings.Map(func(c rune) rune {
			if c == '\r' || c == '\n' || c == ' ' || c == '\t' {
				return -1
			}
			return c
		}, string(b))
		return base64.StdEncoding.DecodeString(clean)
	case "quoted-printable":
		return io.ReadAll(quotedprintable.NewReader(r))
	default: // 7bit, 8bit, binary or absent
		return io.ReadAll(r)
	}
}

// decodeBase64URL decodes MessagePartBody.data / Message.raw ("base64url encoded string",
// DocMessage). Whether Gmail pads with "=" is not stated, so both forms are accepted.
func decodeBase64URL(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}
