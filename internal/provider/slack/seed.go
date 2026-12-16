package slack

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// MetaOldestPrefix prefixes the ground-truth Meta key that holds, per container, the ts of the
// first top-level message seeded there. The collector reads history from that ts (inclusive), so
// messages from earlier runs in the same test channel are out of the window.
const MetaOldestPrefix = "oldest."

// UnsupportedError lists every part of a seeding plan this provider cannot execute through
// documented Slack Web API methods. It is returned before any request is made.
type UnsupportedError struct{ Problems []string }

func (e *UnsupportedError) Error() string {
	return "slack seed: plan uses operations not supported by documented Slack Web API methods:\n  - " +
		strings.Join(e.Problems, "\n  - ")
}

// Validate checks a seeding plan against what this provider can do and reports every problem at
// once. Seed calls it first; it is exported so `fixtures validate`-style tooling can use it.
func Validate(exp *fixture.Expanded) error {
	var probs []string
	bad := func(st fixture.Step, format string, a ...any) {
		probs = append(probs, fmt.Sprintf("step %d (%s %s): %s", st.Seq, st.Action, firstNonEmpty(st.Key, st.Container), fmt.Sprintf(format, a...)))
	}
	if exp.Metadata.Provider != Name {
		probs = append(probs, fmt.Sprintf("fixture metadata.provider is %q, want %q", exp.Metadata.Provider, Name))
	}
	parentOf := map[string]string{}
	hasReplies := map[string]bool{}
	hasFile := map[string]bool{}
	for _, st := range exp.Steps {
		if st.Action == "create" && st.Parent != "" {
			hasReplies[st.Parent] = true
		}
	}
	deleted := map[string]bool{}
	for _, st := range exp.Steps {
		if deleted[st.Key] && st.Action != "createContainer" {
			bad(st, "operation on a deleted message: the Web API has no undelete and the message \"will no longer return in history calls\"")
		}
		switch st.Action {
		case "createContainer":
			if st.Kind != "chat.channel" {
				bad(st, "container kind %q unsupported (only chat.channel, a pre-provisioned public channel)", st.Kind)
			}
		case "create":
			if st.Kind != "chat.message" {
				bad(st, "kind %q unsupported (only chat.message)", st.Kind)
				continue
			}
			parentOf[st.Key] = st.Parent
			if st.Parent != "" {
				if parentOf[st.Parent] != "" {
					bad(st, "reply to a reply: chat.postMessage says to use the parent's ts, not a reply's")
				}
				if deleted[st.Parent] {
					bad(st, "reply to a deleted message")
				}
			}
			checkText(st, bad)
			files := 0
			for _, c := range st.Children {
				switch c.Kind {
				case "chat.reaction":
				case "chat.file":
					files++
					hasFile[st.Key] = true
					content, ok := exp.Blobs[c.Fields["sha256"]]
					switch {
					case c.Fields["sha256"] == "" || !ok:
						bad(st, "file %q needs inline content (fields.content) so it can be uploaded", c.Key)
					case content == "":
						bad(st, "file %q is empty; files.getUploadURLExternal needs the length in bytes and an empty upload is UNVERIFIED", c.Key)
					}
					if c.Fields["name"] == "" {
						bad(st, "file %q needs a name (files.getUploadURLExternal filename is required)", c.Key)
					}
				default:
					bad(st, "child %q kind %q unsupported", c.Key, c.Kind)
				}
			}
			if files > 1 {
				bad(st, "%d files on one message: whether one files.completeUploadExternal call shares several files as one message is UNVERIFIED (one file per message)", files)
			}
			if files > 0 && st.Parent != "" {
				bad(st, "files on a reply are not seeded by this provider (thread_ts uploads not implemented)")
			}
		case "edit":
			if hasFile[st.Key] {
				bad(st, "edit of a file-share message: chat.update behaviour on file shares is UNVERIFIED")
			}
			for n := range st.Fields {
				if n != fText {
					bad(st, "field %q cannot be edited (only text)", n)
				}
			}
			checkText(st, bad)
		case "delete":
			if hasReplies[st.Key] {
				bad(st, "delete of a thread parent: what history returns for a deleted parent with replies is UNVERIFIED")
			}
			if hasFile[st.Key] {
				bad(st, "delete of a file-share message: whether chat.delete also removes the file is UNVERIFIED")
			}
			deleted[st.Key] = true
		case "react":
			for _, c := range st.Children {
				if c.Kind != "chat.reaction" {
					bad(st, "react with child kind %q (only chat.reaction)", c.Kind)
				}
			}
		case "unreact":
		default:
			bad(st, "lifecycle operation %q is not supported for Slack messages (supported: edit, delete, react, unreact)", st.Action)
		}
	}
	if len(probs) > 0 {
		return &UnsupportedError{Problems: probs}
	}
	return nil
}

