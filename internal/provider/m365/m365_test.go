package m365

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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
	testToken   = "fake-token-NOT-A-SECRET-7f3c9a"
	testMailbox = "evidence-test@contoso.example"
)

type rig struct {
	g     *fakeGraph
	hs    *httptest.Server
	p     *Provider
	store *capture.Memory

	mu     sync.Mutex
	sleeps []time.Duration
}

func newRig(t *testing.T) *rig {
	t.Helper()
	g := newFakeGraph(testToken, testMailbox)
	hs := httptest.NewServer(g)
	t.Cleanup(hs.Close)
	g.base = hs.URL + "/v1.0"
	r := &rig{g: g, hs: hs, store: capture.NewMemory()}
	p := New(hs.URL+"/v1.0", testMailbox, TokenFunc(func(context.Context) (string, error) { return testToken, nil }))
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
	s, err := fixture.LoadFile(filepath.Join(repoRoot(), "fixtures", "m365", "m365-mail-core.yaml"))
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
	return provider.Recipe{Name: "m365-mail-list", Provider: Name, EvidenceType: "mail", Method: "list",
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

func rulesFired(res *reconcile.Result) map[string]int { return res.Stats.FindingsByRule }

func TestFixtureLoadsAndExpands(t *testing.T) {
	x := loadCore(t)
	if err := Validate(x); err != nil {
		t.Fatal(err)
	}
	if x.Metadata.Provider != Name {
		t.Fatalf("provider %q", x.Metadata.Provider)
	}
	// 6 hand-written messages + page-edge containers of 2, 3, 4 and 2*3+1 = 7 items.
	if got, want := len(x.Items), 6+2+3+4+7; got != want {
		t.Fatalf("expanded %d items, want %d", got, want)
	}
	again := loadCore(t)
	if again.ExpectedHash != x.ExpectedHash {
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
			if f.Mode == model.Captured && f.Settable {
				t.Errorf("%s.%s: captured fields are server-assigned and must not be settable", kind, f.Name)
			}
		}
	}
	msg := Catalogue()["mail.message"]
	if msg.Observability.EditFlag || msg.Observability.EditHistory || msg.Observability.DeletedVisible {
		t.Error("Graph mail documents no edit flag, no edit history and no deleted-flag listing")
	}
	if msg.AllowsOp("restore") {
		t.Error("restore is not a documented Graph mail operation")
	}
	for _, l := range Limitations() {
		if _, ok := reconcile.RuleByID(l.Rule); !ok {
			t.Errorf("%s: unknown rule %s", l.ID, l.Rule)
		}
		if l.Provider != Name || !strings.HasPrefix(l.Source, "https://learn.microsoft.com/") || l.Reason == "" {
			t.Errorf("%s: provider/source/reason incomplete: %+v", l.ID, l)
		}
	}
}

// Seed + collect + reconcile against the contract fake: PASS with zero findings.
func TestRoundTripPass(t *testing.T) {
	for _, download := range []bool{true, false} {
		r := newRig(t)
		gt := r.seed(t)
		rc := recipe()
		rc.DownloadContent = download
		col, err := r.p.Collect(context.Background(), gt, rc, r.store)
		if err != nil {
			t.Fatal(err)
		}
		res := reconcileAll(gt, col)
		if res.Verdict != reconcile.Pass || len(res.Findings) != 0 {
			logFindings(t, res)
			t.Fatalf("download=%v: verdict %s with %d findings", download, res.Verdict, len(res.Findings))
		}
		// 22 messages seeded, one deleted → 21 expected and matched; 2 attachments.
		if res.Stats.ExpectedItems != 21 || res.Stats.MatchedItems != 21 || res.Stats.MatchedChildren != 2 {
			t.Fatalf("stats %+v", res.Stats)
		}
		if col.PageSize != 3 || col.Telemetry.APIMeta["pageSizeDeviates"] != "false" {
			t.Fatalf("page size %d meta %v", col.PageSize, col.Telemetry.APIMeta)
		}
		if got := col.Telemetry.APIMeta["preferenceApplied"]; got != `outlook.body-content-type="text"` {
			t.Fatalf("preferenceApplied %q", got)
		}
	}
}

func TestGroundTruthCapturesServerValues(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	byKey := map[string]model.Item{}
	for _, it := range gt.Items {
		byKey[it.Key] = it
	}
	plain := byKey["msg-plain"]
	if plain.ProviderID == "" || plain.Fields[fReceivedAt] == "" || plain.Fields[fIsDraft] != "true" || plain.Fields[fMessageID] == "" ||
		plain.Fields[fFrom] != testMailbox {
		t.Fatalf("captured fields missing: %+v", plain.Fields)
	}
	if _, ok := plain.Fields[fSentAt]; ok {
		t.Fatal("the fake returns sentDateTime null for drafts; ground truth must not invent a value")
	}
	for _, c := range plain.Children {
		if c.ProviderID == "" {
			t.Fatalf("attachment %s has no provider ID", c.Key)
		}
	}
	if del := byKey["msg-deleted"]; !del.Deleted || del.Fields[fReceivedAt] != "" {
		t.Fatalf("deleted item: %+v", del)
	}
	if mv := byKey["msg-moved"]; mv.Container != "archive" {
		t.Fatalf("moved item container %q", mv.Container)
	}
	// The deleted draft is in the fake's Deleted Items folder, not in a seeded folder.
	r.g.set(func(g *fakeGraph) {
		if len(g.folders[g.deleted].order) != 1 {
			t.Errorf("deleteditems holds %d messages, want 1", len(g.folders[g.deleted].order))
		}
	})
}

func TestInjectedFaultsAreDetected(t *testing.T) {
	cases := []struct {
		name   string
		inject func(g *fakeGraph)
		rules  []string
	}{
		// COMP-005 is not expected: Graph's listing order is undocumented (ListOrderUnspecified),
		// so no page-boundary claim is made; each lost message is still a COMP-001.
		{"drop-last-item-of-page", func(g *fakeGraph) { g.dropLastOfPage = true }, []string{"COMP-001", "COMP-006"}},
		{"truncate-body", func(g *fakeGraph) { g.truncateBodyAt = 10 }, []string{"MEAN-001"}},
		{"strip-attachments", func(g *fakeGraph) { g.stripAttachments = true }, []string{"COMP-004"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			gt := r.seed(t)
			r.g.set(tc.inject)
			col, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
			if err != nil {
				t.Fatal(err)
			}
			res := reconcileAll(gt, col)
			if res.Verdict != reconcile.Fail {
				logFindings(t, res)
				t.Fatalf("verdict %s, want FAIL", res.Verdict)
			}
			if tc.name == "drop-last-item-of-page" && rulesFired(res)["COMP-005"] != 0 {
				t.Fatal("COMP-005 claimed although the listing order is unspecified")
			}
			for _, rule := range tc.rules {
				if rulesFired(res)[rule] == 0 {
					logFindings(t, res)
					t.Fatalf("rule %s did not fire", rule)
				}
			}
			if tc.name == "truncate-body" {
				for _, f := range res.Findings {
					if f.Rule == "MEAN-001" && f.Field != fBody {
						t.Fatalf("unexpected MEAN-001 on %s", f.Field)
					}
				}
			}
		})
	}
}

// When the service ignores Prefer: outlook.body-content-type="text", the evidence must show it.
func TestPreferenceNotAppliedIsRecorded(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	r.g.set(func(g *fakeGraph) { g.ignoreTextPrefer = true })
	col, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
	if err != nil {
		t.Fatal(err)
	}
	if got := col.Telemetry.APIMeta["preferenceApplied"]; got != "(absent)" {
		t.Fatalf("preferenceApplied %q", got)
	}
	// Single-line bodies compare equal through html-text/v1; multi-line bodies depend on Exchange's
	// text→HTML conversion, which is UNVERIFIED (see docs/providers/m365-mail.md).
	logFindings(t, reconcileAll(gt, col))
}

func TestThrottlingHonoursRetryAfter(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	r.g.set(func(g *fakeGraph) {
		g.failList = []fakeFail{{http.StatusTooManyRequests, "2"}, {http.StatusServiceUnavailable, "1"}, {http.StatusTooManyRequests, ""}}
	})
	col, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
	if err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{2 * time.Second, time.Second, 300 * time.Millisecond} // last: no Retry-After → Backoff(3)
	if len(r.sleeps) != len(want) {
		t.Fatalf("sleeps %v, want %v", r.sleeps, want)
	}
	for i := range want {
		if r.sleeps[i] != want[i] {
			t.Fatalf("sleeps %v, want %v", r.sleeps, want)
		}
	}
	tel := col.Telemetry
	if tel.Throttled != 2 || tel.ServerErrors != 1 || tel.Retries != 3 {
		t.Fatalf("telemetry %+v", tel)
	}
	retried := 0
	for _, rec := range tel.Requests {
		if rec.Retry {
			retried++
		}
		if rec.Status == http.StatusTooManyRequests && rec.Headers["retry-after"] == "2" && rec.CaptureRef == "" {
			t.Fatal("throttled response body not captured")
		}
	}
	if retried != 3 {
		t.Fatalf("%d records marked retry", retried)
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
		r.g.set(func(g *fakeGraph) { g.failList = []fakeFail{{http.StatusTooManyRequests, "3600"}} })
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
		r.g.set(func(g *fakeGraph) {
			for i := 0; i < 3; i++ {
				g.failList = append(g.failList, fakeFail{http.StatusTooManyRequests, "0"})
			}
		})
		_, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
		if err == nil || !strings.Contains(err.Error(), "TooManyRequests") {
			t.Fatalf("err = %v", err)
		}
	})
}

