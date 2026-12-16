package watch

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
)

// ---- Drift feed (M6 "publish a feed", F-FEED-02): Atom 1.0 and JSON Feed 1.1 ----
//
// Both formats carry the same items, built once by driftFeedItems, so a reader of either feed
// sees the same entries with the same IDs, titles, times and text.

// FeedNote is the scope statement at the top of the drift feed's every entry.
const FeedNote = "Test results from EvidenceMesh known-answer testing of evidence collection."

// JSONFeedVersion is the JSON Feed version URL (https://www.jsonfeed.org/version/1.1/, accessed
// 2026-12-16).
const JSONFeedVersion = "https://jsonfeed.org/version/1.1"

// feedItem is one drift feed entry, independent of the output format.
type feedItem struct {
	at      time.Time
	ID      string
	Title   string
	Updated string // RFC 3339, UTC
	Link    string // only on change entries, from the change log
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
func driftFeedItems(events []drift.Event, changes []Change, links []Link) ([]feedItem, error) {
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
		items = append(items, feedItem{at: t, ID: "urn:evidencemesh:drift:" + id, Title: fmt.Sprintf("Drift %s: %s (%s)", ev.To, ev.Rule, providerOf(ev.Stream)),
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

// feedUpdated is the newest item's time, or the Unix epoch for an empty feed (never "now", so
// the output depends only on the inputs).
func feedUpdated(items []feedItem) string {
	if len(items) > 0 {
		return items[0].Updated
	}
	return time.Unix(0, 0).UTC().Format(time.RFC3339)
}

type atomOut struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	ID      string      `xml:"id"`
	Title   string      `xml:"title"`
	Updated string      `xml:"updated"`
	Author  atomPerson  `xml:"author"`
	Entries []atomEntry `xml:"entry"`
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
	Summary    string         `xml:"summary"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
}

type atomCategory struct {
	Term string `xml:"term,attr"`
}

// RenderDriftFeed renders the drift feed as Atom 1.0 (driftFeedItems says what is in it). It is
// deterministic: the same inputs give the same bytes.
func RenderDriftFeed(name string, events []drift.Event, changes []Change, links []Link) ([]byte, error) {
	items, err := driftFeedItems(events, changes, links)
	if err != nil {
		return nil, err
	}
	f := atomOut{ID: "urn:evidencemesh:feed:" + name, Title: "EvidenceMesh drift feed: " + name, Author: atomPerson{"EvidenceMesh"},
		Updated: feedUpdated(items)}
	for _, it := range items {
		e := atomEntry{ID: it.ID, Title: it.Title, Updated: it.Updated, Summary: it.Summary}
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

// RenderDriftJSONFeed renders the same items as RenderDriftFeed in JSON Feed 1.1 form. It is
// deterministic: struct field order is fixed and items are sorted.
func RenderDriftJSONFeed(name string, events []drift.Event, changes []Change, links []Link) ([]byte, error) {
	items, err := driftFeedItems(events, changes, links)
	if err != nil {
		return nil, err
	}
	f := JSONFeed{Version: JSONFeedVersion, Title: "EvidenceMesh drift feed: " + name,
		Description: FeedNote + " Drift that reached confirmed, flaky or resolved, and provider changes flagged as drift candidates.",
		Authors:     []JSONAuthor{{"EvidenceMesh"}}, Language: "en", Items: []JSONFeedItem{},
		Ext: JSONFeedExt{FeedID: "urn:evidencemesh:feed:" + name, Updated: feedUpdated(items)}}
	for _, it := range items {
		ji := JSONFeedItem{ID: it.ID, Title: it.Title, ContentText: it.Summary, DatePublished: it.Updated, Tags: it.Tags, Ext: it.Ext}
		// Only web links become the item URL; anything else stays out of a field readers open.
		if strings.HasPrefix(it.Link, "https://") || strings.HasPrefix(it.Link, "http://") {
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
