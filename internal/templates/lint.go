package templates

import (
	"regexp"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/report"
)

// ValidityTerms is EvidenceMesh-authored validity language that a template must not contain
// (FR-EVD-10 acceptance: "lint fails if a template contains EvidenceMesh-authored validity
// language"). They extend report.ForbiddenTerms. As there, a term is allowed inside a quotation or
// after a negation in the same sentence ("EvidenceMesh does not state that any method is valid").
var ValidityTerms = []string{
	`valid`, `validity`, `fit for purpose`, `fit for the intended purpose`, `fit for use`, `fit for the intended use`,
	`fitness for`, `approved`, `reliable`, `reliably`, `accurate`, `accurately`, `suitable`, `suitability`,
	`meets the requirements`, `meets the end-user requirements`, `meets your requirements`,
}

var (
	lintQuoteRE    = regexp.MustCompile(`"[^"]*"|“[^”]*”|` + "`[^`]*`")
	lintParaRE     = regexp.MustCompile(`\n[ \t]*\n`)
	lintEndRE      = regexp.MustCompile(`[.!?]+(\s|$)`)
	lintNegationRE = regexp.MustCompile(`(?i)\b(not|no|never|nor|without|cannot|isn't|doesn't|don't|aren't|neither)\b`)
	validityREs    = func() []*regexp.Regexp {
		out := make([]*regexp.Regexp, len(ValidityTerms))
		for i, t := range ValidityTerms {
			out[i] = regexp.MustCompile(`(?i)\b` + strings.ReplaceAll(regexp.QuoteMeta(t), " ", `\s+`) + `\b`)
		}
		return out
	}()
)

// Problem is one wording-rule violation in a template.
type Problem struct {
	Where    string `json:"where"`
	Term     string `json:"term"`
	Sentence string `json:"sentence"`
}

// LintValidity returns affirmative validity language in EvidenceMesh-authored text.
func LintValidity(text string) []report.Violation {
	text = lintQuoteRE.ReplaceAllStringFunc(text, func(q string) string { return strings.Repeat(" ", len(q)) })
	var out []report.Violation
	for _, para := range lintParaRE.Split(text, -1) {
		para = strings.ReplaceAll(para, "\n", " ")
		var sents []string
		start := 0
		for _, loc := range lintEndRE.FindAllStringIndex(para, -1) {
			sents = append(sents, para[start:loc[1]])
			start = loc[1]
		}
		if start < len(para) {
			sents = append(sents, para[start:])
		}
		for _, s := range sents {
			for i, re := range validityREs {
				for _, loc := range re.FindAllStringIndex(s, -1) {
					if lintNegationRE.MatchString(s[:loc[0]]) {
						continue
					}
					out = append(out, report.Violation{Term: ValidityTerms[i], Sentence: strings.TrimSpace(s)})
				}
			}
		}
	}
	return out
}

// Lint applies the product wording rules (report.LintText, FR-EVD-12) and the validity-language
// rule (LintValidity, FR-EVD-10) to every EvidenceMesh-authored string of a template: title,
// notice, headings, guidance, labels, hints, column headers, guide labels, example rows and
// non-verbatim facts. Quotations of standards and verbatim third-party facts are not
// EvidenceMesh-authored and are not checked for validity language.
func Lint(d *Document) []Problem {
	var out []Problem
	check := func(where, s string) {
		if s == "" {
			return
		}
		for _, v := range report.LintText(s) {
			out = append(out, Problem{Where: where, Term: v.Term, Sentence: v.Sentence})
		}
		for _, v := range LintValidity(s) {
			out = append(out, Problem{Where: where, Term: v.Term, Sentence: v.Sentence})
		}
	}
	check(d.ID+" / title", d.Title)
	check(d.ID+" / subtitle", d.Subtitle)
	check(d.ID+" / notice", d.Notice)
	for _, s := range d.Sections {
		where := d.ID + " / " + s.Heading
		check(where, s.Heading)
		for _, b := range s.Blocks {
			switch b := b.(type) {
			case Para:
				check(where, b.Text)
			case Sub:
				check(where, b.Text)
			case Bullets:
				for _, it := range b.Items {
					check(where, it)
				}
			case Quote:
				// Verbatim quotation of a standard: only the citation is ours.
				check(where+" (citation)", b.Cite)
			case Fields:
				for _, f := range b.Rows {
					check(where, f.Label)
					check(where, f.Hint)
					if !f.Verbatim {
						check(where+" / "+f.Label, f.Value)
					}
				}
			case Table:
				for _, c := range b.Columns {
					check(where, c.Header)
				}
				for _, r := range b.Rows {
					for j, cell := range r.Cells {
						if r.Example || (j < len(b.Columns) && b.Columns[j].Origin != Entry) {
							check(where, cell)
						}
					}
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Where < out[j].Where })
	return out
}
