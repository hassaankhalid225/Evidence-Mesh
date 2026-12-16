package gmail

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// MaxMessageBytes is the largest RFC 5322 message the seeder inserts. The documented hard limit
// for insert is 150 MB (Discovery mediaUpload maxSize 157286400, DocDiscovery), but the seeder
// uses a single multipart upload, which the uploads guide describes as "for quick transfer of
// smaller files, for example, 5 MB or less" (DocUploads); resumable upload is not implemented.
const MaxMessageBytes = 5 * 1024 * 1024

// internalDateSource is sent explicitly on every insert. receivedTime ("Internal message date set
// to current time when received by Gmail", DocInternalDateSource) is also insert's documented
// default; it makes internalDate follow insertion order, which the listing order relies on.
const internalDateSource = "receivedTime"

// UnsupportedError lists every part of a seeding plan this provider cannot execute through
// documented Gmail API operations. It is returned before any request is made.
type UnsupportedError struct{ Problems []string }

func (e *UnsupportedError) Error() string {
	return "gmail seed: plan uses operations not supported by documented Gmail API methods:\n  - " +
		strings.Join(e.Problems, "\n  - ")
}

// Validate checks a seeding plan against what this provider can do and reports every problem at
// once. Seed calls it first; it is exported so `fixtures validate`-style tooling can use it.
func Validate(exp *fixture.Expanded) error {
	v := &validator{exp: exp, cat: Catalogue(), subject: map[string]*string{}, deleted: map[string]bool{}}
	if exp.Metadata.Provider != Name {
		v.probs = append(v.probs, fmt.Sprintf("fixture metadata.provider is %q, want %q", exp.Metadata.Provider, Name))
	}
	for _, st := range exp.Steps {
		v.step(st)
	}
	// A reply is linked to its parent through the parent's Message-ID among the collected messages.
	// A trashed parent is not listed by default (includeSpamTrash=false), so the link could not be
	// shown: such plans are rejected rather than producing a false MEAN-006.
	final := map[string]model.Item{}
	for _, it := range exp.Items {
		final[it.Key] = it
	}
	for _, it := range exp.Items {
		if it.Parent != "" && final[it.Parent].Deleted && !it.Deleted {
			v.probs = append(v.probs, fmt.Sprintf("item %s: its parent %s ends deleted (in Trash); the reply's thread link could not be collected", it.Key, it.Parent))
		}
	}
	if len(v.probs) > 0 {
		return &UnsupportedError{Problems: v.probs}
	}
	return nil
}

type validator struct {
	exp     *fixture.Expanded
	cat     model.Catalogue
	probs   []string
	subject map[string]*string // item key → subject (nil = no Subject header)
	deleted map[string]bool
}

func (v *validator) bad(st fixture.Step, format string, a ...any) {
	v.probs = append(v.probs, fmt.Sprintf("step %d (%s %s): %s", st.Seq, st.Action, firstNonEmpty(st.Key, st.Container), fmt.Sprintf(format, a...)))
}

func (v *validator) step(st fixture.Step) {
	if v.deleted[st.Key] && st.Action != "createContainer" && st.Action != "restore" {
		v.bad(st, "operation on a trashed message: restore it first (label changes on trashed messages are not documented)")
	}
	switch st.Action {
	case "createContainer":
		if st.Kind != "mail.label" {
			v.bad(st, "container kind %q unsupported (only mail.label)", st.Kind)
		}
		if strings.Contains(st.Name, "/") || !printableASCIIOrUTF8(st.Name) {
			v.bad(st, "label name %q must not contain '/' (Gmail nests labels on it; not modelled) or control characters", st.Name)
		}
	case "create":
		v.create(st)
	case "delete":
		v.deleted[st.Key] = true
	case "restore":
		delete(v.deleted, st.Key)
	case "move":
	case "edit":
		v.bad(st, "Gmail messages cannot be edited: no documented method changes a message's content (only labels)")
	default:
		v.bad(st, "lifecycle operation %q is not supported for Gmail messages (supported: delete = trash, restore = untrash, move = relabel)", st.Action)
	}
}

