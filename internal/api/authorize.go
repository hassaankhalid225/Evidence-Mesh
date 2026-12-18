package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
)

// Authorisation (ADR-0013). Authentication (auth.go) says who the caller is; this file says what
// the caller may do. Every route declares the permission it needs (route.Perm), and the handler
// wrapper in New calls authorize before the route's handler, so there is exactly one check.
//
// Deny by default:
//   - an API token may do what its scopes say (a token record without scopes: "read"), with what
//     they imply (authz.Expand: "read" includes "feed:read");
//   - a signed-in person may do what their role grants, when a roles file is configured; a person
//     the file does not name has no permission at all, and a roles file that cannot be read
//     refuses everyone;
//   - without a roles file, every person the sign-in allow-list admits has "read" (and the
//     "feed:read" it implies) only (the behaviour before ADR-0013);
//   - with no authentication configured (loopback, or --no-auth-behind-proxy), callers have
//     "read" and "feed:read" only: no write permission and no entitlement (feed:vendor) is ever
//     granted to an unauthenticated caller;
//   - an External Auditor grant (a grant token, or a signed-in External Auditor named by an
//     active grant) gives no permission. It lets the caller read only the runs the grant names,
//     on the routes in grantRoutes, until the grant expires or is revoked (ADR-0013 §4).

// Pseudo-permissions for routes that need no real permission.
const (
	// permPublic: no authentication at all (health, the OpenAPI document, /auth/*).
	permPublic authz.Permission = "(public)"
	// permAuthenticated: any authenticated caller, whatever its permissions (GET /api/v1/me, so a
	// caller who gets 403 elsewhere can still see who the server thinks it is).
	permAuthenticated authz.Permission = "(authenticated)"
)

// grantRoutes are the only routes an External Auditor grant opens, each for the runs the grant
// names: a run's detail, its HTML and PDF report and its evidence pack. Each needs "read" and has
// the {runId} wildcard (checkRoutePerm). Nothing else is open to a grant: no list, no drift, no
// feed, no preview, since each of those shows runs or streams the grant does not name.
var grantRoutes = map[string]bool{
	"/api/v1/runs/{runId}":            true,
	"/api/v1/runs/{runId}/report":     true,
	"/api/v1/runs/{runId}/report.pdf": true,
	"/api/v1/runs/{runId}/pack":       true,
}

// unauthenticatedPermissions are what a caller has when the server has no authentication method.
var unauthenticatedPermissions = authz.Expand([]authz.Permission{authz.Read})

// sessionDefaultPermissions are what an allowed person has when no roles file is configured.
var sessionDefaultPermissions = authz.Expand([]authz.Permission{authz.Read})

// checkRoutePerm refuses a route that declares no permission, an unknown one, or a public one on
// a path that authentication does not treat as public (and the reverse).
func checkRoutePerm(rt route) error {
	switch {
	case rt.Perm == "":
		return fmt.Errorf("api: route %s %s declares no permission", rt.Method, rt.Pattern)
	case !actionRE.MatchString(rt.Action):
		return fmt.Errorf("api: route %s %s declares no audit action (ADR-0021)", rt.Method, rt.Pattern)
	case rt.Perm != permPublic && rt.Perm != permAuthenticated && !authz.Known(rt.Perm):
		return fmt.Errorf("api: route %s %s declares the unknown permission %q", rt.Method, rt.Pattern, rt.Perm)
	case (rt.Perm == permPublic) != isPublic(rt.Pattern):
		return fmt.Errorf("api: route %s %s: permission %q disagrees with the public paths", rt.Method, rt.Pattern, rt.Perm)
	case grantRoutes[rt.Pattern] && (rt.Method != http.MethodGet || rt.Perm != authz.Read || !strings.Contains(rt.Pattern, "{runId}")):
		return fmt.Errorf("api: route %s %s: an auditor grant route must be a GET of one run that needs %q", rt.Method, rt.Pattern, authz.Read)
	}
	return nil
}

func forbidden(detail string) *Problem {
	return newProblem(http.StatusForbidden, ProblemForbidden, detail)
}

