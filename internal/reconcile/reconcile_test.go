package reconcile

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// ---------------------------------------------------------------------------------------------
// Hand-built fixtures.
//
// groundTruth() is a minimal ground truth over the simulated provider's catalogue that exercises
// every kind of comparison: an ordered chat channel (edits, history, reactions, a reply, a deleted
// message), a mailbox (exact / normalized / tolerance / captured fields, attachments, a deleted
// message) and a drive folder (presence field, versions). collectionFor() turns it into the
// collection a perfect collector would return. Each test case then breaks exactly one thing.
// ---------------------------------------------------------------------------------------------

const mk = "EM1-0123abcd-"

func marked(v, key string) string { return v + " [" + mk + key + "]" }

const (
	shaCSV = "1111111111111111111111111111111111111111111111111111111111111111"
	shaTXT = "2222222222222222222222222222222222222222222222222222222222222222"
	shaDoc = "3333333333333333333333333333333333333333333333333333333333333333"
	sentAt = "2026-03-29T00:59:59.250Z" // millisecond-ish precision (10 ms), EU DST edge
)

func chatMsg(key, text, author, posted string) model.Item {
	return model.Item{
		Key: key, Kind: "chat.message", Container: "general", ProviderID: "p-" + key, Marker: mk + key,
		Fields:   map[string]string{"text": marked(text, key), "author": author, "postedAt": posted},
		Position: -1,
	}
}

func mailMsg(key, subject, body string) model.Item {
	return model.Item{
		Key: key, Kind: "mail.message", Container: "inbox", ProviderID: "p-" + key, Marker: mk + key,
		Fields: map[string]string{
			"subject": marked(subject, key), "body": body, "from": "alice@example.test",
			"to": `["bob@example.test"]`, "sentAt": sentAt,
			"receivedAt": "2026-12-01T09:00:01.517Z", "messageId": "<p-" + key + "@sim.evidencemesh.test>",
		},
		Position: -1,
	}
}

// groundTruth returns the items in creation order; the seed log records that order.
func groundTruth() *provider.GroundTruth {
	c1 := chatMsg("c1", "Shipment leaves Monday.", "alice", "2026-12-01T09:00:01.517Z")
	c2 := chatMsg("c2", "Price is 150 USD.", "bob", "2026-12-01T09:00:03.034Z")
	c2.Edited = true
	c2.History = []map[string]string{{"text": marked("Price is 100 USD.", "c2"), "author": "bob", "postedAt": "2026-12-01T09:00:03.034Z"}}
	c3 := chatMsg("c3", "Approved?", "dave", "2026-12-01T09:00:04.551Z")
	c3.Children = []model.Item{{Key: "r-thumbs", Kind: "chat.reaction", ProviderID: "p-r-thumbs",
		Fields: map[string]string{"emoji": "thumbsup", "user": "alice"}, Position: -1}}
	c4 := chatMsg("c4", "Root cause identified.", "sre", "2026-12-01T09:00:06.068Z")
	c4.Parent = "c1"
	c5 := chatMsg("c5", "Delete this evidence.", "mallory", "2026-12-01T09:00:07.585Z")
	c5.Deleted = true

	m1 := mailMsg("m1", "Quarterly figures", "Line one\nLine two")
	m1.Children = []model.Item{
		{Key: "att-1", Kind: "mail.attachment", ProviderID: "p-att-1", Position: -1,
			Fields: map[string]string{"name": "figures.csv", "contentType": "text/csv", "sha256": shaCSV, "size": "17"}},
		{Key: "att-2", Kind: "mail.attachment", ProviderID: "p-att-2", Position: -1,
			Fields: map[string]string{"name": "notes.txt", "contentType": "text/plain", "sha256": shaTXT, "size": "24"}},
	}
	m2 := mailMsg("m2", "Delete me", "Deleted after delivery.")
	m2.Deleted = true

	f1 := model.Item{Key: "f1", Kind: "file.document", Container: "shared", ProviderID: "p-f1", Marker: mk + "f1", Position: -1,
		Fields:   map[string]string{"name": marked("contract.txt", "f1"), "sha256": shaDoc, "size": "19"},
		Children: []model.Item{{Key: "v1", Kind: "file.version", ProviderID: "p-v1", Position: -1, Fields: map[string]string{"sha256": shaDoc, "size": "19"}}},
	}
	return buildGT([]model.Item{c1, c2, c3, c4, c5, m1, m2, f1}, "general", "inbox", "shared")
}

// pageGroundTruth returns n mail messages in container "pe" (keys pe-00 … in creation order).
func pageGroundTruth(n int) *provider.GroundTruth {
	var items []model.Item
	for i := 0; i < n; i++ {
		k := "pe-" + string(rune('0'+i/10)) + string(rune('0'+i%10))
		it := mailMsg(k, "Page edge", "x")
		it.Container = "pe"
		items = append(items, it)
	}
	return buildGT(items, "pe")
}

func buildGT(items []model.Item, containers ...string) *provider.GroundTruth {
	gt := &provider.GroundTruth{Tenant: "t-test", Provider: "sim", Cat: sim.Catalogue(), ContainerIDs: map[string]string{}}
	seq := 0
	for _, c := range containers {
		gt.ContainerIDs[c] = "cid-" + c
		gt.Log = append(gt.Log, provider.SeedLogEntry{Seq: seq, Action: "createContainer", Key: c, Status: 200})
		seq++
	}
	for _, it := range items {
		gt.Log = append(gt.Log, provider.SeedLogEntry{Seq: seq, Action: "create", Key: it.Key, ProviderID: it.ProviderID, Status: 200})
		seq++
	}
	gt.Items = items
	model.SortItems(gt.Items) // ground truth is stored sorted by key; creation order lives in the log
	return gt
}

