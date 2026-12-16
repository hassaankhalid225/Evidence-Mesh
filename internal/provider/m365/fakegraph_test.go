package m365

// fakeGraph is a contract-test fake of the small subset of Microsoft Graph v1.0 mail behaviour the
// m365 provider relies on. It is NOT a Graph emulator. Every behaviour cites the documentation
// page it is based on (all accessed 2026-12-15). Where the documentation is silent the behaviour is
// marked UNVERIFIED and kept conservative; those points are listed in docs/providers/m365-mail.md
// for checking against a live tenant.

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type fakeFolder struct {
	id, name string
	order    []string // message IDs in creation order
}

type fakeAttachment struct {
	id, name, contentType string
	content               []byte
	modified              time.Time
}

type fakeMessage struct {
	id, folder, subject string
	bodyType, body      string
	to                  []string
	created, modified   time.Time
	isDraft             bool
	internetID          string
	attachments         []*fakeAttachment
}

// fakeFail is a queued failure for message-list requests.
type fakeFail struct {
	status     int
	retryAfter string // "" = no Retry-After header
}

type fakeRequest struct {
	method, requestURI string
	authorization      string
	prefer             []string
}

type fakeGraph struct {
	mu      sync.Mutex
	token   string
	mailbox string
	base    string // e.g. http://127.0.0.1:1234/v1.0, set after the httptest server starts
	clock   time.Time
	seq     int

	folders  map[string]*fakeFolder
	messages map[string]*fakeMessage
	deleted  string // id of the deleteditems well-known folder

	// skipBias is added to the $skip value in nextLinks. DocListUserMessages: "it's possible that
	// even in the initial response, the $skip value is larger than the page size", so a client
	// must never derive it. issued holds every nextLink request URI handed out.
	skipBias int
	issued   map[string]int // nextLink request URI → offset

	// Injected faults (provider regressions a drift monitor must catch).
	failList         []fakeFail
	dropLastOfPage   bool // the last item of every full page is lost (off-by-one)
	truncateBodyAt   int  // >0: body content truncated to N bytes on reads
	stripAttachments bool // attachment listings return no attachments
	ignoreTextPrefer bool // Prefer outlook.body-content-type="text" not honoured (HTML returned)

	// Seed verification (VerifySeed). How soon Graph returns a created message by ID is not
	// documented (UNVERIFIED, docs/providers/m365-mail.md §7a); these knobs let tests model a
	// message that becomes readable late, a failing read, and a message lost from the mailbox.
	hiddenReads map[string]int // message ID → GET-by-ID reads still answered 404 before it shows
	failGet     []fakeFail     // queued failures for GET /messages/{id}
	beforeList  func(g *fakeGraph)

	requests []fakeRequest
}

func newFakeGraph(token, mailbox string) *fakeGraph {
	g := &fakeGraph{
		token: token, mailbox: mailbox, clock: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		folders: map[string]*fakeFolder{}, messages: map[string]*fakeMessage{}, issued: map[string]int{}, skipBias: 7,
	}
	// Well-known folder "deleteditems": "The folder items are moved to when they're deleted"
	// (https://learn.microsoft.com/graph/api/resources/mailfolder?view=graph-rest-1.0).
	g.deleted = g.newID("folder")
	g.folders[g.deleted] = &fakeFolder{id: g.deleted, name: "Deleted Items"}
	return g
}

// newID returns an opaque, deterministic ID in standard base64 so it can contain '+', '/' and
// '=' — the client must path-escape IDs. Real ID alphabets are UNVERIFIED; the doc examples
// (e.g. "AAMkAGUzY5QKjAAA=") show base64-like strings.
func (g *fakeGraph) newID(kind string) string {
	g.seq++
	h := sha256.Sum256([]byte(kind + "/" + strconv.Itoa(g.seq)))
	return "AAMk" + base64.StdEncoding.EncodeToString(h[:12])
}

func (g *fakeGraph) tick() time.Time {
	g.clock = g.clock.Add(3 * time.Second) // Graph times in doc examples are whole seconds
	return g.clock
}

func fmtTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// graphErr writes the documented error body {"error":{"code","message"}}
// (https://learn.microsoft.com/graph/errors). Specific code strings for each case are UNVERIFIED
// unless noted.
func graphErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": msg}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (g *fakeGraph) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, fakeRequest{method: r.Method, requestURI: r.RequestURI,
		authorization: r.Header.Get("Authorization"), prefer: r.Header.Values("Prefer")})
	w.Header().Set("request-id", fmt.Sprintf("00000000-0000-0000-0000-%012d", len(g.requests)))

	// Every documented request requires "Authorization: Bearer {token}". 401 means "Required
	// authentication information is either missing or not valid" (errors doc). The code string
	// InvalidAuthenticationToken is UNVERIFIED.
	if r.Header.Get("Authorization") != "Bearer "+g.token {
		graphErr(w, http.StatusUnauthorized, "InvalidAuthenticationToken", "Access token is empty or invalid.")
		return
	}
	// Split the *escaped* path so IDs containing %2F stay one segment.
	raw := strings.TrimPrefix(r.URL.EscapedPath(), "/v1.0/")
	var seg []string
	for _, s := range strings.Split(raw, "/") {
		u, err := url.PathUnescape(s)
		if err != nil {
			graphErr(w, http.StatusBadRequest, "BadRequest", "bad path")
			return
		}
		seg = append(seg, u)
	}
	if len(seg) < 3 || seg[0] != "users" {
		graphErr(w, http.StatusNotFound, "ResourceNotFound", "no route") // UNVERIFIED code
		return
	}
	if seg[1] != g.mailbox {
		graphErr(w, http.StatusNotFound, "ErrorInvalidUser", "mailbox not found") // UNVERIFIED code
		return
	}
	seg = seg[2:]
	immutable := hasPrefer(r, `IdType="ImmutableId"`)
	switch {
	case r.Method == http.MethodPost && len(seg) == 1 && seg[0] == "mailFolders":
		g.createFolder(w, r)
	case r.Method == http.MethodGet && len(seg) == 2 && seg[0] == "mailFolders":
		g.getFolder(w, seg[1])
	case r.Method == http.MethodPost && len(seg) == 3 && seg[0] == "mailFolders" && seg[2] == "messages":
		g.createMessage(w, r, seg[1])
	case r.Method == http.MethodGet && len(seg) == 3 && seg[0] == "mailFolders" && seg[2] == "messages":
		g.listMessages(w, r, seg[1])
	case len(seg) >= 2 && seg[0] == "messages":
		g.messageOp(w, r, seg[1:], immutable)
	default:
		graphErr(w, http.StatusMethodNotAllowed, "BadRequest", "unsupported by fake") // UNVERIFIED
	}
}

func hasPrefer(r *http.Request, want string) bool {
	for _, v := range r.Header.Values("Prefer") {
		for _, p := range strings.Split(v, ",") {
			if strings.TrimSpace(p) == want {
				return true
			}
		}
	}
	return false
}

// createFolder: POST /users/{id}/mailFolders {displayName, isHidden} → 201 mailFolder
// (https://learn.microsoft.com/graph/api/user-post-mailfolders?view=graph-rest-1.0). Duplicate
// display names: behaviour UNVERIFIED; the fake answers 409 (errors doc: "conflict with the
// current state") with an UNVERIFIED code.
func (g *fakeGraph) createFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DisplayName string `json:"displayName"`
		IsHidden    bool   `json:"isHidden"`
	}
	if err := strictDecode(r, &req); err != nil || req.DisplayName == "" {
		graphErr(w, http.StatusBadRequest, "ErrorInvalidRequest", "displayName required")
		return
	}
	for _, f := range g.folders {
		if f.name == req.DisplayName {
			graphErr(w, http.StatusConflict, "ErrorFolderExists", "A folder with the specified name already exists.")
			return
		}
	}
	f := &fakeFolder{id: g.newID("folder"), name: req.DisplayName}
	g.folders[f.id] = f
	g.tick()
	writeJSON(w, http.StatusCreated, g.folderJSON(f))
}

// folderJSON uses the documented mailFolder properties (resource doc and the create example).
func (g *fakeGraph) folderJSON(f *fakeFolder) map[string]any {
	return map[string]any{
		"id": f.id, "displayName": f.name, "parentFolderId": "AAMkRoot", "childFolderCount": 0,
		"unreadItemCount": 0, "totalItemCount": len(f.order), "isHidden": false,
	}
}

