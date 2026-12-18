package campaign

import (
	"context"
	"crypto/sha256"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// stepEnv is one seeded simulated tenant plus a signer and TSA, for the split-step tests.
type stepEnv struct {
	cfg Config
}

func newStepEnv(t *testing.T, profile sim.Profile) stepEnv {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	set, err := fixture.LoadFile(filepath.Join(filepath.Dir(file), "..", "..", "fixtures", "sim", "sim-files-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{now: t0}
	srv := sim.NewServer("tenant-steps", sim.DefaultProfile(), t0)
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	prov := &sim.Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: "tenant-steps", MaxRetries: 3}
	store := capture.NewMemory()
	_, gt, err := Seed(context.Background(), prov, set, store, clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetProfile(profile)
	seed := sha256.Sum256([]byte("campaign-steps-test"))
	signer, err := evidence.NewFileSignerFromSeed(seed[:])
	if err != nil {
		t.Fatal(err)
	}
	tsa, err := evidence.NewLocalTSA(clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	return stepEnv{cfg: Config{Provider: prov, GroundTruth: gt, Store: store, Signer: signer, TSA: tsa, TSARootPEM: tsa.RootPEM,
		Recipe: provider.Recipe{Name: "sim-list-all", Provider: "sim", EvidenceType: set.Metadata.EvidenceType, Method: "list",
			PageSize: 10, IncludeDeleted: true, IncludeHistory: true, DownloadContent: true},
		PackDir: filepath.Join(t.TempDir(), "pack"), Now: clk.Now, Sleep: clk.Sleep}}
}

// Positive: plan, collect and finish run as separate steps, with the plan reopened from disk in
// between (as `emctl seed` / `collect` / `reconcile` do in separate processes), give a pack that
// verifies, with the verdict the one-process run gives.
func TestStepsResumePlanGivesVerifiedPack(t *testing.T) {
	for _, tc := range []struct {
		profile sim.Profile
		verdict string
	}{
		{sim.DefaultProfile(), "PASS"},
		{sim.NamedProfiles()["history-removed"], "FAIL"},
	} {
		t.Run(tc.profile.Name, func(t *testing.T) {
			env := newStepEnv(t, tc.profile)
			if _, err := CommitPlan(context.Background(), env.cfg); err != nil {
				t.Fatal(err)
			}
			p, err := ResumePlan(env.cfg)
			if err != nil {
				t.Fatal(err)
			}
			col, err := p.Collect(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			p2, err := ResumePlan(env.cfg) // a third process
			if err != nil {
				t.Fatal(err)
			}
			o, err := p2.Finish(context.Background(), col)
			if err != nil {
				t.Fatal(err)
			}
			if string(o.Result.Verdict) != tc.verdict {
				t.Errorf("verdict %s, want %s", o.Result.Verdict, tc.verdict)
			}
			if rep := evidence.Verify(env.cfg.PackDir, evidence.VerifyOptions{}); !rep.OK {
				t.Fatalf("pack from split steps does not verify:\n%s", rep.Text())
			}
		})
	}
}

// Negative: a plan edited after it was committed, a plan signed by another key, other ground
// truth than the plan pins, and a pack directory with no plan are all refused before collection.
func TestResumePlanRefuses(t *testing.T) {
	env := newStepEnv(t, sim.DefaultProfile())
	if _, err := ResumePlan(env.cfg); err == nil || !strings.Contains(err.Error(), "no committed plan") {
		t.Errorf("no plan yet: %v", err)
	}
	if _, err := CommitPlan(context.Background(), env.cfg); err != nil {
		t.Fatal(err)
	}

	other := env.cfg
	seed := sha256.Sum256([]byte("another key"))
	if other.Signer, _ = evidence.NewFileSignerFromSeed(seed[:]); other.Signer == nil {
		t.Fatal("signer")
	}
	if _, err := ResumePlan(other); err == nil || !strings.Contains(err.Error(), "does not verify") {
		t.Errorf("other key: %v", err)
	}

	gt := *env.cfg.GroundTruth
	gt.SeededAt = "2000-01-01T00:00:00Z"
	other = env.cfg
	other.GroundTruth = &gt
	if _, err := ResumePlan(other); err == nil || !strings.Contains(err.Error(), "not the one the signed plan pins") {
		t.Errorf("other ground truth: %v", err)
	}

	planPath := filepath.Join(env.cfg.PackDir, evidence.FilePlan)
	b, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, []byte(strings.Replace(string(b), `"pageSize":10`, `"pageSize":11`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ResumePlan(env.cfg); err == nil || !strings.Contains(err.Error(), "edited after it was committed") {
		t.Errorf("edited plan: %v", err)
	}
}
