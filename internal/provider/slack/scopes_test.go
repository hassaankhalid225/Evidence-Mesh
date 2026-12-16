package slack

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// The manifest is well formed and least privilege: every Web API method on the allow-list for a
// role needs a scope the role declares (methodScope: the method pages' "Scopes" facts), and every
// declared scope is needed by some method of the role (files:read for the collector: the file
// download, DocWorkingWithFiles). The verify role uses the collection token, so it declares
// exactly the collect role's scopes and the scopes its own methods need are among them.
func TestScopeManifestMatchesAllowList(t *testing.T) {
	m := ScopeManifest()
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	needed := map[provider.Role]map[string]bool{provider.RoleSeed: {}, provider.RoleCollect: {}, provider.RoleVerify: {}}
	for _, e := range Endpoints().Endpoints {
		switch {
		case e.Origin == provider.OriginAPI:
			sc, ok := methodScope[strings.TrimPrefix(e.Path, "/")]
			if !ok {
				t.Fatalf("no scope known for %s", e.Path)
			}
			needed[e.Role][sc] = true
		case e.Role == provider.RoleCollect && e.Method == "GET": // url_private download
			needed[e.Role][ScopeFilesRead] = true
		}
	}
	for _, r := range provider.ScopeRoles {
		var want []string
		for s := range needed[r] {
			want = append(want, s)
		}
		want = provider.NormalizeScopes(want)
		if r == provider.RoleVerify {
			got := m.Declared(r)
			if !reflect.DeepEqual(got, m.Declared(provider.RoleCollect)) {
				t.Errorf("verify declares %v, the collection token it uses declares %v", got, m.Declared(provider.RoleCollect))
			}
			for _, s := range want {
				if !slices.Contains(got, s) {
					t.Errorf("verify needs %s, not declared", s)
				}
			}
			continue
		}
		if got := m.Declared(r); !reflect.DeepEqual(got, want) {
			t.Errorf("%s declares %v, allow-list needs %v", r, got, want)
		}
	}
}

// Granted scopes come from the x-oauth-scopes header per role; exact grants give no warning, an
// extra scope on the collector's token gives SCOPE_EXCESS.
func TestGrantedScopesFromHeader(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	r.collect(t, gt, recipe())
	g, err := r.p.GrantedScopes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := ScopeManifest()
	if len(g) != 2 || g[0].Role != provider.RoleSeed || g[1].Role != provider.RoleCollect ||
		!reflect.DeepEqual(g[1].Scopes, m.Declared(provider.RoleCollect)) {
		t.Fatalf("granted %+v", g)
	}
	if w := provider.CheckScopes(m, g); len(w) != 0 {
		t.Fatalf("warnings %v", w)
	}

	r.f.set(func(f *fakeSlack) {
		id := f.tokens[testCollectToken]
		id.scopes = set(ScopeChannelsHistory, ScopeFilesRead, ScopeChatWrite, "users:read")
		f.tokens[testCollectToken] = id
	})
	r.collect(t, gt, recipe())
	g, _ = r.p.GrantedScopes(context.Background())
	want := []provider.ScopeWarning{{Code: provider.ScopeExcess, Role: provider.RoleCollect, Scopes: []string{ScopeChatWrite, "users:read"}}}
	if w := provider.CheckScopes(m, g); !reflect.DeepEqual(w, want) {
		t.Fatalf("warnings %v, want %v", w, want)
	}
}

// A provider that made no Web API call observes nothing.
func TestGrantedScopesNothingObserved(t *testing.T) {
	p := &Provider{}
	g, err := p.GrantedScopes(context.Background())
	if err != nil || len(g) != 0 {
		t.Fatalf("%v %v", g, err)
	}
}
