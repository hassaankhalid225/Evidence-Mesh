package sim

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

func TestScopeManifestValid(t *testing.T) {
	m := ScopeManifest()
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	// Read-only roles hold no write scope.
	for _, r := range []provider.Role{provider.RoleCollect, provider.RoleVerify} {
		for _, s := range m.Declared(r) {
			if strings.HasSuffix(s, ".write") {
				t.Errorf("%s declares %s", r, s)
			}
		}
	}
}

func grantedVia(t *testing.T, p Profile) []provider.GrantedScopes {
	t.Helper()
	srv := NewServer("tenant-scopes", p, time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	prov := &Provider{BaseURL: hs.URL, Client: hs.Client()}
	g, err := prov.GrantedScopes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// The baseline token endpoint grants exactly the declared scopes.
func TestTokenGrantsDeclaredScopes(t *testing.T) {
	m := ScopeManifest()
	g := grantedVia(t, DefaultProfile())
	if len(g) != len(provider.ScopeRoles) {
		t.Fatalf("granted %v", g)
	}
	for _, x := range g {
		if !reflect.DeepEqual(x.Scopes, m.Declared(x.Role)) {
			t.Errorf("%s granted %v, declared %v", x.Role, x.Scopes, m.Declared(x.Role))
		}
	}
	if w := provider.CheckScopes(m, g); len(w) != 0 {
		t.Errorf("warnings %v", w)
	}
}

// The scope-excess profile grants the collector write scopes: SCOPE_EXCESS lists them sorted.
func TestTokenExtraAndWithheldScopes(t *testing.T) {
	g := grantedVia(t, NamedProfiles()["scope-excess"])
	w := provider.CheckScopes(ScopeManifest(), g)
	want := []provider.ScopeWarning{{Code: provider.ScopeExcess, Role: provider.RoleCollect, Scopes: []string{ScopeContainersWrite, ScopeItemsWrite}}}
	if !reflect.DeepEqual(w, want) {
		t.Fatalf("warnings %v, want %v", w, want)
	}
	p := DefaultProfile()
	p.WithheldScopes = map[string][]string{"seed": {ScopeItemsWrite}}
	g = grantedVia(t, p)
	if !reflect.DeepEqual(g[0].Scopes, []string{ScopeContainersWrite}) {
		t.Fatalf("seed granted %v", g[0].Scopes)
	}
	if w := provider.CheckScopes(ScopeManifest(), g); len(w) != 0 {
		t.Errorf("a missing scope gives no SCOPE_EXCESS: %v", w)
	}
}

// Token requests do not count as API requests (SettleOps) and bad requests are refused.
func TestTokenEndpoint(t *testing.T) {
	p := DefaultProfile()
	p.SettleOps = 1
	srv := NewServer("tenant-scopes", p, time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	post := func(form url.Values) int {
		resp, err := hs.Client().PostForm(hs.URL+tokenPath, form)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if c := post(url.Values{"grant_type": {"client_credentials"}, "role": {"collect"}}); c != http.StatusOK {
		t.Fatalf("HTTP %d", c)
	}
	if c := post(url.Values{"grant_type": {"password"}, "role": {"collect"}}); c != http.StatusBadRequest {
		t.Errorf("bad grant: HTTP %d", c)
	}
	if c := post(url.Values{"grant_type": {"client_credentials"}, "role": {"auth"}}); c != http.StatusBadRequest {
		t.Errorf("bad role: HTTP %d", c)
	}
	srv.mu.Lock()
	reqs := srv.reqs
	srv.mu.Unlock()
	if reqs != 0 {
		t.Errorf("token requests counted as API requests: %d", reqs)
	}
}
