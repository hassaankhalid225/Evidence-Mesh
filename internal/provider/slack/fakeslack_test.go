package slack

// fakeSlack is a contract-test fake of the small subset of Slack Web API behaviour the slack
// provider relies on. It is NOT a Slack emulator. Every behaviour cites the documentation page it
// is based on (all accessed 2026-12-15; constants in catalogue.go). Where the documentation is
// silent the behaviour is marked UNVERIFIED (a guess) and kept conservative; those points are
// listed in docs/providers/slack-messages.md §8 for checking against a live workspace.
//
// Two listeners model two hosts: the Web API ("slack.com/api") and the file host
// ("files.slack.com"), so origin checks are exercised for real.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type fakeIdentity struct {
	user   string
	bot    bool
	scopes map[string]bool
}

type fakeEdited struct{ user, ts string }

type fakeReaction struct {
	name  string
	users []string
}

type fakeFile struct {
	id, name, title, user string
	length                int
	content               []byte
	uploaded, completed   bool
	shares                map[string][]string // channel → ts list
	created               int64
}

type fakeMsg struct {
	ts, threadTS, user, text string
	parse                    string
	edited                   *fakeEdited
	reactions                []*fakeReaction
	files                    []*fakeFile
	deleted                  bool
}

type fakeChannel struct {
	id, name          string
	private, archived bool
	members           map[string]bool
	msgs              map[string]*fakeMsg // ts → message (replies included)
	order             []string            // every ts in creation order
	repliesByThreadTS map[string][]string // parent ts → reply ts in creation order
	parentOfReplyTS   map[string]string
}

// fakeFail is a queued failure for conversations.history requests.
type fakeFail struct {
	status     int    // HTTP status; 200 means an ok=false body
	error      string // Web API error code
	retryAfter string // "" = no Retry-After header
}

type fakeRequest struct {
	host, method, path, rawQuery, authorization, contentType string
	bodyLen                                                  int
	form                                                     url.Values
}

type fakeCursor struct {
	method, channel, thread string
	before                  string // history: next page holds messages strictly older than this ts
	offset                  int    // replies: index into the reply list
}

type fakeSlack struct {
	mu       sync.Mutex
	apiBase  string // http://127.0.0.1:N/api
	fileBase string // http://127.0.0.1:M
	team     string
	clock    int64 // seconds part of the next ts
	seq      int

	tokens   map[string]fakeIdentity
	channels map[string]*fakeChannel
	files    map[string]*fakeFile
	uploads  map[string]string // upload path token → file ID
	cursors  map[string]fakeCursor

	// Account / plan behaviour.
	nonMarketplace bool // unlisted non-Marketplace app: "A maximum limit of 15" (DocHistory, DocReplies)

	// Injected faults (provider regressions a drift monitor must catch).
	failHistory      []fakeFail
	dropLastOfPage   bool // the last message of every full history page is lost
	truncateTextAt   int  // >0: message text truncated to N bytes on reads
	stripReactions   bool // reactions arrays omitted
	stripFiles       bool // files arrays omitted
	hideReplies      bool // conversations.replies returns the parent only
	dropEditFlag     bool // "edited" omitted on reads
	corruptDownloads bool // downloaded file bytes altered
	omitShares       bool // completeUploadExternal returns only {id, title} (method reference example)

	// Seed verification (verify.go). A verification read is a request by the collection bot of
	// conversations.history with latest set or of conversations.replies with oldest set: the
	// collector sets neither (it bounds history by oldest only) and the seeder reads with the user
	// token, so neither is affected.
	failVerify  []fakeFail         // queued failures for verification reads (either method)
	hiddenReads map[string]int     // ts → number of verification reads that do not return it yet
	beforeList  func(f *fakeSlack) // called once, before the first collection history page

	requests []fakeRequest
}

const (
	fakeTeam     = "T0FAKETEAM"
	fakeSeedUser = "U0SEEDUSER"
	fakeBotUser  = "U0COLLBOT"
)

