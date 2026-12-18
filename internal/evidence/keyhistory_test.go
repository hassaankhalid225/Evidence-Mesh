package evidence

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var kh0 = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) // in the past: pkcs7 checks certificate validity against the real clock

type khEnv struct {
	t     *testing.T
	path  string
	now   time.Time
	tsa   *LocalTSA
	roots *x509.CertPool
	keys  map[string]*FileSigner
}

func newKHEnv(t *testing.T) *khEnv {
	t.Helper()
	e := &khEnv{t: t, path: filepath.Join(t.TempDir(), "history.jsonl"), now: kh0, keys: map[string]*FileSigner{}}
	tsa, err := NewLocalTSA(func() time.Time { return e.now })
	if err != nil {
		t.Fatal(err)
	}
	e.tsa = tsa
	e.roots, err = PoolFromPEM(tsa.RootPEM)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"k1", "k2", "k3"} {
		seed := sha256.Sum256([]byte("key-history-" + n))
		s, err := NewFileSignerFromSeed(seed[:])
		if err != nil {
			t.Fatal(err)
		}
		e.keys[n] = s
	}
	return e
}

// at moves the TSA clock to kh0 + d and appends ev signed by key name.
func (e *khEnv) at(d time.Duration, name string, ev KeyEvent) error {
	e.now = kh0.Add(d)
	return AppendKeyEvent(context.Background(), e.path, ev, e.keys[name], e.tsa, e.roots)
}

func (e *khEnv) must(d time.Duration, name string, ev KeyEvent) {
	e.t.Helper()
	if err := e.at(d, name, ev); err != nil {
		e.t.Fatal(err)
	}
}

func (e *khEnv) id(name string) string             { return e.keys[name].KeyID() }
func (e *khEnv) pub(name string) ed25519.PublicKey { return e.keys[name].Public() }
func (e *khEnv) add(name string) KeyEvent          { return AddKeyEvent(e.pub(name), "test") }

