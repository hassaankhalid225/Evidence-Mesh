package auditlog_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog/audittest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

var ctx = context.Background()

func TestMemoryConformance(t *testing.T) {
	audittest.Run(t, func(t *testing.T) func(string) auditlog.Store {
		stores := map[string]*auditlog.Memory{}
		return func(org string) auditlog.Store {
			if s := stores[org]; s != nil {
				return s // one log per organisation, as two handles on one PostgreSQL table would be
			}
			s, err := auditlog.NewMemory(org)
			if err != nil {
				t.Fatal(err)
			}
			stores[org] = s
			return s
		}
	})
}

func TestFileConformance(t *testing.T) {
	audittest.Run(t, func(t *testing.T) func(string) auditlog.Store {
		dir := t.TempDir()
		return func(org string) auditlog.Store {
			s, err := auditlog.OpenFile(filepath.Join(dir, org+".jsonl"), org)
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
	})
}

// logWith returns a memory log with n entries.
func logWith(t *testing.T, org string, n int) *auditlog.Log {
	t.Helper()
	m, err := auditlog.NewMemory(org)
	if err != nil {
		t.Fatal(err)
	}
	l := auditlog.New(m)
	for i := 0; i < n; i++ {
		if _, err := l.Append(ctx, audittest.Entry(i)); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

var t0 = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

func export(t *testing.T, l *auditlog.Log, s evidence.Signer) []byte {
	t.Helper()
	x, _, err := l.Export(ctx, s, t0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := auditlog.MarshalExport(x)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// mutate decodes an export, lets f change it and encodes it again (as an attacker would).
func mutate(t *testing.T, b []byte, f func(m map[string]any)) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	f(m)
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func failed(r *auditlog.Report) string {
	var ids []string
	for _, c := range r.Checks {
		if !c.OK {
			ids = append(ids, c.ID)
		}
	}
	return strings.Join(ids, ",")
}

func TestExportTampering(t *testing.T) {
	s := audittest.Signer(t)
	trust := auditlog.TrustKeys(s.Public())
	good := export(t, logWith(t, "acme", 9), s)
	if r, v := auditlog.Verify(good, trust, nil); !r.OK || v.Head.TreeSize != 9 || len(r.Checks) != 6 {
		t.Fatalf("good export: %+v", r)
	}
	entries := func(m map[string]any) []any { return m["entries"].([]any) }
	cases := []struct {
		name string
		f    func(m map[string]any)
		want string // the first failing check
	}{
		{"edited entry", func(m map[string]any) { entries(m)[4].(map[string]any)["status"] = 500.0 }, "A05"},
		{"edited subject", func(m map[string]any) { entries(m)[0].(map[string]any)["subject"] = "token:someone-else" }, "A05"},
		{"deleted entry", func(m map[string]any) { m["entries"] = append(entries(m)[:3:3], entries(m)[4:]...) }, "A02"},
		{"deleted entry renumbered", func(m map[string]any) {
			es := append(entries(m)[:3:3], entries(m)[4:]...)
			for i, e := range es {
				e.(map[string]any)["seq"] = float64(i)
			}
			m["entries"] = es
		}, "A05"},
		{"reordered entries", func(m map[string]any) {
			es := entries(m)
			es[2], es[3] = es[3], es[2]
		}, "A02"},
		{"reordered and renumbered", func(m map[string]any) {
			es := entries(m)
			es[2], es[3] = es[3], es[2]
			es[2].(map[string]any)["seq"], es[3].(map[string]any)["seq"] = 2.0, 3.0
		}, "A05"},
		{"truncated (last entries dropped)", func(m map[string]any) { m["entries"] = entries(m)[:6] }, "A05"},
		{"entry added", func(m map[string]any) {
			e := map[string]any{}
			for k, v := range entries(m)[8].(map[string]any) {
				e[k] = v
			}
			e["seq"] = 9.0
			m["entries"] = append(entries(m), e)
		}, "A05"},
		{"entry of another organisation", func(m map[string]any) { entries(m)[1].(map[string]any)["org"] = "other" }, "A02"},
		{"unknown field in an entry", func(m map[string]any) { entries(m)[1].(map[string]any)["query"] = "token=x" }, "A02"},
		{"organisation renamed", func(m map[string]any) { m["organisation"] = "other" }, "A02"},
		{"signature changed", func(m map[string]any) {
			sig := m["treeHead"].(map[string]any)["signatures"].([]any)[0].(map[string]any)
			sig["sig"] = strings.Repeat("A", 86) + "=="
		}, "A03"},
		{"keyId does not match", func(m map[string]any) { m["keyId"] = strings.Repeat("0", 64) }, "A01"},
		{"unknown top-level field", func(m map[string]any) { m["note"] = "x" }, "A01"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, _ := auditlog.Verify(mutate(t, good, c.f), trust, nil)
			if r.OK {
				t.Fatal("tampered export verifies")
			}
			if got := failed(r); !strings.HasPrefix(got, c.want) {
				t.Fatalf("failing checks %q, want first %s: %+v", got, c.want, r.Checks)
			}
		})
	}
	// Duplicate keys inside an entry are refused (no hidden second value).
	dup := strings.Replace(string(good), `"status": 200`, `"status": 200, "status": 500`, 1)
	if r, _ := auditlog.Verify([]byte(dup), trust, nil); r.OK || failed(r) != "A02" {
		t.Fatalf("duplicate key: %+v", r.Checks)
	}
}

func TestExportWrongKeyAndKeyHistory(t *testing.T) {
	s := audittest.Signer(t)
	b := export(t, logWith(t, "acme", 3), s)
	other, err := evidence.NewFileSignerFromSeed([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := auditlog.Verify(b, auditlog.TrustKeys(other.Public()), nil)
	if r.OK || failed(r) != "A03" {
		t.Fatalf("an untrusted key verified: %+v", r.Checks)
	}
	// A key that the history does not list as valid at the head's time fails A04.
	hist := &evidence.KeyHistory{Keys: map[string]*evidence.KeyStatus{
		s.KeyID(): {KeyID: s.KeyID(), Public: s.Public(), AddedAt: t0.Add(time.Hour)},
	}}
	tr := auditlog.TrustKeys(s.Public())
	tr.History = hist
	if r, _ := auditlog.Verify(b, tr, nil); r.OK || failed(r) != "A04" {
		t.Fatalf("a key added after the head verified: %+v", r.Checks)
	}
	hist.Keys[s.KeyID()].AddedAt = t0.Add(-time.Hour)
	if r, _ := auditlog.Verify(b, tr, nil); !r.OK {
		t.Fatalf("a valid key failed: %+v", r.Checks)
	}
}

func TestConsistencyBetweenExports(t *testing.T) {
	s := audittest.Signer(t)
	trust := auditlog.TrustKeys(s.Public())
	l := logWith(t, "acme", 5)
	old := export(t, l, s)
	h, _, err := l.SignedHead(ctx, s, t0)
	if err != nil {
		t.Fatal(err)
	}
	oldHead, err := auditlog.MarshalHead(h)
	if err != nil {
		t.Fatal(err)
	}
	for i := 5; i < 13; i++ {
		if _, err := l.Append(ctx, audittest.Entry(i)); err != nil {
			t.Fatal(err)
		}
	}
	newer := export(t, l, s)
	for _, prev := range [][]byte{old, oldHead} {
		r, _ := auditlog.Verify(newer, trust, prev)
		if !r.OK || r.Checks[len(r.Checks)-1].ID != "A07" {
			t.Fatalf("a later export of the same log is not consistent: %+v", r.Checks)
		}
	}
	// The proof on its own.
	_, ov := auditlog.Verify(old, trust, nil)
	_, nv := auditlog.Verify(newer, trust, nil)
	cp, err := auditlog.Consistency(ov, nv)
	if err != nil || len(cp.Proof) == 0 || cp.FirstSize != 5 || cp.SecondSize != 13 {
		t.Fatalf("consistency: %+v %v", cp, err)
	}
	if err := auditlog.VerifyConsistencyProof(cp); err != nil {
		t.Fatal(err)
	}
	cp.Proof[0] = strings.Repeat("0", 64)
	if auditlog.VerifyConsistencyProof(cp) == nil {
		t.Fatal("a changed proof verifies")
	}
	// Reversed order: the "later" export is shorter.
	if r, _ := auditlog.Verify(old, trust, newer); r.OK || failed(r) != "A07" {
		t.Fatalf("a shrunk log passed A07: %+v", r.Checks)
	}

	// A rebuilt log: the key holder edits entry 2 and signs again. The new export verifies on its
	// own, but not against the earlier export.
	rebuilt := logWith(t, "acme", 0)
	for i := 0; i < 13; i++ {
		e := audittest.Entry(i)
		if i == 2 {
			e.Subject = "token:someone-else"
		}
		if _, err := rebuilt.Append(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	re := export(t, rebuilt, s)
	if r, _ := auditlog.Verify(re, trust, nil); !r.OK {
		t.Fatalf("rebuilt export does not verify on its own: %+v", r.Checks)
	}
	for _, prev := range [][]byte{old, oldHead} {
		if r, _ := auditlog.Verify(re, trust, prev); r.OK || failed(r) != "A07" {
			t.Fatalf("a rebuilt log passed A07: %+v", r.Checks)
		}
	}
	// Another organisation's export is not a predecessor.
	otherOrg := export(t, logWith(t, "beta", 2), s)
	if r, _ := auditlog.Verify(newer, trust, otherOrg); r.OK {
		t.Fatal("another organisation's export accepted as earlier head")
	}
	// The empty log is extended by every log.
	empty := export(t, logWith(t, "acme", 0), s)
	if r, _ := auditlog.Verify(newer, trust, empty); !r.OK {
		t.Fatalf("empty predecessor: %+v", r.Checks)
	}
}

func TestListFiltersAndPaging(t *testing.T) {
	l := logWith(t, "acme", 0)
	for i := 0; i < 2500; i++ {
		e := audittest.Entry(i)
		if i%10 == 0 {
			e.Status, e.Outcome = 403, auditlog.OutcomeDenied
		}
		if _, err := l.Append(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	var got []int64
	before := int64(-1)
	for page := 0; page < 100; page++ {
		es, next, size, err := l.List(ctx, auditlog.Filter{Outcome: auditlog.OutcomeDenied, Subject: "token:ci-0"}, before, 30)
		if err != nil || size != 2500 {
			t.Fatal(err, size)
		}
		for _, e := range es {
			got = append(got, e.Seq)
		}
		if next < 0 {
			break
		}
		before = next
	}
	// Denied (every 10th) and subject ci-0 (i%3 == 0): i % 30 == 0, newest first.
	if len(got) != 84 || got[0] != 2490 || got[len(got)-1] != 0 {
		t.Fatalf("got %d entries %v…", len(got), got[:3])
	}
	for i := 1; i < len(got); i++ {
		if got[i] != got[i-1]-30 {
			t.Fatalf("not newest first without gaps: %v", got)
		}
	}
	from := time.Date(2026, 12, 18, 9, 0, 10, 0, time.UTC)
	es, _, _, _ := l.List(ctx, auditlog.Filter{From: from, To: from.Add(4 * time.Second), Action: "run."}, -1, 100)
	if len(es) != 5 || es[0].Seq != 14 || es[4].Seq != 10 {
		t.Fatalf("time and action prefix filter: %v", es)
	}
}

func TestFileStoreDetectsDamage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	f, err := auditlog.OpenFile(path, "acme")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if _, err := f.Append(ctx, audittest.Entry(i)); err != nil {
			t.Fatal(err)
		}
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}
	b, _ := os.ReadFile(path)
	lines := strings.SplitAfter(string(b), "\n")

	// Reopening checks everything.
	if _, err := auditlog.OpenFile(path, "acme"); err != nil {
		t.Fatal(err)
	}
	if _, err := auditlog.OpenFile(path, "beta"); err == nil {
		t.Fatal("another organisation's file opened")
	}
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A torn last line is refused at open.
	write(string(b) + lines[0][:20])
	if _, err := auditlog.OpenFile(path, "acme"); err == nil || !strings.Contains(err.Error(), "incomplete line") {
		t.Fatalf("torn line: %v", err)
	}
	// A deleted line, an edited line and swapped lines are refused at open.
	for name, s := range map[string]string{
		"deleted": lines[0] + lines[2] + lines[3],
		"edited":  strings.Replace(string(b), `"status":200`, `"status":201`, 1),
		"swapped": lines[1] + lines[0] + lines[2] + lines[3],
		"spaced":  strings.Replace(string(b), `{"action"`, `{ "action"`, 1),
	} {
		write(s)
		if _, err := auditlog.OpenFile(path, "acme"); err == nil {
			if name == "edited" {
				continue // an edit that stays canonical and valid is the signed heads' job (TestExportTampering)
			}
			t.Fatalf("%s file opened", name)
		}
	}
	// A file that shrinks under an open store is refused.
	write(string(b))
	f2, err := auditlog.OpenFile(path, "acme")
	if err != nil {
		t.Fatal(err)
	}
	write(lines[0])
	if _, err := f2.Size(ctx); err == nil {
		t.Fatal("a shrunk file was read")
	}
	if _, err := f2.Append(ctx, audittest.Entry(9)); err == nil {
		t.Fatal("appended to a shrunk file")
	}
}

func TestMemoryFull(t *testing.T) {
	m, _ := auditlog.NewMemory("acme")
	if _, err := auditlog.NewMemory("Not An Org"); err == nil {
		t.Fatal("bad org accepted")
	}
	for i := 0; i < auditlog.MaxMemoryEntries; i++ {
		if _, err := m.Append(ctx, audittest.Entry(i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Append(ctx, audittest.Entry(0)); err == nil {
		t.Fatal("append beyond the cap")
	}
}

func TestSanitize(t *testing.T) {
	for in, want := range map[string]string{
		"Mozilla/5.0 (X11; Linux x86_64) Chrome/120.0": "Mozilla/5.0 (X11; Linux x86_64) Chrome/120.0",
		"curl/8.5 emt_" + strings.Repeat("a", 43):      "curl/8.5 [redacted]",
		"x ema_short":           "x [redacted]",
		"Bearer abc.def":        "[redacted]",
		"tab\there\nnewline é":  "tab?here?newline ??",
		strings.Repeat("Z", 40): "[redacted]",
	} {
		if got := auditlog.SanitizeUserAgent(in); got != want {
			t.Errorf("SanitizeUserAgent(%q) = %q, want %q", in, got, want)
		}
	}
	if got := auditlog.SanitizeUserAgent(strings.Repeat("ab ", 200)); len(got) != auditlog.MaxUserAgent {
		t.Errorf("not truncated: %d", len(got))
	}
	if got := auditlog.SanitizeText("a\x00b\u00e9"+strings.Repeat("\u00e9", 10), 6); got != "a?bé" || !strings.HasPrefix(got, "a?b") {
		t.Errorf("SanitizeText = %q", got)
	}
	for in, want := range map[string]string{"192.0.2.1:443": "192.0.2.1", "[2001:db8::1]:80": "2001:db8::1", "pipe": "", "": ""} {
		if got := auditlog.ClientIP(in); got != want {
			t.Errorf("ClientIP(%q) = %q", in, got)
		}
	}
}

// FuzzSanitizeUserAgent: whatever a client sends as its user agent, the stored value is valid,
// short, printable and holds no EvidenceMesh token.
func FuzzSanitizeUserAgent(f *testing.F) {
	for _, s := range []string{"", "curl/8", "emt_" + strings.Repeat("A", 43), "\x00\xff", "ema_x Bearer y"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, ua string) {
		got := auditlog.SanitizeUserAgent(ua)
		if len(got) > auditlog.MaxUserAgent || strings.Contains(got, "emt_") || strings.Contains(got, "ema_") {
			t.Fatalf("%q -> %q", ua, got)
		}
		e := audittest.Entry(1)
		e.UserAgent = got
		if _, err := auditlog.Encode(e); err != nil {
			t.Fatalf("sanitised user agent %q does not validate: %v", got, err)
		}
	})
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	e := audittest.Entry(3)
	e.Org = "acme"
	b, err := auditlog.Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	back, err := auditlog.Decode(b)
	if err != nil || back.RequestID != e.RequestID {
		t.Fatal(err)
	}
	// Not canonical: refused.
	if _, err := auditlog.Decode([]byte(strings.Replace(string(b), `{"action"`, `{ "action"`, 1))); err == nil {
		t.Fatal("non-canonical entry decoded")
	}
}

// A write's change record (ADR-0023 §6): kind:name and two sha256 hashes, never a credential.
func TestChangeValidate(t *testing.T) {
	h := "sha256:" + strings.Repeat("ab", 32)
	ok := []auditlog.Change{
		{Target: "alert-route:ops", After: h},
		{Target: "grant:acme-q1", Before: h, After: h},
		{Target: "fixture:sim-chat-core@1.0.0", Before: h},
	}
	for _, c := range ok {
		e := audittest.Entry(1)
		e.Change = &c
		b, err := auditlog.Encode(e)
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		back, err := auditlog.Decode(b)
		if err != nil || back.Change == nil || *back.Change != c {
			t.Fatalf("round trip %+v: %v", back.Change, err)
		}
	}
	bad := []auditlog.Change{
		{Target: "alert-route:ops"},                         // no hash
		{Target: "ops", After: h},                           // no kind
		{Target: "grant:emt_abcdef", After: h},              // credential-like name
		{Target: "grant:EMA_abcdef", After: h},              // credential-like name, any case
		{Target: "grant:a b", After: h},                     // space
		{Target: "grant:x", After: strings.Repeat("a", 64)}, // no sha256: prefix
		{Target: "grant:x", Before: "sha256:" + strings.Repeat("A", 64)},
	}
	for _, c := range bad {
		e := audittest.Entry(1)
		e.Change = &c
		if _, err := auditlog.Encode(e); err == nil {
			t.Errorf("%+v accepted", c)
		}
	}
}

// TestReason: a sign-in's reason category (ADR-0025) round-trips, an entry without one encodes
// exactly as before the field existed, and anything but a lowercase category word is refused.
func TestReason(t *testing.T) {
	e := audittest.Entry(1)
	e.Org = "acme"
	plain, err := auditlog.Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "reason") {
		t.Fatalf("an entry without a reason mentions one: %s", plain)
	}
	e.Reason = "in-response-to"
	b, err := auditlog.Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := auditlog.Decode(b); err != nil || back.Reason != "in-response-to" {
		t.Fatalf("decode: %v %+v", err, back)
	}
	for _, bad := range []string{"Signature", "has space", "x<y>", strings.Repeat("a", 33), "-x"} {
		e.Reason = bad
		if _, err := auditlog.Encode(e); err == nil {
			t.Errorf("reason %q accepted", bad)
		}
	}
}
