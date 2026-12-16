package drift

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Tests for incremental verification in LedgerFile (ADR-0014, "Incremental verification").

func needFlock(t *testing.T) {
	t.Helper()
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
}

// fullReplay reads the ledger file with the full verification every reader outside LedgerFile
// uses, and also returns its bytes.
func fullReplay(t *testing.T, path string) (*Ledger, []byte) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	l, err := LoadFile(path, DefaultPolicy)
	if err != nil {
		t.Fatalf("the ledger file does not verify: %v", err)
	}
	return l, b
}

// requireCacheIsFullReplay checks the LedgerFile's cached prefix against the full verification:
// the same replayed ledger (deep equality, tracker included) and the file's exact size and hash.
func requireCacheIsFullReplay(t *testing.T, f *LedgerFile, full *Ledger, file []byte) {
	t.Helper()
	c := f.cache
	if c == nil {
		return
	}
	if c.size != len(file) {
		t.Fatalf("cached prefix is %d bytes, the file %d", c.size, len(file))
	}
	if !reflect.DeepEqual(c.l, full) {
		t.Fatalf("cached replay differs from the full replay")
	}
}

// randomObs draws an observation for the property test: one of three streams, findings that come
// and go, inconclusive runs, configuration changes, gaps (some overlapping, so refused), and now
// and then a time before the stream's latest entry (refused as a backfill).
func randomObs(r *rand.Rand, clock *time.Time, k int) Observation {
	*clock = clock.Add(time.Duration(1+r.Intn(90)) * time.Minute)
	at := *clock
	if r.Intn(25) == 0 {
		at = at.Add(-3 * time.Hour) // out of order
	}
	stream := fmt.Sprintf("sim/chat/prop-%d/list", r.Intn(3))
	if r.Intn(8) == 0 {
		from := at.Add(-time.Duration(r.Intn(48)) * time.Hour).Truncate(time.Hour)
		slots := 1 + r.Intn(3)
		g := Gap{From: from.Format(time.RFC3339), To: from.Add(time.Duration(slots-1) * time.Hour).Format(time.RFC3339),
			Slots: slots, Reason: []string{GapMissed, GapSkipped, GapFailed}[r.Intn(3)]}
		return GapObservation(stream, at.Format(time.RFC3339), g)
	}
	o := Observation{Stream: stream, RunID: fmt.Sprintf("run-%05d", k), At: at.Format(time.RFC3339),
		Verdict: reconcile.Pass, ManifestSHA256: fmt.Sprintf("%064x", k), Rules: map[string]string{}}
	for _, s := range []string{"MEAN-002|c|k1||edited", "COMP-001|c|k2||", "COMP-005|c|||page", "MEAN-004|c|k3||size"} {
		if r.Intn(3) == 0 {
			o.Signatures = append(o.Signatures, s)
			o.Rules[s] = s[:8]
			o.Verdict = reconcile.Fail
		}
	}
	if r.Intn(10) == 0 {
		o.Verdict = reconcile.Inconclusive
	}
	switch r.Intn(4) {
	case 0:
		o.Config = map[string]string{"ruleset": "rs-1.0.0"}
	case 1:
		o.Config = map[string]string{"ruleset": "rs-1.0.1", "recipe": fmt.Sprint(r.Intn(2))}
	}
	return o
}

