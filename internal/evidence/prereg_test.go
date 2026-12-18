package evidence_test

import (
	"context"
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
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Plan before seed and plan versioning (ADR-0026, rule set rs-1.8.0, check V23).

func readPreRegistration(t *testing.T, dir string) *evidence.PreRegistration {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, evidence.FilePreRegistration))
	if err != nil {
		t.Fatal(err)
	}
	var p evidence.PreRegistration
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	return &p
}

// A pre-registered run: the pre-registration is signed and time-stamped before the first seed
// request, plan.json is its seed record, the manifest names the plan version, and V23 passes
// with independently supplied trust.
func TestPreRegisteredPackPassesV23(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	rep := evidence.Verify(b.dir, b.strict())
	if !rep.OK {
		t.Fatalf("does not verify: %v", failed(rep))
	}
	v23 := checkOf(rep, "V23")
	if !v23.OK || v23.Warning || !strings.Contains(v23.Detail, "plan 1.0.0 of sim/chat/sim-chat-core/sim-list-all") ||
		!strings.Contains(v23.Detail, "first version") {
		t.Fatalf("V23 %+v", v23)
	}
	plan := readPlan(t, b.dir)
	pre := readPreRegistration(t, b.dir)
	m := b.out.Manifest
	if plan.RuleSet != "rs-1.8.0" || plan.SeedRecord == nil || m.PlanVersion == nil || *m.PlanVersion != pre.PlanVersion ||
		plan.SeedRecord.PlanVersion != pre.PlanVersion || plan.SeedRecord.LogEntries == 0 {
		t.Fatalf("rule set %s seed record %+v manifest plan %+v pre %+v", plan.RuleSet, plan.SeedRecord, m.PlanVersion, pre.PlanVersion)
	}
	if rep.PreRegistration == nil || rep.PreRegistrationTime == nil || rep.PreRegistrationTime.After(rep.PlanTime) {
		t.Fatalf("report pre-registration %+v at %v, plan %v", rep.PreRegistration, rep.PreRegistrationTime, rep.PlanTime)
	}
	// What the pre-registration fixes: the settle window, the seed read-back and the stability
	// re-read are registered before seeding, with the rule set and its catalogue.
	j := pre.Definition.Judgement
	if j.SeedSettle == nil || j.SeedVerification != provider.SeedVerificationReadBack || j.StabilityReRead == "" ||
		j.RuleSet != reconcile.RuleSetVersion || pre.Definition.Subject.SeedSteps == 0 {
		t.Fatalf("definition %+v", pre.Definition)
	}
	if txt := rep.Text(); !strings.Contains(txt, "Test plan 1.0.0 of sim/chat/sim-chat-core/sim-list-all, pre-registered before seeding") {
		t.Errorf("verifier text lacks the plan version:\n%s", txt)
	}
}