func cloneFields(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// collectionFor returns what a perfect collector returns: every expected item (deleted ones
// flagged), in creation order per container, keyed only by provider ID and marker.
func collectionFor(gt *provider.GroundTruth) *provider.Collection {
	seq := map[string]int{}
	for _, l := range gt.Log {
		if l.Action == "create" {
			seq[l.Key] = l.Seq
		}
	}
	pid := map[string]string{}
	for _, it := range gt.Items {
		pid[it.Key] = it.ProviderID
	}
	ordered := append([]model.Item(nil), gt.Items...)
	sort.SliceStable(ordered, func(i, j int) bool { return seq[ordered[i].Key] < seq[ordered[j].Key] })
	pos := map[string]int{}
	col := &provider.Collection{
		Recipe: provider.Recipe{Name: "unit", Provider: "sim", Method: "list", PageSize: 10, IncludeDeleted: true, IncludeHistory: true, DownloadContent: true},
	}
	for _, e := range ordered {
		c := model.Item{
			Kind: e.Kind, Container: e.Container, Parent: pid[e.Parent], ProviderID: e.ProviderID, Marker: e.Marker,
			Fields: cloneFields(e.Fields), Deleted: e.Deleted, Edited: e.Edited, RawRef: "raw-" + e.Key, Position: pos[e.Container],
		}
		pos[e.Container]++
		if e.Kind == "file.document" {
			c.Fields["modifiedAt"] = "2026-12-01T09:00:10.620Z"
		}
		for _, h := range e.History {
			c.History = append(c.History, cloneFields(h))
		}
		for i, ch := range e.Children {
			c.Children = append(c.Children, model.Item{Kind: ch.Kind, ProviderID: ch.ProviderID, Fields: cloneFields(ch.Fields), Position: i})
		}
		col.Items = append(col.Items, c)
	}
	return col
}

func colItem(t *testing.T, col *provider.Collection, pid string) *model.Item {
	t.Helper()
	for i := range col.Items {
		if col.Items[i].ProviderID == pid {
			return &col.Items[i]
		}
	}
	t.Fatalf("no collected item %s", pid)
	return nil
}

func gtItem(t *testing.T, gt *provider.GroundTruth, key string) *model.Item {
	t.Helper()
	for i := range gt.Items {
		if gt.Items[i].Key == key {
			return &gt.Items[i]
		}
	}
	t.Fatalf("no expected item %s", key)
	return nil
}

func drop(col *provider.Collection, pids ...string) {
	out := col.Items[:0]
	for _, it := range col.Items {
		keep := true
		for _, p := range pids {
			if it.ProviderID == p {
				keep = false
			}
		}
		if keep {
			out = append(out, it)
		}
	}
	col.Items = out
}

func setField(gt *provider.GroundTruth, kind, field string, f func(*model.FieldSpec)) {
	ks := gt.Cat[kind]
	for i := range ks.Fields {
		if ks.Fields[i].Name == field {
			f(&ks.Fields[i])
		}
	}
	gt.Cat[kind] = ks
}

func setObs(gt *provider.GroundTruth, kind string, f func(*model.Observability)) {
	ks := gt.Cat[kind]
	f(&ks.Observability)
	gt.Cat[kind] = ks
}

func sigs(res *Result) []string {
	out := make([]string, 0, len(res.Findings))
	for _, f := range res.Findings {
		out = append(out, f.Signature())
	}
	sort.Strings(out)
	return out
}

func findRule(res *Result, rule string) []Finding {
	var out []Finding
	for _, f := range res.Findings {
		if f.Rule == rule {
			out = append(out, f)
		}
	}
	return out
}

// ---------------------------------------------------------------------------------------------
// Rule table: every rule in Rules() has positive (fires) and negative (near miss) cases.
// `want` is the COMPLETE set of finding signatures "RULE|container|key|childKey|field", so a
// positive case also proves that nothing else fires.
// ---------------------------------------------------------------------------------------------

type ruleCase struct {
	name    string
	rule    string
	fires   bool // true = positive case for rule; false = negative (rule must not fire)
	page    int  // >0: use pageGroundTruth(page) with collection page size 5
	mutate  func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, o *Options)
	want    []string
	verdict Verdict
	check   func(t *testing.T, res *Result)
}

func explains(rule, substr string, present bool) func(*testing.T, *Result) {
	return func(t *testing.T, res *Result) {
		t.Helper()
		fs := findRule(res, rule)
		if len(fs) == 0 {
			t.Fatalf("no %s finding", rule)
		}
		if strings.Contains(fs[0].Explanation, substr) != present {
			t.Errorf("%s explanation %q: contains %q = %v, want %v", rule, fs[0].Explanation, substr, !present, present)
		}
	}
}

func shiftSentAt(d string) func(*testing.T, *provider.GroundTruth, *provider.Collection, *Options) {
	return func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
		colItem(t, col, "p-m1").Fields["sentAt"] = d
	}
}

func tolerance2s(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, o *Options, observed string) {
	setField(gt, "mail.message", "sentAt", func(f *model.FieldSpec) { f.ToleranceSeconds = 2 })
	shiftSentAt(observed)(t, gt, col, o)
}

