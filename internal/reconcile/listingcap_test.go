package reconcile

import (
	"reflect"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
)

// Documented listing caps (rule set rs-1.4.0, PRD FR-ENG-04): a plan limitation with
// beyondListingPosition covers the COMP-001 finding of an item the cap documents as not returned,
// and nothing else.

// capLim is a listing cap of n mail messages per container listing.
func capLim(n int) Limitation {
	return Limitation{ID: "sim-mail-cap", Provider: "sim", Rule: "COMP-001", Kind: "mail.message",
		Reason: "one listing returns at most n messages", Source: "https://example.test/doc", AccessDate: "2026-12-15",
		BeyondListingPosition: n}
}

func ruleSet(t *testing.T, id string) RuleSet {
	t.Helper()
	rs, err := LookupRuleSet(id)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// capCase reconciles pageGroundTruth(n) with the given messages not returned, under rs, with lims.
func capCase(t *testing.T, rs RuleSet, n int, order model.ListOrder, lims []Limitation, missing ...string) *Result {
	t.Helper()
	gt := pageGroundTruth(n)
	if order != "" {
		setListOrder(gt, order)
	}
	col := collectionFor(gt)
	for _, k := range missing {
		drop(col, "p-"+k)
	}
	return ReconcileUnder(rs, gt, col, Options{Limitations: lims})
}

func classes(res *Result) map[string]Class {
	out := map[string]Class{}
	for _, f := range res.Findings {
		if f.Rule == "COMP-001" {
			out[f.Key] = f.Class
		}
	}
	return out
}

func TestListingCapCoversOnlyItemsBeyondTheCap(t *testing.T) {
	rs := ruleSet(t, "rs-1.4.0")
	lims := []Limitation{capLim(25)}
	cases := []struct {
		name    string
		order   model.ListOrder
		missing []string
		want    map[string]Class
		verdict Verdict
	}{
		// Positive: 26 messages, the newest (position 25, the 26th) is not returned: as documented.
		{"item after the cap", "", []string{"pe-25"}, map[string]Class{"pe-25": Expected}, Pass},
		// Negative: an item before the cap is never covered, even when the count is the cap.
		{"item before the cap", "", []string{"pe-03"}, map[string]Class{"pe-03": Completeness}, Fail},
		{"one before, one after", "", []string{"pe-03", "pe-25"}, map[string]Class{"pe-03": Completeness, "pe-25": Expected}, Fail},
		// Newest first: position 0 is the newest message, so the oldest is the one beyond the cap.
		{"newest first, oldest not returned", model.ListOrderCreationDesc, []string{"pe-00"}, map[string]Class{"pe-00": Expected}, Pass},
		{"newest first, newest not returned", model.ListOrderCreationDesc, []string{"pe-25"}, map[string]Class{"pe-25": Completeness}, Fail},
		// Undocumented order: covered only when exactly the cap was returned.
		{"unspecified order, exactly the cap returned", model.ListOrderUnspecified, []string{"pe-03"}, map[string]Class{"pe-03": Expected}, Pass},
		{"unspecified order, fewer than the cap returned", model.ListOrderUnspecified, []string{"pe-03", "pe-04"},
			map[string]Class{"pe-03": Completeness, "pe-04": Completeness}, Fail},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := capCase(t, rs, 26, tc.order, lims, tc.missing...)
			if got := classes(res); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("COMP-001 classes %v, want %v", got, tc.want)
			}
			if res.Verdict != tc.verdict {
				t.Errorf("verdict %s, want %s (%v)", res.Verdict, tc.verdict, sigs(res))
			}
			for _, f := range res.Findings {
				if f.Class != Expected {
					if f.Limitation != "" {
						t.Errorf("%s not expected but names limitation %q", f.Signature(), f.Limitation)
					}
					continue
				}
				if f.Limitation != "sim-mail-cap" || f.Severity != Info || len(f.Annotations) != 2 ||
					!strings.Contains(f.Annotations[0], "(https://example.test/doc (accessed 2026-12-15))") ||
					!strings.HasPrefix(f.Annotations[1], "listing-cap: ") {
					t.Errorf("expected finding %+v", f)
				}
			}
			// Expected findings are listed, never dropped, and need no stability re-read.
			var notCovered []string
			for _, k := range tc.missing {
				if tc.want[k] != Expected {
					notCovered = append(notCovered, k)
				}
			}
			if keys := StabilityKeys(res.Findings); len(keys) != len(notCovered) || (len(keys) > 0 && !reflect.DeepEqual(keys, notCovered)) {
				t.Errorf("stability keys %v, want %v", keys, notCovered)
			}
		})
	}
	// The annotation says where the item sits.
	res := capCase(t, rs, 26, "", lims, "pe-25")
	if a := res.Findings[0].Annotations[1]; a != "listing-cap: item 26 of 26 in the documented listing order (creation) of the container; one listing returns the first 25" {
		t.Errorf("annotation %q", a)
	}
	// Below the cap nothing is missing and nothing is covered.
	if res := capCase(t, rs, 25, "", lims); len(res.Findings) != 0 || res.Verdict != Pass {
		t.Errorf("cap itself: %v", sigs(res))
	}
}

