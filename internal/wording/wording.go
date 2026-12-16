// Package wording enforces the product's wording rules on every text EvidenceMesh sends out
// (PRD FR-EVD-12, "Forbidden-terms lint across packs, reports, feed items and alerts").
//
// It has no dependencies inside the module, so every package that renders outward text (reports,
// alerts, feeds, Change Events, customer templates) can apply the same lint at render time.
package wording

import (
	"encoding/json"
	"html"
	"regexp"
	"sort"
	"strings"
)

// ForbiddenTerms are words EvidenceMesh output must not use about itself or a customer's method
// (docs/product/02-PRD.md, "Wording rules"). Verbatim quotations and explicit negations are allowed.
var ForbiddenTerms = []string{
	"validated", "certified", "compliant", "admissible", "court-approved", "court-ready", "guaranteed",
}

// Violation is one forbidden term used affirmatively.
type Violation struct {
	Term     string `json:"term"`
	Sentence string `json:"sentence"`
}

var (
	tagRE      = regexp.MustCompile(`(?s)<[^>]*>`)
	paraRE     = regexp.MustCompile(`\n[ \t]*\n`)
	endRE      = regexp.MustCompile(`[.!?]+(\s|$)`)
	blockRE    = regexp.MustCompile(`(?i)</?(p|div|li|tr|td|th|h[1-6]|br|section|table)[^>]*>`)
	quoteRE    = regexp.MustCompile(`"[^"]*"|“[^”]*”|` + "`[^`]*`")
	negationRE = regexp.MustCompile(`(?i)\b(not|no|never|nor|without|cannot|isn't|doesn't|don't|aren't|neither)\b`)
	termREs    = func() map[string]*regexp.Regexp {
		m := map[string]*regexp.Regexp{}
		for _, t := range ForbiddenTerms {
			m[t] = regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(t) + `\b`)
		}
		return m
	}()
	urlRE = regexp.MustCompile(`^https?://\S*$`)
)

// LintText checks plain text (or Markdown). A term is allowed inside a quotation ("…", “…”, or
// `code`) or when a negation word appears earlier in the same sentence.
func LintText(text string) []Violation {
	var out []Violation
	for _, s := range sentences(text) {
		unquoted := quoteRE.ReplaceAllStringFunc(s, func(q string) string { return strings.Repeat(" ", len(q)) })
		for _, t := range ForbiddenTerms {
			for _, loc := range termREs[t].FindAllStringIndex(unquoted, -1) {
				if negationRE.MatchString(unquoted[:loc[0]]) {
					continue
				}
				out = append(out, Violation{Term: t, Sentence: strings.TrimSpace(s)})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Term < out[j].Term })
	return out
}

// sentences splits Markdown/plain text: blank lines end paragraphs, single line breaks do not,
// and a sentence ends at ., ! or ? followed by whitespace (so "97.4.10" is not split).
func sentences(text string) []string {
	var out []string
	for _, para := range paraRE.Split(text, -1) {
		para = strings.ReplaceAll(para, "\n", " ")
		start := 0
		for _, loc := range endRE.FindAllStringIndex(para, -1) {
			out = append(out, para[start:loc[1]])
			start = loc[1]
		}
		if start < len(para) {
			out = append(out, para[start:])
		}
	}
	return out
}

// LintHTML strips tags and entities, then applies LintText. Block-level tags end a sentence.
func LintHTML(doc string) []Violation {
	doc = blockRE.ReplaceAllString(doc, "\n\n")
	return LintText(html.UnescapeString(tagRE.ReplaceAllString(doc, " ")))
}

// LintJSON applies LintText to every string value of a JSON document, each as its own paragraph.
// Values that are a bare http(s) URL are not prose and are skipped (an HTML rendering of the same
// document shows them only as link targets, which LintHTML does not read either). Values under an
// object key listed in skip (at any depth, with everything below them) are skipped too: callers
// use it for verbatim third-party text, which the wording rules allow as quotation. Object keys
// themselves are not checked. The result does not depend on key order.
func LintJSON(b []byte, skip ...string) []Violation {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return []Violation{{Term: "invalid JSON", Sentence: err.Error()}}
	}
	skipped := map[string]bool{}
	for _, k := range skip {
		skipped[k] = true
	}
	var texts []string
	var walk func(any)
	walk = func(x any) {
		switch y := x.(type) {
		case string:
			if !urlRE.MatchString(y) {
				texts = append(texts, y)
			}
		case []any:
			for _, e := range y {
				walk(e)
			}
		case map[string]any:
			for k, e := range y {
				if !skipped[k] {
					walk(e)
				}
			}
		}
	}
	walk(v)
	sort.Strings(texts) // map iteration order must not change the result
	return LintText(strings.Join(texts, "\n\n"))
}

// Error is returned by a renderer that refuses output breaking the wording rules. What names the
// output (for example "alert", "drift feed").
type Error struct {
	What       string
	Violations []Violation
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.What + ": forbidden wording (PRD FR-EVD-12):")
	for i, v := range e.Violations {
		if i > 0 {
			b.WriteString(";")
		}
		b.WriteString(" " + `"` + v.Term + `" in "` + v.Sentence + `"`)
	}
	return b.String()
}

// Check returns an *Error naming what when vs is not empty, else nil.
func Check(what string, vs []Violation) error {
	if len(vs) == 0 {
		return nil
	}
	return &Error{What: what, Violations: vs}
}
