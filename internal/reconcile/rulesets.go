package reconcile

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
)

// RuleSet is one released rule set: the frozen rule catalogue and the verdict semantics that the
// results of every pack sealed under it were computed with. A verifier recomputes a pack's results
// under the rule set the pack names (plan.ruleSet), never under a newer one, so a pack stays
// verifiable after the engine moves on (PRD F-ENG-07, NFR-LTV-01).
//
// A released entry never changes. A change in rule behaviour, verdict policy or catalogue text is
// a new entry with a new ID, appended to the registry below, and the new behaviour is switched on
// by a field of RuleSet that the old entries leave off. The procedure is in
// docs/architecture/EVIDENCE_PACK_SPEC.md §10 ("Adding a rule set").
type RuleSet struct {
	// ID is the rule-set version recorded in plan.ruleSet, results.ruleSet and
	// manifest.versions.ruleSet: "rs-MAJOR.MINOR.PATCH".
	ID string
	// CatalogueSHA256 is the frozen hex SHA-256 of the RFC 8785 canonical JSON of the rule
	// catalogue, as recorded in plan.ruleCatalogueHash of every pack sealed under this rule set.
	// A test recomputes it from the catalogue, so a released catalogue cannot change unnoticed.
	CatalogueSHA256 string
	// SeedCheck: seed verification is part of the rule set (results.seedCheck, the
	// SEED_INCOMPLETE verdict, plan.seedVerification). Since rs-1.1.0.
	SeedCheck bool
	// SettleWindow: seed verification follows the settle window pre-registered in the plan
	// (plan.seedSettle, seedReadBack.settle, per-read settle rounds; PRD FR-SEED-02). Since rs-1.2.0.
	SettleWindow bool
	// StabilityReRead: the items the collection missed are re-read after collection
	// (plan.stabilityReRead, collection.stabilityReadBack, results.stabilityCheck; PRD FR-SEED-05);
	// absent there makes the verdict SEED_INCOMPLETE. Since rs-1.2.0.
	StabilityReRead bool
	// FindingTrace: every finding carries its rule's error-taxonomy category and the request rows
	// that are its evidence (results.findings[].category and .requests), COMP-003 and ORDER-001
	// carry a raw capture, and STRUCT-001 for a new path links the first response showing it
	// (PRD FR-ENG-06, NFR-AUD-01). Since rs-1.3.0.
	FindingTrace bool
	// ListingCaps: a plan limitation with beyondListingPosition (a documented listing cap,
	// generated from the known-limitations registry's caps of behaviour "listing") covers the
	// COMP-001 findings of the items the cap documents as not returned, and only those
	// (Limitation.BeyondListingPosition); page-boundary analysis (COMP-005) leaves them out, and
	// limitation annotations cite the source's access date (PRD FR-ENG-04). Since rs-1.4.0.
	ListingCaps bool
	// DualPath: a plan may pre-register a second official path (plan.pathB, collection.pathB);
	// both paths are reconciled against the ground truth, findings carry their path, the paths are
	// compared with each other (XPATH-001, XPATH-002; results.paths, results.crossPath), and the
	// verdict is the worst of the two paths' and the comparison's (F-REC-04, FR-REC-05, ADR-0017).
	// Since rs-1.5.0.
	DualPath bool
	// DeletedNotObservable: seed verification and the stability re-read do not require a read-back
	// of a seeded item that is deleted when the provider's catalogue declares deleted items of its
	// kind not visible (model.Observability.DeletedVisible false: Slack messages, Microsoft 365
	// mail). Such an item is listed in seedCheck.notObservable with a fixed explanation and counts
	// neither as verified nor as missing; a read of it, if recorded, is ignored. Before, it could
	// only count as missing, so every run of such a provider with a deleted fixture item would be
	// SEED_INCOMPLETE. Since rs-1.6.0.
	DeletedNotObservable bool
	// RunRecord: the pack carries the complete run record of PRD FR-EVD-01, FR-REC-01, FR-REC-03
	// and FR-ENG-05, which a verifier must check rather than ignore: the recipe's declared
	// endpoint, ID type, query, date range and settle time (plan.recipe), the known-limitations
	// registry version (plan.limitationsRegistry, manifest.versions.limitationsRegistry), the
	// registry entries' API path and first-observed date (plan.limitations[].apiPath,
	// .firstObserved), request rows' page-token hash and API version, and in the manifest the seed
	// settle window followed (manifest.seedSettle), expected and retrieved counts per container
	// (manifest.countsByContainer) and the drift transitions the run caused (manifest.drift),
	// checked by V22. Results, verdicts and the catalogue are computed exactly as under rs-1.6.0;
	// the rule set is the version a verifier selects these checks by (V10), so a verifier that
	// predates them stops at V10 instead of accepting fields it cannot check. Since rs-1.7.0.
	RunRecord bool
	// PlanBeforeSeed: the test plan is pre-registered before seeding (ADR-0026). The pack carries
	// a pre-registration (preregistration.json, signed and RFC 3161 time-stamped before the first
	// seed request) that commits to the fixture, the deterministic seed plan, the expected ground
	// truth, the recipe, the rule set, the limitations and the settle window, with a plan version
	// and a supersedes link; plan.json becomes the signed seed record that binds the provider IDs
	// to it (plan.seedRecord), and the manifest names the plan version (manifest.planVersion).
	// Check V23 proves the order and the binding. It changes no rule and no verdict: results
	// recompute exactly as under the rule set before it. Since rs-1.8.0. Read only through this
	// field, never by comparing rule-set IDs.
	PlanBeforeSeed bool
	// Summary says, in one sentence, what the rule set is or what it changed.
	Summary string

	catalogue []Rule    // the rule catalogue, in ID order; never modified
	verdicts  []Verdict // every verdict the rule set can give
}

