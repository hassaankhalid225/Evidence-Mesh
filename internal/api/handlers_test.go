package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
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

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/version"
)

func TestHealthAndSecurityHeaders(t *testing.T) {
	s := newServer(t, t.TempDir(), Options{})
	rec := get(t, s, "/api/v1/health")
	h := decode[HealthResponse](t, rec)
	if h.Status != "ok" || h.Version != version.Version || h.API != "v1" {
		t.Fatalf("health %+v", h)
	}
	want := map[string]string{
		"Content-Security-Policy":      cspJSON,
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "no-referrer",
		"Cache-Control":                "no-store",
		"Cross-Origin-Resource-Policy": "same-origin",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	// No CORS by default, even when a browser sends an Origin.
	rec = do(t, s, http.MethodGet, "/api/v1/health", "Origin", "https://evil.example")
	for k := range rec.Header() {
		if strings.HasPrefix(strings.ToLower(k), "access-control-") {
			t.Errorf("unexpected CORS header %s", k)
		}
	}
	// HEAD is answered like GET, without a body.
	if rec := do(t, s, http.MethodHead, "/api/v1/health"); rec.Code != http.StatusOK {
		t.Fatalf("HEAD status %d", rec.Code)
	}
	// Security headers are on errors too.
	rec = get(t, s, "/nope")
	problem(t, rec, http.StatusNotFound, ProblemNotFound)
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Content-Security-Policy") != cspJSON {
		t.Fatal("security headers missing on a problem response")
	}
}

func TestOpenAPIServed(t *testing.T) {
	s := newServer(t, t.TempDir(), Options{})
	rec := get(t, s, "/api/v1/openapi.yaml")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != mediaYAML || !bytes.Equal(rec.Body.Bytes(), OpenAPI()) {
		t.Fatalf("status %d type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if !bytes.HasPrefix(OpenAPI(), []byte("openapi: 3.1.0")) {
		t.Fatal("not an OpenAPI 3.1 document")
	}
}

func TestStreamsRunsAndDrift(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})

	st := decode[StreamsResponse](t, get(t, s, "/api/v1/streams"))
	if !st.Ledger.Verified || st.Ledger.Entries != 5 || len(st.Ledger.HeadHash) != 64 || len(st.Ledger.SHA256) != 64 {
		t.Fatalf("ledger state %+v", st.Ledger)
	}
	if len(st.Streams) != 2 || !strings.Contains(st.Streams[0].Stream, "sim-chat-core") || !strings.Contains(st.Streams[1].Stream, "sim-mail-core") {
		t.Fatalf("streams %+v", st.Streams)
	}
	chat := st.Streams[0]
	if chat.Runs != 4 || chat.Pass+chat.Warn+chat.Fail+chat.Inconclusive != 4 || chat.Fail+chat.Warn != 2 {
		t.Fatalf("chat summary %+v", chat)
	}
	if chat.LastRun == nil || chat.LastRun.RunID != ts.chat[3] || chat.FirstRunAt == nil || chat.OpenIssues != 0 {
		t.Fatalf("chat last run %+v first %v open %d", chat.LastRun, chat.FirstRunAt, chat.OpenIssues)
	}

	runs := decode[RunsResponse](t, get(t, s, "/api/v1/runs"))
	want := []string{ts.mail, ts.chat[3], ts.chat[2], ts.chat[1], ts.chat[0]}
	if len(runs.Runs) != len(want) || runs.NextCursor != nil {
		t.Fatalf("runs %+v", runs)
	}
	// lastPass is the newest PASS run of the stream, whatever the latest run's verdict.
	for _, ss := range st.Streams {
		var wantPass *LastRun
		for _, r := range runs.Runs { // newest first
			if r.Stream == ss.Stream && r.Verdict == "PASS" {
				wantPass = &LastRun{RunID: r.RunID, At: r.At, Verdict: r.Verdict}
				break
			}
		}
		if (wantPass == nil) != (ss.LastPass == nil) || (wantPass != nil && *wantPass != *ss.LastPass) {
			t.Errorf("%s: lastPass %+v, want %+v", ss.Stream, ss.LastPass, wantPass)
		}
	}
	if chat.LastPass == nil {
		t.Error("the chat stream has PASS runs but no lastPass")
	}
	for i, r := range runs.Runs {
		if r.RunID != want[i] {
			t.Fatalf("run %d = %s, want %s (newest first)", i, r.RunID, want[i])
		}
	}

	// Filters.
	chatStream := chat.Stream
	got := decode[RunsResponse](t, get(t, s, "/api/v1/runs?stream="+url.QueryEscape(chatStream)))
	if len(got.Runs) != 4 {
		t.Fatalf("stream filter: %d runs", len(got.Runs))
	}
	failing := runs.Runs[2].Verdict // a drifted chat run
	got = decode[RunsResponse](t, get(t, s, "/api/v1/runs?verdict="+failing))
	if len(got.Runs) != 2 || got.Runs[0].RunID != ts.chat[2] || got.Runs[1].RunID != ts.chat[1] {
		t.Fatalf("verdict filter %s: %+v", failing, got.Runs)
	}
	from := url.QueryEscape(bundletest.T0.Add(90 * time.Minute).Format(time.RFC3339))
	to := url.QueryEscape(bundletest.T0.Add(3*time.Hour + 30*time.Minute).Format(time.RFC3339))
	got = decode[RunsResponse](t, get(t, s, "/api/v1/runs?from="+from+"&to="+to))
	if len(got.Runs) != 2 || got.Runs[0].RunID != ts.chat[3] || got.Runs[1].RunID != ts.chat[2] {
		t.Fatalf("time filter: %+v", got.Runs)
	}

	ev := decode[DriftEventsResponse](t, get(t, s, "/api/v1/drift/events"))
	if len(ev.Events) == 0 {
		t.Fatal("no drift events")
	}
	seen := map[string]bool{}
	for i, e := range ev.Events {
		seen[e.To] = true
		if i > 0 && e.Seq < ev.Events[i-1].Seq {
			t.Fatal("events not in ledger order")
		}
		if e.ConfigChanged == nil {
			t.Fatal("configChanged must be an array, not null")
		}
	}
	for _, st := range []string{"suspected", "confirmed", "resolved"} {
		if !seen[st] {
			t.Errorf("no %s event in %+v", st, ev.Events)
		}
	}
	none := decode[DriftEventsResponse](t, get(t, s, "/api/v1/drift/events?stream=no-such-stream"))
	if len(none.Events) != 0 {
		t.Fatal("stream filter ignored")
	}

	open := decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues?status=open"))
	if len(open.Issues) != 0 {
		t.Fatalf("open issues after the drift resolved: %+v", open.Issues)
	}
	all := decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues?status=all"))
	resolved := decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues?status=resolved&stream="+url.QueryEscape(chatStream)))
	if len(all.Issues) == 0 || len(all.Issues) != len(resolved.Issues) {
		t.Fatalf("all %d resolved %d", len(all.Issues), len(resolved.Issues))
	}
	for _, i := range all.Issues {
		if i.Status != "resolved" || i.ConfirmedIn != ts.chat[2] || i.FirstSeen != ts.chat[1] {
			t.Fatalf("issue %+v", i)
		}
	}
}

