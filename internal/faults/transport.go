package faults

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// JSONShape describes a provider's item-list responses, so one defect catalogue can corrupt any
// provider's transport: the keys of the items array and of the next-page cursor, and which
// requests are item-list calls (sim: "items"/"nextCursor"; Microsoft Graph: "value"/
// "@odata.nextLink"; Slack: "messages"/response_metadata.next_cursor).
type JSONShape struct {
	ItemsKey string
	// CursorKey is the top-level key of the next-page cursor. Used when CursorPath is empty.
	CursorKey string
	// CursorPath is the cursor's location in nested objects (e.g. ["response_metadata",
	// "next_cursor"]). It takes precedence over CursorKey; a path is used rather than a dotted
	// string because Graph's key "@odata.nextLink" contains a dot.
	CursorPath []string
	// IsList reports whether a request lists the items under test. Nil means the simulator's
	// "GET …/items".
	IsList func(*http.Request) bool
	// Container names the container a list request reads, for defects that keep per-container
	// state. Nil means the request path (one path per container, as in the simulator and Graph).
	Container func(*http.Request) string
}

func (s JSONShape) path() []string {
	if len(s.CursorPath) > 0 {
		return s.CursorPath
	}
	return []string{s.CursorKey}
}

// parent returns the object holding the cursor, creating it when create is set.
func (s JSONShape) parent(doc map[string]any, create bool) (map[string]any, string) {
	p := s.path()
	m := doc
	for _, k := range p[:len(p)-1] {
		n, ok := m[k].(map[string]any)
		if !ok {
			if !create {
				return nil, ""
			}
			n = map[string]any{}
			m[k] = n
		}
		m = n
	}
	return m, p[len(p)-1]
}

func (s JSONShape) cursor(doc map[string]any) (any, bool) {
	m, k := s.parent(doc, false)
	if m == nil {
		return nil, false
	}
	v, ok := m[k]
	return v, ok
}

func (s JSONShape) setCursor(doc map[string]any, v any) {
	m, k := s.parent(doc, true)
	m[k] = v
}

func (s JSONShape) deleteCursor(doc map[string]any) {
	if m, k := s.parent(doc, false); m != nil {
		delete(m, k)
	}
}

func (s JSONShape) container(r *http.Request) string {
	if s.Container != nil {
		return s.Container(r)
	}
	return r.URL.Path
}

func (s JSONShape) isList(r *http.Request) bool {
	if s.IsList != nil {
		return s.IsList(r)
	}
	return r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/items")
}

// SimShape is the simulated provider's list response shape.
var SimShape = JSONShape{ItemsKey: "items", CursorKey: "nextCursor"}

// GraphShape is Microsoft Graph's collection shape for listing messages: items in "value", the
// next page in "@odata.nextLink" (https://learn.microsoft.com/graph/paging, accessed 2026-12-15).
// Only message listing (GET …/mailFolders/{id}/messages) is treated as the list under test.
var GraphShape = JSONShape{ItemsKey: "value", CursorKey: "@odata.nextLink",
	IsList: func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages")
	}}

// GmailShape is the Gmail API v1 users.messages.list shape: items in "messages", the next page in
// "nextPageToken" (https://developers.google.com/workspace/gmail/api/reference/rest/v1/users.messages/list,
// accessed 2026-12-15). Message gets end in /messages/{id}, so only the list matches. The label
// is a query parameter, so it names the container.
var GmailShape = JSONShape{ItemsKey: "messages", CursorKey: "nextPageToken",
	IsList: func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages")
	},
	Container: func(r *http.Request) string { return r.URL.Path + "?labelIds=" + r.URL.Query().Get("labelIds") }}

// SlackShape is Slack's conversations.history shape: items in "messages", the cursor in
// response_metadata.next_cursor (https://docs.slack.dev/apis/web-api/pagination, accessed
// 2026-12-15). Every channel shares one path, so the container is the channel parameter.
var SlackShape = JSONShape{ItemsKey: "messages", CursorPath: []string{"response_metadata", "next_cursor"},
	IsList: func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/conversations.history")
	},
	Container: func(r *http.Request) string { return r.URL.Path + "?channel=" + r.URL.Query().Get("channel") }}