var ruleCases = []ruleCase{
	// COMP-001 Missing item
	{name: "missing item", rule: "COMP-001", fires: true,
		mutate:  func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) { drop(col, "p-m1") },
		want:    []string{"COMP-001|inbox|m1||"},
		verdict: Fail},
	{name: "deleted items correctly absent when includeDeleted=false", rule: "COMP-001",
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Recipe.IncludeDeleted = false
			drop(col, "p-m2", "p-c5")
		},
		verdict: Pass},
	{name: "deleted item of kind with DeletedVisible=false is absent even with includeDeleted", rule: "COMP-001",
		mutate: func(_ *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			setObs(gt, "mail.message", func(o *model.Observability) { o.DeletedVisible = false })
			drop(col, "p-m2")
		},
		verdict: Pass},
	{name: "items in containers outside the recipe are not expected", rule: "COMP-001",
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Recipe.Containers = []string{"inbox"}
			drop(col, "p-c1", "p-c2", "p-c3", "p-c4", "p-c5", "p-f1")
		},
		verdict: Pass},

	// COMP-002 Unexpected item
	{name: "unexpected top-level item", rule: "COMP-002", fires: true,
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Items = append(col.Items, model.Item{Kind: "mail.message", Container: "inbox", ProviderID: "p-stranger",
				Marker: mk + "stranger", Fields: map[string]string{"subject": "Hi"}, Position: 2})
		},
		want:    []string{"COMP-002|inbox|||"},
		verdict: Warn},
	{name: "unexpected child", rule: "COMP-002", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			m := colItem(t, col, "p-m1")
			m.Children = append(m.Children, model.Item{Kind: "mail.attachment", ProviderID: "p-att-x", Fields: map[string]string{"name": "extra.bin"}})
		},
		want:    []string{"COMP-002|inbox|m1||"},
		verdict: Warn},
	{name: "unknown item in a container outside the recipe is ignored", rule: "COMP-002",
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Recipe.Containers = []string{"general", "inbox", "shared"}
			col.Items = append(col.Items, model.Item{Kind: "mail.message", Container: "archive", ProviderID: "p-stranger", Position: 0})
		},
		verdict: Pass},

	// COMP-003 Duplicate item
	{name: "duplicate top-level item", rule: "COMP-003", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			dup := *colItem(t, col, "p-m1")
			dup.Position = 2
			col.Items = append(col.Items, dup)
		},
		want:    []string{"COMP-003|inbox|m1||"},
		verdict: Fail,
		check: func(t *testing.T, res *Result) {
			if f := findRule(res, "COMP-003")[0]; f.Observed != "2" {
				t.Errorf("observed %q, want 2", f.Observed)
			}
		}},
	{name: "duplicate child", rule: "COMP-003", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			m := colItem(t, col, "p-m1")
			m.Children = append(m.Children, m.Children[0])
		},
		want:    []string{"COMP-003|inbox|m1|att-1|"},
		verdict: Fail},
	{name: "item matching by both ID and marker counts once", rule: "COMP-003",
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Marker = mk + "m1"
		},
		verdict: Pass},
	{name: "look-alike item with its own marker is unexpected, not a duplicate", rule: "COMP-003",
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			c := *colItem(t, col, "p-m1")
			c.ProviderID, c.Marker, c.Fields = "p-m1-copy", mk+"m1-copy", cloneFields(c.Fields)
			col.Items = append(col.Items, c)
		},
		want:    []string{"COMP-002|inbox|||"},
		verdict: Warn},

	// COMP-004 Missing child
	{name: "reaction missing", rule: "COMP-004", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-c3").Children = nil
		},
		want:    []string{"COMP-004|general|c3|r-thumbs|"},
		verdict: Fail},
	{name: "child matched by marker field although its provider ID changed", rule: "COMP-004",
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-c3").Children[0].ProviderID = "p-r-reissued"
		},
		verdict: Pass},
	{name: "child of a different kind with the same marker value does not match", rule: "COMP-004", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			m := colItem(t, col, "p-m1")
			m.Children[1] = model.Item{Kind: "file.version", ProviderID: "p-other", Fields: map[string]string{"name": "notes.txt"}}
		},
		want:    []string{"COMP-002|inbox|m1||", "COMP-004|inbox|m1|att-2|"},
		verdict: Fail},

	// COMP-005 Page-boundary loss pattern (page size 5, positions 0..9; boundaries 0,4,5,9)
	{name: "two missing items straddling a page boundary", rule: "COMP-005", fires: true, page: 10,
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			drop(col, "p-pe-04", "p-pe-05")
		},
		want:    []string{"COMP-001|pe|pe-04||", "COMP-001|pe|pe-05||", "COMP-005|pe|||"},
		verdict: Fail,
		check: func(t *testing.T, res *Result) {
			for _, f := range findRule(res, "COMP-001") {
				if len(f.Annotations) != 1 || f.Annotations[0] != "page-boundary" {
					t.Errorf("COMP-001 %s annotations %v", f.Key, f.Annotations)
				}
			}
			if f := findRule(res, "COMP-005")[0]; f.Observed != "4,5" || f.Expected != "page size 5" {
				t.Errorf("COMP-005 observed %q expected %q", f.Observed, f.Expected)
			}
		}},
	{name: "first and last positions are boundaries too", rule: "COMP-005", fires: true, page: 10,
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			drop(col, "p-pe-00", "p-pe-09")
		},
		want:    []string{"COMP-001|pe|pe-00||", "COMP-001|pe|pe-09||", "COMP-005|pe|||"},
		verdict: Fail},
	{name: "one of the missing items is not at a boundary", rule: "COMP-005", page: 10,
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			drop(col, "p-pe-04", "p-pe-06")
		},
		want:    []string{"COMP-001|pe|pe-04||", "COMP-001|pe|pe-06||"},
		verdict: Fail,
		check: func(t *testing.T, res *Result) {
			for _, f := range res.Findings {
				if len(f.Annotations) != 0 {
					t.Errorf("unexpected annotations %v", f.Annotations)
				}
			}
		}},
	{name: "a single missing boundary item is not a pattern", rule: "COMP-005", page: 10,
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			drop(col, "p-pe-05")
		},
		want:    []string{"COMP-001|pe|pe-05||"},
		verdict: Fail},
	{name: "page size 1 makes every position a boundary: no pattern", rule: "COMP-005", page: 10,
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.PageSize = 1
			drop(col, "p-pe-04", "p-pe-05")
		},
		want:    []string{"COMP-001|pe|pe-04||", "COMP-001|pe|pe-05||"},
		verdict: Fail},

	// Declared listing order (model.KindSpec.ListOrder). Page size 3 over 10 items: creation-order
	// boundaries are positions {0,2,3,5,6,8,9}; newest-first maps key pe-k to position 9-k.
	{name: "newest-first listing: boundaries counted from the newest item", rule: "COMP-005", fires: true, page: 10,
		mutate: func(_ *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			setListOrder(gt, model.ListOrderCreationDesc)
			col.PageSize = 3
			drop(col, "p-pe-04", "p-pe-07") // newest-first positions 5 and 2: both boundaries
		},
		want:    []string{"COMP-001|pe|pe-04||", "COMP-001|pe|pe-07||", "COMP-005|pe|||"},
		verdict: Fail},
	{name: "same items in creation order are not at boundaries", rule: "COMP-005", page: 10,
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.PageSize = 3
			drop(col, "p-pe-04", "p-pe-07") // creation positions 4 and 7: not boundaries
		},
		want:    []string{"COMP-001|pe|pe-04||", "COMP-001|pe|pe-07||"},
		verdict: Fail},
	{name: "unspecified listing order: no page-boundary claim", rule: "COMP-005", page: 10,
		mutate: func(_ *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			setListOrder(gt, model.ListOrderUnspecified)
			drop(col, "p-pe-04", "p-pe-05")
		},
		want:    []string{"COMP-001|pe|pe-04||", "COMP-001|pe|pe-05||"},
		verdict: Fail},
	{name: "unknown listing order value: no page-boundary claim", rule: "COMP-005", page: 10,
		mutate: func(_ *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			setListOrder(gt, "random")
			drop(col, "p-pe-04", "p-pe-05")
		},
		want:    []string{"COMP-001|pe|pe-04||", "COMP-001|pe|pe-05||"},
		verdict: Fail},

	// COMP-006 Count mismatch
	{name: "provider reports more items than collected", rule: "COMP-006", fires: true,
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Telemetry.ReportedTotals = map[string]int{"inbox": 5, "general": 5}
		},
		want:    []string{"COMP-006|inbox|||"},
		verdict: Fail,
		check: func(t *testing.T, res *Result) {
			if f := findRule(res, "COMP-006")[0]; f.Expected != "5" || f.Observed != "2" {
				t.Errorf("expected/observed %q/%q", f.Expected, f.Observed)
			}
		}},
	{name: "reported totals equal collected counts", rule: "COMP-006",
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Telemetry.ReportedTotals = map[string]int{"inbox": 2, "general": 5, "shared": 1}
		},
		verdict: Pass},

	// MEAN-001 Content changed
	{name: "exact field changed", rule: "MEAN-001", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Fields["subject"] = marked("Quarterly figures (amended)", "m1")
		},
		want: []string{"MEAN-001|inbox|m1||subject"}, verdict: Fail},
	{name: "normalized field changed", rule: "MEAN-001", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Fields["body"] = "Line one\nLine 2"
		},
		want:    []string{"MEAN-001|inbox|m1||body"},
		verdict: Fail,
		check:   explains("MEAN-001", "text/v1", true)},
	{name: "NFC vs NFD is a real change under text/v1", rule: "MEAN-001", fires: true,
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			gtItem(t, gt, "m1").Fields["body"] = "Café"
			colItem(t, col, "p-m1").Fields["body"] = "Café"
		},
		want: []string{"MEAN-001|inbox|m1||body"}, verdict: Fail},
	{name: "CRLF and trailing whitespace are equivalent under text/v1", rule: "MEAN-001",
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Fields["body"] = "Line one\r\nLine two  \r\n\r\n"
		},
		verdict: Pass},
	{name: "child field changed", rule: "MEAN-001", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Children[0].Fields["contentType"] = "text/plain"
		},
		want: []string{"MEAN-001|inbox|m1|att-1|contentType"}, verdict: Fail},
	{name: "unparseable tolerance timestamp", rule: "MEAN-001", fires: true,
		mutate: shiftSentAt("29/03/2026 00:59"),
		want:   []string{"MEAN-001|inbox|m1||sentAt"}, verdict: Fail},

	// MEAN-002 Edit state or history lost
	{name: "edit flag lost", rule: "MEAN-002", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-c2").Edited = false
		},
		want:    []string{"MEAN-002|general|c2||edited"},
		verdict: Fail},
	{name: "never-edited item flagged edited", rule: "MEAN-002", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-c1").Edited = true
		},
		want:    []string{"MEAN-002|general|c1||edited"},
		verdict: Fail},
	{name: "edit history flattened", rule: "MEAN-002", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-c2").History = nil
		},
		want:    []string{"MEAN-002|general|c2||history"},
		verdict: Fail},
	{name: "history shows altered prior text", rule: "MEAN-002", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-c2").History[0]["text"] = marked("Price is 150 USD.", "c2")
		},
		want: []string{"MEAN-002|general|c2||history"}, verdict: Fail},
	{name: "history not requested", rule: "MEAN-002",
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Recipe.IncludeHistory = false
			colItem(t, col, "p-c2").History = nil
		},
		verdict: Pass},
	{name: "history differing only in a captured field", rule: "MEAN-002",
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-c2").History[0]["postedAt"] = "2030-01-01T00:00:00Z"
		},
		verdict: Pass},
	{name: "edit flag on a kind that does not expose it", rule: "MEAN-002",
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Edited = true
		},
		verdict: Pass},

	// MEAN-003 Deletion state wrong
	{name: "deleted item returned as live", rule: "MEAN-003", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m2").Deleted = false
		},
		want:    []string{"MEAN-003|inbox|m2||deleted"},
		verdict: Fail,
		check: func(t *testing.T, res *Result) {
			if f := findRule(res, "MEAN-003")[0]; f.Expected != "deleted" || f.Observed != "live" {
				t.Errorf("expected/observed %q/%q", f.Expected, f.Observed)
			}
		}},
	{name: "live item flagged deleted", rule: "MEAN-003", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Deleted = true
		},
		want:    []string{"MEAN-003|inbox|m1||deleted"},
		verdict: Fail},
	{name: "deleted items returned although includeDeleted=false", rule: "MEAN-003", fires: true,
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Recipe.IncludeDeleted = false
		},
		want:    []string{"MEAN-003|general|c5||", "MEAN-003|inbox|m2||"},
		verdict: Fail,
		check: func(t *testing.T, res *Result) {
			for _, f := range res.Findings {
				if f.Expected != "absent" || f.Observed != "deleted" {
					t.Errorf("%s expected/observed %q/%q", f.Key, f.Expected, f.Observed)
				}
			}
			if res.Stats.ExpectedItems != 6 {
				t.Errorf("expected items %d, want 6", res.Stats.ExpectedItems)
			}
		}},
	{name: "deleted item returned for a kind with DeletedVisible=false", rule: "MEAN-003", fires: true,
		mutate: func(_ *testing.T, gt *provider.GroundTruth, _ *provider.Collection, _ *Options) {
			setObs(gt, "mail.message", func(o *model.Observability) { o.DeletedVisible = false })
		},
		want: []string{"MEAN-003|inbox|m2||"}, verdict: Fail},
	{name: "deleted items absent when includeDeleted=false", rule: "MEAN-003",
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Recipe.IncludeDeleted = false
			drop(col, "p-c5", "p-m2")
		},
		verdict: Pass},

	// MEAN-004 Child content changed
	{name: "version hash changed", rule: "MEAN-004", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-f1").Children[0].Fields["sha256"] = shaTXT
		},
		want: []string{"MEAN-004|shared|f1|v1|sha256"}, verdict: Fail},
	{name: "attachment size changed", rule: "MEAN-004", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Children[0].Fields["size"] = "18"
		},
		want:    []string{"MEAN-004|inbox|m1|att-1|size"},
		verdict: Fail},
	{name: "children returned in another order with new provider IDs", rule: "MEAN-004",
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			m := colItem(t, col, "p-m1")
			m.Children[0], m.Children[1] = m.Children[1], m.Children[0]
			m.Children[0].ProviderID, m.Children[1].ProviderID = "p-new-a", "p-new-b"
		},
		verdict: Pass},

	// MEAN-005 Wrong container
	{name: "item collected from another container", rule: "MEAN-005", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Container = "archive"
		},
		want:    []string{"MEAN-005|inbox|m1||container"},
		verdict: Fail},
	{name: "moved item collected from its final container", rule: "MEAN-005",
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			gtItem(t, gt, "m1").Container = "archive"
			colItem(t, col, "p-m1").Container = "archive"
		},
		verdict: Pass},

	// MEAN-006 Thread relationship lost
	{name: "reply linked to the wrong parent", rule: "MEAN-006", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-c4").Parent = "p-c2"
		},
		want:    []string{"MEAN-006|general|c4||parent"},
		verdict: Fail,
		check: func(t *testing.T, res *Result) {
			if f := findRule(res, "MEAN-006")[0]; f.Expected != "c1" || f.Observed != "c2" {
				t.Errorf("expected/observed %q/%q", f.Expected, f.Observed)
			}
		}},
	{name: "reply parent unlinked", rule: "MEAN-006", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-c4").Parent = ""
		},
		want:    []string{"MEAN-006|general|c4||parent"},
		verdict: Fail},
	{name: "reply linked by parent provider ID", rule: "MEAN-006",
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			if colItem(t, col, "p-c4").Parent != "p-c1" {
				t.Fatal("fixture: reply parent should be p-c1")
			}
		},
		verdict: Pass},

	// TIME-001 Timestamp shifted (sim catalogue: tolerance 0 s)
	{name: "one-hour shift is a probable time-zone error", rule: "TIME-001", fires: true,
		mutate: shiftSentAt("2026-03-29T01:59:59.25Z"),
		want:   []string{"TIME-001|inbox|m1||sentAt"}, verdict: Fail,
		check: explains("TIME-001", "time-zone", true)},
	{name: "minus 14 hours is still a time-zone shift", rule: "TIME-001", fires: true,
		mutate: shiftSentAt("2026-03-28T10:59:59.25Z"),
		want:   []string{"TIME-001|inbox|m1||sentAt"}, verdict: Fail,
		check: explains("TIME-001", "14 hour(s)", true)},
	{name: "15 hours is not a plausible offset", rule: "TIME-001", fires: true,
		mutate: shiftSentAt("2026-03-29T15:59:59.25Z"),
		want:   []string{"TIME-001|inbox|m1||sentAt"}, verdict: Fail,
		check: explains("TIME-001", "time-zone", false)},
	{name: "one hour and one second is not a whole-hour shift", rule: "TIME-001", fires: true,
		mutate: shiftSentAt("2026-03-29T02:00:00.25Z"),
		want:   []string{"TIME-001|inbox|m1||sentAt"}, verdict: Fail,
		check: explains("TIME-001", "time-zone", false)},
	{name: "exactly at tolerance (+2s) passes", rule: "TIME-001",
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, o *Options) {
			tolerance2s(t, gt, col, o, "2026-03-29T01:00:01.25Z")
		},
		verdict: Pass},
	{name: "exactly at tolerance (-2s) passes", rule: "TIME-001",
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, o *Options) {
			tolerance2s(t, gt, col, o, "2026-03-29T00:59:57.25Z")
		},
		verdict: Pass},
	{name: "one second over tolerance fails", rule: "TIME-001", fires: true,
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, o *Options) {
			tolerance2s(t, gt, col, o, "2026-03-29T01:00:02.25Z")
		},
		want: []string{"TIME-001|inbox|m1||sentAt"}, verdict: Fail,
		check: explains("TIME-001", "differs by 3s (tolerance 2s)", true)},
	{name: "same instant in another offset", rule: "TIME-001",
		mutate:  shiftSentAt("2026-03-29T02:59:59.250+02:00"),
		verdict: Pass},

	// TIME-002 Timestamp precision reduced
	{name: "milliseconds truncated to seconds", rule: "TIME-002", fires: true,
		mutate: shiftSentAt("2026-03-29T00:59:59Z"),
		want:   []string{"TIME-002|inbox|m1||sentAt"}, verdict: Warn},
	{name: "captured timestamp truncated is precision loss, not instability", rule: "TIME-002", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Fields["receivedAt"] = "2026-12-01T09:00:01Z"
		},
		want: []string{"TIME-002|inbox|m1||receivedAt"}, verdict: Warn},
	{name: "whole-second value one second earlier is a real shift", rule: "TIME-002",
		mutate: shiftSentAt("2026-03-29T00:59:58Z"),
		want:   []string{"TIME-001|inbox|m1||sentAt"}, verdict: Fail},
	{name: "rounded up instead of truncated is a real shift", rule: "TIME-002",
		mutate: shiftSentAt("2026-03-29T01:00:00Z"),
		want:   []string{"TIME-001|inbox|m1||sentAt"}, verdict: Fail},

	// CAPT-001 Captured value unstable
	{name: "captured string changed", rule: "CAPT-001", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Fields["messageId"] = "<reissued@sim.evidencemesh.test>"
		},
		want: []string{"CAPT-001|inbox|m1||messageId"}, verdict: Warn},
	{name: "captured timestamp moved", rule: "CAPT-001", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Fields["receivedAt"] = "2026-12-01T09:00:06.517Z"
		},
		want: []string{"CAPT-001|inbox|m1||receivedAt"}, verdict: Warn},
	{name: "unparseable captured timestamp", rule: "CAPT-001", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Fields["receivedAt"] = "yesterday"
		},
		want: []string{"CAPT-001|inbox|m1||receivedAt"}, verdict: Warn},
	{name: "captured timestamp with trailing zeros is the same instant", rule: "CAPT-001",
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Fields["receivedAt"] = "2026-12-01T09:00:01.517000Z"
		},
		verdict: Pass},

	// ID-001 Provider ID changed
	{name: "matched by marker only", rule: "ID-001", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").ProviderID = "p-m1-new"
		},
		want:    []string{"ID-001|inbox|m1||"},
		verdict: Warn,
		check: func(t *testing.T, res *Result) {
			if f := findRule(res, "ID-001")[0]; f.Expected != "p-m1" || f.Observed != "p-m1-new" {
				t.Errorf("expected/observed %q/%q", f.Expected, f.Observed)
			}
		}},
	{name: "matched by provider ID without a marker", rule: "ID-001",
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Marker = ""
		},
		verdict: Pass},

	// FIELD-001 Field missing
	{name: "compared field absent", rule: "FIELD-001", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			delete(colItem(t, col, "p-m1").Fields, "from")
		},
		want:    []string{"FIELD-001|inbox|m1||from"},
		verdict: Fail},
	{name: "presence field empty", rule: "FIELD-001", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-f1").Fields["modifiedAt"] = ""
		},
		want:    []string{"FIELD-001|shared|f1||modifiedAt"},
		verdict: Fail},
	{name: "child field absent", rule: "FIELD-001", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			delete(colItem(t, col, "p-m1").Children[0].Fields, "contentType")
		},
		want: []string{"FIELD-001|inbox|m1|att-1|contentType"}, verdict: Fail},
	{name: "per-item presence override: empty value fails", rule: "FIELD-001", fires: true,
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			gtItem(t, gt, "m1").Expect = map[string]model.ExpectMode{"body": model.Presence}
			colItem(t, col, "p-m1").Fields["body"] = ""
		},
		want: []string{"FIELD-001|inbox|m1||body"}, verdict: Fail},
	{name: "per-item presence override: different value passes", rule: "FIELD-001",
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			gtItem(t, gt, "m1").Expect = map[string]model.ExpectMode{"body": model.Presence}
			colItem(t, col, "p-m1").Fields["body"] = "Something else entirely"
		},
		verdict: Pass},
	{name: "per-item ignore override: missing and different are fine", rule: "FIELD-001",
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			gtItem(t, gt, "m1").Expect = map[string]model.ExpectMode{"subject": model.Ignore, "from": model.Ignore}
			c := colItem(t, col, "p-m1")
			c.Fields["subject"] = "rewritten"
			delete(c.Fields, "from")
		},
		verdict: Pass},
	{name: "field not set by the fixture is not compared", rule: "FIELD-001",
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			delete(gtItem(t, gt, "m1").Fields, "to")
			delete(colItem(t, col, "p-m1").Fields, "to")
		},
		verdict: Pass},

	// STRUCT-001 Raw schema changed
	{name: "path removed and path added", rule: "STRUCT-001", fires: true,
		mutate: func(_ *testing.T, _ *provider.GroundTruth, _ *provider.Collection, o *Options) {
			o.BaselineSchema = []string{"$.items:array", "$.items[].fields.subject:string"}
			o.CurrentSchema = []string{"$.items:array", "$.items[].fields.title:string"}
		},
		want:    []string{"STRUCT-001||||$.items[].fields.subject:string", "STRUCT-001||||$.items[].fields.title:string"},
		verdict: Warn},
	{name: "same schema in another order", rule: "STRUCT-001",
		mutate: func(_ *testing.T, _ *provider.GroundTruth, _ *provider.Collection, o *Options) {
			o.BaselineSchema = []string{"$.a:string", "$.b:number"}
			o.CurrentSchema = []string{"$.b:number", "$.a:string"}
		},
		verdict: Pass},
	{name: "no baseline yet", rule: "STRUCT-001",
		mutate: func(_ *testing.T, _ *provider.GroundTruth, _ *provider.Collection, o *Options) {
			o.CurrentSchema = []string{"$.a:string"}
		},
		verdict: Pass},

	// ORDER-001 Order changed
	{name: "ordered kind returned out of creation order", rule: "ORDER-001", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-c1").Position, colItem(t, col, "p-c2").Position = 1, 0
		},
		want: []string{"ORDER-001|general|c1||"}, verdict: Warn},
	{name: "unordered kind returned out of creation order", rule: "ORDER-001",
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, col, "p-m1").Position, colItem(t, col, "p-m2").Position = 1, 0
		},
		verdict: Pass},

	// XPORT-001 Degraded transport
	{name: "throttling alone is recorded but does not change the verdict", rule: "XPORT-001", fires: true,
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Telemetry.Throttled, col.Telemetry.Retries = 2, 2
		},
		want: []string{"XPORT-001||||"}, verdict: Pass},
	{name: "5xx together with a missing item is INCONCLUSIVE", rule: "XPORT-001", fires: true,
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Telemetry.ServerErrors = 1
			drop(col, "p-m1")
		},
		want: []string{"COMP-001|inbox|m1||", "XPORT-001||||"}, verdict: Inconclusive},
	{name: "throttling with only warnings stays WARN", rule: "XPORT-001", fires: true,
		mutate: func(t *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Telemetry.Throttled = 1
			colItem(t, col, "p-m1").ProviderID = "p-m1-new"
		},
		want: []string{"ID-001|inbox|m1||", "XPORT-001||||"}, verdict: Warn},
	{name: "retries without 429/5xx are not degradation", rule: "XPORT-001",
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			col.Telemetry.Retries = 3
		},
		verdict: Pass},

	// XPATH-001 Paths disagree on presence (dual-path runs, rs-1.5.0)
	{name: "path B silently drops an item path A returns", rule: "XPATH-001", fires: true,
		mutate: func(_ *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			drop(withPathB(gt, col), "p-m1")
		},
		want:    []string{"COMP-001|inbox|m1|||B", "XPATH-001|inbox|m1||"},
		verdict: Fail,
		check: func(t *testing.T, res *Result) {
			f := findRule(res, "XPATH-001")[0]
			if f.Path != "" || f.Expected != "returned" || f.Observed != "not returned" || f.RawRef != "raw-m1" || f.Requests != nil {
				t.Errorf("XPATH-001 finding %+v", f)
			}
		}},
	{name: "path A drops an item path B returns", rule: "XPATH-001", fires: true,
		mutate: func(_ *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			withPathB(gt, col)
			drop(col, "p-f1")
		},
		want:    []string{"COMP-001|shared|f1|||A", "XPATH-001|shared|f1||"},
		verdict: Fail, check: explains("XPATH-001", "path B (unit-b, method export) returned", true)},
	{name: "path B drops a child object", rule: "XPATH-001", fires: true,
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			m := colItem(t, withPathB(gt, col), "p-m1")
			m.Children = m.Children[:1]
		},
		want:    []string{"COMP-004|inbox|m1|att-2||B", "XPATH-001|inbox|m1|att-2|"},
		verdict: Fail},
	{name: "both paths agree", rule: "XPATH-001",
		mutate: func(_ *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			withPathB(gt, col)
		},
		verdict: Pass},
	{name: "both paths miss the same item: ground-truth findings only", rule: "XPATH-001",
		mutate: func(_ *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			drop(withPathB(gt, col), "p-m1")
			drop(col, "p-m1")
		},
		want:    []string{"COMP-001|inbox|m1|||A", "COMP-001|inbox|m1|||B"},
		verdict: Fail},
	{name: "single-path run never compares paths", rule: "XPATH-001",
		mutate: func(_ *testing.T, _ *provider.GroundTruth, col *provider.Collection, _ *Options) {
			drop(col, "p-m1")
		},
		want:    []string{"COMP-001|inbox|m1||"},
		verdict: Fail},

	// XPATH-002 Paths disagree on a value
	{name: "paths return different bodies that both normalise to ground truth", rule: "XPATH-002", fires: true,
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, withPathB(gt, col), "p-m1").Fields["body"] = "Line one\r\nLine two"
		},
		want:    []string{"XPATH-002|inbox|m1||body"},
		verdict: Warn,
		check: func(t *testing.T, res *Result) {
			f := findRule(res, "XPATH-002")[0]
			if f.Expected != "Line one\nLine two" || f.Observed != "Line one\r\nLine two" || f.RawRef != "raw-m1" {
				t.Errorf("XPATH-002 finding %+v", f)
			}
		}},
	{name: "a field the fixture does not set differs between the paths", rule: "XPATH-002", fires: true,
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, withPathB(gt, col), "p-f1").Fields["modifiedAt"] = "2026-12-01T09:00:11Z"
		},
		want:    []string{"XPATH-002|shared|f1||modifiedAt"},
		verdict: Warn},
	{name: "a child's field is absent on one path", rule: "XPATH-002", fires: true,
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			delete(colItem(t, withPathB(gt, col), "p-m1").Children[0].Fields, "contentType")
		},
		want:    []string{"FIELD-001|inbox|m1|att-1|contentType|B", "XPATH-002|inbox|m1|att-1|contentType"},
		verdict: Fail, check: explains("XPATH-002", `child "att-1" of item "m1"`, true)},
	{name: "a field in ignore mode may differ", rule: "XPATH-002",
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			setField(gt, "mail.message", "to", func(f *model.FieldSpec) { f.Mode = model.Ignore })
			colItem(t, withPathB(gt, col), "p-m1").Fields["to"] = `["carol@example.test"]`
		},
		verdict: Pass},
	{name: "a value both paths get wrong in the same way is a ground-truth finding only", rule: "XPATH-002",
		mutate: func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
			colItem(t, withPathB(gt, col), "p-m1").Fields["from"] = "eve@example.test"
			colItem(t, col, "p-m1").Fields["from"] = "eve@example.test"
		},
		want:    []string{"MEAN-001|inbox|m1||from|A", "MEAN-001|inbox|m1||from|B"},
		verdict: Fail},
}

