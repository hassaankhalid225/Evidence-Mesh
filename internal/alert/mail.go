package alert

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"regexp"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

// Attachment is a file attached to a Mail.
type Attachment struct {
	Name        string // file name: letters, digits, '.', '_' and '-' only
	ContentType string // e.g. application/pdf
	Data        []byte
}

// Mail is a plain-text message with attachments, sent with Email.SendMail.
type Mail struct {
	Subject string
	Text    string // plain-text body with \n line ends
	// ID is the local part of the Message-ID (the sender's domain is appended). A stable ID
	// lets mail tools drop duplicates when a send is retried.
	ID string
	// Headers are extra headers; every name must start with "X-EvidenceMesh-".
	Headers     [][2]string
	Attachments []Attachment
}

var (
	mailTokenRE   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	mailCTypeRE   = regexp.MustCompile(`^[a-z0-9.+-]+/[a-z0-9.+-]+$`)
	mailHeaderRE  = regexp.MustCompile(`^X-EvidenceMesh-[A-Za-z0-9-]+$`)
	errMailFields = errors.New("alert: mail")
)

// MailMessage renders m as an RFC 5322 / MIME multipart/mixed message: a quoted-printable UTF-8
// text part, then one base64 part per attachment, CRLF line ends. The output depends only on its
// inputs (the MIME boundary is derived from the content), so the same report and time give the
// same bytes. The boundary starts with "=_", which can occur in neither quoted-printable nor
// base64 text (RFC 2045 §6.7, RFC 2046 §5.1.1), so it never collides with a part's content. It
// refuses a subject or text that breaks the wording rules (FR-EVD-12); attachments are the
// renderers' own outputs and are linted there.
func MailMessage(m Mail, from string, to []string, now time.Time) ([]byte, error) {
	if err := wording.Check("alert: mail", wording.LintText(m.Subject+"\n\n"+m.Text)); err != nil {
		return nil, err
	}
	if !mailTokenRE.MatchString(m.ID) {
		return nil, fmt.Errorf("%w: message ID %q: letters, digits, '.', '_' and '-' only", errMailFields, m.ID)
	}
	sum := sha256.New()
	sum.Write([]byte(m.Subject + "\x00" + m.Text))
	for _, a := range m.Attachments {
		if !mailTokenRE.MatchString(a.Name) {
			return nil, fmt.Errorf("%w: attachment name %q: letters, digits, '.', '_' and '-' only", errMailFields, a.Name)
		}
		if !mailCTypeRE.MatchString(a.ContentType) {
			return nil, fmt.Errorf("%w: attachment %s: content type %q", errMailFields, a.Name, a.ContentType)
		}
		sum.Write([]byte("\x00" + a.Name + "\x00" + a.ContentType + "\x00"))
		sum.Write(a.Data)
	}
	for _, kv := range m.Headers {
		if !mailHeaderRE.MatchString(kv[0]) {
			return nil, fmt.Errorf("%w: header %q must start with X-EvidenceMesh-", errMailFields, kv[0])
		}
	}
	boundary := "=_em_" + hex.EncodeToString(sum.Sum(nil))[:32]
	domain := from[strings.LastIndexByte(from, '@')+1:]

	var b bytes.Buffer
	header := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	header("From", from)
	header("To", strings.Join(to, ", "))
	header("Subject", mime.QEncoding.Encode("utf-8", oneLine(m.Subject)))
	header("Date", now.UTC().Format(time.RFC1123Z))
	header("Message-ID", "<"+m.ID+"@"+domain+">")
	header("MIME-Version", "1.0")
	header("Content-Type", `multipart/mixed; boundary="`+boundary+`"`)
	header("Auto-Submitted", "auto-generated")
	for _, kv := range m.Headers {
		header(kv[0], oneLine(kv[1]))
	}
	b.WriteString("\r\nThis is a MIME message.\r\n")

	b.WriteString("\r\n--" + boundary + "\r\n")
	header("Content-Type", "text/plain; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	if _, err := qp.Write([]byte(strings.ReplaceAll(m.Text, "\n", "\r\n"))); err != nil {
		return nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, err
	}

	for _, a := range m.Attachments {
		b.WriteString("\r\n--" + boundary + "\r\n")
		header("Content-Type", a.ContentType+`; name="`+a.Name+`"`)
		header("Content-Disposition", `attachment; filename="`+a.Name+`"`)
		header("Content-Transfer-Encoding", "base64")
		b.WriteString("\r\n")
		enc := base64.StdEncoding.EncodeToString(a.Data)
		for len(enc) > 76 { // RFC 2045 §6.8: lines of at most 76 characters
			b.WriteString(enc[:76] + "\r\n")
			enc = enc[76:]
		}
		if enc != "" {
			b.WriteString(enc + "\r\n")
		}
	}
	b.WriteString("\r\n--" + boundary + "--\r\n")
	return b.Bytes(), nil
}
