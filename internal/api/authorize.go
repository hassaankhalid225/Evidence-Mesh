package api

import (
	"fmt"
	"net/http"

	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
)

// Authorisation (ADR-0013). Authentication (auth.go) says who the caller is; this file says what
// the caller may do. Every route declares the permission it needs (route.Perm), and the handler
// wrapper in New calls authorize before the route's handler, so there is exactly one check.
//
// Deny by default:
//   - an API token may do what its scopes say (a token record without scopes: "read");
//   - a signed-in person may do what their role grants, when a roles file is configured; a person
//     the file does not name has no permission at all, and a roles file that cannot be read
//     refuses everyone;
//   - without a roles file, every person the sign-in allow-list admits has "read" only (the
//     behaviour before ADR-0013);
//   - with no authentication configured (loopback, or --no-auth-behind-proxy), callers have
//     "read" only: no future write permission is ever granted to an unauthenticated caller.

// Pseudo-permissions for routes that need no real permission.
const (
	// permPublic: no authentication at all (health, the OpenAPI document, /auth/*).
	permPublic authz.Permission = "(public)"
	// permAuthenticated: any authenticated caller, whatever its permissions (GET /api/v1/me, so a
	// caller who gets 403 elsewhere can still see who the server thinks it is).
	permAuthenticated authz.Permission = "(authenticated)"
)

// unauthenticatedPermissions are what a caller has when the server has no authentication method.
var unauthenticatedPermissions = []authz.Permission{authz.Read}

// sessionDefaultPermissions are what an allowed person has when no roles file is configured.
var sessionDefaultPermissions = []authz.Permission{authz.Read}

// checkRoutePerm refuses a route that declares no permission, an unknown one, or a public one on
// a path that authentication does not treat as public (and the reverse).
func checkRoutePerm(rt route) error {
	switch {
	case rt.Perm == "":
		return fmt.Errorf("api: route %s %s declares no permission", rt.Method, rt.Pattern)
	case rt.Perm != permPublic && rt.Perm != permAuthenticated && !authz.Known(rt.Perm):
		return fmt.Errorf("api: route %s %s declares the unknown permission %q", rt.Method, rt.Pattern, rt.Perm)
	case (rt.Perm == permPublic) != isPublic(rt.Pattern):
		return fmt.Errorf("api: route %s %s: permission %q disagrees with the public paths", rt.Method, rt.Pattern, rt.Perm)
	}
	return nil
}

func forbidden(detail string) *Problem {
	return newProblem(http.StatusForbidden, ProblemForbidden, detail)
}

// resolvePermissions fills in the permissions of an authenticated identity. For a session it
// reads the roles file (which is re-read when it changes), so a role change or removal takes
// effect on the next request without signing in again.
func (s *Server) resolvePermissions(id *identity) {
	switch id.method {
	case "token":
		id.perms = id.scopes
	case "session":
		if s.auth.roles == nil {
			id.perms = sessionDefaultPermissions
			return
		}
		role, ok, err := s.auth.roles.Lookup(id.subject, id.email, id.emailVerified)
		switch {
		case err != nil:
			id.roleErr = err
		case ok:
			id.role, id.perms = role, authz.RolePermissions(role)
		}
	}
}

func hasPermission(ps []authz.Permission, p authz.Permission) bool {
	for _, q := range ps {
		if q == p {
			return true
		}
	}
	return false
}

// authorize returns nil when the request's caller has perm, else a 403 problem. The reason is
// logged; the detail names the missing permission, never anything about other people.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request, perm authz.Permission) *Problem {
	if perm == permPublic {
		return nil
	}
	id, _ := r.Context().Value(identityKey{}).(*identity)
	if id == nil {
		if s.auth == nil && (perm == permAuthenticated || hasPermission(unauthenticatedPermissions, perm)) {
			return nil
		}
		s.log.Warn("permission denied", "reason", "no authenticated caller", "permission", string(perm), "method", r.Method, "path", r.URL.Path)
		return forbidden(fmt.Sprintf("this request needs the permission %q, which is only granted to an authenticated caller", perm))
	}
	if perm == permAuthenticated || hasPermission(id.perms, perm) {
		return nil
	}
	var reason, detail string
	switch {
	case id.method == "token":
		reason = "token scope missing"
		detail = fmt.Sprintf("the API token %q does not have the scope %q", id.tokenName, perm)
		// RFC 6750 §3.1: insufficient_scope, with the scope the resource needs.
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer error="insufficient_scope", scope="%s"`, perm))
	case id.roleErr != nil:
		reason = "roles file unavailable"
		s.log.Error("roles file cannot be used; nobody has a role until it is fixed", "file", s.auth.roles.Path(), "err", id.roleErr)
		detail = "your role on this server cannot be determined; ask the server's operator"
	case id.role == "":
		reason = "no role in the roles file"
		detail = "your account has no role on this server; ask the server's operator to give you one"
	default:
		reason = "role does not grant the permission"
		detail = fmt.Sprintf("the role %q does not grant the permission %q", id.role, perm)
	}
	s.log.Warn("permission denied", "reason", reason, "subject", id.subject, "role", string(id.role), "token", id.tokenName,
		"permission", string(perm), "method", r.Method, "path", r.URL.Path)
	return forbidden(detail)
}
