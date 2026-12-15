package api

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
)

func TestWeeklyEndpoints(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{WatchDir: newWatchDir(t)})

	w := decode[report.Weekly](t, get(t, s, "/api/v1/weekly?week=2026-W49"))
	if w.Week != "2026-W49" || !w.Watching || w.Summary.Streams == 0 || w.Summary.Streams != len(w.Streams) {
		t.Fatalf("weekly: %+v", w)
	}
	// Only the candidate change is listed; the docs fix is not a drift candidate.
	if len(w.Changes) != 2 || w.Changes[0].ID != "000000000000000000000002" || w.Changes[1].ID != "000000000000000000000003" {
		t.Errorf("changes: %+v", w.Changes)
	}
	for _, st := range w.Streams {
		if st.Runs == 0 || st.Status == report.WeeklyNotTested {
			t.Errorf("stream %s: %+v", st.Stream, st)
		}
	}

	// The default is the last complete week before the server's clock (2026-12-02 → 2026-W48),
	// in which the ledger has no entry yet.
	if d := decode[report.Weekly](t, get(t, s, "/api/v1/weekly")); d.Week != "2026-W48" || len(d.Streams) != 0 {
		t.Errorf("default week: %+v", d)
	}

	rec := get(t, s, "/api/v1/weekly/report?week=2026-W49")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Weekly Drift Report") ||
		rec.Header().Get(headerContentSecurityPolicy) != cspReport {
		t.Fatalf("html: %d %s", rec.Code, rec.Header())
	}

	// The same content as emctl weekly computes from the same ledger.
	l, err := drift.LoadFile(filepath.Join(ts.root, "ledger.jsonl"), drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	want, err := report.BuildWeekly(l, "2026-W49", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	plain := decode[report.Weekly](t, get(t, newServer(t, ts.root, Options{}), "/api/v1/weekly?week=2026-W49"))
	wj, _ := report.WeeklyJSON(want)
	pj, _ := report.WeeklyJSON(&plain)
	if string(wj) != string(pj) {
		t.Error("API report differs from report.BuildWeekly")
	}
}
