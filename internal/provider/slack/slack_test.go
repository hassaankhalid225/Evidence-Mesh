package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

// Dummy tokens for the fake (not credentials). They must never appear in any capture, request
// record or ground truth.
const (
	testSeedToken    = "xoxp-fake-SEED-NOT-A-SECRET-41c2"
	testCollectToken = "xoxb-fake-COLLECT-NOT-A-SECRET-9d7e"
	testChannel      = "C0FAKETEST1"
	testContainer    = "test-channel"
)

type rig struct {
	f       *fakeSlack
	api     *httptest.Server
	files   *httptest.Server
	p       *Provider
	store   *capture.Memory
	mu      sync.Mutex
	sleeps  []time.Duration
	fileURL *url.URL
}

func newRig(t *testing.T) *rig {
	t.Helper()
	f := newFakeSlack(testSeedToken, testCollectToken, testChannel)
	api := httptest.NewServer(f.apiHandler())
	files := httptest.NewServer(f.fileHandler())
	t.Cleanup(api.Close)
	t.Cleanup(files.Close)
	f.apiBase, f.fileBase = api.URL+"/api", files.URL
	fu, _ := url.Parse(files.URL)
	r := &rig{f: f, api: api, files: files, store: capture.NewMemory(), fileURL: fu}
	p := New(api.URL+"/api", map[string]string{testContainer: testChannel},
		TokenFunc(func(context.Context) (string, error) { return testSeedToken, nil }),
		TokenFunc(func(context.Context) (string, error) { return testCollectToken, nil }))
	p.Client = api.Client()
	p.FileHosts = []string{fu.Host}
	p.Workspace = "fake-workspace"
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

func (r *rig) resetSleeps() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sleeps = nil
}

func (r *rig) sleepsCopy() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Duration(nil), r.sleeps...)
}

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

func loadCore(t *testing.T) *fixture.Expanded {
	t.Helper()
	s, err := fixture.LoadFile(filepath.Join(repoRoot(), "fixtures", "slack", "slack-messages-core.yaml"))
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
	return provider.Recipe{Name: "slack-history", Provider: Name, EvidenceType: "chat", Method: "history",
		PageSize: 3, DownloadContent: true}
}

func (r *rig) seed(t *testing.T) *provider.GroundTruth {
	t.Helper()
	gt, err := r.p.Seed(context.Background(), loadCore(t), r.store)
	if err != nil {
		t.Fatal(err)
	}
	r.resetSleeps()
	return gt
}

func (r *rig) collect(t *testing.T, gt *provider.GroundTruth, rc provider.Recipe) *provider.Collection {
	t.Helper()
	col, err := r.p.Collect(context.Background(), gt, rc, r.store)
	if err != nil {
		t.Fatal(err)
	}
	return col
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

// liveItems: 22 live top-level messages + 3 live replies.
const liveItems = 25

func TestFixtureLoadsAndExpands(t *testing.T) {
	x := loadCore(t)
	if err := Validate(x); err != nil {
		t.Fatal(err)
	}
	if x.Metadata.Provider != Name {
		t.Fatalf("provider %q", x.Metadata.Provider)
	}
	// 9 hand-written top-level messages + 4 replies + 14 generated.
	if got, want := len(x.Items), 9+4+14; got != want {
		t.Fatalf("expanded %d items, want %d", got, want)
	}
	live, children := 0, 0
	for _, it := range x.Items {
		if !it.Deleted {
			live++
			children += len(it.Children)
		}
	}
	if live != liveItems || children != 3 {
		t.Fatalf("live %d children %d", live, children)
	}
	if again := loadCore(t); again.ExpectedHash != x.ExpectedHash {
		t.Fatal("expansion is not deterministic")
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
			if (f.Mode == model.Captured || f.Mode == model.Ignore) && f.Settable {
				t.Errorf("%s.%s: captured/ignored fields must not be settable", kind, f.Name)
			}
		}
	}
	msg := Catalogue()["chat.message"]
	if !msg.Observability.EditFlag || msg.Observability.EditHistory || msg.Observability.DeletedVisible {
		t.Error("Slack documents an edited property, no original text and no deleted messages in history")
	}
	for _, op := range []string{"restore", "move", "addVersion"} {
		if msg.AllowsOp(op) {
			t.Errorf("%s is not a documented Slack Web API message operation", op)
		}
	}
	if msg.ListOrder != model.ListOrderUnspecified {
		t.Error("page sizes are not guaranteed, so no page-boundary claim may be made")
	}
	ls := Limitations()
	if ls == nil {
		t.Fatal("Limitations must be an explicit (empty) list")
	}
	for _, l := range ls {
		if _, ok := reconcile.RuleByID(l.Rule); !ok || l.Provider != Name || !strings.HasPrefix(l.Source, "https://docs.slack.dev/") {
			t.Errorf("%s: incomplete limitation %+v", l.ID, l)
		}
	}
}