// @odata.nextLink is followed exactly as returned; a derived $skip is rejected by the fake, so a
// client that constructed its own paging URLs would fail this test.
func TestNextLinkFollowedVerbatim(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	if _, err := r.p.Collect(context.Background(), gt, recipe(), r.store); err != nil {
		t.Fatal(err)
	}
	issued := map[string]bool{}
	for _, l := range r.g.issuedLinks() {
		issued[l] = true
	}
	if len(issued) == 0 {
		t.Fatal("fixture produced no multi-page folder")
	}
	followed := map[string]bool{}
	for _, req := range r.g.recorded() {
		if strings.Contains(req.requestURI, "skip=") {
			if !issued[req.requestURI] {
				t.Fatalf("request %q was not an issued nextLink", req.requestURI)
			}
			followed[req.requestURI] = true
		}
	}
	if len(followed) != len(issued) {
		t.Fatalf("followed %d of %d nextLinks", len(followed), len(issued))
	}
	// Control: a naively derived next page URL ($skip = page size) is rejected.
	var some string
	for l := range issued {
		some = l
		break
	}
	derived := some[:strings.Index(some, "%24skip=")] + "%24skip=3"
	req, _ := http.NewRequest(http.MethodGet, r.hs.URL+derived, nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := r.hs.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("derived $skip accepted: HTTP %d", resp.StatusCode)
	}
}

