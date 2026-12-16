// Package apitoken implements EvidenceMesh API tokens for automation (ADR-0010).
//
// A token is "emt_" followed by the unpadded base64url encoding of 32 random bytes (43
// characters). The server never stores a token: the token file holds one JSON object per line,
// {"name": ..., "sha256": ..., "created": ..., "expires": ..., "scopes": [...]}, where sha256 is the
// lowercase hex SHA-256 of the whole token string (prefix included), expires (optional, RFC 3339)
// is the time after which the token is refused, and scopes (optional, ADR-0013) lists what the
// token may do: a non-empty list of authz.TokenScopes. A record without scopes (every file written
// before ADR-0013) has exactly the scope "read". Tokens are shown once, when created by
// `emctl tokens new`.
//
// A Set re-reads its file when the file changes (size, modification time or identity), so a
// token removed with `emctl tokens revoke` stops working without a restart. A file that becomes
// unreadable or malformed fails closed: no token is accepted until it is fixed.
package apitoken

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
)

// Prefix starts every token, so leaked tokens are easy to recognise (for example by secret scanners).
const Prefix = "emt_"

// MaxFileBytes caps the size of a token file.
const MaxFileBytes = 1 << 20

var (
	tokenRE = regexp.MustCompile(`^emt_[A-Za-z0-9_-]{43}$`)
	nameRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	hashRE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Entry is one line of a token file. It holds no secret.
type Entry struct {
	Name    string `json:"name"`
	SHA256  string `json:"sha256"`
	Created string `json:"created"`
	// Expires is the RFC 3339 time from which the token is refused; empty means it never expires.
	Expires string `json:"expires,omitempty"`
	// Scopes are the token's permissions (ADR-0013), in the canonical order of authz.TokenScopes.
	// Absent (nil) means exactly "read"; present, it must be non-empty, known and unrepeated.
	Scopes []string `json:"scopes,omitempty"`
}

// EffectiveScopes returns what the token may do: its scopes, or "read" when the record has none.
func (e Entry) EffectiveScopes() []authz.Permission {
	if e.Scopes == nil {
		return append([]authz.Permission{}, authz.DefaultTokenScopes...)
	}
	out := make([]authz.Permission, len(e.Scopes))
	for i, s := range e.Scopes {
		out[i] = authz.Permission(s)
	}
	return out
}

// Expired reports whether the entry has an expiry time and now is at or after it.
func (e Entry) Expired(now time.Time) bool {
	if e.Expires == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, e.Expires)
	return err != nil || !now.Before(t) // unparsable: fail closed (Parse rejects it anyway)
}

// Generate returns a new token from crypto/rand.
func Generate() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("apitoken: random: %w", err)
	}
	return Prefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// WellFormed reports whether s has the token format (it says nothing about validity).
func WellFormed(s string) bool { return tokenRE.MatchString(s) }

// Hash returns the lowercase hex SHA-256 of the token string, as stored in the token file.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ValidName reports whether name is an acceptable token name (1-64 of A-Z a-z 0-9 . _ -, not
// starting with a punctuation character).
func ValidName(name string) bool { return nameRE.MatchString(name) }

// Parse reads a token file. Every line must be a well-formed entry with no unknown fields; names
// and hashes must be unique. Empty lines are not allowed (except a final newline).
func Parse(b []byte) ([]Entry, error) {
	if len(b) > MaxFileBytes {
		return nil, fmt.Errorf("apitoken: file is larger than %d bytes", MaxFileBytes)
	}
	var out []Entry
	names, hashes := map[string]bool{}, map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 4096), MaxFileBytes)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Bytes()
		var e Entry
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&e); err != nil {
			return nil, fmt.Errorf("apitoken: line %d: malformed: %w", n, err)
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("apitoken: line %d: trailing data", n)
		}
		if err := e.check(); err != nil {
			return nil, fmt.Errorf("apitoken: line %d: %w", n, err)
		}
		if names[e.Name] {
			return nil, fmt.Errorf("apitoken: line %d: duplicate name %q", n, e.Name)
		}
		if hashes[e.SHA256] {
			return nil, fmt.Errorf("apitoken: line %d: duplicate sha256 (token of %q)", n, e.Name)
		}
		names[e.Name], hashes[e.SHA256] = true, true
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("apitoken: %w", err)
	}
	return out, nil
}

func (e Entry) check() error {
	if !ValidName(e.Name) {
		return fmt.Errorf("name %q is not 1-64 characters of A-Z a-z 0-9 . _ -", e.Name)
	}
	if !hashRE.MatchString(e.SHA256) {
		return errors.New("sha256 must be 64 lowercase hex characters")
	}
	created, err := time.Parse(time.RFC3339, e.Created)
	if err != nil {
		return errors.New("created must be an RFC 3339 time")
	}
	if e.Expires != "" {
		exp, err := time.Parse(time.RFC3339, e.Expires)
		if err != nil {
			return errors.New("expires must be an RFC 3339 time")
		}
		if !exp.After(created) {
			return errors.New("expires must be after created")
		}
	}
	if e.Scopes != nil {
		norm, err := authz.NormalizeScopes(e.Scopes)
		if err != nil {
			return fmt.Errorf("scopes: %w", err)
		}
		for i, p := range norm {
			if string(p) != e.Scopes[i] {
				return fmt.Errorf("scopes must be in the order %v", authz.ScopeNames())
			}
		}
	}
	return nil
}

