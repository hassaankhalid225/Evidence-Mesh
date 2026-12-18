package evidence

import (
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// A seed or stability check that lists items as not observable (rule set rs-1.6.0,
// DeletedNotObservable) contradicts a pack naming an earlier rule set: V10 reports it. Under
// rs-1.6.0 the same results raise no problem.
func TestNotObservableContradictsOlderRuleSets(t *testing.T) {
	issue := []reconcile.SeedIssue{{Key: "m-deleted", ProviderID: "C1/1.000001", Explanation: "x"}}
	for _, tc := range []struct {
		id   string
		want []string
	}{
		{"rs-1.5.0", []string{"results.seedCheck.notObservable", "results.stabilityCheck.notObservable"}},
		{"rs-1.6.0", nil},
	} {
		rs, err := reconcile.LookupRuleSet(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		plan := &Plan{RuleSet: rs.ID, RuleCatalogueHash: rs.CatalogueSHA256, SeedVerification: provider.SeedVerificationReadBack}
		man := &Manifest{}
		man.Results = reconcile.Result{RuleSet: rs.ID, Verdict: reconcile.Pass,
			SeedCheck:      &reconcile.SeedCheck{NotObservable: issue},
			StabilityCheck: &reconcile.StabilityCheck{SeedCheck: reconcile.SeedCheck{NotObservable: issue}}}
		got := strings.Join(ruleSetProblems(rs, plan, man, &provider.Collection{}, false), "\n")
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: problems %q do not name %s", tc.id, got, w)
			}
		}
		if tc.want == nil && strings.Contains(got, "notObservable") {
			t.Errorf("%s: unexpected problem %q", tc.id, got)
		}
	}
}
