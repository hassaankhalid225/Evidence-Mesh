package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
)

const (
	grantRunA = "run_0123456789abcdef0123456789abcdef"
	grantRunB = "run_fedcba9876543210fedcba9876543210"
)

func TestGrantsCommand(t *testing.T) {
	file := filepath.Join(t.TempDir(), "grants.jsonl")
	code, out, e := runCLI("grants", "new", "--name", "firm-x", "--file", file, "--token", "--run", grantRunB, "--run", grantRunA)
	tok := strings.TrimSpace(out)
	if code != 0 || !grant.WellFormed(tok) || !strings.Contains(e, "shown only once") || !strings.Contains(e, "2 run(s)") {
		t.Fatalf("new token: %d %q %q", code, out, e)
	}
	b, _ := os.ReadFile(file) // #nosec G304 -- test temp dir
	if strings.Contains(string(b), tok) || !strings.Contains(string(b), grant.Hash(tok)) {
		t.Fatal("the file must hold the hash only")
	}
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", st, err)
	}
	gs, err := grant.ReadFile(file)
	if err != nil || len(gs) != 1 {
		t.Fatal(gs, err)
	}
	// Default lifetime: 30 days.
	if d := time.Until(gs[0].ExpiresAt()); d < 29*24*time.Hour || d > 30*24*time.Hour+time.Minute {
		t.Fatalf("default expiry in %s", d)
	}
	code, out, e = runCLI("grants", "new", "--name", "alice", "--file", file, "--subject", "248289761001", "--run", grantRunA, "--expires", "7d")
	if code != 0 || out != "" || !strings.Contains(e, "External Auditor") {
		t.Fatalf("new subject: %d %q %q", code, out, e)
	}
	if code, _, _ := runCLI("grants", "new", "--name", "bob", "--file", file, "--email", "bob@example.com", "--run", grantRunA, "--expires", "12h"); code != 0 {
		t.Fatal("new email")
	}
	if code, _, _ := runCLI("grants", "new", "--name", "alice", "--file", file, "--subject", "x", "--run", grantRunA); code != 1 {
		t.Fatalf("duplicate name: %d", code)
	}
	if code, out, _ := runCLI("grants", "revoke", "--name", "alice", "--file", file); code != 0 || !strings.Contains(out, "revoked") {
		t.Fatalf("revoke: %d %q", code, out)
	}
	if code, _, _ := runCLI("grants", "revoke", "--name", "alice", "--file", file); code != 1 {
		t.Fatalf("revoke twice: %d", code)
	}
	if code, _, _ := runCLI("grants", "revoke", "--name", "nobody", "--file", file); code != 1 {
		t.Fatalf("revoke unknown: %d", code)
	}
	code, out, _ = runCLI("grants", "list", "--file", file)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 3 || strings.Contains(out, "ema_") ||
		!strings.HasPrefix(lines[0], "firm-x\tactive\tgrant token\t") || !strings.Contains(lines[0], "runs "+grantRunA+","+grantRunB) ||
		!strings.HasPrefix(lines[1], "alice\trevoked\tsubject 248289761001\t") || !strings.Contains(lines[1], "\trevoked 20") ||
		!strings.HasPrefix(lines[2], "bob\tactive\temail bob@example.com\t") {
		t.Fatalf("list: %d %q", code, out)
	}
	// The token works until revoked.
	set, err := grant.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := set.LookupToken(tok, time.Now()); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runCLI("grants", "revoke", "--name", "firm-x", "--file", file); code != 0 {
		t.Fatal("revoke token grant")
	}
	if _, err := set.LookupToken(tok, time.Now()); err == nil {
		t.Fatal("revoked grant token still valid")
	}

	for _, args := range [][]string{
		{"grants"}, {"grants", "nope", "--file", file},
		{"grants", "new", "--file", file, "--token", "--run", grantRunA},                                     // no name
		{"grants", "new", "--name", "x", "--token", "--run", grantRunA},                                      // no file
		{"grants", "new", "--name", "x", "--file", file, "--run", grantRunA},                                 // no holder
		{"grants", "new", "--name", "x", "--file", file, "--token", "--subject", "s", "--run", grantRunA},    // two holders
		{"grants", "new", "--name", "x", "--file", file, "--token"},                                          // no run
		{"grants", "new", "--name", "x", "--file", file, "--token", "--run", "run_X"},                        // bad run
		{"grants", "new", "--name", "x", "--file", file, "--token", "--run", grantRunA, "--run", grantRunA},  // run twice
		{"grants", "new", "--name", "x", "--file", file, "--token", "--run", grantRunA, "--expires", "366d"}, // too long
		{"grants", "new", "--name", "x", "--file", file, "--token", "--run", grantRunA, "--expires", "never"},
		{"grants", "new", "--name", "x", "--file", file, "--token", "--run", grantRunA, "--expires", "0h"},
		{"grants", "list", "--file", file, "--name", "x"}, {"grants", "list", "--file", file, "extra"},
		{"grants", "list", "--file", file, "--token"}, {"grants", "revoke", "--name", "x", "--file", file, "--run", grantRunA},
		{"grants", "list", "--bogus"},
	} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	if code, _, _ := runCLI("grants", "new", "--name", "x", "--file", file, "--token", "--run", grantRunA, "--expires", "365d"); code != 0 {
		t.Error("365d refused")
	}
	if code, _, _ := runCLI("grants", "list", "--file", filepath.Join(t.TempDir(), "missing")); code != 1 {
		t.Error("list of a missing file")
	}
}

// --store refuses a run the store's verified ledger does not record, and a ledger that does not verify.
func TestGrantsStoreCheck(t *testing.T) {
	root := t.TempDir()
	l, err := drift.NewLedger(drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(drift.Observation{Stream: "sim/chat/x/y", RunID: grantRunA, At: "2026-12-01T00:00:00Z", Verdict: "PASS",
		ManifestSHA256: strings.Repeat("ab", 32)}); err != nil {
		t.Fatal(err)
	}
	if err := l.SaveFile(bundle.Store{Root: root}.LedgerPath()); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "grants.jsonl")
	if code, _, e := runCLI("grants", "new", "--name", "ok", "--file", file, "--token", "--run", grantRunA, "--store", root); code != 0 || strings.Contains(e, "not checked") {
		t.Fatalf("recorded run: %d %q", code, e)
	}
	if code, _, e := runCLI("grants", "new", "--name", "no", "--file", file, "--token", "--run", grantRunB, "--store", root); code != 1 || !strings.Contains(e, "records no run") {
		t.Fatalf("unrecorded run: %d %q", code, e)
	}
	if code, _, _ := runCLI("grants", "new", "--name", "no", "--file", file, "--token", "--run", grantRunA, "--store", t.TempDir()); code != 1 {
		t.Fatal("store without a ledger accepted")
	}
	ledger := bundle.Store{Root: root}.LedgerPath()
	b, _ := os.ReadFile(ledger) // #nosec G304 -- test temp dir
	if err := os.WriteFile(ledger, []byte(strings.Replace(string(b), `"PASS"`, `"FAIL"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("grants", "new", "--name", "no", "--file", file, "--token", "--run", grantRunA, "--store", root); code != 1 || !strings.Contains(e, "does not verify") {
		t.Fatalf("tampered ledger: %d %q", code, e)
	}
	if gs, _ := grant.ReadFile(file); len(gs) != 1 {
		t.Fatalf("refused grants were written: %+v", gs)
	}
}
