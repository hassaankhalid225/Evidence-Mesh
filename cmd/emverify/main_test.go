package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

func TestExitCodes(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run(nil, &out, &errb); code != 2 {
		t.Errorf("no args: %d", code)
	}
	if code := run([]string{t.TempDir() + "/missing"}, &out, &errb); code != 2 {
		t.Errorf("missing dir: %d", code)
	}
	// An empty directory is not a valid pack: verification fails (1), not a usage error.
	if code := run([]string{t.TempDir()}, &out, &errb); code != 1 {
		t.Errorf("empty pack dir: %d", code)
	}
	if code := run([]string{"--key", "/nonexistent.pem", t.TempDir()}, &out, &errb); code != 2 {
		t.Errorf("unreadable key: %d", code)
	}
	if code := run([]string{"--key-history", "/nonexistent.jsonl", t.TempDir()}, &out, &errb); code != 2 {
		t.Errorf("unreadable key history: %d", code)
	}
	if code := run([]string{"--heads", "/nonexistent.jsonl", t.TempDir()}, &out, &errb); code != 2 {
		t.Errorf("--heads on a run pack: %d", code)
	}
}

// A directory with bundle.json is verified as a period pack: a forged index fails (exit 1).
func TestBundleDetected(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bundle.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{dir}, &out, &errb); code != 1 || !strings.Contains(out.String(), "VERIFICATION FAILED") {
		t.Errorf("forged bundle: code %d out %q", code, out.String())
	}
	if code := run([]string{"--heads", filepath.Join(dir, "missing.jsonl"), dir}, &out, &errb); code != 2 {
		t.Errorf("unreadable heads file: code %d", code)
	}
	out.Reset()
	if code := run([]string{"--json", dir}, &out, &errb); code != 1 || !strings.Contains(out.String(), `"ok": false`) {
		t.Errorf("forged bundle --json: code %d out %q", code, out.String())
	}
}

// --rule-sets lists every released rule set; a pack sealed by an rs-1.0.0 build verifies (exit 0)
// with this verifier, recomputed under rs-1.0.0 (PRD F-ENG-07).
func TestRuleSetsAndOlderPack(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"--rule-sets"}, &out, &errb); code != 0 {
		t.Fatalf("--rule-sets: exit %d: %s", code, errb.String())
	}
	for _, id := range reconcile.ReleasedRuleSetIDs() {
		if !strings.Contains(out.String(), id+"  catalogue ") {
			t.Errorf("--rule-sets does not list %s:\n%s", id, out.String())
		}
	}
	dir := filepath.Join("..", "..", "internal", "evidence", "testdata", "rulesets", "rs-1.0.0")
	out.Reset()
	code := run([]string{"--key", filepath.Join(dir, "root-key.pub.pem"), "--tsa-root", filepath.Join(dir, "tsa-root.pem"),
		filepath.Join(dir, "pack")}, &out, &errb)
	if code != 0 || !strings.Contains(out.String(), "recomputed under rs-1.0.0") {
		t.Errorf("rs-1.0.0 pack: exit %d\n%s%s", code, out.String(), errb.String())
	}
}