func TestOpenIssuesCounted(t *testing.T) {
	ts := newTestStore(t)
	// Drop the last chat run (the one that resolved the drift) from a copy of the ledger.
	root := copyStore(t, ts.root)
	lp := filepath.Join(root, "ledger.jsonl")
	b, err := os.ReadFile(lp)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(b), "\n")
	if err := os.WriteFile(lp, []byte(strings.Join(lines[:3], "")), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newServer(t, root, Options{})
	st := decode[StreamsResponse](t, get(t, s, "/api/v1/streams"))
	if len(st.Streams) != 1 || st.Streams[0].OpenIssues == 0 {
		t.Fatalf("streams %+v", st.Streams)
	}
	open := decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues"))
	confirmed := decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues?status=confirmed"))
	if len(open.Issues) != st.Streams[0].OpenIssues || len(confirmed.Issues) != len(open.Issues) {
		t.Fatalf("open %d confirmed %d count %d", len(open.Issues), len(confirmed.Issues), st.Streams[0].OpenIssues)
	}
	if flaky := decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues?status=flaky")); len(flaky.Issues) != 0 {
		t.Fatal("no issue is flaky")
	}
}

func TestRunsPaginationStable(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	all := decode[RunsResponse](t, get(t, s, "/api/v1/runs")).Runs

	walk := func() ([]RunSummary, []string) {
		var out []RunSummary
		var cursors []string
		next := ""
		for page := 0; page < 10; page++ {
			target := "/api/v1/runs?limit=2"
			if next != "" {
				target += "&cursor=" + url.QueryEscape(next)
			}
			r := decode[RunsResponse](t, get(t, s, target))
			out = append(out, r.Runs...)
			if r.NextCursor == nil {
				return out, cursors
			}
			if len(r.Runs) != 2 {
				t.Fatalf("short page %d with a next cursor", len(r.Runs))
			}
			next = *r.NextCursor
			cursors = append(cursors, next)
		}
		t.Fatal("pagination did not end")
		return nil, nil
	}
	paged, cursors := walk()
	if len(paged) != len(all) || len(cursors) != 2 {
		t.Fatalf("paged %d runs with %d cursors, want %d runs", len(paged), len(cursors), len(all))
	}
	for i := range all {
		if paged[i] != all[i] {
			t.Fatalf("page item %d = %+v, want %+v", i, paged[i], all[i])
		}
	}
	// Same request, same bytes.
	a := get(t, s, "/api/v1/runs?limit=2&cursor="+url.QueryEscape(cursors[0])).Body.String()
	// A newer run recorded between page requests does not shift later pages.
	newer := ts.addRun(t, bundletest.T0.Add(6*time.Hour))
	b := get(t, s, "/api/v1/runs?limit=2&cursor="+url.QueryEscape(cursors[0])).Body.String()
	if stripLedger(t, a) != stripLedger(t, b) {
		t.Fatalf("page after cursor changed when a newer run was added:\n%s\n%s", a, b)
	}
	first := decode[RunsResponse](t, get(t, s, "/api/v1/runs?limit=1"))
	if first.Runs[0].RunID != newer || first.Ledger.Entries != 6 {
		t.Fatalf("new run not served first: %+v", first)
	}
}

