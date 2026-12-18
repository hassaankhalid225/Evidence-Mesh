package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/alert"
	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc"
)

// Tests of the write endpoints (ADR-0023): permissions, CSRF, idempotency keys, If-Match, the
// fixture registry's 409 immutable, the audit entries every write leaves, and that no secret
// (a webhook URL, a grant token) is ever echoed back, logged or recorded.

// testOrigin is the origin of testRedirect: the server's own origin for the CSRF check.
const testOrigin = "https://em.example"

// writeEnv is a single-store server with sign-in, a roles file, API tokens, auditor grants and an
// alert routes file.
type writeEnv struct {
	s        *Server
	ts       *testStore
	logs     *syncBuffer
	routes   string
	grants   string
	adminTok string // API token with read and alerts:admin
	readTok  string // API token with read only
}

func newWriteEnv(t *testing.T, ts *testStore) *writeEnv {
	t.Helper()
	if ts == nil {
		ts = newTestStore(t)
	}
	dir := t.TempDir()
	e := &writeEnv{ts: ts, logs: &syncBuffer{}, routes: filepath.Join(dir, "alert-routes.yaml"), grants: filepath.Join(dir, "grants.jsonl")}
	tokens := filepath.Join(dir, "tokens.jsonl")
	var err error
	if e.adminTok, err = apitoken.AddScoped(tokens, "alerts-bot", fixedNow, time.Time{}, []string{"read", "alerts:admin"}); err != nil {
		t.Fatal(err)
	}
	if e.readTok, err = apitoken.AddScoped(tokens, "reader", fixedNow, time.Time{}, []string{"read"}); err != nil {
		t.Fatal(err)
	}
	addGrant(t, e.grants, grantReq("existing", ts.chat[1]))
	roles := writeRoles(t, `{"version":1,"people":[{"subject":"owner","role":"Owner"},{"subject":"qr","role":"Quality Reviewer"},`+
		`{"subject":"analyst","role":"Analyst"},{"subject":"viewer","role":"Viewer"},{"subject":"auditor","role":"External Auditor"}]}`)
	e.s = newServer(t, ts.root, Options{OIDC: testOIDC(nil), RolesFile: roles, APITokensFile: tokens, AuditorGrantsFile: e.grants,
		AlertRoutesFile: e.routes, AlertAllowLoopback: true, Logger: slog.New(slog.NewTextHandler(e.logs, nil))})
	return e
}

// writeSession creates a session with a CSRF token and returns the headers a browser sends.
func writeSession(t *testing.T, s *Server, sub string) []string {
	t.Helper()
	id, err := oidc.RandomString(32)
	if err != nil {
		t.Fatal(err)
	}
	csrf, err := oidc.RandomString(32)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := sessionKey(id)
	now := s.opts.Now()
	s.auth.mu.Lock()
	s.auth.sessions[key] = &session{org: s.orgs[0].id, subject: sub, created: now, lastSeen: now, csrf: csrf}
	s.auth.mu.Unlock()
	return []string{"Cookie", SessionCookie + "=" + id, headerCSRF, csrf, "Origin", testOrigin}
}

func bearerHdr(tok string) []string { return []string{"Authorization", "Bearer " + tok} }

func decodeStatus[T any](t *testing.T, rec *httptest.ResponseRecorder, status int) T {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d: %s", rec.Code, status, rec.Body.String())
	}
	var v T
	dec := json.NewDecoder(rec.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// auditEntries is every entry of the server's (single) audit log, oldest first.
func auditEntries(t *testing.T, s *Server) []auditlog.Entry {
	t.Helper()
	es, _, _, err := s.orgs[0].audit.List(context.Background(), auditlog.Filter{}, -1, 100000)
	if err != nil {
		t.Fatal(err)
	}
	for i, j := 0, len(es)-1; i < j; i, j = i+1, j-1 {
		es[i], es[j] = es[j], es[i]
	}
	return es
}

const secretURL = "https://hooks.example.com/services/T0SECRET/B0SECRET/XyzSecretPart9876"

const routeBody = `{"name":"ops","match":{"providers":["sim"],"minSeverity":"medium"},"webhook":{"url":"` + secretURL + `","secretEnv":"EVIDENCEMESH_ALERT_OPS"}}`

func TestWritePermissions(t *testing.T) {
	e := newWriteEnv(t, nil)
	s := e.s
	fixture := `{"name":"sim-x","version":"1.0.0","provider":"sim","evidenceType":"chat","sourceHash":"` + strings.Repeat("a", 64) +
		`","expectedHash":"` + strings.Repeat("b", 64) + `"}`
	grantBody := `{"name":"g1","token":true,"runs":["` + e.ts.chat[1] + `"]}`
	type call struct{ method, path, body string }
	routes := call{http.MethodPost, "/api/v1/alerts/routes", routeBody}
	grants := call{http.MethodPost, "/api/v1/grants", grantBody}
	fixtures := call{http.MethodPost, "/api/v1/fixtures", fixture}
	roles := call{http.MethodGet, "/api/v1/admin/roles", ""}
	// Who may do what: exactly the PRD matrix rows (ADR-0023 §7).
	for _, c := range []struct {
		who  string
		hdr  []string
		call call
		ok   bool
	}{
		{"viewer", writeSession(t, s, "viewer"), routes, false},
		{"viewer", writeSession(t, s, "viewer"), fixtures, false},
		{"analyst", writeSession(t, s, "analyst"), grants, false},
		{"analyst", writeSession(t, s, "analyst"), roles, false},
		{"qr", writeSession(t, s, "qr"), roles, false},
		{"auditor", writeSession(t, s, "auditor"), routes, false},
		{"read token", bearerHdr(e.readTok), routes, false},
		{"alerts token", bearerHdr(e.adminTok), grants, false},
		{"alerts token", bearerHdr(e.adminTok), fixtures, false},
		{"alerts token", bearerHdr(e.adminTok), roles, false},
		{"analyst", writeSession(t, s, "analyst"), fixtures, true},
		{"analyst", writeSession(t, s, "analyst"), call{http.MethodGet, "/api/v1/alerts/routes", ""}, true},
		{"qr", writeSession(t, s, "qr"), grants, true},
		{"owner", writeSession(t, s, "owner"), roles, true},
		{"alerts token", bearerHdr(e.adminTok), routes, true},
	} {
		rec := send(t, s, c.call.method, c.call.path, c.call.body, c.hdr...)
		if !c.ok {
			problem(t, rec, http.StatusForbidden, ProblemForbidden)
			continue
		}
		if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
			t.Errorf("%s %s %s: %d %s", c.who, c.call.method, c.call.path, rec.Code, rec.Body.String())
		}
	}
	// No authentication configured: every write is refused (callers have "read" only).
	none := newServer(t, e.ts.root, Options{AlertRoutesFile: e.routes})
	problem(t, send(t, none, http.MethodPost, "/api/v1/alerts/routes", routeBody), http.StatusForbidden, ProblemForbidden)
	problem(t, send(t, none, http.MethodPost, "/api/v1/fixtures", fixture), http.StatusForbidden, ProblemForbidden)
	// A refused write changed nothing: one route (the token's), one new grant, one fixture.
	rs, err := alert.ReadRoutesFile(e.routes)
	if err != nil || len(rs.Routes) != 1 {
		t.Fatalf("%+v %v", rs, err)
	}
}

