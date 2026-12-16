package report_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
)

func TestPeriodReport(t *testing.T) {
	e := bundletest.Standard(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(2*time.Hour+30*time.Minute))
	d, err := report.BuildPeriod(dir, report.PeriodChecks{}, e.Strict(), bundletest.T0.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if d.Totals.Runs != 3 || d.Totals.Pass != 1 || d.Totals.Fail != 2 || len(d.Open) == 0 {
		t.Fatalf("totals %+v, open %d", d.Totals, len(d.Open))
	}
	if d.Runs[1].Findings == 0 || !strings.Contains(d.Runs[1].Rules, "MEAN-002") {
		t.Fatalf("failing run summary = %+v", d.Runs[1])
	}
	html, err := report.RenderPeriodHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{
		"Period Validation Evidence Report", "every run", "MEAN-002", "CONFIRMED", "Continuity with an earlier period pack was not checked",
		"Published ledger heads were not checked",
		"P05 Every recorded run and gap in the period is included", d.Index.Ledger.HeadHash, "width:67%",
		"None: no scheduled slot without a run was recorded in this period.",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("report lacks %q", want)
		}
	}
	if strings.Contains(s, "ZgotmplZ") {
		t.Error("template produced an unsafe-content placeholder")
	}
	if v := report.LintHTML(s); len(v) > 0 {
		t.Errorf("forbidden wording: %v", v)
	}
	if os.Getenv("EM_KEEP_REPORT") != "" {
		_ = os.WriteFile(os.Getenv("EM_KEEP_REPORT"), html, 0o600)
	}
}

func TestPeriodReportContinuityAndQuietStream(t *testing.T) {
	e := bundletest.New(t)
	e.Run(t, bundletest.T0, sim.DefaultProfile())
	first, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(time.Hour))
	e.Set = bundletest.LoadSet(t, "sim-files-core")
	e.Run(t, bundletest.T0.Add(2*time.Hour), sim.DefaultProfile())
	second, _ := e.Build(t, bundletest.T0.Add(90*time.Minute), bundletest.T0.Add(3*time.Hour))
	d, err := report.BuildPeriod(second, report.PeriodChecks{Previous: first}, e.Strict(), bundletest.T0)
	if err != nil {
		t.Fatal(err)
	}
	if d.Continuity == "" {
		t.Fatal("P10 detail missing")
	}
	html, err := report.RenderPeriodHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Continuity checked (P10)", "no run in this period"} {
		if !strings.Contains(string(html), want) {
			t.Errorf("report lacks %q", want)
		}
	}
}

func TestPeriodReportRefusedForTamperedPack(t *testing.T) {
	e := bundletest.Standard(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour))
	if err := os.WriteFile(filepath.Join(dir, bundle.FileLedger), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := report.BuildPeriod(dir, report.PeriodChecks{}, e.Strict(), bundletest.T0); !errors.Is(err, report.ErrPeriodNotVerified) {
		t.Fatalf("err = %v, want ErrPeriodNotVerified", err)
	}
}

