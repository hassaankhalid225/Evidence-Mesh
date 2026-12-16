package report

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

// Public feeds of the provider changelog (PRD F-FEED-02 / FR-FEED-02, the "public" feeds): the same
// entries as changelog.json, as JSON Feed 1.1 (https://www.jsonfeed.org/version/1.1/) and RSS 2.0
// (https://www.rssboard.org/rss-specification, version 2.0.11), both accessed 2026-12-16. They hold
// only what the public changelog already holds (FR-FEED-01 rules), so publishing them is the same
// founder decision as publishing the changelog (legal question #12). The drift feeds of emserver
// (internal/watch) are the authenticated feeds.
//
// The feeds do not depend on the as-of time, only on the entries: an item's date is its
// confirmation, the feed's last change the newest confirmation (the Unix epoch when empty).

// File names of the changelog feeds, next to changelog.html and changelog.json.
const (
	ChangelogJSONFeedFile = "changelog.feed.json"
	ChangelogRSSFile      = "changelog.rss"
	ChangelogHTMLFile     = "changelog.html"
)

const changelogFeedTitle = "EvidenceMesh provider changelog"

// CheckChangelogSiteURL accepts the URL of the directory the changelog files are published in: an
// absolute http(s) URL with a host, ending in "/", without credentials, query or fragment.
func CheckChangelogSiteURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("report: site URL: %w", err)
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		u.Opaque != "" || !strings.HasSuffix(u.Path, "/") {
		return fmt.Errorf("report: site URL %q must be an absolute http(s) URL of a directory (ending in /), without credentials, query or fragment", raw)
	}
	return nil
}

type changelogFeedItem struct {
	id, title, text, date, url string
	tags                       []string
}

// changelogFeedItems builds the items (newest first, as the changelog orders its entries). site
// is the published directory's URL or empty; with it, an item links to its entry on the page.
func changelogFeedItems(c *Changelog, site string) []changelogFeedItem {
	var out []changelogFeedItem
	for _, e := range c.Entries {
		var b strings.Builder
		fmt.Fprintf(&b, "%s %s, %s %s: %s Severity %s, error category %s, class %s.", ChangelogNote, e.Date, e.Provider, e.EvidenceType,
			e.Description, e.Severity, e.ErrorCategory, e.Class)
		switch {
		case len(e.Notices) > 0:
			for _, n := range e.Notices {
				fmt.Fprintf(&b, " Provider notice: \"%s\"", n.Title)
				if n.Link != "" {
					fmt.Fprintf(&b, " (%s)", n.Link)
				}
				b.WriteString(".")
			}
		default:
			b.WriteString(" No provider notice found (undocumented).")
		}
		if e.ResolvedAt != "" {
			fmt.Fprintf(&b, " Resolved %s.", e.ResolvedAt)
		}
		it := changelogFeedItem{id: e.ID, title: fmt.Sprintf("Drift detected: %s %s, %s", e.Provider, e.EvidenceType, e.Rule),
			text: b.String(), date: e.ConfirmedAt, tags: []string{e.Provider, e.EvidenceType, e.Severity, e.Attribution}}
		if site != "" {
			it.url = site + ChangelogHTMLFile + "#" + changelogAnchor(e.ID)
		}
		out = append(out, it)
	}
	return out
}

func changelogFeedUpdated(c *Changelog) string {
	if len(c.Entries) > 0 {
		return c.Entries[0].ConfirmedAt
	}
	return time.Unix(0, 0).UTC().Format(time.RFC3339)
}

// lintChangelogFeed applies the wording rules to the feed's own text (FR-EVD-12), like
// ChangelogJSON does for every string of the changelog.
func lintChangelogFeed(items []changelogFeedItem) error {
	texts := []string{changelogFeedTitle, ChangelogNote}
	for _, it := range items {
		texts = append(texts, it.title, it.text)
	}
	return wording.Check("report: changelog feed", wording.LintText(strings.Join(texts, "\n\n")))
}

type changelogJSONFeed struct {
	Version     string                  `json:"version"`
	Title       string                  `json:"title"`
	HomePageURL string                  `json:"home_page_url,omitempty"`
	FeedURL     string                  `json:"feed_url,omitempty"`
	Description string                  `json:"description"`
	Authors     []map[string]string     `json:"authors"`
	Language    string                  `json:"language"`
	Items       []changelogJSONFeedItem `json:"items"`
}