// Seed + collect + reconcile against the contract fake: PASS with zero findings.
func TestRoundTripPass(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	col := r.collect(t, gt, recipe())
	res := reconcileAll(gt, col)
	if res.Verdict != reconcile.Pass || len(res.Findings) != 0 {
		logFindings(t, res)
		t.Fatalf("verdict %s with %d findings", res.Verdict, len(res.Findings))
	}
	if res.Stats.ExpectedItems != liveItems || res.Stats.MatchedItems != liveItems || res.Stats.MatchedChildren != 3 {
		t.Fatalf("stats %+v", res.Stats)
	}
	meta := col.Telemetry.APIMeta
	if col.PageSize != 3 || meta["pageSizeDeviates"] != "false" || meta["windowOldest."+testContainer] == "" {
		t.Fatalf("page size %d meta %v", col.PageSize, meta)
	}
	if meta["replyCountMismatch"] != "" || meta["hasMoreWithoutCursor"] != "" {
		t.Fatalf("unexpected evidence notes: %v", meta)
	}
	// The thread has 3 live replies and is read with limit 3 (parent + 2, then 1): paging covered.
	pages := 0
	for _, rec := range col.Telemetry.Requests {
		if strings.Contains(rec.Endpoint, "conversations.replies") {
			pages++
		}
	}
	if pages != 2 {
		t.Fatalf("thread read in %d pages, want 2", pages)
	}
	edited := 0
	for _, it := range col.Items {
		if it.Edited {
			edited++
		}
	}
	if edited != 3 {
		t.Fatalf("%d items flagged edited, want 3", edited)
	}
}

// Message files carry no inline content: without DownloadContent the hash cannot be computed and
// reconciliation reports it (FIELD-001), rather than the collector inventing one from "size".
func TestDownloadOffReportsMissingHash(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	rc := recipe()
	rc.DownloadContent = false
	col := r.collect(t, gt, rc)
	res := reconcileAll(gt, col)
	if res.Verdict != reconcile.Fail || res.Stats.FindingsByRule["FIELD-001"] != 2 || len(res.Findings) != 2 {
		logFindings(t, res)
		t.Fatalf("verdict %s; want FAIL with FIELD-001 on sha256 and size only", res.Verdict)
	}
	for _, f := range res.Findings {
		if f.ChildKey != "f-csv" {
			t.Fatalf("finding on %s", f.ChildKey)
		}
	}
	if col.Telemetry.APIMeta["downloadContent"] == "" {
		t.Fatal("download-off not recorded")
	}
}

func TestGroundTruthCapturesServerValues(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	byKey := map[string]model.Item{}
	for _, it := range gt.Items {
		byKey[it.Key] = it
	}
	plain := byKey["m-plain"]
	if !strings.HasPrefix(plain.ProviderID, testChannel+"/") || plain.Fields[fAuthor] != fakeSeedUser || plain.Fields[fPostedAt] == "" {
		t.Fatalf("captured fields missing: %s %+v", plain.ProviderID, plain.Fields)
	}
	if _, prec, err := model.ParseTime(plain.Fields[fPostedAt]); err != nil || prec != 1 {
		t.Fatalf("postedAt %q: precision %d err %v (ts has microseconds)", plain.Fields[fPostedAt], prec, err)
	}
	if del := byKey["m-deleted"]; !del.Deleted || del.Fields[fAuthor] != "" {
		t.Fatalf("deleted item: %+v", del)
	}
	if f := byKey["m-file"].Children[0]; f.ProviderID == "" || !strings.HasPrefix(f.ProviderID, "F") {
		t.Fatalf("file child provider ID %q", f.ProviderID)
	}
	if rc := byKey["m-reacted"]; len(rc.Children) != 1 || rc.Children[0].ProviderID != "white_check_mark" {
		t.Fatalf("reacted children %+v", rc.Children)
	}
	if rep := byKey["m-reply"]; rep.Parent != "m-thread-root" || rep.Container != testContainer {
		t.Fatalf("reply %+v", rep)
	}
	if gt.ContainerIDs[testContainer] != testChannel || gt.Meta["channelName."+testContainer] != "em-evidence-test" {
		t.Fatalf("container %v meta %v", gt.ContainerIDs, gt.Meta)
	}
	// The window starts at the first seeded top-level message (m-plain).
	if gt.Meta[MetaOldestPrefix+testContainer] != strings.TrimPrefix(plain.ProviderID, testChannel+"/") {
		t.Fatalf("oldest %q, first message %q", gt.Meta[MetaOldestPrefix+testContainer], plain.ProviderID)
	}
}

// What goes over the wire when seeding: escaped text, parse=none, unfurls off, form-encoded POSTs,
// GETs without a body, uploads without a token, pacing between posts.
func TestSeedWireFormat(t *testing.T) {
	r := newRig(t)
	if _, err := r.p.Seed(context.Background(), loadCore(t), r.store); err != nil {
		t.Fatal(err)
	}
	posts := 0
	for _, req := range r.f.recorded() {
		switch {
		case strings.HasSuffix(req.path, "/chat.postMessage"):
			posts++
			if req.form.Get("parse") != "none" || req.form.Get("unfurl_links") != "false" || req.form.Get("unfurl_media") != "false" {
				t.Fatalf("postMessage args %v", req.form)
			}
			if strings.Contains(req.form.Get("text"), "Price") && !strings.Contains(req.form.Get("text"), "Price &lt; 100 &amp; margin &gt; 5%") {
				t.Fatalf("text not escaped: %q", req.form.Get("text"))
			}
		case strings.HasSuffix(req.path, "/chat.update"):
			if req.form.Get("parse") != "none" {
				t.Fatal("chat.update must resend parse=none (it defaults to client)")
			}
		case strings.HasPrefix(req.path, "/upload/v1/"):
			if req.authorization != "" {
				t.Fatal("token sent to the upload URL")
			}
			if req.contentType != "application/octet-stream" || req.bodyLen != len("q,rev\n1,100\n2,140\n") {
				t.Fatalf("upload %+v", req)
			}
		}
		if req.method == http.MethodGet && req.bodyLen != 0 {
			t.Fatalf("GET %s with a body", req.path)
		}
		if req.method == http.MethodPost && strings.HasPrefix(req.path, "/api/") && !strings.HasPrefix(req.contentType, "application/x-www-form-urlencoded") {
			t.Fatalf("POST %s content type %q", req.path, req.contentType)
		}
		if strings.Contains(req.rawQuery, "token") {
			t.Fatal("token in query string")
		}
	}
	// 22 top-level posts (incl. m-deleted, excl. the file message) + 4 replies = 26 postMessage
	// calls; with the file share, 27 message-creating calls → 26 pauses of PostInterval.
	if posts != 26 {
		t.Fatalf("%d postMessage calls", posts)
	}
	pauses := 0
	for _, d := range r.sleepsCopy() {
		if d == time.Second {
			pauses++
		}
	}
	if pauses != 26 {
		t.Fatalf("%d post pauses, want 26", pauses)
	}
	// Stored text keeps the entities; the canonical (collected) text is decoded.
	r.f.set(func(f *fakeSlack) {
		found := false
		for _, m := range f.channels[testChannel].msgs {
			if strings.HasPrefix(m.text, "Price &lt; 100 &amp; margin &gt; 5%") {
				found = true
			}
		}
		if !found {
			t.Error("escaped text not stored")
		}
	})
}

