package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// checkComponents checks that cs is the whole fingerprint of the manifest summary: the components
// hash to its configurationFingerprint, and every detail hashes to its component's hash.
func checkComponents(t *testing.T, m *ManifestSummary) map[string]FingerprintComponent {
	t.Helper()
	byName := map[string]FingerprintComponent{}
	hashes := map[string]string{}
	for _, c := range m.FingerprintComponents {
		if _, dup := byName[c.Name]; dup {
			t.Fatalf("component %s listed twice", c.Name)
		}
		byName[c.Name], hashes[c.Name] = c, c.SHA256
		if !c.Described {
			if string(c.Detail) != "null" {
				t.Errorf("%s: detail %s but not described", c.Name, c.Detail)
			}
			continue
		}
		var v any
		if err := json.Unmarshal(c.Detail, &v); err != nil {
			t.Fatalf("%s detail: %v", c.Name, err)
		}
		if _, h, err := evidence.CanonicalSHA256(v); err != nil || h != c.SHA256 {
			t.Errorf("%s: detail hashes to %s, component hash %s (%v)", c.Name, h, c.SHA256, err)
		}
	}
	if _, h, err := evidence.CanonicalSHA256(hashes); err != nil || h != m.FingerprintSHA256 {
		t.Fatalf("components hash to %s, fingerprint %s (%v)", h, m.FingerprintSHA256, err)
	}
	return byName
}

// FR-EVD-04: the run detail lists every fingerprint component with its hash and the readable
// value it hashes, so the web app can compare any two runs.
func TestRunDetailFingerprintComponents(t *testing.T) {
	ts := newTestStore(t)
	ts.env.Set = bundletest.LoadSet(t, "sim-chat-core")
	ts.env.Run(t, bundletest.T0.Add(5*time.Hour), sim.NamedProfiles()["scope-excess"])
	scoped := ts.env.Runs[len(ts.env.Runs)-1]
	s := newServer(t, ts.root, Options{})

	chat := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[0])).Manifest
	mail := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.mail)).Manifest
	sc := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+scoped)).Manifest
	if chat == nil || mail == nil || sc == nil {
		t.Fatal("manifest missing")
	}
	for _, m := range []*ManifestSummary{chat, mail, sc} {
		cs := checkComponents(t, m)
		// Canonical order, and every component of this engine has a readable detail.
		i := 0
		for _, name := range evidence.FingerprintComponents {
			c, ok := cs[name]
			if !ok {
				continue
			}
			if m.FingerprintComponents[i].Name != name {
				t.Errorf("component %d is %s, want %s", i, m.FingerprintComponents[i].Name, name)
			}
			i++
			if !c.Described {
				t.Errorf("%s: no detail", name)
			}
		}
		if i != len(m.FingerprintComponents) {
			t.Errorf("%d components not in the canonical list", len(m.FingerprintComponents)-i)
		}
		if got := string(cs["ruleSet"].Detail); got != `"`+reconcile.RuleSetVersion+`"` {
			t.Errorf("ruleSet detail %s", got)
		}
	}
	if _, ok := checkComponents(t, sc)["scopes"]; !ok {
		t.Error("the scope-excess run has no scopes component")
	}
	// Two streams with different fixtures and recipes differ in exactly those components (and
	// any other the engine records differently), never in the engine or rule set.
	diff := evidence.DiffFingerprints(hashesOf(chat), hashesOf(mail))
	if !contains(diff, "fixture") || !contains(diff, "recipe") || contains(diff, "engine") || contains(diff, "ruleSet") {
		t.Errorf("chat vs mail changed %v", diff)
	}
}

func hashesOf(m *ManifestSummary) map[string]string {
	out := map[string]string{}
	for _, c := range m.FingerprintComponents {
		out[c.Name] = c.SHA256
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// A component this server does not know is listed by name and hash after the known ones, and a
// detail that would not hash to the recorded value is never shown.
func TestFingerprintComponentsUnknownAndMismatched(t *testing.T) {
	m := &evidence.Manifest{Versions: evidence.Versions{Engine: "e1", RuleSet: "rs-x", Collector: "c1", Go: "go1"},
		Recipe: provider.Recipe{Name: "r"}}
	fp, err := evidence.ComputeFingerprint(m)
	if err != nil {
		t.Fatal(err)
	}
	fp.Components["zzBuildDigest"] = "aa" + fp.Components["engine"][2:]
	fp.Components["aaSdkVersions"] = "bb" + fp.Components["engine"][2:]
	fp.Components["collector"] = "00" + fp.Components["collector"][2:] // recorded differently
	m.Fingerprint = fp
	cs := fingerprintComponents(m)
	var names []string
	for _, c := range cs {
		names = append(names, c.Name)
	}
	want := []string{"engine", "ruleSet", "collector", "normalizers", "fixture", "recipe", "api", "tenant", "environment", "aaSdkVersions", "zzBuildDigest"}
	if len(names) != len(want) {
		t.Fatalf("names %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("names %v, want %v", names, want)
		}
	}
	for _, c := range cs {
		wantHidden := c.Name == "collector" || c.Name == "aaSdkVersions" || c.Name == "zzBuildDigest"
		if c.Described == wantHidden || (wantHidden && string(c.Detail) != "null") {
			t.Errorf("%s described %v detail %s", c.Name, c.Described, c.Detail)
		}
		if c.SHA256 != fp.Components[c.Name] {
			t.Errorf("%s hash %s, recorded %s", c.Name, c.SHA256, fp.Components[c.Name])
		}
	}
	if got := string(cs[1].Detail); got != `"rs-x"` {
		t.Errorf("ruleSet detail %s", got)
	}
	// No normalizers recorded: the value hashed is null, and it is shown as such.
	if c := cs[3]; !c.Described || string(c.Detail) != "null" {
		t.Errorf("normalizers %+v", c)
	}
}
