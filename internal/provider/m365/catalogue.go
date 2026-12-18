package m365

import (
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Documentation the provider is built on (all accessed 2026-12-15). Each constant is cited in
// comments next to the behaviour it supports and in docs/providers/m365-mail.md.
const (
	DocCreateFolder     = "https://learn.microsoft.com/graph/api/user-post-mailfolders?view=graph-rest-1.0"
	DocGetFolder        = "https://learn.microsoft.com/graph/api/mailfolder-get?view=graph-rest-1.0"
	DocMailFolder       = "https://learn.microsoft.com/graph/api/resources/mailfolder?view=graph-rest-1.0"
	DocCreateMessage    = "https://learn.microsoft.com/graph/api/mailfolder-post-messages?view=graph-rest-1.0"
	DocListMessages     = "https://learn.microsoft.com/graph/api/mailfolder-list-messages?view=graph-rest-1.0"
	DocListUserMessages = "https://learn.microsoft.com/graph/api/user-list-messages?view=graph-rest-1.0"
	DocGetMessage       = "https://learn.microsoft.com/graph/api/message-get?view=graph-rest-1.0"
	DocUpdateMessage    = "https://learn.microsoft.com/graph/api/message-update?view=graph-rest-1.0"
	DocDeleteMessage    = "https://learn.microsoft.com/graph/api/message-delete?view=graph-rest-1.0"
	DocMoveMessage      = "https://learn.microsoft.com/graph/api/message-move?view=graph-rest-1.0"
	DocMessage          = "https://learn.microsoft.com/graph/api/resources/message?view=graph-rest-1.0"
	DocAddAttachment    = "https://learn.microsoft.com/graph/api/message-post-attachments?view=graph-rest-1.0"
	DocListAttachments  = "https://learn.microsoft.com/graph/api/message-list-attachments?view=graph-rest-1.0"
	DocGetAttachment    = "https://learn.microsoft.com/graph/api/attachment-get?view=graph-rest-1.0"
	DocFileAttachment   = "https://learn.microsoft.com/graph/api/resources/fileattachment?view=graph-rest-1.0"
	DocImmutableID      = "https://learn.microsoft.com/graph/outlook-immutable-id"
	DocBodyFormat       = "https://learn.microsoft.com/graph/outlook-create-send-messages"
	DocPaging           = "https://learn.microsoft.com/graph/paging"
	DocErrors           = "https://learn.microsoft.com/graph/errors"
	DocThrottling       = "https://learn.microsoft.com/graph/throttling"
	DocThrottlingLimits = "https://learn.microsoft.com/graph/throttling-limits"
	DocAppRBAC          = "https://learn.microsoft.com/exchange/permissions-exo/application-rbac"
	DocDeltaMessages    = "https://learn.microsoft.com/en-us/graph/delta-query-messages"
	DocSearchParameter  = "https://learn.microsoft.com/en-us/graph/search-query-parameter"
)

// DocsAccessDate is when the Doc* pages above were read (YYYY-MM-DD). The public known-limitations
// page (emctl public) shows it next to the source of each of this provider's Limitations.
const DocsAccessDate = "2026-12-15"

// Field names of the canonical mail.message kind.
const (
	fSubject    = "subject"
	fBody       = "body"
	fTo         = "to"
	fFrom       = "from"
	fSentAt     = "sentAt"
	fReceivedAt = "receivedAt"
	fMessageID  = "messageId"
	fIsDraft    = "isDraft"
)

// Catalogue is the kind catalogue of the Microsoft Graph mail provider. It is derived from
// documented Graph behaviour; see docs/providers/m365-mail.md for the reasoning behind every mode.
func Catalogue() model.Catalogue {
	return model.Catalogue{
		// A mailFolder: only displayName (and isHidden) are writable on create (DocCreateFolder).
		"mail.folder": {Kind: "mail.folder"},

		"mail.message": {
			Kind: "mail.message",
			// The default order of GET .../messages is not documented (docs/providers/m365-mail.md
			// §9, UNVERIFIED item 8), so page-boundary analysis (COMP-005) makes no claim; every
			// missing message is still reported (COMP-001). Change to ListOrderCreationDesc or
			// request an explicit $orderby once the order is verified against a live tenant.
			ListOrder: model.ListOrderUnspecified,
			Fields: []model.FieldSpec{
				// subject carries the EvidenceMesh marker; Graph returns it as stored (DocMessage).
				{Name: fSubject, Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
				// body: seeded as text; list returns HTML unless Prefer: outlook.body-content-type
				// is honoured (DocListUserMessages: "Currently, this operation returns message
				// bodies in only HTML format"). html-text/v1 compares the text of either form.
				{Name: fBody, Type: model.String, Mode: model.Normalized, Normalizer: "html-text/v1", Settable: true},
				// to: toRecipients[].emailAddress.address, in order.
				{Name: fTo, Type: model.StringList, Mode: model.Exact, Settable: true},
				// from is set by the service for drafts ("Outlook sets the from and sender properties
				// to the same signed-in user", DocBodyFormat); UNVERIFIED for app-only drafts, so it
				// is captured at seed time (only compared when the service returned a value).
				{Name: fFrom, Type: model.String, Mode: model.Captured},
				// sentDateTime/receivedDateTime are server-assigned UTC ISO 8601 (DocMessage). Graph
				// documents no way to set them when creating a message, so they are captured.
				{Name: fSentAt, Type: model.Time, Mode: model.Captured},
				{Name: fReceivedAt, Type: model.Time, Mode: model.Captured},
				// internetMessageId (RFC 2822 Message-ID), captured when present.
				{Name: fMessageID, Type: model.String, Mode: model.Captured},
				// isDraft: seeded messages are drafts (UNVERIFIED for mailFolder create, see doc);
				// captured so a later change of draft state is visible.
				{Name: fIsDraft, Type: model.Bool, Mode: model.Captured},
			},
			ChildKinds: []string{"mail.attachment"},
			// edit: PATCH; subject/body/toRecipients are "Updatable only if isDraft = true"
			// (DocUpdateMessage). delete: DELETE (DocDeleteMessage). move: POST .../move
			// (DocMoveMessage). There is no documented restore (undelete) operation.
			Lifecycle: []string{"edit", "delete", "move"},
			// Graph mail exposes no edit flag and no prior versions of a message (DocMessage lists
			// none). A deleted message is not returned "flagged as deleted" by a folder listing: it
			// leaves the folder for Deleted Items ("The folder items are moved to when they're
			// deleted", DocMailFolder). So nothing here is observable as a lifecycle marker.
			Observability: model.Observability{EditFlag: false, EditHistory: false, DeletedVisible: false},
			// Default ordering of a folder listing is not documented, so order is not asserted.
			Ordered: false,
		},
		"mail.attachment": {
			Kind: "mail.attachment",
			Fields: []model.FieldSpec{
				{Name: "name", Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
				{Name: "contentType", Type: model.String, Mode: model.Exact, Settable: true},
				// sha256 and size are computed by the collector from the bytes it received
				// (attachment /$value), never taken from Graph's "size" property.
				{Name: "sha256", Type: model.String, Mode: model.Exact, Settable: true},
				{Name: "size", Type: model.Int, Mode: model.Exact, Settable: true},
			},
			SizeThresholds: []model.SizeThreshold{{
				Name: ThresholdSingleRequestUpload, Bytes: SingleRequestUploadBytes, Source: DocAddAttachment,
				Note: `"limits the size of the attachment you can add to under 3 MB"; larger files need an upload session. ` +
					"MB read as 3 x 1024 x 1024 bytes, as the seeder does (UNVERIFIED: the page does not define MB).",
			}},
		},
	}
}

// ThresholdSingleRequestUpload names the mail.attachment size threshold at which Graph stops
// accepting an attachment in a single POST (DocAddAttachment). SingleRequestUploadBytes is its
// size in bytes: the first size that is not "under 3 MB".
const (
	ThresholdSingleRequestUpload = "single-request-upload"
	SingleRequestUploadBytes     = 3 * 1024 * 1024
)

// Limitations returns documented Graph behaviours that make a reconciliation rule fire although the
// collection is behaving as documented. Matching findings are reclassified as "expected", never
// dropped. Each entry cites the documentation it rests on.
//
// The list is deliberately short: a limitation that matches a whole rule for a kind can hide real
// drift, so only behaviours that are documented and cannot be avoided by the recipe are listed.
// Other documented caveats (non-message items counted in totalItemCount, delta and $search caps)
// are recorded in docs/providers/m365-mail.md instead; see the note there on why they are not
// limitations.
func Limitations() []reconcile.Limitation {
	return []reconcile.Limitation{
		{
			ID: "m365-mail-immutable-id-archive", Provider: Name, Rule: "ID-001", Kind: "mail.message",
			Reason: "Immutable message IDs change when the item is moved to an archive mailbox or exported and re-imported; " +
				"the item is still matched by its marker",
			Source: DocImmutableID, AccessDate: CapsAccessDate,
			APIPath:       `GET /users/{u}/mailFolders/{id}/messages (Prefer: IdType="ImmutableId")`,
			FirstObserved: model.NotObserved,
		},
	}
}

// CapsAccessDate is when the sources of Caps and Limitations were read
// (docs/research/02-provider-apis.md, docs/providers/m365-mail.md).
const CapsAccessDate = "2026-12-15"

// Caps returns the documented Graph count caps for mail (registry entries of type cap, PRD
// FR-FIX-05). Each has a probe fixture under fixtures/probes/m365 that seeds cap-1, cap and cap+1
// messages into separate folders. Crossing a listing cap shows as COMP-001 for each message not
// returned, and the probe compares the count with ExpectedCount; a plan whose collector sends a
// listing cap's request registers the cap (limits.CapLimitations), which classes those findings
// expected under rule set rs-1.4.0 and later. No collector sends the delta or $search requests yet.
func Caps() []model.CountCap {
	return []model.CountCap{
		{
			ID: "m365-mail-list-top", Provider: Name, Kind: "mail.message", ContainerKind: "mail.folder",
			API:   "GET /users/{u}/mailFolders/{id}/messages?$top=1000, then @odata.nextLink",
			Items: MaxPageSize, Behaviour: model.CapPage, Recipe: "list",
			Description: `"Use $top to customize the page size, within the range of 1 and 1000"; further messages follow behind @odata.nextLink (paging).`,
			Source:      DocListUserMessages, AccessDate: CapsAccessDate,
			Unverified: "What the service does with a $top above 1000 (error, cap or ignore) is not documented; the collector never sends one.",
			Probe:      "fixtures/probes/m365/m365-mail-cap-list-top.yaml", FirstObserved: model.NotObserved,
		},
		{
			ID: "m365-mail-delta-filter", Provider: Name, Kind: "mail.message", ContainerKind: "mail.folder",
			API:   "GET /users/{u}/mailFolders/{id}/messages/delta?$filter=receivedDateTime ge {t}",
			Items: 5000, Behaviour: model.CapListing,
			Description: "Message delta with $filter returns at most 5,000 messages (docs/research/02-provider-apis.md [M3]).",
			Source:      DocDeltaMessages, AccessDate: CapsAccessDate,
			Unverified: "That the cap is silent (no error, no signal in the response) is an inference, not a Microsoft statement. " +
				"No collector uses delta yet, so the probe is defined but cannot run.",
			Probe: "fixtures/probes/m365/m365-mail-cap-delta-filter.yaml", FirstObserved: model.NotObserved,
		},
		{
			ID: "m365-mail-search", Provider: Name, Kind: "mail.message", ContainerKind: "mail.folder",
			API:   "GET /users/{u}/mailFolders/{id}/messages?$search=\"{term}\"",
			Items: 1000, Behaviour: model.CapListing,
			Description: `A message $search "returns up to 1,000 results" (docs/research/02-provider-apis.md [M10]).`,
			Source:      DocSearchParameter, AccessDate: CapsAccessDate,
			Unverified: "A third-party vendor states 275 items per subfolder for Graph $search (research [V1]); the two numbers conflict " +
				"and only a live probe can settle it. Silence is not documented. No collector uses $search yet, so the probe is defined but cannot run.",
			Probe: "fixtures/probes/m365/m365-mail-cap-search.yaml", FirstObserved: model.NotObserved,
		},
	}
}

// selectMessage is the $select list used for message reads: only properties documented on the
// message resource (DocMessage). Selecting keeps responses small (DocListUserMessages recommends
// $select to avoid HTTP 504 on large pages).
var selectMessage = []string{
	"id", "subject", "body", "from", "toRecipients", "sentDateTime", "receivedDateTime",
	"internetMessageId", "isDraft", "parentFolderId", "hasAttachments",
}

// Wire types: only documented property names (DocMessage, DocMailFolder, DocFileAttachment).
type (
	gEmailAddress struct {
		Name    string `json:"name,omitempty"`
		Address string `json:"address"`
	}
	gRecipient struct {
		EmailAddress gEmailAddress `json:"emailAddress"`
	}
	gBody struct {
		ContentType string `json:"contentType"`
		Content     string `json:"content"`
	}
	gMessage struct {
		ID                string       `json:"id"`
		Subject           *string      `json:"subject"`
		Body              *gBody       `json:"body"`
		From              *gRecipient  `json:"from"`
		ToRecipients      []gRecipient `json:"toRecipients"`
		SentDateTime      *string      `json:"sentDateTime"`
		ReceivedDateTime  *string      `json:"receivedDateTime"`
		InternetMessageID *string      `json:"internetMessageId"`
		IsDraft           *bool        `json:"isDraft"`
		ParentFolderID    string       `json:"parentFolderId"`
		HasAttachments    *bool        `json:"hasAttachments"`
	}
	gFolder struct {
		ID             string `json:"id"`
		DisplayName    string `json:"displayName"`
		TotalItemCount *int   `json:"totalItemCount"`
	}
	gAttachment struct {
		ODataType    string  `json:"@odata.type"`
		ID           string  `json:"id"`
		Name         string  `json:"name"`
		ContentType  *string `json:"contentType"`
		Size         *int    `json:"size"`
		IsInline     bool    `json:"isInline"`
		ContentBytes *string `json:"contentBytes"`
	}
	gMessagePage struct {
		Value    []gMessage `json:"value"`
		NextLink string     `json:"@odata.nextLink"`
	}
	gAttachmentPage struct {
		Value    []gAttachment `json:"value"`
		NextLink string        `json:"@odata.nextLink"`
	}
)

// fileAttachmentType is the @odata.type of a file attachment (DocAddAttachment example 1).
const fileAttachmentType = "#microsoft.graph.fileAttachment"
