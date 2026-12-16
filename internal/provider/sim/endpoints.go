package sim

import "github.com/hassaankhalid225/evidence-mesh/internal/provider"

// DocSimulatorAPI is the documentation of the simulator's API: its own server code. The simulator
// is not a real provider; its routes are defined by Server.ServeHTTP.
const DocSimulatorAPI = "internal/provider/sim/server.go (Server.ServeHTTP)"

// Endpoints is the simulator allow-list (PRD FR-REC-02), held to the same rule as the real
// providers: every request is checked against it before it is sent, and endpoints_test.go checks
// every path the source builds. Paths are relative to the configured BaseURL.
func Endpoints() provider.AllowList {
	entry := func(role provider.Role, method, path string) provider.Endpoint {
		return provider.Endpoint{Role: role, Origin: provider.OriginAPI, Method: method, Path: path, Doc: DocSimulatorAPI}
	}
	return provider.AllowList{
		Provider: "sim",
		Origins:  map[string]string{provider.OriginAPI: "http://127.0.0.1"},
		Endpoints: []provider.Endpoint{
			entry(provider.RoleCollect, "GET", "/api/containers/{containerId}/items"),
			entry(provider.RoleCollect, "GET", "/api/containers/{containerId}/export"),
			entry(provider.RoleCollect, "GET", "/api/blobs/{sha256}"),
			entry(provider.RoleSeed, "POST", "/api/containers"),
			entry(provider.RoleSeed, "POST", "/api/containers/{containerId}/items"),
			entry(provider.RoleSeed, "PATCH", "/api/items/{itemId}"),
			entry(provider.RoleSeed, "DELETE", "/api/items/{itemId}"),
			entry(provider.RoleSeed, "POST", "/api/items/{itemId}/restore"),
			entry(provider.RoleSeed, "POST", "/api/items/{itemId}/move"),
			entry(provider.RoleSeed, "POST", "/api/items/{itemId}/children"),
			entry(provider.RoleSeed, "DELETE", "/api/items/{itemId}/children/{childId}"),
			entry(provider.RoleVerify, "GET", "/api/items/{itemId}"),
			{Role: provider.RoleAuth, Origin: provider.OriginAPI, Method: "POST", Path: tokenPath, Doc: DocSimulatorScopes},
		},
	}
}