func newFakeSlack(seedToken, collectToken, channelID string) *fakeSlack {
	f := &fakeSlack{
		team: fakeTeam, clock: 1765790000, // 2025-12-15, any fixed value works
		tokens: map[string]fakeIdentity{
			// User token of the dedicated test user (DocAuthTypes "User tokens represent workspace members").
			seedToken: {user: fakeSeedUser, scopes: set("chat:write", "reactions:write", "files:write", "channels:read", "channels:history", "files:read")},
			// Bot token of the collector app (DocAuthTypes "Bot token strings begin with xoxb-").
			collectToken: {user: fakeBotUser, bot: true, scopes: set("channels:history", "files:read")},
		},
		channels: map[string]*fakeChannel{}, files: map[string]*fakeFile{}, uploads: map[string]string{}, cursors: map[string]fakeCursor{},
	}
	f.addChannel(channelID, "em-evidence-test", false, false, fakeSeedUser, fakeBotUser)
	return f
}

func set(xs ...string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func (f *fakeSlack) addChannel(id, name string, private, archived bool, members ...string) {
	f.channels[id] = &fakeChannel{id: id, name: name, private: private, archived: archived, members: set(members...),
		msgs: map[string]*fakeMsg{}, repliesByThreadTS: map[string][]string{}, parentOfReplyTS: map[string]string{}}
}

// newTS returns a new message ts. Form "seconds.six digits" as in every documented example
// (DocHistory); how Slack assigns the fractional part is UNVERIFIED. The fake advances one second
// per message so ts values are strictly increasing.
func (f *fakeSlack) newTS() string {
	f.clock++
	f.seq++
	return fmt.Sprintf("%d.%06d", f.clock, 100+f.seq)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// apiErr writes {"ok":false,"error":code} (DocWebAPI "Evaluating responses"). The HTTP status of an
// ok=false response is not documented (UNVERIFIED); the fake uses 200.
func apiErr(w http.ResponseWriter, code string) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": code})
}

// methodScope is the scope each method requires (method reference "Scopes" facts).
var methodScope = map[string]string{
	"conversations.history": "channels:history", "conversations.replies": "channels:history",
	"conversations.info": "channels:read", "chat.postMessage": "chat:write", "chat.update": "chat:write",
	"chat.delete": "chat:write", "reactions.add": "reactions:write", "reactions.remove": "reactions:write",
	"files.getUploadURLExternal": "files:write", "files.completeUploadExternal": "files:write", "files.info": "files:read",
}

// methodVerb is each method's documented HTTP method ("Method Access" facts).
var methodVerb = map[string]string{
	"conversations.history": http.MethodGet, "conversations.replies": http.MethodGet, "conversations.info": http.MethodGet,
	"files.info": http.MethodGet, "chat.postMessage": http.MethodPost, "chat.update": http.MethodPost, "chat.delete": http.MethodPost,
	"reactions.add": http.MethodPost, "reactions.remove": http.MethodPost, "files.getUploadURLExternal": http.MethodPost,
	"files.completeUploadExternal": http.MethodPost,
}

func (f *fakeSlack) record(r *http.Request, body []byte, form url.Values) {
	f.requests = append(f.requests, fakeRequest{host: r.Host, method: r.Method, path: r.URL.Path, rawQuery: r.URL.RawQuery,
		authorization: r.Header.Get("Authorization"), contentType: r.Header.Get("Content-Type"), bodyLen: len(body), form: form})
}

// apiHandler serves https://slack.com/api/METHOD (DocWebAPI).
func (f *fakeSlack) apiHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		body, _ := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		form := url.Values{}
		if r.Method == http.MethodPost {
			form, _ = url.ParseQuery(string(body))
		}
		f.record(r, body, form)
		w.Header().Set("X-Slack-Req-Id", fmt.Sprintf("fake-%06d", len(f.requests)))
		method := strings.TrimPrefix(r.URL.Path, "/api/")
		verb, known := methodVerb[method]
		if !known {
			http.Error(w, "unsupported by fake", http.StatusNotFound) // unknown method response UNVERIFIED
			return
		}
		// "Starting February 17th, 2027, [GET requests with a body] return an HTTP 400" (DocGetBody).
		// The fake enforces it already.
		if r.Method == http.MethodGet && len(body) > 0 {
			http.Error(w, "GET with body", http.StatusBadRequest)
			return
		}
		if r.Method != verb {
			http.Error(w, "fake accepts only the documented HTTP method", http.StatusMethodNotAllowed) // UNVERIFIED
			return
		}
		if r.Method == http.MethodPost && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
			apiErr(w, "invalid_post_type") // documented error code
			return
		}
		// "Tokens cannot be sent as a query parameter" (DocWebAPI).
		if r.URL.Query().Has("token") || form.Has("token") {
			apiErr(w, "invalid_auth")
			return
		}
		auth := r.Header.Get("Authorization")
		if auth == "" {
			apiErr(w, "not_authed") // "No authentication token provided."
			return
		}
		id, ok := f.tokens[strings.TrimPrefix(auth, "Bearer ")]
		if !ok || !strings.HasPrefix(auth, "Bearer ") {
			apiErr(w, "invalid_auth")
			return
		}
		// "a x-oauth-scopes HTTP header will be returned with every response" (DocInstallingOAuth);
		// the documented example is comma-separated without spaces.
		w.Header().Set("X-Oauth-Scopes", strings.Join(slices.Sorted(maps.Keys(id.scopes)), ","))
		if !id.scopes[methodScope[method]] {
			apiErr(w, "missing_scope")
			return
		}
		args := r.URL.Query()
		if r.Method == http.MethodPost {
			args = form
		}
		switch method {
		case "conversations.history":
			f.history(w, id, args)
		case "conversations.replies":
			f.replies(w, id, args)
		case "conversations.info":
			f.info(w, args)
		case "chat.postMessage":
			f.postMessage(w, id, args)
		case "chat.update":
			f.update(w, id, args)
		case "chat.delete":
			f.delete(w, id, args)
		case "reactions.add":
			f.reactionsAdd(w, id, args)
		case "reactions.remove":
			f.reactionsRemove(w, id, args)
		case "files.getUploadURLExternal":
			f.getUploadURL(w, args)
		case "files.completeUploadExternal":
			f.completeUpload(w, id, args)
		case "files.info":
			f.filesInfo(w, args)
		}
	})
}

