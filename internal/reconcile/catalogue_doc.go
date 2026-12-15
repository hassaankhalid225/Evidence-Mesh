package reconcile

import (
	"fmt"
	"strings"
)

// Markers delimiting the generated rule table in docs/architecture/RULES.md.
const (
	DocBegin = "<!-- BEGIN GENERATED RULE TABLE (emctl rules) -->"
	DocEnd   = "<!-- END GENERATED RULE TABLE -->"
)

// CatalogueMarkdown renders the rule catalogue as the Markdown table embedded in RULES.md. A test
// keeps the document byte-identical to this output, so documentation cannot drift from code.
func CatalogueMarkdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Rule set **`%s`**.\n\n", RuleSetVersion)
	b.WriteString("| ID | Name | Fires when | Class | Severity | Error category |\n|---|---|---|---|---|---|\n")
	for _, r := range rules {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n", r.ID, r.Name, strings.ReplaceAll(r.FiresWhen, "|", "\\|"), r.Class, r.Severity, r.Category)
	}
	return b.String()
}