// stripLedger drops the "ledger" member (which changes when runs are added) from a runs page.
func stripLedger(t *testing.T, body string) string {
	t.Helper()
	i := strings.Index(body, `"runs":`)
	if i < 0 {
		t.Fatalf("no runs member in %s", body)
	}
	return body[i:]
}

func TestBadRequests(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	cur := func(raw string) string { return url.QueryEscape(base64.RawURLEncoding.EncodeToString([]byte(raw))) }
	for _, target := range []string{
		"/api/v1/runs?limit=0",
		"/api/v1/runs?limit=201",
		"/api/v1/runs?limit=ten",
		"/api/v1/runs?verdict=OK",
		"/api/v1/runs?verdict=pass",
		"/api/v1/runs?from=yesterday",
		"/api/v1/runs?to=2026-13-01T00:00:00Z",
		"/api/v1/runs?from=2026-12-02T00:00:00Z&to=2026-12-01T00:00:00Z",
		"/api/v1/runs?cursor=***",
		"/api/v1/runs?cursor=" + cur("no-separator"),
		"/api/v1/runs?cursor=" + cur("2026-12-01T00:00:00Z|run_xyz"),
		"/api/v1/runs?cursor=" + cur("not-a-time|run_0123456789abcdef0123456789abcdef"),
		"/api/v1/runs?page=2",
		"/api/v1/runs?limit=1&limit=2",
		"/api/v1/runs?stream=" + strings.Repeat("a", 600),
		"/api/v1/runs?%zz",
		"/api/v1/streams?x=1",
		"/api/v1/health?verbose=1",
		"/api/v1/openapi.yaml?v=2",
		"/api/v1/drift/events?status=open",
		"/api/v1/drift/issues?status=closed",
		"/api/v1/runs/" + ts.chat[0] + "?x=1",
		"/api/v1/runs/" + ts.chat[0] + "/report?x=1",
		"/api/v1/runs/RUN_0123456789ABCDEF0123456789ABCDEF",
		"/api/v1/runs/run_0123/report",
	} {
		t.Run(target, func(t *testing.T) {
			problem(t, get(t, s, target), http.StatusBadRequest, ProblemBadRequest)
		})
	}
}

func TestPathTraversalRefused(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	for _, target := range []string{
		"/api/v1/runs/..%2f..%2fetc",
		"/api/v1/runs/..%2f..%2fetc%2fpasswd",
		"/api/v1/runs/%2e%2e",
		"/api/v1/runs/..%2fkeys",
		"/api/v1/runs/..%2fledger.jsonl/report",
		"/api/v1/runs/run_0123456789abcdef0123456789abcdef%2f..%2f..%2fkeys",
		"/api/v1/runs/" + ts.chat[0] + "%00",
		"/api/v1/runs/%2fetc%2fpasswd",
	} {
		t.Run(target, func(t *testing.T) {
			// Encoded separators and dots decode to a non-canonical path (404) or reach the
			// handler as a run ID that does not match the run ID format (400). Never a file.
			rec := get(t, s, target)
			if rec.Code == http.StatusNotFound {
				problem(t, rec, http.StatusNotFound, ProblemNotFound)
			} else {
				problem(t, rec, http.StatusBadRequest, ProblemBadRequest)
			}
		})
	}
	// Non-canonical paths are refused, never redirected.
	for _, target := range []string{"/api/v1/runs/../../etc/passwd", "/api/v1//health", "/api/v1/runs/", "/api/v1/./health"} {
		t.Run(target, func(t *testing.T) {
			rec := get(t, s, target)
			problem(t, rec, http.StatusNotFound, ProblemNotFound)
			if rec.Header().Get("Location") != "" {
				t.Fatal("redirected")
			}
		})
	}
}

func TestUnknownRouteAndMethod(t *testing.T) {
	s := newServer(t, t.TempDir(), Options{})
	problem(t, get(t, s, "/api/v2/health"), http.StatusNotFound, ProblemNotFound)
	problem(t, get(t, s, "/"), http.StatusNotFound, ProblemNotFound)
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := do(t, s, m, "/api/v1/runs")
		problem(t, rec, http.StatusMethodNotAllowed, ProblemMethodNotAllowed)
		if rec.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("Allow %q", rec.Header().Get("Allow"))
		}
	}
}

