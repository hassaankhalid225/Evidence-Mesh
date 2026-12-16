package watch

import (
	"errors"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

const wStream = "m365/mail/m365-mail-core/graph"

func wordingFeedInputs() ([]drift.Event, []Change, []Link) {
	events := []drift.Event{
		{Stream: wStream, Signature: "COMP-001|x", Rule: "COMP-001", From: drift.Suspected, To: drift.Confirmed, RunID: "r2", At: "2026-12-15T09:10:00Z", ConfigChanged: []string{"rules"}},
		{Stream: wStream, Signature: "COMP-001|y", Rule: "COMP-001", From: drift.Confirmed, To: drift.Flaky, RunID: "r3", At: "2026-12-15T10:10:00Z"},
		{Stream: wStream, Signature: "COMP-001|z", Rule: "COMP-001", From: drift.Flaky, To: drift.Resolved, RunID: "r4", At: "2026-12-15T11:10:00Z"},
	}
	// Synthetic provider text that uses forbidden words: verbatim, so allowed.
	changes := []Change{{ID: "c1", Source: "m365-roadmap", Providers: []string{"m365"}, Kind: "feed",
		Title: "Export API is now certified and guaranteed", Summary: "Admins: the compliant export is validated.",
		Published: "2026-12-14T10:00:00Z", Candidate: []string{"deprecated"}, Link: "https://example.test/certified-export"}}
	links := []Link{{ChangeID: "c1", Stream: wStream, Signature: "COMP-001|x", Type: LinkDocumented, Linker: "Certified Analyst",
		Rationale: "The notice says the export is court-approved; same day as the drift.", At: "2026-12-15T12:00:00Z"}}
	return events, changes, links
}

type feedRenderer func(events []drift.Event, changes []Change, links []Link) ([]byte, error)

func feedRenderers() map[string]feedRenderer {
	site := FeedSite{Home: "https://em.example.test/", Self: "https://em.example.test/feed.xml"}
	return map[string]feedRenderer{
		"atom": func(e []drift.Event, c []Change, l []Link) ([]byte, error) {
			return RenderDriftFeed("test", FeedSite{}, e, c, l)
		},
		"json": func(e []drift.Event, c []Change, l []Link) ([]byte, error) {
			return RenderDriftJSONFeed("test", site, e, c, l)
		},
		"rss": func(e []drift.Event, c []Change, l []Link) ([]byte, error) {
			return RenderDriftRSS("test", site, e, c, l)
		},
	}
}

// The feeds' own wording passes; verbatim provider text and a person's rationale are published as
// they are, forbidden words included.
func TestDriftFeedWordingPasses(t *testing.T) {
	events, changes, links := wordingFeedInputs()
	for name, render := range feedRenderers() {
		b, err := render(events, changes, links)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, want := range []string{"now certified and guaranteed", "court-approved"} {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s: verbatim text %q missing", name, want)
			}
		}
	}
	if err := lintFeed("test", events, changes, links); err != nil {
		t.Error(err)
	}
}

// A forbidden term in EvidenceMesh's own feed text (titles, summaries, feed title) is refused by
// every format.
func TestDriftFeedWordingRefused(t *testing.T) {
	for name, mutate := range map[string]func(e []drift.Event, c []Change, l []Link) string{
		"event title": func(e []drift.Event, _ []Change, _ []Link) string { e[0].Rule = "validated-rule"; return "test" },
		"event summary": func(e []drift.Event, _ []Change, _ []Link) string {
			e[1].Signature = "a certified signature"
			return "test"
		},
		"config component": func(e []drift.Event, _ []Change, _ []Link) string {
			e[0].ConfigChanged = []string{"admissible"}
			return "test"
		},
		"candidate rule": func(_ []drift.Event, c []Change, _ []Link) string {
			c[0].Candidate = []string{"guaranteed"}
			return "test"
		},
	} {
		for format, render := range feedRenderers() {
			events, changes, links := wordingFeedInputs()
			mutate(events, changes, links)
			_, err := render(events, changes, links)
			var we *wording.Error
			if !errors.As(err, &we) {
				t.Errorf("%s (%s): not refused: %v", name, format, err)
			}
		}
	}
	events, changes, links := wordingFeedInputs()
	var we *wording.Error
	if _, err := RenderDriftFeed("court-approved", FeedSite{}, events, changes, links); !errors.As(err, &we) {
		t.Errorf("feed title: not refused: %v", err)
	}
}