func TestInjectedFaultsAreDetected(t *testing.T) {
	cases := []struct {
		name   string
		inject func(f *fakeSlack)
		rules  []string
	}{
		// COMP-005 is not expected: page sizes are not guaranteed (ListOrderUnspecified).
		{"drop-last-of-page", func(f *fakeSlack) { f.dropLastOfPage = true }, []string{"COMP-001"}},
		{"truncate-text", func(f *fakeSlack) { f.truncateTextAt = 12 }, []string{"MEAN-001"}},
		{"strip-reactions", func(f *fakeSlack) { f.stripReactions = true }, []string{"COMP-004"}},
		{"strip-files", func(f *fakeSlack) { f.stripFiles = true }, []string{"COMP-004"}},
		{"hide-replies", func(f *fakeSlack) { f.hideReplies = true }, []string{"COMP-001"}},
		{"drop-edit-flag", func(f *fakeSlack) { f.dropEditFlag = true }, []string{"MEAN-002"}},
		{"corrupt-download", func(f *fakeSlack) { f.corruptDownloads = true }, []string{"MEAN-004"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			gt := r.seed(t)
			r.f.set(tc.inject)
			res := reconcileAll(gt, r.collect(t, gt, recipe()))
			if res.Verdict != reconcile.Fail {
				logFindings(t, res)
				t.Fatalf("verdict %s, want FAIL", res.Verdict)
			}
			if res.Stats.FindingsByRule["COMP-005"] != 0 {
				t.Fatal("COMP-005 claimed although page boundaries are not guaranteed")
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

// Deleted messages and edits: what the API does and does not expose.
func TestDeletedAbsentEditedFlagged(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	col := r.collect(t, gt, recipe())
	byPID := map[string]model.Item{}
	for _, it := range col.Items {
		byPID[it.ProviderID] = it
	}
	for _, it := range gt.Items {
		got, ok := byPID[it.ProviderID]
		switch {
		case it.Deleted && ok:
			t.Errorf("%s: deleted message returned", it.Key)
		case !it.Deleted && !ok:
			t.Errorf("%s: live message missing", it.Key)
		case ok && got.Edited != it.Edited:
			t.Errorf("%s: edited %v, want %v", it.Key, got.Edited, it.Edited)
		case ok && len(got.History) != 0:
			t.Errorf("%s: history must be empty (original text not available)", it.Key)
		}
	}
	// A recipe asking for deleted items or history records that the API cannot provide them.
	rc := recipe()
	rc.IncludeDeleted, rc.IncludeHistory = true, true
	col = r.collect(t, gt, rc)
	if col.Telemetry.APIMeta["includeDeleted"] == "" || col.Telemetry.APIMeta["includeHistory"] == "" {
		t.Fatal("unavailable features not recorded")
	}
	if res := reconcileAll(gt, col); res.Verdict != reconcile.Pass {
		logFindings(t, res)
		t.Fatalf("verdict %s", res.Verdict)
	}
}

func TestThrottlingHonoursRetryAfter(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	r.f.set(func(f *fakeSlack) {
		f.failHistory = []fakeFail{
			{http.StatusTooManyRequests, "ratelimited", "2"}, // HTTP 429 + Retry-After (DocRateLimits)
			{http.StatusOK, "ratelimited", "1"},              // error code "ratelimited" (DocHistory errors)
			{http.StatusServiceUnavailable, "service_unavailable", ""},
			{http.StatusTooManyRequests, "ratelimited", ""}, // no Retry-After → Backoff(4th attempt)
		}
	})
	col := r.collect(t, gt, recipe())
	want := []time.Duration{2 * time.Second, time.Second, 300 * time.Millisecond, 400 * time.Millisecond}
	got := r.sleepsCopy()
	if len(got) != len(want) {
		t.Fatalf("sleeps %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sleeps %v, want %v", got, want)
		}
	}
	tel := col.Telemetry
	if tel.Throttled != 3 || tel.ServerErrors != 1 || tel.Retries != 4 {
		t.Fatalf("telemetry throttled=%d 5xx=%d retries=%d", tel.Throttled, tel.ServerErrors, tel.Retries)
	}
	captured := false
	for _, rec := range tel.Requests {
		if rec.Status == http.StatusTooManyRequests && rec.Headers["retry-after"] == "2" && rec.CaptureRef != "" {
			captured = true
		}
	}
	if !captured {
		t.Fatal("throttled response and Retry-After not recorded")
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
		r.f.set(func(f *fakeSlack) { f.failHistory = []fakeFail{{http.StatusTooManyRequests, "ratelimited", "3600"}} })
		if _, err := r.p.Collect(context.Background(), gt, recipe(), r.store); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
			t.Fatalf("err = %v", err)
		}
		if len(r.sleepsCopy()) != 0 {
			t.Fatal("must not wait beyond the limit")
		}
	})
	t.Run("retries-exhausted", func(t *testing.T) {
		r := newRig(t)
		gt := r.seed(t)
		r.p.MaxRetries = 2
		r.f.set(func(f *fakeSlack) {
			for i := 0; i < 3; i++ {
				f.failHistory = append(f.failHistory, fakeFail{http.StatusTooManyRequests, "ratelimited", "0"})
			}
		})
		_, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
		if err == nil || !strings.Contains(err.Error(), `"ratelimited"`) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("seed-write-rate-limited", func(t *testing.T) {
		r := newRig(t)
		calls := 0
		base := r.api.Client().Transport
		r.p.Client = &http.Client{Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/chat.postMessage") {
				calls++
				if calls == 1 {
					return jsonResponse(req, http.StatusTooManyRequests, `{"ok":false,"error":"ratelimited"}`, "1"), nil
				}
			}
			return base.RoundTrip(req)
		})}
		if _, err := r.p.Seed(context.Background(), loadCore(t), r.store); err != nil {
			t.Fatal(err)
		}
		if got := r.sleepsCopy(); len(got) == 0 || got[0] != time.Second {
			t.Fatalf("sleeps %v", got)
		}
	})
	t.Run("seed-write-not-retried-on-5xx", func(t *testing.T) {
		r := newRig(t)
		base := r.api.Client().Transport
		r.p.Client = &http.Client{Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/chat.postMessage") {
				return jsonResponse(req, http.StatusServiceUnavailable, `{"ok":false,"error":"service_unavailable"}`, "0"), nil
			}
			return base.RoundTrip(req)
		})}
		_, err := r.p.Seed(context.Background(), loadCore(t), r.store)
		if err == nil || !strings.Contains(err.Error(), "HTTP 503") {
			t.Fatalf("err = %v", err)
		}
	})
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResponse(req *http.Request, status int, body, retryAfter string) *http.Response {
	h := http.Header{"Content-Type": {"application/json"}}
	if retryAfter != "" {
		h.Set("Retry-After", retryAfter)
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Request: req, Header: h,
		Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}

// next_cursor is passed back exactly as returned; a cursor the fake did not issue is rejected
// (invalid_cursor), so a client that built its own cursors would fail.
func TestCursorFollowedVerbatim(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	before := len(r.f.recorded())
	r.collect(t, gt, recipe())
	issued := r.f.issued()
	used := 0
	for _, req := range r.f.recorded()[before:] {
		q, _ := url.ParseQuery(req.rawQuery)
		if c := q.Get("cursor"); c != "" {
			used++
			if !issued[c] {
				t.Fatalf("cursor %q was not issued by the fake", c)
			}
			if !strings.Contains(req.rawQuery, "%3D") {
				t.Fatalf("cursor '=' not encoded as %%3D: %s", req.rawQuery)
			}
		}
	}
	if used < 7 {
		t.Fatalf("only %d cursored requests; the fixture should need 8 history pages", used)
	}
	// Control: a made-up cursor is refused.
	req, _ := http.NewRequest(http.MethodGet, r.api.URL+"/api/conversations.history?channel="+testChannel+"&cursor=bmV4dF90czox", nil)
	req.Header.Set("Authorization", "Bearer "+testCollectToken)
	resp, err := r.api.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var env envelope
	_ = json.NewDecoder(resp.Body).Decode(&env)
	if env.OK || env.Error != "invalid_cursor" {
		t.Fatalf("made-up cursor: %+v", env)
	}
}

// Unlisted non-Marketplace apps get "at most 15 messages" per call. The collector records the
// observed page sizes; completeness is unaffected because it follows the cursor, not the count.
func TestNonMarketplaceCapRecorded(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	r.f.set(func(f *fakeSlack) { f.nonMarketplace = true })
	rc := recipe()
	rc.PageSize = 20
	col := r.collect(t, gt, rc)
	if col.Telemetry.APIMeta["pageSizeDeviates"] != "true" || col.Telemetry.APIMeta["nonFinalPageItemCounts"] != "15" {
		t.Fatalf("meta %v", col.Telemetry.APIMeta)
	}
	if res := reconcileAll(gt, col); res.Verdict != reconcile.Pass {
		logFindings(t, res)
		t.Fatalf("verdict %s", res.Verdict)
	}
}

// Tokens must never be recorded: not in captures, request records, seed log or ground truth.
func TestCredentialsNeverRecorded(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	r.f.set(func(f *fakeSlack) { f.failHistory = []fakeFail{{http.StatusTooManyRequests, "ratelimited", "0"}} })
	col := r.collect(t, gt, recipe())
	digests, err := r.store.List()
	if err != nil || len(digests) == 0 {
		t.Fatalf("captures: %d, %v", len(digests), err)
	}
	for _, tok := range []string{testSeedToken, testCollectToken} {
		for _, d := range digests {
			b, err := r.store.Get(d)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), tok) || strings.Contains(strings.ToLower(string(b)), "authorization") {
				t.Fatalf("capture %s contains credential material", d)
			}
		}
		for name, v := range map[string]any{"collection": col, "groundTruth": gt} {
			b, _ := json.Marshal(v)
			if strings.Contains(string(b), tok) || strings.Contains(strings.ToLower(string(b)), "authorization") {
				t.Fatalf("%s contains credential material", name)
			}
		}
	}
	// Least privilege in practice: the collector token is only ever sent on reads, the seed token
	// never reaches the file host.
	for _, req := range r.f.recorded() {
		if req.authorization == "Bearer "+testCollectToken && req.method != http.MethodGet {
			t.Fatalf("collector token used for %s %s", req.method, req.path)
		}
		if req.host == r.fileURL.Host && req.authorization == "Bearer "+testSeedToken {
			t.Fatalf("seed token sent to the file host (%s)", req.path)
		}
	}
}

