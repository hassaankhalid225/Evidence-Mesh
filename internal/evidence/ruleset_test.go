package evidence_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/campaign"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Multi-rule-set verification (PRD F-ENG-07, EVIDENCE_PACK_SPEC.md §10): a pack is verified under
// the rule set it names, so packs sealed under every released rule set keep verifying.

// testdata/rulesets/<rule set>/pack is a real pack sealed by a build that used that rule set, with
// the publisher's root key (root-key.pub.pem) and development TSA root (tsa-root.pem) next to it.
// They were made with `emctl demo --fixtures <dir holding only fixtures/sim/sim-files-core.yaml>
// --drift <profile> --out <dir>` by the builds of these commits:
//
//	rs-1.0.0: 3f2f8cf (last engine on rs-1.0.0), seed-item-lost: FAIL, 2 findings
//	rs-1.1.0: c581c4f (last engine on rs-1.1.0), seed-item-lost: SEED_INCOMPLETE (seed check)
//	rs-1.2.0: 3e66a31, seed-item-lost-during-collection: SEED_INCOMPLETE (settle window recorded,
//	          stability re-read: tenant-instability-suspected)
//	rs-1.3.0: bff3872, seed-item-lost: SEED_INCOMPLETE (findings carry evidence links)
//	rs-1.4.0: 02db85c, seed-item-lost: SEED_INCOMPLETE; and listing-cap/: `emctl demo
//	          --fixtures <dir holding only fixtures/probes/sim/sim-chat-listing-cap.yaml> --drift
//	          silent-listing-cap`: PASS with one COMP-001 finding classed expected under the
//	          documented cap sim-chat-listing-cap
//	rs-1.5.0: 65fc9c0 (sealed by a build of 510c03c), seed-item-lost: SEED_INCOMPLETE; and
//	          dual-path/: `emctl demo --fixtures <dir holding only fixtures/sim/sim-files-core.yaml>
//	          --path-b export --drift export-drops-item`: FAIL, path A PASS, path B FAIL, one
//	          XPATH-001 for each item the export path drops (ADR-0017)
//	rs-1.6.0: 36d58ce, seed-item-lost: SEED_INCOMPLETE. The new behaviour (seedCheck.notObservable
//	          for a deleted item of a kind whose catalogue does not show deleted items) cannot show
//	          in a simulator pack: every simulator kind shows deleted items. It is covered by
//	          internal/reconcile/deletednotobservable_test.go and the Slack and Microsoft 365 seed
//	          verifier tests.
//	rs-1.7.0: sealed by a build of 67feb13, seed-item-lost: SEED_INCOMPLETE with the run record
//	          (V22); and drift-record/ (internal/evidence/runrecord_test.go)
//	rs-1.8.0: sealed by a build of merge commit d638489 (rs-1.7.0 plus PlanBeforeSeed),
//	          seed-item-lost: SEED_INCOMPLETE, the run record (V22) and the plan pre-registered
//	          before seeding (V23, plan 1.0.0); and plan-change/: two `emctl demo --fixtures <dir
//	          holding only fixtures/sim/sim-files-core.yaml> --store <store>` runs, the second with
//	          `--requirement-profile` (one criterion's requirement text): the second run's pack,
//	          PASS, plan 1.1.0 superseding the first plan's definition, with a drift record that
//	          names the plan change (ADR-0026).
//
// seed-item-lost loses one seeded file from the simulated tenant after seeding: FAIL under rs-1.0.0
// (no seed verification), SEED_INCOMPLETE under rs-1.1.0. Only public keys and certificates are
// committed.
var committedVerdicts = map[string]reconcile.Verdict{
	"rs-1.0.0": reconcile.Fail,
	"rs-1.1.0": reconcile.SeedIncomplete,
	"rs-1.2.0": reconcile.SeedIncomplete,
	"rs-1.3.0": reconcile.SeedIncomplete,
	"rs-1.4.0": reconcile.SeedIncomplete,
	"rs-1.5.0": reconcile.SeedIncomplete,
	"rs-1.6.0": reconcile.SeedIncomplete,
	"rs-1.7.0": reconcile.SeedIncomplete,
	"rs-1.8.0": reconcile.SeedIncomplete,
}

