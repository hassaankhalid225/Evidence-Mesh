package reconcile

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// readBackFor returns what a provider reads back when every seeded item is present as planted.
func readBackFor(gt *provider.GroundTruth) *provider.SeedReadBack {
	pid := map[string]string{}
	for _, it := range gt.Items {
		pid[it.Key] = it.ProviderID
	}
	rb := &provider.SeedReadBack{Method: "GET /api/items/{id}", Items: []provider.SeedRead{},
		Compared: []string{provider.SeedFieldContainer, provider.SeedFieldDeleted, provider.SeedFieldKind, provider.SeedFieldParent}}
	for _, it := range gt.Items {
		r := provider.SeedRead{Key: it.Key, ProviderID: it.ProviderID, Status: 200, Found: true, Kind: it.Kind,
			ContainerID: gt.ContainerIDs[it.Container], Deleted: it.Deleted, CaptureRef: "cap-" + it.Key}
		if it.Parent != "" {
			r.ParentID = pid[it.Parent]
		}
		rb.Items = append(rb.Items, r)
	}
	return rb
}

func readOf(rb *provider.SeedReadBack, key string) *provider.SeedRead {
	for i := range rb.Items {
		if rb.Items[i].Key == key {
			return &rb.Items[i]
		}
	}
	panic("no read for " + key)
}

func issueKeysOf(xs []SeedIssue) []string {
	out := []string{}
	for _, x := range xs {
		out = append(out, x.Key+"/"+x.Field)
	}
	return out
}

func TestCheckSeedComplete(t *testing.T) {
	gt := groundTruth()
	c := CheckSeed(gt, readBackFor(gt), nil)
	if !c.Complete() || c.Items != len(gt.Items) || c.Verified != len(gt.Items) {
		t.Fatalf("complete read-back: %+v", c)
	}
	if len(c.IncompleteKeys()) != 0 {
		t.Errorf("incomplete keys %v", c.IncompleteKeys())
	}
}