// The token is never sent to a host other than the Web API origin or an allow-listed file host,
// never over plain http to a public host, never to a remote (external) file, never on a redirect.
func TestTokenNeverSentElsewhere(t *testing.T) {
	calls := 0
	tok := TokenFunc(func(context.Context) (string, error) { calls++; return testCollectToken, nil })
	p := New("http://slack.example/api", nil, tok, tok)
	if _, err := p.callAPI(context.Background(), provider.RoleCollect, tok, http.MethodGet, "conversations.history", nil); err == nil || !strings.Contains(err.Error(), "https required") {
		t.Fatalf("plain http: err = %v", err)
	}
	p = New(DefaultBaseURL, nil, tok, tok)
	for _, raw := range []string{"https://files.slack.com.example.com/x", "https://evil.example/files-pri/T-F/download/a", "http://files.slack.com/x"} {
		if _, err := p.download(context.Background(), raw); err == nil {
			t.Fatalf("download of %s allowed", raw)
		}
	}
	if calls != 0 {
		t.Fatal("token requested for a refused destination")
	}
	if _, err := p.allowedFileURL("https://FILES.slack.com/files-pri/T-F/download/a"); err != nil {
		t.Fatalf("documented file host refused: %v", err)
	}
	for _, h := range []string{"localhost", "127.0.0.1", "::1"} {
		if !isLoopback(h) {
			t.Errorf("%s not loopback", h)
		}
	}

	// Remote files are listed but never downloaded with a token.
	r := newRig(t)
	c := &collector{p: r.p, r: recipe(), store: r.store, col: &provider.Collection{Telemetry: provider.Telemetry{APIMeta: map[string]string{}}}}
	name := "remote.pdf"
	it, err := c.file(context.Background(), wFile{ID: "F1", Name: &name, Mode: "external", IsExternal: true, URLPrivate: "https://evil.example/x"}, "c", "", 0)
	if err != nil || it.Fields["downloadSkipped"] != "remote file" || it.Fields["sha256"] != "" {
		t.Fatalf("remote file: %+v %v", it.Fields, err)
	}
	it, err = c.file(context.Background(), wFile{ID: "F2", Name: &name, Mode: "hosted"}, "c", "", 0)
	if err != nil || it.Fields["downloadSkipped"] != "no url_private" {
		t.Fatalf("no url: %+v %v", it.Fields, err)
	}

	// A redirect is not followed: the 302 is returned and the download fails.
	redirects := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/elsewhere" {
			t.Error("redirect followed")
		}
		http.Redirect(w, req, "/elsewhere", http.StatusFound)
	}))
	defer redirects.Close()
	ru, _ := url.Parse(redirects.URL)
	p = New(DefaultBaseURL, nil, tok, tok)
	p.Client, p.FileHosts = redirects.Client(), []string{ru.Host}
	c = &collector{p: p, r: recipe(), store: capture.NewMemory(), col: &provider.Collection{Telemetry: provider.Telemetry{APIMeta: map[string]string{}}}}
	if _, err := c.file(context.Background(), wFile{ID: "F3", Name: &name, Mode: "hosted", URLPrivateDownload: redirects.URL + "/f"}, "c", "", 0); err == nil || !strings.Contains(err.Error(), "HTTP 302") {
		t.Fatalf("redirect: err = %v", err)
	}
}

