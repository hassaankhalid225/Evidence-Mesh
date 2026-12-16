package report

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/report/pdf"
)

// PDF versions of the three reports (PRD F-EVD-05, FR-ALR-04; ADR-0011). They carry the same
// wording, clause maps and scope statements as the HTML reports, laid out for A4. The output is a
// pure function of the report data: the same data gives a byte-identical file. Like the HTML, a PDF
// whose text breaks the wording rules (FR-EVD-12) is refused.

// RenderPDF renders the run validation report as PDF.
func RenderPDF(d *Data) ([]byte, error) {
	m := d.Manifest
	doc := pdf.New(pdf.Meta{
		Title:   "Validation Evidence Report — " + m.Fixture.Name + " — " + m.RunID,
		Subject: "Known-answer test of a cloud evidence collection method",
		Header:  "EvidenceMesh · Validation Evidence Report · run " + m.RunID,
		Footer: "Test results for the recipient's own method validation or verification. This report is a readable view " +
			"of the signed pack; where they differ, the signed pack is authoritative.",
		Created: parseTime(d.GeneratedAt),
	})
	doc.Title("Validation Evidence Report")
	doc.Subtitle(pdf.Line(pdf.T("Known-answer test of a cloud evidence collection method · Run "), pdf.M(m.RunID)))
	doc.Box(pdf.Notice, pdf.Line(pdf.B("What this report is. "), pdf.T(m.Wording+
		" Any conclusion about fitness for purpose belongs to the recipient's own validation or verification process.")))
	warningsBox(doc, d.Warnings, "Supply the publisher's key and a trusted TSA root to ")
	verdict := string(m.Results.Verdict)
	doc.Badge(pdf.Plain("Recorded test result:"), verdict, verdictColor(d.VerdictClass))
	crit := d.CriteriaSummary
	if len(d.Criteria) > 0 {
		crit += " Criterion by criterion in section E."
	}
	doc.Para(pdf.Line(pdf.B("Assessment of compliance with acceptance criteria: "), pdf.T(crit)))
	st := m.Results.Stats
	findings := strconv.Itoa(len(d.Findings))
	label := "findings"
	if len(d.Limited) > 0 {
		label = fmt.Sprintf("findings (+%d documented)", len(d.Limited))
	}
	doc.Stats([]pdf.Stat{
		{Value: fmt.Sprintf("%d / %d", st.MatchedItems, st.ExpectedItems), Label: "items matched"},
		{Value: fmt.Sprintf("%d / %d", st.MatchedChildren, st.ExpectedChildren), Label: "child objects matched"},
		{Value: strconv.Itoa(st.FieldsCompared), Label: "fields compared"},
		{Value: findings, Label: label},
	})

	doc.Section("A. Identification and scope", []string{"FSR Code 24.12.2 a, m", "FSR Code 24.5", "FSR-G-218 8.1.1", "SWGDE 18-Q-001 §6"})
	doc.KeyValues([]pdf.KV{
		{Key: "Title", Value: pdf.Plain(fmt.Sprintf("Known-answer test: %s / %s / fixture %s@%s", m.Provider, m.EvidenceType, m.Fixture.Name, m.Fixture.Version))},
		{Key: "Unique identifier", Value: pdf.Line(pdf.M(m.RunID), pdf.T(" (plan "), pdf.M(d.Plan.PlanID), pdf.T(")"))},
		{Key: "Date of testing", Value: pdf.Plain(fmt.Sprintf("Plan time-stamped %s; results time-stamped %s (RFC 3161, %s)", d.PlanTime, d.ManifestTime, m.TSA))},
		{Key: "Collection period", Value: pdf.Plain(m.CollectionStarted + " → " + m.CollectionEnded)},
		{Key: "Date of report", Value: pdf.Plain(d.GeneratedAt)},
		{Key: "Test tenant", Value: pdf.Plain(m.Tenant + " (synthetic data only)")},
	})
	doc.Heading(pdf.Plain("This result applies to"))
	doc.List(plainList(d.ApplyTo), false)
	doc.Heading(pdf.Plain("This result does not cover"))
	doc.List(plainList(d.DoesNotApply), false)

	doc.Section("B. Configuration under test", []string{"FSR Code 24.12.2 c", "FSR Code 97.4.10", "ISO/IEC 17025 6.4.13 a", "SWGDE 18-Q-001 5.1.2.1"})
	r := m.Recipe
	cfg := []pdf.KV{
		{Key: "Engine", Value: pdf.Plain(fmt.Sprintf("%s (%s)", m.Versions.Engine, m.Versions.Go))},
		{Key: "Collector", Value: pdf.Plain(m.Versions.Collector)},
		{Key: "Rule set", Value: pdf.Line(pdf.T(m.Versions.RuleSet+" (catalogue "), pdf.M(shorten(d.Plan.RuleCatalogueHash, 16)), pdf.T(")"))},
		{Key: "Normalisers", Value: pdf.Plain(strings.Join(m.Versions.Normalizers, ", "))},
		{Key: "Recipe", Value: pdf.Plain(recipeLine(r))},
	}
	if b := m.PathB; b != nil {
		cfg[len(cfg)-1].Key = "Recipe (path A)"
		cfg = append(cfg, pdf.KV{Key: "Recipe (path B)", Value: pdf.Plain(recipeLine(b.Recipe))})
	}
	for _, k := range sortedKeys(m.Configuration.APIMeta) {
		cfg = append(cfg, pdf.KV{Key: "API: " + k, Value: pdf.Line(pdf.M(m.Configuration.APIMeta[k]))})
	}
	for _, k := range sortedKeys(m.Configuration.TenantSettings) {
		cfg = append(cfg, pdf.KV{Key: "Tenant: " + k, Value: pdf.Plain(m.Configuration.TenantSettings[k])})
	}
	for _, k := range sortedKeys(m.Configuration.Environment) {
		cfg = append(cfg, pdf.KV{Key: "Environment: " + k, Value: pdf.Plain(m.Configuration.Environment[k])})
	}
	for _, r := range append(append([]ConfigRow(nil), d.BuildRows...), d.TSARows...) {
		v := pdf.Plain(r.Value)
		if r.Mono {
			v = pdf.Line(pdf.M(r.Value))
		}
		cfg = append(cfg, pdf.KV{Key: r.Key, Value: v})
	}
	doc.KeyValues(cfg)
	if len(d.BuildRows)+len(d.TSARows) > 0 {
		doc.Para(pdf.Plain("The build, its dependency modules and the time-stamp authority are configuration fingerprint components " +
			"(build, dependencies, tsa), recomputed offline by check V16; the TSA identity is read again from the plan's time-stamp " +
			"token. A changed build or dependency module is reported as our change in drift tracking; a changed TSA is not, as it " +
			"cannot change what a run collects."))
	}
	if len(d.Scopes) > 0 {
		doc.Heading(pdf.Plain("Provider identities and scopes (least privilege)"))
		st := pdf.Table{Columns: []pdf.Column{{Header: "Role", Width: 0.7}, {Header: "Identity", Width: 1.6},
			{Header: "Declared scopes", Width: 1.6}, {Header: "Granted scopes", Width: 1.6}, {Header: "Warning", Width: 1.3}}}
		for _, r := range d.Scopes {
			st.Rows = append(st.Rows, []pdf.Text{pdf.Plain(r.Role), pdf.Plain(r.Identity), pdf.Line(pdf.M(r.Declared)),
				pdf.Line(pdf.M(r.Granted)), pdf.Plain(orText(r.Excess, "—"))})
		}
		doc.Table(st)
		doc.Para(pdf.Plain(d.ScopeNote))
	}

	doc.Section("C. Acceptance criteria (pre-registered) and error categories",
		[]string{"FSR Code 24.8.1–24.8.2", "FSR Code 24.12.2 f, i", "FSR-G-218 7.3.3", "FSR-G-218 5.1.3"})
	doc.Para(pdf.Line(pdf.T("The criteria below were signed and time-stamped at "), pdf.B(d.PlanTime),
		pdf.T(", before any result existed. Offline check V07 confirms the order.")))
	doc.List(plainList(d.Plan.Acceptance), true)
	doc.Para(pdf.Plain("A 100% criterion is used because the dataset is purpose-built with known ground truth."))
	doc.Heading(pdf.Plain("Per-assertion acceptance criteria"))
	if len(d.Criteria) > 0 {
		doc.Para(pdf.Line(pdf.T("One explicit criterion per assertion, pre-registered in the signed plan (criteria version "),
			pdf.M(d.Plan.AssertionCriteria.Version), pdf.T("), derived from the fixture, the recipe, the rule catalogue and the customer "+
				"requirement profile below. A finding covered by a documented known limitation does not count against a criterion. "+
				"The verdict above follows the verdict policy; the criteria never change it.")))
		doc.Small(pdf.Plain(evidence.PurposeBuiltNote))
		doc.Para(pdf.Plain("Customer requirement profile: " + d.CriteriaProfile))
		ct := pdf.Table{Columns: []pdf.Column{{Header: "ID", Width: 1.5}, {Header: "Criterion", Width: 4}, {Header: "Applies to", Width: 1.2},
			{Header: "Source", Width: 1.1}}}
		for _, c := range d.Criteria {
			text := pdf.Line(pdf.T(c.Text))
			if c.PurposeBuilt {
				text = append(text, pdf.T(" (100% criterion: purpose-built dataset)").In(pdf.Muted))
			}
			if c.Requirement != "" {
				text = append(text, pdf.T("\nCustomer requirement: "+c.Requirement).In(pdf.Muted))
			}
			ct.Rows = append(ct.Rows, []pdf.Text{pdf.Line(pdf.M(c.ID)), text, pdf.Plain(c.Population), pdf.Plain(c.Source)})
		}
		doc.Table(ct)
	} else {
		doc.Para(pdf.Plain(d.CriteriaSummary))
	}
	doc.Heading(pdf.Plain("Error categories covered by the rules"))
	cats := pdf.Table{Columns: []pdf.Column{{Header: "Category", Width: 1}, {Header: "Rules", Width: 2}}}
	for _, c := range d.Categories {
		cats.Rows = append(cats.Rows, []pdf.Text{pdf.Plain(c.Category), pdf.Plain(strings.Join(c.Rules, ", "))})
	}
	doc.Table(cats)
	doc.Heading(pdf.Plain("Documented known limitations declared in the plan"))
	if len(d.Plan.Limitations) > 0 {
		lt := pdf.Table{Columns: []pdf.Column{{Header: "ID", Width: 1}, {Header: "Rule", Width: 0.9}, {Header: "Scope", Width: 1.1},
			{Header: "Reason", Width: 2.2}, {Header: "Source", Width: 1.8}}}
		for _, l := range d.Plan.Limitations {
			lt.Rows = append(lt.Rows, []pdf.Text{pdf.Plain(l.ID), pdf.Plain(l.Rule), pdf.Plain(l.Scope()),
				pdf.Plain(l.Reason), pdf.Line(pdf.M(l.Cite()))})
		}
		doc.Table(lt)
	} else {
		doc.Para(pdf.Plain("None declared."))
	}

	doc.Section("D. Test data, procedure and personnel", []string{"FSR Code 24.4.4–24.4.5", "FSR Code 24.9.1, 24.9.5",
		"FSR Code 24.12.2 b, d, e", "ISO/IEC 17025 7.2.2.4 a", "SWGDE 18-Q-001 §6"})
	doc.KeyValues([]pdf.KV{
		{Key: "Fixture", Value: pdf.Plain(d.Plan.Fixture.Name + "@" + d.Plan.Fixture.Version)},
		{Key: "Fixture source hash", Value: pdf.Line(pdf.M(d.Plan.Fixture.SourceHash))},
		{Key: "Expected-results hash", Value: pdf.Line(pdf.M(d.Plan.Fixture.ExpectedHash))},
		{Key: "Ground-truth Merkle root", Value: pdf.Line(pdf.M(d.Plan.GroundTruthRoot))},
	})
	doc.Heading(pdf.Plain("Expected objects by kind"))
	kt := pdf.Table{Columns: []pdf.Column{{Header: "Kind", Width: 3}, {Header: "Count", Width: 1, Align: pdf.Right}}}
	for _, k := range d.Kinds {
		kt.Rows = append(kt.Rows, []pdf.Text{pdf.Plain(k.Kind), pdf.Plain(strconv.Itoa(k.Count))})
	}
	doc.Table(kt)
	doc.Para(pdf.Line(pdf.T("Procedure: EvidenceMesh methodology v1 ("), pdf.M("docs/methodology/METHODOLOGY.md"),
		pdf.T("), rule set "+d.Plan.RuleSet+".")))
	doc.Box(pdf.ToDo, pdf.Line(pdf.B("To be completed by the recipient: "), pdf.T("end-user requirements this test is used against; "+
		"person(s) reviewing these results; independent review and sign-off. EvidenceMesh does not fill these in.")))

	doc.Section("E. Results", []string{"FSR Code 24.12.2 g, i, j", "FSR Code 24.3.8 h", "ISO/IEC 17025 7.2.2.4 c, d", "SWGDE 18-Q-001 §6"})
	doc.KeyValues([]pdf.KV{
		{Key: "Verdict", Value: pdf.Line(pdf.B(verdict).In(verdictColor(d.VerdictClass)))},
		{Key: "Items expected / collected / matched", Value: pdf.Plain(fmt.Sprintf("%d / %d / %d", st.ExpectedItems, st.CollectedItems, st.MatchedItems))},
		{Key: "Child objects expected / matched", Value: pdf.Plain(fmt.Sprintf("%d / %d", st.ExpectedChildren, st.MatchedChildren))},
		{Key: "API requests", Value: pdf.Plain(strconv.Itoa(m.Counts.Requests))},
	})
	doc.Heading(pdf.Plain("Assessment of compliance with acceptance criteria"))
	doc.Para(pdf.Plain(d.CriteriaSummary))
	if len(d.Criteria) > 0 {
		at := pdf.Table{Columns: []pdf.Column{{Header: "ID", Width: 1.5}, {Header: "Assertion", Width: 3.4}, {Header: "Threshold", Width: 0.9},
			{Header: "Findings outside limitations", Width: 0.9, Align: pdf.Right}, {Header: "Covered by limitations", Width: 0.9, Align: pdf.Right},
			{Header: "Outcome", Width: 1}}}
		for _, c := range d.Criteria {
			assertion := pdf.Line(pdf.T(c.Assertion))
			if len(c.Subjects) > 0 {
				assertion = append(assertion, pdf.T("\n"), pdf.M(strings.Join(c.Subjects, "; ")).In(pdf.Muted))
			}
			at.Rows = append(at.Rows, []pdf.Text{pdf.Line(pdf.M(c.ID)), assertion, pdf.Plain(c.Threshold), pdf.Plain(strconv.Itoa(c.Findings)),
				pdf.Plain(strconv.Itoa(c.Covered)), pdf.Line(criterionSpan(c.Status))})
		}
		doc.Table(at)
		doc.Small(pdf.Plain("Computed from the results by the explicit rules of criteria version " + d.Plan.AssertionCriteria.Version +
			" and recomputed offline by check V20. A criterion is met when its findings outside documented known limitations do not exceed " +
			"its threshold; when the seeded ground truth is not proven intact (SEED_INCOMPLETE), no criterion is assessed."))
	}
	if len(d.Paths) > 0 {
		doc.Heading(pdf.Plain("Dual official-path results"))
		doc.Para(pdf.Plain("Both paths were collected in this run and reconciled against the same ground truth by the same rules; the two " +
			"paths were then compared with each other. The verdict above is the worst of the two path verdicts and the cross-path verdict."))
		pt := pdf.Table{Columns: []pdf.Column{{Header: "Path", Width: 0.6}, {Header: "Recipe (method)", Width: 2.2}, {Header: "Verdict", Width: 1.2},
			{Header: "Items expected / collected / matched", Width: 1.6, Align: pdf.Right}, {Header: "Fields compared", Width: 1, Align: pdf.Right},
			{Header: "Findings outside limitations", Width: 1.1, Align: pdf.Right}}}
		for _, p := range d.Paths {
			pt.Rows = append(pt.Rows, []pdf.Text{pdf.Plain(p.Path), pdf.Line(pdf.M(p.Recipe + " (" + p.Method + ")")),
				pdf.Line(pdf.B(p.Verdict).In(verdictColor(p.VerdictClass))),
				pdf.Plain(fmt.Sprintf("%d / %d / %d", p.Expected, p.Collected, p.Matched)), pdf.Plain(strconv.Itoa(p.Fields)),
				pdf.Plain(strconv.Itoa(p.Findings))})
		}
		doc.Table(pt)
		doc.Para(pdf.Plain(d.CrossPath))
		doc.Small(pdf.Plain("Each finding below names its path. A path-B finding links the request rows of path B's collection " +
			"(collection.json, field pathB); a cross-path finding cites the capture of the observation it compares."))
	}
	if d.Seed != "" {
		doc.Heading(pdf.Plain("Seed verification"))
		doc.Para(pdf.Plain(d.Seed))
		if len(d.SeedIssues) > 0 {
			doc.List(plainList(d.SeedIssues), false)
		}
	}
	doc.Heading(pdf.Plain("Findings"))
	if len(d.Findings) > 0 {
		ft := pdf.Table{Columns: []pdf.Column{{Header: "Rule", Width: 1.25}, {Header: "Severity", Width: 0.9}, {Header: "Category", Width: 1.1},
			{Header: "Subject", Width: 1.5}, {Header: "Expected", Width: 1.2}, {Header: "Observed", Width: 1.2}, {Header: "Explanation", Width: 2},
			{Header: "Evidence", Width: 1.3}}}
		for _, f := range d.Findings {
			rule := d.Rules[f.Rule]
			ft.Rows = append(ft.Rows, []pdf.Text{
				ruleCell(f, rule),
				pdf.Line(severitySpan(f.Severity)),
				pdf.Plain(category(f)),
				pdf.Line(pdf.M(subject(f))), pdf.Line(pdf.M(f.Expected)), pdf.Line(pdf.M(f.Observed)),
				pdf.Plain(f.Explanation),
				pdf.Line(pdf.M(evidenceLinks(f))),
			})
		}
		doc.Table(ft)
		doc.Para(pdf.Plain("Evidence: the request rows of collection.json (by sequence number) and the raw provider response (captures/, by SHA-256) behind each finding. A missing item links every request made for its container."))
	} else {
		doc.Para(pdf.Plain("No findings: every expected item and child object was returned and matched under the declared comparison modes."))
	}
	doc.Heading(pdf.Plain("Findings covered by documented limitations"))
	if len(d.Limited) > 0 {
		lt := pdf.Table{Columns: []pdf.Column{{Header: "Rule", Width: 1}, {Header: "Limitation", Width: 1.2}, {Header: "Subject", Width: 1.8}, {Header: "Explanation", Width: 2.5},
			{Header: "Evidence", Width: 1.3}}}
		for _, f := range d.Limited {
			lt.Rows = append(lt.Rows, []pdf.Text{pdf.Plain(strings.TrimSpace(f.Rule + "\n" + pathTag(f))), pdf.Plain(f.Limitation), pdf.Line(pdf.M(subject(f))), pdf.Plain(f.Explanation),
				pdf.Line(pdf.M(evidenceLinks(f)))})
		}
		doc.Table(lt)
	} else {
		doc.Para(pdf.Plain("None."))
	}

	doc.Section("F. Raw data and integrity", []string{"FSR Code 24.12.1", "FSR Code 24.10", "FSR Code 24.14.4"})
	doc.Para(pdf.Line(pdf.T(fmt.Sprintf("The pack holds the ground truth, every collected record and every raw provider response (%d files, each named by its SHA-256). "+
		"It is available for inspection. The checks below were run offline when this report was generated. Anyone can repeat them with ", m.Counts.Captures)),
		pdf.M("emverify"), pdf.T(" or by following "), pdf.M("docs/methodology/VERIFYING_EVIDENCE.md"), pdf.T(".")))
	doc.Table(checksTable(d.Verify.Checks))
	doc.KeyValues([]pdf.KV{
		{Key: "Ground truth", Value: pdf.Line(pdf.M(m.GroundTruthSHA256))},
		{Key: "Collection root", Value: pdf.Line(pdf.M(m.Evidence.CollectionRoot))},
		{Key: "Raw captures root", Value: pdf.Line(pdf.M(m.Evidence.CapturesRoot))},
		{Key: "Result hash", Value: pdf.Line(pdf.M(m.ResultHash))},
	})
	doc.EndSection()
	doc.Small(pdf.Plain("Generated by EvidenceMesh from a pack that passed offline verification. This report is a readable view of the signed pack. " +
		"Where they differ, the signed pack is authoritative. " + m.Verification))
	renderingNote(doc)
	return finishPDF(doc, "run report")
}