func TestRunDetailVerifies(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	rec := get(t, s, "/api/v1/runs/"+ts.chat[1])
	d := decode[RunDetail](t, rec)
	if d.Run.RunID != ts.chat[1] || !d.Verification.OK || d.Manifest == nil || d.Manifest.RunID != ts.chat[1] {
		t.Fatalf("detail %+v", d)
	}
	if !d.Pack.Present || !d.Pack.MatchesLedger || d.Pack.ManifestSHA256 != d.Run.ManifestSHA256 {
		t.Fatalf("pack %+v", d.Pack)
	}
	if d.Trust != (TrustSources{PublisherKey: "store", TSARoot: "store", KeyHistory: "store"}) {
		t.Fatalf("trust %+v", d.Trust)
	}
	if d.Verification.RecomputedVerdict == nil || *d.Verification.RecomputedVerdict != d.Manifest.Verdict || d.Manifest.Verdict != d.Run.Verdict {
		t.Fatalf("verdicts: recomputed %v manifest %s ledger %s", d.Verification.RecomputedVerdict, d.Manifest.Verdict, d.Run.Verdict)
	}
	if d.Verification.PlanTime == nil || d.Verification.ManifestTime == nil || *d.Verification.ManifestTime != d.Run.At {
		t.Fatalf("times %v %v run at %s", d.Verification.PlanTime, d.Verification.ManifestTime, d.Run.At)
	}
	ids := map[string]bool{}
	for i, c := range d.Verification.Checks {
		ids[c.ID] = true
		if !c.OK || c.Warning {
			t.Errorf("check %+v not OK with store trust", c)
		}
		if i > 0 && c.ID < d.Verification.Checks[i-1].ID {
			t.Error("checks not sorted by ID")
		}
	}
	for _, id := range []string{"V01", "V02", "V03", "V14", "V17", "V19", "V20"} {
		if !ids[id] {
			t.Errorf("check %s missing", id)
		}
	}
	if d.Manifest.Findings == 0 || len(d.Manifest.FindingsByRule) == 0 {
		t.Fatalf("drifted run has no findings: %+v", d.Manifest)
	}
	// The drifted run's criteria assessment (PRD FR-EVD-03): some criterion is not met.
	if a := d.Manifest.CriteriaAssessment; a == nil || a.Outcome != "not-all-met" || a.NotMet == 0 || len(a.NotMetIDs) != a.NotMet ||
		a.Met+a.NotMet+a.NotAssessed != a.Criteria {
		t.Fatalf("criteria assessment %+v", a)
	}
	// PRD FR-EVD-04: the build that sealed the run and the TSA seen in plan.tsr.
	if b := d.Manifest.Build; b == nil || b.GoVersion == "" || b.Path == "" || len(b.ExecutableSHA256) != 64 || b.Settings == nil || b.Dependencies == nil {
		t.Fatalf("build %+v", b)
	}
	if id := d.Manifest.TSAIdentity; id == nil || id.Name != d.Manifest.TSA || !strings.Contains(id.Subject, "DEVELOPMENT TSA") ||
		len(id.CertSHA256) != 64 || id.Serial == "" || id.Policy == "" {
		t.Fatalf("TSA identity %+v", id)
	}
	// Deterministic: the same request gives the same bytes.
	if again := get(t, s, "/api/v1/runs/"+ts.chat[1]); again.Body.String() != rec.Body.String() {
		t.Fatal("run detail is not deterministic")
	}
	problem(t, get(t, s, "/api/v1/runs/run_0123456789abcdef0123456789abcdef"), http.StatusNotFound, ProblemNotFound)
	problem(t, get(t, s, "/api/v1/runs/run_0123456789abcdef0123456789abcdef/report"), http.StatusNotFound, ProblemNotFound)
}

func TestReport(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	rec := get(t, s, "/api/v1/runs/"+ts.chat[0]+"/report")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type %q", ct)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if csp != cspReport || !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "script") || !strings.Contains(csp, "sandbox") {
		t.Fatalf("CSP %q", csp)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("nosniff missing")
	}
	body := rec.Body.String()
	if !strings.HasPrefix(body, "<!DOCTYPE html>") || !strings.Contains(body, ts.chat[0]) || strings.Contains(strings.ToLower(body), "<script") {
		t.Fatal("unexpected report body")
	}
	if !strings.Contains(body, fixedNow.Format(time.RFC3339)) {
		t.Fatal("report generation time does not come from Options.Now")
	}
}

