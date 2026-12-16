package drift

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"sync"

	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
)

// LedgerFile is a ledger file that several writers (goroutines or processes) append to safely
// (ADR-0014). Every change runs under an exclusive lock on <ledger>.lock and starts by reading the
// file again and verifying it, so an append always extends the current head, never a stale copy
// held in memory; the result is written atomically before the lock is released.
//
// It also remembers the last entry it has seen. If the file no longer contains that entry at that
// position (someone replaced or rewrote the ledger rather than extending it), every later change
// is refused with ErrLedgerRewritten instead of silently continuing a different history.
//
// Verification is incremental (ADR-0014, "Incremental verification"). After a successful change
// the LedgerFile keeps the verified prefix in memory: its replayed ledger, its length in bytes and
// the SHA-256 of those bytes, which are exactly the canonical serialisation of its entries. The
// next change hashes the first length bytes of the file and, if they are unchanged, verifies only
// the bytes after them, continuing the cached replay with the same code ReadJSONL uses. Any other
// outcome (the file is shorter, the prefix hash differs, a new line does not verify or is not
// canonical) drops the cache and verifies the whole file as before, so every ledger the full
// verification refuses is still refused, with the same error. Entries a change appends are
// verified the same way against the cached state before they are written.
type LedgerFile struct {
	path   string
	policy Policy

	mu    sync.Mutex
	seen  int    // entries this writer has seen
	head  string // hash of entry seen-1
	cache *verifiedPrefix

	fullReplays int // full verifications of a non-empty file (tests)
}

// verifiedPrefix is the part of the ledger file the last change verified or wrote.
type verifiedPrefix struct {
	l      *Ledger  // replay of the prefix; private: fn and callers only get copies (see view)
	size   int      // bytes
	digest [32]byte // SHA-256 of the prefix, which is canonical: l.WriteJSONL writes exactly it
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
// seen, and calls fn with it. fn may only append (Ledger.Append) and must not modify existing
// entries. If it appended entries, they are verified against the ledger read and the ledger is
// saved before the lock is released. The ledger as it was saved (or read) is returned, as
// LoadFile would read it; its existing entries are shared and must not be modified either. An
// error from fn leaves the file unchanged.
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

	data, err := os.ReadFile(f.path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return nil, err
	}
	v, ok := f.extendCache(data)
	if !ok {
		f.cache = nil
		if v, err = f.verifyFull(data, missing); err != nil {
			return nil, err
		}
	}
	l := v.l
	if n := len(l.Entries); n < f.seen || (f.seen > 0 && l.Entries[f.seen-1].Hash != f.head) {
		f.cache = nil
		return nil, fmt.Errorf("%w (had seen %d entries, head %.16s…; the file has %d)", ErrLedgerRewritten, f.seen, f.head, n)
	}
	n0, head0 := len(l.Entries), ""
	if n0 > 0 {
		head0 = l.Entries[n0-1].Hash
	}
	// fn works on a copy (its own tracker and entry slice), so nothing it does reaches l.
	w := &Ledger{Entries: append([]Entry(nil), l.Entries...), Tracker: l.Tracker.Clone()}
	keep := func() { // l is unchanged and describes the file as it is on disk
		if v.onDisk && n0 > 0 {
			f.cache = &verifiedPrefix{l: l, size: len(v.base), digest: sum(v.h)}
		}
	}
	if err := fn(w); err != nil {
		keep()
		return nil, err
	}
	n := len(w.Entries)
	if n < n0 || (n0 > 0 && w.Entries[n0-1].Hash != head0) {
		keep()
		return nil, errors.New("drift: a ledger update may only append entries")
	}
	if n > n0 {
		// Verify the new entries exactly as a reader of the saved file will: their canonical lines,
		// continuing the replay of the verified ledger. Only then write them.
		var nb bytes.Buffer
		if err := (&Ledger{Entries: w.Entries[n0:]}).WriteJSONL(&nb); err != nil {
			f.cache = nil
			return nil, err
		}
		if err := appendVerified(l, nb.Bytes(), n0); err != nil {
			f.cache = nil
			return nil, fmt.Errorf("drift: refusing to save appended entries that do not verify: %w", err)
		}
		if err := writeFileAtomic(f.path, v.base, nb.Bytes()); err != nil {
			f.cache = nil
			return nil, err
		}
		v.h.Write(nb.Bytes())
		f.cache = &verifiedPrefix{l: l, size: len(v.base) + nb.Len(), digest: sum(v.h)}
	} else {
		f.cache = nil
		keep()
	}
	f.seen = n
	if n > 0 {
		f.head = l.Entries[n-1].Hash
	}
	return view(l), nil
}

