package report

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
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
		{Key: "Recipe", Value: pdf.Plain(fmt.Sprintf("%s — method %s, page size %d, include deleted %t, include history %t, download content %t",
			r.Name, r.Method, r.PageSize, r.IncludeDeleted, r.IncludeHistory, r.DownloadContent))},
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
	doc.KeyValues(cfg)

	doc.Section("C. Acceptance criteria (pre-registered) and error categories",
		[]string{"FSR Code 24.8.1–24.8.2", "FSR Code 24.12.2 f, i", "FSR-G-218 7.3.3", "FSR-G-218 5.1.3"})
	doc.Para(pdf.Line(pdf.T("The criteria below were signed and time-stamped at "), pdf.B(d.PlanTime),
		pdf.T(", before any result existed. Offline check V07 confirms the order.")))
	doc.List(plainList(d.Plan.Acceptance), true)
	doc.Para(pdf.Plain("A 100% criterion is used because the dataset is purpose-built with known ground truth."))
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
			lt.Rows = append(lt.Rows, []pdf.Text{pdf.Plain(l.ID), pdf.Plain(l.Rule), pdf.Plain(strings.TrimSpace(l.Kind + " " + l.Field)),
				pdf.Plain(l.Reason), pdf.Line(pdf.M(l.Source))})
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

	doc.Section("E. Results", []string{"FSR Code 24.12.2 g, i, j", "ISO/IEC 17025 7.2.2.4 c", "SWGDE 18-Q-001 §6"})
	doc.KeyValues([]pdf.KV{
		{Key: "Verdict", Value: pdf.Line(pdf.B(verdict).In(verdictColor(d.VerdictClass)))},
		{Key: "Items expected / collected / matched", Value: pdf.Plain(fmt.Sprintf("%d / %d / %d", st.ExpectedItems, st.CollectedItems, st.MatchedItems))},
		{Key: "Child objects expected / matched", Value: pdf.Plain(fmt.Sprintf("%d / %d", st.ExpectedChildren, st.MatchedChildren))},
		{Key: "API requests", Value: pdf.Plain(strconv.Itoa(m.Counts.Requests))},
	})
	doc.Heading(pdf.Plain("Findings"))
	if len(d.Findings) > 0 {
		ft := pdf.Table{Columns: []pdf.Column{{Header: "Rule", Width: 1.25}, {Header: "Severity", Width: 0.9}, {Header: "Category", Width: 1.1},
			{Header: "Subject", Width: 1.5}, {Header: "Expected", Width: 1.2}, {Header: "Observed", Width: 1.2}, {Header: "Explanation", Width: 2}}}
		for _, f := range d.Findings {
			rule := d.Rules[f.Rule]
			ft.Rows = append(ft.Rows, []pdf.Text{
				pdf.Line(pdf.T(f.Rule+"\n"), pdf.T(rule.Name).In(pdf.Muted)),
				pdf.Line(severitySpan(f.Severity)),
				pdf.Plain(string(rule.Category)),
				pdf.Line(pdf.M(subject(f))), pdf.Line(pdf.M(f.Expected)), pdf.Line(pdf.M(f.Observed)),
				pdf.Plain(f.Explanation),
			})
		}
		doc.Table(ft)
	} else {
		doc.Para(pdf.Plain("No findings: every expected item and child object was returned and matched under the declared comparison modes."))
	}
	doc.Heading(pdf.Plain("Findings covered by documented limitations"))
	if len(d.Limited) > 0 {
		lt := pdf.Table{Columns: []pdf.Column{{Header: "Rule", Width: 1}, {Header: "Limitation", Width: 1.2}, {Header: "Subject", Width: 1.8}, {Header: "Explanation", Width: 2.5}}}
		for _, f := range d.Limited {
			lt.Rows = append(lt.Rows, []pdf.Text{pdf.Plain(f.Rule), pdf.Plain(f.Limitation), pdf.Line(pdf.M(subject(f))), pdf.Plain(f.Explanation)})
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

// RenderPeriodPDF renders the period report as PDF.
func RenderPeriodPDF(d *PeriodData) ([]byte, error) {
	idx := d.Index
	doc := pdf.New(pdf.Meta{
		Title:   "Period Validation Evidence Report — " + idx.PeriodFrom + " to " + idx.PeriodTo,
		Subject: "Repeated known-answer testing of cloud evidence collection",
		Header:  "EvidenceMesh · Period Validation Evidence Report · pack " + idx.BundleID,
		Footer: "Test results for the recipient's own method validation or verification. This report is a readable view " +
			"of the signed period pack; where they differ, the signed pack is authoritative.",
		Created: parseTime(d.GeneratedAt),
	})
	doc.Title("Period Validation Evidence Report")
	doc.Subtitle(pdf.Line(pdf.T("Repeated known-answer testing of cloud evidence collection · "+utcDay(idx.PeriodFrom)+" → "+utcDay(idx.PeriodTo)+" · Pack "),
		pdf.M(idx.BundleID)))
	doc.Box(pdf.Notice, pdf.Line(pdf.B("What this report is. "), pdf.T(idx.Wording+
		" Each run is a known-answer test with its own signed pack and its own report; this report summarises every run of the period."+
		" Any conclusion about fitness for purpose belongs to the recipient's own validation or verification process.")))
	warningsBox(doc, d.Warnings, "Supply the publisher's root key, a trusted TSA root and the publisher's key history to ")
	gapColor := pdf.Color{}
	if d.Totals.GapSlots > 0 {
		gapColor = pdf.Fail
	}
	doc.Stats([]pdf.Stat{
		{Value: strconv.Itoa(d.Totals.Runs), Label: "runs in the period"},
		{Value: fmt.Sprintf("%d / %d / %d / %d", d.Totals.Pass, d.Totals.Warn, d.Totals.Fail, d.Totals.Inconclusive), Label: "pass / warn / fail / inconclusive"},
		{Value: strconv.Itoa(len(d.Events)), Label: "drift state changes"},
		{Value: strconv.Itoa(len(d.Open)), Label: "drift issues open at period end"},
		{Value: strconv.Itoa(d.Totals.GapSlots), Label: "scheduled slots without a run", Color: gapColor},
	})

	doc.Section("A. Completeness of this record", []string{"SWGDE 18-Q-001 5.1.2.4", "Per-run clause maps: see each run's report"})
	doc.Para(pdf.Line(pdf.T("This pack contains "), pdf.B("every run"), pdf.T(" recorded in the publisher's hash-chained drift ledger between "+
		utcDay(idx.PeriodFrom)+" and "+utcDay(idx.PeriodTo)+" for the streams below, whatever its result. The offline verifier recomputed the run list, "+
		"the per-stream counts, the drift history and the open issues from the ledger itself (checks P05 and P06). A run cannot be left out of this "+
		"pack without verification failing.")))
	doc.Para(pdf.Plain("Streams that did not run during the period are listed with zero runs, so a test that stopped is visible rather than missing."))
	doc.Heading(pdf.Plain("Scheduled slots without a run"))
	doc.Para(pdf.Plain("The scheduler records in the same ledger every scheduled slot that got no run: slots missed while the scheduler was not running, " +
		"slots skipped because the previous run had not finished, and slots whose run failed for good. These records are included and recomputed " +
		"like the runs (P05), so a missing day is shown, not hidden."))
	if len(d.Gaps) > 0 {
		gt := pdf.Table{Columns: []pdf.Column{{Header: "Stream", Width: 1.6}, {Header: "Slots", Width: 1.6}, {Header: "Count", Width: 0.6, Align: pdf.Right},
			{Header: "Reason", Width: 1.4}, {Header: "Detail", Width: 1.3}, {Header: "Recorded", Width: 1.2}}}
		for _, g := range d.Gaps {
			slots := utcDay(g.From)
			if g.From != g.To {
				slots += " → " + utcDay(g.To)
			}
			gt.Rows = append(gt.Rows, []pdf.Text{pdf.Line(pdf.M(g.Stream)), pdf.Line(pdf.M(slots)), pdf.Plain(strconv.Itoa(g.Slots)),
				pdf.Plain(gapReason(g.Reason)), pdf.Plain(g.Detail), pdf.Line(pdf.M(utcDay(g.RecordedAt)))})
		}
		doc.Table(gt)
	} else {
		doc.Para(pdf.Plain("None: no scheduled slot without a run was recorded in this period."))
	}
	if d.Continuity != "" {
		doc.Para(pdf.Line(pdf.B("Continuity checked (P10):").In(pdf.Pass), pdf.T(" "+d.Continuity+".")))
	} else {
		doc.Box(pdf.ToDo, pdf.Line(pdf.T("Continuity with an earlier period pack was not checked. Verify with "), pdf.M("emverify --previous <earlier pack>"),
			pdf.T(" to show that no run recorded in an earlier pack has disappeared.")))
	}
	switch {
	case d.Heads != "" && d.HeadsWarning:
		doc.Para(pdf.Line(pdf.B("Published ledger heads (P11):").In(pdf.Warn), pdf.T(" "+d.Heads+".")))
	case d.Heads != "":
		doc.Para(pdf.Line(pdf.B("Published ledger heads checked (P11):").In(pdf.Pass), pdf.T(" "+d.Heads+".")))
	default:
		doc.Box(pdf.ToDo, pdf.Line(pdf.T("Published ledger heads were not checked. Verify with "), pdf.M("emverify --heads <published heads file>"),
			pdf.T(" to show that the ledger was not rebuilt after a head was published.")))
	}

	doc.Section("B. Results by stream", []string{"SWGDE 18-Q-001 5.1.2.4"})
	doc.Para(pdf.Plain("A stream is one provider, evidence type, fixture set and collection recipe, tested repeatedly."))
	stt := pdf.Table{Columns: []pdf.Column{{Header: "Stream", Width: 2.3}, {Header: "Runs", Width: 0.75, Align: pdf.Right},
		{Header: "Pass", Width: 0.75, Align: pdf.Right}, {Header: "Warn", Width: 0.75, Align: pdf.Right}, {Header: "Fail", Width: 0.75, Align: pdf.Right},
		{Header: "Inconcl.", Width: 0.95, Align: pdf.Right}, {Header: "Distribution", Width: 1.5}, {Header: "Open drift", Width: 0.85, Align: pdf.Right},
		{Header: "Slots without a run", Width: 0.95, Align: pdf.Right}, {Header: "First / last run", Width: 1.9}}}
	for _, s := range d.Streams {
		mute := func(t string) pdf.Span {
			if s.Quiet {
				return pdf.T(t).In(pdf.Muted)
			}
			return pdf.T(t)
		}
		dist, firstLast := "no run in this period", "–"
		if !s.Quiet {
			dist = distribution(s.Pass, s.Warn, s.Fail, s.Inconclusive, s.Runs)
			firstLast = utcDay(s.FirstRun) + "\n" + utcDay(s.LastRun)
		}
		stt.Rows = append(stt.Rows, []pdf.Text{pdf.Line(pdf.M(s.Stream)), pdf.Line(mute(strconv.Itoa(s.Runs))), pdf.Line(mute(strconv.Itoa(s.Pass))),
			pdf.Line(mute(strconv.Itoa(s.Warn))), pdf.Line(mute(strconv.Itoa(s.Fail))), pdf.Line(mute(strconv.Itoa(s.Inconclusive))), pdf.Line(mute(dist)),
			pdf.Line(badCount(s.OpenIssues)), pdf.Line(badCount(s.GapSlots)), pdf.Line(pdf.M(firstLast))})
	}
	doc.Table(stt)

	doc.Section("C. Drift: provider behaviour changes detected", []string{"SWGDE 18-Q-001 5.1.2.4"})
	doc.Para(pdf.Plain("A difference that appears in one run is suspected; when it persists in consecutive runs it is confirmed; when it disappears it is " +
		"resolved; a difference that keeps coming and going is flaky. Inconclusive runs are not counted. The state machine and its thresholds are " +
		"recorded in the ledger."))
	if len(d.Events) > 0 {
		et := pdf.Table{Columns: []pdf.Column{{Header: "Time", Width: 1.3}, {Header: "Stream", Width: 1.6}, {Header: "Rule", Width: 0.9},
			{Header: "Subject", Width: 1.6}, {Header: "Change", Width: 1.5}, {Header: "Our configuration", Width: 1.3}}}
		for _, e := range d.Events {
			change := pdf.Text{}
			if e.From != "" {
				change = append(change, statusSpan(string(e.From)), pdf.T(" → "))
			}
			change = append(change, statusSpan(string(e.To)))
			cfg := pdf.Line(pdf.T("unchanged"))
			if len(e.ConfigChanged) > 0 {
				cfg = pdf.Line(pdf.B("changed: " + strings.Join(e.ConfigChanged, ", ")).In(pdf.Warn))
			}
			et.Rows = append(et.Rows, []pdf.Text{pdf.Line(pdf.M(utcDay(e.At))), pdf.Line(pdf.M(e.Stream)), pdf.Plain(e.Rule), pdf.Line(pdf.M(e.Signature)), change, cfg})
		}
		doc.Table(et)
		doc.Small(pdf.Plain(`"Our configuration: unchanged" means none of EvidenceMesh's own components (engine, rules, collector, fixture, recipe, ` +
			"environment) changed between the runs, so the change came from the provider side."))
	} else {
		doc.Para(pdf.Plain("No drift state changes in this period."))
	}
	doc.Heading(pdf.Plain("Open at the end of the period"))
	if len(d.Open) > 0 {
		ot := pdf.Table{Columns: []pdf.Column{{Header: "Stream", Width: 1.6}, {Header: "Rule", Width: 0.9}, {Header: "Subject", Width: 1.6},
			{Header: "Status", Width: 1}, {Header: "First seen in run", Width: 1.6}, {Header: "Consecutive runs", Width: 0.9, Align: pdf.Right}}}
		for _, i := range d.Open {
			ot.Rows = append(ot.Rows, []pdf.Text{pdf.Line(pdf.M(i.Stream)), pdf.Plain(i.Rule), pdf.Line(pdf.M(i.Signature)), pdf.Line(statusSpan(string(i.Status))),
				pdf.Line(pdf.M(i.FirstSeen)), pdf.Plain(strconv.Itoa(i.Consecutive))})
		}
		doc.Table(ot)
	} else {
		doc.Para(pdf.Plain("None: no drift issue was open at " + utcDay(idx.PeriodTo) + "."))
	}

	doc.Section("D. Every run in the period", nil)
	rt := pdf.Table{Columns: []pdf.Column{{Header: "Time (RFC 3161)", Width: 1.25}, {Header: "Stream", Width: 1.9}, {Header: "Run", Width: 1.6},
		{Header: "Result", Width: 0.9}, {Header: "Findings", Width: 0.65, Align: pdf.Right}, {Header: "Rules", Width: 1.3}}}
	for _, r := range d.Runs {
		rt.Rows = append(rt.Rows, []pdf.Text{pdf.Line(pdf.M(utcDay(r.At))), pdf.Line(pdf.M(r.Stream)), pdf.Line(pdf.M(r.RunID)),
			pdf.Line(pdf.B(string(r.Verdict)).In(verdictColor(r.VerdictClass))), pdf.Plain(strconv.Itoa(r.Findings)), pdf.Plain(r.Rules)})
	}
	doc.Table(rt)
	doc.Small(pdf.Line(pdf.T("Each run's full results, raw provider responses and per-run report are in "), pdf.M("runs/<run>/"),
		pdf.T(" of the period pack. Findings covered by documented provider limitations are not counted here.")))

	doc.Section("E. Integrity of this period pack", nil)
	doc.Para(pdf.Line(pdf.T("The checks below were run offline when this report was generated. Anyone can repeat them with "), pdf.M("emverify"),
		pdf.T(" or by following "), pdf.M("docs/methodology/VERIFYING_EVIDENCE.md"), pdf.T(` (section "Period Validation Evidence Packs").`)))
	doc.Table(checksTable(d.Verify.Checks))
	doc.KeyValues([]pdf.KV{
		{Key: "Index signed and time-stamped", Value: pdf.Line(pdf.M(utcDay(d.BundleTime)))},
		{Key: "Ledger head", Value: pdf.Line(pdf.M(idx.Ledger.HeadHash), pdf.T(fmt.Sprintf(" (%d entries)", idx.Ledger.Entries)))},
		{Key: "Ledger SHA-256", Value: pdf.Line(pdf.M(idx.Ledger.SHA256))},
	})
	doc.EndSection()
	doc.Small(pdf.Plain("Generated " + utcDay(d.GeneratedAt) + " by EvidenceMesh from a period pack that passed offline verification. " +
		"This report is a readable view of the signed pack. Where they differ, the signed pack is authoritative."))
	renderingNote(doc)
	return finishPDF(doc, "period report")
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
