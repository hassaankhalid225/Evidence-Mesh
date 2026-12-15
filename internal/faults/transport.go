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
// "@odata.nextLink"; Slack would be "messages"/"response_metadata.next_cursor").
type JSONShape struct {
	ItemsKey  string
	CursorKey string
	// IsList reports whether a request lists the items under test. Nil means the simulator's
	// "GET …/items".
	IsList func(*http.Request) bool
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
				return mutateList(s, func(_ *http.Request, doc map[string]any) { delete(doc, s.CursorKey) })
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
					if c, ok := first[r.URL.Path]; ok {
						doc[s.CursorKey] = c
					} else if c, ok := doc[s.CursorKey]; ok && c != nil && c != "" {
						first[r.URL.Path] = c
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
