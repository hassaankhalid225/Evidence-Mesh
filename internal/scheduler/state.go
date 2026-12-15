package scheduler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
)

// StateVersion is the format version of State.
const StateVersion = 1

// State is everything the scheduler needs to survive a restart: each stream's next slot and
// active jobs, and the queue itself. It is saved as one file so the two can never disagree.
type State struct {
	Version  int                    `json:"version"`
	Schedule string                 `json:"schedule"`
	Streams  map[string]StreamState `json:"streams"`
	Queue    queue.Snapshot         `json:"queue"`
}

// SaveState writes the scheduler's stream state and the queue snapshot to path atomically.
func SaveState(path string, s *Scheduler, q *queue.Memory) error {
	st := State{Version: StateVersion, Schedule: s.cfg.Spec.Name, Streams: s.States(), Queue: q.Snapshot()}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(b, '\n'))
}

// LoadState reads a state file written by SaveState. A missing file is a fresh start: no stream
// state and an empty queue. A state file written for another schedule is rejected.
func LoadState(path, schedule string, b queue.Backoff) (map[string]StreamState, *queue.Memory, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]StreamState{}, queue.NewMemory(b), nil
	}
	if err != nil {
		return nil, nil, err
	}
	var st State
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&st); err != nil {
		return nil, nil, fmt.Errorf("scheduler: state %s: %w", path, err)
	}
	if st.Version != StateVersion {
		return nil, nil, fmt.Errorf("scheduler: state %s: version %d, want %d", path, st.Version, StateVersion)
	}
	if st.Schedule != schedule {
		return nil, nil, fmt.Errorf("scheduler: state %s belongs to schedule %q, not %q", path, st.Schedule, schedule)
	}
	q, err := queue.Restore(st.Queue, b)
	if err != nil {
		return nil, nil, fmt.Errorf("scheduler: state %s: %w", path, err)
	}
	if st.Streams == nil {
		st.Streams = map[string]StreamState{}
	}
	return st.Streams, q, nil
}

// writeFileAtomic writes data to a temporary file next to path, syncs it and renames it over
// path, so a reader sees the old or the new state, never a partial file.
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