// getFolder: GET /users/{id}/mailFolders/{id} → 200 mailFolder
// (https://learn.microsoft.com/graph/api/mailfolder-get?view=graph-rest-1.0). totalItemCount is
// "The number of items in the mailFolder". $select is honoured loosely (all properties returned).
func (g *fakeGraph) getFolder(w http.ResponseWriter, id string) {
	f, ok := g.folders[id]
	if !ok {
		graphErr(w, http.StatusNotFound, "ErrorItemNotFound", "The specified object was not found in the store.") // UNVERIFIED code
		return
	}
	writeJSON(w, http.StatusOK, g.folderJSON(f))
}

type fakeBody struct {
	ContentType string `json:"contentType"`
	Content     string `json:"content"`
}

type fakeRecipient struct {
	EmailAddress struct {
		Name    string `json:"name,omitempty"`
		Address string `json:"address"`
	} `json:"emailAddress"`
}

type fakeMessageReq struct {
	Subject      *string          `json:"subject"`
	Body         *fakeBody        `json:"body"`
	ToRecipients *[]fakeRecipient `json:"toRecipients"`
}

// createMessage: POST /users/{id}/mailFolders/{id}/messages → 201 message
// (https://learn.microsoft.com/graph/api/mailfolder-post-messages?view=graph-rest-1.0). The page
// does not say whether the new message is a draft; user-post-messages calls the same operation
// "Create draft message" (message resource methods table), so the fake creates drafts (UNVERIFIED
// for the folder variant). Server-assigned values for drafts are UNVERIFIED and kept conservative:
// receivedDateTime = creation time, sentDateTime = null, internetMessageId set, from = the mailbox
// ("When a message is being composed, in most cases, Outlook sets the from and sender properties to
// the same signed-in user", https://learn.microsoft.com/graph/outlook-create-send-messages; which
// user that is for an app-only draft is UNVERIFIED — the fake uses the mailbox owner).
func (g *fakeGraph) createMessage(w http.ResponseWriter, r *http.Request, folderID string) {
	f, ok := g.folders[folderID]
	if !ok {
		graphErr(w, http.StatusNotFound, "ErrorItemNotFound", "The specified folder was not found.")
		return
	}
	var req fakeMessageReq
	if err := strictDecode(r, &req); err != nil {
		graphErr(w, http.StatusBadRequest, "RequestBodyRead", err.Error()) // UNVERIFIED code
		return
	}
	now := g.tick()
	m := &fakeMessage{id: g.newID("msg"), folder: f.id, created: now, modified: now, isDraft: true, bodyType: "text"}
	m.internetID = "<" + strings.TrimRight(strings.NewReplacer("+", "", "/", "").Replace(m.id), "=") + "@fake.invalid>"
	g.applyMessageReq(m, req)
	g.messages[m.id] = m
	f.order = append(f.order, m.id)
	writeJSON(w, http.StatusCreated, g.messageJSON(m, nil, true))
}

func (g *fakeGraph) applyMessageReq(m *fakeMessage, req fakeMessageReq) {
	if req.Subject != nil {
		m.subject = *req.Subject
	}
	if req.Body != nil {
		m.body = req.Body.Content
		m.bodyType = strings.ToLower(req.Body.ContentType)
		if m.bodyType == "" {
			m.bodyType = "text" // empty contentType in the doc example; UNVERIFIED default
		}
	}
	if req.ToRecipients != nil {
		m.to = nil
		for _, rc := range *req.ToRecipients {
			m.to = append(m.to, rc.EmailAddress.Address)
		}
	}
}

