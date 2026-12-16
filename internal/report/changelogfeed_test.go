package report

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/feedspec"
)

const feedSite = "https://changelog.example.test/em/"

func feedChangelog(t *testing.T) *Changelog {
	t.Helper()
	c, _, err := BuildChangelog(changelogLedger(t), changelogChanges(), changelogLinks(), time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Entries) != 2 {
		t.Fatalf("want 2 entries, got %d", len(c.Entries))
	}
	return c
}

func goldenFile(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path) // #nosec G304 -- test data
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from the golden file (go test ./internal/report -update rewrites it):\n%s", name, got)
	}
}

// The public changelog feeds (F-FEED-02, public part): golden bytes, the JSON Feed 1.1 and RSS
// 2.0 rules (internal/feedspec), the same entries as the changelog, no dependence on the as-of time.
func TestChangelogFeeds(t *testing.T) {
	c := feedChangelog(t)
	j, err := ChangelogJSONFeed(c, feedSite)
	if err != nil {
		t.Fatal(err)
	}
	r, err := ChangelogRSS(c, feedSite)
	if err != nil {
		t.Fatal(err)
	}
	goldenFile(t, "changelog.feed.golden.json", j)
	goldenFile(t, "changelog.golden.rss", r)
	if err := feedspec.CheckJSONFeed11(j); err != nil {
		t.Errorf("JSON Feed: %v", err)
	}
	if err := feedspec.CheckRSS20(r); err != nil {
		t.Errorf("RSS: %v", err)
	}
	for _, e := range c.Entries {
		anchor := feedSite + "changelog.html#" + changelogAnchor(e.ID)
		for name, b := range map[string][]byte{"json": j, "rss": r} {
			if !bytes.Contains(b, []byte(e.ID)) || !bytes.Contains(b, []byte(anchor)) {
				t.Errorf("%s feed lacks entry %s or its link", name, e.ID)
			}
		}
	}
	// A later as-of time with the same entries gives the same feeds.
	later, _, err := BuildChangelog(changelogLedger(t), changelogChanges(), changelogLinks(), time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC), 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	j2, _ := ChangelogJSONFeed(later, feedSite)
	r2, _ := ChangelogRSS(later, feedSite)
	if !bytes.Equal(j, j2) || !bytes.Equal(r, r2) {
		t.Error("the feeds depend on the as-of time")
	}

	// Without a site URL: a JSON Feed without URLs, still valid; no RSS (channel link required).
	jn, err := ChangelogJSONFeed(c, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := feedspec.CheckJSONFeed11(jn); err != nil || bytes.Contains(jn, []byte("https://changelog.example.test")) {
		t.Errorf("JSON Feed without site: %v", err)
	}
	if _, err := ChangelogRSS(c, ""); err == nil {
		t.Error("RSS without a channel link accepted")
	}

	// An empty changelog gives valid, empty feeds dated at the epoch.
	empty, _, err := BuildChangelog(changelogLedger(t), nil, nil, time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), 0)
	if err != nil {
		t.Fatal(err)
	}
	je, _ := ChangelogJSONFeed(empty, feedSite)
	re, err := ChangelogRSS(empty, feedSite)
	if err != nil || feedspec.CheckJSONFeed11(je) != nil || feedspec.CheckRSS20(re) != nil ||
		!strings.Contains(string(je), `"items": []`) || !strings.Contains(string(re), "Thu, 01 Jan 1970 00:00:00 +0000") {
		t.Errorf("empty feeds: %v\n%s\n%s", err, je, re)
	}
}

func TestChangelogFeedRefusals(t *testing.T) {
	c := feedChangelog(t)
	for _, site := range []string{"https://e.example.test/no-slash", "ftp://e.example.test/", "/relative/", "https://e.example.test/?q=1",
		"https://user:pw@e.example.test/", "https://e.example.test/#f"} {
		if _, err := ChangelogJSONFeed(c, site); err == nil {
			t.Errorf("JSON Feed: site %q accepted", site)
		}
		if _, err := ChangelogRSS(c, site); err == nil {
			t.Errorf("RSS: site %q accepted", site)
		}
	}
	bad := *c
	bad.Entries = append([]ChangelogEntry{}, c.Entries...)
	bad.Entries[0].Description = "The collection is certified."
	if _, err := ChangelogJSONFeed(&bad, feedSite); err == nil {
		t.Error("forbidden wording accepted in the JSON Feed")
	}
	if _, err := ChangelogRSS(&bad, feedSite); err == nil {
		t.Error("forbidden wording accepted in the RSS feed")
	}
	bad.Entries[0].Description = c.Entries[0].Description
	bad.Entries[0].ConfirmedAt = "yesterday"
	if _, err := ChangelogRSS(&bad, feedSite); err == nil {
		t.Error("an unparsable confirmation time accepted")
	}
}
