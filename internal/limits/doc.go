package limits

import (
	"fmt"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/model"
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
		b.WriteString("| ID | Provider | Rule | Kind | Field | API path | Reason | Source | First observed |\n|---|---|---|---|---|---|---|---|---|\n")
		for _, l := range all {
			field := l.Field
			if field == "" {
				field = "(any)"
			}
			fmt.Fprintf(&b, "| `%s` | %s | %s | `%s` | %s | `%s` | %s | <%s> (accessed %s) | %s |\n", l.ID, l.Provider, l.Rule, l.Kind, field,
				esc.Replace(l.APIPath), esc.Replace(l.Reason), l.Source, l.AccessDate, firstObserved(l.FirstObserved))
		}
		b.WriteString("\n")
	}
	if caps := Caps(); len(caps) > 0 {
		b.WriteString("Entries of type `cap` (count caps, PRD FR-FIX-05). A cap states what a probe " +
			"collection must return (`page`: every item, later pages behind a continuation; `listing`: the first N items only) and " +
			"names the probe fixture that seeds cap-1, cap and cap+1 items. A `listing` cap also generates a COMP-001 limitation " +
			"for the items beyond it, which a plan registers when its collector sends the capped request (rule set rs-1.4.0 and " +
			"later, PRD FR-ENG-04); a `page` cap generates none. Collector `none`: no collector of this build sends the " +
			"capped request yet, so the probe is defined but cannot run and no plan registers the cap.\n\n")
		b.WriteString("| ID | Provider | Kind (container) | Request | Cap | Behaviour | Collector | Probe | Description | Source | First observed | UNVERIFIED |\n|---|---|---|---|---|---|---|---|---|---|---|---|\n")
		for _, c := range caps {
			src := "<" + c.Source + "> (accessed " + c.AccessDate + ")"
			if c.AccessDate == "" {
				src = "`" + c.Source + "`"
			}
			recipe, unv := c.Recipe, c.Unverified
			if recipe == "" {
				recipe = "none"
			}
			if unv == "" {
				unv = "-"
			}
			fmt.Fprintf(&b, "| `%s` | %s | `%s` (`%s`) | `%s` | %d | `%s` | %s | `%s` | %s | %s | %s | %s |\n",
				c.ID, c.Provider, c.Kind, c.ContainerKind, esc.Replace(c.API), c.Items, c.Behaviour, recipe, c.Probe, esc.Replace(c.Description), src,
				firstObserved(c.FirstObserved), esc.Replace(unv))
		}
		b.WriteString("\n")
	}
	b.WriteString("| Provider | Limitations | Documented caveats that are not limitations |\n|---|---|---|\n")
	for _, p := range Providers() {
		fmt.Fprintf(&b, "| %s | %d | `%s` |\n", p.Name, len(p.Limitations), p.Caveats)
	}
	return b.String(), nil
}

// firstObserved renders a first-observed value (PRD FR-ENG-05).
func firstObserved(s string) string {
	if s == model.NotObserved {
		return "not observed (no live test tenant yet)"
	}
	return s
}
