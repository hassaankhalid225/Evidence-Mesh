package drift

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// stab returns a stability check over keys of which bad are absent on the re-read.
func stab(keys []string, bad ...string) *reconcile.StabilityCheck {
	st := &reconcile.StabilityCheck{Keys: keys, SeedCheck: reconcile.SeedCheck{Items: len(keys), Missing: []reconcile.SeedIssue{}, Mismatched: []reconcile.SeedIssue{}}}
	for _, k := range bad {
		st.Missing = append(st.Missing, reconcile.SeedIssue{Key: k})
	}
	st.Verified = len(keys) - len(bad)
	if len(bad) > 0 {
		st.Label = reconcile.TenantInstabilitySuspected
	}
	return st
}

// The observation records which missed items the stability re-read found (stabilityVerified)
// and which it did not (tenantInstability); the latter also count as seed-incomplete items.
func TestObservationRecordsStability(t *testing.T) {
	r := &reconcile.Result{Verdict: reconcile.SeedIncomplete, SeedCheck: &reconcile.SeedCheck{Missing: []reconcile.SeedIssue{{Key: "m9"}}},
		StabilityCheck: stab([]string{"k1", "k2", "k3"}, "k2")}
	o := ObservationFromResult("s", "run-x", "2026-12-01T09:00:00Z", "", r)
	if !reflect.DeepEqual(o.TenantInstability, []string{"k2"}) || !reflect.DeepEqual(o.StabilityVerified, []string{"k1", "k3"}) ||
		!reflect.DeepEqual(o.SeedIncomplete, []string{"k2", "m9"}) {
		t.Errorf("observation %+v", o)
	}
	r = &reconcile.Result{Verdict: reconcile.Fail, SeedCheck: &reconcile.SeedCheck{}, StabilityCheck: stab([]string{"k1"})}
	o = ObservationFromResult("s", "run-y", "2026-12-01T09:00:00Z", "", r)
	if o.TenantInstability != nil || !reflect.DeepEqual(o.StabilityVerified, []string{"k1"}) || o.SeedIncomplete != nil {
		t.Errorf("FAIL observation %+v", o)
	}
	if o := ObservationFromResult("s", "run-z", "2026-12-01T09:00:00Z", "", &reconcile.Result{Verdict: reconcile.Pass}); o.StabilityVerified != nil || o.TenantInstability != nil {
		t.Errorf("no stability check, but %+v", o)
	}
	for _, edit := range []func(*Observation){
		func(o *Observation) { o.TenantInstability = []string{"x"} },
		func(o *Observation) { o.StabilityVerified = []string{"x"} },
	} {
		g := GapObservation("s", "2026-12-01T09:00:00Z", Gap{From: "2026-12-01T09:00:00Z", To: "2026-12-01T09:00:00Z", Slots: 1, Reason: GapMissed})
		edit(&g)
		if validGap(g) == nil {
			t.Error("a gap entry carrying stability data was accepted")
		}
	}
}

// PRD FR-SEED-05 through the tracker: a COMP-001 drift is suspected and confirmed only by runs
// whose stability re-read found the item present (events carry stabilityVerified); a run in
// between whose re-read did not find it (tenant-instability-suspected, SEED_INCOMPLETE) neither
// confirms nor resets anything, so the issue stays suspected until a run reads the item back.
func TestTenantInstabilityDoesNotConfirm(t *testing.T) {
	l, _ := NewLedger(DefaultPolicy)
	present := func(n int) Observation {
		o := obs(n, b)
		o.StabilityVerified = []string{"k2"}
		return o
	}
	e1, err := l.Append(present(1))
	if err != nil {
		t.Fatal(err)
	}
	if transitions(e1.Events) != b+":>suspected" || !e1.Events[0].StabilityVerified {
		t.Fatalf("run 1 events %+v", e1.Events)
	}
	unstable := obs(2, b)
	unstable.Verdict = reconcile.SeedIncomplete
	unstable.SeedIncomplete, unstable.TenantInstability = []string{"k2"}, []string{"k2"}
	e2, err := l.Append(unstable)
	if err != nil {
		t.Fatal(err)
	}
	if len(e2.Events) != 0 {
		t.Fatalf("a tenant-instability run changed drift state: %+v", e2.Events)
	}
	if st := l.Tracker.Issues[unstable.Stream][b]; st.Status != Suspected || st.Consecutive != 1 {
		t.Fatalf("issue %+v, want suspected with 1 consecutive run", st)
	}
	e3, err := l.Append(present(3))
	if err != nil {
		t.Fatal(err)
	}
	if transitions(e3.Events) != b+":suspected>confirmed" || !e3.Events[0].StabilityVerified {
		t.Fatalf("run 3 events %+v", e3.Events)
	}
	// Without a re-read covering the item (a provider without seed verification) the event says
	// nothing about stability, and other rules never carry the flag.
	l2, _ := NewLedger(DefaultPolicy)
	o := obs(1, a, b)
	o.StabilityVerified = []string{"k1"} // k1 is the MEAN-002 signature's key
	e, _ := l2.Append(o)
	for _, ev := range e.Events {
		if ev.StabilityVerified {
			t.Errorf("event %s carries stabilityVerified", ev.Signature)
		}
	}
	// The ledger with the new fields replays exactly, and editing them is detected.
	var buf bytes.Buffer
	if err := l.WriteJSONL(&buf); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadJSONL(bytes.NewReader(buf.Bytes())); err != nil {
		t.Fatalf("replay: %v", err)
	}
	for name, mut := range map[string]func(string) string{
		"re-read evidence removed": func(s string) string { return strings.Replace(s, `"stabilityVerified":["k2"],`, ``, 1) },
		"label removed":            func(s string) string { return strings.Replace(s, `,"tenantInstability":["k2"]`, ``, 1) },
		"event flag removed":       func(s string) string { return strings.Replace(s, `,"stabilityVerified":true`, ``, 1) },
	} {
		got := mut(buf.String())
		if got == buf.String() {
			t.Fatalf("%s: mutation did not apply to %s", name, buf.String())
		}
		if _, err := ReadJSONL(strings.NewReader(got)); err == nil {
			t.Errorf("%s: not detected", name)
		}
	}
}
