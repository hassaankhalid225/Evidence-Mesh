package sim

import "github.com/hassaankhalid225/evidence-mesh/internal/provider"

// IDType is the identifier the simulator returns items under: the item ID its server assigned at
// creation, which never changes (Server.ServeHTTP).
const IDType = "item-id"

// Methods lists the simulator's collection methods (provider.MethodDescriber, PRD FR-REC-01).
// The page-size bound of "list" is the simulator's default page-size cap (DefaultProfile); the
// simulator is not a real provider, so its "documentation" is its own server code.
func Methods() []provider.MethodSpec {
	return []provider.MethodSpec{
		{Method: MethodList, Endpoint: "GET /api/containers/{containerId}/items", IDType: IDType,
			MaxPageSize: DefaultProfile().MaxPageSize, Doc: DocSimulatorAPI},
		{Method: MethodExport, Endpoint: "GET /api/containers/{containerId}/export", IDType: IDType, Doc: DocSimulatorAPI},
	}
}

// Methods implements provider.MethodDescriber.
func (p *Provider) Methods() []provider.MethodSpec { return Methods() }
