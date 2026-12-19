// Package grant implements External Auditor grants (PRD FR-ADM-05, F-ADM-08; ADR-0013 §4): an
// operator lets one auditor read only the named runs (their detail, report, PDF and evidence
// pack) until an expiry time. Everything else stays refused.
//
// A grant is held either by a signed-in person whose role in the roles file is External Auditor
// (matched by subject, or by a verified email address), or by a bearer token minted for the grant.
// A grant token is "ema_" followed by the unpadded base64url encoding of 32 random bytes (43
// characters); the prefix differs from API tokens ("emt_"), so neither can be mistaken for the
// other. The server never stores a grant token, only its SHA-256.
//
// The grants file holds one JSON object per line:
//
//	{"name": ..., "subject"|"email"|"sha256": ..., "runs": [...], "auditLog": true, "created": ..., "expires": ..., "revoked": ...}
//
// "auditLog": true also lets the auditor view and export the organisation's tamper-evident audit
// log (the permission audit:read, ADR-0021); such a grant may name no run. Without it a grant
// names at least one run.
//
// Every grant expires (at most MaxLifetime after it was created). `emctl grants revoke` records a
// revocation time instead of deleting the line, so `emctl grants list` still shows the grant.
// A Set re-reads the file when it changes, and a file that becomes unreadable or malformed fails
// closed: no grant is honoured until it is fixed. Expiry and revocation are checked on every
// lookup against the caller's clock.
package grant

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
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
	"strings"
	"sync"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
)

// TokenPrefix starts every grant token, so a leaked one is easy to recognise.
const TokenPrefix = "ema_"

// Limits.
const (
	// MaxFileBytes caps the size of a grants file.
	MaxFileBytes = 1 << 20
	// DefaultLifetime is how long a grant lasts unless told otherwise (FR-ADM-05: "default 30 days").
	DefaultLifetime = 30 * 24 * time.Hour
	// MaxLifetime is the longest a grant may last. FR-ADM-05 sets no maximum; one year is this
	// implementation's choice (ADR-0013 §4), so no grant is effectively permanent.
	MaxLifetime = 365 * 24 * time.Hour
	// MaxRuns caps the runs one grant may name.
	MaxRuns = 200
)

var (
	tokenRE = regexp.MustCompile(`^ema_[A-Za-z0-9_-]{43}$`)
	nameRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	hashRE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// RunIDRE is the run ID format written by the evidence sealer (the API's {runId}).
	RunIDRE = regexp.MustCompile(`^run_[0-9a-f]{32}$`)
)

// Holder kinds.
const (
	HolderSubject = "subject"
	HolderEmail   = "email"
	HolderToken   = "token"
)

