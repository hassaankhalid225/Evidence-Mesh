package drift

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func gapAt(n int, from, to string, slots int, reason string) Observation {
	return GapObservation("sim/chat/sim-chat-core/list",
		time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(n)*time.Hour).Format(time.RFC3339),
		Gap{From: from, To: to, Slots: slots, Reason: reason})
}

// Gaps are recorded in the hash chain, survive a round trip, and change no drift state: the two
// runs around a gap still count as consecutive for confirmation.
func TestGapsAreRecordedAndChangeNoState(t *testing.T) {
	l, _ := NewLedger(DefaultPolicy)
	must := func(o Observation) Entry {
		t.Helper()
		e, err := l.Append(o)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	must(obs(1, a))
	g := must(gapAt(2, "2026-12-02T09:00:00Z", "2026-12-03T09:00:00Z", 2, GapMissed))
	if len(g.Events) != 0 {
		t.Fatalf("a gap produced drift events: %v", g.Events)
	}
	must(gapAt(3, "2026-12-04T09:00:00Z", "2026-12-04T09:00:00Z", 1, GapFailed))
	e := must(obs(4, a))
	if transitions(e.Events) != a+":suspected>confirmed" {
		t.Fatalf("events after gaps = %s", transitions(e.Events))
	}
	if l.Tracker.Runs["sim/chat/sim-chat-core/list"] != 2 {
		t.Fatalf("gaps counted as runs: %v", l.Tracker.Runs)
	}
	var buf bytes.Buffer
	if err := l.WriteJSONL(&buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"gap":{"from":"2026-12-02T09:00:00Z"`) {
		t.Fatalf("gap not serialised:\n%s", buf.String())
	}
	l2, err := ReadJSONL(bytes.NewReader(buf.Bytes()))
	if err != nil || len(l2.Entries) != 4 {
		t.Fatalf("round trip: %v", err)
	}
	// Removing a gap line breaks the chain.
	lines := strings.SplitAfter(buf.String(), "\n")
	if _, err := ReadJSONL(strings.NewReader(lines[0] + lines[2] + lines[3])); err == nil {
		t.Fatal("ledger with a removed gap accepted")
	}
	// Editing a gap breaks the hash.
	if _, err := ReadJSONL(strings.NewReader(strings.Replace(buf.String(), `"slots":2`, `"slots":1`, 1))); err == nil {
		t.Fatal("edited gap accepted")
	}
}

// Entries recorded before gaps existed hash exactly as before (the field is omitted).
func TestRunEntryHashUnchangedByGapField(t *testing.T) {
	l, _ := NewLedger(DefaultPolicy)
	e, err := l.Append(obs(1))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_ = l.WriteJSONL(&buf)
	if strings.Contains(buf.String(), `"gap"`) {
		t.Fatalf("run entry serialises a gap field: %s", buf.String())
	}
	if e.Hash == "" {
		t.Fatal("no hash")
	}
}

func TestInvalidGapsRefused(t *testing.T) {
	cases := map[string]Observation{
		"unknown reason":  gapAt(2, "2026-12-02T09:00:00Z", "2026-12-02T09:00:00Z", 1, "lost"),
		"to before from":  gapAt(2, "2026-12-03T09:00:00Z", "2026-12-02T09:00:00Z", 2, GapMissed),
		"zero slots":      gapAt(2, "2026-12-02T09:00:00Z", "2026-12-02T09:00:00Z", 0, GapMissed),
		"one slot, range": gapAt(2, "2026-12-02T09:00:00Z", "2026-12-03T09:00:00Z", 1, GapMissed),
		"bad time":        gapAt(2, "yesterday", "2026-12-02T09:00:00Z", 1, GapMissed),
		"carries a run": func() Observation {
			o := gapAt(2, "2026-12-02T09:00:00Z", "2026-12-02T09:00:00Z", 1, GapMissed)
			o.RunID = "run-x"
			return o
		}(),
		"carries a verdict": func() Observation {
			o := gapAt(2, "2026-12-02T09:00:00Z", "2026-12-02T09:00:00Z", 1, GapMissed)
			o.Verdict = "PASS"
			return o
		}(),
		"overlaps the previous gap":        gapAt(3, "2026-12-01T09:00:00Z", "2026-12-01T09:00:00Z", 1, GapSkipped),
		"contains the previous gap":        gapAt(3, "2026-11-30T09:00:00Z", "2026-12-02T09:00:00Z", 3, GapMissed),
		"recorded before the latest entry": gapAt(0, "2026-12-05T09:00:00Z", "2026-12-05T09:00:00Z", 1, GapMissed),
	}
	for name, o := range cases {
		t.Run(name, func(t *testing.T) {
			l, _ := NewLedger(DefaultPolicy)
			if _, err := l.Append(obs(1)); err != nil {
				t.Fatal(err)
			}
			if _, err := l.Append(gapAt(2, "2026-12-01T09:00:00Z", "2026-12-01T09:00:00Z", 1, GapMissed)); err != nil {
				t.Fatal(err)
			}
			if _, err := l.Append(o); err == nil {
				t.Fatal("invalid gap accepted")
			}
		})
	}
	l, _ := NewLedger(DefaultPolicy)
	o := obs(1)
	o.RunID = ""
	if _, err := l.Append(o); err == nil {
		t.Fatal("run without a run ID accepted")
	}
}

// A run can fail for good after the next slot was already skipped: its earlier "failed" gap must
// still be accepted, and Gaps lists both in ledger order.
func TestGapsMayArriveOutOfSlotOrder(t *testing.T) {
	l, _ := NewLedger(DefaultPolicy)
	for _, o := range []Observation{
		gapAt(1, "2026-12-01T10:00:00Z", "2026-12-01T10:00:00Z", 1, GapSkipped),
		gapAt(2, "2026-12-01T09:00:00Z", "2026-12-01T09:00:00Z", 1, GapFailed),
	} {
		if _, err := l.Append(o); err != nil {
			t.Fatal(err)
		}
	}
	got := l.Gaps("sim/chat/sim-chat-core/list")
	if len(got) != 2 || got[0].Reason != GapSkipped || got[1].Reason != GapFailed || len(l.Gaps("other")) != 0 {
		t.Errorf("gaps %+v", got)
	}
}