// committedPack returns the committed test pack of a rule set (sub: further path elements, e.g.
// "listing-cap") and the options that verify it with independently supplied trust.
func committedPack(t *testing.T, id string, sub ...string) (string, evidence.VerifyOptions) {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Join(append([]string{filepath.Dir(file), "testdata", "rulesets", id}, sub...)...)
	keyPEM, err := os.ReadFile(filepath.Join(dir, "root-key.pub.pem"))
	if err != nil {
		t.Fatalf("released rule set %s has no committed test pack (EVIDENCE_PACK_SPEC.md §10, step 5): %v", id, err)
	}
	key, err := evidence.ParsePublicKeyPEM(keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	rootPEM, err := os.ReadFile(filepath.Join(dir, "tsa-root.pem"))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := evidence.PoolFromPEM(rootPEM)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "pack"), evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{key}, TSARoots: pool}
}

// Every released rule set has a committed pack sealed by a real build, and each one verifies
// strictly with this verifier, recomputed under its own rule set.
func TestCommittedPackOfEveryReleasedRuleSetVerifies(t *testing.T) {
	for _, rs := range reconcile.ReleasedRuleSets() {
		t.Run(rs.ID, func(t *testing.T) {
			dir, opts := committedPack(t, rs.ID)
			rep := evidence.Verify(dir, opts)
			if !rep.OK {
				t.Fatalf("pack sealed under %s does not verify:\n%s", rs.ID, strings.Join(failed(rep), "\n"))
			}
			for _, c := range rep.Checks {
				if c.Warning {
					t.Errorf("warning with independently supplied trust: %s %s", c.ID, c.Detail)
				}
			}
			if rep.Recomputed == nil || rep.Recomputed.RuleSet != rs.ID || rep.Manifest.Versions.RuleSet != rs.ID {
				t.Fatalf("not recomputed under %s: %+v", rs.ID, rep.Recomputed)
			}
			if want, ok := committedVerdicts[rs.ID]; ok && rep.Recomputed.Verdict != want {
				t.Errorf("recomputed verdict %s, want %s", rep.Recomputed.Verdict, want)
			}
			if rs.SeedCheck != (rep.Recomputed.SeedCheck != nil) {
				t.Errorf("%s: seed check present = %v", rs.ID, rep.Recomputed.SeedCheck != nil)
			}
			if rs.StabilityReRead && rep.Recomputed.StabilityCheck == nil {
				t.Errorf("the %s test pack should carry a stability check", rs.ID)
			}
			// V18 checks finding evidence links from rs-1.3.0; older packs have none to check.
			if v18 := checkOf(rep, "V18"); !v18.OK || rs.FindingTrace == strings.Contains(v18.Detail, "not applicable") {
				t.Errorf("V18 %v: %s", v18.OK, v18.Detail)
			}
			for _, f := range rep.Recomputed.Findings {
				if rs.FindingTrace != (f.Category != "") || rs.FindingTrace != (len(f.Requests) > 0) {
					t.Errorf("%s: finding %s category %q requests %v", rs.ID, f.Signature(), f.Category, f.Requests)
				}
			}
			if v10 := checkOf(rep, "V10"); !strings.Contains(v10.Detail, "recomputed under "+rs.ID) {
				t.Errorf("V10 detail %q", v10.Detail)
			}
			// An item proof from the older pack verifies too (I-checks do not depend on the rule set).
			p := proofFromDir(t, dir, evidence.ItemSelector{Index: 0})
			if pr := evidence.VerifyItemProof(marshalProof(t, p), opts, evidence.ProofExpect{}); !pr.OK {
				t.Errorf("item proof: %v", proofFailed(pr))
			}
		})
	}
}

type sealSpec struct {
	semantics string       // released rule set whose semantics compute the results
	label     string       // rule set written into the plan and results ("" = semantics)
	seed      bool         // pre-register seed verification and record a read-back
	after     *sim.Profile // provider behaviour after seeding (nil: unchanged)
	plan      func(*evidence.Plan)
	fixture   string // fixture set under fixtures/ ("": sim/sim-chat-core.yaml)
}

var lostProfile = func() *sim.Profile { p := sim.NamedProfiles()["seed-item-lost"]; return &p }()

