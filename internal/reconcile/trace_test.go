package reconcile

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// tracedMessy is the messy scenario with request rows: one row per collected item (its own
// capture, in its container), a second page in the inbox, a throttled row, and a row with no
// container (a token or metadata call).
func tracedMessy(t *testing.T) (*provider.GroundTruth, *provider.Collection, Options) {
	gt, col, opts := messy(t)
	colItem(t, col, "p-x1").RawRef = "raw-x1"
	dup := *colItem(t, col, "p-c4")
	dup.RawRef = "raw-c4-again"
	col.Items = append(col.Items, dup) // c4 returned twice, on two pages
	seq := 1
	for _, it := range col.Items {
		if it.RawRef == "" {
			continue
		}
		col.Telemetry.Requests = append(col.Telemetry.Requests, provider.RequestRecord{Seq: seq, Status: 200, Container: it.Container, CaptureRef: it.RawRef})
		seq++
	}
	col.Telemetry.Requests = append(col.Telemetry.Requests,
		provider.RequestRecord{Seq: 50, Status: 200, Container: "inbox", Page: 1, CaptureRef: "raw-inbox-page-2"},
		provider.RequestRecord{Seq: 60, Status: 429, Container: "general", CaptureRef: "raw-throttled"},
		provider.RequestRecord{Seq: 61, Status: 503, Container: "general", CaptureRef: "raw-throttled"},
		provider.RequestRecord{Seq: 70, Status: 200, CaptureRef: "raw-meta"})
	opts.CurrentSchemaSources = map[string]int{"$.c:string": 50, "$.a:number": 1}
	return gt, col, opts
}

func seqsOf(col *provider.Collection, pred func(provider.RequestRecord) bool) []int {
	var out []int
	for _, r := range col.Telemetry.Requests {
		if pred(r) {
			out = append(out, r.Seq)
		}
	}
	sort.Ints(out)
	return out
}

// Every finding carries its rule ID and the rule's error category, and links to the request rows
// and raw capture behind it (PRD FR-ENG-06, NFR-AUD-01). Every linked row exists, the rows are
// ascending, and a finding with a raw capture links at least one row that returned it.
func TestFindingTraceability(t *testing.T) {
	gt, col, opts := tracedMessy(t)
	res := Reconcile(gt, col, opts)
	if again := Reconcile(gt, col, opts); encodeAny(t, again) != encodeAny(t, res) {
		t.Fatal("links are not deterministic")
	}
	rows := map[int]provider.RequestRecord{}
	for _, r := range col.Telemetry.Requests {
		rows[r.Seq] = r
	}
	rulesSeen := map[string]bool{}
	for _, f := range res.Findings {
		rulesSeen[f.Rule] = true
		r, ok := RuleByID(f.Rule)
		if !ok || f.Category == "" || f.Category != r.Category {
			t.Errorf("%s: category %q, rule category %q", f.Signature(), f.Category, r.Category)
		}
		if !sort.IntsAreSorted(f.Requests) {
			t.Errorf("%s: requests %v not ascending", f.Signature(), f.Requests)
		}
		returned := false
		for _, s := range f.Requests {
			row, ok := rows[s]
			if !ok {
				t.Errorf("%s: request %d is not a row of the collection", f.Signature(), s)
			}
			returned = returned || row.CaptureRef == f.RawRef
		}
		if f.RawRef != "" && !returned {
			t.Errorf("%s: no linked request returned capture %s (requests %v)", f.Signature(), f.RawRef, f.Requests)
		}
		// Only the documented exception has no request row here (every container was requested).
		if len(f.Requests) == 0 && (f.Rule != "STRUCT-001" || f.Observed != "absent") {
			t.Errorf("%s: no request row linked", f.Signature())
		}
	}
	for _, rule := range []string{"COMP-001", "COMP-002", "COMP-003", "COMP-004", "COMP-006", "MEAN-002", "MEAN-004", "ORDER-001", "TIME-001", "XPORT-001", "STRUCT-001"} {
		if !rulesSeen[rule] {
			t.Errorf("scenario does not fire %s", rule)
		}
	}

	byCapture := func(ref string) []int {
		return seqsOf(col, func(r provider.RequestRecord) bool { return r.CaptureRef == ref })
	}
	inContainer := func(c string) []int {
		return seqsOf(col, func(r provider.RequestRecord) bool { return r.Container == c })
	}
	want := map[string]struct {
		raw  string
		reqs []int
	}{
		"COMP-001|inbox|m2||":            {"", inContainer("inbox")}, // absent: every inbox request
		"COMP-006|shared|||":             {"", inContainer("shared")},
		"COMP-004|general|c3|r-thumbs|":  {"raw-c3", byCapture("raw-c3")}, // the parent's response
		"COMP-002|general||":             {"raw-x1", byCapture("raw-x1")},
		"COMP-003|general|c4||":          {"raw-c4", append(byCapture("raw-c4"), byCapture("raw-c4-again")...)},
		"XPORT-001||||":                  {"", []int{60, 61}},
		"STRUCT-001||||$.c:string":       {"raw-inbox-page-2", []int{50}},
		"STRUCT-001||||$.b:string":       {"", nil}, // absent from every response
		"MEAN-004|inbox|m1|att-1|sha256": {"raw-m1", byCapture("raw-m1")},
	}
	got := map[string]Finding{}
	for _, f := range res.Findings {
		sig := f.Signature()
		if f.Rule == "COMP-002" {
			if f.ProviderID != "p-x1" {
				continue
			}
			sig = "COMP-002|general||"
		}
		got[sig] = f
	}
	for sig, w := range want {
		f, ok := got[sig]
		if !ok {
			t.Errorf("no finding %s", sig)
			continue
		}
		if f.RawRef != w.raw || !reflect.DeepEqual(f.Requests, w.reqs) {
			t.Errorf("%s: rawRef %q requests %v, want %q %v", sig, f.RawRef, f.Requests, w.raw, w.reqs)
		}
	}
}

