package watch

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

// ---- Drift feed (M6 "publish a feed", F-FEED-02): Atom 1.0, JSON Feed 1.1 and RSS 2.0 ----
//
// All formats carry the same items, built once by driftFeedItems, so a reader of any of the
// feeds sees the same entries with the same IDs, titles, times and text.

// FeedNote is the scope statement at the top of the drift feed's every entry.
const FeedNote = "Test results from EvidenceMesh known-answer testing of evidence collection."

// JSONFeedVersion is the JSON Feed version URL (https://www.jsonfeed.org/version/1.1/, accessed
// 2026-12-16).
const JSONFeedVersion = "https://jsonfeed.org/version/1.1"

// FeedSite holds the absolute URLs a feed may name: the web site it belongs to and the feed's
// own address. Both are optional for Atom and JSON Feed; RSS 2.0 requires the site (channel
// <link>). They come from configuration (emserver --public-url, emctl watch feed --link), never
// from a request.
type FeedSite struct {
	Home string // the web site, e.g. https://em.example.org/
	Self string // this feed's URL
	// App is the EvidenceMesh web app's base URL (no trailing slash). When set, every drift item
	// links to the issue's page in the web app (/drift/issue?stream=…&signature=…, FR-ALR-02's
	// page); without it drift items carry no link.
	App string
}

// AppIssueLink returns the web app URL of one drift issue's page under app (no trailing slash):
// the same page and query an alert's deep link opens (internal/alert LinkBase).
func AppIssueLink(app, stream, sig string) string {
	q := func(v string) string { return strings.ReplaceAll(url.QueryEscape(v), "+", "%20") }
	return app + "/drift/issue?stream=" + q(stream) + "&signature=" + q(sig)
}

// CheckFeedURL accepts an absolute http(s) URL with a host and no query or fragment.
func CheckFeedURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("watch: feed URL: %w", err)
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return fmt.Errorf("watch: feed URL %q must be an absolute http(s) URL without credentials, query or fragment", raw)
	}
	return nil
}

func (fs FeedSite) check() error {
	for _, u := range []string{fs.Home, fs.Self, fs.App} {
		if u != "" {
			if err := CheckFeedURL(u); err != nil {
				return err
			}
		}
	}
	return nil
}

// feedItem is one drift feed entry, independent of the output format.
type feedItem struct {
	at      time.Time
	ID      string
	Title   string
	Updated string // RFC 3339, UTC
	Link    string // change entries: from the change log; drift entries: the web app page (FeedSite.App)
	Tags    []string
	Summary string
	Ext     feedItemExt
}

// feedItemExt is the structured part of an item, published in the JSON feed's "_evidencemesh"
// extension so that a program need not parse the summary text.
type feedItemExt struct {
	Kind          string   `json:"kind"` // drift | change
	Stream        string   `json:"stream,omitempty"`
	Signature     string   `json:"signature,omitempty"`
	Rule          string   `json:"rule,omitempty"`
	State         string   `json:"state,omitempty"`
	RunID         string   `json:"runId,omitempty"`
	ConfigChanged []string `json:"configChanged,omitempty"`
	LinkedChanges []string `json:"linkedChanges,omitempty"`
	ChangeID      string   `json:"changeId,omitempty"`
	Providers     []string `json:"providers,omitempty"`
	Candidate     []string `json:"candidateBecause,omitempty"`
}

