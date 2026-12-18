package slack

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// markerRE finds an EvidenceMesh marker embedded as " [EM1-xxxxxxxx-key]".
var markerRE = regexp.MustCompile(`\[(EM1-[0-9a-f]{8}-[a-z0-9][a-z0-9-]*)\]`)

// MaxPageSize is the largest documented conversations.history limit: "Maximum of 999"
// (DocHistory). conversations.replies documents no maximum beyond its default of 1000, so the same
// bound is used for both.
const MaxPageSize = 999

// collector carries the state of one Collect call.
type collector struct {
	p     *Provider
	r     provider.Recipe
	store capture.Store
	col   *provider.Collection
	seq   int
	// item counts of non-final history pages (evidence of the page size actually applied)
	nonFinal       []int
	warnings       map[string]bool
	hasMoreNoNext  []string
	repliesSkipped int
	replyCountDiff []string
}

// Collect implements provider.Collector with the "history" method: for every container it pages
// through conversations.history from the seeded window start (oldest = first seeded ts,
// inclusive), follows response_metadata.next_cursor, reads every thread with
// conversations.replies, and (with DownloadContent) downloads and hashes every Slack-hosted file.
func (p *Provider) Collect(ctx context.Context, gt *provider.GroundTruth, r provider.Recipe, store capture.Store) (*provider.Collection, error) {
	if r.Method != "" && r.Method != "history" {
		return nil, fmt.Errorf("slack collect: method %q not supported (only \"history\")", r.Method)
	}
	if r.PageSize < 1 || r.PageSize > MaxPageSize {
		return nil, fmt.Errorf("slack collect: recipe pageSize must be 1..%d (documented limit maximum), got %d", MaxPageSize, r.PageSize)
	}
	if store == nil {
		return nil, fmt.Errorf("slack collect: a capture store is required")
	}
	if p.CollectTokens == nil {
		return nil, fmt.Errorf("slack collect: no CollectTokens configured")
	}
	keys := r.Containers
	if len(keys) == 0 {
		keys = sortedKeys(gt.ContainerIDs)
	}
	sort.Strings(keys)
	c := &collector{
		p: p, r: r, store: store, warnings: map[string]bool{},
		col: &provider.Collection{Recipe: r, PageSize: r.PageSize, Items: []model.Item{},
			Telemetry: provider.Telemetry{ReportedTotals: map[string]int{}, APIMeta: map[string]string{
				"api":          "Slack Web API",
				"listEndpoint": "GET conversations.history (cursor), then GET conversations.replies for every thread parent",
				// The requested limit is recorded. Slack documents that fewer items may come back
				// even when more exist (DocPagination), and unlisted non-Marketplace apps get at most
				// 15 (DocNonMarketplace); observed counts are recorded below as evidence.
				"pageSizeSource": "requested limit (documented maximum 999; fewer may be returned)",
				"textDecoding":   "&lt; &gt; &amp; decoded; no other transformation",
			}}},
	}
	if r.IncludeDeleted {
		c.col.Telemetry.APIMeta["includeDeleted"] = "requested but not available: a deleted message \"will no longer return in history calls\" (" + DocMessageDeleted + ")"
	}
	if r.IncludeHistory {
		c.col.Telemetry.APIMeta["includeHistory"] = "requested but not available: \"The original text of the message is not available\" (" + DocMessageEvent + ")"
	}
	if !r.DownloadContent {
		c.col.Telemetry.APIMeta["downloadContent"] = "off: message files carry no inline content, so sha256/size are not computed"
	}
	for _, ck := range keys {
		ch, ok := gt.ContainerIDs[ck]
		if !ok {
			return nil, fmt.Errorf("slack collect: unknown container %q", ck)
		}
		oldest := gt.Meta[MetaOldestPrefix+ck]
		if oldest != "" {
			c.col.Telemetry.APIMeta["windowOldest."+ck] = oldest + " (inclusive)"
		}
		if err := c.history(ctx, ck, ch, oldest); err != nil {
			return nil, err
		}
	}
	c.summarise()
	return c.col, nil
}