// fileHandler serves the file host: upload URLs and url_private[_download].
func (f *fakeSlack) fileHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		body, _ := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		f.record(r, body, nil)
		switch {
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/upload/v1/"):
			// Step 2 of the upload flow: POST raw bytes; "Slack will return HTTP 200 if the upload
			// is successful" (DocGetUploadURL); the example response body is "OK - 12"
			// (DocWorkingWithFiles). A length different from the declared one is rejected by the
			// fake (UNVERIFIED: real behaviour not documented).
			fid, ok := f.uploads[strings.TrimPrefix(r.URL.Path, "/upload/v1/")]
			if !ok {
				http.Error(w, "unknown upload", http.StatusNotFound)
				return
			}
			ff := f.files[fid]
			if len(body) != ff.length {
				http.Error(w, "length mismatch", http.StatusBadRequest)
				return
			}
			ff.content, ff.uploaded = body, true
			w.Header().Set("Content-Type", "text/plain")
			_, _ = fmt.Fprintf(w, "OK - %d", len(body))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/files-pri/"):
			// Download: "send a GET request to the file's url_private or url_private_download with
			// your token in an Authorization: Bearer header. The token needs the files:read scope"
			// (DocWorkingWithFiles). The status for a missing or wrong token is UNVERIFIED (403 here).
			id, ok := f.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
			if !ok || !id.scopes["files:read"] {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/files-pri/"), "/")
			fid := strings.TrimPrefix(parts[0], f.team+"-")
			ff, ok := f.files[fid]
			if !ok || !ff.completed {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			content := append([]byte(nil), ff.content...)
			if f.corruptDownloads && len(content) > 0 {
				content[0] ^= 0x20
			}
			w.Header().Set("Content-Type", fakeMime(ff.name))
			_, _ = w.Write(content)
		default:
			http.Error(w, "unsupported by fake", http.StatusNotFound)
		}
	})
}

// fakeMime: the mimetype Slack derives for an upload is UNVERIFIED (the upload request carries
// application/octet-stream); the fake derives it from the extension.
func fakeMime(name string) string {
	switch path.Ext(name) {
	case ".csv":
		return "text/csv"
	case ".txt":
		return "text/plain"
	}
	return "application/octet-stream"
}

func (f *fakeSlack) channel(w http.ResponseWriter, id string) *fakeChannel {
	ch, ok := f.channels[id]
	if !ok {
		apiErr(w, "channel_not_found")
		return nil
	}
	return ch
}

// info: conversations.info → {ok, channel:{id, name, is_channel, is_private, is_archived, …}}
// (DocConversationInfo example).
func (f *fakeSlack) info(w http.ResponseWriter, args url.Values) {
	ch := f.channel(w, args.Get("channel"))
	if ch == nil {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "channel": map[string]any{
		"id": ch.id, "name": ch.name, "is_channel": true, "is_group": false, "is_im": false, "is_mpim": false,
		"is_private": ch.private, "is_archived": ch.archived, "is_general": false, "created": 1654868334,
	}})
}

