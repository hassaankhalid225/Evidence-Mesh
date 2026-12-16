package feedspec

import (
	"strings"
	"testing"
)

const validJSONFeed = `{
  "version": "https://jsonfeed.org/version/1.1",
  "title": "Example",
  "home_page_url": "https://example.com/",
  "feed_url": "https://example.com/feed.json",
  "description": "d",
  "authors": [{"name": "A"}],
  "language": "en",
  "expired": false,
  "hubs": [{"type": "WebSub", "url": "https://hub.example.com/"}],
  "_ext": {"x": 1},
  "items": [
    {"id": "urn:x:1", "content_text": "t", "date_published": "2026-12-15T09:10:00Z", "tags": ["a"], "url": "https://example.com/1",
     "attachments": [{"url": "https://example.com/a.bin", "mime_type": "application/octet-stream", "size_in_bytes": 3}], "_x": true},
    {"id": "urn:x:2", "content_html": "<p>t</p>", "date_modified": "2026-12-15T09:10:00+05:00", "authors": [{"url": "https://example.com/u"}]}
  ]
}`

func TestJSONFeedValid(t *testing.T) {
	if err := CheckJSONFeed11([]byte(validJSONFeed)); err != nil {
		t.Fatal(err)
	}
	if err := CheckJSONFeed11([]byte(`{"version":"https://jsonfeed.org/version/1.1","title":"t","items":[]}`)); err != nil {
		t.Fatalf("minimal feed: %v", err)
	}
}

func TestJSONFeedInvalid(t *testing.T) {
	for name, c := range map[string][3]string{
		"version 1.0":          {`"version": "https://jsonfeed.org/version/1.1"`, `"version": "https://jsonfeed.org/version/1"`, "version must be"},
		"no version":           {`"version": "https://jsonfeed.org/version/1.1",`, ``, "version must be"},
		"no title":             {`"title": "Example",`, ``, "title (string) is required"},
		"empty title":          {`"title": "Example"`, `"title": " "`, "title (string) is required"},
		"items not array":      {`"items": [`, `"items": {}, "_old": [`, "items (array) is required"},
		"no item id":           {`{"id": "urn:x:1", `, `{`, "id (string) is required"},
		"numeric item id":      {`"id": "urn:x:1"`, `"id": 1`, "\"id\" has the wrong type"},
		"duplicate id":         {`"id": "urn:x:2"`, `"id": "urn:x:1"`, "is not unique"},
		"no content":           {`"content_html": "<p>t</p>", `, ``, "content_html or content_text"},
		"date not RFC 3339":    {`"date_published": "2026-12-15T09:10:00Z"`, `"date_published": "Tue, 15 Dec 2026 09:10:00 GMT"`, "is not RFC 3339"},
		"modified not 3339":    {`"date_modified": "2026-12-15T09:10:00+05:00"`, `"date_modified": "2026-12-15"`, "is not RFC 3339"},
		"empty author":         {`"authors": [{"name": "A"}]`, `"authors": [{}]`, "at least one of name"},
		"attachment no type":   {`, "mime_type": "application/octet-stream"`, ``, "mime_type is required"},
		"attachment no url":    {`"url": "https://example.com/a.bin", `, ``, "url is required"},
		"hub without url":      {`, "url": "https://hub.example.com/"`, ``, "url is required"},
		"unknown member":       {`"_ext": {"x": 1}`, `"ext": {"x": 1}`, "neither a JSON Feed 1.1 member"},
		"bad extension name":   {`"_ext": {"x": 1}`, `"_1ext": {"x": 1}`, "neither a JSON Feed 1.1 member"},
		"expired not boolean":  {`"expired": false`, `"expired": "no"`, "wrong type"},
		"relative feed_url":    {`"feed_url": "https://example.com/feed.json"`, `"feed_url": "/feed.json"`, "not an absolute URL"},
		"tags not strings":     {`"tags": ["a"]`, `"tags": [1]`, "tags must be strings"},
		"size not number":      {`"size_in_bytes": 3`, `"size_in_bytes": "3"`, "wrong type"},
		"trailing data":        {"\n  ]\n}", "\n  ]\n}{}", "data after"},
		"top level not object": {validJSONFeed, `[1]`, "not a JSON object"},
	} {
		doc := strings.Replace(validJSONFeed, c[0], c[1], 1)
		if doc == validJSONFeed {
			t.Fatalf("%s: mutation did not apply", name)
		}
		if err := CheckJSONFeed11([]byte(doc)); err == nil || !strings.Contains(err.Error(), c[2]) {
			t.Errorf("%s: want an error with %q, got %v", name, c[2], err)
		}
	}
}

