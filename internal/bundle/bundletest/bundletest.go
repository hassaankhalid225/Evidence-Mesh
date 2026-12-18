// Package bundletest builds run stores and period packs for tests: a simulated tenant, real
// campaigns, a signing key with a key history, and a development TSA on a controlled clock.
// It is used by the bundle and report tests; it is not part of the product.
package bundletest

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/campaign"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/limits"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// T0 is the time of the first run in Standard.
var T0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// Clock is shared by the sim server, campaign and TSA so the test controls every time.
type Clock struct{ T time.Time }

func (c *Clock) Now() time.Time { c.T = c.T.Add(time.Second); return c.T }

// Env is a run store with its signing key, key history, TSA and clock.
type Env struct {
	Store   bundle.Store
	Signer  evidence.Signer // a file key by default; NewWithSigner takes any signer (for example a KMS key)
	TSA     *evidence.LocalTSA
	Clock   *Clock
	Set     *fixture.Set
	Runs    []string // run IDs in order
	History []byte   // publisher key history (root key added before the first run)
	// Limitations are declared in the plans of later runs (documented known limitations).
	Limitations []reconcile.Limitation
	// PathB, when set, makes later runs dual-path runs (ADR-0017): this recipe is collected as
	// the second official path.
	PathB *provider.Recipe
	// Root, when set, is the key verifiers pin (Strict); nil means Signer. Set it when Signer is
	// a later key of the history (for example a KMS key that took over from the file root key).
	Root ed25519.PublicKey
}

