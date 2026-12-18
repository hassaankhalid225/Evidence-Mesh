package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc/oidctest"
)

// Tests of the tamper-evident audit log's recording and read API (ADR-0021; PRD FR-ADM-03,
// F-ADM-05, F-ADM-08).

// testAuditSigner is a fixed tree head signing key (a test seed, never a real key).
func testAuditSigner(t *testing.T) *evidence.FileSigner {
	t.Helper()
	s, err := evidence.NewFileSignerFromSeed(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// errAuditStore is failingStore's error.
var errAuditStore = errors.New("audit store unavailable (test)")

// failingStore is an audit store that can neither write nor read.
type failingStore struct{ org string }

func (f failingStore) Org() string { return f.org }
func (f failingStore) Append(context.Context, auditlog.Entry) (auditlog.Entry, error) {
	return auditlog.Entry{}, errAuditStore
}
func (f failingStore) Entries(context.Context, int64, int) ([]auditlog.Entry, error) {
	return nil, errAuditStore
}
func (f failingStore) Size(context.Context) (int64, error) { return 0, errAuditStore }

// entriesOf is every entry of a log, oldest first.
func entriesOf(t *testing.T, l *auditlog.Log) []auditlog.Entry {
	t.Helper()
	es, err := l.Store().Entries(context.Background(), 0, auditlog.MaxMemoryEntries)
	if err != nil {
		t.Fatal(err)
	}
	return es
}

// lastEntry is the newest entry of a log.
func lastEntry(t *testing.T, l *auditlog.Log) auditlog.Entry {
	t.Helper()
	es := entriesOf(t, l)
	if len(es) == 0 {
		t.Fatal("audit log is empty")
	}
	return es[len(es)-1]
}

// auditServer is a server with sign-in (roles: qr is Quality Reviewer, viewer is Viewer, aud is an
// External Auditor with a person grant that includes the audit log, aud2 one without), an API
// token "ci", two grant tokens (one with the audit log, one for a run only) and a signing key.
type auditFixture struct {
	s                          *Server
	ts                         *testStore
	token, auditGrant, runOnly string
	tokens                     string // the API tokens file
	qr, viewer, aud, aud2      []string
}

func newAuditFixture(t *testing.T, edit func(*Options)) *auditFixture {
	t.Helper()
	ts := newTestStore(t)
	dir := t.TempDir()
	tokens := filepath.Join(dir, "tokens.jsonl")
	tok, err := apitoken.Add(tokens, "ci", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	grants := filepath.Join(dir, "grants.jsonl")
	f := &auditFixture{ts: ts, token: tok, tokens: tokens}
	f.auditGrant = addGrant(t, grants, grant.Request{Name: "audit-firm", Token: true, AuditLog: true})
	f.runOnly = addGrant(t, grants, grant.Request{Name: "run-firm", Token: true, Runs: []string{ts.chat[1]}})
	addGrant(t, grants, grant.Request{Name: "aud-person", Subject: "aud", AuditLog: true})
	addGrant(t, grants, grant.Request{Name: "aud2-person", Subject: "aud2", Runs: []string{ts.chat[1]}})
	f.s, _, _ = oidcServer(t, ts.root, func(o *Options) {
		o.APITokensFile = tokens
		o.AuditorGrantsFile = grants
		o.RolesFile = writeRoles(t, `{"version":1,"people":[{"subject":"qr","role":"Quality Reviewer"},{"subject":"viewer","role":"Viewer"},`+
			`{"subject":"aud","role":"External Auditor"},{"subject":"aud2","role":"External Auditor"}]}`)
		o.AuditSigner = testAuditSigner(t)
		if edit != nil {
			edit(o)
		}
	})
	cookie := func(sub string) []string {
		return []string{"Cookie", SessionCookie + "=" + addSession(t, f.s, sub, sub+"@example.com", "")}
	}
	f.qr, f.viewer, f.aud, f.aud2 = cookie("qr"), cookie("viewer"), cookie("aud"), cookie("aud2")
	return f
}

func (f *auditFixture) log() *auditlog.Log { return f.s.orgs[0].audit }

// TestAuditRecordsRequests: every API request gets one entry with who, what, when, from where,
// the result and the request ID; refused requests (401, 403, 404, 405, unmatched) too; the health
// check does not.
func TestAuditRecordsRequests(t *testing.T) {
	f := newAuditFixture(t, func(o *Options) { o.SPA = testSPA() })
	bearer := []string{"Authorization", "Bearer " + f.token}
	cases := []struct {
		name     string
		method   string
		target   string
		hdr      []string
		status   int
		outcome  string
		action   string
		route    string
		auth     string
		subject  string
		resource string
	}{
		{"read", "GET", "/api/v1/streams", f.qr, 200, auditlog.OutcomeOK, "streams.list", "/api/v1/streams", "session", "qr", ""},
		{"token", "GET", "/api/v1/runs/" + f.ts.chat[0], bearer, 200, auditlog.OutcomeOK, "run.read", "/api/v1/runs/{runId}", "token", "token:ci", f.ts.chat[0]},
		{"no credential", "GET", "/api/v1/streams", nil, 401, auditlog.OutcomeUnauthenticated, "streams.list", "/api/v1/streams", "none", "", ""},
		{"bad token", "GET", "/api/v1/streams", []string{"Authorization", "Bearer emt_not-a-real-token"}, 401, auditlog.OutcomeUnauthenticated, "streams.list", "/api/v1/streams", "none", "", ""},
		{"no permission", "GET", "/api/v1/audit", f.viewer, 403, auditlog.OutcomeDenied, "audit.list", "/api/v1/audit", "session", "viewer", ""},
		{"grant outside", "GET", "/api/v1/runs/" + f.ts.chat[0], []string{"Authorization", "Bearer " + f.runOnly}, 403, auditlog.OutcomeDenied, "run.read", "/api/v1/runs/{runId}", "grant", "grant:run-firm", f.ts.chat[0]},
		{"not found", "GET", "/api/v1/runs/" + noSuchRun, f.qr, 404, auditlog.OutcomeNotFound, "run.read", "/api/v1/runs/{runId}", "session", "qr", noSuchRun},
		{"bad run ID", "GET", "/api/v1/runs/not-a-run", f.qr, 400, auditlog.OutcomeClientError, "run.read", "/api/v1/runs/{runId}", "session", "qr", "(invalid)"},
		{"unmatched", "GET", "/api/v1/nope/secret-path", f.qr, 404, auditlog.OutcomeNotFound, "request.unmatched", "", "session", "qr", ""},
		{"wrong method", "DELETE", "/api/v1/streams", f.qr, 405, auditlog.OutcomeNotFound, "request.unmatched", "", "session", "qr", ""},
		{"no credential, run", "GET", "/api/v1/runs/" + f.ts.chat[0] + "/report", nil, 401, auditlog.OutcomeUnauthenticated, "run.report", "/api/v1/runs/{runId}/report", "none", "", f.ts.chat[0]},
		{"no credential, bad run", "GET", "/api/v1/runs/x/pack", nil, 401, auditlog.OutcomeUnauthenticated, "run.pack-download", "/api/v1/runs/{runId}/pack", "none", "", "(invalid)"},
		{"no credential, unmatched", "GET", "/api/v1/nope", nil, 401, auditlog.OutcomeUnauthenticated, "request.unmatched", "", "none", "", ""},
		{"bad query", "GET", "/api/v1/streams?x=1", f.qr, 400, auditlog.OutcomeClientError, "streams.list", "/api/v1/streams", "session", "qr", ""},
		// The drift feed (feed:read, implied by read) and the vendor feed (feed:vendor, which a
		// Quality Reviewer does not hold) are recorded like every other route.
		{"feed", "GET", "/api/v1/feed.atom", f.qr, 200, auditlog.OutcomeOK, "feed.atom", "/api/v1/feed.atom", "session", "qr", ""},
		{"feed, no credential", "GET", "/api/v1/feed.json", nil, 401, auditlog.OutcomeUnauthenticated, "feed.json", "/api/v1/feed.json", "none", "", ""},
		{"vendor feed refused", "GET", "/api/v1/vendor-feed.json", f.qr, 403, auditlog.OutcomeDenied, "vendor-feed.read", "/api/v1/vendor-feed.json", "session", "qr", ""},
	}
	for _, c := range cases {
		before := entriesOf(t, f.log())
		rec := do(t, f.s, c.method, c.target, append([]string{"User-Agent", "test-agent/1.0"}, c.hdr...)...)
		if rec.Code != c.status {
			t.Fatalf("%s: status %d, want %d: %s", c.name, rec.Code, c.status, rec.Body.String())
		}
		after := entriesOf(t, f.log())
		if len(after) != len(before)+1 {
			t.Fatalf("%s: %d entries written, want 1", c.name, len(after)-len(before))
		}
		e := after[len(after)-1]
		want := auditlog.Entry{Seq: int64(len(before)), Time: auditlog.FormatTime(fixedNow), Org: "default", AuthMethod: c.auth,
			Subject: c.subject, Action: c.action, Method: c.method, Route: c.route, ClientIP: "192.0.2.1", UserAgent: "test-agent/1.0",
			Status: c.status, Outcome: c.outcome, RequestID: rec.Header().Get(headerRequestID)}
		if c.subject == "qr" || c.subject == "viewer" {
			want.Email = c.subject + "@example.com"
			want.Role = map[string]string{"qr": "Quality Reviewer", "viewer": "Viewer"}[c.subject]
		}
		if c.resource != "" {
			want.Resources = map[string]string{"runId": c.resource}
		}
		got, _ := auditlog.Encode(e)
		exp, _ := auditlog.Encode(want)
		if !bytes.Equal(got, exp) {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, exp)
		}
	}
	// Not recorded: the health check and the web app.
	n := len(entriesOf(t, f.log()))
	for _, target := range []string{"/api/v1/health", "/", "/runs"} {
		do(t, f.s, http.MethodGet, target)
	}
	if got := len(entriesOf(t, f.log())); got != n {
		t.Fatalf("health check or web app recorded: %d entries", got-n)
	}
}

// TestAuditHostRefusal: a request the Host check refuses is recorded (in the server's log).
func TestAuditHostRefusal(t *testing.T) {
	f := newAuditFixture(t, func(o *Options) { o.AllowedHosts = []string{"127.0.0.1:8080"} })
	rec := do(t, f.s, http.MethodGet, "/api/v1/streams", "Host", "evil.example")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d", rec.Code)
	}
	e := lastEntry(t, f.log())
	if e.Action != "request.host-refused" || e.Status != 403 || e.Outcome != auditlog.OutcomeDenied || e.Route != "" || e.AuthMethod != "none" {
		t.Fatalf("entry %+v", e)
	}
}

// TestAuditNoSecrets: whatever a request carries in its query, path, headers, cookies or user
// agent, no entry holds a credential, a query string or a header value other than the sanitised
// user agent (ADR-0021: never request bodies, query strings, tokens, cookies or secrets).
func TestAuditNoSecrets(t *testing.T) {
	f := newAuditFixture(t, nil)
	const secret = "s3cr3tValue-ZZQ"
	tok := "emt_" + strings.Repeat("A", 40)
	requests := []struct {
		method, target string
		hdr            []string
	}{
		{"GET", "/api/v1/streams?password=" + secret, f.qr},
		{"GET", "/api/v1/runs?stream=" + secret + "&limit=1", []string{"Authorization", "Bearer " + f.token}},
		{"GET", "/api/v1/streams", []string{"Authorization", "Bearer " + f.token, "X-Api-Key", secret}},
		{"GET", "/api/v1/streams", []string{"Authorization", "Bearer " + tok}},
		{"GET", "/api/v1/streams", []string{"Authorization", "Basic " + secret}},
		{"GET", "/api/v1/streams", []string{"Cookie", SessionCookie + "=" + secret + "; other=" + secret}},
		{"GET", "/api/v1/streams", append([]string{"User-Agent", "curl/8 Bearer " + tok + " " + f.token}, f.qr...)},
		{"GET", "/api/v1/streams", append([]string{"User-Agent", "x " + strings.Repeat("Q", 40) + secret}, f.qr...)},
		{"GET", "/api/v1/streams", append([]string{"X-Forwarded-For", "203.0.113.9", "Forwarded", "for=" + secret}, f.qr...)},
		{"GET", "/api/v1/runs/" + secret, f.qr},
		{"GET", "/api/v1/runs/" + url.PathEscape(tok) + "/report?format=" + secret, f.qr},
		{"GET", "/api/v1/" + secret + "?token=" + f.token, f.qr},
		{"GET", "/api/v1/audit?subject=" + secret, f.qr},
		{"GET", "/api/v1/audit?subject=x&token=" + secret, f.qr},
		{"POST", PathLogout + "?next=" + secret, []string{"Cookie", SessionCookie + "=" + secret}},
		{"GET", PathLogin + "?next=/" + secret, nil},
		{"GET", PathCallback + "?code=" + secret + "&state=" + secret, []string{"Cookie", loginCookie + "=" + secret}},
		{"GET", "/api/v1/me", []string{"Authorization", "Bearer " + f.auditGrant}},
	}
	for _, r := range requests {
		do(t, f.s, r.method, r.target, r.hdr...)
	}
	all := entriesOf(t, f.log())
	if len(all) < len(requests) {
		t.Fatalf("%d entries for %d requests", len(all), len(requests))
	}
	for _, e := range all {
		b, err := auditlog.Encode(e)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{secret, tok, f.token, f.auditGrant, f.runOnly, "?", "password", "203.0.113.9", "Bearer emt", "token="} {
			if strings.Contains(string(b), bad) {
				t.Fatalf("entry holds %q: %s", bad, b)
			}
		}
		if e.ClientIP != "192.0.2.1" {
			t.Fatalf("client IP from a header: %s", b)
		}
	}
}

// FuzzAuditNoSecrets: a marker put anywhere a client controls (the path, the query, any header)
// never reaches an entry, except through the user agent, which is recorded sanitised by design
// (credential-like runs redacted; FuzzSanitizeUserAgent in internal/auditlog covers that). Each
// input gets a fresh server over an empty store with one API token.
func FuzzAuditNoSecrets(f *testing.F) {
	f.Add("streams", "password=x", "X-Api-Key", false)
	f.Add("runs/x", "token=x", "Authorization", true)
	f.Add("nope", "a=b&c=d", "Cookie", true)
	f.Add("audit", "subject=x", "Proxy-Authorization", false)
	f.Add("runs/x/report", "format=html", "X-Forwarded-For", true)
	f.Fuzz(func(t *testing.T, path, query, hname string, withToken bool) {
		const marker = "MARKERq9Zx"
		if strings.ContainsAny(path+query, "#?\x00\r\n \t%") || !utf8Valid(path+query) || len(hname) > 40 || strings.ContainsAny(hname, " :\t\x00\r\n") {
			return
		}
		target := "/api/v1/" + path + marker
		if query != "" {
			target += "?" + query + marker
		}
		req, err := http.NewRequest(http.MethodGet, "http://localhost"+target, nil)
		if err != nil {
			return
		}
		s, tok := tokenServer(t, t.TempDir())
		if withToken {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if hname != "" && !strings.EqualFold(hname, "Host") && !strings.EqualFold(hname, "User-Agent") &&
			(!withToken || !strings.EqualFold(hname, "Authorization")) {
			req.Header.Set(hname, marker)
		}
		req.Header.Set("User-Agent", "fuzz/1")
		s.Handler().ServeHTTP(httptest.NewRecorder(), req)
		for _, e := range entriesOf(t, s.orgs[0].audit) {
			b, _ := auditlog.Encode(e)
			if strings.Contains(string(b), marker) || strings.Contains(string(b), tok) {
				t.Fatalf("GET %s (%s): entry holds the marker or the token: %s", target, hname, b)
			}
		}
	})
}

// TestAuditSignInAndOut: sign-in (success, refusal, failure) and sign-out are recorded, with who
// tried; the session's sign-in is in the organisation's log.
func TestAuditSignInAndOut(t *testing.T) {
	s, idp, _ := oidcServer(t, t.TempDir(), nil)
	l := s.orgs[0].audit
	idp.Set(func(p *oidctest.IdP) {
		p.User = map[string]any{"sub": "alice-sub", "email": "alice@example.com", "email_verified": true}
	})
	if rec := signIn(t, s, idp, ""); rec.Code != http.StatusSeeOther {
		t.Fatalf("sign-in: %d", rec.Code)
	}
	e := lastEntry(t, l)
	if e.Action != "auth.sign-in" || e.Outcome != auditlog.OutcomeOK || e.AuthMethod != "session" || e.Email != "alice@example.com" || e.Subject != "alice-sub" {
		t.Fatalf("sign-in entry %+v", e)
	}
	// A refused account: the identity provider vouches for someone the allow-list does not name.
	idp.Set(func(p *oidctest.IdP) {
		p.User = map[string]any{"sub": "m", "email": "mallory@example.com", "email_verified": true}
	})
	if rec := signIn(t, s, idp, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("refused sign-in: %d", rec.Code)
	}
	if e := lastEntry(t, l); e.Action != "auth.sign-in" || e.Outcome != auditlog.OutcomeRefused || e.Email != "mallory@example.com" || e.AuthMethod != "none" {
		t.Fatalf("refused sign-in entry %+v", e)
	}
	// A failed flow (no login cookie, made-up state).
	if rec := do(t, s, http.MethodGet, PathCallback+"?code=c&state=nope"); rec.Code != http.StatusBadRequest {
		t.Fatalf("failed sign-in: %d", rec.Code)
	}
	if e := lastEntry(t, l); e.Action != "auth.sign-in" || e.Outcome != auditlog.OutcomeFailed || e.Subject != "" {
		t.Fatalf("failed sign-in entry %+v", e)
	}
	// Sign-out names the session's person.
	cookie := addSession(t, s, "user-1", "alice@example.com", "Alice")
	rec := do(t, s, http.MethodPost, PathLogout, "Origin", "https://em.example", "Cookie", SessionCookie+"="+cookie)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("sign-out: %d", rec.Code)
	}
	if e := lastEntry(t, l); e.Action != "auth.sign-out" || e.Outcome != auditlog.OutcomeOK || e.Subject != "user-1" || e.AuthMethod != "session" {
		t.Fatalf("sign-out entry %+v", e)
	}
}

// TestAuditFailClosed: when the audit store fails, the audit routes (fail-closed) are refused
// with 503 and never run; reads are served unchanged and the failure is logged; sign-out works.
func TestAuditFailClosed(t *testing.T) {
	logs := &syncBuffer{}
	bad := newAuditFixture(t, func(o *Options) {
		o.AuditLog = auditlog.New(failingStore{org: "default"})
		o.Logger = slog.New(slog.NewTextHandler(logs, nil))
		o.AllowedHosts = []string{"127.0.0.1:8080"}
	})
	host := []string{"Host", "127.0.0.1:8080"}
	for _, target := range []string{"/api/v1/audit", "/api/v1/audit/export"} {
		problem(t, do(t, bad.s, http.MethodGet, target, append(host, bad.qr...)...), http.StatusServiceUnavailable, ProblemAuditUnavailable)
	}
	if !strings.Contains(logs.String(), "fail closed") {
		t.Fatalf("refusal not logged:\n%s", logs.String())
	}
	// A read is served, byte for byte what a server with a working audit log over the same store
	// sends.
	good := newServer(t, bad.ts.root, Options{APITokensFile: bad.tokens})
	bearer := []string{"Authorization", "Bearer " + bad.token}
	got := do(t, bad.s, http.MethodGet, "/api/v1/streams", append(host, bearer...)...)
	want := do(t, good, http.MethodGet, "/api/v1/streams", bearer...)
	if got.Code != 200 || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) || got.Header().Get("ETag") != want.Header().Get("ETag") {
		t.Fatalf("read with a failing audit store: %d %s", got.Code, got.Body.String())
	}
	if !strings.Contains(logs.String(), "audit entry not written") || !strings.Contains(logs.String(), "streams.list") {
		t.Fatalf("failed write not logged:\n%s", logs.String())
	}
	// Sign-out is never refused.
	rec := do(t, bad.s, http.MethodPost, PathLogout, append(host, append([]string{"Origin", "http://127.0.0.1:8080"}, bad.qr...)...)...)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("sign-out with a failing audit store: %d", rec.Code)
	}
	// The log text holds no credential.
	if strings.Contains(logs.String(), strings.TrimPrefix(bad.qr[1], SessionCookie+"=")) {
		t.Fatal("session ID in the server log")
	}
}