// Slack error codes are reported (code only, never the token); a collector token without the
// needed scope fails clearly.
func TestSlackErrorsAreReported(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	bad := *r.p
	bad.CollectTokens = TokenFunc(func(context.Context) (string, error) { return "xoxb-wrong", nil })
	_, err := bad.Collect(context.Background(), gt, recipe(), r.store)
	if err == nil || !strings.Contains(err.Error(), `"invalid_auth"`) || strings.Contains(err.Error(), "xoxb-wrong") {
		t.Fatalf("err = %v", err)
	}
	r.f.set(func(f *fakeSlack) {
		f.tokens["xoxb-noscope"] = fakeIdentity{user: fakeBotUser, bot: true, scopes: set("channels:history")}
	})
	bad.CollectTokens = TokenFunc(func(context.Context) (string, error) { return "xoxb-noscope", nil })
	if _, err = bad.Collect(context.Background(), gt, recipe(), r.store); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("download without files:read: err = %v", err)
	}
	bad.CollectTokens = TokenFunc(func(context.Context) (string, error) { return "", errors.New("vault unavailable") })
	if _, err = bad.Collect(context.Background(), gt, recipe(), r.store); err == nil || !strings.Contains(err.Error(), "token source") {
		t.Fatalf("token source error: %v", err)
	}
	// A bot that is not a member of the channel cannot read it.
	r.f.set(func(f *fakeSlack) { delete(f.channels[testChannel].members, fakeBotUser) })
	if _, err = r.p.Collect(context.Background(), gt, recipe(), r.store); err == nil || !strings.Contains(err.Error(), "not_in_channel") {
		t.Fatalf("not a member: %v", err)
	}
}