func TestNextLinkToOtherOriginRefused(t *testing.T) {
	calls := 0
	p := New("https://graph.microsoft.com/v1.0", testMailbox, TokenFunc(func(context.Context) (string, error) {
		calls++
		return testToken, nil
	}))
	_, err := p.send(context.Background(), provider.RoleCollect, http.MethodGet, "https://attacker.example/v1.0/users/x/mailFolders/f/messages?$skip=10", nil)
	if err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("err = %v", err)
	}
	if calls != 0 {
		t.Fatal("token requested for a foreign origin")
	}
}

// The bearer token must never be recorded: not in captures, request records, seed log or ground truth.
func TestCredentialsNeverRecorded(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	r.g.set(func(g *fakeGraph) { g.failList = []fakeFail{{http.StatusTooManyRequests, "0"}} })
	col, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
	if err != nil {
		t.Fatal(err)
	}
	digests, err := r.store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(digests) == 0 {
		t.Fatal("nothing captured")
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
	// Every request carried the token and asked for immutable IDs.
	reqs := r.g.recorded()
	for _, req := range reqs {
		if req.authorization != "Bearer "+testToken {
			t.Fatalf("%s %s without bearer token", req.method, req.requestURI)
		}
		if !strings.Contains(strings.Join(req.prefer, ","), `IdType="ImmutableId"`) {
			t.Fatalf("%s %s without Prefer IdType", req.method, req.requestURI)
		}
	}
}

// Unsupported plans are rejected before any request, with every problem listed. The plan mirrors
// what the simulated provider's mail fixture asks for (restore, sender-set times and from).
func TestSeedRejectsUnsupportedPlan(t *testing.T) {
	x := &fixture.Expanded{
		Metadata:   fixture.Metadata{Name: "sim-like", Version: "1.0.0", Provider: "sim", EvidenceType: "mail"},
		SourceHash: strings.Repeat("ab", 32),
		Blobs:      map[string]string{},
		Steps: []fixture.Step{
			{Seq: 0, Action: "createContainer", Container: "inbox", Kind: "mail.folder", Name: "Inbox"},
			{Seq: 1, Action: "create", Container: "inbox", Key: "m1", Kind: "mail.message",
				Fields: map[string]string{fSubject: "s", fFrom: "eve@example.test", fSentAt: "2026-06-01T12:00:00Z"}},
			{Seq: 2, Action: "delete", Container: "inbox", Key: "m1", Kind: "mail.message"},
			{Seq: 3, Action: "restore", Container: "inbox", Key: "m1", Kind: "mail.message"},
			{Seq: 4, Action: "create", Container: "inbox", Key: "r1", Kind: "mail.message", Parent: "m1"},
			{Seq: 5, Action: "createContainer", Container: "chan", Kind: "chat.channel", Name: "general"},
		},
	}
	r := newRig(t)
	_, err := r.p.Seed(context.Background(), x, r.store)
	var ue *UnsupportedError
	if !errors.As(err, &ue) {
		t.Fatalf("err = %v", err)
	}
	msg := err.Error()
	for _, want := range []string{`lifecycle operation "restore"`, `field "sentAt" is server-assigned`, `field "from" is server-assigned`,
		`metadata.provider is "sim"`, "operation on a deleted message", "replies", `container kind "chat.channel"`} {
		if !strings.Contains(msg, want) {
			t.Errorf("error does not mention %s:\n%s", want, msg)
		}
	}
	if n := len(r.g.recorded()); n != 0 {
		t.Fatalf("%d requests made before rejecting the plan", n)
	}
}

func TestSeedRejectsLargeAttachmentAndOpsAfterDelete(t *testing.T) {
	x := loadCore(t)
	big := strings.Repeat("x", MaxAttachmentBytes+1)
	x.Blobs["big"] = big
	x.Steps = append(x.Steps,
		fixture.Step{Seq: 900, Action: "create", Container: "evidence", Key: "huge", Kind: "mail.message",
			Fields:   map[string]string{fSubject: "huge"},
			Children: []model.Item{{Key: "a", Kind: "mail.attachment", Fields: map[string]string{"name": "big.bin", "sha256": "big"}}}},
		fixture.Step{Seq: 901, Action: "edit", Key: "msg-deleted", Kind: "mail.message", Fields: map[string]string{fSubject: "x"}},
		fixture.Step{Seq: 902, Action: "react", Key: "msg-plain", Kind: "mail.message"},
	)
	err := Validate(x)
	var ue *UnsupportedError
	if !errors.As(err, &ue) || len(ue.Problems) != 3 {
		t.Fatalf("err = %v", err)
	}
}

func TestCollectRejectsBadRecipe(t *testing.T) {
	r := newRig(t)
	gt := &provider.GroundTruth{ContainerIDs: map[string]string{}}
	for _, rc := range []provider.Recipe{
		{Method: "list", PageSize: 0}, {Method: "list", PageSize: MaxPageSize + 1}, {Method: "delta", PageSize: 10},
	} {
		if _, err := r.p.Collect(context.Background(), gt, rc, r.store); err == nil {
			t.Errorf("recipe %+v accepted", rc)
		}
	}
}

// The provider-neutral item defect suite, applied to a real m365 collection, must detect ≥95% of
// injected defects with no control false alarms.
func TestItemDefectSuite(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	clean, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
	if err != nil {
		t.Fatal(err)
	}
	trials := faults.RunItemSuite("m365-mail-core", gt, clean, 5)
	rep := faults.Summarise(trials)
	t.Log("\n" + rep.Markdown())
	if rep.DetectionRate < 0.95 {
		t.Fatalf("detection rate %.2f%% < 95%%", 100*rep.DetectionRate)
	}
	if rep.FalseAlarms > 0 {
		t.Fatalf("%d control false alarms", rep.FalseAlarms)
	}
}

// A bearer token is never sent over plain http, except to a loopback test server.
func TestPlainHTTPRefused(t *testing.T) {
	calls := 0
	p := New("http://graph.example/v1.0", testMailbox, TokenFunc(func(context.Context) (string, error) {
		calls++
		return testToken, nil
	}))
	_, err := p.send(context.Background(), provider.RoleCollect, http.MethodGet, "http://graph.example/v1.0/users/x/mailFolders/f/messages", nil)
	if err == nil || !strings.Contains(err.Error(), "https required") {
		t.Fatalf("err = %v", err)
	}
	if calls != 0 {
		t.Fatal("token requested for a plain-http request")
	}
	for _, h := range []string{"localhost", "127.0.0.1", "::1"} {
		if !isLoopback(h) {
			t.Errorf("%s not treated as loopback", h)
		}
	}
	if isLoopback("graph.microsoft.com") {
		t.Error("public host treated as loopback")
	}
}

// standaloneGraph serves a folder whose message listing keeps returning the same nextLink, or a
// body of the given size.
func standaloneGraph(t *testing.T, h http.HandlerFunc) *Provider {
	t.Helper()
	hs := httptest.NewServer(h)
	t.Cleanup(hs.Close)
	p := New(hs.URL+"/v1.0", testMailbox, TokenFunc(func(context.Context) (string, error) { return testToken, nil }))
	p.Client = hs.Client()
	p.Sleep = func(context.Context, time.Duration) error { return nil }
	return p
}

func TestRepeatedNextLinkStops(t *testing.T) {
	var base string
	p := standaloneGraph(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/messages") {
			_, _ = io.WriteString(w, `{"id":"f1","displayName":"x","totalItemCount":1}`)
			return
		}
		_, _ = io.WriteString(w, `{"value":[],"@odata.nextLink":"`+base+`/users/`+testMailbox+`/mailFolders/f1/messages?$skiptoken=A"}`)
	})
	base = p.BaseURL
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	gt := &provider.GroundTruth{ContainerIDs: map[string]string{"inbox": "f1"}}
	_, err := p.Collect(ctx, gt, recipe(), capture.NewMemory())
	if err == nil || !strings.Contains(err.Error(), "pagination loop") {
		t.Fatalf("err = %v, want pagination-loop error", err)
	}
}

