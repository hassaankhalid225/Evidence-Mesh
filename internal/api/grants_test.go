package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
)

// External Auditor grants (ADR-0013 §4, FR-ADM-05).

// noSuchRun is a well-formed run ID the test store's ledger does not record.
const noSuchRun = "run_0123456789abcdef0123456789abcdef"

// addGrant records a grant in the file at path and returns its token ("" for a person grant).
func addGrant(t *testing.T, path string, req grant.Request) string {
	t.Helper()
	if req.Now.IsZero() {
		req.Now = fixedNow
	}
	if req.Expires.IsZero() {
		req.Expires = req.Now.Add(grant.DefaultLifetime)
	}
	_, tok, err := grant.Add(path, req)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// touch gives a file a new modification time, so a re-read is not missed when the size is equal.
func touch(t *testing.T, path string, step int) {
	t.Helper()
	mt := fixedNow.Add(time.Duration(step) * time.Minute)
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
}

// runPaths are the four grant routes of one run.
func runPaths(run string) []string {
	base := "/api/v1/runs/" + run
	return []string{base, base + "/report", base + "/report.pdf", base + "/pack"}
}

// concretePath fills a route pattern's wildcard with run.
func concretePath(pattern, run string) string {
	return strings.NewReplacer("{runId}", run, "{name}", "x", "{version}", "1.0.0", "{jobId}", "job_0123456789abcdef01234567").Replace(pattern)
}

// grantRoutes is pinned here: a change to what a grant opens must change this test, ADR-0013 §4
// and API.md together.
func TestGrantRoutesPinned(t *testing.T) {
	want := []string{"/api/v1/runs/{runId}", "/api/v1/runs/{runId}/report", "/api/v1/runs/{runId}/report.pdf", "/api/v1/runs/{runId}/pack"}
	var got []string
	s := newServer(t, t.TempDir(), Options{})
	for _, r := range s.routes {
		if grantRoutes[r.Pattern] {
			got = append(got, r.Pattern)
		}
	}
	if !reflect.DeepEqual(got, want) || len(grantRoutes) != len(want) {
		t.Fatalf("grant routes %v, want %v", got, want)
	}
	h := func(http.ResponseWriter, *http.Request) *Problem { return nil }
	for name, r := range map[string]route{
		"grant route needing more than read": {http.MethodGet, "/api/v1/runs/{runId}", authz.AlertsAdmin, h, "x.test"},
		"grant route that is not a GET":      {http.MethodPost, "/api/v1/runs/{runId}/pack", authz.Read, h, "x.test"},
	} {
		if err := checkRoutePerm(r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestGrantToken(t *testing.T) {
	ts := newTestStore(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "grants.jsonl")
	granted, other := ts.chat[1], ts.chat[0]
	tok := addGrant(t, file, grant.Request{Name: "firm-x", Token: true, Runs: []string{granted, noSuchRun}})
	other2 := addGrant(t, file, grant.Request{Name: "firm-y", Token: true, Runs: []string{other}})
	apiFile := filepath.Join(dir, "tokens.jsonl")
	apiTok, err := apitoken.Add(apiFile, "ci", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	clk := &testClock{t: fixedNow}
	logs := &syncBuffer{}
	s := newServer(t, ts.root, Options{AuditorGrantsFile: file, APITokensFile: apiFile, Now: clk.Now,
		Logger: slog.New(slog.NewTextHandler(logs, nil))})
	bearer := func(target, tk string) *httptest.ResponseRecorder {
		return do(t, s, http.MethodGet, target, "Authorization", "Bearer "+tk)
	}

	// In scope: the run's detail, report, PDF and pack, also with HEAD.
	for _, p := range runPaths(granted) {
		if rec := bearer(p, tok); rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", p, rec.Code, rec.Body.String())
		}
		if rec := do(t, s, http.MethodHead, p, "Authorization", "Bearer "+tok); rec.Code != http.StatusOK {
			t.Errorf("HEAD %s: %d", p, rec.Code)
		}
	}
	// A granted run the ledger does not record is a 404 from the handler, as for any reader.
	problem(t, bearer("/api/v1/runs/"+noSuchRun, tok), http.StatusNotFound, ProblemNotFound)

	// Out of scope: another run (the other grant's), an unrecorded run, a malformed run ID.
	for _, run := range []string{other, ts.mail, "run_ffffffffffffffffffffffffffffffff", "run_x"} {
		for _, p := range runPaths(run) {
			rec := bearer(p, tok)
			pr := problem(t, rec, http.StatusForbidden, ProblemForbidden)
			if rec.Header().Get("WWW-Authenticate") != `Bearer error="insufficient_scope"` || !strings.Contains(pr.Detail, "does not cover this run") {
				t.Errorf("%s: %q %q", p, rec.Header().Get("WWW-Authenticate"), pr.Detail)
			}
		}
	}
	// Least privilege: every other route that needs a permission is refused, whatever the run.
	for _, r := range s.routes {
		if r.Perm == permPublic || r.Perm == permAuthenticated || grantRoutes[r.Pattern] {
			continue
		}
		rec := do(t, s, r.Method, concretePath(r.Pattern, granted), "Authorization", "Bearer "+tok)
		pr := problem(t, rec, http.StatusForbidden, ProblemForbidden)
		if !strings.Contains(pr.Detail, "covers only the runs a grant names") {
			t.Errorf("%s: %q", r.Pattern, pr.Detail)
		}
	}
	// Unknown paths stay 404 (routing comes first); wrong methods stay 405.
	problem(t, bearer("/api/v1/nope", tok), http.StatusNotFound, ProblemNotFound)
	problem(t, do(t, s, http.MethodPost, "/api/v1/runs/"+granted, "Authorization", "Bearer "+tok), http.StatusMethodNotAllowed, ProblemMethodNotAllowed)

	// /me: the grant, its runs and expiry, and no permission.
	exp := fixedNow.Add(grant.DefaultLifetime).Format(time.RFC3339)
	runs := []string{granted, noSuchRun}
	sort.Strings(runs)
	want := MeResponse{Method: "grant", Subject: "grant:firm-x", GrantName: "firm-x", ExpiresAt: exp, Permissions: []string{},
		Grants: &[]MeGrant{{Name: "firm-x", Runs: runs, ExpiresAt: exp}}}
	if me := decode[MeResponse](t, bearer("/api/v1/me", tok)); !reflect.DeepEqual(me, want) {
		t.Errorf("me %+v, want %+v", me, want)
	}
	// The API token is unaffected and has no grants.
	if me := decode[MeResponse](t, bearer("/api/v1/me", apiTok)); me.Grants != nil || me.Method != "token" {
		t.Errorf("API token me %+v", me)
	}
	if rec := bearer("/api/v1/streams", apiTok); rec.Code != http.StatusOK {
		t.Errorf("API token: %d", rec.Code)
	}

	// Tampered, unknown and malformed grant tokens are 401.
	last := "A"
	if strings.HasSuffix(tok, "A") {
		last = "B"
	}
	unknown, _ := grant.Generate()
	for _, bad := range []string{tok[:len(tok)-1] + last, unknown, tok + "x", tok[:30]} {
		problem(t, bearer("/api/v1/runs/"+granted, bad), http.StatusUnauthorized, ProblemUnauthenticated)
		problem(t, bearer("/api/v1/me", bad), http.StatusUnauthorized, ProblemUnauthenticated)
	}

	// Expiry is checked on every request against the server's clock.
	clk.Add(grant.DefaultLifetime - time.Second)
	if rec := bearer("/api/v1/runs/"+granted, tok); rec.Code != http.StatusOK {
		t.Fatalf("a second before expiry: %d", rec.Code)
	}
	clk.Add(time.Second)
	problem(t, bearer("/api/v1/runs/"+granted, tok), http.StatusUnauthorized, ProblemUnauthenticated)
	problem(t, bearer("/api/v1/me", tok), http.StatusUnauthorized, ProblemUnauthenticated)
	clk.Add(-time.Hour)

	// Revocation applies on the next request; the other grant keeps working.
	if _, err := grant.Revoke(file, "firm-x", clk.Now()); err != nil {
		t.Fatal(err)
	}
	touch(t, file, 1)
	problem(t, bearer("/api/v1/runs/"+granted, tok), http.StatusUnauthorized, ProblemUnauthenticated)
	if rec := bearer("/api/v1/runs/"+other, other2); rec.Code != http.StatusOK {
		t.Fatalf("other grant: %d", rec.Code)
	}

	// A grants file that breaks refuses every grant (fail closed); fixing it restores access.
	good, _ := os.ReadFile(file)
	if err := os.WriteFile(file, append(append([]byte{}, good...), "{\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, file, 2)
	problem(t, bearer("/api/v1/runs/"+other, other2), http.StatusUnauthorized, ProblemUnauthenticated)
	if err := os.WriteFile(file, good, 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, file, 3)
	if rec := bearer("/api/v1/runs/"+other, other2); rec.Code != http.StatusOK {
		t.Fatalf("after fix: %d", rec.Code)
	}

	l := logs.String()
	for _, want := range []string{`msg="auditor grant used" grant=firm-x subject=grant:firm-x run=` + granted,
		`reason="run not in the auditor grant"`, `reason="route not open to auditor grants"`, `reason="grant expired"`,
		`reason="grant revoked"`, `reason="unknown grant token"`, `reason="malformed grant token"`, `reason="grants file unavailable"`,
		"auditor grants file cannot be used"} {
		if !strings.Contains(l, want) {
			t.Errorf("log lacks %s", want)
		}
	}
	for _, secret := range []string{tok, other2, apiTok, tok[len(grant.TokenPrefix):]} {
		if strings.Contains(l, secret) {
			t.Fatal("a token value is in the log")
		}
	}
}

// Grant tokens and API tokens are separate: each is refused where its kind is not enabled, and
// neither can stand in for the other.
func TestGrantTokenKinds(t *testing.T) {
	ts := newTestStore(t)
	file := filepath.Join(t.TempDir(), "grants.jsonl")
	tok := addGrant(t, file, grant.Request{Name: "g", Token: true, Runs: []string{ts.chat[1]}})
	onlyGrants := newServer(t, ts.root, Options{AuditorGrantsFile: file})
	if !onlyGrants.AuthEnabled() {
		t.Fatal("a grants file alone must enable authentication")
	}
	if rec := do(t, onlyGrants, http.MethodGet, "/api/v1/runs/"+ts.chat[1], "Authorization", "Bearer "+tok); rec.Code != http.StatusOK {
		t.Fatalf("grant token on a grants-only server: %d", rec.Code)
	}
	// Without credentials every data route is 401, as with any authentication method.
	problem(t, get(t, onlyGrants, "/api/v1/runs/"+ts.chat[1]), http.StatusUnauthorized, ProblemUnauthenticated)
	apiTokFile := filepath.Join(t.TempDir(), "tokens.jsonl")
	apiTok, err := apitoken.Add(apiTokFile, "ci", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	pr := problem(t, do(t, onlyGrants, http.MethodGet, "/api/v1/streams", "Authorization", "Bearer "+apiTok), http.StatusUnauthorized, ProblemUnauthenticated)
	if !strings.Contains(pr.Detail, "not enabled") {
		t.Errorf("API token on a grants-only server: %q", pr.Detail)
	}
	onlyTokens := newServer(t, ts.root, Options{APITokensFile: apiTokFile})
	pr = problem(t, do(t, onlyTokens, http.MethodGet, "/api/v1/runs/"+ts.chat[1], "Authorization", "Bearer "+tok), http.StatusUnauthorized, ProblemUnauthenticated)
	if !strings.Contains(pr.Detail, "auditor grant tokens are not enabled") {
		t.Errorf("grant token on a tokens-only server: %q", pr.Detail)
	}
	// A grant token's hash in the API token file (or the reverse) is not a valid token of the
	// other kind: the prefixes decide which file is consulted, and each format is checked.
	if _, err := New(ts.root, Options{AuditorGrantsFile: filepath.Join(t.TempDir(), "missing.jsonl")}); err == nil {
		t.Fatal("a missing grants file was accepted at start")
	}
	bad := filepath.Join(t.TempDir(), "bad.jsonl")
	if err := os.WriteFile(bad, []byte(`{"name":"g"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(ts.root, Options{AuditorGrantsFile: bad}); err == nil {
		t.Fatal("a malformed grants file was accepted at start")
	}
}

func TestGrantSession(t *testing.T) {
	ts := newTestStore(t)
	file := filepath.Join(t.TempDir(), "grants.jsonl")
	granted, other := ts.chat[1], ts.chat[0]
	addGrant(t, file, grant.Request{Name: "aud-short", Subject: "aud", Runs: []string{granted}, Expires: fixedNow.Add(30 * time.Minute)})
	addGrant(t, file, grant.Request{Name: "aud-mail", Email: "Auditor2@Example.com", Runs: []string{ts.mail}})
	addGrant(t, file, grant.Request{Name: "aud-revoked", Subject: "aud", Runs: []string{other}})
	addGrant(t, file, grant.Request{Name: "viewer", Subject: "v", Runs: []string{other}})
	addGrant(t, file, grant.Request{Name: "unlisted", Subject: "nobody", Runs: []string{granted}})
	if _, err := grant.Revoke(file, "aud-revoked", fixedNow); err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	s, _, clk := oidcServer(t, ts.root, func(o *Options) {
		o.RolesFile = writeRoles(t, `{"version":1,"people":[{"subject":"aud","role":"External Auditor"},{"subject":"aud2","role":"External Auditor"},{"subject":"v","role":"Viewer"}]}`)
		o.AuditorGrantsFile = file
		o.Logger = slog.New(slog.NewTextHandler(logs, nil))
	})
	aud := addSession(t, s, "aud", "", "")
	for _, p := range runPaths(granted) {
		if rec := withCookie(t, s, p, aud); rec.Code != http.StatusOK {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	for _, p := range append(runPaths(other), "/api/v1/streams", "/api/v1/runs", "/api/v1/packs/preview?from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z") {
		rec := withCookie(t, s, p, aud)
		problem(t, rec, http.StatusForbidden, ProblemForbidden)
		if rec.Header().Get("WWW-Authenticate") != "" {
			t.Errorf("%s: WWW-Authenticate on a session 403", p)
		}
	}
	me := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", aud))
	if me.Role != "External Auditor" || len(me.Permissions) != 0 || me.Grants == nil || len(*me.Grants) != 1 || (*me.Grants)[0].Name != "aud-short" {
		t.Fatalf("auditor me %+v", me)
	}
	// A verified email grant; an unverified address gets nothing.
	aud2 := addVerifiedSession(t, s, "aud2", "auditor2@example.com")
	if rec := withCookie(t, s, "/api/v1/runs/"+ts.mail, aud2); rec.Code != http.StatusOK {
		t.Fatalf("email grant: %d", rec.Code)
	}
	problem(t, withCookie(t, s, "/api/v1/runs/"+ts.mail, addSession(t, s, "aud2", "auditor2@example.com", "")), http.StatusForbidden, ProblemForbidden)
	// A grant adds nothing to another role, and gives nothing to a person the roles file does not name.
	viewer := addSession(t, s, "v", "", "")
	if m := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", viewer)); m.Grants != nil || m.Role != "Viewer" {
		t.Fatalf("viewer me %+v", m)
	}
	if rec := withCookie(t, s, "/api/v1/streams", viewer); rec.Code != http.StatusOK {
		t.Fatalf("viewer: %d", rec.Code)
	}
	pr := problem(t, withCookie(t, s, "/api/v1/runs/"+granted, addSession(t, s, "nobody", "", "")), http.StatusForbidden, ProblemForbidden)
	if !strings.Contains(pr.Detail, "no role") {
		t.Fatalf("unlisted person with a grant: %q", pr.Detail)
	}
	// Expiry is checked on every request; the session itself is still valid.
	clk.Add(30 * time.Minute)
	pr = problem(t, withCookie(t, s, "/api/v1/runs/"+granted, aud), http.StatusForbidden, ProblemForbidden)
	if !strings.Contains(pr.Detail, "you have none") {
		t.Fatalf("expired: %q", pr.Detail)
	}
	if m := decode[MeResponse](t, withCookie(t, s, "/api/v1/me", aud)); m.Grants == nil || len(*m.Grants) != 0 {
		t.Fatalf("me after expiry %+v", m)
	}
	// A grants file that breaks refuses the auditor and is logged.
	if err := os.WriteFile(file, []byte("{\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, file, 5)
	pr = problem(t, withCookie(t, s, "/api/v1/runs/"+ts.mail, aud2), http.StatusForbidden, ProblemForbidden)
	if !strings.Contains(pr.Detail, "cannot be determined") || strings.Contains(pr.Detail, file) {
		t.Fatalf("broken file: %q", pr.Detail)
	}
	l := logs.String()
	for _, want := range []string{`msg="auditor grant used" grant=aud-short subject=aud`, `reason="no active auditor grant"`,
		`reason="grants file unavailable"`, `reason="no role in the roles file"`} {
		if !strings.Contains(l, want) {
			t.Errorf("log lacks %s", want)
		}
	}
}
