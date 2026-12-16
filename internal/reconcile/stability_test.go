package reconcile

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

var testSettle = provider.SeedSettle{WindowMillis: 2000, FirstBackoffMillis: 100, MaxBackoffMillis: 500, Source: "test"}

var settleStart = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

// settled returns rb with a settle record that follows testSettle.
func settled(rb *provider.SeedReadBack, rounds int) *provider.SeedReadBack {
	rb.Settle = &provider.SeedSettleRecord{Window: testSettle, StartedAt: settleStart.Format(time.RFC3339Nano),
		Deadline: settleStart.Add(2 * time.Second).Format(time.RFC3339Nano), Rounds: rounds}
	return rb
}

func explanations(xs []SeedIssue) string {
	var b strings.Builder
	for _, x := range xs {
		b.WriteString(x.Key + ": " + x.Explanation + "\n")
	}
	return b.String()
}

// Positive: a read-back that followed the pre-registered window, including an item read back
// only in a later round that started by the deadline, is complete.
func TestCheckSeedSettleFollowed(t *testing.T) {
	gt := groundTruth()
	rb := settled(readBackFor(gt), 3)
	r := readOf(rb, "m1")
	r.Round, r.ReadAt = 3, settleStart.Add(2*time.Second).Format(time.RFC3339Nano) // exactly at the deadline
	c := CheckSeed(gt, rb, &testSettle)
	if !c.Complete() || c.Verified != len(gt.Items) {
		t.Fatalf("settled read-back not complete:\n%s", explanations(append(c.Missing, c.Mismatched...)))
	}
}

// Negative cases: anything that does not show the pre-registered window was followed proves
// nothing; a read made in a round after the deadline does not count.
func TestCheckSeedSettleNegative(t *testing.T) {
	other := testSettle
	other.WindowMillis = 60000
	cases := []struct {
		name   string
		settle *provider.SeedSettle
		edit   func(rb *provider.SeedReadBack)
		keys   []string // incomplete keys; nil = all
		text   string
	}{
		{"plan window, no record", &testSettle, func(rb *provider.SeedReadBack) { rb.Settle = nil }, nil, "does not record following the settle window"},
		{"record, no plan window", nil, func(*provider.SeedReadBack) {}, nil, "does not record following the settle window"},
		{"different window", &other, func(*provider.SeedReadBack) {}, nil, "does not record following the settle window"},
		{"deadline moved", &testSettle, func(rb *provider.SeedReadBack) {
			rb.Settle.Deadline = settleStart.Add(time.Hour).Format(time.RFC3339Nano)
		}, nil, "does not record following the settle window"},
		{"no rounds", &testSettle, func(rb *provider.SeedReadBack) { rb.Settle.Rounds = 0 }, nil, "does not record following the settle window"},
		{"bad start", &testSettle, func(rb *provider.SeedReadBack) { rb.Settle.StartedAt = "yesterday" }, nil, "does not record following the settle window"},
		{"round after deadline", &testSettle, func(rb *provider.SeedReadBack) {
			r := readOf(rb, "m1")
			r.Round, r.ReadAt = 4, settleStart.Add(2*time.Second+time.Nanosecond).Format(time.RFC3339Nano)
		}, []string{"m1"}, "re-read round that the pre-registered settle window does not cover"},
		{"round without time", &testSettle, func(rb *provider.SeedReadBack) { readOf(rb, "m1").Round = 2 }, []string{"m1"}, "does not cover"},
		{"still absent at the end of the window", &testSettle, func(rb *provider.SeedReadBack) {
			r := readOf(rb, "m1")
			r.Found, r.Status, r.Round, r.ReadAt = false, 404, 5, settleStart.Add(time.Second).Format(time.RFC3339Nano)
		}, []string{"m1"}, "within the pre-registered settle window (HTTP 404)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gt := groundTruth()
			rb := settled(readBackFor(gt), 5)
			tc.edit(rb)
			c := CheckSeed(gt, rb, tc.settle)
			want := tc.keys
			if want == nil {
				for _, it := range gt.Items {
					want = append(want, it.Key)
				}
				want = sortedKeys(toSet(want))
			}
			if got := c.IncompleteKeys(); !reflect.DeepEqual(got, want) {
				t.Fatalf("incomplete %v, want %v", got, want)
			}
			if !strings.Contains(explanations(c.Missing), tc.text) {
				t.Errorf("explanations lack %q:\n%s", tc.text, explanations(c.Missing))
			}
			col := collectionFor(gt)
			col.SeedReadBack = rb
			if v := Reconcile(gt, col, Options{SeedVerification: true, SeedSettle: tc.settle}).Verdict; v != SeedIncomplete {
				t.Errorf("verdict %s, want SEED_INCOMPLETE", v)
			}
		})
	}
}

