package gmail

import "github.com/hassaankhalid225/evidence-mesh/internal/provider"

// IDType is the identifier Gmail returns messages under: the message `id`, documented as "The
// immutable ID of the message" (DocMessage, accessed 2026-12-15; docs/providers/gmail-messages.md).
const IDType = "message-id"

// Methods lists the Gmail collection methods (provider.MethodDescriber, PRD FR-REC-01): both list
// a label's messages with maxResults ("The maximum allowed value for this field is 500", DocList,
// accessed 2026-12-15) and nextPageToken, then read each message (format=full or format=raw).
func Methods() []provider.MethodSpec {
	const list = "GET /gmail/v1/users/{userId}/messages"
	return []provider.MethodSpec{
		{Method: MethodList, Endpoint: list, IDType: IDType, MaxPageSize: MaxPageSize, Doc: DocList},
		{Method: MethodListRaw, Endpoint: list, IDType: IDType, MaxPageSize: MaxPageSize, Doc: DocList},
	}
}

// Methods implements provider.MethodDescriber.
func (p *Provider) Methods() []provider.MethodSpec { return Methods() }
