package evidence_test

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

	"github.com/hassaankhalid225/evidence-mesh/internal/campaign"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func fixedSigner(t *testing.T) *evidence.FileSigner {
	t.Helper()
	seed := sha256.Sum256([]byte("evidencemesh-test-signer"))
	s, err := evidence.NewFileSignerFromSeed(seed[:])
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// clock returns a monotonic fake clock that advances one second per call.
func clock() func() time.Time {
	n := 0
	return func() time.Time { n++; return t0.Add(time.Duration(n) * time.Second) }
}

type built struct {
	dir    string
	signer evidence.Signer
	tsa    *evidence.LocalTSA
	out    *campaign.Outcome
}

// buildPack seeds sim-chat-core into a sim server with the given profile and produces a pack.
func buildPack(t *testing.T, p sim.Profile, baseline []string) built {
	t.Helper()
	return buildPackSigned(t, p, baseline, fixedSigner(t))
}

// buildPackSigned is buildPack with a given signer (for example one with a message limit).
func buildPackSigned(t *testing.T, p sim.Profile, baseline []string, signer evidence.Signer) built {
	t.Helper()
	return buildPackAfterSeed(t, p, nil, baseline, signer)
}

// buildPackAfterSeed is buildPackSigned with an optional profile switched to after seeding (a
// change in the tenant or the provider after the ground truth was established).
func buildPackAfterSeed(t *testing.T, p sim.Profile, after *sim.Profile, baseline []string, signer evidence.Signer, opts ...packOption) built {
	t.Helper()
	var setup packSetup
	for _, o := range opts {
		o(&setup)
	}
	_, file, _, _ := runtime.Caller(0)
	set, err := fixture.LoadFile(filepath.Join(filepath.Dir(file), "..", "..", "fixtures", "sim", "sim-chat-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	srv := sim.NewServer("tenant-ev", p, t0)
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	prov := &sim.Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: "tenant-ev", MaxRetries: 3}
	store := capture.NewMemory()
	now := clock()
	tsa := setup.tsa
	if tsa == nil {
		if tsa, err = evidence.NewLocalTSA(now); err != nil {
			t.Fatal(err)
		}
	}
	b := built{dir: t.TempDir(), signer: signer, tsa: tsa}
	// The publisher's key history: the root key added (and so valid) before the run.
	hpath := filepath.Join(t.TempDir(), "history.jsonl")
	if err := evidence.AppendKeyEvent(context.Background(), hpath, evidence.AddKeyEvent(b.signer.Public(), "root"), b.signer, tsa, nil); err != nil {
		t.Fatal(err)
	}
	history, err := os.ReadFile(hpath)
	if err != nil {
		t.Fatal(err)
	}
	cfg := campaign.Config{
		Provider: prov, Store: store, Signer: b.signer, TSA: tsa, TSARootPEM: tsa.RootPEM, KeyHistory: history,
		PackDir: b.dir, Now: now, BaselineSchema: baseline, Build: setup.build, PathB: setup.pathB, PreviousPlan: setup.previousPlan,
		Registry: setup.registry, DriftPreview: setup.drift,
		Recipe: provider.Recipe{Name: "sim-list-all", Provider: "sim", EvidenceType: "sim-chat-core", Method: "list",
			PageSize: 10, IncludeDeleted: true, IncludeHistory: true, DownloadContent: true},
	}
	switchAfterSeed := func(*provider.GroundTruth) {
		if after != nil {
			srv.SetProfile(*after)
		}
	}
	if setup.legacyOrder {
		// Seed first, then plan (rule sets before plan-before-seed, ADR-0026).
		_, gt, err := campaign.Seed(context.Background(), prov, set, store, now)
		if err != nil {
			t.Fatal(err)
		}
		switchAfterSeed(gt)
		cfg.GroundTruth = gt
		if b.out, err = campaign.Run(context.Background(), cfg); err != nil {
			t.Fatal(err)
		}
		return b
	}
	exp, err := campaign.Expand(prov, set)
	if err != nil {
		t.Fatal(err)
	}
	if b.out, err = campaign.RunPreRegistered(context.Background(), cfg, exp, switchAfterSeed); err != nil {
		t.Fatal(err)
	}
	return b
}

// packSetup holds optional settings of buildPackAfterSeed.
type packSetup struct {
	tsa   *evidence.LocalTSA    // nil: a new development TSA
	build *evidence.BuildRecord // nil: the test binary's own build (evidence.CurrentBuild)
	pathB *provider.Recipe      // a second official path (dual-path run, ADR-0017); nil: none
	// legacyOrder seeds before the plan, as before plan-before-seed (ADR-0026): the pack is sealed
	// under the rule set before it. Default: the plan is pre-registered before seeding.
	legacyOrder bool
	// previousPlan is the stream's previous plan version (ADR-0026); nil: none.
	previousPlan *evidence.PlanVersion
	// registry and drift are the run record's registry reference and drift preview (rs-1.7.0).
	registry *evidence.RegistryRef
	drift    func(string, *evidence.PlanVersion, *reconcile.Result) (*evidence.DriftRecord, error)
}

type packOption func(*packSetup)

func withTSA(tsa *evidence.LocalTSA) packOption    { return func(s *packSetup) { s.tsa = tsa } }
func withBuild(b *evidence.BuildRecord) packOption { return func(s *packSetup) { s.build = b } }
func withPathB(r provider.Recipe) packOption       { return func(s *packSetup) { s.pathB = &r } }
func withLegacyOrder() packOption                  { return func(s *packSetup) { s.legacyOrder = true } }
func withPreviousPlan(p evidence.PlanVersion) packOption {
	return func(s *packSetup) { s.previousPlan = &p }
}

func (b built) strict() evidence.VerifyOptions {
	pool, err := evidence.PoolFromPEM(b.tsa.RootPEM)
	if err != nil {
		panic(err)
	}
	return evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{b.signer.Public()}, TSARoots: pool}
}

func failed(r *evidence.Report) []string {
	var out []string
	for _, c := range r.Checks {
		if !c.OK {
			out = append(out, c.ID+" "+c.Title+": "+c.Detail)
		}
	}
	return out
}

func TestPackVerifiesStrictly(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	if b.out.Result.Verdict != reconcile.Pass {
		t.Fatalf("clean run verdict %s", b.out.Result.Verdict)
	}
	rep := evidence.Verify(b.dir, b.strict())
	if !rep.OK {
		t.Fatalf("strict verify failed:\n%s", strings.Join(failed(rep), "\n"))
	}
	for _, c := range rep.Checks {
		if c.Warning {
			t.Errorf("unexpected warning with independently supplied trust: %s", c.ID)
		}
	}
	want := map[string]bool{}
	for i := 1; i <= 18; i++ {
		want[idOf(i)] = true
	}
	for _, c := range rep.Checks {
		delete(want, c.ID)
	}
	if len(want) != 0 {
		t.Errorf("checks not run: %v", want)
	}
	if !rep.PlanTime.Before(rep.ManifestTime) {
		t.Errorf("plan time %v should be before manifest time %v", rep.PlanTime, rep.ManifestTime)
	}
	if rep.Manifest.Wording != evidence.WordingText {
		t.Error("manifest wording statement missing")
	}
}

func idOf(i int) string {
	if i < 10 {
		return "V0" + string(rune('0'+i))
	}
	return "V1" + string(rune('0'+i-10))
}

func TestPackVerifiesWithShippedTrustButWarns(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	rep := evidence.Verify(b.dir, evidence.VerifyOptions{})
	if !rep.OK {
		t.Fatalf("verify failed:\n%s", strings.Join(failed(rep), "\n"))
	}
	warned := map[string]bool{}
	for _, c := range rep.Checks {
		if c.Warning {
			warned[c.ID] = true
		}
	}
	if !warned["V01"] || !warned["V04"] {
		t.Errorf("expected warnings on V01 (key) and V04 (TSA root), got %v", warned)
	}
	if !strings.Contains(rep.Text(), "V14") {
		t.Error("text report should list checks")
	}
}

// Every file in the pack (except the unsigned human guide) must be tamper-evident.
func TestEveryPackFileIsTamperEvident(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	var files []string
	err := filepath.WalkDir(b.dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(b.dir, p)
			files = append(files, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, rel := range files {
		if rel == evidence.FileVerifyGuide {
			continue
		}
		// Only a sample of captures (they share one code path) to keep the test fast.
		if strings.HasPrefix(rel, evidence.DirCaptures+"/") {
			checked++
			if checked > 5 {
				continue
			}
		}
		t.Run(rel, func(t *testing.T) {
			dir := copyDir(t, b.dir)
			p := filepath.Join(dir, filepath.FromSlash(rel))
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			mut := flipOne(data)
			if err := os.Chmod(p, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, mut, 0o600); err != nil {
				t.Fatal(err)
			}
			if rep := evidence.Verify(dir, b.strict()); rep.OK {
				t.Fatalf("tampering with %s was not detected (strict trust)", rel)
			}
			if rep := evidence.Verify(dir, evidence.VerifyOptions{}); rep.OK {
				t.Fatalf("tampering with %s was not detected (shipped trust)", rel)
			}
		})
	}
}

// flipOne changes one meaningful byte: inside JSON we change a digit or letter so the file stays
// parseable where possible (the harder case for a verifier).
func flipOne(b []byte) []byte {
	out := append([]byte(nil), b...)
	for i := len(out) / 2; i < len(out); i++ {
		c := out[i]
		switch {
		case c >= '0' && c <= '8':
			out[i] = c + 1
			return out
		case c >= 'a' && c <= 'y':
			out[i] = c + 1
			return out
		}
	}
	out[len(out)/2] ^= 0x01
	return out
}

func copyDir(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(p)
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

func TestRemovedOrAddedCaptureIsDetected(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	dir := copyDir(t, b.dir)
	shards, _ := os.ReadDir(filepath.Join(dir, evidence.DirCaptures))
	shard := filepath.Join(dir, evidence.DirCaptures, shards[0].Name())
	files, _ := os.ReadDir(shard)
	if err := os.Remove(filepath.Join(shard, files[0].Name())); err != nil {
		t.Fatal(err)
	}
	if evidence.Verify(dir, b.strict()).OK {
		t.Error("removed capture not detected")
	}
	dir2 := copyDir(t, b.dir)
	extra := []byte(`{"injected":true}`)
	sum := sha256.Sum256(extra)
	h := hexOf(sum[:])
	if err := os.MkdirAll(filepath.Join(dir2, evidence.DirCaptures, h[:2]), 0o755); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir2, evidence.DirCaptures, h[:2], h)
	if err := os.WriteFile(name, extra, 0o600); err != nil {
		t.Fatal(err)
	}
	if evidence.Verify(dir2, b.strict()).OK {
		t.Error("injected capture not detected")
	}
	dir3 := copyDir(t, b.dir)
	if err := os.WriteFile(filepath.Join(dir3, "notes.txt"), []byte("unsigned claim"), 0o600); err != nil {
		t.Fatal(err)
	}
	if evidence.Verify(dir3, b.strict()).OK {
		t.Error("unexpected extra file not detected")
	}
}

func hexOf(b []byte) string {
	const h = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, h[c>>4], h[c&15])
	}
	return string(out)
}

func TestWrongKeyAndUntrustedTSARejected(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	other := sha256.Sum256([]byte("someone else"))
	os2, _ := evidence.NewFileSignerFromSeed(other[:])
	opts := b.strict()
	opts.TrustedKeys = []ed25519.PublicKey{os2.Public()}
	if evidence.Verify(b.dir, opts).OK {
		t.Error("pack verified against the wrong publisher key")
	}
	otherTSA, err := evidence.NewLocalTSA(nil)
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := evidence.PoolFromPEM(otherTSA.RootPEM)
	opts = b.strict()
	opts.TSARoots = pool
	if evidence.Verify(b.dir, opts).OK {
		t.Error("timestamps accepted under an unrelated TSA root")
	}
}

// A re-signed manifest whose results were altered must still fail: the verifier recomputes the
// results from ground truth and collection and does not trust the manifest's own claim.
func TestResignedFalseResultIsCaught(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	dir := copyDir(t, b.dir)
	raw, err := os.ReadFile(filepath.Join(dir, evidence.FileManifest))
	if err != nil {
		t.Fatal(err)
	}
	var m evidence.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m.Results.Verdict = reconcile.Fail
	m.ResultHash, _ = evidence.ResultHash(&m.Results)
	resign(t, dir, b, &m)
	rep := evidence.Verify(dir, b.strict())
	if rep.OK {
		t.Fatal("altered-but-resigned result was accepted")
	}
	for _, f := range failed(rep) {
		if strings.HasPrefix(f, "V14") {
			return
		}
	}
	t.Errorf("expected V14 recomputation failure, got %v", failed(rep))
}

// Re-signing the plan after the fact (to change the method) is caught by timestamp order and the
// plan reference.
func TestPlanSwappedAfterResultsIsCaught(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	dir := copyDir(t, b.dir)
	raw, _ := os.ReadFile(filepath.Join(dir, evidence.FilePlan))
	var p evidence.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	p.Recipe.PageSize = 50
	w := &evidence.Writer{Dir: dir, Signer: b.signer, TSA: b.tsa}
	if _, err := w.CommitPlan(context.Background(), &p); err != nil {
		t.Fatal(err)
	}
	rep := evidence.Verify(dir, b.strict())
	if rep.OK {
		t.Fatal("swapped plan accepted")
	}
	ids := map[string]bool{}
	for _, f := range failed(rep) {
		ids[f[:3]] = true
	}
	if !ids["V07"] || !ids["V08"] {
		t.Errorf("expected V07 (order) and V08 (reference) failures, got %v", failed(rep))
	}
}

func resign(t *testing.T, dir string, b built, m *evidence.Manifest) {
	t.Helper()
	payload, _, err := evidence.CanonicalSHA256(m)
	if err != nil {
		t.Fatal(err)
	}
	env, err := evidence.SignEnvelope(evidence.PayloadTypeManifest, payload, b.signer)
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := evidence.SignatureBytes(env)
	d := sha256.Sum256(sig)
	tok, err := b.tsa.Timestamp(context.Background(), d[:])
	if err != nil {
		t.Fatal(err)
	}
	envJSON, _ := evidence.MarshalEnvelope(env)
	for name, data := range map[string][]byte{evidence.FileManifest: payload, evidence.FileManifestEnvelope: envJSON, evidence.FileManifestTS: tok} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Provider drift is carried faithfully into the pack and the verifier reproduces the FAIL.
func TestDriftRunProducesVerifiableFail(t *testing.T) {
	p := sim.DefaultProfile()
	p.ExposeEditFlag = false
	b := buildPack(t, p, nil)
	if b.out.Result.Verdict != reconcile.Fail {
		t.Fatalf("verdict %s, want FAIL", b.out.Result.Verdict)
	}
	rep := evidence.Verify(b.dir, b.strict())
	if !rep.OK {
		t.Fatalf("verify failed:\n%s", strings.Join(failed(rep), "\n"))
	}
	if rep.Recomputed.Verdict != reconcile.Fail {
		t.Errorf("recomputed verdict %s", rep.Recomputed.Verdict)
	}
}

// A pre-registered schema baseline is honoured by both the run and the independent recomputation.
func TestBaselineSchemaIsRecomputed(t *testing.T) {
	first := buildPack(t, sim.DefaultProfile(), nil)
	base := append([]string{"$.items[].fields.legacyField:string"}, first.out.Schema...)
	b := buildPack(t, sim.DefaultProfile(), base)
	found := false
	for _, f := range b.out.Result.Findings {
		if f.Rule == "STRUCT-001" {
			found = true
		}
	}
	if !found {
		t.Fatal("removed field in baseline should raise STRUCT-001")
	}
	if rep := evidence.Verify(b.dir, b.strict()); !rep.OK {
		t.Fatalf("verify failed:\n%s", strings.Join(failed(rep), "\n"))
	}
}

// A path missing from the baseline is new in this run: its STRUCT-001 finding links the first
// request whose response shows it, and the independent recomputation reproduces that link (V14).
func TestNewSchemaPathLinksItsFirstRequest(t *testing.T) {
	first := buildPack(t, sim.DefaultProfile(), nil)
	newPath := "$.items[].fields.text:string"
	var base []string
	for _, p := range first.out.Schema {
		if p != newPath {
			base = append(base, p)
		}
	}
	if len(base) == len(first.out.Schema) {
		t.Fatalf("%s not in the fingerprint %v", newPath, first.out.Schema)
	}
	b := buildPack(t, sim.DefaultProfile(), base)
	var f *reconcile.Finding
	for i := range b.out.Result.Findings {
		if b.out.Result.Findings[i].Rule == "STRUCT-001" && b.out.Result.Findings[i].Field == newPath {
			f = &b.out.Result.Findings[i]
		}
	}
	if f == nil || len(f.Requests) != 1 || f.RawRef == "" {
		t.Fatalf("STRUCT-001 for the new path: %+v", f)
	}
	rep := evidence.Verify(b.dir, b.strict())
	if !rep.OK {
		t.Fatalf("verify failed:\n%s", strings.Join(failed(rep), "\n"))
	}
	if c := checkOf(rep, "V18"); !c.OK {
		t.Errorf("V18: %+v", c)
	}
}

// Every finding of a drift run carries its category and links request rows and captures that are
// in the pack (V18, PRD FR-ENG-06).
func TestDriftRunFindingLinksResolve(t *testing.T) {
	p := sim.DefaultProfile()
	p.ExposeEditFlag = false
	b := buildPack(t, p, nil)
	if len(b.out.Result.Findings) == 0 {
		t.Fatal("no findings")
	}
	for _, f := range b.out.Result.Findings {
		if f.Category == "" || f.RawRef == "" || len(f.Requests) == 0 {
			t.Errorf("finding %s lacks a link: category %q rawRef %q requests %v", f.Signature(), f.Category, f.RawRef, f.Requests)
		}
	}
	rep := evidence.Verify(b.dir, b.strict())
	c := checkOf(rep, "V18")
	if !rep.OK || !c.OK || !strings.Contains(c.Detail, "links resolved") {
		t.Fatalf("V18 %+v\n%s", c, strings.Join(failed(rep), "\n"))
	}
}

// A re-signed manifest whose findings link a request row or capture that is not in the pack, or
// carry the wrong category, fails V18 (and V14, since the results no longer match).
func TestResignedBrokenFindingLinksFailV18(t *testing.T) {
	p := sim.DefaultProfile()
	p.ExposeEditFlag = false
	b := buildPack(t, p, nil)
	for name, mutate := range map[string]func(f *reconcile.Finding){
		"unknown request row": func(f *reconcile.Finding) { f.Requests = append(f.Requests, 999999) },
		"capture not shipped": func(f *reconcile.Finding) { f.RawRef = strings.Repeat("ab", 32) },
		"wrong category":      func(f *reconcile.Finding) { f.Category = reconcile.NotAnError },
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyDir(t, b.dir)
			raw, err := os.ReadFile(filepath.Join(dir, evidence.FileManifest))
			if err != nil {
				t.Fatal(err)
			}
			var m evidence.Manifest
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			mutate(&m.Results.Findings[0])
			m.ResultHash, _ = evidence.ResultHash(&m.Results)
			resign(t, dir, b, &m)
			rep := evidence.Verify(dir, b.strict())
			ids := map[string]bool{}
			for _, f := range failed(rep) {
				ids[f[:3]] = true
			}
			if rep.OK || !ids["V18"] || !ids["V14"] {
				t.Errorf("failed checks %v, want V14 and V18", failed(rep))
			}
		})
	}
}

