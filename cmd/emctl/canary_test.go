package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
	"github.com/hassaankhalid225/evidence-mesh/internal/scheduler"
)

// canaryKnownGaps are the simulated provider changes the shipped canaries (fixtures/canary) do
// not detect although the full sets they guard do, with the reason. They are listed in
// docs/architecture/SCHEDULER.md §4.1; a change here must change the table there.
var canaryKnownGaps = map[string]string{
	// The silent listing cap is 25 items per listing; a canary container holds at most 10.
	sim.SilentCapProfile: "no canary container exceeds the 25-item cap",
}

// F-DRF-06: for every simulated provider change, the canaries (chat and mail) detect it, that
// is give a non-PASS verdict, whenever the full chat and mail sets do, except the documented gaps;
// and they never raise a non-PASS verdict the full sets do not. Both are tiny compared with the
// full sets (scheduler.MaxCanaryItems).
func TestCanaryCoverage(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every profile twice")
	}
	full := t.TempDir()
	for _, f := range []string{"sim-chat-core.yaml", "sim-mail-core.yaml"} {
		b, err := os.ReadFile(filepath.Join(simFixtures, f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(full, f), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	canary := filepath.Join("..", "..", "fixtures", "canary")
	detected := func(t *testing.T, fixtures, profile string) bool {
		t.Helper()
		out := filepath.Join(t.TempDir(), "o")
		mustCLI(t, "demo", "--fixtures", fixtures, "--out", out, "--drift", profile)
		return readSummary(t, out).Verdict != "PASS"
	}
	type result struct{ full, canary bool }
	var mu sync.Mutex
	results := map[string]result{}
	t.Run("profiles", func(t *testing.T) {
		for _, p := range sim.ProfileNames() {
			t.Run(p, func(t *testing.T) {
				t.Parallel()
				r := result{detected(t, full, p), detected(t, canary, p)}
				mu.Lock()
				results[p] = r
				mu.Unlock()
			})
		}
	})
	var gaps []string
	for _, p := range sim.ProfileNames() {
		f, c := results[p].full, results[p].canary
		switch {
		case c && !f:
			t.Errorf("%s: the canaries raise a non-PASS verdict the full sets do not", p)
		case f && !c:
			gaps = append(gaps, p)
			if _, known := canaryKnownGaps[p]; !known {
				t.Errorf("%s: the full sets detect it, the canaries do not (add a canary item, or document the gap)", p)
			}
		}
	}
	sort.Strings(gaps)
	for p := range canaryKnownGaps {
		if !strings.Contains(strings.Join(gaps, " "), p) {
			t.Errorf("%s is listed as a canary gap, but the canaries detect it now: remove it here and in SCHEDULER.md", p)
		}
	}
}

// A canary stream in a schedule: its suspicion runs the guarded full stream early (and confirms
// the canary's own drift on the canary's own stream), without moving the full stream's schedule.
func TestScheduleCanaryRunsFullStreamEarly(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	const fullStream = "{name: mail, fixture: FIXTURES/sim/sim-mail-core.yaml, provider: sim, interval: 24h, lockKey: t1}"
	// First the full stream alone: it runs at 09:00 and is next due tomorrow.
	spec := writeSpec(t, dir, "canary", fullStream)
	mustCLI(t, "schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z")
	// Then a canary whose tenant drifts is added: at 09:01 it suspects drift, so the full stream
	// runs early at 09:11 (beside the canary's own confirmation), not tomorrow.
	spec = writeSpec(t, dir, "canary", fullStream,
		"{name: mail-canary, fixture: FIXTURES/canary/sim-mail-canary.yaml, provider: sim, profile: page-off-by-one, interval: 1h, lockKey: t1, canaryFor: [mail]}")
	out := mustCLI(t, "schedule", "--spec", spec, "--store", store, "--until", "30m", "--now", "2026-12-15T09:01:00Z")
	for _, want := range []string{
		"enqueue  early    mail               at 2026-12-15T09:11:00Z: canary mail-canary suspects drift",
		"start    early    mail ",
		"start    confirm  mail-canary ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	st, _, err := scheduler.LoadState(filepath.Join(store, scheduleDir, "canary.state.json"), "canary", queue.DefaultBackoff)
	if err != nil {
		t.Fatal(err)
	}
	if m := st["mail"]; m.EarlyRuns != 1 || m.Runs != 1 || m.NextRun.Format("15:04") != "09:00" || m.LastVerdict != "PASS" {
		t.Errorf("full stream state %+v", m)
	}
	if c := st["mail-canary"]; c.Runs != 1 || c.Confirmations != 1 || c.LastVerdict != "FAIL" {
		t.Errorf("canary state %+v", c)
	}
	// The full stream's ledger history has no drift: the canary's issue is on the canary's stream.
	d := mustCLI(t, "drift", "--ledger", filepath.Join(store, "ledger.jsonl"))
	if !strings.Contains(d, "sim-mail-canary") || strings.Contains(d, "sim-mail-core|") {
		t.Errorf("drift issues:\n%s", d)
	}
}

// Negative: a canary must be small and test the guarded stream's evidence type.
func TestScheduleRejectsBadCanary(t *testing.T) {
	dir := t.TempDir()
	big := writeSpec(t, dir, "big",
		"{name: chat, fixture: FIXTURES/sim/sim-chat-core.yaml, provider: sim, interval: 24h, lockKey: t1}",
		"{name: mail, fixture: FIXTURES/sim/sim-mail-core.yaml, provider: sim, interval: 1h, lockKey: t1, canaryFor: [chat]}")
	if code, _, e := runCLI("schedule", "--spec", big, "--store", filepath.Join(dir, "s1"), "--once"); code != 1 || !strings.Contains(e, "at most 25") {
		t.Errorf("large canary: code %d %s", code, e)
	}
	other := writeSpec(t, dir, "other",
		"{name: chat, fixture: FIXTURES/sim/sim-chat-core.yaml, provider: sim, interval: 24h, lockKey: t1}",
		"{name: mc, fixture: FIXTURES/canary/sim-mail-canary.yaml, provider: sim, interval: 1h, lockKey: t1, canaryFor: [chat]}")
	if code, _, e := runCLI("schedule", "--spec", other, "--store", filepath.Join(dir, "s2"), "--once"); code != 1 || !strings.Contains(e, "evidence type") {
		t.Errorf("canary of another evidence type: code %d %s", code, e)
	}
}

// The shipped canary schedule loads, and each canary set is within the size limit.
func TestSampleCanarySchedule(t *testing.T) {
	spec, err := scheduler.LoadSpec(filepath.Join("..", "..", "fixtures", "schedules", "sim-daily-canary.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loadStreamSets(spec); err != nil {
		t.Fatal(err)
	}
	canaries := 0
	for _, st := range spec.Streams {
		if st.Canary() {
			canaries++
		}
	}
	if canaries != 2 {
		t.Errorf("%d canaries, want 2", canaries)
	}
}
