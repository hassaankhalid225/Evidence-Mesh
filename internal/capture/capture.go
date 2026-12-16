// Package capture stores raw provider responses content-addressed by SHA-256.
//
// Every byte a collector receives is kept exactly as received, so a finding can always be traced
// back to the original response, and an independent expert can re-run normalisation themselves.
package capture

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Store is a content-addressed blob store.
type Store interface {
	// Put stores data and returns its lowercase hex SHA-256. Storing the same bytes twice is a no-op.
	Put(data []byte) (string, error)
	// Get returns the bytes for a digest, verifying the digest on read.
	Get(digest string) ([]byte, error)
	// List returns all digests in ascending order.
	List() ([]string, error)
}

// ErrNotFound is returned by Get for unknown digests.
var ErrNotFound = errors.New("capture: not found")

// ErrCorrupt is returned when stored bytes no longer match their digest.
var ErrCorrupt = errors.New("capture: stored bytes do not match digest")

// Digest returns the lowercase hex SHA-256 of data.
func Digest(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// Memory is an in-memory Store for tests and offline runs.
type Memory struct {
	mu sync.RWMutex
	m  map[string][]byte
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory { return &Memory{m: map[string][]byte{}} }

func (s *Memory) Put(data []byte) (string, error) {
	d := Digest(data)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[d]; !ok {
		s.m[d] = append([]byte(nil), data...)
	}
	return d, nil
}

func (s *Memory) Get(digest string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.m[digest]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, digest)
	}
	if Digest(b) != digest {
		return nil, fmt.Errorf("%w: %s", ErrCorrupt, digest)
	}
	return append([]byte(nil), b...), nil
}

func (s *Memory) List() ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.m))
	for d := range s.m {
		out = append(out, d)
	}
	sort.Strings(out)
	return out, nil
}

// Dir is a filesystem Store laid out as <root>/<d[0:2]>/<d>. Files are written atomically
// (temp file + rename) and made read-only.
type Dir struct{ Root string }

func (s Dir) path(d string) string { return filepath.Join(s.Root, d[:2], d) }

func validDigest(d string) bool {
	if len(d) != 64 {
		return false
	}
	_, err := hex.DecodeString(d)
	return err == nil
}

func (s Dir) Put(data []byte) (string, error) {
	d := Digest(data)
	p := s.path(d)
	if _, err := os.Stat(p); err == nil {
		return d, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return "", fmt.Errorf("capture: mkdir: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("capture: temp: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("capture: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("capture: close: %w", err)
	}
	if err := os.Chmod(tmp.Name(), 0o400); err != nil {
		return "", fmt.Errorf("capture: chmod: %w", err)
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return "", fmt.Errorf("capture: rename: %w", err)
	}
	return d, nil
}

func (s Dir) Get(digest string) ([]byte, error) {
	if !validDigest(digest) {
		return nil, fmt.Errorf("capture: invalid digest %q", digest)
	}
	b, err := os.ReadFile(s.path(digest))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, digest)
	}
	if err != nil {
		return nil, fmt.Errorf("capture: read: %w", err)
	}
	if Digest(b) != digest {
		return nil, fmt.Errorf("%w: %s", ErrCorrupt, digest)
	}
	return b, nil
}

func (s Dir) List() ([]string, error) {
	var out []string
	err := filepath.WalkDir(s.Root, func(p string, de os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if !de.IsDir() && validDigest(de.Name()) {
			out = append(out, de.Name())
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// ErrReadOnly is returned by Put on a read-only store.
var ErrReadOnly = errors.New("capture: read-only store")

// FS is a read-only Store over a file system laid out like Dir (<d[0:2]>/<d> at its root): a
// pack's captures/ directory read through os.DirFS, or inside the in-memory copy of a ZIP archive
// (internal/packzip). Get re-hashes on every read, as Dir does; List lists every file whose name
// is a digest, wherever it sits, as Dir does, so a misplaced capture still shows up.
type FS struct{ FS fs.FS }

// Put always fails: an FS store is read-only.
func (s FS) Put([]byte) (string, error) { return "", ErrReadOnly }

func (s FS) Get(digest string) ([]byte, error) {
	if !validDigest(digest) {
		return nil, fmt.Errorf("capture: invalid digest %q", digest)
	}
	b, err := fs.ReadFile(s.FS, digest[:2]+"/"+digest)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, digest)
	}
	if err != nil {
		return nil, fmt.Errorf("capture: read: %w", err)
	}
	if Digest(b) != digest {
		return nil, fmt.Errorf("%w: %s", ErrCorrupt, digest)
	}
	return b, nil
}

func (s FS) List() ([]string, error) {
	var out []string
	err := fs.WalkDir(s.FS, ".", func(_ string, de fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !de.IsDir() && validDigest(de.Name()) {
			out = append(out, de.Name())
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}
