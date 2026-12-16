package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// New tokens expire after 90 days by default; --expires sets days, a duration or never, and
// list shows the expiry.
func TestTokensExpiry(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tokens.jsonl")
	if code, _, e := runCLI("tokens", "new", "--name", "default", "--file", file); code != 0 || !strings.Contains(e, "expires 20") {
		t.Fatalf("default: %d %q", code, e)
	}
	if code, _, e := runCLI("tokens", "new", "--name", "forever", "--file", file, "--expires", "never"); code != 0 || !strings.Contains(e, "never expires") {
		t.Fatalf("never: %d %q", code, e)
	}
	if code, _, _ := runCLI("tokens", "new", "--name", "short", "--file", file, "--expires", "12h"); code != 0 {
		t.Fatal("12h")
	}
	entries, err := apitoken.ReadFile(file)
	if err != nil || len(entries) != 3 {
		t.Fatalf("%v %v", entries, err)
	}
	created, _ := time.Parse(time.RFC3339, entries[0].Created)
	exp, _ := time.Parse(time.RFC3339, entries[0].Expires)
	if d := exp.Sub(created); d != 90*24*time.Hour || entries[1].Expires != "" {
		t.Errorf("default lifetime %v; never: %q", d, entries[1].Expires)
	}
	_, out, _ := runCLI("tokens", "list", "--file", file)
	if !strings.Contains(out, "forever\tcreated ") || !strings.Contains(out, "\texpires never") {
		t.Errorf("list: %q", out)
	}
	for _, bad := range []string{"0d", "-1h", "soon", "4000d", "d"} {
		if code, _, _ := runCLI("tokens", "new", "--name", "x"+strings.Trim(bad, "-"), "--file", file, "--expires", bad); code != 2 {
			t.Errorf("--expires %s: exit %d, want 2", bad, code)
		}
	}
	if code, _, _ := runCLI("tokens", "list", "--file", file, "--expires", "1d"); code != 2 {
		t.Error("--expires accepted on list")
	}
}

// --scope (ADR-0013): repeatable, checked against the fixed set, stored in canonical order;
// without it the token has read. list shows the scopes, including "read" for an old record.
func TestTokensScopes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tokens.jsonl")
	old := `{"name":"legacy","sha256":"` + strings.Repeat("c", 64) + `","created":"2026-12-01T00:00:00Z"}` + "\n"
	if err := os.WriteFile(file, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("tokens", "new", "--name", "reader", "--file", file); code != 0 || !strings.Contains(e, "scopes read;") {
		t.Fatalf("default scope: %d %q", code, e)
	}
	if code, _, e := runCLI("tokens", "new", "--name", "gen", "--file", file, "--scope", "pack:generate", "--scope", "read"); code != 0 ||
		!strings.Contains(e, "scopes read,pack:generate;") {
		t.Fatalf("two scopes: %d %q", code, e)
	}
	entries, err := apitoken.ReadFile(file)
	if err != nil || len(entries) != 3 {
		t.Fatalf("%v %v", entries, err)
	}
	if entries[0].Scopes != nil || strings.Join(entries[1].Scopes, ",") != "read" || strings.Join(entries[2].Scopes, ",") != "read,pack:generate" {
		t.Fatalf("stored %q %q %q", entries[0].Scopes, entries[1].Scopes, entries[2].Scopes)
	}
	_, out, _ := runCLI("tokens", "list", "--file", file)
	for _, want := range []string{"legacy\t", "\tscopes read\n", "gen\t", "\tscopes read,pack:generate\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("list lacks %q: %q", want, out)
		}
	}
	for _, bad := range []string{"write", "pack", "alerts-admin", "users:admin", "READ", ""} {
		if code, _, e := runCLI("tokens", "new", "--name", "bad", "--file", file, "--scope", bad); code != 2 || !strings.Contains(e, "scope") {
			t.Errorf("--scope %q: exit %d %q", bad, code, e)
		}
	}
	if code, _, _ := runCLI("tokens", "new", "--name", "dup", "--file", file, "--scope", "read", "--scope", "read"); code != 2 {
		t.Error("repeated scope accepted")
	}
	if code, _, _ := runCLI("tokens", "list", "--file", file, "--scope", "read"); code != 2 {
		t.Error("--scope accepted on list")
	}
	if entries, _ := apitoken.ReadFile(file); len(entries) != 3 {
		t.Fatal("a refused command changed the file")
	}
}
