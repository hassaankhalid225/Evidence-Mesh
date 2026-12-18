package evidence

import (
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"sort"
	"strings"
)

// ConfigFingerprint identifies everything on our side that could change a result
// (PRD FR-EVD-04; FSR Code 97.4.10 "validated to a specific configuration"). Each component is
// hashed separately so two runs can be diffed component by component, and drift can be
// attributed to our own changes rather than the provider's (FR-DRF-06).
type ConfigFingerprint struct {
	SHA256     string            `json:"sha256"`     // SHA-256 of the canonical Components map
	Components map[string]string `json:"components"` // component name → SHA-256 of its canonical JSON
}

// FingerprintComponents lists the component names in a fingerprint, in order. The last five are
// optional and present only when the manifest records them, so packs sealed before they existed
// recompute exactly as before: "scopes" (PRD FR-SEED-04: declared and granted scopes,
// configuration.scopes), "build" and "dependencies" (PRD FR-EVD-04: build digest and
// SDK/client library versions, configuration.build) and "tsa" (PRD FR-EVD-04: TSA identity,
// configuration.tsaIdentity).
//
// "pathB" (ADR-0017, rule set rs-1.5.0) is the recipe of the second path of a dual-path run
// (manifest.pathB.recipe), present only in dual-path runs.
//
// "limitationsRegistry" (rule set rs-1.7.0) is the known-limitations registry version
// (manifest.versions.limitationsRegistry), present only when the manifest records one: a new
// registry can reclassify findings as expected, so it is our change in drift attribution.
var FingerprintComponents = []string{"engine", "ruleSet", "collector", "normalizers", "fixture", "recipe", "api", "tenant", "environment",
	"scopes", "build", "dependencies", "tsa", "pathB", "limitationsRegistry"}

// NotAttributableComponents are fingerprint components that describe the run but cannot change
// what it collects or how its results are computed, so drift attribution (PRD FR-DRF-06: "the
// provider changed" or "we changed") leaves them out. "tsa": the time-stamp authority stamps the
// signatures after the plan and after the results exist; a renewed TSA certificate says nothing
// about the collection. Every other component, the build digest and the dependency modules
// included, is our change when it differs.
var NotAttributableComponents = []string{"tsa"}

// AttributableChanges is DiffFingerprints without NotAttributableComponents: the components of our
// own configuration whose change could explain a different result.
func AttributableChanges(a, b map[string]string) []string {
	var out []string
	for _, c := range DiffFingerprints(a, b) {
		if !slices.Contains(NotAttributableComponents, c) {
			out = append(out, c)
		}
	}
	return out
}

// ComputeFingerprint derives the fingerprint from manifest fields. The verifier recomputes it (V16).
func ComputeFingerprint(m *Manifest) (ConfigFingerprint, error) {
	norm := append([]string(nil), m.Versions.Normalizers...)
	sort.Strings(norm)
	parts := map[string]any{
		"engine":      map[string]string{"engine": m.Versions.Engine, "go": m.Versions.Go},
		"ruleSet":     m.Versions.RuleSet,
		"collector":   m.Versions.Collector,
		"normalizers": norm,
		"fixture":     m.Fixture,
		"recipe":      m.Recipe,
		"api":         nonNil(m.Configuration.APIMeta),
		"tenant":      nonNil(m.Configuration.TenantSettings),
		"environment": nonNil(m.Configuration.Environment),
	}
	if m.Configuration.Scopes != nil {
		parts["scopes"] = m.Configuration.Scopes.fingerprintPart()
	}
	if b := m.Configuration.Build; b != nil {
		parts["build"] = b.buildPart()
		parts["dependencies"] = b.dependenciesPart()
	}
	if t := m.Configuration.TSAIdentity; t != nil {
		parts["tsa"] = t
	}
	if m.PathB != nil {
		parts["pathB"] = m.PathB.Recipe
	}
	if v := m.Versions.LimitationsRegistry; v != "" {
		parts["limitationsRegistry"] = v
	}
	fp := ConfigFingerprint{Components: map[string]string{}}
	for _, name := range FingerprintComponents {
		if _, ok := parts[name]; !ok {
			continue // optional component not recorded
		}
		_, h, err := CanonicalSHA256(parts[name])
		if err != nil {
			return ConfigFingerprint{}, err
		}
		fp.Components[name] = h
	}
	_, h, err := CanonicalSHA256(fp.Components)
	if err != nil {
		return ConfigFingerprint{}, err
	}
	fp.SHA256 = h
	return fp, nil
}

