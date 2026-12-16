package gmail

// fakeGmail is a contract-test fake of the small subset of Gmail API v1 behaviour the gmail
// provider relies on. It is NOT a Gmail emulator. Every behaviour cites the documentation it is
// based on (all accessed 2026-12-15; reference pages under
// https://developers.google.com/workspace/gmail/api/reference/rest/v1/ and the v1 Discovery
// document, revision 20261210). Where the documentation is silent the behaviour is marked GUESS
// and kept conservative; every GUESS is listed in docs/providers/gmail-messages.md §9 for checking
// against a live tenant.

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"net/textproto"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type fakeLabel struct {
	id, name, typ   string
	listVis, msgVis string
}

type fakeMsg struct {
	id, threadID string
	labels       map[string]bool
	internalDate int64 // epoch ms
	historyID    uint64
	raw          []byte
	header       mail.Header
	msgID        string
	subject      string
	inReplyTo    string
}

type fakeHistory struct {
	id    uint64
	msgID string
}

// fakeFail is a queued failure for messages.list requests.
type fakeFail struct {
	status     int
	reason     string // error reason, e.g. rateLimitExceeded ("" = none)
	retryAfter string // "" = no Retry-After header
}

type fakeRequest struct {
	method, requestURI, authorization, contentType string
}

type pageCursor struct {
	query  string // canonical query of the listing the token belongs to
	offset int
}

type fakeGmail struct {
	mu      sync.Mutex
	token   string
	mailbox string
	clock   time.Time
	seq     int
	history uint64

	labels    map[string]*fakeLabel
	labelSeq  int
	messages  map[string]*fakeMsg
	order     []string                     // message IDs in insertion order
	tokens    map[string]pageCursor        // nextPageToken → cursor
	attIDs    map[string]map[string][]byte // message ID → attachmentId → content
	historyLg []fakeHistory
	minHist   uint64 // history IDs below this are "expired" (404)

	// Injected faults (provider regressions a drift monitor must catch).
	failList       []fakeFail
	dropLastOfPage bool // the last item of every full page is lost (off-by-one)
	truncateBodyAt int  // >0: text/plain part data truncated to N bytes
	stripAtts      bool // format=full drops attachment parts
	corruptAtts    bool // attachments.get returns altered bytes
	breakThreads   bool // insert ignores the requested threadId
	shiftDateHour  bool // the Date header is rendered one hour later
	labelLoss      bool // messages.get omits the user labels from labelIds
	insertIDOnly   bool // insert returns only the message id (its response fields are undocumented)

	// Seed verification (verify.go) reads with GET …/messages/{id}?format=minimal; the collector
	// reads full or raw. The seeder's minimal read (insertIDOnly fallback) happens before tests set
	// these knobs.
	failGet     []fakeFail         // queued failures for format=minimal message reads
	hiddenReads map[string]int     // message ID → number of minimal reads answered 404 first (<0: for ever)
	beforeList  func(g *fakeGmail) // called once, before the first messages.list page

	requests []fakeRequest
}

func newFakeGmail(token, mailbox string) *fakeGmail {
	g := &fakeGmail{
		token: token, mailbox: mailbox, clock: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), history: 1000,
		labels: map[string]*fakeLabel{}, messages: map[string]*fakeMsg{}, tokens: map[string]pageCursor{},
		attIDs: map[string]map[string][]byte{},
	}
	// System labels (labels guide, "System labels" table). Their IDs equal their names.
	for _, id := range []string{"INBOX", "SPAM", "TRASH", "UNREAD", "STARRED", "IMPORTANT", "SENT", "DRAFT"} {
		g.labels[id] = &fakeLabel{id: id, name: id, typ: "system"}
	}
	return g
}

// opaque returns a deterministic opaque string. Gmail ID formats are not documented (GUESS: hex
// for message/thread IDs, "Label_n" for user labels as commonly seen); the client must treat all
// IDs as opaque and escape them.
func (g *fakeGmail) opaque(kind string) string {
	g.seq++
	h := sha256.Sum256([]byte(kind + "/" + strconv.Itoa(g.seq)))
	return hex.EncodeToString(h[:8])
}

