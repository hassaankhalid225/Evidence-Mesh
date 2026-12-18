// Package authz holds EvidenceMesh's authorisation model (ADR-0013): a fixed set of permissions,
// the roles of the PRD §9.11 RBAC matrix with the permissions each grants, the subset of
// permissions an API token may carry as scopes, and the server-side roles file that gives a
// signed-in person a role.
//
// Nothing here decides who a caller is (that is authentication, ADR-0010); it decides what an
// authenticated caller may do. Everything is deny by default: an unknown permission, role, scope
// or person grants nothing.
package authz

import (
	"fmt"
	"strings"
)

// Permission is one capability a route can require. The set is fixed; see Permissions.
type Permission string

// Permissions, one per row of the PRD §9.11 matrix (ADR-0013 §2 gives the row each comes from).
const (
	// Read: "View overview, runs, drift". Every current API route except the public ones,
	// GET /api/v1/me and the alert delivery history needs it.
	Read Permission = "read"
	// PackGenerate: "Generate packs / export Change Events". Reserved: no route uses it yet
	// (ADR-0012 slice 2).
	PackGenerate Permission = "pack:generate"
	// AlertsAdmin: "Manage subscriptions" (alert and feed subscriptions, webhooks). Used by the
	// alert delivery history (GET /api/v1/alerts/deliveries).
	AlertsAdmin Permission = "alerts:admin"
	// ScenariosRequest: "Request custom scenarios". Reserved.
	ScenariosRequest Permission = "scenarios:request"
	// AuditorsGrant: "Grant External Auditor access". Reserved for an HTTP route: grants are
	// managed with `emctl grants` on the server host today (ADR-0013 §4).
	AuditorsGrant Permission = "auditors:grant"
	// UsersAdmin: "Manage users, SSO, API keys". Reserved.
	UsersAdmin Permission = "users:admin"
	// AuditRead: "View/export audit log". Reserved.
	AuditRead Permission = "audit:read"
	// BillingAdmin: "Billing". Reserved.
	BillingAdmin Permission = "billing:admin"
	// FeedRead: "Read authenticated drift feeds" (F-FEED-02). Used by GET /api/v1/feed.{atom,json,rss}.
	// It is separate from Read so that a token kept in a feed reader can read the feed and nothing
	// else (least privilege): a feed-only token cannot list runs or download packs.
	FeedRead Permission = "feed:read"
	// FeedVendor: "Read vendor feed (preview)" (F-FEED-03, FR-FEED-03). Used by
	// GET /api/v1/vendor-feed.json, which the server answers only when the vendor feed is switched
	// on (emserver --vendor-feed): the vendor-feed entitlement is that switch plus this permission.
	FeedVendor Permission = "feed:vendor"
)

// Permissions lists every permission, in the order of the PRD matrix rows.
var Permissions = []Permission{Read, PackGenerate, AlertsAdmin, ScenariosRequest, AuditorsGrant, UsersAdmin, AuditRead, BillingAdmin, FeedRead, FeedVendor}

// TokenScopes are the permissions an API token can be given: the rows the PRD matrix marks
// "scoped" for a service account. FR-API-04 names them read, pack and alerts-admin; F-FEED-02 and
// F-FEED-03 add the two feed permissions.
var TokenScopes = []Permission{Read, PackGenerate, AlertsAdmin, FeedRead, FeedVendor}

// DefaultTokenScopes are the scopes of a token created without --scope, and of every token whose
// record has no scopes field (token files written before ADR-0013).
var DefaultTokenScopes = []Permission{Read}

// Known reports whether p is one of Permissions.
func Known(p Permission) bool {
	for _, q := range Permissions {
		if p == q {
			return true
		}
	}
	return false
}

// ValidScope reports whether s names a permission a token may carry.
func ValidScope(s string) bool {
	for _, q := range TokenScopes {
		if Permission(s) == q {
			return true
		}
	}
	return false
}

// ScopeNames returns the token scope names, for usage text.
func ScopeNames() []string {
	out := make([]string, len(TokenScopes))
	for i, p := range TokenScopes {
		out[i] = string(p)
	}
	return out
}

