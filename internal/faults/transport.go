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

// JSONShape names the keys of a provider's list response (sim: "items"/"nextCursor"; Graph would
// be "value"/"@odata.nextLink"; Slack "messages"/"response_metadata.next_cursor").
type JSONShape struct {
	ItemsKey  string
	CursorKey string
}

// SimShape is the simulated provider's list response shape.
var SimShape = JSONShape{ItemsKey: "items", CursorKey: "nextCursor"}

// TransportDefect corrupts HTTP responses on their way to the collector.
type TransportDefect struct {
	ID          string
	Description string
	ExpectRules []string
	Control     bool
	// AllowedRules may fire on a control without counting as a false alarm (e.g. XPORT-001 is an
	// honest report that throttling happened).
	AllowedRules []string
	Wrap         func(shape JSONShape) provider.TransportWrapper
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// isList reports whether the request is a list call of the collector.
func isList(r *http.Request) bool {
	return r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/items")
}

// mutateList rewrites a JSON list response body.
func mutateList(f func(doc map[string]any)) provider.TransportWrapper {
	return func(base http.RoundTripper) http.RoundTripper {
		return rtFunc(func(r *http.Request) (*http.Response, error) {
			resp, err := base.RoundTrip(r)
			if err != nil || !isList(r) || resp.StatusCode != http.StatusOK {
				return resp, err
			}
			b, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if err != nil {
				return nil, err
			}
			var doc map[string]any
			if json.Unmarshal(b, &doc) == nil {
				f(doc)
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
				return mutateList(func(doc map[string]any) { delete(doc, s.CursorKey) })
			}},
		{ID: "x-drop-first-of-page", Description: "First item of every page silently dropped",
			ExpectRules: []string{"COMP-001", "COMP-006"},
			Wrap: func(s JSONShape) provider.TransportWrapper {
				return mutateList(func(doc map[string]any) {
					if items, ok := doc[s.ItemsKey].([]any); ok && len(items) > 0 {
						doc[s.ItemsKey] = items[1:]
					}
				})
			}},
		{ID: "control-x-throttle-burst", Description: "First three list requests throttled (429) then succeed after retry",
			Control: true, AllowedRules: []string{"XPORT-001"},
			Wrap: func(JSONShape) provider.TransportWrapper { return failFirst(3, http.StatusTooManyRequests) }},
		{ID: "control-x-server-error", Description: "One 503 then success after retry",
			Control: true, AllowedRules: []string{"XPORT-001"},
			Wrap: func(JSONShape) provider.TransportWrapper { return failFirst(1, http.StatusServiceUnavailable) }},
	}
}

func failFirst(n int, code int) provider.TransportWrapper {
	return func(base http.RoundTripper) http.RoundTripper {
		var mu sync.Mutex
		count := 0
		return rtFunc(func(r *http.Request) (*http.Response, error) {
			if isList(r) {
				mu.Lock()
				count++
				c := count
				mu.Unlock()
				if c <= n {
					body := `{"error":"injected"}`
					return &http.Response{StatusCode: code, Status: http.StatusText(code), Request: r,
						Header: http.Header{"Retry-After": {"0"}, "Content-Type": {"application/json"}},
						Body:   io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}, nil
				}
			}
			return base.RoundTrip(r)
		})
	}
}

// CollectFunc re-runs a collection with a transport wrapper installed.
type CollectFunc func(wrap provider.TransportWrapper) (*provider.Collection, error)

// RunTransportSuite applies each transport defect once and scores it. Injected subjects are the
// items present in the clean collection but absent from the defective one.
func RunTransportSuite(set string, gt *provider.GroundTruth, clean *provider.Collection, shape JSONShape, collect CollectFunc) ([]Trial, error) {
	keyByPID := map[string]string{}
	for _, it := range gt.Items {
		keyByPID[it.ProviderID] = it.Key
	}
	var out []Trial
	for _, d := range TransportDefects() {
		col, err := collect(d.Wrap(shape))
		if err != nil {
			return nil, err
		}
		res := reconcile.Reconcile(gt, col, reconcile.Options{})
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