func (g *fakeGmail) nextHistory(msgID string) uint64 {
	g.history += 7 // "History IDs increase chronologically but are not contiguous" (history.list)
	g.historyLg = append(g.historyLg, fakeHistory{id: g.history, msgID: msgID})
	return g.history
}

// apiErr writes the documented error body {"error":{"errors":[{domain,reason,message}],code,
// message}} (handle-errors guide). Reasons other than those on that page are GUESSES.
func apiErr(w http.ResponseWriter, status int, reason, msg string) {
	domain := "global"
	if reason == "rateLimitExceeded" || reason == "userRateLimitExceeded" || reason == "dailyLimitExceeded" {
		domain = "usageLimits"
	}
	writeJSON(w, status, map[string]any{"error": map[string]any{
		"errors": []map[string]any{{"domain": domain, "reason": reason, "message": msg}},
		"code":   status, "message": msg,
	}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (g *fakeGmail) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, fakeRequest{method: r.Method, requestURI: r.RequestURI,
		authorization: r.Header.Get("Authorization"), contentType: r.Header.Get("Content-Type")})
	// 401 authError "Invalid Credentials" (handle-errors guide).
	if r.Header.Get("Authorization") != "Bearer "+g.token {
		apiErr(w, http.StatusUnauthorized, "authError", "Invalid Credentials")
		return
	}
	raw := r.URL.EscapedPath()
	upload := false
	switch {
	case strings.HasPrefix(raw, "/upload/gmail/v1/users/"):
		upload, raw = true, strings.TrimPrefix(raw, "/upload/gmail/v1/users/")
	case strings.HasPrefix(raw, "/gmail/v1/users/"):
		raw = strings.TrimPrefix(raw, "/gmail/v1/users/")
	default:
		apiErr(w, http.StatusNotFound, "notFound", "Not Found") // GUESS reason
		return
	}
	var seg []string
	for _, s := range strings.Split(raw, "/") {
		u, err := url.PathUnescape(s)
		if err != nil {
			apiErr(w, http.StatusBadRequest, "badRequest", "bad path")
			return
		}
		seg = append(seg, u)
	}
	// userId: "The user's email address. The special value me can be used" (all methods).
	if seg[0] != g.mailbox && seg[0] != "me" {
		apiErr(w, http.StatusForbidden, "forbidden", "Delegation denied") // GUESS status and reason
		return
	}
	seg = seg[1:]
	q := r.URL.Query()
	switch {
	case upload && r.Method == http.MethodPost && len(seg) == 1 && seg[0] == "messages":
		g.insert(w, r)
	case r.Method == http.MethodGet && len(seg) == 1 && seg[0] == "profile":
		g.profile(w)
	case r.Method == http.MethodPost && len(seg) == 1 && seg[0] == "labels":
		g.createLabel(w, r)
	case r.Method == http.MethodGet && len(seg) == 2 && seg[0] == "labels":
		g.getLabel(w, seg[1])
	case r.Method == http.MethodGet && len(seg) == 1 && seg[0] == "messages":
		g.list(w, q)
	case r.Method == http.MethodGet && len(seg) == 1 && seg[0] == "history":
		g.listHistory(w, q)
	case len(seg) >= 2 && seg[0] == "messages":
		g.messageOp(w, r, seg[1:], q)
	default:
		apiErr(w, http.StatusNotFound, "notFound", "unsupported by fake")
	}
}

// insert: POST /upload/gmail/v1/users/{u}/messages?uploadType=multipart (insert reference;
// uploads guide: multipart/related, "exactly two parts", metadata JSON first, then message/rfc822).
// internalDateSource default receivedTime (Discovery). SENT is applied when From is the user
// (labels guide). A requested threadId is honoured only when the documented criteria hold
// (threads guide): References and In-Reply-To set, Subject equal; otherwise the fake starts a new
// thread (GUESS: what Gmail does when the criteria fail is not documented).
func (g *fakeGmail) insert(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("uploadType") != "multipart" {
		apiErr(w, http.StatusBadRequest, "badRequest", "fake supports uploadType=multipart only")
		return
	}
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/related" {
		apiErr(w, http.StatusBadRequest, "badRequest", "multipart/related required")
		return
	}
	mr := multipart.NewReader(io.LimitReader(r.Body, 157286400+1<<20), params["boundary"])
	var parts [][]byte
	var types []string
	for {
		p, err := mr.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			apiErr(w, http.StatusBadRequest, "badRequest", "bad multipart body")
			return
		}
		b, _ := io.ReadAll(p)
		parts = append(parts, b)
		types = append(types, p.Header.Get("Content-Type"))
	}
	if len(parts) != 2 || !strings.HasPrefix(types[0], "application/json") || !strings.HasPrefix(types[1], "message/") {
		apiErr(w, http.StatusBadRequest, "badRequest", "expected JSON metadata then message/* media")
		return
	}
	var meta struct {
		LabelIDs []string `json:"labelIds"`
		ThreadID string   `json:"threadId"`
	}
	dec := json.NewDecoder(bytes.NewReader(parts[0]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&meta); err != nil {
		apiErr(w, http.StatusBadRequest, "badRequest", "bad metadata: "+err.Error())
		return
	}
	for _, l := range meta.LabelIDs {
		if g.labels[l] == nil {
			apiErr(w, http.StatusBadRequest, "invalidArgument", "Invalid label: "+l) // GUESS
			return
		}
	}
	rawMsg := parts[1] // the CRLF before the closing delimiter belongs to the delimiter (RFC 2046 §5.1.1)
	msg, err := mail.ReadMessage(bytes.NewReader(rawMsg))
	if err != nil {
		apiErr(w, http.StatusBadRequest, "invalidArgument", "Invalid message")
		return
	}
	src := q.Get("internalDateSource")
	if src == "" {
		src = "receivedTime"
	}
	g.clock = g.clock.Add(1237 * time.Millisecond)
	m := &fakeMsg{id: g.opaque("msg"), labels: map[string]bool{}, raw: rawMsg, header: msg.Header,
		internalDate: g.clock.UnixMilli(), msgID: strings.TrimSpace(msg.Header.Get("Message-Id")),
		subject: msg.Header.Get("Subject"), inReplyTo: strings.TrimSpace(msg.Header.Get("In-Reply-To"))}
	if src == "dateHeader" { // "Internal message time based on 'Date' header in email, when valid"
		if t, err := mail.ParseDate(msg.Header.Get("Date")); err == nil {
			m.internalDate = t.UnixMilli()
		}
	}
	for _, l := range meta.LabelIDs {
		m.labels[l] = true
	}
	if from, err := mail.ParseAddress(msg.Header.Get("From")); err == nil && from.Address == g.mailbox {
		m.labels["SENT"] = true
	}
	m.threadID = m.id // a new conversation (GUESS: thread ID equals the first message ID)
	if meta.ThreadID != "" && !g.breakThreads && g.threadAccepts(meta.ThreadID, m) {
		m.threadID = meta.ThreadID
	}
	m.historyID = g.nextHistory(m.id)
	g.messages[m.id] = m
	g.order = append(g.order, m.id)
	// GUESS: which fields insert returns; the fake returns id, threadId and labelIds.
	if g.insertIDOnly {
		writeJSON(w, http.StatusOK, map[string]any{"id": m.id})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": m.id, "threadId": m.threadID, "labelIds": sortedLabels(m)})
}

func (g *fakeGmail) threadAccepts(threadID string, m *fakeMsg) bool {
	if m.inReplyTo == "" || m.header.Get("References") == "" {
		return false
	}
	for _, id := range g.order {
		o := g.messages[id]
		if o.threadID == threadID && o.msgID == m.inReplyTo && o.subject == m.subject {
			return true
		}
	}
	return false
}

func sortedLabels(m *fakeMsg) []string {
	out := make([]string, 0, len(m.labels))
	for l := range m.labels {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// profile: GET …/profile → {emailAddress, messagesTotal, threadsTotal, historyId} (getProfile).
func (g *fakeGmail) profile(w http.ResponseWriter) {
	threads := map[string]bool{}
	for _, m := range g.messages {
		threads[m.threadID] = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"emailAddress": g.mailbox, "messagesTotal": len(g.messages),
		"threadsTotal": len(threads), "historyId": strconv.FormatUint(g.history, 10)})
}

// createLabel: POST …/labels → Label (labels.create). name, labelListVisibility and
// messageListVisibility are "required" for create (Label resource annotations). A duplicate name
// is refused with 409 (GUESS status and reason).
func (g *fakeGmail) createLabel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name                  string `json:"name"`
		LabelListVisibility   string `json:"labelListVisibility"`
		MessageListVisibility string `json:"messageListVisibility"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.Name == "" || req.LabelListVisibility == "" || req.MessageListVisibility == "" {
		apiErr(w, http.StatusBadRequest, "invalidArgument", "name, labelListVisibility and messageListVisibility are required")
		return
	}
	for _, l := range g.labels {
		if strings.EqualFold(l.name, req.Name) {
			apiErr(w, http.StatusConflict, "failedPrecondition", "Label name exists or conflicts")
			return
		}
	}
	g.labelSeq++
	l := &fakeLabel{id: "Label_" + strconv.Itoa(g.labelSeq), name: req.Name, typ: "user", listVis: req.LabelListVisibility, msgVis: req.MessageListVisibility}
	g.labels[l.id] = l
	writeJSON(w, http.StatusOK, g.labelJSON(l))
}

// labelJSON: Label resource fields. messagesTotal counts every message carrying the label,
// trashed ones included (GUESS: not documented; the provider does not rely on it).
func (g *fakeGmail) labelJSON(l *fakeLabel) map[string]any {
	total := 0
	for _, m := range g.messages {
		if m.labels[l.id] {
			total++
		}
	}
	out := map[string]any{"id": l.id, "name": l.name, "type": l.typ, "messagesTotal": total}
	if l.typ == "user" {
		out["labelListVisibility"], out["messageListVisibility"] = l.listVis, l.msgVis
	}
	return out
}

func (g *fakeGmail) getLabel(w http.ResponseWriter, id string) {
	l, ok := g.labels[id]
	if !ok {
		apiErr(w, http.StatusNotFound, "notFound", "Requested entity was not found.") // GUESS
		return
	}
	writeJSON(w, http.StatusOK, g.labelJSON(l))
}

// list: GET …/messages (messages.list):
//   - maxResults default 100, maximum 500 (a larger value is refused with 400 — GUESS);
//   - labelIds: "Only return messages with labels that match all of the specified label IDs";
//   - includeSpamTrash default false: SPAM and TRASH excluded;
//   - each message "contains only an id and a threadId";
//   - "listed in reverse chronological order (newest first)" (list guide), by internalDate;
//   - nextPageToken only when more results exist; resultSizeEstimate is an estimate (the fake
//     returns the exact count).
//
// Page tokens are opaque and only valid for the query that issued them (GUESS: conservative).
func (g *fakeGmail) list(w http.ResponseWriter, q url.Values) {
	if g.beforeList != nil && q.Get("pageToken") == "" {
		fn := g.beforeList
		g.beforeList = nil
		fn(g)
	}
	if len(g.failList) > 0 {
		f := g.failList[0]
		g.failList = g.failList[1:]
		if f.retryAfter != "" {
			w.Header().Set("Retry-After", f.retryAfter)
		}
		switch {
		case f.reason != "":
			apiErr(w, f.status, f.reason, "Rate Limit Exceeded")
		case f.status == http.StatusTooManyRequests:
			// "Too many requests: Too many concurrent requests for user." (handle-errors guide);
			// the body shape for 429 is not shown there (GUESS: standard error body, no reason).
			writeJSON(w, f.status, map[string]any{"error": map[string]any{"code": f.status,
				"message": "Too many concurrent requests for user."}})
		default:
			apiErr(w, f.status, "backendError", "Backend Error")
		}
		return
	}
	max := 100
	if v := q.Get("maxResults"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			apiErr(w, http.StatusBadRequest, "invalidArgument", "Invalid maxResults")
			return
		}
		max = n
	}
	spamTrash := q.Get("includeSpamTrash") == "true"
	want := q["labelIds"]
	var ids []string
	for i := len(g.order) - 1; i >= 0; i-- {
		m := g.messages[g.order[i]]
		if !spamTrash && (m.labels["TRASH"] || m.labels["SPAM"]) {
			continue
		}
		ok := true
		for _, l := range want {
			ok = ok && m.labels[l]
		}
		if ok {
			ids = append(ids, m.id)
		}
	}
	sort.SliceStable(ids, func(i, j int) bool { return g.messages[ids[i]].internalDate > g.messages[ids[j]].internalDate })
	qq := url.Values{"labelIds": want, "maxResults": {strconv.Itoa(max)}, "includeSpamTrash": {strconv.FormatBool(spamTrash)}}
	offset := 0
	if tok := q.Get("pageToken"); tok != "" {
		c, ok := g.tokens[tok]
		if !ok || c.query != qq.Encode() {
			apiErr(w, http.StatusBadRequest, "invalidArgument", "Invalid pageToken") // GUESS
			return
		}
		offset = c.offset
	}
	end := min(offset+max, len(ids))
	msgs := []map[string]any{}
	for i := offset; i < end; i++ {
		if g.dropLastOfPage && end-offset == max && i == end-1 {
			continue // injected regression: item silently lost at the page end
		}
		msgs = append(msgs, map[string]any{"id": ids[i], "threadId": g.messages[ids[i]].threadID})
	}
	resp := map[string]any{"resultSizeEstimate": len(ids)}
	if len(msgs) > 0 {
		resp["messages"] = msgs // GUESS: an empty page omits "messages" (proto3 JSON drops empty lists)
	}
	if end < len(ids) {
		tok := g.opaque("page")
		g.tokens[tok] = pageCursor{query: qq.Encode(), offset: end}
		resp["nextPageToken"] = tok
	}
	writeJSON(w, http.StatusOK, resp)
}

// listHistory: GET …/history?startHistoryId= (history.list). An out-of-date start ID "typically
// returns an HTTP 404"; records are returned in increasing historyId order. Paging is not
// modelled (all records fit one page in tests).
func (g *fakeGmail) listHistory(w http.ResponseWriter, q url.Values) {
	start, err := strconv.ParseUint(q.Get("startHistoryId"), 10, 64)
	if err != nil {
		apiErr(w, http.StatusBadRequest, "invalidArgument", "startHistoryId required")
		return
	}
	if start < g.minHist {
		apiErr(w, http.StatusNotFound, "notFound", "Requested entity was not found.")
		return
	}
	recs := []map[string]any{}
	for _, h := range g.historyLg {
		if h.id > start {
			recs = append(recs, map[string]any{"id": strconv.FormatUint(h.id, 10), "messages": []map[string]any{{"id": h.msgID}}})
		}
	}
	resp := map[string]any{"historyId": strconv.FormatUint(g.history, 10)}
	if len(recs) > 0 {
		resp["history"] = recs
	}
	writeJSON(w, http.StatusOK, resp)
}

// messageOp handles …/messages/{id}[/…].
func (g *fakeGmail) messageOp(w http.ResponseWriter, r *http.Request, seg []string, q url.Values) {
	m, ok := g.messages[seg[0]]
	if !ok {
		apiErr(w, http.StatusNotFound, "notFound", "Requested entity was not found.") // GUESS
		return
	}
	switch {
	case r.Method == http.MethodGet && len(seg) == 1 && q.Get("format") == "minimal" && len(g.failGet) > 0:
		f := g.failGet[0]
		g.failGet = g.failGet[1:]
		if f.retryAfter != "" {
			w.Header().Set("Retry-After", f.retryAfter)
		}
		reason := f.reason
		if reason == "" {
			reason = "backendError"
		}
		apiErr(w, f.status, reason, "injected")
	case r.Method == http.MethodGet && len(seg) == 1 && q.Get("format") == "minimal" && g.hiddenReads[m.id] != 0:
		if g.hiddenReads[m.id] > 0 {
			g.hiddenReads[m.id]--
		}
		apiErr(w, http.StatusNotFound, "notFound", "Requested entity was not found.") // GUESS, as above
	case r.Method == http.MethodGet && len(seg) == 1:
		g.get(w, m, q.Get("format"))
	case r.Method == http.MethodPost && len(seg) == 2 && seg[1] == "trash":
		// "Moves the specified message to the trash" (messages.trash). GUESS: other labels are
		// kept (the documentation does not say whether INBOX or user labels are removed).
		m.labels["TRASH"] = true
		m.historyID = g.nextHistory(m.id)
		g.writeMessage(w, m, "minimal")
	case r.Method == http.MethodPost && len(seg) == 2 && seg[1] == "untrash":
		delete(m.labels, "TRASH") // "Removes the specified message from the trash"
		m.historyID = g.nextHistory(m.id)
		g.writeMessage(w, m, "minimal")
	case r.Method == http.MethodPost && len(seg) == 2 && seg[1] == "modify":
		// ModifyMessageRequest: addLabelIds / removeLabelIds, "up to 100 labels with each update".
		var req struct {
			AddLabelIDs    []string `json:"addLabelIds"`
			RemoveLabelIDs []string `json:"removeLabelIds"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil || len(req.AddLabelIDs) > 100 || len(req.RemoveLabelIDs) > 100 {
			apiErr(w, http.StatusBadRequest, "invalidArgument", "bad modify request")
			return
		}
		for _, l := range append(append([]string{}, req.AddLabelIDs...), req.RemoveLabelIDs...) {
			if g.labels[l] == nil {
				apiErr(w, http.StatusBadRequest, "invalidArgument", "Invalid label: "+l)
				return
			}
		}
		for _, l := range req.RemoveLabelIDs {
			delete(m.labels, l)
		}
		for _, l := range req.AddLabelIDs {
			m.labels[l] = true
		}
		m.historyID = g.nextHistory(m.id)
		g.writeMessage(w, m, "minimal")
	case r.Method == http.MethodGet && len(seg) == 3 && seg[1] == "attachments":
		// GET …/messages/{messageId}/attachments/{id} → MessagePartBody {size, data}
		// (messages.attachments.get; MessagePartBody schema).
		content, ok := g.attIDs[m.id][seg[2]]
		if !ok {
			apiErr(w, http.StatusNotFound, "notFound", "Requested entity was not found.") // GUESS
			return
		}
		if g.corruptAtts && len(content) > 0 {
			content = append([]byte{content[0] ^ 0x20}, content[1:]...)
		}
		writeJSON(w, http.StatusOK, map[string]any{"size": len(content), "data": base64.URLEncoding.EncodeToString(content)})
	default:
		apiErr(w, http.StatusNotFound, "notFound", "unsupported by fake")
	}
}

