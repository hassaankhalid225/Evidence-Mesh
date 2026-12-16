package evidence

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// ScopeRecord is the scope part of a run's configuration (PRD FR-SEED-04, FR-EVD-04): the
// provider's declared least-privilege scope manifest, the scopes each role's identity was observed
// to hold during the run, and the SCOPE_EXCESS warnings derived from the two. It is signed with
// the manifest and hashed into the configuration fingerprint (component "scopes"). It never
// changes findings, the verdict or the result hash.
type ScopeRecord struct {
	Manifest provider.ScopeManifest `json:"manifest"`
	// Granted lists the observed roles in provider.ScopeRoles order; a role the provider cannot
	// observe is absent (Manifest.Observation says why).
	Granted []provider.GrantedScopes `json:"granted"`
	// Warnings is provider.CheckScopes(Manifest, Granted); the verifier recomputes it (V19).
	Warnings []provider.ScopeWarning `json:"warnings"`
}

// NewScopeRecord validates the manifest, normalises the granted scopes and derives the warnings.
func NewScopeRecord(m provider.ScopeManifest, granted []provider.GrantedScopes) (*ScopeRecord, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	g, err := provider.NormalizeGranted(granted)
	if err != nil {
		return nil, err
	}
	return &ScopeRecord{Manifest: m, Granted: g, Warnings: provider.CheckScopes(m, g)}, nil
}

// fingerprintPart is what the "scopes" fingerprint component hashes: the manifest version, the
// declared scope names and the granted scopes per role. Citations and wording are left out, so a
// re-worded reason does not read as a configuration change; the warnings are derived.
func (r *ScopeRecord) fingerprintPart() any {
	declared := map[string][]string{}
	for _, role := range provider.ScopeRoles {
		declared[string(role)] = r.Manifest.Declared(role)
	}
	granted := map[string][]string{}
	for _, g := range r.Granted {
		granted[string(g.Role)] = provider.NormalizeScopes(g.Scopes)
	}
	return map[string]any{"provider": r.Manifest.Provider, "manifest": r.Manifest.Version, "declared": declared, "granted": granted}
}

// Problems lists what makes the record inconsistent: an invalid manifest, granted scopes that are
// not normalised (unknown or repeated role, unsorted or repeated scopes), or warnings other than
// those CheckScopes derives. Empty when consistent.
func (r *ScopeRecord) Problems() []string {
	var out []string
	if err := r.Manifest.Validate(); err != nil {
		out = append(out, err.Error())
	}
	norm, err := provider.NormalizeGranted(r.Granted)
	switch {
	case err != nil:
		out = append(out, err.Error())
	case !reflect.DeepEqual(norm, r.Granted):
		out = append(out, "granted scopes are not in canonical order")
	}
	if want := provider.CheckScopes(r.Manifest, r.Granted); !reflect.DeepEqual(want, nonNilWarnings(r.Warnings)) {
		out = append(out, fmt.Sprintf("recorded warnings %s differ from the recomputed %s", warningsText(r.Warnings), warningsText(want)))
	}
	return out
}

func nonNilWarnings(w []provider.ScopeWarning) []provider.ScopeWarning {
	if w == nil {
		return []provider.ScopeWarning{}
	}
	return w
}

// ScopeWarningsText renders warnings as "SCOPE_EXCESS collect: a, b; …", or "none".
func ScopeWarningsText(w []provider.ScopeWarning) string { return warningsText(w) }

func warningsText(w []provider.ScopeWarning) string {
	if len(w) == 0 {
		return "none"
	}
	parts := make([]string, len(w))
	for i, x := range w {
		parts[i] = x.String()
	}
	return strings.Join(parts, "; ")
}

const v19Title = "Scope manifest and SCOPE_EXCESS warnings"

// checkScopes is V19: the recorded scope warnings are exactly those the declared manifest and the
// granted scopes give. A consistent record with a SCOPE_EXCESS warning passes with a warning, so
// the reader sees it; a pack without a scope record passes as not applicable.
func checkScopes(rep *Report, man *Manifest) {
	r := man.Configuration.Scopes
	if r == nil {
		rep.add("V19", v19Title, true, "not recorded: this pack carries no scope manifest (the provider declared none, or the pack predates scope recording)")
		return
	}
	if probs := r.Problems(); len(probs) > 0 {
		rep.add("V19", v19Title, false, strings.Join(probs, "; "))
		return
	}
	observed := make([]string, 0, len(r.Granted))
	for _, g := range r.Granted {
		observed = append(observed, string(g.Role))
	}
	detail := fmt.Sprintf("manifest %s; granted scopes observed for: %s", r.Manifest.Version, strings.Join(observed, ", "))
	if len(observed) == 0 {
		detail = fmt.Sprintf("manifest %s; granted scopes not observable (%s)", r.Manifest.Version, r.Manifest.Observation)
	}
	if len(r.Warnings) > 0 {
		rep.warn("V19", v19Title, detail+"; "+warningsText(r.Warnings)+
			" (granted beyond the declared least-privilege scopes; a configuration warning: findings and verdict do not depend on it)")
		return
	}
	rep.add("V19", v19Title, true, detail+"; no scope granted beyond the declaration")
}
