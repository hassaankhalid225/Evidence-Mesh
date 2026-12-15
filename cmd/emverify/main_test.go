package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
