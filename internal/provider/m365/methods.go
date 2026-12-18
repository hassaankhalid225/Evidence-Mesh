package m365

import "github.com/hassaankhalid225/evidence-mesh/internal/provider"

// IDType is the identifier the collector asks Graph to return: immutable IDs, requested with the
// header Prefer: IdType="ImmutableId" on every request (DocImmutableID, accessed 2026-12-15).
const IDType = "ImmutableId"

// Methods lists the Microsoft 365 mail collection methods (provider.MethodDescriber, PRD
// FR-REC-01): "list" pages through a folder's messages with $top (documented range 1..1000,
// DocListUserMessages, accessed 2026-12-15) and follows @odata.nextLink.
func Methods() []provider.MethodSpec {
	return []provider.MethodSpec{
		{Method: "list", Endpoint: "GET /users/{mailbox}/mailFolders/{folderId}/messages", IDType: IDType,
			MaxPageSize: MaxPageSize, Doc: DocListMessages},
	}
}

// Methods implements provider.MethodDescriber.
func (p *Provider) Methods() []provider.MethodSpec { return Methods() }
