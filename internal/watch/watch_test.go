package watch

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
)

var ctx = context.Background()

// Synthetic test documents (not copies of any provider's content).
const rss = `<?xml version="1.0"?>
<rss version="2.0"><channel><title>Example API changelog</title>
<item><title>Deprecated the &lt;b&gt;legacy&lt;/b&gt; export method</title><link>https://example.test/c/3</link><guid>c-3</guid>
<pubDate>Mon, 14 Dec 2026 10:00:00 +0000</pubDate><description><![CDATA[<p>The <b>export</b> method is deprecated &amp; will be removed.</p>]]></description><category>v1.0</category></item>
<item><title>Added a field</title><link>https://example.test/c/2</link><guid>c-2</guid><pubDate>Tue, 01 Dec 2026 10:00:00 GMT</pubDate><description>New field.</description></item>
<item><title>Old entry</title><link>https://example.test/c/1</link><pubDate>Fri, 01 Mar 2024 10:00:00 GMT</pubDate></item>
</channel></rss>`

const atom = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom"><title>Example release notes</title><id>urn:x</id><updated>2026-12-10T00:00:00Z</updated>
<entry><id>urn:x:2</id><title>Pagination added to list method</title><link rel="alternate" href="https://example.test/n/2"/>
<updated>2026-12-10T00:00:00Z</updated><summary type="html">&lt;p&gt;The list method now returns a cursor.&lt;/p&gt;</summary><category term="api"/></entry>
<entry><id>urn:x:1</id><title>Docs fix</title><link href="https://example.test/n/1"/><published>2026-12-05T00:00:00Z</published><content>Typo.</content></entry>
</feed>`

func TestParseFeedRSSAndAtom(t *testing.T) {
	items, err := ParseFeed([]byte(rss))
	if err != nil || len(items) != 3 {
		t.Fatalf("rss: %v %d", err, len(items))
	}
	if items[0].Key != "c-3" || items[0].Title != "Deprecated the legacy export method" || items[0].Published != "2026-12-14T10:00:00Z" ||
		items[0].Summary != "The export method is deprecated & will be removed." || items[0].Categories[0] != "v1.0" {
		t.Errorf("rss item %+v", items[0])
	}
	if items[2].Key != "https://example.test/c/1|Old entry|Fri, 01 Mar 2024 10:00:00 GMT" {
		t.Errorf("key without guid: %q", items[2].Key)
	}
	items, err = ParseFeed([]byte(atom))
	if err != nil || len(items) != 2 {
		t.Fatalf("atom: %v %d", err, len(items))
	}
	if items[0].Key != "urn:x:2" || items[0].Link != "https://example.test/n/2" || items[0].Summary != "The list method now returns a cursor." ||
		items[1].Published != "2026-12-05T00:00:00Z" || items[1].Summary != "Typo." {
		t.Errorf("atom items %+v", items)
	}
	for name, doc := range map[string]string{
		"dtd":       `<?xml version="1.0"?><!DOCTYPE rss [<!ENTITY x SYSTEM "file:///etc/passwd">]><rss><channel><item><title>&x;</title></item></channel></rss>`,
		"not xml":   `{"a":1}`,
		"html":      `<html><body/></html>`,
		"bad rss":   `<rss><channel><item><title>x</item></channel></rss>`,
		"bad atom":  `<feed xmlns="http://www.w3.org/2005/Atom"><entry><id>x</entry></feed>`,
		"empty doc": ``,
	} {
		if _, err := ParseFeed([]byte(doc)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	long := strings.Repeat("ab ", 600)
	if s := summary(long); len([]rune(s)) != maxSummary+1 {
		t.Errorf("summary not capped: %d", len([]rune(s)))
	}
	if feedTime("yesterday") != "" || feedTime("2026-12-01") != "2026-12-01T00:00:00Z" ||
		feedTime("Tue, 01 Dec 2026 08:43:54 Z") != "2026-12-01T08:43:54Z" { // Graph changelog style
		t.Error("feedTime")
	}
}

const specV1 = `{"kind":"discovery#restDescription","revision":"20261201","etag":"\"a\"",
 "resources":{"users":{"resources":{"messages":{"methods":{"list":{"parameters":{
   "maxResults":{"type":"integer","description":"Maximum number of messages to return. This field defaults to 100. The maximum allowed value for this field is 500."},
   "labelIds":{"type":"string","repeated":true}}}}}}}},
 "schemas":{"Message":{"properties":{"id":{"type":"string"},"labelIds":{"type":"array","items":{"type":"string"}},
   "state":{"type":"string","enum":["SENT","DRAFT"]}}}}}`

func TestSpecDiffDescriptionOnly(t *testing.T) {
	// FR-WAT-02 acceptance: only a description's page-size text changed -> a change with a diff,
	// flagged because the text states a limit.
	v2 := strings.Replace(specV1, "is 500.", "is 100.", 1)
	v2 = strings.Replace(v2, "20261201", "20261210", 1)
	old, rev1, err := Flatten([]byte(specV1))
	if err != nil || rev1 != "20261201" {
		t.Fatal(err, rev1)
	}
	cur, rev2, _ := Flatten([]byte(v2))
	d := DiffSpecs(old, cur)
	if len(d) != 1 || d[0].Op != OpChanged || !strings.HasSuffix(d[0].Path, "parameters.maxResults.description") || rev2 != "20261210" {
		t.Fatalf("diffs %+v", d)
	}
	if c := Candidates(d); len(c) != 1 || !strings.HasPrefix(c[0], "description text about a limit changed") {
		t.Errorf("candidates %v", c)
	}
}

func TestSpecCandidates(t *testing.T) {
	// FR-WAT-03: enum addition, paging introduced and ID format change are candidates even though
	// a provider may call them backward compatible.
	v2 := strings.Replace(specV1, `["SENT","DRAFT"]`, `["SENT","DRAFT","SCHEDULED"]`, 1)
	v2 = strings.Replace(v2, `"labelIds":{"type":"string","repeated":true}`, `"labelIds":{"type":"string","repeated":true},"pageToken":{"type":"string"}`, 1)
	v2 = strings.Replace(v2, `"id":{"type":"string"}`, `"id":{"type":"string","format":"uuid"}`, 1)
	v2 = strings.Replace(v2, `"labelIds":{"type":"array"`, `"labelIds":{"deprecated":true,"type":"array"`, 1)
	old, _, _ := Flatten([]byte(specV1))
	cur, _, err := Flatten([]byte(v2))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(Candidates(DiffSpecs(old, cur)), "\n")
	for _, want := range []string{"enum value added: schemas.Message.properties.state.enum[SCHEDULED]",
		"paging introduced or extended", "ID format changed: schemas.Message.properties.id.format", "deprecation"} {
		if !strings.Contains(got, want) {
			t.Errorf("candidates lack %q:\n%s", want, got)
		}
	}
	// Removing a value and other edits are diffs, not candidates.
	if c := Candidates([]Diff{{Path: "schemas.X.enum[A]", Op: OpRemoved}, {Path: "title", Op: OpChanged, Old: "a", New: "b"}}); len(c) != 0 {
		t.Errorf("non-candidates flagged: %v", c)
	}
	for _, bad := range []string{`[1]`, `nope`, `{"a":1} {"b":2}`} {
		if _, _, err := Flatten([]byte(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	f, _, _ := Flatten([]byte(`{"a.b":{},"c":[],"d":[{"x":1}]}`))
	if f[`a\.b`] != "{}" || f["c"] != "[]" || f["d[0].x"] != "1" {
		t.Errorf("flatten %v", f)
	}
}

// fakeFetcher serves documents by URL and counts conditional requests.
type fakeFetcher struct {
	docs        map[string]string
	fail        map[string]error
	etag        map[string]string
	conditional int
}

func (f *fakeFetcher) Fetch(_ context.Context, url string, prev Validators) ([]byte, Validators, bool, error) {
	if err := f.fail[url]; err != nil {
		return nil, prev, false, err
	}
	if prev.ETag != "" {
		f.conditional++
		if prev.ETag == f.etag[url] {
			return nil, prev, true, nil
		}
	}
	return []byte(f.docs[url]), Validators{ETag: f.etag[url]}, false, nil
}

func sources() []Source {
	return []Source{
		{ID: "example-rss", Providers: []string{"m365"}, Kind: KindFeed, URL: "https://example.test/rss"},
		{ID: "example-atom", Providers: []string{"gmail"}, Kind: KindFeed, URL: "https://example.test/atom"},
		{ID: "example-spec", Providers: []string{"gmail"}, Kind: KindJSONSpec, URL: "https://example.test/spec"},
	}
}

func TestPollBaselineThenChanges(t *testing.T) {
	dir := t.TempDir()
	f := &fakeFetcher{docs: map[string]string{"https://example.test/rss": rss, "https://example.test/atom": atom, "https://example.test/spec": specV1},
		etag: map[string]string{"https://example.test/rss": `"r1"`}}
	w := &Watcher{Dir: dir, Fetcher: f}
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	res, err := w.Poll(ctx, sources(), now)
	if err != nil {
		t.Fatal(err)
	}
	// First poll: feed items of the last 30 days are recorded (2 rss, 2 atom), older ones and the
	// spec become the baseline.
	if res[0].New != 2 || res[1].New != 2 || res[2].New != 0 || !res[0].Baseline || res[0].Candidates != 1 {
		t.Fatalf("first poll %+v", res)
	}
	changes, err := LoadChanges(dir)
	if err != nil || len(changes) != 4 || changes[0].Title != "Added a field" {
		t.Fatalf("changes %v %+v", err, changes)
	}
	// Second poll: the RSS answers 304, the atom feed gains one entry, the spec changes.
	f.docs["https://example.test/atom"] = strings.Replace(atom, "<entry>", `<entry><id>urn:x:3</id><title>Rate limits updated</title><updated>2026-12-14T00:00:00Z</updated></entry><entry>`, 1)
	f.docs["https://example.test/spec"] = strings.Replace(specV1, `["SENT","DRAFT"]`, `["SENT","DRAFT","SCHEDULED"]`, 1)
	res, err = w.Poll(ctx, sources(), now.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !res[0].NotModified || f.conditional != 1 || res[1].New != 1 || res[1].Candidates != 1 || res[2].New != 1 || res[2].Candidates != 1 {
		t.Fatalf("second poll %+v (conditional %d)", res, f.conditional)
	}
	changes, _ = LoadChanges(dir)
	last := changes[len(changes)-1]
	if last.Kind != ChangeSpecDiff || last.DiffCount != 1 || !strings.Contains(last.Candidate[0], "enum value added") || last.PrevRevision != "20261201" {
		t.Errorf("spec change %+v", last)
	}
	// Third poll, nothing new anywhere.
	res, _ = w.Poll(ctx, sources(), now.Add(48*time.Hour))
	for _, r := range res {
		if r.New != 0 || r.Err != "" {
			t.Errorf("idle poll %+v", r)
		}
	}
}

func TestPollFailureIsolatedAndRecorded(t *testing.T) {
	dir := t.TempDir()
	f := &fakeFetcher{docs: map[string]string{"https://example.test/atom": atom, "https://example.test/spec": "not json"},
		fail: map[string]error{"https://example.test/rss": errors.New("HTTP 503")}}
	w := &Watcher{Dir: dir, Fetcher: f}
	res, err := w.Poll(ctx, sources(), time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res[0].Err, "HTTP 503") || res[1].Err != "" || res[1].New != 2 || !strings.Contains(res[2].Err, "not JSON") {
		t.Fatalf("results %+v", res)
	}
	st, err := w.loadState("example-rss")
	if err != nil || !strings.Contains(st.LastError, "503") || st.LastOK != "" {
		t.Errorf("failure not recorded: %+v %v", st, err)
	}
}

// A crash after the change log was saved but before the source state: the next poll finds the
// same entries again and does not record them twice.
func TestPollDeduplicatesAfterCrash(t *testing.T) {
	dir := t.TempDir()
	f := &fakeFetcher{docs: map[string]string{"https://example.test/atom": atom}}
	w := &Watcher{Dir: dir, Fetcher: f}
	src := sources()[1:2]
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	if _, err := w.Poll(ctx, src, now); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "sources", "example-atom", "state.json")); err != nil {
		t.Fatal(err)
	}
	res, err := w.Poll(ctx, src, now)
	if err != nil || res[0].New != 0 {
		t.Fatalf("re-poll after lost state: %+v %v", res, err)
	}
	if c, _ := LoadChanges(dir); len(c) != 2 {
		t.Errorf("%d changes, want 2", len(c))
	}
}

func TestChainTamperDetected(t *testing.T) {
	dir := t.TempDir()
	w := &Watcher{Dir: dir, Fetcher: &fakeFetcher{docs: map[string]string{"https://example.test/atom": atom}}}
	if _, err := w.Poll(ctx, sources()[1:2], time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	p := ChangeLogPath(dir)
	b, _ := os.ReadFile(p)
	for name, edit := range map[string]string{
		"edited":  strings.Replace(string(b), "Docs fix", "Docs fux", 1),
		"removed": string(b)[strings.Index(string(b), "\n")+1:],
		"garbage": string(b) + "{\n",
	} {
		if err := os.WriteFile(p, []byte(edit), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadChanges(dir); err == nil {
			t.Errorf("%s change log accepted", name)
		}
		if _, err := w.Poll(ctx, sources()[1:2], time.Now()); err == nil {
			t.Errorf("%s: poll on a broken log", name)
		}
	}
}

func TestLoadSources(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "s.yaml")
		if err := os.WriteFile(p, []byte("apiVersion: evidencemesh.io/v1\nkind: WatchSources\nspec:\n  sources:\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ok := write("    - {id: a-b, providers: [m365], kind: feed, url: \"https://x.test/rss\", citation: M29}\n")
	if s, err := LoadSources(ok); err != nil || len(s) != 1 || s[0].Citation != "M29" {
		t.Fatalf("%v %v", s, err)
	}
	for name, body := range map[string]string{
		"http":         "    - {id: a, providers: [m365], kind: feed, url: \"http://x.test/rss\"}\n",
		"kind":         "    - {id: a, providers: [m365], kind: html, url: \"https://x.test/\"}\n",
		"dup":          "    - {id: a, providers: [m365], kind: feed, url: \"https://x.test/\"}\n    - {id: a, providers: [m365], kind: feed, url: \"https://x.test/\"}\n",
		"no provider":  "    - {id: a, kind: feed, url: \"https://x.test/\"}\n",
		"bad id":       "    - {id: A_B, providers: [m365], kind: feed, url: \"https://x.test/\"}\n",
		"user info":    "    - {id: a, providers: [m365], kind: feed, url: \"https://u:p@x.test/\"}\n",
		"unknown key":  "    - {id: a, providers: [m365], kind: feed, url: \"https://x.test/\", extra: 1}\n",
		"relative url": "    - {id: a, providers: [m365], kind: feed, url: \"/rss\"}\n",
	} {
		if _, err := LoadSources(write(body)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	p := filepath.Join(dir, "k.yaml")
	_ = os.WriteFile(p, []byte("apiVersion: v2\nkind: WatchSources\n"), 0o600)
	if _, err := LoadSources(p); err == nil {
		t.Error("wrong apiVersion accepted")
	}
	if _, err := LoadSources(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Error("missing file accepted")
	}
}

func TestHTTPFetcher(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "EvidenceMesh-watch/1" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/feed":
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			_, _ = w.Write([]byte(atom))
		case "/big":
			_, _ = w.Write([]byte(strings.Repeat("x", 2048)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	f := HTTPFetcher{Client: srv.Client(), MaxBytes: 1024}
	b, v, nm, err := f.Fetch(ctx, srv.URL+"/feed", Validators{})
	if err != nil || nm || v.ETag != `"v1"` || !strings.Contains(string(b), "Pagination") {
		t.Fatalf("fetch: %v %v %+v", err, nm, v)
	}
	if _, _, nm, err := f.Fetch(ctx, srv.URL+"/feed", v); err != nil || !nm {
		t.Errorf("conditional: %v %v", nm, err)
	}
	if _, _, _, err := f.Fetch(ctx, srv.URL+"/big", Validators{}); err == nil {
		t.Error("oversized document accepted")
	}
	if _, _, _, err := f.Fetch(ctx, srv.URL+"/missing", Validators{}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("404: %v", err)
	}
	if _, _, _, err := (HTTPFetcher{}).Fetch(ctx, "http://127.0.0.1:1/x", Validators{}); err == nil {
		t.Error("unreachable host")
	}
}

func TestSuggestLinksAndFeed(t *testing.T) {
	changes := []Change{
		{ID: "c1", Providers: []string{"m365"}, Title: "Deprecated export", Published: "2026-12-14T10:00:00Z", Candidate: []string{"mentions \"deprecated\""}, Link: "https://example.test/c/3", Summary: "s"},
		{ID: "c2", Providers: []string{"gmail"}, Title: "Gmail thing", Published: "2026-12-14T10:00:00Z"},
		{ID: "c3", Providers: []string{"m365"}, Title: "Too old", Published: "2026-10-01T00:00:00Z"},
		{ID: "c4", Providers: []string{"m365"}, Title: "Undated"},
	}
	events := []drift.Event{
		{Stream: "m365/mail/m365-mail-core/graph", Signature: "COMP-001|x", Rule: "COMP-001", From: drift.None, To: drift.Suspected, RunID: "r1", At: "2026-12-15T09:00:00Z"},
		{Stream: "m365/mail/m365-mail-core/graph", Signature: "COMP-001|x", Rule: "COMP-001", From: drift.Suspected, To: drift.Confirmed, RunID: "r2", At: "2026-12-15T09:10:00Z", ConfigChanged: []string{"rules"}},
		{Stream: "m365/mail/m365-mail-core/graph", Signature: "COMP-001|y", To: drift.Resolved, At: "2026-12-15T09:10:00Z"},
		{Stream: "m365/mail/m365-mail-core/graph", Signature: "bad", To: drift.Suspected, At: "nope"},
	}
	sug := Suggest(changes, events, 7*24*time.Hour)
	if len(sug) != 2 || sug[0].ChangeID != "c1" || !sug[0].Machine || !strings.Contains(sug[0].Basis, "precedes the drift event by 23h0m0s") {
		t.Fatalf("suggestions %+v", sug)
	}
	dir := t.TempDir()
	good := Link{ChangeID: "c1", Stream: events[1].Stream, Signature: "COMP-001|x", Type: LinkDocumented, Linker: "A. Analyst",
		Rationale: "Changelog says the export path was deprecated; the missing items are exports.", At: "2026-12-15T12:00:00Z", FromSuggestion: true}
	if err := RecordLink(dir, good, changes); err != nil {
		t.Fatal(err)
	}
	for name, l := range map[string]Link{
		"type":      func() Link { l := good; l.Type = "maybe"; return l }(),
		"linker":    func() Link { l := good; l.Linker = " "; return l }(),
		"rationale": func() Link { l := good; l.Rationale = "because"; return l }(),
		"change":    func() Link { l := good; l.ChangeID = "nope"; return l }(),
		"time":      func() Link { l := good; l.At = "today"; return l }(),
		"stream":    func() Link { l := good; l.Stream = ""; return l }(),
	} {
		if err := RecordLink(dir, l, changes); err == nil {
			t.Errorf("%s: bad link accepted", name)
		}
	}
	links, err := LoadLinks(dir)
	if err != nil || len(links) != 1 {
		t.Fatalf("links %v %v", links, err)
	}
	feed, err := RenderDriftFeed("test", FeedSite{}, events[:3], changes, links)
	if err != nil {
		t.Fatal(err)
	}
	items, err := ParseFeed(feed) // our own feed must parse as Atom
	if err != nil || len(items) != 3 {
		t.Fatalf("feed: %v %d\n%s", err, len(items), feed)
	}
	s := string(feed)
	for _, want := range []string{"Drift confirmed: COMP-001 (m365)", "Linked (documented) to change c1 by A. Analyst", "own configuration changed between the runs: rules",
		"Provider change (drift candidate): Deprecated export", `href="https://example.test/c/3"`, "<updated>2026-12-15T09:10:00Z</updated>"} {
		if !strings.Contains(s, want) {
			t.Errorf("feed lacks %q", want)
		}
	}
	if strings.Contains(s, "suspected for") {
		t.Error("suspected drift published")
	}
	// RFC 4287 4.1.1.1: an entry without atom:content needs an alternate link; every entry carries
	// its text as content. Without a site there are no feed-level links.
	if n, c := strings.Count(s, "<entry>"), strings.Count(s, `<content type="text">`); n != 3 || c != n || strings.Contains(s, "<summary>") ||
		strings.Contains(s, `rel="self"`) {
		t.Errorf("entries %d, text contents %d:\n%s", n, c, s)
	}
	withSite, err := RenderDriftFeed("test", FeedSite{Home: "https://em.example.test/", Self: "https://em.example.test/feed.atom"}, events[:3], changes, links)
	if err != nil || !strings.Contains(string(withSite), `<link rel="self" type="application/atom+xml" href="https://em.example.test/feed.atom"></link>`) ||
		!strings.Contains(string(withSite), `<link rel="alternate" type="text/html" href="https://em.example.test/"></link>`) {
		t.Errorf("Atom feed with site links: %v\n%s", err, withSite)
	}
	if _, err := RenderDriftFeed("test", FeedSite{Self: "ftp://x/"}, nil, nil, nil); err == nil {
		t.Error("Atom feed with a non-web self link accepted")
	}
	again, _ := RenderDriftFeed("test", FeedSite{}, events[:3], changes, links)
	if string(again) != s {
		t.Error("feed not deterministic")
	}
	if empty, _ := RenderDriftFeed("x", FeedSite{}, nil, nil, nil); !strings.Contains(string(empty), "1970-01-01T00:00:00Z") {
		t.Error("empty feed")
	}
	if _, err := RenderDriftFeed("x", FeedSite{}, events[3:], nil, nil); err != nil {
		t.Errorf("suspected events are skipped before parsing: %v", err)
	}
	if _, err := RenderDriftFeed("x", FeedSite{}, []drift.Event{{To: drift.Confirmed, At: "bad"}}, nil, nil); err == nil {
		t.Error("bad event time accepted")
	}

	// JSON Feed 1.1 (F-FEED-02): the same items as the Atom feed, in the same order.
	jf, err := RenderDriftJSONFeed("test", FeedSite{}, events[:3], changes, links)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(jf, &got); err != nil {
		t.Fatal(err)
	}
	if got["version"] != "https://jsonfeed.org/version/1.1" || got["title"] != "EvidenceMesh drift feed: test" {
		t.Errorf("feed header %v %v", got["version"], got["title"])
	}
	want, err := driftFeedItems(events[:3], changes, links, "")
	if err != nil || len(want) != len(items) {
		t.Fatalf("items %d (atom %d): %v", len(want), len(items), err)
	}
	var parsed JSONFeed
	if err := json.Unmarshal(jf, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Items) != len(want) || parsed.Ext.FeedID != "urn:evidencemesh:feed:test" || parsed.Ext.Updated != "2026-12-15T09:10:00Z" {
		t.Fatalf("json feed: %d items, ext %+v", len(parsed.Items), parsed.Ext)
	}
	for i, it := range parsed.Items {
		// Required by the spec: a string id, and content_html or content_text.
		if it.ID != want[i].ID || it.Title != want[i].Title || it.ContentText != want[i].Summary || it.DatePublished != want[i].Updated {
			t.Errorf("item %d: json %+v want %+v", i, it, want[i])
		}
		if _, err := time.Parse(time.RFC3339, it.DatePublished); err != nil {
			t.Errorf("item %d date: %v", i, err)
		}
		switch it.Ext.Kind {
		case "drift":
			if it.Ext.Stream == "" || it.Ext.Signature == "" || it.Ext.State == "" || it.URL != "" {
				t.Errorf("drift item ext %+v url %q", it.Ext, it.URL)
			}
		case "change":
			if it.Ext.ChangeID == "" || it.URL != "https://example.test/c/3" {
				t.Errorf("change item ext %+v url %q", it.Ext, it.URL)
			}
		default:
			t.Errorf("item %d kind %q", i, it.Ext.Kind)
		}
	}
	if !strings.Contains(string(jf), `"linkedChanges": [`) || strings.Contains(string(jf), "suspected for") {
		t.Errorf("json feed links or suspected:\n%s", jf)
	}
	if again, _ := RenderDriftJSONFeed("test", FeedSite{}, events[:3], changes, links); string(again) != string(jf) {
		t.Error("json feed not deterministic")
	}
	empty, err := RenderDriftJSONFeed("x", FeedSite{}, nil, nil, nil)
	if err != nil || !strings.Contains(string(empty), `"items": []`) || !strings.Contains(string(empty), "1970-01-01T00:00:00Z") {
		t.Errorf("empty json feed: %v\n%s", err, empty)
	}
	if _, err := RenderDriftJSONFeed("x", FeedSite{}, []drift.Event{{To: drift.Confirmed, At: "bad"}}, nil, nil); err == nil {
		t.Error("json feed: bad event time accepted")
	}
	// Site URLs appear in the JSON feed only when configured, and must be web URLs.
	site := FeedSite{Home: "https://em.example.test/", Self: "https://em.example.test/api/v1/feed.json"}
	if b, err := RenderDriftJSONFeed("test", site, nil, nil, nil); err != nil ||
		!strings.Contains(string(b), `"home_page_url": "https://em.example.test/"`) || !strings.Contains(string(b), `"feed_url": "https://em.example.test/api/v1/feed.json"`) {
		t.Errorf("json feed site: %v\n%s", err, b)
	}
	if strings.Contains(string(jf), "home_page_url") {
		t.Error("home_page_url without a configured site")
	}
	for _, bad := range []string{"ftp://x/", "/relative", "https://u:p@x/", "https://x/?q=1", "https://x/#f", "https://"} {
		if _, err := RenderDriftJSONFeed("x", FeedSite{Home: bad}, nil, nil, nil); err == nil {
			t.Errorf("site %q accepted", bad)
		}
	}

	// RSS 2.0: the same items again, guid = the stable ID (not a permalink), RFC 822 dates.
	site.Self = "https://em.example.test/api/v1/feed.rss"
	rss, err := RenderDriftRSS("test", site, events[:3], changes, links)
	if err != nil {
		t.Fatal(err)
	}
	var ro struct {
		Version string `xml:"version,attr"`
		Channel struct {
			Title         string `xml:"title"`
			Description   string `xml:"description"`
			LastBuildDate string `xml:"lastBuildDate"`
			Items         []struct {
				Title       string `xml:"title"`
				Link        string `xml:"link"`
				Description string `xml:"description"`
				PubDate     string `xml:"pubDate"`
				GUID        struct {
					IsPermaLink string `xml:"isPermaLink,attr"`
					ID          string `xml:",chardata"`
				} `xml:"guid"`
				Category []string `xml:"category"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(rss, &ro); err != nil {
		t.Fatalf("%v\n%s", err, rss)
	}
	c := ro.Channel
	// The channel <link> and the <atom:link rel="self"> are checked as text: encoding/xml cannot
	// decode two same-named elements of different namespaces into one struct reliably.
	if !strings.Contains(string(rss), "\n    <link>https://em.example.test/</link>\n") ||
		!strings.Contains(string(rss), `<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">`) ||
		!strings.Contains(string(rss), `<atom:link href="https://em.example.test/api/v1/feed.rss" rel="self" type="application/rss+xml"></atom:link>`) {
		t.Errorf("rss channel link or self link:\n%s", rss)
	}
	if ro.Version != "2.0" || c.Title != "EvidenceMesh drift feed: test" || c.Description == "" ||
		c.LastBuildDate != "Tue, 15 Dec 2026 09:10:00 +0000" || len(c.Items) != len(want) {
		t.Fatalf("rss channel: %+v\n%s", c, rss)
	}
	for i, it := range c.Items {
		d, err := time.Parse(time.RFC1123Z, it.PubDate)
		if err != nil || d.UTC().Format(time.RFC3339) != want[i].Updated || it.GUID.ID != want[i].ID || it.GUID.IsPermaLink != "false" ||
			it.Title != want[i].Title || it.Description != want[i].Summary || strings.Join(it.Category, ",") != strings.Join(want[i].Tags, ",") {
			t.Errorf("rss item %d: %+v want %+v (%v)", i, it, want[i], err)
		}
	}
	if !strings.Contains(string(rss), "<link>https://example.test/c/3</link>") {
		t.Errorf("rss change link missing:\n%s", rss)
	}
	if again, _ := RenderDriftRSS("test", site, events[:3], changes, links); string(again) != string(rss) {
		t.Error("rss not deterministic")
	}
	if _, err := RenderDriftRSS("x", FeedSite{}, nil, nil, nil); err == nil {
		t.Error("rss without a site link accepted")
	}
	if b, err := RenderDriftRSS("x", FeedSite{Home: "http://127.0.0.1:8080/"}, nil, nil, nil); err != nil ||
		!strings.Contains(string(b), "Thu, 01 Jan 1970 00:00:00 +0000") || strings.Contains(string(b), "atom") {
		t.Errorf("empty rss: %v\n%s", err, b)
	}
	if _, err := RenderDriftRSS("x", site, []drift.Event{{To: drift.Confirmed, At: "bad"}}, nil, nil); err == nil {
		t.Error("rss: bad event time accepted")
	}
	if b, _ := RenderDriftRSS("x", site, nil, []Change{{ID: "c9", Title: "t", Published: "2026-12-01T00:00:00Z", Candidate: []string{"k"}, Link: "javascript:alert(1)"}}, nil); strings.Contains(string(b), "javascript:") {
		t.Errorf("rss: non-web link published:\n%s", b)
	}

	// A change link that is not a web URL is not offered as the item URL.
	odd := []Change{{ID: "c9", Title: "t", Published: "2026-12-01T00:00:00Z", Candidate: []string{"k"}, Link: "javascript:alert(1)"}}
	if b, _ := RenderDriftJSONFeed("x", FeedSite{}, nil, odd, nil); strings.Contains(string(b), "javascript:") {
		t.Errorf("non-web link published as url:\n%s", b)
	}
}

// Two processes never poll one watch directory at once (ADR-0014): while another holds the
// directory's lock, Poll fails with ErrBusy and records nothing; afterwards it polls normally.
func TestPollRefusesBusyDirectory(t *testing.T) {
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
	dir := t.TempDir()
	f := &fakeFetcher{docs: map[string]string{"https://example.test/rss": rss, "https://example.test/atom": atom, "https://example.test/spec": specV1}}
	w := &Watcher{Dir: dir, Fetcher: f}
	held, err := filelock.Acquire(filepath.Join(dir, LockFile))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	if _, err := w.Poll(ctx, sources(), now); !errors.Is(err, ErrBusy) {
		t.Fatalf("poll of a busy directory: %v, want ErrBusy", err)
	}
	if changes, _ := LoadChanges(dir); len(changes) != 0 {
		t.Fatalf("a refused poll recorded %d changes", len(changes))
	}
	_ = held.Release()
	if res, err := w.Poll(ctx, sources(), now); err != nil || res[0].New != 2 {
		t.Fatalf("poll after release: %+v %v", res, err)
	}
}