// sealUnder seals a pack the way an engine using rule set s.semantics did, through the production
// Writer (plan committed before collection, then sealed): the test counterpart of an old build.
func sealUnder(t *testing.T, s sealSpec) built {
	t.Helper()
	rs, err := reconcile.LookupRuleSet(s.semantics)
	if err != nil {
		t.Fatal(err)
	}
	if s.label == "" {
		s.label = rs.ID
	}
	ctx := context.Background()
	_, file, _, _ := runtime.Caller(0)
	if s.fixture == "" {
		s.fixture = "sim/sim-chat-core.yaml"
	}
	set, err := fixture.LoadFile(filepath.Join(filepath.Dir(file), "..", "..", "fixtures", filepath.FromSlash(s.fixture)))
	if err != nil {
		t.Fatal(err)
	}
	srv := sim.NewServer("tenant-rs", sim.DefaultProfile(), t0)
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	sp := &sim.Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: "tenant-rs", MaxRetries: 3}
	store := capture.NewMemory()
	now := clock()
	_, gt, err := campaign.Seed(ctx, sp, set, store, now)
	if err != nil {
		t.Fatal(err)
	}
	if s.after != nil {
		srv.SetProfile(*s.after)
	}
	tsa, err := evidence.NewLocalTSA(now)
	if err != nil {
		t.Fatal(err)
	}
	b := built{dir: t.TempDir(), signer: fixedSigner(t), tsa: tsa}
	b.out = &campaign.Outcome{PackDir: b.dir}
	recipe := provider.Recipe{Name: "sim-list-all", Provider: "sim", EvidenceType: set.Metadata.Name, Method: "list",
		PageSize: 10, IncludeDeleted: true, IncludeHistory: true, DownloadContent: true}
	plan, err := evidence.BuildPlan(gt, recipe, nil, "test", now())
	if err != nil {
		t.Fatal(err)
	}
	plan.RuleSet, plan.RuleCatalogueHash = s.label, rs.CatalogueSHA256
	if !rs.SeedCheck { // the acceptance criteria of that rule set: no SEED_INCOMPLETE rule
		plan.Acceptance = plan.Acceptance[1:]
	}
	if s.seed {
		plan.SeedVerification = provider.SeedVerificationReadBack
	}
	if s.plan != nil {
		s.plan(plan)
	}
	w := &evidence.Writer{Dir: b.dir, Signer: b.signer, TSA: tsa, TSARootPEM: tsa.RootPEM}
	planHash, err := w.CommitPlan(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	var rb *provider.SeedReadBack
	if s.seed {
		if rb, err = sp.VerifySeed(ctx, gt, store); err != nil {
			t.Fatal(err)
		}
	}
	started := now()
	col, err := sp.Collect(ctx, gt, recipe, store)
	if err != nil {
		t.Fatal(err)
	}
	ended := now()
	col.SeedReadBack = rb
	res := reconcile.ReconcileUnder(rs, gt, col, reconcile.Options{SeedVerification: s.seed, Limitations: plan.Limitations})
	res.RuleSet = s.label
	b.out.Result = res
	if b.out.Manifest, err = w.Seal(ctx, evidence.SealInput{
		Plan: plan, PlanPayloadSHA256: planHash, GroundTruth: gt, Collection: col, Result: res, Store: store,
		EngineVersion: "test", CollectorVersion: "sim/test", CollectionStarted: started, CollectionEnded: ended,
	}); err != nil {
		t.Fatal(err)
	}
	return b
}

func readManifest(t *testing.T, dir string) *evidence.Manifest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, evidence.FileManifest))
	if err != nil {
		t.Fatal(err)
	}
	var m evidence.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return &m
}

