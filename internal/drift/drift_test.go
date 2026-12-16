package drift

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

func obs(n int, sigs ...string) Observation {
	o := Observation{Stream: "sim/chat/sim-chat-core/list", RunID: fmt.Sprintf("run-%02d", n),
		At:      time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Hour).Format(time.RFC3339),
		Verdict: reconcile.Pass, Rules: map[string]string{}}
	for _, s := range sigs {
		o.Signatures = append(o.Signatures, s)
		o.Rules[s] = strings.SplitN(s, "|", 2)[0]
		o.Verdict = reconcile.Fail
	}
	return o
}

func transitions(evs []Event) string {
	var p []string
	for _, e := range evs {
		p = append(p, fmt.Sprintf("%s:%s>%s", e.Signature, e.From, e.To))
	}
	return strings.Join(p, ",")
}

const a, b = "MEAN-002|c|k1||edited", "COMP-001|c|k2||"

func TestLifecycle(t *testing.T) {
	tr, _ := NewTracker(DefaultPolicy)
	steps := []struct {
		o    Observation
		want string
	}{
		{obs(1), ""},
		{obs(2, a), a + ":>suspected"},
		{obs(3, a), a + ":suspected>confirmed"},
		{obs(4, a, b), b + ":>suspected"},
		{obs(5, a), b + ":suspected>resolved"},
		{obs(6), a + ":confirmed>resolved"},
		{obs(7, a), a + ":resolved>suspected"},
	}
	for i, s := range steps {
		if got := transitions(tr.Observe(s.o)); got != s.want {
			t.Errorf("step %d: got %q want %q", i+1, got, s.want)
		}
	}
	if open := tr.Open(); len(open) != 1 || open[0].Signature != a || open[0].Status != Suspected {
		t.Errorf("open issues: %+v", open)
	}
}

func TestInconclusiveRunsChangeNothing(t *testing.T) {
	tr, _ := NewTracker(DefaultPolicy)
	tr.Observe(obs(1, a))
	inc := obs(2)
	inc.Verdict = reconcile.Inconclusive
	if ev := tr.Observe(inc); ev != nil {
		t.Errorf("inconclusive run produced events %v", ev)
	}
	if got := transitions(tr.Observe(obs(3, a))); got != a+":suspected>confirmed" {
		t.Errorf("got %q", got)
	}
}

// FR-DRF-03: a SEED_INCOMPLETE run neither advances nor resets confirmation counters, even when
// its findings differ from the stream's (here: the issue is absent, which would resolve it).
func TestSeedIncompleteRunsChangeNothing(t *testing.T) {
	tr, _ := NewTracker(DefaultPolicy)
	tr.Observe(obs(1, a))
	for _, sigs := range [][]string{nil, {a}, {a, b}} {
		si := obs(2, sigs...)
		si.Verdict = reconcile.SeedIncomplete
		if ev := tr.Observe(si); ev != nil {
			t.Errorf("SEED_INCOMPLETE run produced events %v", ev)
		}
	}
	if tr.Runs[obs(1).Stream] != 1 {
		t.Errorf("SEED_INCOMPLETE runs counted as conclusive: %d", tr.Runs[obs(1).Stream])
	}
	if got := transitions(tr.Observe(obs(3, a))); got != a+":suspected>confirmed" {
		t.Errorf("got %q", got)
	}
}

func TestObservationNamesSeedIncompleteItems(t *testing.T) {
	r := &reconcile.Result{Verdict: reconcile.SeedIncomplete, SeedCheck: &reconcile.SeedCheck{
		Missing:    []reconcile.SeedIssue{{Key: "m2"}, {Key: "m9"}},
		Mismatched: []reconcile.SeedIssue{{Key: "c1", Field: "kind"}, {Key: "m2", Field: "parent"}},
	}}
	o := ObservationFromResult("s", "run-x", "2026-12-01T09:00:00Z", "", r)
	if strings.Join(o.SeedIncomplete, ",") != "c1,m2,m9" {
		t.Errorf("seedIncomplete %v", o.SeedIncomplete)
	}
	r.Verdict = reconcile.Fail
	if o := ObservationFromResult("s", "run-x", "2026-12-01T09:00:00Z", "", r); o.SeedIncomplete != nil {
		t.Errorf("seedIncomplete on a FAIL run: %v", o.SeedIncomplete)
	}
	g := GapObservation("s", "2026-12-01T09:00:00Z", Gap{From: "2026-12-01T09:00:00Z", To: "2026-12-01T09:00:00Z", Slots: 1, Reason: GapMissed})
	g.SeedIncomplete = []string{"x"}
	if validGap(g) == nil {
		t.Error("a gap entry carrying seed data was accepted")
	}
}

