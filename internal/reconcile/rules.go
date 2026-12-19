// Package reconcile compares a collection against ground truth and produces deterministic,
// explainable findings. Every finding comes from exactly one rule in the catalogue below; the rule
// catalogue in docs/architecture/RULES.md is generated from Rules() so documentation cannot drift
// from code. No machine learning or heuristics with hidden state are used.
package reconcile

// Class groups findings by what they mean for the evidence.
type Class string

const (
	Completeness Class = "completeness"
	Meaning      Class = "meaning"
	Structure    Class = "structure"
	Identity     Class = "identity"
	Cosmetic     Class = "cosmetic"
	Transport    Class = "transport"
	Expected     Class = "expected" // matched a documented known limitation
)

// Severity orders findings.
type Severity string

const (
	Critical Severity = "critical"
	Major    Severity = "major"
	Minor    Severity = "minor"
	Info     Severity = "info"
)

// Rank returns a sortable rank (higher = more severe).
func (s Severity) Rank() int {
	switch s {
	case Critical:
		return 4
	case Major:
		return 3
	case Minor:
		return 2
	case Info:
		return 1
	}
	return 0
}

// ErrorCategory is the error taxonomy used by SWGDE "Establishing Confidence in Digital and
// Multimedia Evidence Forensic Results by Error Mitigation Analysis" (12-Q-001 v2.0) and FSR-G-218
// §5.1.3: incompleteness; inaccuracy (existence, alteration, association, corruption);
// misinterpretation. Tagging every rule lets quality managers file results in familiar terms.
type ErrorCategory string

const (
	Incompleteness    ErrorCategory = "incompleteness"
	InaccExistence    ErrorCategory = "inaccuracy:existence"
	InaccAlteration   ErrorCategory = "inaccuracy:alteration"
	InaccAssociation  ErrorCategory = "inaccuracy:association"
	InaccCorruption   ErrorCategory = "inaccuracy:corruption"
	Misinterpretation ErrorCategory = "misinterpretation"
	NotAnError        ErrorCategory = "none"
)

// Rule describes one reconciliation rule.
type Rule struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Class     Class         `json:"class"`
	Severity  Severity      `json:"severity"`
	FiresWhen string        `json:"firesWhen"`
	Category  ErrorCategory `json:"category"`
}

// RuleSetVersion identifies the rule set this build seals new packs with. Bump it whenever a
// rule's behaviour, the verdict policy or the catalogue text changes; it is recorded in every
// manifest. It must be the last entry of the released rule-set registry (rulesets.go), which keeps
// every earlier rule set so older packs still verify. rs-1.1.0 added the SEED_INCOMPLETE verdict
// (seed verification, PRD FR-SEED-02). rs-1.2.0 added two more conditions for it: the
// pre-registered settle window of the seed read-back (FR-SEED-02) and the stability re-read of the
// items the collection missed (FR-SEED-05). rs-1.3.0 links every finding to its error category,
// request rows and raw capture (FR-ENG-06); no verdict changes. rs-1.4.0 classes an item missing
// beyond a documented listing cap as expected (FR-ENG-04). The 20 rules are unchanged up to
// rs-1.4.0. rs-1.5.0 adds dual official-path reconciliation (F-REC-04, FR-REC-05, ADR-0017) and
// the cross-path rules XPATH-001 and XPATH-002. rs-1.6.0 stops requiring a seed read-back of a
// deleted seeded item whose kind the provider's catalogue declares deleted items not visible for
// (seedCheck.notObservable); the catalogue and the 22 rules are unchanged. rs-1.7.0 adds the
// complete run record checked by V22 (RuleSet.RunRecord); results are computed as under rs-1.6.0.
// rs-1.8.0 adds the test plan pre-registered before seeding (ADR-0026, check V23); no rule or
// verdict changes. A run seeded without a pre-registration is sealed under the rule set before it
// (SealingRuleSet).
const RuleSetVersion = "rs-1.8.0"

// rulesRS1 is the 20-rule catalogue of rs-1.0.0 to rs-1.4.0, frozen: packs sealed under those
// rule sets commit to its hash (catalogueRS1SHA256). Never edit it.
var rulesRS1 = []Rule{
	{"COMP-001", "Missing item", Completeness, Critical, "An expected item has no match in the collection.", Incompleteness},
	{"COMP-002", "Unexpected item", Completeness, Minor, "A collected item (or child) in scope matches no expected item.", InaccExistence},
	{"COMP-003", "Duplicate item", Completeness, Major, "More than one collected item (or child) matches the same expected key.", InaccExistence},
	{"COMP-004", "Missing child", Completeness, Critical, "An expected attachment, version or reaction is absent from a matched item.", Incompleteness},
	{"COMP-005", "Page-boundary loss pattern", Completeness, Critical, "Two or more missing items in a container all sit at page-boundary positions of the expected order.", Incompleteness},
	{"COMP-006", "Count mismatch", Completeness, Major, "The provider-reported total for a container differs from the number of items collected.", Incompleteness},
	{"MEAN-001", "Content changed", Meaning, Critical, "An exact or normalized field differs from ground truth.", InaccAlteration},
	{"MEAN-002", "Edit state or history lost", Meaning, Critical, "The edit flag or prior versions the provider is declared to expose are missing or wrong.", Misinterpretation},
	{"MEAN-003", "Deletion state wrong", Meaning, Critical, "A deleted item is returned as live, a live item is flagged deleted, or a deleted item is returned when not requested.", Misinterpretation},
	{"MEAN-004", "Child content changed", Meaning, Critical, "A child's content hash or size differs from ground truth.", InaccCorruption},
	{"MEAN-005", "Wrong container", Meaning, Major, "An item was collected from a different container than ground truth (e.g. a move not reflected).", InaccAssociation},
	{"MEAN-006", "Thread relationship lost", Meaning, Major, "A reply is not linked to its expected parent.", InaccAssociation},
	{"TIME-001", "Timestamp shifted", Meaning, Major, "A tolerance-mode timestamp is outside its tolerance (whole-hour shifts are flagged as probable time-zone errors).", InaccAlteration},
	{"TIME-002", "Timestamp precision reduced", Cosmetic, Minor, "A timestamp equals ground truth truncated to a coarser precision.", InaccAlteration},
	{"CAPT-001", "Captured value unstable", Identity, Major, "A value captured at seed time (server-assigned) differs in the collection.", InaccAlteration},
	{"ID-001", "Provider ID changed", Identity, Major, "An item matched by its marker but not by the provider ID recorded at seed time.", InaccAssociation},
	{"FIELD-001", "Field missing", Meaning, Major, "A compared field is absent or empty in the collected item.", Incompleteness},
	{"STRUCT-001", "Raw schema changed", Structure, Minor, "The JSON paths/types of raw responses differ from the baseline fingerprint.", Misinterpretation},
	{"ORDER-001", "Order changed", Structure, Minor, "The kind is declared ordered and the collection order differs from creation order.", InaccAssociation},
	{"XPORT-001", "Degraded transport", Transport, Info, "Throttling (429) or server errors (5xx) occurred during collection.", NotAnError},
}