// get performs a GET (Web API call or file download) with bounded retries on rate limiting and
// transient server errors, and records every attempt.
//
// token is the cursor the request continues from (PRD FR-REC-03), "" for none.
func (c *collector) get(ctx context.Context, fetch func() (*exchange, error), token, ck string, page int) (*exchange, error) {
	for attempt := 0; ; attempt++ {
		ex, err := fetch()
		if err != nil {
			return nil, fmt.Errorf("slack collect: %w", err)
		}
		ref, err := c.store.Put(ex.body)
		if err != nil {
			return nil, err
		}
		rec := provider.RequestRecord{Seq: c.seq, Method: ex.method, Endpoint: ex.endpoint, Status: ex.status, Container: ck, Page: page,
			CaptureRef: ref, Retry: attempt > 0, StartedAt: ex.started.UTC().Format(time.RFC3339Nano),
			DurationMillis: ex.elapsed.Milliseconds(), Headers: provider.SafeResponseHeaders(ex.header),
			// The Slack Web API has no version, so APIVersion stays empty.
			PageTokenHash: provider.PageTokenHash(token)}
		c.seq++
		limited, down := rateLimited(ex), unavailable(ex)
		switch {
		case limited:
			c.col.Telemetry.Throttled++
		case down || ex.status >= 500:
			c.col.Telemetry.ServerErrors++
		}
		c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
		if (limited || down) && attempt < c.p.MaxRetries {
			c.col.Telemetry.Retries++
			if err := c.p.waitRetry(ctx, ex, attempt+1); err != nil {
				return nil, fmt.Errorf("slack collect: %w", err)
			}
			continue
		}
		return ex, nil
	}
}

// api performs a Web API GET and requires HTTP 200 with ok=true.
func (c *collector) api(ctx context.Context, method string, args url.Values, ck string, page int) (*exchange, int, error) {
	ex, err := c.get(ctx, func() (*exchange, error) {
		return c.p.callAPI(ctx, provider.RoleCollect, c.p.CollectTokens, http.MethodGet, method, args)
	}, args.Get("cursor"), ck, page)
	if err != nil {
		return nil, 0, err
	}
	idx := len(c.col.Telemetry.Requests) - 1
	if ex.status != http.StatusOK || !ex.env.OK {
		return nil, idx, fmt.Errorf("slack collect: GET %s: %s", method, describe(ex))
	}
	if ex.env.Warning != "" {
		c.warnings[method+": "+ex.env.Warning] = true
	}
	return ex, idx, nil
}

// history pages through conversations.history. The first request carries channel, limit and the
// window; every later one adds the cursor exactly as returned: "set the cursor parameter equal to
// the next_cursor value you received on the last request" and "An empty, null, or non-existent
// next_cursor in the response indicates no further results" (DocPagination).
func (c *collector) history(ctx context.Context, ck, ch, oldest string) error {
	base := url.Values{"channel": {ch}, "limit": {strconv.Itoa(c.r.PageSize)}}
	if oldest != "" {
		// "If a message has the same timestamp as oldest or latest it will not be included ...
		// You can, however, have both timestamps be included ... by setting inclusive to true"
		// (DocHistory). The window starts at the first seeded message, which must be included.
		base.Set("oldest", oldest)
		base.Set("inclusive", "true")
	}
	cursor := ""
	seen := map[string]bool{}
	pos := 0
	for page := 0; ; page++ {
		args := cloneValues(base)
		if cursor != "" {
			args.Set("cursor", cursor)
		}
		ex, idx, err := c.api(ctx, "conversations.history", args, ck, page)
		if err != nil {
			return err
		}
		var pg wPage
		if err := json.Unmarshal(ex.body, &pg); err != nil {
			return fmt.Errorf("slack collect: decode history page %d of %s: %w", page, ck, err)
		}
		c.col.Telemetry.Requests[idx].Items = len(pg.Messages)
		next := pg.ResponseMetadata.NextCursor
		if next != "" {
			c.nonFinal = append(c.nonFinal, len(pg.Messages))
		} else if pg.HasMore {
			// Pagination ends on an empty cursor (DocPagination); has_more=true at the same time
			// is recorded as evidence, never acted on.
			c.hasMoreNoNext = append(c.hasMoreNoNext, ck+"#"+strconv.Itoa(page))
		}
		for _, m := range pg.Messages {
			if m.ThreadTS != "" && m.ThreadTS != m.TS {
				// A reply returned by history (e.g. broadcast to the channel). Replies are
				// collected from their thread, so it is not counted twice here.
				c.repliesSkipped++
				continue
			}
			it, err := c.normalise(ctx, m, ck, ch, c.col.Telemetry.Requests[idx].CaptureRef, pos)
			if err != nil {
				return err
			}
			c.col.Items = append(c.col.Items, it)
			pos++
			// "Identify parent messages by comparing the thread_ts and ts values. If they are
			// equal, the message is a parent message", and a parent "will retain a thread_ts
			// value, even if all its replies have been deleted" (DocRetrievingMessage), so every
			// parent is read regardless of reply_count.
			if m.ThreadTS != "" && m.ThreadTS == m.TS {
				if err := c.replies(ctx, ck, ch, m); err != nil {
					return err
				}
			}
		}
		if next == "" {
			return nil
		}
		// A cursor already followed means the listing would loop forever (or re-read pages): stop
		// with an error rather than hang or double-count.
		if seen[next] {
			return fmt.Errorf("slack collect: %s: next_cursor repeated on page %d (pagination loop)", ck, page)
		}
		seen[next] = true
		cursor = next
	}
}