// RenderWeeklyPDF renders the Weekly Drift Report as PDF.
func RenderWeeklyPDF(w *Weekly) ([]byte, error) {
	doc := pdf.New(pdf.Meta{
		Title:   "Weekly Drift Report — " + w.Week,
		Subject: "Weekly Drift Report (FR-ALR-04)",
		Header:  "EvidenceMesh · Weekly Drift Report · ISO week " + w.Week,
		Footer: "Test results only: a status describes what our tests observed in the week; it is not a statement that any method " +
			"or tool is fit for purpose. Recomputable from the drift ledger named on the last page.",
	})
	doc.Title("Weekly Drift Report")
	doc.Subtitle(pdf.Plain("ISO week " + w.Week + " · " + utcDay(w.From) + " → " + utcDay(w.To) + " (end exclusive)"))
	doc.Box(pdf.Notice, pdf.Line(pdf.B("What this report is. "), pdf.T(w.Note)))
	driftColor := pdf.Color{}
	if w.Summary.DriftDetected > 0 {
		driftColor = pdf.Fail
	}
	doc.Stats([]pdf.Stat{
		{Value: strconv.Itoa(w.Summary.DriftDetected), Label: "streams: drift detected", Color: driftColor},
		{Value: strconv.Itoa(w.Summary.UnderConfirmation), Label: "streams: under confirmation"},
		{Value: strconv.Itoa(w.Summary.Pass), Label: "streams: pass"},
		{Value: fmt.Sprintf("%d / %d", w.Summary.NotTested, w.Summary.Inconclusive), Label: "streams: not tested / inconclusive"},
	})

	doc.Section("Streams", nil)
	if len(w.Streams) > 0 {
		st := pdf.Table{Columns: []pdf.Column{{Header: "Stream", Width: 2.4}, {Header: "Provider", Width: 0.8}, {Header: "Status", Width: 1.1},
			{Header: "Runs", Width: 0.5, Align: pdf.Right}, {Header: "Last run", Width: 1.6}, {Header: "Slots without a run", Width: 0.8, Align: pdf.Right},
			{Header: "Open issues at week end", Width: 0.9, Align: pdf.Right}}}
		for _, s := range w.Streams {
			last := "—"
			if s.LastRun != nil {
				last = utcDay(s.LastRun.At) + " · " + s.LastRun.Verdict
			}
			st.Rows = append(st.Rows, []pdf.Text{pdf.Line(pdf.M(s.Stream)), pdf.Plain(s.Provider), pdf.Line(weeklyStatusSpan(s.Status)),
				pdf.Plain(strconv.Itoa(s.Runs)), pdf.Plain(last), pdf.Line(badCount(s.GapSlots)), pdf.Plain(strconv.Itoa(len(s.OpenIssues)))})
		}
		doc.Table(st)
	} else {
		doc.Para(pdf.Plain("The ledger records no stream up to the end of this week."))
	}
	for _, s := range w.Streams {
		if len(s.Events) == 0 && len(s.OpenIssues) == 0 && len(s.Gaps) == 0 {
			continue
		}
		doc.Heading(pdf.Line(pdf.M(s.Stream), pdf.T(" — "), weeklyStatusSpan(s.Status)))
		if len(s.Events) > 0 {
			doc.Para(pdf.Plain("Drift state changes in the week:"))
			et := pdf.Table{Columns: []pdf.Column{{Header: "Time", Width: 1.3}, {Header: "Rule", Width: 0.8}, {Header: "Signature", Width: 2},
				{Header: "From", Width: 0.8}, {Header: "To", Width: 0.8}, {Header: "Run", Width: 1.6}}}
			var notes []pdf.Text
			for _, e := range s.Events {
				from := "new"
				if e.From != "" {
					from = string(e.From)
				}
				et.Rows = append(et.Rows, []pdf.Text{pdf.Plain(utcDay(e.At)), pdf.Plain(e.Rule), pdf.Line(pdf.M(e.Signature)), pdf.Plain(from),
					pdf.Plain(string(e.To)), pdf.Line(pdf.M(e.RunID))})
				if len(e.ConfigChanged) > 0 {
					notes = append(notes, pdf.Line(pdf.T(utcDay(e.At)+", "+e.Rule+", run "), pdf.M(e.RunID),
						pdf.T(": EvidenceMesh's own configuration changed between the runs: "+strings.Join(e.ConfigChanged, ", "))))
				}
			}
			doc.Table(et)
			if len(notes) > 0 {
				doc.List(notes, false)
			}
		}
		if len(s.OpenIssues) > 0 {
			doc.Para(pdf.Plain("Drift issues open at the end of the week:"))
			ot := pdf.Table{Columns: []pdf.Column{{Header: "Rule", Width: 0.8}, {Header: "Signature", Width: 2}, {Header: "Status", Width: 0.9},
				{Header: "First seen in", Width: 1.6}, {Header: "Confirmed in", Width: 1.6}}}
			for _, i := range s.OpenIssues {
				conf := pdf.Line(pdf.T("—"))
				if i.ConfirmedIn != "" {
					conf = pdf.Line(pdf.M(i.ConfirmedIn))
				}
				ot.Rows = append(ot.Rows, []pdf.Text{pdf.Plain(i.Rule), pdf.Line(pdf.M(i.Signature)), pdf.Plain(i.Status), pdf.Line(pdf.M(i.FirstSeen)), conf})
			}
			doc.Table(ot)
		}
		if len(s.Gaps) > 0 {
			doc.Para(pdf.Plain("Scheduled slots without a run:"))
			gt := pdf.Table{Columns: []pdf.Column{{Header: "From", Width: 1.3}, {Header: "To", Width: 1.3}, {Header: "Slots", Width: 0.6, Align: pdf.Right}, {Header: "Reason", Width: 1}}}
			for _, g := range s.Gaps {
				gt.Rows = append(gt.Rows, []pdf.Text{pdf.Plain(utcDay(g.From)), pdf.Plain(utcDay(g.To)), pdf.Plain(strconv.Itoa(g.Slots)), pdf.Plain(g.Reason)})
			}
			doc.Table(gt)
		}
	}

	doc.Section("Provider changes flagged as drift candidates", nil)
	switch {
	case !w.Watching:
		doc.Para(pdf.Plain("No change watcher log was supplied for this report."))
	case len(w.Changes) == 0:
		doc.Para(pdf.Plain("The change watcher recorded no drift candidate dated in this week for the providers above."))
	default:
		doc.Para(pdf.Plain("Flagged by fixed keyword and schema rules; a candidate is something to read, not a finding. Whether it relates to any drift above is for a person to judge."))
		ct := pdf.Table{Columns: []pdf.Column{{Header: "Date", Width: 1.2}, {Header: "Source", Width: 1.1}, {Header: "Change", Width: 2.8}, {Header: "Flagged by", Width: 1.6}}}
		for _, c := range w.Changes {
			change := pdf.Line(pdf.T(c.Title))
			if c.Link != "" {
				change = append(change, pdf.T("\n"), pdf.M(c.Link).In(pdf.Muted))
			}
			ct.Rows = append(ct.Rows, []pdf.Text{pdf.Plain(utcDay(c.Date)), pdf.Plain(c.Source), change, pdf.Plain(strings.Join(c.Candidate, "; "))})
		}
		doc.Table(ct)
	}

	doc.Section("How the status is decided", nil)
	doc.Para(pdf.Plain("Fixed rules, applied in this order; the first that matches decides:"))
	doc.List(plainList(w.Rules), true)
	doc.Small(pdf.Line(pdf.T(fmt.Sprintf("Computed from the verified drift ledger (%d entries, head ", w.Ledger.Entries)), pdf.M(w.Ledger.HeadHash),
		pdf.T("), replayed up to the end of the week. Anyone holding the same ledger recomputes the same report ("), pdf.M("emctl weekly"), pdf.T(").")))
	renderingNote(doc)
	return finishPDF(doc, "weekly report")
}

