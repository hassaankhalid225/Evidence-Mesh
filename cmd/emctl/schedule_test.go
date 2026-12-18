package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/scheduler"
)

// writeSpec writes a one-or-more stream schedule whose fixture paths point into the repository.
func writeSpec(t *testing.T, dir, name string, streams ...string) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", "fixtures"))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("apiVersion: evidencemesh.io/v1\nkind: Schedule\nmetadata: {name: " + name + "}\nspec:\n  confirmDelay: 10m\n  streams:\n")
	for _, s := range streams {
		b.WriteString("    - " + strings.ReplaceAll(s, "FIXTURES", abs) + "\n")
	}
	p := filepath.Join(dir, name+".yaml")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const chatDrifted = "{name: chat, fixture: FIXTURES/sim/sim-chat-core.yaml, provider: sim, profile: reactions-dropped, interval: 24h, lockKey: t1}"

func TestScheduleUsage(t *testing.T) {
	dir := t.TempDir()
	spec := writeSpec(t, dir, "u", chatDrifted)
	store := filepath.Join(dir, "store")
	cases := []struct {
		args []string
		code int
	}{
		{[]string{"schedule"}, 2},
		{[]string{"schedule", "--spec", spec}, 2},
		{[]string{"schedule", "--spec", spec, "--store", store, "extra"}, 2},
		{[]string{"schedule", "--spec", spec, "--store", store, "--once", "--until", "1h"}, 1},
		{[]string{"schedule", "--spec", spec, "--store", store, "--until", "-1h"}, 1},
		{[]string{"schedule", "--spec", spec, "--store", store, "--now", "2026-12-15T09:00:00Z"}, 1},
		{[]string{"schedule", "--spec", spec, "--store", store, "--once", "--now", "yesterday"}, 1},
		{[]string{"schedule", "--spec", filepath.Join(dir, "missing.yaml"), "--store", store, "--once"}, 1},
		{[]string{"schedule", "--bogus"}, 1},
	}
	for _, c := range cases {
		if code, _, e := runCLI(c.args...); code != c.code {
			t.Errorf("%v: code %d, want %d (%s)", c.args, code, c.code, e)
		}
	}
}

func TestScheduleRejectsSharedOrForeignFixtures(t *testing.T) {
	dir := t.TempDir()
	shared := writeSpec(t, dir, "shared", chatDrifted,
		"{name: chat2, fixture: FIXTURES/sim/sim-chat-core.yaml, provider: sim, interval: 24h, lockKey: t1}")
	if code, _, e := runCLI("schedule", "--spec", shared, "--store", filepath.Join(dir, "s1"), "--once"); code != 1 || !strings.Contains(e, "both use fixture set") {
		t.Errorf("shared fixture set: code %d err %q", code, e)
	}
	foreign := writeSpec(t, dir, "foreign", "{name: mail, fixture: FIXTURES/m365/m365-mail-core.yaml, provider: sim, interval: 24h, lockKey: t1}")
	if code, _, e := runCLI("schedule", "--spec", foreign, "--store", filepath.Join(dir, "s2"), "--once"); code != 1 || !strings.Contains(e, "provider") {
		t.Errorf("m365 fixture on the sim provider: code %d err %q", code, e)
	}
}

// Two --once invocations: the first run suspects drift and schedules a confirmation ten minutes
// later; the second invocation, fifteen minutes later, runs only that confirmation.
func TestScheduleOnceConfirmsDrift(t *testing.T) {
	dir := t.TempDir()
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	store := filepath.Join(dir, "store")
	code, out, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z")
	if code != 0 {
		t.Fatalf("first pass: %s", e)
	}
	for _, want := range []string{"enqueue  run      chat", "new        -> suspected", "enqueue  confirm  chat               at 2026-12-15T09:10:00Z"} {
		if !strings.Contains(out, want) {
			t.Errorf("first pass lacks %q:\n%s", want, out)
		}
	}
	code, out, e = runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:15:00Z")
	if code != 0 {
		t.Fatalf("second pass: %s", e)
	}
	if !strings.Contains(out, "start    confirm  chat") || !strings.Contains(out, "suspected  -> confirmed") || strings.Contains(out, "start    run") {
		t.Errorf("second pass should run only the confirmation:\n%s", out)
	}
	runs, err := os.ReadDir(filepath.Join(store, "runs"))
	if err != nil || len(runs) != 2 {
		t.Fatalf("store runs %v (%v), want 2", runs, err)
	}
	if _, err := os.Stat(filepath.Join(store, "schedule", "drifted.state.json")); err != nil {
		t.Error(err)
	}
	// A third pass at the same time finds nothing to do.
	if code, out, _ := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:15:00Z"); code != 0 || strings.Contains(out, "start ") {
		t.Errorf("idle pass ran jobs:\n%s", out)
	}
	code, out, e = runCLI("drift", "--ledger", filepath.Join(store, "ledger.jsonl"))
	if code != 0 || !strings.Contains(out, "confirmed") {
		t.Errorf("drift: code %d out %q err %q", code, out, e)
	}
	if code, out, e := runCLI("bundle", "--store", store, "--out", filepath.Join(dir, "period")); code != 0 || !strings.Contains(out, "2 runs") {
		t.Errorf("bundle of scheduled runs: code %d out %q err %q", code, out, e)
	}
}

