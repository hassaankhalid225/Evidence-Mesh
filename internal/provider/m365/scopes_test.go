package m365

import (
	"context"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// The manifest is valid, the collector holds no write permission, and no grant is reported: the
// client-credentials response does not carry one and the token must not be read.
func TestScopeManifest(t *testing.T) {
	m := ScopeManifest()
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := m.Declared(provider.RoleCollect); len(got) != 1 || got[0] != ScopeMailRead {
		t.Fatalf("collect declares %v", got)
	}
	if got := m.Declared(provider.RoleSeed); len(got) != 1 || got[0] != ScopeMailReadWrite {
		t.Fatalf("seed declares %v", got)
	}
	g, err := (&Provider{}).GrantedScopes(context.Background())
	if err != nil || g == nil || len(g) != 0 {
		t.Fatalf("granted %v, %v", g, err)
	}
}