// TestAuditReadAPI: the list (filters, paging) and who may read it: audit:read roles, auditor
// grants that include the audit log (person and token), and nobody else. Each view is recorded.
func TestAuditReadAPI(t *testing.T) {
	f := newAuditFixture(t, nil)
	for i := 0; i < 3; i++ {
		do(t, f.s, http.MethodGet, "/api/v1/streams", f.viewer...)
		do(t, f.s, http.MethodGet, "/api/v1/streams")
	}
	for name, h := range map[string][]string{"reviewer": f.qr, "auditor grant": f.aud, "grant token": {"Authorization", "Bearer " + f.auditGrant}} {
		rec := do(t, f.s, http.MethodGet, "/api/v1/audit?limit=2", h...)
		page := decode[AuditPage](t, rec)
		if page.Organisation != "default" || len(page.Entries) != 2 || page.NextCursor == "" || !page.Signing {
			t.Fatalf("%s: page %+v", name, page)
		}
		// The newest entry is this view's own "started" entry: each auditor view is on the record.
		if e := page.Entries[0]; e.Action != "audit.list" || e.Outcome != auditlog.OutcomeStarted || e.Seq != page.TreeSize-1 {
			t.Fatalf("%s: newest entry %+v", name, e)
		}
		if e := lastEntry(t, f.log()); e.Action != "audit.list" || e.Outcome != auditlog.OutcomeOK || e.Status != 200 {
			t.Fatalf("%s: view not recorded: %+v", name, e)
		}
	}
	for _, h := range map[string][]string{"viewer": f.viewer, "auditor without the audit log": f.aud2,
		"run grant": {"Authorization", "Bearer " + f.runOnly}, "API token": {"Authorization", "Bearer " + f.token}} {
		problem(t, do(t, f.s, http.MethodGet, "/api/v1/audit", h...), http.StatusForbidden, ProblemForbidden)
		problem(t, do(t, f.s, http.MethodGet, "/api/v1/audit/export", h...), http.StatusForbidden, ProblemForbidden)
	}
	problem(t, do(t, f.s, http.MethodGet, "/api/v1/audit"), http.StatusUnauthorized, ProblemUnauthenticated)
	// Filters and paging.
	page := decode[AuditPage](t, do(t, f.s, http.MethodGet, "/api/v1/audit?subject=viewer&action=streams.&limit=500", f.qr...))
	if len(page.Entries) != 3 {
		t.Fatalf("subject filter: %d entries", len(page.Entries))
	}
	page = decode[AuditPage](t, do(t, f.s, http.MethodGet, "/api/v1/audit?outcome=unauthenticated&limit=500", f.qr...))
	if len(page.Entries) != 4 { // three reads and the unauthenticated audit request
		t.Fatalf("outcome filter: %d entries", len(page.Entries))
	}
	page = decode[AuditPage](t, do(t, f.s, http.MethodGet, "/api/v1/audit?to=2000-01-01T00:00:00Z", f.qr...))
	if len(page.Entries) != 0 || page.NextCursor != "" {
		t.Fatalf("time filter: %+v", page)
	}
	var seen []int64
	for cursor := ""; ; {
		target := "/api/v1/audit?limit=3"
		if cursor != "" {
			target += "&cursor=" + cursor
		}
		p := decode[AuditPage](t, do(t, f.s, http.MethodGet, target, f.qr...))
		for _, e := range p.Entries {
			seen = append(seen, e.Seq)
		}
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	for i := 1; i < len(seen); i++ {
		if seen[i] >= seen[i-1] {
			t.Fatalf("paging not newest first, or repeats: %v", seen)
		}
	}
	if seen[len(seen)-1] != 0 {
		t.Fatalf("paging did not reach the first entry: %v", seen)
	}
	// /me tells an auditor grant that it includes the audit log.
	me := decode[MeResponse](t, do(t, f.s, http.MethodGet, "/api/v1/me", "Authorization", "Bearer "+f.auditGrant))
	if me.Grants == nil || len(*me.Grants) != 1 || !(*me.Grants)[0].AuditLog || !hasPermissionName(me.Permissions, "audit:read") {
		t.Fatalf("me %+v", me)
	}
}

func hasPermissionName(perms []string, p string) bool {
	for _, q := range perms {
		if q == p {
			return true
		}
	}
	return false
}

// TestAuditExportVerifies: the export verifies offline against the signing key, includes its own
// request, and a later export is consistent with it; a tampered export fails.
func TestAuditExportVerifies(t *testing.T) {
	f := newAuditFixture(t, nil)
	do(t, f.s, http.MethodGet, "/api/v1/streams", f.qr...)
	do(t, f.s, http.MethodGet, "/api/v1/streams")
	rec := do(t, f.s, http.MethodGet, "/api/v1/audit/export", f.aud...)
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), `attachment; filename="audit-default-`) {
		t.Fatalf("export: %d %v", rec.Code, rec.Header())
	}
	first := rec.Body.Bytes()
	trust := auditlog.TrustKeys(testAuditSigner(t).Public())
	rep, v := auditlog.Verify(first, trust, nil)
	if !rep.OK {
		t.Fatalf("export does not verify: %+v", rep.Checks)
	}
	if last := v.Entries[len(v.Entries)-1]; last.Action != "audit.export" || last.Outcome != auditlog.OutcomeStarted || last.Subject != "aud" {
		t.Fatalf("export does not hold its own request: %+v", last)
	}
	do(t, f.s, http.MethodGet, "/api/v1/streams", f.viewer...)
	second := do(t, f.s, http.MethodGet, "/api/v1/audit/export", f.qr...).Body.Bytes()
	if rep, _ := auditlog.Verify(second, trust, first); !rep.OK {
		t.Fatalf("later export not consistent with the earlier: %+v", rep.Checks)
	}
	if rep, _ := auditlog.Verify(first, auditlog.TrustKeys(testAuditSignerOther(t).Public()), nil); rep.OK {
		t.Fatal("export verified against the wrong key")
	}
	tampered := bytes.Replace(first, []byte(`qr@example.com`), []byte(`zz@example.com`), 1)
	if bytes.Equal(tampered, first) {
		t.Fatal("tamper target not found")
	}
	if rep, _ := auditlog.Verify(tampered, trust, nil); rep.OK {
		t.Fatal("edited export verified")
	}
	// Without a signing key: 503, and the list says so.
	nokey := newAuditFixture(t, func(o *Options) { o.AuditSigner = nil })
	problem(t, do(t, nokey.s, http.MethodGet, "/api/v1/audit/export", nokey.qr...), http.StatusServiceUnavailable, ProblemAuditUnavailable)
	if decode[AuditPage](t, do(t, nokey.s, http.MethodGet, "/api/v1/audit", nokey.qr...)).Signing {
		t.Fatal("signing reported without a key")
	}
}