// driftFeedItems builds the feed entries: drift transitions to confirmed, flaky or resolved
// (suspected ones are not published until confirmed) with the links people recorded, and change
// entries flagged as drift candidates. Sorted newest first, then by ID, so output is stable.
func driftFeedItems(events []drift.Event, changes []Change, links []Link, app string) ([]feedItem, error) {
	var items []feedItem
	linksOf := map[string][]Link{}
	for _, l := range links {
		k := l.Stream + "\x00" + l.Signature
		linksOf[k] = append(linksOf[k], l)
	}
	for _, ev := range events {
		if ev.To != drift.Confirmed && ev.To != drift.Flaky && ev.To != drift.Resolved {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, ev.At)
		if err != nil {
			return nil, fmt.Errorf("watch: event time %q: %w", ev.At, err)
		}
		sum := fmt.Sprintf("%s %s: drift %s for %s in stream %s (run %s).", FeedNote, ev.Rule, ev.To, ev.Signature, ev.Stream, ev.RunID)
		if len(ev.ConfigChanged) > 0 {
			sum += " EvidenceMesh's own configuration changed between the runs: " + strings.Join(ev.ConfigChanged, ", ") + "."
		}
		ext := feedItemExt{Kind: "drift", Stream: ev.Stream, Signature: ev.Signature, Rule: ev.Rule, State: string(ev.To),
			RunID: ev.RunID, ConfigChanged: ev.ConfigChanged}
		for _, l := range linksOf[ev.Stream+"\x00"+ev.Signature] {
			sum += fmt.Sprintf(" Linked (%s) to change %s by %s: %s", l.Type, l.ChangeID, l.Linker, l.Rationale)
			ext.LinkedChanges = append(ext.LinkedChanges, l.ChangeID)
		}
		id := changeID("drift", ev.Stream, ev.Signature, string(ev.To), ev.At)
		var link string
		if app != "" {
			link = AppIssueLink(app, ev.Stream, ev.Signature)
		}
		items = append(items, feedItem{at: t, Link: link, ID: "urn:evidencemesh:drift:" + id, Title: fmt.Sprintf("Drift %s: %s (%s)", ev.To, ev.Rule, providerOf(ev.Stream)),
			Updated: t.UTC().Format(time.RFC3339), Tags: []string{"drift", string(ev.To), providerOf(ev.Stream)}, Summary: sum, Ext: ext})
	}
	for _, c := range changes {
		if len(c.Candidate) == 0 {
			continue
		}
		t, ok := changeTime(c)
		if !ok {
			continue
		}
		it := feedItem{at: t, ID: "urn:evidencemesh:change:" + c.ID, Title: "Provider change (drift candidate): " + c.Title, Updated: t.UTC().Format(time.RFC3339),
			Summary: FeedNote + " Flagged by: " + strings.Join(c.Candidate, "; ") + ". " + c.Summary, Link: c.Link,
			Ext: feedItemExt{Kind: "change", ChangeID: c.ID, Providers: c.Providers, Candidate: c.Candidate}}
		it.Tags = append(append(it.Tags, c.Providers...), "change")
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].at.Equal(items[j].at) {
			return items[i].at.After(items[j].at)
		}
		return items[i].ID < items[j].ID
	})
	return items, nil
}

// feedVerbatim replaces verbatim third-party text before the wording lint.
const feedVerbatim = "(verbatim)"

// lintFeed is the render-time wording guard of the drift feed (PRD FR-EVD-12: the forbidden-terms
// lint covers feed items). It builds the items again with the text that is not EvidenceMesh's own
// replaced by a placeholder, and lints every title and summary and the feed's own title and
// description. Not EvidenceMesh's own, and allowed as verbatim quotation by the wording rules: a
// change entry's title and summary (the provider's words, as published) and a link's rationale
// and linker (a named person's words). Every other text is EvidenceMesh-authored or an identifier.
func lintFeed(name string, events []drift.Event, changes []Change, links []Link) error {
	cs := make([]Change, len(changes))
	for i, c := range changes {
		c.Title, c.Summary = feedVerbatim, feedVerbatim
		cs[i] = c
	}
	ls := make([]Link, len(links))
	for i, l := range links {
		l.Rationale, l.Linker = feedVerbatim, feedVerbatim
		ls[i] = l
	}
	items, err := driftFeedItems(events, cs, ls, "")
	if err != nil {
		return err
	}
	texts := []string{feedTitle(name), feedDescription}
	for _, it := range items {
		texts = append(texts, it.Title, it.Summary)
	}
	return wording.Check("watch: drift feed", wording.LintText(strings.Join(texts, "\n\n")))
}

// feedTitle is the feed's title; feedDescription its description (JSON Feed, RSS).
func feedTitle(name string) string { return "EvidenceMesh drift feed: " + name }

const feedDescription = FeedNote + " Drift that reached confirmed, flaky or resolved, and provider changes flagged as drift candidates."

// feedUpdated is the newest item's time, or the Unix epoch for an empty feed (never "now", so
// the output depends only on the inputs).
func feedUpdated(items []feedItem) string {
	if len(items) > 0 {
		return items[0].Updated
	}
	return time.Unix(0, 0).UTC().Format(time.RFC3339)
}

// Atom 1.0 is RFC 4287 (https://www.rfc-editor.org/rfc/rfc4287, accessed 2026-12-16).
type atomOut struct {
	XMLName xml.Name       `xml:"http://www.w3.org/2005/Atom feed"`
	ID      string         `xml:"id"`
	Title   string         `xml:"title"`
	Updated string         `xml:"updated"`
	Links   []atomFeedLink `xml:"link"`
	Author  atomPerson     `xml:"author"`
	Entries []atomEntry    `xml:"entry"`
}

// atomFeedLink is a feed-level link: rel="self" (the feed's own URL; RFC 4287 4.1.1: "atom:feed
// elements SHOULD contain one atom:link element with a rel attribute value of 'self'") and
// rel="alternate" (the web site).
type atomFeedLink struct {
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
	Href string `xml:"href,attr"`
}

type atomPerson struct {
	Name string `xml:"name"`
}