func TestTamperedLedgerIs503(t *testing.T) {
	ts := newTestStore(t)
	root := copyStore(t, ts.root)
	s := newServer(t, root, Options{})
	decode[StreamsResponse](t, get(t, s, "/api/v1/streams")) // warm the cache
	lp := filepath.Join(root, "ledger.jsonl")
	orig, err := os.ReadFile(lp)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(lp)
	if err != nil {
		t.Fatal(err)
	}
	flipByte(t, lp, `"verdict":"P`)
	// Restore the modification time: the cache is keyed on content, so this does not hide the edit.
	if err := os.Chtimes(lp, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/api/v1/streams", "/api/v1/runs", "/api/v1/runs/" + ts.chat[0],
		"/api/v1/runs/" + ts.chat[0] + "/report", "/api/v1/runs/" + ts.chat[0] + "/report.pdf", "/api/v1/runs/" + ts.chat[0] + "/pack",
		"/api/v1/weekly/report.pdf", "/api/v1/drift/events", "/api/v1/drift/issues"} {
		p := problem(t, get(t, s, target), http.StatusServiceUnavailable, ProblemLedgerUnverified)
		if !strings.Contains(p.Detail, "does not verify") {
			t.Fatalf("detail %q", p.Detail)
		}
	}
	decode[HealthResponse](t, get(t, s, "/api/v1/health"))
	// Restoring the ledger restores service.
	if err := os.WriteFile(lp, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	decode[StreamsResponse](t, get(t, s, "/api/v1/streams"))

	// A removed entry breaks the chain too.
	lines := strings.SplitAfter(string(orig), "\n")
	if err := os.WriteFile(lp, []byte(lines[0]+strings.Join(lines[2:], "")), 0o600); err != nil {
		t.Fatal(err)
	}
	problem(t, get(t, s, "/api/v1/runs"), http.StatusServiceUnavailable, ProblemLedgerUnverified)
}

func TestLedgerMissingOrEmpty(t *testing.T) {
	// A new store with no ledger and no runs is an empty, verified store.
	empty := t.TempDir()
	s := newServer(t, empty, Options{})
	st := decode[StreamsResponse](t, get(t, s, "/api/v1/streams"))
	runs := decode[RunsResponse](t, get(t, s, "/api/v1/runs"))
	if len(st.Streams) != 0 || len(runs.Runs) != 0 || st.Ledger.Entries != 0 || st.Ledger.HeadHash != "" {
		t.Fatalf("empty store: %+v %+v", st, runs)
	}
	// Runs without a ledger: the ledger was lost or removed; nothing is served.
	ts := newTestStore(t)
	root := copyStore(t, ts.root)
	if err := os.Remove(filepath.Join(root, "ledger.jsonl")); err != nil {
		t.Fatal(err)
	}
	s = newServer(t, root, Options{})
	problem(t, get(t, s, "/api/v1/runs"), http.StatusServiceUnavailable, ProblemLedgerUnverified)
	// A ledger over the size limit is refused, not truncated.
	s = newServer(t, ts.root, Options{MaxLedgerBytes: 100})
	p := problem(t, get(t, s, "/api/v1/streams"), http.StatusServiceUnavailable, ProblemLedgerUnverified)
	if !strings.Contains(p.Detail, "limit") {
		t.Fatalf("detail %q", p.Detail)
	}
	// An unreadable ledger (a directory in its place) is 503 without leaking the path.
	dirLedger := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirLedger, "ledger.jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	s = newServer(t, dirLedger, Options{})
	p = problem(t, get(t, s, "/api/v1/streams"), http.StatusServiceUnavailable, ProblemLedgerUnverified)
	if strings.Contains(p.Detail, dirLedger) {
		t.Fatalf("detail leaks the store path: %q", p.Detail)
	}
}

func TestTamperedPackIsData(t *testing.T) {
	ts := newTestStore(t)
	root := copyStore(t, ts.root)
	s := newServer(t, root, Options{})
	run := ts.chat[0]
	flipByte(t, filepath.Join(root, "runs", run, evidence.FileCollection), `"items":[{`)
	d := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+run))
	if d.Verification.OK {
		t.Fatal("tampered pack verified")
	}
	failed := map[string]bool{}
	for _, c := range d.Verification.Checks {
		if !c.OK {
			failed[c.ID] = true
		}
		if strings.Contains(c.Detail, root) {
			t.Fatalf("check detail leaks the store path: %q", c.Detail)
		}
	}
	if !failed["V12"] {
		t.Fatalf("V12 (collection integrity) did not fail: %+v", d.Verification.Checks)
	}
	if !d.Pack.MatchesLedger || d.Manifest == nil {
		t.Fatal("manifest itself was not touched")
	}
	p := problem(t, get(t, s, "/api/v1/runs/"+run+"/report"), http.StatusConflict, ProblemPackNotVerified)
	if !strings.Contains(p.Detail, run) {
		t.Fatalf("detail %q", p.Detail)
	}
	// Other runs are unaffected.
	if d := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[1])); !d.Verification.OK {
		t.Fatal("untouched run fails")
	}
}

func TestPackMissingOrSwapped(t *testing.T) {
	ts := newTestStore(t)
	root := copyStore(t, ts.root)
	s := newServer(t, root, Options{})
	runs := filepath.Join(root, "runs")
	// Missing pack: the ledger still records the run, the detail says the pack is absent.
	if err := os.Rename(filepath.Join(runs, ts.chat[0]), filepath.Join(root, "moved-away")); err != nil {
		t.Fatal(err)
	}
	d := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[0]))
	if d.Pack.Present || d.Verification.OK || d.Manifest != nil || d.Verification.RecomputedVerdict != nil {
		t.Fatalf("missing pack: %+v", d)
	}
	for _, c := range d.Verification.Checks {
		if strings.Contains(c.Detail, root) {
			t.Fatalf("detail leaks the store path: %q", c.Detail)
		}
	}
	problem(t, get(t, s, "/api/v1/runs/"+ts.chat[0]+"/report"), http.StatusConflict, ProblemPackNotVerified)
	// Swapped pack: run 1's directory holds run 2's (valid) pack. It verifies, but it is not the
	// pack the ledger recorded, so no report is produced under run 1's ID.
	if err := os.RemoveAll(filepath.Join(runs, ts.chat[1])); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(runs, ts.chat[2]), filepath.Join(runs, ts.chat[1])); err != nil {
		t.Fatal(err)
	}
	d = decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[1]))
	if d.Pack.MatchesLedger || !d.Pack.Present {
		t.Fatalf("swapped pack: %+v", d.Pack)
	}
	p := problem(t, get(t, s, "/api/v1/runs/"+ts.chat[1]+"/report"), http.StatusConflict, ProblemPackNotVerified)
	if !strings.Contains(p.Detail, "ledger") {
		t.Fatalf("detail %q", p.Detail)
	}
}

