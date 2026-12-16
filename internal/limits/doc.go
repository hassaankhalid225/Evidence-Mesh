package limits

import (
	"fmt"
	"strings"
)

// Markers delimiting the generated registry in docs/methodology/LIMITATIONS.md.
const (
	DocBegin = "<!-- BEGIN GENERATED LIMITATIONS REGISTRY (emctl limitations) -->"
	DocEnd   = "<!-- END GENERATED LIMITATIONS REGISTRY -->"
)

// Markdown renders the registry as the Markdown embedded in LIMITATIONS.md. A test keeps the
// document byte-identical to this output.
func Markdown() (string, error) {
	h, err := Hash()
	if err != nil {
		return "", err
	}
	esc := strings.NewReplacer("|", "\\|", "\n", " ")
	var b strings.Builder
	fmt.Fprintf(&b, "Registry **`%s`**, content hash `%s`.\n\n", Version, h)
	all := All()
	if len(all) > 0 {
		b.WriteString("| ID | Provider | Rule | Kind | Field | Reason | Source |\n|---|---|---|---|---|---|---|\n")
		for _, l := range all {
			field := l.Field
			if field == "" {
				field = "(any)"
			}
			fmt.Fprintf(&b, "| `%s` | %s | %s | `%s` | %s | %s | <%s> |\n", l.ID, l.Provider, l.Rule, l.Kind, field, esc.Replace(l.Reason), l.Source)
		}
		b.WriteString("\n")
	}
	b.WriteString("| Provider | Limitations | Documented caveats that are not limitations |\n|---|---|---|\n")
	for _, p := range Providers() {
		fmt.Fprintf(&b, "| %s | %d | `%s` |\n", p.Name, len(p.Limitations), p.Caveats)
	}
	return b.String(), nil
}
