package gmail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/faults"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/normalize"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// testToken is a dummy bearer token for the fake (not a credential). It must never appear in any
// capture, request record or ground truth.
const (
	testToken   = "fake-token-NOT-A-SECRET-41d2e8"
	testMailbox = "evidence-test@workspace.example"
)

type rig struct {
	g     *fakeGmail
	hs    *httptest.Server
	p     *Provider
	store *capture.Memory

	mu     sync.Mutex
	sleeps []time.Duration
}

func newRig(t *testing.T) *rig {
	t.Helper()
	g := newFakeGmail(testToken, testMailbox)
	hs := httptest.NewServer(g)
	t.Cleanup(hs.Close)
	r := &rig{g: g, hs: hs, store: capture.NewMemory()}
	p := New(hs.URL, testMailbox, TokenFunc(func(context.Context) (string, error) { return testToken, nil }))
	p.Client = hs.Client()
	p.Tenant = "fake-tenant"
	p.Backoff = func(n int) time.Duration { return time.Duration(n) * 100 * time.Millisecond }
	p.Sleep = func(_ context.Context, d time.Duration) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.sleeps = append(r.sleeps, d)
		return nil
	}
	r.p = p
	return r
}

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

func loadCore(t *testing.T) *fixture.Expanded {
	t.Helper()
	s, err := fixture.LoadFile(filepath.Join(repoRoot(), "fixtures", "gmail", "gmail-messages-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	x, err := fixture.Expand(s, Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func recipe() provider.Recipe {
	return provider.Recipe{Name: "gmail-messages-list", Provider: Name, EvidenceType: "mail", Method: MethodList,
		PageSize: 3, DownloadContent: true}
}

func (r *rig) seed(t *testing.T) *provider.GroundTruth {
	t.Helper()
	gt, err := r.p.Seed(context.Background(), loadCore(t), r.store)
	if err != nil {
		t.Fatal(err)
	}
	return gt
}

func reconcileAll(gt *provider.GroundTruth, col *provider.Collection) *reconcile.Result {
	return reconcile.Reconcile(gt, col, reconcile.Options{Limitations: Limitations()})
}

func logFindings(t *testing.T, res *reconcile.Result) {
	t.Helper()
	for _, f := range res.Findings {
		t.Logf("%s %s %s/%s/%s %s: %s (want %q got %q)", f.Rule, f.Severity, f.Container, f.Key, f.ChildKey, f.Field, f.Explanation, f.Expected, f.Observed)
	}
}

func byKey(gt *provider.GroundTruth) map[string]model.Item {
	out := map[string]model.Item{}
	for _, it := range gt.Items {
		out[it.Key] = it
	}
	return out
}

func TestFixtureLoadsAndExpands(t *testing.T) {
	x := loadCore(t)
	if err := Validate(x); err != nil {
		t.Fatal(err)
	}
	// 8 hand-written messages + page-edge containers of 2, 3, 4 and 2*3+1 = 7 items.
	if got, want := len(x.Items), 8+2+3+4+7; got != want {
		t.Fatalf("expanded %d items, want %d", got, want)
	}
	if loadCore(t).ExpectedHash != x.ExpectedHash {
		t.Fatal("expansion is not deterministic")
	}
	for _, it := range x.Items {
		if !markerValueRE.MatchString(it.Fields[fMessageID]) {
			t.Fatalf("%s: messageId %q is not a marker", it.Key, it.Fields[fMessageID])
		}
	}
}

func TestCatalogueAndLimitationsAreConsistent(t *testing.T) {
	for kind, spec := range Catalogue() {
		if spec.Kind != kind {
			t.Errorf("%s: Kind %q", kind, spec.Kind)
		}
		for _, f := range spec.Fields {
			if f.Mode == model.Normalized {
				if _, err := normalize.Get(f.Normalizer); err != nil {
					t.Errorf("%s.%s: %v", kind, f.Name, err)
				}
			}
			if f.Mode == model.Captured && f.Settable {
				t.Errorf("%s.%s: captured fields are server-assigned and must not be settable", kind, f.Name)
			}
		}
	}
	msg := Catalogue()["mail.message"]
	if msg.Observability.EditFlag || msg.Observability.EditHistory || !msg.Observability.DeletedVisible {
		t.Error("Gmail: no edit flag, no edit history, trashed messages visible with includeSpamTrash")
	}
	if msg.AllowsOp("edit") || !msg.AllowsOp("restore") || msg.MarkerField() != fMessageID {
		t.Error("lifecycle or marker field wrong")
	}
	if msg.ListOrder != model.ListOrderCreationDesc {
		t.Error("list order must be newest first (list guide)")
	}
	if l := Limitations(); l == nil || len(l) != 0 {
		t.Errorf("limitations: %+v", l)
	}
}

// Seed + collect + reconcile against the contract fake: PASS with zero findings, for both
// collection methods, with and without deleted items.
func TestRoundTripPass(t *testing.T) {
	cases := []struct {
		method         string
		includeDeleted bool
		expected       int
	}{
		{MethodList, false, 23}, {MethodListRaw, false, 23}, {MethodList, true, 24}, {MethodListRaw, true, 24},
	}
	for _, tc := range cases {
		t.Run(tc.method+map[bool]string{true: "+deleted", false: ""}[tc.includeDeleted], func(t *testing.T) {
			r := newRig(t)
			gt := r.seed(t)
			rc := recipe()
			rc.Method, rc.IncludeDeleted = tc.method, tc.includeDeleted
			col, err := r.p.Collect(context.Background(), gt, rc, r.store)
			if err != nil {
				t.Fatal(err)
			}
			res := reconcileAll(gt, col)
			if res.Verdict != reconcile.Pass || len(res.Findings) != 0 {
				logFindings(t, res)
				t.Fatalf("verdict %s with %d findings", res.Verdict, len(res.Findings))
			}
			if res.Stats.ExpectedItems != tc.expected || res.Stats.MatchedItems != tc.expected || res.Stats.MatchedChildren != 2 {
				t.Fatalf("stats %+v", res.Stats)
			}
			if col.Telemetry.APIMeta["pageSizeDeviates"] != "false" || col.Telemetry.APIMeta["historyIdAtCollection"] == "" {
				t.Fatalf("meta %v", col.Telemetry.APIMeta)
			}
			var reply model.Item
			for _, it := range col.Items {
				if it.ProviderID == byKey(gt)["msg-reply"].ProviderID {
					reply = it
				}
				if it.Deleted != (it.ProviderID == byKey(gt)["msg-deleted"].ProviderID) {
					t.Fatalf("%s deleted=%v", it.ProviderID, it.Deleted)
				}
			}
			if reply.Parent != byKey(gt)["msg-plain"].ProviderID {
				t.Fatalf("reply parent %q", reply.Parent)
			}
			if tc.method == MethodListRaw && reply.Fields["rawSha256"] != byKey(gt)["msg-reply"].Fields["seededRawSha256"] {
				t.Fatal("raw bytes returned differ from the bytes inserted (fake stores them verbatim)")
			}
		})
	}
}

// Without DownloadContent the format=full collector cannot hash external attachments: that shows
// as FIELD-001 on sha256/size, never as a silent pass.
func TestNoDownloadReportsMissingHashes(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	rc := recipe()
	rc.DownloadContent = false
	col, err := r.p.Collect(context.Background(), gt, rc, r.store)
	if err != nil {
		t.Fatal(err)
	}
	res := reconcileAll(gt, col)
	if res.Stats.FindingsByRule["FIELD-001"] != 4 || len(res.Findings) != 4 {
		logFindings(t, res)
		t.Fatalf("findings %v", res.Stats.FindingsByRule)
	}
	for _, rq := range col.Telemetry.Requests {
		if strings.Contains(rq.Endpoint, "/attachments/") {
			t.Fatal("attachment downloaded although DownloadContent is false")
		}
	}
}

func TestGroundTruthCapturesServerValues(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	items := byKey(gt)
	plain, reply := items["msg-plain"], items["msg-reply"]
	if plain.ProviderID == "" || plain.Fields[fReceivedAt] == "" || plain.Fields[fThreadID] == "" || plain.Fields[fLabelIDs] != `["`+gt.ContainerIDs["evidence"]+`"]` {
		t.Fatalf("captured fields: %+v", plain.Fields)
	}
	if reply.Fields[fThreadID] != plain.Fields[fThreadID] || reply.Container != "evidence" {
		t.Fatalf("reply not in parent's thread: %+v", reply.Fields)
	}
	for _, c := range plain.Children {
		if c.ProviderID == "" {
			t.Fatalf("attachment %s has no partId", c.Key)
		}
	}
	if del := items["msg-deleted"]; !del.Deleted || !strings.Contains(del.Fields[fLabelIDs], labelTrash) {
		t.Fatalf("deleted item: %+v", del)
	}
	if res := items["msg-restored"]; res.Deleted || strings.Contains(res.Fields[fLabelIDs], labelTrash) {
		t.Fatalf("restored item: %+v", res)
	}
	if mv := items["msg-moved"]; mv.Container != "archive" || mv.Fields[fLabelIDs] != `["`+gt.ContainerIDs["archive"]+`"]` {
		t.Fatalf("moved item: %+v", mv)
	}
	if gt.Meta["historyIdAfterSeed"] == "" {
		t.Fatal("no historyId recorded after seeding")
	}
	// Seeding requests use the documented forms.
	inserts := 0
	for _, rq := range r.g.recorded() {
		if strings.HasPrefix(rq.requestURI, "/upload/") {
			inserts++
			u, _ := url.Parse(rq.requestURI)
			if u.Query().Get("uploadType") != "multipart" || u.Query().Get("internalDateSource") != "receivedTime" ||
				!strings.HasPrefix(rq.contentType, "multipart/related; boundary=") {
				t.Fatalf("insert request %s %s", rq.requestURI, rq.contentType)
			}
		}
	}
	if inserts != 24 {
		t.Fatalf("%d inserts", inserts)
	}
}

func TestInjectedFaultsAreDetected(t *testing.T) {
	cases := []struct {
		name         string
		inject       func(g *fakeGmail)
		beforeSeed   bool
		rules        []string
		downloadOnly bool
	}{
		// Newest-first order is documented, so the page-boundary pattern is claimed (COMP-005).
		{name: "drop-last-item-of-page", inject: func(g *fakeGmail) { g.dropLastOfPage = true }, rules: []string{"COMP-001", "COMP-005"}},
		{name: "truncate-body", inject: func(g *fakeGmail) { g.truncateBodyAt = 10 }, rules: []string{"MEAN-001"}},
		{name: "strip-attachments", inject: func(g *fakeGmail) { g.stripAtts = true }, rules: []string{"COMP-004"}},
		{name: "corrupt-attachment", inject: func(g *fakeGmail) { g.corruptAtts = true }, rules: []string{"MEAN-004"}},
		{name: "date-shifted", inject: func(g *fakeGmail) { g.shiftDateHour = true }, rules: []string{"TIME-001"}},
		{name: "user-label-lost", inject: func(g *fakeGmail) { g.labelLoss = true }, rules: []string{"CAPT-001"}},
		{name: "thread-broken", inject: func(g *fakeGmail) { g.breakThreads = true }, beforeSeed: true, rules: []string{"MEAN-006"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			if tc.beforeSeed {
				r.g.set(tc.inject)
			}
			gt := r.seed(t)
			r.g.set(tc.inject)
			col, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
			if err != nil {
				t.Fatal(err)
			}
			res := reconcileAll(gt, col)
			if res.Verdict == reconcile.Pass { // CAPT-001 alone is major: WARN
				logFindings(t, res)
				t.Fatalf("verdict %s, want WARN or FAIL", res.Verdict)
			}
			for _, rule := range tc.rules {
				if res.Stats.FindingsByRule[rule] == 0 {
					logFindings(t, res)
					t.Fatalf("rule %s did not fire", rule)
				}
			}
		})
	}
}

func TestThrottlingRetries(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	r.g.set(func(g *fakeGmail) {
		g.failList = []fakeFail{
			{status: http.StatusTooManyRequests, retryAfter: "2"},
			{status: http.StatusForbidden, reason: "rateLimitExceeded"},
			{status: http.StatusForbidden, reason: "userRateLimitExceeded"},
			{status: http.StatusServiceUnavailable},
		}
	})
	col, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
	if err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{2 * time.Second, 200 * time.Millisecond, 300 * time.Millisecond, 400 * time.Millisecond}
	if len(r.sleeps) != len(want) {
		t.Fatalf("sleeps %v, want %v", r.sleeps, want)
	}
	for i := range want {
		if r.sleeps[i] != want[i] {
			t.Fatalf("sleeps %v, want %v", r.sleeps, want)
		}
	}
	tel := col.Telemetry
	if tel.Throttled != 3 || tel.ServerErrors != 1 || tel.Retries != 4 {
		t.Fatalf("telemetry throttled=%d 5xx=%d retries=%d", tel.Throttled, tel.ServerErrors, tel.Retries)
	}
	res := reconcileAll(gt, col)
	if res.Verdict != reconcile.Pass || len(res.Findings) != 1 || res.Findings[0].Rule != "XPORT-001" {
		logFindings(t, res)
		t.Fatalf("verdict %s; want PASS with only XPORT-001", res.Verdict)
	}
}

func TestThrottlingLimits(t *testing.T) {
	t.Run("retry-after-too-long", func(t *testing.T) {
		r := newRig(t)
		gt := r.seed(t)
		r.p.MaxRetryAfter = time.Minute
		r.g.set(func(g *fakeGmail) { g.failList = []fakeFail{{status: http.StatusTooManyRequests, retryAfter: "3600"}} })
		if _, err := r.p.Collect(context.Background(), gt, recipe(), r.store); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
			t.Fatalf("err = %v", err)
		}
		if len(r.sleeps) != 0 {
			t.Fatal("must not wait beyond the limit")
		}
	})
	t.Run("retries-exhausted", func(t *testing.T) {
		r := newRig(t)
		gt := r.seed(t)
		r.p.MaxRetries = 2
		r.g.set(func(g *fakeGmail) {
			for i := 0; i < 3; i++ {
				g.failList = append(g.failList, fakeFail{status: http.StatusForbidden, reason: "userRateLimitExceeded"})
			}
		})
		_, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
		if err == nil || !strings.Contains(err.Error(), "HTTP 403 userRateLimitExceeded") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("daily-limit-not-retried", func(t *testing.T) {
		r := newRig(t)
		gt := r.seed(t)
		r.g.set(func(g *fakeGmail) {
			g.failList = []fakeFail{{status: http.StatusForbidden, reason: "dailyLimitExceeded"}}
		})
		_, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
		if err == nil || !strings.Contains(err.Error(), "dailyLimitExceeded") || len(r.sleeps) != 0 {
			t.Fatalf("err = %v sleeps %v", err, r.sleeps)
		}
	})
}

// A rate-limited insert is retried; a 5xx insert is not (it might have been applied).
func TestSeedRetriesOnlyRateLimits(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	status := http.StatusTooManyRequests
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(status)
			return
		}
		_, _ = io.WriteString(w, `{"id":"Label_9","name":"x"}`)
	}))
	defer hs.Close()
	p := New(hs.URL, testMailbox, TokenFunc(func(context.Context) (string, error) { return testToken, nil }))
	p.Client = hs.Client()
	var slept []time.Duration
	p.Sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	x := &fixture.Expanded{Metadata: fixture.Metadata{Provider: Name}, SourceHash: "abcdef0123",
		Steps: []fixture.Step{{Seq: 0, Action: "createContainer", Container: "c", Kind: "mail.label", Name: "C"}}}
	s := &seeder{p: p, exp: x, gt: &provider.GroundTruth{ContainerIDs: map[string]string{}}}
	if err := s.step(context.Background(), x.Steps[0]); err != nil || len(slept) != 1 || slept[0] != time.Second {
		t.Fatalf("err %v slept %v", err, slept)
	}
	calls, status = 0, http.StatusInternalServerError
	err := s.step(context.Background(), x.Steps[0])
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") || calls != 1 {
		t.Fatalf("5xx retried or accepted: calls=%d err=%v", calls, err)
	}
}

