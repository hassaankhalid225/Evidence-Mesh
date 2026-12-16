package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Scope manifest (PRD FR-SEED-04, NFR-SEC-03): the least-privilege API permissions ("scopes")
// each role of a provider integration needs, declared per provider and each cited to the official
// documentation it is taken from. A run records the scopes its identities were actually granted
// (when the provider can observe them) next to the declared ones, in the configuration
// fingerprint, and a SCOPE_EXCESS warning when a role was granted more than it declares.
//
// The warning is configuration-level: it never changes findings, the verdict or the result hash.
// Pass/fail stays a function of the ground truth and the collection only.

// ScopeExcess is the warning code recorded when a role was granted a scope its manifest does not
// declare (PRD FR-SEED-04).
const ScopeExcess = "SCOPE_EXCESS"

// ScopeRoles are the roles a scope manifest covers, in the order they are recorded. Token
// acquisition (RoleAuth) carries no scope of its own: it asks for the scopes of another role.
var ScopeRoles = []Role{RoleSeed, RoleCollect, RoleVerify}

// DeclaredScope is one scope a role needs.
type DeclaredScope struct {
	// Name is the scope exactly as the provider spells it (e.g. "Mail.Read",
	// "https://www.googleapis.com/auth/gmail.readonly", "channels:history").
	Name string `json:"name"`
	// Why says which calls of the role need it, in one sentence.
	Why string `json:"why"`
	// Doc is the official documentation the scope requirement is taken from (a URL), or, for the
	// simulator, the source file that defines it.
	Doc string `json:"doc"`
	// Accessed is the date (YYYY-MM-DD) the Doc URL was read. Required for a URL.
	Accessed string `json:"accessed,omitempty"`
	// Unverified names what the documentation does not confirm, when anything. Empty means the
	// requirement is stated by Doc.
	Unverified string `json:"unverified,omitempty"`
}

// RoleScopes is the declaration for one role.
type RoleScopes struct {
	Role Role `json:"role"`
	// Identity describes the provider identity the role uses (e.g. "app registration with
	// application permissions"). One identity per role (NFR-SEC-03).
	Identity string `json:"identity"`
	// Scopes is the complete least-privilege set, sorted by name. Empty when the role makes no
	// call (Note says why).
	Scopes []DeclaredScope `json:"scopes"`
	Note   string          `json:"note,omitempty"`
}

// ScopeManifest is a provider's declared least-privilege scopes per role.
type ScopeManifest struct {
	Provider string `json:"provider"`
	// Version names this declaration; it changes whenever a scope, a role or a citation changes.
	Version string       `json:"version"`
	Roles   []RoleScopes `json:"roles"`
	// Observation says how the scopes granted to each identity are observed at run time, with
	// its documentation, or why they cannot be.
	Observation string `json:"observation"`
}

var accessedRE = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// Validate checks that the manifest is well formed: a provider and a version, exactly the
// ScopeRoles in order, scopes sorted and unique per role with a non-empty name, a reason and a
// documentation reference, and an access date for every URL reference.
func (m ScopeManifest) Validate() error {
	if m.Provider == "" || m.Version == "" {
		return fmt.Errorf("scope manifest: provider and version are required")
	}
	if strings.TrimSpace(m.Observation) == "" {
		return fmt.Errorf("scope manifest %s: observation is required", m.Version)
	}
	if len(m.Roles) != len(ScopeRoles) {
		return fmt.Errorf("scope manifest %s: roles must be exactly %v", m.Version, ScopeRoles)
	}
	for i, r := range m.Roles {
		if r.Role != ScopeRoles[i] {
			return fmt.Errorf("scope manifest %s: role %d is %q, want %q", m.Version, i, r.Role, ScopeRoles[i])
		}
		if len(r.Scopes) == 0 && strings.TrimSpace(r.Note) == "" {
			return fmt.Errorf("scope manifest %s: role %s declares no scope and gives no note", m.Version, r.Role)
		}
		if len(r.Scopes) > 0 && strings.TrimSpace(r.Identity) == "" {
			return fmt.Errorf("scope manifest %s: role %s has no identity", m.Version, r.Role)
		}
		for j, s := range r.Scopes {
			where := fmt.Sprintf("scope manifest %s: role %s scope %q", m.Version, r.Role, s.Name)
			switch {
			case strings.TrimSpace(s.Name) == "" || strings.ContainsAny(s.Name, " \t\r\n,"):
				return fmt.Errorf("%s: name must be one non-empty token", where)
			case j > 0 && r.Scopes[j-1].Name >= s.Name:
				return fmt.Errorf("%s: scopes must be sorted and unique", where)
			case strings.TrimSpace(s.Why) == "":
				return fmt.Errorf("%s: no reason", where)
			case strings.TrimSpace(s.Doc) == "":
				return fmt.Errorf("%s: no documentation reference", where)
			case strings.HasPrefix(s.Doc, "https://") && !accessedRE.MatchString(s.Accessed):
				return fmt.Errorf("%s: a documentation URL needs an access date (YYYY-MM-DD)", where)
			}
		}
	}
	return nil
}

