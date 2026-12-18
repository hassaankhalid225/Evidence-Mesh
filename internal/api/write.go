package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
)

// Write endpoints (ADR-0023). Every route whose method is not GET or HEAD goes through serveWrite
// after authorize and before its handler:
//
//  1. CSRF (sessions only): a request authenticated by the session cookie must carry the
//     session's CSRF token in X-CSRF-Token (synchronizer token pattern; the token is given by
//     GET /api/v1/me) and come from one of the server's own origins (Origin, or Sec-Fetch-Site:
//     same-origin when a browser sends no Origin). A bearer token needs neither: browsers never
//     attach an Authorization header by themselves.
//  2. The audit log's fail-closed "started" entry (ADR-0021 §4): no entry, no write.
//  3. The request body: at most maxWriteBody bytes, read once, so that the idempotency
//     fingerprint and the handler see the same bytes.
//  4. Idempotency-Key (FR-API-03; draft-ietf-httpapi-idempotency-key-header-09): optional, one
//     RFC 9651 sf-string (idempotencyKey; 400 otherwise), scoped to the caller (idemScope). A key
//     seen before with the same fingerprint replays the stored response; with another fingerprint
//     it is 422; while the first request is still running it is 409. The stored result is kept in
//     this organisation's idemStore, except where the write's own durable record is the result
//     (durableIdem: a pack job, ADR-0024 §6), which the handler looks up with the same scope,
//     fingerprint rule and problems.
//
// Each handler records what it changed (auditRecord.change): the target and the SHA-256 of its
// secret-free representation before and after. That goes into the request's final audit entry.

// Problem types of the write endpoints.
const (
	// ProblemCSRF: a cookie-authenticated write without the session's CSRF token or from a
	// foreign origin (ADR-0023 §1).
	ProblemCSRF = problemBase + "csrf-refused"
	// ProblemIdempotencyKeyReused: an Idempotency-Key already used for a different request (422).
	ProblemIdempotencyKeyReused = problemBase + "idempotency-key-reused"
	// ProblemIdempotencyInProgress: the request with this Idempotency-Key is still running (409).
	ProblemIdempotencyInProgress = problemBase + "idempotency-in-progress"
	// ProblemConflict: the write conflicts with the stored state (a name that is taken, a grant
	// already revoked).
	ProblemConflict = problemBase + "conflict"
	// ProblemImmutable: a registered fixture set version offered with other content (FR-FIX-04).
	ProblemImmutable = problemBase + "immutable"
	// ProblemPreconditionFailed: If-Match names another version of the resource (412).
	ProblemPreconditionFailed = problemBase + "precondition-failed"
	// ProblemPreconditionRequired: an edit or delete without If-Match (428, RFC 6585 §3).
	ProblemPreconditionRequired = problemBase + "precondition-required"
	// ProblemUnsupportedMediaType: a write body that is not application/json (415).
	ProblemUnsupportedMediaType = problemBase + "unsupported-media-type"
	// ProblemNotConfigured: the feature's file is not configured on this server (404).
	ProblemNotConfigured = problemBase + "not-configured"
)

const (
	// maxWriteBody caps a write request's body.
	maxWriteBody = 64 << 10
	// headerCSRF carries the session's CSRF token on writes.
	headerCSRF = "X-CSRF-Token"
	// HeaderIdempotencyKey is the request header of draft-ietf-httpapi-idempotency-key-header-09
	// (https://datatracker.ietf.org/doc/html/draft-ietf-httpapi-idempotency-key-header, accessed
	// 2026-12-18), §2.1: an Item Structured Header Field (RFC 9651) whose value MUST be a String.
	HeaderIdempotencyKey = "Idempotency-Key"
	// maxIdempotencyKeyLen bounds the key's characters (the draft sets no limit; 255 is ours).
	maxIdempotencyKeyLen = 255
	// headerIdempotentReplayed marks a replayed response (our own header, not from the draft).
	headerIdempotentReplayed = "Idempotent-Replayed"
	// IdempotencyTTL is how long a key and its response are kept (ADR-0023 §3).
	IdempotencyTTL = 24 * time.Hour
	// maxIdempotencyEntries caps the keys one organisation keeps; the oldest are dropped first.
	maxIdempotencyEntries = 10000
	// maxStoredResponse caps a stored response body; a larger one is not kept for replay.
	maxStoredResponse = 256 << 10
)

// isWrite reports whether a method changes state.
func isWrite(method string) bool { return method != http.MethodGet && method != http.MethodHead }

