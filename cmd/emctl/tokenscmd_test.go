package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
)

func TestTokensCommand(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tokens.jsonl")
	code, out, e := runCLI("tokens", "new", "--name", "ci", "--file", file)
	tok := strings.TrimSpace(out)
	if code != 0 || !apitoken.WellFormed(tok) || !strings.Contains(e, "shown only once") {
		t.Fatalf("new: %d %q %q", code, out, e)
	}
	st, err := os.Stat(file)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", st, err)
	}
	b, _ := os.ReadFile(file) // #nosec G304 -- test temp dir
	if strings.Contains(string(b), tok) || !strings.Contains(string(b), apitoken.Hash(tok)) {
		t.Fatal("the file must hold the hash only")
	}
	if code, _, _ := runCLI("tokens", "new", "--name", "ci", "--file", file); code != 1 {
		t.Fatalf("duplicate name: %d", code)
	}
	if code, _, _ := runCLI("tokens", "new", "--name", "backup", "--file", file); code != 0 {
		t.Fatal("second token")
	}
	code, out, _ = runCLI("tokens", "list", "--file", file)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 2 || !strings.HasPrefix(lines[0], "ci\t") || !strings.HasPrefix(lines[1], "backup\t") || strings.Contains(out, "emt_") {
		t.Fatalf("list: %d %q", code, out)
	}
	if code, out, _ := runCLI("tokens", "revoke", "--name", "ci", "--file", file); code != 0 || !strings.Contains(out, "revoked") {
		t.Fatalf("revoke: %d %q", code, out)
	}
	set, err := apitoken.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := set.Lookup(tok); err == nil {
		t.Fatal("revoked token still valid")
	}
	if code, _, _ := runCLI("tokens", "revoke", "--name", "ci", "--file", file); code != 1 {
		t.Fatalf("revoke twice: %d", code)
	}
	if code, _, _ := runCLI("tokens", "list", "--file", filepath.Join(t.TempDir(), "missing")); code != 1 {
		t.Fatalf("list missing: %d", code)
	}
	for _, args := range [][]string{
		{"tokens"}, {"tokens", "nope", "--file", file}, {"tokens", "new", "--file", file}, {"tokens", "new", "--name", "x"},
		{"tokens", "list", "--file", file, "--name", "x"}, {"tokens", "list", "--file", file, "extra"}, {"tokens", "list", "--bogus"},
	} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	if code, _, _ := runCLI("tokens", "new", "--name", "bad name", "--file", file); code != 1 {
		t.Error("bad name accepted")
	}
}
