package changeevent

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/report"
	"github.com/hassaankhalid225/evidence-mesh/internal/templates"
)

//go:embed change-event-v1.schema.json
var schemaJSON []byte

// Schema returns the JSON Schema (draft 2020-12) of change-event/v1. The API's OpenAPI document
// holds the same schema under components/schemas (ChangeEvent*), checked by a test in
// internal/api.
func Schema() []byte { return append([]byte(nil), schemaJSON...) }

// FileStem is the file name (without extension) of an event's JSON and HTML.
func FileStem(ev *ChangeEvent) string { return "change-event-" + ev.ID }

// authored returns every EvidenceMesh-authored string of the event, with where it is. Verbatim
// third-party text (the linker's name and rationale, provider change titles) and identifiers
// supplied by the operator or the provider (stream, signature, IDs, hashes) are not ours and are
// not included.
func authored(ev *ChangeEvent) map[string]string {
	out := map[string]string{
		"notice":                       ev.Notice,
		"source.ledger.verification":   ev.Source.Ledger.Verification,
		"source.runPacks.detail":       ev.Source.RunPacks.Detail,
		"whatChanged.rule.name":        ev.WhatChanged.Rule.Name,
		"whatChanged.rule.firesWhen":   ev.WhatChanged.Rule.FiresWhen,
		"status.meaning":               ev.Status.Meaning,
		"status.age":                   ev.Status.Age,
		"configuration.question":       ev.Configuration.Question,
		"configuration.detail":         ev.Configuration.Detail,
		"providerChanges.detail":       ev.ProviderChanges.Detail,
		"recommendedAction.text":       ev.RecommendedAction.Text,
		"recommendedAction.note":       ev.RecommendedAction.Note,
		"customerDecisions.note":       ev.CustomerDecisions.Note,
		"classification.severity":      ev.Classification.Severity,
		"classification.class":         ev.Classification.Class,
		"classification.errorCategory": ev.Classification.ErrorCategory,
		"configuration.answer":         ev.Configuration.Answer,
		"providerChanges.state":        ev.ProviderChanges.State,
		"status.current":               ev.Status.Current,
	}
	for _, f := range customerFields(ev.CustomerDecisions) {
		out["customerDecisions."+f.name+".label"] = f.Label
		out["customerDecisions."+f.name+".reference"] = f.Reference
	}
	return out
}

// Lint applies the product wording rules to every EvidenceMesh-authored string of the event: the
// forbidden terms of the reports (report.LintText, FR-EVD-12) and the validity language of the
// customer templates (templates.LintValidity, FR-EVD-10). It returns the violations, sorted.
func Lint(ev *ChangeEvent) []templates.Problem {
	var out []templates.Problem
	for where, s := range authored(ev) {
		for _, v := range report.LintText(s) {
			out = append(out, templates.Problem{Where: where, Term: v.Term, Sentence: v.Sentence})
		}
		for _, v := range templates.LintValidity(s) {
			out = append(out, templates.Problem{Where: where, Term: v.Term, Sentence: v.Sentence})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Where != out[j].Where {
			return out[i].Where < out[j].Where
		}
		return out[i].Term < out[j].Term
	})
	return out
}

func check(ev *ChangeEvent) error {
	if err := Validate(ev); err != nil {
		return err
	}
	if p := Lint(ev); len(p) > 0 {
		return fmt.Errorf("changeevent: wording rules violated in %s: %q in %q", p[0].Where, p[0].Term, p[0].Sentence)
	}
	return nil
}

// JSON is the canonical JSON of the event: indented with two spaces, fields in struct order, map
// keys sorted, one trailing newline. It refuses an event that fails Validate or Lint.
func JSON(ev *ChangeEvent) ([]byte, error) {
	if err := check(ev); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(ev, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

type namedField struct {
	name string
	CustomerField
}

// customerFields lists the customer-decision fields in struct order.
func customerFields(cd CustomerDecisions) []namedField {
	var out []namedField
	v := reflect.ValueOf(cd)
	for i := 0; i < v.NumField(); i++ {
		if f, ok := v.Field(i).Interface().(CustomerField); ok {
			out = append(out, namedField{v.Type().Field(i).Tag.Get("json"), f})
		}
	}
	return out
}

// configRow is one component of the configuration fingerprint comparison.
type configRow struct {
	Component, Baseline, FirstSeen string
	Changed                        bool
}

func configRows(c Configuration) []configRow {
	keys := map[string]bool{}
	for k := range c.FirstSeen.Components {
		keys[k] = true
	}
	if c.Baseline != nil {
		for k := range c.Baseline.Components {
			keys[k] = true
		}
	}
	changed := map[string]bool{}
	for _, k := range c.Changed {
		changed[k] = true
	}
	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]configRow, 0, len(names))
	for _, k := range names {
		r := configRow{Component: k, FirstSeen: c.FirstSeen.Components[k], Changed: changed[k]}
		if c.Baseline != nil {
			r.Baseline = c.Baseline.Components[k]
		}
		out = append(out, r)
	}
	return out
}

