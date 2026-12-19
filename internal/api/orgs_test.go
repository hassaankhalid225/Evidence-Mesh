package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc/oidctest"
)

// Organisation isolation (ADR-0018, PRD F-ADM-06 / FR-ADM-04).

// testOrg is one organisation of a multi-organisation test server: its own run store (with an
// alert delivery history), watcher directory, token file, roles file and grants file, and one
// credential of each kind.
type testOrg struct {
	id, name string
	ts       *testStore
	root     string // the store served (a copy of ts.root with a delivery history)
	watch    string
	tokens   string
	roles    string
	grants   string
	routes   string // alert routes file (ADR-0023); created by the first write
	token    string // API token with read and alerts:admin
	grantTok string // grant token for the store's chat run 1
	owner    string // subject the roles file makes Owner
	auditor  string // subject the roles file makes External Auditor (with a person grant)
	runs     []string
	ledger   string // SHA-256 of the served ledger file
}

func newTestOrg(t *testing.T, id, name string, extraRuns int) *testOrg {
	t.Helper()
	ts := newTestStore(t)
	for i := 0; i < extraRuns; i++ {
		ts.addRun(t, bundletest.T0.Add(time.Duration(10+i)*time.Hour))
	}
	dir := t.TempDir()
	o := &testOrg{id: id, name: name, ts: ts, root: withDeliveryHistory(t, ts.root), watch: newWatchDir(t),
		tokens: filepath.Join(dir, "tokens.jsonl"), roles: filepath.Join(dir, "roles.json"), grants: filepath.Join(dir, "grants.jsonl"),
		routes: filepath.Join(dir, "alert-routes.yaml"), owner: id + "-owner", auditor: id + "-auditor", runs: append(append([]string(nil), ts.chat...), ts.mail)}
	var err error
	if o.token, err = apitoken.AddScoped(o.tokens, id+"-ci", fixedNow, time.Time{}, []string{"read", "alerts:admin"}); err != nil {
		t.Fatal(err)
	}
	roles := `{"version":1,"people":[{"subject":"` + o.owner + `","role":"Owner"},{"subject":"` + o.auditor +
		`","role":"External Auditor"},{"subject":"both","role":"Viewer"}]}`
	if err := os.WriteFile(o.roles, []byte(roles), 0o600); err != nil {
		t.Fatal(err)
	}
	o.grantTok = addGrant(t, o.grants, grant.Request{Name: id + "-grant", Token: true, Runs: []string{ts.chat[1]}})
	addGrant(t, o.grants, grant.Request{Name: id + "-person", Subject: o.auditor, Runs: []string{ts.chat[2]}})
	b, err := os.ReadFile(filepath.Join(o.root, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	o.ledger = hex.EncodeToString(sum[:])
	return o
}

func (o *testOrg) options() OrgOptions {
	return OrgOptions{ID: o.id, Name: o.name, Store: o.root, WatchDir: o.watch, APITokensFile: o.tokens, RolesFile: o.roles,
		AuditorGrantsFile: o.grants, AlertRoutesFile: o.routes}
}

// testOIDC is sign-in configuration that admits every test subject; the fake identity provider
// is only needed for the full sign-in flow (TestOrgSessions).
func testOIDC(idp *oidctest.IdP) *OIDCOptions {
	o := &OIDCOptions{Issuer: "https://idp.example", ClientID: "c", ClientSecret: "s", RedirectURL: testRedirect,
		AllowSubjects: []string{"a-owner", "a-auditor", "b-owner", "b-auditor", "both", "nobody", "user-1"}}
	if idp != nil {
		o.Issuer, o.ClientID, o.ClientSecret = idp.Issuer, idp.ClientID, idp.ClientSecret
	}
	return o
}

// twoOrgs builds organisations a and b (b has one more run, so their stores differ in shape as
// well as in every run ID and key) and a server for both.
func twoOrgs(t *testing.T, edit func(*Options)) (*Server, *testOrg, *testOrg) {
	t.Helper()
	a, b := newTestOrg(t, "a", "Org A", 0), newTestOrg(t, "b", "Org B", 1)
	opts := Options{Now: func() time.Time { return fixedNow }, OIDC: testOIDC(nil)}
	if edit != nil {
		edit(&opts)
	}
	s, err := NewMulti([]OrgOptions{a.options(), b.options()}, opts)
	if err != nil {
		t.Fatal(err)
	}
	return s, a, b
}

// singleStore is the reference: a server over one organisation's store and files only, as
// emserver --store builds it.
func singleStore(t *testing.T, o *testOrg) *Server {
	t.Helper()
	return newServer(t, o.root, Options{OIDC: testOIDC(nil), WatchDir: o.watch, APITokensFile: o.tokens, RolesFile: o.roles,
		AuditorGrantsFile: o.grants, AlertRoutesFile: o.routes})
}

// addOrgSession creates a session bound to organisation org directly and returns its cookie value.
func addOrgSession(t *testing.T, s *Server, org, sub string) string {
	t.Helper()
	id, err := oidc.RandomString(32)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := sessionKey(id)
	now := s.opts.Now()
	s.auth.mu.Lock()
	s.auth.sessions[key] = &session{org: org, subject: sub, created: now, lastSeen: now}
	s.auth.mu.Unlock()
	return id
}

// credential is how a request authenticates: header name and value for one server.
type credential struct {
	kind string
	hdr  func(s *Server) []string
}

// credentialsOf are one credential of each kind for organisation o. Sessions are created on the
// server they are used with (bound to o there; a single-store server has one organisation).
func credentialsOf(t *testing.T, o *testOrg) []credential {
	session := func(sub string) func(s *Server) []string {
		return func(s *Server) []string {
			return []string{"Cookie", SessionCookie + "=" + addOrgSession(t, s, s.byIDOr(o.id), sub)}
		}
	}
	return []credential{
		{"token", func(*Server) []string { return []string{"Authorization", "Bearer " + o.token} }},
		{"grant token", func(*Server) []string { return []string{"Authorization", "Bearer " + o.grantTok} }},
		{"owner session", session(o.owner)},
		{"auditor session", session(o.auditor)},
	}
}

// byIDOr returns id when the server has that organisation, else its only one (single store).
func (s *Server) byIDOr(id string) string {
	if s.byID[id] != nil {
		return id
	}
	return s.orgs[0].id
}

// routeTargets are concrete requests for every route of the route table: each {runId} filled with
// runs of both organisations and an unknown run, each route's useful queries with the identifiers
// of both organisations, and an org parameter naming the other organisation (always refused).
func routeTargets(t *testing.T, s *Server, a, b *testOrg) []string {
	t.Helper()
	ids := []string{a.runs[0], a.ts.chat[1], b.runs[0], b.ts.chat[1], b.runs[len(b.runs)-1], noSuchRun}
	issueParams := func(o *testOrg) []string {
		ref := singleStore(t, o)
		var out []string
		for _, is := range decode[DriftIssuesResponse](t, do(t, ref, http.MethodGet, "/api/v1/drift/issues?status=all",
			"Authorization", "Bearer "+o.token)).Issues {
			out = append(out, "stream="+url.QueryEscape(is.Stream)+"&signature="+url.QueryEscape(is.Signature))
		}
		if len(out) == 0 {
			t.Fatal("no drift issue in the test store")
		}
		return out
	}
	issues := append(issueParams(a), issueParams(b)...)
	period := "from=" + url.QueryEscape(bundletest.T0.Add(-time.Hour).Format(time.RFC3339)) + "&to=" +
		url.QueryEscape(bundletest.T0.Add(24*time.Hour).Format(time.RFC3339))
	queries := map[string][]string{
		"/api/v1/runs":                      {"stream=" + url.QueryEscape(CHAT), "limit=1"},
		"/api/v1/drift/issues":              {"status=all"},
		"/api/v1/drift/issues/detail":       issues,
		"/api/v1/drift/issues/change-event": append(issues, issues[0]+"&format=html", issues[len(issues)-1]+"&format=html"),
		"/api/v1/drift/issues/raw":          rawSides(issues),
		"/api/v1/keys/history":              {"x=1"},
		"/api/v1/keys/history.jsonl":        {"x=1"},
		"/api/v1/packs/preview":             {period},
		"/api/v1/weekly":                    {"week=2026-W49"},
		"/api/v1/weekly/report":             {"week=2026-W49"},
		"/api/v1/weekly/report.pdf":         {"week=2026-W49"},
		"/api/v1/alerts/deliveries":         {"state=failed", "deliveryId=" + histDeliveredID},
		"/api/v1/runs/{runId}/report":       {"format=html"},
		"/api/v1/runs/{runId}/pack":         {"x=1"},
		"/api/v1/runs/{runId}":              {"x=1"},
		"/api/v1/drift/events":              {"limit=1"},
		"/api/v1/gaps":                      {"limit=1"},
		"/api/v1/changes":                   {"limit=1"},
		"/api/v1/runs/{runId}/report.pdf":   {"x=1"},
		"/api/v1/heads":                     {"x=1"},
		"/api/v1/fixtures":                  {"x=1"},
		"/api/v1/streams":                   {"x=1"},
		"/api/v1/me":                        {"x=1"},
		"/api/v1/feed.atom":                 {"x=1"},
		"/api/v1/feed.json":                 {"x=1"},
		// A multi-organisation server never serves the vendor feed (NewMulti refuses VendorFeed):
		// both sides answer 404 (or 400 for a parameter), and nothing of the other organisation.
		"/api/v1/vendor-feed.json": {"provider=sim", "suspected=true"},
		"/api/v1/feed.rss":         {"x=1"},
		"/api/v1/health":           {"x=1"},
		"/api/v1/openapi.yaml":     {"x=1"},
		"/api/v1/auth/methods":     {"x=1"},
		"/api/v1/audit":            {"limit=1", "outcome=started&limit=2", "subject=" + a.owner, "subject=" + b.owner},
		"/api/v1/audit/export":     {"x=1"},
		// The write routes' GETs (ADR-0023); their writes are checked by TestOrgWritesIsolated.
		"/api/v1/fixtures/{name}/{version}": {"x=1"},
		"/api/v1/alerts/routes":             {"x=1"},
		"/api/v1/alerts/routes/{name}":      {"x=1"},
		"/api/v1/alerts/routes/{name}/test": {"x=1"},
		"/api/v1/grants":                    {"x=1"},
		"/api/v1/grants/{name}/revoke":      {"x=1"},
		"/api/v1/admin/roles":               {"x=1"},
		// Pack jobs (ADR-0024): this table sends GET, so the create and cancel routes answer 405
		// on both servers; TestOrgPackJobIsolation creates a job of B and asks for it as A.
		"/api/v1/packs/jobs":                  {"x=1"},
		"/api/v1/packs/jobs/{jobId}":          {"x=1"},
		"/api/v1/packs/jobs/{jobId}/download": {"x=1"},
	}
	var out []string
	for _, rt := range s.routes {
		qs, ok := queries[rt.Pattern]
		if !ok {
			t.Fatalf("route %s %s has no cross-organisation test queries; add them here", rt.Method, rt.Pattern)
		}
		paths := []string{rt.Pattern}
		if strings.Contains(rt.Pattern, "{name}") {
			// Each organisation's own names: a's and b's grant, an alert route and a fixture set.
			paths = nil
			for _, n := range []string{"a-grant", "b-grant", "ops", "sim-chat-core"} {
				paths = append(paths, strings.NewReplacer("{name}", n, "{version}", "1.0.0").Replace(rt.Pattern))
			}
		}
		if strings.Contains(rt.Pattern, "{runId}") {
			paths = nil
			for _, id := range ids {
				paths = append(paths, strings.ReplaceAll(rt.Pattern, "{runId}", id))
			}
		}
		if strings.Contains(rt.Pattern, "{jobId}") {
			paths = []string{strings.ReplaceAll(rt.Pattern, "{jobId}", "job_0123456789abcdef01234567"),
				strings.ReplaceAll(rt.Pattern, "{jobId}", "job_x")}
		}
		for _, p := range paths {
			out = append(out, p, p+"?org=b", p+"?org=a")
			for _, q := range qs {
				out = append(out, p+"?"+q, p+"?"+q+"&org=b")
			}
		}
	}
	return out
}

// rawSides is each issue query with side=before and side=after.
func rawSides(issues []string) []string {
	var out []string
	for _, q := range issues {
		out = append(out, q+"&side=before", q+"&side=after")
	}
	return out
}

// CHAT is the chat stream of the test store.
const CHAT = "sim/chat/sim-chat-core/sim-list-all"

// answer is what a response shows a client.
type answer struct {
	status int
	header map[string]string
	body   []byte
	audit  bool // an audit page, checked by answerOf (the body is a constant)
}

func answerOf(t *testing.T, rec *httptest.ResponseRecorder, target string) answer {
	t.Helper()
	a := answer{status: rec.Code, header: map[string]string{}, body: rec.Body.Bytes()}
	for _, h := range []string{"Content-Type", "ETag", "Repr-Digest", "Content-Disposition", "WWW-Authenticate", "Allow"} {
		a.header[h] = rec.Header().Get(h)
	}
	// Request IDs are random per request, so two servers never agree on them: compare the
	// problem documents without theirs (the X-Request-Id header is not compared either).
	if rid := rec.Header().Get(headerRequestID); rid != "" && strings.HasPrefix(rec.Header().Get("Content-Type"), "application/problem+json") {
		a.body = bytes.Replace(a.body, []byte(`,"requestId":"`+rid+`"`), nil, 1)
	}
	if strings.HasPrefix(target, "/api/v1/audit") && rec.Code == http.StatusOK {
		// Audit pages differ between the two servers by design (request IDs, and a single-store
		// server's log also holds the unauthenticated requests a multi-organisation server keeps
		// in its server log), and an organisation's log rightly names the run IDs its own callers
		// asked about, whatever organisation they belong to. What must hold: every entry is of
		// the organisation whose log it is. Then the body is compared as a constant.
		var page struct {
			Organisation string           `json:"organisation"`
			Entries      []auditlog.Entry `json:"entries"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || page.Organisation == "" {
			t.Fatalf("GET %s: audit answer %v %.200s", target, err, rec.Body.Bytes())
		}
		for _, e := range page.Entries {
			if e.Org != page.Organisation {
				t.Fatalf("GET %s: the audit log of %s holds an entry of %s", target, page.Organisation, e.Org)
			}
		}
		a.body = []byte("an audit page of one organisation")
		a.header["Content-Disposition"], a.header["ETag"] = "", ""
		a.audit = true
	}
	if strings.HasPrefix(target, "/api/v1/me") && rec.Code == http.StatusOK {
		// The only difference allowed: /me names the organisation on a multi-organisation server.
		var m map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		delete(m, "organisation")
		delete(m, "organisations")
		// Each server makes its own random CSRF token for a session (ADR-0023 §1).
		if _, ok := m["csrfToken"]; ok {
			m["csrfToken"] = "(random)"
		}
		a.body, _ = json.Marshal(m)
		a.header["ETag"] = ""
	}
	return a
}

// TestOrgIsolationRouteTable is FR-ADM-04's test: for every route of the route table, every kind
// of credential of organisation A gets from the multi-organisation server exactly what a server
// over A's store alone answers (so nothing of B's), and never one of B's run IDs or its ledger
// hash, whatever run, issue, org parameter or header the request names. And the same for B.
func TestOrgIsolationRouteTable(t *testing.T) {
	s, a, b := twoOrgs(t, nil)
	targets := routeTargets(t, s, a, b)
	hostile := [][]string{nil, {"X-EvidenceMesh-Org", "b"}, {"X-Organisation", "a"}, {"Forwarded", "host=b"}}
	for _, pair := range [][2]*testOrg{{a, b}, {b, a}} {
		own, other := pair[0], pair[1]
		ref := singleStore(t, own)
		markers := append(append([]string(nil), other.runs...), other.ledger)
		seenOwn := false
		for _, cred := range credentialsOf(t, own) {
			multiHdr, refHdr := cred.hdr(s), cred.hdr(ref)
			for i, target := range targets {
				// Each target with one of the hostile headers in turn (every combination is slow, and
				// the headers are read by nothing).
				for _, extra := range [][]string{hostile[i%len(hostile)]} {
					got := answerOf(t, do(t, s, http.MethodGet, target, append(append([]string(nil), multiHdr...), extra...)...), target)
					want := answerOf(t, do(t, ref, http.MethodGet, target, append(append([]string(nil), refHdr...), extra...)...), target)
					if got.status != want.status || !reflect.DeepEqual(got.header, want.header) || !bytes.Equal(got.body, want.body) {
						t.Fatalf("%s of %s, GET %s %v: multi-organisation answer differs from %s's own server:\n got %d %v %.300s\nwant %d %v %.300s",
							cred.kind, own.id, target, extra, own.id, got.status, got.header, got.body, want.status, want.header, want.body)
					}
					named := false
					for _, m := range markers {
						named = named || strings.Contains(target, m)
					}
					for _, m := range markers {
						if !named && bytes.Contains(got.body, []byte(m)) {
							t.Fatalf("%s of %s, GET %s: the answer holds %s of organisation %s", cred.kind, own.id, target, m, other.id)
						}
					}
					if got.status == http.StatusOK && bytes.Contains(got.body, []byte(own.runs[0])) {
						seenOwn = true
					}
				}
			}
		}
		if !seenOwn {
			t.Fatalf("organisation %s never saw its own data: the test proves nothing", own.id)
		}
	}
}

// A run of organisation B named in a request with A's credential is not found (or, for a grant,
// not covered), and with B's credential it is served: the same URL, two organisations.
func TestOrgRunOfAnotherOrganisation(t *testing.T) {
	s, a, b := twoOrgs(t, nil)
	run := "/api/v1/runs/" + b.ts.chat[1]
	if rec := do(t, s, http.MethodGet, run, "Authorization", "Bearer "+b.token); rec.Code != http.StatusOK {
		t.Fatalf("B's token on B's run: %d %s", rec.Code, rec.Body.String())
	}
	problem(t, do(t, s, http.MethodGet, run, "Authorization", "Bearer "+a.token), http.StatusNotFound, ProblemNotFound)
	problem(t, do(t, s, http.MethodGet, run, "Authorization", "Bearer "+a.grantTok), http.StatusForbidden, ProblemForbidden)
	problem(t, do(t, s, http.MethodGet, run, "Cookie", SessionCookie+"="+addOrgSession(t, s, "a", a.owner)), http.StatusNotFound, ProblemNotFound)
	// A grant of A that names B's run (written without `emctl grants new --store`, which would
	// refuse it) opens the route, and A's store has no such run.
	tok := addGrant(t, a.grants, grant.Request{Name: "names-b", Token: true, Runs: []string{b.ts.chat[1]}})
	problem(t, do(t, s, http.MethodGet, run, "Authorization", "Bearer "+tok), http.StatusNotFound, ProblemNotFound)
	problem(t, do(t, s, http.MethodGet, run+"/pack", "Authorization", "Bearer "+tok), http.StatusNotFound, ProblemNotFound)
}

func TestOrgMe(t *testing.T) {
	s, a, b := twoOrgs(t, nil)
	me := decode[MeResponse](t, do(t, s, http.MethodGet, "/api/v1/me", "Authorization", "Bearer "+b.token))
	if me.Organisation == nil || *me.Organisation != (MeOrganisation{ID: "b", Name: "Org B"}) || me.Organisations != nil || me.TokenName != "b-ci" {
		t.Fatalf("token: %+v", me)
	}
	me = decode[MeResponse](t, do(t, s, http.MethodGet, "/api/v1/me", "Authorization", "Bearer "+a.grantTok))
	if me.Organisation == nil || me.Organisation.ID != "a" || me.GrantName != "a-grant" || me.Organisations != nil {
		t.Fatalf("grant: %+v", me)
	}
	me = decode[MeResponse](t, do(t, s, http.MethodGet, "/api/v1/me", "Cookie", SessionCookie+"="+addOrgSession(t, s, "b", "both")))
	want := []MeOrganisation{{ID: "a", Name: "Org A"}, {ID: "b", Name: "Org B"}}
	if me.Organisation.ID != "b" || me.Organisations == nil || !reflect.DeepEqual(*me.Organisations, want) || me.Role != "Viewer" {
		t.Fatalf("session of a member of both: %+v", me)
	}
	me = decode[MeResponse](t, do(t, s, http.MethodGet, "/api/v1/me", "Cookie", SessionCookie+"="+addOrgSession(t, s, "a", "a-owner")))
	if me.Organisations == nil || !reflect.DeepEqual(*me.Organisations, want[:1]) || me.Role != "Owner" {
		t.Fatalf("session of a member of a: %+v", me)
	}
	// A single-store server's /me is unchanged: no organisation fields.
	if body := do(t, singleStore(t, a), http.MethodGet, "/api/v1/me", "Authorization", "Bearer "+a.token).Body.String(); strings.Contains(body, "organisation") {
		t.Fatalf("single-store /me names an organisation: %s", body)
	}
}

// API tokens and grant tokens belong to the organisation whose file holds their hash, and only to
// one: a hash in two files is refused at start and, if it appears later, refused per request.
func TestOrgTokenBinding(t *testing.T) {
	var logs syncBuffer
	s, a, b := twoOrgs(t, func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(&logs, nil)) })
	streams := func(tok string) *httptest.ResponseRecorder {
		return do(t, s, http.MethodGet, "/api/v1/streams", "Authorization", "Bearer "+tok)
	}
	if streams(a.token).Code != http.StatusOK || streams(b.token).Code != http.StatusOK {
		t.Fatal("each organisation's token must work")
	}
	if !strings.Contains(logs.String(), "org=a") || !strings.Contains(logs.String(), "org=b") {
		t.Fatalf("log lines must name the organisation:\n%s", logs.String())
	}
	// B's token line copied into A's token file while running: neither organisation honours it.
	aLines, err := os.ReadFile(a.tokens)
	if err != nil {
		t.Fatal(err)
	}
	bEntries, err := apitoken.ReadFile(b.tokens)
	if err != nil {
		t.Fatal(err)
	}
	bEntries[0].Name = "copied"
	if err := os.WriteFile(a.tokens, append(aLines, apitoken.Marshal(bEntries)...), 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, a.tokens, 1)
	problem(t, streams(b.token), http.StatusUnauthorized, ProblemUnauthenticated)
	if !strings.Contains(logs.String(), "several organisations") {
		t.Fatalf("an ambiguous token must be logged:\n%s", logs.String())
	}
	if streams(a.token).Code != http.StatusOK {
		t.Fatal("A's own token must still work")
	}
	// A token file that breaks refuses its own organisation's tokens only.
	if err := os.WriteFile(a.tokens, []byte("not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, a.tokens, 2)
	problem(t, streams(a.token), http.StatusUnauthorized, ProblemUnauthenticated)
	if streams(b.token).Code != http.StatusOK {
		t.Fatal("B's token must not depend on A's token file")
	}
	if !strings.Contains(logs.String(), "token file unavailable") {
		t.Fatalf("a broken token file must be logged:\n%s", logs.String())
	}
	// The same for grant tokens: one copied into the other organisation's grants file.
	gs, err := grant.ReadFile(b.grants)
	if err != nil {
		t.Fatal(err)
	}
	ag, err := grant.ReadFile(a.grants)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gs {
		if g.SHA256 != "" {
			g.Name = "copied"
			ag = append(ag, g)
		}
	}
	if err := os.WriteFile(a.grants, grant.Marshal(ag), 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, a.grants, 3)
	problem(t, do(t, s, http.MethodGet, "/api/v1/runs/"+b.ts.chat[1], "Authorization", "Bearer "+b.grantTok), http.StatusUnauthorized, ProblemUnauthenticated)
	if rec := do(t, s, http.MethodGet, "/api/v1/runs/"+a.ts.chat[1], "Authorization", "Bearer "+a.grantTok); rec.Code != http.StatusOK {
		t.Fatalf("A's grant token: %d", rec.Code)
	}
	// Tokens never appear in the log.
	for _, tok := range []string{a.token, b.token, a.grantTok, b.grantTok} {
		if strings.Contains(logs.String(), tok) {
			t.Fatal("a token was logged")
		}
	}
}

// Sign-in binds a session to one organisation (ADR-0018 §3), through the whole OIDC flow.
func TestOrgSessions(t *testing.T) {
	idp := oidctest.New(t)
	idp.Now = func() time.Time { return fixedNow }
	s, a, _ := twoOrgs(t, func(o *Options) { o.OIDC = testOIDC(idp) })
	login := func(query string) *httptest.ResponseRecorder {
		t.Helper()
		rec := get(t, s, PathLogin+query)
		if rec.Code != http.StatusFound {
			return rec
		}
		return callback(t, s, idp.Authorize(t, rec.Header().Get("Location")), cookieOf(t, rec, loginCookie))
	}
	as := func(sub string) { idp.Set(func(p *oidctest.IdP) { p.User = map[string]any{"sub": sub} }) }
	sessionOrg := func(rec *httptest.ResponseRecorder) (string, string) {
		t.Helper()
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("callback: %d %s", rec.Code, rec.Body.String())
		}
		c := cookieOf(t, rec, SessionCookie)
		me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", c.Value))
		return me.Organisation.ID, c.Value
	}

	as("both") // named by both roles files
	if org, _ := sessionOrg(login("")); org != "a" {
		t.Fatalf("no org asked for: bound to %s, want the first organisation that names the person", org)
	}
	org, cookie := sessionOrg(login("?org=b&next=%2Fruns"))
	if org != "b" {
		t.Fatalf("org=b: bound to %s", org)
	}
	streams := decode[StreamsResponse](t, withCookie(t, s, "/api/v1/streams", cookie))
	refB := decode[StreamsResponse](t, do(t, s, http.MethodGet, "/api/v1/streams", "Authorization", "Bearer "+s.byID["b"].tokenForTest(t)))
	if !reflect.DeepEqual(streams, refB) {
		t.Fatal("a session bound to b must read b's store")
	}

	as("a-owner") // named by a's roles file only
	if org, _ := sessionOrg(login("?org=a")); org != "a" {
		t.Fatal("a-owner in a")
	}
	// Asking for an organisation that does not name the person, or does not exist, ends with the
	// same page as a person no organisation names: nothing tells them apart.
	refused := []*httptest.ResponseRecorder{login("?org=b"), login("?org=zzz")}
	as("nobody")
	refused = append(refused, login(""))
	for i, rec := range refused {
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Not allowed") || cookieOf(t, rec, SessionCookie) != nil {
			t.Fatalf("refusal %d: %d %s", i, rec.Code, rec.Body.String())
		}
		if rec.Body.String() != refused[0].Body.String() {
			t.Fatal("refusals must not differ")
		}
	}
	for _, q := range []string{"?org=B", "?org=a&org=b", "?org=", "?org=a%2Fb", "?tenant=a"} {
		problem(t, get(t, s, PathLogin+q), http.StatusBadRequest, ProblemBadRequest)
	}
	// A single-store server does not take org at all, as before.
	single, _, _ := oidcServer(t, a.root, nil)
	problem(t, get(t, single, PathLogin+"?org=a"), http.StatusBadRequest, ProblemBadRequest)

	// Removed from the roles file of the session's organisation: 403 everywhere, /me still answers.
	as("both")
	_, cookie = sessionOrg(login("?org=a"))
	if err := os.WriteFile(a.roles, []byte(`{"version":1,"people":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, a.roles, 5)
	problem(t, withCookie(t, s, "/api/v1/streams", cookie), http.StatusForbidden, ProblemForbidden)
	me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", cookie))
	if me.Organisation.ID != "a" || len(me.Permissions) != 0 || !reflect.DeepEqual(*me.Organisations, []MeOrganisation{{ID: "b", Name: "Org B"}}) {
		t.Fatalf("after removal: %+v", me)
	}
}

// tokenForTest is the organisation's test token, read back from the token file's owner (the
// organisation's own testOrg is not reachable from here, so a fresh read-scoped token is added).
func (o *orgServer) tokenForTest(t *testing.T) string {
	t.Helper()
	tok, err := apitoken.AddScoped(o.creds.tokens.Path(), "probe-"+o.id, fixedNow, time.Time{}, []string{"read"})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// The organisation check inside each organisation's handlers: an identity of another
// organisation is never served, even if the front were to dispatch it there.
func TestOrgHandlersRefuseForeignIdentity(t *testing.T) {
	s, _, _ := twoOrgs(t, nil)
	for _, rt := range s.routes {
		if rt.Perm == permPublic {
			continue
		}
		target := strings.NewReplacer("{runId}", noSuchRun, "{name}", "x", "{version}", "1.0.0").Replace(rt.Pattern)
		req := httptest.NewRequest(rt.Method, target, nil)
		req = req.WithContext(context.WithValue(req.Context(), identityKey{}, &identity{org: "a", method: "token", perms: authz.Permissions}))
		rec := httptest.NewRecorder()
		s.byID["b"].mux.ServeHTTP(rec, req)
		problem(t, rec, http.StatusInternalServerError, ProblemInternal)
	}
}

func TestNewMultiRefusals(t *testing.T) {
	a, b := newTestOrg(t, "a", "Org A", 0), newTestOrg(t, "b", "Org B", 0)
	oidcOpts := Options{OIDC: testOIDC(nil)}
	edit := func(o OrgOptions, f func(*OrgOptions)) OrgOptions { f(&o); return o }
	dupTokens := filepath.Join(t.TempDir(), "dup.jsonl")
	aTok, _ := os.ReadFile(a.tokens)
	if err := os.WriteFile(dupTokens, aTok, 0o600); err != nil {
		t.Fatal(err)
	}
	dupGrants := filepath.Join(t.TempDir(), "dup-grants.jsonl")
	aGrants, _ := os.ReadFile(a.grants)
	if err := os.WriteFile(dupGrants, aGrants, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		list []OrgOptions
		opts Options
		want string
	}{
		"per-store options":  {[]OrgOptions{a.options()}, Options{OIDC: testOIDC(nil), WatchDir: a.watch}, "per organisation"},
		"per-store tokens":   {[]OrgOptions{a.options()}, Options{OIDC: testOIDC(nil), APITokensFile: a.tokens}, "per organisation"},
		"none":               {nil, oidcOpts, "no organisation"},
		"bad id":             {[]OrgOptions{edit(a.options(), func(o *OrgOptions) { o.ID = "A" })}, oidcOpts, "not well formed"},
		"duplicate id":       {[]OrgOptions{a.options(), edit(b.options(), func(o *OrgOptions) { o.ID = "a" })}, oidcOpts, "twice"},
		"duplicate name":     {[]OrgOptions{a.options(), edit(b.options(), func(o *OrgOptions) { o.Name = "Org A" })}, oidcOpts, "twice"},
		"shared store":       {[]OrgOptions{a.options(), edit(b.options(), func(o *OrgOptions) { o.Store = a.root })}, oidcOpts, "share"},
		"shared token file":  {[]OrgOptions{a.options(), edit(b.options(), func(o *OrgOptions) { o.APITokensFile = a.tokens })}, oidcOpts, "share"},
		"shared roles":       {[]OrgOptions{a.options(), edit(b.options(), func(o *OrgOptions) { o.RolesFile = a.roles })}, oidcOpts, "share"},
		"shared grants":      {[]OrgOptions{a.options(), edit(b.options(), func(o *OrgOptions) { o.AuditorGrantsFile = a.grants })}, oidcOpts, "share"},
		"shared watch":       {[]OrgOptions{a.options(), edit(b.options(), func(o *OrgOptions) { o.WatchDir = a.watch })}, oidcOpts, "share"},
		"store inside store": {[]OrgOptions{a.options(), edit(b.options(), func(o *OrgOptions) { o.Store = filepath.Join(a.root, "runs") })}, oidcOpts, "inside"},
		"token in two":       {[]OrgOptions{a.options(), edit(b.options(), func(o *OrgOptions) { o.APITokensFile = dupTokens })}, oidcOpts, "also in"},
		"grant in two":       {[]OrgOptions{a.options(), edit(b.options(), func(o *OrgOptions) { o.AuditorGrantsFile = dupGrants })}, oidcOpts, "also in"},
		"no authentication": {[]OrgOptions{
			edit(a.options(), func(o *OrgOptions) { o.APITokensFile, o.AuditorGrantsFile, o.RolesFile = "", "", "" })}, Options{}, "need authentication"},
		"roles without OIDC": {[]OrgOptions{a.options()}, Options{}, "needs OIDC"},
		"OIDC without roles": {[]OrgOptions{edit(a.options(), func(o *OrgOptions) { o.RolesFile = "" })}, oidcOpts, "needs a roles file"},
		"unreachable org": {[]OrgOptions{a.options(),
			edit(b.options(), func(o *OrgOptions) { o.APITokensFile, o.AuditorGrantsFile, o.RolesFile = "", "", "" })}, oidcOpts, "nobody could reach"},
		"missing store": {[]OrgOptions{edit(a.options(), func(o *OrgOptions) { o.Store = filepath.Join(t.TempDir(), "x") })}, oidcOpts, "store"},
		"vendor feed":   {[]OrgOptions{a.options()}, Options{OIDC: testOIDC(nil), VendorFeed: true}, "single-store"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewMulti(tc.list, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
		})
	}
	// One organisation with tokens only is a valid multi-organisation server.
	if _, err := NewMulti([]OrgOptions{edit(a.options(), func(o *OrgOptions) { o.RolesFile = "" })}, Options{}); err != nil {
		t.Fatal(err)
	}
}

// Without a credential, a multi-organisation server answers 401 on every non-public route: there
// is no default organisation to fall back to.
func TestOrgNoCredential(t *testing.T) {
	s, _, _ := twoOrgs(t, nil)
	for _, rt := range s.routes {
		target := strings.ReplaceAll(rt.Pattern, "{runId}", noSuchRun)
		rec := get(t, s, target+"?org=a")
		if rt.Perm == permPublic {
			continue
		}
		problem(t, rec, http.StatusUnauthorized, ProblemUnauthenticated)
	}
}

// copyTree copies a directory tree (or one file) from src to dst.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
}

// fuzzOrgs is the fixture of FuzzOrgIsolation: two organisations, the multi-organisation server,
// each organisation's single-store reference server and, per organisation, credentials for both.
type fuzzOrgs struct {
	multi *Server
	orgs  [2]*testOrg
	refs  [2]*Server
	creds [2][][2][]string // [org][kind] → {header for multi, header for the reference}
}

// FuzzOrgIsolation is FR-ADM-04's "multi-tenant authorisation fuzz test": any route of the route
// table, any run of either organisation, any query string and any extra header, sent with any
// credential of one organisation, gets exactly the answer a server over that organisation's store
// alone gives, and never another organisation's run IDs or ledger hash unless the request named
// them itself. `go test` runs the seeds; `go test -fuzz FuzzOrgIsolation ./internal/api` explores.
func FuzzOrgIsolation(f *testing.F) {
	base, err := os.MkdirTemp("", "em-fuzz-orgs-")
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { _ = os.RemoveAll(base) })
	for i := 0; i < 26; i++ {
		f.Add(uint8(i), uint8(i), uint8(i), "org=b", "X-Organisation", "b", i%2 == 0)
		f.Add(uint8(i), uint8(i+3), uint8(i+1), "org=a&limit=1", "Cookie", "", i%2 == 1)
	}
	f.Add(uint8(13), uint8(0), uint8(0), "stream=sim%2Fchat%2Fsim-chat-core%2Fsim-list-all&signature=x", "Forwarded", "for=b", false)
	f.Add(uint8(5), uint8(4), uint8(1), "x=1&org=b&org=a", "X-Org", "b", true)
	f.Add(uint8(9), uint8(2), uint8(2), "status=all", "Host", "b.example", false)
	var once sync.Once
	var fx *fuzzOrgs
	f.Fuzz(func(t *testing.T, routeIdx, runIdx, credIdx uint8, query, hname, hval string, second bool) {
		once.Do(func() { fx = buildFuzzOrgs(t, base) })
		if fx == nil {
			t.Fatal("fixture not built")
		}
		own, other := 0, 1
		if second {
			own, other = 1, 0
		}
		rt := fx.multi.routes[int(routeIdx)%len(fx.multi.routes)]
		ids := append(append([]string{noSuchRun}, fx.orgs[0].runs...), fx.orgs[1].runs...)
		target := strings.ReplaceAll(rt.Pattern, "{runId}", ids[int(runIdx)%len(ids)])
		if query != "" {
			target += "?" + query
		}
		valid := func(s string) bool {
			return !strings.ContainsAny(s, "\x00\r\n#") && utf8Valid(s)
		}
		if !valid(target) || !valid(hval) || len(hname) > 64 || strings.ContainsAny(hname, " :\t\x00\r\n") {
			return
		}
		cred := fx.creds[own][int(credIdx)%len(fx.creds[own])]
		send := func(s *Server, hdr []string) (answer, bool) {
			req, err := http.NewRequestWithContext(context.Background(), rt.Method, "http://localhost"+target, nil)
			if err != nil {
				return answer{}, false
			}
			req.Header.Set(hdr[0], hdr[1])
			if hname != "" {
				req.Header.Set(hname, hval)
			}
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			return answerOf(t, rec, target), true
		}
		got, ok := send(fx.multi, cred[0])
		if !ok {
			return
		}
		want, _ := send(fx.refs[own], cred[1])
		if got.status != want.status || !reflect.DeepEqual(got.header, want.header) || !bytes.Equal(got.body, want.body) {
			t.Fatalf("organisation %s, GET %s (%s: %q): differs from its own server:\n got %d %.300s\nwant %d %.300s",
				fx.orgs[own].id, target, hname, hval, got.status, got.body, want.status, want.body)
		}
		for _, m := range append(append([]string(nil), fx.orgs[other].runs...), fx.orgs[other].ledger) {
			if !strings.Contains(target, m) && !strings.Contains(hval, m) && bytes.Contains(got.body, []byte(m)) {
				t.Fatalf("organisation %s, GET %s: the answer holds %s of organisation %s", fx.orgs[own].id, target, m, fx.orgs[other].id)
			}
		}
	})
}

func utf8Valid(s string) bool { return strings.ToValidUTF8(s, "�") == s }

// buildFuzzOrgs builds the fixture, then copies every file into base so it outlives the first
// fuzz call's temporary directories.
func buildFuzzOrgs(t *testing.T, base string) *fuzzOrgs {
	t.Helper()
	fx := &fuzzOrgs{orgs: [2]*testOrg{newTestOrg(t, "a", "Org A", 0), newTestOrg(t, "b", "Org B", 1)}}
	for _, o := range fx.orgs {
		dir := filepath.Join(base, o.id)
		for _, p := range []*string{&o.root, &o.watch, &o.tokens, &o.roles, &o.grants} {
			dst := filepath.Join(dir, filepath.Base(*p))
			if err := copyTree(*p, dst); err != nil {
				t.Fatal(err)
			}
			*p = dst
		}
	}
	var err error
	fx.multi, err = NewMulti([]OrgOptions{fx.orgs[0].options(), fx.orgs[1].options()},
		Options{Now: func() time.Time { return fixedNow }, OIDC: testOIDC(nil)})
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range fx.orgs {
		fx.refs[i] = singleStore(t, o)
		for _, c := range credentialsOf(t, o) {
			fx.creds[i] = append(fx.creds[i], [2][]string{c.hdr(fx.multi), c.hdr(fx.refs[i])})
		}
	}
	return fx
}
