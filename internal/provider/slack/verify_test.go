package slack

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/campaign"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Seed verification (FR-SEED-02) and the stability re-read (FR-SEED-05) for Slack messages,
// against the contract fake: positive and negative cases, the settle window through a real
// campaign, error paths, and the verify role's allow-list and scopes.

// liveItem returns the first live ground-truth message that is a reply (reply=true) or a
// top-level message without replies (so losing it loses nothing else).
func liveItem(t *testing.T, gt *provider.GroundTruth, reply bool) model.Item {
	t.Helper()
	hasReplies := map[string]bool{}
	for _, it := range gt.Items {
		hasReplies[it.Parent] = true
	}
	for _, it := range gt.Items {
		if !it.Deleted && it.ProviderID != "" && (it.Parent != "") == reply && !hasReplies[it.Key] {
			return it
		}
	}
	t.Fatalf("no live item (reply=%v)", reply)
	return model.Item{}
}

func readOf(t *testing.T, rb *provider.SeedReadBack, key string) provider.SeedRead {
	t.Helper()
	for _, r := range rb.Items {
		if r.Key == key {
			return r
		}
	}
	t.Fatalf("no read for %s", key)
	return provider.SeedRead{}
}

func tsOf(id string) string { _, ts, _ := strings.Cut(id, "/"); return ts }

