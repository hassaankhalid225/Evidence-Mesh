package filelock

import (
	"bufio"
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
		t.Skip("no flock(2) on this platform")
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
	l, ok, err := TryAcquire(path)
	if err != nil || !ok {
		t.Fatalf("after the child exited: ok %v err %v", ok, err)
	}
	_ = l.Release()
}