func TestTrustSources(t *testing.T) {
	ts := newTestStore(t)
	pub, err := evidence.PublicKeyPEM(ts.env.Signer.Public())
	if err != nil {
		t.Fatal(err)
	}
	// Operator-supplied trust takes precedence over the store's keys/.
	s := newServer(t, ts.root, Options{TrustedKeysPEM: [][]byte{pub}, TSARootsPEM: [][]byte{ts.env.TSA.RootPEM}, KeyHistory: ts.env.History})
	d := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[0]))
	if d.Trust != (TrustSources{"operator", "operator", "operator"}) || !d.Verification.OK {
		t.Fatalf("operator trust: %+v ok=%v", d.Trust, d.Verification.OK)
	}
	// A different operator key: the signatures do not verify against it.
	other, err := evidence.NewFileSignerFromSeed(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	otherPEM, err := evidence.PublicKeyPEM(other.Public())
	if err != nil {
		t.Fatal(err)
	}
	s = newServer(t, ts.root, Options{TrustedKeysPEM: [][]byte{otherPEM}})
	if d := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[0])); d.Verification.OK || d.Manifest != nil {
		t.Fatal("pack verified against a key that did not sign it")
	}
	// No keys/ directory: the verifier falls back to the pack's own copies and warns.
	root := copyStore(t, ts.root)
	if err := os.RemoveAll(filepath.Join(root, DirStoreKeys)); err != nil {
		t.Fatal(err)
	}
	s = newServer(t, root, Options{})
	d = decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[0]))
	if d.Trust != (TrustSources{"pack", "pack", "pack"}) || !d.Verification.OK {
		t.Fatalf("pack trust: %+v ok=%v", d.Trust, d.Verification.OK)
	}
	warned := false
	for _, c := range d.Verification.Checks {
		warned = warned || (c.ID == "V01" && c.Warning)
	}
	if !warned {
		t.Fatal("V01 does not warn that the key was not supplied independently")
	}
	// Corrupt store trust files: 503, never a silent fallback.
	for _, name := range []string{FileStoreRootKey, FileStoreTSARoot} {
		root := copyStore(t, ts.root)
		if err := os.WriteFile(filepath.Join(root, DirStoreKeys, name), []byte("not pem"), 0o600); err != nil {
			t.Fatal(err)
		}
		s := newServer(t, root, Options{})
		problem(t, get(t, s, "/api/v1/runs/"+ts.chat[0]), http.StatusServiceUnavailable, ProblemTrustUnavailable)
		problem(t, get(t, s, "/api/v1/runs/"+ts.chat[0]+"/report"), http.StatusServiceUnavailable, ProblemTrustUnavailable)
	}
	// Unreadable store trust file (a directory in its place).
	root = copyStore(t, ts.root)
	hp := filepath.Join(root, DirStoreKeys, FileStoreHistory)
	if err := os.Remove(hp); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(hp, 0o700); err != nil {
		t.Fatal(err)
	}
	s = newServer(t, root, Options{})
	problem(t, get(t, s, "/api/v1/runs/"+ts.chat[0]), http.StatusServiceUnavailable, ProblemTrustUnavailable)
}