// Packs sealed under rs-1.0.0 and rs-1.1.0 semantics both verify, each recomputed under its own
// rule set, and the recomputation is deterministic.
func TestPacksSealedUnderOlderRuleSetsVerify(t *testing.T) {
	cases := []struct {
		spec sealSpec
		want reconcile.Verdict
	}{
		{sealSpec{semantics: "rs-1.0.0"}, reconcile.Pass},
		{sealSpec{semantics: "rs-1.0.0", after: lostProfile}, reconcile.Fail},
		{sealSpec{semantics: "rs-1.1.0", seed: true}, reconcile.Pass},
		{sealSpec{semantics: "rs-1.1.0", seed: true, after: lostProfile}, reconcile.SeedIncomplete},
	}
	for _, tc := range cases {
		name := tc.spec.semantics + "/" + string(tc.want)
		t.Run(name, func(t *testing.T) {
			b := sealUnder(t, tc.spec)
			if b.out.Result.Verdict != tc.want {
				t.Fatalf("sealed verdict %s, want %s", b.out.Result.Verdict, tc.want)
			}
			rep := evidence.Verify(b.dir, b.strict())
			if !rep.OK {
				t.Fatalf("does not verify:\n%s", strings.Join(failed(rep), "\n"))
			}
			if rep.Recomputed.RuleSet != tc.spec.semantics || rep.Recomputed.Verdict != tc.want {
				t.Errorf("recomputed %s %s", rep.Recomputed.RuleSet, rep.Recomputed.Verdict)
			}
			again := sealUnder(t, tc.spec)
			h1, _ := evidence.ResultHash(b.out.Result)
			h2, _ := evidence.ResultHash(again.out.Result)
			r1, _ := evidence.ResultHash(rep.Recomputed)
			if h1 != h2 || h1 != r1 {
				t.Errorf("result hashes differ: sealed %s, sealed again %s, recomputed %s", h1, h2, r1)
			}
		})
	}
}

// A pack naming a rule set this verifier does not have fails V10 with a specific reason and is
// not recomputed (V14 fails); it never passes silently.
func TestUnknownRuleSetFailsWithSpecificReason(t *testing.T) {
	cases := []struct{ label, want string }{
		{"rs-99.0.0", `rule set "rs-99.0.0" is newer than this verifier`},
		{"rs-0.1.0", `rule set "rs-0.1.0" is not a released rule set`},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			b := sealUnder(t, sealSpec{semantics: reconcile.RuleSetVersion, label: tc.label, seed: true})
			rep := evidence.Verify(b.dir, b.strict())
			if rep.OK {
				t.Fatal("a pack under an unknown rule set was accepted")
			}
			v10, v14 := checkOf(rep, "V10"), checkOf(rep, "V14")
			if v10.OK || !strings.Contains(v10.Detail, tc.want) || !strings.Contains(v10.Detail, reconcile.RuleSetVersion) {
				t.Errorf("V10 %v: %s", v10.OK, v10.Detail)
			}
			if v14.OK || !strings.Contains(v14.Detail, "not recomputed") || rep.Recomputed != nil {
				t.Errorf("V14 %v: %s", v14.OK, v14.Detail)
			}
			if got := failed(rep); len(got) != 2 {
				t.Errorf("only V10 and V14 should fail, got %v", got)
			}
		})
	}
}

// Someone holding the signing key alters the verdict of an rs-1.0.0 pack and re-signs it: the
// recomputation under rs-1.0.0 still catches it.
func TestAlteredVerdictUnderOlderRuleSetIsCaught(t *testing.T) {
	b := sealUnder(t, sealSpec{semantics: "rs-1.0.0", after: lostProfile})
	for _, v := range []reconcile.Verdict{reconcile.Pass, reconcile.Warn, reconcile.Inconclusive} {
		dir := copyDir(t, b.dir)
		m := readManifest(t, dir)
		m.Results.Verdict = v
		m.ResultHash, _ = evidence.ResultHash(&m.Results)
		resign(t, dir, b, m)
		rep := evidence.Verify(dir, b.strict())
		if rep.OK || checkOf(rep, "V14").OK {
			t.Errorf("FAIL re-signed as %s under rs-1.0.0 was accepted: %v", v, failed(rep))
		}
		if !checkOf(rep, "V10").OK {
			t.Errorf("%s is a verdict of rs-1.0.0; V10 should pass: %s", v, checkOf(rep, "V10").Detail)
		}
	}
}

