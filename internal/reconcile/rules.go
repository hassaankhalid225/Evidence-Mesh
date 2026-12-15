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

// Rule describes one reconciliation rule.
type Rule struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Class     Class    `json:"class"`
	Severity  Severity `json:"severity"`
	FiresWhen string   `json:"firesWhen"`
}

// RuleSetVersion identifies this rule catalogue. Bump it whenever a rule's behaviour changes;
// it is recorded in every manifest.
const RuleSetVersion = "rs-1.0.0"

var rules = []Rule{
	{"COMP-001", "Missing item", Completeness, Critical, "An expected item has no match in the collection."},
	{"COMP-002", "Unexpected item", Completeness, Minor, "A collected item (or child) in scope matches no expected item."},
	{"COMP-003", "Duplicate item", Completeness, Major, "More than one collected item (or child) matches the same expected key."},
	{"COMP-004", "Missing child", Completeness, Critical, "An expected attachment, version or reaction is absent from a matched item."},
	{"COMP-005", "Page-boundary loss pattern", Completeness, Critical, "Two or more missing items in a container all sit at page-boundary positions of the expected order."},
	{"COMP-006", "Count mismatch", Completeness, Major, "The provider-reported total for a container differs from the number of items collected."},
	{"MEAN-001", "Content changed", Meaning, Critical, "An exact or normalized field differs from ground truth."},
	{"MEAN-002", "Edit state or history lost", Meaning, Critical, "The edit flag or prior versions the provider is declared to expose are missing or wrong."},
	{"MEAN-003", "Deletion state wrong", Meaning, Critical, "A deleted item is returned as live, a live item is flagged deleted, or a deleted item is returned when not requested."},
	{"MEAN-004", "Child content changed", Meaning, Critical, "A child's content hash or size differs from ground truth."},
	{"MEAN-005", "Wrong container", Meaning, Major, "An item was collected from a different container than ground truth (e.g. a move not reflected)."},
	{"MEAN-006", "Thread relationship lost", Meaning, Major, "A reply is not linked to its expected parent."},
	{"TIME-001", "Timestamp shifted", Meaning, Major, "A tolerance-mode timestamp is outside its tolerance (whole-hour shifts are flagged as probable time-zone errors)."},
	{"TIME-002", "Timestamp precision reduced", Cosmetic, Minor, "A timestamp equals ground truth truncated to a coarser precision."},
	{"CAPT-001", "Captured value unstable", Identity, Major, "A value captured at seed time (server-assigned) differs in the collection."},
	{"ID-001", "Provider ID changed", Identity, Major, "An item matched by its marker but not by the provider ID recorded at seed time."},
	{"FIELD-001", "Field missing", Meaning, Major, "A compared field is absent or empty in the collected item."},
	{"STRUCT-001", "Raw schema changed", Structure, Minor, "The JSON paths/types of raw responses differ from the baseline fingerprint."},
	{"ORDER-001", "Order changed", Structure, Minor, "The kind is declared ordered and the collection order differs from creation order."},
	{"XPORT-001", "Degraded transport", Transport, Info, "Throttling (429) or server errors (5xx) occurred during collection."},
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