func (e *khEnv) eval() *KeyHistory {
	e.t.Helper()
	data, err := os.ReadFile(e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	h, err := EvaluateKeyHistory(data, map[string]ed25519.PublicKey{e.id("k1"): e.pub("k1")}, e.roots)
	if err != nil {
		e.t.Fatal(err)
	}
	return h
}

func h(n int) time.Duration { return time.Duration(n) * time.Hour }

// FR-EVD-11 acceptance: a pack signed with a retired key still verifies; the retired key cannot
// sign anything new; the new key can.
func TestKeyRotation(t *testing.T) {
	e := newKHEnv(t)
	e.must(h(1), "k1", e.add("k1"))
	e.must(h(10), "k1", e.add("k2"))
	e.must(h(11), "k2", KeyEvent{Type: KeyRetire, KeyID: e.id("k1"), Reason: "rotation"})
	hist := e.eval()
	if hist.Root != e.id("k1") || hist.Events != 3 || len(hist.Ignored) != 0 {
		t.Fatalf("history = %+v", hist)
	}
	for _, c := range []struct {
		key string
		at  time.Duration
		ok  bool
	}{
		{"k1", h(0), false},  // before it was added
		{"k1", h(5), true},   // old pack signed with the now-retired key
		{"k1", h(11), false}, // at retirement
		{"k1", h(20), false}, // after retirement
		{"k2", h(9), false},  // before it was added
		{"k2", h(10), true},
		{"k2", h(100), true},
		{"k3", h(5), false}, // never added
	} {
		if err := hist.ValidAt(e.id(c.key), kh0.Add(c.at)); (err == nil) != c.ok {
			t.Errorf("%s at +%s: err=%v, want ok=%v", c.key, c.at, err, c.ok)
		}
	}
	if ids := hist.SortedKeyIDs(); len(ids) != 2 || ids[0] != e.id("k1") {
		t.Errorf("sorted ids %v", ids)
	}
	// A retired key cannot write further events.
	if err := e.at(h(12), "k1", e.add("k3")); err == nil || !strings.Contains(err.Error(), "not valid") {
		t.Fatalf("retired key appended an event: %v", err)
	}
}

// Revoking a key voids what it signed after the compromise, including keys it added; packs it
// signed before the compromise stay valid.
func TestKeyRevocationCascade(t *testing.T) {
	e := newKHEnv(t)
	e.must(h(1), "k1", e.add("k1"))
	e.must(h(2), "k1", e.add("k2"))
	e.must(h(5), "k2", e.add("k3")) // attacker holding k2 adds k3
	e.must(h(6), "k1", KeyEvent{Type: KeyRevoke, KeyID: e.id("k2"), CompromisedSince: kh0.Add(h(4)).Format(time.RFC3339), Reason: "leaked"})
	hist := e.eval()
	if _, ok := hist.Keys[e.id("k3")]; ok {
		t.Fatal("key added by a compromised key was accepted")
	}
	if len(hist.Ignored) != 1 || hist.Ignored[0] != 2 {
		t.Fatalf("ignored = %v, want [2]", hist.Ignored)
	}
	if err := hist.ValidAt(e.id("k2"), kh0.Add(h(3))); err != nil {
		t.Errorf("k2 before compromise: %v", err)
	}
	if err := hist.ValidAt(e.id("k2"), kh0.Add(h(4))); err == nil || !strings.Contains(err.Error(), "compromised") {
		t.Errorf("k2 after compromise: %v", err)
	}
	if err := hist.ValidAt(e.id("k1"), kh0.Add(h(7))); err != nil {
		t.Errorf("k1 unaffected: %v", err)
	}
}

// A key may always revoke itself, even after retirement.
func TestSelfRevocationAfterRetirement(t *testing.T) {
	e := newKHEnv(t)
	e.must(h(1), "k1", e.add("k1"))
	e.must(h(2), "k1", e.add("k2"))
	e.must(h(3), "k1", KeyEvent{Type: KeyRetire, KeyID: e.id("k1")})
	e.must(h(9), "k1", KeyEvent{Type: KeyRevoke, KeyID: e.id("k1"), CompromisedSince: kh0.Add(h(2)).Format(time.RFC3339)})
	hist := e.eval()
	if err := hist.ValidAt(e.id("k1"), kh0.Add(h(1)+time.Minute)); err != nil {
		t.Errorf("k1 before compromise: %v", err)
	}
	if hist.Keys[e.id("k1")].CompromisedSince == nil {
		t.Error("self-revocation ignored")
	}
	// k2 was added by k1 at +2h, i.e. at the compromise time: that add is voided.
	if _, ok := hist.Keys[e.id("k2")]; ok {
		t.Error("key added at the compromise time by the compromised key was accepted")
	}
}

func TestKeyHistoryRejectsTampering(t *testing.T) {
	e := newKHEnv(t)
	e.must(h(1), "k1", e.add("k1"))
	e.must(h(2), "k1", e.add("k2"))
	e.must(h(3), "k2", KeyEvent{Type: KeyRetire, KeyID: e.id("k1")})
	orig, err := os.ReadFile(e.path)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfter(bytes.TrimSuffix(orig, []byte("\n")), []byte("\n"))
	anchors := map[string]ed25519.PublicKey{e.id("k1"): e.pub("k1")}
	cases := map[string][]byte{
		"drop an event":      bytes.Join([][]byte{lines[0], lines[2]}, nil),
		"reorder events":     bytes.Join([][]byte{lines[0], lines[2], lines[1]}, nil),
		"drop the root":      bytes.Join(lines[1:], nil),
		"flip a byte":        bytes.Replace(orig, []byte(`"sig":"`), []byte(`"sig":"A`), 1),
		"empty":              {},
		"garbage line":       append(bytes.Clone(orig), []byte("{}\n")...),
		"duplicate an event": append(bytes.Clone(orig), lines[1]...),
	}
	for name, data := range cases {
		if _, err := EvaluateKeyHistory(data, anchors, e.roots); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Truncating the tail is not detectable from the file alone (the last events vanish); it is
	// detectable against an earlier copy or a pack that pins the history head.
	if _, err := EvaluateKeyHistory(bytes.Join(lines[:2], nil), anchors, e.roots); err != nil {
		t.Errorf("truncated prefix should still parse: %v", err)
	}
	if _, err := EvaluateKeyHistory(orig, map[string]ed25519.PublicKey{e.id("k2"): e.pub("k2")}, e.roots); err == nil {
		t.Error("history accepted with a root that is not an anchor")
	}
	if _, err := EvaluateKeyHistory(orig, nil, e.roots); err != nil {
		t.Errorf("no anchors (integrity only): %v", err)
	}
	other, err := NewLocalTSA(nil)
	if err != nil {
		t.Fatal(err)
	}
	otherRoots, _ := PoolFromPEM(other.RootPEM)
	if _, err := EvaluateKeyHistory(orig, anchors, otherRoots); err == nil {
		t.Error("history accepted with an untrusted TSA")
	}
}

func TestAppendKeyEventRules(t *testing.T) {
	e := newKHEnv(t)
	if err := e.at(h(1), "k1", e.add("k2")); err == nil {
		t.Error("first event adding another key accepted")
	}
	e.must(h(1), "k1", e.add("k1"))
	if err := e.at(h(2), "k2", e.add("k3")); err == nil {
		t.Error("event signed by an unknown key accepted")
	}
	if err := e.at(h(2), "k1", e.add("k1")); err == nil {
		t.Error("key added twice")
	}
	if err := e.at(h(2), "k1", KeyEvent{Type: KeyRetire, KeyID: e.id("k3")}); err == nil {
		t.Error("retiring an unknown key accepted")
	}
	if err := e.at(h(2), "k1", KeyEvent{Type: KeyRevoke, KeyID: e.id("k1"), CompromisedSince: kh0.Add(h(3)).Format(time.RFC3339)}); err == nil {
		t.Error("compromisedSince in the future accepted")
	}
	if err := e.at(h(2), "k1", KeyEvent{Type: "rename", KeyID: e.id("k1")}); err == nil {
		t.Error("unknown event type accepted")
	}
	bad := AddKeyEvent(e.pub("k2"), "")
	bad.KeyID = e.id("k3")
	if err := e.at(h(2), "k1", bad); err == nil {
		t.Error("add event with mismatched key ID accepted")
	}
	// The TSA clock going backwards is refused.
	if err := e.at(0, "k1", e.add("k2")); err == nil {
		t.Error("event time-stamped before the previous one accepted")
	}
	if hist := e.eval(); hist.Events != 1 {
		t.Fatalf("refused events were written: %d events", hist.Events)
	}
}

// EvaluateKeyHistoryLog returns every event in chain order with its signer, TSA time, payload
// hash (the next event's prevHash) and whether it counts; the outcome equals EvaluateKeyHistory's.
func TestKeyHistoryLog(t *testing.T) {
	e := newKHEnv(t)
	e.must(h(1), "k1", e.add("k1"))
	e.must(h(2), "k1", e.add("k2"))
	e.must(h(5), "k2", e.add("k3")) // voided by the revocation below
	e.must(h(6), "k1", KeyEvent{Type: KeyRevoke, KeyID: e.id("k2"), CompromisedSince: kh0.Add(h(4)).Format(time.RFC3339), Reason: "leaked"})
	data, err := os.ReadFile(e.path)
	if err != nil {
		t.Fatal(err)
	}
	anchors := map[string]ed25519.PublicKey{e.id("k1"): e.pub("k1")}
	hist, log, err := EvaluateKeyHistoryLog(data, anchors, e.roots)
	if err != nil {
		t.Fatal(err)
	}
	want := e.eval()
	if hist.Head != want.Head || hist.Events != want.Events || len(hist.Keys) != len(want.Keys) {
		t.Fatalf("outcome differs from EvaluateKeyHistory: %+v vs %+v", hist, want)
	}
	if len(log) != 4 {
		t.Fatalf("log has %d entries, want 4", len(log))
	}
	signers := []string{"k1", "k1", "k2", "k1"}
	for i, l := range log {
		if l.Seq != i || l.Signer != e.id(signers[i]) || l.Ignored != (i == 2) || len(l.PayloadSHA256) != 64 {
			t.Errorf("entry %d = %+v", i, l)
		}
		if !l.At.Equal(kh0.Add(h([]int{1, 2, 5, 6}[i]))) {
			t.Errorf("entry %d time %s", i, l.At)
		}
	}
	if log[3].PayloadSHA256 != hist.Head || log[3].Event.Type != KeyRevoke || log[3].Event.Reason != "leaked" {
		t.Errorf("last entry %+v, head %s", log[3], hist.Head)
	}
	// Status as of the last event: k2 revoked; k1 active; k3 was never validly added.
	if hist.Keys[e.id("k1")].Status() != KeyStatusActive || hist.Keys[e.id("k2")].Status() != KeyStatusRevoked || hist.Keys[e.id("k3")] != nil {
		t.Errorf("statuses: %+v", hist.Keys)
	}
	retired := &KeyStatus{RetiredAt: &kh0}
	if retired.Status() != KeyStatusRetired {
		t.Errorf("retired key: %s", retired.Status())
	}
	// A history that does not verify gives no log.
	if _, l, err := EvaluateKeyHistoryLog(data, map[string]ed25519.PublicKey{e.id("k2"): e.pub("k2")}, e.roots); err == nil || l != nil {
		t.Fatalf("history with a foreign anchor accepted: %v", err)
	}
}
