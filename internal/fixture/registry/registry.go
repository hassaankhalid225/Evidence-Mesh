// Package registry is the fixture registry (PRD FR-FIX-03, FR-FIX-04): each fixture set version,
// identified by (name, version), is registered with the canonical hash of its content and the
// hash of its expanded expected state. A registered version is immutable: registering the same
// name and version again with the same hashes is a no-op, and with different ones is refused
// with ErrImmutable (in the HTTP API's vocabulary, `409 immutable`). Runs into a run store
// register the sets they use first, so a fixture set used in a signed run cannot change under
// the same version.
//
// Implementations: Memory (tests, tools), File (the run store's <store>/fixtures.jsonl, used by
// emctl and emserver) and pgregistry (PostgreSQL, ADR-0002). All pass the same conformance suite
// (registrytest). Nothing here reads the clock or depends on registration order: an entry is a
// pure function of the fixture set, so two stores that registered the same sets agree.
//
// The registry guards against reusing a version for different content. It is not evidence: each
// signed run manifest commits to the fixture's name, version and both hashes, and that is what a
// verifier checks.
package registry

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
)

// Entry is one registered fixture set version.
type Entry struct {
	Name         string `json:"name"`
	Version      string `json:"version"`
	Provider     string `json:"provider"`
	EvidenceType string `json:"evidenceType"`
	// SourceHash is the SHA-256 (hex) of the canonical JSON of the parsed set: its content
	// (fixture.Expanded.SourceHash). Comments and formatting do not change it.
	SourceHash string `json:"sourceHash"`
	// ExpectedHash is the SHA-256 (hex) of the expanded expected state
	// (fixture.Expanded.ExpectedHash). It also changes when the provider catalogue changes what
	// the same content expands to, which needs a new version as well (FR-FIX-03).
	ExpectedHash string `json:"expectedHash"`
}

// For returns the registry entry of an expanded fixture set.
func For(x *fixture.Expanded) Entry {
	return Entry{
		Name: x.Metadata.Name, Version: x.Metadata.Version, Provider: x.Metadata.Provider,
		EvidenceType: x.Metadata.EvidenceType, SourceHash: x.SourceHash, ExpectedHash: x.ExpectedHash,
	}
}

// ID is "name@version".
func (e Entry) ID() string { return e.Name + "@" + e.Version }

// sameContent reports whether e and o register the same content.
func (e Entry) sameContent(o Entry) bool { return e == o }

// Registry stores entries. Implementations are safe for concurrent use.
type Registry interface {
	// Register records e. It returns the stored entry and created=true when (name, version) was
	// new; the stored entry and created=false when it was registered with identical content; and
	// an *ImmutableError (errors.Is ErrImmutable) when it was registered with other content.
	// An invalid entry is refused with ErrInvalid.
	Register(ctx context.Context, e Entry) (stored Entry, created bool, err error)
	// Get returns the entry of (name, version), or ErrNotFound.
	Get(ctx context.Context, name, version string) (Entry, error)
	// List returns every entry, sorted by name and then by version number (SortEntries).
	List(ctx context.Context) ([]Entry, error)
}

var (
	// ErrImmutable is returned (wrapped in *ImmutableError) when a registered version is offered
	// with other content.
	ErrImmutable = errors.New("immutable")
	// ErrNotFound is returned by Get for a version that is not registered.
	ErrNotFound = errors.New("fixture registry: not registered")
	// ErrInvalid is returned for an entry that breaks Validate.
	ErrInvalid = errors.New("fixture registry: invalid entry")
	// ErrCorrupt is returned (wrapped) when the stored registry does not read as valid, unique
	// entries. Every operation refuses rather than guess (fail closed).
	ErrCorrupt = errors.New("fixture registry: stored entries do not verify")
)

// ImmutableError says which registered entry a refused registration conflicts with.
type ImmutableError struct {
	Registered Entry // what the registry holds
	Offered    Entry // what was refused
}

func (e *ImmutableError) Error() string {
	var diff []string
	r, o := e.Registered, e.Offered
	for _, d := range []struct{ name, reg, off string }{
		{"sourceHash", r.SourceHash, o.SourceHash}, {"expectedHash", r.ExpectedHash, o.ExpectedHash},
		{"provider", r.Provider, o.Provider}, {"evidenceType", r.EvidenceType, o.EvidenceType},
	} {
		if d.reg != d.off {
			diff = append(diff, fmt.Sprintf("%s %s registered, %s offered", d.name, d.reg, d.off))
		}
	}
	return fmt.Sprintf("immutable: fixture set %s is already registered with other content (%s); a changed set needs a new metadata.version",
		r.ID(), strings.Join(diff, "; "))
}

// Unwrap makes errors.Is(err, ErrImmutable) true.
func (e *ImmutableError) Unwrap() error { return ErrImmutable }

var (
	nameRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	versionRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	hashRE    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// maxText bounds the version, provider and evidence type.
const maxText = 256

// Validate checks an entry's shape: name and version as the fixture loader requires them,
// lower-case SHA-256 hex hashes, and a non-empty provider and evidence type without control
// characters.
func Validate(e Entry) error {
	var bad []string
	if !nameRE.MatchString(e.Name) {
		bad = append(bad, fmt.Sprintf("name %q", e.Name))
	}
	if len(e.Version) > maxText || !versionRE.MatchString(e.Version) {
		bad = append(bad, fmt.Sprintf("version %q (MAJOR.MINOR.PATCH)", e.Version))
	}
	if !plainText(e.Provider) {
		bad = append(bad, fmt.Sprintf("provider %q", e.Provider))
	}
	if !plainText(e.EvidenceType) {
		bad = append(bad, fmt.Sprintf("evidenceType %q", e.EvidenceType))
	}
	if !hashRE.MatchString(e.SourceHash) {
		bad = append(bad, "sourceHash is not lower-case SHA-256 hex")
	}
	if !hashRE.MatchString(e.ExpectedHash) {
		bad = append(bad, "expectedHash is not lower-case SHA-256 hex")
	}
	if len(bad) > 0 {
		return fmt.Errorf("%w: %s", ErrInvalid, strings.Join(bad, ", "))
	}
	return nil
}

// plainText: non-empty, at most maxText bytes of valid UTF-8, no control characters.
func plainText(s string) bool {
	if s == "" || len(s) > maxText || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// Decide is the registration rule shared by every implementation: given the entry already
// registered for (name, version), if any, it returns what Register returns.
func Decide(existing *Entry, offered Entry) (Entry, bool, error) {
	if existing == nil {
		return offered, true, nil
	}
	if existing.sameContent(offered) {
		return *existing, false, nil
	}
	return *existing, false, &ImmutableError{Registered: *existing, Offered: offered}
}

// SortEntries sorts by name, then by version number (1.9.0 before 1.10.0).
func SortEntries(es []Entry) {
	sort.Slice(es, func(i, j int) bool {
		if es[i].Name != es[j].Name {
			return es[i].Name < es[j].Name
		}
		return versionLess(es[i].Version, es[j].Version)
	})
}

func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for k := 0; k < len(pa) && k < len(pb); k++ {
		x, errx := strconv.Atoi(pa[k])
		y, erry := strconv.Atoi(pb[k])
		if errx != nil || erry != nil {
			return a < b
		}
		if x != y {
			return x < y
		}
	}
	return len(pa) < len(pb)
}
