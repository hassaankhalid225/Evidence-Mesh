package report

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/report/pdf"
)

// renderTwice renders with f twice, checks the files are byte-identical and structurally valid,
// lints the extracted text and returns the file and its text with all white space removed (table
// cells wrap identifiers and hashes across lines).
func renderTwice(t *testing.T, name string, f func() ([]byte, error)) ([]byte, string) {
	t.Helper()
	a, err := f()
	if err != nil {
		t.Fatal(err)
	}
	b, err := f()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("the same report data gave two different PDF files")
	}
	if err := pdf.Validate(a); err != nil {
		t.Fatal(err)
	}
	pages, err := pdf.ExtractText(a)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(pages, "\n\n")
	if v := LintText(text); len(v) > 0 {
		t.Errorf("forbidden wording in the extracted PDF text: %v", v)
	}
	for i, p := range pages {
		if !strings.Contains(p, "Page "+strconv.Itoa(i+1)+" of "+strconv.Itoa(len(pages))) {
			t.Errorf("page %d lacks its page number", i+1)
		}
	}
	if dir := os.Getenv("EM_PDF_OUT"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, name+".pdf"), a, 0o600)
	}
	return a, strings.Join(strings.Fields(text), "")
}

func wantAll(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, strings.Join(strings.Fields(w), "")) {
			t.Errorf("PDF text lacks %q", w)
		}
	}
}

