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
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
)

func TestPeriodReport(t *testing.T) {
	e := bundletest.Standard(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(2*time.Hour+30*time.Minute))
	d, err := report.BuildPeriod(dir, "", e.Strict(), bundletest.T0.Add(24*time.Hour))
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
		"P05 Every recorded run in the period is included", d.Index.Ledger.HeadHash, "width:67%",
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
	d, err := report.BuildPeriod(second, first, e.Strict(), bundletest.T0)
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
	if _, err := report.BuildPeriod(dir, "", e.Strict(), bundletest.T0); !errors.Is(err, report.ErrPeriodNotVerified) {
		t.Fatalf("err = %v, want ErrPeriodNotVerified", err)
	}
}