// canPost: bot tokens reach "Any conversation the relevant bot is a member of" (DocHistory usage
// table) and new apps "do not begin life with the ability to post in all public channels"
// (DocPostMessage). The fake requires membership for every write (conservative).
func (f *fakeSlack) canPost(w http.ResponseWriter, ch *fakeChannel, id fakeIdentity) bool {
	if ch.archived {
		apiErr(w, "is_archived")
		return false
	}
	if !ch.members[id.user] {
		apiErr(w, "not_in_channel")
		return false
	}
	return true
}

// postMessage: chat.postMessage → {ok, channel, ts, message} (DocPostMessage). text is stored as
// sent; how Slack stores entity-escaped text is UNVERIFIED (the fake keeps the entities and returns
// them unchanged). Whether the response message carries "user" for a user token is UNVERIFIED.
func (f *fakeSlack) postMessage(w http.ResponseWriter, id fakeIdentity, args url.Values) {
	ch := f.channel(w, args.Get("channel"))
	if ch == nil || !f.canPost(w, ch, id) {
		return
	}
	text := args.Get("text")
	if text == "" {
		apiErr(w, "no_text")
		return
	}
	thread := args.Get("thread_ts")
	if thread != "" {
		p, ok := ch.msgs[thread]
		if !ok || p.deleted {
			apiErr(w, "thread_not_found") // UNVERIFIED code for chat.postMessage
			return
		}
		if p.threadTS != "" && p.threadTS != p.ts {
			apiErr(w, "cannot_reply_to_message") // UNVERIFIED: a reply's ts as thread_ts
			return
		}
	}
	m := &fakeMsg{ts: f.newTS(), user: id.user, text: text, parse: args.Get("parse")}
	f.store(ch, m, thread)
	out := map[string]any{"type": "message", "user": m.user, "text": m.text, "ts": m.ts}
	if thread != "" {
		out["thread_ts"] = thread
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "channel": ch.id, "ts": m.ts, "message": out})
}

func (f *fakeSlack) store(ch *fakeChannel, m *fakeMsg, thread string) {
	if thread != "" {
		m.threadTS = thread
		ch.msgs[thread].threadTS = thread // "If they are equal, the message is a parent message"
		ch.repliesByThreadTS[thread] = append(ch.repliesByThreadTS[thread], m.ts)
		ch.parentOfReplyTS[m.ts] = thread
	}
	ch.msgs[m.ts] = m
	ch.order = append(ch.order, m.ts)
}

func (f *fakeSlack) liveMsg(w http.ResponseWriter, ch *fakeChannel, ts string) *fakeMsg {
	m, ok := ch.msgs[ts]
	if !ok || m.deleted {
		apiErr(w, "message_not_found")
		return nil
	}
	return m
}

// update: chat.update. "Only messages posted by the authenticated user are able to be updated"
// (cant_update_message otherwise); parse "Defaults to client" when omitted (DocUpdate). The edited
// property {user, ts} is set as in DocMessageEvent / DocMessageChanged.
func (f *fakeSlack) update(w http.ResponseWriter, id fakeIdentity, args url.Values) {
	ch := f.channel(w, args.Get("channel"))
	if ch == nil {
		return
	}
	m := f.liveMsg(w, ch, args.Get("ts"))
	if m == nil {
		return
	}
	if m.user != id.user {
		apiErr(w, "cant_update_message")
		return
	}
	if args.Get("text") == "" {
		apiErr(w, "no_text")
		return
	}
	m.text = args.Get("text")
	m.parse = args.Get("parse")
	if m.parse == "" {
		m.parse = "client"
	}
	m.edited = &fakeEdited{user: id.user, ts: f.newTS()}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "channel": ch.id, "ts": m.ts, "text": m.text,
		"message": map[string]any{"text": m.text, "user": m.user}})
}

