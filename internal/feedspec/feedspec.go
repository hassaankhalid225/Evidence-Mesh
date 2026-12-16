// Package feedspec checks feed documents against the required elements of their specifications,
// offline (PRD F-FEED-02 / FR-FEED-02: "Feeds validate with standard validators"). It is used by
// tests of every feed EvidenceMesh writes. It is not a full validator: it checks the rules below,
// each taken from the specification text, and nothing else. The external validators (the W3C
// Feed Validation Service's code for Atom and RSS, the JSON Feed Validator for JSON Feed) run on
// the demo's feeds in CI: scripts/feedvalidate.sh, docs/architecture/CHANGE_WATCHER.md §6.1.
//
// JSON Feed 1.1, https://www.jsonfeed.org/version/1.1/ (accessed 2026-12-16):
//   - "version (required, string) is the URL of the version of the format the feed uses":
//     "https://jsonfeed.org/version/1.1";
//   - "title (required, string) is the name of the feed";
//   - "items is an array, and is required";
//   - item "id (required, string) is unique for that item for that feed over time";
//   - "content_html and content_text are each optional strings — but one or both must be present";
//   - date_published and date_modified are "in RFC 3339 format";
//   - an author object: "These are all optional — but if you provide an author object, then at
//     least one is required" (name, url, avatar);
//   - attachments: "url (required, string)", "mime_type (required, string)";
//   - hubs: "Each object has a type and url, both of which are required";
//   - extensions: "Names must start with an _ character followed by a letter";
//   - optional members, when present, have the type the specification gives them (string,
//     boolean, number, array).
//
// RSS 2.0, https://www.rssboard.org/rss-specification (version 2.0.11, accessed 2026-12-16):
//   - "At the top level, a RSS document is a <rss> element, with a mandatory attribute called
//     version"; "If it conforms to this specification, the version attribute must be 2.0";
//   - "Subordinate to the <rss> element is a single <channel> element";
//   - required channel elements: title, link ("The URL to the HTML website corresponding to the
//     channel"), description;
//   - item: "All elements of an item are optional, however at least one of title or description
//     must be present";
//   - "All date-times in RSS conform to the Date and Time Specification of RFC 822, with the
//     exception that the year may be expressed with two characters or four characters";
//   - guid: "isPermaLink is optional, its default value is true"; a permalink guid is a URL;
//   - enclosure: "It has three required attributes" (url, length, type); source: "It has one
//     required attribute, url";
//   - "A RSS feed may contain elements and attributes not described on this page, only if those
//     elements and attributes are defined in a namespace": a channel or item child that the
//     specification does not list must have a namespace.
package feedspec

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// JSONFeedVersion11 is the version URL a JSON Feed 1.1 document carries.
const JSONFeedVersion11 = "https://jsonfeed.org/version/1.1"

type kind int

const (
	kString kind = iota
	kBool
	kNumber
	kArray
	kObject
)

// JSON Feed 1.1 members and their types. "author" is the deprecated 1.0 member, still allowed.
var (
	jfTop = map[string]kind{"version": kString, "title": kString, "home_page_url": kString, "feed_url": kString,
		"description": kString, "user_comment": kString, "next_url": kString, "icon": kString, "favicon": kString,
		"authors": kArray, "author": kObject, "language": kString, "expired": kBool, "hubs": kArray, "items": kArray}
	jfItem = map[string]kind{"id": kString, "url": kString, "external_url": kString, "title": kString,
		"content_html": kString, "content_text": kString, "summary": kString, "image": kString, "banner_image": kString,
		"date_published": kString, "date_modified": kString, "authors": kArray, "author": kObject, "tags": kArray,
		"language": kString, "attachments": kArray}
	jfAuthor     = map[string]kind{"name": kString, "url": kString, "avatar": kString}
	jfAttachment = map[string]kind{"url": kString, "mime_type": kString, "title": kString, "size_in_bytes": kNumber,
		"duration_in_seconds": kNumber}
	jfHub = map[string]kind{"type": kString, "url": kString}
	// URL-valued members: when present they must be absolute URLs.
	jfURLs = map[string]bool{"home_page_url": true, "feed_url": true, "next_url": true, "icon": true, "favicon": true,
		"url": true, "external_url": true, "image": true, "banner_image": true, "avatar": true}
	extRE = regexp.MustCompile(`^_[A-Za-z]`)
)

func kindOf(v any) kind {
	switch v.(type) {
	case string:
		return kString
	case bool:
		return kBool
	case json.Number, float64:
		return kNumber
	case []any:
		return kArray
	case map[string]any:
		return kObject
	}
	return -1
}

// members checks an object's members: known members have their type, every other member is an
// extension whose name starts with "_" and a letter.
func members(where string, obj map[string]any, known map[string]kind, errs *[]error) {
	for k, v := range obj {
		want, ok := known[k]
		switch {
		case ok && kindOf(v) != want:
			*errs = append(*errs, fmt.Errorf("%s: %q has the wrong type", where, k))
		case ok && want == kString && jfURLs[k]:
			if u, err := url.Parse(v.(string)); err != nil || !u.IsAbs() || u.Host == "" {
				*errs = append(*errs, fmt.Errorf("%s: %q is not an absolute URL", where, k))
			}
		case !ok && !extRE.MatchString(k):
			*errs = append(*errs, fmt.Errorf("%s: %q is neither a JSON Feed 1.1 member nor an extension (\"_\" and a letter)", where, k))
		}
	}
}