// verified is a ledger read under the lock: its replay, the canonical bytes a save starts with,
// and a SHA-256 hasher that has consumed exactly those bytes.
type verified struct {
	l      *Ledger
	base   []byte
	h      hash.Hash
	onDisk bool // base is byte for byte the file as read
}

// extendCache verifies the file incrementally: the cached prefix must be unchanged (same SHA-256
// over the same number of leading bytes), and the bytes after it must verify as a continuation of
// the cached replay and be canonical. ok false means the full verification must run; the cache
// may then have been changed and must be dropped.
func (f *LedgerFile) extendCache(data []byte) (v verified, ok bool) {
	c := f.cache
	if c == nil || len(data) < c.size {
		return verified{}, false
	}
	h := sha256.New()
	h.Write(data[:c.size])
	if sum(h) != c.digest {
		return verified{}, false
	}
	if tail := data[c.size:]; len(tail) > 0 {
		if appendVerified(c.l, tail, len(c.l.Entries)) != nil {
			return verified{}, false
		}
		h.Write(tail)
	}
	return verified{l: c.l, base: data, h: h, onDisk: true}, true
}

// verifyFull reads and verifies the whole file (ReadJSONL), as before ADR-0014's incremental
// verification and as every reader outside LedgerFile does.
func (f *LedgerFile) verifyFull(data []byte, missing bool) (verified, error) {
	if len(data) > 0 {
		f.fullReplays++
	}
	var l *Ledger
	var err error
	if missing {
		l, err = NewLedger(f.policy)
	} else {
		l, err = ReadJSONL(bytes.NewReader(data))
	}
	if err != nil {
		return verified{}, err
	}
	var buf bytes.Buffer
	if err := l.WriteJSONL(&buf); err != nil {
		return verified{}, err
	}
	h := sha256.New()
	h.Write(buf.Bytes())
	return verified{l: l, base: buf.Bytes(), h: h, onDisk: bytes.Equal(buf.Bytes(), data)}, nil
}

// appendVerified verifies b, the ledger lines after the n0 entries of l, with the same code as
// ReadJSONL, appends them to l and requires them to be canonical: exactly the lines WriteJSONL
// writes for the entries they produced. On an error l must be discarded.
func appendVerified(l *Ledger, b []byte, n0 int) error {
	if _, err := readEntries(l, bytes.NewReader(b), n0); err != nil {
		return err
	}
	var c bytes.Buffer
	if err := (&Ledger{Entries: l.Entries[n0:]}).WriteJSONL(&c); err != nil {
		return err
	}
	if !bytes.Equal(c.Bytes(), b) {
		return errors.New("drift: ledger lines are not in canonical form")
	}
	return nil
}

// view is a copy of l for a caller: the entry slice is capped (appending to it never writes into
// l's array) and the tracker is a deep copy.
func view(l *Ledger) *Ledger {
	n := len(l.Entries)
	return &Ledger{Entries: l.Entries[:n:n], Tracker: l.Tracker.Clone()}
}

func sum(h hash.Hash) (d [32]byte) {
	copy(d[:], h.Sum(nil))
	return d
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