type atomEntry struct {
	ID         string         `xml:"id"`
	Title      string         `xml:"title"`
	Updated    string         `xml:"updated"`
	Link       *atomLink      `xml:"link,omitempty"`
	Categories []atomCategory `xml:"category"`
	Content    atomContent    `xml:"content"`
}

// atomContent is the entry text as atom:content of type "text". RFC 4287 4.1.1.1: "atom:entry
// elements that contain no child atom:content element MUST contain at least one atom:link
// element with a rel attribute value of 'alternate'"; drift entries have no web page to link
// to, so every entry carries its text as content (the W3C Feed Validation Service reported the
// earlier atom:summary-only entries as "Missing content or alternate link").
type atomContent struct {
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
}

type atomCategory struct {
	Term string `xml:"term,attr"`
}

// RenderDriftFeed renders the drift feed as Atom 1.0 (driftFeedItems says what is in it).
// site.Self, when given, becomes the feed's link rel="self", and site.Home its link
// rel="alternate". It is deterministic: the same inputs give the same bytes. It refuses a feed
// whose own wording breaks the wording rules (lintFeed).
func RenderDriftFeed(name string, site FeedSite, events []drift.Event, changes []Change, links []Link) ([]byte, error) {
	if err := site.check(); err != nil {
		return nil, err
	}
	items, err := driftFeedItems(events, changes, links, site.App)
	if err != nil {
		return nil, err
	}
	if err := lintFeed(name, events, changes, links); err != nil {
		return nil, err
	}
	f := atomOut{ID: "urn:evidencemesh:feed:" + name, Title: feedTitle(name), Author: atomPerson{"EvidenceMesh"},
		Updated: feedUpdated(items)}
	if site.Self != "" {
		f.Links = append(f.Links, atomFeedLink{Rel: "self", Type: "application/atom+xml", Href: site.Self})
	}
	if site.Home != "" {
		f.Links = append(f.Links, atomFeedLink{Rel: "alternate", Type: "text/html", Href: site.Home})
	}
	for _, it := range items {
		e := atomEntry{ID: it.ID, Title: it.Title, Updated: it.Updated, Content: atomContent{Type: "text", Text: it.Summary}}
		for _, tag := range it.Tags {
			e.Categories = append(e.Categories, atomCategory{tag})
		}
		if it.Link != "" {
			e.Link = &atomLink{Href: it.Link}
		}
		f.Entries = append(f.Entries, e)
	}
	b, err := xml.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), append(b, '\n')...), nil
}

// JSONFeed is the drift feed in JSON Feed 1.1 form. Only the fields EvidenceMesh fills are
// declared; names follow the spec (https://www.jsonfeed.org/version/1.1/, accessed 2026-12-16).
type JSONFeed struct {
	Version     string         `json:"version"`
	Title       string         `json:"title"`
	HomePageURL string         `json:"home_page_url,omitempty"`
	FeedURL     string         `json:"feed_url,omitempty"`
	Description string         `json:"description"`
	Authors     []JSONAuthor   `json:"authors"`
	Language    string         `json:"language"`
	Items       []JSONFeedItem `json:"items"` // never null: an empty feed has "items": []
	// Ext is the feed-level "_evidencemesh" extension (spec: extension keys start with "_").
	Ext JSONFeedExt `json:"_evidencemesh"`
}

// JSONAuthor is a JSON Feed author object.
type JSONAuthor struct {
	Name string `json:"name"`
}

// JSONFeedExt identifies the feed the way the Atom feed's <id> does, and when it last changed.
type JSONFeedExt struct {
	FeedID  string `json:"feedId"`
	Updated string `json:"updated"`
}

// JSONFeedItem is one JSON Feed item. id is required and stable; content_text is the summary.
type JSONFeedItem struct {
	ID            string      `json:"id"`
	URL           string      `json:"url,omitempty"`
	Title         string      `json:"title"`
	ContentText   string      `json:"content_text"`
	DatePublished string      `json:"date_published"`
	Tags          []string    `json:"tags"`
	Ext           feedItemExt `json:"_evidencemesh"`
}

