package api

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// newWatchDir writes a change log with three entries (seq 0: feed item, 1: spec diff that is a
// drift candidate, 2: feed item that is a candidate). Tests record links themselves.
func newWatchDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	changes := []watch.Change{
		{ID: "000000000000000000000001", Source: "example-rss", Providers: []string{"sim"}, Kind: watch.ChangeFeedItem, Title: "Docs fix",
			Link: "https://example.test/1", Published: "2026-12-01T00:00:00Z", ObservedAt: "2026-12-01T09:00:00Z"},
		{ID: "000000000000000000000002", Source: "example-spec", Providers: []string{"sim"}, Kind: watch.ChangeSpecDiff, Title: "example-spec: 1 change(s)",
			Link: "https://example.test/spec", Revision: "2", PrevRevision: "1", SpecSHA256: strings.Repeat("a", 64), DiffCount: 1,
			Diffs:     []watch.Diff{{Path: "schemas.Msg.properties.kind.enum[NEW]", Op: watch.OpAdded, New: `"NEW"`}},
			Candidate: []string{"enum value added: schemas.Msg.properties.kind.enum[NEW]"}, ObservedAt: "2026-12-01T10:00:00Z"},
		{ID: "000000000000000000000003", Source: "example-rss", Providers: []string{"sim"}, Kind: watch.ChangeFeedItem, Title: "Paging endpoint deprecated",
			Published: "2026-12-01T11:00:00Z", Summary: "The endpoint is deprecated.", Candidate: []string{`mentions "deprecated"`}, ObservedAt: "2026-12-01T11:30:00Z"},
	}
	c := &watch.Chain{}
	for _, ch := range changes {
		if _, err := c.Append(ch); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Save(watch.ChangeLogPath(dir)); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestChangesEndpoint(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{WatchDir: newWatchDir(t)})
	all := decode[ChangesResponse](t, get(t, s, "/api/v1/changes"))
	if all.Log.Entries != 3 || len(all.Changes) != 3 || all.Changes[0].Seq != 2 || all.NextBefore != nil || all.Log.HeadHash == "" {
		t.Fatalf("all: %+v", all)
	}
	page := decode[ChangesResponse](t, get(t, s, "/api/v1/changes?limit=2"))
	if len(page.Changes) != 2 || page.NextBefore == nil || *page.NextBefore != 1 {
		t.Fatalf("page 1: %+v", page)
	}
	page = decode[ChangesResponse](t, get(t, s, "/api/v1/changes?limit=2&before=1"))
	if len(page.Changes) != 1 || page.Changes[0].Seq != 0 || page.NextBefore != nil || len(page.Changes[0].Candidate) != 0 {
		t.Fatalf("page 2: %+v", page)
	}
	cand := decode[ChangesResponse](t, get(t, s, "/api/v1/changes?candidates=true"))
	if len(cand.Changes) != 2 || cand.Changes[1].Diffs[0].Op != "added" {
		t.Fatalf("candidates: %+v", cand)
	}
	if src := decode[ChangesResponse](t, get(t, s, "/api/v1/changes?source=example-spec")); len(src.Changes) != 1 {
		t.Fatalf("source filter: %+v", src)
	}
	if big := decode[ChangesResponse](t, get(t, s, "/api/v1/changes?before=99")); len(big.Changes) != 3 {
		t.Errorf("before beyond the log: %+v", big)
	}
	// Without a watcher: 404 problem; the feed still works with drift events only.
	plain := newServer(t, ts.root, Options{})
	problem(t, get(t, plain, "/api/v1/changes"), http.StatusNotFound, ProblemNotFound)
	// A broken chain is a 503, not a partial list.
	dir := newWatchDir(t)
	if err := os.WriteFile(watch.ChangeLogPath(dir), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	problem(t, get(t, newServer(t, ts.root, Options{WatchDir: dir}), "/api/v1/changes"), http.StatusServiceUnavailable, ProblemWatchUnverified)
}

func TestFeedEndpoint(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{WatchDir: newWatchDir(t)})
	rec := get(t, s, "/api/v1/feed.atom")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != mediaAtom {
		t.Fatalf("%d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	var feed struct {
		ID      string `xml:"id"`
		Entries []struct {
			Title string `xml:"title"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &feed); err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, e := range feed.Entries {
		titles = append(titles, e.Title)
	}
	joined := strings.Join(titles, "\n")
	if feed.ID != "urn:evidencemesh:feed:default" || !strings.Contains(joined, "Provider change (drift candidate): Paging endpoint deprecated") ||
		strings.Contains(joined, "Docs fix") {
		t.Errorf("feed %s: %q", feed.ID, titles)
	}
	// Deterministic.
	if again := get(t, s, "/api/v1/feed.atom"); again.Body.String() != rec.Body.String() {
		t.Error("feed not deterministic")
	}
	// The store's drift events are in it (the standard store confirms a drift).
	if !strings.Contains(joined, "Drift confirmed") {
		t.Errorf("no drift events in %q", titles)
	}
}

func TestJSONFeedEndpoint(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{WatchDir: newWatchDir(t)})
	rec := get(t, s, "/api/v1/feed.json")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != mediaJSONFeed {
		t.Fatalf("%d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	var feed watch.JSONFeed
	if err := json.Unmarshal(rec.Body.Bytes(), &feed); err != nil {
		t.Fatal(err)
	}
	// The same entries as the Atom feed, in the same order.
	var atom struct {
		Entries []struct {
			ID    string `xml:"id"`
			Title string `xml:"title"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal(get(t, s, "/api/v1/feed.atom").Body.Bytes(), &atom); err != nil {
		t.Fatal(err)
	}
	if len(feed.Items) == 0 || len(feed.Items) != len(atom.Entries) || feed.Ext.FeedID != "urn:evidencemesh:feed:default" {
		t.Fatalf("json %d items, atom %d, ext %+v", len(feed.Items), len(atom.Entries), feed.Ext)
	}
	for i, it := range feed.Items {
		if it.ID != atom.Entries[i].ID || it.Title != atom.Entries[i].Title {
			t.Errorf("item %d: %q %q vs atom %q %q", i, it.ID, it.Title, atom.Entries[i].ID, atom.Entries[i].Title)
		}
	}
	if again := get(t, s, "/api/v1/feed.json"); again.Body.String() != rec.Body.String() {
		t.Error("json feed not deterministic")
	}
}