// get: GET …/messages/{id}?format= (messages.get). format default full; enum minimal, full, raw,
// metadata (Discovery). Unknown formats are refused (GUESS: status 400).
func (g *fakeGmail) get(w http.ResponseWriter, m *fakeMsg, format string) {
	if format == "" {
		format = "full"
	}
	switch format {
	case "minimal", "full", "raw", "metadata":
	default:
		apiErr(w, http.StatusBadRequest, "invalidArgument", "Invalid format")
		return
	}
	g.writeMessage(w, m, format)
}

// writeMessage renders the Message resource. "raw": "The entire email message in an RFC 2822
// formatted and base64url encoded string", only with format=raw; "payload" only with full (and
// headers only with metadata). GUESSES: base64url data is padded; snippet is the first 40 bytes of
// the body; sizeEstimate is the raw length; id/threadId/labelIds/internalDate/historyId are
// present in every format.
func (g *fakeGmail) writeMessage(w http.ResponseWriter, m *fakeMsg, format string) {
	labels := sortedLabels(m)
	if g.labelLoss {
		sys := []string{}
		for _, l := range labels {
			if g.labels[l].typ == "system" {
				sys = append(sys, l)
			}
		}
		labels = sys
	}
	out := map[string]any{"id": m.id, "threadId": m.threadID, "labelIds": labels,
		"historyId": strconv.FormatUint(m.historyID, 10), "internalDate": strconv.FormatInt(m.internalDate, 10),
		"sizeEstimate": len(m.raw)}
	raw := g.rendered(m)
	switch format {
	case "raw":
		out["raw"] = base64.URLEncoding.EncodeToString(raw)
	case "full", "metadata":
		msg, _ := mail.ReadMessage(bytes.NewReader(raw))
		body, _ := io.ReadAll(msg.Body)
		p := g.part(m, textproto.MIMEHeader(msg.Header), body, "")
		if format == "metadata" {
			p = map[string]any{"headers": p["headers"]}
		}
		out["payload"] = p
		out["snippet"] = ""
	}
	writeJSON(w, http.StatusOK, out)
}