// renderBody returns the body as requested. Doc (outlook-create-send-messages): HTML is the
// default; Prefer: outlook.body-content-type="text" returns text and a Preference-Applied header.
// How Exchange converts stored text to HTML is UNVERIFIED; the fake HTML-escapes the text and turns
// line breaks into <br>.
func (g *fakeGraph) renderBody(m *fakeMessage, wantText bool) fakeBody {
	content := m.body
	if g.truncateBodyAt > 0 && len(content) > g.truncateBodyAt {
		content = content[:g.truncateBodyAt]
	}
	// Stored HTML is returned as stored (conversion HTML→text is UNVERIFIED and never needed: the
	// seeder stores text). Stored text is returned as text when asked for.
	if m.bodyType == "html" || wantText {
		return fakeBody{ContentType: m.bodyType, Content: content}
	}
	esc := strings.ReplaceAll(html.EscapeString(strings.ReplaceAll(content, "\r\n", "\n")), "\n", "<br>\r\n")
	return fakeBody{ContentType: "html", Content: "<html><head>\r\n<meta http-equiv=\"Content-Type\" content=\"text/html; charset=utf-8\"></head><body>\r\n" + esc + "\r\n</body></html>\r\n"}
}

// messageJSON renders documented message properties (https://learn.microsoft.com/graph/api/
// resources/message?view=graph-rest-1.0). sel = nil means all; otherwise id plus selected
// properties (the $select example in user-list-messages returns id and @odata.etag too).
func (g *fakeGraph) messageJSON(m *fakeMessage, sel map[string]bool, wantText bool) map[string]any {
	to := []map[string]any{}
	for _, a := range m.to {
		to = append(to, map[string]any{"emailAddress": map[string]any{"name": a, "address": a}})
	}
	all := map[string]any{
		"@odata.etag": "W/\"" + base64.StdEncoding.EncodeToString([]byte(fmtTime(m.modified))) + "\"",
		"id":          m.id, "createdDateTime": fmtTime(m.created), "lastModifiedDateTime": fmtTime(m.modified),
		"receivedDateTime": fmtTime(m.created), "sentDateTime": nil, "hasAttachments": len(m.attachments) > 0,
		"internetMessageId": m.internetID, "subject": m.subject, "isDraft": m.isDraft, "parentFolderId": m.folder,
		"body": g.renderBody(m, wantText), "toRecipients": to,
		"from": map[string]any{"emailAddress": map[string]any{"name": "Evidence Test", "address": g.mailbox}},
	}
	if sel == nil {
		return all
	}
	out := map[string]any{"@odata.etag": all["@odata.etag"], "id": m.id}
	for k := range sel {
		if v, ok := all[k]; ok {
			out[k] = v
		}
	}
	return out
}

// documentedMessageProps are the message properties listed on the message resource page; a
// $select outside this set is rejected (400; code UNVERIFIED).
var documentedMessageProps = map[string]bool{
	"bccRecipients": true, "body": true, "bodyPreview": true, "categories": true, "ccRecipients": true, "changeKey": true,
	"conversationId": true, "conversationIndex": true, "createdDateTime": true, "flag": true, "from": true,
	"hasAttachments": true, "id": true, "importance": true, "inferenceClassification": true, "internetMessageHeaders": true,
	"internetMessageId": true, "isDeliveryReceiptRequested": true, "isDraft": true, "isRead": true,
	"isReadReceiptRequested": true, "lastModifiedDateTime": true, "parentFolderId": true, "receivedDateTime": true,
	"replyTo": true, "sender": true, "sentDateTime": true, "subject": true, "toRecipients": true, "uniqueBody": true, "webLink": true,
}

func parseSelect(q url.Values) (map[string]bool, error) {
	v := q.Get("$select")
	if v == "" {
		return nil, nil
	}
	sel := map[string]bool{}
	for _, p := range strings.Split(v, ",") {
		if !documentedMessageProps[p] {
			return nil, fmt.Errorf("could not find a property named '%s' on type 'microsoft.graph.message'", p)
		}
		sel[p] = true
	}
	return sel, nil
}

