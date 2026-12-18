package provider

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// Role says which part of a provider integration makes a call. A collector may call only
// RoleCollect endpoints (PRD FR-REC-02); the seeder and the seed verifier have their own entries
// so that a seeding-only write can never be reached from the collection code path.
type Role string

const (
	RoleCollect Role = "collect" // the collection method under test
	RoleSeed    Role = "seed"    // seeding and the seeder's own read-back
	RoleVerify  Role = "verify"  // seed verification before scoring (SeedVerifier, FR-SEED-02)
	RoleAuth    Role = "auth"    // token acquisition
)

// Origins an endpoint path is relative to.
const (
	OriginAPI   = "api"   // the configured API root (its path, e.g. "/v1.0", is not part of Path)
	OriginAuth  = "auth"  // the token service
	OriginFiles = "files" // a host-checked file host (Slack url_private and upload URLs)
)

// Endpoint is one HTTP endpoint a provider integration may call.
type Endpoint struct {
	Role   Role   `json:"role"`
	Origin string `json:"origin"`
	Method string `json:"method"`
	// Path is a template relative to the origin: literal segments must match exactly, "{name}"
	// matches exactly one non-empty segment, and a final "{name...}" matches one or more. The query
	// string is not part of the template.
	Path string `json:"path"`
	// Doc is the official documentation the endpoint is taken from.
	Doc string `json:"doc"`
}

// AllowList is the complete set of endpoints one provider integration may call, derived from its
// official documentation (PRD FR-REC-02). Providers check every request against it before
// sending (the runtime guard), and a static test checks every request path the provider's source
// builds from literals (internal/provider/endpointscan).
type AllowList struct {
	Provider string `json:"provider"`
	// Origins maps each origin to its default URL (scheme, host and base path) for the real
	// service. Configured origins (contract-test fakes) may differ; host checks are separate.
	Origins   map[string]string `json:"origins"`
	Endpoints []Endpoint        `json:"endpoints"`
}

// Validate checks that the allow-list is well formed: known roles, declared origins, upper-case
// methods, templates starting with "/" whose placeholders are whole segments ("{name...}" only
// last), a documentation reference for every entry, and no entry twice.
func (a AllowList) Validate() error {
	seen := map[string]bool{}
	for i, e := range a.Endpoints {
		where := fmt.Sprintf("%s allow-list entry %d (%s %s)", a.Provider, i, e.Method, e.Path)
		switch e.Role {
		case RoleCollect, RoleSeed, RoleVerify, RoleAuth:
		default:
			return fmt.Errorf("%s: unknown role %q", where, e.Role)
		}
		if _, ok := a.Origins[e.Origin]; !ok {
			return fmt.Errorf("%s: origin %q not declared", where, e.Origin)
		}
		if e.Method == "" || e.Method != strings.ToUpper(e.Method) {
			return fmt.Errorf("%s: method must be upper case", where)
		}
		if e.Doc == "" {
			return fmt.Errorf("%s: no documentation reference", where)
		}
		if !strings.HasPrefix(e.Path, "/") || strings.Contains(e.Path, "?") {
			return fmt.Errorf("%s: path must start with / and carry no query", where)
		}
		segs := splitTemplate(e.Path)
		for j, s := range segs {
			open, closed := strings.Count(s, "{"), strings.Count(s, "}")
			switch {
			case s == "" || s == "." || s == "..":
				return fmt.Errorf("%s: empty or dot segment", where)
			case open+closed > 0 && (open != 1 || closed != 1 || !isPlaceholder(s) || len(s) < 3):
				return fmt.Errorf("%s: placeholder %q must be a whole segment {name}", where, s)
			case isRest(s) && j != len(segs)-1:
				return fmt.Errorf("%s: %q must be the last segment", where, s)
			}
		}
		k := string(e.Role) + " " + e.Origin + " " + e.Method + " " + e.Path
		if seen[k] {
			return fmt.Errorf("%s: listed twice", where)
		}
		seen[k] = true
	}
	return nil
}

// EndpointError is a request the allow-list refuses. It is returned before anything is sent.
type EndpointError struct {
	Provider string
	Role     Role
	Origin   string
	Method   string
	Path     string
}

func (e *EndpointError) Error() string {
	return fmt.Sprintf("%s: endpoint not on the allow-list for %s: %s %s (origin %s)", e.Provider, e.Role, e.Method, e.Path, e.Origin)
}

