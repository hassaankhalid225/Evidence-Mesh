package apitoken

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
)

var now = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

func TestGenerateFormat(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		tok, err := Generate()
		if err != nil {
			t.Fatal(err)
		}
		if !WellFormed(tok) || len(tok) != len(Prefix)+43 || seen[tok] {
			t.Fatalf("bad or repeated token %q", tok)
		}
		seen[tok] = true
	}
	for _, s := range []string{"", "emt_", "emt_" + strings.Repeat("a", 42), "emt_" + strings.Repeat("a", 44),
		"emx_" + strings.Repeat("a", 43), "emt_" + strings.Repeat("a", 42) + "=", "emt_" + strings.Repeat("+", 43)} {
		if WellFormed(s) {
			t.Errorf("%q accepted", s)
		}
	}
	// Known answer: SHA-256 of the token string, lowercase hex.
	if h := Hash("abc"); h != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("hash %s", h)
	}
}

func TestParseRejects(t *testing.T) {
	h1, h2 := strings.Repeat("a", 64), strings.Repeat("b", 64)
	line := func(name, hash, created string) string {
		return `{"name":"` + name + `","sha256":"` + hash + `","created":"` + created + `"}` + "\n"
	}
	ok := line("ci", h1, "2026-12-15T09:00:00Z") + line("backup.job_2", h2, "2026-12-15T09:00:00Z")
	if es, err := Parse([]byte(ok)); err != nil || len(es) != 2 || es[1].Name != "backup.job_2" {
		t.Fatalf("valid file: %v %v", es, err)
	}
	for name, body := range map[string]string{
		"not json":       "nope\n",
		"empty line":     line("ci", h1, "2026-12-15T09:00:00Z") + "\n" + line("x", h2, "2026-12-15T09:00:00Z"),
		"unknown field":  `{"name":"ci","sha256":"` + h1 + `","created":"2026-12-15T09:00:00Z","token":"emt_x"}` + "\n",
		"trailing data":  `{"name":"ci","sha256":"` + h1 + `","created":"2026-12-15T09:00:00Z"} {}` + "\n",
		"bad name":       line("-ci", h1, "2026-12-15T09:00:00Z"),
		"name too long":  line(strings.Repeat("n", 65), h1, "2026-12-15T09:00:00Z"),
		"upper hex":      line("ci", strings.Repeat("A", 64), "2026-12-15T09:00:00Z"),
		"short hash":     line("ci", h1[:63], "2026-12-15T09:00:00Z"),
		"bad created":    line("ci", h1, "yesterday"),
		"duplicate name": line("ci", h1, "2026-12-15T09:00:00Z") + line("ci", h2, "2026-12-15T09:00:00Z"),
		"duplicate hash": line("ci", h1, "2026-12-15T09:00:00Z") + line("cd", h1, "2026-12-15T09:00:00Z"),
		"too large":      strings.Repeat(" ", MaxFileBytes+1),
	} {
		if _, err := Parse([]byte(body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAddRemoveAndSetReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.jsonl")
	tok, err := Add(path, "ci", now)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", st.Mode(), err)
	}
	b, _ := os.ReadFile(path) // #nosec G304 -- test temp dir
	if strings.Contains(string(b), tok) || !strings.Contains(string(b), Hash(tok)) {
		t.Fatal("file must hold the hash, never the token")
	}
	if _, err := Add(path, "ci", now); err == nil {
		t.Fatal("duplicate name accepted")
	}
	if _, err := Add(path, "bad name", now); err == nil {
		t.Fatal("bad name accepted")
	}
	set, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if set.Path() != path {
		t.Fatal("path")
	}
	if e, err := set.Lookup(tok); err != nil || e.Name != "ci" || e.Created != "2026-12-15T09:00:00Z" {
		t.Fatalf("lookup: %v %v", e, err)
	}
	other, _ := Generate()
	if _, err := set.Lookup(other); !errors.Is(err, ErrUnknown) {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := set.Lookup("Bearer " + tok); !errors.Is(err, ErrMalformed) {
		t.Fatalf("malformed: %v", err)
	}
	// A second token is picked up without reopening.
	tok2, err := Add(path, "backup", now)
	if err != nil {
		t.Fatal(err)
	}
	if e, err := set.Lookup(tok2); err != nil || e.Name != "backup" {
		t.Fatalf("new token: %v %v", e, err)
	}
	if got := strings.Join(set.Names(), ","); got != "backup,ci" {
		t.Fatalf("names %s", got)
	}
	// Revocation takes effect on the next lookup.
	if err := Remove(path, "ci"); err != nil {
		t.Fatal(err)
	}
	if _, err := set.Lookup(tok); !errors.Is(err, ErrUnknown) {
		t.Fatalf("revoked token: %v", err)
	}
	if _, err := set.Lookup(tok2); err != nil {
		t.Fatalf("remaining token: %v", err)
	}
	if err := Remove(path, "ci"); err == nil {
		t.Fatal("removing a missing name succeeded")
	}
	// A corrupted file fails closed, and recovers when fixed.
	good, _ := os.ReadFile(path) // #nosec G304 -- test temp dir
	if err := os.WriteFile(path, append(good, []byte("garbage\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := set.Lookup(tok2); err == nil || errors.Is(err, ErrUnknown) {
		t.Fatalf("corrupt file: %v", err)
	}
	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := set.Lookup(tok2); err != nil {
		t.Fatalf("after repair: %v", err)
	}
	// A deleted file fails closed.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := set.Lookup(tok2); err == nil {
		t.Fatal("deleted file still accepted a token")
	}
}

func TestOpenErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := Open(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing file opened")
	}
	bad := filepath.Join(dir, "bad")
	if err := os.WriteFile(bad, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(bad); err == nil {
		t.Error("malformed file opened")
	}
	if _, err := ReadFile(dir); err == nil {
		t.Error("directory read as token file")
	}
	if err := Remove(filepath.Join(dir, "missing"), "x"); err == nil {
		t.Error("remove from a missing file")
	}
	if _, err := Add(filepath.Join(dir, "no", "such", "dir", "t"), "x", now); err == nil {
		t.Error("add into a missing directory")
	}
	if _, err := Add(bad, "x", now); err == nil {
		t.Error("add to a malformed file")
	}
}

func TestExpiry(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tokens.jsonl")
	created := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	tok, err := AddExpiring(file, "short", created, created.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	forever, err := Add(file, "forever", created)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AddExpiring(file, "backwards", created, created.Add(-time.Hour)); err == nil {
		t.Error("expiry before creation accepted")
	}
	set, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	now := created.Add(59 * time.Minute)
	set.now = func() time.Time { return now }
	if e, err := set.Lookup(tok); err != nil || e.Expires != "2026-12-15T10:00:00Z" {
		t.Fatalf("before expiry: %+v %v", e, err)
	}
	now = created.Add(time.Hour) // the expiry instant itself is refused
	if _, err := set.Lookup(tok); !errors.Is(err, ErrExpired) || !errors.Is(err, ErrUnknown) {
		t.Fatalf("at expiry: %v", err)
	}
	now = created.AddDate(10, 0, 0)
	if _, err := set.Lookup(forever); err != nil {
		t.Fatalf("no expiry: %v", err)
	}
	for _, line := range []string{
		`{"name":"a","sha256":"` + strings.Repeat("a", 64) + `","created":"2026-12-15T09:00:00Z","expires":"tomorrow"}`,
		`{"name":"a","sha256":"` + strings.Repeat("a", 64) + `","created":"2026-12-15T09:00:00Z","expires":"2026-12-15T09:00:00Z"}`,
	} {
		if _, err := Parse([]byte(line + "\n")); err == nil {
			t.Errorf("accepted: %s", line)
		}
	}
	if !(Entry{Expires: "garbage"}).Expired(now) {
		t.Error("unparsable expiry must count as expired")
	}
}

// Token scopes (ADR-0013): a record without scopes is a pre-ADR-0013 token and has exactly
// "read"; new tokens record their scopes explicitly, in canonical order; unknown, repeated,
// empty and out-of-order scope lists make the file malformed.
func TestScopes(t *testing.T) {
	h1 := strings.Repeat("a", 64)
	old := `{"name":"old","sha256":"` + h1 + `","created":"2026-12-15T09:00:00Z","expires":"2027-03-15T09:00:00Z"}` + "\n"
	es, err := Parse([]byte(old))
	if err != nil || es[0].Scopes != nil {
		t.Fatalf("old file: %v %v", es, err)
	}
	if got := es[0].EffectiveScopes(); len(got) != 1 || got[0] != authz.Read {
		t.Fatalf("old token scopes %v, want exactly read", got)
	}
	withScopes := func(list string) string {
		return `{"name":"s","sha256":"` + h1 + `","created":"2026-12-15T09:00:00Z","scopes":` + list + `}` + "\n"
	}
	es, err = Parse([]byte(withScopes(`["read","pack:generate","alerts:admin"]`)))
	if err != nil || len(es[0].EffectiveScopes()) != 3 {
		t.Fatalf("all scopes: %v %v", es, err)
	}
	for _, bad := range []string{`[]`, `["write"]`, `["read","read"]`, `["pack:generate","read"]`, `["users:admin"]`, `["READ"]`, `"read"`, `[1]`} {
		if _, err := Parse([]byte(withScopes(bad))); err == nil {
			t.Errorf("scopes %s accepted", bad)
		}
	}
	path := filepath.Join(t.TempDir(), "tokens.jsonl")
	// The old record keeps working next to new ones.
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	def, err := Add(path, "default", now)
	if err != nil {
		t.Fatal(err)
	}
	gen, err := AddScoped(path, "gen", now, time.Time{}, []string{"pack:generate", "read"})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{{"write"}, {"read", "read"}, {"users:admin"}} {
		if _, err := AddScoped(path, "bad", now, time.Time{}, bad); err == nil {
			t.Errorf("AddScoped %q accepted", bad)
		}
	}
	entries, err := ReadFile(path)
	if err != nil || len(entries) != 3 {
		t.Fatalf("%v %v", entries, err)
	}
	if entries[0].Scopes != nil || strings.Join(entries[1].Scopes, ",") != "read" || strings.Join(entries[2].Scopes, ",") != "read,pack:generate" {
		t.Fatalf("stored scopes %q %q %q", entries[0].Scopes, entries[1].Scopes, entries[2].Scopes)
	}
	b, _ := os.ReadFile(path) // #nosec G304 -- test temp dir
	if !strings.HasPrefix(string(b), old) {
		t.Fatal("the old record must be kept as written")
	}
	set, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if e, err := set.Lookup(def); err != nil || len(e.EffectiveScopes()) != 1 || e.EffectiveScopes()[0] != authz.Read {
		t.Fatalf("default token: %v %v", e, err)
	}
	if e, err := set.Lookup(gen); err != nil || len(e.EffectiveScopes()) != 2 || e.EffectiveScopes()[1] != authz.PackGenerate {
		t.Fatalf("scoped token: %v %v", e, err)
	}
}
