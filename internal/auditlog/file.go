package auditlog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
)

// File is a Store in an append-only JSON Lines file: one entry's canonical JSON per line, in seq
// order. Appends take an exclusive file lock (<path>.lock, internal/filelock), so several
// processes can share one file; each line is written with one write(2) to a file opened with
// O_APPEND and fsync'd before Append returns, so an acknowledged entry survives a crash.
//
// The whole file is read and checked when it is opened (every line canonical and valid, seq
// equal to the line's position, the store's organisation). Later, new complete lines written by
// other processes are read and checked the same way; a file that shrank or whose already-read
// part no longer ends where it did is refused with ErrCorrupt. Edits inside the part already read
// are not looked for on every request (that would mean reading the whole file each time): they
// are what the signed tree heads and the consistency checks of an export detect (ADR-0021).
//
// A torn last line (a crash in the middle of a write) is refused when the file is opened, with
// the line number; the operator removes the incomplete line by hand. Nothing is ever rewritten by
// this code.
type File struct {
	path, org string

	mu      sync.Mutex
	entries []Entry
	read    int64 // bytes of the file read and checked (always the end of a complete line)
	// failed is set when a write did not complete: the file may end in a partial line this
	// process wrote, so every later call fails closed until the store is opened again.
	failed error
}

var _ Store = (*File)(nil)

// OpenFile opens (creating if missing, mode 0600, with its directory 0750) the audit log file at
// path for organisation org and checks all of it.
func OpenFile(path, org string) (*File, error) {
	if !ValidOrg(org) {
		return nil, fmt.Errorf("auditlog: %q is not an organisation ID", org)
	}
	f := &File{path: filepath.Clean(path), org: org}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o750); err != nil {
		return nil, fmt.Errorf("auditlog: %w", err)
	}
	lock, err := filelock.Acquire(f.lockPath())
	if err != nil {
		return nil, fmt.Errorf("auditlog: lock: %w", err)
	}
	defer func() { _ = lock.Release() }()
	h, err := os.OpenFile(f.path, os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("auditlog: %w", err)
	}
	_ = h.Close()
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.refresh(true); err != nil {
		return nil, err
	}
	return f, nil
}

// Path is the log file's path.
func (f *File) Path() string { return f.path }

func (f *File) lockPath() string { return f.path + ".lock" }

// Org implements Store.
func (f *File) Org() string { return f.org }

// refresh reads the lines appended since the last read and checks them. With whole set, the file
// must end with a complete line (a torn last line is an error); without it, a trailing partial
// line is left for later (another process may be writing it). f.mu must be held.
func (f *File) refresh(whole bool) error {
	if f.failed != nil {
		return f.failed
	}
	h, err := os.Open(f.path)
	if err != nil {
		return fmt.Errorf("auditlog: %w", err)
	}
	defer func() { _ = h.Close() }()
	st, err := h.Stat()
	if err != nil {
		return fmt.Errorf("auditlog: %w", err)
	}
	switch {
	case st.Size() < f.read:
		return fmt.Errorf("%w: %s is %d bytes, shorter than the %d bytes already read (entries were removed)", ErrCorrupt, f.path, st.Size(), f.read)
	case st.Size() == f.read:
		return nil
	}
	if f.read > 0 {
		// The byte before the new part must still be the newline that ended the last line read.
		var last [1]byte
		if _, err := h.ReadAt(last[:], f.read-1); err != nil || last[0] != '\n' {
			return fmt.Errorf("%w: %s changed where the part already read ends", ErrCorrupt, f.path)
		}
	}
	buf := make([]byte, st.Size()-f.read)
	if _, err := io.ReadFull(io.NewSectionReader(h, f.read, int64(len(buf))), buf); err != nil {
		return fmt.Errorf("auditlog: %w", err)
	}
	complete := bytes.LastIndexByte(buf, '\n') + 1
	if whole && complete != len(buf) {
		return fmt.Errorf("%w: %s ends with an incomplete line (line %d; a write was interrupted): remove that line, then start again",
			ErrCorrupt, f.path, len(f.entries)+bytes.Count(buf, []byte{'\n'})+1)
	}
	added := make([]Entry, 0, bytes.Count(buf[:complete], []byte{'\n'}))
	for rest := buf[:complete]; len(rest) > 0; {
		i := bytes.IndexByte(rest, '\n')
		line := rest[:i]
		rest = rest[i+1:]
		n := int64(len(f.entries) + len(added))
		e, err := Decode(line)
		if err != nil {
			return fmt.Errorf("%w: %s line %d: %w", ErrCorrupt, f.path, n+1, err)
		}
		if e.Seq != n || e.Org != f.org {
			return fmt.Errorf("%w: %s line %d has seq %d and org %q, want seq %d and org %q", ErrCorrupt, f.path, n+1, e.Seq, e.Org, n, f.org)
		}
		added = append(added, e)
	}
	f.entries = append(f.entries, added...)
	f.read += int64(complete)
	return nil
}

// Append implements Store.
func (f *File) Append(ctx context.Context, e Entry) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	lock, err := filelock.Acquire(f.lockPath())
	if err != nil {
		return Entry{}, fmt.Errorf("auditlog: lock: %w", err)
	}
	defer func() { _ = lock.Release() }()
	// Under the lock no other writer is mid-line, so the file must end with a complete line.
	if err := f.refresh(true); err != nil {
		return Entry{}, err
	}
	e, b, err := prepare(e, f.org, int64(len(f.entries)))
	if err != nil {
		return Entry{}, err
	}
	h, err := os.OpenFile(f.path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return Entry{}, fmt.Errorf("auditlog: %w", err)
	}
	line := append(b, '\n')
	_, werr := h.Write(line)
	serr := h.Sync()
	cerr := h.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		// The line may be partly written; the next refresh(true) refuses the file until the
		// operator looks at it. Nothing is acknowledged.
		f.failed = fmt.Errorf("%w: an earlier write to %s failed; open the log again after checking its last line", ErrCorrupt, f.path)
		return Entry{}, fmt.Errorf("auditlog: write %s: %w", f.path, err)
	}
	f.entries = append(f.entries, cloneEntry(e))
	f.read += int64(len(line))
	return e, nil
}

// Entries implements Store.
func (f *File) Entries(ctx context.Context, from int64, limit int) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.refresh(false); err != nil {
		return nil, err
	}
	return window(f.entries, from, limit), nil
}

// Size implements Store.
func (f *File) Size(ctx context.Context) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.refresh(false); err != nil {
		return 0, err
	}
	return int64(len(f.entries)), nil
}
