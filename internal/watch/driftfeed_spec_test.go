package watch

import (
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
