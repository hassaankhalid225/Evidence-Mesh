package filelock

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func skipUnsupported(t *testing.T) {
	t.Helper()
	if !Supported {
		t.Skip("no file lock on this platform")
	}
}

func TestTryAcquireExcludesSecondHolderInProcess(t *testing.T) {
	skipUnsupported(t)
	path := filepath.Join(t.TempDir(), "x.lock")
	a, ok, err := TryAcquire(path)
	if err != nil || !ok {
		t.Fatalf("first: ok %v err %v", ok, err)
	}
	if _, ok, err := TryAcquire(path); err != nil || ok {
		t.Fatalf("second while held: ok %v err %v, want refused", ok, err)
	}
	if h := Holder(path); !strings.HasPrefix(h, "pid ") {
		t.Errorf("holder note %q", h)
	}
	if err := a.Release(); err != nil {
		t.Fatal(err)
	}
	if err := a.Release(); err != nil { // idempotent
		t.Fatal(err)
	}
	b, ok, err := TryAcquire(path)
	if err != nil || !ok {
		t.Fatalf("after release: ok %v err %v", ok, err)
	}
	_ = b.Release()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("lock file must stay in place: %v", err)
	}
}

// Acquire waits: holders never overlap, whatever the number of goroutines.
func TestAcquireSerialises(t *testing.T) {
	skipUnsupported(t)
	path := filepath.Join(t.TempDir(), "x.lock")
	var inside, maxInside, total int32
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				l, err := Acquire(path)
				if err != nil {
					t.Error(err)
					return
				}
				n := atomic.AddInt32(&inside, 1)
				for {
					m := atomic.LoadInt32(&maxInside)
					if n <= m || atomic.CompareAndSwapInt32(&maxInside, m, n) {
						break
					}
				}
				atomic.AddInt32(&total, 1)
				time.Sleep(50 * time.Microsecond)
				atomic.AddInt32(&inside, -1)
				if err := l.Release(); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if maxInside != 1 || total != 160 {
		t.Errorf("max holders at once %d (want 1), acquisitions %d (want 160)", maxInside, total)
	}
}

// helperEnv makes the test binary act as a lock-holding child process.
const helperEnv = "EVIDENCEMESH_FILELOCK_HELPER"

func TestMain(m *testing.M) {
	if path := os.Getenv(helperEnv); path != "" {
		l, err := Acquire(path)
		if err != nil {
			os.Exit(3)
		}
		_, _ = os.Stdout.WriteString("locked\n")
		// Hold the lock until stdin closes, then exit without releasing: the OS must release it.
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		_ = l // deliberately not released
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// Another process holding the lock refuses us; when it exits (without unlocking, as after a
// crash) the operating system releases the lock and no stale lock remains.
func TestLockAcrossProcessesAndReleaseOnExit(t *testing.T) {
	skipUnsupported(t)
	path := filepath.Join(t.TempDir(), "x.lock")
	cmd := exec.Command(os.Args[0], "-test.run=^$") // #nosec G204 -- the test binary itself
	cmd.Env = append(os.Environ(), helperEnv+"="+path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "locked\n" {
		t.Fatalf("child: %q %v", line, err)
	}
	if _, ok, err := TryAcquire(path); err != nil || ok {
		t.Fatalf("while the child holds it: ok %v err %v", ok, err)
	}
	if h := Holder(path); h == "" || !strings.Contains(h, "pid ") {
		t.Errorf("holder note %q", h)
	}
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	// flock(2) is released when the last descriptor closes, so on Unix the first try succeeds.
	// On Windows "the time it takes for the operating system to unlock these locks depends upon
	// available system resources" (LockFileEx, Microsoft Learn, see flock_windows.go), so the
	// lock may still be held for a moment after the child has exited: retry for a bounded time.
	// A lock that is never released still fails the test.
	deadline := time.Now().Add(10 * time.Second)
	for {
		l, ok, err := TryAcquire(path)
		if err != nil {
			t.Fatalf("after the child exited: %v", err)
		}
		if ok {
			_ = l.Release()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("after the child exited: the operating system did not release its lock within 10s")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A blocked Acquire returns once the holder releases: the waiting (not fail-immediately) path of
// the lock, flock(2) without LOCK_NB on Unix and LockFileEx without LOCKFILE_FAIL_IMMEDIATELY on
// Windows.
func TestAcquireWaitsForRelease(t *testing.T) {
	skipUnsupported(t)
	path := filepath.Join(t.TempDir(), "x.lock")
	held, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		l, err := Acquire(path)
		if err == nil {
			err = l.Release()
		}
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("Acquire returned while the lock was held: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-got:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Acquire still waiting 10s after the holder released")
	}
}

// The holder note stays readable by other handles while the lock is held (on Windows the lock
// is mandatory for the bytes it covers, so it must not cover the note), and holder and note
// together do not grow the file past the note itself.
func TestHolderNoteReadableWhileHeld(t *testing.T) {
	skipUnsupported(t)
	path := filepath.Join(t.TempDir(), "x.lock")
	l, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Release() }()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the lock file while it is held: %v", err)
	}
	if !strings.HasPrefix(string(b), "pid ") || !strings.HasSuffix(string(b), "\n") || len(b) > 81 {
		t.Errorf("lock file content %q", b)
	}
}

// Without a file lock the package refuses rather than pretending to lock.
func TestUnsupportedRefuses(t *testing.T) {
	if Supported {
		t.Skip("this platform has a file lock")
	}
	if _, err := Acquire(filepath.Join(t.TempDir(), "x.lock")); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Acquire: %v, want ErrUnsupported", err)
	}
}
