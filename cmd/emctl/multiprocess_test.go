package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
)

// fixtureDir makes a fixture directory holding one simulated fixture set.
func fixtureDir(t *testing.T, dir, set string) string {
	t.Helper()
	fx := filepath.Join(dir, "fixtures-"+set)
	src, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "sim", set+".yaml")) // #nosec G304 -- repository fixture
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fx, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx, set+".yaml"), src, 0o600); err != nil {
		t.Fatal(err)
	}
	return fx
}

var runDirRE = regexp.MustCompile(`^run_[0-9a-f]{32}$`)

// checkStore requires a store whose ledger verifies and lists exactly the run packs in runs/
// (no half-written .pending directories left), and whose period pack verifies against the
// store's one root key and TSA root and contains no lock file. It returns the ledger.
func checkStore(t *testing.T, dir, store string, wantRuns int) *drift.Ledger {
	t.Helper()
	l, err := drift.LoadFile(bundle.Store{Root: store}.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		t.Fatalf("ledger does not verify: %v", err)
	}
	inLedger := map[string]bool{}
	for _, e := range l.Entries {
		if e.Observation.Gap == nil {
			inLedger[e.Observation.RunID] = true
		}
	}
	ents, err := os.ReadDir(filepath.Join(store, bundle.DirRuns))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if !e.IsDir() || !runDirRE.MatchString(e.Name()) || !inLedger[e.Name()] {
			t.Errorf("runs/%s is not a run recorded in the ledger", e.Name())
		}
	}
	if len(ents) != wantRuns || len(inLedger) != wantRuns {
		t.Fatalf("%d run directories and %d runs in the ledger, want %d", len(ents), len(inLedger), wantRuns)
	}
	keys := filepath.Join(store, "keys")
	rootPEM, err := os.ReadFile(filepath.Join(keys, fileRootPub)) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	root, err := evidence.ParsePublicKeyPEM(rootPEM)
	if err != nil {
		t.Fatal(err)
	}
	tsaRoot, err := os.ReadFile(filepath.Join(keys, "dev-tsa-root.pem")) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	hist, err := os.ReadFile(filepath.Join(keys, fileHistory)) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(strings.TrimSpace(string(hist)), "\n") + 1; n != 1 {
		t.Errorf("key history has %d events; one root key should have been created, once", n)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(tsaRoot)
	period := filepath.Join(dir, "period")
	if code, _, e := runCLI("bundle", "--store", store, "--out", period); code != 0 {
		t.Fatalf("bundle: %s", e)
	}
	rep := bundle.Verify(period, evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{root}, TSARoots: pool, KeyHistory: hist})
	check(t, rep, rep.OK, true, "[PASS] P05")
	_ = filepath.WalkDir(period, func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(d.Name(), ".lock") {
			t.Errorf("lock file in the period pack: %s", p)
		}
		return nil
	})
	return l
}

// Before ADR-0014 two `emctl demo --store` (or a demo beside `emctl schedule`) writing one store
// each kept their own copy of the ledger and the last save won: runs were lost from the ledger,
// and a fresh store could get two signing keys. Three demos start together on a fresh store
// here: one key is created, every run is in the ledger, and the period pack verifies.
func TestConcurrentDemosShareOneStore(t *testing.T) {
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	sets := []string{"sim-chat-core", "sim-files-core", "sim-mail-core"}
	var wg sync.WaitGroup
	for _, set := range sets {
		fx := fixtureDir(t, dir, set)
		wg.Add(1)
		go func(set, fx string) {
			defer wg.Done()
			if code, _, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out-"+set), "--store", store); code != 0 {
				t.Errorf("demo %s: %s", set, e)
			}
		}(set, fx)
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	checkStore(t, dir, store, len(sets))
	for _, f := range []string{"ledger.jsonl.lock", "keys/" + fileKeysLock} {
		if _, err := os.Stat(filepath.Join(store, f)); err != nil {
			t.Errorf("expected lock file %s: %v", f, err)
		}
	}
}

// The file-backed queue lives in one process's state file, so a second scheduler process on the
// same store and schedule is refused, naming the holder; once the first is gone it starts.
func TestScheduleRefusesSecondScheduler(t *testing.T) {
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
	dir := t.TempDir()
	spec := writeSpec(t, dir, "single", chatDrifted)
	store := filepath.Join(dir, "store")
	held, err := lockScheduler(store, "single") // what a running `emctl schedule` holds
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z"}
	code, out, e := runCLI(args...)
	if code != 1 || !strings.Contains(e, "already the scheduler of this store") || !strings.Contains(e, "pid ") || !strings.Contains(e, "--worker") {
		t.Fatalf("second scheduler: code %d err %q", code, e)
	}
	if strings.Contains(out, "start ") || exists(filepath.Join(store, "ledger.jsonl")) {
		t.Errorf("the refused scheduler did work:\n%s", out)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	if code, out, e := runCLI(args...); code != 0 || !strings.Contains(out, "start    run") {
		t.Fatalf("after the first scheduler ended: code %d err %q\n%s", code, e, out)
	}
	// A schedule of another name on the same store is a different scheduler.
	other := writeSpec(t, dir, "other", "{name: files, fixture: FIXTURES/sim/sim-files-core.yaml, provider: sim, interval: 24h, lockKey: t2}")
	held, err = lockScheduler(store, "single")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Release() }()
	if code, _, e := runCLI("schedule", "--spec", other, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z"); code != 0 {
		t.Fatalf("another schedule on the same store: %s", e)
	}
}

func TestScheduleWorkerNeedsSharedQueueAndNoSideTasks(t *testing.T) {
	dir := t.TempDir()
	spec := writeSpec(t, dir, "w", chatDrifted)
	store := filepath.Join(dir, "store")
	base := []string{"schedule", "--spec", spec, "--store", store, "--once", "--worker"}
	cases := []struct {
		extra []string
		want  string
	}{
		{nil, "--worker needs --queue-dsn-env"},
		{[]string{"--queue-dsn-env", "EM_X", "--alerts"}, "runs jobs only"},
		{[]string{"--queue-dsn-env", "EM_X", "--weekly-out", dir}, "runs jobs only"},
		{[]string{"--queue-dsn-env", "EM_X", "--watch-sources", "x.yaml"}, "runs jobs only"},
		{[]string{"--queue-dsn-env", "EM_X", "--changelog-out", dir}, "runs jobs only"},
	}
	for _, c := range cases {
		if code, _, e := runCLI(append(base, c.extra...)...); code != 1 || !strings.Contains(e, c.want) {
			t.Errorf("%v: code %d err %q, want %q", c.extra, code, e, c.want)
		}
	}
	if exists(store) {
		t.Error("a refused worker created the store")
	}
}

// One alert deliverer per store: `emctl alerts` while a scheduler is delivering the same store's
// alerts is refused instead of sending everything twice and racing on the cursor.
func TestAlertsRefusesBusyCursor(t *testing.T) {
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
	store := filepath.Join(t.TempDir(), "store")
	if err := os.MkdirAll(store, 0o750); err != nil {
		t.Fatal(err)
	}
	held, err := filelock.Acquire(filepath.Join(store, fileAlertState+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("alerts", "--store", store); code != 1 || !strings.Contains(e, "is delivering this store's alerts") {
		t.Errorf("alerts with a busy cursor: code %d err %q", code, e)
	}
	_ = held.Release()
	if code, out, e := runCLI("alerts", "--store", store); code != 0 || !strings.Contains(out, "0 alert(s) sent") {
		t.Errorf("alerts after release: code %d %s %s", code, out, e)
	}
}