// delete: chat.delete. With a user token it "may only delete messages that user themselves can
// delete" (DocDelete; the fake allows own messages only). "The original message will no longer
// return in history calls" (DocMessageDeleted). Deleting a thread parent that has replies is
// UNVERIFIED (tombstone or not): the fake refuses so no test can depend on a guess.
func (f *fakeSlack) delete(w http.ResponseWriter, id fakeIdentity, args url.Values) {
	ch := f.channel(w, args.Get("channel"))
	if ch == nil {
		return
	}
	m := f.liveMsg(w, ch, args.Get("ts"))
	if m == nil {
		return
	}
	if m.user != id.user {
		apiErr(w, "cant_delete_message")
		return
	}
	if m.threadTS == m.ts && len(f.liveReplies(ch, m.ts)) > 0 {
		http.Error(w, "deleting a thread parent with replies is unsupported by the fake (UNVERIFIED behaviour)", http.StatusInternalServerError)
		return
	}
	m.deleted = true
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "channel": ch.id, "ts": m.ts})
}

func (f *fakeSlack) reactionsAdd(w http.ResponseWriter, id fakeIdentity, args url.Values) {
	ch := f.channel(w, args.Get("channel"))
	if ch == nil {
		return
	}
	m := f.liveMsg(w, ch, args.Get("timestamp"))
	if m == nil {
		return
	}
	name := args.Get("name")
	if name == "" {
		apiErr(w, "invalid_name")
		return
	}
	for _, r := range m.reactions {
		if r.name == name {
			for _, u := range r.users {
				if u == id.user {
					apiErr(w, "already_reacted") // DocReactionsAdd error example
					return
				}
			}
			r.users = append(r.users, id.user)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
	}
	m.reactions = append(m.reactions, &fakeReaction{name: name, users: []string{id.user}})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (f *fakeSlack) reactionsRemove(w http.ResponseWriter, id fakeIdentity, args url.Values) {
	ch := f.channel(w, args.Get("channel"))
	if ch == nil {
		return
	}
	m := f.liveMsg(w, ch, args.Get("timestamp"))
	if m == nil {
		return
	}
	for i, r := range m.reactions {
		if r.name != args.Get("name") {
			continue
		}
		for j, u := range r.users {
			if u == id.user {
				r.users = append(r.users[:j], r.users[j+1:]...)
				if len(r.users) == 0 {
					m.reactions = append(m.reactions[:i], m.reactions[i+1:]...)
				}
				writeJSON(w, http.StatusOK, map[string]any{"ok": true})
				return
			}
		}
	}
	apiErr(w, "no_reaction") // DocReactionsRemove error example
}

// getUploadURL: files.getUploadURLExternal {filename, length} → {ok, upload_url, file_id}
// (DocGetUploadURL).
func (f *fakeSlack) getUploadURL(w http.ResponseWriter, args url.Values) {
	name, length := args.Get("filename"), args.Get("length")
	n, err := strconv.Atoi(length)
	if name == "" || length == "" {
		apiErr(w, "missing_argument")
		return
	}
	if err != nil || n < 0 {
		apiErr(w, "invalid_arguments")
		return
	}
	f.seq++
	fid := fmt.Sprintf("F0FAKE%04d", f.seq)
	tok := base64.RawURLEncoding.EncodeToString([]byte("upload-" + fid))
	f.files[fid] = &fakeFile{id: fid, name: name, length: n, shares: map[string][]string{}}
	f.uploads[tok] = fid
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "upload_url": f.fileBase + "/upload/v1/" + tok, "file_id": fid})
}

// completeUpload: files.completeUploadExternal {files:[{id,title}], channel_id, initial_comment}
// (DocCompleteUpload). The file is shared as a message whose text is initial_comment ("The message
// text introducing the file") and whose files array holds the file (file_share event example).
// The response follows the DocWorkingWithFiles example (full file objects with shares); with
// omitShares it follows the method reference example ({id, title} only). Whether the share is in
// the response synchronously is UNVERIFIED.
func (f *fakeSlack) completeUpload(w http.ResponseWriter, id fakeIdentity, args url.Values) {
	var list []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(args.Get("files")), &list); err != nil || len(list) == 0 {
		apiErr(w, "invalid_arguments")
		return
	}
	var files []*fakeFile
	for _, e := range list {
		ff, ok := f.files[e.ID]
		if !ok || !ff.uploaded || ff.completed {
			apiErr(w, "file_not_found")
			return
		}
		ff.title, ff.user = e.Title, id.user
		files = append(files, ff)
	}
	if cid := args.Get("channel_id"); cid != "" {
		ch := f.channel(w, cid)
		if ch == nil || !f.canPost(w, ch, id) {
			return
		}
		m := &fakeMsg{ts: f.newTS(), user: id.user, text: args.Get("initial_comment"), files: files}
		f.store(ch, m, "")
		for _, ff := range files {
			ff.shares[ch.id] = append(ff.shares[ch.id], m.ts)
		}
	}
	out := []map[string]any{}
	for _, ff := range files {
		ff.completed, ff.created = true, f.clock
		if f.omitShares {
			out = append(out, map[string]any{"id": ff.id, "title": ff.title})
		} else {
			out = append(out, f.fileJSON(ff))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "files": out})
}