// replies pages through one thread with conversations.replies. The returned array "first contains
// the parent message object, followed by message objects for all the threaded replies"
// (DocRetrievingMessage); any message whose ts is the parent's is skipped, on every page.
func (c *collector) replies(ctx context.Context, ck, ch string, parent wMessage) error {
	parentID := messageID(ch, parent.TS)
	base := url.Values{"channel": {ch}, "ts": {parent.TS}, "limit": {strconv.Itoa(c.r.PageSize)}}
	cursor := ""
	seen := map[string]bool{}
	n := 0
	for page := 0; ; page++ {
		args := cloneValues(base)
		if cursor != "" {
			args.Set("cursor", cursor)
		}
		ex, idx, err := c.api(ctx, "conversations.replies", args, ck, -1)
		if err != nil {
			return err
		}
		var pg wPage
		if err := json.Unmarshal(ex.body, &pg); err != nil {
			return fmt.Errorf("slack collect: decode replies of %s: %w", parentID, err)
		}
		c.col.Telemetry.Requests[idx].Items = len(pg.Messages)
		for _, m := range pg.Messages {
			if m.TS == parent.TS {
				continue
			}
			it, err := c.normalise(ctx, m, ck, ch, c.col.Telemetry.Requests[idx].CaptureRef, -1)
			if err != nil {
				return err
			}
			if m.ThreadTS != "" {
				it.Parent = messageID(ch, m.ThreadTS)
			}
			c.col.Items = append(c.col.Items, it)
			n++
		}
		next := pg.ResponseMetadata.NextCursor
		if next == "" {
			break
		}
		if seen[next] {
			return fmt.Errorf("slack collect: replies of %s: next_cursor repeated (pagination loop)", parentID)
		}
		seen[next] = true
		cursor = next
	}
	if parent.ReplyCount != nil && *parent.ReplyCount != n {
		c.replyCountDiff = append(c.replyCountDiff, fmt.Sprintf("%s reply_count=%d collected=%d", parentID, *parent.ReplyCount, n))
	}
	return nil
}

// summarise records what the service actually did with page sizes, warnings and threads.
func (c *collector) summarise() {
	meta := c.col.Telemetry.APIMeta
	if len(c.nonFinal) > 0 {
		counts := make([]string, len(c.nonFinal))
		deviates := false
		for i, n := range c.nonFinal {
			counts[i] = strconv.Itoa(n)
			if n != c.r.PageSize {
				deviates = true
			}
		}
		meta["nonFinalPageItemCounts"] = strings.Join(counts, ",")
		// "It's possible to receive fewer results than your specified limit, even when there are
		// additional results" (DocPagination): recorded as evidence, not an error.
		meta["pageSizeDeviates"] = strconv.FormatBool(deviates)
	}
	if len(c.warnings) > 0 {
		var ws []string
		for w := range c.warnings {
			ws = append(ws, w)
		}
		sort.Strings(ws)
		meta["warnings"] = strings.Join(ws, " | ")
	}
	if len(c.hasMoreNoNext) > 0 {
		meta["hasMoreWithoutCursor"] = strings.Join(c.hasMoreNoNext, ",")
	}
	if c.repliesSkipped > 0 {
		meta["historyRepliesSkipped"] = strconv.Itoa(c.repliesSkipped)
	}
	if len(c.replyCountDiff) > 0 {
		meta["replyCountMismatch"] = strings.Join(c.replyCountDiff, "; ")
	}
}

