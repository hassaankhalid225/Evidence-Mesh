package registry

import (
	"context"
	"sync"
)

// Memory is an in-process Registry.
type Memory struct {
	mu      sync.Mutex
	entries map[string]Entry // by ID
}

var _ Registry = (*Memory)(nil)

// NewMemory returns an empty in-memory registry.
func NewMemory() *Memory { return &Memory{entries: map[string]Entry{}} }

// Register implements Registry.
func (m *Memory) Register(_ context.Context, e Entry) (Entry, bool, error) {
	if err := Validate(e); err != nil {
		return Entry{}, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var existing *Entry
	if x, ok := m.entries[e.ID()]; ok {
		existing = &x
	}
	stored, created, err := Decide(existing, e)
	if created {
		m.entries[e.ID()] = e
	}
	return stored, created, err
}

// Get implements Registry.
func (m *Memory) Get(_ context.Context, name, version string) (Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[name+"@"+version]
	if !ok {
		return Entry{}, ErrNotFound
	}
	return e, nil
}

// List implements Registry.
func (m *Memory) List(context.Context) ([]Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Entry, 0, len(m.entries))
	for _, e := range m.entries {
		out = append(out, e)
	}
	SortEntries(out)
	return out, nil
}