func (v *validator) create(st fixture.Step) {
	if st.Kind != "mail.message" {
		v.bad(st, "kind %q unsupported (only mail.message)", st.Kind)
		return
	}
	v.probs = append(v.probs, checkFields(st, v.cat["mail.message"], st.Fields)...)
	f := st.Fields
	if s, ok := f[fSubject]; ok {
		v.subject[st.Key] = &s
		if hasControl(s) || !utf8.ValidString(s) {
			v.bad(st, "subject must be valid UTF-8 without control characters (their handling by Gmail is not documented)")
		}
	}
	if b, ok := f[fBody]; ok && !utf8.ValidString(b) {
		v.bad(st, "body must be valid UTF-8")
	}
	if _, err := messageIDHeader(f[fMessageID]); err != nil {
		v.bad(st, "%v", err)
	}
	if a, ok := f[fFrom]; !ok || !plainAddress(a) {
		v.bad(st, "from is required (RFC 5322 needs a From header) and must be a bare ASCII address, got %q", a)
	}
	if raw, ok := f[fTo]; ok {
		var to []string
		_ = json.Unmarshal([]byte(raw), &to)
		if len(to) == 0 {
			v.bad(st, "to, when set, needs at least one address")
		}
		for _, a := range to {
			if !plainAddress(a) {
				v.bad(st, "to address %q must be a bare ASCII address", a)
			}
		}
	}
	if s, ok := f[fSentAt]; !ok {
		v.bad(st, "sentAt is required: it becomes the Date header RFC 5322 requires")
	} else if t, err := time.Parse(time.RFC3339Nano, s); err != nil || t.Nanosecond() != 0 {
		v.bad(st, "sentAt %q must be a whole-second timestamp (the Date header has no fractions)", s)
	}
	if st.Parent != "" {
		ps, ok := v.subject[st.Parent]
		switch {
		case v.deleted[st.Parent]:
			v.bad(st, "parent %q is trashed; a reply cannot join its thread", st.Parent)
		case !ok && v.subject[st.Key] != nil, ok && (v.subject[st.Key] == nil || *ps != *v.subject[st.Key]):
			v.bad(st, "a reply's subject must equal its parent's (%q): Gmail threads a message only when \"The Subject headers must match\"", st.Parent)
		}
	}
	var atts []outAttachment
	for _, c := range st.Children {
		if c.Kind != "mail.attachment" {
			v.bad(st, "child %q kind %q unsupported (only mail.attachment)", c.Key, c.Kind)
			continue
		}
		v.probs = append(v.probs, checkFields(st, v.cat["mail.attachment"], c.Fields)...)
		content, have := v.exp.Blobs[c.Fields["sha256"]]
		if !have {
			v.bad(st, "attachment %q needs inline content (fields.content) so it can be uploaded", c.Key)
		}
		if n := c.Fields["name"]; n == "" || !printableASCII(n) {
			v.bad(st, "attachment %q name %q must be non-empty printable ASCII (non-ASCII filename handling is not documented)", c.Key, n)
		}
		if ct := c.Fields["contentType"]; !plainMediaType(ct) {
			v.bad(st, "attachment %q contentType %q must be a lower-case type/subtype without parameters (MessagePart.mimeType carries no parameters)", c.Key, ct)
		}
		atts = append(atts, outAttachment{name: c.Fields["name"], contentType: c.Fields["contentType"], content: []byte(content)})
	}
	if msg, err := messageFor(st.Fields, atts, "", ""); err == nil && len(msg) > MaxMessageBytes {
		v.bad(st, "message is %d bytes; this provider inserts at most %d bytes with one multipart upload (resumable upload not implemented)", len(msg), MaxMessageBytes)
	}
}

