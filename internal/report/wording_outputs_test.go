package report

import (
	"errors"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

// FR-EVD-12 on the outputs that leave the system besides the HTML and PDF: the weekly report's
// JSON and email text, and the public changelog's JSON. The real outputs pass; a forbidden term
// in EvidenceMesh's own text is refused.
func TestWordingGuardsOnJSONAndMail(t *testing.T) {
	isWording := func(name string, err error) {
		t.Helper()
		var we *wording.Error
		if !errors.As(err, &we) {
			t.Errorf("%s: not refused for wording: %v", name, err)
		}
	}

	w, err := BuildWeekly(weeklyLedger(t), "2026-W50", []WeeklyChangeInput{{ID: "c1", Source: "m365-roadmap",
		Providers: []string{"slack"}, Title: "Delta query paging change", Link: "https://example.test/certified-apps", Published: "2026-12-08T10:00:00Z",
		Candidate: []string{"paging"}}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Changes) != 1 || w.Changes[0].Link == "" {
		t.Fatalf("changes %+v", w.Changes)
	}
	if _, err := WeeklyJSON(w); err != nil {
		t.Errorf("weekly JSON: %v", err) // a URL is not prose, whatever words its path holds
	}
	if _, _, err := WeeklyMailText(w); err != nil {
		t.Errorf("weekly mail: %v", err)
	}
	bad := *w
	bad.Note = "Every stream is certified."
	_, err = WeeklyJSON(&bad)
	isWording("weekly JSON", err)
	_, _, err = WeeklyMailText(&bad)
	isWording("weekly mail", err)
	bad = *w
	bad.Week = "2026-W50 guaranteed"
	_, _, err = WeeklyMailText(&bad)
	isWording("weekly mail subject", err)

	c, _, err := BuildChangelog(changelogLedger(t), changelogChanges(), changelogLinks(), time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ChangelogJSON(c); err != nil {
		t.Errorf("changelog JSON: %v", err)
	}
	cb := *c
	cb.Note = "This changelog is court-approved."
	_, err = ChangelogJSON(&cb)
	isWording("changelog JSON", err)
}