// Declared returns the declared scope names of role, sorted.
func (m ScopeManifest) Declared(role Role) []string {
	for _, r := range m.Roles {
		if r.Role == role {
			out := make([]string, 0, len(r.Scopes))
			for _, s := range r.Scopes {
				out = append(out, s.Name)
			}
			sort.Strings(out)
			return out
		}
	}
	return []string{}
}

// GrantedScopes is what one role's identity was observed to hold during a run.
type GrantedScopes struct {
	Role Role `json:"role"`
	// Scopes are sorted and unique.
	Scopes []string `json:"scopes"`
	// Source says where the scopes were read (for example "token response field scope").
	Source string `json:"source"`
}

// ScopeWarning is one configuration warning about scopes.
type ScopeWarning struct {
	Code   string   `json:"code"` // ScopeExcess
	Role   Role     `json:"role"`
	Scopes []string `json:"scopes"` // the scopes granted beyond the declaration, sorted
}

// ScopeReporter is implemented by providers that declare a scope manifest. GrantedScopes returns
// the scopes observed for each role whose identity this provider instance used or can ask about,
// in ScopeRoles order; a role that cannot be observed is left out (the manifest's Observation
// says why). It is called after collection, so passively observed values are available.
type ScopeReporter interface {
	ScopeManifest() ScopeManifest
	GrantedScopes(ctx context.Context) ([]GrantedScopes, error)
}

// NormalizeScopes returns the scopes trimmed, without empty entries, sorted and unique.
func NormalizeScopes(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// NormalizeGranted returns granted with every scope list normalised and the roles in ScopeRoles
// order; it fails on an unknown or repeated role.
func NormalizeGranted(granted []GrantedScopes) ([]GrantedScopes, error) {
	byRole := map[Role]GrantedScopes{}
	for _, g := range granted {
		if !slices.Contains(ScopeRoles, g.Role) {
			return nil, fmt.Errorf("granted scopes: unknown role %q", g.Role)
		}
		if _, dup := byRole[g.Role]; dup {
			return nil, fmt.Errorf("granted scopes: role %s reported twice", g.Role)
		}
		g.Scopes = NormalizeScopes(g.Scopes)
		byRole[g.Role] = g
	}
	out := []GrantedScopes{}
	for _, r := range ScopeRoles {
		if g, ok := byRole[r]; ok {
			out = append(out, g)
		}
	}
	return out, nil
}

// CheckScopes compares the granted scopes with the manifest and returns one SCOPE_EXCESS warning
// per role granted a scope its declaration does not list (granted ⊄ declared), in ScopeRoles
// order, with the extra scopes sorted. A role granted fewer scopes than declared gets no warning:
// FR-SEED-04 asks only for excess, and a missing scope makes the calls that need it fail, which
// the run records. A role that was not observed gets no warning either. The result is
// deterministic and never nil.
func CheckScopes(m ScopeManifest, granted []GrantedScopes) []ScopeWarning {
	out := []ScopeWarning{}
	norm, err := NormalizeGranted(granted)
	if err != nil {
		norm = granted
	}
	for _, g := range norm {
		declared := map[string]bool{}
		for _, s := range m.Declared(g.Role) {
			declared[s] = true
		}
		var extra []string
		for _, s := range NormalizeScopes(g.Scopes) {
			if !declared[s] {
				extra = append(extra, s)
			}
		}
		if len(extra) > 0 {
			out = append(out, ScopeWarning{Code: ScopeExcess, Role: g.Role, Scopes: extra})
		}
	}
	return out
}

// String renders a warning as "SCOPE_EXCESS collect: a, b".
func (w ScopeWarning) String() string {
	return fmt.Sprintf("%s %s: %s", w.Code, w.Role, strings.Join(w.Scopes, ", "))
}

// SplitScopes splits a scope list as providers send it: separated by spaces (OAuth 2.0
// "scope", RFC 6749 §3.3) or commas (Slack's x-oauth-scopes header).
func SplitScopes(s string) []string {
	return NormalizeScopes(strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }))
}