func checkText(st fixture.Step, bad func(fixture.Step, string, ...any)) {
	if t, ok := st.Fields[fText]; ok {
		if n := utf8.RuneCountInString(EscapeText(t)); n > MaxTextLength {
			bad(st, "text is %d characters after escaping; Slack may split text over %d characters into several messages", n, MaxTextLength)
		}
	}
}

// seeder carries the state of one Seed call.
type seeder struct {
	p       *Provider
	exp     *fixture.Expanded
	store   capture.Store
	gt      *provider.GroundTruth
	ts      map[string]string            // item key → message ts
	channel map[string]string            // item key → channel ID
	parent  map[string]string            // item key → parent key
	emoji   map[string]map[string]string // item key → reaction child key → emoji name
	fileIDs map[string]map[string]string // item key → file child key → file ID
	posted  bool
}

// Seed implements provider.Seeder. It rejects unsupported plans before making any request, then
// executes the steps in order, and finally reads every live message back so that server-assigned
// values are captured from the final state.
func (p *Provider) Seed(ctx context.Context, exp *fixture.Expanded, store capture.Store) (*provider.GroundTruth, error) {
	if err := Validate(exp); err != nil {
		return nil, err
	}
	var missing []string
	for _, c := range exp.Containers {
		if p.Channels[c.Key] == "" {
			missing = append(missing, c.Key)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("slack seed: no channel ID configured for container(s) %s (Provider.Channels)", strings.Join(missing, ", "))
	}
	if p.SeedTokens == nil {
		return nil, fmt.Errorf("slack seed: no SeedTokens configured")
	}
	s := &seeder{
		p: p, exp: exp, store: store,
		gt: &provider.GroundTruth{
			Tenant: p.Workspace, Provider: Name, FixtureSet: exp.Metadata,
			SourceHash: exp.SourceHash, ExpectedHash: exp.ExpectedHash,
			ContainerIDs: map[string]string{}, ContainerKinds: provider.ContainerKinds(exp), Cat: Catalogue(),
			Meta: map[string]string{
				"api": "Slack Web API", "baseURL": p.BaseURL,
				"textEncoding": "&, <, > sent as HTML entities; parse=none on chat.postMessage and chat.update",
			},
		},
		ts: map[string]string{}, channel: map[string]string{}, parent: map[string]string{},
		emoji: map[string]map[string]string{}, fileIDs: map[string]map[string]string{},
	}
	for _, st := range exp.Steps {
		if err := s.step(ctx, st); err != nil {
			return nil, err
		}
	}
	return s.groundTruth(ctx)
}

// call performs one Web API request with bounded retries on documented rate limiting. GET reads are
// also retried on transient server errors; writes are not, because a failed write may have been
// applied (a duplicate post would corrupt the ground truth). A response with ok=false is an error.
func (s *seeder) call(ctx context.Context, st fixture.Step, action, key, httpMethod, method string, args url.Values) (*exchange, error) {
	for attempt := 0; ; attempt++ {
		ex, err := s.p.callAPI(ctx, provider.RoleSeed, s.p.SeedTokens, httpMethod, method, args)
		if err != nil {
			return nil, fmt.Errorf("slack seed: step %d %s %s: %w", st.Seq, action, key, err)
		}
		if err := s.log(st.Seq, action, key, ex); err != nil {
			return nil, err
		}
		retry := rateLimited(ex) || (httpMethod == http.MethodGet && unavailable(ex))
		if retry && attempt < s.p.MaxRetries {
			if err := s.p.waitRetry(ctx, ex, attempt+1); err != nil {
				return nil, fmt.Errorf("slack seed: step %d %s %s: %w", st.Seq, action, key, err)
			}
			continue
		}
		if ex.status != http.StatusOK || !ex.env.OK {
			return nil, fmt.Errorf("slack seed: step %d %s %s: %s: %s", st.Seq, action, key, method, describe(ex))
		}
		return ex, nil
	}
}

func (s *seeder) log(seq int, action, key string, ex *exchange) error {
	ref, err := putCapture(s.store, ex.body)
	if err != nil {
		return err
	}
	s.gt.Log = append(s.gt.Log, provider.SeedLogEntry{Seq: seq, Action: action, Key: key, Status: ex.status, CaptureRef: ref})
	return nil
}

// setLastID stores the provider ID on the most recent log entry.
func (s *seeder) setLastID(id string) { s.gt.Log[len(s.gt.Log)-1].ProviderID = id }

// pace waits PostInterval before every message-creating call except the first (DocRateLimits:
// "no more than one message per second per channel").
func (s *seeder) pace(ctx context.Context) error {
	if s.posted && s.p.PostInterval > 0 {
		if err := s.p.sleep(ctx, s.p.PostInterval); err != nil {
			return err
		}
	}
	s.posted = true
	return nil
}

func (s *seeder) step(ctx context.Context, st fixture.Step) error {
	switch st.Action {
	case "createContainer":
		return s.checkChannel(ctx, st)
	case "create":
		ch := s.gt.ContainerIDs[st.Container]
		s.channel[st.Key], s.parent[st.Key] = ch, st.Parent
		s.emoji[st.Key], s.fileIDs[st.Key] = map[string]string{}, map[string]string{}
		var file *model.Item
		for i := range st.Children {
			if st.Children[i].Kind == "chat.file" {
				file = &st.Children[i]
			}
		}
		var err error
		if file != nil {
			err = s.createWithFile(ctx, st, ch, *file)
		} else {
			err = s.post(ctx, st, ch)
		}
		if err != nil {
			return err
		}
		if st.Parent == "" {
			if k := MetaOldestPrefix + st.Container; s.gt.Meta[k] == "" {
				s.gt.Meta[k] = s.ts[st.Key]
			}
		}
		for _, c := range st.Children {
			if c.Kind == "chat.reaction" {
				if err := s.react(ctx, st, c); err != nil {
					return err
				}
			}
		}
	case "edit":
		// chat.update: "parse ... Defaults to client, unlike chat.postMessage ... If you do not
		// specify a value for this field, the original value set for the message will be
		// overwritten" (DocUpdate), so parse=none is sent again.
		args := url.Values{"channel": {s.channel[st.Key]}, "ts": {s.ts[st.Key]}, "text": {EscapeText(st.Fields[fText])}, "parse": {"none"}}
		if _, err := s.call(ctx, st, st.Action, st.Key, http.MethodPost, "chat.update", args); err != nil {
			return err
		}
		s.setLastID(messageID(s.channel[st.Key], s.ts[st.Key]))
	case "delete":
		args := url.Values{"channel": {s.channel[st.Key]}, "ts": {s.ts[st.Key]}}
		if _, err := s.call(ctx, st, st.Action, st.Key, http.MethodPost, "chat.delete", args); err != nil {
			return err
		}
		s.setLastID(messageID(s.channel[st.Key], s.ts[st.Key]))
	case "react":
		for _, c := range st.Children {
			if err := s.react(ctx, st, c); err != nil {
				return err
			}
		}
	case "unreact":
		name := s.emoji[st.Key][st.ChildKey]
		args := url.Values{"channel": {s.channel[st.Key]}, "timestamp": {s.ts[st.Key]}, "name": {name}}
		if _, err := s.call(ctx, st, st.Action, st.Key+"/"+st.ChildKey, http.MethodPost, "reactions.remove", args); err != nil {
			return err
		}
		delete(s.emoji[st.Key], st.ChildKey)
		s.setLastID(name)
	default:
		return fmt.Errorf("slack seed: unsupported action %q", st.Action) // unreachable after Validate
	}
	return nil
}

// checkChannel reads the configured channel with conversations.info (DocConversationInfo) and
// refuses anything but an existing, public, unarchived channel.
func (s *seeder) checkChannel(ctx context.Context, st fixture.Step) error {
	id := s.p.Channels[st.Container]
	ex, err := s.call(ctx, st, st.Action, st.Container, http.MethodGet, "conversations.info", url.Values{"channel": {id}})
	if err != nil {
		return err
	}
	var r struct {
		Channel struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			IsChannel  bool   `json:"is_channel"`
			IsPrivate  bool   `json:"is_private"`
			IsArchived bool   `json:"is_archived"`
		} `json:"channel"`
	}
	if err := json.Unmarshal(ex.body, &r); err != nil {
		return fmt.Errorf("slack seed: conversations.info %s: %w", st.Container, err)
	}
	c := r.Channel
	if c.ID != id || !c.IsChannel || c.IsPrivate || c.IsArchived {
		return fmt.Errorf("slack seed: container %s: channel %s must be an existing public, unarchived channel (is_channel=%v is_private=%v is_archived=%v)",
			st.Container, id, c.IsChannel, c.IsPrivate, c.IsArchived)
	}
	s.gt.ContainerIDs[st.Container] = id
	s.gt.Meta["channelName."+st.Container] = c.Name
	s.setLastID(id)
	return nil
}

