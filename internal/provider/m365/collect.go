package m365

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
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

// MaxPageSize is the largest documented $top for listing messages: "Use $top to customize the
// page size, within the range of 1 and 1000" (DocListUserMessages).
const MaxPageSize = 1000

// collector carries the state of one Collect call.
type collector struct {
	p     *Provider
	r     provider.Recipe
	store capture.Store
	col   *provider.Collection
	seq   int
	// observed counts of items on non-final pages (evidence of the page size actually applied)
	nonFinal    []int
	prefApplied map[string]bool
}

// Collect implements provider.Collector with the "list" method: for every container it reads the
// folder's totalItemCount, lists its messages with $top paging, follows @odata.nextLink verbatim,
// lists each message's attachments and (with DownloadContent) downloads and hashes each file
// attachment's raw bytes.
func (p *Provider) Collect(ctx context.Context, gt *provider.GroundTruth, r provider.Recipe, store capture.Store) (*provider.Collection, error) {
	if r.Method != "" && r.Method != "list" {
		return nil, fmt.Errorf("m365 collect: method %q not supported (only \"list\")", r.Method)
	}
	if r.PageSize < 1 || r.PageSize > MaxPageSize {
		return nil, fmt.Errorf("m365 collect: recipe pageSize must be 1..%d (documented $top range), got %d", MaxPageSize, r.PageSize)
	}
	if store == nil {
		return nil, fmt.Errorf("m365 collect: a capture store is required")
	}
	keys := r.Containers
	if len(keys) == 0 {
		for k := range gt.ContainerIDs {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	c := &collector{
		p: p, r: r, store: store, prefApplied: map[string]bool{},
		col: &provider.Collection{Recipe: r, PageSize: r.PageSize, Items: []model.Item{},
			Telemetry: provider.Telemetry{ReportedTotals: map[string]int{}, APIMeta: map[string]string{
				"api": "Microsoft Graph v1.0", "listEndpoint": "GET /users/{id}/mailFolders/{id}/messages",
				"idType": "ImmutableId requested", "bodyContentTypeRequested": "text",
				// The page size used for page-boundary analysis is the requested $top, which the
				// documentation says the service applies (1..1000). Observed counts are recorded
				// below as evidence; they cannot by themselves tell a service cap apart from items
				// lost at page ends.
				"pageSizeSource": "requested $top (documented range 1..1000)",
			}}},
	}
	if r.IncludeDeleted {
		c.col.Telemetry.APIMeta["includeDeleted"] = "requested but not available: a folder listing never returns deleted messages; Graph moves them to Deleted Items (" + DocMailFolder + ")"
	}
	if r.IncludeHistory {
		c.col.Telemetry.APIMeta["includeHistory"] = "requested but not available: Graph exposes no prior versions of a message"
	}
	for _, ck := range keys {
		fid, ok := gt.ContainerIDs[ck]
		if !ok {
			return nil, fmt.Errorf("m365 collect: unknown container %q", ck)
		}
		if err := c.folderTotal(ctx, ck, fid); err != nil {
			return nil, err
		}
		if err := c.listFolder(ctx, ck, fid); err != nil {
			return nil, err
		}
	}
	c.summarisePages()
	return c.col, nil
}

// get performs a GET with bounded retries on 429 and 5xx and records every attempt.
//
// token is the opaque page token the request continues from (PRD FR-REC-03): for Graph, the
// @odata.nextLink the previous page returned, which rawURL then is; "" for a first page or a read.
func (c *collector) get(ctx context.Context, rawURL, token, ck string, page int, prefer ...string) (*exchange, provider.RequestRecord, error) {
	for attempt := 0; ; attempt++ {
		ex, err := c.p.send(ctx, provider.RoleCollect, http.MethodGet, rawURL, nil, prefer...)
		if err != nil {
			return nil, provider.RequestRecord{}, fmt.Errorf("m365 collect: %w", err)
		}
		ref, err := c.store.Put(ex.body)
		if err != nil {
			return nil, provider.RequestRecord{}, err
		}
		rec := provider.RequestRecord{Seq: c.seq, Method: ex.method, Endpoint: ex.endpoint, Status: ex.status, Container: ck, Page: page,
			CaptureRef: ref, Retry: attempt > 0, StartedAt: ex.started.UTC().Format(time.RFC3339Nano),
			DurationMillis: ex.elapsed.Milliseconds(), Headers: provider.SafeResponseHeaders(ex.header),
			PageTokenHash: provider.PageTokenHash(token), APIVersion: graphVersion(ex.endpoint)}
		c.seq++
		switch {
		case ex.status == http.StatusTooManyRequests:
			c.col.Telemetry.Throttled++
		case ex.status >= 500:
			c.col.Telemetry.ServerErrors++
		}
		retryable := ex.status == http.StatusTooManyRequests || ex.status == http.StatusInternalServerError ||
			ex.status == http.StatusBadGateway || ex.status == http.StatusServiceUnavailable || ex.status == http.StatusGatewayTimeout
		if retryable && attempt < c.p.MaxRetries {
			c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
			c.col.Telemetry.Retries++
			d := c.p.retryDelay(ex.header, attempt+1)
			if c.p.MaxRetryAfter > 0 && d > c.p.MaxRetryAfter {
				return nil, rec, fmt.Errorf("m365 collect: %s: Retry-After %s exceeds limit %s", ex.endpoint, d, c.p.MaxRetryAfter)
			}
			if err := c.p.sleep(ctx, d); err != nil {
				return nil, rec, err
			}
			continue
		}
		if ex.status != http.StatusOK {
			c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
			return nil, rec, fmt.Errorf("m365 collect: GET %s: %s", ex.endpoint, describeError(ex))
		}
		return ex, rec, nil
	}
}

// folderTotal reads mailFolder.totalItemCount (DocGetFolder). Note: it counts items "irrespective
// of their item types" (DocMailFolder), so a folder holding non-message items reports more than a
// message listing returns; seeded folders hold only seeded messages.
func (c *collector) folderTotal(ctx context.Context, ck, fid string) error {
	ex, rec, err := c.get(ctx, c.p.userPath("mailFolders", fid)+"?$select=id,displayName,totalItemCount", "", ck, -1)
	if err != nil {
		return err
	}
	c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
	var f gFolder
	if err := json.Unmarshal(ex.body, &f); err != nil {
		return fmt.Errorf("m365 collect: decode folder %s: %w", ck, err)
	}
	if f.TotalItemCount != nil {
		c.col.Telemetry.ReportedTotals[ck] = *f.TotalItemCount
	}
	return nil
}

// listFolder pages through one folder. The first URL is built here; every later URL is the
// @odata.nextLink exactly as returned: "apply the entire URL returned in @odata.nextLink" and
// "Don't try to extract the $skip value" (DocListUserMessages, DocPaging).
func (c *collector) listFolder(ctx context.Context, ck, fid string) error {
	next := c.p.userPath("mailFolders", fid, "messages") + "?$top=" + strconv.Itoa(c.r.PageSize) + "&$select=" + strings.Join(selectMessage, ",")
	pos := 0
	seen := map[string]bool{}
	for page := 0; next != ""; page++ {
		// A nextLink already followed means the listing would loop forever (or re-read pages):
		// stop with an error rather than hang or double-count.
		if seen[next] {
			return fmt.Errorf("m365 collect: %s: @odata.nextLink repeated on page %d (pagination loop)", ck, page)
		}
		seen[next] = true
		ex, rec, err := c.get(ctx, next, nextLinkToken(page, next), ck, page, preferTextBody)
		if err != nil {
			return err
		}
		var pg gMessagePage
		if err := json.Unmarshal(ex.body, &pg); err != nil {
			c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
			return fmt.Errorf("m365 collect: decode page %d of %s: %w", page, ck, err)
		}
		rec.Items = len(pg.Value)
		c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
		c.prefApplied[ex.header.Get("Preference-Applied")] = true
		if pg.NextLink != "" {
			c.nonFinal = append(c.nonFinal, len(pg.Value))
		}
		for _, m := range pg.Value {
			it, err := c.normalise(ctx, m, ck, rec.CaptureRef, pos)
			if err != nil {
				return err
			}
			c.col.Items = append(c.col.Items, it)
			pos++
		}
		next = pg.NextLink
	}
	return nil
}

// summarisePages records what the service actually did with page sizes and body format.
func (c *collector) summarisePages() {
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
		// "A page of results might contain zero or more results" (DocPaging), so a deviation is
		// recorded as evidence, not treated as an error.
		meta["pageSizeDeviates"] = strconv.FormatBool(deviates)
	}
	var vals []string
	for v := range c.prefApplied {
		if v == "" {
			v = "(absent)"
		}
		vals = append(vals, v)
	}
	sort.Strings(vals)
	if len(vals) > 0 {
		meta["preferenceApplied"] = strings.Join(vals, " | ")
	}
}

// messageFields maps a Graph message onto canonical mail.message fields. Absent (null) properties
// produce absent fields, so reconciliation reports them instead of comparing empty strings.
func messageFields(m gMessage) map[string]string {
	f := map[string]string{}
	if m.Subject != nil {
		f[fSubject] = *m.Subject
	}
	if m.Body != nil {
		f[fBody] = m.Body.Content
	}
	if m.ToRecipients != nil {
		addrs := make([]string, 0, len(m.ToRecipients))
		for _, r := range m.ToRecipients {
			addrs = append(addrs, r.EmailAddress.Address)
		}
		if b, err := canon.Marshal(addrs); err == nil {
			f[fTo] = string(b)
		}
	}
	if m.From != nil && m.From.EmailAddress.Address != "" {
		f[fFrom] = m.From.EmailAddress.Address
	}
	if m.SentDateTime != nil && *m.SentDateTime != "" {
		f[fSentAt] = *m.SentDateTime
	}
	if m.ReceivedDateTime != nil && *m.ReceivedDateTime != "" {
		f[fReceivedAt] = *m.ReceivedDateTime
	}
	if m.InternetMessageID != nil && *m.InternetMessageID != "" {
		f[fMessageID] = *m.InternetMessageID
	}
	if m.IsDraft != nil {
		f[fIsDraft] = strconv.FormatBool(*m.IsDraft)
	}
	return f
}

// normalise maps one listed message (and its attachments) onto the canonical model.
func (c *collector) normalise(ctx context.Context, m gMessage, ck, ref string, pos int) (model.Item, error) {
	it := model.Item{Kind: "mail.message", Container: ck, ProviderID: m.ID, Fields: messageFields(m), RawRef: ref, Position: pos}
	if mm := markerRE.FindStringSubmatch(it.Fields[fSubject]); mm != nil {
		it.Marker = mm[1]
	}
	// Attachments are listed for every message rather than only when hasAttachments is true:
	// hasAttachments excludes inline attachments (DocMessage) and a wrong flag must not hide one.
	next := c.p.userPath("messages", m.ID, "attachments")
	seen := map[string]bool{}
	for page := 0; next != ""; page++ {
		if seen[next] {
			return model.Item{}, fmt.Errorf("m365 collect: attachments of %s: @odata.nextLink repeated (pagination loop)", m.ID)
		}
		seen[next] = true
		ex, rec, err := c.get(ctx, next, nextLinkToken(page, next), ck, -1)
		if err != nil {
			return model.Item{}, err
		}
		var pg gAttachmentPage
		if err := json.Unmarshal(ex.body, &pg); err != nil {
			c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
			return model.Item{}, fmt.Errorf("m365 collect: decode attachments of %s: %w", m.ID, err)
		}
		rec.Items = len(pg.Value)
		c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
		for _, a := range pg.Value {
			ci, err := c.attachment(ctx, m.ID, a, ck, rec.CaptureRef, len(it.Children))
			if err != nil {
				return model.Item{}, err
			}
			it.Children = append(it.Children, ci)
		}
		next = pg.NextLink // paging of attachment lists is not documented; followed if present
	}
	return it, nil
}

// attachment maps one attachment. For file attachments the collector hashes the bytes itself:
// from GET .../attachments/{id}/$value when DownloadContent is set (DocGetAttachment: "the raw
// contents of a file or item attachment"), otherwise from the base64 contentBytes in the listing.
// Graph's own "size" property is kept only as reportedSize (it need not equal the content length:
// the add-attachment example returns size 1008 for a few bytes of content).
func (c *collector) attachment(ctx context.Context, msgID string, a gAttachment, ck, ref string, pos int) (model.Item, error) {
	ci := model.Item{Kind: "mail.attachment", ProviderID: a.ID, Fields: map[string]string{"name": a.Name}, RawRef: ref, Position: pos}
	if a.ContentType != nil {
		ci.Fields["contentType"] = *a.ContentType
	}
	if a.Size != nil {
		ci.Fields["reportedSize"] = strconv.Itoa(*a.Size)
	}
	ci.Fields["odataType"] = a.ODataType
	if a.ODataType != fileAttachmentType {
		// itemAttachment / referenceAttachment: not hashed (a reference attachment's $value
		// returns HTTP 405, DocGetAttachment). Absent sha256 shows up in reconciliation.
		return ci, nil
	}
	var content []byte
	switch {
	case c.r.DownloadContent:
		ex, rec, err := c.get(ctx, c.p.userPath("messages", msgID, "attachments", a.ID, "$value"), "", ck, -1)
		if err != nil {
			return model.Item{}, err
		}
		c.col.Telemetry.Requests = append(c.col.Telemetry.Requests, rec)
		content = ex.body
	case a.ContentBytes != nil:
		b, err := base64.StdEncoding.DecodeString(*a.ContentBytes)
		if err != nil {
			return model.Item{}, fmt.Errorf("m365 collect: attachment %s: contentBytes is not base64: %w", a.ID, err)
		}
		content = b
	default:
		return ci, nil
	}
	ci.Fields["sha256"] = capture.Digest(content)
	ci.Fields["size"] = strconv.Itoa(len(content))
	return ci, nil
}

// nextLinkToken is the page token of page page of a Graph listing whose URL is link: from the
// second page on the URL is the @odata.nextLink returned by the previous page, which Graph treats
// as opaque (DocPaging: "apply the entire URL"), so the whole link is the token; the first page has
// none.
func nextLinkToken(page int, link string) string {
	if page == 0 {
		return ""
	}
	return link
}

// graphVersion is the Graph API version named by the first segment of a request path
// ("/v1.0/users/..." gives "v1.0", the base path of DefaultBaseURL), or "" when the path names
// none.
func graphVersion(endpoint string) string {
	for _, v := range []string{"v1.0", "beta"} {
		if strings.HasPrefix(endpoint, "/"+v+"/") {
			return v
		}
	}
	return ""
}