func TestNewRejectsBadInput(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		dir  string
		opts Options
	}{
		"no store":      {"", Options{}},
		"missing store": {filepath.Join(t.TempDir(), "nope"), Options{}},
		"store is file": {file, Options{}},
		"bad key":       {t.TempDir(), Options{TrustedKeysPEM: [][]byte{[]byte("x")}}},
		"bad TSA root":  {t.TempDir(), Options{TSARootsPEM: [][]byte{[]byte("x")}}},
	} {
		if _, err := New(c.dir, c.opts); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestHostAllowList(t *testing.T) {
	s := newServer(t, t.TempDir(), Options{AllowedHosts: LoopbackHosts("127.0.0.1:8080")})
	for _, h := range []string{"127.0.0.1:8080", "localhost:8080", "LOCALHOST:8080", "[::1]:8080"} {
		if rec := do(t, s, http.MethodGet, "/api/v1/health", "Host", h); rec.Code != http.StatusOK {
			t.Errorf("Host %s: status %d", h, rec.Code)
		}
	}
	for _, h := range []string{"evil.example:8080", "127.0.0.1:9090", "localhost", "attacker.example"} {
		problem(t, do(t, s, http.MethodGet, "/api/v1/health", "Host", h), http.StatusForbidden, ProblemHostNotAllowed)
	}
	if got := LoopbackHosts("0.0.0.0:8080"); got != nil {
		t.Errorf("non-loopback: %v", got)
	}
	if got := LoopbackHosts("garbage"); got != nil {
		t.Errorf("garbage: %v", got)
	}
	if got := LoopbackHosts("127.0.0.2:1"); len(got) != 4 || got[3] != "127.0.0.2:1" {
		t.Errorf("127.0.0.2: %v", got)
	}
	if got := LoopbackHosts("localhost:1"); len(got) != 3 {
		t.Errorf("localhost: %v", got)
	}
}

func TestHTTPServerTimeouts(t *testing.T) {
	s := newServer(t, t.TempDir(), Options{})
	hs := s.HTTPServer("127.0.0.1:0")
	if hs.ReadHeaderTimeout <= 0 || hs.ReadTimeout <= 0 || hs.WriteTimeout <= 0 || hs.IdleTimeout <= 0 || hs.MaxHeaderBytes <= 0 || hs.Handler == nil {
		t.Fatalf("server %+v", hs)
	}
}

func TestBusyWhenCancelled(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{MaxConcurrentVerify: 1})
	s.orgs[0].verify <- struct{}{} // every slot taken
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/runs/"+ts.chat[0], nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	problem(t, rec, http.StatusServiceUnavailable, ProblemBusy)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/runs/"+ts.chat[0]+"/report", nil).WithContext(ctx)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	problem(t, rec, http.StatusServiceUnavailable, ProblemBusy)
	<-s.orgs[0].verify
}

