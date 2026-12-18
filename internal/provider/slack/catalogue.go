package slack

import (
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Documentation the provider is built on (all accessed 2026-12-15). Each constant is cited in
// comments next to the behaviour it supports and in docs/providers/slack-messages.md.
const (
	DocWebAPI            = "https://docs.slack.dev/apis/web-api"
	DocGetBody           = "https://docs.slack.dev/changelog/2026-11-get-head-requests-with-body"
	DocPagination        = "https://docs.slack.dev/apis/web-api/pagination"
	DocRateLimits        = "https://docs.slack.dev/apis/web-api/rate-limits"
	DocNonMarketplace    = "https://docs.slack.dev/changelog/2025/05/29/rate-limit-changes-for-non-marketplace-apps"
	DocHistory           = "https://docs.slack.dev/reference/methods/conversations.history"
	DocReplies           = "https://docs.slack.dev/reference/methods/conversations.replies"
	DocConversationInfo  = "https://docs.slack.dev/reference/methods/conversations.info"
	DocPostMessage       = "https://docs.slack.dev/reference/methods/chat.postMessage"
	DocUpdate            = "https://docs.slack.dev/reference/methods/chat.update"
	DocDelete            = "https://docs.slack.dev/reference/methods/chat.delete"
	DocReactionsAdd      = "https://docs.slack.dev/reference/methods/reactions.add"
	DocReactionsRemove   = "https://docs.slack.dev/reference/methods/reactions.remove"
	DocReactionsGet      = "https://docs.slack.dev/reference/methods/reactions.get"
	DocGetUploadURL      = "https://docs.slack.dev/reference/methods/files.getUploadURLExternal"
	DocCompleteUpload    = "https://docs.slack.dev/reference/methods/files.completeUploadExternal"
	DocFilesInfo         = "https://docs.slack.dev/reference/methods/files.info"
	DocFileObject        = "https://docs.slack.dev/reference/objects/file-object"
	DocWorkingWithFiles  = "https://docs.slack.dev/messaging/working-with-files"
	DocMessageEvent      = "https://docs.slack.dev/reference/events/message"
	DocMessageDeleted    = "https://docs.slack.dev/reference/events/message/message_deleted"
	DocMessageChanged    = "https://docs.slack.dev/reference/events/message/message_changed"
	DocRetrievingMessage = "https://docs.slack.dev/messaging/retrieving-messages"
	DocFormatting        = "https://docs.slack.dev/messaging/formatting-message-text"
	DocAuthTypes         = "https://docs.slack.dev/authentication/tokens"
)

// DocsAccessDate is when the Doc* pages above were read (YYYY-MM-DD). The public known-limitations
// page (emctl public) shows it next to the source of each of this provider's Limitations.
const DocsAccessDate = "2026-12-15"

// Field names of the canonical chat.message kind.
const (
	fText     = "text"
	fAuthor   = "author"
	fPostedAt = "postedAt"
)

// MaxTextLength is the longest text the seeder sends: "For best results, limit the text field to
// 4,000 characters ... Messages with longer text may be split into multiple messages"
// (DocPostMessage). Counted in characters (runes) after escaping.
const MaxTextLength = 4000

// Catalogue is the kind catalogue of the Slack provider. It is derived from documented Web API
// behaviour; see docs/providers/slack-messages.md for the reasoning behind every mode.
func Catalogue() model.Catalogue {
	return model.Catalogue{
		// A pre-provisioned public channel; nothing about it is compared.
		"chat.channel": {Kind: "chat.channel"},

		"chat.message": {
			Kind: "chat.message",
			// conversations.history returns "The most recent messages in the time range ... first",
			// conversations.replies "The earliest messages in the time range ... first" (DocHistory,
			// DocReplies), so one container mixes two orders. And "Fewer than the requested number
			// of items may be returned, even if the end of the conversation history hasn't been
			// reached" (DocHistory; DocPagination: "Avoid the temptation to check the size of
			// results against the limit"), so page boundaries do not sit at multiples of the limit.
			// Page-boundary analysis (COMP-005) therefore makes no claim; every missing message is
			// still a COMP-001 finding.
			ListOrder: model.ListOrderUnspecified,
			Fields: []model.FieldSpec{
				// text carries the marker. Sent with &, <, > escaped and parse=none; the collector
				// decodes the three entities (DocFormatting).
				{Name: fText, Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
				// user: "The user property is the ID of the user" (DocMessageEvent). Server-assigned
				// (the token's identity), captured by a read-back at seed time.
				{Name: fAuthor, Type: model.String, Mode: model.Captured},
				// ts: "the unique (per-channel) timestamp" (DocMessageEvent), converted to a time.
				{Name: fPostedAt, Type: model.Time, Mode: model.Captured},
			},
			ChildKinds: []string{"chat.reaction", "chat.file"},
			// edit: chat.update; delete: chat.delete; react/unreact: reactions.add/remove. Slack has
			// no message move and no undelete in the Web API.
			Lifecycle: []string{"edit", "delete", "react", "unreact"},
			// "If the message has been edited after posting, it will include an edited property ...
			// The original text of the message is not available" (DocMessageEvent). A deleted
			// message: "The original message will no longer return in history calls"
			// (DocMessageDeleted).
			Observability: model.Observability{EditFlag: true, EditHistory: false, DeletedVisible: false},
			Ordered:       false,
		},
		"chat.reaction": {
			Kind: "chat.reaction",
			Fields: []model.FieldSpec{
				// reactions[].name (DocReactionsGet example). Unique per message.
				{Name: "emoji", Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
				// count "will always represent the count of all users who made that reaction";
				// the users list "might not always contain all users" (DocReactionsGet). Neither is
				// compared: both depend on who else reacts in the workspace. Collected as evidence.
				{Name: "count", Type: model.Int, Mode: model.Ignore},
			},
		},
		"chat.file": {
			Kind: "chat.file",
			Fields: []model.FieldSpec{
				// name: "Name of the file" (DocFileObject), set from the upload filename.
				{Name: "name", Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
				// sha256 and size are computed by the collector from the bytes it downloaded, never
				// taken from Slack's "size" (kept as reportedSize).
				{Name: "sha256", Type: model.String, Mode: model.Exact, Settable: true},
				{Name: "size", Type: model.Int, Mode: model.Exact, Settable: true},
			},
		},
	}
}

// Limitations returns documented Slack behaviours that make a reconciliation rule fire although
// the collection is behaving as documented. Matching findings would be reclassified as
// "expected", never dropped.
//
// The list is empty on purpose. Every documented caveat found so far either does not fire a rule
// with this recipe (deleted messages are expected absent; edit history is declared unobservable;
// reaction user lists are not compared) or could only be expressed as a limitation that matches a
// whole rule for chat.message (for example Free-plan history visibility), which would hide real
// drift. docs/providers/slack-messages.md §7 lists each caveat and why it is not a limitation.
func Limitations() []reconcile.Limitation {
	return []reconcile.Limitation{}
}

// CapsAccessDate is when the sources of Caps were read (docs/providers/slack-messages.md).
const CapsAccessDate = "2026-12-15"

// NonMarketplacePageItems is the per-request item cap for commercially distributed
// non-Marketplace apps (DocNonMarketplace).
const NonMarketplacePageItems = 15

// Caps returns the documented Slack count caps (registry entries of type cap, PRD FR-FIX-05),
// each with a probe fixture under fixtures/probes/slack.
func Caps() []model.CountCap {
	return []model.CountCap{
		{
			ID: "slack-history-limit", Provider: Name, Kind: "chat.message", ContainerKind: "chat.channel",
			API:   "GET conversations.history?channel={c}&limit=999, then cursor",
			Items: MaxPageSize, Behaviour: model.CapPage, Recipe: "history",
			Description: `limit: "Maximum of 999"; further messages follow behind response_metadata.next_cursor. ` +
				`"Fewer than the requested number of items may be returned", so pages may be smaller; the listing must still return every message.`,
			Source: DocHistory, AccessDate: CapsAccessDate,
			Probe: "fixtures/probes/slack/slack-messages-cap-history-limit.yaml", FirstObserved: model.NotObserved,
		},
		{
			ID: "slack-history-non-marketplace", Provider: Name, Kind: "chat.message", ContainerKind: "chat.channel",
			API:   "GET conversations.history?channel={c}&limit=15, then cursor",
			Items: NonMarketplacePageItems, Behaviour: model.CapPage, Recipe: "history",
			Description: "Commercially distributed non-Marketplace apps created or newly installed from 2025-05-29: " +
				"at most 15 objects per conversations.history / conversations.replies request (and Tier 1 rate limits); later pages follow behind the cursor.",
			Source: DocNonMarketplace, AccessDate: CapsAccessDate,
			Unverified: "Internal customer-built apps, which EvidenceMesh uses, are documented as exempt, so this probe checks paging at a " +
				"15-item page size rather than the cap itself; it reaches the cap only when run with a non-Marketplace distributed app.",
			Probe: "fixtures/probes/slack/slack-messages-cap-non-marketplace.yaml", FirstObserved: model.NotObserved,
		},
	}
}

// Wire types: only documented property names (DocHistory, DocReplies, DocMessageEvent,
// DocReactionsGet, DocFileObject, DocRetrievingMessage).
type (
	wEdited struct {
		User string `json:"user"`
		TS   string `json:"ts"`
	}
	wReaction struct {
		Name  string   `json:"name"`
		Users []string `json:"users"`
		Count *int     `json:"count"`
	}
	wFile struct {
		ID                 string  `json:"id"`
		Name               *string `json:"name"`
		Title              string  `json:"title"`
		Mimetype           string  `json:"mimetype"`
		Size               *int64  `json:"size"`
		Mode               string  `json:"mode"`
		IsExternal         bool    `json:"is_external"`
		URLPrivate         string  `json:"url_private"`
		URLPrivateDownload string  `json:"url_private_download"`
		Shares             struct {
			Public map[string][]struct {
				TS string `json:"ts"`
			} `json:"public"`
		} `json:"shares"`
	}
	wMessage struct {
		Type       string      `json:"type"`
		Subtype    string      `json:"subtype"`
		User       string      `json:"user"`
		Text       *string     `json:"text"`
		TS         string      `json:"ts"`
		ThreadTS   string      `json:"thread_ts"`
		ReplyCount *int        `json:"reply_count"`
		Edited     *wEdited    `json:"edited"`
		Reactions  []wReaction `json:"reactions"`
		Files      []wFile     `json:"files"`
	}
	wPage struct {
		envelope
		Messages         []wMessage `json:"messages"`
		HasMore          bool       `json:"has_more"`
		ResponseMetadata struct {
			NextCursor string `json:"next_cursor"`
		} `json:"response_metadata"`
	}
)