func TestWriteCSRF(t *testing.T) {
	e := newWriteEnv(t, nil)
	s := e.s
	h := writeSession(t, s, "owner")
	cookie, csrf := h[:2], h[3]
	for name, hdr := range map[string][]string{
		"no token":          append(append([]string{}, cookie...), "Origin", testOrigin),
		"wrong token":       append(append([]string{}, cookie...), headerCSRF, strings.Repeat("x", len(csrf)), "Origin", testOrigin),
		"foreign origin":    append(append([]string{}, cookie...), headerCSRF, csrf, "Origin", "https://evil.example"),
		"no origin":         append(append([]string{}, cookie...), headerCSRF, csrf),
		"cross-site fetch":  append(append([]string{}, cookie...), headerCSRF, csrf, "Sec-Fetch-Site", "cross-site"),
		"other session tok": append(append([]string{}, cookie...), headerCSRF, writeSession(t, s, "owner")[3], "Origin", testOrigin),
	} {
		pr := problem(t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", routeBody, hdr...), http.StatusForbidden, ProblemCSRF)
		if strings.Contains(pr.Detail, csrf) {
			t.Fatalf("%s: the detail echoes the token", name)
		}
	}
	if _, err := os.Stat(e.routes); !os.IsNotExist(err) {
		t.Fatal("a refused write created the routes file")
	}
	// Same origin without an Origin header (Sec-Fetch-Site: same-origin) and the right token: accepted.
	ok := append(append([]string{}, cookie...), headerCSRF, csrf, "Sec-Fetch-Site", "same-origin")
	if rec := send(t, s, http.MethodPost, "/api/v1/alerts/routes", routeBody, ok...); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	// /me gives the session its token, and never to a token caller.
	me := decode[MeResponse](t, do(t, s, http.MethodGet, "/api/v1/me", cookie...))
	if me.CSRFToken != csrf {
		t.Fatalf("me csrf %q", me.CSRFToken)
	}
	if me := decode[MeResponse](t, do(t, s, http.MethodGet, "/api/v1/me", bearerHdr(e.adminTok)...)); me.CSRFToken != "" {
		t.Fatal("a token caller got a CSRF token")
	}
	// A bearer token needs no CSRF token (a browser never sends Authorization by itself).
	if rec := send(t, s, http.MethodDelete, "/api/v1/alerts/routes/ops", "", append(bearerHdr(e.adminTok), "If-Match", "*")...); rec.Code != http.StatusNoContent {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	// Every refusal is in the audit log as denied, with the route.
	n := 0
	for _, en := range auditEntries(t, s) {
		if en.Action == "alerts.route-create" && en.Outcome == auditlog.OutcomeDenied {
			n++
		}
	}
	if n != 6 {
		t.Fatalf("%d denied create entries, want 6", n)
	}
	// The real sign-in flow gives each session its own token.
	ts := newTestStore(t)
	os, idp, _ := oidcServer(t, ts.root, nil)
	c := cookieOf(t, signIn(t, os, idp, "/"), SessionCookie)
	if me := decode[MeResponse](t, withCookie(t, os, "/api/v1/me", c.Value)); len(me.CSRFToken) < 32 {
		t.Fatalf("signed-in session has CSRF token %q", me.CSRFToken)
	}
}

// TestCSRFTokenForEverySession: startSession makes the token for every sign-in method that uses
// it, and a session stored any other way (a future sign-in method) still gets one on its first
// request, so it can never write without one; the token stays the same for the session.
func TestCSRFTokenForEverySession(t *testing.T) {
	e := newWriteEnv(t, nil)
	s := e.s
	r := httptest.NewRequest(http.MethodGet, "/auth/callback", nil)
	w := httptest.NewRecorder()
	if p := s.startSession(w, r, &session{org: s.orgs[0].id, method: "saml", subject: "saml:owner"}); p != nil {
		t.Fatal(p)
	}
	viaStart := s.lookupSession(cookieOf(t, w, SessionCookie).Value)
	if viaStart == nil || len(viaStart.csrf) != 43 {
		t.Fatalf("startSession: %+v", viaStart)
	}
	// A session added without a token (as a sign-in path that bypasses startSession would).
	cookie := []string{"Cookie", SessionCookie + "=" + addSession(t, s, "owner", "", "")}
	first := decode[MeResponse](t, do(t, s, http.MethodGet, "/api/v1/me", cookie...)).CSRFToken
	again := decode[MeResponse](t, do(t, s, http.MethodGet, "/api/v1/me", cookie...)).CSRFToken
	if len(first) != 43 || first != again || first == viaStart.csrf {
		t.Fatalf("lazy token %q then %q (startSession's %q)", first, again, viaStart.csrf)
	}
	problem(t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", routeBody, append(cookie, "Origin", testOrigin)...), http.StatusForbidden, ProblemCSRF)
	if rec := send(t, s, http.MethodPost, "/api/v1/alerts/routes", routeBody, append(cookie, "Origin", testOrigin, headerCSRF, first)...); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestWriteIdempotency(t *testing.T) {
	e := newWriteEnv(t, nil)
	s := e.s
	hdr := append(bearerHdr(e.adminTok), HeaderIdempotencyKey, `"8e03978e-40d5-43e8-bc93-6894a57f9324"`)
	first := send(t, s, http.MethodPost, "/api/v1/alerts/routes", routeBody, hdr...)
	if first.Code != http.StatusCreated {
		t.Fatalf("%d %s", first.Code, first.Body.String())
	}
	again := send(t, s, http.MethodPost, "/api/v1/alerts/routes", routeBody, hdr...)
	if again.Code != http.StatusCreated || again.Body.String() != first.Body.String() || again.Header().Get(headerIdempotentReplayed) != "true" ||
		again.Header().Get("Location") != first.Header().Get("Location") || again.Header().Get(headerETag) != first.Header().Get(headerETag) {
		t.Fatalf("replay %d %v %s", again.Code, again.Header(), again.Body.String())
	}
	if first.Header().Get(headerIdempotentReplayed) != "" {
		t.Fatal("the first response is marked replayed")
	}
	// Without the key the same request is a new request: 409, the name is taken.
	problem(t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", routeBody, bearerHdr(e.adminTok)...), http.StatusConflict, ProblemConflict)
	// The same key with another body: 422, nothing done.
	other := strings.Replace(routeBody, `"ops"`, `"ops2"`, 1)
	problem(t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", other, hdr...), http.StatusUnprocessableEntity, ProblemIdempotencyKeyReused)
	if rs, _ := alert.ReadRoutesFile(e.routes); len(rs.Routes) != 1 {
		t.Fatalf("%d routes", len(rs.Routes))
	}
	// Keys are per caller: another caller's identical key is its own.
	qr := writeSession(t, s, "qr") // Quality Reviewer has alerts:admin
	if rec := send(t, s, http.MethodPost, "/api/v1/alerts/routes", other, append(qr, HeaderIdempotencyKey, `"8e03978e-40d5-43e8-bc93-6894a57f9324"`)...); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	// Malformed keys, an unquoted one included (one RFC 9651 sf-string only; ADR-0023 §3).
	for _, k := range []string{`""`, `"a"b"`, strings.Repeat("k", 256), "with space", "unquoted-key", `"é"`} {
		problem(t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", other, append(bearerHdr(e.adminTok), HeaderIdempotencyKey, k)...), http.StatusBadRequest, ProblemBadRequest)
	}
	// A request still running: 409 (the draft's §2.7), simulated by claiming the key first.
	o := s.orgs[0]
	var fp [32]byte
	if st, p := o.idem.begin("token:token:alerts-bot\x00busy", fp, fixedNow); st != nil || p != nil {
		t.Fatal(st, p)
	}
	_ = o
	// The real fingerprint differs from the zero one, so first check the in-progress path directly.
	if _, p := o.idem.begin("token:token:alerts-bot\x00busy", fp, fixedNow); p == nil || p.Status != http.StatusConflict || p.Type != ProblemIdempotencyInProgress {
		t.Fatalf("%+v", p)
	}
	// Expired keys are forgotten.
	if _, p := o.idem.begin("token:token:alerts-bot\x00busy", [32]byte{1}, fixedNow.Add(IdempotencyTTL)); p != nil {
		t.Fatalf("expired key: %+v", p)
	}
	// A grant token is shown once: the replay of its creation has no token.
	gh := append(writeSession(t, s, "owner"), HeaderIdempotencyKey, `"grant-once"`)
	body := `{"name":"once","token":true,"runs":["` + e.ts.chat[1] + `"]}`
	created := decodeStatus[AuditorGrantCreated](t, send(t, s, http.MethodPost, "/api/v1/grants", body, gh...), http.StatusCreated)
	replayed := decodeStatus[AuditorGrantCreated](t, send(t, s, http.MethodPost, "/api/v1/grants", body, gh...), http.StatusCreated)
	if created.Token == "" || replayed.Token != "" || replayed.Grant.Name != "once" {
		t.Fatalf("created %+v replayed %+v", created, replayed)
	}
	// The replay is recorded too, as a change with equal before and after hashes.
	var replays int
	for _, en := range auditEntries(t, s) {
		if en.Action == "grant.create" && en.Change != nil && en.Change.Before == en.Change.After && en.Status == http.StatusCreated {
			replays++
		}
	}
	if replays != 1 {
		t.Fatalf("%d replay entries", replays)
	}
}

func TestAlertRouteIfMatch(t *testing.T) {
	e := newWriteEnv(t, nil)
	s := e.s
	h := bearerHdr(e.adminTok)
	created := decodeStatus[AlertRoute](t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", routeBody, h...), http.StatusCreated)
	got := do(t, s, http.MethodGet, "/api/v1/alerts/routes/ops", h...)
	if got.Header().Get(headerETag) != created.ETag || created.ETag == "" {
		t.Fatalf("etag %q %q", got.Header().Get(headerETag), created.ETag)
	}
	// The URL is left out of the edit: it is kept (write-only).
	edit := `{"match":{"providers":["sim","m365"]},"webhook":{"secretEnv":"EVIDENCEMESH_ALERT_OPS"}}`
	problem(t, send(t, s, http.MethodPut, "/api/v1/alerts/routes/ops", edit, h...), http.StatusPreconditionRequired, ProblemPreconditionRequired)
	problem(t, send(t, s, http.MethodPut, "/api/v1/alerts/routes/ops", edit, append(h, "If-Match", `"`+strings.Repeat("0", 64)+`"`)...),
		http.StatusPreconditionFailed, ProblemPreconditionFailed)
	rec := send(t, s, http.MethodPut, "/api/v1/alerts/routes/ops", edit, append(h, "If-Match", created.ETag)...)
	updated := decodeStatus[AlertRoute](t, rec, http.StatusOK)
	if updated.ETag == created.ETag || rec.Header().Get(headerETag) != updated.ETag || len(updated.Match.Providers) != 2 ||
		updated.Destination.URLFingerprint != created.Destination.URLFingerprint {
		t.Fatalf("%+v", updated)
	}
	rs, _ := alert.ReadRoutesFile(e.routes)
	if rs.Routes[0].Webhook.URL != secretURL {
		t.Fatal("the webhook URL was not kept")
	}
	// The old ETag is now stale for delete too.
	problem(t, send(t, s, http.MethodDelete, "/api/v1/alerts/routes/ops", "", append(h, "If-Match", created.ETag)...), http.StatusPreconditionFailed, ProblemPreconditionFailed)
	problem(t, send(t, s, http.MethodDelete, "/api/v1/alerts/routes/ops", "", h...), http.StatusPreconditionRequired, ProblemPreconditionRequired)
	problem(t, send(t, s, http.MethodPut, "/api/v1/alerts/routes/ops", `{"name":"other","email":{"to":["a@example.com"]}}`, append(h, "If-Match", "*")...),
		http.StatusBadRequest, ProblemBadRequest)
	if rec := send(t, s, http.MethodDelete, "/api/v1/alerts/routes/ops", "", append(h, "If-Match", updated.ETag)...); rec.Code != http.StatusNoContent {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	problem(t, send(t, s, http.MethodDelete, "/api/v1/alerts/routes/ops", "", append(h, "If-Match", "*")...), http.StatusNotFound, ProblemNotFound)
	// The file left behind (no routes) still reads.
	if rs, err := alert.ReadRoutesFile(e.routes); err != nil || len(rs.Routes) != 0 {
		t.Fatalf("%v %v", rs, err)
	}
}

func TestAlertRouteValidation(t *testing.T) {
	e := newWriteEnv(t, nil)
	s := e.s
	h := bearerHdr(e.adminTok)
	for name, body := range map[string]string{
		"http webhook":        `{"name":"a","webhook":{"url":"http://hooks.example.com/x"}}`,
		"userinfo":            `{"name":"a","webhook":{"url":"https://u:p@hooks.example.com/x"}}`,
		"foreign secret env":  `{"name":"a","webhook":{"url":"https://hooks.example.com/x","secretEnv":"EVIDENCEMESH_OIDC_CLIENT_SECRET"}}`,
		"foreign chat env":    `{"name":"a","chat":{"format":"slack","urlEnv":"HOME"}}`,
		"two destinations":    `{"name":"a","email":{"to":["a@example.com"]},"chat":{"format":"slack","urlEnv":"EVIDENCEMESH_ALERT_X"}}`,
		"no destination":      `{"name":"a"}`,
		"bad name":            `{"name":"A B","email":{"to":["a@example.com"]}}`,
		"bad severity":        `{"name":"a","match":{"minSeverity":"urgent"},"email":{"to":["a@example.com"]}}`,
		"bad chat format":     `{"name":"a","chat":{"format":"irc","urlEnv":"EVIDENCEMESH_ALERT_X"}}`,
		"unknown field":       `{"name":"a","email":{"to":["a@example.com"]},"extra":1}`,
		"trailing data":       `{"name":"a","email":{"to":["a@example.com"]}} {}`,
		"bad email":           `{"name":"a","email":{"to":["not an address"]}}`,
		"too many recipients": `{"name":"a","email":{"to":[` + strings.Repeat(`"a@example.com",`, 20) + `"a@example.com"]}}`,
	} {
		pr := problem(t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", body, h...), http.StatusBadRequest, ProblemBadRequest)
		if strings.Contains(pr.Detail, "u:p") {
			t.Errorf("%s: detail echoes the URL: %s", name, pr.Detail)
		}
	}
	// Not JSON: 415.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/alerts/routes", strings.NewReader(routeBody))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", "Bearer "+e.adminTok)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	problem(t, rec, http.StatusUnsupportedMediaType, ProblemUnsupportedMediaType)
	// Too large: 413.
	problem(t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", `{"name":"`+strings.Repeat("a", maxWriteBody)+`"}`, h...),
		http.StatusRequestEntityTooLarge, ProblemBadRequest)
	// Not configured: 404 not-configured.
	plain := newServer(t, e.ts.root, Options{APITokensFile: filepath.Join(filepath.Dir(e.routes), "tokens.jsonl")})
	problem(t, do(t, plain, http.MethodGet, "/api/v1/alerts/routes", h...), http.StatusNotFound, ProblemNotConfigured)
	problem(t, do(t, plain, http.MethodGet, "/api/v1/grants", h...), http.StatusForbidden, ProblemForbidden)
}

// The delivery test: a clearly marked test alert, signed, to the route's webhook; the receiver
// verifies the HMAC (FR-WEB-05's acceptance: "test alert delivered to a mock webhook with valid
// HMAC"), and the attempt is in the delivery history.
func TestAlertRouteTestSend(t *testing.T) {
	const secret = "a-webhook-secret-of-at-least-32-bytes-long!"
	t.Setenv("EVIDENCEMESH_ALERT_TEST_SECRET", secret)
	var mu sync.Mutex
	var got []alert.Alert
	rx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := alert.VerifySignature([]byte(secret), r.Header.Get("X-EvidenceMesh-Timestamp"), r.Header.Get("X-EvidenceMesh-Signature"), b, time.Now(), 5*time.Minute); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		var a alert.Alert
		_ = json.Unmarshal(b, &a)
		mu.Lock()
		got = append(got, a)
		mu.Unlock()
	}))
	defer rx.Close()
	e := newWriteEnv(t, nil)
	s := e.s
	h := bearerHdr(e.adminTok)
	body := `{"name":"rx","match":{"kinds":["drift"]},"webhook":{"url":"` + rx.URL + `/hook","secretEnv":"EVIDENCEMESH_ALERT_TEST_SECRET"}}`
	decodeStatus[AlertRoute](t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", body, h...), http.StatusCreated)
	res := decodeStatus[AlertTestResult](t, send(t, s, http.MethodPost, "/api/v1/alerts/routes/rx/test", "", h...), http.StatusOK)
	if res.Outcome != alert.OutcomeDelivered || res.Route != "rx" {
		t.Fatalf("%+v", res)
	}
	mu.Lock()
	if len(got) != 1 || got[0].Kind != alert.KindTest || !strings.Contains(got[0].Summary, "Delivery test") || got[0].ID != res.AlertID {
		t.Fatalf("received %+v", got)
	}
	mu.Unlock()
	hist := decode[AlertDeliveriesResponse](t, do(t, s, http.MethodGet, "/api/v1/alerts/deliveries", h...))
	found := false
	for _, d := range hist.Items {
		found = found || (d.AlertID == res.AlertID && d.State == alert.StateDelivered && d.LedgerSeq == -1)
	}
	if !found {
		t.Fatalf("delivery history %+v", hist.Items)
	}
	// A route whose secret is not set on the server: failed, with the reason, nothing sent.
	noSecret := `{"name":"nosecret","webhook":{"url":"https://hooks.example.com/x","secretEnv":"EVIDENCEMESH_ALERT_UNSET_FOR_TEST"}}`
	decodeStatus[AlertRoute](t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", noSecret, h...), http.StatusCreated)
	res = decodeStatus[AlertTestResult](t, send(t, s, http.MethodPost, "/api/v1/alerts/routes/nosecret/test", "", h...), http.StatusOK)
	if res.Outcome != alert.OutcomeFailed || res.ErrorClass != "not-configured" || !strings.Contains(res.Error, "EVIDENCEMESH_ALERT_UNSET_FOR_TEST") {
		t.Fatalf("%+v", res)
	}
	// A receiver that refuses: failed with its status; the URL is never in the answer.
	refuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer refuse.Close()
	b2 := `{"name":"refuse","webhook":{"url":"` + refuse.URL + `/secret-path-xyz","secretEnv":"EVIDENCEMESH_ALERT_TEST_SECRET"}}`
	decodeStatus[AlertRoute](t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", b2, h...), http.StatusCreated)
	rec := send(t, s, http.MethodPost, "/api/v1/alerts/routes/refuse/test", "", h...)
	res = decodeStatus[AlertTestResult](t, rec, http.StatusOK)
	if res.Outcome != alert.OutcomeFailed || res.HTTPStatus != http.StatusForbidden || strings.Contains(rec.Body.String(), "secret-path-xyz") {
		t.Fatalf("%s", rec.Body.String())
	}
	problem(t, send(t, s, http.MethodPost, "/api/v1/alerts/routes/none/test", "", h...), http.StatusNotFound, ProblemNotFound)
	// Email routes are tested with emctl (emserver has no SMTP settings).
	decodeStatus[AlertRoute](t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", `{"name":"mail","email":{"to":["qa@example.com"]}}`, h...), http.StatusCreated)
	res = decodeStatus[AlertTestResult](t, send(t, s, http.MethodPost, "/api/v1/alerts/routes/mail/test", "", h...), http.StatusOK)
	if res.Outcome != alert.OutcomeFailed || !strings.Contains(res.Error, "emctl alerts --test") {
		t.Fatalf("%+v", res)
	}
}

// TestAlertRouteDestinations (ADR-0023 §5a, THREAT_MODEL R26): without
// --alert-allow-loopback-webhooks a route cannot name a non-public address, and a name that
// resolves to one is refused when the test-send connects; the answer names neither the address
// nor the name.
func TestAlertRouteDestinations(t *testing.T) {
	t.Setenv("EVIDENCEMESH_ALERT_TEST_SECRET", "a-webhook-secret-of-at-least-32-bytes-long!")
	e := newWriteEnv(t, nil)
	var lookups []string
	var mu sync.Mutex
	s := newServer(t, e.ts.root, Options{APITokensFile: filepath.Join(filepath.Dir(e.routes), "tokens.jsonl"),
		AlertRoutesFile: filepath.Join(t.TempDir(), "routes.yaml"),
		alertLookup: func(_ context.Context, host string) ([]netip.Addr, error) {
			mu.Lock()
			lookups = append(lookups, host)
			mu.Unlock()
			switch host {
			case "internal.example":
				return []netip.Addr{netip.MustParseAddr("10.0.0.7")}, nil
			case "metadata.example":
				return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
			}
			return nil, errors.New("no such host")
		}})
	h := bearerHdr(e.adminTok)
	route := func(name, u string) string {
		return `{"name":"` + name + `","webhook":{"url":"` + u + `","secretEnv":"EVIDENCEMESH_ALERT_TEST_SECRET"}}`
	}
	for i, u := range []string{"https://169.254.169.254/latest/meta-data/", "https://10.0.0.1/hook", "https://172.16.5.4/hook",
		"https://192.168.0.10/hook", "https://100.64.0.1/hook", "https://[::1]/hook", "https://[fd00::1]/hook", "https://[fe80::1]/hook",
		"https://127.0.0.1/hook", "https://localhost/hook", "https://[::ffff:10.0.0.1]/hook", "http://127.0.0.1:8080/hook"} {
		pr := problem(t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", route(fmt.Sprintf("r%d", i), u), h...), http.StatusBadRequest, ProblemBadRequest)
		if strings.Contains(pr.Detail, strings.TrimPrefix(u, "https://")) {
			t.Errorf("%s: the detail repeats the URL: %q", u, pr.Detail)
		}
	}
	// Names are checked when the delivery resolves them.
	for _, n := range []string{"internal", "metadata"} {
		decodeStatus[AlertRoute](t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", route(n, "https://"+n+".example/hook"), h...), http.StatusCreated)
		rec := send(t, s, http.MethodPost, "/api/v1/alerts/routes/"+n+"/test", "", h...)
		res := decodeStatus[AlertTestResult](t, rec, http.StatusOK)
		if res.Outcome != alert.OutcomeFailed || res.ErrorClass != alert.ClassDestinationRefused || res.HTTPStatus != 0 {
			t.Fatalf("%s: %+v", n, res)
		}
		for _, leak := range []string{"10.0.0.7", "169.254.169.254", "/hook"} {
			if strings.Contains(rec.Body.String(), leak) {
				t.Errorf("%s: the answer names %q: %s", n, leak, rec.Body.String())
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(lookups, ",") != "internal.example,metadata.example" {
		t.Errorf("lookups %v (each test-send resolves its name once, when it connects)", lookups)
	}
}

func TestFixtureRegisterImmutable(t *testing.T) {
	e := newWriteEnv(t, nil)
	s := e.s
	h := writeSession(t, s, "analyst")
	entry := `{"name":"sim-x","version":"1.2.0","provider":"sim","evidenceType":"chat","sourceHash":"` + strings.Repeat("a", 64) +
		`","expectedHash":"` + strings.Repeat("b", 64) + `"}`
	rec := send(t, s, http.MethodPost, "/api/v1/fixtures", entry, h...)
	if got := decodeStatus[FixtureEntry](t, rec, http.StatusCreated); got.Version != "1.2.0" || rec.Header().Get("Location") != "/api/v1/fixtures/sim-x/1.2.0" {
		t.Fatalf("%+v %v", got, rec.Header())
	}
	// The same content again: 200, unchanged.
	decodeStatus[FixtureEntry](t, send(t, s, http.MethodPost, "/api/v1/fixtures", entry, h...), http.StatusOK)
	// Other content under the same version: 409 immutable; the registry keeps the first.
	changed := strings.Replace(entry, strings.Repeat("a", 64), strings.Repeat("c", 64), 1)
	pr := problem(t, send(t, s, http.MethodPost, "/api/v1/fixtures", changed, h...), http.StatusConflict, ProblemImmutable)
	if !strings.Contains(pr.Detail, "immutable") || !strings.Contains(pr.Detail, "new metadata.version") {
		t.Fatalf("%q", pr.Detail)
	}
	got := decode[FixtureEntry](t, do(t, s, http.MethodGet, "/api/v1/fixtures/sim-x/1.2.0", h[:2]...))
	if got.SourceHash != strings.Repeat("a", 64) {
		t.Fatalf("%+v", got)
	}
	problem(t, do(t, s, http.MethodGet, "/api/v1/fixtures/sim-x/9.9.9", h[:2]...), http.StatusNotFound, ProblemNotFound)
	// A new version is fine.
	decodeStatus[FixtureEntry](t, send(t, s, http.MethodPost, "/api/v1/fixtures", strings.Replace(changed, "1.2.0", "1.3.0", 1), h...), http.StatusCreated)
	problem(t, send(t, s, http.MethodPost, "/api/v1/fixtures", `{"name":"Bad","version":"1","provider":"sim","evidenceType":"chat","sourceHash":"x","expectedHash":"y"}`, h...),
		http.StatusBadRequest, ProblemBadRequest)
	es, err := registry.InStore(e.ts.root).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, x := range es {
		if x.Name == "sim-x" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("%d sim-x entries", n)
	}
	// The audit log names the refusal with equal hashes (nothing changed).
	for _, en := range auditEntries(t, s) {
		if en.Action == "fixture.register" && en.Status == http.StatusConflict {
			if en.Change == nil || en.Change.Target != "fixture:sim-x@1.2.0" || en.Change.Before != en.Change.After {
				t.Fatalf("%+v", en.Change)
			}
			return
		}
	}
	t.Fatal("no audit entry for the immutable refusal")
}

func TestGrantsAPI(t *testing.T) {
	e := newWriteEnv(t, nil)
	s := e.s
	h := writeSession(t, s, "qr")
	list := decode[AuditorGrantList](t, do(t, s, http.MethodGet, "/api/v1/grants", h[:2]...))
	if len(list.Grants) != 1 || list.Grants[0].Name != "existing" || list.Grants[0].Holder != "token" || len(list.Grants[0].TokenFingerprint) != 16 {
		t.Fatalf("%+v", list)
	}
	body := `{"name":"acme-q1","token":true,"runs":["` + e.ts.chat[1] + `"],"expiresInDays":7}`
	created := decodeStatus[AuditorGrantCreated](t, send(t, s, http.MethodPost, "/api/v1/grants", body, h...), http.StatusCreated)
	if !strings.HasPrefix(created.Token, "ema_") || created.Grant.Status != "active" || created.Grant.Expires != fixedNow.Add(7*24*time.Hour).Format(time.RFC3339) {
		t.Fatalf("%+v", created)
	}
	// The token works for its run, and only its run.
	if rec := do(t, s, http.MethodGet, "/api/v1/runs/"+e.ts.chat[1], bearerHdr(created.Token)...); rec.Code != http.StatusOK {
		t.Fatalf("%d", rec.Code)
	}
	problem(t, do(t, s, http.MethodGet, "/api/v1/runs/"+e.ts.chat[2], bearerHdr(created.Token)...), http.StatusForbidden, ProblemForbidden)
	// The list never shows a token.
	rec := do(t, s, http.MethodGet, "/api/v1/grants", h[:2]...)
	if strings.Contains(rec.Body.String(), created.Token) {
		t.Fatal("the list shows the token")
	}
	problem(t, send(t, s, http.MethodPost, "/api/v1/grants", body, h...), http.StatusConflict, ProblemConflict)
	for name, b := range map[string]string{
		"unknown run":   `{"name":"x1","token":true,"runs":["` + noSuchRun + `"]}`,
		"no holder":     `{"name":"x2","runs":["` + e.ts.chat[1] + `"]}`,
		"two holders":   `{"name":"x3","token":true,"subject":"s","runs":["` + e.ts.chat[1] + `"]}`,
		"no run":        `{"name":"x4","token":true,"runs":[]}`,
		"token name":    `{"name":"emt_abc","token":true,"runs":["` + e.ts.chat[1] + `"]}`,
		"too long":      `{"name":"x5","token":true,"runs":["` + e.ts.chat[1] + `"],"expiresInDays":366}`,
		"bad email":     `{"name":"x6","email":"nope","runs":["` + e.ts.chat[1] + `"]}`,
		"negative days": `{"name":"x7","token":true,"runs":["` + e.ts.chat[1] + `"],"expiresInDays":-1}`,
	} {
		if rec := send(t, s, http.MethodPost, "/api/v1/grants", b, h...); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	// An audit-log grant for a person, with no run.
	decodeStatus[AuditorGrantCreated](t, send(t, s, http.MethodPost, "/api/v1/grants", `{"name":"auditor-log","email":"aud@example.com","auditLog":true}`, h...), http.StatusCreated)
	// Revoke: the token stops working at once; a second revoke is 409; an unknown name 404.
	rv := decodeStatus[AuditorGrant](t, send(t, s, http.MethodPost, "/api/v1/grants/acme-q1/revoke", "", h...), http.StatusOK)
	if rv.Status != "revoked" || rv.Revoked == "" {
		t.Fatalf("%+v", rv)
	}
	problem(t, do(t, s, http.MethodGet, "/api/v1/runs/"+e.ts.chat[1], bearerHdr(created.Token)...), http.StatusUnauthorized, ProblemUnauthenticated)
	problem(t, send(t, s, http.MethodPost, "/api/v1/grants/acme-q1/revoke", "", h...), http.StatusConflict, ProblemConflict)
	problem(t, send(t, s, http.MethodPost, "/api/v1/grants/nope/revoke", "", h...), http.StatusNotFound, ProblemNotFound)
	// The audit log: create and revoke with their hashes, and the token nowhere.
	var create, revoke *auditlog.Change
	for _, en := range auditEntries(t, s) {
		if en.Change != nil && en.Change.Target == "grant:acme-q1" && en.Status == http.StatusCreated {
			create = en.Change
		}
		if en.Change != nil && en.Change.Target == "grant:acme-q1" && en.Action == "grant.revoke" && en.Status == http.StatusOK {
			revoke = en.Change
		}
	}
	if create == nil || create.Before != "" || create.After == "" || revoke == nil || revoke.Before != create.After || revoke.After == create.After {
		t.Fatalf("create %+v revoke %+v", create, revoke)
	}
	if strings.Contains(e.logs.String(), created.Token) {
		t.Fatal("the token is in the server log")
	}
}

func TestRolesView(t *testing.T) {
	e := newWriteEnv(t, nil)
	v := decode[RolesView](t, do(t, e.s, http.MethodGet, "/api/v1/admin/roles", writeSession(t, e.s, "owner")[:2]...))
	if len(v.People) != 5 || v.People[0].Subject != "analyst" || len(v.Roles) != 6 || v.Roles[0].Role != "Owner" {
		t.Fatalf("%+v", v)
	}
}

// Every write leaves a "started" entry before it runs and a final entry with its change; no entry,
// response or log line holds a secret the caller sent.
func TestWriteAuditAndSecrets(t *testing.T) {
	e := newWriteEnv(t, nil)
	s := e.s
	h := writeSession(t, s, "owner")
	var bodies []string
	keep := func(rec *httptest.ResponseRecorder) *httptest.ResponseRecorder {
		bodies = append(bodies, rec.Body.String())
		for _, vs := range rec.Header() {
			bodies = append(bodies, strings.Join(vs, " "))
		}
		return rec
	}
	created := decodeStatus[AlertRoute](t, keep(send(t, s, http.MethodPost, "/api/v1/alerts/routes", routeBody, h...)), http.StatusCreated)
	if created.Destination.URLLast4 != "9876" || !strings.HasPrefix(created.Destination.URLFingerprint, "sha256:") {
		t.Fatalf("%+v", created.Destination)
	}
	keep(do(t, s, http.MethodGet, "/api/v1/alerts/routes", h[:2]...))
	keep(do(t, s, http.MethodGet, "/api/v1/alerts/routes/ops", h[:2]...))
	// An invalid edit that repeats the URL with a typo: the detail must not echo it.
	bad := strings.Replace(routeBody, `"medium"`, `"urgent"`, 1)
	keep(send(t, s, http.MethodPut, "/api/v1/alerts/routes/ops", bad, append(h, "If-Match", created.ETag)...))
	upd := decodeStatus[AlertRoute](t, keep(send(t, s, http.MethodPut, "/api/v1/alerts/routes/ops",
		strings.Replace(routeBody, "XyzSecretPart9876", "NewSecretPart1234", 1), append(h, "If-Match", created.ETag)...)), http.StatusOK)
	keep(send(t, s, http.MethodPost, "/api/v1/alerts/routes/ops/test", "", h...))
	keep(send(t, s, http.MethodDelete, "/api/v1/alerts/routes/ops", "", append(h, "If-Match", upd.ETag)...))
	x, _, err := s.orgs[0].audit.Export(context.Background(), e.ts.env.Signer, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	export, err := auditlog.MarshalExport(x)
	if err != nil {
		t.Fatal(err)
	}
	for _, where := range append(bodies, string(export), e.logs.String()) {
		for _, secret := range []string{"T0SECRET", "XyzSecretPart", "NewSecretPart", h[1][len(SessionCookie)+1:], h[3]} {
			if strings.Contains(where, secret) {
				t.Fatalf("%q found in %.300s", secret, where)
			}
		}
	}
	// The entries: each write has a started entry and a final one with its change.
	want := map[string]*auditlog.Change{}
	started := map[string]bool{}
	for _, en := range auditEntries(t, s) {
		if en.Outcome == auditlog.OutcomeStarted {
			started[en.RequestID] = true
			if en.Change != nil {
				t.Fatal("a started entry carries a change")
			}
			continue
		}
		if en.Method != http.MethodGet && !started[en.RequestID] {
			t.Fatalf("%s %s has no started entry", en.Action, en.RequestID)
		}
		if en.Change != nil && en.Outcome == auditlog.OutcomeOK {
			want[en.Action] = en.Change
		}
		if en.Subject != "owner" {
			t.Fatalf("subject %q", en.Subject)
		}
	}
	c, u, d := want["alerts.route-create"], want["alerts.route-update"], want["alerts.route-delete"]
	if c == nil || u == nil || d == nil || c.Target != "alert-route:ops" || c.Before != "" || u.Before != c.After || u.After == u.Before ||
		d.Before != u.After || d.After != "" || etagFromHash(c.After) != created.ETag {
		t.Fatalf("create %+v update %+v delete %+v", c, u, d)
	}
	if tst := want["alerts.route-test"]; tst == nil || tst.Before != tst.After {
		t.Fatalf("test %+v", tst)
	}
}

// Writes are organisation-isolated (ADR-0018): each organisation's routes, grants and fixture
// registry are its own; a write with A's credential never touches B's files, and B never sees A's.
func TestOrgWritesIsolated(t *testing.T) {
	s, a, b := twoOrgs(t, nil)
	ah := writeSession(t, s, "a-owner") // writeSession binds to the first organisation: a
	if s.orgs[0].id != "a" {
		t.Fatal("organisation order")
	}
	bTok := []string{"Authorization", "Bearer " + b.token} // b's token has alerts:admin
	decodeStatus[AlertRoute](t, send(t, s, http.MethodPost, "/api/v1/alerts/routes", routeBody, ah...), http.StatusCreated)
	decodeStatus[AuditorGrantCreated](t, send(t, s, http.MethodPost, "/api/v1/grants", `{"name":"a-new","token":true,"runs":["`+a.ts.chat[1]+`"]}`, ah...), http.StatusCreated)
	fx := `{"name":"only-a","version":"1.0.0","provider":"sim","evidenceType":"chat","sourceHash":"` + strings.Repeat("a", 64) + `","expectedHash":"` + strings.Repeat("b", 64) + `"}`
	decodeStatus[FixtureEntry](t, send(t, s, http.MethodPost, "/api/v1/fixtures", fx, ah...), http.StatusCreated)
	// A grant naming B's run is refused for A (its ledger has no such run).
	problem(t, send(t, s, http.MethodPost, "/api/v1/grants", `{"name":"a-bad","token":true,"runs":["`+b.ts.chat[1]+`"]}`, ah...), http.StatusBadRequest, ProblemBadRequest)
	// B sees none of it, and its files are untouched.
	if l := decode[AlertRouteList](t, do(t, s, http.MethodGet, "/api/v1/alerts/routes", bTok...)); len(l.Routes) != 0 {
		t.Fatalf("b sees %+v", l)
	}
	problem(t, do(t, s, http.MethodGet, "/api/v1/alerts/routes/ops", bTok...), http.StatusNotFound, ProblemNotFound)
	problem(t, send(t, s, http.MethodDelete, "/api/v1/alerts/routes/ops", "", append(bTok, "If-Match", "*")...), http.StatusNotFound, ProblemNotFound)
	if _, err := os.Stat(b.routes); !os.IsNotExist(err) {
		t.Fatal("b's routes file was written")
	}
	problem(t, do(t, s, http.MethodGet, "/api/v1/fixtures/only-a/1.0.0", bTok...), http.StatusNotFound, ProblemNotFound)
	bg, _ := os.ReadFile(b.grants)
	if strings.Contains(string(bg), "a-new") {
		t.Fatal("b's grants file holds a's grant")
	}
	// B's owner, signed in to B, lists only B's grants.
	bh := []string{"Cookie", SessionCookie + "=" + addOrgSession(t, s, "b", b.owner)}
	l := decode[AuditorGrantList](t, do(t, s, http.MethodGet, "/api/v1/grants", bh...))
	for _, g := range l.Grants {
		if strings.HasPrefix(g.Name, "a-") {
			t.Fatalf("b lists %s", g.Name)
		}
	}
	// A's audit log holds A's writes; B's holds none of them.
	for _, o := range s.orgs {
		es, _, _, err := o.audit.List(context.Background(), auditlog.Filter{Action: "grant."}, -1, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, en := range es {
			if en.Org != o.id || (o.id == "b" && en.Change != nil) {
				t.Fatalf("org %s log holds %+v", o.id, en)
			}
		}
	}
}

func grantReq(name, run string) grant.Request {
	return grant.Request{Name: name, Token: true, Runs: []string{run}}
}