// checkFields reports fields that are unknown or not settable.
func checkFields(st fixture.Step, spec model.KindSpec, fields map[string]string) []string {
	var out []string
	names := make([]string, 0, len(fields))
	for n := range fields {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fs, ok := spec.Field(n)
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("step %d (%s %s): field %q is not part of %s", st.Seq, st.Action, st.Key, n, spec.Kind))
		case !fs.Settable && !fs.Marker:
			out = append(out, fmt.Sprintf("step %d (%s %s): field %q is server-assigned in Gmail and cannot be seeded", st.Seq, st.Action, st.Key, n))
		}
	}
	return out
}

func plainAddress(a string) bool {
	p, err := mail.ParseAddress(a)
	return err == nil && p.Name == "" && p.Address == a && printableASCII(a)
}

func plainMediaType(ct string) bool {
	mt, params, err := mime.ParseMediaType(ct)
	return err == nil && len(params) == 0 && mt == ct && strings.Count(ct, "/") == 1
}

func printableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func printableASCIIOrUTF8(s string) bool { return utf8.ValidString(s) && !hasControl(s) }

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return true
		}
	}
	return false
}

// messageFor builds the RFC 5322 bytes of a create step. inReplyTo/references are set for replies.
func messageFor(fields map[string]string, atts []outAttachment, inReplyTo, references string) ([]byte, error) {
	mid, err := messageIDHeader(fields[fMessageID])
	if err != nil {
		return nil, err
	}
	t, err := time.Parse(time.RFC3339Nano, fields[fSentAt])
	if err != nil {
		return nil, fmt.Errorf("sentAt: %w", err)
	}
	m := outMessage{messageID: mid, from: fields[fFrom], body: fields[fBody], date: t, inReplyTo: inReplyTo, references: references, atts: atts}
	if s, ok := fields[fSubject]; ok {
		m.subject = &s
	}
	if raw, ok := fields[fTo]; ok {
		_ = json.Unmarshal([]byte(raw), &m.to) // canonical StringList written by fixture.Expand
	}
	return buildMessage(m), nil
}

// seeder carries the state of one Seed call.
type seeder struct {
	p        *Provider
	exp      *fixture.Expanded
	store    capture.Store
	gt       *provider.GroundTruth
	itemIDs  map[string]string // item key → Gmail message ID
	threads  map[string]string // item key → Gmail thread ID
	msgIDs   map[string]string // item key → Message-ID header
	refs     map[string]string // item key → References header value of the item itself
	rawSHA   map[string]string // item key → SHA-256 of the inserted RFC 5322 bytes
	labelOf  map[string]string // item key → current container label ID
	children map[string][]model.Item
}

// Seed implements provider.Seeder. It rejects unsupported plans before making any request, then
// executes the steps in order, and finally reads every message back so that server-assigned
// values are captured from the final state.
func (p *Provider) Seed(ctx context.Context, exp *fixture.Expanded, store capture.Store) (*provider.GroundTruth, error) {
	if err := Validate(exp); err != nil {
		return nil, err
	}
	if p.Mailbox == "" {
		return nil, fmt.Errorf("gmail seed: Mailbox (test mailbox email address) is required")
	}
	s := &seeder{
		p: p, exp: exp, store: store,
		gt: &provider.GroundTruth{
			Tenant: p.Tenant, Provider: Name, FixtureSet: exp.Metadata,
			SourceHash: exp.SourceHash, ExpectedHash: exp.ExpectedHash,
			ContainerIDs: map[string]string{}, ContainerKinds: provider.ContainerKinds(exp), Cat: Catalogue(),
			Meta: map[string]string{
				"api": "Gmail API v1", "baseURL": p.BaseURL, "mailbox": p.Mailbox, "discoveryRevision": "20261210",
				"insert":        "POST /upload/gmail/v1/users/{u}/messages?uploadType=multipart&internalDateSource=" + internalDateSource,
				"markerCarrier": "Message-ID header <EM1-…@" + markerDomain + ">",
			},
		},
		itemIDs: map[string]string{}, threads: map[string]string{}, msgIDs: map[string]string{}, refs: map[string]string{},
		rawSHA: map[string]string{}, labelOf: map[string]string{}, children: map[string][]model.Item{},
	}
	for _, st := range exp.Steps {
		if err := s.step(ctx, st); err != nil {
			return nil, err
		}
	}
	return s.groundTruth(ctx)
}