// NormalizeScopes checks a list of scope names and returns them in the canonical order of
// TokenScopes. It refuses an empty list, an unknown scope and a repeated one.
func NormalizeScopes(names []string) ([]Permission, error) {
	if len(names) == 0 {
		return nil, fmt.Errorf("authz: a token needs at least one scope (%s)", strings.Join(ScopeNames(), ", "))
	}
	seen := map[Permission]bool{}
	for _, n := range names {
		if !ValidScope(n) {
			return nil, fmt.Errorf("authz: unknown token scope %q (use %s)", n, strings.Join(ScopeNames(), ", "))
		}
		if seen[Permission(n)] {
			return nil, fmt.Errorf("authz: token scope %q given twice", n)
		}
		seen[Permission(n)] = true
	}
	out := make([]Permission, 0, len(seen))
	for _, p := range TokenScopes {
		if seen[p] {
			out = append(out, p)
		}
	}
	return out, nil
}

// implied maps a permission to the permissions it includes. "read" includes "feed:read": the
// authenticated drift feed shows only what GET /api/v1/drift/* already shows a reader, so a token
// or person that reads drift reads the feed (no token issued before feed:read existed loses its
// feed). The reverse does not hold: a feed:read-only token reads the feed and nothing else.
// feed:vendor is never implied: it is an entitlement given on purpose.
var implied = map[Permission][]Permission{Read: {FeedRead}}

// Expand returns ps with the permissions they imply (implied), in the canonical order of
// Permissions, without repeats. API token scopes go through it.
func Expand(ps []Permission) []Permission {
	in := map[Permission]bool{}
	for _, p := range ps {
		in[p] = true
		for _, q := range implied[p] {
			in[q] = true
		}
	}
	out := []Permission{}
	for _, p := range Permissions {
		if in[p] {
			out = append(out, p)
		}
	}
	return out
}

// Role is a person's role, named exactly as in the PRD §9.11 matrix.
type Role string

// Roles of the PRD §9.11 matrix. The matrix's "Service account" column is not a role: service
// accounts are API tokens, and their "scoped" cells are TokenScopes.
const (
	Owner           Role = "Owner"
	Admin           Role = "Admin"
	QualityReviewer Role = "Quality Reviewer"
	Analyst         Role = "Analyst"
	Viewer          Role = "Viewer"
	ExternalAuditor Role = "External Auditor"
)

// Roles lists every role, in the order of the PRD matrix columns.
var Roles = []Role{Owner, Admin, QualityReviewer, Analyst, Viewer, ExternalAuditor}

// rolePermissions is the PRD §9.11 matrix: the ✓ cells of each role's column. External Auditor
// has none: its "pack-scoped" read is not a permission but an expiring grant that names runs
// (internal/grant, FR-ADM-05, ADR-0013 §4). TestMatrixMatchesPRD compares this table with the PRD.
var rolePermissions = map[Role][]Permission{
	Owner:           {Read, PackGenerate, AlertsAdmin, ScenariosRequest, AuditorsGrant, UsersAdmin, AuditRead, BillingAdmin, FeedRead, FeedVendor},
	Admin:           {Read, PackGenerate, AlertsAdmin, ScenariosRequest, AuditorsGrant, UsersAdmin, AuditRead, FeedRead, FeedVendor},
	QualityReviewer: {Read, PackGenerate, AlertsAdmin, ScenariosRequest, AuditorsGrant, AuditRead, FeedRead},
	Analyst:         {Read, AlertsAdmin, ScenariosRequest, FeedRead},
	Viewer:          {Read, FeedRead},
	ExternalAuditor: {},
}

// ValidRole reports whether r is one of Roles.
func ValidRole(r Role) bool {
	_, ok := rolePermissions[r]
	return ok
}

// RolePermissions returns the permissions role r grants, in the order of Permissions; nil for an
// unknown role.
func RolePermissions(r Role) []Permission {
	ps, ok := rolePermissions[r]
	if !ok {
		return nil
	}
	return append([]Permission{}, ps...)
}

// Grants reports whether role r grants permission p.
func Grants(r Role, p Permission) bool {
	for _, q := range rolePermissions[r] {
		if q == p {
			return true
		}
	}
	return false
}

// Sorted returns ps as strings in the canonical order of Permissions (unknown ones dropped).
func Sorted(ps []Permission) []string {
	in := map[Permission]bool{}
	for _, p := range ps {
		in[p] = true
	}
	out := []string{}
	for _, p := range Permissions {
		if in[p] {
			out = append(out, string(p))
		}
	}
	return out
}

// roleNames returns the role names, quoted, for error messages.
func roleNames() string {
	out := make([]string, len(Roles))
	for i, r := range Roles {
		out[i] = fmt.Sprintf("%q", string(r))
	}
	return strings.Join(out, ", ")
}
