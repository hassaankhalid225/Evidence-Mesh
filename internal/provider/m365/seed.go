package m365

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// MaxAttachmentBytes is the largest attachment the seeder adds with a single POST: the add
// attachment operation "limits the size of the attachment you can add to under 3 MB"
// (DocAddAttachment). Larger files need an upload session, which this provider does not implement.
const MaxAttachmentBytes = SingleRequestUploadBytes - 1

// editableFields are the message fields an edit step may change. All three are "Updatable only if
// isDraft = true" (DocUpdateMessage); seeded messages are drafts.
var editableFields = map[string]bool{fSubject: true, fBody: true, fTo: true}

// UnsupportedError lists every part of a seeding plan this provider cannot execute through
// documented Graph operations. It is returned before any request is made.
type UnsupportedError struct{ Problems []string }

func (e *UnsupportedError) Error() string {
	return "m365 seed: plan uses operations not supported by documented Microsoft Graph mail APIs:\n  - " +
		strings.Join(e.Problems, "\n  - ")
}

// Validate checks a seeding plan against what this provider can do and reports every problem at
// once. Seed calls it first; it is exported so `fixtures validate`-style tooling can use it.
func Validate(exp *fixture.Expanded) error {
	cat := Catalogue()
	var probs []string
	bad := func(st fixture.Step, format string, a ...any) {
		probs = append(probs, fmt.Sprintf("step %d (%s %s): %s", st.Seq, st.Action, firstNonEmpty(st.Key, st.Container), fmt.Sprintf(format, a...)))
	}
	if exp.Metadata.Provider != Name {
		probs = append(probs, fmt.Sprintf("fixture metadata.provider is %q, want %q", exp.Metadata.Provider, Name))
	}
	deleted := map[string]bool{}
	for _, st := range exp.Steps {
		if deleted[st.Key] && st.Action != "createContainer" {
			bad(st, "operation on a deleted message: there is no documented Graph restore, and the item now lives in Deleted Items")
		}
		switch st.Action {
		case "createContainer":
			if st.Kind != "mail.folder" {
				bad(st, "container kind %q unsupported (only mail.folder)", st.Kind)
			}
		case "create":
			if st.Kind != "mail.message" {
				bad(st, "kind %q unsupported (only mail.message)", st.Kind)
				continue
			}
			if st.Parent != "" {
				bad(st, "replies (parent %q) are not seeded by this provider", st.Parent)
			}
			probs = append(probs, checkFields(st, cat["mail.message"], st.Fields, nil)...)
			for _, c := range st.Children {
				if c.Kind != "mail.attachment" {
					bad(st, "child %q kind %q unsupported (only mail.attachment)", c.Key, c.Kind)
					continue
				}
				probs = append(probs, checkFields(st, cat["mail.attachment"], c.Fields, nil)...)
				sha, ok := c.Fields["sha256"]
				content, have := exp.Blobs[sha]
				if !ok || !have {
					bad(st, "attachment %q needs inline content (fields.content) so it can be uploaded", c.Key)
				} else if len(content) > MaxAttachmentBytes {
					bad(st, "attachment %q is %d bytes; a single POST accepts under 3 MB (upload sessions not implemented)", c.Key, len(content))
				}
			}
		case "edit":
			probs = append(probs, checkFields(st, cat["mail.message"], st.Fields, editableFields)...)
		case "delete":
			deleted[st.Key] = true
		case "move":
		default:
			bad(st, "lifecycle operation %q is not supported for Graph mail (supported: edit on drafts, delete, move)", st.Action)
		}
	}
	if len(probs) > 0 {
		return &UnsupportedError{Problems: probs}
	}
	return nil
}

