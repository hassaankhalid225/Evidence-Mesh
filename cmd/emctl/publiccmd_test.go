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

// F-EVD-10: with a key directory's history, root key and development TSA root, emctl public also
// writes keys.html and the exact history next to it; every page links to keys.html. A history
// checked against another root key writes nothing, and the three flags go together.
func TestPublicCommandKeyHistory(t *testing.T) {
	docs := filepath.Join("..", "..", "docs", "methodology")
	kd := filepath.Join(t.TempDir(), "keys")
	if code, _, stderr := runCLI("keygen", "--out", kd); code != 0 {
		t.Fatalf("keygen: %s", stderr)
	}
	hist := filepath.Join(kd, "history.jsonl")
	root := filepath.Join(kd, "root-key.pub.pem")
	tsa := filepath.Join(kd, "dev-tsa-root.pem")
	out := t.TempDir()
	code, stdout, stderr := runCLI("public", "--docs", docs, "--out", out, "--key-history", hist, "--key", root, "--tsa-root", tsa)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "keys.html") || !strings.Contains(stdout, "history.jsonl") {
		t.Errorf("stdout: %q", stdout)
	}
	want, _ := os.ReadFile(hist)                                 // #nosec G304 -- test temp dir
	got, err := os.ReadFile(filepath.Join(out, "history.jsonl")) // #nosec G304 -- test temp dir
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("published history differs from the key directory's: %v", err)
	}
	page, _ := os.ReadFile(filepath.Join(out, "keys.html")) // #nosec G304 -- test temp dir
	if !bytes.Contains(page, []byte("root key created by emctl")) || !bytes.Contains(page, []byte(`<a href="history.jsonl" download>`)) {
		t.Error("keys.html lacks the root key event or the download link")
	}
	for _, f := range []string{"methodology.html", "limitations.html"} {
		b, _ := os.ReadFile(filepath.Join(out, f)) // #nosec G304 -- test temp dir
		if !bytes.Contains(b, []byte(`<a href="keys.html">Publisher key history</a>`)) {
			t.Errorf("%s does not link to keys.html", f)
		}
	}

	// Another root key: refused, nothing written.
	other := filepath.Join(t.TempDir(), "other")
	if code, _, stderr := runCLI("keygen", "--out", other); code != 0 {
		t.Fatalf("keygen: %s", stderr)
	}
	refused := t.TempDir()
	code, _, stderr = runCLI("public", "--docs", docs, "--out", refused, "--key-history", hist,
		"--key", filepath.Join(other, "root-key.pub.pem"), "--tsa-root", tsa)
	if code != 1 || !strings.Contains(stderr, "does not verify") {
		t.Errorf("foreign root key: exit %d, %q", code, stderr)
	}
	if entries, _ := os.ReadDir(refused); len(entries) != 0 {
		t.Errorf("a refused run wrote %d files", len(entries))
	}
	if code, _, _ := runCLI("public", "--docs", docs, "--out", t.TempDir(), "--key-history", hist); code != 2 {
		t.Error("--key-history without --key and --tsa-root accepted")
	}
}
