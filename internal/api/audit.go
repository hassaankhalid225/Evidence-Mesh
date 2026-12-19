package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
)

// The tamper-evident audit log (PRD FR-ADM-03, F-ADM-05, F-ADM-08; ADR-0021).
//
// Recording. serveHTTP puts an auditRecord in every request's context before anything else runs,
// and writes it as one audit entry when the response is complete: who (the identity that
// authenticated, or none), what (the route's action, method, route template and the run ID in the
// path), when, from where (the peer address and a sanitised user agent), the result (status and
// outcome) and the request ID. Refused requests are recorded too: 401, 403, 404/405 (no route:
// action request.unmatched, no route template, no path), 429 and the Host check's 403. Sign-in,
// sign-out and sign-in failures are recorded by the /auth handlers. Not recorded: the health
// check (it carries no data and no identity, and load balancers poll it every few seconds) and
// the web app's static files. Never recorded: request bodies, query strings, headers other than a
// sanitised User-Agent, cookies, tokens.
//
// Which log. An entry goes to the log of the organisation the credential belongs to (ADR-0018);
// a request refused before an organisation is known (401, a failed sign-in, a public route) goes
// to the server's log: on a single-store server that is the organisation's log, on a
// multi-organisation server it is a separate log (organisation auditlog.ServerOrg) that no API
// route serves (operators read it with `emctl audit`).
//
// Failure. Entries are written after the response, so writing one can never change or leak into
// the response. A read whose entry cannot be written is logged as an error (the response was
// already sent). Fail-closed routes (every method other than GET and HEAD, and the audit routes
// themselves) write an entry with outcome "started" before the handler runs; if that write fails
// the request is refused with 503 and the handler never runs. Sign-out is never refused: ending a
// session must always work.

// ProblemAuditUnavailable: the audit log cannot record the request, so a fail-closed request was
// refused (503), or the audit log cannot be read; or no tree head signing key is configured for
// an export.
const ProblemAuditUnavailable = problemBase + "audit-unavailable"