// RenderDriftJSONFeed renders the same items as RenderDriftFeed in JSON Feed 1.1 form, with
// home_page_url and feed_url when site gives them. It is deterministic: struct field order is
// fixed and items are sorted. It refuses a feed whose own wording breaks the wording rules
// (lintFeed).
func RenderDriftJSONFeed(name string, site FeedSite, events []drift.Event, changes []Change, links []Link) ([]byte, error) {
	if err := site.check(); err != nil {
		return nil, err
	}
	items, err := driftFeedItems(events, changes, links, site.App)
	if err != nil {
		return nil, err
	}
	if err := lintFeed(name, events, changes, links); err != nil {
		return nil, err
	}
	f := JSONFeed{Version: JSONFeedVersion, Title: feedTitle(name), HomePageURL: site.Home, FeedURL: site.Self,
		Description: feedDescription,
		Authors:     []JSONAuthor{{"EvidenceMesh"}}, Language: "en", Items: []JSONFeedItem{},
		Ext: JSONFeedExt{FeedID: "urn:evidencemesh:feed:" + name, Updated: feedUpdated(items)}}
	for _, it := range items {
		ji := JSONFeedItem{ID: it.ID, Title: it.Title, ContentText: it.Summary, DatePublished: it.Updated, Tags: it.Tags, Ext: it.Ext}
		// Only web links become the item URL; anything else stays out of a field readers open.
		if webLink(it.Link) {
			ji.URL = it.Link
		}
		f.Items = append(f.Items, ji)
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func webLink(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

// RSS 2.0 (https://www.rssboard.org/rss-specification, version 2.0.11, accessed 2026-12-16) with
// the self link the RSS Best Practices Profile recommends (https://www.rssboard.org/rss-profile).

type rssOut struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	AtomNS  string     `xml:"xmlns:atom,attr,omitempty"` // declared only when atom:link is written
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title         string     `xml:"title"`
	Link          string     `xml:"link"`
	Description   string     `xml:"description"`
	Language      string     `xml:"language"`
	LastBuildDate string     `xml:"lastBuildDate"`
	Self          *rssSelf   `xml:"atom:link,omitempty"` // the prefix is declared on <rss>
	Items         []rssEntry `xml:"item"`
}

// rssSelf is <atom:link rel="self">, written with the atom prefix as the W3C feed validator's
// documentation shows (https://validator.w3.org/feed/docs/warning/MissingAtomSelfLink.html).
type rssSelf struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

type rssEntry struct {
	Title       string   `xml:"title"`
	Link        string   `xml:"link,omitempty"`
	Description string   `xml:"description"`
	GUID        rssGUID  `xml:"guid"`
	PubDate     string   `xml:"pubDate"`
	Categories  []string `xml:"category"`
}

type rssGUID struct {
	IsPermaLink string `xml:"isPermaLink,attr"`
	ID          string `xml:",chardata"`
}

// rssDate is RFC 822 with a four-digit year and a numeric zone ("Sat, 07 Sep 2002 00:00:01
// +0000"), as the spec allows and the profile recommends.
func rssDate(rfc3339 string) (string, error) {
	t, err := time.Parse(time.RFC3339, rfc3339)
	if err != nil {
		return "", err
	}
	return t.UTC().Format(time.RFC1123Z), nil
}

// RenderDriftRSS renders the same items as RenderDriftFeed in RSS 2.0 form. RSS requires the
// channel <link>, so site.Home is required; site.Self, when given, becomes the atom:link
// rel="self". An item's guid is its stable ID (isPermaLink="false": a URN, not a URL). It is
// deterministic, and refuses a feed whose own wording breaks the wording rules (lintFeed).
func RenderDriftRSS(name string, site FeedSite, events []drift.Event, changes []Change, links []Link) ([]byte, error) {
	if site.Home == "" {
		return nil, errors.New("watch: an RSS feed needs the web site's URL (channel link)")
	}
	if err := site.check(); err != nil {
		return nil, err
	}
	items, err := driftFeedItems(events, changes, links, site.App)
	if err != nil {
		return nil, err
	}
	if err := lintFeed(name, events, changes, links); err != nil {
		return nil, err
	}
	built, err := rssDate(feedUpdated(items))
	if err != nil {
		return nil, err
	}
	ch := rssChannel{Title: feedTitle(name), Link: site.Home,
		Description: feedDescription,
		Language:    "en", LastBuildDate: built}
	if site.Self != "" {
		ch.Self = &rssSelf{Href: site.Self, Rel: "self", Type: mediaRSS}
	}
	for _, it := range items {
		d, err := rssDate(it.Updated)
		if err != nil {
			return nil, err
		}
		e := rssEntry{Title: it.Title, Description: it.Summary, GUID: rssGUID{IsPermaLink: "false", ID: it.ID}, PubDate: d, Categories: it.Tags}
		if webLink(it.Link) {
			e.Link = it.Link
		}
		ch.Items = append(ch.Items, e)
	}
	out := rssOut{Version: "2.0", Channel: ch}
	if ch.Self != nil {
		out.AtomNS = "http://www.w3.org/2005/Atom"
	}
	b, err := xml.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), append(b, '\n')...), nil
}

// mediaRSS is the media type named in the RSS profile's atom:link example. The RSS 2.0
// specification itself names no media type for feeds.
const mediaRSS = "application/rss+xml"

// MediaRSS is the Content-Type for RSS feeds served over HTTP (see mediaRSS).
const MediaRSS = mediaRSS
