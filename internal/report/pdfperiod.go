package report

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/report/pdf"
)

// RenderPeriodPDF renders the period report as PDF, with the same sections, wording and clause
// margins as the HTML (PeriodSections).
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
	section := func(id string) {
		s := periodSection(id)
		doc.Section(s.Heading(), s.Clauses)
	}
	none := func(s string) { doc.Para(pdf.Plain(s)) }
	todo := func(s string) {
		doc.Box(pdf.ToDo, pdf.Line(pdf.B("To be completed by the recipient: "), pdf.T(s)))
	}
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

	// A. Scope and applicability.
	section("scope")
	doc.KeyValues([]pdf.KV{
		{Key: "Title", Value: pdf.Plain("Period Validation Evidence Report: repeated known-answer testing of cloud evidence collection")},
		{Key: "Unique identifier", Value: pdf.Line(pdf.M(idx.BundleID))},
		{Key: "Period", Value: pdf.Plain(utcDay(idx.PeriodFrom) + " → " + utcDay(idx.PeriodTo))},
		{Key: "Pack sealed", Value: pdf.Plain(utcDay(d.BundleTime) + " (RFC 3161 time-stamp of the signed index)")},
		{Key: "Date of report", Value: pdf.Plain(utcDay(d.GeneratedAt))},
		{Key: "Streams covered", Value: pdf.Plain(strconv.Itoa(len(d.Scopes)))},
	})
	doc.Heading(pdf.Plain("Streams in scope"))
	doc.Para(pdf.Plain("A stream is one provider, evidence type, fixture set and collection recipe, tested repeatedly. Only the streams below are in scope."))
	sct := pdf.Table{Columns: []pdf.Column{{Header: "Stream", Width: 3}, {Header: "Runs in the period", Width: 1.2, Align: pdf.Right}}}
	for _, s := range d.Scopes {
		runs := pdf.T(strconv.Itoa(s.Runs))
		if s.Runs == 0 {
			runs = pdf.T("0 (no run in this period)").In(pdf.Muted)
		}
		sct.Rows = append(sct.Rows, []pdf.Text{pdf.Line(pdf.M(s.Stream)), pdf.Line(runs)})
	}
	doc.Table(sct)
	doc.Heading(pdf.Plain("Completeness of this record"))
	doc.Para(pdf.Line(pdf.T("This pack contains "), pdf.B("every run"), pdf.T(" recorded in the publisher's hash-chained drift ledger between "+
		utcDay(idx.PeriodFrom)+" and "+utcDay(idx.PeriodTo)+" for the streams above, whatever its result. The offline verifier recomputed the run list, "+
		"the per-stream counts, the drift history and the open issues from the ledger itself (checks P05 and P06). A run cannot be left out of this "+
		"pack without verification failing.")))
	doc.Para(pdf.Plain("Streams that did not run during the period are listed with zero runs, so a test that stopped is visible rather than missing."))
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

	// B. Customer requirement profile.
	section("requirements")
	doc.Box(pdf.ToDo, pdf.Line(pdf.B("Supplied by the customer. "), pdf.T("The end-user requirements these test results are assessed against "+
		"(single, testable statements, each marked essential or desirable). EvidenceMesh does not fill in this section. "+
		"The pre-registered plans in this pack record no customer requirement profile.")))

	// C. Test specification.
	section("specification")
	for _, s := range d.Scopes {
		doc.Heading(pdf.Line(pdf.M(s.Stream)))
		if len(s.ApplyTo) == 0 {
			none("No run in this period: no result in this pack applies to this stream for the period.")
			continue
		}
		doc.Para(pdf.Plain("These results apply to:"))
		doc.List(plainList(s.ApplyTo), false)
	}
	doc.Heading(pdf.Plain("These results do not cover"))
	doc.List(plainList(d.DoesNotCover), false)

	// D. Pre-registered plans.
	section("plans")
	doc.Para(pdf.Plain("Each run has its own test plan, signed and time-stamped before collection (each run pack's checks V05 and V07). " +
		"Runs whose plans have the same content apart from per-run identifiers and ground-truth hashes are grouped below."))
	if len(d.Plans) > 0 {
		for _, p := range d.Plans {
			times := utcDay(p.FirstPlan)
			if p.LastPlan != p.FirstPlan {
				times += " → " + utcDay(p.LastPlan)
			}
			lim := "none"
			if len(p.Limitations) > 0 {
				lim = strings.Join(p.Limitations, ", ")
			}
			doc.KeyValues([]pdf.KV{
				{Key: "Stream", Value: pdf.Line(pdf.M(p.Stream))},
				{Key: "Fixture", Value: pdf.Plain(p.Fixture)},
				{Key: "Recipe", Value: pdf.Plain(p.Recipe)},
				{Key: "Rule set", Value: pdf.Line(pdf.T(p.RuleSet+" (catalogue "), pdf.M(shorten(p.RuleCatalogueHash, 16)), pdf.T(")"))},
				{Key: "Engine", Value: pdf.Plain(p.EngineVersion)},
				{Key: "Acceptance criteria", Value: pdf.Plain(numbered(p.Acceptance))},
				{Key: "Known limitations declared", Value: pdf.Plain(lim)},
				{Key: "Runs", Value: pdf.Plain(strconv.Itoa(p.Runs))},
				{Key: "Plan time-stamps", Value: pdf.Line(pdf.M(times))},
			})
		}
	} else {
		none("None: no run, and therefore no pre-registered plan, in this period.")
	}
	todo("sign-off of the plan by a person independent of the development of the method. EvidenceMesh does not fill this in.")

	// E. Methodology.
	section("methodology")
	ruleSets := pdf.Plain("none: no run in this period")
	if len(d.RuleSets) > 0 {
		ruleSets = pdf.Line(pdf.T(strings.Join(d.RuleSets, ", ")+" ("), pdf.M("docs/architecture/RULES.md"), pdf.T(")"))
	}
	doc.KeyValues([]pdf.KV{
		{Key: "Methodology", Value: pdf.Line(pdf.T("EvidenceMesh test methodology "+MethodologyVersion+" ("), pdf.M("docs/methodology/METHODOLOGY.md"), pdf.T(")"))},
		{Key: "Rule set(s) in the run manifests", Value: ruleSets},
		{Key: "Drift rules", Value: pdf.Line(pdf.T("suspected, confirmed, resolved and flaky, as recorded with their thresholds in the ledger ("),
			pdf.M("docs/architecture/RULES.md"), pdf.T(`, "Drift")`))},
		{Key: "Performance characteristics", Value: pdf.Line(pdf.T("formulas in "), pdf.M("docs/methodology/METHODOLOGY.md"), pdf.T(" §8"))},
	})

	// F. Fixture summary.
	section("fixtures")
	doc.Para(pdf.Plain("Each fixture is a purpose-built known dataset. The counts below come from the expected results (ground truth) of the first " +
		"run in the period that used the fixture; its hash is committed to by that run's signed manifest."))
	if len(d.Fixtures) == 0 {
		none("None: no run, and therefore no fixture, in this period.")
	}
	for _, f := range d.Fixtures {
		doc.Heading(pdf.Plain(f.Name + "@" + f.Version))
		doc.KeyValues([]pdf.KV{
			{Key: "Provider / evidence type", Value: pdf.Plain(f.Provider + " / " + f.EvidenceType)},
			{Key: "Used by", Value: pdf.Line(pdf.M(strings.Join(f.Streams, ", ")))},
			{Key: "Fixture source hash", Value: pdf.Line(pdf.M(f.SourceHash))},
			{Key: "Expected-results hash", Value: pdf.Line(pdf.M(f.ExpectedHash))},
			{Key: "Expected items / child objects", Value: pdf.Plain(fmt.Sprintf("%d / %d", f.Items, f.Children))},
		})
		kt := pdf.Table{Columns: []pdf.Column{{Header: "Kind", Width: 3}, {Header: "Expected objects", Width: 1, Align: pdf.Right}}}
		for _, k := range f.Kinds {
			kt.Rows = append(kt.Rows, []pdf.Text{pdf.Plain(k.Kind), pdf.Plain(strconv.Itoa(k.Count))})
		}
		doc.Table(kt)
		st := pdf.Table{Columns: []pdf.Column{{Header: "Stress data: expected objects …", Width: 3}, {Header: "Count", Width: 1, Align: pdf.Right}}}
		for _, s := range f.Stress {
			st.Rows = append(st.Rows, []pdf.Text{pdf.Plain(s.Label), pdf.Plain(strconv.Itoa(s.Count))})
		}
		doc.Table(st)
	}

	// G. Configuration fingerprints.
	section("configuration")
	doc.Para(pdf.Plain("The configuration fingerprint hashes each of our own components (engine, rule set, collector, normalisers, fixture, recipe, " +
		"API metadata, tenant settings, environment). Each run pack's check V16 recomputed it. Each run report shows the full configuration."))
	if len(d.Configs) > 0 {
		ct := pdf.Table{Columns: []pdf.Column{{Header: "Stream", Width: 1.6}, {Header: "Fingerprint", Width: 1.3}, {Header: "Versions", Width: 1.6},
			{Header: "Runs", Width: 0.5, Align: pdf.Right}, {Header: "First / last run", Width: 1.3}, {Header: "Changed since the row above", Width: 1.1}}}
		for _, c := range d.Configs {
			changed := pdf.Line(pdf.T("–"))
			if len(c.Changed) > 0 {
				changed = pdf.Line(pdf.B(strings.Join(c.Changed, ", ")).In(pdf.Warn))
			}
			ct.Rows = append(ct.Rows, []pdf.Text{pdf.Line(pdf.M(c.Stream)), pdf.Line(pdf.M(shorten(c.SHA256, 20))),
				pdf.Plain("engine " + c.Engine + "\ncollector " + c.Collector + "\nrule set " + c.RuleSet + "\nnormalisers " + c.Normalizers),
				pdf.Plain(strconv.Itoa(c.Runs)), pdf.Line(pdf.M(utcDay(c.FirstRun) + "\n" + utcDay(c.LastRun))), changed})
		}
		doc.Table(ct)
	} else {
		none("None: no run in this period.")
	}

	// H. Results.
	section("runs")
	doc.Heading(pdf.Plain("Results by stream"))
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
	doc.Heading(pdf.Plain("Every run in the period"))
	if len(d.Runs) > 0 {
		doc.Table(runTable(d.Runs, true))
		doc.Small(pdf.Line(pdf.T("Each run's full results, raw provider responses and per-run report are in "), pdf.M("runs/<run>/"),
			pdf.T(" of the period pack. Findings covered by documented provider limitations are not counted here; section L lists them.")))
	} else {
		none("None: no run was recorded in this period.")
	}
	doc.Heading(pdf.Plain("Assessment of compliance with acceptance criteria"))
	doc.Para(pdf.Plain("Each run's plan pre-registers one explicit acceptance criterion per assertion; its manifest records, criterion by " +
		"criterion, whether it was met (recomputed offline by check V19). The counts below are runs of the period. A criterion is not assessed " +
		"in a SEED_INCOMPLETE run. The full criteria and the findings behind each outcome are in each run's report."))
	for _, cs := range d.Criteria {
		if cs.Runs == 0 {
			continue
		}
		doc.Para(pdf.Line(pdf.M(cs.Stream)))
		if len(cs.Rows) > 0 {
			ct := pdf.Table{Columns: []pdf.Column{{Header: "ID", Width: 1.6}, {Header: "Criterion (as pre-registered)", Width: 4.2},
				{Header: "Runs", Width: 0.6, Align: pdf.Right}, {Header: "Met", Width: 0.6, Align: pdf.Right},
				{Header: "Not met", Width: 0.7, Align: pdf.Right}, {Header: "Not assessed", Width: 0.8, Align: pdf.Right}}}
			for _, r := range cs.Rows {
				text := pdf.Line(pdf.T(r.Criterion))
				if r.Versions > 1 {
					text = append(text, pdf.T(fmt.Sprintf(" (%d versions of this criterion in the period; first shown)", r.Versions)).In(pdf.Muted))
				}
				ct.Rows = append(ct.Rows, []pdf.Text{pdf.Line(pdf.M(r.ID)), text, pdf.Plain(strconv.Itoa(r.Runs)), pdf.Plain(strconv.Itoa(r.Met)),
					pdf.Line(badCount(r.NotMet)), pdf.Plain(strconv.Itoa(r.NotAssessed))})
			}
			doc.Table(ct)
		}
		if cs.WithoutCriteria > 0 {
			doc.Para(pdf.Plain(fmt.Sprintf("%d of %d run(s) of this stream have no per-assertion criteria: their plans were sealed before criteria version %s.",
				cs.WithoutCriteria, cs.Runs, evidence.CriteriaVersion)))
		}
	}
	if len(d.Runs) == 0 {
		none("None: no run was recorded in this period.")
	}

	// I. Performance characteristics.
	section("performance")
	doc.Para(pdf.Plain("Descriptive test statistics over the N conclusive runs of each stream between " + utcDay(idx.PeriodFrom) + " and " +
		utcDay(idx.PeriodTo) + " (INCONCLUSIVE and SEED_INCOMPLETE runs are left out). They describe what these tests observed. They are not a statement that any " +
		"method is fit for a purpose. Formulas: docs/methodology/METHODOLOGY.md §8. Rates are truncated, never rounded up, to two decimals."))
	pt := pdf.Table{Columns: []pdf.Column{{Header: "Stream", Width: 1.5}, {Header: "N (of runs)", Width: 0.8, Align: pdf.Right},
		{Header: "Item completeness", Width: 1.1}, {Header: "Child-object completeness", Width: 1.1}, {Header: "Repeatability", Width: 1},
		{Header: "Distinct finding sets", Width: 0.7, Align: pdf.Right}, {Header: "Reference finding set", Width: 1.8}}}
	for _, p := range d.Performance {
		n := fmt.Sprintf("%d (of %d)", p.N, p.Runs)
		if p.N == 0 {
			muted := pdf.Line(pdf.T("not computed: no conclusive run of this stream in the period").In(pdf.Muted))
			pt.Rows = append(pt.Rows, []pdf.Text{pdf.Line(pdf.M(p.Stream)), pdf.Plain(n), muted, pdf.Plain("–"), pdf.Plain("–"), pdf.Plain("–"), pdf.Plain("–")})
			continue
		}
		ref := pdf.Line(pdf.T("no findings"))
		if len(p.Reference) > 0 {
			ref = pdf.Line(pdf.M(strings.Join(p.Reference, "; ")))
		}
		pt.Rows = append(pt.Rows, []pdf.Text{pdf.Line(pdf.M(p.Stream)), pdf.Plain(n),
			pdf.Plain(fmt.Sprintf("%s\n(%d / %d)", p.ItemRate, p.MatchedItems, p.ExpectedItems)),
			pdf.Plain(fmt.Sprintf("%s\n(%d / %d)", p.ChildRate, p.MatchedChildren, p.ExpectedChildren)),
			pdf.Plain(fmt.Sprintf("%s\n(%d / %d)", p.Repeatability, p.SameSet, p.N)),
			pdf.Plain(strconv.Itoa(p.DistinctSets)), ref})
	}
	doc.Table(pt)
	doc.Small(pdf.Plain("Completeness counts expected items that were returned and identified (by provider ID or marker); whether each item kept its " +
		"meaning is measured by the findings. Child objects are counted for returned items only. Repeatability is the share of conclusive runs whose " +
		"set of finding signatures equals the most common set (a tie goes to the set seen first)."))

	// J. Drift.
	section("drift")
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
		none("No drift state changes in this period.")
	}
	doc.Small(pdf.Plain("Provider change notices from the change watcher are not part of period pack format version 1, so no provider change entry is linked here."))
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
		none("None: no drift issue was open at " + utcDay(idx.PeriodTo) + ".")
	}

	// K. Anomalies.
	section("anomalies")
	doc.Heading(pdf.Plain("Flaky signatures"))
	if len(d.Flaky) > 0 {
		ft := pdf.Table{Columns: []pdf.Column{{Header: "Stream", Width: 1.4}, {Header: "Rule", Width: 0.8}, {Header: "Subject", Width: 1.5},
			{Header: "Presence in the period's conclusive runs", Width: 1.3}, {Header: "Flips", Width: 0.5, Align: pdf.Right},
			{Header: "Flagged flaky", Width: 1.2}, {Header: "Ledger window at period end", Width: 1.1}}}
		for _, f := range d.Flaky {
			flagged := "before the period"
			if len(f.FlaggedAt) > 0 {
				ts := make([]string, len(f.FlaggedAt))
				for i, t := range f.FlaggedAt {
					ts[i] = utcDay(t)
				}
				flagged = strings.Join(ts, "\n")
			}
			window := "–"
			if f.Window != "" {
				window = f.Window
			}
			ft.Rows = append(ft.Rows, []pdf.Text{pdf.Line(pdf.M(f.Stream)), pdf.Plain(f.Rule), pdf.Line(pdf.M(f.Signature)), pdf.Line(pdf.M(f.Pattern)),
				pdf.Plain(strconv.Itoa(f.Flips)), pdf.Line(pdf.M(flagged)), pdf.Line(pdf.M(window))})
		}
		doc.Table(ft)
		doc.Small(pdf.Plain("Presence, oldest run first: X = the finding was present, - = absent. A flaky signature is tracked, never dropped; " +
			"its significance is for the recipient to assess."))
	} else {
		none("None: no finding signature was flaky in this period.")
	}
	doc.Heading(pdf.Plain("INCONCLUSIVE and SEED_INCOMPLETE runs"))
	doc.Para(pdf.Plain("A run is INCONCLUSIVE when failure conditions coincided with degraded transport (throttling or server errors). " +
		"It neither confirms nor resolves drift and is left out of the performance characteristics."))
	if len(d.Inconclusive) > 0 {
		doc.Table(runTable(d.Inconclusive, false))
	} else {
		none("None: no INCONCLUSIVE run in this period.")
	}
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
		none("None: no scheduled slot without a run was recorded in this period.")
	}

	// L. Limitations.
	section("limitations")
	doc.Heading(pdf.Plain("Known-limitation entries declared in the plans"))
	doc.Para(pdf.Plain("Documented provider behaviours that make a rule fire although collection behaves as documented. A matching finding is " +
		"classed expected: it does not fail the run and it is listed below, never dropped."))
	if len(d.Applied) > 0 {
		lt := pdf.Table{Columns: []pdf.Column{{Header: "ID", Width: 1.2}, {Header: "Provider", Width: 0.7}, {Header: "Rule", Width: 0.8},
			{Header: "Scope", Width: 1}, {Header: "Reason", Width: 2}, {Header: "Source", Width: 1.6}, {Header: "Runs", Width: 0.5, Align: pdf.Right}}}
		for _, l := range d.Applied {
			lt.Rows = append(lt.Rows, []pdf.Text{pdf.Line(pdf.M(l.ID)), pdf.Plain(l.Provider), pdf.Plain(l.Rule), pdf.Plain(strings.TrimSpace(l.Kind + " " + l.Field)),
				pdf.Plain(l.Reason), pdf.Line(pdf.M(l.Source)), pdf.Plain(strconv.Itoa(l.Runs))})
		}
		doc.Table(lt)
	} else {
		none("None: no plan in this period declared a known limitation.")
	}
	doc.Heading(pdf.Plain("Findings observed under a documented limitation"))
	if len(d.Observed) > 0 {
		ot := pdf.Table{Columns: []pdf.Column{{Header: "Stream", Width: 1.6}, {Header: "Limitation", Width: 1.3}, {Header: "Rule", Width: 0.8},
			{Header: "Subject", Width: 2}, {Header: "Runs", Width: 0.7, Align: pdf.Right}}}
		for _, o := range d.Observed {
			ot.Rows = append(ot.Rows, []pdf.Text{pdf.Line(pdf.M(o.Stream)), pdf.Line(pdf.M(o.Limitation)), pdf.Plain(o.Rule), pdf.Line(pdf.M(o.Signature)),
				pdf.Plain(fmt.Sprintf("%d of %d", o.Runs, o.StreamRuns))})
		}
		doc.Table(ot)
	} else {
		none("None: no finding was classed expected in this period.")
	}
	doc.Heading(pdf.Plain("Limitations of the method of testing"))
	doc.Para(pdf.Line(pdf.T("Section C lists what these results do not cover. "), pdf.M("docs/methodology/METHODOLOGY.md"),
		pdf.T(" §5 explains what a PASS does not show.")))

	// M. References.
	section("references")
	rt := pdf.Table{Columns: []pdf.Column{{Header: "Reference", Width: 1.6}, {Header: "Location", Width: 1.6}, {Header: "Relevance", Width: 2}}}
	for _, r := range d.References {
		rt.Rows = append(rt.Rows, []pdf.Text{pdf.Plain(r.Title), pdf.Line(pdf.M(r.Location)), pdf.Plain(r.Note)})
	}
	doc.Table(rt)
	doc.Small(pdf.Plain("The provider documentation cited by each known limitation is in section L."))

	// N. Personnel and roles.
	section("personnel")
	doc.KeyValues([]pdf.KV{
		{Key: "Test design", Value: pdf.Plain("EvidenceMesh: fixtures, rules and acceptance criteria (methodology " + MethodologyVersion + ")")},
		{Key: "Plan registration, seeding, collection and reconciliation", Value: pdf.Plain("EvidenceMesh software, automated (scheduler or command line); no person decides a result")},
		{Key: "Signing", Value: pdf.Plain("The publisher's signing key, as checked by each run pack (V02, V03) and by the period index (P02)")},
	})
	doc.Para(pdf.Plain("Signed packs of format version 1 record no named personnel."))
	todo("the person(s) reviewing these results, independent evaluation, and plan sign-off. EvidenceMesh does not fill these in.")

	// O. Integrity and raw data.
	section("integrity")
	doc.Para(pdf.Line(pdf.T("The checks below were run offline when this report was generated. Anyone can repeat them with "), pdf.M("emverify"),
		pdf.T(" or by following "), pdf.M("docs/methodology/VERIFYING_EVIDENCE.md"), pdf.T(` (section "Period Validation Evidence Packs").`)))
	doc.Table(checksTable(d.Verify.Checks))
	doc.KeyValues([]pdf.KV{
		{Key: "Index signed and time-stamped", Value: pdf.Line(pdf.M(utcDay(d.BundleTime)))},
		{Key: "Ledger head", Value: pdf.Line(pdf.M(idx.Ledger.HeadHash), pdf.T(fmt.Sprintf(" (%d entries)", idx.Ledger.Entries)))},
		{Key: "Ledger SHA-256", Value: pdf.Line(pdf.M(idx.Ledger.SHA256))},
	})
	doc.Heading(pdf.Plain("Raw-data access"))
	doc.Para(pdf.Line(pdf.T(fmt.Sprintf("The period pack is available for inspection. It holds, for each of its %d run(s), the signed plan and manifest "+
		"with their RFC 3161 tokens (", len(d.Runs))), pdf.M("runs/<run>/plan.dsse.json"), pdf.T(", "), pdf.M("plan.tsr"), pdf.T(", "),
		pdf.M("manifest.dsse.json"), pdf.T(", "), pdf.M("manifest.tsr"), pdf.T("), the expected results ("), pdf.M("ground-truth.json"),
		pdf.T("), every collected record ("), pdf.M("collection.json"),
		pdf.T(fmt.Sprintf(") and every raw provider response (%d file(s) in all, under ", d.Captures)), pdf.M("captures/"),
		pdf.T(", each named by its SHA-256). It also holds the complete drift ledger ("), pdf.M("ledger.jsonl"), pdf.T("), the signed index ("),
		pdf.M("bundle.json"), pdf.T(", "), pdf.M("bundle.dsse.json"), pdf.T(", "), pdf.M("bundle.tsr"), pdf.T("), the publisher key(s) and key history ("),
		pdf.M("keys/"), pdf.T(") and "), pdf.M("VERIFY.md"), pdf.T(", a short guide to verifying the pack.")))

	// P. Clause map.
	section("clausemap")
	doc.Para(pdf.Plain("Each section of this report carries the clauses it supports in its margin. Each run report has its own clause map."))
	cm := pdf.Table{Columns: []pdf.Column{{Header: "Section", Width: 1.6}, {Header: "Clauses", Width: 2}, {Header: "Supplied by", Width: 1.3}}}
	for _, s := range PeriodSections {
		cm.Rows = append(cm.Rows, []pdf.Text{pdf.Plain(s.Heading()), pdf.Plain(strings.Join(s.Clauses, "; ")), pdf.Plain(s.SuppliedBy)})
	}
	for _, s := range CustomerRecords {
		cm.Rows = append(cm.Rows, []pdf.Text{pdf.Plain(s.Title + " (not in this report)"), pdf.Plain(strings.Join(s.Clauses, "; ")), pdf.Plain(s.SuppliedBy)})
	}
	doc.Table(cm)
	doc.EndSection()
	doc.Small(pdf.Plain("Generated " + utcDay(d.GeneratedAt) + " by EvidenceMesh from a period pack that passed offline verification. " +
		"This report is a readable view of the signed pack. Where they differ, the signed pack is authoritative."))
	renderingNote(doc)
	return finishPDF(doc, "period report")
}