// call performs one seeding request. Only rate-limited responses (429, 403 rateLimitExceeded /
// userRateLimitExceeded) are retried: those requests were refused, not applied. A 5xx is not
// retried because a non-idempotent insert might have been applied and would then be duplicated.
func (s *seeder) call(ctx context.Context, st fixture.Step, action, key, method, rawURL string, body []byte, contentType string) (*exchange, error) {
	for attempt := 0; ; attempt++ {
		ex, err := s.p.send(ctx, provider.RoleSeed, method, rawURL, body, contentType)
		if err != nil {
			return nil, fmt.Errorf("gmail seed: step %d %s %s: %w", st.Seq, action, key, err)
		}
		ref, err := putCapture(s.store, ex.body)
		if err != nil {
			return nil, err
		}
		s.gt.Log = append(s.gt.Log, provider.SeedLogEntry{Seq: st.Seq, Action: action, Key: key, Status: ex.status, CaptureRef: ref})
		if rateLimited(ex) && attempt < s.p.MaxRetries {
			if err := s.p.waitRetry(ctx, ex, attempt+1); err != nil {
				return nil, fmt.Errorf("gmail seed: step %d %s %s: %w", st.Seq, action, key, err)
			}
			continue
		}
		// Google APIs answer 200 with the resource (Discovery "response" schemas); 201 is
		// accepted defensively.
		if ex.status == http.StatusOK || ex.status == http.StatusCreated {
			return ex, nil
		}
		return nil, fmt.Errorf("gmail seed: step %d %s %s: %s %s: %s", st.Seq, action, key, method, ex.endpoint, describeError(ex))
	}
}

func (s *seeder) callJSON(ctx context.Context, st fixture.Step, action, key, method, rawURL string, v any) (*exchange, error) {
	var body []byte
	ct := ""
	if v != nil {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		body, ct = b, "application/json"
	}
	return s.call(ctx, st, action, key, method, rawURL, body, ct)
}

func (s *seeder) setLastID(id string) { s.gt.Log[len(s.gt.Log)-1].ProviderID = id }

func (s *seeder) step(ctx context.Context, st fixture.Step) error {
	switch st.Action {
	case "createContainer":
		return s.createLabel(ctx, st)
	case "create":
		return s.insert(ctx, st)
	case "delete":
		// POST …/messages/{id}/trash → Message (DocTrash).
		return s.lifecycle(ctx, st, s.p.apiPath("messages", s.itemIDs[st.Key], "trash"), nil)
	case "restore":
		// POST …/messages/{id}/untrash → Message (DocUntrash).
		return s.lifecycle(ctx, st, s.p.apiPath("messages", s.itemIDs[st.Key], "untrash"), nil)
	case "move":
		// POST …/messages/{id}/modify {addLabelIds, removeLabelIds} → Message (DocModify). The
		// message ID does not change: "The immutable ID of the message" (DocMessage).
		dst := s.gt.ContainerIDs[st.Container]
		body := map[string][]string{"addLabelIds": {dst}, "removeLabelIds": {s.labelOf[st.Key]}}
		if err := s.lifecycle(ctx, st, s.p.apiPath("messages", s.itemIDs[st.Key], "modify"), body); err != nil {
			return err
		}
		s.labelOf[st.Key] = dst
		return nil
	default:
		return fmt.Errorf("gmail seed: unsupported action %q", st.Action) // unreachable after Validate
	}
}

func (s *seeder) lifecycle(ctx context.Context, st fixture.Step, rawURL string, body any) error {
	if _, err := s.callJSON(ctx, st, st.Action, st.Key, http.MethodPost, rawURL, body); err != nil {
		return err
	}
	s.setLastID(s.itemIDs[st.Key])
	return nil
}