const validRSS = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">
  <channel>
    <title>Example</title>
    <link>https://example.com/</link>
    <description>d</description>
    <language>en</language>
    <lastBuildDate>Tue, 15 Dec 2026 09:10:00 +0000</lastBuildDate>
    <atom:link href="https://example.com/feed.rss" rel="self" type="application/rss+xml"></atom:link>
    <item>
      <title>t</title>
      <link>https://example.com/1</link>
      <guid isPermaLink="false">urn:x:1</guid>
      <pubDate>Tue, 15 Dec 2026 09:10:00 GMT</pubDate>
      <category>a</category>
      <enclosure url="https://example.com/a.mp3" length="3" type="audio/mpeg"></enclosure>
      <source url="https://example.com/src.xml">Src</source>
    </item>
    <item>
      <description>only a description</description>
      <guid>https://example.com/2</guid>
      <pubDate>15 Dec 26 09:10 EST</pubDate>
    </item>
  </channel>
</rss>`

func TestRSSValid(t *testing.T) {
	if err := CheckRSS20([]byte(validRSS)); err != nil {
		t.Fatal(err)
	}
}

func TestRSSInvalid(t *testing.T) {
	for name, c := range map[string][3]string{
		"not rss":              {"rss", "feed", "not <rss>"},
		"version 0.91":         {`<rss version="2.0"`, `<rss version="0.91"`, "version=\"2.0\""},
		"no version":           {`<rss version="2.0"`, `<rss`, "version=\"2.0\""},
		"two channels":         {"  </channel>\n</rss>", "  </channel>\n  <channel><title>x</title><link>https://e.com/</link><description>d</description></channel>\n</rss>", "single <channel>"},
		"no title":             {"    <title>Example</title>\n", "", "non-empty <title>"},
		"no link":              {"    <link>https://example.com/</link>\n", "", "<link>"},
		"no description":       {"    <description>d</description>\n", "", "<description>"},
		"empty description":    {"<description>d</description>", "<description> </description>", "<description>"},
		"link not a URL":       {"<link>https://example.com/</link>", "<link>example</link>", "not the URL"},
		"bad lastBuildDate":    {"Tue, 15 Dec 2026 09:10:00 +0000", "2026-12-15T09:10:00Z", "RFC 822"},
		"bad item pubDate":     {"Tue, 15 Dec 2026 09:10:00 GMT", "15/12/2026", "RFC 822"},
		"item without both":    {"      <description>only a description</description>\n", "", "<title> or a <description>"},
		"permalink not URL":    {`<guid isPermaLink="false">urn:x:1</guid>`, `<guid>urn:x:1</guid>`, "is a permalink"},
		"bad isPermaLink":      {`isPermaLink="false"`, `isPermaLink="no"`, "true or false"},
		"enclosure no length":  {` length="3"`, ``, "length attribute"},
		"source without url":   {`<source url="https://example.com/src.xml">`, `<source>`, "url attribute"},
		"unlisted element":     {"<language>en</language>", "<language>en</language><updated>x</updated>", "not an RSS 2.0 element"},
		"unlisted item elem":   {"<category>a</category>", "<category>a</category><summary>s</summary>", "not an RSS 2.0 element"},
		"item link not a URL":  {"<link>https://example.com/1</link>", "<link>/1</link>", "is not a URL"},
		"not well-formed":      {"</rss>", "</rs>", "not well-formed"},
		"undeclared namespace": {`<atom:link href="https://example.com/feed.rss" rel="self" type="application/rss+xml"></atom:link>`, `<x:link href="https://example.com/feed.rss"></x:link>`, "undeclared namespace"},
	} {
		doc := strings.ReplaceAll(validRSS, c[0], c[1])
		if doc == validRSS {
			t.Fatalf("%s: mutation did not apply", name)
		}
		if err := CheckRSS20([]byte(doc)); err == nil || !strings.Contains(err.Error(), c[2]) {
			t.Errorf("%s: want an error with %q, got %v", name, c[2], err)
		}
	}
}
