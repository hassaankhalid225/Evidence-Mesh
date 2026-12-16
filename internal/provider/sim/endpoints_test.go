package sim

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/endpointscan"
)

// FR-REC-02 holds for the simulator too: static half.
func TestEndpointAllowListStatic(t *testing.T) {
	al := Endpoints()
	if err := al.Validate(); err != nil {
		t.Fatal(err)
	}
	probs, err := endpointscan.Check(".", al, []endpointscan.Builder{
		{Name: "call", Origin: provider.OriginAPI, Mode: endpointscan.Path, Arg: 3}, // p.call(ctx, role, method, path, body)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range probs {
		t.Error(p)
	}
}

// Runtime half: a request off the allow-list, or on it for another role, never reaches the server.
func TestEndpointAllowListRuntime(t *testing.T) {
	hits := 0
	hs := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	t.Cleanup(hs.Close)
	p := &Provider{BaseURL: hs.URL, Client: hs.Client()}
	for _, c := range []struct {
		role         provider.Role
		method, path string
	}{
		{provider.RoleCollect, http.MethodGet, "/api/items/i1"},             // the verifier's read path
		{provider.RoleCollect, http.MethodPost, "/api/containers"},          // a seeding write
		{provider.RoleVerify, http.MethodGet, "/api/containers/c/items"},    // the collector's listing
		{provider.RoleVerify, http.MethodGet, "/api/containers/c/export"},   // the collector's export path
		{provider.RoleCollect, http.MethodPost, "/api/containers/c/export"}, // not a read
		{provider.RoleCollect, http.MethodGet, "/api/admin/profile"},        // not an API route
		{provider.RoleCollect, http.MethodGet, "/api/blobs/../items/x"},     // dot segment
	} {
		_, _, _, err := p.call(context.Background(), c.role, c.method, c.path, nil)
		var ee *provider.EndpointError
		if !errors.As(err, &ee) {
			t.Errorf("%s %s %s: %v", c.role, c.method, c.path, err)
		}
	}
	if hits != 0 {
		t.Fatalf("%d refused requests reached the server", hits)
	}
}
