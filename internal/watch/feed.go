package watch

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"
)

// FeedItem is one entry of an RSS 2.0 or Atom 1.0 feed, normalised.
type FeedItem struct {
	Key        string   `json:"key"` // guid / id, else link, else title+date: stable across fetches
	Title      string   `json:"title"`
	Link       string   `json:"link,omitempty"`
	Published  string   `json:"published,omitempty"` // RFC 3339 UTC when the feed's date parses
	Summary    string   `json:"summary,omitempty"`   // plain text, at most maxSummary runes
	Categories []string `json:"categories,omitempty"`
}

const maxSummary = 1000

type rssDoc struct {
	XMLName xml.Name `xml:"rss"`
	Items   []struct {
		Title       string   `xml:"title"`
		Link        string   `xml:"link"`
		GUID        string   `xml:"guid"`
		PubDate     string   `xml:"pubDate"`
		Description string   `xml:"description"`
		Categories  []string `xml:"category"`
	} `xml:"channel>item"`
}

type atomDoc struct {
	XMLName xml.Name `xml:"http://www.w3.org/2005/Atom feed"`
	Entries []struct {
		ID    string `xml:"id"`
		Title string `xml:"title"`
		Links []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
		} `xml:"link"`
		Updated    string `xml:"updated"`
		Published  string `xml:"published"`
		Summary    string `xml:"summary"`
		Content    string `xml:"content"`
		Categories []struct {
			Term string `xml:"term,attr"`
		} `xml:"category"`
	} `xml:"entry"`
}

// ParseFeed parses RSS 2.0 or Atom 1.0 (detected from the root element). Items keep the feed's
// order. Entities are not expanded beyond XML's own, and DTDs are refused (no external entities).
func ParseFeed(b []byte) ([]FeedItem, error) {
	root, err := rootElement(b)
	if err != nil {
		return nil, err
	}
	var out []FeedItem
	switch {
	case root.Local == "rss":
		var d rssDoc
		if err := strictDecoder(b).Decode(&d); err != nil {
			return nil, fmt.Errorf("watch: RSS: %w", err)
		}
		for _, it := range d.Items {
			fi := FeedItem{Title: clean(it.Title), Link: strings.TrimSpace(it.Link), Published: feedTime(it.PubDate),
				Summary: summary(it.Description), Categories: cleanAll(it.Categories)}
			fi.Key = firstNonEmpty(strings.TrimSpace(it.GUID), fi.Link+"|"+fi.Title+"|"+strings.TrimSpace(it.PubDate))
			out = append(out, fi)
		}
	case root.Local == "feed" && root.Space == "http://www.w3.org/2005/Atom":
		var d atomDoc
		if err := strictDecoder(b).Decode(&d); err != nil {
			return nil, fmt.Errorf("watch: Atom: %w", err)
		}
		for _, e := range d.Entries {
			link := ""
			for _, l := range e.Links {
				if l.Rel == "" || l.Rel == "alternate" {
					link = strings.TrimSpace(l.Href)
					break
				}
			}
			var cats []string
			for _, c := range e.Categories {
				cats = append(cats, c.Term)
			}
			fi := FeedItem{Title: clean(e.Title), Link: link, Published: feedTime(firstNonEmpty(e.Published, e.Updated)),
				Summary: summary(firstNonEmpty(e.Summary, e.Content)), Categories: cleanAll(cats)}
			fi.Key = firstNonEmpty(strings.TrimSpace(e.ID), fi.Link, fi.Title+"|"+strings.TrimSpace(e.Updated))
			out = append(out, fi)
		}
	default:
		return nil, fmt.Errorf("watch: not an RSS or Atom feed (root element %q)", root.Local)
	}
	return out, nil
}

func strictDecoder(b []byte) *xml.Decoder {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = true
	return d
}

// rootElement returns the first element's name, refusing documents with a DTD.
func rootElement(b []byte) (xml.Name, error) {
	d := strictDecoder(b)
	for {
		tok, err := d.Token()
		if err != nil {
			return xml.Name{}, fmt.Errorf("watch: feed is not XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			if bytes.HasPrefix(bytes.TrimSpace(t), []byte("DOCTYPE")) {
				return xml.Name{}, errors.New("watch: feeds with a DTD are refused")
			}
		case xml.StartElement:
			return t.Name, nil
		}
	}
}

var tagRE = regexp.MustCompile(`<[^>]*>`)
var spaceRE = regexp.MustCompile(`\s+`)

// clean turns feed text (often HTML in CDATA) into one line of plain text.
func clean(s string) string {
	s = tagRE.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(spaceRE.ReplaceAllString(s, " "))
}

func cleanAll(ss []string) []string {
	var out []string
	for _, s := range ss {
		if c := clean(s); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func summary(s string) string {
	s = clean(s)
	if r := []rune(s); len(r) > maxSummary {
		s = string(r[:maxSummary]) + "…"
	}
	return s
}

// feedTime parses RFC 1123 (RSS) and RFC 3339 (Atom) dates; it returns "" when none parses.
func feedTime(s string) string {
	s = strings.TrimSpace(s)
	// "Z07:00" also accepts a bare "Z" zone, as the Microsoft Graph changelog writes it.
	for _, layout := range []string{time.RFC3339Nano, time.RFC1123Z, time.RFC1123, "Mon, 02 Jan 2006 15:04:05 Z07:00",
		"Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", "Mon, 2 Jan 2006 15:04:05 Z07:00", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return ""
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
