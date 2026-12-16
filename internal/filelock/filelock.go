// Package filelock provides exclusive advisory file locks between processes (ADR-0014).
//
// On Linux, macOS and the BSDs a lock is flock(2) on a dedicated lock file, through
// syscall.Flock from the standard library. Locks belong to the open file description: two
// separate Acquire calls exclude each other even inside one process, and the operating system
// releases a lock when its holder closes the file or exits, so a crashed process never leaves a
// stale lock behind. Lock files are never deleted (deleting a lock file while another process
// waits on it would let two holders in); they are empty marker files apart from the holder note.
//
// On other platforms (Windows among them) the standard library offers no flock, and this package
// returns ErrUnsupported instead of pretending to lock: callers refuse to write shared state.
package filelock

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// ErrUnsupported is returned on platforms without flock(2).
var ErrUnsupported = errors.New("filelock: this platform has no flock(2); commands that write a run store, " +
	"its ledger or other shared state refuse to run here (use Linux or macOS; verification and read-only commands work everywhere)")

// Lock is a held exclusive lock. Release it with Release.
type Lock struct {
	f    *os.File
	path string
}

// Acquire takes the exclusive lock on path, creating the file (mode 0600) if needed, and waits
// as long as another holder keeps it.
func Acquire(path string) (*Lock, error) { return acquire(path, true) }

// TryAcquire takes the exclusive lock on path if it is free. ok is false, without an error, when
// another holder has it.
func TryAcquire(path string) (l *Lock, ok bool, err error) {
	l, err = acquire(path, false)
	if errors.Is(err, errBusy) {
		return nil, false, nil
	}
	return l, err == nil, err
}

var errBusy = errors.New("filelock: held by another holder")

func acquire(path string, wait bool) (*Lock, error) {
	if !Supported {
		return nil, ErrUnsupported
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("filelock: %w", err)
	}
	if err := lockFile(f, wait); err != nil {
		_ = f.Close()
		if errors.Is(err, errBusy) || errors.Is(err, ErrUnsupported) {
			return nil, err
		}
		return nil, fmt.Errorf("filelock: %s: %w", path, err)
	}
	l := &Lock{f: f, path: path}
	// A note for whoever is refused next: which process holds the lock. It is diagnostic only;
	// the lock itself is the flock, not this text.
	if err := f.Truncate(0); err == nil {
		_, _ = f.WriteAt([]byte("pid "+strconv.Itoa(os.Getpid())+" since "+time.Now().UTC().Format(time.RFC3339)+"\n"), 0)
	}
	return l, nil
}

// Release unlocks and closes the lock file. It is safe to call more than once.
func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := unlockFile(l.f)
	if cerr := l.f.Close(); err == nil {
		err = cerr
	}
	l.f = nil
	return err
}

// Holder returns the note the current (or last) holder wrote into the lock file, for messages
// such as "held by pid 123 since …"; empty when there is none.
func Holder(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(b))
	if len(s) > 80 || strings.ContainsAny(s, "\r\n\x00") {
		return ""
	}
	return s
}