// withPathB makes col a dual-path collection: path B is what a perfect collector returns through
// a second method (recipe "unit-b", method "export"). It returns path B's collection to mutate.
func withPathB(gt *provider.GroundTruth, col *provider.Collection) *provider.Collection {
	b := collectionFor(gt)
	b.Recipe.Name, b.Recipe.Method = "unit-b", "export"
	col.PathB = b
	return b
}

func runCase(t *testing.T, tc ruleCase) *Result {
	t.Helper()
	gt := groundTruth()
	if tc.page > 0 {
		gt = pageGroundTruth(tc.page)
	}
	col := collectionFor(gt)
	if tc.page > 0 {
		col.PageSize = 5
	}
	var opts Options
	if tc.mutate != nil {
		tc.mutate(t, gt, col, &opts)
	}
	return Reconcile(gt, col, opts)
}

func TestRules(t *testing.T) {
	for _, tc := range ruleCases {
		t.Run(tc.rule+"/"+tc.name, func(t *testing.T) {
			res := runCase(t, tc)
			want := append([]string{}, tc.want...)
			sort.Strings(want)
			if got := sigs(res); !reflect.DeepEqual(got, want) {
				for _, f := range res.Findings {
					t.Logf("%s: %s", f.Signature(), f.Explanation)
				}
				t.Fatalf("findings\n got  %q\n want %q", got, want)
			}
			if tc.fires == (len(findRule(res, tc.rule)) == 0) {
				t.Fatalf("rule %s fired=%v, want %v", tc.rule, !tc.fires, tc.fires)
			}
			if res.Verdict != tc.verdict {
				t.Errorf("verdict %s, want %s", res.Verdict, tc.verdict)
			}
			for _, f := range res.Findings {
				r, _ := RuleByID(f.Rule)
				if f.Class != r.Class || f.Severity != r.Severity {
					t.Errorf("%s: class/severity %s/%s, want %s/%s", f.Rule, f.Class, f.Severity, r.Class, r.Severity)
				}
				if f.Explanation == "" {
					t.Errorf("%s: empty explanation", f.Rule)
				}
			}
			if res.Stats.FindingsByRule[tc.rule] != len(findRule(res, tc.rule)) {
				t.Errorf("stats.FindingsByRule[%s] = %d", tc.rule, res.Stats.FindingsByRule[tc.rule])
			}
			if tc.check != nil {
				tc.check(t, res)
			}
		})
	}
}

