package api

import (
	"testing"
)

// The run detail lists what the run's own ledger entry recorded about drift: the signatures it
// observed and the transitions it made (the web app links each to its drift issue).
func TestRunDetailDrift(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	const sig = "MEAN-002|general|m-edited||edited"
	find := func(run string) (RunDrift, []RunDrift) {
		d := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+run))
		if d.Drift == nil || len(d.Drift) != d.Run.DriftSignatures+countUnseen(d.Drift) {
			t.Fatalf("%s: drift %+v (ledger: %d signatures)", run, d.Drift, d.Run.DriftSignatures)
		}
		for i := 1; i < len(d.Drift); i++ {
			if d.Drift[i-1].Signature >= d.Drift[i].Signature {
				t.Fatalf("%s: not sorted: %+v", run, d.Drift)
			}
		}
		for _, x := range d.Drift {
			if x.Signature == sig {
				return x, d.Drift
			}
		}
		return RunDrift{}, d.Drift
	}
	if x, all := find(ts.chat[0]); x.Signature != "" || len(all) != 0 {
		t.Fatalf("baseline run: %+v", all)
	}
	x, _ := find(ts.chat[1])
	if !x.Seen || x.Rule != "MEAN-002" || x.Transition == nil || x.Transition.From != "" || x.Transition.To != "suspected" {
		t.Fatalf("first run that saw it: %+v", x)
	}
	x, _ = find(ts.chat[2])
	if !x.Seen || x.Transition == nil || x.Transition.From != "suspected" || x.Transition.To != "confirmed" {
		t.Fatalf("confirming run: %+v", x)
	}
	x, _ = find(ts.chat[3])
	if x.Seen || x.Transition == nil || x.Transition.To != "resolved" {
		t.Fatalf("resolving run: %+v", x)
	}
}

func countUnseen(ds []RunDrift) int {
	n := 0
	for _, d := range ds {
		if !d.Seen {
			n++
		}
	}
	return n
}