// A listing cap covers nothing for another kind or provider, at a non-positive position, or under
// a rule set before rs-1.4.0, where the results are exactly those without the limitation.
func TestListingCapNegative(t *testing.T) {
	rs := ruleSet(t, "rs-1.4.0")
	other := func(f func(*Limitation)) []Limitation { l := capLim(25); f(&l); return []Limitation{l} }
	for name, lims := range map[string][]Limitation{
		"other kind":        other(func(l *Limitation) { l.Kind = "chat.message" }),
		"other provider":    other(func(l *Limitation) { l.Provider = "m365" }),
		"negative position": other(func(l *Limitation) { l.BeyondListingPosition = -1 }),
		"other rule":        other(func(l *Limitation) { l.Rule = "COMP-006" }),
	} {
		t.Run(name, func(t *testing.T) {
			res := capCase(t, rs, 26, "", lims, "pe-25")
			if res.Verdict != Fail || classes(res)["pe-25"] != Completeness {
				t.Errorf("covered: %v %s", sigs(res), res.Verdict)
			}
		})
	}
	for _, id := range []string{"rs-1.0.0", "rs-1.1.0", "rs-1.2.0", "rs-1.3.0"} {
		t.Run(id, func(t *testing.T) {
			old := ruleSet(t, id)
			with := capCase(t, old, 26, "", []Limitation{capLim(25)}, "pe-25")
			without := capCase(t, old, 26, "", nil, "pe-25")
			a, _ := canon.Marshal(with)
			b, _ := canon.Marshal(without)
			if string(a) != string(b) || with.Verdict != Fail {
				t.Errorf("a listing cap changed the results under %s:\n%s\n%s", id, a, b)
			}
		})
	}
}

// Page-boundary analysis (COMP-005) leaves out the items a listing cap covers: two missing items
// beyond the cap that happen to sit at a page boundary are the cap, not a paging defect.
func TestListingCapAndPageBoundaries(t *testing.T) {
	run := func(id string, lims []Limitation) *Result {
		gt := pageGroundTruth(27)
		col := collectionFor(gt)
		col.PageSize = 13 // positions 25 and 26 are 12 = p-1 and 0 modulo 13
		drop(col, "p-pe-25", "p-pe-26")
		return ReconcileUnder(ruleSet(t, id), gt, col, Options{Limitations: lims})
	}
	if res := run("rs-1.3.0", []Limitation{capLim(25)}); len(findRule(res, "COMP-005")) != 1 || res.Verdict != Fail {
		t.Fatalf("rs-1.3.0: %v %s", sigs(res), res.Verdict)
	}
	if res := run("rs-1.4.0", nil); len(findRule(res, "COMP-005")) != 1 {
		t.Fatalf("rs-1.4.0 without the cap: %v", sigs(res))
	}
	res := run("rs-1.4.0", []Limitation{capLim(25)})
	if len(findRule(res, "COMP-005")) != 0 || res.Verdict != Pass || len(res.Findings) != 2 {
		t.Fatalf("rs-1.4.0 with the cap: %v %s", sigs(res), res.Verdict)
	}
	for _, f := range res.Findings {
		for _, a := range f.Annotations {
			if a == "page-boundary" {
				t.Errorf("%s annotated page-boundary", f.Signature())
			}
		}
	}
	// A real page-boundary loss before the cap is still reported next to the covered items.
	gt := pageGroundTruth(40)
	col := collectionFor(gt)
	col.PageSize = 5
	drop(col, "p-pe-04", "p-pe-05", "p-pe-25", "p-pe-30")
	res = ReconcileUnder(ruleSet(t, "rs-1.4.0"), gt, col, Options{Limitations: []Limitation{capLim(25)}})
	if f := findRule(res, "COMP-005"); len(f) != 1 || f[0].Observed != "4,5" || res.Verdict != Fail {
		t.Fatalf("page boundary before the cap: %v", sigs(res))
	}
}

func TestListingCapDeterministic(t *testing.T) {
	rs := ruleSet(t, "rs-1.4.0")
	a, _ := canon.Marshal(capCase(t, rs, 30, model.ListOrderUnspecified, []Limitation{capLim(25)}, "pe-01", "pe-02", "pe-03", "pe-10", "pe-20"))
	b, _ := canon.Marshal(capCase(t, rs, 30, model.ListOrderUnspecified, []Limitation{capLim(25)}, "pe-01", "pe-02", "pe-03", "pe-10", "pe-20"))
	if string(a) != string(b) || !strings.Contains(string(a), `"class":"expected"`) {
		t.Errorf("not deterministic or not covered:\n%s\n%s", a, b)
	}
}

func TestLimitationScopeAndCite(t *testing.T) {
	l := capLim(25)
	if l.Scope() != "mail.message, items after the first 25 of one container listing" || l.Cite() != "https://example.test/doc (accessed 2026-12-15)" {
		t.Errorf("scope %q cite %q", l.Scope(), l.Cite())
	}
	plain := Limitation{Kind: "mail.message", Field: "subject", Source: "s"}
	if plain.Scope() != "mail.message subject" || plain.Cite() != "s" || plain.ListingCap() {
		t.Errorf("plain: %q %q", plain.Scope(), plain.Cite())
	}
}

// Listing caps arrived with rs-1.4.0; every earlier rule set leaves them off.
func TestListingCapsSwitch(t *testing.T) {
	for _, rs := range ReleasedRuleSets() {
		v, _ := parseRuleSetID(rs.ID)
		if want := compareVersions(v, [3]int{1, 4, 0}) >= 0; rs.ListingCaps != want {
			t.Errorf("%s: ListingCaps %v, want %v", rs.ID, rs.ListingCaps, want)
		}
	}
}
