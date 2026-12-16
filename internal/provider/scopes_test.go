package provider

import (
	"reflect"
	"strings"
	"testing"
)

func testManifest() ScopeManifest {
	d := func(name string) DeclaredScope { return DeclaredScope{Name: name, Why: "w", Doc: "src.go"} }
	return ScopeManifest{Provider: "t", Version: "t-1", Observation: "token response",
		Roles: []RoleScopes{
			{Role: RoleSeed, Identity: "seeder", Scopes: []DeclaredScope{d("a.write"), d("b.write")}},
			{Role: RoleCollect, Identity: "collector", Scopes: []DeclaredScope{d("a.read")}},
			{Role: RoleVerify, Scopes: []DeclaredScope{}, Note: "not implemented"},
		}}
}

// FR-SEED-04: granted == declared gives no warning.
func TestCheckScopesExactMatch(t *testing.T) {
	m := testManifest()
	got := CheckScopes(m, []GrantedScopes{{Role: RoleCollect, Scopes: []string{"a.read"}}, {Role: RoleSeed, Scopes: []string{"b.write", "a.write"}}})
	if got == nil || len(got) != 0 {
		t.Fatalf("warnings %v, want none (non-nil)", got)
	}
}

// FR-SEED-04: granted ⊋ declared gives SCOPE_EXCESS listing exactly the extras, sorted, per role
// in ScopeRoles order.
func TestCheckScopesExcess(t *testing.T) {
	m := testManifest()
	got := CheckScopes(m, []GrantedScopes{
		{Role: RoleCollect, Scopes: []string{"z.admin", "a.read", "b.write", "b.write"}},
		{Role: RoleSeed, Scopes: []string{"a.write", "b.write", "a.read"}},
		{Role: RoleVerify, Scopes: []string{"a.read"}},
	})
	want := []ScopeWarning{
		{Code: ScopeExcess, Role: RoleSeed, Scopes: []string{"a.read"}},
		{Code: ScopeExcess, Role: RoleCollect, Scopes: []string{"b.write", "z.admin"}},
		{Code: ScopeExcess, Role: RoleVerify, Scopes: []string{"a.read"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	if s := got[1].String(); s != "SCOPE_EXCESS collect: b.write, z.admin" {
		t.Errorf("String() = %q", s)
	}
}

// A role granted fewer scopes than declared gets no warning (FR-SEED-04 defines only excess); a
// role that was not observed gets none either.
func TestCheckScopesMissingAndUnobserved(t *testing.T) {
	m := testManifest()
	if got := CheckScopes(m, []GrantedScopes{{Role: RoleSeed, Scopes: []string{"a.write"}}}); len(got) != 0 {
		t.Fatalf("missing scope: warnings %v, want none", got)
	}
	if got := CheckScopes(m, nil); len(got) != 0 {
		t.Fatalf("nothing observed: warnings %v", got)
	}
}

// Deterministic whatever the input order.
func TestCheckScopesDeterministic(t *testing.T) {
	m := testManifest()
	a := CheckScopes(m, []GrantedScopes{{Role: RoleCollect, Scopes: []string{"y", "x", "a.read"}}, {Role: RoleSeed, Scopes: []string{"q"}}})
	b := CheckScopes(m, []GrantedScopes{{Role: RoleSeed, Scopes: []string{"q"}}, {Role: RoleCollect, Scopes: []string{"a.read", "x", "y"}}})
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("%v != %v", a, b)
	}
}

func TestNormalizeGrantedRejectsBadRoles(t *testing.T) {
	if _, err := NormalizeGranted([]GrantedScopes{{Role: RoleAuth}}); err == nil {
		t.Error("auth role accepted")
	}
	if _, err := NormalizeGranted([]GrantedScopes{{Role: RoleSeed}, {Role: RoleSeed}}); err == nil {
		t.Error("repeated role accepted")
	}
}

func TestSplitScopes(t *testing.T) {
	for in, want := range map[string][]string{
		"b a":                   {"a", "b"},
		"chat:write,files:read": {"chat:write", "files:read"},
		" x , y  x ":            {"x", "y"},
		"":                      {},
	} {
		if got := SplitScopes(in); !reflect.DeepEqual(got, want) {
			t.Errorf("SplitScopes(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestScopeManifestValidate(t *testing.T) {
	if err := testManifest().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*ScopeManifest){
		"no version":       func(m *ScopeManifest) { m.Version = "" },
		"no observation":   func(m *ScopeManifest) { m.Observation = "" },
		"missing role":     func(m *ScopeManifest) { m.Roles = m.Roles[:2] },
		"role order":       func(m *ScopeManifest) { m.Roles[0], m.Roles[1] = m.Roles[1], m.Roles[0] },
		"unsorted":         func(m *ScopeManifest) { m.Roles[0].Scopes[0].Name = "c.write" },
		"no doc":           func(m *ScopeManifest) { m.Roles[1].Scopes[0].Doc = "" },
		"no why":           func(m *ScopeManifest) { m.Roles[1].Scopes[0].Why = "" },
		"url without date": func(m *ScopeManifest) { m.Roles[1].Scopes[0].Doc = "https://example.invalid/doc" },
		"space in name":    func(m *ScopeManifest) { m.Roles[1].Scopes[0].Name = "a read" },
		"empty, no note":   func(m *ScopeManifest) { m.Roles[2].Note = "" },
	} {
		m := testManifest()
		mutate(&m)
		if err := m.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		} else if !strings.Contains(err.Error(), "scope manifest") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