// checkCSRF refuses a cookie-authenticated write that lacks the session's CSRF token or comes
// from a foreign origin. Writes authenticated otherwise pass.
func (o *orgServer) checkCSRF(r *http.Request) *Problem {
	id, _ := r.Context().Value(identityKey{}).(*identity)
	if id == nil || id.method != "session" {
		return nil
	}
	refuse := func(reason string) *Problem {
		o.log.Warn("write refused", "reason", reason, "subject", id.subject, "method", r.Method, "path", r.URL.Path)
		return newProblem(http.StatusForbidden, ProblemCSRF,
			"a signed-in write needs the session's CSRF token in the X-CSRF-Token header (from GET /api/v1/me) and must come from this server's own pages")
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || o.origins == nil || !o.origins[normOrigin(u.Scheme, u.Host)] {
			return refuse("foreign Origin")
		}
	} else if r.Header.Get("Sec-Fetch-Site") != "same-origin" {
		return refuse("no Origin and no Sec-Fetch-Site: same-origin")
	}
	got := r.Header.Get(headerCSRF)
	if id.csrf == "" || len(got) != len(id.csrf) || subtle.ConstantTimeCompare([]byte(got), []byte(id.csrf)) != 1 {
		return refuse("missing or wrong CSRF token")
	}
	return nil
}

// Idempotency keys.

// idempotencyKey returns the request's Idempotency-Key (the String's characters), "" when there
// is none, or a 400 problem when it is not one RFC 9651 sf-string: a DQUOTE, printable ASCII with
// `\"` and `\\` as the only escapes, a DQUOTE (RFC 9651 §3.3.3). An empty string, a repeated
// header and an unquoted value are refused too (the draft says the value MUST be a String).
func idempotencyKey(r *http.Request) (string, *Problem) {
	vals := r.Header.Values(HeaderIdempotencyKey)
	if len(vals) == 0 {
		return "", nil
	}
	bad := badRequest(`Idempotency-Key must be one Structured Field String of 1 to 255 printable ASCII characters, in double quotes, for example Idempotency-Key: "8e03978e-40d5-43e8-bc93-6894a57f9324"`)
	if len(vals) != 1 {
		return "", bad
	}
	// RFC 9651 §4.2: leading and trailing spaces of the field value are discarded.
	v := strings.Trim(vals[0], " ")
	if len(v) < 2 || v[0] != '"' || v[len(v)-1] != '"' {
		return "", bad
	}
	var out []byte
	inner := v[1 : len(v)-1]
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		switch {
		case c == '\\':
			if i+1 >= len(inner) || (inner[i+1] != '"' && inner[i+1] != '\\') {
				return "", bad
			}
			i++
			out = append(out, inner[i])
		case c == '"' || c < 0x20 || c > 0x7e:
			return "", bad
		default:
			out = append(out, c)
		}
	}
	if len(out) == 0 || len(out) > maxIdempotencyKeyLen {
		return "", bad
	}
	return string(out), nil
}

// idemScope is the caller-scoped form of an Idempotency-Key (the draft's composite key, §2.4 and
// §5): the SHA-256 of the authentication method, the subject and the key, in hex. One caller's key
// never finds another caller's result, and the key itself is never stored.
func idemScope(r *http.Request, key string) string {
	method, subject := "none", ""
	if id, _ := r.Context().Value(identityKey{}).(*identity); id != nil {
		method, subject = id.method, id.subject
	}
	sum := sha256.Sum256([]byte(method + "\x00" + subject + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

// errIdemReused is the problem for a key used before by the same caller for another request
// (draft §2.7: 422).
func errIdemReused() *Problem {
	return newProblem(http.StatusUnprocessableEntity, ProblemIdempotencyKeyReused,
		"this Idempotency-Key was already used for a different request; use a new key for a new request")
}

type idemEntry struct {
	fingerprint [32]byte
	done        bool
	expires     time.Time
	status      int
	header      http.Header
	body        []byte
	change      *auditlog.Change // the change the first request recorded (for the replay's entry)
}

// idemStore keeps one organisation's idempotency keys in memory (ADR-0023 §3: lost on restart).
type idemStore struct {
	mu      sync.Mutex
	entries map[string]*idemEntry
	order   []string // insertion order, for dropping the oldest
}

func newIdemStore() *idemStore { return &idemStore{entries: map[string]*idemEntry{}} }

// begin claims key for a request with fingerprint fp. It returns the stored entry to replay, or a
// problem, or (nil, nil) when the caller should run the request and then call finish or abandon.
func (st *idemStore) begin(key string, fp [32]byte, now time.Time) (*idemEntry, *Problem) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if e := st.entries[key]; e != nil && now.Before(e.expires) {
		switch {
		case e.fingerprint != fp:
			return nil, errIdemReused()
		case !e.done:
			return nil, newProblem(http.StatusConflict, ProblemIdempotencyInProgress,
				"the request with this Idempotency-Key is still being processed; retry it later")
		}
		return e, nil
	}
	st.prune(now)
	st.entries[key] = &idemEntry{fingerprint: fp, expires: now.Add(IdempotencyTTL)}
	st.order = append(st.order, key)
	return nil, nil
}

// prune drops expired keys and, above the cap, the oldest ones. The caller holds st.mu.
func (st *idemStore) prune(now time.Time) {
	keep := st.order[:0]
	for _, k := range st.order {
		e := st.entries[k]
		if e == nil || !now.Before(e.expires) || (len(st.entries) >= maxIdempotencyEntries && e.done) {
			delete(st.entries, k)
			continue
		}
		keep = append(keep, k)
	}
	st.order = keep
}

func (st *idemStore) finish(key string, e idemEntry) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if cur := st.entries[key]; cur != nil {
		e.fingerprint, e.expires, e.done = cur.fingerprint, cur.expires, true
		*cur = e
	}
}

// abandon forgets a key whose request did not complete (a 5xx, or a response too large to keep),
// so that a retry runs again.
func (st *idemStore) abandon(key string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.entries, key)
}