// checkFields reports fields that are unknown, not settable, or (when allowed != nil) not allowed.
func checkFields(st fixture.Step, spec model.KindSpec, fields map[string]string, allowed map[string]bool) []string {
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
		case !fs.Settable:
			out = append(out, fmt.Sprintf("step %d (%s %s): field %q is server-assigned in Graph and cannot be seeded", st.Seq, st.Action, st.Key, n))
		case allowed != nil && !allowed[n]:
			out = append(out, fmt.Sprintf("step %d (%s %s): field %q cannot be edited", st.Seq, st.Action, st.Key, n))
		}
	}
	return out
}

// seeder carries the state of one Seed call.
type seeder struct {
	p        *Provider
	exp      *fixture.Expanded
	store    capture.Store
	gt       *provider.GroundTruth
	itemIDs  map[string]string            // item key → message ID
	childIDs map[string]map[string]string // item key → child key → attachment ID
}

// Seed implements provider.Seeder. It rejects unsupported plans before making any request, then
// executes the steps in order, and finally reads every live message back so that server-assigned
// values are captured from the final state.
func (p *Provider) Seed(ctx context.Context, exp *fixture.Expanded, store capture.Store) (*provider.GroundTruth, error) {
	if err := Validate(exp); err != nil {
		return nil, err
	}
	if p.Mailbox == "" {
		return nil, fmt.Errorf("m365 seed: Mailbox (test mailbox user id or UPN) is required")
	}
	s := &seeder{
		p: p, exp: exp, store: store,
		gt: &provider.GroundTruth{
			Tenant: p.Tenant, Provider: Name, FixtureSet: exp.Metadata,
			SourceHash: exp.SourceHash, ExpectedHash: exp.ExpectedHash,
			ContainerIDs: map[string]string{}, ContainerKinds: provider.ContainerKinds(exp), Cat: Catalogue(),
			Meta: map[string]string{
				"api": "Microsoft Graph v1.0", "baseURL": p.BaseURL, "mailbox": p.Mailbox,
				"idType": "ImmutableId (Prefer header on every request)", "seedBodyContentType": "text",
			},
		},
		itemIDs: map[string]string{}, childIDs: map[string]map[string]string{},
	}
	for _, st := range exp.Steps {
		if err := s.step(ctx, st); err != nil {
			return nil, err
		}
	}
	return s.groundTruth(ctx)
}

// call performs one seeding request with bounded retries on 429 and 503 (requests that were not
// processed; https://learn.microsoft.com/graph/errors). Other failures are not retried, because a
// non-idempotent POST might have been applied.
func (s *seeder) call(ctx context.Context, st fixture.Step, action, key, method, rawURL string, body any, want ...int) (*exchange, error) {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = b
	}
	for attempt := 0; ; attempt++ {
		ex, err := s.p.send(ctx, provider.RoleSeed, method, rawURL, payload, preferTextBody)
		if err != nil {
			return nil, fmt.Errorf("m365 seed: step %d %s %s: %w", st.Seq, action, key, err)
		}
		ref, err := putCapture(s.store, ex.body)
		if err != nil {
			return nil, err
		}
		s.gt.Log = append(s.gt.Log, provider.SeedLogEntry{Seq: st.Seq, Action: action, Key: key, Status: ex.status, CaptureRef: ref})
		if (ex.status == http.StatusTooManyRequests || ex.status == http.StatusServiceUnavailable) && attempt < s.p.MaxRetries {
			d := s.p.retryDelay(ex.header, attempt+1)
			if s.p.MaxRetryAfter > 0 && d > s.p.MaxRetryAfter {
				return nil, fmt.Errorf("m365 seed: step %d %s %s: Retry-After %s exceeds limit %s", st.Seq, action, key, d, s.p.MaxRetryAfter)
			}
			if err := s.p.sleep(ctx, d); err != nil {
				return nil, err
			}
			continue
		}
		for _, w := range want {
			if ex.status == w {
				return ex, nil
			}
		}
		return nil, fmt.Errorf("m365 seed: step %d %s %s: %s %s: %s", st.Seq, action, key, method, ex.endpoint, describeError(ex))
	}
}