func TestFlaky(t *testing.T) {
	tr, _ := NewTracker(DefaultPolicy)
	var last []Event
	for n := 1; n <= 4; n++ {
		if n%2 == 1 {
			last = tr.Observe(obs(n, a))
		} else {
			last = tr.Observe(obs(n))
		}
	}
	if got := transitions(last); got != a+":suspected>flaky" {
		t.Fatalf("got %q", got)
	}
	// Stays flaky while flips remain in the window, then settles once stable long enough.
	n := 5
	for ; n < 30; n++ {
		ev := tr.Observe(obs(n, a))
		if len(ev) > 0 {
			if got := transitions(ev); got != a+":flaky>confirmed" {
				t.Fatalf("run %d: got %q", n, got)
			}
			break
		}
	}
	if n == 30 {
		t.Fatal("flaky issue never settled")
	}
}

func TestExpectedAndTransportAreNotDrift(t *testing.T) {
	r := &reconcile.Result{Verdict: reconcile.Warn, Findings: []reconcile.Finding{
		{Rule: "TIME-002", Class: reconcile.Expected, Key: "k"},
		{Rule: "XPORT-001", Class: reconcile.Transport},
		{Rule: "STRUCT-001", Class: reconcile.Structure, Field: "$.x:string"},
		{Rule: "STRUCT-001", Class: reconcile.Structure, Field: "$.x:string"},
	}}
	o := ObservationFromResult("s", "r1", "2026-12-01T00:00:00Z", "h", r)
	if len(o.Signatures) != 1 || o.Rules[o.Signatures[0]] != "STRUCT-001" {
		t.Errorf("signatures %v", o.Signatures)
	}
}

