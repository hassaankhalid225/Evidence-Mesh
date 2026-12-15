package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCLI(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestUsageAndUnknownCommand(t *testing.T) {
	if code, _, e := runCLI(); code != 2 || !strings.Contains(e, "commands:") {
		t.Errorf("no args: code %d stderr %q", code, e)
	}
	if code, _, _ := runCLI("nope"); code != 2 {
		t.Errorf("unknown command: code %d", code)
	}
	if code, _, _ := runCLI("demo", "--drift", "no-such-profile", "--out", t.TempDir()); code != 1 {
		t.Errorf("bad drift profile: code %d", code)
	}
}

func TestFixturesValidate(t *testing.T) {
	code, out, e := runCLI("fixtures", "validate", filepath.Join("..", "..", "fixtures", "sim"))
	if code != 0 {
		t.Fatalf("code %d: %s", code, e)
	}
	if strings.Count(out, "ok  ") != 3 {
		t.Errorf("expected 3 valid sets, got:\n%s", out)
	}
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(bad, []byte("apiVersion: evidencemesh.io/v1\nkind: FixtureSet\nmetadata: {name: x}\nunknownKey: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runCLI("fixtures", "validate", bad); code != 1 {
		t.Errorf("invalid fixture accepted: code %d", code)
	}
}

func TestKeygenRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	if code, _, e := runCLI("keygen", "--out", dir); code != 0 {
		t.Fatalf("keygen: %s", e)
	}
	if code, _, _ := runCLI("keygen", "--out", dir); code != 1 {
		t.Errorf("second keygen should fail, code %d", code)
	}
}

func TestDemoDriftDetected(t *testing.T) {
	out := t.TempDir()
	code, _, e := runCLI("demo", "--fixtures", filepath.Join("..", "..", "fixtures", "sim"), "--out", out, "--drift", "reactions-dropped")
	if code != 0 {
		t.Fatalf("demo: %s", e)
	}
	b, err := os.ReadFile(filepath.Join(out, "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s demoSummary
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s.Verdict != "FAIL" {
		t.Errorf("overall verdict %s, want FAIL", s.Verdict)
	}
	for _, p := range s.Packs {
		if !p.Verified {
			t.Errorf("%s pack did not verify", p.Set)
		}
		if p.Set == "sim-chat-core" && p.ByRule["COMP-004"] == 0 {
			t.Errorf("COMP-004 expected for reactions-dropped, got %v", p.ByRule)
		}
	}
}

func TestDriftLedgerAcrossRuns(t *testing.T) {
	dir := t.TempDir()
	ledger := filepath.Join(dir, "ledger.jsonl")
	fx := filepath.Join("..", "..", "fixtures", "sim")
	var outs []string
	for _, p := range []string{"reactions-dropped", "reactions-dropped", "baseline"} {
		code, out, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "runs"), "--ledger", ledger, "--drift", p)
		if code != 0 {
			t.Fatalf("demo %s: %s", p, e)
		}
		outs = append(outs, out)
	}
	for i, want := range []string{"new        -> suspected", "suspected  -> confirmed", "confirmed  -> resolved"} {
		if !strings.Contains(outs[i], want) || !strings.Contains(outs[i], "COMP-004") {
			t.Errorf("run %d: want %q for COMP-004 in:\n%s", i+1, want, outs[i])
		}
	}
	code, out, e := runCLI("drift", "--ledger", ledger)
	if code != 0 || !strings.Contains(out, "no open drift issues") {
		t.Errorf("drift: code %d out %q err %q", code, out, e)
	}
}
