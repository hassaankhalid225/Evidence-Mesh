package gmail

import (
	"context"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

func TestScopeManifestMatchesDefaults(t *testing.T) {
	m := ScopeManifest()
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.Declared(provider.RoleSeed), SeederScopes) || !reflect.DeepEqual(m.Declared(provider.RoleCollect), CollectorScopes) {
		t.Fatalf("manifest %v/%v, defaults %v/%v", m.Declared(provider.RoleSeed), m.Declared(provider.RoleCollect), SeederScopes, CollectorScopes)
	}
	// The verify role reads with the collection identity: it declares exactly its scope.
	if !reflect.DeepEqual(m.Declared(provider.RoleVerify), CollectorScopes) {
		t.Fatalf("verify declares %v, collection identity %v", m.Declared(provider.RoleVerify), CollectorScopes)
	}
}

// The token response's scope field is the collection identity's granted scopes; without it the
// requested scopes are (RFC 6749 §5.1). An identity configured to request more than it declares
// gets SCOPE_EXCESS.
func TestGrantedScopesFromTokenResponse(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name, body string
		requested  []string
		want       []string
		excess     []string
	}{
		{"exact", `{"access_token":"t","scope":"` + ScopeReadonly + `","token_type":"Bearer","expires_in":3599}`, CollectorScopes, []string{ScopeReadonly}, nil},
		{"extra in response", `{"access_token":"t","scope":"` + ScopeModify + " " + ScopeReadonly + `","token_type":"Bearer","expires_in":3599}`,
			CollectorScopes, []string{ScopeModify, ScopeReadonly}, []string{ScopeModify}},
		{"omitted: requested", `{"access_token":"t","token_type":"Bearer","expires_in":3599}`, []string{ScopeReadonly, ScopeModify},
			[]string{ScopeModify, ScopeReadonly}, []string{ScopeModify}},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(&tokenServer{body: c.body})
			defer srv.Close()
			sa := newTestSA(t, srv, &now)
			sa.Scopes = c.requested
			p := &Provider{Tokens: sa}
			g, err := p.GrantedScopes(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			// The same identity collects and verifies, so both roles report its grant.
			if len(g) != 2 || g[0].Role != provider.RoleCollect || g[1].Role != provider.RoleVerify ||
				!reflect.DeepEqual(g[0].Scopes, c.want) || !reflect.DeepEqual(g[1].Scopes, c.want) {
				t.Fatalf("granted %+v, want collect and verify %v", g, c.want)
			}
			w := provider.CheckScopes(ScopeManifest(), g)
			if len(c.excess) == 0 && len(w) != 0 || len(c.excess) > 0 && (len(w) != 2 ||
				w[0].Role != provider.RoleCollect || w[1].Role != provider.RoleVerify ||
				!reflect.DeepEqual(w[0].Scopes, c.excess) || !reflect.DeepEqual(w[1].Scopes, c.excess)) {
				t.Fatalf("warnings %v, want excess %v for collect and verify", w, c.excess)
			}
		})
	}
}

// A token source that cannot say what it was granted reports nothing.
func TestGrantedScopesUnobservable(t *testing.T) {
	p := &Provider{Tokens: TokenFunc(func(context.Context) (string, error) { return "t", nil })}
	if g, err := p.GrantedScopes(context.Background()); err != nil || len(g) != 0 {
		t.Fatalf("%v %v", g, err)
	}
}