func TestDSSERejectsTypeConfusion(t *testing.T) {
	s := fixedSigner(t)
	env, err := evidence.SignEnvelope(evidence.PayloadTypePlan, []byte(`{"a":1}`), s)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]ed25519.PublicKey{s.KeyID(): s.Public()}
	if _, _, err := evidence.VerifyEnvelope(env, evidence.PayloadTypeManifest, keys); err == nil {
		t.Error("a plan envelope must not verify as a manifest")
	}
	if _, _, err := evidence.VerifyEnvelope(env, evidence.PayloadTypePlan, keys); err != nil {
		t.Errorf("valid envelope rejected: %v", err)
	}
	if !bytes.HasPrefix(evidence.PAE("t", []byte("x")), []byte("DSSEv1 1 t 1 x")) {
		t.Errorf("PAE format: %q", evidence.PAE("t", []byte("x")))
	}
}

func TestGenerateKeyRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	s, err := evidence.GenerateKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := evidence.GenerateKey(dir); err == nil {
		t.Error("second GenerateKey in the same dir must refuse to overwrite")
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, m := range matches {
		fi, _ := os.Stat(m)
		if strings.HasSuffix(m, "signing-key.pem") && fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("private key %s is group/world accessible: %v", m, fi.Mode())
		}
	}
	_ = s
}