func TestPeriodReportShowsGaps(t *testing.T) {
	e := bundletest.New(t)
	e.Run(t, bundletest.T0, sim.DefaultProfile())
	e.Gap(t, bundletest.T0.Add(30*time.Minute), drift.Gap{From: "2026-12-02T09:00:00Z", To: "2026-12-04T09:00:00Z", Slots: 3,
		Reason: drift.GapMissed, Detail: "the scheduler was not running at these slot times"})
	e.Gap(t, bundletest.T0.Add(40*time.Minute), drift.Gap{From: "2026-12-05T09:00:00Z", To: "2026-12-05T09:00:00Z", Slots: 1,
		Reason: drift.GapFailed, Detail: "failed permanently after 3 attempt(s): consent revoked"})
	e.Run(t, bundletest.T0.Add(time.Hour), sim.DefaultProfile())
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(2*time.Hour))
	d, err := report.BuildPeriod(dir, report.PeriodChecks{}, e.Strict(), bundletest.T0)
	if err != nil {
		t.Fatal(err)
	}
	if d.Totals.Runs != 2 || d.Totals.GapSlots != 4 || len(d.Gaps) != 2 || len(d.Runs) != 2 {
		t.Fatalf("totals %+v, %d gaps, %d runs", d.Totals, len(d.Gaps), len(d.Runs))
	}
	html, err := report.RenderPeriodHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"scheduled slots without a run", "missed: the scheduler was not running",
		"2026-12-02 09:00:00 UTC → 2026-12-04 09:00:00 UTC", "failed: the run failed after all its attempts", "consent revoked",
		"4 slot(s) without a run"} {
		if !strings.Contains(string(html), want) {
			t.Errorf("report lacks %q", want)
		}
	}
}

func TestPeriodReportShowsPublishedHeads(t *testing.T) {
	e := bundletest.New(t)
	e.Run(t, bundletest.T0, sim.DefaultProfile())
	heads := e.Head(t, bundletest.T0.Add(10*time.Minute))
	e.Run(t, bundletest.T0.Add(time.Hour), sim.DefaultProfile())
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(2*time.Hour))
	data, err := os.ReadFile(heads) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	d, err := report.BuildPeriod(dir, report.PeriodChecks{Heads: data}, e.Strict(), bundletest.T0)
	if err != nil {
		t.Fatal(err)
	}
	html, err := report.RenderPeriodHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), "Published ledger heads checked (P11):") || !strings.Contains(string(html), "covers 1 of 2 entries") {
		t.Errorf("P11 not shown: %q", d.Heads)
	}
}

// Section H shows each run's assessment of compliance with its pre-registered acceptance criteria
// and, per stream, how often each criterion was met, in HTML, PDF and JSON.
func TestPeriodReportShowsCriteriaAssessment(t *testing.T) {
	e := bundletest.Standard(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(2*time.Hour+30*time.Minute))
	d, err := report.BuildPeriod(dir, report.PeriodChecks{}, e.Strict(), bundletest.T0.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if c := d.Runs[0].Criteria; c == nil || c.NotMet != 0 || c.Met != c.Criteria {
		t.Fatalf("baseline run criteria %+v", c)
	}
	if c := d.Runs[1].Criteria; c == nil || c.NotMet != 1 || c.NotMetIDs[0] != "AC-MEAN-002" {
		t.Fatalf("drift run criteria %+v", c)
	}
	var stream *report.CriteriaStream
	for i := range d.Criteria {
		if d.Criteria[i].Runs > 0 {
			stream = &d.Criteria[i]
		}
	}
	if stream == nil || stream.WithoutCriteria != 0 {
		t.Fatalf("criteria streams %+v", d.Criteria)
	}
	for _, r := range stream.Rows {
		want := report.CriteriaPeriodRow{ID: r.ID, Criterion: r.Criterion, Versions: 1, Runs: 3, Met: 3}
		if r.ID == "AC-MEAN-002" {
			want.Met, want.NotMet = 1, 2
		}
		if r != want {
			t.Errorf("row %+v, want %+v", r, want)
		}
	}
	html, err := report.RenderPeriodHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Assessment of compliance with acceptance criteria", "AC-MEAN-002", "1 of ", "not met: AC-MEAN-002", "check V19"} {
		if !strings.Contains(string(html), want) {
			t.Errorf("HTML lacks %q", want)
		}
	}
	if _, err := report.RenderPeriodPDF(d); err != nil {
		t.Fatal(err)
	}
	js, err := report.RenderPeriodJSON(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"acceptanceCriteria": [`, `"notMetIds": [`, `"outcome": "not-all-met"`} {
		if !strings.Contains(string(js), want) {
			t.Errorf("JSON lacks %q", want)
		}
	}
}