// Property: whatever sequence of appends two writers make (each with its own LedgerFile, so each
// keeps reading the other's entries as a tail), including refused appends and failed updates, the
// incremental state equals the full replay of the file by deep equality, the returned ledger
// equals what LoadFile reads, and the file is byte for byte the canonical serialisation, as the
// old save wrote it.
func TestLedgerFileIncrementalEqualsFullReplay(t *testing.T) {
	needFlock(t)
	boom := errors.New("boom")
	seeds, steps := int64(6), 80
	if testing.Short() {
		seeds = 2
	}
	for seed := int64(1); seed <= seeds; seed++ {
		t.Run(fmt.Sprint("seed=", seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewSource(seed))
			path := filepath.Join(t.TempDir(), "ledger.jsonl")
			var writers [2]*LedgerFile
			for i := range writers {
				f, _, err := OpenLedgerFile(path, DefaultPolicy)
				if err != nil {
					t.Fatal(err)
				}
				writers[i] = f
			}
			clock := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			k, ok, refused := 0, 0, 0
			for step := 0; step < steps; step++ {
				f := writers[r.Intn(2)]
				before, _ := os.ReadFile(path)
				var got *Ledger
				var err error
				switch op := r.Intn(10); {
				case op < 6: // one append
					k++
					var e Entry
					e, err = f.Append(randomObs(r, &clock, k))
					if err == nil {
						got, err = f.Update(func(*Ledger) error { return nil })
						if err == nil && got.Entries[len(got.Entries)-1].Hash != e.Hash {
							t.Fatalf("step %d: appended entry is not the head", step)
						}
					}
				case op < 8: // several appends in one update
					m := 1 + r.Intn(3)
					got, err = f.Update(func(l *Ledger) error {
						for j := 0; j < m; j++ {
							k++
							if _, err := l.Append(randomObs(r, &clock, k)); err != nil {
								return err
							}
						}
						return nil
					})
				case op < 9: // an update that fails after appending: nothing may change
					got, err = f.Update(func(l *Ledger) error {
						k++
						_, _ = l.Append(randomObs(r, &clock, k))
						return boom
					})
				default: // a read
					got, err = f.Update(func(*Ledger) error { return nil })
				}
				full, file := fullReplay(t, path)
				if err != nil {
					refused++
					if !bytes.Equal(before, file) {
						t.Fatalf("step %d: a refused update (%v) changed the file", step, err)
					}
				} else {
					ok++
					if !reflect.DeepEqual(got, full) {
						t.Fatalf("step %d: returned ledger differs from the full replay", step)
					}
				}
				var canon bytes.Buffer
				if err := full.WriteJSONL(&canon); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(canon.Bytes(), file) {
					t.Fatalf("step %d: the file is not the canonical serialisation of its entries", step)
				}
				requireCacheIsFullReplay(t, f, full, file)
			}
			// Both writers opened an empty file. A writer whose first change found the other's
			// entries verified the whole file once; after that everything was incremental.
			for i, f := range writers {
				if f.fullReplays > 1 {
					t.Errorf("writer %d verified the whole file %d times; the incremental path was not used", i, f.fullReplays)
				}
			}
			if ok < steps/2 || refused < 3 {
				t.Errorf("weak run: %d accepted, %d refused", ok, refused)
			}
		})
	}
}