// captureWriter passes a response through and keeps a copy for the idempotency store.
type captureWriter struct {
	http.ResponseWriter
	status int
	header http.Header
	body   bytes.Buffer
	over   bool
}

func (c *captureWriter) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
		c.header = c.ResponseWriter.Header().Clone()
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *captureWriter) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.WriteHeader(http.StatusOK)
	}
	if !c.over {
		if c.body.Len()+len(b) > maxStoredResponse {
			c.over = true
		} else {
			c.body.Write(b)
		}
	}
	return c.ResponseWriter.Write(b)
}

// replayHeaders are the response headers kept for a replay.
var replayHeaders = []string{"Content-Type", "Location", headerETag}

// writeCtx is what serveWrite and a write handler tell each other: the caller-scoped
// Idempotency-Key of a durableIdem route (for the handler to look up in its own record), and a
// body to store for replay instead of the one sent (a grant's token is shown once, so its replay
// leaves the token out).
type writeCtx struct {
	idemKey    string
	replayBody []byte
}

// durableIdem are the write routes whose own durable record is the stored result of an
// Idempotency-Key: a pack job's record keeps the scoped key and the request's fingerprint for the
// job's retention, across restarts (ADR-0024 §6, ADR-0023 §3). serveWrite parses and scopes the
// key; the handler looks it up and answers a replay with the job's current state.
var durableIdem = map[string]bool{"POST /api/v1/packs/jobs": true}

type writeKey struct{}

func writeCtxFrom(r *http.Request) *writeCtx {
	wc, _ := r.Context().Value(writeKey{}).(*writeCtx)
	return wc
}

// serveWrite runs a write route's handler with CSRF, the fail-closed audit entry, the body limit
// and idempotency keys. durable: the route keeps its own idempotency record (durableIdem).
func (o *orgServer) serveWrite(w http.ResponseWriter, r *http.Request, h func(http.ResponseWriter, *http.Request) *Problem, durable bool) {
	if p := o.checkCSRF(r); p != nil {
		writeProblem(w, p)
		return
	}
	if p := o.auditBefore(r); p != nil {
		writeProblem(w, p)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWriteBody))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeProblem(w, newProblem(http.StatusRequestEntityTooLarge, ProblemBadRequest, fmt.Sprintf("the request body is larger than %d bytes", maxWriteBody)))
			return
		}
		writeProblem(w, badRequest("the request body could not be read"))
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	wc := &writeCtx{}
	r = r.WithContext(context.WithValue(r.Context(), writeKey{}, wc))
	k, p := idempotencyKey(r)
	if p != nil {
		writeProblem(w, p)
		return
	}
	if k == "" || durable {
		if k != "" {
			wc.idemKey = idemScope(r, k)
		}
		if p := h(w, r); p != nil {
			writeProblem(w, p)
		}
		return
	}
	// The key is scoped to the caller (one caller cannot replay another's response); the
	// fingerprint covers the method, the path and the exact body bytes.
	key := idemScope(r, k)
	fpIn := sha256.New()
	fmt.Fprintf(fpIn, "%s %s\n", r.Method, r.URL.Path)
	fpIn.Write(body)
	var fp [32]byte
	copy(fp[:], fpIn.Sum(nil))
	stored, p := o.idem.begin(key, fp, o.opts.Now())
	if p != nil {
		writeProblem(w, p)
		return
	}
	if stored != nil {
		if rec := auditFrom(r.Context()); rec != nil && stored.change != nil {
			// Nothing changed this time: the replay's entry names the target with equal hashes.
			after := stored.change.After
			if after == "" {
				after = stored.change.Before
			}
			rec.change = &auditlog.Change{Target: stored.change.Target, Before: after, After: after}
		}
		for k, vs := range stored.header {
			w.Header()[k] = vs
		}
		w.Header().Set(headerIdempotentReplayed, "true")
		w.WriteHeader(stored.status)
		_, _ = w.Write(stored.body)
		return
	}
	cw := &captureWriter{ResponseWriter: w}
	if p := h(cw, r); p != nil {
		writeProblem(cw, p)
	}
	if cw.status >= 500 || cw.status == 0 || cw.over {
		o.idem.abandon(key)
		return
	}
	e := idemEntry{status: cw.status, header: http.Header{}, body: cw.body.Bytes()}
	if wc.replayBody != nil {
		e.body = wc.replayBody
	}
	for _, name := range replayHeaders {
		if v := cw.header.Get(name); v != "" {
			e.header.Set(name, v)
		}
	}
	if rec := auditFrom(r.Context()); rec != nil && rec.change != nil {
		c := *rec.change
		e.change = &c
	}
	o.idem.finish(key, e)
}