// post sends chat.postMessage (DocPostMessage): text escaped, parse=none ("Set parse to none to
// remove the hyperlinks"), unfurls off, thread_ts for replies.
func (s *seeder) post(ctx context.Context, st fixture.Step, ch string) error {
	if err := s.pace(ctx); err != nil {
		return err
	}
	args := url.Values{"channel": {ch}, "text": {EscapeText(st.Fields[fText])}, "parse": {"none"},
		"unfurl_links": {"false"}, "unfurl_media": {"false"}}
	if st.Parent != "" {
		args.Set("thread_ts", s.ts[st.Parent])
	}
	ex, err := s.call(ctx, st, st.Action, st.Key, http.MethodPost, "chat.postMessage", args)
	if err != nil {
		return err
	}
	var r struct {
		TS string `json:"ts"`
	}
	if err := json.Unmarshal(ex.body, &r); err != nil || r.TS == "" {
		return fmt.Errorf("slack seed: step %d: chat.postMessage %s: no ts in response", st.Seq, st.Key)
	}
	if _, ok := tsTime(r.TS); !ok {
		return fmt.Errorf("slack seed: step %d: chat.postMessage %s: unexpected ts form %q", st.Seq, st.Key, clip(r.TS, 40))
	}
	s.ts[st.Key] = r.TS
	s.setLastID(messageID(ch, r.TS))
	return nil
}

