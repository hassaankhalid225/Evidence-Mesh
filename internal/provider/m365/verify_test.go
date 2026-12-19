package m365

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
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

// Seed verification (FR-SEED-02) and the stability re-read (FR-SEED-05) for Microsoft Graph mail,
// against the contract fake: positive and negative cases, the settle window through a real
// campaign, error paths, and the verify role's allow-list and permissions.

// liveItem returns the key and message ID of the first live (not deleted) ground-truth message.
func liveItem(t *testing.T, gt *provider.GroundTruth) (string, string) {
	t.Helper()
	for _, it := range gt.Items {
		if !it.Deleted && it.ProviderID != "" {
			return it.Key, it.ProviderID
		}
	}
	t.Fatal("no live item")
	return "", ""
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

// Positive: every live message reads back by its ID in its folder; deleted messages are not read
// (deletedVisible=false) and are listed as not observable; reads are in key order and use only the
// verify endpoint.
func TestVerifySeedAllPresent(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	before := len(r.g.requests)
	rb, err := r.p.VerifySeed(context.Background(), gt, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if rb.Method != SeedReadMethod || !reflect.DeepEqual(rb.Compared, []string{provider.SeedFieldContainer, provider.SeedFieldKind}) {
		t.Fatalf("method %q compared %v", rb.Method, rb.Compared)
	}
	deleted := 0
	for _, it := range gt.Items {
		if it.Deleted {
			deleted++
		}
	}
	if deleted == 0 || len(rb.Items) != len(gt.Items)-deleted {
		t.Fatalf("%d reads for %d items (%d deleted)", len(rb.Items), len(gt.Items), deleted)
	}
	if !sort.SliceIsSorted(rb.Items, func(i, j int) bool { return rb.Items[i].Key < rb.Items[j].Key }) {
		t.Error("reads not in key order")
	}
	for _, rd := range rb.Items {
		if !rd.Found || rd.Status != http.StatusOK || rd.Kind != "mail.message" || rd.CaptureRef == "" {
			t.Errorf("read %+v", rd)
		}
	}
	for _, q := range r.g.requests[before:] {
		if q.method != http.MethodGet || !strings.Contains(q.requestURI, "/messages/") || !strings.HasSuffix(q.requestURI, "?$select=id,parentFolderId") {
			t.Errorf("unexpected verification request %s %s", q.method, q.requestURI)
		}
		if !slicesContain(q.prefer, preferImmutableID) {
			t.Errorf("no immutable-ID preference on %s", q.requestURI)
		}
	}
	c := reconcile.CheckSeed(gt, rb, nil)
	if !c.Complete() || c.Verified != c.Items || len(c.NotObservable) != deleted {
		t.Fatalf("seed check %+v", c)
	}
}

func slicesContain(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// Negative: a message lost from the mailbox reads back 404 and is missing; a message moved to
// another folder reads back with a different container.
func TestVerifySeedMissingAndMoved(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	lostKey, lostID := liveItem(t, gt)
	var movedKey, movedID string
	for _, it := range gt.Items {
		if !it.Deleted && it.Key != lostKey {
			movedKey, movedID = it.Key, it.ProviderID
			break
		}
	}
	r.g.mu.Lock()
	delete(r.g.messages, lostID)
	r.g.moveTo(r.g.messages[movedID], r.g.deleted, true)
	r.g.mu.Unlock()
	rb, err := r.p.VerifySeed(context.Background(), gt, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if rd := readOf(t, rb, lostKey); rd.Found || rd.Status != http.StatusNotFound || rd.CaptureRef == "" {
		t.Fatalf("lost message read %+v", rd)
	}
	c := reconcile.CheckSeed(gt, rb, nil)
	if c.Complete() || len(c.Missing) != 1 || c.Missing[0].Key != lostKey || c.Missing[0].Status != http.StatusNotFound {
		t.Fatalf("missing %+v", c.Missing)
	}
	if len(c.Mismatched) != 1 || c.Mismatched[0].Key != movedKey || c.Mismatched[0].Field != provider.SeedFieldContainer ||
		c.Mismatched[0].Observed != r.g.deleted {
		t.Fatalf("mismatched %+v", c.Mismatched)
	}
}

// A response with another ID is not the message asked for.
func TestVerifySeedDifferentIDNotFound(t *testing.T) {
	p := standaloneGraph(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"id": "AAMk-other", "parentFolderId": "f1"})
	})
	gt := &provider.GroundTruth{Cat: Catalogue(), ContainerIDs: map[string]string{"inbox": "f1"},
		Items: gtItems("a", "AAMk-a")}
	rb, err := p.VerifySeed(context.Background(), gt, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rb.Items[0].Found {
		t.Fatalf("read of another ID counted as found: %+v", rb.Items[0])
	}
}

// Error paths: 503 and 429 are retried after Retry-After (backoff without it) and then succeed; a
// Retry-After above the limit stops the verification; a transport error stops it; an item without
// a recorded ID is not read.
func TestVerifySeedRetriesAndErrors(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	key, _ := liveItem(t, gt)
	r.g.mu.Lock()
	r.g.failGet = []fakeFail{{status: http.StatusServiceUnavailable, retryAfter: "2"}, {status: http.StatusTooManyRequests}}
	r.g.mu.Unlock()
	r.sleeps = nil
	rb, err := r.p.VerifySeed(context.Background(), gt, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if rd := readOf(t, rb, key); !rd.Found {
		t.Fatalf("not found after retries: %+v", rd)
	}
	if want := []time.Duration{2 * time.Second, 200 * time.Millisecond}; !reflect.DeepEqual(r.sleeps, want) {
		t.Errorf("waits %v, want %v (Retry-After, then backoff 2)", r.sleeps, want)
	}

	r.g.mu.Lock()
	r.g.failGet = []fakeFail{{status: http.StatusTooManyRequests, retryAfter: "3600"}}
	r.g.mu.Unlock()
	if _, err := r.p.VerifySeed(context.Background(), gt, r.store); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("Retry-After above the limit: %v", err)
	}

	r.p.MaxRetries = 1
	r.g.mu.Lock()
	r.g.failGet = []fakeFail{{status: http.StatusServiceUnavailable}, {status: http.StatusServiceUnavailable}}
	r.g.mu.Unlock()
	rb, err = r.p.VerifySeed(context.Background(), gt, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if rd := rb.Items[0]; rd.Found || rd.Status != http.StatusServiceUnavailable {
		t.Fatalf("retries used up: %+v", rd)
	}

	noID := &provider.GroundTruth{Cat: Catalogue(), Items: gtItems("x", "")}
	rb, err = r.p.VerifySeed(context.Background(), noID, r.store)
	if err != nil || len(rb.Items) != 1 || rb.Items[0].Status != 0 || rb.Items[0].Found {
		t.Fatalf("no provider ID: %+v %v", rb, err)
	}

	r.hs.Close()
	if _, err := r.p.VerifySeed(context.Background(), gt, r.store); err == nil {
		t.Fatal("transport error not reported")
	}
}

// The verify role may only read one message by ID: listing, writing or downloading is refused
// before anything is sent.
func TestVerifyRoleAllowList(t *testing.T) {
	al := Endpoints()
	ok := func(method, path string) error {
		return al.Check(provider.RoleVerify, provider.OriginAPI, method, path)
	}
	if err := ok("GET", "/users/u/messages/m1"); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"GET", "/users/u/mailFolders/f/messages"}, {"PATCH", "/users/u/messages/m1"},
		{"DELETE", "/users/u/messages/m1"}, {"GET", "/users/u/messages/m1/attachments"}, {"GET", "/users/u/mailFolders/f"}} {
		var ee *provider.EndpointError
		if err := ok(c[0], c[1]); !errors.As(err, &ee) {
			t.Errorf("%s %s allowed for verify: %v", c[0], c[1], err)
		}
	}
}

// Least privilege: the verify role reuses the collection identity and declares exactly its
// permission; the collect and seed declarations are unchanged.
func TestVerifyScopes(t *testing.T) {
	m := ScopeManifest()
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.Declared(provider.RoleVerify), m.Declared(provider.RoleCollect)) ||
		!reflect.DeepEqual(m.Declared(provider.RoleCollect), []string{ScopeMailRead}) ||
		!reflect.DeepEqual(m.Declared(provider.RoleSeed), []string{ScopeMailReadWrite}) {
		t.Fatalf("declared seed %v collect %v verify %v", m.Declared(provider.RoleSeed), m.Declared(provider.RoleCollect), m.Declared(provider.RoleVerify))
	}
}