// Rules returns a copy of the rule set's catalogue.
func (rs RuleSet) Rules() []Rule { return append([]Rule(nil), rs.catalogue...) }

// Rule returns the rule of this rule set with the given ID.
func (rs RuleSet) Rule(id string) (Rule, bool) {
	for _, r := range rs.catalogue {
		if r.ID == id {
			return r, true
		}
	}
	return Rule{}, false
}

// Verdicts returns the verdicts this rule set can give, in report order.
func (rs RuleSet) Verdicts() []Verdict { return append([]Verdict(nil), rs.verdicts...) }

// Gives reports whether v is a verdict this rule set can give.
func (rs RuleSet) Gives(v Verdict) bool { return slices.Contains(rs.verdicts, v) }

// ComputeCatalogueSHA256 hashes the rule set's catalogue as plan.ruleCatalogueHash does: hex
// SHA-256 of its RFC 8785 canonical JSON.
func (rs RuleSet) ComputeCatalogueSHA256() (string, error) { return CatalogueSHA256(rs.catalogue) }

// CatalogueSHA256 is the hex SHA-256 of the RFC 8785 canonical JSON of a rule catalogue.
func CatalogueSHA256(catalogue []Rule) (string, error) {
	b, err := canon.Marshal(catalogue)
	if err != nil {
		return "", err
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:]), nil
}

// catalogueRS1SHA256 is the hash of the 20-rule catalogue shared by rs-1.0.0 to rs-1.4.0. It is
// the plan.ruleCatalogueHash of packs sealed by the builds that used those rule sets.
const catalogueRS1SHA256 = "36431f61edcd9ad511b896fa8ad06652af0da68e29ed58615a94cdc7b03f226d"

// catalogueRS15SHA256 is the hash of the 22-rule catalogue of rs-1.5.0 to rs-1.7.0 (rulesRS1
// plus XPATH-001 and XPATH-002).
const catalogueRS15SHA256 = "72b00a14ef93b72e5e97d33c61a9569c41dd43676019461abd9b0df0cd75f7a1"