func objects(where, key string, v any, errs *[]error) []map[string]any {
	arr, _ := v.([]any)
	var out []map[string]any
	for i, e := range arr {
		o, ok := e.(map[string]any)
		if !ok {
			*errs = append(*errs, fmt.Errorf("%s: %s[%d] is not an object", where, key, i))
			continue
		}
		out = append(out, o)
	}
	return out
}

func authors(where string, v any, errs *[]error) {
	for i, a := range objects(where, "authors", v, errs) {
		w := fmt.Sprintf("%s: authors[%d]", where, i)
		members(w, a, jfAuthor, errs)
		if a["name"] == nil && a["url"] == nil && a["avatar"] == nil {
			*errs = append(*errs, fmt.Errorf("%s: an author object needs at least one of name, url, avatar", w))
		}
	}
}

func rfc3339(where, key string, obj map[string]any, errs *[]error) {
	if s, ok := obj[key].(string); ok {
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			*errs = append(*errs, fmt.Errorf("%s: %s %q is not RFC 3339", where, key, s))
		}
	}
}

// CheckJSONFeed11 checks b against the JSON Feed 1.1 rules listed in the package comment. It
// returns every violation found, joined, or nil.
func CheckJSONFeed11(b []byte) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var top map[string]any
	if err := d.Decode(&top); err != nil {
		return fmt.Errorf("JSON Feed: not a JSON object: %w", err)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errors.New("JSON Feed: data after the top-level object")
	}
	var errs []error
	if top["version"] != JSONFeedVersion11 {
		errs = append(errs, fmt.Errorf("JSON Feed: version must be %q", JSONFeedVersion11))
	}
	if s, ok := top["title"].(string); !ok || strings.TrimSpace(s) == "" {
		errs = append(errs, errors.New("JSON Feed: title (string) is required"))
	}
	if _, ok := top["items"].([]any); !ok {
		errs = append(errs, errors.New("JSON Feed: items (array) is required"))
	}
	members("JSON Feed", top, jfTop, &errs)
	authors("JSON Feed", top["authors"], &errs)
	for i, h := range objects("JSON Feed", "hubs", top["hubs"], &errs) {
		w := fmt.Sprintf("JSON Feed: hubs[%d]", i)
		members(w, h, jfHub, &errs)
		if _, ok := h["type"].(string); !ok {
			errs = append(errs, fmt.Errorf("%s: type is required", w))
		}
		if _, ok := h["url"].(string); !ok {
			errs = append(errs, fmt.Errorf("%s: url is required", w))
		}
	}
	ids := map[string]bool{}
	for i, it := range objects("JSON Feed", "items", top["items"], &errs) {
		w := fmt.Sprintf("JSON Feed: items[%d]", i)
		members(w, it, jfItem, &errs)
		id, ok := it["id"].(string)
		switch {
		case !ok || id == "":
			errs = append(errs, fmt.Errorf("%s: id (string) is required", w))
		case ids[id]:
			errs = append(errs, fmt.Errorf("%s: id %q is not unique", w, id))
		}
		ids[id] = true
		if it["content_html"] == nil && it["content_text"] == nil {
			errs = append(errs, fmt.Errorf("%s: content_html or content_text must be present", w))
		}
		rfc3339(w, "date_published", it, &errs)
		rfc3339(w, "date_modified", it, &errs)
		if tags, ok := it["tags"].([]any); ok {
			for _, tg := range tags {
				if _, ok := tg.(string); !ok {
					errs = append(errs, fmt.Errorf("%s: tags must be strings", w))
				}
			}
		}
		authors(w, it["authors"], &errs)
		for k, a := range objects(w, "attachments", it["attachments"], &errs) {
			wa := fmt.Sprintf("%s: attachments[%d]", w, k)
			members(wa, a, jfAttachment, &errs)
			if _, ok := a["url"].(string); !ok {
				errs = append(errs, fmt.Errorf("%s: url is required", wa))
			}
			if _, ok := a["mime_type"].(string); !ok {
				errs = append(errs, fmt.Errorf("%s: mime_type is required", wa))
			}
		}
	}
	return errors.Join(errs...)
}

// xmlNode is a generic XML element.
type xmlNode struct {
	XMLName  xml.Name
	Attrs    []xml.Attr `xml:",any,attr"`
	Text     string     `xml:",chardata"`
	Children []xmlNode  `xml:",any"`
}

func (n xmlNode) attr(name string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Name.Space == "" && a.Name.Local == name {
			return a.Value, true
		}
	}
	return "", false
}

func (n xmlNode) children(local string) []xmlNode {
	var out []xmlNode
	for _, c := range n.Children {
		if c.XMLName.Space == "" && c.XMLName.Local == local {
			out = append(out, c)
		}
	}
	return out
}