func gtItems(key, id string) []model.Item {
	return []model.Item{{Key: key, Kind: "mail.message", Container: "inbox", ProviderID: id}}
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
func runCampaign(t *testing.T, mutate func(r *rig, gt *provider.GroundTruth)) *campaign.Outcome {
	t.Helper()
	r := newRig(t)
	clk := &campaignClock{now: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}
	seed := sha256.Sum256([]byte("m365-verify-test"))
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
		if mutate != nil {
			r.g.mu.Lock()
			mutate(r, gt)
			r.g.mu.Unlock()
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
	if out.Manifest.Versions.RuleSet != reconcile.RuleSetVersion {
		t.Errorf("rule set %s", out.Manifest.Versions.RuleSet)
	}
}

// A message that becomes readable only after two 404s is proven in the third settle round; one
// that never becomes readable within the window makes the run SEED_INCOMPLETE.
func TestCampaignSettleWindow(t *testing.T) {
	var key string
	out := runCampaign(t, func(r *rig, gt *provider.GroundTruth) {
		k, id := liveItem(t, gt)
		key = k
		r.g.hiddenReads = map[string]int{id: 2}
	})
	rb := out.Collection.SeedReadBack
	if out.Result.Verdict != reconcile.Pass || rb.Settle.Rounds != 3 {
		t.Fatalf("verdict %s rounds %d", out.Result.Verdict, rb.Settle.Rounds)
	}
	for _, rd := range rb.Items {
		if rd.Key == key && (rd.Round != 3 || len(rd.EarlierCaptureRefs) == 0 || !rd.Found) {
			t.Fatalf("late read %+v", rd)
		}
	}

	out = runCampaign(t, func(r *rig, gt *provider.GroundTruth) {
		_, id := liveItem(t, gt)
		r.g.hiddenReads = map[string]int{id: 1_000_000}
	})
	rb = out.Collection.SeedReadBack
	// 30 s window, waits 1, 2, 4, 8, 8, 7 s: six waits, seven rounds, the last at the deadline.
	if out.Result.Verdict != reconcile.SeedIncomplete || rb.Settle.Rounds != 7 || len(out.Result.SeedCheck.Missing) != 1 {
		t.Fatalf("verdict %s rounds %d missing %+v", out.Result.Verdict, rb.Settle.Rounds, out.Result.SeedCheck.Missing)
	}
}

// Stability re-read (FR-SEED-05): messages the collection misses but that still read back by ID
// are confirmed as collection drift (FAIL); a message that is gone from the mailbox by collection
// time is tenant-instability-suspected (SEED_INCOMPLETE), not drift.
func TestCampaignStabilityReRead(t *testing.T) {
	out := runCampaign(t, func(r *rig, _ *provider.GroundTruth) { r.g.dropLastOfPage = true })
	sc := out.Result.StabilityCheck
	if out.Result.Verdict != reconcile.Fail || sc == nil || !sc.Complete() || len(sc.Keys) == 0 || len(sc.VerifiedKeys()) != len(sc.Keys) {
		t.Fatalf("verdict %s stability %+v", out.Result.Verdict, sc)
	}

	var lost string
	out = runCampaign(t, func(r *rig, gt *provider.GroundTruth) {
		k, id := liveItem(t, gt)
		lost = k
		r.g.beforeList = func(g *fakeGraph) { // the tenant loses it after seed verification
			f := g.folders[g.messages[id].folder]
			f.order = removeID(f.order, id)
			delete(g.messages, id)
		}
	})
	sc = out.Result.StabilityCheck
	if out.Result.Verdict != reconcile.SeedIncomplete || sc == nil || sc.Label != reconcile.TenantInstabilitySuspected ||
		!reflect.DeepEqual(sc.IncompleteKeys(), []string{lost}) || !out.Result.SeedCheck.Complete() {
		t.Fatalf("verdict %s seed %+v stability %+v", out.Result.Verdict, out.Result.SeedCheck, sc)
	}
}