// released is the registry of released rule sets, oldest first. The last entry is the rule set
// this build seals new packs with (RuleSetVersion). Entries are append-only and never edited:
// packs that name them exist.
//
// To add a rule set (EVIDENCE_PACK_SPEC.md §10): (1) if the catalogue changes, freeze the current
// `rules` as a new named variable for the older entries and edit `rules`; (2) add a field to
// RuleSet for the new behaviour, gate the new code on it (e.rs.<Field>), and leave it off in every
// older entry; (3) append the entry with its new ID, catalogue hash, verdicts and summary;
// (4) bump RuleSetVersion; (5) add a frozen test pack (internal/evidence/testdata/rulesets).
var released = []RuleSet{
	{
		ID: "rs-1.0.0", CatalogueSHA256: catalogueRS1SHA256, catalogue: rulesRS1,
		verdicts: []Verdict{Pass, Warn, Fail, Inconclusive},
		Summary:  "The 20-rule catalogue; the verdict follows from the findings only (FAIL, INCONCLUSIVE, WARN or PASS).",
	},
	{
		ID: "rs-1.1.0", CatalogueSHA256: catalogueRS1SHA256, catalogue: rulesRS1,
		verdicts: []Verdict{Pass, Warn, Fail, Inconclusive, SeedIncomplete}, SeedCheck: true,
		Summary: "rs-1.0.0 plus seed verification (results.seedCheck): SEED_INCOMPLETE, which takes precedence over " +
			"every other verdict, when a seeded item is not proven present as planted. Same 20 rules and catalogue hash.",
	},
	{
		ID: "rs-1.2.0", CatalogueSHA256: catalogueRS1SHA256, catalogue: rulesRS1,
		verdicts: []Verdict{Pass, Warn, Fail, Inconclusive, SeedIncomplete}, SeedCheck: true, SettleWindow: true, StabilityReRead: true,
		Summary: "rs-1.1.0 plus the pre-registered settle window of seed verification (plan.seedSettle) and the stability " +
			"re-read of the items the collection missed (results.stabilityCheck; absent there: SEED_INCOMPLETE, " +
			"tenant-instability-suspected). Same 20 rules and catalogue hash.",
	},
	{
		ID: "rs-1.3.0", CatalogueSHA256: catalogueRS1SHA256, catalogue: rulesRS1,
		verdicts: []Verdict{Pass, Warn, Fail, Inconclusive, SeedIncomplete}, SeedCheck: true, SettleWindow: true, StabilityReRead: true,
		FindingTrace: true,
		Summary: "rs-1.2.0 plus finding traceability: every finding carries its error-taxonomy category and the request " +
			"rows and raw capture that are its evidence (results.findings[].category, .requests). No verdict changes. " +
			"Same 20 rules and catalogue hash.",
	},
	{
		ID: "rs-1.4.0", CatalogueSHA256: catalogueRS1SHA256, catalogue: rulesRS1,
		verdicts: []Verdict{Pass, Warn, Fail, Inconclusive, SeedIncomplete}, SeedCheck: true, SettleWindow: true, StabilityReRead: true,
		FindingTrace: true, ListingCaps: true,
		Summary: "rs-1.3.0 plus documented listing caps (plan.limitations[].beyondListingPosition): an item missing beyond " +
			"a documented silent cap is classed expected and does not fail the run; one missing before the cap still does. " +
			"Same 20 rules and catalogue hash.",
	},
	{
		ID: "rs-1.5.0", CatalogueSHA256: catalogueRS15SHA256, catalogue: rules,
		verdicts: []Verdict{Pass, Warn, Fail, Inconclusive, SeedIncomplete}, SeedCheck: true, SettleWindow: true, StabilityReRead: true,
		FindingTrace: true, ListingCaps: true, DualPath: true,
		Summary: "rs-1.4.0 plus dual official-path reconciliation (plan.pathB): both paths are reconciled against the " +
			"ground truth and with each other (new rules XPATH-001, XPATH-002), findings carry their path, and the verdict " +
			"is the worst of the two paths' and the comparison's. 22 rules, new catalogue hash.",
	},
	{
		ID: "rs-1.6.0", CatalogueSHA256: catalogueRS15SHA256, catalogue: rules,
		verdicts: []Verdict{Pass, Warn, Fail, Inconclusive, SeedIncomplete}, SeedCheck: true, SettleWindow: true, StabilityReRead: true,
		FindingTrace: true, ListingCaps: true, DualPath: true, DeletedNotObservable: true,
		Summary: "rs-1.5.0 plus seed verification of providers that do not show deleted items: a deleted seeded item whose " +
			"kind the provider's catalogue declares deleted items not visible for is not required to read back " +
			"(seedCheck.notObservable) instead of counting as missing. Same 22 rules and catalogue hash as rs-1.5.0.",
	},
	{
		ID: "rs-1.7.0", CatalogueSHA256: catalogueRS15SHA256, catalogue: rules,
		verdicts: []Verdict{Pass, Warn, Fail, Inconclusive, SeedIncomplete}, SeedCheck: true, SettleWindow: true, StabilityReRead: true,
		FindingTrace: true, ListingCaps: true, DualPath: true, DeletedNotObservable: true, RunRecord: true,
		Summary: "rs-1.6.0 plus the complete run record, checked by V22: recipe declarations (endpoint, ID type, query, " +
			"date range, settle time), the known-limitations registry version, page-token hashes on request rows, and in the " +
			"manifest the seed settle window, counts per container and the drift transitions the run caused. Results and " +
			"verdicts are computed exactly as under rs-1.6.0. Same 22 rules and catalogue hash.",
	},
	{
		ID: "rs-1.8.0", CatalogueSHA256: catalogueRS15SHA256, catalogue: rules,
		verdicts: []Verdict{Pass, Warn, Fail, Inconclusive, SeedIncomplete}, SeedCheck: true, SettleWindow: true, StabilityReRead: true,
		FindingTrace: true, ListingCaps: true, DualPath: true, DeletedNotObservable: true, RunRecord: true, PlanBeforeSeed: true,
		Summary: "rs-1.7.0 plus a test plan pre-registered before seeding (ADR-0026): a pre-registration signed and " +
			"RFC 3161 time-stamped before the first seed request commits to the fixture, seed plan, expected ground truth, " +
			"recipe, rule set, limitations and settle window, with a plan version and supersedes link; plan.json is the " +
			"seed record that binds the provider IDs to it, and check V23 proves the order. No rule or verdict changes; " +
			"same 22 rules and catalogue hash as rs-1.5.0.",
	},
}