// finishPDF writes the file and refuses one whose text breaks the wording rules (FR-EVD-12).
func finishPDF(doc *pdf.Doc, what string) ([]byte, error) {
	if v := LintText(doc.Text()); len(v) > 0 {
		return nil, fmt.Errorf("report: forbidden wording in %s PDF (FR-EVD-12): %q in %q", what, v[0].Term, v[0].Sentence)
	}
	return doc.Bytes()
}

// renderingNote says how characters outside the PDF's character set are shown, when the data had
// any that could only be written as a code point.
func renderingNote(doc *pdf.Doc) {
	if n := doc.Escaped(); n > 0 {
		doc.Small(pdf.Plain(fmt.Sprintf("Rendering note: this PDF uses the standard PDF Latin character set. %d character(s) outside it "+
			"are shown as [U+XXXX], their Unicode code point; symbols such as arrows are spelled in ASCII (-> for a right arrow). "+
			"The JSON and HTML versions hold the original text.", n)))
	}
}

func warningsBox(doc *pdf.Doc, warnings []string, supply string) {
	if len(warnings) == 0 {
		return
	}
	blocks := []pdf.Text{pdf.Line(pdf.B("Trust warnings from offline verification:"))}
	for _, w := range warnings {
		blocks = append(blocks, pdf.Plain("• "+w))
	}
	blocks = append(blocks, pdf.Line(pdf.T(supply), pdf.M("emverify"), pdf.T(" to remove these warnings.")))
	doc.Box(pdf.Warning, blocks...)
}

