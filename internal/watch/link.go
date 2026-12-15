package watch

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
)

// Link types (FR-WAT-04).
const (
	LinkDocumented   = "documented"   // the change entry documents the observed drift
	LinkUndocumented = "undocumented" // drift with no documented change (recorded against a placeholder entry)
	LinkCandidate    = "candidate"    // plausibly related, not established
)

// SuggestionRule names the only automatic suggestion rule.
const SuggestionRule = "rule:same-provider-within-window"

// Suggestion is a machine-made, unconfirmed pairing of a change entry and a drift event. It is
// never stored as a link: a person confirms it with RecordLink.
type Suggestion struct {
	ChangeID  string `json:"changeId"`
	Change    string `json:"change"` // title
	Stream    string `json:"stream"`
	Signature string `json:"signature"`
	Rule      string `json:"rule"`
	EventAt   string `json:"eventAt"`
	ChangeAt  string `json:"changeAt"`
	Basis     string `json:"basis"`
	Machine   bool   `json:"machineSuggestion"` // always true
}

// changeTime is when a change became known: its published date, else when we observed it.
func changeTime(c Change) (time.Time, bool) {
	for _, s := range []string{c.Published, c.ObservedAt} {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// providerOf is the provider part of a ledger stream ID (provider/evidenceType/fixture/recipe).
func providerOf(stream string) string {
	p, _, _ := strings.Cut(stream, "/")
	return p
}

// Suggest pairs drift events that moved to suspected or confirmed with change entries of the same
// provider dated within window before or after the event. Output is sorted for stable display.
func Suggest(changes []Change, events []drift.Event, window time.Duration) []Suggestion {
	var out []Suggestion
	for _, ev := range events {
		if ev.To != drift.Suspected && ev.To != drift.Confirmed {
			continue
		}
		et, err := time.Parse(time.RFC3339Nano, ev.At)
		if err != nil {
			continue
		}
		prov := providerOf(ev.Stream)
		for _, c := range changes {
			ct, ok := changeTime(c)
			if !ok || !contains(c.Providers, prov) {
				continue
			}
			d := et.Sub(ct)
			if d > window || d < -window {
				continue
			}
			out = append(out, Suggestion{ChangeID: c.ID, Change: c.Title, Stream: ev.Stream, Signature: ev.Signature, Rule: ev.Rule,
				EventAt: ev.At, ChangeAt: ct.UTC().Format(time.RFC3339), Machine: true,
				Basis: fmt.Sprintf("%s: provider %s, change %s the drift event by %s", SuggestionRule, prov, beforeAfter(d), absDur(d))})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Stream != b.Stream {
			return a.Stream < b.Stream
		}
		if a.Signature != b.Signature {
			return a.Signature < b.Signature
		}
		return a.ChangeID < b.ChangeID
	})
	return out
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func beforeAfter(d time.Duration) string {
	if d >= 0 {
		return "precedes"
	}
	return "follows"
}

func absDur(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	return d.Round(time.Minute).String()
}

// Link is a person's decision that a change entry relates to a drift issue.
type Link struct {
	ChangeID  string `json:"changeId"`
	Stream    string `json:"stream"`
	Signature string `json:"signature"`
	Type      string `json:"type"`
	Linker    string `json:"linker"`
	Rationale string `json:"rationale"`
	At        string `json:"at"`
	// FromSuggestion records that the link confirms a machine suggestion.
	FromSuggestion bool `json:"fromSuggestion"`
}

// LinkLogPath is the link log inside a watch directory.
func LinkLogPath(dir string) string { return filepath.Join(dir, "links.jsonl") }

// RecordLink validates and appends a link to the hash-chained link log. The change entry must
// exist; a linker name and a rationale are mandatory (no anonymous or unexplained links).
func RecordLink(dir string, l Link, changes []Change) error {
	switch {
	case l.Type != LinkDocumented && l.Type != LinkUndocumented && l.Type != LinkCandidate:
		return fmt.Errorf("watch: link type must be %s, %s or %s", LinkDocumented, LinkUndocumented, LinkCandidate)
	case strings.TrimSpace(l.Linker) == "":
		return errors.New("watch: a link needs the linker's name")
	case len(strings.TrimSpace(l.Rationale)) < 10:
		return errors.New("watch: a link needs a rationale (at least 10 characters)")
	case l.Stream == "" || l.Signature == "":
		return errors.New("watch: a link names a stream and a drift signature")
	}
	found := false
	for _, c := range changes {
		found = found || c.ID == l.ChangeID
	}
	if !found {
		return fmt.Errorf("watch: no change entry %s", l.ChangeID)
	}
	if _, err := time.Parse(time.RFC3339, l.At); err != nil {
		return errors.New("watch: link time must be RFC 3339")
	}
	log, err := LoadChain(LinkLogPath(dir))
	if err != nil {
		return err
	}
	if _, err := log.Append(l); err != nil {
		return err
	}
	return log.Save(LinkLogPath(dir))
}

// LoadLinks reads and verifies the link log.
func LoadLinks(dir string) ([]Link, error) {
	c, err := LoadChain(LinkLogPath(dir))
	if err != nil {
		return nil, err
	}
	var out []Link
	for _, r := range c.Records {
		var l Link
		if err := json.Unmarshal(r.Body, &l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

// ---- Drift feed (M6 "publish a feed"): Atom 1.0 ----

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

// FeedNote is the scope statement at the top of the drift feed's every entry.
const FeedNote = "Test results from EvidenceMesh known-answer testing of evidence collection."

// RenderDriftFeed renders the public drift feed: drift transitions to confirmed, flaky or resolved
// (suspected ones are not published until confirmed), and change entries flagged as drift
// candidates, with the links people recorded. It is deterministic: entries sorted by time then
// ID, feed updated = newest entry (or epoch when empty).
func RenderDriftFeed(name string, events []drift.Event, changes []Change, links []Link) ([]byte, error) {
	type item struct {
		at time.Time
		e  atomEntry
	}
	var items []item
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
		for _, l := range linksOf[ev.Stream+"\x00"+ev.Signature] {
			sum += fmt.Sprintf(" Linked (%s) to change %s by %s: %s", l.Type, l.ChangeID, l.Linker, l.Rationale)
		}
		id := changeID("drift", ev.Stream, ev.Signature, string(ev.To), ev.At)
		items = append(items, item{t, atomEntry{ID: "urn:evidencemesh:drift:" + id, Title: fmt.Sprintf("Drift %s: %s (%s)", ev.To, ev.Rule, providerOf(ev.Stream)),
			Updated: t.UTC().Format(time.RFC3339), Categories: []atomCategory{{"drift"}, {string(ev.To)}, {providerOf(ev.Stream)}}, Summary: sum}})
	}
	for _, c := range changes {
		if len(c.Candidate) == 0 {
			continue
		}
		t, ok := changeTime(c)
		if !ok {
			continue
		}
		e := atomEntry{ID: "urn:evidencemesh:change:" + c.ID, Title: "Provider change (drift candidate): " + c.Title, Updated: t.UTC().Format(time.RFC3339),
			Summary: FeedNote + " Flagged by: " + strings.Join(c.Candidate, "; ") + ". " + c.Summary}
		for _, p := range c.Providers {
			e.Categories = append(e.Categories, atomCategory{p})
		}
		e.Categories = append(e.Categories, atomCategory{"change"})
		if c.Link != "" {
			e.Link = &atomLink{Href: c.Link}
		}
		items = append(items, item{t, e})
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].at.Equal(items[j].at) {
			return items[i].at.After(items[j].at)
		}
		return items[i].e.ID < items[j].e.ID
	})
	f := atomOut{ID: "urn:evidencemesh:feed:" + name, Title: "EvidenceMesh drift feed: " + name, Author: atomPerson{"EvidenceMesh"},
		Updated: time.Unix(0, 0).UTC().Format(time.RFC3339)}
	if len(items) > 0 {
		f.Updated = items[0].e.Updated
	}
	for _, it := range items {
		f.Entries = append(f.Entries, it.e)
	}
	b, err := xml.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), append(b, '\n')...), nil
}