// rules is the current catalogue (rs-1.5.0): the 20 rules of rulesRS1 plus the cross-path rules.
var rules = []Rule{
	{"COMP-001", "Missing item", Completeness, Critical, "An expected item has no match in the collection.", Incompleteness},
	{"COMP-002", "Unexpected item", Completeness, Minor, "A collected item (or child) in scope matches no expected item.", InaccExistence},
	{"COMP-003", "Duplicate item", Completeness, Major, "More than one collected item (or child) matches the same expected key.", InaccExistence},
	{"COMP-004", "Missing child", Completeness, Critical, "An expected attachment, version or reaction is absent from a matched item.", Incompleteness},
	{"COMP-005", "Page-boundary loss pattern", Completeness, Critical, "Two or more missing items in a container all sit at page-boundary positions of the expected order.", Incompleteness},
	{"COMP-006", "Count mismatch", Completeness, Major, "The provider-reported total for a container differs from the number of items collected.", Incompleteness},
	{"MEAN-001", "Content changed", Meaning, Critical, "An exact or normalized field differs from ground truth.", InaccAlteration},
	{"MEAN-002", "Edit state or history lost", Meaning, Critical, "The edit flag or prior versions the provider is declared to expose are missing or wrong.", Misinterpretation},
	{"MEAN-003", "Deletion state wrong", Meaning, Critical, "A deleted item is returned as live, a live item is flagged deleted, or a deleted item is returned when not requested.", Misinterpretation},
	{"MEAN-004", "Child content changed", Meaning, Critical, "A child's content hash or size differs from ground truth.", InaccCorruption},
	{"MEAN-005", "Wrong container", Meaning, Major, "An item was collected from a different container than ground truth (e.g. a move not reflected).", InaccAssociation},
	{"MEAN-006", "Thread relationship lost", Meaning, Major, "A reply is not linked to its expected parent.", InaccAssociation},
	{"TIME-001", "Timestamp shifted", Meaning, Major, "A tolerance-mode timestamp is outside its tolerance (whole-hour shifts are flagged as probable time-zone errors).", InaccAlteration},
	{"TIME-002", "Timestamp precision reduced", Cosmetic, Minor, "A timestamp equals ground truth truncated to a coarser precision.", InaccAlteration},
	{"CAPT-001", "Captured value unstable", Identity, Major, "A value captured at seed time (server-assigned) differs in the collection.", InaccAlteration},
	{"ID-001", "Provider ID changed", Identity, Major, "An item matched by its marker but not by the provider ID recorded at seed time.", InaccAssociation},
	{"FIELD-001", "Field missing", Meaning, Major, "A compared field is absent or empty in the collected item.", Incompleteness},
	{"STRUCT-001", "Raw schema changed", Structure, Minor, "The JSON paths/types of raw responses differ from the baseline fingerprint.", Misinterpretation},
	{"ORDER-001", "Order changed", Structure, Minor, "The kind is declared ordered and the collection order differs from creation order.", InaccAssociation},
	{"XPORT-001", "Degraded transport", Transport, Info, "Throttling (429) or server errors (5xx) occurred during collection.", NotAnError},
	// Cross-path rules (rs-1.5.0, ADR-0017): they compare the two pre-registered official paths of a
	// dual-path run with each other; they cannot fire in a single-path run.
	{"XPATH-001", "Paths disagree on presence", Completeness, Major, "An item or child object in scope is returned by one pre-registered official path and not by the other, and the miss is not covered by a documented known limitation.", Incompleteness},
	{"XPATH-002", "Paths disagree on a value", Meaning, Minor, "An item or child object returned by both official paths has different canonical values for a compared field.", InaccAlteration},
}

// Rules returns a copy of the rule catalogue in ID order.
func Rules() []Rule { return append([]Rule(nil), rules...) }

// RuleByID returns the rule with the given ID.
func RuleByID(id string) (Rule, bool) {
	for _, r := range rules {
		if r.ID == id {
			return r, true
		}
	}
	return Rule{}, false
}