func checksTable(checks []evidence.Check) pdf.Table {
	t := pdf.Table{Columns: []pdf.Column{{Header: "Check", Width: 1.6}, {Header: "Outcome", Width: 0.9}, {Header: "Detail", Width: 2.6}}}
	for _, c := range checks {
		out := pdf.B("PASS").In(pdf.Pass)
		switch {
		case !c.OK:
			out = pdf.B("FAIL").In(pdf.Fail)
		case c.Warning:
			out = pdf.B("PASS with warning").In(pdf.Warn)
		}
		t.Rows = append(t.Rows, []pdf.Text{pdf.Plain(c.ID + " " + c.Title), pdf.Line(out), pdf.Line(pdf.M(c.Detail))})
	}
	return t
}

// recipeLine describes a recipe on one line (configuration section).
func recipeLine(r provider.Recipe) string {
	return fmt.Sprintf("%s — method %s, page size %d, include deleted %t, include history %t, download content %t",
		r.Name, r.Method, r.PageSize, r.IncludeDeleted, r.IncludeHistory, r.DownloadContent)
}

// ruleCell is a finding's rule with its name and, in a dual-path run, its path.
func ruleCell(f reconcile.Finding, rule reconcile.Rule) pdf.Text {
	t := pdf.Line(pdf.T(f.Rule+"\n"), pdf.T(rule.Name).In(pdf.Muted))
	if p := pathTag(f); p != "" {
		t = append(t, pdf.T("\n"+p).In(pdf.Muted))
	}
	return t
}