// Check reports whether role may call method on the escaped path (relative to origin). It
// returns *EndpointError when no entry matches.
func (a AllowList) Check(role Role, origin, method, escapedPath string) error {
	segs, ok := splitPath(escapedPath)
	if ok {
		for _, e := range a.Endpoints {
			if e.Role == role && e.Origin == origin && strings.EqualFold(e.Method, method) && matchSegments(splitTemplate(e.Path), segs) {
				return nil
			}
		}
	}
	return &EndpointError{Provider: a.Provider, Role: role, Origin: origin, Method: method, Path: escapedPath}
}

// CheckURL checks an absolute or relative URL whose path starts with basePath (the configured
// origin's own path, e.g. "/v1.0"; "" for none). Only the path is compared; scheme and host are
// checked by the provider against its configuration.
func (a AllowList) CheckURL(role Role, origin, method, rawURL, basePath string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("%s: bad URL: %w", a.Provider, err)
	}
	p := u.EscapedPath()
	base := strings.TrimRight(basePath, "/")
	rel, found := strings.CutPrefix(p, base)
	if !found || (rel != "" && !strings.HasPrefix(rel, "/")) {
		return &EndpointError{Provider: a.Provider, Role: role, Origin: origin, Method: method, Path: p}
	}
	return a.Check(role, origin, method, rel)
}

// Template returns the allow-list entry of role a recorded request was checked against: endpoint is the
// request's path and query as a collector records it (RequestRecord.Endpoint, the request URI,
// so it includes the origin's own base path such as "/v1.0"). For each origin, in sorted order,
// the origin's default base path is removed when present, and the first entry (in allow-list
// order) with that origin and method whose template matches the path is returned. ok is false
// when no entry matches (for example a contract fake configured with another base path).
func (a AllowList) Template(role Role, method, endpoint string) (Endpoint, bool) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return Endpoint{}, false
	}
	p := u.EscapedPath()
	origins := make([]string, 0, len(a.Origins))
	for o := range a.Origins {
		origins = append(origins, o)
	}
	sort.Strings(origins)
	for _, o := range origins {
		rel := p
		if b, err := url.Parse(a.Origins[o]); err == nil {
			if base := strings.TrimRight(b.EscapedPath(), "/"); base != "" {
				if r, found := strings.CutPrefix(p, base); found && strings.HasPrefix(r, "/") {
					rel = r
				}
			}
		}
		segs, ok := splitPath(rel)
		if !ok {
			continue
		}
		for _, e := range a.Endpoints {
			if e.Role == role && e.Origin == o && strings.EqualFold(e.Method, method) && matchSegments(splitTemplate(e.Path), segs) {
				return e, true
			}
		}
	}
	return Endpoint{}, false
}

// Matches reports whether some entry for origin (any role and method) matches a path template
// built from source code, where "{}" stands for a segment whose value is only known at run time.
// A "{}" matches only a placeholder entry segment, never a literal one. Used by the static test.
func (a AllowList) Matches(origin, template string) bool {
	ref := splitTemplate(template)
	for _, e := range a.Endpoints {
		if e.Origin == origin && matchTemplates(splitTemplate(e.Path), ref) {
			return true
		}
	}
	return false
}

// splitPath splits an escaped path into segments. Empty segments (a doubled or trailing slash) and
// dot segments are refused: they could address a different resource than the one listed.
func splitPath(p string) ([]string, bool) {
	if !strings.HasPrefix(p, "/") {
		return nil, false
	}
	segs := strings.Split(p[1:], "/")
	for _, s := range segs {
		if s == "" || s == "." || s == ".." || strings.EqualFold(s, "%2e") || strings.EqualFold(s, "%2e%2e") {
			return nil, false
		}
	}
	return segs, true
}

func splitTemplate(t string) []string {
	return strings.Split(strings.TrimPrefix(t, "/"), "/")
}

func isPlaceholder(s string) bool { return strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") }

func isRest(s string) bool { return isPlaceholder(s) && strings.HasSuffix(s, "...}") }

// matchSegments matches a template against concrete path segments.
func matchSegments(tpl, segs []string) bool {
	for i, t := range tpl {
		if isRest(t) {
			return i == len(tpl)-1 && len(segs) > i
		}
		if i >= len(segs) {
			return false
		}
		if !isPlaceholder(t) && t != segs[i] {
			return false
		}
	}
	return len(tpl) == len(segs)
}

// matchTemplates matches an allow-list template against a template from source code.
func matchTemplates(tpl, ref []string) bool {
	for i, t := range tpl {
		if isRest(t) {
			return i == len(tpl)-1 && len(ref) > i && ref[i] != ""
		}
		if i >= len(ref) {
			return false
		}
		switch {
		case isPlaceholder(t):
		case ref[i] == "{}" || t != ref[i]:
			return false
		}
	}
	return len(tpl) == len(ref)
}
