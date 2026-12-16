package evidence_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

func profilePack(t *testing.T, name string) built {
	t.Helper()
	p := sim.NamedProfiles()[name]
	return buildPackAfterSeed(t, sim.DefaultProfile(), &p, nil, fixedSigner(t))
}

func readJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatal(err)
	}
}

// writeCollection writes col canonically into dir and points the manifest at it.
func writeCollection(t *testing.T, dir string, col *provider.Collection, m *evidence.Manifest) {
	t.Helper()
	colBytes, colHash, err := evidence.CanonicalSHA256(col)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, evidence.FileCollection), colBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	m.Evidence.CollectionSHA256 = colHash
}

// resignPlan re-signs and re-time-stamps a changed plan and points the manifest at it.
func resignPlan(t *testing.T, dir string, b built, plan *evidence.Plan, m *evidence.Manifest) {
	t.Helper()
	payload, hash, err := evidence.CanonicalSHA256(plan)
	if err != nil {
		t.Fatal(err)
	}
	env, err := evidence.SignEnvelope(evidence.PayloadTypePlan, payload, b.signer)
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
	for name, data := range map[string][]byte{evidence.FilePlan: payload, evidence.FilePlanEnvelope: envJSON, evidence.FilePlanTimestamp: tok} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m.PlanPayloadSHA256 = hash
}

func wantV14Caught(t *testing.T, rep *evidence.Report, what string) {
	t.Helper()
	if rep.OK {
		t.Fatalf("%s was accepted", what)
	}
	if !strings.Contains(strings.Join(failed(rep), "\n"), "V14") || rep.Recomputed.Verdict != reconcile.SeedIncomplete {
		t.Errorf("%s: want V14 failure with recomputed SEED_INCOMPLETE, got %v (recomputed %s)", what, failed(rep), rep.Recomputed.Verdict)
	}
}

// The plan pre-registers the simulator's settle window and the stability re-read; the
// read-back records the window it followed; a provider regression that loses items from the
// listing keeps its FAIL because the stability re-read finds every missed item still present.
func TestProviderDriftPassesStabilityReRead(t *testing.T) {
	b := profilePack(t, "page-off-by-one")
	res := b.out.Result
	st := res.StabilityCheck
	if res.Verdict != reconcile.Fail || st == nil || !st.Complete() || st.Items == 0 || st.Items != len(reconcile.StabilityKeys(res.Findings)) {
		t.Fatalf("verdict %s, stability %+v", res.Verdict, st)
	}
	var plan evidence.Plan
	readJSONFile(t, filepath.Join(b.dir, evidence.FilePlan), &plan)
	if plan.SeedSettle == nil || *plan.SeedSettle != sim.SeedSettle || plan.StabilityReRead != provider.StabilityReReadByID {
		t.Errorf("plan settle %+v, stability %q", plan.SeedSettle, plan.StabilityReRead)
	}
	var col provider.Collection
	readJSONFile(t, filepath.Join(b.dir, evidence.FileCollection), &col)
	if col.SeedReadBack.Settle == nil || col.SeedReadBack.Settle.Window != sim.SeedSettle || col.SeedReadBack.Settle.Rounds != 1 {
		t.Errorf("settle record %+v", col.SeedReadBack.Settle)
	}
	if col.StabilityReadBack == nil || len(col.StabilityReadBack.Items) != st.Items {
		t.Errorf("stability re-read %+v", col.StabilityReadBack)
	}
	rep := evidence.Verify(b.dir, b.strict())
	if !rep.OK {
		t.Fatalf("verify failed:\n%s", strings.Join(failed(rep), "\n"))
	}
	if !strings.Contains(rep.Text(), "Stability re-read: all") {
		t.Errorf("verifier text lacks the stability re-read:\n%s", rep.Text())
	}
}

