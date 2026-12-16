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
// active jobs, and, with the in-memory queue, the queue itself. It is saved as one file so the
// two can never disagree. With an external queue (PostgreSQL, ADR-0002) Queue is absent: the jobs
// live in the database and only the stream state is in the file.
type State struct {
	Version  int                    `json:"version"`
	Schedule string                 `json:"schedule"`
	Streams  map[string]StreamState `json:"streams"`
	Queue    *queue.Snapshot        `json:"queue,omitempty"`
}

// SaveState writes the scheduler's stream state and, when q is not nil, the queue snapshot to
// path atomically. Pass a nil q when the queue is external (it persists itself).
func SaveState(path string, s *Scheduler, q *queue.Memory) error {
	st := State{Version: StateVersion, Schedule: s.cfg.Spec.Name, Streams: s.States()}
	if q != nil {
		snap := q.Snapshot()
		st.Queue = &snap
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(b, '\n'))
}

// LoadState reads a state file written by SaveState with the in-memory queue. A missing file is
// a fresh start: no stream state and an empty queue. A state file written for another schedule,
// or by a scheduler with an external queue, is rejected.
func LoadState(path, schedule string, b queue.Backoff) (map[string]StreamState, *queue.Memory, error) {
	st, err := readState(path, schedule)
	if err != nil {
		return nil, nil, err
	}
	if st == nil {
		return map[string]StreamState{}, queue.NewMemory(b), nil
	}
	if st.Queue == nil {
		return nil, nil, fmt.Errorf("scheduler: state %s was written with an external (PostgreSQL) queue; "+
			"use the same --queue-dsn-env, or a new store", path)
	}
	q, err := queue.Restore(*st.Queue, b)
	if err != nil {
		return nil, nil, fmt.Errorf("scheduler: state %s: %w", path, err)
	}
	return st.Streams, q, nil
}

// LoadStreams reads only the stream state, for a scheduler whose queue is external. A missing
// file is a fresh start. A state file that holds unfinished jobs of an in-memory queue is
// rejected: those jobs would be lost silently, and the streams would wait for them for ever.
func LoadStreams(path, schedule string) (map[string]StreamState, error) {
	st, err := readState(path, schedule)
	if err != nil {
		return nil, err
	}
	if st == nil {
		return map[string]StreamState{}, nil
	}
	if st.Queue != nil {
		for _, j := range st.Queue.Jobs {
			if j.Active() {
				return nil, fmt.Errorf("scheduler: state %s holds unfinished jobs of the file-backed queue (e.g. %s); "+
					"finish them without --queue-dsn-env first, or use a new store", path, j.ID)
			}
		}
	}
	return st.Streams, nil
}

// readState decodes and checks a state file; nil without error when it does not exist.
func readState(path, schedule string) (*State, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st State
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&st); err != nil {
		return nil, fmt.Errorf("scheduler: state %s: %w", path, err)
	}
	if st.Version != StateVersion {
		return nil, fmt.Errorf("scheduler: state %s: version %d, want %d", path, st.Version, StateVersion)
	}
	if st.Schedule != schedule {
		return nil, fmt.Errorf("scheduler: state %s belongs to schedule %q, not %q", path, st.Schedule, schedule)
	}
	if st.Streams == nil {
		st.Streams = map[string]StreamState{}
	}
	return &st, nil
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