// Engineering standard: every rule has at least one positive and one negative test.
func TestEveryRuleHasPositiveAndNegativeCases(t *testing.T) {
	pos, neg := map[string]int{}, map[string]int{}
	for _, tc := range ruleCases {
		if _, ok := RuleByID(tc.rule); !ok {
			t.Errorf("case %q names unknown rule %s", tc.name, tc.rule)
		}
		if tc.fires {
			pos[tc.rule]++
		} else {
			neg[tc.rule]++
		}
	}
	for _, r := range Rules() {
		if pos[r.ID] == 0 {
			t.Errorf("rule %s has no positive test", r.ID)
		}
		if neg[r.ID] == 0 {
			t.Errorf("rule %s has no negative test", r.ID)
		}
	}
}

func TestCleanCollectionPasses(t *testing.T) {
	for _, gt := range []*provider.GroundTruth{groundTruth(), pageGroundTruth(10)} {
		res := Reconcile(gt, collectionFor(gt), Options{})
		if res.Verdict != Pass || len(res.Findings) != 0 {
			t.Fatalf("clean collection: %s %v", res.Verdict, sigs(res))
		}
		if res.RuleSet != RuleSetVersion {
			t.Errorf("rule set %q", res.RuleSet)
		}
		if res.Findings == nil {
			t.Error("findings must be an empty list, not null, for stable JSON")
		}
	}
	res := Reconcile(groundTruth(), collectionFor(groundTruth()), Options{})
	want := Stats{ExpectedItems: 8, CollectedItems: 8, MatchedItems: 8, ExpectedChildren: 4, MatchedChildren: 4, FieldsCompared: res.Stats.FieldsCompared, FindingsByRule: map[string]int{}}
	if !reflect.DeepEqual(res.Stats, want) {
		t.Errorf("stats %+v, want %+v", res.Stats, want)
	}
	if res.Stats.FieldsCompared < 30 {
		t.Errorf("fields compared %d: comparisons are being skipped", res.Stats.FieldsCompared)
	}
}