// LoadSet loads fixtures/sim/<name>.yaml.
func LoadSet(t *testing.T, name string) *fixture.Set {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	set, err := fixture.LoadFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "fixtures", "sim", name+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// New returns an empty store whose key history adds the signing key before T0.
func New(t *testing.T) *Env {
	t.Helper()
	seed := sha256.Sum256([]byte("evidencemesh-bundle-test"))
	signer, err := evidence.NewFileSignerFromSeed(seed[:])
	if err != nil {
		t.Fatal(err)
	}
	return NewWithSigner(t, signer)
}

// NewWithSigner is New with the given signing key as the history's root key.
func NewWithSigner(t *testing.T, signer evidence.Signer) *Env {
	t.Helper()
	set := LoadSet(t, "sim-chat-core")
	c := &Clock{T: T0}
	tsa, err := evidence.NewLocalTSA(c.Now)
	if err != nil {
		t.Fatal(err)
	}
	e := &Env{Store: bundle.Store{Root: t.TempDir()}, Signer: signer, TSA: tsa, Clock: c, Set: set}
	c.T = T0.Add(-30 * time.Minute) // after the test TSA certificate starts (T0-1h), before the first run
	hp := filepath.Join(t.TempDir(), "history.jsonl")
	if err := evidence.AppendKeyEvent(context.Background(), hp, evidence.AddKeyEvent(signer.Public(), "root"), signer, tsa, nil); err != nil {
		t.Fatal(err)
	}
	if e.History, err = os.ReadFile(hp); err != nil {
		t.Fatal(err)
	}
	return e
}

// Run performs one campaign at time at with the given provider profile, stores its pack in the
// store and appends it to the store's ledger — exactly what `emctl demo --store` does, including
// the limitations registry reference and the drift preview sealed into the manifest (rule set
// rs-1.7.0).
func (e *Env) Run(t *testing.T, at time.Time, p sim.Profile) {
	t.Helper()
	e.Prepare(t, at, p).Record(t)
}

// Pending is a run whose pack is sealed and stored but not yet appended to the ledger.
type Pending struct {
	env *Env
	out *campaign.Outcome
	dir string
	rep *evidence.Report
}

// Prepare is the first half of Run: the campaign, with its drift transitions previewed against
// the store's ledger as it is now, sealed and stored. Record appends it. Two runs of one stream
// prepared before either is recorded are concurrent runs (P13 warns about the later one).
func (e *Env) Prepare(t *testing.T, at time.Time, p sim.Profile) *Pending {
	t.Helper()
	e.Clock.T = at
	srv := sim.NewServer("tenant-b", sim.DefaultProfile(), at)
	hs := httptest.NewServer(srv)
	defer hs.Close()
	prov := &sim.Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: "tenant-b", MaxRetries: 3}
	mem := capture.NewMemory()
	ctx := context.Background()
	// As `emctl demo --store`: the test plan is pre-registered before seeding and versioned
	// against the stream's latest plan in the store's ledger (ADR-0026).
	l, err := drift.LoadFile(e.Store.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	recipe := provider.Recipe{Name: "sim-list-all", Provider: "sim", EvidenceType: e.Set.Metadata.EvidenceType, Method: "list",
		PageSize: 10, IncludeDeleted: true, IncludeHistory: true, DownloadContent: true}
	exp, err := campaign.Expand(prov, e.Set)
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(e.Store.Root, bundle.DirRuns, ".pending")
	regHash, err := limits.Hash()
	if err != nil {
		t.Fatal(err)
	}
	out, err := campaign.RunPreRegistered(ctx, campaign.Config{
		Registry: &evidence.RegistryRef{Version: limits.Version, Hash: regHash},
		Provider: prov, Store: mem, Signer: e.Signer, TSA: e.TSA, TSARootPEM: e.TSA.RootPEM, KeyHistory: e.History,
		PackDir: tmp, Now: e.Clock.Now, Limitations: e.Limitations, PathB: e.PathB, Recipe: recipe,
		PreviousPlan: l.LatestPlan(bundle.StreamID("sim", e.Set.Metadata.EvidenceType, e.Set.Metadata.Name, recipe.Name)),
		DriftPreview: func(stream string, pv *evidence.PlanVersion, res *reconcile.Result) (*evidence.DriftRecord, error) {
			l, err := drift.LoadFile(e.Store.LedgerPath(), drift.DefaultPolicy)
			if err != nil {
				return nil, err
			}
			o := drift.ObservationFromResult(stream, "run_preview", "", "", res)
			o.Plan = pv
			return l.Preview(o).Record(stream, drift.DefaultPolicy), nil
		},
	}, exp, func(*provider.GroundTruth) { srv.SetProfile(p) })
	if err != nil {
		t.Fatal(err)
	}
	dir := e.Store.RunDir(out.Manifest.RunID)
	if err := os.Rename(tmp, dir); err != nil {
		t.Fatal(err)
	}
	rep := evidence.Verify(dir, e.Strict())
	if !rep.OK {
		t.Fatalf("run pack does not verify:\n%s", rep.Text())
	}
	return &Pending{env: e, out: out, dir: dir, rep: rep}
}

// Record appends a prepared run to the store's ledger.
func (r *Pending) Record(t *testing.T) {
	t.Helper()
	e := r.env
	mb, err := os.ReadFile(filepath.Join(r.dir, evidence.FileManifest))
	if err != nil {
		t.Fatal(err)
	}
	l, err := drift.LoadFile(e.Store.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(bundle.Observation(r.out.Manifest, mb, r.rep.ManifestTime, r.out.Result)); err != nil {
		t.Fatal(err)
	}
	if err := l.SaveFile(e.Store.LedgerPath()); err != nil {
		t.Fatal(err)
	}
	e.Runs = append(e.Runs, r.out.Manifest.RunID)
}

// Gap records a gap for the env's stream (the stream of its last run) at time at.
func (e *Env) Gap(t *testing.T, at time.Time, g drift.Gap) {
	t.Helper()
	l, err := drift.LoadFile(e.Store.LedgerPath(), drift.DefaultPolicy)
	if err != nil || len(l.Entries) == 0 {
		t.Fatalf("gap needs a ledger with a run first: %v", err)
	}
	stream := l.Entries[len(l.Entries)-1].Observation.Stream
	if _, err := l.Append(drift.GapObservation(stream, at.UTC().Format(time.RFC3339Nano), g)); err != nil {
		t.Fatal(err)
	}
	if err := l.SaveFile(e.Store.LedgerPath()); err != nil {
		t.Fatal(err)
	}
}

// Head publishes the store ledger's current head at time at into the store's heads file and
// returns that file's path.
func (e *Env) Head(t *testing.T, at time.Time) string {
	t.Helper()
	l, err := drift.LoadFile(e.Store.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	e.Clock.T = at
	path := filepath.Join(e.Store.Root, bundle.FileHeads)
	if _, err := bundle.AppendHead(context.Background(), path, l, e.Signer, e.TSA, at); err != nil {
		t.Fatal(err)
	}
	return path
}

// Strict returns verify options with the signing key and TSA root supplied independently.
func (e *Env) Strict() evidence.VerifyOptions {
	pool, err := evidence.PoolFromPEM(e.TSA.RootPEM)
	if err != nil {
		panic(err)
	}
	root := e.Root
	if root == nil {
		root = e.Signer.Public()
	}
	return evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{root}, TSARoots: pool, KeyHistory: e.strictHistory()}
}

// strictHistory is the history Strict supplies: only with Root set (a later key signs), since
// the key history is then what links Signer to the pinned root.
func (e *Env) strictHistory() []byte {
	if e.Root == nil {
		return nil
	}
	return e.History
}

// Build seals a period pack for [from, to] into a new temporary directory.
func (e *Env) Build(t *testing.T, from, to time.Time) (string, *bundle.Index) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "period")
	e.Clock.T = to.Add(time.Minute)
	idx, err := bundle.Build(context.Background(), bundle.BuildInput{
		Store: e.Store, From: from, To: to, OutDir: out, Signer: e.Signer, TSA: e.TSA, TSARootPEM: e.TSA.RootPEM, Now: e.Clock.T,
		KeyHistory: e.History,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out, idx
}

// Standard returns a store with one stream: baseline, drift ×2 (confirmed), baseline (resolved) — one hour apart.
func Standard(t *testing.T) *Env {
	t.Helper()
	e := New(t)
	drifted, ok := sim.NamedProfiles()["edit-flag-removed"]
	if !ok {
		t.Fatal("profile edit-flag-removed missing")
	}
	e.Run(t, T0, sim.DefaultProfile())
	e.Run(t, T0.Add(1*time.Hour), drifted)
	e.Run(t, T0.Add(2*time.Hour), drifted)
	e.Run(t, T0.Add(3*time.Hour), sim.DefaultProfile())
	return e
}
