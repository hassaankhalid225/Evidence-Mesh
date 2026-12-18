package gmail

import (
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Documentation the provider is built on (all accessed 2026-12-15). Each constant is cited in
// comments next to the behaviour it supports and in docs/providers/gmail-messages.md.
const (
	docRef = "https://developers.google.com/workspace/gmail/api/reference/rest/v1/"

	DocDiscovery          = "https://gmail.googleapis.com/$discovery/rest?version=v1" // revision 20261210
	DocMessage            = docRef + "users.messages"
	DocInsert             = docRef + "users.messages/insert"
	DocImport             = docRef + "users.messages/import"
	DocList               = docRef + "users.messages/list"
	DocGet                = docRef + "users.messages/get"
	DocTrash              = docRef + "users.messages/trash"
	DocUntrash            = docRef + "users.messages/untrash"
	DocModify             = docRef + "users.messages/modify"
	DocDelete             = docRef + "users.messages/delete"
	DocAttachmentsGet     = docRef + "users.messages.attachments/get"
	DocLabel              = docRef + "users.labels"
	DocLabelsCreate       = docRef + "users.labels/create"
	DocLabelsGet          = docRef + "users.labels/get"
	DocHistoryList        = docRef + "users.history/list"
	DocGetProfile         = docRef + "users/getProfile"
	DocInternalDateSource = docRef + "InternalDateSource"
	DocListGuide          = "https://developers.google.com/workspace/gmail/api/guides/list-messages"
	DocLabelsGuide        = "https://developers.google.com/workspace/gmail/api/guides/labels"
	DocThreadsGuide       = "https://developers.google.com/workspace/gmail/api/guides/threads"
	DocSyncGuide          = "https://developers.google.com/workspace/gmail/api/guides/sync"
	DocUploads            = "https://developers.google.com/workspace/gmail/api/guides/uploads"
	DocErrors             = "https://developers.google.com/workspace/gmail/api/guides/handle-errors"
	DocQuota              = "https://developers.google.com/workspace/gmail/api/guides/quotas"
	DocScopes             = "https://developers.google.com/workspace/gmail/api/auth/scopes"
	DocServiceAccount     = "https://developers.google.com/identity/protocols/oauth2/service-account"
	DocTrashHelp          = "https://support.google.com/mail/answer/7401"
	DocServiceAccountKeys = "https://docs.cloud.google.com/iam/docs/keys-create-delete"
)

// DocsAccessDate is when the Doc* pages above were read (YYYY-MM-DD). The public known-limitations
// page (emctl public) shows it next to the source of each of this provider's Limitations.
const DocsAccessDate = "2026-12-15"

// Field names of the canonical mail.message kind.
const (
	fMessageID  = "messageId"
	fSubject    = "subject"
	fBody       = "body"
	fFrom       = "from"
	fTo         = "to"
	fSentAt     = "sentAt"
	fReceivedAt = "receivedAt"
	fThreadID   = "threadId"
	fLabelIDs   = "labelIds"
)

// System label IDs used by the provider (DocLabelsGuide, system labels table).
const (
	labelTrash = "TRASH"
	labelSpam  = "SPAM"
)

// Catalogue is the kind catalogue of the Gmail provider. It is derived from documented Gmail API
// behaviour; see docs/providers/gmail-messages.md for the reasoning behind every mode.
func Catalogue() model.Catalogue {
	return model.Catalogue{
		// A user label. labels.create requires name, labelListVisibility, messageListVisibility
		// (Label resource "required" annotations, DocLabel). Each fixture container is one label;
		// a message lives in exactly one container label (plus system labels).
		"mail.label": {Kind: "mail.label"},

		"mail.message": {
			Kind: "mail.message",
			// "The returned messages objects are listed in reverse chronological order (newest
			// first)" (DocListGuide) and internalDate "determines ordering in the inbox" (DocMessage).
			// Seeding uses internalDateSource=receivedTime, so internalDate follows insertion order
			// and the listing is newest-created first. Two inserts in the same millisecond have no
			// documented relative order (UNVERIFIED); the seeder is sequential.
			ListOrder: model.ListOrderCreationDesc,
			Fields: []model.FieldSpec{
				// The EvidenceMesh marker travels in the RFC 5322 Message-ID header that the seeder
				// writes: <EM1-xxxxxxxx-key@evidencemesh.invalid>. Not the subject, because a reply
				// joins a thread only when "The Subject headers must match" (DocThreadsGuide), and a
				// per-item marker in the subject would make every subject different.
				{Name: fMessageID, Type: model.String, Mode: model.Exact, Marker: true},
				// Subject header, RFC 2047-encoded by the seeder when needed and decoded by the
				// collector. insert stores the message "similar to IMAP APPEND" (DocInsert).
				{Name: fSubject, Type: model.String, Mode: model.Exact, Settable: true},
				// text/plain body part. text/v1 tolerates line-ending changes only.
				{Name: fBody, Type: model.String, Mode: model.Normalized, Normalizer: "text/v1", Settable: true},
				// From / To headers are written by the seeder (insert does not send mail).
				{Name: fFrom, Type: model.String, Mode: model.Exact, Settable: true},
				{Name: fTo, Type: model.StringList, Mode: model.Exact, Settable: true},
				// Date header (RFC 5322: whole seconds). Exact: the collector parses the header it
				// gets back; any shift is TIME-001.
				{Name: fSentAt, Type: model.Time, Mode: model.Exact, Settable: true},
				// internalDate: "The internal message creation timestamp (epoch ms)" (DocMessage),
				// set by Gmail to the receive time (InternalDateSource receivedTime). Captured.
				{Name: fReceivedAt, Type: model.Time, Mode: model.Captured},
				// threadId: assigned by Gmail; replies are inserted into their parent's thread.
				{Name: fThreadID, Type: model.String, Mode: model.Captured},
				// labelIds, sorted (Gmail documents no order for the list). Captured at seed time, so
				// any later label change (a system label added, the container label lost) is drift.
				{Name: fLabelIDs, Type: model.StringList, Mode: model.Captured},
			},
			ChildKinds: []string{"mail.attachment"},
			// delete = messages.trash ("Moves the specified message to the trash", DocTrash);
			// restore = messages.untrash (DocUntrash); move = messages.modify swapping the container
			// label (DocModify). There is no method that changes a message's content, so no edit.
			Lifecycle: []string{"delete", "restore", "move"},
			// No edit flag and no prior versions exist (messages are immutable; Message has no such
			// fields, DocMessage). Trashed messages ARE returned, carrying the TRASH label, when
			// listed with includeSpamTrash=true ("Include messages from SPAM and TRASH in the
			// results", DocList), which the collector sets when the recipe asks for deleted items.
			Observability: model.Observability{EditFlag: false, EditHistory: false, DeletedVisible: true},
			// Order is documented (newest first) but not asserted with ORDER-001, which checks
			// oldest-first; page-boundary analysis (COMP-005) uses ListOrder instead.
			Ordered: false,
		},
		"mail.attachment": {
			Kind: "mail.attachment",
			Fields: []model.FieldSpec{
				// MessagePart.filename: "The filename of the attachment" (DocMessage).
				{Name: "name", Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
				// MessagePart.mimeType: "The MIME type of the message part".
				{Name: "contentType", Type: model.String, Mode: model.Exact, Settable: true},
				// sha256 and size are computed by the collector from the bytes it received
				// (attachments.get), never taken from MessagePartBody.size.
				{Name: "sha256", Type: model.String, Mode: model.Exact, Settable: true},
				{Name: "size", Type: model.Int, Mode: model.Exact, Settable: true},
			},
		},
	}
}

// Limitations returns documented Gmail behaviours that make a reconciliation rule fire although the
// collection is behaving as documented. Matching findings are reclassified as "expected", never
// dropped.
//
// It is empty on purpose. A limitation matches a whole rule for a kind (optionally a field), so it
// must only be added for behaviour that is documented and cannot be avoided by the recipe. The
// documented Gmail caveats found so far are avoided instead (see docs/providers/gmail-messages.md
// §7): message IDs are immutable (no ID-001 limitation needed); trash auto-deletion after 30 days
// would need a COMP-001 limitation that hides every missing message; label message totals are
// not used for COMP-006 because their treatment of trashed messages is undocumented.
func Limitations() []reconcile.Limitation {
	return []reconcile.Limitation{}
}

// CapsAccessDate is when the sources of Caps were read (docs/providers/gmail-messages.md).
const CapsAccessDate = "2026-12-15"

// Caps returns the documented Gmail count caps (registry entries of type cap, PRD FR-FIX-05),
// each with a probe fixture under fixtures/probes/gmail.
func Caps() []model.CountCap {
	return []model.CountCap{{
		ID: "gmail-messages-list-max-results", Provider: Name, Kind: "mail.message", ContainerKind: "mail.label",
		API:   "GET /gmail/v1/users/{u}/messages?labelIds={label}&maxResults=500, then pageToken",
		Items: MaxPageSize, Behaviour: model.CapPage, Recipe: MethodList,
		Description: `maxResults "defaults to 100. The maximum allowed value for this field is 500."; further messages follow behind nextPageToken.`,
		Source:      DocList, AccessDate: CapsAccessDate,
		Probe: "fixtures/probes/gmail/gmail-messages-cap-list.yaml", FirstObserved: model.NotObserved,
	}}
}

// Wire types: only documented property names (DocMessage, DocLabel, DocList, DocAttachmentsGet).
type (
	gHeader struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	gPartBody struct {
		AttachmentID string `json:"attachmentId"`
		Size         *int   `json:"size"`
		Data         string `json:"data"`
	}
	gPart struct {
		PartID   string     `json:"partId"`
		MimeType string     `json:"mimeType"`
		Filename string     `json:"filename"`
		Headers  []gHeader  `json:"headers"`
		Body     *gPartBody `json:"body"`
		Parts    []gPart    `json:"parts"`
	}
	gMessage struct {
		ID           string   `json:"id"`
		ThreadID     string   `json:"threadId"`
		LabelIDs     []string `json:"labelIds"`
		Snippet      string   `json:"snippet"`
		HistoryID    string   `json:"historyId"`
		InternalDate string   `json:"internalDate"` // int64 as a JSON string (Discovery "format": "int64")
		Payload      *gPart   `json:"payload"`
		SizeEstimate *int     `json:"sizeEstimate"`
		Raw          string   `json:"raw"`
	}
	gListMessages struct {
		Messages           []gMessage `json:"messages"`
		NextPageToken      string     `json:"nextPageToken"`
		ResultSizeEstimate *int       `json:"resultSizeEstimate"`
	}
	gLabel struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Type          string `json:"type"`
		MessagesTotal *int   `json:"messagesTotal"`
	}
	gProfile struct {
		EmailAddress  string `json:"emailAddress"`
		MessagesTotal *int   `json:"messagesTotal"`
		HistoryID     string `json:"historyId"`
	}
	gHistoryList struct {
		History []struct {
			ID string `json:"id"`
		} `json:"history"`
		NextPageToken string `json:"nextPageToken"`
		HistoryID     string `json:"historyId"`
	}
)