func TestCheckSeedIncomplete(t *testing.T) {
	cases := []struct {
		name       string
		mutate     func(*provider.GroundTruth, *provider.SeedReadBack)
		nilRB      bool
		missing    []string
		mismatched []string
	}{
		{name: "item not found (404)", mutate: func(_ *provider.GroundTruth, rb *provider.SeedReadBack) {
			r := readOf(rb, "c3")
			*r = provider.SeedRead{Key: "c3", ProviderID: r.ProviderID, Status: 404, CaptureRef: "cap-404"}
		}, missing: []string{"c3/"}},
		{name: "server error after retries", mutate: func(_ *provider.GroundTruth, rb *provider.SeedReadBack) {
			r := readOf(rb, "m1")
			*r = provider.SeedRead{Key: "m1", ProviderID: r.ProviderID, Status: 503}
		}, missing: []string{"m1/"}},
		{name: "read not recorded for an item", mutate: func(_ *provider.GroundTruth, rb *provider.SeedReadBack) {
			rb.Items = rb.Items[1:] // the first item by key: c1
		}, missing: []string{"c1/"}},
		{name: "read of a different provider ID", mutate: func(_ *provider.GroundTruth, rb *provider.SeedReadBack) {
			readOf(rb, "f1").ProviderID = "p-other"
		}, missing: []string{"f1/"}},
		{name: "no provider ID recorded at seed time", mutate: func(gt *provider.GroundTruth, rb *provider.SeedReadBack) {
			for i := range gt.Items {
				if gt.Items[i].Key == "m2" {
					gt.Items[i].ProviderID = ""
				}
			}
			readOf(rb, "m2").ProviderID = ""
		}, missing: []string{"m2/"}},
		{name: "pre-registered but no read-back", nilRB: true,
			missing: []string{"c1/", "c2/", "c3/", "c4/", "c5/", "f1/", "m1/", "m2/"}},
		{name: "wrong container", mutate: func(_ *provider.GroundTruth, rb *provider.SeedReadBack) {
			readOf(rb, "c2").ContainerID = "cid-inbox"
		}, mismatched: []string{"c2/container"}},
		{name: "deletion state differs", mutate: func(_ *provider.GroundTruth, rb *provider.SeedReadBack) {
			readOf(rb, "c5").Deleted = false
			readOf(rb, "c1").Deleted = true
		}, mismatched: []string{"c1/deleted", "c5/deleted"}},
		{name: "kind differs", mutate: func(_ *provider.GroundTruth, rb *provider.SeedReadBack) {
			readOf(rb, "m1").Kind = "chat.message"
		}, mismatched: []string{"m1/kind"}},
		{name: "reply detached from its parent", mutate: func(_ *provider.GroundTruth, rb *provider.SeedReadBack) {
			readOf(rb, "c4").ParentID = ""
		}, mismatched: []string{"c4/parent"}},
		{name: "two fields of one item, sorted by field", mutate: func(_ *provider.GroundTruth, rb *provider.SeedReadBack) {
			r := readOf(rb, "c4")
			r.Kind, r.ContainerID = "mail.message", "cid-inbox"
		}, mismatched: []string{"c4/container", "c4/kind"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gt := groundTruth()
			rb := readBackFor(gt)
			if tc.mutate != nil {
				tc.mutate(gt, rb)
			}
			if tc.nilRB {
				rb = nil
			}
			c := CheckSeed(gt, rb, nil)
			if c.Complete() {
				t.Fatal("check is complete")
			}
			if got, want := issueKeysOf(c.Missing), append([]string{}, tc.missing...); !reflect.DeepEqual(got, want) {
				t.Errorf("missing %v, want %v", got, want)
			}
			if got, want := issueKeysOf(c.Mismatched), append([]string{}, tc.mismatched...); !reflect.DeepEqual(got, want) {
				t.Errorf("mismatched %v, want %v", got, want)
			}
			for _, x := range append(append([]SeedIssue{}, c.Missing...), c.Mismatched...) {
				if x.Explanation == "" {
					t.Errorf("%s: no explanation", x.Key)
				}
			}
			bad := map[string]bool{}
			for _, k := range c.IncompleteKeys() {
				bad[k] = true
			}
			if c.Verified != c.Items-len(bad) {
				t.Errorf("verified %d of %d with %d incomplete items", c.Verified, c.Items, len(bad))
			}
		})
	}
}

// A read path compares only the identity fields it declares; content is reconciliation's job.
func TestCheckSeedComparesOnlyDeclaredFields(t *testing.T) {
	gt := groundTruth()
	rb := readBackFor(gt)
	rb.Compared = []string{provider.SeedFieldKind}
	readOf(rb, "c2").ContainerID = "cid-inbox" // not compared
	readOf(rb, "c5").Deleted = false           // not compared
	if c := CheckSeed(gt, rb, nil); !c.Complete() {
		t.Fatalf("undeclared fields compared: %+v", c.Mismatched)
	}
	readOf(rb, "c2").Kind = "mail.message"
	if c := CheckSeed(gt, rb, nil); c.Complete() || len(c.Mismatched) != 1 {
		t.Fatalf("declared field not compared: %+v", c.Mismatched)
	}
}

// SEED_INCOMPLETE takes precedence over every other verdict; a complete check changes nothing.
func TestSeedVerdict(t *testing.T) {
	cases := []struct {
		name  string
		rules []string
		lose  bool
		want  Verdict
	}{
		{"complete, no findings", nil, false, Pass},
		{"complete, fail", []string{"COMP-001"}, false, Fail},
		{"complete, inconclusive", []string{"COMP-001", "XPORT-001"}, false, Inconclusive},
		{"incomplete, no findings", nil, true, SeedIncomplete},
		{"incomplete beats fail", []string{"COMP-001"}, true, SeedIncomplete},
		{"incomplete beats inconclusive", []string{"COMP-001", "XPORT-001"}, true, SeedIncomplete},
		{"incomplete beats warn", []string{"STRUCT-001"}, true, SeedIncomplete},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gt := groundTruth()
			col := &provider.Collection{SeedReadBack: readBackFor(gt)}
			if tc.lose {
				readOf(col.SeedReadBack, "m1").Found = false
			}
			e := &engine{rs: CurrentRuleSet(), gt: gt, col: col}
			for _, r := range tc.rules {
				e.add(Finding{Rule: r, Key: "k"})
			}
			res := e.result()
			if res.Verdict != tc.want {
				t.Errorf("verdict %s, want %s", res.Verdict, tc.want)
			}
			if res.SeedCheck == nil || len(res.Findings) != len(tc.rules) {
				t.Errorf("seed check %v, %d findings (findings are never dropped)", res.SeedCheck, len(res.Findings))
			}
		})
	}
}