// Positive (FR-SEED-05): the items the collection missed still read back as planted after
// collection, so the COMP-001 findings stand and the verdict stays FAIL.
func TestStabilityPresentKeepsFail(t *testing.T) {
	gt := groundTruth()
	col := collectionFor(gt)
	col.SeedReadBack = readBackFor(gt)
	drop(col, gtItem(t, gt, "m1").ProviderID)
	drop(col, gtItem(t, gt, "c4").ProviderID)
	res := Reconcile(gt, col, Options{SeedVerification: true, StabilityReRead: true})
	if res.Verdict != SeedIncomplete || res.StabilityCheck == nil || len(res.StabilityCheck.Missing) != 2 {
		t.Fatalf("pre-registered re-read not recorded: verdict %s, %+v", res.Verdict, res.StabilityCheck)
	}
	if !strings.Contains(explanations(res.StabilityCheck.Missing), "no re-read was recorded") {
		t.Errorf("explanations: %s", explanations(res.StabilityCheck.Missing))
	}
	col.StabilityReadBack = reRead(gt, "c4", "m1")
	res = Reconcile(gt, col, Options{SeedVerification: true, StabilityReRead: true})
	st := res.StabilityCheck
	if res.Verdict != Fail || !st.Complete() || st.Items != 2 || st.Verified != 2 || st.Label != "" {
		t.Fatalf("verdict %s, stability %+v", res.Verdict, st)
	}
	if !reflect.DeepEqual(st.Keys, []string{"c4", "m1"}) || !reflect.DeepEqual(st.VerifiedKeys(), []string{"c4", "m1"}) {
		t.Errorf("keys %v verified %v", st.Keys, st.VerifiedKeys())
	}
}

// Negative (FR-SEED-05): an item the collection missed that is also absent (or changed) on the
// direct re-read is tenant-instability-suspected; the run is SEED_INCOMPLETE, never FAIL.
func TestStabilityAbsentIsTenantInstability(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(r *provider.SeedRead)
		text string
	}{
		{"absent", func(r *provider.SeedRead) { r.Found, r.Status = false, 404 }, "after collection either (HTTP 404): tenant-instability-suspected"},
		{"deleted since", func(r *provider.SeedRead) { r.Deleted = true }, "different deleted than the ground truth records: tenant-instability-suspected"},
		{"not covered", func(r *provider.SeedRead) { r.ProviderID = "other" }, "does not cover"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gt := groundTruth()
			col := collectionFor(gt)
			col.SeedReadBack = readBackFor(gt)
			drop(col, gtItem(t, gt, "m1").ProviderID)
			drop(col, gtItem(t, gt, "c4").ProviderID)
			col.StabilityReadBack = reRead(gt, "c4", "m1")
			tc.edit(readOf(col.StabilityReadBack, "m1"))
			res := Reconcile(gt, col, Options{SeedVerification: true, StabilityReRead: true})
			st := res.StabilityCheck
			if res.Verdict != SeedIncomplete || st.Complete() || st.Label != TenantInstabilitySuspected {
				t.Fatalf("verdict %s, stability %+v", res.Verdict, st)
			}
			if !reflect.DeepEqual(st.IncompleteKeys(), []string{"m1"}) || !reflect.DeepEqual(st.VerifiedKeys(), []string{"c4"}) {
				t.Errorf("incomplete %v verified %v", st.IncompleteKeys(), st.VerifiedKeys())
			}
			if !strings.Contains(explanations(append(st.Missing, st.Mismatched...)), tc.text) {
				t.Errorf("explanations lack %q: %s", tc.text, explanations(append(st.Missing, st.Mismatched...)))
			}
			if !res.SeedCheck.Complete() {
				t.Error("the pre-collection seed check must stay complete")
			}
			if len(findRule(res, "COMP-001")) != 2 {
				t.Error("COMP-001 findings must stay in the result")
			}
		})
	}
}