// Seeded items lost from the tenant during collection (after the seed read-back): the stability
// re-read labels them tenant-instability-suspected, the run is SEED_INCOMPLETE (never FAIL) and
// the pack verifies.
func TestTenantInstabilityPackVerifies(t *testing.T) {
	b := profilePack(t, "seed-item-lost-during-collection")
	res := b.out.Result
	st := res.StabilityCheck
	if res.Verdict != reconcile.SeedIncomplete || !res.SeedCheck.Complete() || st == nil || st.Complete() ||
		st.Label != reconcile.TenantInstabilitySuspected {
		t.Fatalf("verdict %s, seed %+v, stability %+v", res.Verdict, res.SeedCheck, st)
	}
	rep := evidence.Verify(b.dir, b.strict())
	if !rep.OK {
		t.Fatalf("verify failed:\n%s", strings.Join(failed(rep), "\n"))
	}
	txt := rep.Text()
	if !strings.Contains(txt, reconcile.TenantInstabilitySuspected) {
		t.Errorf("verifier text lacks the label:\n%s", txt)
	}
	for _, k := range st.IncompleteKeys() {
		if !strings.Contains(txt, k) {
			t.Errorf("verifier text does not name %s", k)
		}
	}
}

// Tamper: someone holding the signing key removes the stability re-read from collection.json
// to turn the tenant-instability run into a FAIL. The plan pre-registered the re-read, so the
// verifier recomputes SEED_INCOMPLETE and V14 fails. The same for a provider-drift FAIL pack
// whose re-read is removed: without it the missed items are not proven stable.
func TestStrippedStabilityReReadIsCaught(t *testing.T) {
	for _, name := range []string{"seed-item-lost-during-collection", "page-off-by-one"} {
		t.Run(name, func(t *testing.T) {
			b := profilePack(t, name)
			dir := copyDir(t, b.dir)
			var col provider.Collection
			readJSONFile(t, filepath.Join(dir, evidence.FileCollection), &col)
			col.StabilityReadBack = nil
			var m evidence.Manifest
			readJSONFile(t, filepath.Join(dir, evidence.FileManifest), &m)
			writeCollection(t, dir, &col, &m)
			m.Results.StabilityCheck = nil
			m.Results.Verdict = reconcile.Fail
			m.ResultHash, _ = evidence.ResultHash(&m.Results)
			resign(t, dir, b, &m)
			wantV14Caught(t, evidence.Verify(dir, b.strict()), "a pack with its stability re-read stripped")
		})
	}
}

// Tamper: removing the settle record from the read-back (so the read-back no longer shows which
// window it followed) and re-signing leaves every seeded item unproven: V14 fails.
func TestStrippedSettleRecordIsCaught(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	dir := copyDir(t, b.dir)
	var col provider.Collection
	readJSONFile(t, filepath.Join(dir, evidence.FileCollection), &col)
	if col.SeedReadBack.Settle == nil {
		t.Fatal("precondition: no settle record")
	}
	col.SeedReadBack.Settle = nil
	var m evidence.Manifest
	readJSONFile(t, filepath.Join(dir, evidence.FileManifest), &m)
	writeCollection(t, dir, &col, &m)
	resign(t, dir, b, &m)
	wantV14Caught(t, evidence.Verify(dir, b.strict()), "a pack with its settle record stripped")
}

// Tamper: the settle window is fixed in the signed plan. Removing it from plan.json breaks the
// plan signature; removing it and re-signing plan and manifest still fails V14, because the
// read-back records a window the plan no longer pre-registers. Lengthening it fails V14 too.
func TestPlanSettleChangeIsCaught(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)

	dir := copyDir(t, b.dir)
	var plan evidence.Plan
	readJSONFile(t, filepath.Join(dir, evidence.FilePlan), &plan)
	plan.SeedSettle = nil
	raw, _ := json.Marshal(plan)
	if err := os.WriteFile(filepath.Join(dir, evidence.FilePlan), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if rep := evidence.Verify(dir, b.strict()); rep.OK {
		t.Fatal("plan.json edited without re-signing was accepted")
	}

	for _, tc := range []struct {
		name string
		edit func(p *evidence.Plan)
	}{
		{"removed", func(p *evidence.Plan) { p.SeedSettle = nil }},
		{"lengthened", func(p *evidence.Plan) { p.SeedSettle.WindowMillis *= 10 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyDir(t, b.dir)
			var plan evidence.Plan
			readJSONFile(t, filepath.Join(dir, evidence.FilePlan), &plan)
			tc.edit(&plan)
			var m evidence.Manifest
			readJSONFile(t, filepath.Join(dir, evidence.FileManifest), &m)
			resignPlan(t, dir, b, &plan, &m)
			resign(t, dir, b, &m)
			wantV14Caught(t, evidence.Verify(dir, b.strict()), "a plan with its settle window "+tc.name)
		})
	}
}