// runTable lists runs; withVerdict adds the result column.
func runTable(runs []PeriodRun, withVerdict bool) pdf.Table {
	cols := []pdf.Column{{Header: "Time (RFC 3161)", Width: 1.25}, {Header: "Stream", Width: 1.9}, {Header: "Run", Width: 1.6}}
	if withVerdict {
		cols = append(cols, pdf.Column{Header: "Result", Width: 0.9})
	}
	cols = append(cols, pdf.Column{Header: "Findings", Width: 0.65, Align: pdf.Right}, pdf.Column{Header: "Rules", Width: 1.3},
		pdf.Column{Header: "Acceptance criteria", Width: 1.2})
	t := pdf.Table{Columns: cols}
	for _, r := range runs {
		row := []pdf.Text{pdf.Line(pdf.M(utcDay(r.At))), pdf.Line(pdf.M(r.Stream)), pdf.Line(pdf.M(r.RunID))}
		if withVerdict {
			row = append(row, pdf.Line(pdf.B(string(r.Verdict)).In(verdictColor(r.VerdictClass))))
		}
		row = append(row, pdf.Plain(strconv.Itoa(r.Findings)), pdf.Plain(r.Rules), pdf.Plain(r.CriteriaText()))
		t.Rows = append(t.Rows, row)
	}
	return t
}

// numbered joins items as "1. a\n2. b".
func numbered(items []string) string {
	parts := make([]string, len(items))
	for i, s := range items {
		parts[i] = strconv.Itoa(i+1) + ". " + s
	}
	return strings.Join(parts, "\n")
}
