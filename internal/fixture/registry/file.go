package registry

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
)

// FileName is the registry file of a run store: <store>/fixtures.jsonl.
const FileName = "fixtures.jsonl"

// maxFileBytes bounds the registry file read into memory (about 100,000 entries).
const maxFileBytes = 64 << 20

// File is a Registry kept in a JSON Lines file, one Entry per line in registration order.
//
//   - Register takes the exclusive lock <path>.lock (ADR-0014, internal/filelock), re-reads and
//     checks the whole file, and writes the new file atomically (temporary file, fsync, rename),
//     so concurrent processes on one store never lose or duplicate an entry, and a reader never
//     sees half a line. On platforms without a file lock Register refuses (filelock.ErrUnsupported).
//   - Reading needs no lock: a reader sees the file before or after a rename, never between.
//   - A file that does not read as valid entries with unique (name, version) is an error for
//     every operation (fail closed): a registry that cannot be trusted refuses rather than
//     guesses. A missing file is an empty registry.
type File struct{ path string }

var _ Registry = (*File)(nil)

// NewFile returns the registry kept at path (created on the first Register).
func NewFile(path string) *File { return &File{path: path} }

// InStore returns the registry of the run store at root.
func InStore(root string) *File { return NewFile(filepath.Join(root, FileName)) }

// Path is the registry file's path.
func (f *File) Path() string { return f.path }

// read returns the entries in file order. A missing file is empty.
func (f *File) read() ([]Entry, error) {
	fh, err := os.Open(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fixture registry: %w", err)
	}
	defer func() { _ = fh.Close() }()
	b, err := io.ReadAll(io.LimitReader(fh, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("fixture registry: %w", err)
	}
	if len(b) > maxFileBytes {
		return nil, corrupt("%s is larger than %d bytes", f.path, maxFileBytes)
	}
	return parseFile(f.path, b)
}

// parseFile decodes the registry file strictly: one JSON object per line, known fields only,
// every line newline-terminated, entries valid and (name, version) unique.
func parseFile(path string, b []byte) ([]Entry, error) {
	if len(b) > 0 && b[len(b)-1] != '\n' {
		return nil, corrupt("%s: last line is not complete", path)
	}
	var out []Entry
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 4096), maxFileBytes)
	for line := 1; sc.Scan(); line++ {
		dec := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		dec.DisallowUnknownFields()
		var e Entry
		if err := dec.Decode(&e); err != nil {
			return nil, corrupt("%s line %d: %v", path, line, err)
		}
		if dec.More() {
			return nil, corrupt("%s line %d: more than one value", path, line)
		}
		if err := Validate(e); err != nil {
			return nil, corrupt("%s line %d: %v", path, line, err)
		}
		if seen[e.ID()] {
			return nil, corrupt("%s line %d: %s registered twice", path, line, e.ID())
		}
		seen[e.ID()] = true
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		return nil, corrupt("%s: %v", path, err)
	}
	return out, nil
}

// corruptError is a registry file that does not read as valid entries; errors.Is(err, ErrCorrupt).
type corruptError struct{ msg string }

func (e *corruptError) Error() string        { return "fixture registry: " + e.msg }
func (e *corruptError) Is(target error) bool { return target == ErrCorrupt }

func corrupt(format string, a ...any) error {
	return &corruptError{fmt.Sprintf(format, a...)}
}

func marshalFile(es []Entry) ([]byte, error) {
	var buf bytes.Buffer
	for _, e := range es {
		b, err := json.Marshal(e)
		if err != nil {
			return nil, err
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

// Register implements Registry.
func (f *File) Register(_ context.Context, e Entry) (Entry, bool, error) {
	if err := Validate(e); err != nil {
		return Entry{}, false, err
	}
	lock, err := filelock.Acquire(f.path + ".lock")
	if err != nil {
		return Entry{}, false, fmt.Errorf("fixture registry: %w", err)
	}
	defer func() { _ = lock.Release() }()
	es, err := f.read()
	if err != nil {
		return Entry{}, false, err
	}
	var existing *Entry
	for i := range es {
		if es[i].ID() == e.ID() {
			existing = &es[i]
		}
	}
	stored, created, err := Decide(existing, e)
	if !created {
		return stored, false, err
	}
	b, err := marshalFile(append(es, e))
	if err != nil {
		return Entry{}, false, err
	}
	if err := writeAtomic(f.path, b); err != nil {
		return Entry{}, false, err
	}
	return stored, true, nil
}

// Get implements Registry.
func (f *File) Get(_ context.Context, name, version string) (Entry, error) {
	es, err := f.read()
	if err != nil {
		return Entry{}, err
	}
	for _, e := range es {
		if e.Name == name && e.Version == version {
			return e, nil
		}
	}
	return Entry{}, ErrNotFound
}

// List implements Registry.
func (f *File) List(context.Context) ([]Entry, error) {
	es, err := f.read()
	if err != nil {
		return nil, err
	}
	out := append([]Entry{}, es...)
	SortEntries(out)
	return out, nil
}

// writeAtomic replaces path with b (mode 0600) via a synced temporary file in the same directory.
func writeAtomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".fixtures-*")
	if err != nil {
		return fmt.Errorf("fixture registry: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }() // a no-op after the rename
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fixture registry: %w", err)
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fixture registry: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fixture registry: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("fixture registry: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("fixture registry: %w", err)
	}
	return nil
}