// rendered returns the stored message, with the injected Date shift applied.
func (g *fakeGmail) rendered(m *fakeMsg) []byte {
	if !g.shiftDateHour {
		return m.raw
	}
	d := m.header.Get("Date")
	t, err := mail.ParseDate(d)
	if err != nil {
		return m.raw
	}
	return bytes.Replace(m.raw, []byte("Date: "+d), []byte("Date: "+t.Add(time.Hour).UTC().Format(rfc5322Date)), 1)
}

// part builds a MessagePart (MessagePart / MessagePartBody schemas). GUESSES: partId numbering
// ("" for the top-level part, "0", "1", … for children, "1.0" for grandchildren), headers sorted by
// name with RFC 2047 words left encoded, attachment content always external (attachmentId, a new
// value on every read since stability is undocumented), text bodies inline in data.
func (g *fakeGmail) part(m *fakeMsg, h textproto.MIMEHeader, body []byte, id string) map[string]any {
	names := make([]string, 0, len(h))
	for k := range h {
		names = append(names, k)
	}
	sort.Strings(names)
	hdrs := []map[string]string{}
	for _, k := range names {
		for _, v := range h[k] {
			hdrs = append(hdrs, map[string]string{"name": k, "value": v})
		}
	}
	mt, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		mt, params = "text/plain", map[string]string{}
	}
	out := map[string]any{"partId": id, "mimeType": mt, "filename": "", "headers": hdrs}
	if strings.HasPrefix(mt, "multipart/") {
		var parts []map[string]any
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for i := 0; ; i++ {
			p, err := mr.NextRawPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			sub := strconv.Itoa(i)
			if id != "" {
				sub = id + "." + sub
			}
			child := g.part(m, p.Header, b, sub)
			if g.stripAtts && child["filename"] != "" {
				continue
			}
			parts = append(parts, child)
		}
		out["body"] = map[string]any{"size": 0}
		out["parts"] = parts
		return out
	}
	content := fakeDecode(h.Get("Content-Transfer-Encoding"), body)
	name := ""
	if _, dp, err := mime.ParseMediaType(h.Get("Content-Disposition")); err == nil {
		name = dp["filename"]
	}
	if name != "" {
		out["filename"] = name
		aid := "ANGjdJ" + g.opaque("att")
		if g.attIDs[m.id] == nil {
			g.attIDs[m.id] = map[string][]byte{}
		}
		g.attIDs[m.id][aid] = content
		out["body"] = map[string]any{"attachmentId": aid, "size": len(content)}
		return out
	}
	if mt == "text/plain" && g.truncateBodyAt > 0 && len(content) > g.truncateBodyAt {
		content = content[:g.truncateBodyAt]
	}
	out["body"] = map[string]any{"size": len(content), "data": base64.URLEncoding.EncodeToString(content)}
	return out
}

func fakeDecode(cte string, body []byte) []byte {
	switch strings.ToLower(strings.TrimSpace(cte)) {
	case "base64":
		clean := strings.NewReplacer("\r", "", "\n", "").Replace(string(body))
		b, err := base64.StdEncoding.DecodeString(clean)
		if err != nil {
			return body
		}
		return b
	case "quoted-printable":
		b, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(body)))
		if err != nil {
			return body
		}
		return b
	}
	return body
}

// snapshot helpers for tests.

func (g *fakeGmail) recorded() []fakeRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]fakeRequest(nil), g.requests...)
}

func (g *fakeGmail) set(f func(g *fakeGmail)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f(g)
}

func (g *fakeGmail) String() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return fmt.Sprintf("fakeGmail{%d messages, %d labels}", len(g.messages), len(g.labels))
}