// resolvePermissions fills in the permissions of an authenticated identity. For a session it
// reads the roles file (which is re-read when it changes), so a role change or removal takes
// effect on the next request without signing in again.
func (s *orgServer) resolvePermissions(id *identity) {
	switch id.method {
	case "token":
		id.perms = authz.Expand(id.scopes)
	case "grant":
		// A grant gives no permission (authorize checks its runs), except audit:read when it
		// includes the audit log (ADR-0021).
		id.perms = auditPermissions(nil, id)
	case "session":
		if s.creds.roles == nil {
			// A single store without a roles file: every allowed person reads (ADR-0013 §6). With
			// several organisations a session is only bound to one whose roles file names the
			// person (ADR-0018 §3), so this is never reached there; it would mean nothing.
			if !s.multi {
				id.perms = sessionDefaultPermissions
			}
			return
		}
		role, ok, err := s.creds.roles.Lookup(id.subject, id.email, id.emailVerified)
		switch {
		case err != nil:
			id.roleErr = err
		case ok:
			id.role, id.perms = role, authz.RolePermissions(role)
		}
		// Grants held by a person count only for the External Auditor role: a grant never adds to
		// another role, and a person the roles file does not name gets nothing from a grant.
		if id.role == authz.ExternalAuditor && s.creds.grants != nil {
			id.grants, id.grantErr = s.creds.grants.ForPerson(id.subject, id.email, id.emailVerified, s.opts.Now())
			// A grant that includes the audit log adds audit:read (ADR-0021), and nothing else.
			id.perms = auditPermissions(id.perms, id)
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
//
// runScoped is true for the routes in grantRoutes: there, an External Auditor grant that names
// the request's {runId} admits a caller without the permission.
func (s *orgServer) authorize(w http.ResponseWriter, r *http.Request, perm authz.Permission, runScoped bool) *Problem {
	if perm == permPublic {
		return nil
	}
	id, _ := r.Context().Value(identityKey{}).(*identity)
	if id != nil && id.org != s.id {
		// Defence in depth (ADR-0018 §2): the front hands a request only to the organisation its
		// credential belongs to. Anything else is a bug, and nothing is served.
		s.log.Error("request reached another organisation's handlers; refused", "credentialOrg", id.org, "subject", id.subject,
			"method", r.Method, "path", r.URL.Path)
		return internalError()
	}
	if id == nil {
		if !s.authOn && (perm == permAuthenticated || hasPermission(unauthenticatedPermissions, perm)) {
			return nil
		}
		s.log.Warn("permission denied", "reason", "no authenticated caller", "permission", string(perm), "method", r.Method, "path", r.URL.Path)
		return forbidden(fmt.Sprintf("this request needs the permission %q, which is only granted to an authenticated caller", perm))
	}
	if perm == permAuthenticated || hasPermission(id.perms, perm) {
		return nil
	}
	if id.method == "grant" || (id.role == authz.ExternalAuditor && s.creds.grants != nil) {
		return s.authorizeGrant(w, r, id, perm, runScoped)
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
		s.log.Error("roles file cannot be used; nobody has a role until it is fixed", "file", s.creds.roles.Path(), "err", id.roleErr)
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

// authorizeGrant decides for an External Auditor (a grant token, or a signed-in person with that
// role): a GET of a route in grantRoutes whose {runId} an active grant names is allowed, and
// nothing else. The grants were checked against the server's clock for this request
// (authenticate, resolvePermissions), so an expired or revoked grant is not among them.
func (s *orgServer) authorizeGrant(w http.ResponseWriter, r *http.Request, id *identity, perm authz.Permission, runScoped bool) *Problem {
	run := r.PathValue("runId")
	if runScoped && perm == authz.Read && id.grantErr == nil {
		for _, g := range id.grants {
			if g.Covers(run) {
				// Each view is also an audit entry (ADR-0021), written by the server for every request.
				s.log.Info("auditor grant used", "grant", g.Name, "subject", id.subject, "run", run, "method", r.Method, "path", r.URL.Path)
				return nil
			}
		}
	}
	var reason, detail string
	switch {
	case id.grantErr != nil:
		reason = "grants file unavailable"
		s.log.Error("auditor grants file cannot be used; refusing every grant", "file", s.creds.grants.Path(), "err", id.grantErr)
		detail = "your auditor access cannot be determined; ask the server's operator"
	case len(id.grants) == 0:
		reason = "no active auditor grant"
		detail = fmt.Sprintf("the role %q reads only the runs an active auditor grant names, and you have none (none was given, or it expired or was revoked); ask the server's operator", authz.ExternalAuditor)
	case runScoped && perm == authz.Read:
		reason = "run not in the auditor grant"
		detail = "your auditor grant does not cover this run"
	default:
		reason = "route not open to auditor grants"
		detail = "auditor access covers only the runs a grant names: GET /api/v1/runs/{runId}, its report, report.pdf and pack"
	}
	if id.method == "grant" {
		// RFC 6750 §3.1: the token does not enable access to this resource.
		w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope"`)
	}
	s.log.Warn("permission denied", "reason", reason, "subject", id.subject, "role", string(id.role),
		"permission", string(perm), "run", run, "method", r.Method, "path", r.URL.Path)
	return forbidden(detail)
}
