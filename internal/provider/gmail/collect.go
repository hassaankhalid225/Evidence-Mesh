package gmail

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

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// MaxPageSize is the largest documented maxResults for users.messages.list: "This field defaults
// to 100. The maximum allowed value for this field is 500." (DocList).
const MaxPageSize = 500

// Collection methods.
const (
	// MethodList reads each listed message with format=full (parsed MIME tree) and downloads
	// attachments with users.messages.attachments.get.
	MethodList = "list"
	// MethodListRaw reads each listed message with format=raw (the whole RFC 2822 message,
	// base64url) and parses it locally; attachments come from the raw bytes.
	MethodListRaw = "list-raw"
)

// collector carries the state of one Collect call.
type collector struct {
	p        *Provider
	r        provider.Recipe
	store    capture.Store
	col      *provider.Collection
	seq      int
	nonFinal []int
	links    []threadLink
}

// threadLink is what is needed to resolve a reply's parent after all containers are collected.
type threadLink struct {
	idx       int    // index into col.Items
	msgID     string // Message-ID header as collected
	inReplyTo string
	threadID  string
}

// Collect implements provider.Collector. For every container label it records the label's
// reported totals, lists the label's messages with maxResults paging, follows nextPageToken,
// reads every message, and (for MethodList with DownloadContent) downloads and hashes every
// attachment. Replies are linked to their parent after all containers are read.
func (p *Provider) Collect(ctx context.Context, gt *provider.GroundTruth, r provider.Recipe, store capture.Store) (*provider.Collection, error) {
	if r.Method == "" {
		r.Method = MethodList
	}
	if r.Method != MethodList && r.Method != MethodListRaw {
		return nil, fmt.Errorf("gmail collect: method %q not supported (%q or %q)", r.Method, MethodList, MethodListRaw)
	}
	if r.PageSize < 1 || r.PageSize > MaxPageSize {
		return nil, fmt.Errorf("gmail collect: recipe pageSize must be 1..%d (documented maxResults range), got %d", MaxPageSize, r.PageSize)
	}
	if store == nil {
		return nil, fmt.Errorf("gmail collect: a capture store is required")
	}
	keys := r.Containers
	if len(keys) == 0 {
		for k := range gt.ContainerIDs {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	format := "full"
	if r.Method == MethodListRaw {
		format = "raw"
	}
	c := &collector{
		p: p, r: r, store: store,
		col: &provider.Collection{Recipe: r, PageSize: r.PageSize, Items: []model.Item{},
			Telemetry: provider.Telemetry{ReportedTotals: map[string]int{}, APIMeta: map[string]string{
				"api": "Gmail API v1", "listEndpoint": "GET /gmail/v1/users/{u}/messages?labelIds={label}",
				"getFormat": format, "includeSpamTrash": strconv.FormatBool(r.IncludeDeleted),
				// maxResults is a maximum ("Maximum number of messages to return", DocList); the
				// requested value is used for page-boundary analysis and observed counts are
				// recorded below as evidence.
				"pageSizeSource": "requested maxResults (documented maximum 500)",
				// labels.get messagesTotal is recorded per container but not used as a reported
				// total (COMP-006): whether it counts trashed or spam messages is not documented.
				"reportedTotals": "not used: label messagesTotal semantics for TRASH/SPAM undocumented",
			}}},
	}
	if r.IncludeDeleted {
		c.col.Telemetry.APIMeta["includeDeleted"] = "includeSpamTrash=true; trashed messages are returned with the TRASH label (" + DocList + ")"
	}
	if err := c.profile(ctx); err != nil {
		return nil, err
	}
	for _, ck := range keys {
		lid, ok := gt.ContainerIDs[ck]
		if !ok {
			return nil, fmt.Errorf("gmail collect: unknown container %q", ck)
		}
		if err := c.labelTotal(ctx, ck, lid); err != nil {
			return nil, err
		}
		if err := c.listLabel(ctx, ck, lid, format); err != nil {
			return nil, err
		}
	}
	c.linkReplies()
	if r.IncludeHistory {
		if err := c.history(ctx, gt.Meta["historyIdAfterSeed"]); err != nil {
			return nil, err
		}
	}
	c.summarisePages()
	return c.col, nil
}

// get performs a GET with bounded retries on rate limits and 5xx and records every attempt. The
// final record is returned unappended so the caller can add item counts.
func (c *collector) get(ctx context.Context, rawURL, ck string, page int, okStatus ...int) (*exchange, provider.RequestRecord, error) {
	for attempt := 0; ; attempt++ {
		ex, err := c.p.send(ctx, provider.RoleCollect, http.MethodGet, rawURL, nil, "")
		if err != nil {
			return nil, provider.RequestRecord{}, fmt.Errorf("gmail collect: %w", err)
		}
		ref, err := c.store.Put(ex.body)
		if err != nil {
			return nil, provider.RequestRecord{}, err
		}
		rec := provider.RequestRecord{Seq: c.seq, Method: ex.method, Endpoint: ex.endpoint, Status: ex.status, Container: ck, Page: page,
			CaptureRef: ref, Retry: attempt > 0, StartedAt: ex.started.UTC().Format(time.RFC3339Nano),
			DurationMillis: ex.elapsed.Milliseconds(), Headers: provider.SafeResponseHeaders(ex.header),
			// PRD FR-REC-03: the hash of the pageToken the request sent, and the API version its
			// path names.
			PageTokenHash: provider.PageTokenHash(queryValue(rawURL, "pageToken")), APIVersion: gmailVersion(ex.endpoint)}
		c.seq++
		limited, failed := rateLimited(ex), serverError(ex.status)
		switch {
		case limited:
			// Telemetry.Throttled counts 429 and the documented 403 rate-limit responses alike.
			c.col.Telemetry.Throttled++
		case ex.status >= 500:
			c.col.Telemetry.ServerErrors++
		}
		if (limited || failed) && attempt < c.p.MaxRetries {
			c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
			c.col.Telemetry.Retries++
			if err := c.p.waitRetry(ctx, ex, attempt+1); err != nil {
				return nil, rec, fmt.Errorf("gmail collect: %w", err)
			}
			continue
		}
		if ex.status == http.StatusOK || containsInt(okStatus, ex.status) {
			return ex, rec, nil
		}
		c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
		return nil, rec, fmt.Errorf("gmail collect: GET %s: %s", ex.endpoint, describeError(ex))
	}
}

func containsInt(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// profile records the mailbox's current historyId (getProfile, DocGetProfile) as evidence of the
// state the collection saw.
func (c *collector) profile(ctx context.Context) error {
	ex, rec, err := c.get(ctx, c.p.apiPath("profile"), "", -1)
	if err != nil {
		return err
	}
	c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
	var prof gProfile
	if json.Unmarshal(ex.body, &prof) == nil && prof.HistoryID != "" {
		c.col.Telemetry.APIMeta["historyIdAtCollection"] = prof.HistoryID
	}
	return nil
}

// labelTotal reads the label (labels.get, DocLabelsGet) and records messagesTotal ("The total
// number of messages with the label", DocLabel) as evidence only; see Collect.
func (c *collector) labelTotal(ctx context.Context, ck, lid string) error {
	ex, rec, err := c.get(ctx, c.p.apiPath("labels", lid), ck, -1)
	if err != nil {
		return err
	}
	c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
	var l gLabel
	if err := json.Unmarshal(ex.body, &l); err != nil {
		return fmt.Errorf("gmail collect: decode label %s: %w", ck, err)
	}
	if l.MessagesTotal != nil {
		c.col.Telemetry.APIMeta["labelMessagesTotal."+ck] = strconv.Itoa(*l.MessagesTotal)
	}
	return nil
}

// listLabel pages through one label. Every page repeats the first request's parameters and adds
// pageToken = the previous response's nextPageToken, used verbatim ("Page token to retrieve a
// specific page of results in the list", DocList). A repeated token stops the run with an error.
func (c *collector) listLabel(ctx context.Context, ck, lid, format string) error {
	q := url.Values{}
	q.Set("labelIds", lid)
	q.Set("maxResults", strconv.Itoa(c.r.PageSize))
	if c.r.IncludeDeleted {
		q.Set("includeSpamTrash", "true")
	}
	base := c.p.apiPath("messages") + "?" + q.Encode()
	pos := 0
	seen := map[string]bool{}
	token := ""
	for page := 0; ; page++ {
		u := base
		if page > 0 {
			u += "&pageToken=" + url.QueryEscape(token)
		}
		ex, rec, err := c.get(ctx, u, ck, page)
		if err != nil {
			return err
		}
		var pg gListMessages
		if err := json.Unmarshal(ex.body, &pg); err != nil {
			c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
			return fmt.Errorf("gmail collect: decode page %d of %s: %w", page, ck, err)
		}
		rec.Items = len(pg.Messages)
		c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
		if page == 0 && pg.ResultSizeEstimate != nil {
			// "Estimated total number of results" (DocList): an estimate, so evidence only.
			c.col.Telemetry.APIMeta["resultSizeEstimate."+ck] = strconv.Itoa(*pg.ResultSizeEstimate)
		}
		if pg.NextPageToken != "" {
			c.nonFinal = append(c.nonFinal, len(pg.Messages))
		}
		for _, m := range pg.Messages {
			it, link, err := c.message(ctx, m.ID, ck, format, pos)
			if err != nil {
				return err
			}
			link.idx = len(c.col.Items)
			c.links = append(c.links, link)
			c.col.Items = append(c.col.Items, it)
			pos++
		}
		if pg.NextPageToken == "" {
			return nil
		}
		if seen[pg.NextPageToken] {
			return fmt.Errorf("gmail collect: %s: nextPageToken repeated on page %d (pagination loop)", ck, page)
		}
		seen[pg.NextPageToken] = true
		token = pg.NextPageToken
	}
}

// message reads one listed message ("each message resource contains only an id and a threadId",
// DocList) with users.messages.get and maps it onto the canonical model.
func (c *collector) message(ctx context.Context, id, ck, format string, pos int) (model.Item, threadLink, error) {
	ex, rec, err := c.get(ctx, c.p.apiPath("messages", id)+"?format="+format, ck, -1)
	if err != nil {
		return model.Item{}, threadLink{}, err
	}
	c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
	var m gMessage
	if err := json.Unmarshal(ex.body, &m); err != nil {
		return model.Item{}, threadLink{}, fmt.Errorf("gmail collect: decode message %s: %w", id, err)
	}
	it := model.Item{Kind: "mail.message", Container: ck, ProviderID: m.ID, RawRef: rec.CaptureRef, Position: pos, Fields: map[string]string{}}
	var link threadLink
	if format == "raw" {
		err = c.fromRaw(&it, &link, m)
	} else {
		err = c.fromFull(ctx, &it, &link, m, ck, rec.CaptureRef)
	}
	if err != nil {
		return model.Item{}, threadLink{}, err
	}
	for k, v := range serverFields(m) {
		it.Fields[k] = v
	}
	if m.HistoryID != "" {
		it.Fields["historyId"] = m.HistoryID // evidence only: changes with every label change
	}
	for _, l := range m.LabelIDs {
		if l == labelTrash {
			it.Deleted = true
		}
	}
	link.threadID = m.ThreadID
	return it, link, nil
}

// serverFields maps the Gmail-assigned message properties onto captured canonical fields.
func serverFields(m gMessage) map[string]string {
	f := map[string]string{}
	if m.InternalDate != "" {
		if ms, err := strconv.ParseInt(m.InternalDate, 10, 64); err == nil {
			f[fReceivedAt] = model.FormatTime(time.UnixMilli(ms))
		} else {
			f[fReceivedAt] = m.InternalDate // not epoch ms: reported as an invalid timestamp
		}
	}
	if m.ThreadID != "" {
		f[fThreadID] = m.ThreadID
	}
	if m.LabelIDs != nil {
		ls := make([]string, len(m.LabelIDs)) // an empty list stays [] (not null)
		copy(ls, m.LabelIDs)
		sort.Strings(ls) // no order is documented for labelIds
		if b, err := canon.Marshal(ls); err == nil {
			f[fLabelIDs] = string(b)
		}
	}
	return f
}

// fromFull maps a format=full message: headers from payload.headers, the body from the first
// non-attachment text/plain part, attachments from parts with a filename.
func (c *collector) fromFull(ctx context.Context, it *model.Item, link *threadLink, m gMessage, ck, ref string) error {
	if m.Payload == nil {
		return nil // absent payload: every content field is reported missing
	}
	fields, marker, irt := headerFields(func(name string) (string, bool) {
		for _, h := range m.Payload.Headers {
			if strings.EqualFold(h.Name, name) {
				return h.Value, true
			}
		}
		return "", false
	})
	for k, v := range fields {
		it.Fields[k] = v
	}
	it.Marker, link.inReplyTo = marker, irt
	for _, h := range m.Payload.Headers {
		if strings.EqualFold(h.Name, "Message-ID") {
			link.msgID = strings.TrimSpace(h.Value)
			break
		}
	}
	var bodyErr error
	walkParts(m.Payload, func(pt *gPart) {
		if bodyErr != nil {
			return
		}
		if pt.Filename != "" {
			ci, err := c.attachment(ctx, m.ID, pt, ck, ref, len(it.Children))
			if err != nil {
				bodyErr = err
				return
			}
			it.Children = append(it.Children, ci)
			return
		}
		if _, done := it.Fields[fBody]; !done && strings.EqualFold(pt.MimeType, "text/plain") {
			b, err := c.partData(ctx, m.ID, pt, ck, true)
			if err != nil {
				bodyErr = err
				return
			}
			if b != nil {
				it.Fields[fBody] = string(b)
			}
		}
	})
	return bodyErr
}

// walkParts visits a MIME part tree depth-first in document order.
func walkParts(p *gPart, f func(*gPart)) {
	if p == nil {
		return
	}
	f(p)
	for i := range p.Parts {
		walkParts(&p.Parts[i], f)
	}
}

// attachmentParts returns the parts that carry a filename ("Only present if this message part
// represents an attachment", DocMessage).
func attachmentParts(p *gPart) []gPart {
	var out []gPart
	walkParts(p, func(pt *gPart) {
		if pt.Filename != "" {
			out = append(out, *pt)
		}
	})
	return out
}

// partData returns a part's content: body.data when present, else (when fetch is true) the
// external attachment ("When present, contains the ID of an external attachment that can be
// retrieved in a separate messages.attachments.get request", DocMessage MessagePartBody). nil
// means the content was not obtained.
func (c *collector) partData(ctx context.Context, msgID string, pt *gPart, ck string, fetch bool) ([]byte, error) {
	if pt.Body == nil {
		return nil, nil
	}
	if pt.Body.AttachmentID == "" {
		b, err := decodeBase64URL(pt.Body.Data)
		if err != nil {
			return nil, fmt.Errorf("gmail collect: message %s part %q: data is not base64url: %w", msgID, pt.PartID, err)
		}
		return b, nil
	}
	if !fetch {
		return nil, nil
	}
	// GET …/messages/{messageId}/attachments/{id} → MessagePartBody (DocAttachmentsGet).
	ex, rec, err := c.get(ctx, c.p.apiPath("messages", msgID, "attachments", pt.Body.AttachmentID), ck, -1)
	if err != nil {
		return nil, err
	}
	c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
	var body gPartBody
	if err := json.Unmarshal(ex.body, &body); err != nil {
		return nil, fmt.Errorf("gmail collect: decode attachment of %s: %w", msgID, err)
	}
	b, err := decodeBase64URL(body.Data)
	if err != nil {
		return nil, fmt.Errorf("gmail collect: attachment of %s: data is not base64url: %w", msgID, err)
	}
	return b, nil
}

// attachment maps one attachment part. The collector hashes the bytes it received; Gmail's
// MessagePartBody.size is kept only as reportedSize.
func (c *collector) attachment(ctx context.Context, msgID string, pt *gPart, ck, ref string, pos int) (model.Item, error) {
	ci := model.Item{Kind: "mail.attachment", ProviderID: pt.PartID, RawRef: ref, Position: pos,
		Fields: map[string]string{"name": pt.Filename, "contentType": strings.ToLower(pt.MimeType)}}
	if pt.Body != nil && pt.Body.Size != nil {
		ci.Fields["reportedSize"] = strconv.Itoa(*pt.Body.Size)
	}
	content, err := c.partData(ctx, msgID, pt, ck, c.r.DownloadContent)
	if err != nil {
		return model.Item{}, err
	}
	if content != nil {
		ci.Fields["sha256"] = capture.Digest(content)
		ci.Fields["size"] = strconv.Itoa(len(content))
	}
	return ci, nil
}

// fromRaw maps a format=raw message: "The entire email message in an RFC 2822 formatted and
// base64url encoded string" (DocMessage), parsed locally. rawSha256 records the exact bytes.
func (c *collector) fromRaw(it *model.Item, link *threadLink, m gMessage) error {
	raw, err := decodeBase64URL(m.Raw)
	if err != nil {
		return fmt.Errorf("gmail collect: message %s: raw is not base64url: %w", m.ID, err)
	}
	if len(raw) == 0 {
		return nil // no raw content: every content field is reported missing
	}
	it.Fields["rawSha256"] = capture.Digest(raw) // evidence only: no rule compares it
	pr, err := parseRaw(raw)
	if err != nil {
		return fmt.Errorf("gmail collect: message %s: %w", m.ID, err)
	}
	fields, marker, irt := headerFields(func(name string) (string, bool) {
		vs := pr.header[http.CanonicalHeaderKey(name)] // mail.Header keys are canonical ("Message-Id")
		if len(vs) == 0 {
			return "", false
		}
		return vs[0], true
	})
	for k, v := range fields {
		it.Fields[k] = v
	}
	it.Marker, link.inReplyTo = marker, irt
	link.msgID = strings.TrimSpace(pr.header.Get("Message-Id"))
	if pr.body != nil {
		it.Fields[fBody] = *pr.body
	}
	for i, a := range pr.atts {
		it.Children = append(it.Children, model.Item{Kind: "mail.attachment", ProviderID: "raw:" + a.path, RawRef: it.RawRef, Position: i,
			Fields: map[string]string{"name": a.filename, "contentType": a.contentType,
				"sha256": capture.Digest(a.content), "size": strconv.Itoa(len(a.content))}})
	}
	return nil
}

// linkReplies sets Parent on every collected reply whose In-Reply-To names a collected message in
// the same Gmail thread. A reply that Gmail did not put in its parent's thread stays unlinked, so
// reconciliation reports MEAN-006.
func (c *collector) linkReplies() {
	byMsgID := map[string]threadLink{}
	for _, l := range c.links {
		if l.msgID != "" {
			if _, dup := byMsgID[l.msgID]; !dup {
				byMsgID[l.msgID] = l
			}
		}
	}
	for _, l := range c.links {
		if l.inReplyTo == "" {
			continue
		}
		if p, ok := byMsgID[l.inReplyTo]; ok && p.threadID != "" && p.threadID == l.threadID {
			c.col.Items[l.idx].Parent = c.col.Items[p.idx].ProviderID
		}
	}
}

// history pages users.history.list from the historyId recorded after seeding (DocHistoryList) and
// records how many history records exist since then: a non-zero count means the mailbox changed
// after seeding. Evidence only; no rule reads it. HTTP 404 means the start ID is no longer valid
// and "your client must perform a full sync" (DocSyncGuide); that is recorded, not an error,
// because the list method above already is a full read.
func (c *collector) history(ctx context.Context, start string) error {
	meta := c.col.Telemetry.APIMeta
	if start == "" {
		meta["history"] = "not available: no historyId recorded at seed time"
		return nil
	}
	records, token := 0, ""
	seen := map[string]bool{}
	for page := 0; ; page++ {
		q := url.Values{}
		q.Set("startHistoryId", start)
		q.Set("maxResults", strconv.Itoa(MaxPageSize))
		if token != "" {
			q.Set("pageToken", token)
		}
		ex, rec, err := c.get(ctx, c.p.apiPath("history")+"?"+q.Encode(), "", page, http.StatusNotFound)
		if err != nil {
			return err
		}
		if ex.status == http.StatusNotFound {
			c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
			meta["history"] = "startHistoryId " + start + " no longer valid (HTTP 404); full sync required (" + DocSyncGuide + ")"
			return nil
		}
		var h gHistoryList
		if err := json.Unmarshal(ex.body, &h); err != nil {
			c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
			return fmt.Errorf("gmail collect: decode history page %d: %w", page, err)
		}
		rec.Items = len(h.History)
		c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
		records += len(h.History)
		if h.NextPageToken == "" {
			meta["history"] = fmt.Sprintf("%d history record(s) since historyId %s (seed end)", records, start)
			if h.HistoryID != "" {
				meta["historyIdCurrent"] = h.HistoryID
			}
			return nil
		}
		if seen[h.NextPageToken] {
			return fmt.Errorf("gmail collect: history: nextPageToken repeated on page %d (pagination loop)", page)
		}
		seen[h.NextPageToken] = true
		token = h.NextPageToken
	}
}

// summarisePages records what the service actually did with page sizes.
func (c *collector) summarisePages() {
	if len(c.nonFinal) == 0 {
		return
	}
	counts := make([]string, len(c.nonFinal))
	deviates := false
	for i, n := range c.nonFinal {
		counts[i] = strconv.Itoa(n)
		if n != c.r.PageSize {
			deviates = true
		}
	}
	c.col.Telemetry.APIMeta["nonFinalPageItemCounts"] = strings.Join(counts, ",")
	c.col.Telemetry.APIMeta["pageSizeDeviates"] = strconv.FormatBool(deviates)
}

// queryValue returns the value of query parameter name in rawURL (a path and query this collector
// built), or "".
func queryValue(rawURL, name string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Query().Get(name)
}

// gmailVersion is the Gmail API version named by a request path ("/gmail/v1/users/..." gives
// "v1"), or "" when the path names none.
func gmailVersion(endpoint string) string {
	if rest, ok := strings.CutPrefix(endpoint, "/gmail/"); ok {
		if v, _, ok := strings.Cut(rest, "/"); ok {
			return v
		}
	}
	return ""
}