// decodeJSONBody parses a write's JSON body strictly into v: Content-Type application/json, known
// fields only, one value and nothing after it.
func decodeJSONBody(r *http.Request, v any) *Problem {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != mediaJSON {
		return newProblem(http.StatusUnsupportedMediaType, ProblemUnsupportedMediaType, "the request body must be application/json")
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return badRequest("the request body is not valid JSON for this endpoint: " + jsonErrText(err))
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return badRequest("the request body has data after the JSON value")
	}
	return nil
}

// jsonErrText is a decoding error's text without any of the input (the input may hold a secret).
func jsonErrText(err error) string {
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	switch {
	case errors.As(err, &se):
		return fmt.Sprintf("syntax error at byte %d", se.Offset)
	case errors.As(err, &te):
		return fmt.Sprintf("field %q has the wrong type", te.Field)
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		return strings.TrimPrefix(err.Error(), "json: ")
	case errors.Is(err, io.EOF):
		return "empty body"
	}
	return "malformed"
}

// stateHash is the SHA-256 of v's RFC 8785 canonical JSON, as "sha256:<hex>": the before/after
// hash of a change and, quoted without the prefix, a resource's entity tag. v must be the
// resource's secret-free representation.
func stateHash(v any) (string, error) {
	b, err := canon.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// etagFromHash turns a state hash into a strong entity tag.
func etagFromHash(h string) string { return `"` + strings.TrimPrefix(h, "sha256:") + `"` }

// checkIfMatch enforces optimistic concurrency on an edit or a delete (RFC 9110 §13.1.1): the
// request must carry If-Match (428 otherwise, RFC 6585 §3), and it must name the current version
// (412 otherwise). "*" matches any current version.
func checkIfMatch(r *http.Request, current string) *Problem {
	if len(r.Header.Values("If-Match")) == 0 {
		return newProblem(http.StatusPreconditionRequired, ProblemPreconditionRequired,
			"this edit needs an If-Match header with the resource's ETag (read it with GET first), so that a concurrent change is not overwritten")
	}
	if !ifMatchHolds(r, current) {
		return newProblem(http.StatusPreconditionFailed, ProblemPreconditionFailed,
			"the resource has changed since you read it (If-Match does not name its current ETag); read it again and retry")
	}
	return nil
}

// ifMatchHolds reports whether the request's If-Match names current or is "*" (RFC 9110
// §13.1.1, strong comparison: a weak tag W/"…" never matches). The one comparison every write
// with If-Match uses: alert routes (required, checkIfMatch) and period-pack jobs (optional, the
// preview's ETag, ADR-0024 §6).
func ifMatchHolds(r *http.Request, current string) bool {
	for _, line := range r.Header.Values("If-Match") {
		for _, t := range strings.Split(line, ",") {
			t = strings.TrimSpace(t)
			if t == "*" || t == current {
				return true
			}
		}
	}
	return false
}

// setChange records a write's change for the request's audit entry.
func setChange(r *http.Request, target, before, after string) {
	if rec := auditFrom(r.Context()); rec != nil {
		rec.change = &auditlog.Change{Target: target, Before: before, After: after}
	}
}