var (
	rssChannelElems = set("title", "link", "description", "language", "copyright", "managingEditor", "webMaster",
		"pubDate", "lastBuildDate", "category", "generator", "docs", "cloud", "ttl", "image", "rating", "textInput",
		"skipHours", "skipDays", "item")
	rssItemElems = set("title", "link", "description", "author", "category", "comments", "enclosure", "guid", "pubDate", "source")
	// RFC 822 date-time (section 5) with a two- or four-digit year, optional day of week and
	// optional seconds; zones as numeric offsets or names (UT, GMT, EST, ...).
	rfc822Layouts = func() []string {
		var out []string
		for _, dow := range []string{"Mon, ", ""} {
			for _, year := range []string{"2006", "06"} {
				for _, tm := range []string{"15:04:05", "15:04"} {
					for _, zone := range []string{"-0700", "MST"} {
						out = append(out, dow+"02 Jan "+year+" "+tm+" "+zone, dow+"2 Jan "+year+" "+tm+" "+zone)
					}
				}
			}
		}
		return out
	}()
)

func set(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}

func rfc822(s string) bool {
	s = strings.TrimSpace(s)
	for _, l := range rfc822Layouts {
		if _, err := time.Parse(l, s); err == nil {
			return true
		}
	}
	return false
}

func absURL(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// CheckRSS20 checks b against the RSS 2.0 rules listed in the package comment. It returns every
// violation found, joined, or nil.
func CheckRSS20(b []byte) error {
	var root xmlNode
	if err := xml.Unmarshal(b, &root); err != nil {
		return fmt.Errorf("RSS: not well-formed XML: %w", err)
	}
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf("RSS: "+format, a...)) }
	if root.XMLName.Local != "rss" || root.XMLName.Space != "" {
		return fmt.Errorf("RSS: the top-level element is <%s>, not <rss>", root.XMLName.Local)
	}
	if v, ok := root.attr("version"); !ok || v != "2.0" {
		bad(`<rss> needs version="2.0"`)
	}
	chans := root.children("channel")
	if len(chans) != 1 {
		bad("<rss> must hold a single <channel>, found %d", len(chans))
		return errors.Join(errs...)
	}
	ch := chans[0]
	for _, req := range []string{"title", "link", "description"} {
		if els := ch.children(req); len(els) != 1 || strings.TrimSpace(els[0].Text) == "" {
			bad("channel needs exactly one non-empty <%s>", req)
		}
	}
	if l := ch.children("link"); len(l) == 1 && !absURL(l[0].Text) {
		bad("channel <link> %q is not the URL of a web site", l[0].Text)
	}
	unlisted := func(where string, n xmlNode, listed map[string]bool) {
		for _, c := range n.Children {
			switch {
			case c.XMLName.Space == "" && !listed[c.XMLName.Local]:
				bad("%s: <%s> is not an RSS 2.0 element and has no namespace", where, c.XMLName.Local)
			case c.XMLName.Space != "" && !strings.Contains(c.XMLName.Space, ":"):
				// encoding/xml leaves an undeclared prefix in place of the namespace name, and a
				// namespace name is a URI, so it has a scheme.
				bad("%s: <%s:%s> uses an undeclared namespace prefix", where, c.XMLName.Space, c.XMLName.Local)
			}
		}
	}
	dates := func(where string, n xmlNode, names ...string) {
		for _, name := range names {
			for _, d := range n.children(name) {
				if !rfc822(d.Text) {
					bad("%s: <%s> %q is not an RFC 822 date-time", where, name, d.Text)
				}
			}
		}
	}
	unlisted("channel", ch, rssChannelElems)
	dates("channel", ch, "pubDate", "lastBuildDate")
	for i, it := range ch.children("item") {
		w := fmt.Sprintf("item %d", i+1)
		unlisted(w, it, rssItemElems)
		dates(w, it, "pubDate")
		if len(it.children("title")) == 0 && len(it.children("description")) == 0 {
			bad("%s: needs a <title> or a <description>", w)
		}
		for _, g := range it.children("guid") {
			p, ok := g.attr("isPermaLink")
			if ok && p != "true" && p != "false" {
				bad("%s: guid isPermaLink must be true or false", w)
			}
			if (!ok || p == "true") && !absURL(g.Text) {
				bad("%s: guid %q is a permalink (isPermaLink defaults to true) but not a URL", w, g.Text)
			}
		}
		for _, l := range it.children("link") {
			if !absURL(l.Text) {
				bad("%s: <link> %q is not a URL", w, l.Text)
			}
		}
		for _, e := range it.children("enclosure") {
			for _, a := range []string{"url", "length", "type"} {
				if _, ok := e.attr(a); !ok {
					bad("%s: <enclosure> needs the %s attribute", w, a)
				}
			}
		}
		for _, s := range it.children("source") {
			if _, ok := s.attr("url"); !ok {
				bad("%s: <source> needs the url attribute", w)
			}
		}
	}
	return errors.Join(errs...)
}
