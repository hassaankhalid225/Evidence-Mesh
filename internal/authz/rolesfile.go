package authz

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// MaxRolesFileBytes caps the size of a roles file.
const MaxRolesFileBytes = 1 << 20

// RolesFileVersion is the only roles file version this code reads.
const RolesFileVersion = 1

// RolesFile is the content of a roles file (emserver --roles): which signed-in person has which
// role. It is JSON, read strictly (unknown fields, a missing version, an unknown role, an entry
// with both or neither of subject and email, and repeated subjects or emails are refused):
//
//	{"version": 1, "people": [
//	  {"subject": "248289761001", "role": "Owner"},
//	  {"email": "qa@example.com", "role": "Quality Reviewer"}]}
type RolesFile struct {
	Version int          `json:"version"`
	People  []RoleAssign `json:"people"`
}

// RoleAssign gives one person a role. Exactly one of Subject (the ID token's sub claim, exact) and
// Email (ASCII case-insensitive, and only when the ID token says email_verified: true) is set.
type RoleAssign struct {
	Subject string `json:"subject,omitempty"`
	Email   string `json:"email,omitempty"`
	Role    Role   `json:"role"`
}

// ParseRoles reads a roles file strictly and returns its role table.
func ParseRoles(b []byte) (*RoleTable, error) {
	if len(b) > MaxRolesFileBytes {
		return nil, fmt.Errorf("authz: roles file is larger than %d bytes", MaxRolesFileBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var f RolesFile
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("authz: roles file: malformed: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("authz: roles file: trailing data after the JSON object")
	}
	if f.Version != RolesFileVersion {
		return nil, fmt.Errorf("authz: roles file: version must be %d", RolesFileVersion)
	}
	if f.People == nil {
		return nil, errors.New(`authz: roles file: "people" is required (it may be an empty list)`)
	}
	t := &RoleTable{bySubject: map[string]Role{}, byEmail: map[string]Role{}}
	for i, p := range f.People {
		at := fmt.Sprintf("authz: roles file: people[%d]", i)
		if !ValidRole(p.Role) {
			return nil, fmt.Errorf("%s: role %q is not one of %s", at, p.Role, roleNames())
		}
		switch {
		case (p.Subject == "") == (p.Email == ""):
			return nil, fmt.Errorf("%s: give exactly one of subject and email", at)
		case p.Subject != "":
			if strings.TrimSpace(p.Subject) != p.Subject {
				return nil, fmt.Errorf("%s: subject has leading or trailing spaces", at)
			}
			if _, dup := t.bySubject[p.Subject]; dup {
				return nil, fmt.Errorf("%s: subject %q is listed twice", at, p.Subject)
			}
			t.bySubject[p.Subject] = p.Role
		default:
			e := asciiLower(p.Email)
			if j := strings.LastIndexByte(e, '@'); j <= 0 || j == len(e)-1 || strings.ContainsAny(e, " \t\r\n") {
				return nil, fmt.Errorf("%s: email %q is not an email address", at, p.Email)
			}
			if _, dup := t.byEmail[e]; dup {
				return nil, fmt.Errorf("%s: email %q is listed twice", at, p.Email)
			}
			t.byEmail[e] = p.Role
		}
	}
	return t, nil
}

// RoleTable maps people to roles. The zero value has no one in it.
type RoleTable struct {
	bySubject map[string]Role
	byEmail   map[string]Role // keyed by the ASCII-lowercased address
}

// Len returns the number of people in the table.
func (t *RoleTable) Len() int { return len(t.bySubject) + len(t.byEmail) }

// Lookup returns the role of a signed-in person. A subject entry wins over an email entry (the
// subject is immutable; an email address can change hands). An email entry counts only when the
// identity provider marked the address verified. ok is false when no entry matches.
func (t *RoleTable) Lookup(subject, email string, emailVerified bool) (role Role, ok bool) {
	if r, ok := t.bySubject[subject]; ok && subject != "" {
		return r, true
	}
	if email != "" && emailVerified {
		if r, ok := t.byEmail[asciiLower(email)]; ok {
			return r, true
		}
	}
	return "", false
}

// asciiLower lowercases ASCII letters only (no Unicode case folding: U+212A KELVIN SIGN must not
// match "k"), as the sign-in allow-list does.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// ReadRolesFile reads and parses the roles file at path.
func ReadRolesFile(path string) (*RoleTable, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("authz: %w", err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, MaxRolesFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("authz: %w", err)
	}
	return ParseRoles(b)
}

// RoleSet is the server's view of a roles file. It re-reads the file when its size, modification
// time or identity changes, so a role change takes effect on the next request. A file that
// becomes unreadable or malformed fails closed: every lookup returns the error, and nobody has a
// role until it is fixed. It is safe for concurrent use.
type RoleSet struct {
	path string

	mu    sync.Mutex
	info  os.FileInfo
	table *RoleTable
	err   error
}

// OpenRoles loads the roles file at path. A missing or malformed file is an error.
func OpenRoles(path string) (*RoleSet, error) {
	s := &RoleSet{path: path}
	s.reload()
	if s.err != nil {
		return nil, s.err
	}
	return s, nil
}

// Path returns the roles file path.
func (s *RoleSet) Path() string { return s.path }

// Len returns the number of people in the file as last loaded (0 after a failed reload).
func (s *RoleSet) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.table == nil {
		return 0
	}
	return s.table.Len()
}

// Lookup returns the person's role, re-reading the file first if it changed. ok is false when the
// file names no such person; err is non-nil when the file cannot be used (then ok is false too).
func (s *RoleSet) Lookup(subject, email string, emailVerified bool) (Role, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, err := os.Stat(s.path); err != nil || s.info == nil || !sameFile(st, s.info) {
		s.reload()
	}
	if s.err != nil {
		return "", false, s.err
	}
	r, ok := s.table.Lookup(subject, email, emailVerified)
	return r, ok, nil
}

// Entries returns every assignment in the file (re-read first if it changed): subject entries
// sorted by subject, then email entries sorted by (lower-cased) address. It is for the read-only
// roles view of the admin area (ADR-0023); the file is still edited on the server host.
func (s *RoleSet) Entries() ([]RoleAssign, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, err := os.Stat(s.path); err != nil || s.info == nil || !sameFile(st, s.info) {
		s.reload()
	}
	if s.err != nil {
		return nil, s.err
	}
	return s.table.Entries(), nil
}

// Entries returns the table's assignments in a fixed order (see RoleSet.Entries).
func (t *RoleTable) Entries() []RoleAssign {
	out := make([]RoleAssign, 0, t.Len())
	for sub, r := range t.bySubject {
		out = append(out, RoleAssign{Subject: sub, Role: r})
	}
	for e, r := range t.byEmail {
		out = append(out, RoleAssign{Email: e, Role: r})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Subject == "") != (b.Subject == "") {
			return a.Subject != ""
		}
		return a.Subject+a.Email < b.Subject+b.Email
	})
	return out
}

func sameFile(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// reload re-reads the file; the caller holds s.mu (or owns s).
func (s *RoleSet) reload() {
	s.table, s.info = nil, nil
	st, err := os.Stat(s.path)
	if err != nil {
		s.err = fmt.Errorf("authz: %w", err)
		return
	}
	t, err := ReadRolesFile(s.path)
	if err != nil {
		s.err = err
		return
	}
	s.table, s.info, s.err = t, st, nil
}