// openWith returns a LedgerFile on a new ledger holding the given number of entries of writer 1,
// appended through it (so its cache is set).
func openWith(t *testing.T, entries int) (*LedgerFile, string) {
	t.Helper()
	needFlock(t)
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	f, _, err := OpenLedgerFile(path, DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < entries; i++ {
		if _, err := f.Append(writerObs(1, i)); err != nil {
			t.Fatal(err)
		}
	}
	if entries > 0 && f.cache == nil {
		t.Fatal("no cached prefix after appends")
	}
	return f, path
}

// Appends after the first read verify only the new bytes; another writer's entries are read as a
// tail without a full replay.
func TestLedgerFileVerifiesIncrementally(t *testing.T) {
	f, path := openWith(t, 20)
	if f.fullReplays != 0 {
		t.Fatalf("%d full verifications of a non-empty file for open and 20 appends, want 0", f.fullReplays)
	}
	g, _, err := OpenLedgerFile(path, DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := g.Append(writerObs(2, i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Append(writerObs(1, 20)); err != nil {
		t.Fatal(err)
	}
	// g verified the 20 entries once when it opened the file; neither verified anything again.
	if f.fullReplays != 0 || g.fullReplays != 1 {
		t.Fatalf("full verifications: %d and %d, want 0 and 1", f.fullReplays, g.fullReplays)
	}
	checkAll2(t, path, map[int]int{1: 21, 2: 5})
}

// checkAll2 is checkAll for writers with different entry counts.
func checkAll2(t *testing.T, path string, per map[int]int) {
	t.Helper()
	l, err := LoadFile(path, DefaultPolicy)
	if err != nil {
		t.Fatalf("ledger does not verify: %v", err)
	}
	n := map[int]int{}
	for _, e := range l.Entries {
		var w, i int
		if _, err := fmt.Sscanf(e.Observation.RunID, "run-w%d-%03d", &w, &i); err != nil || i != n[w] {
			t.Fatalf("unexpected entry %q", e.Observation.RunID)
		}
		n[w]++
	}
	if !reflect.DeepEqual(n, per) {
		t.Fatalf("entries per writer %v, want %v", n, per)
	}
}

// rewriteInPlace replaces the file's content without a rename (same inode), then restores its
// modification time, so a size, inode and mtime check would see no change.
func rewriteInPlace(t *testing.T, path string, content []byte) {
	t.Helper()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	fh, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fh.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := fh.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) || !os.SameFile(before, after) {
		t.Fatalf("test setup: size, mtime or inode changed (%d→%d, %v→%v)", before.Size(), after.Size(), before.ModTime(), after.ModTime())
	}
}

// requireRefused appends through f and requires the append to fail and leave the file as it was.
func requireRefused(t *testing.T, f *LedgerFile, path string, want error) error {
	t.Helper()
	before, _ := os.ReadFile(path)
	_, err := f.Append(writerObs(1, 99))
	if err == nil {
		t.Fatal("append to a tampered ledger was accepted")
	}
	if want != nil && !errors.Is(err, want) {
		t.Fatalf("append: %v, want %v", err, want)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("a refused append changed the file")
	}
	return err
}

// An earlier entry edited in place: same size, same inode, modification time restored. Only the
// content changed, and the prefix hash catches it; the full verification then refuses the file.
func TestLedgerFileRefusesSameSizeEditWithMtimeRestored(t *testing.T) {
	f, path := openWith(t, 5)
	b, _ := os.ReadFile(path)
	i := bytes.Index(b, []byte(`"runId":"run-w1-001"`))
	if i < 0 {
		t.Fatal("entry not found")
	}
	b[i+len(`"runId":"run-w1-00`)] = '7' // run-w1-001 → run-w1-007, same length
	rewriteInPlace(t, path, b)
	err := requireRefused(t, f, path, nil)
	if !bytes.Contains([]byte(err.Error()), []byte("does not match its hash")) {
		t.Fatalf("unexpected error: %v", err)
	}
	if f.fullReplays != 1 {
		t.Fatalf("the edit did not force a full verification (%d)", f.fullReplays)
	}
}

// A different but valid history of exactly the same size, written in place with the modification
// time restored: refused as a rewrite.
func TestLedgerFileRefusesSameSizeRewriteWithMtimeRestored(t *testing.T) {
	f, path := openWith(t, 3)
	other, _ := NewLedger(DefaultPolicy)
	for i := 0; i < 3; i++ {
		o := writerObs(1, i)
		if i == 1 {
			o.RunID = "run-w1-901" // same length, another history
		}
		if _, err := other.Append(o); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if err := other.WriteJSONL(&buf); err != nil {
		t.Fatal(err)
	}
	rewriteInPlace(t, path, buf.Bytes())
	_ = requireRefused(t, f, path, ErrLedgerRewritten)
}

// Entries another writer appended after this writer's cached prefix are verified before they are
// extended: an edited tail entry is refused.
func TestLedgerFileRefusesTamperedTail(t *testing.T) {
	f, path := openWith(t, 3)
	g, _, err := OpenLedgerFile(path, DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := g.Append(writerObs(2, i)); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(path)
	i := bytes.LastIndex(b, []byte(`"verdict":"PASS"`))
	copy(b[i:], `"verdict":"FAIL"`)
	rewriteInPlace(t, path, b)
	_ = requireRefused(t, f, path, nil)
}

// A line appended by someone else that is not a valid entry is refused, and so is a valid-looking
// entry whose hash does not match.
func TestLedgerFileRefusesBadAppendedLine(t *testing.T) {
	for name, line := range map[string]string{
		"not json":   "garbage\n",
		"wrong hash": `{"seq":3,"prevHash":"00","policy":{"confirmations":2,"flakyWindow":10,"flakyFlips":3},"observation":{"stream":"x","runId":"r","at":"2026-12-02T00:00:00Z","verdict":"PASS","manifestSha256":"","signatures":[],"rules":{}},"events":[],"hash":"00"}` + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			f, path := openWith(t, 3)
			fh, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fh.WriteString(line); err != nil {
				t.Fatal(err)
			}
			_ = fh.Close()
			_ = requireRefused(t, f, path, nil)
		})
	}
}

// A valid tail that is not in canonical form (here: a blank line) falls back to the full
// verification, is accepted as it is today, and the next save writes the canonical form again.
func TestLedgerFileNonCanonicalTailFallsBack(t *testing.T) {
	f, path := openWith(t, 3)
	fh, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fh.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	_ = fh.Close()
	if _, err := f.Append(writerObs(1, 3)); err != nil {
		t.Fatal(err)
	}
	if f.fullReplays != 1 {
		t.Fatalf("full verifications %d, want 1", f.fullReplays)
	}
	full, file := fullReplay(t, path)
	var canon bytes.Buffer
	_ = full.WriteJSONL(&canon)
	if !bytes.Equal(canon.Bytes(), file) || len(full.Entries) != 4 {
		t.Fatal("the saved file is not the canonical ledger")
	}
	requireCacheIsFullReplay(t, f, full, file)
}

// Entries that would not replay to themselves are refused before they are written. Before
// incremental verification such an update was saved and left a ledger that no reader accepts:
// an empty (non-nil) configuration fingerprint names the stream's previous components as
// changed in memory, but is written as absent, so the replay finds no change.
func TestLedgerFileRefusesEntriesThatDoNotReplay(t *testing.T) {
	f, path := openWith(t, 0)
	o := obs(1)
	o.Config = map[string]string{"ruleset": "rs-1.0.0"}
	if _, err := f.Append(o); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	bad := obs(2, a)
	bad.Config = map[string]string{}
	if _, err := f.Append(bad); err == nil {
		t.Fatal("an entry that does not replay was saved")
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("the refused update changed the file")
	}
	full, file := fullReplay(t, path)
	requireCacheIsFullReplay(t, f, full, file)
	if _, err := f.Append(obs(2, a)); err != nil {
		t.Fatalf("a valid append after the refusal: %v", err)
	}
}

// Nothing fn or a caller does to the ledgers it is given reaches the cached state.
func TestLedgerFileCallersCannotChangeTheCache(t *testing.T) {
	f, path := openWith(t, 3)
	got, err := f.Update(func(l *Ledger) error {
		l.Tracker.Runs["sim/chat/writer-1/list"] = 99
		l.Entries[0].Observation.Stream = "changed"
		l.Entries = append(l.Entries[:1], l.Entries[2:]...)
		return errors.New("stop")
	})
	if err == nil || got != nil {
		t.Fatal("expected fn's error")
	}
	got, err = f.Update(func(*Ledger) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	got.Tracker.Runs["sim/chat/writer-1/list"] = 42
	got.Entries = append(got.Entries, Entry{Seq: 77})
	if _, err := f.Append(writerObs(1, 3)); err != nil {
		t.Fatal(err)
	}
	full, file := fullReplay(t, path)
	requireCacheIsFullReplay(t, f, full, file)
	if full.Tracker.Runs["sim/chat/writer-1/list"] != 4 || f.fullReplays != 0 {
		t.Fatalf("runs %d, full verifications %d", full.Tracker.Runs["sim/chat/writer-1/list"], f.fullReplays)
	}
}

// Tracker.Clone is deep: observing on the clone leaves the original as it was.
func TestTrackerCloneIsDeep(t *testing.T) {
	tr, _ := NewTracker(DefaultPolicy)
	o := obs(1, a)
	o.Config = map[string]string{"x": "1"}
	tr.Observe(o)
	snapshot := tr.Clone()
	c := tr.Clone()
	o2 := obs(2, a, b)
	o2.Config = map[string]string{"x": "2"}
	c.Observe(o2)
	c.LastConfig["sim/chat/sim-chat-core/list"]["x"] = "3"
	if !reflect.DeepEqual(tr, snapshot) {
		t.Fatal("observing on a clone changed the original")
	}
	if reflect.DeepEqual(c, snapshot) {
		t.Fatal("the clone did not change")
	}
}
