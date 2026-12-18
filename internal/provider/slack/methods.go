package slack

import "github.com/hassaankhalid225/evidence-mesh/internal/provider"

// IDType is the identifier a Slack message is addressed by: its channel and its `ts`, documented
// for conversations.replies as "Unique identifier of either a thread's parent message or a message
// in the thread" (DocReplies, accessed 2026-12-16; docs/providers/slack-messages.md).
const IDType = "channel-ts"

// Methods lists the Slack collection methods (provider.MethodDescriber, PRD FR-REC-01): "history"
// pages through conversations.history with limit ("Maximum of 999", DocHistory, accessed
// 2026-12-15) and next_cursor, then reads every thread with conversations.replies.
func Methods() []provider.MethodSpec {
	return []provider.MethodSpec{
		{Method: "history", Endpoint: "GET /conversations.history", IDType: IDType, MaxPageSize: MaxPageSize, Doc: DocHistory},
	}
}

// Methods implements provider.MethodDescriber.
func (p *Provider) Methods() []provider.MethodSpec { return Methods() }