// createLabel: POST …/labels {name, labelListVisibility, messageListVisibility} → Label
// (DocLabelsCreate; the three fields are "required" for create in the Label resource, DocLabel).
func (s *seeder) createLabel(ctx context.Context, st fixture.Step) error {
	hash8 := s.exp.SourceHash
	if len(hash8) > 8 {
		hash8 = hash8[:8]
	}
	name := fmt.Sprintf("EM %s %s", hash8, st.Name)
	if s.p.LabelSuffix != "" {
		name += " " + s.p.LabelSuffix
	}
	body := map[string]string{"name": name, "labelListVisibility": "labelShow", "messageListVisibility": "show"}
	ex, err := s.callJSON(ctx, st, st.Action, st.Container, http.MethodPost, s.p.apiPath("labels"), body)
	if err != nil {
		return err
	}
	var l gLabel
	if err := json.Unmarshal(ex.body, &l); err != nil || l.ID == "" {
		return fmt.Errorf("gmail seed: step %d: create label: no id in response", st.Seq)
	}
	s.gt.ContainerIDs[st.Container] = l.ID
	s.setLastID(l.ID)
	return nil
}

// insert: POST /upload/gmail/v1/users/{u}/messages?uploadType=multipart → Message (DocInsert,
// DocUploads). The multipart/related body holds the Message metadata (labelIds; threadId for a
// reply) as JSON, then the RFC 5322 message as message/rfc822.
func (s *seeder) insert(ctx context.Context, st fixture.Step) error {
	var atts []outAttachment
	for _, c := range st.Children {
		atts = append(atts, outAttachment{name: c.Fields["name"], contentType: c.Fields["contentType"], content: []byte(s.exp.Blobs[c.Fields["sha256"]])})
	}
	meta := map[string]any{"labelIds": []string{s.gt.ContainerIDs[st.Container]}}
	inReplyTo, refs := "", ""
	if st.Parent != "" {
		// Thread criteria (DocThreadsGuide): threadId on the Message, RFC 2822 References and
		// In-Reply-To headers, matching Subject (checked by Validate).
		meta["threadId"] = s.threads[st.Parent]
		inReplyTo = s.msgIDs[st.Parent]
		refs = strings.TrimSpace(s.refs[st.Parent] + " " + inReplyTo)
	}
	raw, err := messageFor(st.Fields, atts, inReplyTo, refs)
	if err != nil {
		return fmt.Errorf("gmail seed: step %d: %w", st.Seq, err)
	}
	mj, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	boundary := "em_upload_" + capture.Digest(raw)[:32]
	var b strings.Builder
	b.WriteString("--" + boundary + "\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n")
	b.Write(mj)
	b.WriteString("\r\n--" + boundary + "\r\nContent-Type: message/rfc822\r\n\r\n")
	b.Write(raw)
	b.WriteString("\r\n--" + boundary + "--\r\n")
	u := s.p.uploadPath("messages") + "?uploadType=multipart&internalDateSource=" + internalDateSource
	ex, err := s.call(ctx, st, st.Action, st.Key, http.MethodPost, u, []byte(b.String()), mime.FormatMediaType("multipart/related", map[string]string{"boundary": boundary}))
	if err != nil {
		return err
	}
	var m gMessage
	if err := json.Unmarshal(ex.body, &m); err != nil || m.ID == "" {
		return fmt.Errorf("gmail seed: step %d: insert %s: no id in response", st.Seq, st.Key)
	}
	s.setLastID(m.ID)
	if ref, err := putCapture(s.store, raw); err == nil && ref != "" {
		s.rawSHA[st.Key] = ref
	} else if err != nil {
		return err
	}
	s.itemIDs[st.Key] = m.ID
	s.msgIDs[st.Key], _ = messageIDHeader(st.Fields[fMessageID])
	s.refs[st.Key] = refs
	s.labelOf[st.Key] = s.gt.ContainerIDs[st.Container]
	s.children[st.Key] = st.Children
	// Which Message fields insert returns is not documented beyond "an instance of Message"
	// (UNVERIFIED); if threadId is missing it is read with format=minimal ("Returns only email
	// message ID and labels", DocGet). A reply's thread is needed before its insert.
	s.threads[st.Key] = m.ThreadID
	if m.ThreadID == "" {
		ex, err := s.callJSON(ctx, st, "readThread", st.Key, http.MethodGet, s.p.apiPath("messages", m.ID)+"?format=minimal", nil)
		if err != nil {
			return err
		}
		var mm gMessage
		if err := json.Unmarshal(ex.body, &mm); err != nil || mm.ThreadID == "" {
			return fmt.Errorf("gmail seed: step %d: %s has no threadId", st.Seq, st.Key)
		}
		s.threads[st.Key] = mm.ThreadID
		s.setLastID(m.ID)
	}
	return nil
}

