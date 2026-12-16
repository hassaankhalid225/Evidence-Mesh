package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/feedspec"
)

func TestWatchCommands(t *testing.T) {
	recent := time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339)
	feed := `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><title>t</title><id>urn:t</id><updated>` + recent + `</updated>
<entry><id>urn:t:1</id><title>Chat reactions endpoint deprecated</title><link href="https://example.test/1"/><updated>` + recent + `</updated><summary>The endpoint is deprecated.</summary></entry></feed>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/down" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(feed))
	}))
	defer srv.Close()
	dir := t.TempDir()
	sources := filepath.Join(dir, "sources.yaml")
	body := "apiVersion: evidencemesh.io/v1\nkind: WatchSources\nspec:\n  sources:\n" +
		"    - {id: sim-notes, providers: [sim], kind: feed, url: \"" + srv.URL + "/feed\"}\n"
	if err := os.WriteFile(sources, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	wdir := filepath.Join(dir, "watch")
	code, out, e := runCLI("watch", "poll", "--sources", sources, "--dir", wdir)
	if code != 0 || !strings.Contains(out, "sim-notes              1 new, 1 drift candidate(s) (first poll: baseline)") {
		t.Fatalf("poll: %d %q %q", code, out, e)
	}
	code, out, _ = runCLI("watch", "list", "--dir", wdir, "--candidates")
	if code != 0 || !strings.Contains(out, "Chat reactions endpoint deprecated") || !strings.Contains(out, `candidate: mentions "deprecated"`) {
		t.Fatalf("list: %d %q", code, out)
	}
	id := strings.Fields(strings.Split(out, "\n")[1])[0]

	// A store with a confirmed drift on the sim provider.
	store := filepath.Join(dir, "store")
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	for _, now := range []string{"2026-12-15T09:00:00Z", "2026-12-15T09:15:00Z"} {
		if code, _, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", now); code != 0 {
			t.Fatal(e)
		}
	}
	ledger := filepath.Join(store, "ledger.jsonl")
	code, out, _ = runCLI("watch", "suggest", "--dir", wdir, "--ledger", ledger, "--window", "8760h")
	if code != 0 || !strings.Contains(out, "machine suggestion(s)") || !strings.Contains(out, id) {
		t.Fatalf("suggest: %d %q", code, out)
	}
	stream := "sim/chat/sim-chat-core/sim-list-all"
	sig := strings.TrimSpace(strings.Fields(strings.Split(out, "\n")[1])[2])
	code, out, e = runCLI("watch", "link", "--dir", wdir, "--change", id, "--stream", stream, "--signature", sig, "--type", "candidate",
		"--linker", "Test Analyst", "--rationale", "Same provider, same week; not yet established.", "--from-suggestion")
	if code != 0 || !strings.Contains(out, "link recorded") {
		t.Fatalf("link: %d %q %q", code, out, e)
	}
	if code, _, _ := runCLI("watch", "link", "--dir", wdir, "--change", id, "--stream", stream, "--signature", sig, "--type", "candidate", "--linker", "x", "--rationale", "no"); code != 1 {
		t.Error("link without a rationale accepted")
	}
	atom := filepath.Join(dir, "feed.xml")
	code, out, _ = runCLI("watch", "feed", "--dir", wdir, "--ledger", ledger, "--out", atom, "--name", "test")
	b, _ := os.ReadFile(atom) // #nosec G304 -- test temp dir
	if code != 0 || !strings.Contains(string(b), "Drift confirmed") || !strings.Contains(string(b), "Linked (candidate)") || !strings.Contains(string(b), "drift candidate") {
		t.Fatalf("feed: %d %q\n%s", code, out, b)
	}
	jsonFeed := filepath.Join(dir, "feed.json")
	code, out, _ = runCLI("watch", "feed", "--dir", wdir, "--ledger", ledger, "--out", jsonFeed, "--name", "test", "--format", "json")
	jb, _ := os.ReadFile(jsonFeed) // #nosec G304 -- test temp dir
	if code != 0 || !strings.Contains(out, "drift feed (json)") || !strings.Contains(string(jb), `"version": "https://jsonfeed.org/version/1.1"`) ||
		!strings.Contains(string(jb), "Drift confirmed") || !strings.Contains(string(jb), `"linkedChanges"`) {
		t.Fatalf("json feed: %d %q\n%s", code, out, jb)
	}
	rssFeed := filepath.Join(dir, "feed.rss")
	code, out, _ = runCLI("watch", "feed", "--dir", wdir, "--ledger", ledger, "--out", rssFeed, "--format", "rss",
		"--link", "https://em.example.test/", "--self", "https://em.example.test/feed.rss")
	rb, _ := os.ReadFile(rssFeed) // #nosec G304 -- test temp dir
	if code != 0 || !strings.Contains(string(rb), `<rss version="2.0"`) || !strings.Contains(string(rb), "Drift confirmed") ||
		!strings.Contains(string(rb), `<atom:link href="https://em.example.test/feed.rss"`) {
		t.Fatalf("rss feed: %d %q\n%s", code, out, rb)
	}
	// FR-FEED-02: the files emctl writes meet the JSON Feed 1.1 and RSS 2.0 rules.
	if err := feedspec.CheckJSONFeed11(jb); err != nil {
		t.Errorf("json feed: %v", err)
	}
	if err := feedspec.CheckRSS20(rb); err != nil {
		t.Errorf("rss feed: %v", err)
	}
	if code, _, _ := runCLI("watch", "feed", "--dir", wdir, "--ledger", ledger, "--out", rssFeed, "--format", "rss", "--link", "ftp://x/"); code != 1 {
		t.Errorf("rss with a non-web link: code %d, want 1", code)
	}

	// The public changelog (F-FEED-01): a candidate link is not attribution.
	clOut := filepath.Join(dir, "changelog")
	code, out, e = runCLI("changelog", "--ledger", ledger, "--watch-dir", wdir, "--out", clOut, "--as-of", "2027-01-01T00:00:00Z")
	if code != 0 || !strings.Contains(out, "0 entries") || !strings.Contains(out, "1 not attributed by a person") || !strings.Contains(out, "not published") {
		t.Fatalf("changelog: %d %q %q", code, out, e)
	}
	if code, out, e = runCLI("watch", "link", "--dir", wdir, "--change", id, "--stream", stream, "--signature", sig, "--type", "documented",
		"--linker", "Test Analyst", "--rationale", "The notice describes the removed reactions."); code != 0 {
		t.Fatalf("documented link: %q %q", out, e)
	}
	code, out, e = runCLI("changelog", "--ledger", ledger, "--watch-dir", wdir, "--out", clOut, "--as-of", "2027-01-01T00:00:00Z")
	cj, _ := os.ReadFile(filepath.Join(clOut, "changelog.json")) // #nosec G304 -- test temp dir
	ch, _ := os.ReadFile(filepath.Join(clOut, "changelog.html")) // #nosec G304 -- test temp dir
	if code != 0 || !strings.Contains(out, "1 entry") || !strings.Contains(string(cj), `"attribution": "documented"`) ||
		!strings.Contains(string(ch), "Chat reactions endpoint deprecated") {
		t.Fatalf("changelog with a documented link: %d %q %q\n%s", code, out, e, cj)
	}
	// The public feeds of the changelog (F-FEED-02): a JSON Feed always, RSS with --site-url; both
	// meet their specifications and list the entry.
	code, out, e = runCLI("changelog", "--ledger", ledger, "--watch-dir", wdir, "--out", clOut, "--as-of", "2027-01-01T00:00:00Z",
		"--site-url", "https://changelog.example.test/")
	cf, _ := os.ReadFile(filepath.Join(clOut, "changelog.feed.json")) // #nosec G304 -- test temp dir
	cr, _ := os.ReadFile(filepath.Join(clOut, "changelog.rss"))       // #nosec G304 -- test temp dir
	if code != 0 || !strings.Contains(out, "changelog.rss") || feedspec.CheckJSONFeed11(cf) != nil || feedspec.CheckRSS20(cr) != nil ||
		!bytes.Contains(cf, []byte("urn:evidencemesh:changelog:")) || !bytes.Contains(cr, []byte("https://changelog.example.test/changelog.html#e-")) {
		t.Fatalf("changelog feeds: %d %q %q\n%s\n%s", code, out, e, cf, cr)
	}
	// Without --site-url: no RSS, and the one written before is removed rather than left stale.
	code, out, _ = runCLI("changelog", "--ledger", ledger, "--watch-dir", wdir, "--out", clOut, "--as-of", "2027-01-01T00:00:00Z")
	if _, err := os.Stat(filepath.Join(clOut, "changelog.rss")); code != 0 || err == nil || !strings.Contains(out, "it needs --site-url") {
		t.Errorf("changelog without --site-url: %d %q, rss stat %v", code, out, err)
	}
	if code, _, _ := runCLI("changelog", "--ledger", ledger, "--watch-dir", wdir, "--out", clOut, "--site-url", "https://x.example.test/no-slash"); code != 1 {
		t.Errorf("changelog with a site URL that is not a directory: code %d, want 1", code)
	}
	// Within the default 7-day delay of the 2026-12-15 confirmation: withheld.
	code, out, _ = runCLI("changelog", "--ledger", ledger, "--watch-dir", wdir, "--out", clOut, "--as-of", "2026-12-20T00:00:00Z")
	if code != 0 || !strings.Contains(out, "0 entries") || !strings.Contains(out, "1 within the publication delay") {
		t.Errorf("changelog delay: %d %q", code, out)
	}
	if code, _, _ := runCLI("changelog", "--ledger", ledger, "--watch-dir", filepath.Join(dir, "nowatch"), "--out", clOut); code != 1 {
		t.Errorf("changelog without a link log: code %d, want 1", code)
	}
	if code, _, _ := runCLI("changelog", "--ledger", ledger, "--watch-dir", wdir, "--as-of", "soon"); code != 1 {
		t.Errorf("changelog with a bad --as-of: code %d, want 1", code)
	}
	if code, _, _ := runCLI("changelog", "extra"); code != 2 {
		t.Errorf("changelog with an argument: code %d, want 2", code)
	}

	// A failing source: reported, exit 1, other sources unaffected.
	body += "    - {id: down, providers: [sim], kind: feed, url: \"" + srv.URL + "/down\"}\n"
	if err := os.WriteFile(sources, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, e := runCLI("watch", "poll", "--sources", sources, "--dir", wdir); code != 1 || !strings.Contains(out, "down                   FAILED  fetch: HTTP 502") || !strings.Contains(e, "1 source(s)") {
		t.Errorf("failing source: %d %q %q", code, out, e)
	}
	for _, args := range [][]string{{"watch"}, {"watch", "bogus"}, {"watch", "list", "extra"}, {"watch", "feed", "--ledger", ledger},
		{"watch", "feed", "--ledger", ledger, "--out", jsonFeed, "--format", "rdf"},
		{"watch", "feed", "--ledger", ledger, "--out", jsonFeed, "--format", "rss"}} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: code %d, want 2", args, code)
		}
	}
	for _, args := range [][]string{{"watch", "suggest", "--dir", wdir}, {"watch", "poll", "--sources", filepath.Join(dir, "nope.yaml")}} {
		if code, _, _ := runCLI(args...); code != 1 {
			t.Errorf("%v: code %d, want 1", args, code)
		}
	}
}

// `emctl schedule --watch-sources` polls the change watcher after jobs, at most every
// --watch-interval, and a failing source never stops test collection.
func TestScheduleRunsWatcher(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	recent := now.Add(-48 * time.Hour).Format(time.RFC3339)
	feed := `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><title>t</title><id>urn:t</id><updated>` + recent + `</updated>