// nextPageToken is passed back verbatim with the same query; the fake rejects tokens it did not
// issue or that belong to another query, so a client that changed the query would fail.
func TestPageTokenFollowedVerbatim(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	if _, err := r.p.Collect(context.Background(), gt, recipe(), r.store); err != nil {
		t.Fatal(err)
	}
	pages := 0
	for _, rq := range r.g.recorded() {
		if strings.Contains(rq.requestURI, "pageToken=") {
			pages++
		}
	}
	if pages == 0 {
		t.Fatal("fixture produced no multi-page label")
	}
	req, _ := http.NewRequest(http.MethodGet, r.hs.URL+"/gmail/v1/users/me/messages?maxResults=3&pageToken=forged", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := r.hs.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("forged page token accepted: HTTP %d", resp.StatusCode)
	}
}

func TestOtherOriginAndPlainHTTPRefused(t *testing.T) {
	calls := 0
	tokens := TokenFunc(func(context.Context) (string, error) { calls++; return testToken, nil })
	p := New(DefaultBaseURL, testMailbox, tokens)
	if _, err := p.send(context.Background(), provider.RoleCollect, http.MethodGet, "https://attacker.example/gmail/v1/users/x/messages", nil, ""); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("err = %v", err)
	}
	p = New("http://gmail.example", testMailbox, tokens)
	if _, err := p.send(context.Background(), provider.RoleCollect, http.MethodGet, "http://gmail.example/gmail/v1/users/x/messages", nil, ""); err == nil || !strings.Contains(err.Error(), "https required") {
		t.Fatalf("err = %v", err)
	}
	if calls != 0 {
		t.Fatal("token requested for a refused request")
	}
	if _, err := New("::bad", testMailbox, tokens).send(context.Background(), provider.RoleCollect, http.MethodGet, "https://x", nil, ""); err == nil {
		t.Fatal("bad BaseURL accepted")
	}
	if _, err := New(DefaultBaseURL, testMailbox, nil).send(context.Background(), provider.RoleCollect, http.MethodGet, DefaultBaseURL, nil, ""); err == nil {
		t.Fatal("missing token source accepted")
	}
	for _, h := range []string{"localhost", "127.0.0.1", "::1"} {
		if !isLoopback(h) {
			t.Errorf("%s not treated as loopback", h)
		}
	}
	if isLoopback("gmail.googleapis.com") {
		t.Error("public host treated as loopback")
	}
}