func TestRunReportPDF(t *testing.T) {
	p := sim.DefaultProfile()
	p.ReactionsDropped = true
	dir := makePack(t, p)
	d, err := Build(dir, evidence.VerifyOptions{}, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	b, text := renderTwice(t, "run", func() ([]byte, error) { return RenderPDF(d) })
	wantAll(t, text, "Validation Evidence Report", "Recorded test result: FAIL", "COMP-004", d.Rules["COMP-004"].Name,
		"FSR Code 24.8.1–24.8.2", "CLAUSE MAP", "To be completed by the recipient", "Trust warnings from offline verification",
		"V14 Results recomputed independently", evidence.WordingText, "A. Identification and scope", "F. Raw data and integrity",
		d.Manifest.ResultHash, d.Manifest.RunID+" (plan "+d.Plan.PlanID+")", "This result does not cover", d.DoesNotApply[3],
		"Where they differ, the signed pack is authoritative.", d.Manifest.CollectionStarted+" -> "+d.Manifest.CollectionEnded,
		"Evidence: the request rows of collection.json")
	if !bytes.Contains(b, []byte("/CreationDate (D:20261215000000+00'00)")) {
		t.Error("CreationDate is not the report date from the data")
	}
	if bytes.Contains(b, []byte("ModDate")) {
		t.Error("ModDate written")
	}

	d.Manifest.Wording = "This method is validated and court-approved."
	if _, err := RenderPDF(d); err == nil || !strings.Contains(err.Error(), "FR-EVD-12") {
		t.Errorf("forbidden wording rendered to PDF: %v", err)
	}
}

func TestRunReportPDFExternalTools(t *testing.T) {
	q, qerr := exec.LookPath("qpdf")
	p, perr := exec.LookPath("pdftotext")
	if qerr != nil && perr != nil {
		t.Skip("neither qpdf nor pdftotext is installed")
	}
	d, err := Build(makePack(t, sim.DefaultProfile()), evidence.VerifyOptions{}, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	b, err := RenderPDF(d)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "run.pdf")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if qerr == nil {
		if out, err := exec.Command(q, "--check", path).CombinedOutput(); err != nil || !bytes.Contains(out, []byte("No syntax or stream encoding errors")) { // #nosec G204 -- test tool
			t.Errorf("qpdf --check: %v\n%s", err, out)
		}
	}
	if perr == nil {
		out, err := exec.Command(p, path, "-").CombinedOutput() // #nosec G204 -- test tool
		if err != nil || !bytes.Contains(out, []byte("Recorded test result:")) || bytes.Contains(out, []byte("Syntax Error")) {
			t.Errorf("pdftotext: %v\n%s", err, out)
		}
		if v := LintText(string(out)); len(v) > 0 {
			t.Errorf("forbidden wording in pdftotext output: %v", v)
		}
	}
}

func TestPeriodReportPDF(t *testing.T) {
	e := bundletest.Standard(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(2*time.Hour+30*time.Minute))
	d, err := BuildPeriod(dir, PeriodChecks{}, e.Strict(), bundletest.T0.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	_, text := renderTwice(t, "period", func() ([]byte, error) { return RenderPeriodPDF(d) })
	wantAll(t, text, "Period Validation Evidence Report", "This pack contains every run", "MEAN-002", "CONFIRMED",
		"Continuity with an earlier period pack was not checked", "Published ledger heads were not checked",
		"P05 Every recorded run and gap in the period is included", d.Index.Ledger.HeadHash, "33% pass, 67% fail",
		"None: no scheduled slot without a run was recorded in this period.", "SWGDE 18-Q-001 5.1.2.4", "H. Results: every run and its verdict", "Every run in the period",
		d.Index.Wording, "Our configuration")

	// Gaps, with the arrow written as "->".
	g := bundletest.New(t)
	g.Run(t, bundletest.T0, sim.DefaultProfile())
	g.Gap(t, bundletest.T0.Add(30*time.Minute), drift.Gap{From: "2026-12-02T09:00:00Z", To: "2026-12-04T09:00:00Z", Slots: 3,
		Reason: drift.GapMissed, Detail: "the scheduler was not running at these slot times"})
	g.Run(t, bundletest.T0.Add(time.Hour), sim.DefaultProfile())
	gdir, _ := g.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(2*time.Hour))
	gd, err := BuildPeriod(gdir, PeriodChecks{}, g.Strict(), bundletest.T0)
	if err != nil {
		t.Fatal(err)
	}
	_, gtext := renderTwice(t, "period-gaps", func() ([]byte, error) { return RenderPeriodPDF(gd) })
	wantAll(t, gtext, "missed: the scheduler was not running", "2026-12-02 09:00:00 UTC -> 2026-12-04 09:00:00 UTC", "Scheduled slots without a run")

	gd.Index.Wording = "These runs are court-approved."
	if _, err := RenderPeriodPDF(gd); err == nil || !strings.Contains(err.Error(), "FR-EVD-12") {
		t.Errorf("forbidden wording rendered to PDF: %v", err)
	}
}

func TestWeeklyReportPDF(t *testing.T) {
	l := weeklyLedger(t)
	changes := []WeeklyChangeInput{
		{ID: "c1", Source: "slack-changelog", Providers: []string{"slack"}, Title: "Cursor format changed (see \\docs)", Link: "https://example.invalid/changelog#cursor",
			Published: "2026-12-09T00:00:00Z", Candidate: []string{`mentions "cursor"`}},
	}
	w, err := BuildWeekly(l, "2026-W50", changes, true)
	if err != nil {
		t.Fatal(err)
	}
	w.Streams[len(w.Streams)-1].Events = append(w.Streams[len(w.Streams)-1].Events, drift.Event{Stream: "x", Signature: "s9", Rule: "COMP-001",
		To: drift.Suspected, RunID: "run_x", At: "2026-12-12T09:00:00Z", ConfigChanged: []string{"collector", "recipe"}})
	b, text := renderTwice(t, "weekly", func() ([]byte, error) { return RenderWeeklyPDF(w) })
	wantAll(t, text, "Weekly Drift Report", "ISO week 2026-W50 · 2026-12-07 00:00:00 UTC -> 2026-12-14 00:00:00 UTC (end exclusive)",
		"Drift detected", "Under confirmation", "Not tested", "Inconclusive", "Cursor format changed (see \\docs)",
		"https://example.invalid/changelog#cursor", "How the status is decided", WeeklyStatusRules[1], WeeklyNote,
		"EvidenceMesh's own configuration changed between the runs: collector, recipe", w.Ledger.HeadHash, "sim/chat/a/x — Drift detected")
	if bytes.Contains(b, []byte("CreationDate")) {
		t.Error("the weekly PDF has no report date in its data, so it must not carry a CreationDate")
	}

	// The PDF is a function of the JSON: rendering from the parsed JSON gives the same file.
	j, err := WeeklyJSON(w)
	if err != nil {
		t.Fatal(err)
	}
	var back Weekly
	if err := json.Unmarshal(j, &back); err != nil {
		t.Fatal(err)
	}
	if again, err := RenderWeeklyPDF(&back); err != nil || !bytes.Equal(again, b) {
		t.Errorf("PDF from the JSON differs: %v", err)
	}

	next, _ := BuildWeekly(l, "2026-W51", nil, false)
	_, ntext := renderTwice(t, "weekly-next", func() ([]byte, error) { return RenderWeeklyPDF(next) })
	wantAll(t, ntext, "No change watcher log was supplied for this report.")
	empty, _ := BuildWeekly(l, "2026-W40", nil, true)
	_, etext := renderTwice(t, "weekly-empty", func() ([]byte, error) { return RenderWeeklyPDF(empty) })
	wantAll(t, etext, "The ledger records no stream up to the end of this week.",
		"The change watcher recorded no drift candidate dated in this week for the providers above.")

	w.Note = "Every stream is certified."
	if _, err := RenderWeeklyPDF(w); err == nil || !strings.Contains(err.Error(), "FR-EVD-12") {
		t.Errorf("forbidden wording rendered to PDF: %v", err)
	}
}

func TestPDFRenderingNote(t *testing.T) {
	l := weeklyLedger(t)
	w, err := BuildWeekly(l, "2026-W50", []WeeklyChangeInput{{ID: "c1", Source: "s", Providers: []string{"slack"}, Title: "Emoji 😀 and 漢字",
		Published: "2026-12-09T00:00:00Z", Candidate: []string{"x"}}}, true)
	if err != nil {
		t.Fatal(err)
	}
	_, text := renderTwice(t, "weekly-unicode", func() ([]byte, error) { return RenderWeeklyPDF(w) })
	wantAll(t, text, "Emoji [U+1F600] and [U+6F22][U+5B57]", "3 character(s) outside it")
}
