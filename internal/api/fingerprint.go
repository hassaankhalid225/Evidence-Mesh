package api

import (
	"encoding/json"
	"sort"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// FingerprintComponent is one component of a run's configuration fingerprint (PRD FR-EVD-04),
// as its signed manifest records it, so two runs can be compared component by component.
type FingerprintComponent struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	// Described says Detail is the readable value the component hashes, taken from the same
	// signed manifest. It is true only when that value's canonical JSON hashes to SHA256 exactly,
	// so what is shown is what was fingerprinted; otherwise (a component this server cannot
	// describe, or one hashed in a way it does not know) only the hash is shown.
	Described bool            `json:"described"`
	Detail    json.RawMessage `json:"detail"` // null when not described (or when the value is null)
}

// componentDetails returns, for the components this server knows how to describe, the value
// the component hashes (evidence.ComputeFingerprint). A component missing here is still listed,
// by name and hash, with no detail.
func componentDetails(m *evidence.Manifest) map[string]any {
	norm := append([]string(nil), m.Versions.Normalizers...)
	sort.Strings(norm)
	d := map[string]any{
		"engine":      map[string]string{"engine": m.Versions.Engine, "go": m.Versions.Go},
		"ruleSet":     m.Versions.RuleSet,
		"collector":   m.Versions.Collector,
		"normalizers": norm,
		"fixture":     m.Fixture,
		"recipe":      m.Recipe,
		"api":         emptyIfNil(m.Configuration.APIMeta),
		"tenant":      emptyIfNil(m.Configuration.TenantSettings),
		"environment": emptyIfNil(m.Configuration.Environment),
	}
	if r := m.Configuration.Scopes; r != nil {
		declared := map[string][]string{}
		for _, role := range provider.ScopeRoles {
			declared[string(role)] = r.Manifest.Declared(role)
		}
		granted := map[string][]string{}
		for _, g := range r.Granted {
			granted[string(g.Role)] = provider.NormalizeScopes(g.Scopes)
		}
		d["scopes"] = map[string]any{"provider": r.Manifest.Provider, "manifest": r.Manifest.Version, "declared": declared, "granted": granted}
	}
	// Build, dependency modules and TSA identity (PRD FR-EVD-04). These mirror what
	// evidence.ComputeFingerprint hashes; as for every component, a detail is shown only when
	// its canonical JSON hashes to the recorded component hash.
	if b := m.Configuration.Build; b != nil {
		settings := b.Settings
		if settings == nil {
			settings = []evidence.BuildSetting{}
		}
		deps := b.Dependencies
		if deps == nil {
			deps = []evidence.BuildModule{}
		}
		d["build"] = map[string]any{"path": b.Path, "module": b.Module, "goVersion": b.GoVersion,
			"settings": settings, "executableSha256": b.ExecutableSHA256}
		d["dependencies"] = deps
	}
	if t := m.Configuration.TSAIdentity; t != nil {
		d["tsa"] = t
	}
	// The second path's recipe of a dual-path run (ADR-0017).
	if m.PathB != nil {
		d["pathB"] = m.PathB.Recipe
	}
	// The known-limitations registry version (rule set rs-1.7.0, PRD FR-ENG-05).
	if v := m.Versions.LimitationsRegistry; v != "" {
		d["limitationsRegistry"] = v
	}
	return d
}

func emptyIfNil(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// fingerprintComponents lists every component the manifest's fingerprint records: first in the
// engine's canonical order (evidence.FingerprintComponents), then any other recorded name in
// byte order, so a component added later is never dropped.
func fingerprintComponents(m *evidence.Manifest) []FingerprintComponent {
	recorded := m.Fingerprint.Components
	names := make([]string, 0, len(recorded))
	known := map[string]bool{}
	for _, n := range evidence.FingerprintComponents {
		known[n] = true
		if _, ok := recorded[n]; ok {
			names = append(names, n)
		}
	}
	var extra []string
	for n := range recorded {
		if !known[n] {
			extra = append(extra, n)
		}
	}
	sort.Strings(extra)
	names = append(names, extra...)

	details := componentDetails(m)
	out := make([]FingerprintComponent, 0, len(names))
	for _, n := range names {
		c := FingerprintComponent{Name: n, SHA256: recorded[n], Detail: json.RawMessage("null")}
		if v, ok := details[n]; ok {
			if b, h, err := evidence.CanonicalSHA256(v); err == nil && h == c.SHA256 {
				c.Described, c.Detail = true, json.RawMessage(b)
			}
		}
		out = append(out, c)
	}
	return out
}