// A collection without request rows (or a missing container that was never requested) links no
// rows, and the result stays deterministic and omits the field.
func TestFindingTraceabilityWithoutRequests(t *testing.T) {
	gt := groundTruth()
	col := collectionFor(gt)
	drop(col, "p-m2")
	res := Reconcile(gt, col, Options{})
	f := findRule(res, "COMP-001")[0]
	if f.Requests != nil || f.Category != Incompleteness {
		t.Errorf("finding %+v", f)
	}
	if b := encodeAny(t, f); strings.Contains(b, `"requests"`) || !strings.Contains(b, `"category":"incompleteness"`) {
		t.Errorf("encoding %s", b)
	}
}

// FingerprintSources names the first request (in collection order) whose response shows a path.
func TestFingerprintSources(t *testing.T) {
	store := capture.NewMemory()
	put := func(s string) string {
		d, err := store.Put([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	a := put(`{"items":[],"next":"x"}`)
	b := put(`{"items":[{"id":"1"}],"total":1}`)
	col := &provider.Collection{Telemetry: provider.Telemetry{Requests: []provider.RequestRecord{
		{Seq: 3, Status: 429, CaptureRef: b},
		{Seq: 4, Status: 200, CaptureRef: a},
		{Seq: 5, Status: 200, CaptureRef: b},
		{Seq: 6, Status: 200, CaptureRef: a},
	}}}
	paths, src, err := FingerprintSources(col, store)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"$:object": 4, "$.items:array": 4, "$.next:string": 4, "$.items[]:object": 5, "$.items[].id:string": 5, "$.total:number": 5}
	if !reflect.DeepEqual(src, want) || len(paths) != len(want) {
		t.Errorf("sources %v, paths %v", src, paths)
	}
	plain, err := Fingerprint(col, store)
	if err != nil || !reflect.DeepEqual(plain, paths) {
		t.Errorf("Fingerprint %v, %v", plain, err)
	}
}

// Rule sets before rs-1.3.0 produce findings exactly as they did before finding traceability: no
// category, no request rows, no extra raw capture (COMP-003, ORDER-001, STRUCT-001), whatever
// request rows and schema sources the collection carries. Committed older packs depend on this.
func TestNoFindingTraceBeforeRS130(t *testing.T) {
	for _, id := range []string{"rs-1.0.0", "rs-1.1.0", "rs-1.2.0"} {
		t.Run(id, func(t *testing.T) {
			rs, err := LookupRuleSet(id)
			if err != nil {
				t.Fatal(err)
			}
			if rs.FindingTrace {
				t.Fatalf("%s has FindingTrace", id)
			}
			gt, col, opts := tracedMessy(t)
			res := ReconcileUnder(rs, gt, col, opts)
			for _, f := range res.Findings {
				if f.Category != "" || f.Requests != nil {
					t.Errorf("%s: category %q requests %v", f.Signature(), f.Category, f.Requests)
				}
				switch f.Rule {
				case "COMP-003", "ORDER-001", "STRUCT-001":
					if f.RawRef != "" {
						t.Errorf("%s: rawRef %q", f.Signature(), f.RawRef)
					}
				}
			}
			if b := encodeAny(t, res); strings.Contains(b, `"category"`) || strings.Contains(b, `"requests"`) {
				t.Errorf("encoding carries evidence links: %s", b)
			}
			// The request rows and schema sources do not change the old result.
			bare := *col
			bare.Telemetry.Requests = nil
			opts.CurrentSchemaSources = nil
			if encodeAny(t, ReconcileUnder(rs, gt, &bare, opts)) != encodeAny(t, res) {
				t.Error("request rows or schema sources changed the result")
			}
		})
	}
	rs, err := LookupRuleSet("rs-1.3.0")
	if err != nil || !rs.FindingTrace {
		t.Fatalf("rs-1.3.0: %v, FindingTrace %v", err, rs.FindingTrace)
	}
}
