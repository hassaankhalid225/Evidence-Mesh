package evidence

import (
	"sort"
)

// ConfigFingerprint identifies everything on our side that could change a result
// (PRD FR-EVD-04; FSR Code 97.4.10 "validated to a specific configuration"). Each component is
// hashed separately so two runs can be diffed component by component, and drift can be
// attributed to our own changes rather than the provider's (FR-DRF-06).
type ConfigFingerprint struct {
	SHA256     string            `json:"sha256"`     // SHA-256 of the canonical Components map
	Components map[string]string `json:"components"` // component name → SHA-256 of its canonical JSON
}

// FingerprintComponents lists the component names in a fingerprint, in order. "scopes" (PRD
// FR-SEED-04: declared and granted scopes) is present only when the manifest records scopes
// (configuration.scopes), so packs sealed before scope recording recompute exactly as before.
var FingerprintComponents = []string{"engine", "ruleSet", "collector", "normalizers", "fixture", "recipe", "api", "tenant", "environment", "scopes"}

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
