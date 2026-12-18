package watch

import (
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/feedspec"
)

// F-FEED-02 / FR-FEED-02: the JSON Feed and RSS drift feeds meet the required elements of JSON
// Feed 1.1 and RSS 2.0 (internal/feedspec cites the rules), for an empty feed, a feed with drift
// and change entries, with and without the site URLs, and with a change whose link is not a web
// URL.
func TestDriftFeedsMeetTheirSpecs(t *testing.T) {
	events, changes, links := wordingFeedInputs()
	odd := append([]Change{}, changes...)
	odd[0].Link = "urn:not-a-web-link"
	sites := map[string]FeedSite{
		"no site":   {},
		"home only": {Home: "https://em.example.test/"},
		"home+self": {Home: "https://em.example.test/", Self: "https://em.example.test/api/v1/feed.rss"},
		"app links": {Home: "https://em.example.test/", App: "https://em.example.test"},
	}
	inputs := map[string]struct {
		e []drift.Event
		c []Change
		l []Link
	}{
		"empty":         {},
		"drift+changes": {events, changes, links},
		"drift only":    {events, nil, nil},
		"odd link":      {events, odd, links},
	}
	for sname, site := range sites {
		for iname, in := range inputs {
			j, err := RenderDriftJSONFeed("test", site, in.e, in.c, in.l)
			if err != nil {
				t.Fatalf("%s/%s: %v", sname, iname, err)
			}
			if err := feedspec.CheckJSONFeed11(j); err != nil {
				t.Errorf("JSON Feed %s/%s:\n%v\n%s", sname, iname, err, j)
			}
			if site.Home == "" {
				continue // RSS requires the channel link: RenderDriftRSS refuses (tested in watch_test.go)
			}
			r, err := RenderDriftRSS("test", site, in.e, in.c, in.l)
			if err != nil {
				t.Fatalf("%s/%s: %v", sname, iname, err)
			}
			if err := feedspec.CheckRSS20(r); err != nil {
				t.Errorf("RSS %s/%s:\n%v\n%s", sname, iname, err, r)
			}
		}
	}
}

// FR-ALR-02 for the authenticated drift feed: with FeedSite.App, every drift item links to its
// issue page in the web app (the page an alert's deep link opens), in all three formats; change
// items keep their provider link; without App, drift items carry no link.
func TestDriftFeedAppLinks(t *testing.T) {
	events, changes, links := wordingFeedInputs()
	site := FeedSite{Home: "https://em.example.test/", App: "https://em.example.test/app"}
	items, err := driftFeedItems(events, changes, links, site.App)
	if err != nil {
		t.Fatal(err)
	}
	drifts := 0
	for _, it := range items {
		if it.Ext.Kind != "drift" {
			continue
		}
		drifts++
		want := AppIssueLink(site.App, it.Ext.Stream, it.Ext.Signature)
		if it.Link != want || !strings.HasPrefix(want, "https://em.example.test/app/drift/issue?stream=") {
			t.Errorf("drift item link %q, want %q", it.Link, want)
		}
		for _, f := range []func(string, FeedSite, []drift.Event, []Change, []Link) ([]byte, error){RenderDriftFeed, RenderDriftJSONFeed, RenderDriftRSS} {
			b, err := f("test", site, events, changes, links)
			if err != nil {
				t.Fatal(err)
			}
			esc := strings.ReplaceAll(want, "&", "&amp;")
			if !strings.Contains(string(b), want) && !strings.Contains(string(b), esc) && !strings.Contains(string(b), strings.ReplaceAll(want, "&", `\u0026`)) {
				t.Errorf("feed lacks the link %s:\n%s", want, b)
			}
		}
	}
	if drifts == 0 {
		t.Fatal("no drift items in the inputs")
	}
	plain, _ := driftFeedItems(events, changes, links, "")
	for _, it := range plain {
		if it.Ext.Kind == "drift" && it.Link != "" {
			t.Errorf("drift item has a link without App: %q", it.Link)
		}
	}
	if got := AppIssueLink("https://x.test", "m365/mail/a b", "R|c&d"); got != "https://x.test/drift/issue?stream=m365%2Fmail%2Fa%20b&signature=R%7Cc%26d" {
		t.Errorf("AppIssueLink = %s", got)
	}
	if _, err := RenderDriftJSONFeed("test", FeedSite{App: "javascript:alert(1)"}, events, nil, nil); err == nil {
		t.Error("a non-web App URL was accepted")
	}
}
