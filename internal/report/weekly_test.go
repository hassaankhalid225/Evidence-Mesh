package report

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

func TestParseISOWeek(t *testing.T) {
	for in, want := range map[string]string{
		"2026-W50": "2026-12-07", "2026-W01": "2025-12-29", "2020-W53": "2020-12-28", "2027-W01": "2027-01-04",
	} {
		got, err := ParseISOWeek(in)
		if err != nil || got.Format(time.DateOnly) != want || ISOWeek(got) != in {
			t.Errorf("%s: %v %v, want %s", in, got, err, want)
		}
	}
	for _, bad := range []string{"2021-W53", "2026-W00", "2026-50", "26-W50", "2026-W5"} {
		if _, err := ParseISOWeek(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if got := LastCompleteWeek(time.Date(2026, 12, 15, 22, 0, 0, 0, time.UTC)); got != "2026-W50" {
		t.Errorf("last complete week = %s", got)
	}
}

// weeklyLedger covers every status for week 2026-W50 (2026-12-07 … 2026-12-14).
func weeklyLedger(t *testing.T) *drift.Ledger {
	t.Helper()
	l, err := drift.NewLedger(drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	run := func(stream, at string, v reconcile.Verdict, sigs ...string) {
		t.Helper()
		n++
		rules := map[string]string{}
		for _, s := range sigs {
			rules[s] = "COMP-004"
		}
		o := drift.Observation{Stream: stream, RunID: "run_" + strings.Repeat("0", 30) + string(rune('a'+n/10)) + string(rune('a'+n%10)), At: at,
			Verdict: v, ManifestSHA256: strings.Repeat("a", 64), Signatures: sigs, Rules: rules}
		if _, err := l.Append(o); err != nil {
			t.Fatal(err)
		}
	}
	const a, b, c, d, e = "sim/chat/a/x", "sim/mail/b/x", "m365/mail/c/x", "slack/chat/d/x", "gmail/mail/e/x"
	run(a, "2026-12-01T09:00:00Z", reconcile.Pass)
	run(c, "2026-12-01T09:00:00Z", reconcile.Pass)
	run(a, "2026-12-08T09:00:00Z", reconcile.Fail, "s1")
	run(a, "2026-12-08T09:15:00Z", reconcile.Fail, "s1")
	run(b, "2026-12-09T09:00:00Z", reconcile.Pass)
	run(b, "2026-12-13T09:00:00Z", reconcile.Fail, "s2")
	if _, err := l.Append(drift.GapObservation(c, "2026-12-10T09:00:00Z", drift.Gap{From: "2026-12-08T09:00:00Z", To: "2026-12-09T09:00:00Z", Slots: 2, Reason: drift.GapMissed})); err != nil {
		t.Fatal(err)
	}
	run(d, "2026-12-10T09:00:00Z", reconcile.Inconclusive)
	run(e, "2026-12-11T09:00:00Z", reconcile.Pass)
	run(b, "2026-12-15T09:00:00Z", reconcile.Fail, "s2") // after the week: must not count
	// Recorded after the week, but its first missed slot is in it: it belongs to the week.
	if _, err := l.Append(drift.GapObservation(c, "2026-12-15T09:30:00Z", drift.Gap{From: "2026-12-13T09:00:00Z", To: "2026-12-13T09:00:00Z", Slots: 1, Reason: drift.GapMissed})); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestBuildWeekly(t *testing.T) {
	l := weeklyLedger(t)
	changes := []WeeklyChangeInput{
		{ID: "c1", Source: "slack-changelog", Providers: []string{"slack"}, Title: "Cursor format changed", Published: "2026-12-09T00:00:00Z", Candidate: []string{`mentions "cursor"`}},
		{ID: "c2", Source: "box", Providers: []string{"box"}, Title: "Unrelated provider", Published: "2026-12-09T00:00:00Z", Candidate: []string{"x"}},
		{ID: "c3", Source: "slack-changelog", Providers: []string{"slack"}, Title: "Not a candidate", Published: "2026-12-09T00:00:00Z"},
		{ID: "c4", Source: "slack-changelog", Providers: []string{"slack"}, Title: "Last week", Published: "2026-12-06T23:59:59Z", Candidate: []string{"x"}},
		{ID: "c5", Source: "graph-metadata", Providers: []string{"m365"}, Title: "Spec diff", ObservedAt: "2026-12-12T00:00:00Z", Candidate: []string{"enum value added"}},
	}
	w, err := BuildWeekly(l, "2026-W50", changes, true)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"sim/chat/a/x": WeeklyDriftDetected, "sim/mail/b/x": WeeklyUnderConfirmation, "m365/mail/c/x": WeeklyNotTested,
		"slack/chat/d/x": WeeklyInconclusive, "gmail/mail/e/x": WeeklyPass}
	if len(w.Streams) != len(want) {
		t.Fatalf("streams %+v", w.Streams)
	}
	for _, s := range w.Streams {
		if s.Status != want[s.Stream] {
			t.Errorf("%s: %s, want %s", s.Stream, s.Status, want[s.Stream])
		}
	}
	byID := map[string]WeeklyStream{}
	for _, s := range w.Streams {
		byID[s.Stream] = s
	}
	if a := byID["sim/chat/a/x"]; a.Runs != 2 || len(a.Events) != 2 || a.Events[1].To != drift.Confirmed || a.OpenIssues[0].Status != "confirmed" {
		t.Errorf("a: %+v", a)
	}
	if b := byID["sim/mail/b/x"]; b.Runs != 2 || b.OpenIssues[0].Status != "suspected" || b.LastRun.At != "2026-12-13T09:00:00Z" {
		t.Errorf("b (the run after the week leaked in?): %+v", b)
	}
	if c := byID["m365/mail/c/x"]; c.GapSlots != 3 || len(c.Gaps) != 2 || c.LastRun != nil {
		t.Errorf("c: %+v", c)
	}
	if w.Summary != (WeeklySummary{Streams: 5, DriftDetected: 1, UnderConfirmation: 1, Pass: 1, Inconclusive: 1, NotTested: 1}) {
		t.Errorf("summary %+v", w.Summary)
	}
	if len(w.Changes) != 2 || w.Changes[0].ID != "c1" || w.Changes[1].ID != "c5" {
		t.Errorf("changes %+v", w.Changes)
	}
	if w.Ledger.Entries != 11 || w.Ledger.HeadHash != l.Entries[10].Hash {
		t.Errorf("ledger state %+v", w.Ledger)
	}

	// Deterministic output.
	j1, _ := WeeklyJSON(w)
	w2, _ := BuildWeekly(weeklyLedger(t), "2026-W50", changes, true)
	j2, _ := WeeklyJSON(w2)
	if !bytes.Equal(j1, j2) {
		t.Error("weekly JSON not deterministic")
	}
	html, err := RenderWeeklyHTML(w)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"Weekly Drift Report", "ISO week 2026-W50", "Drift detected", "Under confirmation", "Not tested", "Cursor format changed", "How the status is decided"} {
		if !bytes.Contains(html, []byte(s)) {
			t.Errorf("HTML lacks %q", s)
		}
	}

	// The next week: b is confirmed by the run of 12-15; everything else not tested.
	next, _ := BuildWeekly(l, "2026-W51", nil, false)
	for _, s := range next.Streams {
		wantNext := WeeklyNotTested
		if s.Stream == "sim/mail/b/x" {
			wantNext = WeeklyDriftDetected
		}
		if s.Status != wantNext {
			t.Errorf("W51 %s: %s", s.Stream, s.Status)
		}
	}
	if h, _ := RenderWeeklyHTML(next); !bytes.Contains(h, []byte("No change watcher log was supplied")) {
		t.Error("missing no-watcher note")
	}
	// A week before the ledger began lists no stream.
	if early, _ := BuildWeekly(l, "2026-W40", nil, false); len(early.Streams) != 0 {
		t.Errorf("W40 streams %+v", early.Streams)
	}
	if _, err := BuildWeekly(l, "2026-W60", nil, false); err == nil {
		t.Error("bad week accepted")
	}
	if _, err := BuildWeekly(nil, "2026-W50", nil, false); err == nil {
		t.Error("nil ledger accepted")
	}
}