// listMessages: GET /users/{id}/mailFolders/{id}/messages
// (https://learn.microsoft.com/graph/api/mailfolder-list-messages?view=graph-rest-1.0,
// https://learn.microsoft.com/graph/api/user-list-messages?view=graph-rest-1.0):
//   - default page size 10; $top 1..1000. Above 1000 is not documented for messages; the paging
//     doc says the size "might be ignored, it might default to the maximum ... or ... error". The
//     fake caps at 1000 (UNVERIFIED).
//   - @odata.nextLink "includes any query parameters you may have specified" and uses $skip,
//     which may exceed the page size; the fake adds skipBias and only accepts $skip values it issued.
//   - no nextLink on the last page (paging doc).
//   - default order is UNDOCUMENTED; the fake returns creation order (UNVERIFIED).
func (g *fakeGraph) listMessages(w http.ResponseWriter, r *http.Request, folderID string) {
	if g.beforeList != nil {
		g.beforeList(g)
		g.beforeList = nil
	}
	if len(g.failList) > 0 {
		f := g.failList[0]
		g.failList = g.failList[1:]
		if f.retryAfter != "" {
			w.Header().Set("Retry-After", f.retryAfter)
		}
		if f.status == http.StatusTooManyRequests {
			// Sample 429 body from https://learn.microsoft.com/graph/throttling.
			writeJSON(w, f.status, map[string]any{"error": map[string]any{
				"code": "TooManyRequests", "message": "Please retry again later.",
				"innerError": map[string]any{"code": "429", "message": "Please retry after", "status": "429"},
			}})
			return
		}
		graphErr(w, f.status, "ServiceUnavailable", "injected") // 503 may carry Retry-After (errors doc); code UNVERIFIED
		return
	}
	f, ok := g.folders[folderID]
	if !ok {
		graphErr(w, http.StatusNotFound, "ErrorItemNotFound", "The specified folder was not found.")
		return
	}
	q := r.URL.Query()
	sel, err := parseSelect(q)
	if err != nil {
		graphErr(w, http.StatusBadRequest, "RequestBroker--ParseUri", err.Error()) // UNVERIFIED code
		return
	}
	top := 10
	if v := q.Get("$top"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			graphErr(w, http.StatusBadRequest, "ErrorInvalidUrlQuery", "invalid $top") // UNVERIFIED code
			return
		}
		top = min(n, 1000)
	}
	offset := 0
	if q.Has("$skip") {
		o, ok := g.issued[r.RequestURI]
		if !ok {
			graphErr(w, http.StatusBadRequest, "ErrorInvalidUrlQuery", "$skip not from an @odata.nextLink issued by this fake")
			return
		}
		offset = o
	}
	end := min(offset+top, len(f.order))
	value := []map[string]any{}
	wantText := hasPrefer(r, `outlook.body-content-type="text"`) && !g.ignoreTextPrefer
	for i := offset; i < end; i++ {
		if g.dropLastOfPage && end-offset == top && i == end-1 {
			continue // injected regression: item silently lost at the page end
		}
		value = append(value, g.messageJSON(g.messages[f.order[i]], sel, wantText))
	}
	resp := map[string]any{
		"@odata.context": g.base + "/$metadata#users('" + g.mailbox + "')/mailFolders('" + f.id + "')/messages",
		"value":          value,
	}
	if end < len(f.order) {
		// Encoded "%24" keys: real nextLinks are opaque; their exact encoding is UNVERIFIED. The
		// client must use the URL verbatim either way.
		nq := "%24top=" + strconv.Itoa(top)
		if s := q.Get("$select"); s != "" {
			nq += "&%24select=" + url.QueryEscape(s)
		}
		nq += "&%24skip=" + strconv.Itoa(end+g.skipBias)
		path := "/v1.0/users/" + url.PathEscape(g.mailbox) + "/mailFolders/" + url.PathEscape(f.id) + "/messages"
		g.issued[path+"?"+nq] = end
		resp["@odata.nextLink"] = g.base + "/users/" + url.PathEscape(g.mailbox) + "/mailFolders/" + url.PathEscape(f.id) + "/messages?" + nq
	}
	if hasPrefer(r, `outlook.body-content-type="text"`) && !g.ignoreTextPrefer {
		w.Header().Set("Preference-Applied", `outlook.body-content-type="text"`)
	}
	writeJSON(w, http.StatusOK, resp)
}