// Marshal renders entries as a token file.
func Marshal(entries []Entry) []byte {
	var b bytes.Buffer
	for _, e := range entries {
		line, _ := json.Marshal(e) // cannot fail: only strings
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// ReadFile reads and parses a token file. A missing file is an error.
func ReadFile(path string) ([]Entry, error) {
	b, err := readBounded(path)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

func readBounded(path string) ([]byte, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("apitoken: %w", err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("apitoken: %w", err)
	}
	return b, nil
}

// Add creates a token named name that never expires, with the default scope (read). See
// AddScoped.
func Add(path, name string, now time.Time) (string, error) {
	return AddScoped(path, name, now, time.Time{}, nil)
}

// AddExpiring creates a token named name with the default scope (read). See AddScoped.
func AddExpiring(path, name string, now, expires time.Time) (string, error) {
	return AddScoped(path, name, now, expires, nil)
}

// AddScoped creates a token named name, records its hash, its scopes and (unless expires is the
// zero time) its expiry in the file at path (created with mode 0600 if missing) and returns the
// token. scopes are checked against authz.TokenScopes and stored in canonical order; nil or empty
// means the default, "read", which is written out explicitly. The file is rewritten atomically.
func AddScoped(path, name string, now, expires time.Time, scopes []string) (string, error) {
	if len(scopes) == 0 {
		scopes = authz.Sorted(authz.DefaultTokenScopes)
	}
	norm, err := authz.NormalizeScopes(scopes)
	if err != nil {
		return "", fmt.Errorf("apitoken: %w", err)
	}
	if !ValidName(name) {
		return "", fmt.Errorf("apitoken: name %q is not 1-64 characters of A-Z a-z 0-9 . _ -", name)
	}
	entries, err := ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	for _, e := range entries {
		if e.Name == name {
			return "", fmt.Errorf("apitoken: a token named %q already exists; revoke it first", name)
		}
	}
	tok, err := Generate()
	if err != nil {
		return "", err
	}
	e := Entry{Name: name, SHA256: Hash(tok), Created: now.UTC().Format(time.RFC3339), Scopes: authz.Sorted(norm)}
	if !expires.IsZero() {
		e.Expires = expires.UTC().Format(time.RFC3339)
	}
	if err := e.check(); err != nil {
		return "", fmt.Errorf("apitoken: %w", err)
	}
	entries = append(entries, e)
	if err := writeAtomic(path, Marshal(entries)); err != nil {
		return "", err
	}
	return tok, nil
}

// Remove deletes the token named name from the file. It is an error if there is none.
func Remove(path, name string) error {
	entries, err := ReadFile(path)
	if err != nil {
		return err
	}
	kept := entries[:0]
	found := false
	for _, e := range entries {
		if e.Name == name {
			found = true
			continue
		}
		kept = append(kept, e)
	}
	if !found {
		return fmt.Errorf("apitoken: no token named %q in %s", name, path)
	}
	return writeAtomic(path, Marshal(kept))
}

// writeAtomic replaces path with b (mode 0600) via a temporary file in the same directory.
func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tokens-*")
	if err != nil {
		return fmt.Errorf("apitoken: %w", err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // no-op after a successful rename
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("apitoken: %w", err)
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return fmt.Errorf("apitoken: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("apitoken: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("apitoken: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("apitoken: %w", err)
	}
	return nil
}

// Set is the server's view of a token file. It is safe for concurrent use.
type Set struct {
	path string
	now  func() time.Time

	mu     sync.Mutex
	info   os.FileInfo
	byHash map[[32]byte]Entry
	err    error // last load error; non-nil means every lookup fails
}

// Open loads the token file at path. A malformed file is an error.
func Open(path string) (*Set, error) {
	s := &Set{path: path, now: time.Now}
	s.reload()
	if s.err != nil {
		return nil, s.err
	}
	return s, nil
}

// Path returns the token file path.
func (s *Set) Path() string { return s.path }

// ErrUnknown is returned for a well-formed token that is not in the file.
var ErrUnknown = errors.New("apitoken: unknown token")

// ErrExpired is returned for a token whose expiry time has passed. It wraps ErrUnknown, so code
// that only checks for ErrUnknown still treats it as an invalid token.
var ErrExpired = fmt.Errorf("%w (expired)", ErrUnknown)

// ErrMalformed is returned for a string that does not have the token format.
var ErrMalformed = errors.New("apitoken: malformed token")

// Lookup returns the entry for token. The file is re-read first if it changed. When the file
// cannot be read or parsed, every lookup fails with that error (fail closed). An expired token
// fails with ErrExpired.
func (s *Set) Lookup(token string) (Entry, error) {
	if !WellFormed(token) {
		return Entry{}, ErrMalformed
	}
	sum := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, err := os.Stat(s.path); err != nil || s.info == nil || !sameFile(st, s.info) {
		s.reload()
	}
	if s.err != nil {
		return Entry{}, s.err
	}
	e, ok := s.byHash[sum]
	if !ok {
		return Entry{}, ErrUnknown
	}
	if e.Expired(s.now()) {
		return Entry{}, ErrExpired
	}
	return e, nil
}

// Names returns the token names, sorted (for logging at start).
func (s *Set) Names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.byHash))
	for _, e := range s.byHash {
		out = append(out, e.Name)
	}
	sort.Strings(out)
	return out
}

func sameFile(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// reload re-reads the file; the caller holds s.mu (or owns s).
func (s *Set) reload() {
	s.byHash, s.info = nil, nil
	st, err := os.Stat(s.path)
	if err != nil {
		s.err = fmt.Errorf("apitoken: %w", err)
		return
	}
	entries, err := ReadFile(s.path)
	if err != nil {
		s.err = err
		return
	}
	m := make(map[[32]byte]Entry, len(entries))
	for _, e := range entries {
		var k [32]byte
		_, _ = hex.Decode(k[:], []byte(e.SHA256)) // checked by Parse
		m[k] = e
	}
	s.byHash, s.info, s.err = m, st, nil
}
