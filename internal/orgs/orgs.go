// Package orgs reads the organisations file of a multi-organisation emserver (ADR-0018, PRD
// F-ADM-06 / FR-ADM-04): which organisations one server serves, and for each the run store and
// the credential and trust files that belong to it and to nobody else.
//
// The file is strict JSON (unknown fields refused, one object, nothing after it, at most
// MaxFileBytes):
//
//	{"version": 1, "organisations": [
//	  {"id": "acme", "name": "Acme Forensics", "store": "acme/store",
//	   "apiTokens": "acme/tokens.jsonl", "roles": "acme/roles.json",
//	   "auditorGrants": "acme/grants.jsonl", "watchDir": "acme/watch",
//	   "keys": ["acme/root-key.pub.pem"], "tsaRoots": [], "keyHistory": "",
//	   "auditLog": "acme/audit.jsonl", "alertRoutes": "acme/alert-routes.yaml"}]}
//
// Relative paths are relative to the file's directory. Every path an organisation reads except
// the public trust anchors (keys, tsaRoots) must be its own: no two organisations may name the
// same store, watcher directory, token, roles, grants, key-history or audit log file, and no
// store or watcher directory may lie inside another organisation's. auditLog is the
// organisation's tamper-evident audit log file (ADR-0021); emserver keeps the log in memory when
// it is absent (and --audit-dsn-env is not given).
package orgs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
)

// MaxFileBytes caps the size of an organisations file.
const MaxFileBytes = 1 << 20

// FileVersion is the only file version this code reads.
const FileVersion = 1

// MaxOrganisations caps the organisations one file may list.
const MaxOrganisations = 1000

// MaxNameLen is the longest display name, in characters.
const MaxNameLen = 100

// DefaultID is the internal ID of the one organisation of a single-store server (emserver --store).
const DefaultID = "default"

// IDRE is the organisation ID format: lower-case ASCII letters, digits and hyphens, 1-63
// characters, starting with a letter or digit. It is safe in logs, URLs and file names.
var IDRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// File is the content of an organisations file.
type File struct {
	Version       int            `json:"version"`
	Organisations []Organisation `json:"organisations"`
}

// Organisation is one organisation: its ID and display name, its run store, and the optional
// files that hold its credentials and its trust material. Each optional field means what the
// emserver flag of the same name means for a single store.
type Organisation struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Store         string   `json:"store"`
	APITokens     string   `json:"apiTokens,omitempty"`
	Roles         string   `json:"roles,omitempty"`
	AuditorGrants string   `json:"auditorGrants,omitempty"`
	WatchDir      string   `json:"watchDir,omitempty"`
	Keys          []string `json:"keys,omitempty"`
	TSARoots      []string `json:"tsaRoots,omitempty"`
	KeyHistory    string   `json:"keyHistory,omitempty"`
	AuditLog      string   `json:"auditLog,omitempty"`
	// AlertRoutes is the organisation's alert routes file (ADR-0023), managed through
	// /api/v1/alerts/routes; absent: those routes answer 404 for this organisation.
	AlertRoutes string `json:"alertRoutes,omitempty"`
}

