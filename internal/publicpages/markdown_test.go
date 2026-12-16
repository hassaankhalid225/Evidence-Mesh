package publicpages

import (
	"strings"
	"testing"
)

func TestInline(t *testing.T) {
	r := &mdRenderer{ids: map[string]int{}}
	for in, want := range map[string]string{
		"**bold** and *em* and _em_":           "<strong>bold</strong> and <em>em</em> and <em>em</em>",
		"SEED_INCOMPLETE and snake_case_name":  "SEED_INCOMPLETE and snake_case_name",
		"`a <b> & c` <x>":                      "<code>a &lt;b&gt; &amp; c</code> &lt;x&gt;",
		`\*literal\* and \| and \\`:            `*literal* and | and \`,
		"*X\\**":                               "<em>X*</em>",
		"Σ<sub>r∈C</sub> *M*(r)":               "Σ<sub>r∈C</sub> <em>M</em>(r)",
		"period [*from*, *to*]":                "period [<em>from</em>, <em>to</em>]",
		"see [the doc](https://e.example/a?b)": `see <a href="https://e.example/a?b" rel="noopener noreferrer">the doc</a>`,
		"<https://e.example/x>":                `<a href="https://e.example/x" rel="noopener noreferrer">https://e.example/x</a>`,
		"a * b and 2 * 3":                      "a * b and 2 * 3",
		`quote "x" & <y>`:                      "quote &#34;x&#34; &amp; &lt;y&gt;",
		"**bold _and em_**":                    "<strong>bold <em>and em</em></strong>",
	} {
		got, err := r.inline(in)
		if err != nil || got != want {
			t.Errorf("inline(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"`unclosed", "*unclosed", "**a *b** c*", "[x](http://insecure.example)", "[x](relative.md)", "![img](https://e.example/i.png)", "[ref][1]",
	} {
		if got, err := r.inline(in); err == nil {
			t.Errorf("inline(%q) accepted: %q", in, got)
		}
	}
}

func TestBlocksRefused(t *testing.T) {
	for name, src := range map[string]string{
		"no title":          "Text first.\n",
		"two titles":        "# A\n\n# B\n",
		"html block":        "# A\n\n<div>x</div>\n",
		"html comment":      "# A\n\n<!-- c -->\n",
		"setext":            "# A\n\nTitle\n=====\n",
		"thematic break":    "# A\n\n---\n",
		"nested list":       "# A\n\n- a\n  - b\n",
		"two paragraphs":    "# A\n\n1. a\n\n   more\n",
		"indented code":     "# A\n\n    code\n",
		"unclosed fence":    "# A\n\n```\ncode\n",
		"fence info":        "# A\n\n```go\nx\n```\n",
		"deep heading":      "# A\n\n##### deep\n",
		"table no sep":      "# A\n\n| a | b |\n| c | d |\n",
		"table cell count":  "# A\n\n| a | b |\n|---|---|\n| c |\n",
		"malformed heading": "# A\n\n#nospace\n",
	} {
		if _, err := renderMarkdown(src); err == nil {
			t.Errorf("%s: accepted", name)
		} else if !strings.Contains(err.Error(), "markdown") {
			t.Errorf("%s: error does not name the line: %v", name, err)
		}
	}
}

func TestBlocks(t *testing.T) {
	doc, err := renderMarkdown("# Title *x*\n\n## A b\n\n## A b\n\n- one\n- two\n\n1. first\n   cont\n7a. second\n\n> q\n> **b**\n")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Title != "Title x" {
		t.Errorf("title %q", doc.Title)
	}
	want := "<h2 id=\"a-b\">A b</h2>\n<h2 id=\"a-b-2\">A b</h2>\n<ul>\n<li>one</li>\n<li>two</li>\n</ul>\n" +
		"<ol class=\"steps\">\n<li><span class=\"marker\">1.</span> first\ncont</li>\n<li><span class=\"marker\">7a.</span> second</li>\n</ol>\n" +
		"<blockquote>\n<p>q\n<strong>b</strong></p>\n</blockquote>\n"
	if doc.Body != want {
		t.Errorf("body:\n%s\nwant:\n%s", doc.Body, want)
	}
}