func TestSeedVerificationThroughReconcile(t *testing.T) {
	gt := groundTruth()
	col := collectionFor(gt)
	if res := Reconcile(gt, col, Options{}); res.SeedCheck != nil || res.Verdict != Pass {
		t.Fatalf("no read-back, not pre-registered: seed check %v, verdict %s", res.SeedCheck, res.Verdict)
	}
	if res := Reconcile(gt, col, Options{SeedVerification: true}); res.Verdict != SeedIncomplete || len(res.SeedCheck.Missing) != len(gt.Items) {
		t.Fatalf("pre-registered without read-back: verdict %s", res.Verdict)
	}
	col.SeedReadBack = readBackFor(gt)
	if res := Reconcile(gt, col, Options{SeedVerification: true}); res.Verdict != Pass || !res.SeedCheck.Complete() {
		t.Fatalf("complete read-back: verdict %s, %+v", res.Verdict, res.SeedCheck)
	}
	// One seeded item lost from the tenant: gone from the read-back and from the collection.
	readOf(col.SeedReadBack, "m1").Found = false
	readOf(col.SeedReadBack, "m1").Status = 404
	drop(col, gtItem(t, gt, "m1").ProviderID)
	res := Reconcile(gt, col, Options{SeedVerification: true})
	if res.Verdict != SeedIncomplete {
		t.Fatalf("verdict %s, want SEED_INCOMPLETE", res.Verdict)
	}
	if got := res.SeedCheck.IncompleteKeys(); !reflect.DeepEqual(got, []string{"m1"}) {
		t.Errorf("incomplete keys %v, want [m1]", got)
	}
	if len(findRule(res, "COMP-001")) == 0 {
		t.Error("COMP-001 for the lost item was dropped; findings must stay in the result")
	}
}

// The seed check and the result hash do not depend on the order of the read-back.
func TestSeedCheckDeterministic(t *testing.T) {
	gt := groundTruth()
	hash := func(rb *provider.SeedReadBack) string {
		col := collectionFor(gt)
		col.SeedReadBack = rb
		b, err := canon.Marshal(Reconcile(gt, col, Options{SeedVerification: true}))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	rb := readBackFor(gt)
	readOf(rb, "c4").ParentID = ""
	readOf(rb, "m2").Found = false
	first := hash(rb)
	var shuffled provider.SeedReadBack
	b, _ := json.Marshal(rb)
	_ = json.Unmarshal(b, &shuffled)
	for i, j := 0, len(shuffled.Items)-1; i < j; i, j = i+1, j-1 {
		shuffled.Items[i], shuffled.Items[j] = shuffled.Items[j], shuffled.Items[i]
	}
	shuffled.Compared = []string{provider.SeedFieldParent, provider.SeedFieldKind, provider.SeedFieldDeleted, provider.SeedFieldContainer}
	if hash(&shuffled) != first || hash(rb) != first {
		t.Error("the result depends on read-back order")
	}
}

func TestVerdictConclusive(t *testing.T) {
	for _, v := range Verdicts {
		want := v == Pass || v == Warn || v == Fail
		if v.Conclusive() != want {
			t.Errorf("%s.Conclusive() = %v", v, !want)
		}
	}
}