// SEED_INCOMPLETE and seed verification did not exist in rs-1.0.0, so a pack that names rs-1.0.0
// and carries them is rejected, whether a key holder re-signed it or an engine sealed it that way.
func TestSeedIncompleteUnderRS100IsRejected(t *testing.T) {
	t.Run("re-signed manifest", func(t *testing.T) {
		b := sealUnder(t, sealSpec{semantics: "rs-1.0.0", after: lostProfile})
		dir := copyDir(t, b.dir)
		m := readManifest(t, dir)
		m.Results.Verdict = reconcile.SeedIncomplete
		m.Results.SeedCheck = &reconcile.SeedCheck{Items: 1, Missing: []reconcile.SeedIssue{{Key: "x", Explanation: "lost"}}}
		m.ResultHash, _ = evidence.ResultHash(&m.Results)
		resign(t, dir, b, m)
		rep := evidence.Verify(dir, b.strict())
		v10 := checkOf(rep, "V10")
		if rep.OK || v10.OK || checkOf(rep, "V14").OK {
			t.Fatalf("accepted: %v", failed(rep))
		}
		for _, want := range []string{`verdict "SEED_INCOMPLETE" cannot be given under rs-1.0.0`, "results.seedCheck is present"} {
			if !strings.Contains(v10.Detail, want) {
				t.Errorf("V10 detail lacks %q: %s", want, v10.Detail)
			}
		}
	})
	t.Run("sealed with rs-1.1.0 semantics but labelled rs-1.0.0", func(t *testing.T) {
		b := sealUnder(t, sealSpec{semantics: "rs-1.1.0", label: "rs-1.0.0", seed: true, after: lostProfile})
		if b.out.Result.Verdict != reconcile.SeedIncomplete {
			t.Fatalf("verdict %s", b.out.Result.Verdict)
		}
		rep := evidence.Verify(b.dir, b.strict())
		v10 := checkOf(rep, "V10")
		if rep.OK || v10.OK || checkOf(rep, "V14").OK {
			t.Fatalf("accepted: %v", failed(rep))
		}
		for _, want := range []string{"cannot be given under rs-1.0.0", "plan.seedVerification is set", "collection.json has a seedReadBack"} {
			if !strings.Contains(v10.Detail, want) {
				t.Errorf("V10 detail lacks %q: %s", want, v10.Detail)
			}
		}
		if rep.Recomputed.Verdict != reconcile.Fail {
			t.Errorf("recomputed under rs-1.0.0: %s, want FAIL", rep.Recomputed.Verdict)
		}
	})
	t.Run("seed read-back kept, relabelled to escape SEED_INCOMPLETE", func(t *testing.T) {
		// A complete, consistent rs-1.0.0 pack except that it still holds a read-back and the
		// pre-registration: a downgrade from rs-1.1.0 that keeps the seed evidence is refused.
		b := sealUnder(t, sealSpec{semantics: "rs-1.0.0", seed: true, after: lostProfile})
		rep := evidence.Verify(b.dir, b.strict())
		if rep.OK || checkOf(rep, "V10").OK {
			t.Fatalf("accepted: %v", failed(rep))
		}
		if !checkOf(rep, "V14").OK {
			t.Errorf("the results are consistent under rs-1.0.0; only V10 should fail: %v", failed(rep))
		}
	})
}

// A plan whose catalogue hash is not the frozen hash of its rule set fails V10.
func TestCatalogueHashOfRuleSetIsChecked(t *testing.T) {
	b := sealUnder(t, sealSpec{semantics: "rs-1.0.0"})
	dir := copyDir(t, b.dir)
	raw, _ := os.ReadFile(filepath.Join(dir, evidence.FilePlan))
	var p evidence.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	p.RuleCatalogueHash = strings.Repeat("0", 64)
	w := &evidence.Writer{Dir: dir, Signer: b.signer, TSA: b.tsa}
	if _, err := w.CommitPlan(context.Background(), &p); err != nil {
		t.Fatal(err)
	}
	rep := evidence.Verify(dir, b.strict())
	if v10 := checkOf(rep, "V10"); v10.OK || !strings.Contains(v10.Detail, "is not the catalogue of rs-1.0.0") {
		t.Errorf("V10 %v: %s", v10.OK, v10.Detail)
	}
}