// The re-read set is exactly the COMP-001 keys that are not documented limitations; with none,
// no stability check is recorded. A recorded re-read is checked even when not pre-registered.
func TestStabilityKeys(t *testing.T) {
	fs := []Finding{
		{Rule: "COMP-001", Key: "b", Class: Completeness},
		{Rule: "COMP-001", Key: "a", Class: Completeness},
		{Rule: "COMP-001", Key: "a", Class: Completeness},
		{Rule: "COMP-001", Key: "x", Class: Expected},
		{Rule: "COMP-004", Key: "c", Class: Completeness},
		{Rule: "MEAN-001", Key: "d", Class: Meaning},
	}
	if got := StabilityKeys(fs); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("keys %v", got)
	}
	gt := groundTruth()
	col := collectionFor(gt)
	if res := Reconcile(gt, col, Options{StabilityReRead: true}); res.StabilityCheck != nil || res.Verdict != Pass {
		t.Errorf("no COMP-001: stability %+v, verdict %s", res.StabilityCheck, res.Verdict)
	}
	drop(col, gtItem(t, gt, "m1").ProviderID)
	col.StabilityReadBack = reRead(gt, "m1")
	readOf(col.StabilityReadBack, "m1").Found = false
	if res := Reconcile(gt, col, Options{}); res.Verdict != SeedIncomplete || res.StabilityCheck.Complete() {
		t.Errorf("recorded re-read not checked: verdict %s", res.Verdict)
	}
	// A limitation covering COMP-001 takes the item out of the re-read set.
	lim := Limitation{ID: "L1", Provider: gt.Provider, Rule: "COMP-001", Reason: "documented", Source: "https://example.test"}
	if res := Reconcile(gt, collectionWithout(t, gt, "m1"), Options{StabilityReRead: true, Limitations: []Limitation{lim}}); res.StabilityCheck != nil {
		t.Errorf("limitation-covered COMP-001 re-read: %+v", res.StabilityCheck)
	}
}

func collectionWithout(t *testing.T, gt *provider.GroundTruth, key string) *provider.Collection {
	col := collectionFor(gt)
	drop(col, gtItem(t, gt, key).ProviderID)
	return col
}

// The stability check resolves a re-read item's parent through the whole ground truth, and the
// result is the same whatever order the re-read lists its items in.
func TestStabilityDeterministic(t *testing.T) {
	gt := groundTruth()
	run := func(reverse bool) string {
		col := collectionFor(gt)
		col.SeedReadBack = readBackFor(gt)
		drop(col, gtItem(t, gt, "c4").ProviderID)
		drop(col, gtItem(t, gt, "m2").ProviderID)
		col.StabilityReadBack = reRead(gt, "c4", "m2")
		readOf(col.StabilityReadBack, "m2").Found = false
		if reverse {
			it := col.StabilityReadBack.Items
			for i, j := 0, len(it)-1; i < j; i, j = i+1, j-1 {
				it[i], it[j] = it[j], it[i]
			}
		}
		res := Reconcile(gt, col, Options{SeedVerification: true, StabilityReRead: true})
		if !reflect.DeepEqual(res.StabilityCheck.VerifiedKeys(), []string{"c4"}) {
			t.Fatalf("c4 (a reply) not verified: %s", explanations(append(res.StabilityCheck.Missing, res.StabilityCheck.Mismatched...)))
		}
		b, err := canon.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if run(false) != run(true) {
		t.Error("the result depends on re-read order")
	}
}

// reRead returns what the provider reads back for the given keys when they are present as
// planted (the campaign's stability re-read of the items the collection missed).
func reRead(gt *provider.GroundTruth, keys ...string) *provider.SeedReadBack {
	want := toSet(keys)
	rb := readBackFor(gt)
	var items []provider.SeedRead
	for _, r := range rb.Items {
		if want[r.Key] {
			items = append(items, r)
		}
	}
	rb.Items = items
	return rb
}
