package auditlog

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// Store keeps one organisation's audit log. Implementations: Memory, File and pgaudit. Every
// implementation passes the conformance suite in audittest.
type Store interface {
	// Org is the organisation whose log this is.
	Org() string
	// Append stores e as the next entry: it sets e.Seq to the current size and e.Org to Org(),
	// stores the entry durably (File: written and fsync'd; PostgreSQL: committed) and returns it.
	// Concurrent appends from any number of goroutines, and for File and PostgreSQL any number of
	// processes, each get their own consecutive seq. An entry that does not validate is refused.
	Append(ctx context.Context, e Entry) (Entry, error)
	// Entries returns up to limit entries starting at seq from, in seq order (limit <= 0: all of
	// them from from). Every returned entry has been checked: valid, canonical, its seq is its
	// position and its org is Org().
	Entries(ctx context.Context, from int64, limit int) ([]Entry, error)
	// Size returns the number of entries.
	Size(ctx context.Context) (int64, error)
}

// Errors.
var (
	// ErrFull is returned by Memory when it holds MaxMemoryEntries.
	ErrFull = errors.New("auditlog: the in-memory audit log is full; configure a file or PostgreSQL audit log")
	// ErrCorrupt is wrapped when stored entries do not read back as a valid, gap-free log.
	ErrCorrupt = errors.New("auditlog: the stored audit log is not a valid append-only log")
)

// MaxMemoryEntries caps a Memory store (about 50 MB at typical entry sizes).
const MaxMemoryEntries = 100_000

// prepare checks e for appending as entry seq of org: it sets both and validates.
func prepare(e Entry, org string, seq int64) (Entry, []byte, error) {
	e.Org, e.Seq = org, seq
	b, err := Encode(e)
	if err != nil {
		return Entry{}, nil, err
	}
	return e, b, nil
}

// Memory is an in-memory Store: for tests, and for emserver when no audit log is configured (its
// entries are lost when the process ends, and emserver says so at start).
type Memory struct {
	org string
	max int

	mu      sync.Mutex
	entries []Entry
}

// NewMemory returns an empty in-memory log for org (MaxMemoryEntries at most).
func NewMemory(org string) (*Memory, error) {
	if !ValidOrg(org) {
		return nil, fmt.Errorf("auditlog: %q is not an organisation ID", org)
	}
	return &Memory{org: org, max: MaxMemoryEntries}, nil
}

// Org implements Store.
func (m *Memory) Org() string { return m.org }

// Append implements Store.
func (m *Memory) Append(ctx context.Context, e Entry) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.entries) >= m.max {
		return Entry{}, ErrFull
	}
	e, _, err := prepare(e, m.org, int64(len(m.entries)))
	if err != nil {
		return Entry{}, err
	}
	m.entries = append(m.entries, cloneEntry(e))
	return e, nil
}

// Entries implements Store.
func (m *Memory) Entries(ctx context.Context, from int64, limit int) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return window(m.entries, from, limit), nil
}

// Size implements Store.
func (m *Memory) Size(ctx context.Context) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return int64(len(m.entries)), nil
}

// window returns copies of entries[from:from+limit].
func window(entries []Entry, from int64, limit int) []Entry {
	if from < 0 {
		from = 0
	}
	if from >= int64(len(entries)) {
		return []Entry{}
	}
	end := int64(len(entries))
	if limit > 0 && from+int64(limit) < end {
		end = from + int64(limit)
	}
	out := make([]Entry, 0, end-from)
	for _, e := range entries[from:end] {
		out = append(out, cloneEntry(e))
	}
	return out
}

func cloneEntry(e Entry) Entry {
	if e.Resources != nil {
		r := make(map[string]string, len(e.Resources))
		for k, v := range e.Resources {
			r[k] = v
		}
		e.Resources = r
	}
	if e.Change != nil {
		c := *e.Change
		e.Change = &c
	}
	return e
}