// groundTruth records the mailbox historyId after seeding (getProfile, DocGetProfile), reads back
// every message (GET …/messages/{id}?format=full, DocGet) and builds the expected items with
// provider IDs and captured server values. Trashed messages are read back too: a message ID stays
// valid in Trash, and their captured values are compared when a recipe collects deleted items.
func (s *seeder) groundTruth(ctx context.Context) (*provider.GroundTruth, error) {
	readBack := len(s.exp.Steps) // read-back log entries are numbered after the plan
	st := fixture.Step{Seq: readBack, Action: "profile"}
	ex, err := s.callJSON(ctx, st, "profile", "", http.MethodGet, s.p.apiPath("profile"), nil)
	if err != nil {
		return nil, err
	}
	var prof gProfile
	if json.Unmarshal(ex.body, &prof) == nil && prof.HistoryID != "" {
		s.gt.Meta["historyIdAfterSeed"] = prof.HistoryID
	}
	cat := Catalogue()
	for _, want := range s.exp.Items {
		it := want
		it.Fields = copyFields(want.Fields)
		it.ProviderID = s.itemIDs[want.Key]
		st := fixture.Step{Seq: readBack, Action: "readBack", Key: want.Key}
		ex, err := s.callJSON(ctx, st, "readBack", want.Key, http.MethodGet, s.p.apiPath("messages", it.ProviderID)+"?format=full", nil)
		if err != nil {
			return nil, err
		}
		s.setLastID(it.ProviderID)
		var m gMessage
		if err := json.Unmarshal(ex.body, &m); err != nil {
			return nil, fmt.Errorf("gmail seed: read back %s: %w", want.Key, err)
		}
		got := serverFields(m)
		for _, fs := range cat[it.Kind].Fields {
			if fs.Mode != model.Captured {
				continue
			}
			if v, ok := got[fs.Name]; ok {
				it.Fields[fs.Name] = v
			}
		}
		if ref := s.rawSHA[want.Key]; ref != "" {
			it.Fields["seededRawSha256"] = ref // evidence only: no rule compares it
		}
		parts := attachmentParts(m.Payload)
		it.Children = make([]model.Item, len(want.Children))
		for i, c := range want.Children {
			c.Fields = copyFields(c.Fields)
			// MessagePart.partId is "The immutable ID of the message part" (DocMessage); the
			// attachmentId is not documented as stable, so it is not used as an identity.
			for _, pt := range parts {
				if pt.Filename == c.Fields["name"] {
					c.ProviderID = pt.PartID
					break
				}
			}
			it.Children[i] = c
		}
		s.gt.Items = append(s.gt.Items, it)
	}
	model.SortItems(s.gt.Items)
	s.gt.SeededAt = time.Unix(0, 0).UTC().Format(time.RFC3339) // overwritten by the campaign with real time
	return s.gt, nil
}

func putCapture(store capture.Store, body []byte) (string, error) {
	if store == nil || len(body) == 0 {
		return "", nil
	}
	return store.Put(body)
}

func copyFields(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