// The bearer token must never be recorded: not in captures, request records, seed log or ground truth.
func TestCredentialsNeverRecorded(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	r.g.set(func(g *fakeGmail) { g.failList = []fakeFail{{status: http.StatusTooManyRequests, retryAfter: "0"}} })
	rc := recipe()
	rc.IncludeHistory = true
	col, err := r.p.Collect(context.Background(), gt, rc, r.store)
	if err != nil {
		t.Fatal(err)
	}
	digests, err := r.store.List()
	if err != nil || len(digests) == 0 {
		t.Fatalf("nothing captured: %v", err)
	}
	for _, d := range digests {
		b, err := r.store.Get(d)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), testToken) || strings.Contains(strings.ToLower(string(b)), "authorization") {
			t.Fatalf("capture %s contains credential material", d)
		}
	}
	for name, v := range map[string]any{"collection": col, "groundTruth": gt} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), testToken) || strings.Contains(strings.ToLower(string(b)), "authorization") {
			t.Fatalf("%s contains credential material", name)
		}
	}
	for _, rq := range r.g.recorded() {
		if rq.authorization != "Bearer "+testToken {
			t.Fatalf("%s %s without bearer token", rq.method, rq.requestURI)
		}
	}
}

func TestHistoryEvidence(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	rc := recipe()
	rc.IncludeHistory = true
	col, err := r.p.Collect(context.Background(), gt, rc, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if got := col.Telemetry.APIMeta["history"]; !strings.HasPrefix(got, "0 history record(s)") {
		t.Fatalf("history meta %q", got)
	}
	// A change after seeding shows up as a history record (evidence only: the verdict is unchanged).
	r.g.set(func(g *fakeGmail) { g.nextHistory("external-change") })
	col, err = r.p.Collect(context.Background(), gt, rc, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if got := col.Telemetry.APIMeta["history"]; !strings.HasPrefix(got, "1 history record(s)") {
		t.Fatalf("history meta %q", got)
	}
	if res := reconcileAll(gt, col); res.Verdict != reconcile.Pass {
		t.Fatalf("verdict %s", res.Verdict)
	}
	// An expired startHistoryId (404) is recorded, not fatal.
	r.g.set(func(g *fakeGmail) { g.minHist = g.history + 1 })
	col, err = r.p.Collect(context.Background(), gt, rc, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if got := col.Telemetry.APIMeta["history"]; !strings.Contains(got, "HTTP 404") {
		t.Fatalf("history meta %q", got)
	}
	gt2 := *gt
	gt2.Meta = map[string]string{}
	col, err = r.p.Collect(context.Background(), &gt2, rc, r.store)
	if err != nil || !strings.HasPrefix(col.Telemetry.APIMeta["history"], "not available") {
		t.Fatalf("err %v meta %q", err, col.Telemetry.APIMeta["history"])
	}
}

// Unsupported plans are rejected before any request, with every problem listed.
func TestSeedRejectsUnsupportedPlan(t *testing.T) {
	msgFields := func(key string, extra map[string]string) map[string]string {
		f := map[string]string{fMessageID: "[EM1-abcdef01-" + key + "]", fFrom: "a@example.test", fSentAt: "2026-06-01T12:00:00Z", fSubject: "s"}
		for k, v := range extra {
			f[k] = v
		}
		return f
	}
	x := &fixture.Expanded{
		Metadata:   fixture.Metadata{Name: "bad", Version: "1.0.0", Provider: "m365", EvidenceType: "mail"},
		SourceHash: strings.Repeat("ab", 32),
		Blobs:      map[string]string{"big": strings.Repeat("x", MaxMessageBytes)},
		Steps: []fixture.Step{
			{Seq: 0, Action: "createContainer", Container: "inbox", Kind: "mail.folder", Name: "In/box"},
			{Seq: 1, Action: "create", Container: "inbox", Key: "m1", Kind: "mail.message", Fields: msgFields("m1", map[string]string{fReceivedAt: "2026-06-01T12:00:00Z"})},
			{Seq: 2, Action: "edit", Key: "m1", Kind: "mail.message", Fields: map[string]string{fSubject: "x"}},
			{Seq: 3, Action: "react", Key: "m1", Kind: "mail.message"},
			{Seq: 4, Action: "create", Container: "inbox", Key: "r1", Kind: "mail.message", Parent: "m1", Fields: msgFields("r1", map[string]string{fSubject: "Re: s"})},
			{Seq: 5, Action: "create", Container: "inbox", Key: "m2", Kind: "mail.message", Fields: map[string]string{
				fMessageID: "not-a-marker", fFrom: "Alice <a@example.test>", fSentAt: "2026-06-01T12:00:00.5Z", fSubject: "bad\x07subject", fTo: `["x"]`,
			}, Children: []model.Item{
				{Key: "a1", Kind: "mail.attachment", Fields: map[string]string{"name": "naïve.txt", "contentType": "Text/Plain; charset=x", "sha256": "missing"}},
				{Key: "v1", Kind: "file.version", Fields: map[string]string{}},
			}},
			{Seq: 5, Action: "create", Container: "inbox", Key: "m4", Kind: "mail.message", Fields: msgFields("m4", nil), Children: []model.Item{
				{Key: "a2", Kind: "mail.attachment", Fields: map[string]string{"name": "big.bin", "contentType": "application/octet-stream", "sha256": "big"}},
			}},
			{Seq: 6, Action: "create", Container: "inbox", Key: "m3", Kind: "mail.message", Fields: map[string]string{fMessageID: "[EM1-abcdef01-m3]"}},
			{Seq: 7, Action: "delete", Key: "m1", Kind: "mail.message"},
			{Seq: 8, Action: "move", Key: "m1", Kind: "mail.message", Container: "inbox"},
			{Seq: 9, Action: "create", Container: "inbox", Key: "r2", Kind: "mail.message", Parent: "m1", Fields: msgFields("r2", nil)},
			{Seq: 10, Action: "create", Container: "inbox", Key: "c1", Kind: "chat.message"},
		},
		Items: []model.Item{{Key: "m1", Deleted: true}, {Key: "r1", Parent: "m1"}},
	}
	r := newRig(t)
	_, err := r.p.Seed(context.Background(), x, r.store)
	var ue *UnsupportedError
	if !errors.As(err, &ue) {
		t.Fatalf("err = %v", err)
	}
	msg := err.Error()
	for _, want := range []string{
		`metadata.provider is "m365"`, `container kind "mail.folder"`, "must not contain '/'", `field "receivedAt" is server-assigned`,
		"cannot be edited", `lifecycle operation "react"`, "Subject headers must match", "not an EvidenceMesh marker",
		"bare ASCII address", "whole-second", "control characters", "needs inline content", "printable ASCII", "lower-case type/subtype",
		"inserts at most", `kind "file.version"`, "sentAt is required", "from is required", "operation on a trashed message",
		"parent \"m1\" is trashed", "ends deleted", `kind "chat.message"`,
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error does not mention %s:\n%s", want, msg)
		}
	}
	if n := len(r.g.recorded()); n != 0 {
		t.Fatalf("%d requests made before rejecting the plan", n)
	}
	r.p.Mailbox = ""
	if _, err := r.p.Seed(context.Background(), loadCore(t), r.store); err == nil {
		t.Fatal("seed without mailbox accepted")
	}
}

func TestCollectRejectsBadRecipe(t *testing.T) {
	r := newRig(t)
	gt := &provider.GroundTruth{ContainerIDs: map[string]string{}}
	for _, rc := range []provider.Recipe{
		{Method: MethodList, PageSize: 0}, {Method: MethodList, PageSize: MaxPageSize + 1}, {Method: "delta", PageSize: 10},
	} {
		if _, err := r.p.Collect(context.Background(), gt, rc, r.store); err == nil {
			t.Errorf("recipe %+v accepted", rc)
		}
	}
	if _, err := r.p.Collect(context.Background(), gt, recipe(), nil); err == nil {
		t.Error("nil store accepted")
	}
	rc := recipe()
	rc.Containers = []string{"nope"}
	if _, err := r.p.Collect(context.Background(), gt, rc, r.store); err == nil || !strings.Contains(err.Error(), "unknown container") {
		t.Errorf("err = %v", err)
	}
}

// The provider-neutral item defect suite, applied to a real Gmail collection, must detect ≥95% of
// injected defects with no control false alarms.
func TestItemDefectSuite(t *testing.T) {
	for _, method := range []string{MethodList, MethodListRaw} {
		t.Run(method, func(t *testing.T) {
			r := newRig(t)
			gt := r.seed(t)
			rc := recipe()
			rc.Method = method
			clean, err := r.p.Collect(context.Background(), gt, rc, r.store)
			if err != nil {
				t.Fatal(err)
			}
			rep := faults.Summarise(faults.RunItemSuite("gmail-messages-core", gt, clean, 5))
			t.Log("\n" + rep.Markdown())
			if rep.DetectionRate < 0.95 {
				t.Fatalf("detection rate %.2f%% < 95%%", 100*rep.DetectionRate)
			}
			if rep.FalseAlarms > 0 {
				t.Fatalf("%d control false alarms", rep.FalseAlarms)
			}
		})
	}
}

// The shared transport defect suite, driven through the Gmail collector with Gmail-shaped list
// responses ("messages", "nextPageToken"): dropped pages and items are detected, a pagination loop
// is refused, and throttling with or without Retry-After raises nothing but XPORT-001.
func TestTransportDefectSuite(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	clean, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
	if err != nil {
		t.Fatal(err)
	}
	opts := reconcile.Options{Limitations: Limitations()}
	if res := reconcile.Reconcile(gt, clean, opts); res.Verdict != reconcile.Pass {
		logFindings(t, res)
		t.Fatalf("clean collection: %s", res.Verdict)
	}
	trials, err := faults.RunTransportSuite("gmail-messages-core", gt, clean, faults.GmailShape, opts,
		func(w provider.TransportWrapper) (*provider.Collection, error) {
			p := *r.p
			p.Client = &http.Client{Transport: w(r.hs.Client().Transport)}
			return p.Collect(context.Background(), gt, recipe(), r.store)
		})
	if err != nil {
		t.Fatal(err)
	}
	rep := faults.Summarise(trials)
	t.Log("\n" + rep.Markdown())
	ran := map[string]bool{}
	for _, tr := range trials {
		ran[tr.Defect] = true
	}
	for _, d := range faults.TransportDefects() {
		if !ran[d.ID] {
			t.Errorf("defect %s had no effect on the Gmail fixture", d.ID)
		}
	}
	if rep.DetectionRate < 1 {
		t.Errorf("detection rate %.2f%%, want 100%%", 100*rep.DetectionRate)
	}
	if rep.FalseAlarms > 0 {
		t.Errorf("%d control false alarms", rep.FalseAlarms)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	backoffs := 0
	for _, d := range r.sleeps {
		if d >= 100*time.Millisecond {
			backoffs++
		}
	}
	if backoffs < 2 {
		t.Errorf("sleeps %v: the 429s without Retry-After did not back off", r.sleeps)
	}
}

// standalone serves fixed responses: profile and label reads succeed, list calls go to h.
func standalone(t *testing.T, h http.HandlerFunc) *Provider {
	t.Helper()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/profile"):
			_, _ = io.WriteString(w, `{"historyId":"1"}`)
		case strings.Contains(r.URL.Path, "/labels/"):
			_, _ = io.WriteString(w, `{"id":"L1","messagesTotal":0}`)
		default:
			h(w, r)
		}
	}))
	t.Cleanup(hs.Close)
	p := New(hs.URL, testMailbox, TokenFunc(func(context.Context) (string, error) { return testToken, nil }))
	p.Client = hs.Client()
	p.Sleep = func(context.Context, time.Duration) error { return nil }
	return p
}