// actionRE is the form of a route's audit action (auditlog's action form).
var actionRE = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)*$`)

// auditRecord collects what one request's audit entry says, as the request moves through the
// server. It is used by one goroutine (the request's) only.
type auditRecord struct {
	at        time.Time
	method    string
	requestID string
	clientIP  string
	userAgent string

	skip      bool       // health check and web app files: no entry
	org       *orgServer // the organisation the request was handed to (nil: the server log)
	id        *identity  // the authenticated caller (nil: none)
	route     string     // the matched route template ("" when none matched)
	action    string
	resources map[string]string
	change    *auditlog.Change // set by a write handler (ADR-0023 §6)

	// Set by the /auth handlers for sign-in and sign-out entries.
	subject, email string
	authMethod     string
	outcome        string // overrides the outcome derived from the status
	reason         string // a refused or failed sign-in's reason category (ADR-0025)
	authOrg        *orgServer
}

type auditKey struct{}

func auditFrom(ctx context.Context) *auditRecord {
	rec, _ := ctx.Value(auditKey{}).(*auditRecord)
	return rec
}

// newAuditRecord starts r's audit record. The time is the server's clock (Options.Now).
func (s *Server) newAuditRecord(r *http.Request) *auditRecord {
	return &auditRecord{at: s.opts.Now(), method: r.Method, requestID: requestIDFrom(r.Context()),
		clientIP: auditlog.ClientIP(r.RemoteAddr), userAgent: auditlog.SanitizeUserAgent(r.Header.Get("User-Agent")),
		action: "request.unmatched"}
}

// matched records the route a request matched, its action and the IDs its path names. Only a
// {runId} of the run ID form and a {jobId} of the job ID form are kept; anything else is
// "(invalid)" (and the handler answers 400).
func (rec *auditRecord) matched(r *http.Request, pattern, action string) {
	if rec == nil {
		return
	}
	rec.route, rec.action = pattern, action
	for _, w := range pathIDs {
		if strings.Contains(pattern, "{"+w.name+"}") {
			v := r.PathValue(w.name)
			if !w.re.MatchString(v) {
				v = "(invalid)"
			}
			if rec.resources == nil {
				rec.resources = map[string]string{}
			}
			rec.resources[w.name] = v
		}
	}
	// The names the write routes take (ADR-0023): an alert route, a grant, a fixture set and its
	// version. A value is kept only in its expected form and when nothing in it looks like a
	// credential; anything else is "(invalid)".
	for _, k := range []string{"name", "version"} {
		if !strings.Contains(pattern, "{"+k+"}") {
			continue
		}
		v := r.PathValue(k)
		if !auditNameRE.MatchString(v) || auditlog.SanitizeUserAgent(v) != v || tokenLikeRE.MatchString(v) {
			v = "(invalid)"
		}
		if rec.resources == nil {
			rec.resources = map[string]string{}
		}
		rec.resources[k] = v
	}
}

var (
	auditNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	tokenLikeRE = regexp.MustCompile(`(?i)^em[ta]_`)
)

// pathIDs are the path wildcards the audit log records, with the form a value must have.
var pathIDs = []struct {
	name string
	re   *regexp.Regexp
}{{"runId", runIDRE}, {"jobId", jobIDRE}}

// auditUnauthenticated records, for a request refused before it reached an organisation (no or a
// bad credential), the route it would have matched: every organisation has the same route table,
// so the first one's mux answers which. The run ID is taken from the path segment the route's
// {runId} stands at (r.PathValue is only set once a mux serves the request).
func (s *Server) auditUnauthenticated(rec *auditRecord, r *http.Request) {
	if rec == nil {
		return
	}
	_, key := s.orgs[0].mux.Handler(r)
	for _, rt := range s.routes {
		if rt.Method+" "+rt.Pattern != key {
			continue
		}
		rec.route, rec.action = rt.Pattern, rt.Action
		segs := strings.Split(r.URL.Path, "/")
		for _, w := range pathIDs {
			i := strings.Index(rt.Pattern, "{"+w.name+"}")
			if i < 0 {
				continue
			}
			idx := strings.Count(rt.Pattern[:i], "/")
			v := ""
			if idx < len(segs) {
				v = segs[idx]
			}
			if !w.re.MatchString(v) {
				v = "(invalid)"
			}
			if rec.resources == nil {
				rec.resources = map[string]string{}
			}
			rec.resources[w.name] = v
		}
		return
	}
}

// entry builds the audit entry for status.
func (rec *auditRecord) entry(status int) auditlog.Entry {
	e := auditlog.Entry{Time: auditlog.FormatTime(rec.at), AuthMethod: auditlog.AuthNone, Action: rec.action,
		Method: rec.method, Route: rec.route, Resources: rec.resources, ClientIP: rec.clientIP, UserAgent: rec.userAgent,
		Status: status, Outcome: auditlog.OutcomeForStatus(status), RequestID: rec.requestID}
	if !methodTokenRE.MatchString(e.Method) {
		e.Method = "OTHER" // net/http accepts any token as a method; the log keeps a fixed form
	}
	if id := rec.id; id != nil {
		e.AuthMethod = id.method
		e.Subject = auditlog.SanitizeText(id.subject, auditlog.MaxSubject)
		e.Email = auditlog.SanitizeText(id.email, auditlog.MaxSubject)
		e.Role = string(id.role)
	}
	if rec.authMethod != "" {
		e.AuthMethod = rec.authMethod
		e.Subject = auditlog.SanitizeText(rec.subject, auditlog.MaxSubject)
		e.Email = auditlog.SanitizeText(rec.email, auditlog.MaxSubject)
	}
	if rec.outcome != "" {
		e.Outcome = rec.outcome
	}
	if rec.change != nil && status != 0 {
		c := *rec.change
		e.Change = &c
	}
	e.Reason = rec.reason
	return e
}

var methodTokenRE = regexp.MustCompile(`^[A-Z]{1,10}$`)

// target is the log the record's entry goes to.
func (s *Server) auditTarget(rec *auditRecord) *auditlog.Log {
	switch {
	case rec.authOrg != nil:
		return rec.authOrg.audit
	case rec.org != nil:
		return rec.org.audit
	default:
		return s.audit
	}
}

// writeAudit writes the request's entry once the response is complete. An error is logged, never
// sent (the response has gone).
func (s *Server) writeAudit(rec *auditRecord, lw *loggingWriter) {
	if rec == nil || rec.skip {
		return
	}
	status := lw.status
	if status == 0 {
		status = http.StatusOK
	}
	// The entry is written even when the client has gone: a fresh context with a bound.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	log := s.auditTarget(rec)
	if _, err := log.Append(ctx, rec.entry(status)); err != nil {
		s.log.Error("audit entry not written", "request_id", rec.requestID, "org", log.Org(), "action", rec.action, "status", status, "err", err)
	}
}

// failClosed reports whether a route's entry must be written before its handler runs.
func failClosed(method, pattern string) bool {
	return (method != http.MethodGet && method != http.MethodHead) || strings.HasPrefix(pattern, "/api/v1/audit")
}

// auditBefore writes a fail-closed request's "started" entry. A failure refuses the request.
func (o *orgServer) auditBefore(r *http.Request) *Problem {
	rec := auditFrom(r.Context())
	if rec == nil {
		return nil
	}
	e := rec.entry(0)
	e.Status, e.Outcome = 0, auditlog.OutcomeStarted
	if _, err := o.audit.Append(r.Context(), e); err != nil {
		o.log.Error("audit entry not written; request refused (fail closed)", "request_id", rec.requestID, "action", rec.action, "err", err)
		return newProblem(http.StatusServiceUnavailable, ProblemAuditUnavailable,
			"the audit log cannot record this request, so it was not carried out; try again later or ask the server's operator")
	}
	return nil
}

// Audit read API.

const (
	defaultAuditLimit = 100
	maxAuditLimit     = 500
)

// AuditPage is one page of GET /api/v1/audit: the newest entries first.
type AuditPage struct {
	Organisation string           `json:"organisation"`
	TreeSize     int64            `json:"treeSize"`
	Entries      []auditlog.Entry `json:"entries"`
	// NextCursor is the cursor parameter for the next (older) page; absent on the last page.
	NextCursor string `json:"nextCursor,omitempty"`
	// Signing says whether GET /api/v1/audit/export can sign a tree head on this server.
	Signing bool `json:"signing"`
}

var auditSubjectRE = regexp.MustCompile(`^[\x20-\x7e]{1,256}$`)

func parseAuditTime(name, v string) (time.Time, *Problem) {
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, badRequest(name + " must be an RFC 3339 time")
	}
	return t, nil
}

func (o *orgServer) handleAudit(w http.ResponseWriter, r *http.Request) *Problem {
	q, p := query(r, "limit", "cursor", "subject", "action", "outcome", "from", "to")
	if p != nil {
		return p
	}
	f := auditlog.Filter{Subject: q.Get("subject"), Action: q.Get("action"), Outcome: q.Get("outcome")}
	switch {
	case f.Subject != "" && !auditSubjectRE.MatchString(f.Subject):
		return badRequest("subject must be printable ASCII")
	case f.Action != "" && !actionRE.MatchString(strings.TrimSuffix(f.Action, ".")):
		return badRequest("action must be an action name, or a prefix ending in \".\"")
	case f.Outcome != "" && !knownOutcome(f.Outcome):
		return badRequest("outcome must be one of " + strings.Join(auditlog.Outcomes, ", "))
	}
	if f.From, p = parseAuditTime("from", q.Get("from")); p != nil {
		return p
	}
	if f.To, p = parseAuditTime("to", q.Get("to")); p != nil {
		return p
	}
	limit := defaultAuditLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxAuditLimit {
			return badRequest(fmt.Sprintf("limit must be an integer from 1 to %d", maxAuditLimit))
		}
		limit = n
	}
	before := int64(-1)
	if v := q.Get("cursor"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || strconv.FormatInt(n, 10) != v {
			return badRequest("cursor must be the nextCursor of an earlier page")
		}
		before = n
	}
	entries, next, size, err := o.audit.List(r.Context(), f, before, limit)
	if err != nil {
		o.log.Error("reading the audit log", "err", err)
		return newProblem(http.StatusServiceUnavailable, ProblemAuditUnavailable, "the audit log cannot be read; see the server log")
	}
	page := AuditPage{Organisation: o.id, TreeSize: size, Entries: entries, Signing: o.opts.AuditSigner != nil}
	if next >= 0 {
		page.NextCursor = strconv.FormatInt(next, 10)
	}
	return writeJSON(w, page)
}

func knownOutcome(s string) bool {
	for _, o := range auditlog.Outcomes {
		if o == s {
			return true
		}
	}
	return false
}

// handleAuditExport serves the whole log with a tree head signed now over exactly its entries
// (auditlog.Export); `emverify audit FILE` checks it offline. The export includes this request's
// own "started" entry, so the export itself is on the record it carries.
func (o *orgServer) handleAuditExport(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	if o.opts.AuditSigner == nil {
		return newProblem(http.StatusServiceUnavailable, ProblemAuditUnavailable,
			"this server has no key to sign audit tree heads (emserver --audit-key or --audit-kms-key), so it cannot export a verifiable audit log")
	}
	x, th, err := o.audit.Export(r.Context(), o.opts.AuditSigner, o.opts.Now())
	if err != nil {
		o.log.Error("exporting the audit log", "err", err)
		if errors.Is(err, auditlog.ErrCorrupt) {
			return newProblem(http.StatusServiceUnavailable, ProblemAuditUnavailable, "the stored audit log does not read back as a valid log; see the server log")
		}
		return newProblem(http.StatusServiceUnavailable, ProblemAuditUnavailable, "the audit log cannot be exported; see the server log")
	}
	b, err := auditlog.MarshalExport(x)
	if err != nil {
		return internalError()
	}
	o.log.Info("audit log exported", "entries", th.TreeSize, "root", th.RootHash, "key", o.opts.AuditSigner.KeyID())
	h := w.Header()
	h.Set("Content-Type", mediaJSON)
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="audit-%s-%d.json"`, o.id, th.TreeSize))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
	return nil
}

// auditPermissions adds audit:read to a caller whose active auditor grants include the audit log.
func auditPermissions(perms []authz.Permission, id *identity) []authz.Permission {
	for _, g := range id.grants {
		if g.AuditLog && !hasPermission(perms, authz.AuditRead) {
			return append(append([]authz.Permission{}, perms...), authz.AuditRead)
		}
	}
	return perms
}
