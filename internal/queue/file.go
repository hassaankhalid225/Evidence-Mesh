package queue

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// SnapshotVersion is the format version of Snapshot.
const SnapshotVersion = 1

// Snapshot is the persistent form of a Memory queue. Jobs are sorted by RunAt, then ID, so the
// same queue state always serialises to the same bytes.
type Snapshot struct {
	Version int   `json:"version"`
	Seq     int   `json:"seq"`
	Jobs    []Job `json:"jobs"`
}

// Snapshot returns a consistent copy of the queue state.
func (m *Memory) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Snapshot{Version: SnapshotVersion, Seq: m.seq, Jobs: m.sortedLocked()}
}

// Restore builds a queue from a snapshot. Leases in the snapshot are kept: a lease that has
// expired by the next Lease call makes its job leasable again, as after a worker crash.
func Restore(s Snapshot, b Backoff) (*Memory, error) {
	if s.Version != SnapshotVersion {
		return nil, fmt.Errorf("queue: snapshot version %d, want %d", s.Version, SnapshotVersion)
	}
	m := NewMemory(b)
	m.seq = s.Seq
	for i := range s.Jobs {
		j := copyJob(&s.Jobs[i])
		j.Payload = compact(j.Payload)
		if err := checkRestored(j); err != nil {
			return nil, err
		}
		if _, dup := m.jobs[j.ID]; dup {
			return nil, fmt.Errorf("%w: %s", ErrDuplicate, j.ID)
		}
		m.jobs[j.ID] = &j
	}
	return m, nil
}

func checkRestored(j Job) error {
	switch {
	case j.ID == "" || j.Kind == "":
		return errors.New("queue: snapshot job without ID or kind")
	case j.State != Pending && j.State != Leased && j.State != Done && j.State != Failed:
		return fmt.Errorf("queue: snapshot job %s has unknown state %q", j.ID, j.State)
	case j.MaxAttempts < 1 || j.Attempts < 0:
		return fmt.Errorf("queue: snapshot job %s has invalid attempts", j.ID)
	}
	return nil
}

// SaveFile writes the queue snapshot to path atomically (temporary file, then rename).
func (m *Memory) SaveFile(path string) error {
	b, err := json.MarshalIndent(m.Snapshot(), "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(b, '\n'))
}

// LoadFile reads a snapshot written by SaveFile. A missing file is an empty queue.
func LoadFile(path string, b Backoff) (*Memory, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return NewMemory(b), nil
	}
	if err != nil {
		return nil, err
	}
	var s Snapshot
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("queue: %s: %w", path, err)
	}
	return Restore(s, b)
}

// writeFileAtomic writes data to a temporary file in path's directory, syncs it and renames it
// over path, so a reader sees either the old or the new content, never a partial file.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // no-op after a successful rename
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
