package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/report"
	"github.com/hassaankhalid225/evidence-mesh/internal/report/pdf"
)

func TestReportCommand(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	keys := filepath.Join(store, "keys")
	fx := oneFixtureDir(t, dir)
	for _, p := range []string{"baseline", "edit-flag-removed"} {
		if code, _, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--store", store, "--drift", p); code != 0 {
			t.Fatalf("demo %s: %s", p, e)
		}
	}
	if code, out, e := runCLI("heads", "--store", store); code != 0 || !strings.Contains(out, "2 entries") {
		t.Fatalf("heads: %d %q %q", code, out, e)
	}
	p1 := filepath.Join(dir, "p1")
	if code, _, e := runCLI("bundle", "--store", store, "--out", p1); code != 0 {
		t.Fatalf("bundle: %s", e)
	}
	trust := []string{"--key", filepath.Join(keys, fileRootPub), "--tsa-root", filepath.Join(keys, "dev-tsa-root.pem"),
		"--key-history", filepath.Join(keys, fileHistory)}

	code, out, e := runCLI(append([]string{"report", "--period", p1, "--pdf"}, trust...)...)
	if code != 0 || !strings.Contains(out, "2 runs") || !strings.Contains(out, "0 trust warnings") || !strings.Contains(out, ".report.pdf (sha256 ") {
		t.Fatalf("period report: %d %q %q", code, out, e)
	}
	checkPDF(t, p1+".report.pdf", "Period Validation Evidence Report")
	html, err := os.ReadFile(p1 + ".report.html") // #nosec G304 -- test temp dir
	if err != nil || !strings.Contains(string(html), "Period Validation Evidence Report") {
		t.Fatalf("period report HTML: %v", err)
	}
	if _, err := os.Stat(p1 + ".report.json"); err == nil {
		t.Error("JSON written without --format json")
	}

	// --format json: the same report as period-report/v1, next to the pack by default.
	code, out, e = runCLI(append([]string{"report", "--period", p1, "--format", "json"}, trust...)...)
	if code != 0 || !strings.Contains(out, p1+".report.json (2 runs") {
		t.Fatalf("period report JSON: %d %q %q", code, out, e)
	}
	checkPeriodJSON(t, p1+".report.json", 2)
	if code, _, e := runCLI(append([]string{"report", "--period", p1, "--format", "json", "--out", filepath.Join(dir, "p1.json")}, trust...)...); code != 0 {
		t.Fatalf("period report JSON --out: %s", e)
	}
	a, _ := os.ReadFile(p1 + ".report.json")           // #nosec G304 -- test temp dir
	b, _ := os.ReadFile(filepath.Join(dir, "p1.json")) // #nosec G304 -- test temp dir
	if !bytes.Equal(dropGeneratedAt(a), dropGeneratedAt(b)) {
		t.Error("two JSON reports of the same pack differ in more than the report time")
	}

	// --as-of fixes the report time: two runs give the same bytes, as JSON and as HTML.
	const asOf = "2026-12-16T00:00:00Z"
	for _, f := range []string{"json", "html"} {
		var got [][]byte
		for i := 0; i < 2; i++ {
			dst := filepath.Join(dir, fmt.Sprintf("asof-%d.%s", i, f))
			if code, _, e := runCLI(append([]string{"report", "--period", p1, "--format", f, "--as-of", asOf, "--out", dst}, trust...)...); code != 0 {
				t.Fatalf("--as-of %s: %s", f, e)
			}
			b, err := os.ReadFile(dst) // #nosec G304 -- test temp dir
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, b)
		}
		if !bytes.Equal(got[0], got[1]) {
			t.Errorf("--as-of %s: two reports of the same pack differ", f)
		}
		if f == "json" && !bytes.Contains(got[0], []byte(`"generatedAt": "`+asOf+`"`)) {
			t.Errorf("--as-of not used as generatedAt")
		}
	}

	// The second period pack continues the first.
	if code, _, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--store", store); code != 0 {
		t.Fatalf("demo: %s", e)
	}
	p2 := filepath.Join(dir, "p2")
	if code, _, e := runCLI("bundle", "--store", store, "--out", p2); code != 0 {
		t.Fatalf("bundle 2: %s", e)
	}
	dst := filepath.Join(dir, "p2.html")
	heads := filepath.Join(store, "heads.jsonl")
	if code, out, e := runCLI(append([]string{"report", "--period", p2, "--previous", p1, "--heads", heads, "--out", dst}, trust...)...); code != 0 || !strings.Contains(out, "3 runs") {
		t.Fatalf("period report with --previous: %d %q %q", code, out, e)
	}
	if html, err := os.ReadFile(dst); err != nil || !strings.Contains(string(html), "unchanged prefix") || // #nosec G304 -- test temp dir
		!strings.Contains(string(html), "Published ledger heads checked (P11)") {
		t.Fatalf("continuity or published heads not shown: %v", err)
	}
	if code, _, _ := runCLI(append([]string{"report", "--period", p2, "--heads", filepath.Join(dir, "missing"), "--out", dst}, trust...)...); code != 1 {
		t.Error("missing --heads file accepted")
	}

	// A run report still works.
	runs := runDirs(t, store)
	if code, out, e := runCLI(append([]string{"report", "--pack", runs[0], "--out", filepath.Join(dir, "run.html")}, trust...)...); code != 0 || !strings.Contains(out, "verdict") {
		t.Fatalf("run report: %d %q %q", code, out, e)
	}
	if _, err := os.Stat(filepath.Join(dir, "run.pdf")); err == nil {
		t.Error("PDF written without --pdf")
	}
	var runReports [][]byte
	for i := 0; i < 2; i++ {
		dst := filepath.Join(dir, fmt.Sprintf("run-asof-%d.html", i))
		if code, _, e := runCLI(append([]string{"report", "--pack", runs[0], "--as-of", "2026-12-16T09:30:00Z", "--out", dst}, trust...)...); code != 0 {
			t.Fatalf("run report --as-of: %s", e)
		}
		b, _ := os.ReadFile(dst) // #nosec G304 -- test temp dir
		runReports = append(runReports, b)
	}
	if len(runReports[0]) == 0 || !bytes.Equal(runReports[0], runReports[1]) {
		t.Error("run report --as-of: two reports of the same pack differ")
	}
	if code, out, e := runCLI(append([]string{"report", "--pack", runs[0], "--out", filepath.Join(dir, "run.html"), "--pdf"}, trust...)...); code != 0 || !strings.Contains(out, "run.pdf") {
		t.Fatalf("run report --pdf: %d %q %q", code, out, e)
	}
	checkPDF(t, filepath.Join(dir, "run.pdf"), "Validation Evidence Report")

	// Usage errors and a tampered period pack.
	for _, args := range [][]string{
		{"report"},
		{"report", "--pack", runs[0], "--period", p1},
		{"report", "--pack", runs[0], "--previous", p1},
		{"report", "--pack", runs[0], "--heads", heads},
		{"report", "--pack", runs[0], "--format", "json"},
		{"report", "--period", p1, "--format", "json", "--pdf"},
		{"report", "--period", p1, "--format", "xml"},
		{"report", "--period", p1, "--as-of", "yesterday"},
		{"report", "--period", p1, "--as-of", "2026-12-16T05:00:00+05:00"},
		{"report", "--period", p1, "--as-of", "2026-12-16T00:00:00.5Z"},
		{"report", "--period", p1, "--as-of", "2026-12-16"},
		{"report", "--pack", runs[0], "--as-of", "2026-12-16T00:00:00-01:00"},
		{"heads", "extra"},
	} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: code %d, want 2", args, code)
		}
	}
	if code, _, _ := runCLI("heads", "--store", filepath.Join(dir, "no-store")); code != 1 {
		t.Error("heads published for a store without a ledger")
	}
	if code, _, _ := runCLI("report", "--period", p1, "--key-history", filepath.Join(dir, "missing")); code != 1 {
		t.Error("missing --key-history file accepted")
	}
	if err := os.WriteFile(filepath.Join(p1, "bundle.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI(append([]string{"report", "--period", p1, "--out", filepath.Join(dir, "bad.html")}, trust...)...); code != 1 || !strings.Contains(e, "does not verify") {
		t.Fatalf("tampered period pack: %d %q", code, e)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad.html")); err == nil {
		t.Fatal("a report was written for a pack that does not verify")
	}
	if code, _, _ := runCLI(append([]string{"report", "--period", p1, "--format", "json", "--out", filepath.Join(dir, "bad.json")}, trust...)...); code != 1 {
		t.Fatal("JSON report of a tampered period pack accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "bad.json")); err == nil {
		t.Fatal("a JSON report was written for a pack that does not verify")
	}
	if got := pdfPath("x/report"); got != "x/report.pdf" {
		t.Errorf("pdfPath without extension: %q", got)
	}
}

// checkPeriodJSON checks a period-report/v1 file: schema, run count, and every section with
// clauseRefs or an explicit clauseNone (FR-EVD-06). The full schema test is in internal/report.
func checkPeriodJSON(t *testing.T, path string, runs int) {
	t.Helper()
	b, err := os.ReadFile(path) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Schema string `json:"schema"`
		Totals struct {
			Runs int `json:"runs"`
		} `json:"totals"`
		Sections []struct {
			ID         string    `json:"id"`
			ClauseRefs []string  `json:"clauseRefs"`
			ClauseNone *struct{} `json:"clauseNone"`
		} `json:"sections"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Schema != report.PeriodReportSchemaURI || doc.Totals.Runs != runs || len(doc.Sections) != len(report.PeriodSections) {
		t.Fatalf("%s: schema %q, %d runs, %d sections", path, doc.Schema, doc.Totals.Runs, len(doc.Sections))
	}
	for i, s := range doc.Sections {
		if s.ID != report.PeriodSections[i].ID || (len(s.ClauseRefs) == 0) == (s.ClauseNone == nil) {
			t.Errorf("%s: section %d: %+v", path, i, s)
		}
	}
}

// dropGeneratedAt removes the report time, the one value that depends on when the report is made.
func dropGeneratedAt(b []byte) []byte {
	return regexp.MustCompile(`"(generatedAt|reportDate)": "[^"]*"`).ReplaceAll(b, nil)
}

func checkPDF(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	pages, err := pdf.ExtractText(b)
	if err != nil || !strings.Contains(strings.Join(pages, "\n"), want) {
		t.Fatalf("%s: %v", path, err)
	}
}