// createWithFile runs the documented upload flow (DocGetUploadURL, DocWorkingWithFiles,
// DocCompleteUpload): get an upload URL, POST the bytes to it, then complete the upload into the
// channel with the message text as initial_comment.
func (s *seeder) createWithFile(ctx context.Context, st fixture.Step, ch string, f model.Item) error {
	content := []byte(s.exp.Blobs[f.Fields["sha256"]])
	name := f.Fields["name"]
	key := st.Key + "/" + f.Key
	ex, err := s.call(ctx, st, "getUploadURL", key, http.MethodPost, "files.getUploadURLExternal",
		url.Values{"filename": {name}, "length": {strconv.Itoa(len(content))}})
	if err != nil {
		return err
	}
	var gu struct {
		UploadURL string `json:"upload_url"`
		FileID    string `json:"file_id"`
	}
	if err := json.Unmarshal(ex.body, &gu); err != nil || gu.UploadURL == "" || gu.FileID == "" {
		return fmt.Errorf("slack seed: step %d: files.getUploadURLExternal %s: no upload_url or file_id", st.Seq, key)
	}
	s.setLastID(gu.FileID)
	// "Slack will return HTTP 200 if the upload is successful; a non-200 response indicates a
	// failure" (DocGetUploadURL). Not retried: whether a failed upload may be repeated is not stated.
	up, err := s.p.upload(ctx, gu.UploadURL, content)
	if err != nil {
		return fmt.Errorf("slack seed: step %d: upload %s: %w", st.Seq, key, err)
	}
	if err := s.log(st.Seq, "uploadFile", key, up); err != nil {
		return err
	}
	s.setLastID(gu.FileID)
	if up.status != http.StatusOK {
		return fmt.Errorf("slack seed: step %d: upload %s: HTTP %d", st.Seq, key, up.status)
	}
	if err := s.pace(ctx); err != nil {
		return err
	}
	filesArg, err := json.Marshal([]map[string]string{{"id": gu.FileID, "title": name}})
	if err != nil {
		return err
	}
	ex, err = s.call(ctx, st, st.Action, st.Key, http.MethodPost, "files.completeUploadExternal",
		url.Values{"files": {string(filesArg)}, "channel_id": {ch}, "initial_comment": {EscapeText(st.Fields[fText])}})
	if err != nil {
		return err
	}
	var cu struct {
		Files []wFile `json:"files"`
	}
	if err := json.Unmarshal(ex.body, &cu); err != nil {
		return fmt.Errorf("slack seed: step %d: files.completeUploadExternal %s: %w", st.Seq, key, err)
	}
	ts := ""
	for _, cf := range cu.Files {
		if cf.ID == gu.FileID {
			ts = shareTS(cf, ch)
		}
	}
	for i := 0; ts == "" && i < s.p.ShareLookups; i++ {
		if ts, err = s.lookupShare(ctx, st, ch, gu.FileID, i+1); err != nil {
			return err
		}
	}
	if ts == "" {
		return fmt.Errorf("slack seed: step %d: file %s was not reported as shared in channel %s; message ts unknown", st.Seq, key, ch)
	}
	s.ts[st.Key] = ts
	s.fileIDs[st.Key][f.Key] = gu.FileID
	s.setLastID(messageID(ch, ts))
	return nil
}