// Gap found in review: a re-signed manifest that changes only the displayed results (keeping the
// recorded result hash) must not verify.
func TestResignedDisplayedVerdictIsCaught(t *testing.T) {
	p := sim.DefaultProfile()
	p.ExposeEditFlag = false
	b := buildPack(t, p, nil)
	dir := copyDir(t, b.dir)
	raw, _ := os.ReadFile(filepath.Join(dir, evidence.FileManifest))
	var m evidence.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m.Results.Verdict = reconcile.Pass
	m.Results.Findings = nil
	resign(t, dir, b, &m)
	rep := evidence.Verify(dir, b.strict())
	if rep.OK {
		t.Fatal("manifest displaying PASS for a FAIL run was accepted")
	}
	if !strings.Contains(rep.Text(), "recomputed verdict is FAIL") {
		t.Errorf("text should state the recomputed verdict:\n%s", rep.Text())
	}
}

// Gap found in review: changing the ground-truth catalogue (what the provider is declared to
// expose) after the plan, and re-signing the manifest, must not verify.
func TestGroundTruthCatalogueChangedAfterPlanIsCaught(t *testing.T) {
	p := sim.DefaultProfile()
	p.ExposeEditFlag = false
	b := buildPack(t, p, nil)
	dir := copyDir(t, b.dir)
	gtPath := filepath.Join(dir, evidence.FileGroundTruth)
	raw, _ := os.ReadFile(gtPath)
	var gt provider.GroundTruth
	if err := json.Unmarshal(raw, &gt); err != nil {
		t.Fatal(err)
	}
	for k, ks := range gt.Cat {
		ks.Observability.EditFlag = false
		ks.Observability.EditHistory = false
		gt.Cat[k] = ks
	}
	gtBytes, gtHash, err := evidence.CanonicalSHA256(&gt)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(gtPath, 0o600)
	if err := os.WriteFile(gtPath, gtBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	mraw, _ := os.ReadFile(filepath.Join(dir, evidence.FileManifest))
	var m evidence.Manifest
	_ = json.Unmarshal(mraw, &m)
	m.GroundTruthSHA256 = gtHash
	var col provider.Collection
	craw, _ := os.ReadFile(filepath.Join(dir, evidence.FileCollection))
	_ = json.Unmarshal(craw, &col)
	var plan evidence.Plan
	praw, _ := os.ReadFile(filepath.Join(dir, evidence.FilePlan))
	_ = json.Unmarshal(praw, &plan)
	res := reconcile.Reconcile(&gt, &col, reconcile.Options{SeedSettle: plan.SeedSettle})
	if res.Verdict != reconcile.Pass {
		t.Fatalf("precondition: relaxed catalogue should PASS, got %s", res.Verdict)
	}
	m.Results = *res
	m.ResultHash, _ = evidence.ResultHash(res)
	resign(t, dir, b, &m)
	rep := evidence.Verify(dir, b.strict())
	if rep.OK {
		t.Fatal("ground truth relaxed after the plan was accepted")
	}
	if !strings.Contains(strings.Join(failed(rep), "\n"), "V09") {
		t.Errorf("expected V09 failure, got %v", failed(rep))
	}
}

func TestSmuggledNonHexCaptureAndBadJSONAreCaught(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	dir := copyDir(t, b.dir)
	name := strings.Repeat("z", 64)
	if err := os.MkdirAll(filepath.Join(dir, evidence.DirCaptures, "zz"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, evidence.DirCaptures, "zz", name), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if evidence.Verify(dir, b.strict()).OK {
		t.Error("non-hex capture file accepted")
	}
	dir2 := copyDir(t, b.dir)
	if err := os.WriteFile(filepath.Join(dir2, evidence.FileCollection), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep := evidence.Verify(dir2, b.strict())
	if rep.OK || !strings.Contains(strings.Join(failed(rep), "\n"), "V12 Collection integrity: collection.json is not valid JSON") {
		t.Errorf("bad JSON not reported under V12: %v", failed(rep))
	}
}

// shippedHistory returns the pack's key history and a copy path where events can be appended.
func shippedHistory(t *testing.T, b built) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(b.dir, filepath.FromSlash(evidence.FileKeyHistory)))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "history.jsonl")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func checkOf(r *evidence.Report, id string) evidence.Check {
	for _, c := range r.Checks {
		if c.ID == id {
			return c
		}
	}
	return evidence.Check{}
}

// FR-EVD-11 acceptance: after the publisher rotates to a new key and retires the old one, a pack
// signed earlier with the old key still verifies offline against the updated history.
func TestPackSignedWithRetiredKeyStillVerifies(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	hp := shippedHistory(t, b)
	seed := sha256.Sum256([]byte("evidencemesh-next-key"))
	next, err := evidence.NewFileSignerFromSeed(seed[:])
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := evidence.AppendKeyEvent(ctx, hp, evidence.AddKeyEvent(next.Public(), "rotation"), b.signer, b.tsa, nil); err != nil {
		t.Fatal(err)
	}
	if err := evidence.AppendKeyEvent(ctx, hp, evidence.KeyEvent{Type: evidence.KeyRetire, KeyID: b.signer.KeyID(), Reason: "rotation"}, next, b.tsa, nil); err != nil {
		t.Fatal(err)
	}
	updated, err := os.ReadFile(hp)
	if err != nil {
		t.Fatal(err)
	}
	opts := b.strict()
	opts.KeyHistory = updated
	rep := evidence.Verify(b.dir, opts)
	if !rep.OK || !strings.Contains(checkOf(rep, "V17").Detail, "3 events") {
		t.Fatalf("pack signed before rotation does not verify:\n%s", rep.Text())
	}
}

func TestRevokedKeyFailsV17(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	hp := shippedHistory(t, b)
	// Compromised since before the manifest was signed: the pack must fail.
	since := t0.Format(time.RFC3339)
	if err := evidence.AppendKeyEvent(context.Background(), hp, evidence.KeyEvent{Type: evidence.KeyRevoke, KeyID: b.signer.KeyID(), CompromisedSince: since, Reason: "leaked"}, b.signer, b.tsa, nil); err != nil {
		t.Fatal(err)
	}
	updated, _ := os.ReadFile(hp)
	opts := b.strict()
	opts.KeyHistory = updated
	rep := evidence.Verify(b.dir, opts)
	if c := checkOf(rep, "V17"); rep.OK || c.OK || !strings.Contains(c.Detail, "compromised") {
		t.Fatalf("pack signed by a revoked key verified:\n%s", rep.Text())
	}
}

func TestKeyHistoryV17Cases(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	// No history anywhere: a warning, not a failure.
	if err := os.Remove(filepath.Join(b.dir, filepath.FromSlash(evidence.FileKeyHistory))); err != nil {
		t.Fatal(err)
	}
	rep := evidence.Verify(b.dir, b.strict())
	if c := checkOf(rep, "V17"); !rep.OK || !c.Warning {
		t.Fatalf("no history: want OK with V17 warning:\n%s", rep.Text())
	}
	// A supplied history whose root is not the supplied key is rejected.
	other := sha256.Sum256([]byte("not-the-publisher"))
	os2, _ := evidence.NewFileSignerFromSeed(other[:])
	hp := filepath.Join(t.TempDir(), "h.jsonl")
	if err := evidence.AppendKeyEvent(context.Background(), hp, evidence.AddKeyEvent(os2.Public(), "x"), os2, b.tsa, nil); err != nil {
		t.Fatal(err)
	}
	foreign, _ := os.ReadFile(hp)
	opts := b.strict()
	opts.KeyHistory = foreign
	if rep := evidence.Verify(b.dir, opts); rep.OK || checkOf(rep, "V17").OK {
		t.Fatalf("history with a foreign root accepted:\n%s", rep.Text())
	}
	// A corrupt shipped history is a V17 failure, and an unexpected file elsewhere in keys/ is not
	// mistaken for a history.
	if err := os.WriteFile(filepath.Join(b.dir, filepath.FromSlash(evidence.FileKeyHistory)), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rep := evidence.Verify(b.dir, b.strict()); rep.OK || checkOf(rep, "V17").OK {
		t.Fatalf("corrupt shipped history accepted:\n%s", rep.Text())
	}
}
