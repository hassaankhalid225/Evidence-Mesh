package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// emctl public writes both pages from the repository's documents, byte-identically on a second
// run, and refuses a stale LIMITATIONS.md, a missing document and stray arguments.
func TestPublicCommand(t *testing.T) {
	docs := filepath.Join("..", "..", "docs", "methodology")
	out := t.TempDir()
	code, stdout, stderr := runCLI("public", "--docs", docs, "--out", out)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "methodology.html") || !strings.Contains(stdout, "limitations.html") || !strings.Contains(stdout, "founder's decision") {
		t.Errorf("stdout: %q", stdout)
	}
	first := map[string][]byte{}
	for _, f := range []string{"methodology.html", "limitations.html"} {
		b, err := os.ReadFile(filepath.Join(out, f)) // #nosec G304 -- test temp dir
		if err != nil {
			t.Fatal(err)
		}
		first[f] = b
	}
	if !bytes.Contains(first["limitations.html"], []byte("https://learn.microsoft.com/graph/outlook-immutable-id")) ||
		!bytes.Contains(first["limitations.html"], []byte("accessed 2026-12-15")) {
		t.Error("limitations page lacks the m365 source and its access date")
	}
	again := t.TempDir()
	if code, _, stderr := runCLI("public", "--docs", docs, "--out", again); code != 0 {
		t.Fatal(stderr)
	}
	for f, b := range first {
		b2, _ := os.ReadFile(filepath.Join(again, f)) // #nosec G304 -- test temp dir
		if !bytes.Equal(b, b2) {
			t.Errorf("%s differs between two runs", f)
		}
	}

	// A LIMITATIONS.md whose generated section is stale is refused.
	stale := t.TempDir()
	m, _ := os.ReadFile(filepath.Join(docs, "METHODOLOGY.md")) // #nosec G304 -- repository file
	l, _ := os.ReadFile(filepath.Join(docs, "LIMITATIONS.md")) // #nosec G304 -- repository file
	if err := os.WriteFile(filepath.Join(stale, "METHODOLOGY.md"), m, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "LIMITATIONS.md"), bytes.Replace(l, []byte("Registry **`lr-"), []byte("Registry **`lr-9"), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runCLI("public", "--docs", stale, "--out", t.TempDir()); code != 1 || !strings.Contains(stderr, "emctl limitations --write") {
		t.Errorf("stale registry section: exit %d, %q", code, stderr)
	}
	if code, _, _ := runCLI("public", "--docs", t.TempDir(), "--out", t.TempDir()); code != 1 {
		t.Error("missing documents accepted")
	}
	if code, _, _ := runCLI("public", "extra"); code != 2 {
		t.Error("stray argument accepted")
	}
}
