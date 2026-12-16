package drift

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// writerObs is observation i of writer w: one stream per writer, so per-stream time order holds
// whatever order the writers' appends interleave in.
func writerObs(w, i int) Observation {
	return Observation{Stream: fmt.Sprintf("sim/chat/writer-%d/list", w), RunID: fmt.Sprintf("run-w%d-%03d", w, i),
		At:      time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Minute).Format(time.RFC3339),
		Verdict: reconcile.Pass, Rules: map[string]string{}}
}

// checkAll reloads the ledger (full verification) and requires exactly writers×per entries, each
// writer's entries present once and in its own order.
func checkAll(t *testing.T, path string, writers, per int) {
	t.Helper()
	l, err := LoadFile(path, DefaultPolicy)
	if err != nil {
		t.Fatalf("ledger does not verify: %v", err)
	}
	if len(l.Entries) != writers*per {
		t.Fatalf("ledger has %d entries, want %d (entries lost)", len(l.Entries), writers*per)
	}
	next := map[string]int{}
	for _, e := range l.Entries {
		var w, i int
		if _, err := fmt.Sscanf(e.Observation.RunID, "run-w%d-%03d", &w, &i); err != nil {
			t.Fatalf("unexpected run %q", e.Observation.RunID)
		}
		key := strconv.Itoa(w)
		if i != next[key] {
			t.Fatalf("writer %d: entry %d where %d was expected", w, i, next[key])
		}
		next[key]++
	}
}

// The failure LedgerFile exists to prevent: two writers that each load the ledger, append and
// save (what `emctl schedule` and `emctl demo --store` did before ADR-0014) silently lose the
// first writer's entry. The chain on disk still verifies, so nothing would notice.
func TestUnlockedWritersLoseEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	a, _ := LoadFile(path, DefaultPolicy)
	b, _ := LoadFile(path, DefaultPolicy)
	if _, err := a.Append(writerObs(1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := a.SaveFile(path); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Append(writerObs(2, 0)); err != nil {
		t.Fatal(err)
	}
	if err := b.SaveFile(path); err != nil {
		t.Fatal(err)
	}
	l, err := LoadFile(path, DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 1 || l.Entries[0].Observation.RunID != "run-w2-000" {
		t.Fatalf("expected the lost update to reproduce, got %d entries", len(l.Entries))
	}
}

// The same two writers through LedgerFile keep both entries.
func TestLedgerFileWritersKeepEveryEntry(t *testing.T) {
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	a, _, err := OpenLedgerFile(path, DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := OpenLedgerFile(path, DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Append(writerObs(1, 0)); err != nil {
		t.Fatal(err)
	}
	e, err := b.Append(writerObs(2, 0))
	if err != nil {
		t.Fatal(err)
	}
	if e.Seq != 1 || e.PrevHash == "" {
		t.Errorf("second writer's entry %+v should extend the first's", e)
	}
	checkAll(t, path, 2, 1)
}

// Many goroutines, each with its own LedgerFile (its own lock file descriptor, as a separate
// process would have), append concurrently: the chain verifies and no entry is lost. Run with
// -race.
func TestLedgerFileConcurrentGoroutines(t *testing.T) {
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	const writers, per = 6, 15
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			f, _, err := OpenLedgerFile(path, DefaultPolicy)
			if err != nil {
				t.Error(err)
				return
			}
			for i := 0; i < per; i++ {
				if _, err := f.Append(writerObs(w, i)); err != nil {
					t.Error(err)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	checkAll(t, path, writers, per)
}

// One LedgerFile shared by goroutines (the scheduler's runner and gap recorder) is safe too.
func TestLedgerFileSharedByGoroutines(t *testing.T) {
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	f, _, err := OpenLedgerFile(path, DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	const writers, per = 4, 10
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < per; i++ {
				if _, err := f.Append(writerObs(w, i)); err != nil {
					t.Error(err)
				}
			}
		}(w)
	}
	wg.Wait()
	checkAll(t, path, writers, per)
}

const helperEnv = "EVIDENCEMESH_LEDGER_WRITER"

func TestMain(m *testing.M) {
	if spec := os.Getenv(helperEnv); spec != "" {
		var path string
		var w, per int
		if _, err := fmt.Sscanf(spec, "%d %d %s", &w, &per, &path); err != nil {
			os.Exit(3)
		}
		f, _, err := OpenLedgerFile(path, DefaultPolicy)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(4)
		}
		for i := 0; i < per; i++ {
			if _, err := f.Append(writerObs(w, i)); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(5)
			}
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// Separate operating-system processes append to one ledger at the same time.
func TestLedgerFileConcurrentProcesses(t *testing.T) {
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "ledger.jsonl")
	const writers, per = 4, 25
	var cmds []*exec.Cmd
	for w := 0; w < writers; w++ {
		cmd := exec.Command(os.Args[0], "-test.run=^$") // #nosec G204 -- the test binary itself
		cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d %d %s", helperEnv, w, per, path))
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, cmd)
	}
	for _, c := range cmds {
		if err := c.Wait(); err != nil {
			t.Errorf("writer process: %v", err)
		}
	}
	checkAll(t, path, writers, per)
	// No temporary files are left behind; only the ledger and its lock file.
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if n := e.Name(); n != "ledger.jsonl" && n != "ledger.jsonl.lock" {
			t.Errorf("unexpected file %s", n)
		}
	}
}

// A writer refuses to continue a ledger that was replaced behind its back, even by one whose own
// chain is valid (for example rebuilt from a shorter history).
func TestLedgerFileRefusesRewrittenLedger(t *testing.T) {
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	f, _, err := OpenLedgerFile(path, DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := f.Append(writerObs(1, i)); err != nil {
			t.Fatal(err)
		}
	}
	// Someone rebuilds the ledger with a different second entry: a valid chain, another history.
	other, _ := NewLedger(DefaultPolicy)
	_, _ = other.Append(writerObs(1, 0))
	o := writerObs(1, 1)
	o.Verdict = reconcile.Fail
	_, _ = other.Append(o)
	_, _ = other.Append(writerObs(1, 2))
	if err := other.SaveFile(path); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Append(writerObs(1, 3)); !errors.Is(err, ErrLedgerRewritten) {
		t.Fatalf("append to a rewritten ledger: %v, want ErrLedgerRewritten", err)
	}
	// Truncation is refused too.
	short, _ := NewLedger(DefaultPolicy)
	_, _ = short.Append(writerObs(1, 0))
	if err := short.SaveFile(path); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Append(writerObs(1, 3)); !errors.Is(err, ErrLedgerRewritten) {
		t.Fatalf("append to a truncated ledger: %v, want ErrLedgerRewritten", err)
	}
}

// Update refuses anything but appends, and an error from fn leaves the file as it was.
func TestLedgerFileUpdateOnlyAppends(t *testing.T) {
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	f, _, err := OpenLedgerFile(path, DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Append(writerObs(1, 0)); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	if _, err := f.Update(func(l *Ledger) error { l.Entries = l.Entries[:0]; return nil }); err == nil {
		t.Error("dropping entries was accepted")
	}
	boom := errors.New("boom")
	if _, err := f.Update(func(l *Ledger) error {
		if _, err := l.Append(writerObs(1, 1)); err != nil {
			return err
		}
		return boom
	}); !errors.Is(err, boom) {
		t.Errorf("fn error: %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Error("the ledger changed although the update failed")
	}
	if _, err := f.Append(writerObs(1, 1)); err != nil {
		t.Errorf("a later append: %v", err)
	}
}
