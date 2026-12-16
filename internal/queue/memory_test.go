package queue

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
)

func mustEnqueue(t *testing.T, q *Memory, j Job) Job {
	t.Helper()
	got, err := q.Enqueue(ctx, j)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func mustLease(t *testing.T, q *Memory, worker string, now time.Time) Job {
	t.Helper()
	j, ok, err := q.Lease(ctx, worker, now, time.Minute)
	if err != nil || !ok {
		t.Fatalf("lease at %s: ok=%v err=%v", now, ok, err)
	}
	return j
}

func TestBackoffDeterministic(t *testing.T) {
	b := DefaultBackoff
	// Golden values pin the algorithm: retry times must be reproducible across versions.
	got := []time.Duration{b.Delay("job-a", 1), b.Delay("job-a", 2), b.Delay("job-a", 3), b.Delay("job-b", 1), b.Delay("job-a", 30)}
	again := []time.Duration{b.Delay("job-a", 1), b.Delay("job-a", 2), b.Delay("job-a", 3), b.Delay("job-b", 1), b.Delay("job-a", 30)}
	if !reflect.DeepEqual(got, again) {
		t.Fatalf("backoff not reproducible: %v vs %v", got, again)
	}
	if got[0] == got[3] {
		t.Error("different jobs should get different jitter")
	}
	if got[4] < time.Hour || got[4] > 90*time.Minute {
		t.Errorf("capped delay %s outside [1h, 1h30m]", got[4])
	}
	want := goldenDelays
	if !reflect.DeepEqual(got, want) {
		t.Errorf("backoff changed: got %#v want %#v", got, want)
	}
	if d := (Backoff{}).Delay("x", 0); d < time.Minute || d > 90*time.Second {
		t.Errorf("zero policy delay %s, want default base", d)
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "queue.json")
	q, err := LoadFile(path, DefaultBackoff) // missing file → empty queue
	if err != nil {
		t.Fatal(err)
	}
	mustEnqueue(t, q, Job{Kind: "run", RunAt: t0, LockKey: "t", Payload: json.RawMessage(`{"stream":"s"}`)})
	mustEnqueue(t, q, Job{Kind: "run", RunAt: t0.Add(time.Hour)})
	leased := mustLease(t, q, "crashed", t0)
	if err := q.SaveFile(path); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := LoadFile(path, DefaultBackoff)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(q.Jobs(), r.Jobs()) {
		t.Fatalf("round trip changed jobs:\n%+v\n%+v", q.Jobs(), r.Jobs())
	}
	if err := r.SaveFile(path); err != nil {
		t.Fatal(err)
	}
	if second, _ := os.ReadFile(path); string(first) != string(second) {
		t.Error("snapshot bytes not stable")
	}
	// After a restart the crashed worker's lease expires and the job runs again.
	j := mustLease(t, r, "w2", t0.Add(time.Hour))
	if j.ID != leased.ID || j.Attempts != 2 {
		t.Errorf("after restart leased %+v", j)
	}
	if j := mustEnqueue(t, r, Job{Kind: "run", RunAt: t0}); j.ID != "job-000000003" {
		t.Errorf("sequence not restored: %s", j.ID)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

func TestLoadFileRejectsBadSnapshots(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"unknown-field": `{"version":1,"seq":0,"jobs":[],"extra":1}`,
		"version":       `{"version":2,"seq":0,"jobs":[]}`,
		"state":         `{"version":1,"seq":0,"jobs":[{"id":"a","kind":"run","runAt":"2026-12-15T09:00:00Z","maxAttempts":1,"state":"weird"}]}`,
		"no-id":         `{"version":1,"seq":0,"jobs":[{"kind":"run","runAt":"2026-12-15T09:00:00Z","maxAttempts":1,"state":"pending"}]}`,
		"attempts":      `{"version":1,"seq":0,"jobs":[{"id":"a","kind":"run","runAt":"2026-12-15T09:00:00Z","maxAttempts":0,"state":"pending"}]}`,
		"duplicate":     `{"version":1,"seq":0,"jobs":[{"id":"a","kind":"run","runAt":"2026-12-15T09:00:00Z","maxAttempts":1,"state":"pending"},{"id":"a","kind":"run","runAt":"2026-12-15T09:00:00Z","maxAttempts":1,"state":"pending"}]}`,
		"not-json":      `{`,
	}
	for name, body := range cases {
		p := filepath.Join(dir, name+".json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFile(p, DefaultBackoff); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := LoadFile(dir, DefaultBackoff); err == nil {
		t.Error("directory accepted as snapshot")
	}
}

var goldenDelays = []time.Duration{
	89740 * time.Millisecond, 134892 * time.Millisecond, 334889 * time.Millisecond,
	88033 * time.Millisecond, 5154072 * time.Millisecond,
}