// messageOp handles /users/{id}/messages/{id}[/...].
func (g *fakeGraph) messageOp(w http.ResponseWriter, r *http.Request, seg []string, immutable bool) {
	if r.Method == http.MethodGet && len(seg) == 1 {
		if len(g.failGet) > 0 {
			f := g.failGet[0]
			g.failGet = g.failGet[1:]
			if f.retryAfter != "" {
				w.Header().Set("Retry-After", f.retryAfter)
			}
			graphErr(w, f.status, "ServiceNotAvailable", "injected failure") // UNVERIFIED code
			return
		}
		if g.hiddenReads[seg[0]] > 0 {
			g.hiddenReads[seg[0]]--
			graphErr(w, http.StatusNotFound, "ErrorItemNotFound", "The specified object was not found in the store.") // UNVERIFIED code
			return
		}
	}
	m, ok := g.messages[seg[0]]
	if !ok {
		graphErr(w, http.StatusNotFound, "ErrorItemNotFound", "The specified object was not found in the store.") // UNVERIFIED code
		return
	}
	wantText := hasPrefer(r, `outlook.body-content-type="text"`) && !g.ignoreTextPrefer
	switch {
	case r.Method == http.MethodGet && len(seg) == 1:
		// GET /users/{id}/messages/{id} → 200 message (https://learn.microsoft.com/graph/api/message-get?view=graph-rest-1.0).
		sel, err := parseSelect(r.URL.Query())
		if err != nil {
			graphErr(w, http.StatusBadRequest, "RequestBroker--ParseUri", err.Error())
			return
		}
		if wantText {
			w.Header().Set("Preference-Applied", `outlook.body-content-type="text"`)
		}
		writeJSON(w, http.StatusOK, g.messageJSON(m, sel, wantText))
	case r.Method == http.MethodPatch && len(seg) == 1:
		// PATCH → 200 message. subject, body, toRecipients are "Updatable only if isDraft = true"
		// (https://learn.microsoft.com/graph/api/message-update?view=graph-rest-1.0). The error
		// for a non-draft is UNVERIFIED.
		var req fakeMessageReq
		if err := strictDecode(r, &req); err != nil {
			graphErr(w, http.StatusBadRequest, "RequestBodyRead", err.Error())
			return
		}
		if !m.isDraft && (req.Subject != nil || req.Body != nil || req.ToRecipients != nil) {
			graphErr(w, http.StatusBadRequest, "ErrorInvalidRequest", "property updatable only on drafts")
			return
		}
		g.applyMessageReq(m, req)
		m.modified = g.tick()
		writeJSON(w, http.StatusOK, g.messageJSON(m, nil, wantText))
	case r.Method == http.MethodDelete && len(seg) == 1:
		// DELETE → 204 No Content (https://learn.microsoft.com/graph/api/message-delete?view=graph-rest-1.0).
		// The item goes to Deleted Items per the well-known folder description (mailFolder
		// resource); that a Graph DELETE lands there, not in Recoverable Items, is UNVERIFIED.
		g.moveTo(m, g.deleted, immutable)
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && len(seg) == 2 && seg[1] == "move":
		// POST .../move {destinationId} → 201 message (https://learn.microsoft.com/graph/api/message-move?view=graph-rest-1.0).
		var req struct {
			DestinationID string `json:"destinationId"`
		}
		if err := strictDecode(r, &req); err != nil {
			graphErr(w, http.StatusBadRequest, "RequestBodyRead", err.Error())
			return
		}
		dst := req.DestinationID
		if dst == "deleteditems" { // well-known name, used in the move doc example
			dst = g.deleted
		}
		if _, ok := g.folders[dst]; !ok {
			graphErr(w, http.StatusNotFound, "ErrorItemNotFound", "destination folder not found") // UNVERIFIED
			return
		}
		g.moveTo(m, dst, immutable)
		writeJSON(w, http.StatusCreated, g.messageJSON(m, nil, wantText))
	case r.Method == http.MethodPost && len(seg) == 2 && seg[1] == "attachments":
		g.addAttachment(w, r, m)
	case r.Method == http.MethodGet && len(seg) == 2 && seg[1] == "attachments":
		// GET .../attachments → 200 {"value":[attachment...]} including contentBytes for file
		// attachments, as in the example (https://learn.microsoft.com/graph/api/message-list-attachments?view=graph-rest-1.0).
		value := []map[string]any{}
		if !g.stripAttachments {
			for _, a := range m.attachments {
				value = append(value, attachmentJSON(a, true))
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"value": value})
	case r.Method == http.MethodGet && len(seg) == 4 && seg[1] == "attachments" && seg[3] == "$value":
		// GET .../attachments/{id}/$value → raw bytes; "For a file attachment, the content type is
		// based on its original content type" (https://learn.microsoft.com/graph/api/attachment-get?view=graph-rest-1.0).
		for _, a := range m.attachments {
			if a.id == seg[2] && !g.stripAttachments {
				w.Header().Set("Content-Type", a.contentType)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(a.content)
				return
			}
		}
		graphErr(w, http.StatusNotFound, "ErrorItemNotFound", "attachment not found")
	default:
		graphErr(w, http.StatusMethodNotAllowed, "BadRequest", "unsupported by fake")
	}
}