func TestDeterministicAndPolicyValidation(t *testing.T) {
	run := func() string {
		l, _ := NewLedger(DefaultPolicy)
		for n, s := range [][]string{{a}, {a, b}, {b}, {}, {a}} {
			if _, err := l.Append(obs(n+1, s...)); err != nil {
				t.Fatal(err)
			}
		}
		var buf bytes.Buffer
		if err := l.WriteJSONL(&buf); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	first, second := run(), run()
	if first != second {
		t.Error("ledger output not deterministic")
	}
	for _, p := range []Policy{{0, 10, 3}, {2, 1, 3}, {2, 10, 10}, {2, 10, 1}} {
		if p.Validate() == nil {
			t.Errorf("policy %+v accepted", p)
		}
	}
}

func buildLedger(t *testing.T) *Ledger {
	t.Helper()
	l, _ := NewLedger(DefaultPolicy)
	for n, s := range [][]string{{}, {a}, {a}, {a, b}, {a}} {
		if _, err := l.Append(obs(n+1, s...)); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func TestLedgerRoundTripAndReplay(t *testing.T) {
	l := buildLedger(t)
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	if err := l.SaveFile(path); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFile(path, DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Tracker.Open(), l.Tracker.Open()) || len(got.Entries) != len(l.Entries) {
		t.Error("replayed ledger differs")
	}
	empty, err := LoadFile(filepath.Join(t.TempDir(), "missing.jsonl"), DefaultPolicy)
	if err != nil || len(empty.Entries) != 0 {
		t.Errorf("missing file: %v", err)
	}
}

func TestLedgerTamperDetected(t *testing.T) {
	l := buildLedger(t)
	var buf bytes.Buffer
	_ = l.WriteJSONL(&buf)
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	cases := map[string][]string{
		"entry removed": append(append([]string{}, lines[:2]...), lines[3:]...),
		"entries swapped": func() []string {
			c := append([]string{}, lines...)
			c[1], c[2] = c[2], c[1]
			return c
		}(),
		"finding erased": func() []string {
			c := append([]string{}, lines...)
			c[3] = strings.Replace(c[3], `"signatures":["`+b+`","`, `"signatures":["`, 1)
			c[3] = strings.Replace(c[3], `"signatures":["`+a+`","`+b+`"]`, `"signatures":["`+a+`"]`, 1)
			return c
		}(),
		"event rewritten": func() []string {
			c := append([]string{}, lines...)
			c[2] = strings.Replace(c[2], `"to":"confirmed"`, `"to":"suspected"`, 1)
			return c
		}(),
	}
	for name, ls := range cases {
		if strings.Join(ls, "\n") == strings.Join(lines, "\n") {
			t.Fatalf("%s: mutation did not change the ledger", name)
		}
		if _, err := ReadJSONL(strings.NewReader(strings.Join(ls, "\n"))); err == nil {
			t.Errorf("%s: not detected", name)
		}
	}
}

func TestNoBackfill(t *testing.T) {
	l, _ := NewLedger(DefaultPolicy)
	if _, err := l.Append(obs(5)); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(obs(3)); !errors.Is(err, ErrOutOfOrder) {
		t.Errorf("older observation accepted: %v", err)
	}
	if _, err := l.Append(obs(5)); err == nil {
		t.Error("duplicate run accepted")
	}
	other := obs(1)
	other.Stream = "another"
	if _, err := l.Append(other); err != nil {
		t.Errorf("other streams are independent: %v", err)
	}
}

// PRD FR-EVD-04 / FR-DRF-06: a changed build digest or dependency list is our change and is named
// on the drift event; a changed TSA identity alone is not (it cannot change what a run collects),
// so the event reads as provider-side. Components first recorded by a newer build (absent before)
// count as changed.
func TestDriftAttributionBuildDependenciesTSA(t *testing.T) {
	base := map[string]string{"recipe": "r1", "collector": "c1", "build": "b1", "dependencies": "d1", "tsa": "t1"}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for x, y := range base {
			m[x] = y
		}
		if v == "" {
			delete(m, k)
		} else {
			m[k] = v
		}
		return m
	}
	cases := []struct {
		name string
		prev map[string]string
		cur  map[string]string
		want []string
	}{
		{"build digest changed", base, with("build", "b2"), []string{"build"}},
		{"dependency versions changed", base, with("dependencies", "d2"), []string{"dependencies"}},
		{"TSA certificate changed", base, with("tsa", "t2"), nil},
		{"TSA and build changed", with("tsa", "t2"), with("build", "b2"), []string{"build"}},
		{"build first recorded", with("build", ""), base, []string{"build"}},
		{"TSA first recorded", with("tsa", ""), base, nil},
		{"nothing changed", base, base, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr, _ := NewTracker(DefaultPolicy)
			o1 := obs(1)
			o1.Config = c.prev
			tr.Observe(o1)
			o2 := obs(2, a)
			o2.Config = c.cur
			ev := tr.Observe(o2)
			if len(ev) != 1 || !reflect.DeepEqual(ev[0].ConfigChanged, c.want) {
				t.Fatalf("events %+v, want configChanged %v", ev, c.want)
			}
		})
	}
}

func TestDriftAttributedToOurConfigChange(t *testing.T) {
	tr, _ := NewTracker(DefaultPolicy)
	cfg := func(recipe string) map[string]string {
		return map[string]string{"recipe": recipe, "collector": "c1", "api": "v1"}
	}
	o1 := obs(1)
	o1.Config = cfg("r1")
	tr.Observe(o1)
	o2 := obs(2, a)
	o2.Config = cfg("r2") // we changed the recipe in the same run the finding appeared
	ev := tr.Observe(o2)
	if len(ev) != 1 || !reflect.DeepEqual(ev[0].ConfigChanged, []string{"recipe"}) {
		t.Fatalf("events %+v", ev)
	}
	o3 := obs(3, a)
	o3.Config = cfg("r2")
	ev = tr.Observe(o3)
	if len(ev) != 1 || ev[0].To != Confirmed || ev[0].ConfigChanged != nil {
		t.Errorf("unchanged config should carry no attribution: %+v", ev)
	}
}