// shareTS returns the ts of the file's (only) share in channel ch: shares.public[channel][].ts, as
// in the completeUploadExternal example of DocWorkingWithFiles.
func shareTS(f wFile, ch string) string {
	for _, sh := range f.Shares.Public[ch] {
		if sh.TS != "" {
			return sh.TS
		}
	}
	return ""
}

// lookupShare asks files.info (DocFilesInfo) for the share, after a backoff pause.
func (s *seeder) lookupShare(ctx context.Context, st fixture.Step, ch, fileID string, attempt int) (string, error) {
	if s.p.Backoff != nil {
		if err := s.p.sleep(ctx, s.p.Backoff(attempt)); err != nil {
			return "", err
		}
	}
	ex, err := s.call(ctx, st, "fileInfo", st.Key, http.MethodGet, "files.info", url.Values{"file": {fileID}})
	if err != nil {
		return "", err
	}
	var r struct {
		File wFile `json:"file"`
	}
	if err := json.Unmarshal(ex.body, &r); err != nil {
		return "", fmt.Errorf("slack seed: files.info %s: %w", fileID, err)
	}
	return shareTS(r.File, ch), nil
}

func (s *seeder) react(ctx context.Context, st fixture.Step, c model.Item) error {
	name := c.Fields["emoji"]
	args := url.Values{"channel": {s.channel[st.Key]}, "timestamp": {s.ts[st.Key]}, "name": {name}}
	if _, err := s.call(ctx, st, "react", st.Key+"/"+c.Key, http.MethodPost, "reactions.add", args); err != nil {
		return err
	}
	s.emoji[st.Key][c.Key] = name
	s.setLastID(name)
	return nil
}