func TestOversizeResponseIsAnError(t *testing.T) {
	old := maxResponseBytes
	maxResponseBytes = 1024
	t.Cleanup(func() { maxResponseBytes = old })
	p := standaloneGraph(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("x"), 2048))
	})
	_, err := p.send(context.Background(), provider.RoleCollect, http.MethodGet, p.BaseURL+"/users/x/mailFolders/f/messages", nil)
	if err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("err = %v, want refusal to record a truncated body", err)
	}
}

// The shared transport defect suite, driven through the Graph collector with Graph-shaped
// responses ("value", "@odata.nextLink"): dropped pages and items are detected, a pagination loop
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
	trials, err := faults.RunTransportSuite("m365-mail-core", gt, clean, faults.GraphShape, opts,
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
			t.Errorf("defect %s had no effect on the Graph fixture (needs a folder with several pages)", d.ID)
		}
	}
	if rep.DetectionRate < 1 {
		t.Errorf("detection rate %.2f%%, want 100%%", 100*rep.DetectionRate)
	}
	if rep.FalseAlarms > 0 {
		t.Errorf("%d control false alarms", rep.FalseAlarms)
	}
	// The no-Retry-After control must have used the exponential backoff (100 ms, 200 ms here).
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

// A redirect is never followed: the bearer token must not reach the redirect target.
func TestRedirectNotFollowed(t *testing.T) {
	var leaked bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("Authorization") != ""
		_, _ = w.Write([]byte(`{"value":[]}`))
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer origin.Close()
	p := New(origin.URL+"/v1.0", testMailbox, TokenFunc(func(context.Context) (string, error) { return testToken, nil }))
	ex, err := p.send(context.Background(), provider.RoleCollect, http.MethodGet, origin.URL+"/v1.0/users/x/mailFolders/f/messages", nil)
	if err == nil && ex.status != http.StatusFound {
		t.Fatalf("redirect followed: status %d", ex.status)
	}
	if leaked {
		t.Fatal("token sent to the redirect target")
	}
}
