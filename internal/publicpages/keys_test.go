package publicpages

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// keyHistory writes a history: root key k1 adds k2, then k2 retires k1 (a rotation), with a local
// TSA on a fixed clock. Keys come from fixed seeds; the TSA's certificates are new on each call.
func keyHistory(t *testing.T) (KeyHistoryInput, map[string]*evidence.FileSigner) {
	t.Helper()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	now := t0
	tsa, err := evidence.NewLocalTSA(func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	roots, err := evidence.PoolFromPEM(tsa.RootPEM)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]*evidence.FileSigner{}
	for _, n := range []string{"k1", "k2", "k3"} {
		seed := sha256.Sum256([]byte("public-key-page-" + n))
		if keys[n], err = evidence.NewFileSignerFromSeed(seed[:]); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "history.jsonl")
	steps := []struct {
		at     time.Duration
		signer string
		ev     evidence.KeyEvent
	}{
		{time.Hour, "k1", evidence.AddKeyEvent(keys["k1"].Public(), "root key")},
		{2 * time.Hour, "k1", evidence.AddKeyEvent(keys["k2"].Public(), "rotation <b>&</b>")},
		{3 * time.Hour, "k2", evidence.KeyEvent{Type: evidence.KeyRetire, KeyID: keys["k1"].KeyID(), Reason: "rotation done"}},
	}
	for _, s := range steps {
		now = t0.Add(s.at)
		if err := evidence.AppendKeyEvent(context.Background(), path, s.ev, keys[s.signer], tsa, roots); err != nil {
			t.Fatal(err)
		}
	}
	hist, err := os.ReadFile(path) // #nosec G304 -- test file
	if err != nil {
		t.Fatal(err)
	}
	return KeyHistoryInput{History: hist, RootKey: keys["k1"].Public(), TSARootPEM: tsa.RootPEM}, keys
}

// F-EVD-10: the public key history page shows every key and signed event of a history that
// verifies against the given root key and TSA root, and points to the copy published with it.
func TestKeysPage(t *testing.T) {
	in, keys := keyHistory(t)
	p, err := Keys(in)
	if err != nil {
		t.Fatal(err)
	}
	if p.File != KeysFile {
		t.Fatalf("file %s", p.File)
	}
	doc := string(p.HTML)
	checkHTML(t, p.File, doc)
	sum := sha256.Sum256(in.History)
	for _, want := range []string{
		"<h1>Publisher key history</h1>",
		`<a href="keys.html" aria-current="page">Publisher key history</a>`,
		`<a href="methodology.html">Test methodology</a>`,
		"<code>" + keys["k1"].KeyID() + "</code> (key ID",
		`<a href="history.jsonl" download>history.jsonl</a>`,
		"SHA-256 <code>" + hexSum(sum[:]) + "</code>",
		`<tr id="key-` + keys["k1"].KeyID() + `">`,
		"<br>root key</td><td>retired</td><td class=\"nowrap\">2026-12-01T10:00:00Z</td><td>itself</td>",
		"<td>active</td><td class=\"nowrap\">2026-12-01T11:00:00Z</td><td><code>" + keys["k1"].KeyID() + "</code></td>",
		"<td class=\"nowrap\">2026-12-01T12:00:00Z</td><td class=\"nowrap\">no</td>",
		"<td>rotation &lt;b&gt;&amp;&lt;/b&gt;</td>", // event text is escaped, never markup
		"<td>rotation done</td><td>yes</td>",
		"emverify --key root.pub.pem --tsa-root tsa-root.pem --key-history history.jsonl &lt;pack directory or ZIP&gt;",
		"(SHA-256 <code>" + hexSum(sum[:]) + "</code>)", // footer: the source and its hash
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(doc, keys["k3"].KeyID()) {
		t.Error("a key that is not in the history is shown")
	}
	if n := strings.Count(doc, "<tr id=\"key-"); n != 2 {
		t.Errorf("%d key rows, want 2", n)
	}
	// Deterministic: the same inputs give the same bytes.
	again, err := Keys(in)
	if err != nil || !bytes.Equal(again.HTML, p.HTML) {
		t.Fatalf("second render differs: %v", err)
	}
}

func hexSum(b []byte) string { return toHex(b) }

func toHex(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}

// The page is never generated for a history that does not verify against independently obtained
// trust, or without that trust.
func TestKeysPageRefusals(t *testing.T) {
	in, keys := keyHistory(t)
	other, _ := keyHistory(t) // another TSA root
	tampered := bytes.Replace(in.History, []byte(`"payload":"`), []byte(`"payload":"A`), 1)
	for name, mutate := range map[string]func(*KeyHistoryInput){
		"empty history":     func(k *KeyHistoryInput) { k.History = nil },
		"no root key":       func(k *KeyHistoryInput) { k.RootKey = nil },
		"another root key":  func(k *KeyHistoryInput) { k.RootKey = keys["k2"].Public() },
		"no TSA root":       func(k *KeyHistoryInput) { k.TSARootPEM = nil },
		"TSA root not PEM":  func(k *KeyHistoryInput) { k.TSARootPEM = []byte("not a certificate") },
		"another TSA root":  func(k *KeyHistoryInput) { k.TSARootPEM = other.TSARootPEM },
		"tampered history":  func(k *KeyHistoryInput) { k.History = tampered },
		"truncated history": func(k *KeyHistoryInput) { k.History = in.History[:len(in.History)/2] },
	} {
		k := in
		mutate(&k)
		if _, err := Keys(k); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Build adds the key history page only when given one, and then every page links to it; without
// it the pages are exactly those of the methodology and limitations alone.
func TestBuildWithKeys(t *testing.T) {
	in, _ := keyHistory(t)
	mdoc, ldoc := read(t, "testdata/methodology-sample.md"), read(t, "testdata/limitations-sample.md")
	without, err := Build(mdoc, ldoc, sampleRegistry(), nil)
	if err != nil {
		t.Fatal(err)
	}
	with, err := Build(mdoc, ldoc, sampleRegistry(), &in)
	if err != nil {
		t.Fatal(err)
	}
	if len(without) != 2 || len(with) != 3 || with[0].File != KeysFile || with[1].File != LimitationsFile || with[2].File != MethodologyFile {
		t.Fatalf("pages %d / %d", len(without), len(with))
	}
	for _, p := range without {
		if strings.Contains(string(p.HTML), KeysFile) {
			t.Errorf("%s links to the key history page without one", p.File)
		}
		golden(t, strings.TrimSuffix(p.File, ".html")+"-sample.golden.html", p.HTML) // unchanged by this feature
	}
	for _, p := range with {
		if !strings.Contains(string(p.HTML), `<a href="keys.html"`) {
			t.Errorf("%s does not link to the key history page", p.File)
		}
		checkHTML(t, p.File, string(p.HTML))
	}
	bad := in
	bad.RootKey = nil
	if _, err := Build(mdoc, ldoc, sampleRegistry(), &bad); err == nil {
		t.Error("Build accepted a key history it cannot verify")
	}
}