// The settle window and the stability re-read arrived with rs-1.2.0: an rs-1.1.0 (or rs-1.0.0)
// pack carrying them is rejected, and they never influence the recomputation under those rule sets.
func TestSettleAndStabilityUnderOlderRuleSetsAreRejected(t *testing.T) {
	settle := func(p *evidence.Plan) {
		p.SeedSettle = &provider.SeedSettle{WindowMillis: 2000, FirstBackoffMillis: 100, MaxBackoffMillis: 500, Source: "test"}
	}
	stability := func(p *evidence.Plan) { p.StabilityReRead = provider.StabilityReReadByID }
	cases := []struct {
		name string
		spec sealSpec
		want string
	}{
		{"rs-1.1.0 with plan.seedSettle", sealSpec{semantics: "rs-1.1.0", seed: true, after: lostProfile, plan: settle},
			"plan.seedSettle is set, but the settle window is not part of rs-1.1.0"},
		{"rs-1.1.0 with plan.stabilityReRead", sealSpec{semantics: "rs-1.1.0", seed: true, after: lostProfile, plan: stability},
			"plan.stabilityReRead is set, but the stability re-read is not part of rs-1.1.0"},
		{"rs-1.0.0 with plan.stabilityReRead", sealSpec{semantics: "rs-1.0.0", plan: stability},
			"plan.stabilityReRead is set, but the stability re-read is not part of rs-1.0.0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := sealUnder(t, tc.spec)
			rep := evidence.Verify(b.dir, b.strict())
			if v10 := checkOf(rep, "V10"); rep.OK || v10.OK || !strings.Contains(v10.Detail, tc.want) {
				t.Fatalf("V10 %v: %s", v10.OK, v10.Detail)
			}
			// The fields did not change the recomputation: it matches what the old engine sealed.
			if !checkOf(rep, "V14").OK || rep.Recomputed.StabilityCheck != nil {
				t.Errorf("V14: %s", checkOf(rep, "V14").Detail)
			}
		})
	}
	t.Run("rs-1.1.0 with a re-signed results.stabilityCheck", func(t *testing.T) {
		b := sealUnder(t, sealSpec{semantics: "rs-1.1.0", seed: true})
		dir := copyDir(t, b.dir)
		m := readManifest(t, dir)
		m.Results.StabilityCheck = &reconcile.StabilityCheck{Keys: []string{"x"}, Label: reconcile.TenantInstabilitySuspected}
		m.Results.Verdict = reconcile.SeedIncomplete
		m.ResultHash, _ = evidence.ResultHash(&m.Results)
		resign(t, dir, b, m)
		rep := evidence.Verify(dir, b.strict())
		v10 := checkOf(rep, "V10")
		if rep.OK || v10.OK || checkOf(rep, "V14").OK || !strings.Contains(v10.Detail, "results.stabilityCheck is present") {
			t.Fatalf("V10 %v: %s; failed %v", v10.OK, v10.Detail, failed(rep))
		}
	})
}

// Finding evidence links are rs-1.3.0 only. A pack of an older rule set passes V18 as "not
// applicable" (it has no links to check), and a re-signed older pack whose findings carry a
// category or request rows fails V10 with a specific reason: the links are not part of that rule
// set, so they are never silently accepted unchecked.
func TestFindingLinksUnderOlderRuleSetsAreRejected(t *testing.T) {
	b := sealUnder(t, sealSpec{semantics: "rs-1.1.0", seed: true, after: lostProfile})
	rep := evidence.Verify(b.dir, b.strict())
	if !rep.OK {
		t.Fatalf("does not verify:\n%s", strings.Join(failed(rep), "\n"))
	}
	if v18 := checkOf(rep, "V18"); !v18.OK || !strings.Contains(v18.Detail, "not applicable") {
		t.Errorf("V18 %v: %s", v18.OK, v18.Detail)
	}
	if len(b.out.Result.Findings) == 0 {
		t.Fatal("scenario has no findings")
	}
	for name, mutate := range map[string]func(f *reconcile.Finding){
		"category": func(f *reconcile.Finding) { f.Category = reconcile.Incompleteness },
		"requests": func(f *reconcile.Finding) { f.Requests = []int{1} },
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyDir(t, b.dir)
			m := readManifest(t, dir)
			mutate(&m.Results.Findings[0])
			m.ResultHash, _ = evidence.ResultHash(&m.Results)
			resign(t, dir, b, m)
			rep := evidence.Verify(dir, b.strict())
			v10 := checkOf(rep, "V10")
			if rep.OK || v10.OK || !strings.Contains(v10.Detail, "results.findings carry evidence links (category, requests), which are not part of rs-1.1.0") {
				t.Fatalf("V10 %v: %s; failed %v", v10.OK, v10.Detail, failed(rep))
			}
			if checkOf(rep, "V14").OK {
				t.Error("V14 passed although the sealed results differ from the recomputation")
			}
		})
	}
}