// Positive: every live message reads back by channel and ts, a reply with its thread parent;
// deleted messages are not read (deletedVisible=false) and are listed as not observable; reads are
// in key order, use the collection token and only the single-message reads.
func TestVerifySeedAllPresent(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	before := len(r.f.recorded())
	rb, err := r.p.VerifySeed(context.Background(), gt, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if rb.Method != SeedReadMethod || !reflect.DeepEqual(rb.Compared,
		[]string{provider.SeedFieldContainer, provider.SeedFieldKind, provider.SeedFieldParent}) {
		t.Fatalf("method %q compared %v", rb.Method, rb.Compared)
	}
	deleted, pidByKey := 0, map[string]string{}
	for _, it := range gt.Items {
		pidByKey[it.Key] = it.ProviderID
		if it.Deleted {
			deleted++
		}
	}
	if deleted == 0 || len(rb.Items) != liveItems || len(rb.Items) != len(gt.Items)-deleted {
		t.Fatalf("%d reads for %d items (%d deleted)", len(rb.Items), len(gt.Items), deleted)
	}
	if !sort.SliceIsSorted(rb.Items, func(i, j int) bool { return rb.Items[i].Key < rb.Items[j].Key }) {
		t.Error("reads not in key order")
	}
	replies := 0
	for _, it := range gt.Items {
		if it.Deleted {
			continue
		}
		rd := readOf(t, rb, it.Key)
		if !rd.Found || rd.Status != http.StatusOK || rd.Kind != "chat.message" || rd.ContainerID != testChannel || rd.CaptureRef == "" {
			t.Errorf("read %+v", rd)
		}
		want := ""
		if it.Parent != "" {
			want = pidByKey[it.Parent]
			replies++
		}
		if rd.ParentID != want {
			t.Errorf("%s parent %q, want %q", it.Key, rd.ParentID, want)
		}
	}
	if replies == 0 {
		t.Fatal("fixture has no live reply: the replies path is not covered")
	}
	for _, q := range r.f.recorded()[before:] {
		args, _ := url.ParseQuery(q.rawQuery)
		ok := q.method == http.MethodGet && q.authorization == "Bearer "+testCollectToken && args.Get("inclusive") == "true"
		switch q.path {
		case "/api/conversations.history":
			ok = ok && args.Get("limit") == "1" && args.Get("oldest") != "" && args.Get("oldest") == args.Get("latest")
		case "/api/conversations.replies":
			ok = ok && args.Get("ts") != "" && args.Get("oldest") == args.Get("ts")
		default:
			ok = false
		}
		if !ok {
			t.Errorf("unexpected verification request %s %s?%s", q.method, q.path, q.rawQuery)
		}
	}
	c := reconcile.CheckSeed(gt, rb, nil)
	if !c.Complete() || c.Verified != c.Items || len(c.NotObservable) != deleted {
		t.Fatalf("seed check %+v", c)
	}
}

// Negative: a top-level message and a reply that were lost from the channel read back as not
// found (conversations.history returns no message; conversations.replies returns
// thread_not_found) and are missing.
func TestVerifySeedMissing(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	top, rep := liveItem(t, gt, false), liveItem(t, gt, true)
	r.f.set(func(f *fakeSlack) {
		f.channels[testChannel].msgs[tsOf(top.ProviderID)].deleted = true
		f.channels[testChannel].msgs[tsOf(rep.ProviderID)].deleted = true
	})
	rb, err := r.p.VerifySeed(context.Background(), gt, r.store)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{top.Key, rep.Key} {
		if rd := readOf(t, rb, k); rd.Found || rd.Status != http.StatusOK || rd.CaptureRef == "" {
			t.Fatalf("lost message read %+v", rd)
		}
	}
	c := reconcile.CheckSeed(gt, rb, nil)
	var keys []string
	for _, m := range c.Missing {
		keys = append(keys, m.Key)
	}
	want := []string{top.Key, rep.Key}
	sort.Strings(want)
	if c.Complete() || !reflect.DeepEqual(keys, want) || len(c.Mismatched) != 0 {
		t.Fatalf("missing %v mismatched %+v, want missing %v", keys, c.Mismatched, want)
	}
}

// standaloneSlack is a provider against a hand-written Web API handler.
func standaloneSlack(t *testing.T, h http.HandlerFunc) *Provider {
	t.Helper()
	hs := httptest.NewServer(h)
	t.Cleanup(hs.Close)
	p := New(hs.URL+"/api", map[string]string{testContainer: testChannel}, nil,
		TokenFunc(func(context.Context) (string, error) { return testCollectToken, nil }))
	p.Client = hs.Client()
	p.Sleep = func(context.Context, time.Duration) error { return nil }
	return p
}

func oneItem(key, id, parent string) *provider.GroundTruth {
	return &provider.GroundTruth{Cat: Catalogue(), ContainerIDs: map[string]string{testContainer: testChannel},
		Items: []model.Item{{Key: key, Kind: "chat.message", Container: testContainer, ProviderID: id, Parent: parent}}}
}

// A returned message with another ts is not the message asked for; a body that is not a page is
// not found; a top-level message that Slack now returns inside a thread is a parent mismatch.
func TestVerifySeedWrongMessageAndParent(t *testing.T) {
	var body string
	p := standaloneSlack(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	})
	id := testChannel + "/1765790001.000101"
	gt := oneItem("m1", id, "")
	for _, b := range []string{`{"ok":true,"messages":[{"type":"message","ts":"1765790002.000102"}]}`, `not json`, `{"ok":true,"messages":[]}`} {
		body = b
		rb, err := p.VerifySeed(context.Background(), gt, nil)
		if err != nil || rb.Items[0].Found {
			t.Fatalf("body %s: %+v %v", b, rb, err)
		}
	}
	body = `{"ok":true,"messages":[{"type":"message","ts":"1765790001.000101","thread_ts":"1765790000.000100"}]}`
	rb, err := p.VerifySeed(context.Background(), gt, nil)
	if err != nil || !rb.Items[0].Found || rb.Items[0].ParentID != testChannel+"/1765790000.000100" {
		t.Fatalf("%+v %v", rb, err)
	}
	c := reconcile.CheckSeed(gt, rb, nil)
	if len(c.Mismatched) != 1 || c.Mismatched[0].Field != provider.SeedFieldParent {
		t.Fatalf("mismatched %+v", c.Mismatched)
	}
	// A thread parent (thread_ts equal to its own ts) has no parent.
	body = `{"ok":true,"messages":[{"type":"message","ts":"1765790001.000101","thread_ts":"1765790001.000101"}]}`
	rb, _ = p.VerifySeed(context.Background(), gt, nil)
	if !rb.Items[0].Found || rb.Items[0].ParentID != "" {
		t.Fatalf("thread parent read %+v", rb.Items[0])
	}
}

