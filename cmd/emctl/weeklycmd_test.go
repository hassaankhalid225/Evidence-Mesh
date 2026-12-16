package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
	"github.com/hassaankhalid225/evidence-mesh/internal/report/pdf"
)

func TestWeeklyCommand(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	// A failing run and its confirmation: the drift is confirmed in the week the runs happened.
	for _, now := range []string{"2026-12-08T09:00:00Z", "2026-12-08T09:15:00Z"} {
		if code, _, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", now); code != 0 {
			t.Fatal(e)
		}
	}
	// Observations carry the time-stamp of the run (not the simulated scheduler clock), so the
	// week under test is the one the ledger's first run is in.
	l, err := drift.LoadFile(filepath.Join(store, "ledger.jsonl"), drift.DefaultPolicy)
	if err != nil || len(l.Entries) != 2 {
		t.Fatalf("ledger: %v", err)
	}
	at, err := time.Parse(time.RFC3339, l.Entries[0].Observation.At)
	if err != nil {
		t.Fatal(err)
	}
	week, next := report.ISOWeek(at), report.ISOWeek(at.AddDate(0, 0, 7))
	if last, _ := time.Parse(time.RFC3339, l.Entries[1].Observation.At); report.ISOWeek(last) != week {
		t.Skip("the two runs straddle a week boundary")
	}
	out := filepath.Join(dir, "reports")
	code, stdout, e := runCLI("weekly", "--store", store, "--week", week, "--out", out)
	if code != 0 || !strings.Contains(stdout, "weekly drift report "+week+": 1 stream(s): 1 drift detected") {
		t.Fatalf("weekly: %d %q %q", code, stdout, e)
	}
	j, err := os.ReadFile(filepath.Join(out, "weekly-"+week+".json")) // #nosec G304 -- test temp dir
	if err != nil || !strings.Contains(string(j), `"status": "drift-detected"`) || !strings.Contains(string(j), `"changeWatcher": false`) {
		t.Fatalf("json: %v %s", err, j)
	}
	h, err := os.ReadFile(filepath.Join(out, "weekly-"+week+".html")) // #nosec G304 -- test temp dir
	if err != nil || !strings.Contains(string(h), "sim/chat/sim-chat-core/sim-list-all") {
		t.Fatalf("html: %v", err)
	}
	p, err := os.ReadFile(filepath.Join(out, "weekly-"+week+".pdf")) // #nosec G304 -- test temp dir
	if err != nil || !strings.HasPrefix(string(p), "%PDF-") || !strings.Contains(stdout, "weekly-"+week+".pdf") {
		t.Fatalf("pdf: %v %q", err, stdout)
	}
	if err := pdf.Validate(p); err != nil {
		t.Fatal(err)
	}
	if pages, err := pdf.ExtractText(p); err != nil || !strings.Contains(strings.Join(pages, "\n"), "sim/chat/sim-chat-core/sim-list-all") {
		t.Fatalf("pdf text: %v", err)
	}

	// The same report from --ledger is byte-identical.
	out2 := filepath.Join(dir, "reports2")
	if code, _, e := runCLI("weekly", "--ledger", filepath.Join(store, "ledger.jsonl"), "--week", week, "--out", out2); code != 0 {
		t.Fatal(e)
	}
	j2, _ := os.ReadFile(filepath.Join(out2, "weekly-"+week+".json")) // #nosec G304 -- test temp dir
	if string(j) != string(j2) {
		t.Error("--ledger and --store reports differ")
	}
	if p2, _ := os.ReadFile(filepath.Join(out2, "weekly-"+week+".pdf")); string(p) != string(p2) { // #nosec G304 -- test temp dir
		t.Error("--ledger and --store PDFs differ")
	}

	// The following week has no runs.
	if code, stdout, _ := runCLI("weekly", "--store", store, "--week", next, "--out", out); code != 0 || !strings.Contains(stdout, "1 not tested") {
		t.Fatalf("next week: %d %q", code, stdout)
	}

	// Errors: bad week, missing ledger, bad change log, extra args.
	if code, _, _ := runCLI("weekly", "--store", store, "--week", "2026-W99", "--out", out); code != 1 {
		t.Errorf("bad week: %d", code)
	}
	if code, _, _ := runCLI("weekly", "--store", filepath.Join(dir, "none"), "--out", out); code != 1 {
		t.Errorf("missing ledger: %d", code)
	}
	wdir := filepath.Join(dir, "watch")
	if err := os.MkdirAll(wdir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wdir, "changes.jsonl"), []byte("{not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("weekly", "--store", store, "--week", week, "--watch-dir", wdir, "--out", out); code != 1 || !strings.Contains(e, "change log") {
		t.Errorf("bad change log: %d %q", code, e)
	}
	if code, _, _ := runCLI("weekly", "extra"); code != 2 {
		t.Errorf("extra arg: %d", code)
	}
}

func TestScheduleWritesWeekly(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	reports := filepath.Join(dir, "weekly")
	run := func(now, out string) string {
		t.Helper()
		code, stdout, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", now, "--weekly-out", out)
		if code != 0 {
			t.Fatalf("schedule: %d %s %s", code, stdout, e)
		}
		return stdout
	}
	// The scheduler clock decides which week is complete: on 2026-12-15 that is 2026-W50.
	if out := run("2026-12-15T09:00:00Z", reports); !strings.Contains(out, "weekly   2026-W50:") {
		t.Fatalf("first job: %q", out)
	}
	for _, f := range []string{"weekly-2026-W50.json", "weekly-2026-W50.html", "weekly-2026-W50.pdf"} {
		if _, err := os.Stat(filepath.Join(reports, f)); err != nil {
			t.Fatal(err)
		}
	}
	// Written once per week.
	if out := run("2026-12-15T09:15:00Z", reports); strings.Contains(out, "weekly ") {
		t.Fatalf("second job wrote again: %q", out)
	}
	// A missing PDF (interrupted write, or a report from before PDF output) is rendered from the
	// JSON already there, and it is the same file the report command wrote.
	pdfPath := filepath.Join(reports, "weekly-2026-W50.pdf")
	orig, err := os.ReadFile(pdfPath) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(pdfPath); err != nil {
		t.Fatal(err)
	}
	if out := run("2026-12-15T09:30:00Z", reports); !strings.Contains(out, "PDF written from the existing JSON") {
		t.Fatalf("PDF backfill: %q", out)
	}
	if again, err := os.ReadFile(pdfPath); err != nil || string(again) != string(orig) { // #nosec G304 -- test temp dir
		t.Fatalf("PDF from the JSON differs from the PDF from the ledger: %v", err)
	}
	if err := os.Remove(pdfPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reports, "weekly-2026-W50.json"), []byte(`{"schema":"other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := run("2026-12-15T09:45:00Z", reports); !strings.Contains(out, "weekly   2026-W50 PDF not written (will retry)") {
		t.Fatalf("bad JSON: %q", out)
	}
	// A failure is reported and does not stop collection.
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out := run("2026-12-22T09:00:00Z", blocked); !strings.Contains(out, "weekly   2026-W51 not written (will retry)") {
		t.Fatalf("blocked: %q", out)
	}
}
