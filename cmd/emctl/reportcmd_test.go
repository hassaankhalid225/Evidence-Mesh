package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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

	code, out, e := runCLI(append([]string{"report", "--period", p1}, trust...)...)
	if code != 0 || !strings.Contains(out, "2 runs") || !strings.Contains(out, "0 trust warnings") {
		t.Fatalf("period report: %d %q %q", code, out, e)
	}
	html, err := os.ReadFile(p1 + ".report.html") // #nosec G304 -- test temp dir
	if err != nil || !strings.Contains(string(html), "Period Validation Evidence Report") {
		t.Fatalf("period report HTML: %v", err)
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

	// Usage errors and a tampered period pack.
	for _, args := range [][]string{
		{"report"},
		{"report", "--pack", runs[0], "--period", p1},
		{"report", "--pack", runs[0], "--previous", p1},
		{"report", "--pack", runs[0], "--heads", heads},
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
}