// SealingRuleSet returns the rule set a new pack is sealed under. A run whose test plan was
// pre-registered before seeding (ADR-0026) is sealed under the current rule set. A run whose
// ground truth was seeded without a pre-registration (campaign.Run, CommitPlan) cannot show
// plan-before-seed, so it is sealed under the newest released rule set without PlanBeforeSeed
// (rs-1.7.0 today, which keeps the run record): such a pack never claims an order it cannot
// prove, and verifies under the semantics it was produced with.
func SealingRuleSet(preRegistered bool) RuleSet {
	cur := CurrentRuleSet()
	if preRegistered || !cur.PlanBeforeSeed {
		return cur
	}
	for i := len(released) - 1; i >= 0; i-- {
		if !released[i].PlanBeforeSeed {
			return released[i]
		}
	}
	return cur // unreachable: rs-1.0.0 has no PlanBeforeSeed
}

// ReleasedRuleSets returns every released rule set, oldest first.
func ReleasedRuleSets() []RuleSet { return append([]RuleSet(nil), released...) }

// ReleasedRuleSetIDs returns the IDs of every released rule set, oldest first.
func ReleasedRuleSetIDs() []string {
	ids := make([]string, len(released))
	for i, rs := range released {
		ids[i] = rs.ID
	}
	return ids
}

// UnknownRuleSetError is returned for a rule set this build does not have. Newer is set when its
// version is above every released rule set this build knows: the pack was made by a newer engine
// and needs a newer verifier.
type UnknownRuleSetError struct {
	ID    string
	Newer bool
	Known []string
}

func (e *UnknownRuleSetError) Error() string {
	known := strings.Join(e.Known, ", ")
	if e.Newer {
		return fmt.Sprintf("rule set %q is newer than this verifier, which knows %s: use an emverify release that "+
			"includes %s (listed by `emverify --rule-sets`); results cannot be recomputed under a rule set this build does not have",
			e.ID, known, e.ID)
	}
	return fmt.Sprintf("rule set %q is not a released rule set (this verifier knows %s)", e.ID, known)
}

// LookupRuleSet returns the released rule set with the given ID, or an *UnknownRuleSetError.
func LookupRuleSet(id string) (RuleSet, error) {
	for _, rs := range released {
		if rs.ID == id {
			return rs, nil
		}
	}
	e := &UnknownRuleSetError{ID: id, Known: ReleasedRuleSetIDs()}
	if v, ok := parseRuleSetID(id); ok {
		latest, _ := parseRuleSetID(released[len(released)-1].ID)
		e.Newer = compareVersions(v, latest) > 0
	}
	return RuleSet{}, e
}

// CurrentRuleSet returns the rule set this build seals new packs with (RuleSetVersion). It panics
// if RuleSetVersion is not registered, which a test prevents.
func CurrentRuleSet() RuleSet {
	rs, err := LookupRuleSet(RuleSetVersion)
	if err != nil {
		panic("reconcile: RuleSetVersion " + RuleSetVersion + " is not in the released rule-set registry (rulesets.go)")
	}
	return rs
}

// parseRuleSetID parses "rs-MAJOR.MINOR.PATCH" (decimal, no leading zeros, no sign).
func parseRuleSetID(id string) ([3]int, bool) {
	var v [3]int
	rest, ok := strings.CutPrefix(id, "rs-")
	if !ok {
		return v, false
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		if p == "" || (len(p) > 1 && p[0] == '0') || strings.TrimLeft(p, "0123456789") != "" {
			return v, false
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func compareVersions(a, b [3]int) int {
	for i := range a {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}
