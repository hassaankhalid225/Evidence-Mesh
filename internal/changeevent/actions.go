package changeevent

// RecommendedActions holds one non-prescriptive sentence per rule ID of the catalogue (PRD UJ-2
// step 7). Each is a suggestion for the customer's own review: it starts with "Consider", names
// what to look at in the customer's own collections, and never says that the customer's method is
// invalid, unfit or must stop being used. TestRecommendedActions checks that every rule of the
// catalogue has exactly one, that each is one sentence, and that each passes the wording lint.
var RecommendedActions = map[string]string{
	"COMP-001": "Consider checking whether collections made with this recipe since this drift was first seen may lack items " +
		"like the one named, and recording your assessment of the change.",
	"COMP-002": "Consider reviewing whether collections made with this recipe since this drift was first seen may include " +
		"items outside the requested scope, and whether your review process would identify them.",
	"COMP-003": "Consider reviewing whether collections made with this recipe since this drift was first seen may hold " +
		"duplicate items, and whether your processing removes or reports them.",
	"COMP-004": "Consider checking whether attachments, versions or reactions of items collected with this recipe since " +
		"this drift was first seen may be absent, and recording your assessment of the change.",
	"COMP-005": "Consider reviewing collections made with this recipe since this drift was first seen for items lost at " +
		"page boundaries, for example by comparing item counts per container with another source.",
	"COMP-006": "Consider comparing the provider-reported totals with the number of items collected in your own recent " +
		"collections made with this recipe.",
	"MEAN-001": "Consider reviewing whether values of the field named in the signature may differ from the source in " +
		"collections made with this recipe since this drift was first seen.",
	"MEAN-002": "Consider reviewing whether edit flags or prior versions may be missing in collections made with this " +
		"recipe since this drift was first seen, where your casework relies on edit history.",
	"MEAN-003": "Consider reviewing how deleted items are represented in collections made with this recipe since this " +
		"drift was first seen, where your casework relies on deletion state.",
	"MEAN-004": "Consider re-checking the hashes and sizes of attachments or other child content collected with this " +
		"recipe since this drift was first seen.",
	"MEAN-005": "Consider reviewing whether the container (for example the folder or channel) recorded for items " +
		"collected with this recipe since this drift was first seen may differ from the source.",
	"MEAN-006": "Consider reviewing whether links between replies and their parents may be missing in collections made " +
		"with this recipe since this drift was first seen, where your casework relies on threads.",
	"TIME-001": "Consider reviewing timestamps in collections made with this recipe since this drift was first seen for " +
		"shifts, including whole-hour shifts that suggest a time-zone error.",
	"TIME-002": "Consider whether the reduced timestamp precision observed matters for timelines you build from " +
		"collections made with this recipe.",
	"CAPT-001": "Consider reviewing whether values the provider assigned when items were created may differ in " +
		"collections made with this recipe since this drift was first seen.",
	"ID-001": "Consider reviewing whether processes that match items across collections by provider ID are affected for " +
		"collections made with this recipe since this drift was first seen.",
	"FIELD-001": "Consider reviewing whether the field named in the signature may be absent or empty in collections made " +
		"with this recipe since this drift was first seen.",
	"STRUCT-001": "Consider reviewing whether tools that parse the provider's raw responses still read the changed parts " +
		"as you expect, since a structure change alone may leave collected content unchanged.",
	"ORDER-001": "Consider whether item order matters for your use of collections made with this recipe, since the " +
		"order observed differs from the order of creation.",
	"XPORT-001": "Consider reviewing provider throttling and server errors in the period, and repeating the collection " +
		"where they coincide with your own collections.",
	"XPATH-001": "Consider checking which of the two official paths your own collections use, since one path returned " +
		"the item or attachment named in the signature and the other did not.",
	"XPATH-002": "Consider checking which of the two official paths your own collections use, since the two paths " +
		"returned different values for the field named in the signature.",
}

// RecommendedActionNote is printed with every recommended action.
const RecommendedActionNote = "A suggestion for the customer's own review, fixed per rule and the same for every customer. " +
	"It is not an assessment of the customer's method and decides nothing."

// recommendedActionUnknown is used for a rule ID this build's catalogue does not hold.
const recommendedActionUnknown = "Consider looking up this rule ID in the rule catalogue of the rule set that recorded it, " +
	"and reviewing your own collections with that description in mind."

// RecommendedActionFor returns the recommended action of a rule ID.
func RecommendedActionFor(rule string) string {
	if s, ok := RecommendedActions[rule]; ok {
		return s
	}
	return recommendedActionUnknown
}
