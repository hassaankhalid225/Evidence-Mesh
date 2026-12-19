package alert

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
)

// The routes file as a store (ADR-0023): the HTTP API lists, creates, edits and deletes routes in
// the same YAML file `emctl alerts --routes` and `emctl schedule --routes` read. Every change is a
// read-modify-write of the whole file under the exclusive lock <file>.lock (internal/filelock,
// ADR-0014; flock(2) or LockFileEx on Windows), written to a temporary file in the same directory,
// fsync'd and renamed over the old one, so a reader sees the old file or the new one, never half
// of one, and two writers never lose each other's change. The file is rewritten in a fixed form:
// comments and formatting a person added by hand are not kept.

// MaxRoutes caps the routes one file may hold.
const MaxRoutes = 200

// MaxRoutesFileBytes caps the size of a routes file read by the store.
const MaxRoutesFileBytes = 1 << 20

// ErrNoSuchRoute is returned by the store's callers when a route name is not in the file.
var ErrNoSuchRoute = errors.New("alert: no such route")

// ReadRoutesFile reads a routes file for the store. A missing file is an empty set of routes, and
// a file with no routes is accepted (LoadRoutes, for delivery, refuses both).
func ReadRoutesFile(path string) (*Routes, error) {
	f, err := os.Open(filepath.Clean(path))
	if errors.Is(err, os.ErrNotExist) {
		return &Routes{Version: RoutesVersion, Routes: []Route{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("alert: routes: %w", err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, MaxRoutesFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("alert: routes: %w", err)
	}
	if len(b) > MaxRoutesFileBytes {
		return nil, fmt.Errorf("alert: routes %s is larger than %d bytes", path, MaxRoutesFileBytes)
	}
	var r Routes
	if len(bytes.TrimSpace(b)) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(b))
		dec.KnownFields(true)
		if err := dec.Decode(&r); err != nil {
			return nil, fmt.Errorf("alert: routes %s: %w", path, err)
		}
	} else {
		r.Version = RoutesVersion
	}
	if r.Routes == nil {
		r.Routes = []Route{}
	}
	if err := r.check(true); err != nil {
		return nil, fmt.Errorf("alert: routes %s: %w", path, err)
	}
	return &r, nil
}

// MarshalRoutes renders routes as a routes file.
func MarshalRoutes(r *Routes) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("# Alert routes (docs/architecture/ALERTS.md). Written by the EvidenceMesh API; edits by hand are\n" +
		"# kept only until the next change through the API rewrites the file.\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(r); err != nil {
		return nil, fmt.Errorf("alert: routes: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("alert: routes: %w", err)
	}
	return b.Bytes(), nil
}

// UpdateRoutesFile applies change to the routes file at path under its lock and writes the result
// atomically. change sees the current routes (empty when the file is missing); if it returns an
// error nothing is written. The result is checked as a whole before it is written.
func UpdateRoutesFile(path string, change func(*Routes) error) (*Routes, error) {
	l, err := filelock.Acquire(path + ".lock")
	if err != nil {
		return nil, fmt.Errorf("alert: routes: %w", err)
	}
	defer func() { _ = l.Release() }()
	r, err := ReadRoutesFile(path)
	if err != nil {
		return nil, err
	}
	if err := change(r); err != nil {
		return nil, err
	}
	if err := r.check(true); err != nil {
		return nil, fmt.Errorf("alert: routes: %w", err)
	}
	b, err := MarshalRoutes(r)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(path, b); err != nil {
		return nil, err
	}
	return r, nil
}

// writeFileAtomic replaces path with b (mode 0600) via a temporary file in the same directory.
func writeFileAtomic(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".routes-*")
	if err != nil {
		return fmt.Errorf("alert: routes: %w", err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // a no-op after the rename
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("alert: routes: %w", err)
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return fmt.Errorf("alert: routes: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("alert: routes: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("alert: routes: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("alert: routes: %w", err)
	}
	return nil
}