type changelogJSONFeedItem struct {
	ID            string   `json:"id"`
	URL           string   `json:"url,omitempty"`
	Title         string   `json:"title"`
	ContentText   string   `json:"content_text"`
	DatePublished string   `json:"date_published"`
	Tags          []string `json:"tags"`
}

// ChangelogJSONFeed renders the changelog's entries as JSON Feed 1.1. site, when not empty, is the
// URL of the directory the changelog files are published in (CheckChangelogSiteURL): it gives the
// feed's home_page_url (the changelog page), feed_url and each item's url. Deterministic.
func ChangelogJSONFeed(c *Changelog, site string) ([]byte, error) {
	if site != "" {
		if err := CheckChangelogSiteURL(site); err != nil {
			return nil, err
		}
	}
	items := changelogFeedItems(c, site)
	if err := lintChangelogFeed(items); err != nil {
		return nil, err
	}
	f := changelogJSONFeed{Version: "https://jsonfeed.org/version/1.1", Title: changelogFeedTitle, Description: ChangelogNote,
		Authors: []map[string]string{{"name": "EvidenceMesh"}}, Language: "en", Items: []changelogJSONFeedItem{}}
	if site != "" {
		f.HomePageURL, f.FeedURL = site+ChangelogHTMLFile, site+ChangelogJSONFeedFile
	}
	for _, it := range items {
		f.Items = append(f.Items, changelogJSONFeedItem{ID: it.id, URL: it.url, Title: it.title, ContentText: it.text, DatePublished: it.date, Tags: it.tags})
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

type changelogRSS struct {
	XMLName xml.Name            `xml:"rss"`
	Version string              `xml:"version,attr"`
	AtomNS  string              `xml:"xmlns:atom,attr"`
	Channel changelogRSSChannel `xml:"channel"`
}

type changelogRSSChannel struct {
	Title         string             `xml:"title"`
	Link          string             `xml:"link"`
	Description   string             `xml:"description"`
	Language      string             `xml:"language"`
	LastBuildDate string             `xml:"lastBuildDate"`
	Self          changelogRSSSelf   `xml:"atom:link"`
	Items         []changelogRSSItem `xml:"item"`
}

type changelogRSSSelf struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

type changelogRSSItem struct {
	Title       string           `xml:"title"`
	Link        string           `xml:"link"`
	Description string           `xml:"description"`
	GUID        changelogRSSGUID `xml:"guid"`
	PubDate     string           `xml:"pubDate"`
	Categories  []string         `xml:"category"`
}

type changelogRSSGUID struct {
	IsPermaLink string `xml:"isPermaLink,attr"`
	ID          string `xml:",chardata"`
}

// ChangelogRSS renders the changelog's entries as RSS 2.0. RSS requires the channel link, so the
// site URL (CheckChangelogSiteURL) is required; the channel links to the changelog page and names
// its own URL in atom:link rel="self" (RSS Best Practices Profile). Each item's guid is the entry
// ID (a URN, isPermaLink="false"). Deterministic.
func ChangelogRSS(c *Changelog, site string) ([]byte, error) {
	if site == "" {
		return nil, errors.New("report: the RSS feed needs the site URL (RSS requires the channel link)")
	}
	if err := CheckChangelogSiteURL(site); err != nil {
		return nil, err
	}
	items := changelogFeedItems(c, site)
	if err := lintChangelogFeed(items); err != nil {
		return nil, err
	}
	rfc822 := func(s string) (string, error) {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return "", fmt.Errorf("report: changelog time %q: %w", s, err)
		}
		return t.UTC().Format(time.RFC1123Z), nil
	}
	built, err := rfc822(changelogFeedUpdated(c))
	if err != nil {
		return nil, err
	}
	ch := changelogRSSChannel{Title: changelogFeedTitle, Link: site + ChangelogHTMLFile, Description: ChangelogNote, Language: "en",
		LastBuildDate: built, Self: changelogRSSSelf{Href: site + ChangelogRSSFile, Rel: "self", Type: "application/rss+xml"}}
	for _, it := range items {
		d, err := rfc822(it.date)
		if err != nil {
			return nil, err
		}
		ch.Items = append(ch.Items, changelogRSSItem{Title: it.title, Link: it.url, Description: it.text,
			GUID: changelogRSSGUID{IsPermaLink: "false", ID: it.id}, PubDate: d, Categories: it.tags})
	}
	b, err := xml.MarshalIndent(changelogRSS{Version: "2.0", AtomNS: "http://www.w3.org/2005/Atom", Channel: ch}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), append(b, '\n')...), nil
}