func TestRepeatedPageTokenStops(t *testing.T) {
	p := standalone(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"nextPageToken":"A"}`)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	gt := &provider.GroundTruth{ContainerIDs: map[string]string{"inbox": "L1"}}
	_, err := p.Collect(ctx, gt, recipe(), capture.NewMemory())
	if err == nil || !strings.Contains(err.Error(), "pagination loop") {
		t.Fatalf("err = %v, want pagination-loop error", err)
	}
}

func TestMalformedResponsesAreErrors(t *testing.T) {
	gt := &provider.GroundTruth{ContainerIDs: map[string]string{"inbox": "L1"}}
	for name, h := range map[string]http.HandlerFunc{
		"list not json": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `nope`) },
		"get not json": func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/messages") {
				_, _ = io.WriteString(w, `{"messages":[{"id":"m1"}]}`)
				return
			}
			_, _ = io.WriteString(w, `nope`)
		},
		"bad body data": func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/messages") {
				_, _ = io.WriteString(w, `{"messages":[{"id":"m1"}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"m1","payload":{"mimeType":"text/plain","body":{"data":"!!"}}}`)
		},
		"bad raw": func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/messages") {
				_, _ = io.WriteString(w, `{"messages":[{"id":"m1"}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"m1","raw":"!!"}`)
		},
		"server error": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `<html>bad gateway</html>`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := standalone(t, h)
			p.MaxRetries = 1
			rc := recipe()
			if name == "bad raw" {
				rc.Method = MethodListRaw
			}
			if _, err := p.Collect(context.Background(), gt, rc, capture.NewMemory()); err == nil {
				t.Fatal("malformed response accepted")
			}
		})
	}
}

func TestOversizeResponseIsAnError(t *testing.T) {
	old := maxResponseBytes
	maxResponseBytes = 1024
	t.Cleanup(func() { maxResponseBytes = old })
	p := standalone(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("x"), 2048))
	})
	_, err := p.send(context.Background(), provider.RoleCollect, http.MethodGet, p.BaseURL+"/gmail/v1/users/x/messages", nil, "")
	if err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("err = %v, want refusal to record a truncated body", err)
	}
}

func TestMIMERoundTrip(t *testing.T) {
	subj := "  Ünïcödé — 合同 ✅ שלום " + strings.Repeat("long ", 30)
	raw := buildMessage(outMessage{messageID: "<EM1-0123abcd-k@evidencemesh.invalid>", from: "a@example.test",
		to: []string{"b@example.test", "c@example.test"}, subject: &subj, body: "line1\r\nline2 ü",
		date:      time.Date(2026, 3, 29, 0, 59, 59, 0, time.UTC),
		inReplyTo: "<p@x>", references: "<p@x>",
		atts: []outAttachment{{name: "a.csv", contentType: "text/csv", content: []byte("q,r\n")}, {name: "e.bin", contentType: "application/octet-stream"}}})
	pr, err := parseRaw(raw)
	if err != nil {
		t.Fatal(err)
	}
	f, marker, irt := headerFields(func(n string) (string, bool) {
		v := pr.header.Get(n)
		return v, v != ""
	})
	if f[fSubject] != subj || f[fFrom] != "a@example.test" || f[fTo] != `["b@example.test","c@example.test"]` ||
		f[fSentAt] != "2026-03-29T00:59:59Z" || f[fMessageID] != "[EM1-0123abcd-k]" || marker != "EM1-0123abcd-k" || irt != "<p@x>" {
		t.Fatalf("fields %v marker %q irt %q", f, marker, irt)
	}
	if pr.body == nil || *pr.body != "line1\r\nline2 ü" || len(pr.atts) != 2 || string(pr.atts[0].content) != "q,r\n" || pr.atts[0].path != "2" || len(pr.atts[1].content) != 0 {
		t.Fatalf("body %v atts %+v", pr.body, pr.atts)
	}
	for _, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Fatal("header or body line longer than RFC 5322 allows")
		}
	}
	// Quoted-printable, nested multipart, name= in Content-Type, unparsable headers kept raw.
	other := "From: not an address\r\nTo: also bad\r\nDate: yesterday\r\nMessage-ID: <x@y>\r\nSubject: =?bogus?Q?x?=\r\n" +
		"Content-Type: multipart/mixed; boundary=b1\r\n\r\n--b1\r\nContent-Type: multipart/alternative; boundary=b2\r\n\r\n" +
		"--b2\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nGr=C3=BC=C3=9Fe\r\n--b2--\r\n" +
		"--b1\r\nContent-Type: application/pdf; name=r.pdf\r\n\r\n%PDF\r\n--b1--\r\n"
	pr, err = parseRaw([]byte(other))
	if err != nil {
		t.Fatal(err)
	}
	f, marker, _ = headerFields(func(n string) (string, bool) { v := pr.header.Get(n); return v, v != "" })
	if f[fFrom] != "not an address" || f[fTo] != `["also bad"]` || f[fSentAt] != "yesterday" || f[fMessageID] != "<x@y>" || marker != "" ||
		f[fSubject] != "=?bogus?Q?x?=" || *pr.body != "Grüße" || pr.atts[0].filename != "r.pdf" || pr.atts[0].path != "2" {
		t.Fatalf("fields %v body %q atts %+v", f, *pr.body, pr.atts)
	}
	if _, err := parseRaw([]byte("no headers")); err == nil {
		t.Fatal("garbage parsed")
	}
	var deep strings.Builder
	deep.WriteString("From: a@b\r\n")
	for i := 0; i < maxMIMEDepth+2; i++ {
		deep.WriteString(fmt.Sprintf("Content-Type: multipart/mixed; boundary=b%d\r\n\r\n--b%d\r\n", i, i))
	}
	if _, err := parseRaw([]byte(deep.String())); err == nil {
		t.Fatal("deep nesting accepted")
	}
	for _, s := range []string{"aGk", "aGk=", "aGk%"} {
		b, err := decodeBase64URL(s)
		if (s == "aGk%") != (err != nil) || (err == nil && string(b) != "hi") {
			t.Fatalf("%q → %q %v", s, b, err)
		}
	}
}

func TestErrorDescriptions(t *testing.T) {
	ex := &exchange{status: 403, body: []byte(`{"error":{"errors":[{"domain":"usageLimits","reason":"rateLimitExceeded","message":"Rate Limit Exceeded"}],"code":403,"message":"Rate Limit Exceeded\nsecond line"}}`)}
	if !rateLimited(ex) || describeError(ex) != "HTTP 403 rateLimitExceeded: Rate Limit Exceeded" {
		t.Fatalf("%v %q", rateLimited(ex), describeError(ex))
	}
	ex = &exchange{status: 403, body: []byte(`{"error":{"errors":[{"reason":"domainPolicy"}],"code":403,"message":"The domain administrators have disabled Gmail apps."}}`)}
	if rateLimited(ex) {
		t.Fatal("domainPolicy treated as a rate limit")
	}
	if got := describeError(&exchange{status: 502, body: []byte("<html>")}); got != "HTTP 502" {
		t.Fatal(got)
	}
	if clip(strings.Repeat("x", 300), 200) == strings.Repeat("x", 300) {
		t.Fatal("clip")
	}
	p := &Provider{}
	h := http.Header{}
	h.Set("Retry-After", time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat))
	if d := p.retryDelay(h, 1); d != 0 {
		t.Fatalf("past HTTP-date Retry-After gave %s", d)
	}
	h.Set("Retry-After", "soon")
	if d := p.retryDelay(h, 1); d != 0 {
		t.Fatalf("unusable Retry-After without Backoff gave %s", d)
	}
	if DefaultBackoff(1) != time.Second || DefaultBackoff(3) != 4*time.Second || DefaultBackoff(20) != 32*time.Second {
		t.Fatal("DefaultBackoff")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := p.sleep(ctx, time.Hour); err == nil {
		t.Fatal("sleep ignored a cancelled context")
	}
	if err := p.sleep(context.Background(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if New(DefaultBaseURL, testMailbox, nil).Name() != Name || len(New(DefaultBaseURL, testMailbox, nil).Catalogue()) != 3 {
		t.Fatal("Name/Catalogue")
	}
}

// insert's response fields are not documented beyond "an instance of Message": when threadId is
// missing the seeder reads it with format=minimal, and replies still join their parent's thread.
func TestSeedWithoutThreadIDInInsertResponse(t *testing.T) {
	r := newRig(t)
	r.g.set(func(g *fakeGmail) { g.insertIDOnly = true })
	gt := r.seed(t)
	minimal := 0
	for _, rq := range r.g.recorded() {
		if strings.HasSuffix(rq.requestURI, "?format=minimal") {
			minimal++
		}
	}
	if minimal != 24 {
		t.Fatalf("%d format=minimal reads, want one per insert", minimal)
	}
	col, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
	if err != nil {
		t.Fatal(err)
	}
	if res := reconcileAll(gt, col); res.Verdict != reconcile.Pass {
		logFindings(t, res)
		t.Fatalf("verdict %s", res.Verdict)
	}
}

// A redirect is never followed: the bearer token must not reach the redirect target, and the
// 3xx is an error, not an empty page.
func TestRedirectNotFollowed(t *testing.T) {
	var leaked bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("Authorization") != ""
		_, _ = w.Write([]byte(`{"messages":[]}`))
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer origin.Close()
	p := New(origin.URL, testMailbox, TokenFunc(func(context.Context) (string, error) { return testToken, nil }))
	ex, err := p.send(context.Background(), provider.RoleCollect, http.MethodGet, origin.URL+"/gmail/v1/users/x/messages", nil, "")
	if err == nil && ex.status != http.StatusFound {
		t.Fatalf("redirect followed: status %d", ex.status)
	}
	if leaked {
		t.Fatal("token sent to the redirect target")
	}
}
