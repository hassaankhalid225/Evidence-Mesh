package bundle_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/campaign"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// fakeClock is shared by the sim server, campaign and TSA so the test controls every time.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { c.now = c.now.Add(time.Second); return c.now }

type env struct {
	store   bundle.Store
	signer  *evidence.FileSigner
	tsa     *evidence.LocalTSA
	clock   *fakeClock
	set     *fixture.Set
	runs    []string // run IDs in order
	history []byte   // publisher key history (root key added before the first run)
}

func loadSet(t *testing.T, name string) *fixture.Set {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	set, err := fixture.LoadFile(filepath.Join(filepath.Dir(file), "..", "..", "fixtures", "sim", name+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func newEnv(t *testing.T) *env {
	t.Helper()
	set := loadSet(t, "sim-chat-core")
	seed := sha256.Sum256([]byte("evidencemesh-bundle-test"))
	signer, err := evidence.NewFileSignerFromSeed(seed[:])
	if err != nil {
		t.Fatal(err)
	}
	c := &fakeClock{now: t0}
	tsa, err := evidence.NewLocalTSA(c.Now)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{store: bundle.Store{Root: t.TempDir()}, signer: signer, tsa: tsa, clock: c, set: set}
	c.now = t0.Add(-30 * time.Minute) // after the test TSA certificate starts (t0-1h), before the first run
	hp := filepath.Join(t.TempDir(), "history.jsonl")
	if err := evidence.AppendKeyEvent(context.Background(), hp, evidence.AddKeyEvent(signer.Public(), "root"), signer, tsa, nil); err != nil {
		t.Fatal(err)
	}
	if e.history, err = os.ReadFile(hp); err != nil {
		t.Fatal(err)
	}
	return e
}

// run performs one campaign at time at with the given provider profile, stores its pack in the
// store and appends it to the store's ledger — exactly what `emctl demo --store` does.
func (e *env) run(t *testing.T, at time.Time, p sim.Profile) {
	t.Helper()
	e.clock.now = at
	srv := sim.NewServer("tenant-b", sim.DefaultProfile(), at)
	hs := httptest.NewServer(srv)
	defer hs.Close()
	prov := &sim.Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: "tenant-b", MaxRetries: 3}
	mem := capture.NewMemory()
	ctx := context.Background()
	_, gt, err := campaign.Seed(ctx, prov, e.set, mem, e.clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetProfile(p)
	tmp := filepath.Join(e.store.Root, bundle.DirRuns, ".pending")
	out, err := campaign.Run(ctx, campaign.Config{
		Provider: prov, GroundTruth: gt, Store: mem, Signer: e.signer, TSA: e.tsa, TSARootPEM: e.tsa.RootPEM, KeyHistory: e.history,
		PackDir: tmp, Now: e.clock.Now,
		Recipe: provider.Recipe{Name: "sim-list-all", Provider: "sim", EvidenceType: e.set.Metadata.EvidenceType, Method: "list",
			PageSize: 10, IncludeDeleted: true, IncludeHistory: true, DownloadContent: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := e.store.RunDir(out.Manifest.RunID)
	if err := os.Rename(tmp, dir); err != nil {
		t.Fatal(err)
	}
	rep := evidence.Verify(dir, e.strict())
	if !rep.OK {
		t.Fatalf("run pack does not verify:\n%s", rep.Text())
	}
	mb, err := os.ReadFile(filepath.Join(dir, evidence.FileManifest))
	if err != nil {
		t.Fatal(err)
	}
	l, err := drift.LoadFile(e.store.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(bundle.Observation(out.Manifest, mb, rep.ManifestTime, out.Result)); err != nil {
		t.Fatal(err)
	}
	if err := l.SaveFile(e.store.LedgerPath()); err != nil {
		t.Fatal(err)
	}
	e.runs = append(e.runs, out.Manifest.RunID)
}

func (e *env) strict() evidence.VerifyOptions {
	pool, err := evidence.PoolFromPEM(e.tsa.RootPEM)
	if err != nil {
		panic(err)
	}
	return evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{e.signer.Public()}, TSARoots: pool}
}

func (e *env) build(t *testing.T, from, to time.Time) (string, *bundle.Index) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "period")
	e.clock.now = to.Add(time.Minute)
	idx, err := bundle.Build(context.Background(), bundle.BuildInput{
		Store: e.store, From: from, To: to, OutDir: out, Signer: e.signer, TSA: e.tsa, TSARootPEM: e.tsa.RootPEM, Now: e.clock.now,
		KeyHistory: e.history,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out, idx
}

// standard store: baseline, drift ×2 (confirmed), baseline (resolved) — one hour apart.
func standard(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	drifted, ok := sim.NamedProfiles()["edit-flag-removed"]
	if !ok {
		t.Fatal("profile edit-flag-removed missing")
	}
	e.run(t, t0, sim.DefaultProfile())
	e.run(t, t0.Add(1*time.Hour), drifted)
	e.run(t, t0.Add(2*time.Hour), drifted)
	e.run(t, t0.Add(3*time.Hour), sim.DefaultProfile())
	return e
}

func failedChecks(r *bundle.Report) []string {
	var out []string
	for _, c := range r.Checks {
		if !c.OK {
			out = append(out, c.ID)
		}
	}
	return out
}

func copyDir(t *testing.T, src string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "copy")
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		b, err := os.ReadFile(p) // #nosec G304 -- test temp dir
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestBuildAndVerify(t *testing.T) {
	e := standard(t)
	dir, idx := e.build(t, t0.Add(-time.Hour), t0.Add(4*time.Hour))
	if len(idx.Runs) != 4 {
		t.Fatalf("runs = %d, want 4", len(idx.Runs))
	}
	if len(idx.Summary) != 1 || idx.Summary[0].Pass != 2 || idx.Summary[0].Fail != 2 {
		t.Fatalf("summary = %+v", idx.Summary)
	}
	if len(idx.OpenIssues) != 0 {
		t.Fatalf("open issues at period end = %+v, want none (drift resolved)", idx.OpenIssues)
	}
	var sawConfirmed, sawResolved bool
	for _, ev := range idx.DriftEvents {
		sawConfirmed = sawConfirmed || ev.To == drift.Confirmed
		sawResolved = sawResolved || ev.To == drift.Resolved
	}
	if !sawConfirmed || !sawResolved {
		t.Fatalf("drift events missing confirmed/resolved: %+v", idx.DriftEvents)
	}
	for name, opts := range map[string]evidence.VerifyOptions{"strict": e.strict(), "shipped": {}} {
		rep := bundle.Verify(dir, opts)
		if !rep.OK {
			t.Fatalf("%s verification failed:\n%s", name, rep.Text())
		}
	}
	if txt := bundle.Verify(dir, e.strict()).Text(); !strings.Contains(txt, "period pack verified") {
		t.Fatalf("text lacks result line:\n%s", txt)
	}
}

// A period that ends while drift is confirmed reports it as an open issue at period end, even
// though the store later resolved it: the pack describes the period, not the present.
func TestOpenIssuesAtPeriodEnd(t *testing.T) {
	e := standard(t)
	dir, idx := e.build(t, t0.Add(-time.Hour), t0.Add(2*time.Hour+30*time.Minute))
	if len(idx.Runs) != 3 {
		t.Fatalf("runs = %d, want 3", len(idx.Runs))
	}
	if len(idx.OpenIssues) == 0 {
		t.Fatal("confirmed drift at period end not reported as open")
	}
	for _, i := range idx.OpenIssues {
		if i.Status != drift.Confirmed {
			t.Fatalf("issue status = %s, want confirmed", i.Status)
		}
	}
	if rep := bundle.Verify(dir, e.strict()); !rep.OK {
		t.Fatalf("verification failed:\n%s", rep.Text())
	}
}

// A stream that stops running during the period is still listed, with zero runs, rather than
// silently disappearing from a bundle built for "all streams".
func TestQuietStreamStaysVisible(t *testing.T) {
	e := newEnv(t)
	chat := e.set
	e.run(t, t0, sim.DefaultProfile())
	e.set = loadSet(t, "sim-files-core")
	e.run(t, t0.Add(time.Hour), sim.DefaultProfile())
	e.run(t, t0.Add(25*time.Hour), sim.DefaultProfile())
	e.set = chat
	// Period covers only the second day: the chat stream did not run in it.
	dir, idx := e.build(t, t0.Add(24*time.Hour), t0.Add(26*time.Hour))
	if len(idx.Streams) != 2 || len(idx.Runs) != 1 {
		t.Fatalf("streams %v runs %d, want 2 streams and 1 run", idx.Streams, len(idx.Runs))
	}
	var quiet bool
	for _, s := range idx.Summary {
		quiet = quiet || (strings.Contains(s.Stream, "sim-chat-core") && s.Runs == 0)
	}
	if !quiet {
		t.Fatalf("quiet chat stream not listed with zero runs: %+v", idx.Summary)
	}
	if rep := bundle.Verify(dir, e.strict()); !rep.OK {
		t.Fatalf("verification failed:\n%s", rep.Text())
	}
}

func TestBuildRejectsBadInput(t *testing.T) {
	e := standard(t)
	ctx := context.Background()
	base := bundle.BuildInput{Store: e.store, Signer: e.signer, TSA: e.tsa, Now: t0.Add(5 * time.Hour)}
	cases := map[string]func(in *bundle.BuildInput){
		"empty period":   func(in *bundle.BuildInput) { in.From, in.To = t0, t0 },
		"no runs":        func(in *bundle.BuildInput) { in.From, in.To = t0.Add(-48*time.Hour), t0.Add(-24*time.Hour) },
		"unknown stream": func(in *bundle.BuildInput) { in.From, in.To, in.Streams = t0, t0.Add(4*time.Hour), []string{"nope"} },
	}
	for name, mod := range cases {
		in := base
		in.OutDir = filepath.Join(t.TempDir(), "out")
		mod(&in)
		if _, err := bundle.Build(ctx, in); err == nil {
			t.Errorf("%s: Build succeeded", name)
		}
	}
	in := base
	in.From, in.To, in.OutDir = t0.Add(-time.Hour), t0.Add(4*time.Hour), t.TempDir() // exists
	if _, err := bundle.Build(ctx, in); err == nil {
		t.Error("Build overwrote an existing directory")
	}
	// A run listed in the ledger whose pack is missing from the store cannot be bundled.
	if err := os.RemoveAll(e.store.RunDir(e.runs[1])); err != nil {
		t.Fatal(err)
	}
	in.OutDir = filepath.Join(t.TempDir(), "out")
	if _, err := bundle.Build(ctx, in); err == nil {
		t.Error("Build succeeded with a run pack missing from the store")
	}
}

func TestTamperDetected(t *testing.T) {
	e := standard(t)
	dir, _ := e.build(t, t0.Add(-time.Hour), t0.Add(4*time.Hour))
	failRun := e.runs[1]
	cases := []struct {
		name string
		mod  func(t *testing.T, d string)
		want string
	}{
		{"omit a failing run", func(t *testing.T, d string) {
			must(t, os.RemoveAll(filepath.Join(d, bundle.DirRuns, failRun)))
		}, "P08"},
		{"edit a verdict in the ledger", func(t *testing.T, d string) {
			p := filepath.Join(d, bundle.FileLedger)
			b := read(t, p)
			must(t, os.WriteFile(p, bytes.Replace(b, []byte(`"verdict":"FAIL"`), []byte(`"verdict":"PASS"`), 1), 0o600))
		}, "P04"},
		{"drop the last ledger entries", func(t *testing.T, d string) {
			p := filepath.Join(d, bundle.FileLedger)
			lines := bytes.SplitAfter(read(t, p), []byte("\n"))
			must(t, os.WriteFile(p, bytes.Join(lines[:2], nil), 0o600))
		}, "P04"},
		{"edit the readable index", func(t *testing.T, d string) {
			p := filepath.Join(d, bundle.FileIndex)
			b := read(t, p)
			must(t, os.WriteFile(p, bytes.Replace(b, []byte(`"FAIL"`), []byte(`"PASS"`), 1), 0o600))
		}, "P03"},
		{"corrupt the index signature", func(t *testing.T, d string) {
			p := filepath.Join(d, bundle.FileIndexEnvelope)
			var env map[string]any
			must(t, json.Unmarshal(read(t, p), &env))
			sigs := env["signatures"].([]any)
			sigs[0].(map[string]any)["sig"] = "AAAA"
			b, _ := json.Marshal(env)
			must(t, os.WriteFile(p, b, 0o600))
		}, "P02"},
		{"tamper a capture inside a run", func(t *testing.T, d string) {
			caps := filepath.Join(d, bundle.DirRuns, e.runs[0], "captures")
			shard, _ := os.ReadDir(caps)
			files, _ := os.ReadDir(filepath.Join(caps, shard[0].Name()))
			p := filepath.Join(caps, shard[0].Name(), files[0].Name())
			must(t, os.WriteFile(p, append(read(t, p), 'x'), 0o600))
		}, "P08"},
		{"add an unlisted run", func(t *testing.T, d string) {
			src := filepath.Join(d, bundle.DirRuns, e.runs[0])
			must(t, os.Rename(copyDir(t, src), filepath.Join(d, bundle.DirRuns, "run_00000000000000000000000000000000")))
		}, "P09"},
		{"add a stray file", func(t *testing.T, d string) {
			must(t, os.WriteFile(filepath.Join(d, "notes.txt"), []byte("hi"), 0o600))
		}, "P09"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := copyDir(t, dir)
			tc.mod(t, d)
			rep := bundle.Verify(d, e.strict())
			if rep.OK {
				t.Fatalf("tampering not detected:\n%s", rep.Text())
			}
			if f := failedChecks(rep); !contains(f, tc.want) {
				t.Fatalf("failed checks %v, want %s among them:\n%s", f, tc.want, rep.Text())
			}
		})
	}
}

// A pack signed by another key fails strict verification even though it is internally consistent.
func TestWrongKeyRejected(t *testing.T) {
	e := standard(t)
	dir, _ := e.build(t, t0.Add(-time.Hour), t0.Add(4*time.Hour))
	other := sha256.Sum256([]byte("someone else"))
	os2, err := evidence.NewFileSignerFromSeed(other[:])
	if err != nil {
		t.Fatal(err)
	}
	opts := e.strict()
	opts.TrustedKeys = []ed25519.PublicKey{os2.Public()}
	if rep := bundle.Verify(dir, opts); rep.OK || !contains(failedChecks(rep), "P02") {
		t.Fatalf("pack verified against the wrong key:\n%s", rep.Text())
	}
}

// P10: a later pack whose ledger extends the earlier one passes; a ledger rebuilt without a run
// (re-signed by the key holder, so P01–P09 all pass) is caught against the earlier pack.
func TestContinuityAcrossPacks(t *testing.T) {
	e := standard(t)
	first, _ := e.build(t, t0.Add(-time.Hour), t0.Add(4*time.Hour))
	e.run(t, t0.Add(5*time.Hour), sim.DefaultProfile())
	second, _ := e.build(t, t0.Add(4*time.Hour), t0.Add(6*time.Hour))
	if rep := bundle.VerifyAfter(second, first, e.strict()); !rep.OK {
		t.Fatalf("continuing ledger rejected:\n%s", rep.Text())
	}
	// The key holder rebuilds the ledger from scratch without the first failing run.
	l, err := drift.LoadFile(e.store.LedgerPath(), drift.DefaultPolicy)
	must(t, err)
	rebuilt, err := drift.NewLedger(drift.DefaultPolicy)
	must(t, err)
	for _, en := range l.Entries {
		if en.Observation.RunID == e.runs[1] {
			continue
		}
		_, err := rebuilt.Append(en.Observation)
		must(t, err)
	}
	must(t, rebuilt.SaveFile(e.store.LedgerPath()))
	must(t, os.RemoveAll(e.store.RunDir(e.runs[1])))
	forged, _ := e.build(t, t0.Add(-time.Hour), t0.Add(6*time.Hour))
	if rep := bundle.Verify(forged, e.strict()); !rep.OK {
		t.Fatalf("re-signed pack should pass P01–P09 on its own:\n%s", rep.Text())
	}
	rep := bundle.VerifyAfter(forged, first, e.strict())
	if rep.OK || !contains(failedChecks(rep), "P10") {
		t.Fatalf("rebuilt ledger not detected by P10:\n%s", rep.Text())
	}
	if rep := bundle.VerifyAfter(second, filepath.Join(t.TempDir(), "missing"), e.strict()); rep.OK {
		t.Fatal("P10 passed against a missing earlier pack")
	}
}

// A key revoked as compromised before the bundle was sealed fails P02 when the verifier is given
// the publisher's current key history; without it, the shipped (older) history passes.
func TestRevokedKeyFailsBundle(t *testing.T) {
	e := standard(t)
	dir, _ := e.build(t, t0.Add(-time.Hour), t0.Add(4*time.Hour))
	if rep := bundle.Verify(dir, e.strict()); !rep.OK || !strings.Contains(rep.Text(), "shipped key history") {
		t.Fatalf("bundle with shipped history:\n%s", rep.Text())
	}
	hp := filepath.Join(t.TempDir(), "history.jsonl")
	must(t, os.WriteFile(hp, e.history, 0o600))
	e.clock.now = t0.Add(10 * time.Hour)
	must(t, evidence.AppendKeyEvent(context.Background(), hp, evidence.KeyEvent{Type: evidence.KeyRevoke, KeyID: e.signer.KeyID(),
		CompromisedSince: t0.Add(2 * time.Hour).Format(time.RFC3339), Reason: "leaked"}, e.signer, e.tsa, nil))
	opts := e.strict()
	opts.KeyHistory = read(t, hp)
	rep := bundle.Verify(dir, opts)
	if rep.OK || !contains(failedChecks(rep), "P02") {
		t.Fatalf("bundle signed by a revoked key verified:\n%s", rep.Text())
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