// Unsupported plans are rejected before any request, with every problem listed.
func TestSeedRejectsUnsupportedPlan(t *testing.T) {
	x := &fixture.Expanded{
		Metadata:   fixture.Metadata{Name: "sim-like", Version: "1.0.0", Provider: "sim", EvidenceType: "chat"},
		SourceHash: strings.Repeat("ab", 32),
		Blobs:      map[string]string{"h1": "one", "h2": "two"},
		Steps: []fixture.Step{
			{Seq: 0, Action: "createContainer", Container: "c", Kind: "chat.channel", Name: "c"},
			{Seq: 1, Action: "create", Container: "c", Key: "root", Kind: "chat.message", Fields: map[string]string{fText: "root"}},
			{Seq: 2, Action: "create", Container: "c", Key: "rep", Kind: "chat.message", Parent: "root", Fields: map[string]string{fText: "r"},
				Children: []model.Item{{Key: "f", Kind: "chat.file", Fields: map[string]string{"name": "a.txt", "sha256": "h1"}}}},
			{Seq: 3, Action: "create", Container: "c", Key: "rep2", Kind: "chat.message", Parent: "rep", Fields: map[string]string{fText: "r2"}},
			{Seq: 4, Action: "delete", Container: "c", Key: "root", Kind: "chat.message"},
			{Seq: 5, Action: "restore", Container: "c", Key: "root", Kind: "chat.message"},
			{Seq: 6, Action: "create", Container: "c", Key: "two", Kind: "chat.message", Fields: map[string]string{fText: strings.Repeat("<", 1500)},
				Children: []model.Item{
					{Key: "f1", Kind: "chat.file", Fields: map[string]string{"name": "a.txt", "sha256": "h1"}},
					{Key: "f2", Kind: "chat.file", Fields: map[string]string{"name": "", "sha256": "missing"}},
				}},
			{Seq: 7, Action: "edit", Container: "c", Key: "two", Kind: "chat.message", Fields: map[string]string{fText: "x"}},
			{Seq: 8, Action: "delete", Container: "c", Key: "two", Kind: "chat.message"},
			{Seq: 9, Action: "move", Container: "c", Key: "rep", Kind: "chat.message"},
			{Seq: 10, Action: "createContainer", Container: "f", Kind: "mail.folder", Name: "f"},
			{Seq: 11, Action: "create", Container: "c", Key: "doc", Kind: "file.document"},
		},
	}
	r := newRig(t)
	_, err := r.p.Seed(context.Background(), x, r.store)
	var ue *UnsupportedError
	if !errors.As(err, &ue) {
		t.Fatalf("err = %v", err)
	}
	msg := err.Error()
	for _, want := range []string{`metadata.provider is "sim"`, "files on a reply", "reply to a reply", "delete of a thread parent",
		"operation on a deleted message", `lifecycle operation "restore"`, "after escaping", "2 files on one message",
		"needs inline content", "needs a name", "edit of a file-share message", "delete of a file-share message",
		`lifecycle operation "move"`, `container kind "mail.folder"`, `kind "file.document" unsupported`} {
		if !strings.Contains(msg, want) {
			t.Errorf("error does not mention %s:\n%s", want, msg)
		}
	}
	if n := len(r.f.recorded()); n != 0 {
		t.Fatalf("%d requests made before rejecting the plan", n)
	}
}

func TestSeedChecksChannelAndConfig(t *testing.T) {
	r := newRig(t)
	x := loadCore(t)
	r.p.Channels = map[string]string{}
	if _, err := r.p.Seed(context.Background(), x, r.store); err == nil || !strings.Contains(err.Error(), "no channel ID configured") {
		t.Fatalf("err = %v", err)
	}
	r.p.Channels = map[string]string{testContainer: testChannel}
	seedTok := r.p.SeedTokens
	r.p.SeedTokens = nil
	if _, err := r.p.Seed(context.Background(), x, r.store); err == nil || !strings.Contains(err.Error(), "SeedTokens") {
		t.Fatalf("err = %v", err)
	}
	r.p.SeedTokens = seedTok
	for _, tc := range []struct {
		name              string
		private, archived bool
	}{{"private", true, false}, {"archived", false, true}} {
		r.f.set(func(f *fakeSlack) { f.addChannel("C0OTHER", tc.name, tc.private, tc.archived, fakeSeedUser) })
		r.p.Channels = map[string]string{testContainer: "C0OTHER"}
		if _, err := r.p.Seed(context.Background(), x, r.store); err == nil || !strings.Contains(err.Error(), "public, unarchived") {
			t.Fatalf("%s: err = %v", tc.name, err)
		}
	}
	r.p.Channels = map[string]string{testContainer: "C0MISSING"}
	if _, err := r.p.Seed(context.Background(), x, r.store); err == nil || !strings.Contains(err.Error(), "channel_not_found") {
		t.Fatalf("err = %v", err)
	}
}