// setLastID stores the provider ID on the most recent log entry.
func (s *seeder) setLastID(id string) { s.gt.Log[len(s.gt.Log)-1].ProviderID = id }

func (s *seeder) step(ctx context.Context, st fixture.Step) error {
	switch st.Action {
	case "createContainer":
		// POST /users/{id}/mailFolders {displayName} → 201 mailFolder (DocCreateFolder).
		hash8 := s.exp.SourceHash
		if len(hash8) > 8 {
			hash8 = hash8[:8]
		}
		name := fmt.Sprintf("EM %s %s", hash8, st.Name)
		if s.p.FolderSuffix != "" {
			name += " " + s.p.FolderSuffix
		}
		ex, err := s.call(ctx, st, st.Action, st.Container, http.MethodPost, s.p.userPath("mailFolders"), map[string]any{"displayName": name}, http.StatusCreated, http.StatusOK)
		if err != nil {
			return err
		}
		var f gFolder
		if err := json.Unmarshal(ex.body, &f); err != nil || f.ID == "" {
			return fmt.Errorf("m365 seed: step %d: create folder: no id in response", st.Seq)
		}
		s.gt.ContainerIDs[st.Container] = f.ID
		s.setLastID(f.ID)
	case "create":
		// POST /users/{id}/mailFolders/{id}/messages → 201 message (DocCreateMessage). The doc's
		// text says 201 Created while its example shows 200 OK, so both are accepted.
		ex, err := s.call(ctx, st, st.Action, st.Key, http.MethodPost, s.p.userPath("mailFolders", s.gt.ContainerIDs[st.Container], "messages"),
			messageBody(st.Fields), http.StatusCreated, http.StatusOK)
		if err != nil {
			return err
		}
		var m gMessage
		if err := json.Unmarshal(ex.body, &m); err != nil || m.ID == "" {
			return fmt.Errorf("m365 seed: step %d: create message %s: no id in response", st.Seq, st.Key)
		}
		s.itemIDs[st.Key] = m.ID
		s.setLastID(m.ID)
		s.childIDs[st.Key] = map[string]string{}
		for _, c := range st.Children {
			if err := s.addAttachment(ctx, st, c); err != nil {
				return err
			}
		}
	case "edit":
		// PATCH /users/{id}/messages/{id} → 200 message (DocUpdateMessage).
		ex, err := s.call(ctx, st, st.Action, st.Key, http.MethodPatch, s.p.userPath("messages", s.itemIDs[st.Key]), messageBody(st.Fields), http.StatusOK)
		if err != nil {
			return err
		}
		s.setLastID(idOr(ex.body, s.itemIDs[st.Key]))
	case "delete":
		// DELETE /users/{id}/messages/{id} → 204 (DocDeleteMessage).
		if _, err := s.call(ctx, st, st.Action, st.Key, http.MethodDelete, s.p.userPath("messages", s.itemIDs[st.Key]), nil, http.StatusNoContent); err != nil {
			return err
		}
		s.setLastID(s.itemIDs[st.Key])
	case "move":
		// POST /users/{id}/messages/{id}/move {destinationId} → 201 message (DocMoveMessage). The
		// move "creates a new copy of the message in the destination folder": with immutable IDs
		// the ID should not change (DocImmutableID), but the ID returned is used either way.
		ex, err := s.call(ctx, st, st.Action, st.Key, http.MethodPost, s.p.userPath("messages", s.itemIDs[st.Key], "move"),
			map[string]string{"destinationId": s.gt.ContainerIDs[st.Container]}, http.StatusCreated, http.StatusOK)
		if err != nil {
			return err
		}
		s.itemIDs[st.Key] = idOr(ex.body, s.itemIDs[st.Key])
		s.setLastID(s.itemIDs[st.Key])
	default:
		return fmt.Errorf("m365 seed: unsupported action %q", st.Action) // unreachable after Validate
	}
	return nil
}