func TestPanicIsProblem(t *testing.T) {
	s := newServer(t, t.TempDir(), Options{})
	s.orgs[0].mux.HandleFunc("GET /api/v1/panic", func(http.ResponseWriter, *http.Request) { panic("boom") })
	problem(t, get(t, s, "/api/v1/panic"), http.StatusInternalServerError, ProblemInternal)
	s.orgs[0].mux.HandleFunc("GET /api/v1/abort", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	defer func() {
		if v := recover(); v != http.ErrAbortHandler { //nolint:errorlint // identity check, as net/http does
			t.Fatalf("recovered %v, want http.ErrAbortHandler re-panicked", v)
		}
	}()
	get(t, s, "/api/v1/abort")
}

func TestConcurrentRequests(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	targets := []string{"/api/v1/streams", "/api/v1/runs?limit=2", "/api/v1/runs/" + ts.chat[1], "/api/v1/drift/events",
		"/api/v1/drift/issues?status=all", "/api/v1/runs/" + ts.mail + "/report"}
	bodies := make([][32]byte, len(targets))
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for round := 0; round < 4; round++ {
		for i, target := range targets {
			wg.Add(1)
			go func(i int, target string) {
				defer wg.Done()
				resp, err := srv.Client().Get(srv.URL + target)
				if err != nil {
					errs <- err.Error()
					return
				}
				defer func() { _ = resp.Body.Close() }()
				var buf bytes.Buffer
				if _, err := buf.ReadFrom(resp.Body); err != nil || resp.StatusCode != http.StatusOK {
					errs <- target + ": " + resp.Status
					return
				}
				sum := sha256.Sum256(buf.Bytes())
				if round == 0 {
					bodies[i] = sum
				} else if bodies[i] != sum {
					errs <- target + ": response differs between identical requests"
				}
			}(i, target)
		}
		wg.Wait()
	}
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

func TestGapsAreNotRuns(t *testing.T) {
	ts := newTestStore(t)
	// The last run is of the mail stream; record two missed slots for it after that run.
	from := bundletest.T0.Add(5 * time.Hour).Format(time.RFC3339)
	to := bundletest.T0.Add(6 * time.Hour).Format(time.RFC3339)
	ts.env.Gap(t, bundletest.T0.Add(6*time.Hour+time.Minute), drift.Gap{From: from, To: to, Slots: 2, Reason: drift.GapMissed})
	s := newServer(t, ts.root, Options{})

	runs := decode[RunsResponse](t, get(t, s, "/api/v1/runs"))
	if len(runs.Runs) != 5 || runs.Ledger.Entries != 6 {
		t.Fatalf("gap listed as a run: %d runs, %d entries", len(runs.Runs), runs.Ledger.Entries)
	}
	for _, r := range runs.Runs {
		if r.RunID == "" {
			t.Fatal("run with an empty ID")
		}
	}
	st := decode[StreamsResponse](t, get(t, s, "/api/v1/streams"))
	if st.Streams[0].GapSlots != 0 || st.Streams[1].GapSlots != 2 || st.Streams[1].Runs != 1 || st.Streams[1].LastRun.RunID != ts.mail {
		t.Fatalf("streams %+v", st.Streams)
	}
	gaps := decode[GapsResponse](t, get(t, s, "/api/v1/gaps"))
	want := GapEntry{Seq: 5, Stream: st.Streams[1].Stream, RecordedAt: bundletest.T0.Add(6*time.Hour + time.Minute).Format(time.RFC3339Nano),
		From: from, To: to, Slots: 2, Reason: drift.GapMissed}
	if len(gaps.Gaps) != 1 || gaps.Gaps[0] != want {
		t.Fatalf("gaps %+v, want %+v", gaps.Gaps, want)
	}
	if g := decode[GapsResponse](t, get(t, s, "/api/v1/gaps?stream="+url.QueryEscape(st.Streams[0].Stream))); len(g.Gaps) != 0 {
		t.Fatal("stream filter ignored")
	}
	problem(t, get(t, s, "/api/v1/gaps?reason=missed"), http.StatusBadRequest, ProblemBadRequest)
	// A stream that only has gaps stays visible with no last run.
	snap, err := buildSnapshot(onlyGapLedger(t), strings.Repeat("0", 64))
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.streams) != 1 || snap.streams[0].Runs != 0 || snap.streams[0].LastRun != nil || snap.streams[0].LastPass != nil || snap.streams[0].FirstRunAt != nil || len(snap.runs) != 0 {
		t.Fatalf("gap-only stream %+v", snap.streams)
	}
}

func onlyGapLedger(t *testing.T) *drift.Ledger {
	t.Helper()
	l, err := drift.NewLedger(drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	g := drift.Gap{From: "2026-12-01T09:00:00Z", To: "2026-12-01T09:00:00Z", Slots: 1, Reason: drift.GapFailed, Detail: "boom"}
	if _, err := l.Append(drift.GapObservation("sim/x/y/z", "2026-12-01T09:05:00Z", g)); err != nil {
		t.Fatal(err)
	}
	return l
}

// The runs search (q): every word a case-insensitive substring of the run ID or the stream,
// over every run (not one page), in the unfiltered order, with paging; bounded length.
func TestRunsSearch(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	all := decode[RunsResponse](t, get(t, s, "/api/v1/runs")).Runs
	// want is the unfiltered list narrowed by keep, in the same order.
	want := func(keep func(RunSummary) bool) []RunSummary {
		out := []RunSummary{}
		for _, r := range all {
			if keep(r) {
				out = append(out, r)
			}
		}
		return out
	}
	runs := func(target string) []RunSummary { return decode[RunsResponse](t, get(t, s, target)).Runs }
	oldest := ts.chat[0]
	cases := map[string][]RunSummary{
		// A run ID fragment, in upper case: exactly that run.
		"q=" + strings.ToUpper(oldest[len(oldest)-12:]): want(func(r RunSummary) bool { return r.RunID == oldest }),
		// A stream fragment: every run of that stream.
		"q=mail-core": want(func(r RunSummary) bool { return strings.Contains(r.Stream, "mail-core") }),
		// Two words: both must match (one in the stream, one in the run ID).
		"q=" + url.QueryEscape("chat "+oldest[4:12]): want(func(r RunSummary) bool { return r.RunID == oldest }),
		// Words that match only across the run ID and the stream joined together: none.
		"q=" + url.QueryEscape(oldest[len(oldest)-4:]+"sim"): {},
		// Blank: no search.
		"q=" + url.QueryEscape("   "): all,
		// Combined with another filter.
		"q=run_&verdict=FAIL": want(func(r RunSummary) bool { return r.Verdict == "FAIL" }),
		"q=no-such-text":      {},
	}
	for query, w := range cases {
		got := runs("/api/v1/runs?" + query)
		if !reflect.DeepEqual(got, w) {
			t.Errorf("%s: got %d runs %+v, want %d %+v", query, len(got), got, len(w), w)
		}
	}
	if len(cases["q=mail-core"]) == 0 || len(cases["q=run_&verdict=FAIL"]) == 0 {
		t.Fatal("test store has no mail run or no FAIL run")
	}
	// Paging with a search walks exactly the matching runs, one at a time.
	chat := want(func(r RunSummary) bool { return strings.Contains(r.Stream, "chat") })
	var walked []RunSummary
	next := ""
	for i := 0; i <= len(chat); i++ {
		target := "/api/v1/runs?q=chat&limit=1"
		if next != "" {
			target += "&cursor=" + url.QueryEscape(next)
		}
		page := decode[RunsResponse](t, get(t, s, target))
		walked = append(walked, page.Runs...)
		if page.NextCursor == nil {
			break
		}
		next = *page.NextCursor
	}
	if !reflect.DeepEqual(walked, chat) {
		t.Fatalf("paged search walked %+v, want %+v", walked, chat)
	}
	// Bounded: 200 bytes are accepted, 201 are refused.
	if got := get(t, s, "/api/v1/runs?q="+strings.Repeat("a", 200)); got.Code != http.StatusOK {
		t.Fatalf("200-byte search: %d %s", got.Code, got.Body.String())
	}
	problem(t, get(t, s, "/api/v1/runs?q="+strings.Repeat("a", 201)), http.StatusBadRequest, ProblemBadRequest)
	problem(t, get(t, s, "/api/v1/runs?q=a&q=b"), http.StatusBadRequest, ProblemBadRequest)
}