func TestRuleCatalogue(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Rules() {
		if seen[r.ID] {
			t.Errorf("duplicate rule ID %s", r.ID)
		}
		seen[r.ID] = true
		if r.Category == "" || r.Name == "" || r.FiresWhen == "" || r.Class == "" || r.Severity.Rank() == 0 {
			t.Errorf("rule %s incomplete: %+v", r.ID, r)
		}
		got, ok := RuleByID(r.ID)
		if !ok || got != r {
			t.Errorf("RuleByID(%s) = %+v, %v", r.ID, got, ok)
		}
	}
	if _, ok := RuleByID("NOPE-001"); ok {
		t.Error("RuleByID found an unknown rule")
	}
	ids := Rules()
	if len(ids) != len(seen) || len(ids) < 20 {
		t.Errorf("catalogue has %d rules", len(ids))
	}
	// Rules() returns a copy: callers cannot change the catalogue.
	ids[0].Severity = Info
	if r, _ := RuleByID(ids[0].ID); r.Severity == Info {
		t.Error("Rules() exposes the internal slice")
	}
	if Severity("bogus").Rank() != 0 || Critical.Rank() <= Major.Rank() || Major.Rank() <= Minor.Rank() || Minor.Rank() <= Info.Rank() {
		t.Error("severity ranks out of order")
	}
}

func TestUnknownRulePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("adding a finding for an unknown rule must panic")
		}
	}()
	(&engine{}).add(Finding{Rule: "NOPE-001"})
}

func TestVerdictPrecedence(t *testing.T) {
	cases := []struct {
		name  string
		rules []string
		lim   []string // rules reclassified as known limitations
		want  Verdict
	}{
		{"no findings", nil, nil, Pass},
		{"transport only", []string{"XPORT-001"}, nil, Pass},
		{"minor completeness", []string{"COMP-002"}, nil, Warn},
		{"structure", []string{"STRUCT-001"}, nil, Warn},
		{"identity major", []string{"ID-001", "CAPT-001"}, nil, Warn},
		{"cosmetic minor", []string{"TIME-002"}, nil, Warn},
		{"critical completeness", []string{"COMP-001"}, nil, Fail},
		{"major meaning", []string{"TIME-001"}, nil, Fail},
		{"fail beats warn", []string{"STRUCT-001", "MEAN-001", "COMP-002"}, nil, Fail},
		{"fail with transport is inconclusive", []string{"COMP-004", "XPORT-001"}, nil, Inconclusive},
		{"meaning fail with transport is inconclusive", []string{"MEAN-001", "XPORT-001"}, nil, Inconclusive},
		{"warn with transport stays warn", []string{"ORDER-001", "XPORT-001"}, nil, Warn},
		{"known limitation does not fail", []string{"COMP-001"}, []string{"COMP-001"}, Pass},
		{"known limitation plus real failure", []string{"COMP-001", "MEAN-003"}, []string{"COMP-001"}, Fail},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := &engine{rs: CurrentRuleSet(), gt: &provider.GroundTruth{Provider: "sim"}}
			for _, r := range tc.rules {
				e.add(Finding{Rule: r, Key: "k-" + strings.ToLower(r)})
			}
			for _, r := range tc.lim {
				e.opts.Limitations = append(e.opts.Limitations, Limitation{ID: "KL-" + r, Provider: "sim", Rule: r, Reason: "documented", Source: "https://example.test/doc"})
			}
			res := e.result()
			if res.Verdict != tc.want {
				t.Errorf("verdict %s, want %s", res.Verdict, tc.want)
			}
			if len(res.Findings) != len(tc.rules) {
				t.Errorf("%d findings, want %d", len(res.Findings), len(tc.rules))
			}
		})
	}
}

func TestKnownLimitations(t *testing.T) {
	trunc := func(t *testing.T, gt *provider.GroundTruth, col *provider.Collection, _ *Options) {
		colItem(t, col, "p-m1").Fields["sentAt"] = "2026-03-29T00:59:59Z" // TIME-002 on mail.message sentAt
		drop(col, "p-c1")                                                 // COMP-001 on chat.message c1
	}
	lim := Limitation{ID: "KL-SIM-001", Provider: "sim", Rule: "TIME-002", Kind: "mail.message", Field: "sentAt",
		Reason: "seconds precision", Source: "https://example.test/docs/limits"}
	cases := []struct {
		name    string
		lims    []Limitation
		applied map[string]string // rule → limitation ID expected on that finding ("" = not applied)
		verdict Verdict
	}{
		{"no registry", nil, map[string]string{"TIME-002": "", "COMP-001": ""}, Fail},
		{"matching limitation", []Limitation{lim}, map[string]string{"TIME-002": "KL-SIM-001", "COMP-001": ""}, Fail},
		{"other provider", []Limitation{func() Limitation { l := lim; l.Provider = "m365"; return l }()}, map[string]string{"TIME-002": ""}, Fail},
		{"other field", []Limitation{func() Limitation { l := lim; l.Field = "receivedAt"; return l }()}, map[string]string{"TIME-002": ""}, Fail},
		{"other kind", []Limitation{func() Limitation { l := lim; l.Kind = "chat.message"; return l }()}, map[string]string{"TIME-002": ""}, Fail},
		{"any kind and field", []Limitation{{ID: "KL-ANY", Provider: "sim", Rule: "TIME-002", Reason: "r", Source: "s"}}, map[string]string{"TIME-002": "KL-ANY"}, Fail},
		{"both covered", []Limitation{lim, {ID: "KL-SIM-002", Provider: "sim", Rule: "COMP-001", Kind: "chat.message", Reason: "r", Source: "s"}},
			map[string]string{"TIME-002": "KL-SIM-001", "COMP-001": "KL-SIM-002"}, Pass},
		{"first matching limitation wins", []Limitation{lim, func() Limitation { l := lim; l.ID = "KL-SIM-dup"; return l }()},
			map[string]string{"TIME-002": "KL-SIM-001"}, Fail},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gt := groundTruth()
			col := collectionFor(gt)
			trunc(t, gt, col, nil)
			res := Reconcile(gt, col, Options{Limitations: tc.lims})
			if len(res.Findings) != 2 {
				t.Fatalf("limitations must never drop findings: got %v", sigs(res))
			}
			for rule, id := range tc.applied {
				f := findRule(res, rule)[0]
				if f.Limitation != id {
					t.Errorf("%s limitation %q, want %q", rule, f.Limitation, id)
				}
				r, _ := RuleByID(rule)
				wantClass, wantSev := r.Class, r.Severity
				if id != "" {
					wantClass, wantSev = Expected, Info
					if len(f.Annotations) != 1 || !strings.HasPrefix(f.Annotations[0], "known-limitation: ") || !strings.Contains(f.Annotations[0], "(") {
						t.Errorf("%s annotations %v", rule, f.Annotations)
					}
				}
				if f.Class != wantClass || f.Severity != wantSev {
					t.Errorf("%s class/severity %s/%s, want %s/%s", rule, f.Class, f.Severity, wantClass, wantSev)
				}
			}
			if res.Verdict != tc.verdict {
				t.Errorf("verdict %s, want %s", res.Verdict, tc.verdict)
			}
		})
	}
}

