package grant

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

const (
	runA = "run_0123456789abcdef0123456789abcdef"
	runB = "run_fedcba9876543210fedcba9876543210"
	runC = "run_00000000000000000000000000000000"
)

func addOK(t *testing.T, path string, req Request) (Grant, string) {
	t.Helper()
	if req.Now.IsZero() {
		req.Now = t0
	}
	if req.Expires.IsZero() {
		req.Expires = req.Now.Add(DefaultLifetime)
	}
	g, tok, err := Add(path, req)
	if err != nil {
		t.Fatal(err)
	}
	return g, tok
}

func TestAddLookupRevoke(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grants.jsonl")
	g, tok := addOK(t, path, Request{Name: "firm-x", Token: true, Runs: []string{runB, runA}})
	if !WellFormed(tok) || !strings.HasPrefix(tok, TokenPrefix) || g.SHA256 != Hash(tok) || g.Holder() != HolderToken {
		t.Fatalf("grant %+v token %q", g, tok)
	}
	if !reflect.DeepEqual(g.Runs, []string{runA, runB}) {
		t.Fatalf("runs not sorted: %v", g.Runs)
	}
	if g.Expires != "2027-01-15T09:00:00Z" {
		t.Fatalf("default lifetime: %s", g.Expires)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), tok) {
		t.Fatal("token stored in the file")
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	addOK(t, path, Request{Name: "alice", Subject: "sub-alice", Runs: []string{runC}})
	addOK(t, path, Request{Name: "bob", Email: "Bob@Example.com", Runs: []string{runA}})

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.LookupToken(tok, t0.Add(time.Hour))
	if err != nil || got.Name != "firm-x" || !got.Covers(runA) || !got.Covers(runB) || got.Covers(runC) {
		t.Fatalf("lookup: %+v %v", got, err)
	}
	// Expiry is checked against the caller's clock on every lookup.
	if _, err := s.LookupToken(tok, g.ExpiresAt()); !errors.Is(err, ErrExpired) || !errors.Is(err, ErrUnknown) {
		t.Fatalf("at expiry: %v", err)
	}
	if _, err := s.LookupToken(tok, g.ExpiresAt().Add(-time.Second)); err != nil {
		t.Fatalf("a second before expiry: %v", err)
	}
	// Tampered, unknown and malformed tokens.
	last := "A"
	if strings.HasSuffix(tok, "A") {
		last = "B"
	}
	tampered := tok[:len(tok)-1] + last
	other, _ := Generate()
	for name, bad := range map[string]string{"tampered": tampered, "unknown": other} {
		if _, err := s.LookupToken(bad, t0); !errors.Is(err, ErrUnknown) || errors.Is(err, ErrExpired) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, bad := range []string{"", "emt_" + tok[4:], tok + "A", strings.ToUpper(tok), tok[:20]} {
		if _, err := s.LookupToken(bad, t0); !errors.Is(err, ErrMalformed) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// People: subject exact, email only when verified, ASCII case-insensitive.
	if gs, _ := s.ForPerson("sub-alice", "", false, t0); len(gs) != 1 || gs[0].Name != "alice" {
		t.Fatalf("alice: %+v", gs)
	}
	if gs, _ := s.ForPerson("SUB-ALICE", "", false, t0); len(gs) != 0 {
		t.Fatalf("subject must match exactly: %+v", gs)
	}
	if gs, _ := s.ForPerson("bob-sub", "bob@example.COM", true, t0); len(gs) != 1 || gs[0].Name != "bob" {
		t.Fatalf("bob verified: %+v", gs)
	}
	if gs, _ := s.ForPerson("bob-sub", "bob@example.com", false, t0); len(gs) != 0 {
		t.Fatalf("bob unverified: %+v", gs)
	}
	if gs, _ := s.ForPerson("bob-sub", "bob@example.Kom", true, t0); len(gs) != 0 {
		t.Fatal("Kelvin sign matched k")
	}
	if gs, _ := s.ForPerson("", "", true, t0); len(gs) != 0 {
		t.Fatal("empty identity matched")
	}
	if gs, _ := s.ForPerson("sub-alice", "", false, t0.Add(DefaultLifetime)); len(gs) != 0 {
		t.Fatal("expired person grant returned")
	}

	// Revocation applies on the next lookup (the file is re-read) and keeps the line.
	rv, err := Revoke(path, "firm-x", t0.Add(2*time.Hour))
	if err != nil || rv.Revoked != "2026-12-16T11:00:00Z" {
		t.Fatalf("revoke: %+v %v", rv, err)
	}
	bump(t, path, 1)
	if _, err := s.LookupToken(tok, t0.Add(3*time.Hour)); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked: %v", err)
	}
	if _, err := Revoke(path, "firm-x", t0); err == nil {
		t.Fatal("revoked twice")
	}
	if _, err := Revoke(path, "nobody", t0); err == nil {
		t.Fatal("revoked an unknown grant")
	}
	if _, err := Revoke(path, "alice", t0); err != nil {
		t.Fatal(err)
	}
	bump(t, path, 2)
	if gs, _ := s.ForPerson("sub-alice", "", false, t0); len(gs) != 0 {
		t.Fatal("revoked person grant returned")
	}
	all, err := ReadFile(path)
	if err != nil || len(all) != 3 || all[0].Status(t0) != "revoked" || all[2].Status(t0) != "active" || all[2].Status(t0.Add(MaxLifetime)) != "expired" {
		t.Fatalf("list: %+v %v", all, err)
	}
	// A name stays taken after revocation.
	if _, _, err := Add(path, Request{Name: "firm-x", Token: true, Runs: []string{runA}, Now: t0, Expires: t0.Add(time.Hour)}); err == nil {
		t.Fatal("name reused")
	}
}

// bump gives the file a new modification time, so a Set sees the change even when the size is equal.
func bump(t *testing.T, path string, step int) {
	t.Helper()
	mt := t0.Add(time.Duration(step) * time.Minute)
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
}

func TestAddRefusals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grants.jsonl")
	ok := Request{Name: "g", Token: true, Runs: []string{runA}, Now: t0, Expires: t0.Add(time.Hour)}
	for name, edit := range map[string]func(r *Request){
		"no holder":         func(r *Request) { r.Token = false },
		"two holders":       func(r *Request) { r.Subject = "s" },
		"three holders":     func(r *Request) { r.Subject, r.Email = "s", "a@b" },
		"bad name":          func(r *Request) { r.Name = "-x" },
		"no runs":           func(r *Request) { r.Runs = nil },
		"bad run":           func(r *Request) { r.Runs = []string{"run_X"} },
		"run twice":         func(r *Request) { r.Runs = []string{runA, runA} },
		"too many runs":     func(r *Request) { r.Runs = make([]string, MaxRuns+1) },
		"expiry not after":  func(r *Request) { r.Expires = r.Now },
		"longer than a max": func(r *Request) { r.Expires = r.Now.Add(MaxLifetime + time.Second) },
		"bad email":         func(r *Request) { r.Token, r.Email = false, "nobody" },
		"spaced subject":    func(r *Request) { r.Token, r.Subject = false, " s" },
	} {
		r := ok
		r.Runs = append([]string(nil), ok.Runs...)
		edit(&r)
		if _, _, err := Add(path, r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a refused grant wrote the file")
	}
	r := ok
	r.Expires = r.Now.Add(MaxLifetime)
	if _, _, err := Add(path, r); err != nil {
		t.Fatalf("exactly the maximum lifetime: %v", err)
	}
}

func TestParseStrict(t *testing.T) {
	h := strings.Repeat("ab", 32)
	good := `{"name":"g","sha256":"` + h + `","runs":["` + runA + `"],"created":"2026-12-16T00:00:00Z","expires":"2027-01-15T00:00:00Z"}`
	if _, err := Parse([]byte(good + "\n")); err != nil {
		t.Fatal(err)
	}
	rep := func(old, new string) string { return strings.Replace(good, old, new, 1) }
	for name, line := range map[string]string{
		"unknown field":      rep(`"name"`, `"x":1,"name"`),
		"no expiry":          rep(`,"expires":"2027-01-15T00:00:00Z"`, ``),
		"expiry too far":     rep(`2027-01-15`, `2028-01-15`),
		"expiry before":      rep(`2027-01-15`, `2026-12-15`),
		"bad created":        rep(`2026-12-16T00:00:00Z`, `yesterday`),
		"no holder":          rep(`"sha256":"`+h+`",`, ``),
		"two holders":        rep(`"name":"g",`, `"name":"g","subject":"s",`),
		"upper-case hash":    rep(h, strings.ToUpper(h)),
		"unsorted runs":      rep(`["`+runA+`"]`, `["`+runB+`","`+runA+`"]`),
		"empty runs":         rep(`["`+runA+`"]`, `[]`),
		"null runs":          rep(`["`+runA+`"]`, `null`),
		"bad revoked":        rep(`"runs"`, `"revoked":"x","runs"`),
		"revoked before":     rep(`"runs"`, `"revoked":"2026-12-01T00:00:00Z","runs"`),
		"trailing data":      good + ` {}`,
		"two objects":        good + good,
		"empty line between": good + "\n\n" + rep(`"g"`, `"h"`),
	} {
		if _, err := Parse([]byte(line + "\n")); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Parse([]byte(good + "\n" + rep(`"g"`, `"g"`) + "\n")); err == nil {
		t.Error("duplicate name accepted")
	}
	if _, err := Parse([]byte(good + "\n" + rep(`"g"`, `"h"`) + "\n")); err == nil {
		t.Error("duplicate hash accepted")
	}
	if _, err := Parse(make([]byte, MaxFileBytes+1)); err == nil {
		t.Error("oversize file accepted")
	}
}

// A file that becomes malformed or unreadable refuses every grant until it is fixed.
func TestSetFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grants.jsonl")
	_, tok := addOK(t, path, Request{Name: "g", Token: true, Runs: []string{runA}})
	addOK(t, path, Request{Name: "p", Subject: "s", Runs: []string{runA}})
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	good, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(good, []byte("{oops\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	bump(t, path, 1)
	if _, err := s.LookupToken(tok, t0); err == nil || errors.Is(err, ErrUnknown) {
		t.Fatalf("malformed file: %v", err)
	}
	if gs, err := s.ForPerson("s", "", false, t0); err == nil || gs != nil {
		t.Fatalf("malformed file, person: %v %v", gs, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LookupToken(tok, t0); err == nil || errors.Is(err, ErrUnknown) {
		t.Fatalf("missing file: %v", err)
	}
	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	bump(t, path, 2)
	if _, err := s.LookupToken(tok, t0); err != nil {
		t.Fatalf("after fix: %v", err)
	}
	if _, err := Open(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing file opened")
	}
}

// An audit-log grant (ADR-0021) may name no run; without auditLog a grant needs at least one.
func TestAuditLogGrant(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grants.jsonl")
	g, tok := addOK(t, path, Request{Name: "audit-only", Token: true, AuditLog: true})
	if !g.AuditLog || g.Runs == nil || len(g.Runs) != 0 {
		t.Fatalf("grant %+v", g)
	}
	g2, _ := addOK(t, path, Request{Name: "both", Email: "auditor@example.com", AuditLog: true, Runs: []string{runA}})
	if !g2.AuditLog || !g2.Covers(runA) {
		t.Fatalf("grant %+v", g2)
	}
	got, err := ReadFile(path)
	if err != nil || len(got) != 2 || !got[0].AuditLog || !strings.Contains(string(Marshal(got)), `"runs":[],"auditLog":true`) {
		t.Fatalf("read back %+v %v", got, err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if lg, err := s.LookupToken(tok, t0.Add(time.Hour)); err != nil || !lg.AuditLog {
		t.Fatalf("lookup %+v %v", lg, err)
	}
	if _, _, err := Add(path, Request{Name: "nothing", Token: true, Now: t0, Expires: t0.Add(time.Hour)}); err == nil {
		t.Fatal("a grant with no run and no audit log was added")
	}
	for _, line := range []string{
		`{"name":"x","sha256":"` + strings.Repeat("a", 64) + `","runs":[],"created":"2026-12-16T09:00:00Z","expires":"2026-12-17T09:00:00Z"}`,
		`{"name":"x","sha256":"` + strings.Repeat("a", 64) + `","auditLog":true,"created":"2026-12-16T09:00:00Z","expires":"2026-12-17T09:00:00Z"}`,
	} {
		if _, err := Parse([]byte(line + "\n")); err == nil {
			t.Errorf("accepted %s", line)
		}
	}
}

// Concurrent writers (emctl grants and the HTTP API, ADR-0023) never lose a grant: each
// read-modify-write runs under <file>.lock.
func TestAddConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grants.jsonl")
	const n = 12
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func(i int) {
			_, _, err := Add(path, Request{Name: "g" + string(rune('a'+i)), Token: true, Runs: []string{runA}, Now: t0, Expires: t0.Add(time.Hour)})
			errs <- err
		}(i)
	}
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	gs, err := ReadFile(path)
	if err != nil || len(gs) != n {
		t.Fatalf("%d grants, %v", len(gs), err)
	}
}