// addAttachment posts one fileAttachment with base64 contentBytes (DocAddAttachment, DocFileAttachment).
func (s *seeder) addAttachment(ctx context.Context, st fixture.Step, c model.Item) error {
	content := s.exp.Blobs[c.Fields["sha256"]]
	body := map[string]any{
		"@odata.type":  fileAttachmentType,
		"name":         c.Fields["name"],
		"contentBytes": base64.StdEncoding.EncodeToString([]byte(content)),
	}
	if ct, ok := c.Fields["contentType"]; ok {
		body["contentType"] = ct
	}
	key := st.Key + "/" + c.Key
	ex, err := s.call(ctx, st, "addAttachment", key, http.MethodPost, s.p.userPath("messages", s.itemIDs[st.Key], "attachments"), body, http.StatusCreated, http.StatusOK)
	if err != nil {
		return err
	}
	var a gAttachment
	if err := json.Unmarshal(ex.body, &a); err != nil || a.ID == "" {
		return fmt.Errorf("m365 seed: step %d: add attachment %s: no id in response", st.Seq, key)
	}
	s.childIDs[st.Key][c.Key] = a.ID
	s.setLastID(a.ID)
	return nil
}

// messageBody maps canonical fields onto the documented message JSON (DocMessage). Bodies are sent
// as text; the marker is already part of the subject.
func messageBody(fields map[string]string) map[string]any {
	out := map[string]any{}
	if v, ok := fields[fSubject]; ok {
		out["subject"] = v
	}
	if v, ok := fields[fBody]; ok {
		out["body"] = gBody{ContentType: "text", Content: v}
	}
	if v, ok := fields[fTo]; ok {
		var addrs []string
		_ = json.Unmarshal([]byte(v), &addrs) // canonical StringList written by fixture.Expand
		rs := make([]gRecipient, 0, len(addrs))
		for _, a := range addrs {
			rs = append(rs, gRecipient{EmailAddress: gEmailAddress{Address: a}})
		}
		out["toRecipients"] = rs
	}
	return out
}

func idOr(body []byte, fallback string) string {
	var m struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(body, &m) == nil && m.ID != "" {
		return m.ID
	}
	return fallback
}

// groundTruth reads back every live message (GET /users/{id}/messages/{id}, DocGetMessage) and
// builds the expected items with provider IDs and captured server values.
func (s *seeder) groundTruth(ctx context.Context) (*provider.GroundTruth, error) {
	cat := Catalogue()
	readBack := len(s.exp.Steps) // read-back log entries are numbered after the plan
	for _, want := range s.exp.Items {
		it := want
		it.Fields = copyFields(want.Fields)
		it.ProviderID = s.itemIDs[want.Key]
		if !want.Deleted {
			st := fixture.Step{Seq: readBack, Action: "readBack", Key: want.Key}
			ex, err := s.call(ctx, st, "readBack", want.Key, http.MethodGet,
				s.p.userPath("messages", it.ProviderID)+"?$select="+strings.Join(selectMessage, ","), nil, http.StatusOK)
			if err != nil {
				return nil, err
			}
			s.setLastID(it.ProviderID)
			var m gMessage
			if err := json.Unmarshal(ex.body, &m); err != nil {
				return nil, fmt.Errorf("m365 seed: read back %s: %w", want.Key, err)
			}
			got := messageFields(m)
			for _, fs := range cat[it.Kind].Fields {
				if fs.Mode != model.Captured {
					continue
				}
				if v, ok := got[fs.Name]; ok {
					it.Fields[fs.Name] = v
				}
			}
		}
		it.Children = make([]model.Item, len(want.Children))
		for i, c := range want.Children {
			c.Fields = copyFields(c.Fields)
			c.ProviderID = s.childIDs[want.Key][c.Key]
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
