package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/report"
)

// `emctl schedule --changelog-out` keeps the public provider changelog current on the scheduler
// clock: it refuses to start without a link log, writes the files atomically, rewrites them only
// when their content changes (here: the publication delay lets the entry through, with no new
// ledger entry), and writes the same bytes as `emctl changelog` with the same as-of time.
func TestScheduleWritesChangelog(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	recent := now.Add(-48 * time.Hour).Format(time.RFC3339)
	feed := `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><title>t</title><id>urn:t</id><updated>` + recent + `</updated>
<entry><id>urn:t:1</id><title>Chat reactions no longer returned</title><link href="https://example.test/1"/><updated>` + recent + `</updated></entry></feed>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(feed)) }))
	defer srv.Close()
	dir := t.TempDir()
	sources := filepath.Join(dir, "sources.yaml")
	body := "apiVersion: evidencemesh.io/v1\nkind: WatchSources\nspec:\n  sources:\n" +
		"    - {id: sim-notes, providers: [sim], kind: feed, url: \"" + srv.URL + "/feed\"}\n"
	if err := os.WriteFile(sources, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	// A long interval: after the confirmation no job is due again within this test, so the
	// ledger does not change between the later passes.
	spec := writeSpec(t, dir, "drifted", "{name: chat, fixture: FIXTURES/sim/sim-chat-core.yaml, provider: sim, profile: reactions-dropped, interval: 720h, lockKey: t1}")
	store := filepath.Join(dir, "store")
	wdir := filepath.Join(store, "watch")
	out := filepath.Join(dir, "public")
	run := func(at time.Time, extra ...string) (int, string, string) {
		t.Helper()
		args := append([]string{"schedule", "--spec", spec, "--store", store, "--once", "--now", at.Format(time.RFC3339)}, extra...)
		return runCLI(args...)
	}

	// No link log yet: a clear start-up error that says how to create it; nothing is collected.
	code, o, e := run(now, "--changelog-out", out)
	if code != 1 || !strings.Contains(e, "emctl watch link") || !strings.Contains(e, "links.jsonl does not exist") || strings.Contains(o, "start ") {
		t.Fatalf("missing link log: code %d out %q err %q", code, o, e)
	}
	if code, _, _ := run(now, "--changelog-delay", "1h"); code != 1 {
		t.Error("--changelog-delay without --changelog-out accepted")
	}

	// Suspected, then confirmed; the watcher records a provider change; a person links it.
	if code, o, e := run(now, "--watch-sources", sources); code != 0 || !strings.Contains(o, "1 new change(s)") {
		t.Fatalf("first pass: %d %s %s", code, o, e)
	}
	if code, o, e := run(now.Add(15*time.Minute), "--watch-sources", sources); code != 0 || !strings.Contains(o, "suspected  -> confirmed") {
		t.Fatalf("confirmation pass: %d %s %s", code, o, e)
	}
	code, o, _ = runCLI("watch", "suggest", "--dir", wdir, "--ledger", filepath.Join(store, "ledger.jsonl"), "--window", "8760h")
	if code != 0 || !strings.Contains(o, "machine suggestion(s)") {
		t.Fatalf("suggest: %d %q", code, o)
	}
	fields := strings.Fields(strings.Split(o, "\n")[1])
	if code, o, e := runCLI("watch", "link", "--dir", wdir, "--change", fields[0], "--stream", fields[1], "--signature", fields[2], "--type", "documented",
		"--linker", "Test Analyst", "--rationale", "The provider notice describes exactly this missing field."); code != 0 {
		t.Fatalf("link: %d %q %q", code, o, e)
	}
	if code, _, _ := run(now.Add(20*time.Minute), "--changelog-out", out, "--changelog-delay", "-1h"); code != 1 {
		t.Error("negative --changelog-delay accepted")
	}

	read := func() (j, h []byte, c report.Changelog) {
		t.Helper()
		j, err := os.ReadFile(filepath.Join(out, "changelog.json")) // #nosec G304 -- test temp dir
		if err != nil {
			t.Fatal(err)
		}
		if h, err = os.ReadFile(filepath.Join(out, "changelog.html")); err != nil { // #nosec G304 -- test temp dir
			t.Fatal(err)
		}
		if err := json.Unmarshal(j, &c); err != nil {
			t.Fatal(err)
		}
		return j, h, c
	}
	noTemp := func() {
		t.Helper()
		ents, err := os.ReadDir(out)
		if err != nil {
			t.Fatal(err)
		}
		if len(ents) != 2 {
			t.Errorf("output directory holds %v, want only changelog.html and changelog.json", ents)
		}
	}

	// First write: the confirmation is within the default delay of 7 days.
	t1 := now.Add(20 * time.Minute)
	code, o, e = run(t1, "--changelog-out", out)
	want := "changelog as of " + t1.Format(time.RFC3339) + ": 0 entries; withheld 0 internal change(s), 0 not attributed by a person, 1 within the publication delay -> " +
		filepath.Join(out, "changelog.{html,json}") + " (not published"
	if code != 0 || !strings.Contains(o, want) || strings.Contains(o, "start ") {
		t.Fatalf("first write: %d\n%s\n%s", code, o, e)
	}
	j1, h1, c1 := read()
	noTemp()
	// The matrix is as of the cutoff (as-of minus the delay), before the first run: no cell yet.
	if c1.AsOf != t1.Format(time.RFC3339) || len(c1.Entries) != 0 || len(c1.Matrix) != 0 {
		t.Errorf("first changelog: %s", j1)
	}

	// Ten minutes later nothing changed but the time: the files are left as they are.
	if code, o, _ := run(t1.Add(10*time.Minute), "--changelog-out", out); code != 0 || strings.Contains(o, "changelog") {
		t.Errorf("unchanged changelog rewritten: %d\n%s", code, o)
	}
	if j, h, _ := read(); !bytes.Equal(j, j1) || !bytes.Equal(h, h1) {
		t.Error("unchanged changelog files differ")
	}

	// Eight days on, no job ran, but the delay has let the entry through: rewritten.
	t2 := now.Add(8 * 24 * time.Hour)
	code, o, e = run(t2, "--changelog-out", out)
	if code != 0 || strings.Contains(o, "start ") || !strings.Contains(o, "changelog as of "+t2.Format(time.RFC3339)+": 1 entry; withheld 0 internal change(s), 0 not attributed by a person, 0 within") {
		t.Fatalf("after the delay: %d\n%s\n%s", code, o, e)
	}
	j2, h2, c2 := read()
	noTemp()
	if c2.LedgerTip != c1.LedgerTip || len(c2.Entries) != 1 || c2.Entries[0].Attribution != report.AttributionDocumented ||
		len(c2.Matrix) != 1 || c2.Matrix[0].Status != report.MatrixDriftPublished || !strings.Contains(string(h2), "Chat reactions no longer returned") {
		t.Errorf("changelog after the delay: %s", j2)
	}

	// Deterministic: `emctl changelog` with the same inputs and as-of time writes the same bytes.
	other := filepath.Join(dir, "other")
	if code, o, e := runCLI("changelog", "--store", store, "--out", other, "--as-of", c2.AsOf); code != 0 {
		t.Fatalf("changelog: %d %q %q", code, o, e)
	}
	for name, b := range map[string][]byte{"changelog.json": j2, "changelog.html": h2} {
		got, err := os.ReadFile(filepath.Join(other, name)) // #nosec G304 -- test temp dir
		if err != nil || !bytes.Equal(got, b) {
			t.Errorf("%s from emctl changelog differs from the scheduler's (%v)", name, err)
		}
	}

	// A broken file on disk is replaced, not trusted.
	if err := os.WriteFile(filepath.Join(out, "changelog.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, o, _ := run(t2.Add(time.Minute), "--changelog-out", out); code != 0 || !strings.Contains(o, "changelog as of") {
		t.Errorf("broken changelog.json not rewritten: %d\n%s", code, o)
	}
	noTemp()

	// The link log goes away after the scheduler started: best effort, a message and no crash.
	if err := os.Rename(filepath.Join(wdir, "links.jsonl"), filepath.Join(dir, "links.jsonl")); err != nil {
		t.Fatal(err)
	}
	w := &changelogWriter{ledgerPath: filepath.Join(store, "ledger.jsonl"), watchDir: wdir, out: out, delay: report.DefaultChangelogDelay}
	var buf bytes.Buffer
	w.stdout = &buf
	if w.maybeWrite(t2) || !strings.Contains(buf.String(), "changelog not written (will retry):") || !strings.Contains(buf.String(), "emctl watch link") {
		t.Errorf("missing link log mid-run: %q", buf.String())
	}
}