// groundTruth reads back every live message and builds the expected items with provider IDs and
// captured server values.
func (s *seeder) groundTruth(ctx context.Context) (*provider.GroundTruth, error) {
	cat := Catalogue()
	readBack := len(s.exp.Steps) // read-back log entries are numbered after the plan
	for _, want := range s.exp.Items {
		it := want
		it.Fields = copyFields(want.Fields)
		ch := s.channel[want.Key]
		it.ProviderID = messageID(ch, s.ts[want.Key])
		if !want.Deleted {
			m, err := s.readBack(ctx, readBack, want.Key)
			if err != nil {
				return nil, err
			}
			got := messageFields(*m)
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
			switch c.Kind {
			case "chat.reaction":
				c.ProviderID = c.Fields["emoji"] // a reaction is identified by its name on a message
			case "chat.file":
				c.ProviderID = s.fileIDs[want.Key][c.Key]
			}
			it.Children[i] = c
		}
		s.gt.Items = append(s.gt.Items, it)
	}
	model.SortItems(s.gt.Items)
	s.gt.SeededAt = time.Unix(0, 0).UTC().Format(time.RFC3339) // overwritten by the campaign with real time
	return s.gt, nil
}

// maxReadBackPages bounds the thread pages read to find one reply.
const maxReadBackPages = 100

// readBack fetches one message. A top-level message is read with conversations.history using
// both oldest and latest set to its ts, inclusive=true and limit=1. DocHistory's single-message
// recipe says "Set oldest to the ts", while its example request sets latest=ts; with "The most
// recent messages in the time range are returned first", only both bounds together select exactly
// that message under either reading. A reply is looked up in its thread with conversations.replies, whose ts may be
// "either a thread's parent message or a message in the thread" (DocReplies).
func (s *seeder) readBack(ctx context.Context, seq int, key string) (*wMessage, error) {
	ch, ts := s.channel[key], s.ts[key]
	st := fixture.Step{Seq: seq, Action: "readBack", Key: key}
	method, args := "conversations.history", url.Values{"channel": {ch}, "oldest": {ts}, "latest": {ts}, "inclusive": {"true"}, "limit": {"1"}}
	if pk := s.parent[key]; pk != "" {
		method = "conversations.replies"
		args = url.Values{"channel": {ch}, "ts": {s.ts[pk]}, "oldest": {ts}, "inclusive": {"true"}, "limit": {"100"}}
	}
	seen := map[string]bool{}
	for page := 0; page < maxReadBackPages; page++ {
		ex, err := s.call(ctx, st, "readBack", key, http.MethodGet, method, args)
		if err != nil {
			return nil, err
		}
		s.setLastID(messageID(ch, ts))
		var pg wPage
		if err := json.Unmarshal(ex.body, &pg); err != nil {
			return nil, fmt.Errorf("slack seed: read back %s: %w", key, err)
		}
		for i := range pg.Messages {
			if pg.Messages[i].TS == ts {
				return &pg.Messages[i], nil
			}
		}
		next := pg.ResponseMetadata.NextCursor
		if next == "" || seen[next] || method == "conversations.history" {
			break
		}
		seen[next] = true
		args.Set("cursor", next)
	}
	return nil, fmt.Errorf("slack seed: read back %s: message %s not returned by %s", key, messageID(ch, ts), method)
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

// sortedKeys returns the keys of m in order.
func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
