package drift

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// A preview gives exactly the events the append of the same observation records, names the
// stream's previous run, and changes neither the ledger nor its file.
func TestPreviewMatchesAppend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	f, _, err := OpenLedgerFile(path, DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	other := obs(0, a)
	other.Stream = "sim/mail/sim-mail-core/list"
	gap := GapObservation(obs(0).Stream, obs(1).At, Gap{From: obs(1).At, To: obs(1).At, Slots: 1, Reason: GapMissed})
	steps := []struct {
		o        Observation
		prev     string
		wantTrns string
	}{
		{obs(2, a), "", a + ":>suspected"},
		{other, "run-02", ""}, // another stream: previous run of its own stream is none
		{obs(3, b, a), "run-02", b + ":>suspected," + a + ":suspected>confirmed"}, // signature order
		{obs(4, b), "run-03", b + ":suspected>confirmed," + a + ":confirmed>resolved"},
		{func() Observation { o := obs(5, b); o.Verdict = reconcile.Inconclusive; return o }(), "run-04", ""},
	}
	if _, err := f.Append(gap); err != nil { // gaps are not runs
		t.Fatal(err)
	}
	for i, st := range steps {
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		p, err := f.Preview(st.o)
		if err != nil {
			t.Fatal(err)
		}
		after, _ := os.ReadFile(path)
		if string(before) != string(after) {
			t.Fatalf("step %d: preview changed the file", i)
		}
		wantPrev := st.prev
		if st.o.Stream == other.Stream {
			wantPrev = ""
		}
		if p.PreviousRun != wantPrev || p.Entries != i+1 {
			t.Errorf("step %d: previous %q entries %d", i, p.PreviousRun, p.Entries)
		}
		e, err := f.Append(st.o)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(p.Events, nilIfEmpty(e.Events)) {
			t.Errorf("step %d: preview %s, append %s", i, transitions(p.Events), transitions(e.Events))
		}
		if st.o.Stream != other.Stream && transitions(e.Events) != st.wantTrns {
			t.Errorf("step %d: transitions %s, want %s", i, transitions(e.Events), st.wantTrns)
		}
		rec := p.Record(st.o.Stream, DefaultPolicy)
		if rec.Transitions == nil || len(rec.Transitions) != len(e.Events) || rec.Stream != st.o.Stream ||
			rec.Policy != (evidence.DriftPolicy{Confirmations: 2, FlakyWindow: 10, FlakyFlips: 3}) {
			t.Errorf("step %d: record %+v", i, rec)
		}
		for k, ev := range e.Events {
			if rec.Transitions[k] != TransitionOf(ev) {
				t.Errorf("step %d: transition %+v, event %+v", i, rec.Transitions[k], ev)
			}
		}
	}
}

func nilIfEmpty(e []Event) []Event {
	if len(e) == 0 {
		return nil
	}
	return e
}