// A reply further down a long thread is found by following next_cursor; a repeated cursor stops.
func TestVerifySeedReplyPaging(t *testing.T) {
	calls := 0
	p := standaloneSlack(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("cursor") == "" {
			_, _ = io.WriteString(w, `{"ok":true,"messages":[{"ts":"1765790000.000100","thread_ts":"1765790000.000100"}],"response_metadata":{"next_cursor":"bmV4dA=="}}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true,"messages":[{"ts":"1765790009.000109","thread_ts":"1765790000.000100"}],"response_metadata":{"next_cursor":"bmV4dA=="}}`)
	})
	rb, err := p.VerifySeed(context.Background(), oneItem("r1", testChannel+"/1765790009.000109", "parent"), nil)
	if err != nil || !rb.Items[0].Found || rb.Items[0].ParentID != testChannel+"/1765790000.000100" || calls != 2 {
		t.Fatalf("%+v %v after %d calls", rb, err, calls)
	}
	calls = 0
	rb, err = p.VerifySeed(context.Background(), oneItem("r2", testChannel+"/1765790099.000199", "parent"), nil)
	if err != nil || rb.Items[0].Found || calls != 2 {
		t.Fatalf("%+v %v after %d calls (want stop at the repeated cursor)", rb, err, calls)
	}
}

