package templates

import (
	"bytes"
	"fmt"
	"strings"
)

var mdEscaper = strings.NewReplacer(`\`, `\\`, "`", "\\`", `*`, `\*`, `_`, `\_`, `[`, `\[`, `]`, `\]`, `<`, `&lt;`, `>`, `&gt;`, `|`, `\|`, `#`, `\#`)

// mdText escapes Markdown punctuation. Code spans written as `...` in guidance are kept.
func mdText(s string) string {
	parts := strings.Split(s, "`")
	for i := range parts {
		if i%2 == 0 {
			parts[i] = mdEscaper.Replace(parts[i])
		}
	}
	return strings.Join(parts, "`")
}

// mdCell is mdText for a table cell: line breaks become <br>.
func mdCell(s string) string {
	return strings.ReplaceAll(mdText(s), "\n", "<br>")
}

// quoted wraps third-party text in quotation marks. Inner double quotes become single quotes so
// that the quotation stays one quotation for readers and for the wording lint.
func quoted(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, `"`, `'`), "“", "'"), "”", "'") + `"`
}

// RenderMarkdown renders a template as Markdown (GitHub-flavoured tables). It refuses a template
// that fails Validate or Lint.
func RenderMarkdown(d *Document) ([]byte, error) {
	if err := Check(d); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "# %s\n\n", mdText(d.Title))
	if d.Subtitle != "" {
		fmt.Fprintf(&b, "_%s_\n\n", mdText(d.Subtitle))
	}
	fmt.Fprintf(&b, "> **%s**\n>\n", mdText(d.Notice))
	fmt.Fprintf(&b, "> %s: %s\n\n", mdText(d.ThirdParty.Cite), mdText(quoted(d.ThirdParty.Text)))
	fmt.Fprintf(&b, "Template set %s, template `%s`. Customer entries are empty for you to complete. "+
		"Facts were copied by EvidenceMesh from verified records.\n\n", SetVersion, d.ID)
	for _, s := range d.Sections {
		fmt.Fprintf(&b, "## %s\n\n", mdText(s.Heading))
		for _, blk := range s.Blocks {
			switch blk := blk.(type) {
			case Para:
				fmt.Fprintf(&b, "%s\n\n", mdText(blk.Text))
			case Sub:
				fmt.Fprintf(&b, "### %s\n\n", mdText(blk.Text))
			case Bullets:
				for _, it := range blk.Items {
					fmt.Fprintf(&b, "- %s\n", mdText(it))
				}
				b.WriteString("\n")
			case Quote:
				fmt.Fprintf(&b, "> %s\n> (%s)\n\n", mdText(quoted(blk.Text)), mdText(blk.Cite))
			case Fields:
				mdFields(&b, blk)
			case Table:
				mdTable(&b, blk)
			}
		}
	}
	return b.Bytes(), nil
}

func mdFields(b *bytes.Buffer, f Fields) {
	facts, entries := 0, 0
	for _, r := range f.Rows {
		if r.Origin == Fact {
			facts++
		} else {
			entries++
		}
	}
	switch {
	case entries == 0:
		b.WriteString("| Fact | Value copied from verified EvidenceMesh records |\n|---|---|\n")
	case facts == 0:
		b.WriteString("| Field | Customer entry |\n|---|---|\n")
	default:
		b.WriteString("| Field | Fact or customer entry |\n|---|---|\n")
	}
	for _, r := range f.Rows {
		label := "**" + mdCell(r.Label) + "**"
		if r.Hint != "" {
			label += "<br>_" + mdCell(r.Hint) + "_"
		}
		value := ""
		switch {
		case r.Origin == Fact && r.Verbatim:
			value = mdCell(quoted(r.Value))
		case r.Origin == Fact:
			value = mdCell(r.Value)
		}
		fmt.Fprintf(b, "| %s | %s |\n", label, value)
	}
	b.WriteString("\n")
}

func mdTable(b *bytes.Buffer, t Table) {
	heads := make([]string, len(t.Columns))
	seps := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		heads[i] = mdCell(c.Header)
		if c.Origin == Entry {
			heads[i] += " _(customer entry)_"
		}
		seps[i] = "---"
	}
	fmt.Fprintf(b, "| %s |\n| %s |\n", strings.Join(heads, " | "), strings.Join(seps, " | "))
	for _, r := range t.Rows {
		cells := make([]string, len(r.Cells))
		for i, c := range r.Cells {
			cells[i] = mdCell(c)
			if r.Example && c != "" {
				cells[i] = "_" + cells[i] + "_"
			}
		}
		fmt.Fprintf(b, "| %s |\n", strings.Join(cells, " | "))
	}
	b.WriteString("\n")
}
