package drift

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
)

// LedgerFile is a ledger file that several writers (goroutines or processes) append to safely
// (ADR-0014). Every change runs under an exclusive lock on <ledger>.lock and starts by reading the
// file again and verifying it completely (ReadJSONL: hash chain, sequence numbers and replay), so
// an append always extends the current head, never a stale copy held in memory; the result is
// written atomically before the lock is released.
//
// It also remembers the last entry it has seen. If the file no longer contains that entry at that
// position (someone replaced or rewrote the ledger rather than extending it), every later change
// is refused with ErrLedgerRewritten instead of silently continuing a different history.
type LedgerFile struct {
	path   string
	policy Policy

	mu   sync.Mutex
	seen int    // entries this writer has seen
	head string // hash of entry seen-1
}

// ErrLedgerRewritten is returned when the ledger file does not extend what this writer has seen.
var ErrLedgerRewritten = errors.New("drift: the ledger file no longer extends the entries this process has seen (it was replaced or rewritten); refusing to append")

// LockPath is the lock file of the ledger at ledgerPath. It sits next to the ledger and is never
// part of a pack: period packs copy only the ledger and the runs it lists.
func LockPath(ledgerPath string) string { return ledgerPath + ".lock" }

// OpenLedgerFile reads and verifies the ledger at path (a missing file is an empty ledger with
// policy p) and returns it with a LedgerFile for later changes.
func OpenLedgerFile(path string, p Policy) (*LedgerFile, *Ledger, error) {
	f := &LedgerFile{path: path, policy: p}
	l, err := f.Update(func(*Ledger) error { return nil })
	if err != nil {
		return nil, nil, err
	}
	return f, l, nil
}

// Path is the ledger file's path.
func (f *LedgerFile) Path() string { return f.path }

// Update locks the ledger, reads and verifies it, checks that it extends what this writer has
// seen, and calls fn with it. fn may only append (Ledger.Append). If it appended entries, the
// ledger is saved before the lock is released. The ledger as it was saved (or read) is returned.
// An error from fn leaves the file unchanged.
func (f *LedgerFile) Update(fn func(*Ledger) error) (*Ledger, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(f.path), 0o750); err != nil {
		return nil, err
	}
	lock, err := filelock.Acquire(LockPath(f.path))
	if err != nil {
		return nil, fmt.Errorf("ledger lock: %w", err)
	}
	defer func() { _ = lock.Release() }()

	l, err := LoadFile(f.path, f.policy)
	if err != nil {
		return nil, err
	}
	if n := len(l.Entries); n < f.seen || (f.seen > 0 && l.Entries[f.seen-1].Hash != f.head) {
		return nil, fmt.Errorf("%w (had seen %d entries, head %.16s…; the file has %d)", ErrLedgerRewritten, f.seen, f.head, n)
	}
	n0, head0 := len(l.Entries), ""
	if n0 > 0 {
		head0 = l.Entries[n0-1].Hash
	}
	if err := fn(l); err != nil {
		return nil, err
	}
	n := len(l.Entries)
	if n < n0 || (n0 > 0 && l.Entries[n0-1].Hash != head0) {
		return nil, errors.New("drift: a ledger update may only append entries")
	}
	if n > n0 {
		if err := l.SaveFile(f.path); err != nil {
			return nil, err
		}
	}
	f.seen = n
	if n > 0 {
		f.head = l.Entries[n-1].Hash
	}
	return l, nil
}

// Append appends one observation under the lock (see Update) and returns the new entry.
func (f *LedgerFile) Append(o Observation) (Entry, error) {
	var e Entry
	_, err := f.Update(func(l *Ledger) error {
		var err error
		e, err = l.Append(o)
		return err
	})
	return e, err
}
