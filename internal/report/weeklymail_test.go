package report

import (
	"strings"
	"testing"
)

func TestWeeklyMailText(t *testing.T) {
	w := &Weekly{Week: "2026-W50", From: "2026-12-07T00:00:00Z", To: "2026-12-14T00:00:00Z", Note: WeeklyNote,
		Ledger:  WeeklyLedgerState{Entries: 12, HeadHash: "sha256:abc"},
		Summary: WeeklySummary{Streams: 3, DriftDetected: 1, Pass: 1, NotTested: 1},
		Streams: []WeeklyStream{
			{Stream: "m365/mail/a", Status: WeeklyDriftDetected, OpenIssues: []WeeklyIssue{{Signature: "s"}}},
			{Stream: "slack/b", Status: WeeklyPass},
			{Stream: "gws/c", Status: WeeklyNotTested, GapSlots: 7},
		},
		Watching: true, Changes: []WeeklyChange{{ID: "x"}}}
	subject, text, err := WeeklyMailText(w)
	if err != nil {
		t.Fatal(err)
	}
	if subject != "[EvidenceMesh] Weekly Drift Report 2026-W50: 1 drift detected, 0 under confirmation, 1 not tested" {
		t.Errorf("subject %q", subject)
	}
	for _, want := range []string{
		"ISO week 2026-W50 (2026-12-07 to 2026-12-13, UTC)", // the last day, not the exclusive end
		"3 stream(s): 1 drift detected, 0 under confirmation, 1 pass, 0 inconclusive, 1 not tested.",
		"1 provider change(s) flagged",
		"DRIFT DETECTED     m365/mail/a (1 open drift issue(s))",
		"NOT TESTED         gws/c (7 missed slot(s))",
		"12 entries, head hash sha256:abc",
		"Test results from repeated known-answer testing",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "slack/b") {
		t.Error("a passing stream is listed as needing attention")
	}
	for _, banned := range []string{"court", "admissib", "certif", "guarantee"} {
		if strings.Contains(strings.ToLower(subject+text), banned) {
			t.Errorf("wording rule: %q", banned)
		}
	}

	// Nothing to report, no watcher, empty ledger.
	w = &Weekly{Week: "2026-W51", From: "2026-12-14T00:00:00Z", To: "2026-12-21T00:00:00Z", Summary: WeeklySummary{Streams: 1, Pass: 1},
		Streams: []WeeklyStream{{Stream: "s", Status: WeeklyPass}}}
	if _, text, err = WeeklyMailText(w); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"No stream needs attention", "change watcher was not configured", "(empty ledger)"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if got := dateOnly("not a time", -1); got != "not a time" {
		t.Errorf("dateOnly fallback %q", got)
	}
}
