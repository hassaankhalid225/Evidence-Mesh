package evidence

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// The run record (rule set rs-1.7.0, reconcile.RuleSet.RunRecord) completes the signed record of
// a run that PRD FR-EVD-01, FR-REC-01, FR-REC-03 and FR-ENG-05 ask for. Check V22 checks it; V10
// rejects any part of it in a pack sealed under an earlier rule set (runRecordPresence).

const v22Title = "Run record: settle window, counts per container, registry version, page tokens, drift transitions"

var (
	hex64RE       = regexp.MustCompile(`^[0-9a-f]{64}$`)
	registryVerRE = regexp.MustCompile(`^lr-(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	registryHasRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	runIDRE       = regexp.MustCompile(`^run_[0-9a-f]{32}$`)
)

// declaredRecipe reports whether r carries a parameter added with the run record.
func declaredRecipe(r *provider.Recipe) bool {
	return r != nil && (r.Endpoint != "" || r.IDType != "" || r.Query != "" || r.DateRange != nil || r.SettleMillis != 0)
}

// runRecordPresence lists the parts of the run record present in a pack whose rule set rs has no
// RunRecord: a verifier of that rule set has no checks for them. Request-row page-token hashes and
// API versions (collector telemetry, PRD FR-REC-03) and a limitation's apiPath and firstObserved
// (registry metadata, FR-ENG-05) are not run-record claims: a collector or registry of this build
// records them under any rule set, and they change no result.
func runRecordPresence(rs reconcile.RuleSet, plan *Plan, man *Manifest) []string {
	pathBCounts := man.PathB != nil && man.PathB.CountsByContainer != nil
	var out []string
	for _, x := range []struct {
		present bool
		what    string
	}{
		{plan.LimitationsRegistry != nil, "plan.limitationsRegistry"},
		{man.Versions.LimitationsRegistry != "", "manifest.versions.limitationsRegistry"},
		{declaredRecipe(&plan.Recipe) || declaredRecipe(plan.PathB) || declaredRecipe(&man.Recipe), "a recipe's endpoint, idType, query, dateRange or settleMillis"},
		{man.SeedSettle != nil, "manifest.seedSettle"},
		{man.CountsByContainer != nil || pathBCounts, "manifest.countsByContainer"},
		{man.Drift != nil, "manifest.drift"},
	} {
		if x.present {
			out = append(out, fmt.Sprintf("%s is present, but the run record is not part of %s (from rs-1.7.0)", x.what, rs.ID))
		}
	}
	return out
}

// checkRunRecord is V22. Under a rule set with RunRecord it checks, from the shipped files alone:
//
//   - the registry version: plan.limitationsRegistry, when present, is well formed and
//     manifest.versions.limitationsRegistry is its version (else both are absent); every plan
//     limitation's firstObserved is a date or model.NotObserved;
//   - the settle window: manifest.seedSettle equals collection.json seedReadBack.settle, whose
//     window is plan.seedSettle; a recipe's settleMillis, when declared, is that window;
//   - counts per container: manifest.countsByContainer (and pathB's) equal ContainerCounts
//     recomputed from ground-truth.json and collection.json;
//   - request rows: every pageTokenHash is 64 lowercase hex characters (a hash, never a token);
//   - drift transitions (manifest.drift, when present): checkDriftRecord.
//
// Under an earlier rule set it passes as not applicable (V10 rejects any of these fields).
func checkRunRecord(rep *Report, rs reconcile.RuleSet, plan *Plan, man *Manifest, gt *provider.GroundTruth, col *provider.Collection) {
	tokens, tokenProbs := pageTokenHashes(col)
	if !rs.RunRecord {
		// Request-row page-token hashes are collector telemetry, recorded under any rule set: their
		// form (a hash, never a token) is checked all the same.
		detail := "run record not applicable: it is part of rule sets from rs-1.7.0; V10 rejects its fields in a " + rs.ID + " pack"
		detail += fmt.Sprintf("; %d page-token hash(es)", tokens)
		if len(tokenProbs) > 0 {
			detail += "; " + strings.Join(tokenProbs, "; ")
		}
		rep.add("V22", v22Title, len(tokenProbs) == 0, detail)
		return
	}
	probs := tokenProbs
	var notes []string
	// Registry version (PRD FR-ENG-05, FR-EVD-01 #10).
	if r := plan.LimitationsRegistry; r != nil {
		if !registryVerRE.MatchString(r.Version) || !registryHasRE.MatchString(r.Hash) {
			probs = append(probs, fmt.Sprintf("plan.limitationsRegistry %+v is not {lr-x.y.z, sha256:<hex>}", *r))
		}
		if man.Versions.LimitationsRegistry != r.Version {
			probs = append(probs, fmt.Sprintf("manifest.versions.limitationsRegistry %q is not the plan's %q", man.Versions.LimitationsRegistry, r.Version))
		}
		notes = append(notes, "registry "+r.Version)
	} else if man.Versions.LimitationsRegistry != "" {
		probs = append(probs, "manifest.versions.limitationsRegistry is set, but the plan names no registry")
	}
	for i, l := range plan.Limitations {
		if l.FirstObserved != "" && l.FirstObserved != model.NotObserved {
			if _, err := time.Parse(time.DateOnly, l.FirstObserved); err != nil {
				probs = append(probs, fmt.Sprintf("plan.limitations[%d] (%s) firstObserved %q is not YYYY-MM-DD or %q", i, l.ID, l.FirstObserved, model.NotObserved))
			}
		}
	}
	// Settle window (FR-EVD-01 #7).
	var recorded *provider.SeedSettleRecord
	if col.SeedReadBack != nil {
		recorded = col.SeedReadBack.Settle
	}
	switch {
	case !reflect.DeepEqual(man.SeedSettle, recorded):
		probs = append(probs, "manifest.seedSettle is not the settle record of collection.json seedReadBack")
	case man.SeedSettle != nil && (plan.SeedSettle == nil || man.SeedSettle.Window != *plan.SeedSettle):
		probs = append(probs, "manifest.seedSettle followed a window other than plan.seedSettle")
	case man.SeedSettle != nil:
		notes = append(notes, fmt.Sprintf("settle window %d ms, %d round(s)", man.SeedSettle.Window.WindowMillis, man.SeedSettle.Rounds))
	}
	for _, r := range []*provider.Recipe{&plan.Recipe, plan.PathB} {
		if r != nil && r.SettleMillis != 0 && (plan.SeedSettle == nil || r.SettleMillis != plan.SeedSettle.WindowMillis) {
			probs = append(probs, fmt.Sprintf("recipe %s declares settleMillis %d, which is not the plan's seed settle window", r.Name, r.SettleMillis))
		}
	}
	// Counts per container (FR-EVD-01 #8).
	same := func(a, b []ContainerCount) bool {
		x, err1 := canon.Marshal(a)
		y, err2 := canon.Marshal(b)
		return err1 == nil && err2 == nil && string(x) == string(y)
	}
	want := ContainerCounts(gt, col)
	if !same(man.CountsByContainer, want) {
		probs = append(probs, "manifest.countsByContainer is not the count recomputed from ground-truth.json and collection.json")
	}
	notes = append(notes, fmt.Sprintf("%d container count(s) recomputed", len(want)))
	if man.PathB != nil && col.PathB != nil && !same(man.PathB.CountsByContainer, ContainerCounts(gt, col.PathB)) {
		probs = append(probs, "manifest.pathB.countsByContainer is not the count recomputed from collection.json pathB")
	}
	notes = append(notes, fmt.Sprintf("%d page-token hash(es)", tokens))
	// Drift transitions (FR-EVD-01 #17).
	if d := man.Drift; d != nil {
		probs = append(probs, checkDriftRecord(d, man)...)
		notes = append(notes, fmt.Sprintf("%d drift transition(s) against %d ledger entries", len(d.Transitions), d.LedgerEntries))
		if c := d.PlanChanged; c != nil {
			notes = append(notes, fmt.Sprintf("first run compared across the plan change %q -> %q", c.From, c.To))
		}
	} else {
		notes = append(notes, "no drift transitions recorded (run not sealed with a ledger)")
	}
	detail := strings.Join(notes, "; ")
	if len(probs) > 0 {
		detail += "; " + strings.Join(probs, "; ")
	}
	rep.add("V22", v22Title, len(probs) == 0, detail)
}

// pageTokenHashes counts the page-token hashes of the request rows of a collection and its second
// path, and reports any that is not 64 lowercase hex characters (PRD FR-REC-03: the SHA-256 of the
// token, never the token itself).
func pageTokenHashes(col *provider.Collection) (int, []string) {
	n := 0
	var probs []string
	for _, c := range []*provider.Collection{col, col.PathB} {
		if c == nil {
			continue
		}
		for _, r := range c.Telemetry.Requests {
			if r.PageTokenHash == "" {
				continue
			}
			n++
			if !hex64RE.MatchString(r.PageTokenHash) {
				probs = append(probs, fmt.Sprintf("request row %d: pageTokenHash is not 64 lowercase hex characters", r.Seq))
			}
		}
	}
	return n, probs
}

var driftStatuses = []string{"", "suspected", "confirmed", "resolved", "flaky"}

// checkDriftRecord checks a run's drift transitions against its own results, as far as a single
// pack allows: the stream is the manifest's, the policy is usable, transitions are in signature
// order with known statuses, an INCONCLUSIVE or SEED_INCOMPLETE run has none, a signature moving
// to suspected or confirmed is a drift signature of this run (with its rule) and one moving to
// resolved is not, and the first run of a stream moves only untracked signatures. Whether the
// transitions follow from the ledger's history is checked against the ledger by a period pack (P13).
func checkDriftRecord(d *DriftRecord, man *Manifest) []string {
	var probs []string
	if want := StreamID(man.Provider, man.EvidenceType, man.Fixture.Name, man.Recipe.Name); d.Stream != want {
		probs = append(probs, fmt.Sprintf("drift.stream %q is not the run's stream %q", d.Stream, want))
	}
	p := d.Policy
	if p.Confirmations < 1 || p.FlakyWindow < 2 || p.FlakyFlips < 2 || p.FlakyFlips >= p.FlakyWindow {
		probs = append(probs, fmt.Sprintf("drift.policy %+v is not usable", p))
	}
	if d.LedgerEntries < 0 || (d.PreviousRun != "" && (!runIDRE.MatchString(d.PreviousRun) || d.PreviousRun == man.RunID)) ||
		(d.PreviousRun != "" && d.LedgerEntries == 0) {
		probs = append(probs, "drift.ledgerEntries or drift.previousRun is malformed")
	}
	if d.Transitions == nil {
		probs = append(probs, "drift.transitions is missing")
	}
	_, rules := DriftSignatures(&man.Results)
	for i, t := range d.Transitions {
		bad := func(why string) {
			probs = append(probs, fmt.Sprintf("drift.transitions[%d] (%s): %s", i, t.Signature, why))
		}
		if i > 0 && d.Transitions[i-1].Signature >= t.Signature {
			bad("not in signature order, or repeated")
		}
		if !slices.Contains(driftStatuses, t.From) || !slices.Contains(driftStatuses[1:], t.To) || t.From == t.To {
			bad(fmt.Sprintf("transition %q -> %q", t.From, t.To))
		}
		_, present := rules[t.Signature]
		switch t.To {
		case "suspected", "confirmed":
			if !present || rules[t.Signature] != t.Rule {
				bad("moves to " + t.To + " but is not a drift signature of this run with that rule")
			}
		case "resolved":
			if present {
				bad("resolved although this run shows it")
			}
		}
		if d.PreviousRun == "" && t.From != "" {
			bad("the stream's first run moves a signature that was already tracked")
		}
	}
	if !man.Results.Verdict.Conclusive() && len(d.Transitions) > 0 {
		probs = append(probs, fmt.Sprintf("a %s run changes no drift state, but transitions are recorded", man.Results.Verdict))
	}
	// A plan change (ADR-0026) names this run's plan version, and needs an earlier conclusive run
	// of the stream to change from; an inconclusive run compares nothing.
	if c := d.PlanChanged; c != nil {
		to := ""
		if man.PlanVersion != nil {
			to = man.PlanVersion.Version
		}
		switch {
		case c.From == c.To:
			probs = append(probs, fmt.Sprintf("drift.planChanged from %q to the same version", c.From))
		case c.To != to:
			probs = append(probs, fmt.Sprintf("drift.planChanged.to %q is not the run's plan version %q", c.To, to))
		case d.PreviousRun == "" || !man.Results.Verdict.Conclusive():
			probs = append(probs, "drift.planChanged is recorded for a run that compares with no earlier run")
		}
	}
	return probs
}
