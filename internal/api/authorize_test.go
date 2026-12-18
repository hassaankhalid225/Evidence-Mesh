package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc"
)

// writeRoles writes a roles file into a new temporary directory and returns its path.
func writeRoles(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "roles.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// addVerifiedSession is addSession for a person whose email the identity provider verified.
func addVerifiedSession(t *testing.T, s *Server, sub, email string) string {
	t.Helper()
	id, err := oidc.RandomString(32)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := sessionKey(id)
	now := s.opts.Now()
	s.auth.mu.Lock()
	s.auth.sessions[key] = &session{org: s.orgs[0].id, subject: sub, email: email, emailVerified: true, created: now, lastSeen: now}
	s.auth.mu.Unlock()
	return id
}

// TestRoutesDeclarePermissions fails when a route is registered without a permission, with an
// unknown one, or with a public permission on a path authentication protects (or the reverse).
// It also pins today's route → permission table (ADR-0013 §6, API.md).
func TestRoutesDeclarePermissions(t *testing.T) {
	// New itself refuses a route without a valid permission, the /auth routes included, so an
	// OIDC server that starts proves those; here the API routes are checked one by one.
	s, _, _ := oidcServer(t, t.TempDir(), nil)
	for _, r := range s.routes {
		if err := checkRoutePerm(r); err != nil {
			t.Error(err)
		}
		want := authz.Read
		switch r.Pattern {
		case "/api/v1/health", "/api/v1/openapi.yaml", "/api/v1/auth/methods":
			// The sign-in methods (ADR-0025) are public: the sign-in page needs them before anyone
			// has signed in, and they say only what the /auth routes themselves show.
			want = permPublic
		case "/api/v1/me":
			want = permAuthenticated
		case "/api/v1/drift/issues/change-event":
			// ADR-0013 §7 "Change Event export": read, not pack:generate. The export renders
			// what a reader already sees and signs, stores and records nothing; a loopback
			// caller (read only) can export.
			want = authz.Read
		case "/api/v1/alerts/deliveries", "/api/v1/alerts/routes", "/api/v1/alerts/routes/{name}", "/api/v1/alerts/routes/{name}/test":
			// The alert delivery history and the alert routes: subscription management (ADR-0013
			// §1, ADR-0023 §7).
			want = authz.AlertsAdmin
		case "/api/v1/grants", "/api/v1/grants/{name}/revoke":
			// "Grant External Auditor access" (ADR-0023 §7).
			want = authz.AuditorsGrant
		case "/api/v1/admin/roles":
			// "Manage users, SSO, API keys": the read-only roles view (ADR-0023 §7).
			want = authz.UsersAdmin
		case "/api/v1/fixtures":
			// Listing is read; registering is "Request custom scenarios" (ADR-0013 §7b, ADR-0023 §7).
			if r.Method == http.MethodPost {
				want = authz.ScenariosRequest
			}
		case "/api/v1/audit", "/api/v1/audit/export":
			// "View/export audit log" (PRD §9.11, ADR-0021).
			want = authz.AuditRead
		case "/api/v1/feed.atom", "/api/v1/feed.json", "/api/v1/feed.rss":
			// The authenticated drift feeds (ADR-0013 §7c): feed:read, implied by read.
			want = authz.FeedRead
		case "/api/v1/packs/jobs", "/api/v1/packs/jobs/{jobId}", "/api/v1/packs/jobs/{jobId}/download":
			// Server-side pack generation (ADR-0024): every job route, reads included, needs
			// pack:generate; a job's record names its creator and its result is a signed pack.
			want = authz.PackGenerate
		case "/api/v1/vendor-feed.json":
			// The vendor feed preview (ADR-0013 §7c): feed:vendor, never implied.
			want = authz.FeedVendor
		}
		if r.Perm != want {
			t.Errorf("%s %s: permission %q, want %q", r.Method, r.Pattern, r.Perm, want)
		}
	}
	if len(s.routes) != 48 {
		t.Errorf("%d routes; update this test and the route → permission table in ADR-0013 and API.md", len(s.routes))
	}
	h := func(http.ResponseWriter, *http.Request) *Problem { return nil }
	for name, r := range map[string]route{
		"no permission":        {http.MethodPost, "/api/v1/packs", "", h, "x.test"},
		"unknown permission":   {http.MethodPost, "/api/v1/packs", "write", h, "x.test"},
		"public on protected":  {http.MethodGet, "/api/v1/streams", permPublic, h, "x.test"},
		"protected on public":  {http.MethodGet, "/api/v1/health", authz.Read, h, "x.test"},
		"public auth on login": {http.MethodGet, PathLogin, permAuthenticated, h, "x.test"},
		"no audit action":      {http.MethodGet, "/api/v1/streams", authz.Read, h, ""},
		"bad audit action":     {http.MethodGet, "/api/v1/streams", authz.Read, h, "Streams List"},
	} {
		if err := checkRoutePerm(r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, r := range []route{{http.MethodPost, "/api/v1/packs", authz.PackGenerate, h, "x.test"}, {http.MethodGet, PathCallback, permPublic, h, "x.test"}} {
		if err := checkRoutePerm(r); err != nil {
			t.Errorf("%s %s: %v", r.Method, r.Pattern, err)
		}
	}
}

// representative read routes: JSON, a run, a download, the preview, a feed.
func readRoutes(ts *testStore) []string {
	return []string{"/api/v1/streams", "/api/v1/runs/" + ts.chat[1], "/api/v1/runs/" + ts.chat[1] + "/pack",
		"/api/v1/packs/preview?from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z", "/api/v1/feed.atom", "/api/v1/nope"}
}

// TestRoleMatrixOnRoutes: every role of the PRD matrix against representative routes, plus a
// person the roles file does not name (deny by default).
func TestRoleMatrixOnRoutes(t *testing.T) {
	ts := newTestStore(t)
	var people []string
	for _, r := range authz.Roles {
		people = append(people, `{"subject":"sub-`+strings.ReplaceAll(string(r), " ", "-")+`","role":"`+string(r)+`"}`)
	}
	logs := &syncBuffer{}
	s, _, _ := oidcServer(t, ts.root, func(o *Options) {
		o.RolesFile = writeRoles(t, `{"version":1,"people":[`+strings.Join(people, ",")+`]}`)
		o.Logger = slog.New(slog.NewTextHandler(logs, nil))
	})
	for _, role := range append(append([]authz.Role{}, authz.Roles...), "") {
		sub := "sub-" + strings.ReplaceAll(string(role), " ", "-")
		if role == "" {
			sub = "not-in-the-file"
		}
		cookie := addSession(t, s, sub, "", "")
		canRead := authz.Grants(role, authz.Read)
		for _, p := range readRoutes(ts) {
			rec := withCookie(t, s, p, cookie)
			switch {
			case p == "/api/v1/nope": // routing comes before authorisation: unknown paths stay 404
				problem(t, rec, http.StatusNotFound, ProblemNotFound)
			case canRead && rec.Code != http.StatusOK:
				t.Errorf("%q %s: %d %s", role, p, rec.Code, rec.Body.String())
			case !canRead:
				pr := problem(t, rec, http.StatusForbidden, ProblemForbidden)
				if rec.Header().Get("WWW-Authenticate") != "" {
					t.Errorf("%q: WWW-Authenticate on a session 403", role)
				}
				if role == "" && !strings.Contains(pr.Detail, "no role") || role != "" && !strings.Contains(pr.Detail, string(role)) {
					t.Errorf("%q: detail %q", role, pr.Detail)
				}
			}
		}
		// /me needs no permission, and reports the role and its permissions.
		me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", cookie))
		if me.Method != "session" || me.Role != string(role) || !reflect.DeepEqual(me.Permissions, authz.Sorted(authz.RolePermissions(role))) || me.Scopes != nil {
			t.Errorf("%q: me %+v", role, me)
		}
	}
	// External Auditor without a grants file: nothing but /me (grants: grants_test.go, ADR-0013 §4).
	auditor := addSession(t, s, "sub-External-Auditor", "", "")
	if me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", auditor)); len(me.Permissions) != 0 || me.Role != "External Auditor" {
		t.Fatalf("auditor %+v", me)
	}
	l := logs.String()
	for _, want := range []string{`msg="permission denied"`, `reason="no role in the roles file"`, `reason="role does not grant the permission"`,
		`role="External Auditor"`, "subject=not-in-the-file", "permission=read"} {
		if !strings.Contains(l, want) {
			t.Errorf("log lacks %s:\n%s", want, l)
		}
	}
}

// Email entries count only for a verified address; a subject entry wins over an email entry.
func TestRolesByEmail(t *testing.T) {
	ts := newTestStore(t)
	s, _, _ := oidcServer(t, ts.root, func(o *Options) {
		o.RolesFile = writeRoles(t, `{"version":1,"people":[{"email":"Alice@Example.com","role":"Viewer"},{"subject":"bob","role":"External Auditor"},{"email":"bob@example.com","role":"Owner"}]}`)
	})
	if rec := withCookie(t, s, "/api/v1/streams", addVerifiedSession(t, s, "alice-sub", "alice@example.com")); rec.Code != http.StatusOK {
		t.Fatalf("verified email: %d", rec.Code)
	}
	problem(t, withCookie(t, s, "/api/v1/streams", addSession(t, s, "alice-sub", "alice@example.com", "")), http.StatusForbidden, ProblemForbidden)
	problem(t, withCookie(t, s, "/api/v1/streams", addVerifiedSession(t, s, "bob", "bob@example.com")), http.StatusForbidden, ProblemForbidden)
}

// The sign-in flow records email_verified in the session, so an email entry works end to end.
func TestRolesAfterSignIn(t *testing.T) {
	ts := newTestStore(t)
	s, idp, _ := oidcServer(t, ts.root, func(o *Options) {
		o.RolesFile = writeRoles(t, `{"version":1,"people":[{"email":"alice@example.com","role":"Analyst"}]}`)
	})
	rec := signIn(t, s, idp, "/")
	c := cookieOf(t, rec, SessionCookie)
	if c == nil {
		t.Fatalf("no session: %d", rec.Code)
	}
	if me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", c.Value)); me.Role != "Analyst" {
		t.Fatalf("me %+v", me)
	}
}

// Without a roles file every allowed person keeps today's access: read, and no role.
func TestNoRolesFileKeepsRead(t *testing.T) {
	ts := newTestStore(t)
	s, _, _ := oidcServer(t, ts.root, nil)
	cookie := addSession(t, s, "anyone-allowed", "", "")
	for _, p := range readRoutes(ts)[:5] {
		if rec := withCookie(t, s, p, cookie); rec.Code != http.StatusOK {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", cookie))
	if me.Role != "" || !reflect.DeepEqual(me.Permissions, []string{"read", "feed:read"}) {
		t.Fatalf("me %+v", me)
	}
	// Reserved permissions are not granted by default: a future pack:generate route would refuse.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if p := checkPerm(t, s, req, cookie, authz.PackGenerate); p == nil || p.Status != http.StatusForbidden {
		t.Fatalf("pack:generate without a roles file: %+v", p)
	}
}

// checkPerm authenticates req with the session cookie and runs the central check for perm.
func checkPerm(t *testing.T, s *Server, req *http.Request, cookie string, perm authz.Permission) *Problem {
	t.Helper()
	rec := httptest.NewRecorder()
	org := s.orgs[0]
	if cookie != "" {
		req.Header.Set("Cookie", SessionCookie+"="+cookie)
		o, id, p := s.authenticate(rec, req)
		if p != nil {
			t.Fatalf("authenticate: %+v", p)
		}
		org = o
		req = req.WithContext(context.WithValue(req.Context(), identityKey{}, id))
	}
	return org.authorize(rec, req, perm, false)
}

// Reserved permissions follow the matrix: an Owner may generate packs, a Viewer may not; with no
// authentication at all, nothing beyond read is granted.
func TestReservedPermissions(t *testing.T) {
	ts := newTestStore(t)
	s, _, _ := oidcServer(t, ts.root, func(o *Options) {
		o.RolesFile = writeRoles(t, `{"version":1,"people":[{"subject":"o","role":"Owner"},{"subject":"v","role":"Viewer"},{"subject":"a","role":"Analyst"}]}`)
	})
	owner, viewer, analyst := addSession(t, s, "o", "", ""), addSession(t, s, "v", "", ""), addSession(t, s, "a", "", "")
	req := func() *http.Request { return httptest.NewRequest(http.MethodPost, "/api/v1/packs", nil) }
	for _, c := range []struct {
		cookie string
		perm   authz.Permission
		ok     bool
	}{
		{owner, authz.PackGenerate, true}, {owner, authz.BillingAdmin, true},
		{viewer, authz.PackGenerate, false}, {viewer, authz.AlertsAdmin, false},
		{analyst, authz.AlertsAdmin, true}, {analyst, authz.PackGenerate, false}, {analyst, authz.AuditRead, false},
	} {
		if p := checkPerm(t, s, req(), c.cookie, c.perm); (p == nil) != c.ok {
			t.Errorf("%s: %+v", c.perm, p)
		}
	}
	none := newServer(t, ts.root, Options{})
	if p := checkPerm(t, none, req(), "", authz.Read); p != nil {
		t.Fatalf("read without auth: %+v", p)
	}
	if p := checkPerm(t, none, req(), "", authz.PackGenerate); p == nil || p.Type != ProblemForbidden {
		t.Fatalf("pack:generate without auth: %+v", p)
	}
}

func TestTokenScopesOnRoutes(t *testing.T) {
	ts := newTestStore(t)
	file := filepath.Join(t.TempDir(), "tokens.jsonl")
	// A token file written before ADR-0013: no scopes field. It still reads.
	oldTok, err := apitoken.Generate()
	if err != nil {
		t.Fatal(err)
	}
	old := `{"name":"legacy","sha256":"` + apitoken.Hash(oldTok) + `","created":"2026-12-01T00:00:00Z"}` + "\n"
	if err := os.WriteFile(file, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	readTok, err := apitoken.AddScoped(file, "reader", fixedNow, time.Time{}, []string{"read"})
	if err != nil {
		t.Fatal(err)
	}
	genTok, err := apitoken.AddScoped(file, "generator", fixedNow, time.Time{}, []string{"pack:generate"})
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	s := newServer(t, ts.root, Options{APITokensFile: file, Logger: slog.New(slog.NewTextHandler(logs, nil))})
	bearer := func(target, tok string) *httptest.ResponseRecorder {
		return do(t, s, http.MethodGet, target, "Authorization", "Bearer "+tok)
	}
	for _, p := range readRoutes(ts)[:5] {
		for name, tok := range map[string]string{"legacy": oldTok, "reader": readTok} {
			if rec := bearer(p, tok); rec.Code != http.StatusOK {
				t.Errorf("%s %s: %d", name, p, rec.Code)
			}
		}
		rec := bearer(p, genTok)
		pr := problem(t, rec, http.StatusForbidden, ProblemForbidden)
		want := "read"
		if strings.HasPrefix(p, "/api/v1/feed.") {
			want = "feed:read" // the drift feeds need feed:read, which read implies (authz.Expand)
		}
		if got := rec.Header().Get("WWW-Authenticate"); got != `Bearer error="insufficient_scope", scope="`+want+`"` || !strings.Contains(pr.Detail, `"generator"`) {
			t.Errorf("%s: %q %q", p, got, pr.Detail)
		}
	}
	for tok, want := range map[string]MeResponse{
		oldTok: {Method: "token", Subject: "token:legacy", TokenName: "legacy", Scopes: []string{"read"}, Permissions: []string{"read", "feed:read"}},
		genTok: {Method: "token", Subject: "token:generator", TokenName: "generator", Scopes: []string{"pack:generate"}, Permissions: []string{"pack:generate"}},
	} {
		if me := decode[MeResponse](t, bearer("/api/v1/me", tok)); !reflect.DeepEqual(me, want) {
			t.Errorf("me %+v, want %+v", me, want)
		}
	}
	l := logs.String()
	if !strings.Contains(l, `reason="token scope missing"`) || !strings.Contains(l, "token=generator") {
		t.Fatalf("log:\n%s", l)
	}
	for _, tok := range []string{oldTok, readTok, genTok} {
		if strings.Contains(l, tok) {
			t.Fatal("token value in the log")
		}
	}
}

// A role change or removal takes effect on the next request; a broken roles file refuses
// everyone (fail closed) and is logged; fixing it restores access.
func TestRolesFileReload(t *testing.T) {
	ts := newTestStore(t)
	logs := &syncBuffer{}
	path := writeRoles(t, `{"version":1,"people":[{"subject":"u","role":"Viewer"}]}`)
	s, _, _ := oidcServer(t, ts.root, func(o *Options) {
		o.RolesFile = path
		o.Logger = slog.New(slog.NewTextHandler(logs, nil))
	})
	cookie := addSession(t, s, "u", "", "")
	write := func(body string, step int) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		mt := fixedNow.Add(time.Duration(step) * time.Minute)
		if err := os.Chtimes(path, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	if rec := withCookie(t, s, "/api/v1/streams", cookie); rec.Code != http.StatusOK {
		t.Fatalf("viewer: %d", rec.Code)
	}
	write(`{"version":1,"people":[{"subject":"u","role":"External Auditor"}]}`, 1)
	problem(t, withCookie(t, s, "/api/v1/streams", cookie), http.StatusForbidden, ProblemForbidden)
	write(`{"version":1,"people":[{"subject":"u","role":"Viewer"}]}`, 2)
	if rec := withCookie(t, s, "/api/v1/streams", cookie); rec.Code != http.StatusOK {
		t.Fatalf("viewer again: %d", rec.Code)
	}
	write(`{"version":1,"people":[{"subject":"u","role":"Viewer","extra":true}]}`, 3)
	pr := problem(t, withCookie(t, s, "/api/v1/streams", cookie), http.StatusForbidden, ProblemForbidden)
	if !strings.Contains(pr.Detail, "cannot be determined") || strings.Contains(pr.Detail, path) {
		t.Fatalf("detail %q", pr.Detail)
	}
	if me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", cookie)); me.Role != "" || len(me.Permissions) != 0 {
		t.Fatalf("me with a broken roles file: %+v", me)
	}
	if !strings.Contains(logs.String(), "roles file cannot be used") {
		t.Fatalf("log:\n%s", logs.String())
	}
	write(`{"version":1,"people":[{"subject":"u","role":"Viewer"}]}`, 4)
	if rec := withCookie(t, s, "/api/v1/streams", cookie); rec.Code != http.StatusOK {
		t.Fatalf("after fix: %d", rec.Code)
	}
}

func TestRolesConfigErrors(t *testing.T) {
	root := t.TempDir()
	good := writeRoles(t, `{"version":1,"people":[]}`)
	tokens := filepath.Join(t.TempDir(), "tokens.jsonl")
	if _, err := apitoken.Add(tokens, "ci", fixedNow); err != nil {
		t.Fatal(err)
	}
	oidcOpts := func() *OIDCOptions {
		return &OIDCOptions{Issuer: "https://idp.example", ClientID: "c", ClientSecret: "s", RedirectURL: testRedirect, AllowSubjects: []string{"u"}}
	}
	if _, err := New(root, Options{OIDC: oidcOpts(), RolesFile: good}); err != nil {
		t.Fatal(err)
	}
	for name, o := range map[string]Options{
		"roles without any auth":    {RolesFile: good},
		"roles with tokens only":    {RolesFile: good, APITokensFile: tokens},
		"malformed roles":           {OIDC: oidcOpts(), RolesFile: writeRoles(t, `{"version":1,"people":[{"subject":"u","role":"Root"}]}`)},
		"unknown field in roles":    {OIDC: oidcOpts(), RolesFile: writeRoles(t, `{"version":1,"people":[],"groups":[]}`)},
		"missing roles file":        {OIDC: oidcOpts(), RolesFile: filepath.Join(root, "missing.json")},
		"roles file is a directory": {OIDC: oidcOpts(), RolesFile: root},
	} {
		if _, err := New(root, o); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