// messy builds a scenario where many rules fire in several containers at once.
func messy(t *testing.T) (*provider.GroundTruth, *provider.Collection, Options) {
	gt := groundTruth()
	col := collectionFor(gt)
	drop(col, "p-m2")
	colItem(t, col, "p-c2").Edited = false
	colItem(t, col, "p-c3").Children = nil
	colItem(t, col, "p-m1").Fields["sentAt"] = "2026-03-29T03:59:59.25Z"
	colItem(t, col, "p-m1").Children[0].Fields["sha256"] = shaTXT
	colItem(t, col, "p-c1").Position, colItem(t, col, "p-c2").Position = 1, 0
	col.Items = append(col.Items,
		model.Item{Kind: "chat.message", Container: "general", ProviderID: "p-x1", Position: 9},
		model.Item{Kind: "chat.message", Container: "general", ProviderID: "p-x2", Position: 10})
	col.Telemetry.ReportedTotals = map[string]int{"shared": 4, "inbox": 9, "general": 1}
	col.Telemetry.Throttled = 1
	opts := Options{BaselineSchema: []string{"$.b:string", "$.a:string"}, CurrentSchema: []string{"$.c:string", "$.a:number"}}
	return gt, col, opts
}

func TestDeterministicOutput(t *testing.T) {
	encode := func(r *Result) string {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	gt, col, opts := messy(t)
	gtBefore, colBefore := encodeAny(t, gt), encodeAny(t, col)
	first := encode(Reconcile(gt, col, opts))
	if encodeAny(t, gt) != gtBefore || encodeAny(t, col) != colBefore {
		t.Fatal("Reconcile mutated its inputs")
	}
	for i := 0; i < 20; i++ {
		gt2, col2, opts2 := messy(t)
		if got := encode(Reconcile(gt2, col2, opts2)); got != first {
			t.Fatalf("run %d differs:\n%s\n%s", i, got, first)
		}
		if got := encode(Reconcile(gt, col, opts)); got != first {
			t.Fatalf("re-run %d on the same input differs", i)
		}
	}
	res := Reconcile(gt, col, opts)
	if res.Verdict != Inconclusive {
		t.Errorf("verdict %s", res.Verdict)
	}
	for i := 1; i < len(res.Findings); i++ {
		a, b := res.Findings[i-1], res.Findings[i]
		if a.Severity.Rank() < b.Severity.Rank() || (a.Severity == b.Severity && a.Signature() > b.Signature()) {
			t.Errorf("findings not ordered at %d: %s before %s", i, a.Signature(), b.Signature())
		}
	}
	if len(res.Findings) < 12 {
		t.Errorf("messy scenario produced only %d findings", len(res.Findings))
	}
}

func encodeAny(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestClipLongValues(t *testing.T) {
	long := strings.Repeat("x", 600)
	gt := groundTruth()
	col := collectionFor(gt)
	gtItem(t, gt, "m1").Fields["from"] = long
	colItem(t, col, "p-m1").Fields["from"] = long + "y"
	res := Reconcile(gt, col, Options{})
	f := findRule(res, "MEAN-001")[0]
	if len(f.Expected) > 540 || !strings.HasSuffix(f.Expected, "…(+88 bytes)") || !strings.HasSuffix(f.Observed, "…(+89 bytes)") {
		t.Errorf("clip: %q / %q", f.Expected[500:], f.Observed[500:])
	}
	if clip("short") != "short" {
		t.Error("short values must not be clipped")
	}
}

func TestFindingSignature(t *testing.T) {
	f := Finding{Rule: "COMP-004", Container: "general", Key: "c3", ChildKey: "r-thumbs", Field: "", Observed: "ignored", ProviderID: "ignored"}
	if got := f.Signature(); got != "COMP-004|general|c3|r-thumbs|" {
		t.Errorf("signature %q", got)
	}
}

func TestFingerprint(t *testing.T) {
	store := capture.NewMemory()
	put := func(s string) string {
		d, err := store.Put([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	page := put(`{"items":[{"id":"a","fields":{"subject":"x"},"n":1,"ok":true,"z":null}],"nextCursor":"o1"}`)
	page2 := put(`{"items":[],"total":0}`)
	blob := put("q,rev\n1,100\n")
	throttled := put(`{"error":"slow down","retryAfter":3}`)
	col := &provider.Collection{Telemetry: provider.Telemetry{Requests: []provider.RequestRecord{
		{Status: 429, CaptureRef: throttled},
		{Status: 200, CaptureRef: page},
		{Status: 200, CaptureRef: page}, // same capture twice
		{Status: 200, CaptureRef: blob}, // not JSON
		{Status: 200},                   // nothing captured
		{Status: 200, CaptureRef: page2},
	}}}
	got, err := Fingerprint(col, store)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"$.items:array", "$.items[].fields.subject:string", "$.items[].fields:object", "$.items[].id:string",
		"$.items[].n:number", "$.items[].ok:bool", "$.items[].z:null", "$.items[]:object", "$.nextCursor:string",
		"$.total:number", "$:object",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("fingerprint\n got  %q\n want %q", got, want)
	}

	col.Telemetry.Requests = append(col.Telemetry.Requests, provider.RequestRecord{Status: 200, CaptureRef: strings.Repeat("0", 64)})
	if _, err := Fingerprint(col, store); err == nil {
		t.Error("missing capture must be an error")
	}
}

// Container-level findings (no item key) take the container's kind, so a kind-scoped known
// limitation can cover them; a limitation for another kind still does not.
func TestKindScopedLimitationOnContainerFinding(t *testing.T) {
	for _, tc := range []struct {
		name, limKind, want string
	}{
		{"container kind matches", "mail.folder", "KL-COUNT"},
		{"item kind does not match a container finding", "mail.message", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gt := groundTruth()
			gt.ContainerKinds = map[string]string{"inbox": "mail.folder", "general": "chat.channel", "shared": "file.library"}
			col := collectionFor(gt)
			col.Telemetry.ReportedTotals = map[string]int{"inbox": 99}
			lim := Limitation{ID: "KL-COUNT", Provider: "sim", Rule: "COMP-006", Kind: tc.limKind, Reason: "folder totals count every item type", Source: "s"}
			res := Reconcile(gt, col, Options{Limitations: []Limitation{lim}})
			fs := findRule(res, "COMP-006")
			if len(fs) != 1 {
				t.Fatalf("COMP-006 findings = %v", sigs(res))
			}
			if fs[0].Limitation != tc.want {
				t.Fatalf("limitation %q, want %q", fs[0].Limitation, tc.want)
			}
		})
	}
	// Without container kinds (older ground truth) a kind-scoped limitation never matches.
	gt := groundTruth()
	col := collectionFor(gt)
	col.Telemetry.ReportedTotals = map[string]int{"inbox": 99}
	res := Reconcile(gt, col, Options{Limitations: []Limitation{{ID: "KL", Provider: "sim", Rule: "COMP-006", Kind: "mail.folder", Reason: "r", Source: "s"}}})
	if f := findRule(res, "COMP-006"); len(f) != 1 || f[0].Limitation != "" {
		t.Fatalf("limitation applied without container kinds: %+v", f)
	}
}

// setListOrder declares the listing order of mail.message in gt's catalogue (a copy: gt.Cat may be
// shared between tests).
func setListOrder(gt *provider.GroundTruth, lo model.ListOrder) {
	cat := model.Catalogue{}
	for k, v := range gt.Cat {
		cat[k] = v
	}
	spec := cat["mail.message"]
	spec.ListOrder = lo
	cat["mail.message"] = spec
	gt.Cat = cat
}
