package gmail

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

// Seed verification (FR-SEED-02) and the stability re-read (FR-SEED-05) for Gmail, against the
// contract fake: positive and negative cases, the settle window through a real campaign, error
// paths, and the verify role's allow-list and scopes.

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

func (r *rig) sleepsCopy() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Duration(nil), r.sleeps...)
}

func (r *rig) resetSleeps() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sleeps = nil
}

// Positive: every seeded message, trashed ones included (deletedVisible=true), reads back by ID
// with its label container and trashed state; reads are in key order and use only the minimal
// get with the collection token.
func TestVerifySeedAllPresent(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	before := len(r.g.recorded())
	rb, err := r.p.VerifySeed(context.Background(), gt, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if rb.Method != SeedReadMethod || !reflect.DeepEqual(rb.Compared,
		[]string{provider.SeedFieldContainer, provider.SeedFieldDeleted, provider.SeedFieldKind}) {
		t.Fatalf("method %q compared %v", rb.Method, rb.Compared)
	}
	if len(rb.Items) != len(gt.Items) {
		t.Fatalf("%d reads for %d items", len(rb.Items), len(gt.Items))
	}
	if !sort.SliceIsSorted(rb.Items, func(i, j int) bool { return rb.Items[i].Key < rb.Items[j].Key }) {
		t.Error("reads not in key order")
	}
	if rd := readOf(t, rb, "msg-deleted"); !rd.Deleted || rd.ContainerID != gt.ContainerIDs["evidence"] {
		t.Errorf("trashed message read %+v", rd)
	}
	if rd := readOf(t, rb, "msg-moved"); rd.ContainerID != gt.ContainerIDs["archive"] || rd.Deleted {
		t.Errorf("moved message read %+v", rd)
	}
	for _, rd := range rb.Items {
		if !rd.Found || rd.Status != http.StatusOK || rd.Kind != "mail.message" || rd.CaptureRef == "" {
			t.Errorf("read %+v", rd)
		}
	}
	for _, q := range r.g.recorded()[before:] {
		if q.method != http.MethodGet || !strings.Contains(q.requestURI, "/messages/") || !strings.HasSuffix(q.requestURI, "?format=minimal") ||
			q.authorization != "Bearer "+testToken {
			t.Errorf("unexpected verification request %s %s", q.method, q.requestURI)
		}
	}
	c := reconcile.CheckSeed(gt, rb, nil)
	if !c.Complete() || c.Verified != c.Items || c.Items != len(gt.Items) || len(c.NotObservable) != 0 {
		t.Fatalf("seed check %+v", c)
	}
}

// Negative: a message lost from the mailbox reads back 404 and is missing; a message that lost
// its label reads back without a container; a trashed message that was restored reads back not
// deleted. Each is reported against its field.
func TestVerifySeedMissingAndMismatched(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	byK := byKey(gt)
	r.g.set(func(g *fakeGmail) {
		delete(g.messages, byK["msg-plain"].ProviderID) // only read by ID here, so order may keep it
		delete(g.messages[byK["msg-multi-recipient"].ProviderID].labels, gt.ContainerIDs["evidence"])
		delete(g.messages[byK["msg-deleted"].ProviderID].labels, labelTrash)
	})
	rb, err := r.p.VerifySeed(context.Background(), gt, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if rd := readOf(t, rb, "msg-plain"); rd.Found || rd.Status != http.StatusNotFound || rd.CaptureRef == "" {
		t.Fatalf("lost message read %+v", rd)
	}
	c := reconcile.CheckSeed(gt, rb, nil)
	if c.Complete() || len(c.Missing) != 1 || c.Missing[0].Key != "msg-plain" || c.Missing[0].Status != http.StatusNotFound {
		t.Fatalf("missing %+v", c.Missing)
	}
	got := map[string]string{}
	for _, m := range c.Mismatched {
		got[m.Key] = m.Field + "=" + m.Observed
	}
	want := map[string]string{"msg-multi-recipient": provider.SeedFieldContainer + "=", "msg-deleted": provider.SeedFieldDeleted + "=false"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mismatched %v, want %v", got, want)
	}
}

// labelContainer: system labels are not containers; several fixture labels are joined and so
// match no single container; TRASH marks the message deleted.
func TestLabelContainer(t *testing.T) {
	seeded := map[string]bool{"Label_1": true, "Label_2": true}
	for _, c := range []struct {
		labels    []string
		container string
		trashed   bool
	}{
		{[]string{"INBOX", "Label_1"}, "Label_1", false},
		{[]string{"TRASH", "Label_2"}, "Label_2", true},
		{[]string{"Label_2", "Label_1"}, "Label_1,Label_2", false},
		{[]string{"INBOX", "Label_9"}, "", false},
		{nil, "", false},
	} {
		got, trashed := labelContainer(c.labels, seeded)
		if got != c.container || trashed != c.trashed {
			t.Errorf("%v: %q %v, want %q %v", c.labels, got, trashed, c.container, c.trashed)
		}
	}
}

// Error paths: 503 and 403 rateLimitExceeded are retried (Retry-After, else backoff) and then
// succeed; a Retry-After above the limit stops the verification; retries used up, and a
// non-retryable status, are recorded as not found; an item without a recorded ID is not read; a
// transport error stops the verification.
func TestVerifySeedRetriesAndErrors(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	r.resetSleeps()
	r.g.set(func(g *fakeGmail) {
		g.failGet = []fakeFail{{status: http.StatusServiceUnavailable, retryAfter: "2"}, {status: http.StatusForbidden, reason: "rateLimitExceeded"}}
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

	r.g.set(func(g *fakeGmail) { g.failGet = []fakeFail{{status: http.StatusTooManyRequests, retryAfter: "3600"}} })
	if _, err := r.p.VerifySeed(context.Background(), gt, r.store); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("Retry-After above the limit: %v", err)
	}

	r.p.MaxRetries = 1
	r.g.set(func(g *fakeGmail) {
		g.failGet = []fakeFail{{status: http.StatusServiceUnavailable}, {status: http.StatusServiceUnavailable},
			{status: http.StatusForbidden, reason: "forbidden"}}
	})
	rb, err = r.p.VerifySeed(context.Background(), gt, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if rd := rb.Items[0]; rd.Found || rd.Status != http.StatusServiceUnavailable {
		t.Fatalf("retries used up: %+v", rd)
	}
	if rd := rb.Items[1]; rd.Found || rd.Status != http.StatusForbidden || rd.CaptureRef == "" {
		t.Fatalf("403 forbidden: %+v", rd)
	}

	noID := &provider.GroundTruth{Cat: Catalogue(), Items: []model.Item{{Key: "x", Kind: "mail.message", Container: "evidence"}}}
	rb, err = r.p.VerifySeed(context.Background(), noID, r.store)
	if err != nil || len(rb.Items) != 1 || rb.Items[0].Status != 0 || rb.Items[0].Found {
		t.Fatalf("no provider ID: %+v %v", rb, err)
	}

	r.hs.Close()
	if _, err := r.p.VerifySeed(context.Background(), gt, r.store); err == nil {
		t.Fatal("transport error not reported")
	}
}

// A response for another message ID is not the message asked for.
func TestVerifySeedDifferentIDNotFound(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	byK := byKey(gt)
	r.g.set(func(g *fakeGmail) { // the ID now answers with another message
		g.messages[byK["msg-plain"].ProviderID] = g.messages[byK["msg-reply"].ProviderID]
	})
	rb, err := r.p.VerifySeed(context.Background(), gt, r.store)
	if err != nil {
		t.Fatal(err)
	}
	if rd := readOf(t, rb, "msg-plain"); rd.Found || rd.Status != http.StatusOK {
		t.Fatalf("read of another ID counted as found: %+v", rd)
	}
}

// The verify role may only read one message by ID: listing, attachments, history, writes and the
// upload path are refused before anything is sent.
func TestVerifyRoleAllowList(t *testing.T) {
	al := Endpoints()
	const u = "/gmail/v1/users/me"
	if err := al.Check(provider.RoleVerify, provider.OriginAPI, http.MethodGet, u+"/messages/m1"); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"GET", u + "/messages"}, {"GET", u + "/messages/m1/attachments/a1"}, {"GET", u + "/history"},
		{"POST", u + "/messages/m1/trash"}, {"POST", u + "/messages/m1/modify"}, {"GET", u + "/profile"}, {"POST", "/upload" + u + "/messages"}} {
		var ee *provider.EndpointError
		if err := al.Check(provider.RoleVerify, provider.OriginAPI, c[0], c[1]); !errors.As(err, &ee) {
			t.Errorf("%s %s allowed for verify: %v", c[0], c[1], err)
		}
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
func runCampaign(t *testing.T, mutate func(g *fakeGmail, gt *provider.GroundTruth)) *campaign.Outcome {
	t.Helper()
	r := newRig(t)
	clk := &campaignClock{now: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}
	seed := sha256.Sum256([]byte("gmail-verify-test"))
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
			r.g.set(func(g *fakeGmail) { mutate(g, gt) })
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The plan pre-registers the read-back, the settle window (recorded with its source) and the
// stability re-read; a clean run reads every message back in one round and PASSes.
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
	if out.Result.Verdict != reconcile.Pass || !out.Result.SeedCheck.Complete() {
		logFindings(t, out.Result)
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

// A message that becomes readable only after two 404s is proven in the third settle round; one
// that never becomes readable within the window makes the run SEED_INCOMPLETE.
func TestCampaignSettleWindow(t *testing.T) {
	out := runCampaign(t, func(g *fakeGmail, gt *provider.GroundTruth) {
		g.hiddenReads = map[string]int{byKey(gt)["msg-plain"].ProviderID: 2}
	})
	rb := out.Collection.SeedReadBack
	if out.Result.Verdict != reconcile.Pass || rb.Settle.Rounds != 3 {
		t.Fatalf("verdict %s rounds %d", out.Result.Verdict, rb.Settle.Rounds)
	}
	if rd := readOf(t, rb, "msg-plain"); rd.Round != 3 || len(rd.EarlierCaptureRefs) == 0 || !rd.Found {
		t.Fatalf("late read %+v", rd)
	}

	out = runCampaign(t, func(g *fakeGmail, gt *provider.GroundTruth) {
		g.hiddenReads = map[string]int{byKey(gt)["msg-plain"].ProviderID: -1} // never readable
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
	out := runCampaign(t, func(g *fakeGmail, _ *provider.GroundTruth) { g.dropLastOfPage = true })
	sc := out.Result.StabilityCheck
	if out.Result.Verdict != reconcile.Fail || sc == nil || !sc.Complete() || len(sc.Keys) == 0 || len(sc.VerifiedKeys()) != len(sc.Keys) {
		t.Fatalf("verdict %s stability %+v", out.Result.Verdict, sc)
	}

	out = runCampaign(t, func(g *fakeGmail, gt *provider.GroundTruth) {
		id := byKey(gt)["msg-multi-recipient"].ProviderID
		g.beforeList = func(g *fakeGmail) { // the mailbox loses it after seed verification
			delete(g.messages, id)
			g.order = slices.DeleteFunc(g.order, func(x string) bool { return x == id })
		}
	})
	sc = out.Result.StabilityCheck
	if out.Result.Verdict != reconcile.SeedIncomplete || sc == nil || sc.Label != reconcile.TenantInstabilitySuspected ||
		!reflect.DeepEqual(sc.IncompleteKeys(), []string{"msg-multi-recipient"}) || !out.Result.SeedCheck.Complete() {
		logFindings(t, out.Result)
		t.Fatalf("verdict %s seed %+v stability %+v", out.Result.Verdict, out.Result.SeedCheck, sc)
	}
}