func testAuditSignerOther(t *testing.T) *evidence.FileSigner {
	t.Helper()
	s, err := evidence.NewFileSignerFromSeed(bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestAuditMultiOrg: each organisation's requests are in its own log only; its audit view shows
// its own entries only; requests with no organisation go to the server log, which no route serves.
func TestAuditMultiOrg(t *testing.T) {
	s, a, b := twoOrgs(t, nil)
	aOwner := []string{"Cookie", SessionCookie + "=" + addOrgSession(t, s, "a", a.owner)}
	bOwner := []string{"Cookie", SessionCookie + "=" + addOrgSession(t, s, "b", b.owner)}
	do(t, s, http.MethodGet, "/api/v1/streams", "Authorization", "Bearer "+a.token)
	do(t, s, http.MethodGet, "/api/v1/runs/"+b.runs[0], "Authorization", "Bearer "+b.token)
	do(t, s, http.MethodGet, "/api/v1/streams") // 401: the server log
	do(t, s, http.MethodGet, "/api/v1/streams", "Authorization", "Bearer emt_"+strings.Repeat("B", 40))
	for _, c := range []struct {
		o     *testOrg
		cred  []string
		other *testOrg
	}{{a, aOwner, b}, {b, bOwner, a}} {
		page := decode[AuditPage](t, do(t, s, http.MethodGet, "/api/v1/audit?limit=500", c.cred...))
		if page.Organisation != c.o.id || len(page.Entries) == 0 {
			t.Fatalf("%s: page %+v", c.o.id, page)
		}
		body, _ := json.Marshal(page)
		for _, e := range page.Entries {
			if e.Org != c.o.id || e.AuthMethod == "none" {
				t.Fatalf("%s's audit log holds %+v", c.o.id, e)
			}
		}
		for _, m := range []string{c.other.token, c.other.owner, "token:" + c.other.id + "-ci"} {
			if bytes.Contains(body, []byte(m)) {
				t.Fatalf("%s's audit log names %s", c.o.id, m)
			}
		}
		x := s.byID[c.o.id].audit
		if x.Org() != c.o.id {
			t.Fatalf("log of %s is %s", c.o.id, x.Org())
		}
	}
	if es := entriesOf(t, s.byID["b"].audit); len(es) == 0 || es[0].Resources["runId"] != b.runs[0] || es[0].Subject != "token:b-ci" {
		t.Fatal("b's run read is not the first entry of b's log")
	}
	server := entriesOf(t, s.audit)
	if s.audit.Org() != auditlog.ServerOrg || len(server) != 2 {
		t.Fatalf("server log %s: %d entries", s.audit.Org(), len(server))
	}
	for _, e := range server {
		if e.Status != 401 || e.AuthMethod != "none" || e.Org != auditlog.ServerOrg {
			t.Fatalf("server log entry %+v", e)
		}
	}
}

// TestAuditLogOrgChecked: a log whose organisation is not the one it is given for is refused.
func TestAuditLogOrgChecked(t *testing.T) {
	ts := newTestStore(t)
	mem, err := auditlog.NewMemory("other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(ts.root, Options{AuditLog: auditlog.New(mem)}); err == nil {
		t.Fatal("single-store server accepted another organisation's audit log")
	}
	a := newTestOrg(t, "a", "Org A", 0)
	o := a.options()
	o.AuditLog = auditlog.New(mem)
	if _, err := NewMulti([]OrgOptions{o}, Options{}); err == nil {
		t.Fatal("organisation accepted another organisation's audit log")
	}
}