// The order fails V23 when the pre-registration was time-stamped after seeding started, even
// though everything else in the pack is consistent and correctly signed: a publisher that seeds
// first and pre-registers afterwards is caught.
func TestPlanAfterSeedFailsV23(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	set, err := fixture.LoadFile(filepath.Join(filepath.Dir(file), "..", "..", "fixtures", "sim", "sim-chat-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	srv := sim.NewServer("tenant-ev", sim.DefaultProfile(), t0)
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	prov := &sim.Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: "tenant-ev", MaxRetries: 3}
	store := capture.NewMemory()
	now := clock() // one second later at every call
	tsa, err := evidence.NewLocalTSA(now)
	if err != nil {
		t.Fatal(err)
	}
	signer := fixedSigner(t)
	dir := t.TempDir()
	ctx := context.Background()
	recipe := provider.Recipe{Name: "sim-list-all", Provider: "sim", EvidenceType: "sim-chat-core", Method: "list",
		PageSize: 10, IncludeDeleted: true, IncludeHistory: true, DownloadContent: true}

	// Seed first, recording the times honestly ...
	first := model.FormatTime(now())
	exp, gt, err := campaign.Seed(ctx, prov, set, store, now)
	if err != nil {
		t.Fatal(err)
	}
	ended := model.FormatTime(now())
	// ... then pre-register what the seeding is now known to give.
	pre, err := evidence.BuildPreRegistration(evidence.PreRegistrationInput{
		ProviderName: prov.Name(), Catalogue: prov.Catalogue(), Expanded: exp, Recipe: recipe,
		SeedVerification: provider.SeedVerificationReadBack, SeedSettle: prov.SeedSettleWindow(), StabilityReRead: provider.StabilityReReadByID,
		EngineVersion: "dev", Now: now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	w := &evidence.Writer{Dir: dir, Signer: signer, TSA: tsa, TSARootPEM: tsa.RootPEM}
	h, _, err := w.PreRegister(ctx, pre)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := evidence.BuildSeededPlan(pre, h, gt, nil, evidence.SeedRecord{FirstRequestAt: first, EndedAt: ended}, now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.CommitPlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	cfg := campaign.Config{Provider: prov, GroundTruth: gt, Store: store, Signer: signer, TSA: tsa, TSARootPEM: tsa.RootPEM,
		PackDir: dir, Now: now, Recipe: recipe}
	p, err := campaign.ResumePlan(cfg)
	if err != nil {
		t.Fatal(err)
	}
	col, err := p.Collect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Finish(ctx, col); err != nil {
		t.Fatal(err)
	}
	rep := evidence.Verify(dir, built{signer: signer, tsa: tsa}.strict())
	v23 := checkOf(rep, "V23")
	if rep.OK || v23.OK || !strings.Contains(v23.Detail, "PLAN AFTER SEED") {
		t.Fatalf("V23 %+v", v23)
	}
	// Only V23 fails: signatures, results and every other check hold.
	if f := failed(rep); len(f) != 1 || !strings.HasPrefix(f[0], "V23") {
		t.Errorf("failed checks %v", f)
	}
}

// Tampering with the pre-registration, or removing it, fails V23 (and the readable copy is bound
// to its signature).
func TestPreRegistrationTamperFailsV23(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	cases := map[string]func(dir string){
		"pre-registration removed": func(dir string) {
			for _, f := range []string{evidence.FilePreRegistration, evidence.FilePreRegistrationEnvelope, evidence.FilePreRegistrationTimestamp} {
				_ = os.Remove(filepath.Join(dir, f))
			}
		},
		"readable copy edited": func(dir string) {
			p := filepath.Join(dir, evidence.FilePreRegistration)
			raw, _ := os.ReadFile(p)
			_ = os.WriteFile(p, []byte(strings.Replace(string(raw), `"1.0.0"`, `"2.0.0"`, 1)), 0o600)
		},
		"time-stamp swapped for the seed record's": func(dir string) {
			raw, _ := os.ReadFile(filepath.Join(dir, evidence.FilePlanTimestamp))
			_ = os.WriteFile(filepath.Join(dir, evidence.FilePreRegistrationTimestamp), raw, 0o600)
		},
	}
	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			dir := copyDir(t, b.dir)
			tamper(dir)
			rep := evidence.Verify(dir, b.strict())
			if v23 := checkOf(rep, "V23"); rep.OK || v23.OK {
				t.Fatalf("V23 %+v", v23)
			}
		})
	}
}

// A second plan version: the pre-registration supersedes the previous plan's definition and
// verifies on its own (V23 recomputes the hashes, checks the stream and the version's form).
func TestSupersedingPlanVersionVerifies(t *testing.T) {
	first := buildPack(t, sim.DefaultProfile(), nil)
	prev := readPreRegistration(t, first.dir).PlanVersion
	// Same definition: same version, nothing superseded.
	same := buildPackAfterSeed(t, sim.DefaultProfile(), nil, nil, fixedSigner(t), withPreviousPlan(prev))
	if pv := readPreRegistration(t, same.dir).PlanVersion; pv != prev {
		t.Fatalf("unchanged plan got version %+v, want %+v", pv, prev)
	}
	// A pre-registered baseline schema is a run input, not part of the definition.
	based := buildPackAfterSeed(t, sim.DefaultProfile(), nil, []string{"$.items:array"}, fixedSigner(t), withPreviousPlan(prev))
	if pv := readPreRegistration(t, based.dir).PlanVersion; pv != prev {
		t.Fatalf("a baseline changed the plan version: %+v", pv)
	}
	// A second path changes the subject: the next MAJOR, superseding the first definition.
	dual := buildPackAfterSeed(t, sim.DefaultProfile(), nil, nil, fixedSigner(t), withPathB(exportRecipe), withPreviousPlan(prev))
	pv := readPreRegistration(t, dual.dir).PlanVersion
	if pv.Version != "2.0.0" || pv.Supersedes != prev.DefinitionSHA256 || pv.SubjectSHA256 == prev.SubjectSHA256 {
		t.Fatalf("dual-path plan version %+v after %+v", pv, prev)
	}
	rep := evidence.Verify(dual.dir, dual.strict())
	if v23 := checkOf(rep, "V23"); !rep.OK || !v23.OK || !strings.Contains(v23.Detail, "supersedes definition "+prev.DefinitionSHA256[:16]) {
		t.Fatalf("V23 %+v; failed %v", v23, failed(rep))
	}
	if err := evidence.CheckPlanSuccession(&prev, &pv); err != nil {
		t.Errorf("succession: %v", err)
	}
}

// Packs sealed in the old order (seed, then plan) are sealed under the rule set before
// plan-before-seed, verify without V23, and fail V10 if a pre-registration is slipped in.
func TestLegacyOrderUnaffected(t *testing.T) {
	b := buildPackAfterSeed(t, sim.DefaultProfile(), nil, nil, fixedSigner(t), withLegacyOrder())
	rep := evidence.Verify(b.dir, b.strict())
	if !rep.OK {
		t.Fatalf("does not verify: %v", failed(rep))
	}
	legacy := reconcile.SealingRuleSet(false)
	if plan := readPlan(t, b.dir); plan.RuleSet != legacy.ID || plan.SeedRecord != nil || b.out.Manifest.PlanVersion != nil {
		t.Fatalf("legacy plan rule set %s seed record %+v", plan.RuleSet, plan.SeedRecord)
	}
	for _, c := range rep.Checks {
		if c.ID == "V23" {
			t.Fatalf("a pack under %s has V23: %+v", legacy.ID, c)
		}
	}
	pre := buildPack(t, sim.DefaultProfile(), nil)
	dir := copyDir(t, b.dir)
	for _, f := range []string{evidence.FilePreRegistration, evidence.FilePreRegistrationEnvelope, evidence.FilePreRegistrationTimestamp} {
		raw, err := os.ReadFile(filepath.Join(pre.dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rep = evidence.Verify(dir, b.strict())
	if v10 := checkOf(rep, "V10"); rep.OK || v10.OK || !strings.Contains(v10.Detail, "pre-registered before seeding is not part of "+legacy.ID) {
		t.Fatalf("V10 %+v", v10)
	}
}

// The expected-ground-truth commitment is the same before seeding (from the expanded fixture) and
// after (from the seeded ground truth), and changes when an expectation does.
func TestExpectedGroundTruthCommitment(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	pre := readPreRegistration(t, b.dir)
	raw, err := os.ReadFile(filepath.Join(b.dir, evidence.FileGroundTruth))
	if err != nil {
		t.Fatal(err)
	}
	var gt provider.GroundTruth
	if err := json.Unmarshal(raw, &gt); err != nil {
		t.Fatal(err)
	}
	h, err := evidence.ExpectedGroundTruthSHA256(gt.Items, gt.Cat)
	if err != nil || h != pre.Definition.Subject.ExpectedGroundTruthSHA256 {
		t.Fatalf("seeded ground truth commits to %s, pre-registered %s (%v)", h, pre.Definition.Subject.ExpectedGroundTruthSHA256, err)
	}
	// A provider ID, a raw reference or a captured value does not change it; an expected value does.
	items := append([]model.Item(nil), gt.Items...)
	items[0].ProviderID, items[0].RawRef = "other-id", strings.Repeat("a", 64)
	if h2, _ := evidence.ExpectedGroundTruthSHA256(items, gt.Cat); h2 != h {
		t.Error("a provider ID or raw reference changed the expectation commitment")
	}
	for k := range items[0].Fields {
		fields := map[string]string{}
		for kk, v := range items[0].Fields {
			fields[kk] = v
		}
		fields[k] += "x"
		items[0].Fields = fields
		mode := ""
		for _, f := range gt.Cat[items[0].Kind].Fields {
			if f.Name == k {
				mode = string(f.Mode)
			}
		}
		h3, _ := evidence.ExpectedGroundTruthSHA256(items, gt.Cat)
		if (mode != "" && mode != string(model.Captured)) != (h3 != h) {
			t.Errorf("field %s (mode %q): commitment changed %v", k, mode, h3 != h)
		}
		items[0].Fields = gt.Items[0].Fields
	}
}

// NextPlanVersion and CheckPlanSuccession: the same definition keeps its version; a changed
// subject is the next MAJOR, a changed judgement the next MINOR; a broken or tampered chain is
// refused.
func TestPlanVersionSuccession(t *testing.T) {
	def := evidence.PlanDefinition{
		Subject:   evidence.PlanSubject{Provider: "sim", EvidenceType: "chat", Fixture: evidence.FixtureRef{Name: "f"}, Recipe: provider.Recipe{Name: "r"}},
		Judgement: evidence.PlanJudgement{RuleSet: "rs-1.8.0"},
	}
	v1, err := evidence.NextPlanVersion(nil, def)
	if err != nil || v1.Version != "1.0.0" || v1.Supersedes != "" || v1.Stream != "sim/chat/f/r" {
		t.Fatalf("first %+v %v", v1, err)
	}
	if again, _ := evidence.NextPlanVersion(&v1, def); again != v1 {
		t.Errorf("unchanged definition: %+v", again)
	}
	judged := def
	judged.Judgement.Limitations = []reconcile.Limitation{{ID: "x"}}
	v11, _ := evidence.NextPlanVersion(&v1, judged)
	if v11.Version != "1.1.0" || v11.Supersedes != v1.DefinitionSHA256 || v11.SubjectSHA256 != v1.SubjectSHA256 {
		t.Errorf("judgement change: %+v", v11)
	}
	subject := judged
	subject.Subject.Fixture.Version = "2.0.0"
	v2, _ := evidence.NextPlanVersion(&v11, subject)
	if v2.Version != "2.0.0" || v2.Supersedes != v11.DefinitionSHA256 {
		t.Errorf("subject change: %+v", v2)
	}
	for _, ok := range []struct{ prev, next evidence.PlanVersion }{{v1, v1}, {v1, v11}, {v11, v2}} {
		if err := evidence.CheckPlanSuccession(&ok.prev, &ok.next); err != nil {
			t.Errorf("%s -> %s: %v", ok.prev.Version, ok.next.Version, err)
		}
	}
	tampered := func(f func(*evidence.PlanVersion)) evidence.PlanVersion { v := v11; f(&v); return v }
	for name, bad := range map[string]struct{ prev, next evidence.PlanVersion }{
		"supersedes another definition": {v1, tampered(func(v *evidence.PlanVersion) { v.Supersedes = v2.DefinitionSHA256 })},
		"supersedes dropped":            {v1, tampered(func(v *evidence.PlanVersion) { v.Supersedes = "" })},
		"version skipped":               {v1, tampered(func(v *evidence.PlanVersion) { v.Version = "1.2.0" })},
		"judgement change as MAJOR":     {v1, tampered(func(v *evidence.PlanVersion) { v.Version = "2.0.0" })},
		"same definition relabelled":    {v11, tampered(func(v *evidence.PlanVersion) { v.Version = "1.2.0" })},
		"other stream":                  {v1, tampered(func(v *evidence.PlanVersion) { v.Stream = "sim/chat/g/r" })},
		"malformed version":             {v1, tampered(func(v *evidence.PlanVersion) { v.Version = "1.1" })},
	} {
		if err := evidence.CheckPlanSuccession(&bad.prev, &bad.next); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The committed rs-1.8.0 packs (sealed by a make build binary, EVIDENCE_PACK_SPEC.md §10) pass V22
// and V23, and the plan-change pack's plan 1.1.0 (a requirement profile added: a judgement change,
// so the next MINOR) supersedes the definition of the main pack's plan 1.0.0. The simulated drift
// of the main pack (seed-item-lost) is provider behaviour, not part of the definition.
func TestCommittedPlanBeforeSeedPacks(t *testing.T) {
	var reps []*evidence.Report
	for _, sub := range [][]string{nil, {"plan-change"}} {
		dir, opts := committedPack(t, "rs-1.8.0", sub...)
		rep := evidence.Verify(dir, opts)
		if !rep.OK {
			t.Fatalf("committed pack %v does not verify:\n%s", sub, strings.Join(failed(rep), "\n"))
		}
		if v := checkOf(rep, "V23"); !v.OK || !strings.Contains(v.Detail, "pre-registered") {
			t.Fatalf("V23: %+v", v)
		}
		if v := checkOf(rep, "V22"); !v.OK || strings.Contains(v.Detail, "not applicable") {
			t.Fatalf("V22: %+v", v)
		}
		reps = append(reps, rep)
	}
	first, next := reps[0].PreRegistration.PlanVersion, reps[1].PreRegistration.PlanVersion
	if first.Version != "1.0.0" || first.Supersedes != "" || next.Version != "1.1.0" ||
		next.Supersedes != first.DefinitionSHA256 || next.SubjectSHA256 != first.SubjectSHA256 || next.Stream != first.Stream {
		t.Fatalf("plan versions: %+v then %+v", first, next)
	}
	if err := evidence.CheckPlanSuccession(&first, &next); err != nil {
		t.Fatal(err)
	}
	if reps[1].Manifest.PlanVersion == nil || *reps[1].Manifest.PlanVersion != next {
		t.Fatalf("manifest.planVersion %+v", reps[1].Manifest.PlanVersion)
	}
	// The second run was the stream's first compared under the new plan, and its sealed drift
	// record says so (V22; a period pack checks it against the ledger, P13).
	if d := reps[1].Manifest.Drift; d == nil || d.PlanChanged == nil || d.PlanChanged.From != "1.0.0" || d.PlanChanged.To != "1.1.0" {
		t.Fatalf("manifest.drift %+v", d)
	}
}
