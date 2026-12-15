package report

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// PeriodRun is one run as shown in the period report.
type PeriodRun struct {
	RunID        string
	Stream       string
	At           string
	Verdict      reconcile.Verdict
	VerdictClass string
	Findings     int    // findings that are not documented limitations
	Rules        string // rule IDs among those findings, e.g. "COMP-001 ×2, MEAN-002"
}

// PeriodStream is one stream's row in the period summary.
type PeriodStream struct {
	bundle.StreamSummary
	Quiet      bool // no run in the period
	OpenIssues int
}

// PeriodData is everything the period report shows. It is built only from a period pack that
// verified (P01–P09, and P10 when an earlier pack is given).
type PeriodData struct {
	GeneratedAt  string
	Index        bundle.Index
	Verify       *bundle.Report
	Warnings     []string
	Streams      []PeriodStream
	Runs         []PeriodRun
	Events       []drift.Event
	Open         []drift.Issue
	Gaps         []bundle.GapRef // scheduled slots without a run, as recorded in the ledger
	Totals       bundle.StreamSummary
	Continuity   string // P10 detail, empty when no earlier pack was checked
	Heads        string // P11 detail, empty when no published heads were checked
	HeadsWarning bool   // P11 passed with a warning (no head older than the pack)
	BundleTime   string
}

// ErrPeriodNotVerified is returned when a report is requested for a period pack that does not verify.
var ErrPeriodNotVerified = errors.New("report: the period pack does not verify; a report is only produced for a verified period pack")

// PeriodChecks are the optional cross-checks of a period pack.
type PeriodChecks struct {
	Previous string // an earlier period pack (P10)
	Heads    []byte // the publisher's published ledger heads (P11)
}

// BuildPeriod verifies the period pack in dir (with the optional cross-checks) and assembles the
// period report. Every number in it is taken from the verified index, which the verifier
// recomputed from the ledger, or from the verified run manifests.
func BuildPeriod(dir string, checks PeriodChecks, opts evidence.VerifyOptions, now time.Time) (*PeriodData, error) {
	rep := bundle.Verify(dir, opts)
	if checks.Previous != "" {
		rep = bundle.VerifyAfter(dir, checks.Previous, opts)
	}
	if checks.Heads != nil {
		rep.CheckPublishedHeads(dir, checks.Heads, opts)
	}
	if !rep.OK || rep.Index == nil {
		return nil, fmt.Errorf("%w:\n%s", ErrPeriodNotVerified, rep.Text())
	}
	idx := *rep.Index
	d := &PeriodData{GeneratedAt: now.UTC().Format(time.RFC3339), Index: idx, Verify: rep,
		Events: idx.DriftEvents, Open: idx.OpenIssues, Gaps: idx.Gaps, BundleTime: rep.Time.UTC().Format(time.RFC3339)}
	for _, c := range rep.Checks {
		if c.Warning {
			d.Warnings = append(d.Warnings, c.ID+" "+c.Title+": "+c.Detail)
		}
		switch c.ID {
		case "P10":
			d.Continuity = c.Detail
		case "P11":
			d.Heads, d.HeadsWarning = c.Detail, c.Warning
		}
	}
	openBy := map[string]int{}
	for _, i := range idx.OpenIssues {
		openBy[i.Stream]++
	}
	d.Totals.Stream = "All streams"
	for _, s := range idx.Summary {
		d.Streams = append(d.Streams, PeriodStream{StreamSummary: s, Quiet: s.Runs == 0, OpenIssues: openBy[s.Stream]})
		d.Totals.Runs += s.Runs
		d.Totals.Pass += s.Pass
		d.Totals.Warn += s.Warn
		d.Totals.Fail += s.Fail
		d.Totals.Inconclusive += s.Inconclusive
		d.Totals.GapSlots += s.GapSlots
	}
	manifests := map[string]*evidence.Manifest{}
	for _, rr := range rep.Runs {
		if rr.Report != nil && rr.Report.Manifest != nil {
			manifests[rr.RunID] = rr.Report.Manifest
		}
	}
	for _, r := range idx.Runs {
		pr := PeriodRun{RunID: r.RunID, Stream: r.Stream, At: r.At, Verdict: r.Verdict, VerdictClass: strings.ToLower(string(r.Verdict))}
		if m := manifests[r.RunID]; m != nil {
			pr.Findings, pr.Rules = summariseFindings(m.Results.Findings)
		}
		d.Runs = append(d.Runs, pr)
	}
	return d, nil
}

// summariseFindings counts findings that are not documented limitations, by rule.
func summariseFindings(fs []reconcile.Finding) (int, string) {
	by := map[string]int{}
	n := 0
	for _, f := range fs {
		if f.Class == reconcile.Expected {
			continue
		}
		by[f.Rule]++
		n++
	}
	ids := make([]string, 0, len(by))
	for id := range by {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		if by[id] > 1 {
			parts = append(parts, fmt.Sprintf("%s ×%d", id, by[id]))
		} else {
			parts = append(parts, id)
		}
	}
	return n, strings.Join(parts, ", ")
}

// RenderPeriodHTML renders the period report and refuses output that breaks the wording rules.
func RenderPeriodHTML(d *PeriodData) ([]byte, error) {
	t, err := template.New("period.html.tmpl").Funcs(template.FuncMap{
		"lower": strings.ToLower,
		"short": func(s string) string {
			if len(s) > 20 {
				return s[:20] + "…"
			}
			return s
		},
		"join":      strings.Join,
		"pct":       pct,
		"day":       func(s string) string { return strings.Replace(strings.TrimSuffix(s, "Z"), "T", " ", 1) + " UTC" },
		"label":     func(s drift.Status) string { return strings.ToUpper(string(s)) },
		"gapReason": gapReason,
	}).ParseFS(templates, "templates/period.html.tmpl", "templates/style.tmpl")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, d); err != nil {
		return nil, err
	}
	if v := LintHTML(buf.String()); len(v) > 0 {
		return nil, fmt.Errorf("report: forbidden wording in period report: %v", v)
	}
	return buf.Bytes(), nil
}

// gapReason explains a ledger gap reason in plain words.
func gapReason(r string) string {
	switch r {
	case drift.GapMissed:
		return "missed: the scheduler was not running"
	case drift.GapSkipped:
		return "skipped: the previous run had not finished"
	case drift.GapFailed:
		return "failed: the run failed after all its attempts"
	}
	return r
}

// pct formats part/whole as a whole percentage, or "–" when whole is 0.
func pct(part, whole int) string {
	if whole == 0 {
		return "–"
	}
	return fmt.Sprintf("%d%%", (part*100+whole/2)/whole)
}