var answerLabel = map[string]string{
	ConfigUnchanged:   "No change on our side",
	ConfigChanged:     "Our configuration changed",
	ConfigNotCompared: "Not compared",
}

var htmlFuncs = template.FuncMap{
	"join":           strings.Join,
	"customerFields": customerFields,
	"configRows":     configRows,
	"answerLabel":    func(a string) string { return answerLabel[a] },
	"short": func(s string) string {
		if len(s) > 16 {
			return s[:16] + "…"
		}
		return s
	},
}

// scrubbed returns a copy of the event with every string that is not EvidenceMesh-authored
// (verbatim third-party text and identifiers) replaced by a neutral placeholder, for the HTML lint.
func scrubbed(ev *ChangeEvent) (*ChangeEvent, error) {
	b, err := json.Marshal(ev)
	if err != nil {
		return nil, err
	}
	var c ChangeEvent
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	const x = "x"
	c.WhatChanged.Signature = x
	c.Affected = Affected{Stream: x, Provider: x, EvidenceType: x, Fixture: x, Recipe: x, Assertions: []Assertion{{x, x, x, x, x, x}}}
	for i := range c.ProviderChanges.Links {
		l := &c.ProviderChanges.Links[i]
		l.ChangeID, l.Type, l.Linker, l.Rationale = x, x, x, x
		l.Change = Change{ID: x, Source: x, Providers: []string{x}, Kind: x, Title: x}
	}
	for i := range c.Runs {
		c.Runs[i].TrustWarnings = nil // the verifier's check titles, quoted verbatim
	}
	return &c, nil
}

var (
	lintTagRE   = regexp.MustCompile(`(?s)<[^>]*>`)
	lintBlockRE = regexp.MustCompile(`(?i)</?(p|div|li|tr|td|th|h[1-6]|br|section|table|title|footer)[^>]*>`)
	lintStyleRE = regexp.MustCompile(`(?is)<style>.*?</style>`)
)

// htmlText is the visible text of a page: styles removed, block-level tags as paragraph breaks.
func htmlText(doc string) string {
	doc = lintStyleRE.ReplaceAllString(doc, "")
	doc = lintBlockRE.ReplaceAllString(doc, "\n\n")
	return html.UnescapeString(lintTagRE.ReplaceAllString(doc, " "))
}

// RenderHTML renders the event as a print-ready HTML page in the report style
// (internal/report/templates/changeevent.html.tmpl): no scripts, inline styles only. It refuses an
// event that fails Validate or Lint, and a page whose own wording breaks the rules: the page is
// rendered once with verbatim third-party text replaced, and that copy must pass report.LintHTML
// and templates.LintValidity.
func RenderHTML(ev *ChangeEvent) ([]byte, error) {
	if err := check(ev); err != nil {
		return nil, err
	}
	sc, err := scrubbed(ev)
	if err != nil {
		return nil, err
	}
	probe, err := report.ExecuteTemplate("changeevent.html.tmpl", htmlFuncs, sc)
	if err != nil {
		return nil, err
	}
	if v := report.LintHTML(string(probe)); len(v) > 0 {
		return nil, fmt.Errorf("changeevent: wording rules violated in the HTML: %q in %q", v[0].Term, v[0].Sentence)
	}
	if v := templates.LintValidity(htmlText(string(probe))); len(v) > 0 {
		return nil, fmt.Errorf("changeevent: validity language in the HTML: %q in %q", v[0].Term, v[0].Sentence)
	}
	return report.ExecuteTemplate("changeevent.html.tmpl", htmlFuncs, ev)
}