// When files.completeUploadExternal returns only {id, title} (as in its method reference example),
// the seeder looks the share up with files.info; with no lookups allowed it fails clearly.
func TestShareLookupFallback(t *testing.T) {
	r := newRig(t)
	r.f.set(func(f *fakeSlack) { f.omitShares = true })
	gt := r.seed(t)
	infos := 0
	for _, req := range r.f.recorded() {
		if strings.HasSuffix(req.path, "/files.info") {
			infos++
		}
	}
	if infos != 1 {
		t.Fatalf("%d files.info calls", infos)
	}
	if res := reconcileAll(gt, r.collect(t, gt, recipe())); res.Verdict != reconcile.Pass {
		logFindings(t, res)
		t.Fatalf("verdict %s", res.Verdict)
	}
	r2 := newRig(t)
	r2.f.set(func(f *fakeSlack) { f.omitShares = true })
	r2.p.ShareLookups = 0
	if _, err := r2.p.Seed(context.Background(), loadCore(t), r2.store); err == nil || !strings.Contains(err.Error(), "not reported as shared") {
		t.Fatalf("err = %v", err)
	}
}

func TestCollectRejectsBadRecipe(t *testing.T) {
	r := newRig(t)
	gt := &provider.GroundTruth{ContainerIDs: map[string]string{}}
	for _, rc := range []provider.Recipe{
		{Method: "history", PageSize: 0}, {Method: "history", PageSize: MaxPageSize + 1}, {Method: "search", PageSize: 10},
	} {
		if _, err := r.p.Collect(context.Background(), gt, rc, r.store); err == nil {
			t.Errorf("recipe %+v accepted", rc)
		}
	}
	if _, err := r.p.Collect(context.Background(), gt, recipe(), nil); err == nil {
		t.Error("nil store accepted")
	}
	if _, err := r.p.Collect(context.Background(), &provider.GroundTruth{ContainerIDs: map[string]string{}}, provider.Recipe{PageSize: 3, Containers: []string{"nope"}}, r.store); err == nil {
		t.Error("unknown container accepted")
	}
	p := *r.p
	p.CollectTokens = nil
	if _, err := p.Collect(context.Background(), gt, recipe(), r.store); err == nil {
		t.Error("missing CollectTokens accepted")
	}
}

// The provider-neutral item defect suite, applied to a real Slack collection: every applicable
// defect detected, no control false alarms.
func TestItemDefectSuite(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	clean := r.collect(t, gt, recipe())
	trials := faults.RunItemSuite("slack-messages-core", gt, clean, 5)
	rep := faults.Summarise(trials)
	t.Log("\n" + rep.Markdown())
	if rep.DetectionRate < 1 {
		t.Fatalf("detection rate %.2f%% < 100%%", 100*rep.DetectionRate)
	}
	if rep.FalseAlarms > 0 {
		t.Fatalf("%d control false alarms", rep.FalseAlarms)
	}
}

// The shared transport defect suite, driven through the Slack collector with Slack-shaped
// responses: cursor dropped and first message of every page dropped are detected, a looping
// cursor is refused, and throttling with or without Retry-After raises nothing but XPORT-001.
func TestTransportDefectSuite(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	clean := r.collect(t, gt, recipe())
	opts := reconcile.Options{Limitations: Limitations()}
	if res := reconcile.Reconcile(gt, clean, opts); res.Verdict != reconcile.Pass {
		logFindings(t, res)
		t.Fatalf("clean collection: %s", res.Verdict)
	}
	var truncated *provider.Collection
	trials, err := faults.RunTransportSuite("slack-messages-core", gt, clean, faults.SlackShape, opts,
		func(w provider.TransportWrapper) (*provider.Collection, error) {
			p := *r.p
			p.Client = &http.Client{Transport: w(r.api.Client().Transport)}
			col, err := p.Collect(context.Background(), gt, recipe(), r.store)
			if err == nil && truncated == nil && len(col.Items) < len(clean.Items) && col.Telemetry.APIMeta["hasMoreWithoutCursor"] != "" {
				truncated = col
			}
			return col, err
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
			t.Errorf("defect %s had no effect on the Slack fixture", d.ID)
		}
	}
	if rep.DetectionRate < 1 {
		t.Errorf("detection rate %.2f%%, want 100%%", 100*rep.DetectionRate)
	}
	if rep.FalseAlarms > 0 {
		t.Errorf("%d control false alarms", rep.FalseAlarms)
	}
	// Dropping the cursor while has_more stays true is recorded as evidence.
	if truncated == nil {
		t.Error("x-truncate-pagination: has_more without a cursor was not recorded")
	}
	backoffs := 0
	for _, d := range r.sleepsCopy() {
		if d >= 100*time.Millisecond {
			backoffs++
		}
	}
	if backoffs < 2 {
		t.Errorf("sleeps %v: the 429s without Retry-After did not back off", r.sleepsCopy())
	}
}

// standalone serves fixed history responses.
func standalone(t *testing.T, h http.HandlerFunc) *Provider {
	t.Helper()
	hs := httptest.NewServer(h)
	t.Cleanup(hs.Close)
	tok := TokenFunc(func(context.Context) (string, error) { return testCollectToken, nil })
	p := New(hs.URL+"/api", map[string]string{"c": "C1"}, tok, tok)
	p.Client = hs.Client()
	p.Sleep = func(context.Context, time.Duration) error { return nil }
	return p
}