// DiffFingerprints returns the component names whose hashes differ, sorted.
func DiffFingerprints(a, b map[string]string) []string {
	var out []string
	seen := map[string]bool{}
	for k, v := range a {
		seen[k] = true
		if b[k] != v {
			out = append(out, k)
		}
	}
	for k := range b {
		if !seen[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

const v16Title = "Configuration fingerprint"

// checkFingerprint is V16. The fingerprint recomputed from the manifest must equal the recorded
// one. When the manifest records a build (configuration.build), the record must be well formed
// (BuildRecord.Problems). When it records a TSA identity (configuration.tsaIdentity), its name
// must be the manifest's tsa and the rest must be exactly what TSAIdentityFromToken reads from
// plan.tsr; a manifest.tsr signed by a different certificate passes with a warning (the TSA
// changed its signing certificate between the two stamps). Packs without these records are
// checked exactly as before.
func checkFingerprint(rep *Report, fsys fs.FS, man *Manifest) {
	fp, err := ComputeFingerprint(man)
	if err != nil {
		rep.add("V16", v16Title, false, "not recomputed: "+err.Error())
		return
	}
	var probs, notes []string
	detail := fmt.Sprintf("recomputed %s, recorded %s", short(fp.SHA256), short(man.Fingerprint.SHA256))
	if !reflect.DeepEqual(fp, man.Fingerprint) {
		probs = append(probs, "the recorded fingerprint is not the one the manifest gives")
		if d := DiffFingerprints(man.Fingerprint.Components, fp.Components); len(d) > 0 {
			probs[len(probs)-1] += " (components " + strings.Join(d, ", ") + ")"
		}
	}
	if b := man.Configuration.Build; b != nil {
		probs = append(probs, b.Problems()...)
		notes = append(notes, fmt.Sprintf("build %s; %d dependency modules", b.Summary(), len(b.Dependencies)))
	}
	warn := false
	if t := man.Configuration.TSAIdentity; t != nil {
		p, w := checkTSAIdentity(fsys, man, t)
		probs, warn = append(probs, p...), w != ""
		notes = append(notes, "TSA "+t.Summary())
		if w != "" {
			notes = append(notes, w)
		}
	}
	if len(notes) > 0 {
		detail += "; " + strings.Join(notes, "; ")
	}
	switch {
	case len(probs) > 0:
		rep.add("V16", v16Title, false, detail+"; "+strings.Join(probs, "; "))
	case warn:
		rep.warn("V16", v16Title, detail)
	default:
		rep.add("V16", v16Title, true, detail)
	}
}

// checkTSAIdentity compares the recorded TSA identity with the one plan.tsr shows. It returns the
// problems and, when manifest.tsr was signed by another certificate, a warning text.
func checkTSAIdentity(fsys fs.FS, man *Manifest, t *TSAIdentity) ([]string, string) {
	var probs []string
	if t.Name != man.TSA {
		probs = append(probs, fmt.Sprintf("tsaIdentity.name %q is not the manifest's tsa %q", t.Name, man.TSA))
	}
	tok, err := fs.ReadFile(fsys, FilePlanTimestamp)
	if err != nil {
		return append(probs, "tsaIdentity not checked: "+FilePlanTimestamp+" cannot be read"), ""
	}
	got, err := TSAIdentityFromToken(man.TSA, tok)
	if err != nil {
		return append(probs, "tsaIdentity not checked: "+err.Error()), ""
	}
	if got.Name = t.Name; *got != *t {
		probs = append(probs, "tsaIdentity is not the identity plan.tsr shows ("+got.Summary()+")")
	}
	mtok, err := fs.ReadFile(fsys, FileManifestTS)
	if err != nil {
		return probs, "" // V05/V06 report the missing token
	}
	if m, err := TSAIdentityFromToken(man.TSA, mtok); err == nil && m.CertSHA256 != t.CertSHA256 {
		return probs, "manifest.tsr was signed by another TSA certificate (sha256 " + m.CertSHA256 + ")"
	}
	return probs, ""
}
