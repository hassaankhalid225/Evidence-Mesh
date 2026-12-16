package evidence_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

func lostPack(t *testing.T) built {
	t.Helper()
	lost := sim.NamedProfiles()["seed-item-lost"]
	return buildPackAfterSeed(t, sim.DefaultProfile(), &lost, nil, fixedSigner(t))
}

// A run whose seeded ground truth is no longer intact gives a SEED_INCOMPLETE pack that verifies
// strictly: the verifier recomputes the seed check from the recorded read-back.
func TestSeedIncompletePackVerifies(t *testing.T) {
	b := lostPack(t)
	res := b.out.Result
	if res.Verdict != reconcile.SeedIncomplete || res.SeedCheck == nil || len(res.SeedCheck.Missing) == 0 {
		t.Fatalf("verdict %s, seed check %+v", res.Verdict, res.SeedCheck)
	}
	rep := evidence.Verify(b.dir, b.strict())
	if !rep.OK {
		t.Fatalf("SEED_INCOMPLETE pack failed verification:\n%s", strings.Join(failed(rep), "\n"))
	}
	if rep.Recomputed.Verdict != reconcile.SeedIncomplete {
		t.Errorf("recomputed verdict %s", rep.Recomputed.Verdict)
	}
	txt := rep.Text()
	for _, k := range res.SeedCheck.IncompleteKeys() {
		if !strings.Contains(txt, k) {
			t.Errorf("verifier text does not name %s:\n%s", k, txt)
		}
	}
	var plan evidence.Plan
	raw, _ := os.ReadFile(filepath.Join(b.dir, evidence.FilePlan))
	if err := json.Unmarshal(raw, &plan); err != nil || plan.SeedVerification != provider.SeedVerificationReadBack {
		t.Errorf("plan does not pre-register seed verification: %q %v", plan.SeedVerification, err)
	}
	if !strings.HasPrefix(plan.Acceptance[0], "SEED_INCOMPLETE") {
		t.Errorf("acceptance criteria lack the SEED_INCOMPLETE rule: %v", plan.Acceptance)
	}
	// Every read-back capture ships in the pack (V13 already requires it; check it is non-empty).
	var col provider.Collection
	raw, _ = os.ReadFile(filepath.Join(b.dir, evidence.FileCollection))
	if err := json.Unmarshal(raw, &col); err != nil || col.SeedReadBack == nil || len(col.SeedReadBack.Items) == 0 {
		t.Fatalf("collection.json lacks the read-back: %v", err)
	}
}

// A clean run records a complete seed check and still PASSes.
func TestCleanPackHasCompleteSeedCheck(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	sc := b.out.Result.SeedCheck
	if b.out.Result.Verdict != reconcile.Pass || !sc.Complete() || sc.Verified == 0 || sc.Verified != sc.Items {
		t.Fatalf("verdict %s, seed check %+v", b.out.Result.Verdict, sc)
	}
}

// Someone holding the signing key strips the read-back from collection.json (so the lost item
// would show as a collection FAIL) and re-signs a consistent manifest. The plan pre-registered
// seed verification, so the verifier still recomputes SEED_INCOMPLETE and V14 fails.
func TestStrippedReadBackIsCaught(t *testing.T) {
	b := lostPack(t)
	dir := copyDir(t, b.dir)
	var col provider.Collection
	raw, _ := os.ReadFile(filepath.Join(dir, evidence.FileCollection))
	if err := json.Unmarshal(raw, &col); err != nil {
		t.Fatal(err)
	}
	col.SeedReadBack = nil
	colBytes, colHash, err := evidence.CanonicalSHA256(&col)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, evidence.FileCollection), colBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	var m evidence.Manifest
	raw, _ = os.ReadFile(filepath.Join(dir, evidence.FileManifest))
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m.Evidence.CollectionSHA256 = colHash
	m.Results.SeedCheck = nil
	m.Results.Verdict = reconcile.Fail
	m.ResultHash, _ = evidence.ResultHash(&m.Results)
	resign(t, dir, b, &m)
	rep := evidence.Verify(dir, b.strict())
	if rep.OK {
		t.Fatal("a pack with its seed read-back stripped was accepted")
	}
	if !strings.Contains(strings.Join(failed(rep), "\n"), "V14") || rep.Recomputed.Verdict != reconcile.SeedIncomplete {
		t.Errorf("want V14 failure with recomputed SEED_INCOMPLETE, got %v (recomputed %s)", failed(rep), rep.Recomputed.Verdict)
	}
}

// Determinism: the result hash of a SEED_INCOMPLETE run is reproduced from the pack's data.
func TestSeedIncompleteResultHashReproducible(t *testing.T) {
	b := lostPack(t)
	b2 := lostPack(t)
	h1, _ := evidence.ResultHash(b.out.Result)
	h2, _ := evidence.ResultHash(b2.out.Result)
	if h1 != h2 {
		t.Error("two identical SEED_INCOMPLETE runs gave different result hashes")
	}
	c1, _ := canon.Marshal(b.out.Result.SeedCheck)
	c2, _ := canon.Marshal(b2.out.Result.SeedCheck)
	if string(c1) != string(c2) {
		t.Error("seed checks differ")
	}
}
