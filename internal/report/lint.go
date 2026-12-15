// Package report renders human-readable validation reports from verified evidence packs and
// enforces the product's wording rules (PRD FR-EVD-12).
package report

import (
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