// TransportDefect corrupts HTTP responses on their way to the collector.
type TransportDefect struct {
	ID          string
	Description string
	ExpectRules []string
	Control     bool
	// AllowedRules may fire on a control without counting as a false alarm (e.g. XPORT-001 is an
	// honest report that throttling happened).
	AllowedRules []string
	// ExpectCollectError marks a defect the collector must refuse: collection has to fail rather
	// than return a collection (for example a pagination loop). Detection is that error.
	ExpectCollectError bool
	Wrap               func(shape JSONShape) provider.TransportWrapper
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// mutateList rewrites a JSON list response body. f gets the request too (for per-container state).
func mutateList(shape JSONShape, f func(r *http.Request, doc map[string]any)) provider.TransportWrapper {
	return func(base http.RoundTripper) http.RoundTripper {
		return rtFunc(func(r *http.Request) (*http.Response, error) {
			resp, err := base.RoundTrip(r)
			if err != nil || !shape.isList(r) || resp.StatusCode != http.StatusOK {
				return resp, err
			}
			b, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if err != nil {
				return nil, err
			}
			var doc map[string]any
			if json.Unmarshal(b, &doc) == nil {
				f(r, doc)
				if nb, err := json.Marshal(doc); err == nil {
					b = nb
				}
			}
			resp.Body = io.NopCloser(bytes.NewReader(b))
			resp.ContentLength = int64(len(b))
			resp.Header.Del("Content-Length")
			return resp, nil
		})
	}
}

// TransportDefects is the catalogue of transport-level defects and controls.
func TransportDefects() []TransportDefect {
	return []TransportDefect{
		{ID: "x-truncate-pagination", Description: "Pagination cursor dropped: only the first page of each container is returned",
			ExpectRules: []string{"COMP-001", "COMP-006"},
			Wrap: func(s JSONShape) provider.TransportWrapper {
				return mutateList(s, func(_ *http.Request, doc map[string]any) { s.deleteCursor(doc) })
			}},
		{ID: "x-drop-first-of-page", Description: "First item of every page silently dropped",
			ExpectRules: []string{"COMP-001", "COMP-006"},
			Wrap: func(s JSONShape) provider.TransportWrapper {
				return mutateList(s, func(_ *http.Request, doc map[string]any) {
					if items, ok := doc[s.ItemsKey].([]any); ok && len(items) > 0 {
						doc[s.ItemsKey] = items[1:]
					}
				})
			}},
		{ID: "control-x-throttle-burst", Description: "First three list requests throttled (429) then succeed after retry",
			Control: true, AllowedRules: []string{"XPORT-001"},
			Wrap: func(s JSONShape) provider.TransportWrapper { return failFirst(s, 3, http.StatusTooManyRequests, true) }},
		{ID: "control-x-throttle-no-retry-after", Description: "Two list requests throttled (429) without a Retry-After header; the collector backs off and retries",
			Control: true, AllowedRules: []string{"XPORT-001"},
			Wrap: func(s JSONShape) provider.TransportWrapper { return failFirst(s, 2, http.StatusTooManyRequests, false) }},
		{ID: "control-x-server-error", Description: "One 503 then success after retry",
			Control: true, AllowedRules: []string{"XPORT-001"},
			Wrap: func(s JSONShape) provider.TransportWrapper {
				return failFirst(s, 1, http.StatusServiceUnavailable, true)
			}},
		{ID: "x-cursor-repeat", Description: "Every later page of a container points back to its first next-page cursor (pagination loop); the collector must stop with an error, not loop or double-count",
			ExpectCollectError: true,
			Wrap: func(s JSONShape) provider.TransportWrapper {
				var mu sync.Mutex
				first := map[string]any{} // request path (one container) → first cursor seen
				return mutateList(s, func(r *http.Request, doc map[string]any) {
					mu.Lock()
					defer mu.Unlock()
					key := s.container(r)
					if c, ok := first[key]; ok {
						s.setCursor(doc, c)
					} else if c, ok := s.cursor(doc); ok && c != nil && c != "" {
						first[key] = c
					}
				})
			}},
	}
}

func failFirst(shape JSONShape, n int, code int, retryAfter bool) provider.TransportWrapper {
	return func(base http.RoundTripper) http.RoundTripper {
		var mu sync.Mutex
		count := 0
		return rtFunc(func(r *http.Request) (*http.Response, error) {
			if shape.isList(r) {
				mu.Lock()
				count++
				c := count
				mu.Unlock()
				if c <= n {
					body := `{"error":{"code":"injected","message":"injected by the defect suite"}}`
					h := http.Header{"Content-Type": {"application/json"}}
					if retryAfter {
						h.Set("Retry-After", "0")
					}
					return &http.Response{StatusCode: code, Status: http.StatusText(code), Request: r,
						Header: h, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}, nil
				}
			}
			return base.RoundTrip(r)
		})
	}
}

// CollectFunc re-runs a collection with a transport wrapper installed.
type CollectFunc func(wrap provider.TransportWrapper) (*provider.Collection, error)

// RunTransportSuite applies each transport defect once and scores it. Injected subjects are the
// items present in the clean collection but absent from the defective one. opts are the
// reconciliation options of the provider (its documented limitations).
func RunTransportSuite(set string, gt *provider.GroundTruth, clean *provider.Collection, shape JSONShape, opts reconcile.Options, collect CollectFunc) ([]Trial, error) {
	keyByPID := map[string]string{}
	for _, it := range gt.Items {
		keyByPID[it.ProviderID] = it.Key
	}
	var out []Trial
	for _, d := range TransportDefects() {
		col, err := collect(d.Wrap(shape))
		if d.ExpectCollectError {
			if tr, counted := refusalTrial(set, d, gt, clean, col, err, opts); counted {
				out = append(out, tr)
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		res := reconcile.Reconcile(gt, col, opts)
		got := map[string]bool{}
		for _, c := range col.Items {
			got[c.ProviderID] = true
		}
		var inj Injection
		inj.Defect = d.ID
		for _, c := range clean.Items {
			if !got[c.ProviderID] {
				inj.Subjects = append(inj.Subjects, Subject{Container: c.Container, Key: keyByPID[c.ProviderID]})
			}
		}
		if !d.Control && len(inj.Subjects) == 0 {
			continue // defect had no effect on this set (e.g. single-page containers)
		}
		tr := Score(set, d.ID, 0, d.Control, d.ExpectRules, inj, res)
		if d.Control {
			allowed := map[string]bool{}
			for _, r := range d.AllowedRules {
				allowed[r] = true
			}
			var unexpected []string
			for _, r := range tr.FiredRules {
				if !allowed[r] {
					unexpected = append(unexpected, r)
				}
			}
			tr.FiredRules = unexpected
		}
		out = append(out, tr)
	}
	return out, nil
}

// refusalTrial scores a defect the collector must refuse. A collection error is a detection. A
// collection that comes back is a miss unless the defect had no effect at all (no container had a
// second page), in which case the trial is not counted.
func refusalTrial(set string, d TransportDefect, gt *provider.GroundTruth, clean, col *provider.Collection, err error, opts reconcile.Options) (Trial, bool) {
	tr := Trial{Set: set, Defect: d.ID, Instances: 1,
		Injection: Injection{Defect: d.ID, Subjects: []Subject{{Container: "(collection)"}}}}
	if err != nil {
		tr.Detected = 1
		tr.FiredRules = []string{"collector-error"}
		tr.Verdict = reconcile.Inconclusive
		return tr, true
	}
	res := reconcile.Reconcile(gt, col, opts)
	if res.Verdict == reconcile.Pass && len(col.Items) == len(clean.Items) {
		return tr, false // nothing was corrupted: no container had a second page
	}
	tr.Verdict = res.Verdict
	for r := range res.Stats.FindingsByRule {
		tr.FiredRules = append(tr.FiredRules, r)
	}
	return tr, true
}
