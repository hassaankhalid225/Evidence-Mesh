package evidence_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// FR-SEED-04: a baseline run records the declared and granted scopes in the manifest and the
// fingerprint, with no warning; V19 passes without a caveat.
func TestScopesRecordedWithoutExcess(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	sc := b.out.Manifest.Configuration.Scopes
	if sc == nil || sc.Manifest.Version != sim.ScopeManifestVersion || len(sc.Granted) != 3 || len(sc.Warnings) != 0 {
		t.Fatalf("scope record %+v", sc)
	}
	if _, ok := b.out.Manifest.Fingerprint.Components["scopes"]; !ok {
		t.Fatal("no scopes fingerprint component")
	}
	rep := evidence.Verify(b.dir, b.strict())
	if c := checkOf(rep, "V19"); !rep.OK || !c.OK || c.Warning {
		t.Fatalf("V19 %+v; failed %v", c, failed(rep))
	}
}

// FR-SEED-04: granted ⊋ declared → the run records SCOPE_EXCESS listing the extras (sorted) and
// the pack shows it (V19 warns, the report text names it). Findings, verdict and result hash do
// not change: it is a configuration warning.
func TestScopeExcessRecordedAndShown(t *testing.T) {
	base := buildPack(t, sim.DefaultProfile(), nil)
	b := buildPack(t, sim.NamedProfiles()["scope-excess"], nil)
	sc := b.out.Manifest.Configuration.Scopes
	want := []provider.ScopeWarning{{Code: provider.ScopeExcess, Role: provider.RoleCollect,
		Scopes: []string{sim.ScopeContainersWrite, sim.ScopeItemsWrite}}}
	if sc == nil || !reflect.DeepEqual(sc.Warnings, want) {
		t.Fatalf("warnings %+v, want %+v", sc, want)
	}
	rep := evidence.Verify(b.dir, b.strict())
	c := checkOf(rep, "V19")
	if !rep.OK || !c.OK || !c.Warning || !strings.Contains(c.Detail, "SCOPE_EXCESS collect: sim.containers.write, sim.items.write") {
		t.Fatalf("V19 %+v; failed %v", c, failed(rep))
	}
	if !strings.Contains(rep.Text(), "Scope check: SCOPE_EXCESS collect") {
		t.Errorf("report text does not show the warning:\n%s", rep.Text())
	}
	if b.out.Manifest.ResultHash != base.out.Manifest.ResultHash || b.out.Result.Verdict != base.out.Result.Verdict {
		t.Errorf("SCOPE_EXCESS changed the result: %s/%s vs %s/%s", b.out.Result.Verdict, b.out.Manifest.ResultHash,
			base.out.Result.Verdict, base.out.Manifest.ResultHash)
	}
	// Each pack has its own development TSA, so "tsa" differs too; it is not attributable.
	bc, ec := base.out.Manifest.Fingerprint.Components, b.out.Manifest.Fingerprint.Components
	if d := evidence.AttributableChanges(bc, ec); !reflect.DeepEqual(d, []string{"scopes"}) {
		t.Errorf("fingerprint components changed: %v, want [scopes]", d)
	}
}

// A role granted fewer scopes than declared: no SCOPE_EXCESS (the PRD defines only excess); the
// granted list shows what was held.
func TestScopeMissingGivesNoExcess(t *testing.T) {
	p := sim.DefaultProfile()
	p.WithheldScopes = map[string][]string{"seed": {sim.ScopeContainersWrite}}
	b := buildPack(t, p, nil)
	sc := b.out.Manifest.Configuration.Scopes
	if sc == nil || len(sc.Warnings) != 0 || !reflect.DeepEqual(sc.Granted[0].Scopes, []string{sim.ScopeItemsWrite}) {
		t.Fatalf("scope record %+v", sc)
	}
}

// Same configuration → same scope record and fingerprint component.
func TestScopeRecordDeterministic(t *testing.T) {
	a := buildPack(t, sim.NamedProfiles()["scope-excess"], nil)
	b := buildPack(t, sim.NamedProfiles()["scope-excess"], nil)
	if !reflect.DeepEqual(a.out.Manifest.Configuration.Scopes, b.out.Manifest.Configuration.Scopes) ||
		a.out.Manifest.Fingerprint.Components["scopes"] != b.out.Manifest.Fingerprint.Components["scopes"] {
		t.Fatal("scope record not deterministic")
	}
}

// Tampering with the recorded scopes is detected: editing manifest.json alone breaks the
// signature binding (V15); re-signing it breaks the fingerprint (V16) and, when the warnings no
// longer follow from the manifest and the granted scopes, V19.
func TestTamperedScopesDetected(t *testing.T) {
	b := buildPack(t, sim.NamedProfiles()["scope-excess"], nil)
	load := func(dir string) evidence.Manifest {
		raw, err := os.ReadFile(filepath.Join(dir, evidence.FileManifest))
		if err != nil {
			t.Fatal(err)
		}
		var m evidence.Manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	ids := func(r *evidence.Report) map[string]bool {
		out := map[string]bool{}
		for _, f := range failed(r) {
			out[f[:3]] = true
		}
		return out
	}

	t.Run("unsigned edit", func(t *testing.T) {
		dir := copyDir(t, b.dir)
		m := load(dir)
		m.Configuration.Scopes.Warnings = []provider.ScopeWarning{}
		raw, _, err := evidence.CanonicalSHA256(&m)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, evidence.FileManifest), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if rep := evidence.Verify(dir, b.strict()); rep.OK || !ids(rep)["V15"] {
			t.Fatalf("failed %v, want V15", failed(rep))
		}
	})
	t.Run("warning removed and re-signed", func(t *testing.T) {
		dir := copyDir(t, b.dir)
		m := load(dir)
		m.Configuration.Scopes.Warnings = []provider.ScopeWarning{}
		resign(t, dir, b, &m)
		if rep := evidence.Verify(dir, b.strict()); rep.OK || !ids(rep)["V19"] {
			t.Fatalf("failed %v, want V19", failed(rep))
		}
	})
	t.Run("granted scope hidden and re-signed", func(t *testing.T) {
		dir := copyDir(t, b.dir)
		m := load(dir)
		m.Configuration.Scopes.Granted[1].Scopes = []string{sim.ScopeItemsRead}
		m.Configuration.Scopes.Warnings = []provider.ScopeWarning{}
		resign(t, dir, b, &m)
		if rep := evidence.Verify(dir, b.strict()); rep.OK || !ids(rep)["V16"] {
			t.Fatalf("failed %v, want V16", failed(rep))
		}
	})
	t.Run("declared scope widened and re-signed", func(t *testing.T) {
		dir := copyDir(t, b.dir)
		m := load(dir)
		r := &m.Configuration.Scopes.Manifest.Roles[1]
		r.Scopes = append(r.Scopes, provider.DeclaredScope{Name: "zz.extra", Why: "w", Doc: "d"})
		resign(t, dir, b, &m)
		if rep := evidence.Verify(dir, b.strict()); rep.OK || !ids(rep)["V16"] {
			t.Fatalf("failed %v, want V16", failed(rep))
		}
	})
}