// Error paths: an unavailable response and a ratelimited error are retried (Retry-After, else
// backoff) and then succeed; a Retry-After above the limit stops the verification; retries used
// up and a documented non-retryable error are recorded as not found; an item without a recorded
// ID is not read; a transport error stops the verification.
func TestVerifySeedRetriesAndErrors(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	r.f.set(func(f *fakeSlack) {
		f.failVerify = []fakeFail{{status: http.StatusServiceUnavailable, retryAfter: "2"}, {status: http.StatusOK, error: "ratelimited"}}
	})
	rb, err := r.p.VerifySeed(context.Background(), gt, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if !rb.Items[0].Found {
		t.Fatalf("not found after retries: %+v", rb.Items[0])
	}
	if want := []time.Duration{2 * time.Second, 200 * time.Millisecond}; !reflect.DeepEqual(r.sleepsCopy(), want) {
		t.Errorf("waits %v, want %v (Retry-After, then backoff 2)", r.sleepsCopy(), want)
	}

	r.f.set(func(f *fakeSlack) {
		f.failVerify = []fakeFail{{status: http.StatusTooManyRequests, retryAfter: "3600"}}
	})
	if _, err := r.p.VerifySeed(context.Background(), gt, r.store); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("Retry-After above the limit: %v", err)
	}

	r.p.MaxRetries = 1
	r.f.set(func(f *fakeSlack) {
		f.failVerify = []fakeFail{{status: http.StatusServiceUnavailable}, {status: http.StatusServiceUnavailable},
			{status: http.StatusOK, error: "not_in_channel"}}
	})
	rb, err = r.p.VerifySeed(context.Background(), gt, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if rd := rb.Items[0]; rd.Found || rd.Status != http.StatusServiceUnavailable {
		t.Fatalf("retries used up: %+v", rd)
	}
	if rd := rb.Items[1]; rd.Found || rd.Status != http.StatusOK || rd.CaptureRef == "" {
		t.Fatalf("not_in_channel: %+v", rd)
	}

	noID := oneItem("x", "", "")
	rb, err = r.p.VerifySeed(context.Background(), noID, r.store)
	if err != nil || len(rb.Items) != 1 || rb.Items[0].Status != 0 || rb.Items[0].Found {
		t.Fatalf("no provider ID: %+v %v", rb, err)
	}

	r.api.Close()
	if _, err := r.p.VerifySeed(context.Background(), gt, r.store); err == nil {
		t.Fatal("transport error not reported")
	}
}

// The verify role may only read history and replies: posting, deleting, channel info and file
// downloads are refused before anything is sent.
func TestVerifyRoleAllowList(t *testing.T) {
	al := Endpoints()
	for _, m := range []string{"/conversations.history", "/conversations.replies"} {
		if err := al.Check(provider.RoleVerify, provider.OriginAPI, http.MethodGet, m); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range [][3]string{{provider.OriginAPI, "POST", "/chat.postMessage"}, {provider.OriginAPI, "POST", "/chat.delete"},
		{provider.OriginAPI, "GET", "/conversations.info"}, {provider.OriginAPI, "GET", "/files.info"},
		{provider.OriginFiles, "GET", "/files-pri/T0/F0/x.txt"}} {
		var ee *provider.EndpointError
		if err := al.Check(provider.RoleVerify, c[0], c[1], c[2]); !errors.As(err, &ee) {
			t.Errorf("%s %s %s allowed for verify: %v", c[0], c[1], c[2], err)
		}
	}
}

// Least privilege: the verify role reuses the collection token and declares exactly its scopes;
// the observed grant for the verify role matches, so no SCOPE_EXCESS is raised.
func TestVerifyScopes(t *testing.T) {
	m := ScopeManifest()
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	want := []string{ScopeChannelsHistory, ScopeFilesRead}
	if !reflect.DeepEqual(m.Declared(provider.RoleVerify), want) || !reflect.DeepEqual(m.Declared(provider.RoleCollect), want) {
		t.Fatalf("declared collect %v verify %v", m.Declared(provider.RoleCollect), m.Declared(provider.RoleVerify))
	}
	r := newRig(t)
	gt := r.seed(t)
	if _, err := r.p.VerifySeed(context.Background(), gt, r.store); err != nil {
		t.Fatal(err)
	}
	g, err := r.p.GrantedScopes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var verify *provider.GrantedScopes
	for i := range g {
		if g[i].Role == provider.RoleVerify {
			verify = &g[i]
		}
	}
	if verify == nil || !reflect.DeepEqual(verify.Scopes, want) {
		t.Fatalf("granted %+v", g)
	}
	if w := provider.CheckScopes(m, g); len(w) != 0 {
		t.Fatalf("warnings %v", w)
	}
}

// campaignClock only moves when the campaign sleeps, so settle rounds are repeatable.
type campaignClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *campaignClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *campaignClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return nil
}

// runCampaign seeds the core fixture, lets mutate change the fake, and runs a real campaign (plan,
// seed verification with the settle window, collection, reconciliation, stability re-read, seal).
func runCampaign(t *testing.T, mutate func(f *fakeSlack, gt *provider.GroundTruth)) *campaign.Outcome {
	t.Helper()
	r := newRig(t)
	clk := &campaignClock{now: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}
	seed := sha256.Sum256([]byte("slack-verify-test"))
	signer, err := evidence.NewFileSignerFromSeed(seed[:])
	if err != nil {
		t.Fatal(err)
	}
	tsa, err := evidence.NewLocalTSA(clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	// Plan before seed (ADR-0026): the plan is pre-registered, the core fixture seeded under it,
	// the fake changed (mutate), and the seed record committed before collection.
	out, err := campaign.RunPreRegistered(context.Background(), campaign.Config{
		Provider: r.p, Recipe: recipe(), Store: r.store, Signer: signer, TSA: tsa, PackDir: t.TempDir(),
		Limitations: Limitations(), Now: clk.Now, Sleep: clk.Sleep,
	}, loadCore(t), func(gt *provider.GroundTruth) {
		r.resetSleeps() // as rig.seed: count only the campaign's own waits
		if mutate != nil {
			r.f.set(func(f *fakeSlack) { mutate(f, gt) })
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The plan pre-registers the read-back, the settle window (recorded with its source) and the
// stability re-read; a clean run reads every live message back in one round and PASSes, with the
// deleted messages listed as not observable.
func TestCampaignSeedVerificationPass(t *testing.T) {
	out := runCampaign(t, nil)
	// The pack verifies, V23 included: the plan was pre-registered before the first seed request,
	// and the connector's seeded ground truth is exactly what the pre-registration expected
	// (ADR-0026; the expected-ground-truth commitment leaves out only provider IDs and captured
	// values).
	rep := evidence.Verify(out.PackDir, evidence.VerifyOptions{})
	v23 := false
	for _, c := range rep.Checks {
		v23 = v23 || (c.ID == "V23" && c.OK)
	}
	if !rep.OK || !v23 {
		t.Fatalf("pack does not verify with V23:\n%s", rep.Text())
	}
	raw, err := os.ReadFile(filepath.Join(out.PackDir, evidence.FilePlan))
	if err != nil {
		t.Fatal(err)
	}
	var plan evidence.Plan
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	if plan.SeedVerification != provider.SeedVerificationReadBack || plan.StabilityReRead != provider.StabilityReReadByID ||
		plan.SeedSettle == nil || *plan.SeedSettle != SeedSettle || plan.RuleSet != reconcile.RuleSetVersion {
		t.Fatalf("plan seed %q stability %q settle %+v rule set %s", plan.SeedVerification, plan.StabilityReRead, plan.SeedSettle, plan.RuleSet)
	}
	if out.Result.Verdict != reconcile.Pass || !out.Result.SeedCheck.Complete() || len(out.Result.SeedCheck.NotObservable) == 0 {
		t.Fatalf("verdict %s seed check %+v", out.Result.Verdict, out.Result.SeedCheck)
	}
	rb := out.Collection.SeedReadBack
	if rb == nil || rb.Settle == nil || rb.Settle.Window != SeedSettle || rb.Settle.Rounds != 1 {
		t.Fatalf("read-back settle %+v", rb)
	}
	if !strings.Contains(SeedSettle.Source, "EvidenceMesh choice") || !strings.Contains(SeedSettle.Source, "UNVERIFIED") {
		t.Errorf("settle source does not say it is our own choice: %q", SeedSettle.Source)
	}
	if out.Collection.StabilityReadBack != nil || out.Result.StabilityCheck != nil {
		t.Error("stability re-read without a missed item")
	}
}

// A top-level message and a reply that become readable only after two reads are proven in the
// third settle round; one that never becomes readable within the window makes the run
// SEED_INCOMPLETE.
func TestCampaignSettleWindow(t *testing.T) {
	var keys []string
	out := runCampaign(t, func(f *fakeSlack, gt *provider.GroundTruth) {
		top, rep := liveItem(t, gt, false), liveItem(t, gt, true)
		keys = []string{top.Key, rep.Key}
		f.hiddenReads = map[string]int{tsOf(top.ProviderID): 2, tsOf(rep.ProviderID): 2}
	})
	rb := out.Collection.SeedReadBack
	if out.Result.Verdict != reconcile.Pass || rb.Settle.Rounds != 3 {
		t.Fatalf("verdict %s rounds %d", out.Result.Verdict, rb.Settle.Rounds)
	}
	for _, k := range keys {
		if rd := readOf(t, rb, k); rd.Round != 3 || len(rd.EarlierCaptureRefs) == 0 || !rd.Found {
			t.Fatalf("late read %+v", rd)
		}
	}

	out = runCampaign(t, func(f *fakeSlack, gt *provider.GroundTruth) {
		f.hiddenReads = map[string]int{tsOf(liveItem(t, gt, true).ProviderID): -1} // never readable
	})
	rb = out.Collection.SeedReadBack
	// 30 s window, waits 1, 2, 4, 8, 8, 7 s: six waits, seven rounds, the last at the deadline.
	if out.Result.Verdict != reconcile.SeedIncomplete || rb.Settle.Rounds != 7 || len(out.Result.SeedCheck.Missing) != 1 {
		t.Fatalf("verdict %s rounds %d missing %+v", out.Result.Verdict, rb.Settle.Rounds, out.Result.SeedCheck.Missing)
	}
}

// Stability re-read (FR-SEED-05): messages the collection misses but that still read back by
// channel and ts are confirmed as collection drift (FAIL); a message that is gone from the channel
// by collection time is tenant-instability-suspected (SEED_INCOMPLETE), not drift.
func TestCampaignStabilityReRead(t *testing.T) {
	out := runCampaign(t, func(f *fakeSlack, _ *provider.GroundTruth) { f.dropLastOfPage = true })
	sc := out.Result.StabilityCheck
	if out.Result.Verdict != reconcile.Fail || sc == nil || !sc.Complete() || len(sc.Keys) == 0 || len(sc.VerifiedKeys()) != len(sc.Keys) {
		t.Fatalf("verdict %s stability %+v", out.Result.Verdict, sc)
	}

	var lost string
	out = runCampaign(t, func(f *fakeSlack, gt *provider.GroundTruth) {
		it := liveItem(t, gt, false)
		lost = it.Key
		f.beforeList = func(f *fakeSlack) { // the workspace loses it after seed verification
			f.channels[testChannel].msgs[tsOf(it.ProviderID)].deleted = true
		}
	})
	sc = out.Result.StabilityCheck
	if out.Result.Verdict != reconcile.SeedIncomplete || sc == nil || sc.Label != reconcile.TenantInstabilitySuspected ||
		!reflect.DeepEqual(sc.IncompleteKeys(), []string{lost}) || !out.Result.SeedCheck.Complete() {
		t.Fatalf("verdict %s seed %+v stability %+v", out.Result.Verdict, out.Result.SeedCheck, sc)
	}
}
