package reconcile

import (
	"reflect"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// Rule set rs-1.6.0 (DeletedNotObservable): a deleted seeded item whose kind the provider's
// catalogue declares deleted items not visible for (Slack messages, Microsoft 365 mail) is not
// required to read back. These tests pin that behaviour and that older rule sets keep theirs.

// hiddenGT is the unit ground truth with chat.message declared as not showing deleted items, so
// the deleted chat message c5 cannot be read back by any read path. mail.message keeps showing
// deleted items, so the deleted mail message m2 must still read back.
func hiddenGT() *provider.GroundTruth {
	gt := groundTruth()
	cat := model.Catalogue{}
	for k, v := range gt.Cat {
		cat[k] = v
	}
	spec := cat["chat.message"]
	spec.Observability.DeletedVisible = false
	cat["chat.message"] = spec
	gt.Cat = cat
	return gt
}

// withoutRead returns rb without the read of key.
func withoutRead(rb *provider.SeedReadBack, key string) *provider.SeedReadBack {
	out := *rb
	out.Items = nil
	for _, r := range rb.Items {
		if r.Key != key {
			out.Items = append(out.Items, r)
		}
	}
	return &out
}

func TestDeletedNotObservablePredicate(t *testing.T) {
	gt := hiddenGT()
	want := map[string]bool{"c5": true} // deleted chat message; m2 is deleted mail (visible kind)
	for _, it := range gt.Items {
		if got := DeletedNotObservable(gt, it); got != want[it.Key] {
			t.Errorf("%s: DeletedNotObservable = %v, want %v", it.Key, got, want[it.Key])
		}
	}
}

// Positive: the deleted chat message is not read back and the check is still complete; it is
// listed in notObservable, not counted in Items.
func TestCheckSeedDeletedNotObservableNotRequired(t *testing.T) {
	gt := hiddenGT()
	c := CheckSeed(gt, withoutRead(readBackFor(gt), "c5"), nil)
	if !c.Complete() || c.Items != len(gt.Items)-1 || c.Verified != len(gt.Items)-1 {
		t.Fatalf("check %+v", c)
	}
	if len(c.NotObservable) != 1 || c.NotObservable[0].Key != "c5" || c.NotObservable[0].ProviderID != "p-c5" ||
		c.NotObservable[0].Explanation != seedTexts.notObservable {
		t.Fatalf("notObservable %+v", c.NotObservable)
	}
	// A read recorded anyway (here: not found) is ignored, so it cannot make the check incomplete.
	rb := readBackFor(gt)
	*readOf(rb, "c5") = provider.SeedRead{Key: "c5", ProviderID: "p-c5", Status: 404}
	if c2 := CheckSeed(gt, rb, nil); !reflect.DeepEqual(c2, c) {
		t.Fatalf("a recorded read of a not-observable item changed the check:\n%+v\n%+v", c2, c)
	}
}

// Negative: only deleted items of a kind that does not show deleted items are exempt. A live item
// of that kind, and a deleted item of a kind that does show deleted items, still have to read back.
func TestCheckSeedDeletedNotObservableIsNarrow(t *testing.T) {
	gt := hiddenGT()
	rb := withoutRead(withoutRead(readBackFor(gt), "c1"), "m2")
	c := CheckSeed(gt, rb, nil)
	if got := issueKeysOf(c.Missing); !reflect.DeepEqual(got, []string{"c1/", "m2/"}) {
		t.Fatalf("missing %v, want c1 and m2", got)
	}
	if c.Complete() {
		t.Fatal("complete with two items unread")
	}
	// The default catalogue shows deleted chat messages: nothing is exempt there.
	plain := groundTruth()
	if c := CheckSeed(plain, withoutRead(readBackFor(plain), "c5"), nil); c.Complete() || len(c.NotObservable) != 0 {
		t.Fatalf("visible kind exempted: %+v", c)
	}
}

// The engine applies the rule set a pack names: under rs-1.5.0 the unread deleted chat message is
// missing (SEED_INCOMPLETE), under rs-1.6.0 it is listed as not observable and the run is scored.
func TestDeletedNotObservableGatedByRuleSet(t *testing.T) {
	gt := hiddenGT()
	col := collectionFor(gt)
	var live []model.Item
	for _, it := range col.Items {
		if it.ProviderID != "p-c5" { // a correct collection does not return the hidden deleted item
			live = append(live, it)
		}
	}
	col.Items = live
	col.SeedReadBack = withoutRead(readBackFor(gt), "c5")
	opts := Options{SeedVerification: true}

	old := ReconcileUnder(ruleSet(t, "rs-1.5.0"), gt, col, opts)
	if old.Verdict != SeedIncomplete || len(old.SeedCheck.NotObservable) != 0 ||
		!reflect.DeepEqual(issueKeysOf(old.SeedCheck.Missing), []string{"c5/"}) {
		t.Fatalf("rs-1.5.0: verdict %s, seed check %+v", old.Verdict, old.SeedCheck)
	}
	cur := ReconcileUnder(ruleSet(t, "rs-1.6.0"), gt, col, opts)
	if cur.Verdict == SeedIncomplete || !cur.SeedCheck.Complete() || len(cur.SeedCheck.NotObservable) != 1 {
		t.Fatalf("rs-1.6.0: verdict %s, seed check %+v", cur.Verdict, cur.SeedCheck)
	}
	if again := ReconcileUnder(ruleSet(t, "rs-1.6.0"), gt, col, opts); !reflect.DeepEqual(again, cur) {
		t.Fatal("not deterministic")
	}
}

// The stability re-read follows the same rule for keys given to it.
func TestCheckStabilityDeletedNotObservable(t *testing.T) {
	gt := hiddenGT()
	sc := CheckStability(gt, []string{"c5", "c1"}, withoutRead(readBackFor(gt), "c5"))
	if !sc.Complete() || sc.Label != "" || len(sc.NotObservable) != 1 || sc.NotObservable[0].Explanation != stabilityTexts.notObservable {
		t.Fatalf("stability %+v", sc)
	}
	if old := checkStability(gt, []string{"c5"}, withoutRead(readBackFor(gt), "c5"), false); old.Complete() {
		t.Fatalf("before rs-1.6.0 an unread item is not complete: %+v", old)
	}
}