func (f *fakeSlack) filesInfo(w http.ResponseWriter, args url.Values) {
	ff, ok := f.files[args.Get("file")]
	if !ok || !ff.completed {
		apiErr(w, "file_not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "file": f.fileJSON(ff)})
}

// fileJSON follows the documented file object fields (DocFileObject, DocWorkingWithFiles example).
func (f *fakeSlack) fileJSON(ff *fakeFile) map[string]any {
	shares := map[string]any{}
	var chans []string
	for ch, tss := range ff.shares {
		var list []map[string]any
		for _, ts := range tss {
			list = append(list, map[string]any{"ts": ts, "channel_name": f.channels[ch].name, "team_id": f.team,
				"share_user_id": ff.user, "reply_count": 0, "reply_users": []string{}, "reply_users_count": 0})
		}
		shares[ch] = list
		chans = append(chans, ch)
	}
	sort.Strings(chans)
	base := f.fileBase + "/files-pri/" + f.team + "-" + ff.id
	return map[string]any{
		"id": ff.id, "created": ff.created, "timestamp": ff.created, "name": ff.name, "title": ff.title,
		"mimetype": fakeMime(ff.name), "filetype": strings.TrimPrefix(path.Ext(ff.name), "."), "user": ff.user,
		"editable": false, "size": len(ff.content), "mode": "hosted", "is_external": false, "external_type": "",
		"is_public": true, "public_url_shared": false, "display_as_bot": false,
		"url_private": base + "/" + url.PathEscape(ff.name), "url_private_download": base + "/download/" + url.PathEscape(ff.name),
		"shares": map[string]any{"public": shares}, "channels": chans, "groups": []string{}, "ims": []string{},
	}
}

func (f *fakeSlack) liveReplies(ch *fakeChannel, parent string) []*fakeMsg {
	var out []*fakeMsg
	for _, ts := range ch.repliesByThreadTS[parent] {
		if m := ch.msgs[ts]; !m.deleted {
			out = append(out, m)
		}
	}
	return out
}

// msgJSON renders documented message properties: type, user, text, ts (DocHistory), thread_ts,
// reply_count, latest_reply, parent_user_id (DocReplies, DocRetrievingMessage), edited
// (DocMessageEvent), reactions [{name, users, count}] (DocReactionsGet) and files (file_share
// example). Whether history includes reply_count / latest_reply on parents is UNVERIFIED (shown in
// the replies examples only).
func (f *fakeSlack) msgJSON(ch *fakeChannel, m *fakeMsg) map[string]any {
	text := m.text
	if f.truncateTextAt > 0 && len(text) > f.truncateTextAt {
		text = text[:f.truncateTextAt]
	}
	out := map[string]any{"type": "message", "user": m.user, "text": text, "ts": m.ts, "team": f.team}
	if m.threadTS != "" {
		out["thread_ts"] = m.threadTS
		if m.threadTS == m.ts {
			reps := f.liveReplies(ch, m.ts)
			out["reply_count"] = len(reps)
			if len(reps) > 0 {
				out["latest_reply"] = reps[len(reps)-1].ts
			}
		} else {
			out["parent_user_id"] = ch.msgs[m.threadTS].user
		}
	}
	if m.edited != nil && !f.dropEditFlag {
		out["edited"] = map[string]any{"user": m.edited.user, "ts": m.edited.ts}
	}
	if len(m.reactions) > 0 && !f.stripReactions {
		var rs []map[string]any
		for _, r := range m.reactions {
			rs = append(rs, map[string]any{"name": r.name, "users": r.users, "count": len(r.users)})
		}
		out["reactions"] = rs
	}
	if len(m.files) > 0 && !f.stripFiles {
		var fs []map[string]any
		for _, ff := range m.files {
			fs = append(fs, f.fileJSON(ff))
		}
		out["files"] = fs
		out["upload"] = true
	}
	return out
}

// pageLimit applies the documented limit rules: history default 100 and "Maximum of 999", replies
// default 1000 (DocHistory, DocReplies). Above the maximum the fake caps (UNVERIFIED: "Invalid limit
// values are currently magically adjusted to something sensible", DocPagination). Unlisted
// non-Marketplace apps: "Requests for more return at most 15 messages".
func (f *fakeSlack) pageLimit(args url.Values, def, maxN int) int {
	n := def
	if v := args.Get("limit"); v != "" {
		if x, err := strconv.Atoi(v); err == nil && x > 0 {
			n = min(x, maxN)
		}
	}
	if f.nonMarketplace {
		n = min(n, 15)
	}
	return n
}

// issueCursor returns an opaque cursor. Documented cursors are base64 ("dXNlcjpVMDYxTkZUVDI=")
// and "typically end with the = character" which "must be encoded as %3D" (DocPagination); the
// fake pads its payload so every cursor ends with "=".
func (f *fakeSlack) issueCursor(c fakeCursor) string {
	f.seq++
	payload := fmt.Sprintf("next:%s:%s:%s:%d:%d", c.method, c.thread, c.before, c.offset, f.seq)
	for len(payload)%3 != 1 {
		payload += "~"
	}
	cur := base64.StdEncoding.EncodeToString([]byte(payload))
	f.cursors[cur] = c
	return cur
}

// inWindow applies oldest/latest/inclusive: "Only messages after this Unix timestamp" / "before",
// "If a message has the same timestamp as oldest or latest it will not be included ... unless
// inclusive" (DocHistory). Timestamps compare numerically (both have six fraction digits here).
func inWindow(ts string, args url.Values) bool {
	incl := args.Get("inclusive") == "true" || args.Get("inclusive") == "1"
	t, _ := strconv.ParseFloat(ts, 64)
	if o := args.Get("oldest"); o != "" {
		ov, _ := strconv.ParseFloat(o, 64)
		if t < ov || (t == ov && !incl) {
			return false
		}
	}
	if l := args.Get("latest"); l != "" {
		lv, _ := strconv.ParseFloat(l, 64)
		if t > lv || (t == lv && !incl) {
			return false
		}
	}
	return true
}

// verifyRead reports whether a request is a verification read (see failVerify).
func verifyRead(id fakeIdentity, args url.Values) bool {
	return id.bot && (args.Has("latest") || (args.Has("ts") && args.Has("oldest")))
}

// failVerifyRead writes the next queued verification failure, if any.
func (f *fakeSlack) failVerifyRead(w http.ResponseWriter, id fakeIdentity, args url.Values) bool {
	if !verifyRead(id, args) || len(f.failVerify) == 0 {
		return false
	}
	fl := f.failVerify[0]
	f.failVerify = f.failVerify[1:]
	if fl.retryAfter != "" {
		w.Header().Set("Retry-After", fl.retryAfter)
	}
	writeJSON(w, fl.status, map[string]any{"ok": false, "error": fl.error})
	return true
}

// hidden reports whether a verification read must not return ts yet, and counts the read.
func (f *fakeSlack) hidden(id fakeIdentity, args url.Values, ts string) bool {
	if !verifyRead(id, args) || f.hiddenReads[ts] == 0 {
		return false
	}
	if f.hiddenReads[ts] > 0 { // a negative count hides the message for ever
		f.hiddenReads[ts]--
	}
	return true
}

func (f *fakeSlack) readable(w http.ResponseWriter, ch *fakeChannel, id fakeIdentity) bool {
	// Bot token: "Any conversation the relevant bot is a member of"; user token: "all public
	// conversations" (DocHistory usage table).
	if id.bot && !ch.members[id.user] {
		apiErr(w, "not_in_channel")
		return false
	}
	return true
}

// history: conversations.history (DocHistory): top-level messages (replies are not included:
// "To retrieve a message from a thread, check out conversations.replies"), "The most recent
// messages in the time range are returned first", cursor pagination with next_cursor "" on the
// last page (DocPagination). has_more mirrors whether a further page exists (UNVERIFIED for the
// cursor case).
func (f *fakeSlack) history(w http.ResponseWriter, id fakeIdentity, args url.Values) {
	if f.failVerifyRead(w, id, args) {
		return
	}
	if f.beforeList != nil && id.bot && !verifyRead(id, args) && args.Get("cursor") == "" {
		fn := f.beforeList
		f.beforeList = nil
		fn(f)
	}
	if len(f.failHistory) > 0 {
		fl := f.failHistory[0]
		f.failHistory = f.failHistory[1:]
		if fl.retryAfter != "" {
			w.Header().Set("Retry-After", fl.retryAfter)
		}
		writeJSON(w, fl.status, map[string]any{"ok": false, "error": fl.error})
		return
	}
	ch := f.channel(w, args.Get("channel"))
	if ch == nil || !f.readable(w, ch, id) {
		return
	}
	limit := f.pageLimit(args, 100, 999)
	before := ""
	if c := args.Get("cursor"); c != "" {
		cur, ok := f.cursors[c]
		if !ok || cur.method != "history" || cur.channel != ch.id {
			apiErr(w, "invalid_cursor")
			return
		}
		before = cur.before
	}
	var list []*fakeMsg
	for i := len(ch.order) - 1; i >= 0; i-- {
		m := ch.msgs[ch.order[i]]
		if m.deleted || (m.threadTS != "" && m.threadTS != m.ts) || !inWindow(m.ts, args) {
			continue
		}
		if f.hidden(id, args, m.ts) {
			continue
		}
		if before != "" && m.ts >= before {
			continue
		}
		list = append(list, m)
	}
	page := list[:min(limit, len(list))]
	more := len(list) > len(page)
	msgs := []map[string]any{}
	for i, m := range page {
		if f.dropLastOfPage && more && i == len(page)-1 {
			continue // injected regression: message silently lost at the page end
		}
		msgs = append(msgs, f.msgJSON(ch, m))
	}
	next := ""
	if more {
		next = f.issueCursor(fakeCursor{method: "history", channel: ch.id, before: page[len(page)-1].ts})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "messages": msgs, "has_more": more, "pin_count": 0,
		"response_metadata": map[string]any{"next_cursor": next}})
}

// replies: conversations.replies (DocReplies, DocRetrievingMessage): "a messages array that first
// contains the parent message object, followed by ... all the threaded replies", earliest first;
// ts may be the parent or "a message in the thread"; "If no replies, just the single message
// referenced by ts will return". UNVERIFIED and chosen by the fake: the parent counts towards the
// limit and appears on the first page only; oldest/latest filter replies, not the parent.
func (f *fakeSlack) replies(w http.ResponseWriter, id fakeIdentity, args url.Values) {
	if f.failVerifyRead(w, id, args) {
		return
	}
	ch := f.channel(w, args.Get("channel"))
	if ch == nil || !f.readable(w, ch, id) {
		return
	}
	ts := args.Get("ts")
	m, ok := ch.msgs[ts]
	if !ok || m.deleted || f.hidden(id, args, ts) {
		apiErr(w, "thread_not_found")
		return
	}
	parent := m
	if p, isReply := ch.parentOfReplyTS[ts]; isReply {
		parent = ch.msgs[p]
	}
	limit := f.pageLimit(args, 1000, 1000)
	offset := 0
	if c := args.Get("cursor"); c != "" {
		cur, ok := f.cursors[c]
		if !ok || cur.method != "replies" || cur.channel != ch.id || cur.thread != parent.ts {
			apiErr(w, "invalid_cursor")
			return
		}
		offset = cur.offset
	}
	var reps []*fakeMsg
	if !f.hideReplies {
		for _, r := range f.liveReplies(ch, parent.ts) {
			if inWindow(r.ts, args) {
				reps = append(reps, r)
			}
		}
	}
	msgs := []map[string]any{}
	room := limit
	if offset == 0 {
		msgs = append(msgs, f.msgJSON(ch, parent))
		room--
	}
	end := min(offset+max(room, 0), len(reps))
	for _, r := range reps[offset:end] {
		msgs = append(msgs, f.msgJSON(ch, r))
	}
	next := ""
	if end < len(reps) {
		next = f.issueCursor(fakeCursor{method: "replies", channel: ch.id, thread: parent.ts, offset: end})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "messages": msgs, "has_more": next != "",
		"response_metadata": map[string]any{"next_cursor": next}})
}

// helpers for tests.

func (f *fakeSlack) set(fn func(f *fakeSlack)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeSlack) recorded() []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeRequest(nil), f.requests...)
}

func (f *fakeSlack) issued() map[string]bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]bool{}
	for c := range f.cursors {
		out[c] = true
	}
	return out
}