func plainList(items []string) []pdf.Text {
	out := make([]pdf.Text, len(items))
	for i, s := range items {
		out[i] = pdf.Plain(s)
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func verdictColor(class string) pdf.Color {
	switch class {
	case "pass":
		return pdf.Pass
	case "warn":
		return pdf.Warn
	case "fail":
		return pdf.Fail
	}
	return pdf.Inc
}

// criterionSpan shows a criterion status as the HTML does (coloured).
func criterionSpan(s string) pdf.Span {
	switch s {
	case evidence.CriterionMet:
		return pdf.B(StatusLabel(s)).In(pdf.Pass)
	case evidence.CriterionNotMet:
		return pdf.B(StatusLabel(s)).In(pdf.Fail)
	}
	return pdf.B(StatusLabel(s)).In(pdf.Warn)
}

func severitySpan(s reconcile.Severity) pdf.Span {
	switch s {
	case reconcile.Critical:
		return pdf.B(string(s)).In(pdf.Fail)
	case reconcile.Major:
		return pdf.B(string(s)).In(pdf.Major)
	}
	return pdf.T(string(s))
}

// statusSpan shows a drift status as the period HTML does (upper case, coloured).
func statusSpan(s string) pdf.Span {
	c := map[string]pdf.Color{"suspected": pdf.Warn, "confirmed": pdf.Fail, "resolved": pdf.Pass, "flaky": pdf.Inc}[s]
	return pdf.B(strings.ToUpper(s)).In(c)
}

func weeklyStatusSpan(s string) pdf.Span {
	c := map[string]pdf.Color{WeeklyDriftDetected: pdf.Fail, WeeklyUnderConfirmation: pdf.Warn, WeeklyPass: pdf.Pass,
		WeeklyInconclusive: pdf.Inc, WeeklyNotTested: pdf.Muted}[s]
	return pdf.B(weeklyStatusLabel(s)).In(c)
}

func badCount(n int) pdf.Span {
	if n > 0 {
		return pdf.B(strconv.Itoa(n)).In(pdf.Fail)
	}
	return pdf.T("0")
}

// distribution is the text form of the HTML's verdict bar.
func distribution(pass, warn, fail, inc, runs int) string {
	var parts []string
	for _, p := range []struct {
		n    int
		name string
	}{{pass, "pass"}, {warn, "warn"}, {fail, "fail"}, {inc, "inconclusive"}} {
		if p.n > 0 {
			parts = append(parts, pct(p.n, runs)+" "+p.name)
		}
	}
	return strings.Join(parts, ", ")
}
