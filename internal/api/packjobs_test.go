package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/packzip"
)

// Server-side pack generation (ADR-0024). The pack key is the test store's own key (valid in its
// key history), the TSA the store's test TSA, the clock a test clock.

// lockedTSA serialises a test TSA (its clock is not safe for concurrent use) and can hold every
// request until released, so a test can catch a job while it signs.
type lockedTSA struct {
	mu    sync.Mutex
	tsa   evidence.Timestamper
	gate  chan struct{} // nil: never hold
	calls chan struct{} // receives one value per request (buffered)
}

func (l *lockedTSA) Name() string { return l.tsa.Name() }

// drain forgets the requests seen so far, so the next receive on calls is a new request.
func (l *lockedTSA) drain() {
	for len(l.calls) > 0 {
		<-l.calls
	}
}
func (l *lockedTSA) Timestamp(ctx context.Context, d []byte) ([]byte, error) {
	select {
	case l.calls <- struct{}{}:
	default:
	}
	if l.gate != nil {
		select {
		case <-l.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.tsa.Timestamp(ctx, d)
}

// jobFixture is a store, a server that generates packs over it, and credentials.
type jobFixture struct {
	ts     *testStore
	srv    *Server
	clk    *testClock
	tsa    *lockedTSA
	gen    []string // Authorization header of a token with pack:generate
	reader []string // a token with read only
	other  []string // a second token with pack:generate
}

func newJobFixture(t *testing.T, edit func(*Options)) *jobFixture {
	t.Helper()
	ts := newTestStore(t)
	return newJobFixtureOn(t, ts, ts.root, edit)
}

func newJobFixtureOn(t *testing.T, ts *testStore, root string, edit func(*Options)) *jobFixture {
	t.Helper()
	file := filepath.Join(t.TempDir(), "tokens.jsonl")
	tok := func(name string, scopes ...string) []string {
		v, err := apitoken.AddScoped(file, name, fixedNow, time.Time{}, scopes)
		if err != nil {
			t.Fatal(err)
		}
		return []string{"Authorization", "Bearer " + v}
	}
	f := &jobFixture{ts: ts, clk: &testClock{t: fixedNow}, tsa: &lockedTSA{tsa: ts.env.TSA, calls: make(chan struct{}, 64)}}
	f.gen, f.reader, f.other = tok("gen", "read", "pack:generate"), tok("reader", "read"), tok("gen2", "pack:generate")
	opts := Options{Now: f.clk.Now, APITokensFile: file, PackSigner: ts.env.Signer, PackTSA: f.tsa, PackTSARootPEM: ts.env.TSA.RootPEM}
	if edit != nil {
		edit(&opts)
	}
	s, err := New(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	f.srv = s
	return f
}

// send sends a request with a body.
func send(t *testing.T, s *Server, method, target, body string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// csrfOf is the CSRF token GET /api/v1/me gives the session whose cookie hdr carries.
func csrfOf(t *testing.T, s *Server, hdr []string) string {
	t.Helper()
	rec := do(t, s, http.MethodGet, "/api/v1/me", hdr...)
	var me MeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil || me.CSRFToken == "" {
		t.Fatalf("no CSRF token from /me: %d %s", rec.Code, rec.Body.String())
	}
	return me.CSRFToken
}

const testPeriodBody = `{"kind":"period-pack","from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z"}`

// createJob posts a job and returns it (202 required).
func createJob(t *testing.T, s *Server, body string, hdr ...string) PackJob {
	t.Helper()
	rec := send(t, s, http.MethodPost, "/api/v1/packs/jobs", body, hdr...)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var j PackJob
	if err := json.Unmarshal(rec.Body.Bytes(), &j); err != nil {
		t.Fatal(err)
	}
	if loc := rec.Header().Get("Location"); loc != "/api/v1/packs/jobs/"+j.JobID || !jobIDRE.MatchString(j.JobID) {
		t.Fatalf("Location %q for job %q", loc, j.JobID)
	}
	return j
}

func getJob(t *testing.T, s *Server, id string, hdr ...string) PackJob {
	t.Helper()
	rec := do(t, s, http.MethodGet, "/api/v1/packs/jobs/"+id, hdr...)
	if rec.Code != http.StatusOK {
		t.Fatalf("get job: %d %s", rec.Code, rec.Body.String())
	}
	var j PackJob
	if err := json.Unmarshal(rec.Body.Bytes(), &j); err != nil {
		t.Fatal(err)
	}
	return j
}

// waitJob polls until the job is in a final state.
func waitJob(t *testing.T, s *Server, id string, hdr ...string) PackJob {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for {
		j := getJob(t, s, id, hdr...)
		switch j.State {
		case JobSucceeded, JobFailed, JobCancelled:
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s still %s (%s)", id, j.State, j.Step)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// verifyZip verifies a downloaded period or run pack as emverify does (packzip + the verifier),
// with the store's key and TSA root supplied independently.
func verifyZip(t *testing.T, ts *testStore, body []byte) (packzip.Kind, bool, string) {
	t.Helper()
	zp, err := packzip.Read(bytes.NewReader(body), int64(len(body)), packzip.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	opts := ts.env.Strict()
	opts.KeyHistory = ts.env.History
	if zp.Kind == packzip.KindPeriod {
		rep := bundle.VerifyFS(zp.FS, opts)
		var b strings.Builder
		for _, c := range rep.Checks {
			if !c.OK {
				b.WriteString(c.ID + " " + c.Detail + "; ")
			}
		}
		return zp.Kind, rep.OK, b.String()
	}
	rep := evidence.VerifyFS(zp.FS, opts)
	return zp.Kind, rep.OK, ""
}

// TestPackJobLifecycle: a period pack and a run pack generated on the server, from 202 to the
// download, verify offline; the record, the progress and the audit entries say what happened.
func TestPackJobLifecycle(t *testing.T) {
	f := newJobFixture(t, nil)
	j := createJob(t, f.srv, testPeriodBody, f.gen...)
	if j.State != JobQueued || j.Kind != JobKindPeriodPack || j.CreatedBy.Subject != "token:gen" || j.StepsTotal != 5 || j.Result != nil {
		t.Fatalf("new job: %+v", j)
	}
	if j.Request.From != "2026-12-01T00:00:00Z" || j.Request.Streams != nil {
		t.Errorf("request %+v", j.Request)
	}
	done := waitJob(t, f.srv, j.JobID, f.gen...)
	if done.State != JobSucceeded || done.Result == nil || done.StepsDone != done.StepsTotal || done.Step != "done" {
		t.Fatalf("job: %+v %+v", done, done.Error)
	}
	res := done.Result
	if res.BundleID == nil || *res.BundleID != bundleIDFor(j.JobID) || res.Filename != *res.BundleID+".zip" ||
		res.SigningKeyID == nil || *res.SigningKeyID != f.ts.env.Signer.KeyID() || res.Runs != 5 || res.RunID != nil {
		t.Errorf("result %+v", res)
	}
	if !strings.HasPrefix(res.Verify.Command, `emverify --key "$EM_PUBLISHER_KEY" --tsa-root "$EM_TSA_ROOT" bundle_`) {
		t.Errorf("verify command %q", res.Verify.Command)
	}
	if done.ExpiresAt == nil || *done.ExpiresAt != "2026-12-09T00:00:00Z" {
		t.Errorf("expiresAt %v", done.ExpiresAt)
	}
	dl := do(t, f.srv, http.MethodGet, res.Download, f.gen...)
	if dl.Code != http.StatusOK || dl.Header().Get("Content-Type") != mediaZip || int64(dl.Body.Len()) != res.Bytes ||
		dl.Header().Get(headerETag) != `"`+res.SHA256+`"` || !strings.Contains(dl.Header().Get("Content-Disposition"), res.Filename) {
		t.Fatalf("download: %d %v", dl.Code, dl.Header())
	}
	kind, ok, why := verifyZip(t, f.ts, dl.Body.Bytes())
	if kind != packzip.KindPeriod || !ok {
		t.Fatalf("generated period pack does not verify: %s", why)
	}
	// The same bytes on every download (the file is stored, not rebuilt), and 304 by ETag.
	if again := do(t, f.srv, http.MethodGet, res.Download, f.gen...); !bytes.Equal(again.Body.Bytes(), dl.Body.Bytes()) {
		t.Error("a second download differs")
	}
	if nm := do(t, f.srv, http.MethodGet, res.Download, append([]string{"If-None-Match", `"` + res.SHA256 + `"`}, f.gen...)...); nm.Code != http.StatusNotModified {
		t.Errorf("If-None-Match: %d", nm.Code)
	}
	// Stored in the store's jobs directory; no work files left.
	dir := filepath.Join(f.ts.root, DirStoreJobs, j.JobID)
	names := []string{}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != res.Filename+","+fileJobRecord {
		t.Errorf("job directory holds %v", names)
	}

	// A run pack export: the same ZIP the synchronous download serves.
	rj := createJob(t, f.srv, `{"kind":"run-pack","runId":"`+f.ts.chat[1]+`"}`, f.gen...)
	rd := waitJob(t, f.srv, rj.JobID, f.gen...)
	if rd.State != JobSucceeded || rd.Result.RunID == nil || *rd.Result.RunID != f.ts.chat[1] || rd.Result.SigningKeyID != nil || rd.StepsTotal != 5 {
		t.Fatalf("run-pack job %+v %+v", rd, rd.Error)
	}
	rdl := do(t, f.srv, http.MethodGet, rd.Result.Download, f.gen...)
	if sync := do(t, f.srv, http.MethodGet, "/api/v1/runs/"+f.ts.chat[1]+"/pack", f.gen...); !bytes.Equal(rdl.Body.Bytes(), sync.Body.Bytes()) {
		t.Error("the run-pack export differs from GET /api/v1/runs/{runId}/pack")
	}
	if kind, ok, _ := verifyZip(t, f.ts, rdl.Body.Bytes()); kind != packzip.KindRun || !ok {
		t.Error("run-pack export does not verify")
	}

	// The audit log names the job on its create, read and download entries.
	var create, download int
	for _, e := range entriesOf(t, f.srv.orgs[0].audit) {
		switch {
		case e.Action == "packs.job-create" && e.Outcome == auditlog.OutcomeOK && e.Resources["jobId"] == j.JobID && e.Status == 202 && e.Subject == "token:gen":
			create++
		case e.Action == "packs.job-create" && e.Outcome == auditlog.OutcomeStarted:
		case e.Action == "packs.job-download" && e.Resources["jobId"] == j.JobID && e.Status == 200:
			download++
		}
	}
	if create != 1 || download != 2 {
		t.Errorf("audit: %d create entries and %d served downloads for the job, want 1 and 2", create, download)
	}
}

// TestPackJobRequests: what a create refuses, before any job exists.
func TestPackJobRequests(t *testing.T) {
	f := newJobFixture(t, nil)
	for name, c := range map[string]struct {
		body   string
		ctype  string
		status int
		typ    string
		detail string
	}{
		"exclude a run":   {`{"kind":"period-pack","from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z","exclude":["` + f.ts.chat[1] + `"]}`, "", 400, ProblemBadRequest, "no parameter that excludes a run"},
		"bad kind":        {`{"kind":"pdf"}`, "", 400, ProblemBadRequest, "kind must be"},
		"fraction":        {`{"kind":"period-pack","from":"2026-12-01T00:00:00.5Z","to":"2026-12-02T00:00:00Z"}`, "", 400, ProblemBadRequest, "whole seconds"},
		"to before from":  {`{"kind":"period-pack","from":"2026-12-02T00:00:00Z","to":"2026-12-01T00:00:00Z"}`, "", 400, ProblemBadRequest, "after from"},
		"unknown stream":  {`{"kind":"period-pack","from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z","streams":["nope"]}`, "", 400, ProblemBadRequest, "nope"},
		"duplicate":       {`{"kind":"period-pack","from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z","streams":["` + CHAT + `","` + CHAT + `"]}`, "", 400, ProblemBadRequest, "distinct"},
		"no runs":         {`{"kind":"period-pack","from":"2026-11-01T00:00:00Z","to":"2026-11-02T00:00:00Z"}`, "", 409, ProblemPackNotVerified, "no runs"},
		"run and period":  {`{"kind":"run-pack","runId":"` + f.ts.chat[1] + `","from":"2026-12-01T00:00:00Z"}`, "", 400, ProblemBadRequest, "runId only"},
		"unknown run":     {`{"kind":"run-pack","runId":"run_0123456789abcdef0123456789abcdef"}`, "", 404, ProblemNotFound, "no run"},
		"bad run":         {`{"kind":"run-pack","runId":"../x"}`, "", 400, ProblemBadRequest, "runId"},
		"not json":        {`kind=period-pack`, "application/x-www-form-urlencoded", 415, ProblemUnsupportedMediaType, "application/json"},
		"two objects":     {testPeriodBody + testPeriodBody, "", 400, ProblemBadRequest, "one JSON object"},
		"too large":       {`{"kind":"period-pack","streams":["` + strings.Repeat("a", maxJobRequestBytes) + `"]}`, "", 413, ProblemBadRequest, "larger than"},
		"key in the body": {`{"kind":"period-pack","from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z","signingKey":"-----BEGIN PRIVATE KEY-----"}`, "", 400, ProblemBadRequest, "unknown field"},
	} {
		hdr := append([]string(nil), f.gen...)
		if c.ctype != "" {
			hdr = append(hdr, "Content-Type", c.ctype)
		}
		rec := send(t, f.srv, http.MethodPost, "/api/v1/packs/jobs", c.body, hdr...)
		p := problem(t, rec, c.status, c.typ)
		if !strings.Contains(p.Detail, c.detail) {
			t.Errorf("%s: detail %q, want it to mention %q", name, p.Detail, c.detail)
		}
	}
	problem(t, send(t, f.srv, http.MethodPost, "/api/v1/packs/jobs?x=1", testPeriodBody, f.gen...), 400, ProblemBadRequest)
	problem(t, do(t, f.srv, http.MethodGet, "/api/v1/packs/jobs/job_x", f.gen...), 400, ProblemBadRequest)
	problem(t, do(t, f.srv, http.MethodGet, "/api/v1/packs/jobs/job_0123456789abcdef01234567", f.gen...), 404, ProblemNotFound)
	if _, err := os.Stat(filepath.Join(f.ts.root, DirStoreJobs)); err == nil {
		ents, _ := os.ReadDir(filepath.Join(f.ts.root, DirStoreJobs))
		for _, e := range ents {
			if e.IsDir() {
				t.Errorf("a refused request left job directory %s", e.Name())
			}
		}
	}
}

// TestPackJobSigning: no key, a key the history does not hold, no TSA: 503 signing-unavailable for
// a period pack; a run-pack export needs no key.
func TestPackJobSigning(t *testing.T) {
	ts := newTestStore(t)
	noKey := newJobFixtureOn(t, ts, ts.root, func(o *Options) { o.PackSigner = nil })
	p := problem(t, send(t, noKey.srv, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, noKey.gen...), 503, ProblemSigningUnavailable)
	if !strings.Contains(p.Detail, "--pack-key") || !strings.Contains(p.Detail, "preview") {
		t.Errorf("detail %q", p.Detail)
	}
	if rj := createJob(t, noKey.srv, `{"kind":"run-pack","runId":"`+ts.chat[0]+`"}`, noKey.gen...); waitJob(t, noKey.srv, rj.JobID, noKey.gen...).State != JobSucceeded {
		t.Error("run-pack export without a pack key failed")
	}
	if rec := do(t, noKey.srv, http.MethodGet, "/api/v1/packs/preview?from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z", noKey.reader...); rec.Code != 200 {
		t.Errorf("preview without a pack key: %d", rec.Code)
	}
	_ = noKey.srv.Close(context.Background())

	stranger := testAuditSigner(t) // a valid Ed25519 key that the key history never added
	other := newJobFixtureOn(t, ts, ts.root, func(o *Options) { o.PackSigner = stranger })
	p = problem(t, send(t, other.srv, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, other.gen...), 503, ProblemSigningUnavailable)
	if !strings.Contains(p.Detail, "not in the key history") {
		t.Errorf("detail %q", p.Detail)
	}
	_ = other.srv.Close(context.Background())

	noTSA := newJobFixtureOn(t, ts, ts.root, func(o *Options) { o.PackTSA = nil })
	p = problem(t, send(t, noTSA.srv, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, noTSA.gen...), 503, ProblemSigningUnavailable)
	if !strings.Contains(p.Detail, "time-stamping") {
		t.Errorf("detail %q", p.Detail)
	}
	_ = noTSA.srv.Close(context.Background())

	noHistory := copyStore(t, ts.root)
	if err := os.Remove(filepath.Join(noHistory, DirStoreKeys, FileStoreHistory)); err != nil {
		t.Fatal(err)
	}
	nh := newJobFixtureOn(t, ts, noHistory, nil)
	problem(t, send(t, nh.srv, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, nh.gen...), 503, ProblemSigningUnavailable)
}

// TestPackJobPermissions: pack:generate on every job route; sessions need an Origin; a server
// without authentication generates nothing; a failing audit log refuses the create (fail closed).
func TestPackJobPermissions(t *testing.T) {
	f := newJobFixture(t, nil)
	j := createJob(t, f.srv, testPeriodBody, f.gen...)
	waitJob(t, f.srv, j.JobID, f.gen...)
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/packs/jobs", testPeriodBody},
		{http.MethodGet, "/api/v1/packs/jobs/" + j.JobID, ""},
		{http.MethodGet, "/api/v1/packs/jobs/" + j.JobID + "/download", ""},
		{http.MethodDelete, "/api/v1/packs/jobs/" + j.JobID, ""},
	} {
		rec := send(t, f.srv, c.method, c.path, c.body, f.reader...)
		problem(t, rec, 403, ProblemForbidden)
		if got := rec.Header().Get("WWW-Authenticate"); got != `Bearer error="insufficient_scope", scope="pack:generate"` {
			t.Errorf("%s %s: WWW-Authenticate %q", c.method, c.path, got)
		}
		problem(t, send(t, f.srv, c.method, c.path, c.body), 401, ProblemUnauthenticated)
	}
	// A token with pack:generate but not read still generates (permissions are not hierarchical).
	if j2 := createJob(t, f.srv, `{"kind":"run-pack","runId":"`+f.ts.chat[0]+`"}`, f.other...); j2.CreatedBy.Subject != "token:gen2" {
		t.Errorf("created by %+v", j2.CreatedBy)
	}

	// No authentication (loopback): read only, so no job.
	open := newServer(t, f.ts.root, Options{PackSigner: f.ts.env.Signer, PackTSA: f.tsa})
	t.Cleanup(func() { _ = open.Close(context.Background()) })
	problem(t, send(t, open, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody), 403, ProblemForbidden)

	// Sessions: a Quality Reviewer generates with the session's CSRF token and an Origin naming the
	// server (ADR-0023 §1), not without either or with another Origin; a Viewer cannot.
	store := copyStore(t, f.ts.root)
	withRoles, _, _ := oidcServer(t, store, func(o *Options) {
		o.RolesFile = writeRoles(t, `{"version":1,"people":[{"subject":"qr","role":"Quality Reviewer"},{"subject":"v","role":"Viewer"}]}`)
		o.PackSigner, o.PackTSA = f.ts.env.Signer, f.tsa
	})
	t.Cleanup(func() { _ = withRoles.Close(context.Background()) })
	qr := []string{"Cookie", SessionCookie + "=" + addSession(t, withRoles, "qr", "", "")}
	qrCSRF := []string{headerCSRF, csrfOf(t, withRoles, qr)}
	viewer := []string{"Cookie", SessionCookie + "=" + addSession(t, withRoles, "v", "", "")}
	viewer = append(viewer, headerCSRF, csrfOf(t, withRoles, viewer))
	problem(t, send(t, withRoles, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, append(qrCSRF, qr...)...), 403, ProblemCSRF)
	problem(t, send(t, withRoles, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, append([]string{"Origin", "https://evil.example"}, append(qrCSRF, qr...)...)...), 403, ProblemCSRF)
	problem(t, send(t, withRoles, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, append([]string{"Origin", "https://em.example"}, qr...)...), 403, ProblemCSRF)
	problem(t, send(t, withRoles, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, append([]string{"Origin", "https://em.example"}, viewer...)...), 403, ProblemForbidden)
	sj := createJob(t, withRoles, testPeriodBody, append([]string{"Origin", "https://em.example"}, append(qrCSRF, qr...)...)...)
	if sj.CreatedBy != (PackJobActor{AuthMethod: "session", Subject: "qr"}) {
		t.Errorf("created by %+v", sj.CreatedBy)
	}
	waitJob(t, withRoles, sj.JobID, qr...)
	// A cancel is a write too: the CSRF token and the Origin are needed.
	problem(t, send(t, withRoles, http.MethodDelete, "/api/v1/packs/jobs/"+sj.JobID, "", append(qrCSRF, qr...)...), 403, ProblemCSRF)
	problem(t, send(t, withRoles, http.MethodDelete, "/api/v1/packs/jobs/"+sj.JobID, "", append([]string{"Origin", "https://em.example"}, qr...)...), 403, ProblemCSRF)

	// Fail closed: the audit log cannot record the create, so nothing is created.
	ff := newJobFixture(t, func(o *Options) { o.AuditLog = auditlog.New(failingStore{org: "default"}) })
	problem(t, send(t, ff.srv, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, ff.gen...), 503, ProblemAuditUnavailable)
	if _, err := os.Stat(filepath.Join(ff.ts.root, DirStoreJobs)); err == nil {
		t.Error("a create refused by the audit log created the jobs directory")
	}
}

// TestPackJobIdempotency: the same key and request give the same job; the same key with another
// request is 422; keys are per caller; malformed keys are 400 (draft-ietf-httpapi-idempotency-key-header-09).
func TestPackJobIdempotency(t *testing.T) {
	f := newJobFixture(t, nil)
	key := []string{HeaderIdempotencyKey, `"order-1"`}
	a := createJob(t, f.srv, testPeriodBody, append(key, f.gen...)...)
	// The same request in another spelling (an offset instead of Z) is the same request.
	same := `{"kind":"period-pack","from":"2026-12-01T01:00:00+01:00","to":"2026-12-02T00:00:00Z"}`
	b := createJob(t, f.srv, same, append(key, f.gen...)...)
	if a.JobID != b.JobID {
		t.Fatalf("replay made a second job: %s %s", a.JobID, b.JobID)
	}
	waitJob(t, f.srv, a.JobID, f.gen...)
	if c := createJob(t, f.srv, same, append(key, f.gen...)...); c.JobID != a.JobID || c.State != JobSucceeded {
		t.Errorf("replay after the job finished: %s %s", c.JobID, c.State)
	}
	p := problem(t, send(t, f.srv, http.MethodPost, "/api/v1/packs/jobs", `{"kind":"run-pack","runId":"`+f.ts.chat[0]+`"}`, append(key, f.gen...)...),
		http.StatusUnprocessableEntity, ProblemIdempotencyKeyReused)
	if !strings.Contains(p.Detail, "different request") {
		t.Errorf("detail %q", p.Detail)
	}
	if d := createJob(t, f.srv, testPeriodBody, append(key, f.other...)...); d.JobID == a.JobID {
		t.Error("another caller's identical key returned the first caller's job")
	}
	if e := createJob(t, f.srv, testPeriodBody, f.gen...); e.JobID == a.JobID {
		t.Error("a create without a key returned an earlier job")
	}
	for _, bad := range []string{`order-1`, `""`, `"a"b"`, `"` + strings.Repeat("x", 256) + `"`, `"é"`, `"a\x"`, `"a\"b"; x=1`} {
		problem(t, send(t, f.srv, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, append([]string{HeaderIdempotencyKey, bad}, f.gen...)...), 400, ProblemBadRequest)
	}
	// Escapes are part of the key: "a\"b" is the key a"b.
	if k, p := idempotencyKey(httptest.NewRequest(http.MethodPost, "/", nil)); k != "" || p != nil {
		t.Error("no header")
	}
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.Header.Set(HeaderIdempotencyKey, ` "a\"b\\c" `)
	if k, p := idempotencyKey(r); k != `a"b\c` || p != nil {
		t.Errorf("key %q %v", k, p)
	}
	// The key is stored hashed, never as sent.
	raw, err := os.ReadFile(filepath.Join(f.ts.root, DirStoreJobs, a.JobID, fileJobRecord))
	if err != nil || bytes.Contains(raw, []byte("order-1")) {
		t.Errorf("job record holds the idempotency key (%v)", err)
	}
}

// TestPackJobIfMatch: If-Match with the preview's ETag generates; another tag is 412.
func TestPackJobIfMatch(t *testing.T) {
	f := newJobFixture(t, nil)
	preview := "/api/v1/packs/preview?from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z"
	tag := do(t, f.srv, http.MethodGet, preview, f.gen...).Header().Get(headerETag)
	if tag == "" {
		t.Fatal("no preview ETag")
	}
	createJob(t, f.srv, testPeriodBody, append([]string{"If-Match", tag}, f.gen...)...)
	createJob(t, f.srv, testPeriodBody, append([]string{"If-Match", "*"}, f.gen...)...)
	problem(t, send(t, f.srv, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, append([]string{"If-Match", `"` + strings.Repeat("0", 64) + `"`}, f.gen...)...),
		http.StatusPreconditionFailed, ProblemPreconditionFailed)
	problem(t, send(t, f.srv, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, append([]string{"If-Match", "W/" + tag}, f.gen...)...),
		http.StatusPreconditionFailed, ProblemPreconditionFailed)
	// The tag of a preview of other streams does not match.
	other := do(t, f.srv, http.MethodGet, preview+"&streams="+strings.ReplaceAll(CHAT, "/", "%2F"), f.gen...).Header().Get(headerETag)
	problem(t, send(t, f.srv, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, append([]string{"If-Match", other}, f.gen...)...),
		http.StatusPreconditionFailed, ProblemPreconditionFailed)
	problem(t, send(t, f.srv, http.MethodPost, "/api/v1/packs/jobs", `{"kind":"run-pack","runId":"`+f.ts.chat[0]+`"}`, append([]string{"If-Match", tag}, f.gen...)...),
		400, ProblemBadRequest)
}

// TestPackJobCancel: a job held while it signs is cancelled; it stays cancelled and leaves no
// result; a finished job cannot be cancelled.
func TestPackJobCancel(t *testing.T) {
	f := newJobFixture(t, nil)
	f.tsa.gate = make(chan struct{})
	j := createJob(t, f.srv, testPeriodBody, f.gen...)
	<-f.tsa.calls // the job is signing (building step)
	if got := getJob(t, f.srv, j.JobID, f.gen...); got.State != JobRunning || got.Step != "building" || got.StartedAt == nil {
		t.Fatalf("job while signing: %+v", got)
	}
	problem(t, do(t, f.srv, http.MethodGet, "/api/v1/packs/jobs/"+j.JobID+"/download", f.gen...), 409, ProblemJobNotFinished)
	rec := send(t, f.srv, http.MethodDelete, "/api/v1/packs/jobs/"+j.JobID, "", f.gen...)
	var c PackJob
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &c) != nil || c.State != JobCancelled || c.FinishedAt == nil {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body.String())
	}
	close(f.tsa.gate)
	f.srv.runner.wg.Wait()
	final := getJob(t, f.srv, j.JobID, f.gen...)
	if final.State != JobCancelled || final.Result != nil {
		t.Fatalf("after the worker stopped: %+v", final)
	}
	ents, _ := os.ReadDir(filepath.Join(f.ts.root, DirStoreJobs, j.JobID))
	if len(ents) != 1 || ents[0].Name() != fileJobRecord {
		t.Errorf("a cancelled job left files: %v", ents)
	}
	if again := send(t, f.srv, http.MethodDelete, "/api/v1/packs/jobs/"+j.JobID, "", f.gen...); again.Code != 200 {
		t.Errorf("cancelling again: %d", again.Code)
	}
	problem(t, do(t, f.srv, http.MethodGet, "/api/v1/packs/jobs/"+j.JobID+"/download", f.gen...), 409, ProblemJobNotFinished)
	f.tsa.gate = nil
	ok := createJob(t, f.srv, testPeriodBody, f.gen...)
	waitJob(t, f.srv, ok.JobID, f.gen...)
	problem(t, send(t, f.srv, http.MethodDelete, "/api/v1/packs/jobs/"+ok.JobID, "", f.gen...), 409, ProblemJobFinished)

	// A queued job (every worker busy) is cancelled before it starts.
	f.tsa.drain()
	f.tsa.gate = make(chan struct{})
	busy := createJob(t, f.srv, testPeriodBody, f.gen...)
	busy2 := createJob(t, f.srv, testPeriodBody, f.gen...)
	<-f.tsa.calls
	<-f.tsa.calls // both workers signing
	queued := createJob(t, f.srv, `{"kind":"run-pack","runId":"`+f.ts.chat[0]+`"}`, f.gen...)
	if got := getJob(t, f.srv, queued.JobID, f.gen...); got.State != JobQueued {
		t.Fatalf("third job with two workers busy: %s", got.State)
	}
	if rec := send(t, f.srv, http.MethodDelete, "/api/v1/packs/jobs/"+queued.JobID, "", f.gen...); rec.Code != 200 {
		t.Fatalf("cancel queued: %d", rec.Code)
	}
	close(f.tsa.gate)
	for _, id := range []string{busy.JobID, busy2.JobID} {
		if waitJob(t, f.srv, id, f.gen...).State != JobSucceeded {
			t.Errorf("job %s did not succeed", id)
		}
	}
	f.srv.runner.wg.Wait()
	if getJob(t, f.srv, queued.JobID, f.gen...).State != JobCancelled {
		t.Error("the queued job ran after it was cancelled")
	}
}

// TestPackJobLimits: the size cap fails a job; the number of active jobs per organisation is
// bounded (429); finished jobs expire.
func TestPackJobLimits(t *testing.T) {
	small := newJobFixture(t, func(o *Options) { o.PackJobs.MaxBytes = 64 << 10 })
	for _, body := range []string{testPeriodBody, `{"kind":"run-pack","runId":"` + small.ts.chat[1] + `"}`} {
		j := waitJob(t, small.srv, createJob(t, small.srv, body, small.gen...).JobID, small.gen...)
		if j.State != JobFailed || j.Error == nil || j.Error.Type != ProblemPackTooLarge || j.Result != nil {
			t.Fatalf("%s over the size cap: %+v %+v", body, j, j.Error)
		}
		problem(t, do(t, small.srv, http.MethodGet, "/api/v1/packs/jobs/"+j.JobID+"/download", small.gen...), 409, ProblemJobNotFinished)
	}

	f := newJobFixture(t, func(o *Options) { o.PackJobs = PackJobLimits{Workers: 1, MaxActive: 2, Retention: time.Hour} })
	f.tsa.gate = make(chan struct{})
	a := createJob(t, f.srv, testPeriodBody, f.gen...)
	createJob(t, f.srv, testPeriodBody, f.gen...)
	rec := send(t, f.srv, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, f.gen...)
	problem(t, rec, http.StatusTooManyRequests, ProblemTooManyJobs)
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 without Retry-After")
	}
	close(f.tsa.gate)
	f.srv.runner.wg.Wait()
	if getJob(t, f.srv, a.JobID, f.gen...).State != JobSucceeded {
		t.Fatal("job a did not succeed")
	}
	// Retention: an hour after it finished the job is gone (404), and the next create deletes it.
	f.clk.Add(time.Hour)
	problem(t, do(t, f.srv, http.MethodGet, "/api/v1/packs/jobs/"+a.JobID, f.gen...), 404, ProblemNotFound)
	createJob(t, f.srv, `{"kind":"run-pack","runId":"`+f.ts.chat[0]+`"}`, f.gen...)
	if _, err := os.Stat(filepath.Join(f.ts.root, DirStoreJobs, a.JobID)); err == nil {
		t.Error("an expired job was not deleted")
	}
}

// TestPackJobRestart: a job left running by a stopped process is marked failed when the next
// process starts, and its unfinished files are removed; Close interrupts a running job the same
// way; a second server over the same store does not take the jobs over.
func TestPackJobRestart(t *testing.T) {
	f := newJobFixture(t, nil)
	f.tsa.gate = make(chan struct{})
	j := createJob(t, f.srv, testPeriodBody, f.gen...)
	<-f.tsa.calls
	// A second process over the same store: it shows the job but does not run or cancel it.
	second := newServer(t, f.ts.root, Options{Now: f.clk.Now, APITokensFile: f.srv.orgs[0].creds.tokens.Path()})
	if got := getJob(t, second, j.JobID, f.gen...); got.State != JobRunning {
		t.Errorf("second server sees %s", got.State)
	}
	problem(t, send(t, second, http.MethodDelete, "/api/v1/packs/jobs/"+j.JobID, "", f.gen...), 503, ProblemJobsUnavailable)
	problem(t, send(t, second, http.MethodPost, "/api/v1/packs/jobs", `{"kind":"run-pack","runId":"`+f.ts.chat[0]+`"}`, f.gen...), 503, ProblemJobsUnavailable)
	// Stop the first server while the job signs: it is recorded as interrupted.
	if err := f.srv.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := getJob(t, second, j.JobID, f.gen...)
	if got.State != JobFailed || got.Error == nil || got.Error.Type != ProblemJobInterrupted {
		t.Fatalf("after Close: %+v %+v", got, got.Error)
	}
	if _, err := os.Stat(filepath.Join(f.ts.root, DirStoreJobs, j.JobID, dirJobWork)); err == nil {
		t.Error("Close left the work directory")
	}

	// A crash: a record left "running" with partial files, as a killed process leaves it.
	crashed := "job_" + strings.Repeat("ab", 12)
	dir := filepath.Join(f.ts.root, DirStoreJobs, crashed)
	if err := os.MkdirAll(filepath.Join(dir, dirJobWork, "pack"), 0o700); err != nil {
		t.Fatal(err)
	}
	rec := &jobRecord{Schema: SchemaPackJob, Job: PackJob{JobID: crashed, Kind: JobKindPeriodPack, State: JobRunning, Step: "building",
		StepsDone: 2, CreatedAt: "2026-12-01T23:00:00Z", CreatedBy: PackJobActor{AuthMethod: "token", Subject: "token:gen"},
		Request: PackJobRequest{Kind: JobKindPeriodPack, From: "2026-12-01T00:00:00Z", To: "2026-12-02T00:00:00Z"}}, Extra: jobRecordExtra{RequestSHA256: "x"}}
	b, _ := json.Marshal(rec)
	for name, data := range map[string][]byte{fileJobRecord: b, fileResultTmp: []byte("partial")} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_ = second.Close(context.Background()) // never owned the directory; nothing to release
	restarted := newJobFixtureOn(t, f.ts, f.ts.root, nil)
	got = getJob(t, restarted.srv, crashed, restarted.gen...)
	if got.State != JobFailed || got.Error == nil || got.Error.Type != ProblemJobInterrupted || got.FinishedAt == nil {
		t.Fatalf("crashed job after restart: %+v", got)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != fileJobRecord {
		t.Errorf("restart left %v", ents)
	}
	// And the restarted server generates.
	if waitJob(t, restarted.srv, createJob(t, restarted.srv, testPeriodBody, restarted.gen...).JobID, restarted.gen...).State != JobSucceeded {
		t.Error("the restarted server cannot generate")
	}
}

// TestPackJobReaderStartsFirst: an emserver without a pack key over the same store, started
// before the signing server, does not take the jobs directory, so the signing server still
// generates (ADR-0024 "One job runner per store").
func TestPackJobReaderStartsFirst(t *testing.T) {
	f := newJobFixture(t, nil)
	if waitJob(t, f.srv, createJob(t, f.srv, testPeriodBody, f.gen...).JobID, f.gen...).State != JobSucceeded {
		t.Fatal("first job")
	}
	if err := f.srv.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	reader := newServer(t, f.ts.root, Options{Now: f.clk.Now, APITokensFile: f.srv.orgs[0].creds.tokens.Path()})
	if reader.orgs[0].jobs.lock != nil {
		t.Fatal("a server without a pack key took the jobs directory at start")
	}
	signer := newJobFixtureOn(t, f.ts, f.ts.root, nil)
	if waitJob(t, signer.srv, createJob(t, signer.srv, testPeriodBody, signer.gen...).JobID, signer.gen...).State != JobSucceeded {
		t.Error("the signing server cannot generate after a reader started first")
	}
}

// TestPackJobDeterminism: building the same job twice (same job ID, creation time, store and key)
// gives a byte-identical archive except for the RFC 3161 token over the index, which carries the
// TSA's time, serial number and signature (ADR-0024 "Determinism").
func TestPackJobDeterminism(t *testing.T) {
	f := newJobFixture(t, nil)
	o := f.srv.orgs[0]
	if _, err := o.ownJobs(true); err != nil {
		t.Fatal(err)
	}
	jobID := "job_" + strings.Repeat("0c", 12)
	if err := os.MkdirAll(filepath.Join(o.jobs.dir, jobID), 0o700); err != nil {
		t.Fatal(err)
	}
	req := PackJobRequest{Kind: JobKindPeriodPack, From: "2026-12-01T00:00:00Z", To: "2026-12-02T00:00:00Z"}
	build := func() map[string][]byte {
		res, err := o.buildPeriodPack(context.Background(), jobID, req, fixedNow, func(string) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(filepath.Join(o.jobs.dir, jobID, fileResultTmp))
		if err != nil {
			t.Fatal(err)
		}
		if *res.BundleID != bundleIDFor(jobID) {
			t.Errorf("bundle ID %s", *res.BundleID)
		}
		zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]byte{}
		for _, zf := range zr.File {
			rc, err := zf.Open()
			if err != nil {
				t.Fatal(err)
			}
			out[zf.Name], _ = io.ReadAll(rc)
			_ = rc.Close()
		}
		return out
	}
	a, b := build(), build()
	if len(a) != len(b) {
		t.Fatalf("%d and %d files", len(a), len(b))
	}
	prefix := bundleIDFor(jobID) + "/"
	differ := []string{}
	for name, data := range a {
		if !bytes.Equal(data, b[name]) {
			differ = append(differ, strings.TrimPrefix(name, prefix))
		}
	}
	if strings.Join(differ, ",") != bundle.FileIndexTS {
		t.Errorf("files that differ between two builds of one job: %v, want only %s", differ, bundle.FileIndexTS)
	}
	if !bytes.Contains(a[prefix+bundle.FileIndex], []byte(`"createdAt":"2026-12-02T00:00:00Z"`)) {
		t.Error("the index's createdAt is not the job's creation time")
	}
}

// TestOrgPackJobIsolation: a job of organisation B is invisible to A (404 on every job route),
// and its files are in B's store only.
func TestOrgPackJobIsolation(t *testing.T) {
	var tsa *lockedTSA
	s, a, b := twoOrgs(t, func(o *Options) {
		// Each organisation's store has its own key and history; the shared pack key is B's, so
		// only B can generate period packs (A's history does not hold the key).
		o.PackJobs = PackJobLimits{Workers: 1}
	})
	_ = tsa
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	origin := []string{"Origin", "https://em.example"}
	aOwner := append([]string{"Cookie", SessionCookie + "=" + addOrgSession(t, s, "a", a.owner)}, origin...)
	aOwner = append(aOwner, headerCSRF, csrfOf(t, s, aOwner))
	bOwner := append([]string{"Cookie", SessionCookie + "=" + addOrgSession(t, s, "b", b.owner)}, origin...)
	bOwner = append(bOwner, headerCSRF, csrfOf(t, s, bOwner))
	j := createJob(t, s, `{"kind":"run-pack","runId":"`+b.ts.chat[1]+`"}`, bOwner...)
	if waitJob(t, s, j.JobID, bOwner...).State != JobSucceeded {
		t.Fatal("B's job did not succeed")
	}
	for _, c := range []struct{ method, path string }{{http.MethodGet, "/api/v1/packs/jobs/" + j.JobID},
		{http.MethodGet, "/api/v1/packs/jobs/" + j.JobID + "/download"}, {http.MethodDelete, "/api/v1/packs/jobs/" + j.JobID}} {
		problem(t, send(t, s, c.method, c.path, "", aOwner...), 404, ProblemNotFound)
	}
	// B's run, named by A: not found in A's ledger.
	problem(t, send(t, s, http.MethodPost, "/api/v1/packs/jobs", `{"kind":"run-pack","runId":"`+b.ts.chat[1]+`"}`, aOwner...), 404, ProblemNotFound)
	if _, err := os.Stat(filepath.Join(b.root, DirStoreJobs, j.JobID, fileJobRecord)); err != nil {
		t.Errorf("B's job is not in B's store: %v", err)
	}
	if _, err := os.Stat(filepath.Join(a.root, DirStoreJobs, j.JobID)); err == nil {
		t.Error("B's job is in A's store")
	}
	// No pack key: period packs are refused in both organisations; the problem names no other org.
	p := problem(t, send(t, s, http.MethodPost, "/api/v1/packs/jobs", testPeriodBody, aOwner...), 503, ProblemSigningUnavailable)
	if strings.Contains(p.Detail, b.root) || strings.Contains(p.Detail, "b") && strings.Contains(p.Detail, b.ts.chat[0]) {
		t.Errorf("detail names organisation B: %q", p.Detail)
	}
	// The audit entries are in each organisation's own log.
	for _, e := range entriesOf(t, s.byID["a"].audit) {
		if e.Resources["jobId"] == j.JobID && e.Status == 200 {
			t.Errorf("A's log holds a served request for B's job: %+v", e)
		}
	}
	found := false
	for _, e := range entriesOf(t, s.byID["b"].audit) {
		found = found || (e.Action == "packs.job-create" && e.Resources["jobId"] == j.JobID && e.Status == 202)
	}
	if !found {
		t.Error("B's log has no create entry for B's job")
	}
}