// Grant is one line of a grants file. It holds no secret.
type Grant struct {
	Name string `json:"name"`
	// Exactly one of Subject (the ID token's sub claim, exact), Email (ASCII case-insensitive,
	// only when the identity provider marked it verified) and SHA256 (of the grant token) is set.
	Subject string `json:"subject,omitempty"`
	Email   string `json:"email,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
	// Runs are the run IDs the grant covers, sorted and unique. Empty only when AuditLog is set.
	Runs []string `json:"runs"`
	// AuditLog, when true, also opens the organisation's audit log (view and export, the
	// permission audit:read; ADR-0021). Every view the grant makes is itself an audit entry.
	AuditLog bool   `json:"auditLog,omitempty"`
	Created  string `json:"created"`
	// Expires is the RFC 3339 time from which the grant is refused. It is required.
	Expires string `json:"expires"`
	// Revoked, when set, is the RFC 3339 time the grant was revoked; it is refused from then on.
	Revoked string `json:"revoked,omitempty"`
}

// Holder returns which kind of holder the grant names: HolderSubject, HolderEmail or HolderToken.
func (g Grant) Holder() string {
	switch {
	case g.Subject != "":
		return HolderSubject
	case g.Email != "":
		return HolderEmail
	default:
		return HolderToken
	}
}

// ExpiresAt returns the expiry time (the zero time if it does not parse; Parse refuses that).
func (g Grant) ExpiresAt() time.Time {
	t, _ := time.Parse(time.RFC3339, g.Expires)
	return t
}

// Expired reports whether now is at or after the expiry time.
func (g Grant) Expired(now time.Time) bool {
	t, err := time.Parse(time.RFC3339, g.Expires)
	return err != nil || !now.Before(t)
}

// IsRevoked reports whether the grant has been revoked. A recorded revocation applies at once,
// whatever its time says (the time is for the record).
func (g Grant) IsRevoked() bool { return g.Revoked != "" }

// Active reports whether the grant may be used at now: neither revoked nor expired.
func (g Grant) Active(now time.Time) bool { return !g.IsRevoked() && !g.Expired(now) }

// Status returns "revoked", "expired" or "active" at now.
func (g Grant) Status(now time.Time) string {
	switch {
	case g.IsRevoked():
		return "revoked"
	case g.Expired(now):
		return "expired"
	default:
		return "active"
	}
}

// Covers reports whether the grant names runID. It says nothing about expiry.
func (g Grant) Covers(runID string) bool {
	i := sort.SearchStrings(g.Runs, runID)
	return i < len(g.Runs) && g.Runs[i] == runID
}

// Generate returns a new grant token from crypto/rand.
func Generate() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("grant: random: %w", err)
	}
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// WellFormed reports whether s has the grant token format (it says nothing about validity).
func WellFormed(s string) bool { return tokenRE.MatchString(s) }

// Hash returns the lowercase hex SHA-256 of the token string, as stored in the grants file.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ValidName reports whether name is an acceptable grant name (1-64 of A-Z a-z 0-9 . _ -, not
// starting with a punctuation character).
func ValidName(name string) bool { return nameRE.MatchString(name) }

// NormalizeRuns checks run IDs and returns them sorted. It refuses an empty list, more than
// MaxRuns, a malformed run ID and a repeated one.
func NormalizeRuns(runs []string) ([]string, error) {
	if len(runs) == 0 {
		return nil, errors.New("grant: name at least one run")
	}
	if len(runs) > MaxRuns {
		return nil, fmt.Errorf("grant: at most %d runs per grant", MaxRuns)
	}
	out := append([]string(nil), runs...)
	sort.Strings(out)
	for i, r := range out {
		if !RunIDRE.MatchString(r) {
			return nil, fmt.Errorf("grant: %q is not a run ID (run_ followed by 32 lowercase hex digits)", r)
		}
		if i > 0 && out[i-1] == r {
			return nil, fmt.Errorf("grant: run %s is named twice", r)
		}
	}
	return out, nil
}

func validEmail(e string) bool {
	j := strings.LastIndexByte(e, '@')
	return j > 0 && j < len(e)-1 && !strings.ContainsAny(e, " \t\r\n")
}

func (g Grant) check() error {
	if !ValidName(g.Name) {
		return fmt.Errorf("name %q is not 1-64 characters of A-Z a-z 0-9 . _ -", g.Name)
	}
	n := 0
	for _, v := range []string{g.Subject, g.Email, g.SHA256} {
		if v != "" {
			n++
		}
	}
	if n != 1 {
		return errors.New("give exactly one of subject, email and sha256")
	}
	switch {
	case g.Subject != "" && (strings.TrimSpace(g.Subject) != g.Subject || strings.ContainsAny(g.Subject, "\r\n\t")):
		return errors.New("subject has leading or trailing spaces or control characters")
	case g.Email != "" && !validEmail(g.Email):
		return fmt.Errorf("email %q is not an email address", g.Email)
	case g.SHA256 != "" && !hashRE.MatchString(g.SHA256):
		return errors.New("sha256 must be 64 lowercase hex characters")
	}
	norm, err := NormalizeRuns(g.Runs)
	if err != nil && (!g.AuditLog || len(g.Runs) > 0) { // an audit-log grant may name no run
		return errors.New(strings.TrimPrefix(err.Error(), "grant: "))
	}
	if g.Runs == nil {
		return errors.New("runs is required (an empty list for an audit-log-only grant)")
	}
	for i := range norm {
		if norm[i] != g.Runs[i] {
			return errors.New("runs must be sorted")
		}
	}
	created, err := time.Parse(time.RFC3339, g.Created)
	if err != nil {
		return errors.New("created must be an RFC 3339 time")
	}
	exp, err := time.Parse(time.RFC3339, g.Expires)
	if err != nil {
		return errors.New("expires is required and must be an RFC 3339 time")
	}
	if !exp.After(created) {
		return errors.New("expires must be after created")
	}
	if exp.Sub(created) > MaxLifetime {
		return fmt.Errorf("a grant may last at most %s", MaxLifetime)
	}
	if g.Revoked != "" {
		rv, err := time.Parse(time.RFC3339, g.Revoked)
		if err != nil {
			return errors.New("revoked must be an RFC 3339 time")
		}
		if rv.Before(created) {
			return errors.New("revoked must not be before created")
		}
	}
	return nil
}

// Parse reads a grants file. Every line must be a well-formed grant with no unknown fields;
// names and token hashes must be unique. Empty lines are not allowed (except a final newline).
func Parse(b []byte) ([]Grant, error) {
	if len(b) > MaxFileBytes {
		return nil, fmt.Errorf("grant: file is larger than %d bytes", MaxFileBytes)
	}
	var out []Grant
	names, hashes := map[string]bool{}, map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 4096), MaxFileBytes)
	n := 0
	for sc.Scan() {
		n++
		var g Grant
		dec := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&g); err != nil {
			return nil, fmt.Errorf("grant: line %d: malformed: %w", n, err)
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("grant: line %d: trailing data", n)
		}
		if err := g.check(); err != nil {
			return nil, fmt.Errorf("grant: line %d: %w", n, err)
		}
		if names[g.Name] {
			return nil, fmt.Errorf("grant: line %d: duplicate name %q", n, g.Name)
		}
		if g.SHA256 != "" && hashes[g.SHA256] {
			return nil, fmt.Errorf("grant: line %d: duplicate sha256 (grant %q)", n, g.Name)
		}
		names[g.Name], hashes[g.SHA256] = true, true
		out = append(out, g)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("grant: %w", err)
	}
	return out, nil
}

// Marshal renders grants as a grants file.
func Marshal(grants []Grant) []byte {
	var b bytes.Buffer
	for _, g := range grants {
		line, _ := json.Marshal(g) // cannot fail: strings only
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// ReadFile reads and parses a grants file. A missing file is an error.
func ReadFile(path string) ([]Grant, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("grant: %w", err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("grant: %w", err)
	}
	return Parse(b)
}

// Request describes a new grant.
type Request struct {
	Name string
	// Exactly one holder: Subject, Email, or Token (a grant token is generated and returned).
	Subject string
	Email   string
	Token   bool
	Runs    []string
	// AuditLog also opens the organisation's audit log; Runs may then be empty.
	AuditLog bool
	Now      time.Time
	Expires  time.Time
}

// Add records a new grant in the file at path (created with mode 0600 if missing) and returns
// it; for a token grant it also returns the token, which is not stored and cannot be shown
// again. The file is rewritten atomically.
func Add(path string, req Request) (Grant, string, error) {
	runs, err := NormalizeRuns(req.Runs)
	if err != nil && (!req.AuditLog || len(req.Runs) > 0) { // an audit-log grant may name no run
		return Grant{}, "", err
	}
	if runs == nil {
		runs = []string{}
	}
	holders := 0
	for _, set := range []bool{req.Subject != "", req.Email != "", req.Token} {
		if set {
			holders++
		}
	}
	if holders != 1 {
		return Grant{}, "", errors.New("grant: give exactly one holder: a subject, an email address or a token")
	}
	g := Grant{Name: req.Name, Subject: req.Subject, Email: req.Email, Runs: runs, AuditLog: req.AuditLog,
		Created: req.Now.UTC().Format(time.RFC3339), Expires: req.Expires.UTC().Format(time.RFC3339)}
	var tok string
	if req.Token {
		if tok, err = Generate(); err != nil {
			return Grant{}, "", err
		}
		g.SHA256 = Hash(tok)
	}
	if err := g.check(); err != nil {
		return Grant{}, "", fmt.Errorf("grant: %w", err)
	}
	unlock, err := lockFile(path)
	if err != nil {
		return Grant{}, "", err
	}
	defer unlock()
	grants, err := ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Grant{}, "", err
	}
	for _, e := range grants {
		if e.Name == g.Name {
			return Grant{}, "", fmt.Errorf("%w: a grant named %q already exists (names are kept after revocation); choose another name", ErrExists, g.Name)
		}
	}
	if err := writeAtomic(path, Marshal(append(grants, g))); err != nil {
		return Grant{}, "", err
	}
	return g, tok, nil
}

// Revoke records now as the revocation time of the grant named name. It is an error if there
// is no such grant or it is already revoked.
func Revoke(path, name string, now time.Time) (Grant, error) {
	unlock, err := lockFile(path)
	if err != nil {
		return Grant{}, err
	}
	defer unlock()
	grants, err := ReadFile(path)
	if err != nil {
		return Grant{}, err
	}
	for i, g := range grants {
		if g.Name != name {
			continue
		}
		if g.Revoked != "" {
			return Grant{}, fmt.Errorf("%w: %q was already revoked at %s", ErrAlreadyRevoked, name, g.Revoked)
		}
		rv := now.UTC()
		if c, _ := time.Parse(time.RFC3339, g.Created); rv.Before(c) {
			rv = c // a clock behind the creation time; the revocation applies at once all the same
		}
		grants[i].Revoked = rv.Format(time.RFC3339)
		if err := writeAtomic(path, Marshal(grants)); err != nil {
			return Grant{}, err
		}
		return grants[i], nil
	}
	return Grant{}, fmt.Errorf("%w: no grant named %q in %s", ErrNoSuchGrant, name, path)
}

// lockFile takes the exclusive lock <path>.lock (internal/filelock, ADR-0014) so that two writers
// (emctl grants and the HTTP API, ADR-0023) never lose each other's change: each read-modify-write
// of the grants file happens under it. Readers need no lock: the file is replaced atomically. On a
// platform without a file lock, writing is refused (filelock.ErrUnsupported).
func lockFile(path string) (func(), error) {
	l, err := filelock.Acquire(path + ".lock")
	if err != nil {
		return nil, fmt.Errorf("grant: %w", err)
	}
	return func() { _ = l.Release() }, nil
}

// writeAtomic replaces path with b (mode 0600) via a temporary file in the same directory.
func writeAtomic(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".grants-*")
	if err != nil {
		return fmt.Errorf("grant: %w", err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // no-op after a successful rename
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("grant: %w", err)
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return fmt.Errorf("grant: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("grant: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("grant: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("grant: %w", err)
	}
	return nil
}

// Errors of Add and Revoke, for callers that answer differently to each (the HTTP API, ADR-0023).
var (
	ErrExists         = errors.New("grant: name taken")
	ErrAlreadyRevoked = errors.New("grant: already revoked")
	ErrNoSuchGrant    = errors.New("grant: no such grant")
)

// Errors of LookupToken. ErrExpired and ErrRevoked wrap ErrUnknown, so code that only checks
// ErrUnknown still treats them as invalid tokens.
var (
	ErrMalformed = errors.New("grant: malformed token")
	ErrUnknown   = errors.New("grant: unknown token")
	ErrExpired   = fmt.Errorf("%w (grant expired)", ErrUnknown)
	ErrRevoked   = fmt.Errorf("%w (grant revoked)", ErrUnknown)
)

type entry struct {
	Grant
	hash    [32]byte
	hasHash bool
}

// Set is the server's view of a grants file. It is safe for concurrent use.
type Set struct {
	path string

	mu      sync.Mutex
	info    os.FileInfo
	entries []entry
	err     error // last load error; non-nil means every lookup fails
}

// Open loads the grants file at path. A missing or malformed file is an error.
func Open(path string) (*Set, error) {
	s := &Set{path: path}
	s.reload()
	if s.err != nil {
		return nil, s.err
	}
	return s, nil
}

// Path returns the grants file path.
func (s *Set) Path() string { return s.path }

// Len returns the number of grants in the file as last loaded (0 after a failed reload).
func (s *Set) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

// refresh re-reads the file if it changed; the caller holds s.mu.
func (s *Set) refresh() error {
	if st, err := os.Stat(s.path); err != nil || s.info == nil || !sameFile(st, s.info) {
		s.reload()
	}
	return s.err
}

// LookupToken returns the grant of a grant token, if it is active at now. The presented token's
// hash is compared with every token grant's hash in constant time, without stopping at a match.
// A revoked grant fails with ErrRevoked, an expired one with ErrExpired, and any grant when the
// file cannot be used fails with that error (fail closed).
func (s *Set) LookupToken(token string, now time.Time) (Grant, error) {
	if !WellFormed(token) {
		return Grant{}, ErrMalformed
	}
	sum := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(); err != nil {
		return Grant{}, err
	}
	found := -1
	for i := range s.entries {
		e := &s.entries[i]
		if subtle.ConstantTimeCompare(e.hash[:], sum[:]) == 1 && e.hasHash && found < 0 {
			found = i
		}
	}
	if found < 0 {
		return Grant{}, ErrUnknown
	}
	g := s.entries[found].Grant
	switch {
	case g.IsRevoked():
		return Grant{}, ErrRevoked
	case g.Expired(now):
		return Grant{}, ErrExpired
	}
	return g, nil
}

// ForPerson returns the grants that name a signed-in person and are active at now, sorted by
// name. A subject grant matches the ID token's sub exactly; an email grant matches only a
// verified address, ASCII case-insensitive with no Unicode folding. When the file cannot be used
// it returns the error and no grant (fail closed).
func (s *Set) ForPerson(subject, email string, emailVerified bool, now time.Time) ([]Grant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(); err != nil {
		return nil, err
	}
	var out []Grant
	for _, e := range s.entries {
		match := (e.Subject != "" && e.Subject == subject) ||
			(e.Email != "" && email != "" && emailVerified && asciiLower(e.Email) == asciiLower(email))
		if match && e.Active(now) {
			out = append(out, e.Grant)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func sameFile(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// reload re-reads the file; the caller holds s.mu (or owns s).
func (s *Set) reload() {
	s.entries, s.info = nil, nil
	st, err := os.Stat(s.path)
	if err != nil {
		s.err = fmt.Errorf("grant: %w", err)
		return
	}
	grants, err := ReadFile(s.path)
	if err != nil {
		s.err = err
		return
	}
	entries := make([]entry, len(grants))
	for i, g := range grants {
		entries[i].Grant = g
		if g.SHA256 != "" {
			_, _ = hex.Decode(entries[i].hash[:], []byte(g.SHA256)) // checked by Parse
			entries[i].hasHash = true
		}
	}
	s.entries, s.info, s.err = entries, st, nil
}

// asciiLower lowercases ASCII letters only (no Unicode case folding: U+212A KELVIN SIGN must not
// match "k"), as the sign-in allow-list and the roles file do.
func asciiLower(v string) string {
	b := []byte(v)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
