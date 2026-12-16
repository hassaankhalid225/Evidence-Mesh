package campaign

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

var t0 = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

// fakeClock only moves when Sleep is called, so settle rounds happen at exact, repeatable times.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

type settleRun struct {
	out   *Outcome
	clock *fakeClock
}

// runWithDelay seeds sim-chat-core at t0, makes every item invisible to reads and listings until
// delay after it was written (by the fake clock), and runs a campaign at t0.
func runWithDelay(t *testing.T, delay time.Duration, sleep func(*fakeClock) func(context.Context, time.Duration) error) (settleRun, error) {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	set, err := fixture.LoadFile(filepath.Join(filepath.Dir(file), "..", "..", "fixtures", "sim", "sim-chat-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{now: t0}
	srv := sim.NewServer("tenant-settle", sim.DefaultProfile(), t0)
	srv.SetVisibilityClock(clk.Now)
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	prov := &sim.Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: "tenant-settle", MaxRetries: 3}
	store := capture.NewMemory()
	_, gt, err := Seed(context.Background(), prov, set, store, clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	p := sim.DefaultProfile()
	p.VisibilityDelay = delay
	srv.SetProfile(p)
	seed := sha256.Sum256([]byte("campaign-settle-test"))
	signer, err := evidence.NewFileSignerFromSeed(seed[:])
	if err != nil {
		t.Fatal(err)
	}
	tsa, err := evidence.NewLocalTSA(clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	sl := clk.Sleep
	if sleep != nil {
		sl = sleep(clk)
	}
	out, err := Run(context.Background(), Config{
		Provider: prov, GroundTruth: gt, Store: store, Signer: signer, TSA: tsa, PackDir: t.TempDir(),
		Now: clk.Now, Sleep: sl,
		Recipe: provider.Recipe{Name: "sim-list-all", Provider: "sim", EvidenceType: "sim-chat-core", Method: "list",
			PageSize: 10, IncludeDeleted: true, IncludeHistory: true, DownloadContent: true},
	})
	return settleRun{out: out, clock: clk}, err
}

func ms(xs ...int) []time.Duration {
	out := make([]time.Duration, len(xs))
	for i, x := range xs {
		out[i] = time.Duration(x) * time.Millisecond
	}
	return out
}

// Inside the window: items that become readable 1 s after they were written are polled with the
// pre-registered backoff (100, 200, 400, 500 ms) until all read back, and the run is scored as
// usual (PASS).
func TestSettleInsideWindowGivesNormalVerdict(t *testing.T) {
	r, err := runWithDelay(t, time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := r.out.Result
	if res.Verdict != reconcile.Pass || !res.SeedCheck.Complete() || res.StabilityCheck != nil {
		t.Fatalf("verdict %s, seed %+v, stability %+v", res.Verdict, res.SeedCheck, res.StabilityCheck)
	}
	st := r.out.Collection.SeedReadBack.Settle
	if st == nil || st.Rounds != 5 || st.StartedAt != t0.Format(time.RFC3339Nano) ||
		st.Deadline != t0.Add(2*time.Second).Format(time.RFC3339Nano) || st.Window != sim.SeedSettle {
		t.Fatalf("settle record %+v", st)
	}
	if !reflect.DeepEqual(r.clock.sleeps, ms(100, 200, 400, 500)) {
		t.Errorf("sleeps %v", r.clock.sleeps)
	}
	for _, rd := range r.out.Collection.SeedReadBack.Items {
		if rd.Round != 5 || rd.ReadAt != t0.Add(1200*time.Millisecond).Format(time.RFC3339Nano) || len(rd.EarlierCaptureRefs) == 0 {
			t.Fatalf("read %+v: want round 5 at t0+1.2s with the earlier 404 captures kept", rd)
		}
	}
}

// Beyond the window: items still unreadable when the window ends make the run SEED_INCOMPLETE.
// The waits never exceed the window, and no round starts after the deadline.
func TestSettleBeyondWindowIsSeedIncomplete(t *testing.T) {
	r, err := runWithDelay(t, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := r.out.Result
	if res.Verdict != reconcile.SeedIncomplete || res.SeedCheck.Verified != 0 || len(res.SeedCheck.Missing) != res.SeedCheck.Items {
		t.Fatalf("verdict %s, seed %+v", res.Verdict, res.SeedCheck)
	}
	if !strings.Contains(res.SeedCheck.Missing[0].Explanation, "within the pre-registered settle window (HTTP 404)") {
		t.Errorf("explanation %q", res.SeedCheck.Missing[0].Explanation)
	}
	var total time.Duration
	for _, d := range r.clock.sleeps {
		total += d
	}
	if !reflect.DeepEqual(r.clock.sleeps, ms(100, 200, 400, 500, 500, 300)) || total != 2*time.Second {
		t.Errorf("sleeps %v (total %v), want the window exactly", r.clock.sleeps, total)
	}
	if st := r.out.Collection.SeedReadBack.Settle; st.Rounds != 7 {
		t.Errorf("rounds %d, want 7 (the last at the deadline)", st.Rounds)
	}
}

// The boundary: an item readable exactly at the deadline counts; one readable a millisecond
// later does not.
func TestSettleWindowBoundary(t *testing.T) {
	for _, tc := range []struct {
		delay time.Duration
		want  reconcile.Verdict
	}{
		{2 * time.Second, reconcile.Pass},
		{2*time.Second + time.Millisecond, reconcile.SeedIncomplete},
	} {
		r, err := runWithDelay(t, tc.delay, nil)
		if err != nil {
			t.Fatal(err)
		}
		if r.out.Result.Verdict != tc.want {
			t.Errorf("delay %v: verdict %s, want %s", tc.delay, r.out.Result.Verdict, tc.want)
		}
	}
}

// Determinism: the same tenant behaviour and clock give the same result hash and settle record.
func TestSettleDeterministic(t *testing.T) {
	var hashes []string
	var recs []provider.SeedSettleRecord
	for range 2 {
		r, err := runWithDelay(t, 700*time.Millisecond, nil)
		if err != nil {
			t.Fatal(err)
		}
		h, err := evidence.ResultHash(r.out.Result)
		if err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, h)
		recs = append(recs, *r.out.Collection.SeedReadBack.Settle)
	}
	if hashes[0] != hashes[1] || recs[0] != recs[1] {
		t.Errorf("two identical runs differ: %v %+v", hashes, recs)
	}
}

// A cancelled context during the settle wait stops the run with an error, not a verdict.
func TestSettleWaitCancelled(t *testing.T) {
	_, err := runWithDelay(t, time.Hour, func(*fakeClock) func(context.Context, time.Duration) error {
		return func(context.Context, time.Duration) error { return context.Canceled }
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want context.Canceled", err)
	}
}

// A provider without a documented settle window: nothing is pre-registered or recorded and no
// re-read round is made.
func TestNoSettleWindow(t *testing.T) {
	clk := &fakeClock{now: t0}
	gt := &provider.GroundTruth{Items: nil}
	rb, err := verifySeedSettled(context.Background(), stubVerifier{}, gt, nil, nil, clk.Now, clk.Sleep)
	if err != nil || rb.Settle != nil || len(clk.sleeps) != 0 {
		t.Fatalf("rb %+v err %v sleeps %v", rb, err, clk.sleeps)
	}
	if err := (provider.SeedSettle{WindowMillis: 1, FirstBackoffMillis: 2, MaxBackoffMillis: 1, Source: "x"}).Validate(); err == nil {
		t.Error("invalid window accepted")
	}
	if err := sim.SeedSettle.Validate(); err != nil {
		t.Error(err)
	}
}

type stubVerifier struct{}

func (stubVerifier) VerifySeed(context.Context, *provider.GroundTruth, capture.Store) (*provider.SeedReadBack, error) {
	return &provider.SeedReadBack{Method: "stub", Items: []provider.SeedRead{}}, nil
}