// Load reads, checks and resolves the organisations file at path (see Parse and Check).
func Load(path string) ([]Organisation, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("orgs: %w", err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("orgs: %w", err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("orgs: %w", err)
	}
	list, err := Parse(b, filepath.Dir(abs))
	if err != nil {
		return nil, err
	}
	if err := Check(list); err != nil {
		return nil, err
	}
	return list, nil
}

// Parse reads an organisations file strictly and returns its organisations in file order, with
// every relative path made absolute against baseDir and every path cleaned. It checks the format
// and that no two organisations name the same path (lexically); Check also compares the files
// on disk.
func Parse(b []byte, baseDir string) ([]Organisation, error) {
	if len(b) > MaxFileBytes {
		return nil, fmt.Errorf("orgs: the organisations file is larger than %d bytes", MaxFileBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var f File
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("orgs: malformed: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("orgs: trailing data after the JSON object")
	}
	if f.Version != FileVersion {
		return nil, fmt.Errorf("orgs: version must be %d", FileVersion)
	}
	if len(f.Organisations) == 0 {
		return nil, errors.New(`orgs: "organisations" must list at least one organisation`)
	}
	if len(f.Organisations) > MaxOrganisations {
		return nil, fmt.Errorf("orgs: more than %d organisations", MaxOrganisations)
	}
	resolve := func(p string) string {
		if p == "" {
			return ""
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(baseDir, p)
		}
		return filepath.Clean(p)
	}
	ids, names := map[string]bool{}, map[string]bool{}
	owner := map[string]string{} // cleaned path → "organisation <id> <field>"
	out := make([]Organisation, 0, len(f.Organisations))
	for i, o := range f.Organisations {
		at := fmt.Sprintf("orgs: organisations[%d]", i)
		if !IDRE.MatchString(o.ID) {
			return nil, fmt.Errorf("%s: id %q must be 1-63 of a-z 0-9 - (starting with a letter or digit)", at, o.ID)
		}
		at = fmt.Sprintf("orgs: organisation %q", o.ID)
		if ids[o.ID] {
			return nil, fmt.Errorf("%s is listed twice", at)
		}
		ids[o.ID] = true
		if err := checkName(o.Name); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if names[o.Name] {
			return nil, fmt.Errorf("%s: the name %q is used by another organisation", at, o.Name)
		}
		names[o.Name] = true
		if o.Store == "" {
			return nil, fmt.Errorf("%s: store is required", at)
		}
		r := Organisation{ID: o.ID, Name: o.Name, Store: resolve(o.Store), APITokens: resolve(o.APITokens),
			Roles: resolve(o.Roles), AuditorGrants: resolve(o.AuditorGrants), WatchDir: resolve(o.WatchDir),
			KeyHistory: resolve(o.KeyHistory), AuditLog: resolve(o.AuditLog), AlertRoutes: resolve(o.AlertRoutes)}
		for _, k := range o.Keys {
			if k == "" {
				return nil, fmt.Errorf("%s: keys has an empty path", at)
			}
			r.Keys = append(r.Keys, resolve(k))
		}
		for _, k := range o.TSARoots {
			if k == "" {
				return nil, fmt.Errorf("%s: tsaRoots has an empty path", at)
			}
			r.TSARoots = append(r.TSARoots, resolve(k))
		}
		if r.APITokens == "" && r.Roles == "" && r.AuditorGrants == "" {
			return nil, fmt.Errorf("%s: give at least one of apiTokens, roles and auditorGrants; nobody could reach this organisation", at)
		}
		for _, fp := range r.owned() {
			if prev, dup := owner[fp.path]; dup {
				return nil, fmt.Errorf("%s: %s %s is already %s; each organisation needs its own", at, fp.field, fp.path, prev)
			}
			owner[fp.path] = fmt.Sprintf("organisation %q's %s", o.ID, fp.field)
		}
		out = append(out, r)
	}
	// No store or watcher directory inside another organisation's (lexically).
	for _, a := range out {
		for _, b := range out {
			if a.ID == b.ID {
				continue
			}
			for _, da := range a.dirs() {
				for _, db := range b.dirs() {
					if within(da.path, db.path) {
						return nil, fmt.Errorf("orgs: organisation %q's %s %s lies inside organisation %q's %s %s",
							a.ID, da.field, da.path, b.ID, db.field, db.path)
					}
				}
			}
		}
	}
	return out, nil
}

func checkName(n string) error {
	if n == "" || strings.TrimSpace(n) != n {
		return errors.New("name is required and must not start or end with a space")
	}
	if !utf8.ValidString(n) || utf8.RuneCountInString(n) > MaxNameLen {
		return fmt.Errorf("name must be valid UTF-8 of at most %d characters", MaxNameLen)
	}
	for _, c := range n {
		if !unicode.IsPrint(c) {
			return fmt.Errorf("name %q has a character that is not printable", n)
		}
	}
	return nil
}

type fieldPath struct{ field, path string }

// owned returns the paths that must belong to this organisation alone.
func (o Organisation) owned() []fieldPath {
	var out []fieldPath
	for _, fp := range []fieldPath{{"store", o.Store}, {"watchDir", o.WatchDir}, {"apiTokens", o.APITokens},
		{"roles", o.Roles}, {"auditorGrants", o.AuditorGrants}, {"keyHistory", o.KeyHistory}, {"auditLog", o.AuditLog},
		{"alertRoutes", o.AlertRoutes}} {
		if fp.path != "" {
			out = append(out, fp)
		}
	}
	return out
}

// dirs returns the organisation's directories (store and watcher directory).
func (o Organisation) dirs() []fieldPath {
	out := []fieldPath{{"store", o.Store}}
	if o.WatchDir != "" {
		out = append(out, fieldPath{"watchDir", o.WatchDir})
	}
	return out
}

// within reports whether path p lies inside directory dir (not equal to it).
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Check compares the organisations' paths on disk: every store must be an existing directory,
// and no file or directory an organisation owns may be the same file (os.SameFile: a hard link,
// a symbolic link or another spelling of the path) as one another organisation owns, or lie
// inside another organisation's store or watcher directory once symbolic links are resolved.
// Paths that do not exist yet are compared lexically only (Parse did that).
func Check(list []Organisation) error {
	type seen struct {
		owner string
		info  os.FileInfo
	}
	var all []seen
	type realDir struct{ id, field, path string }
	var dirs []realDir
	for _, o := range list {
		st, err := os.Stat(o.Store)
		if err != nil {
			return fmt.Errorf("orgs: organisation %q: store: %w", o.ID, err)
		}
		if !st.IsDir() {
			return fmt.Errorf("orgs: organisation %q: store %s is not a directory", o.ID, o.Store)
		}
		for _, fp := range o.owned() {
			st, err := os.Stat(fp.path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return fmt.Errorf("orgs: organisation %q: %s: %w", o.ID, fp.field, err)
			}
			for _, prev := range all {
				if os.SameFile(prev.info, st) {
					return fmt.Errorf("orgs: organisation %q's %s %s is the same file as %s; each organisation needs its own", o.ID, fp.field, fp.path, prev.owner)
				}
			}
			all = append(all, seen{owner: fmt.Sprintf("organisation %q's %s", o.ID, fp.field), info: st})
		}
		for _, d := range o.dirs() {
			if real, err := filepath.EvalSymlinks(d.path); err == nil {
				dirs = append(dirs, realDir{o.ID, d.field, real})
			}
		}
	}
	for _, a := range dirs {
		for _, b := range dirs {
			if a.id != b.id && within(a.path, b.path) {
				return fmt.Errorf("orgs: organisation %q's %s lies inside organisation %q's %s (after resolving links)", a.id, a.field, b.id, b.field)
			}
		}
	}
	return nil
}

// Summary is what CheckCredentials read from one organisation's credential files.
type Summary struct {
	ID                  string
	Tokens, People      int // API tokens; people in the roles file
	Grants, GrantTokens int // auditor grants; of those, grants held by a token
	HasTokens, HasRoles bool
	HasGrants           bool
}

// CheckCredentials reads every organisation's token, roles and grants file strictly (the same
// parsers emserver uses) and refuses an API token or grant token hash held by two organisations:
// a credential must resolve to exactly one organisation (ADR-0018 §3). It returns what each file
// holds, in list order.
func CheckCredentials(list []Organisation) ([]Summary, error) {
	tokenOwner, grantOwner := map[string]string{}, map[string]string{}
	out := make([]Summary, 0, len(list))
	for _, o := range list {
		s := Summary{ID: o.ID, HasTokens: o.APITokens != "", HasRoles: o.Roles != "", HasGrants: o.AuditorGrants != ""}
		if o.APITokens != "" {
			entries, err := apitoken.ReadFile(o.APITokens)
			if err != nil {
				return nil, fmt.Errorf("orgs: organisation %q: API tokens: %w", o.ID, err)
			}
			for _, e := range entries {
				if prev, dup := tokenOwner[e.SHA256]; dup {
					return nil, fmt.Errorf("orgs: the API token %q of organisation %q is also in organisation %q's token file; a token belongs to one organisation", e.Name, o.ID, prev)
				}
				tokenOwner[e.SHA256] = o.ID
			}
			s.Tokens = len(entries)
		}
		if o.Roles != "" {
			t, err := authz.ReadRolesFile(o.Roles)
			if err != nil {
				return nil, fmt.Errorf("orgs: organisation %q: roles: %w", o.ID, err)
			}
			s.People = t.Len()
		}
		if o.AuditorGrants != "" {
			gs, err := grant.ReadFile(o.AuditorGrants)
			if err != nil {
				return nil, fmt.Errorf("orgs: organisation %q: auditor grants: %w", o.ID, err)
			}
			for _, g := range gs {
				if g.SHA256 == "" {
					continue
				}
				s.GrantTokens++
				if prev, dup := grantOwner[g.SHA256]; dup {
					return nil, fmt.Errorf("orgs: the grant token of grant %q of organisation %q is also in organisation %q's grants file; a grant belongs to one organisation", g.Name, o.ID, prev)
				}
				grantOwner[g.SHA256] = o.ID
			}
			s.Grants = len(gs)
		}
		out = append(out, s)
	}
	return out, nil
}