// messageFields maps a Slack message onto canonical chat.message fields. Absent properties produce
// absent fields, so reconciliation reports them instead of comparing empty strings.
func messageFields(m wMessage) map[string]string {
	f := map[string]string{}
	if m.Text != nil {
		f[fText] = UnescapeText(*m.Text)
	}
	if m.User != "" {
		f[fAuthor] = m.User
	}
	if t, ok := tsTime(m.TS); ok {
		f[fPostedAt] = t
	}
	return f
}

// normalise maps one message (with its reactions and files) onto the canonical model.
func (c *collector) normalise(ctx context.Context, m wMessage, ck, ch, ref string, pos int) (model.Item, error) {
	it := model.Item{Kind: "chat.message", Container: ck, ProviderID: messageID(ch, m.TS), Fields: messageFields(m), RawRef: ref,
		Position: pos, Edited: m.Edited != nil}
	if m.Subtype != "" {
		it.Fields["subtype"] = m.Subtype // evidence only; not in the catalogue, never compared
	}
	if mm := markerRE.FindStringSubmatch(it.Fields[fText]); mm != nil {
		it.Marker = mm[1]
	}
	for _, r := range m.Reactions {
		ci := model.Item{Kind: "chat.reaction", ProviderID: r.Name, Fields: map[string]string{"emoji": r.Name}, RawRef: ref, Position: len(it.Children)}
		if r.Count != nil {
			ci.Fields["count"] = strconv.Itoa(*r.Count)
		}
		if b, err := canon.Marshal(r.Users); err == nil && r.Users != nil {
			ci.Fields["users"] = string(b)
		}
		it.Children = append(it.Children, ci)
	}
	for _, f := range m.Files {
		ci, err := c.file(ctx, f, ck, ref, len(it.Children))
		if err != nil {
			return model.Item{}, err
		}
		it.Children = append(it.Children, ci)
	}
	return it, nil
}

// file maps one file object. With DownloadContent the collector downloads the bytes from
// url_private_download (or url_private) with the collection token, after checking that the file
// is hosted by Slack and the URL host is allow-listed (DocWorkingWithFiles "Downloading files"),
// and hashes them itself. Slack's own "size" is kept only as reportedSize.
func (c *collector) file(ctx context.Context, f wFile, ck, ref string, pos int) (model.Item, error) {
	ci := model.Item{Kind: "chat.file", ProviderID: f.ID, Fields: map[string]string{}, RawRef: ref, Position: pos}
	if f.Name != nil {
		ci.Fields["name"] = *f.Name
	}
	if f.Mimetype != "" {
		ci.Fields["reportedMimetype"] = f.Mimetype
	}
	if f.Size != nil {
		ci.Fields["reportedSize"] = strconv.FormatInt(*f.Size, 10)
	}
	if f.Mode != "" {
		ci.Fields["mode"] = f.Mode
	}
	if !c.r.DownloadContent {
		return ci, nil
	}
	// "A remote file has mode external, is_external true ... request it without Slack
	// credentials, or don't request it at all" (DocWorkingWithFiles). It is not downloaded; the
	// absent sha256 shows up in reconciliation.
	if f.IsExternal || f.Mode == "external" {
		ci.Fields["downloadSkipped"] = "remote file"
		return ci, nil
	}
	src := f.URLPrivateDownload
	if src == "" {
		src = f.URLPrivate
	}
	if src == "" {
		ci.Fields["downloadSkipped"] = "no url_private"
		return ci, nil
	}
	ex, err := c.get(ctx, func() (*exchange, error) { return c.p.download(ctx, src) }, "", ck, -1)
	if err != nil {
		return model.Item{}, err
	}
	if ex.status != http.StatusOK {
		return model.Item{}, fmt.Errorf("slack collect: download of file %s: HTTP %d", f.ID, ex.status)
	}
	ci.Fields["sha256"] = capture.Digest(ex.body)
	ci.Fields["size"] = strconv.Itoa(len(ex.body))
	return ci, nil
}

func cloneValues(v url.Values) url.Values {
	out := make(url.Values, len(v))
	for k, vs := range v {
		out[k] = append([]string(nil), vs...)
	}
	return out
}