// moveTo moves a message. Message IDs change on move unless Prefer: IdType="ImmutableId" was sent
// (message resource "id"; https://learn.microsoft.com/graph/outlook-immutable-id).
func (g *fakeGraph) moveTo(m *fakeMessage, dst string, immutable bool) {
	src := g.folders[m.folder]
	src.order = removeID(src.order, m.id)
	if !immutable {
		delete(g.messages, m.id)
		m.id = g.newID("msg")
		g.messages[m.id] = m
	}
	g.folders[dst].order = append(g.folders[dst].order, m.id)
	m.folder = dst
	m.modified = g.tick()
}

// addAttachment: POST .../attachments with a fileAttachment → 201 attachment; the operation
// "limits the size of the attachment you can add to under 3 MB"
// (https://learn.microsoft.com/graph/api/message-post-attachments?view=graph-rest-1.0). The status
// for an oversized attachment is UNVERIFIED (413 chosen from the errors doc).
func (g *fakeGraph) addAttachment(w http.ResponseWriter, r *http.Request, m *fakeMessage) {
	var req struct {
		ODataType    string `json:"@odata.type"`
		Name         string `json:"name"`
		ContentType  string `json:"contentType"`
		ContentBytes string `json:"contentBytes"`
	}
	if err := strictDecode(r, &req); err != nil {
		graphErr(w, http.StatusBadRequest, "RequestBodyRead", err.Error())
		return
	}
	if req.ODataType != "#microsoft.graph.fileAttachment" || req.Name == "" {
		graphErr(w, http.StatusBadRequest, "ErrorInvalidRequest", "fake supports fileAttachment with name only")
		return
	}
	content, err := base64.StdEncoding.DecodeString(req.ContentBytes) // "base64-encoded contents" (fileAttachment resource)
	if err != nil {
		graphErr(w, http.StatusBadRequest, "ErrorInvalidRequest", "contentBytes not base64")
		return
	}
	if len(content) >= 3*1024*1024 {
		graphErr(w, http.StatusRequestEntityTooLarge, "ErrorRequestEntityTooLarge", "attachment too large")
		return
	}
	ct := req.ContentType
	if ct == "" {
		ct = "application/octet-stream" // server-chosen type when omitted is UNVERIFIED
	}
	a := &fakeAttachment{id: g.newID("att"), name: req.Name, contentType: ct, content: content, modified: g.tick()}
	m.attachments = append(m.attachments, a)
	m.modified = a.modified
	writeJSON(w, http.StatusCreated, attachmentJSON(a, true))
}

// attachmentJSON follows the fileAttachment examples. "size" is documented as "The size in bytes
// of the attachment", but the add-attachment example returns 1008 for a few bytes, so the fake
// reports content length plus an arbitrary overhead to make sure the client never relies on it.
func attachmentJSON(a *fakeAttachment, withContent bool) map[string]any {
	out := map[string]any{
		"@odata.type": "#microsoft.graph.fileAttachment", "id": a.id, "lastModifiedDateTime": fmtTime(a.modified),
		"name": a.name, "contentType": a.contentType, "size": len(a.content) + 997, "isInline": false,
		"contentId": nil, "contentLocation": nil,
	}
	if withContent {
		out["contentBytes"] = base64.StdEncoding.EncodeToString(a.content)
	}
	return out
}

func strictDecode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 32<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func removeID(xs []string, id string) []string {
	out := xs[:0:0]
	for _, x := range xs {
		if x != id {
			out = append(out, x)
		}
	}
	return out
}

// snapshot helpers for tests.

func (g *fakeGraph) recorded() []fakeRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]fakeRequest(nil), g.requests...)
}

func (g *fakeGraph) issuedLinks() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for k := range g.issued {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (g *fakeGraph) set(f func(g *fakeGraph)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f(g)
}