<entry><id>urn:t:1</id><title>Pagination cursor format changed</title><updated>` + recent + `</updated></entry></feed>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/down" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(feed))
	}))
	defer srv.Close()
	dir := t.TempDir()
	sources := filepath.Join(dir, "sources.yaml")
	body := "apiVersion: evidencemesh.io/v1\nkind: WatchSources\nspec:\n  sources:\n" +
		"    - {id: sim-notes, providers: [sim], kind: feed, url: \"" + srv.URL + "/feed\"}\n" +
		"    - {id: down, providers: [sim], kind: feed, url: \"" + srv.URL + "/down\"}\n"
	if err := os.WriteFile(sources, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	store := filepath.Join(dir, "store")
	run := func(at time.Time) string {
		t.Helper()
		code, out, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", at.Format(time.RFC3339), "--watch-sources", sources)
		if code != 0 {
			t.Fatalf("schedule at %s: %d %s %s", at, code, out, e)
		}
		return out
	}
	out := run(now)
	if !strings.Contains(out, "watch    2 source(s): 1 new change(s), 1 drift candidate(s), 1 failed") || !strings.Contains(out, "watch    down FAILED") ||
		!strings.Contains(out, "verdict FAIL") {
		t.Fatalf("first tick: %s", out)
	}
	if out := run(now.Add(15 * time.Minute)); strings.Contains(out, "watch    2 source(s)") {
		t.Errorf("polled again within the interval: %s", out)
	}
	if out := run(now.Add(25 * time.Hour)); !strings.Contains(out, "watch    2 source(s): 0 new change(s)") {
		t.Errorf("not polled after the interval: %s", out)
	}
	if code, _, _ := runCLI("watch", "list", "--dir", filepath.Join(store, "watch")); code != 0 {
		t.Error("watch dir not readable")
	}
	if code, _, _ := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--watch-sources", filepath.Join(dir, "nope.yaml")); code != 1 {
		t.Error("missing sources file accepted")
	}
	if code, _, _ := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--watch-sources", sources, "--watch-interval", "0s"); code != 1 {
		t.Error("zero interval accepted")
	}
}