func TestRepeatedCursorStops(t *testing.T) {
	for _, method := range []string{"conversations.history", "conversations.replies"} {
		p := standalone(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(r.URL.Path, method) {
				_, _ = io.WriteString(w, `{"ok":true,"messages":[{"type":"message","ts":"1700000000.000100","thread_ts":"1700000000.000100","text":"x"}],"has_more":true,"response_metadata":{"next_cursor":"QQ=="}}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"messages":[{"type":"message","ts":"1700000000.000100","thread_ts":"1700000000.000100","text":"x"}],"has_more":false,"response_metadata":{"next_cursor":""}}`)
		})
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		gt := &provider.GroundTruth{ContainerIDs: map[string]string{"c": "C1"}}
		_, err := p.Collect(ctx, gt, recipe(), capture.NewMemory())
		cancel()
		if err == nil || !strings.Contains(err.Error(), "pagination loop") {
			t.Fatalf("%s: err = %v, want pagination-loop error", method, err)
		}
	}
}

// Replies returned by history (broadcasts) are not double-counted; reply_count disagreement and
// API warnings are recorded as evidence; messages without a text or with an odd ts get no field.
func TestHistoryEdgeCasesRecorded(t *testing.T) {
	p := standalone(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "conversations.replies") {
			_, _ = io.WriteString(w, `{"ok":true,"messages":[{"type":"message","ts":"1700000000.000100","thread_ts":"1700000000.000100","text":"p"}],"response_metadata":{"next_cursor":""}}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true,"warning":"superfluous_charset","messages":[`+
			`{"type":"message","ts":"1700000000.000100","thread_ts":"1700000000.000100","reply_count":2,"text":"p","user":"U1"},`+
			`{"type":"message","subtype":"thread_broadcast","ts":"1700000001.000100","thread_ts":"1700000000.000100","text":"b"},`+
			`{"type":"message","subtype":"channel_join","ts":"17x"}],"has_more":false,"response_metadata":{"next_cursor":""}}`)
	})
	gt := &provider.GroundTruth{ContainerIDs: map[string]string{"c": "C1"}}
	col, err := p.Collect(context.Background(), gt, recipe(), capture.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	m := col.Telemetry.APIMeta
	if m["historyRepliesSkipped"] != "1" || !strings.Contains(m["replyCountMismatch"], "reply_count=2 collected=0") ||
		!strings.Contains(m["warnings"], "superfluous_charset") {
		t.Fatalf("meta %v", m)
	}
	if len(col.Items) != 2 {
		t.Fatalf("%d items", len(col.Items))
	}
	odd := col.Items[1]
	if _, ok := odd.Fields[fText]; ok || odd.Fields[fPostedAt] != "" || odd.Fields["subtype"] != "channel_join" {
		t.Fatalf("odd message fields %v", odd.Fields)
	}
}

func TestOversizeResponseIsAnError(t *testing.T) {
	old := maxResponseBytes
	maxResponseBytes = 1024
	t.Cleanup(func() { maxResponseBytes = old })
	p := standalone(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(bytes.Repeat([]byte("x"), 2048)) })
	_, err := p.callAPI(context.Background(), provider.RoleCollect, p.CollectTokens, http.MethodGet, "conversations.history", url.Values{})
	if err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("err = %v, want refusal to record a truncated body", err)
	}
}

func TestTextAndTimestampConversions(t *testing.T) {
	for _, s := range []string{"", "plain", "a < b & c > d", "&lt; literal", "&amp;&amp;", "<@U123>"} {
		if got := UnescapeText(EscapeText(s)); got != s {
			t.Errorf("round trip %q → %q", s, got)
		}
	}
	if EscapeText("a<b&c>d") != "a&lt;b&amp;c&gt;d" {
		t.Error("escape")
	}
	ok := map[string]string{"1512085950.000216": "2017-11-30T23:52:30.000216Z", "0.000000": "1970-01-01T00:00:00Z"}
	for in, want := range ok {
		if got, good := tsTime(in); !good || got != want {
			t.Errorf("tsTime(%q) = %q %v, want %q", in, got, good, want)
		}
	}
	for _, in := range []string{"", "1512085950", "1512085950.216", "-1.000000", "+1.000000", "x.000000", "1.-00000", "1.0000001"} {
		if got, good := tsTime(in); good {
			t.Errorf("tsTime(%q) accepted: %q", in, got)
		}
	}
	h := http.Header{}
	p := New(DefaultBaseURL, nil, nil, nil)
	h.Set("Retry-After", time.Now().Add(-time.Minute).UTC().Format(http.TimeFormat))
	if d := p.retryDelay(h, 1); d != 0 {
		t.Errorf("past HTTP-date Retry-After: %s", d)
	}
	h.Set("Retry-After", "soon")
	if d := p.retryDelay(h, 3); d != 4*time.Second {
		t.Errorf("unusable Retry-After → backoff: %s", d)
	}
	p.Backoff = nil
	if d := p.retryDelay(h, 3); d != 0 {
		t.Errorf("no backoff: %s", d)
	}
	if p.Name() != Name || len(p.Catalogue()) != 4 {
		t.Error("name/catalogue")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := p.sleep(ctx, time.Hour); err == nil {
		t.Error("cancelled sleep returned nil")
	}
	if err := p.sleep(context.Background(), 0); err != nil {
		t.Error(err)
	}
	if clip("abcdef", 3) != "abc…" {
		t.Error("clip")
	}
	if (&exchange{status: 500}).env.Error != "" || describe(&exchange{status: 500}) != "HTTP 500" {
		t.Error("describe")
	}
}