// --until with a simulated clock replays a period without waiting.
func TestScheduleUntilSimulated(t *testing.T) {
	dir := t.TempDir()
	spec := writeSpec(t, dir, "files", "{name: files, fixture: FIXTURES/sim/sim-files-core.yaml, provider: sim, interval: 24h, lockKey: t1}")
	store := filepath.Join(dir, "store")
	code, out, e := runCLI("schedule", "--spec", spec, "--store", store, "--until", "48h", "--now", "2026-12-15T09:00:00Z")
	if code != 0 {
		t.Fatalf("schedule: %s", e)
	}
	if n := strings.Count(out, "start    run"); n != 3 {
		t.Errorf("%d runs in 48h at a 24h interval, want 3:\n%s", n, out)
	}
	if !strings.Contains(out, "2026-12-18T09:00:00Z") {
		t.Errorf("next run not reported:\n%s", out)
	}
}

const filesDaily = "{name: files, fixture: FIXTURES/sim/sim-files-core.yaml, provider: sim, interval: 24h, lockKey: t1}"

// Downtime is recorded: after three days without a scheduler, the latest slot runs and the two
// slots before it land in the store's ledger as one missed gap of the files stream.
func TestScheduleRecordsMissedSlots(t *testing.T) {
	dir := t.TempDir()
	spec := writeSpec(t, dir, "files", filesDaily)
	store := filepath.Join(dir, "store")
	for _, now := range []string{"2026-12-15T09:00:00Z", "2026-12-18T09:00:00Z"} {
		if code, out, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", now); code != 0 || strings.Contains(out, "retry") {
			t.Fatalf("schedule at %s: %s\n%s", now, e, out)
		}
	}
	l, err := drift.LoadFile(filepath.Join(store, "ledger.jsonl"), drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	var runs []string
	var gaps []drift.Observation
	for _, e := range l.Entries {
		if e.Observation.Gap != nil {
			gaps = append(gaps, e.Observation)
		} else {
			runs = append(runs, e.Observation.RunID)
		}
	}
	if len(runs) != 2 || len(gaps) != 1 {
		t.Fatalf("%d runs and %d gaps, want 2 and 1", len(runs), len(gaps))
	}
	g := gaps[0]
	if g.Stream != l.Entries[0].Observation.Stream {
		t.Errorf("gap filed under %q, runs under %q", g.Stream, l.Entries[0].Observation.Stream)
	}
	if want := (drift.Gap{From: "2026-12-16T09:00:00Z", To: "2026-12-17T09:00:00Z", Slots: 2, Reason: drift.GapMissed,
		Detail: "the scheduler was not running at these slot times"}); *g.Gap != want {
		t.Errorf("gap %+v, want %+v", *g.Gap, want)
	}
}

// After a crash that lost the scheduler state but not the ledger, the same gap is reported again:
// slots already in the ledger are left out instead of failing the scheduler.
func TestRecordGapIdempotent(t *testing.T) {
	dir := t.TempDir()
	spec, err := scheduler.LoadSpec(writeSpec(t, dir, "files", filesDaily))
	if err != nil {
		t.Fatal(err)
	}
	r, err := newStoreRunner(context.Background(), spec, filepath.Join(dir, "store"), "", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	st := spec.Streams[0]
	first := drift.Gap{From: "2026-12-16T09:00:00Z", To: "2026-12-17T09:00:00Z", Slots: 2, Reason: drift.GapMissed}
	again := drift.Gap{From: "2026-12-16T09:00:00Z", To: "2026-12-19T09:00:00Z", Slots: 4, Reason: drift.GapMissed}
	for _, g := range []drift.Gap{first, first, again, again} {
		if err := r.recordGap(context.Background(), st, g); err != nil {
			t.Fatal(err)
		}
	}
	l, err := drift.LoadFile(r.ledgerPath, drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	got := l.Gaps(r.streamID(st))
	want := []drift.Gap{first, {From: "2026-12-18T09:00:00Z", To: "2026-12-19T09:00:00Z", Slots: 2, Reason: drift.GapMissed}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ledger gaps %+v, want %+v", got, want)
	}
}

func TestUncoveredGaps(t *testing.T) {
	day := 24 * time.Hour
	g := drift.Gap{From: "2026-12-01T00:00:00Z", To: "2026-12-07T00:00:00Z", Slots: 7, Reason: drift.GapMissed, Detail: "d"}
	recorded := []drift.Gap{
		{From: "2026-12-02T00:00:00Z", To: "2026-12-03T00:00:00Z", Slots: 2},
		{From: "2026-12-05T00:00:00Z", To: "2026-12-05T00:00:00Z", Slots: 1},
	}
	got, err := uncoveredGaps(g, day, recorded)
	if err != nil {
		t.Fatal(err)
	}
	want := []drift.Gap{
		{From: "2026-12-01T00:00:00Z", To: "2026-12-01T00:00:00Z", Slots: 1, Reason: drift.GapMissed, Detail: "d"},
		{From: "2026-12-04T00:00:00Z", To: "2026-12-04T00:00:00Z", Slots: 1, Reason: drift.GapMissed, Detail: "d"},
		{From: "2026-12-06T00:00:00Z", To: "2026-12-07T00:00:00Z", Slots: 2, Reason: drift.GapMissed, Detail: "d"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if _, err := uncoveredGaps(drift.Gap{From: "soon", Slots: 1}, day, nil); err == nil {
		t.Error("malformed gap accepted")
	}
	if _, err := uncoveredGaps(g, day, []drift.Gap{{From: "x", To: "y"}}); err == nil {
		t.Error("malformed ledger gap accepted")
	}
}
