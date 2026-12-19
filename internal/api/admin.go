package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/alert"
	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
)

// The administration endpoints (ADR-0023; PRD F-WEB-05, F-WEB-06, F-ADM-08): alert routes, auditor
// grants and a read-only view of the roles file. The fixture registry's write endpoint is in
// fixtures.go. Each organisation has its own files (ADR-0018): a handler reads and writes only its
// orgServer's.

// --- Alert routes (F-WEB-05, FR-WEB-05, FR-ALR) -------------------------------------------------

// AlertRouteMatch is a route's filter (internal/alert.Match). Empty lists match everything.
type AlertRouteMatch struct {
	Providers     []string `json:"providers"`
	EvidenceTypes []string `json:"evidenceTypes"`
	Streams       []string `json:"streams"`
	Kinds         []string `json:"kinds"`
	States        []string `json:"states"`
	MinSeverity   string   `json:"minSeverity,omitempty"`
}

// AlertRouteDestination is where a route sends alerts, without its secrets: a webhook URL is
// write-only and shown as a fingerprint and its last four characters; a chat webhook URL and a
// webhook secret live in environment variables on the server, named here.
type AlertRouteDestination struct {
	Kind string `json:"kind"` // webhook, chat or email
	// Webhook.
	URLFingerprint string `json:"urlFingerprint,omitempty"` // "sha256:" and the first 16 hex digits of the URL's SHA-256
	URLLast4       string `json:"urlLast4,omitempty"`
	SecretEnv      string `json:"secretEnv,omitempty"`
	// Chat.
	ChatFormat string `json:"chatFormat,omitempty"` // slack or teams
	URLEnv     string `json:"urlEnv,omitempty"`
	// Email.
	To []string `json:"to,omitempty"`
}

// AlertRoute is one route as the API shows it. ETag is the entity tag If-Match must name to edit or
// delete it (the SHA-256 of the rest of this object's canonical JSON).
type AlertRoute struct {
	Name        string                `json:"name"`
	Match       AlertRouteMatch       `json:"match"`
	Destination AlertRouteDestination `json:"destination"`
	ETag        string                `json:"etag,omitempty"`
}

// AlertRouteList is GET /api/v1/alerts/routes.
type AlertRouteList struct {
	Routes []AlertRoute `json:"routes"`
}

// AlertRouteInput is the body of POST /api/v1/alerts/routes and PUT /api/v1/alerts/routes/{name}.
// Exactly one of Webhook, Chat and Email. On PUT, Name must be absent or equal to the path's, and
// a webhook's URL may be left out to keep the stored one (it is write-only).
type AlertRouteInput struct {
	Name    string             `json:"name"`
	Match   AlertRouteMatch    `json:"match"`
	Webhook *AlertWebhookInput `json:"webhook"`
	Chat    *AlertChatInput    `json:"chat"`
	Email   *AlertEmailInput   `json:"email"`
}

// AlertChatInput is a Slack or Teams destination as written: the webhook URL stays in the
// server's environment variable URLEnv.
type AlertChatInput struct {
	Format string `json:"format"`
	URLEnv string `json:"urlEnv"`
}

// AlertEmailInput is an email destination as written.
type AlertEmailInput struct {
	To []string `json:"to"`
}

// AlertWebhookInput is a signed-webhook destination as written.
type AlertWebhookInput struct {
	URL       string `json:"url"`
	SecretEnv string `json:"secretEnv"`
}

// AlertTestResult is POST /api/v1/alerts/routes/{name}/test: one delivery-test alert sent to the
// route's destination (its filter bypassed), and how the destination answered.
type AlertTestResult struct {
	Route      string `json:"route"`
	AlertID    string `json:"alertId"`
	Outcome    string `json:"outcome"` // delivered or failed
	HTTPStatus int    `json:"httpStatus,omitempty"`
	ErrorClass string `json:"errorClass,omitempty"`
	Error      string `json:"error,omitempty"` // redacted: no URL, no secret
}

// alertEnvPrefix: environment variables a route written through the API may name. A caller with
// alerts:admin must not be able to point a destination at another of the server's secrets (the
// OIDC client secret, a database DSN) and have it used as a webhook URL or signing key.
const alertEnvPrefix = "EVIDENCEMESH_ALERT_"

const (
	maxWebhookURL   = 2048
	maxRecipients   = 20
	maxFilterValues = 50
)

var alertEnvRE = regexp.MustCompile(`^EVIDENCEMESH_ALERT_[A-Z0-9_]{1,100}$`)

func routeView(rt alert.Route) AlertRoute {
	m := rt.Match
	v := AlertRoute{Name: rt.Name, Match: AlertRouteMatch{Providers: nonNilStrings(m.Providers), EvidenceTypes: nonNilStrings(m.EvidenceTypes),
		Streams: nonNilStrings(m.Streams), Kinds: nonNilStrings(m.Kinds), States: nonNilStrings(m.States), MinSeverity: m.MinSeverity}}
	switch {
	case rt.Webhook != nil:
		sum := sha256.Sum256([]byte(rt.Webhook.URL))
		last := rt.Webhook.URL
		if len(last) > 4 {
			last = last[len(last)-4:]
		}
		v.Destination = AlertRouteDestination{Kind: "webhook", URLFingerprint: "sha256:" + hex.EncodeToString(sum[:8]), URLLast4: last,
			SecretEnv: rt.Webhook.SecretEnv}
	case rt.Chat != nil:
		v.Destination = AlertRouteDestination{Kind: "chat", ChatFormat: rt.Chat.Format, URLEnv: rt.Chat.URLEnv}
	case rt.Email != nil:
		v.Destination = AlertRouteDestination{Kind: "email", To: append([]string{}, rt.Email.To...)}
	}
	return v
}

// routeHash is the state hash of a route's secret-free view (the audit's before/after and the ETag).
func routeHash(rt alert.Route) string {
	h, err := stateHash(routeView(rt))
	if err != nil {
		panic(err) // strings only: cannot fail
	}
	return h
}

func routeWithETag(rt alert.Route) AlertRoute {
	v := routeView(rt)
	v.ETag = etagFromHash(routeHash(rt))
	return v
}

func (o *orgServer) routesFile() (string, *Problem) {
	if o.opts.AlertRoutesFile == "" {
		return "", newProblem(http.StatusNotFound, ProblemNotConfigured,
			"alert routes are not managed on this server (emserver --alert-routes FILE, or alertRoutes in the organisations file)")
	}
	return o.opts.AlertRoutesFile, nil
}

func (o *orgServer) readRoutes() (*alert.Routes, *Problem) {
	path, p := o.routesFile()
	if p != nil {
		return nil, p
	}
	rs, err := alert.ReadRoutesFile(path)
	if err != nil {
		o.log.Error("reading the alert routes file", "err", err)
		return nil, newProblem(http.StatusInternalServerError, ProblemInternal, "the alert routes file cannot be read; see the server log")
	}
	return rs, nil
}

func (o *orgServer) handleAlertRoutes(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	rs, p := o.readRoutes()
	if p != nil {
		return p
	}
	out := AlertRouteList{Routes: []AlertRoute{}}
	for _, rt := range rs.Routes {
		out.Routes = append(out.Routes, routeWithETag(rt))
	}
	sort.Slice(out.Routes, func(i, j int) bool { return out.Routes[i].Name < out.Routes[j].Name })
	return writeJSON(w, out)
}

func findRoute(rs *alert.Routes, name string) int {
	for i, rt := range rs.Routes {
		if rt.Name == name {
			return i
		}
	}
	return -1
}

func (o *orgServer) handleAlertRoute(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	rs, p := o.readRoutes()
	if p != nil {
		return p
	}
	i := findRoute(rs, r.PathValue("name"))
	if i < 0 {
		return notFound("no alert route of that name")
	}
	v := routeWithETag(rs.Routes[i])
	w.Header().Set(headerETag, v.ETag)
	return writeJSON(w, v)
}

// buildRoute checks an input against the API's rules (stricter than the file's: https webhooks,
// EVIDENCEMESH_ALERT_ environment variables, bounded lists) and returns the route to store. prev
// is the stored route on PUT (its webhook URL is kept when the input leaves it out).
func (o *orgServer) buildRoute(in AlertRouteInput, name string, prev *alert.Route) (alert.Route, *Problem) {
	m := in.Match
	for _, l := range [][]string{m.Providers, m.EvidenceTypes, m.Streams, m.Kinds, m.States} {
		if len(l) > maxFilterValues {
			return alert.Route{}, badRequest(fmt.Sprintf("a filter list has at most %d values", maxFilterValues))
		}
	}
	rt := alert.Route{Name: name, Match: alert.Match{Providers: m.Providers, EvidenceTypes: m.EvidenceTypes, Streams: m.Streams,
		Kinds: m.Kinds, States: m.States, MinSeverity: m.MinSeverity}}
	n := 0
	if in.Webhook != nil {
		n++
		u := in.Webhook.URL
		if u == "" && prev != nil && prev.Webhook != nil {
			u = prev.Webhook.URL // write-only: left out means "keep"
		} else if p := o.checkWebhookURL(u); p != nil {
			return alert.Route{}, p
		}
		if in.Webhook.SecretEnv != "" && !alertEnvRE.MatchString(in.Webhook.SecretEnv) {
			return alert.Route{}, badRequest("webhook.secretEnv must be an environment variable name starting with " + alertEnvPrefix)
		}
		rt.Webhook = &alert.RouteWebhook{URL: u, SecretEnv: in.Webhook.SecretEnv}
	}
	if in.Chat != nil {
		n++
		if !alertEnvRE.MatchString(in.Chat.URLEnv) {
			return alert.Route{}, badRequest("chat.urlEnv must be an environment variable name starting with " + alertEnvPrefix + " (the chat webhook URL is a credential and stays on the server)")
		}
		rt.Chat = &alert.RouteChat{Format: in.Chat.Format, URLEnv: in.Chat.URLEnv}
	}
	if in.Email != nil {
		n++
		if len(in.Email.To) == 0 || len(in.Email.To) > maxRecipients {
			return alert.Route{}, badRequest(fmt.Sprintf("email.to needs 1 to %d addresses", maxRecipients))
		}
		rt.Email = &alert.RouteEmail{To: append([]string{}, in.Email.To...)}
	}
	if n != 1 {
		return alert.Route{}, badRequest("give exactly one destination: webhook, chat or email")
	}
	// The file's own rules (name, filter values, chat format, addresses), on a file of this route alone.
	if err := (&alert.Routes{Version: alert.RoutesVersion, Routes: []alert.Route{rt}}).Check(); err != nil {
		return alert.Route{}, badRequest(sanitizeRouteErr(err, rt))
	}
	return rt, nil
}

// sanitizeRouteErr is a validation error's text with the webhook URL removed (it is a secret).
func sanitizeRouteErr(err error, rt alert.Route) string {
	s := err.Error()
	if rt.Webhook != nil && rt.Webhook.URL != "" {
		s = strings.ReplaceAll(s, rt.Webhook.URL, "[url]")
	}
	return alert.Redact(s)
}

func (o *orgServer) checkWebhookURL(u string) *Problem {
	if u == "" || len(u) > maxWebhookURL {
		return badRequest(fmt.Sprintf("webhook.url is required and at most %d characters", maxWebhookURL))
	}
	pu, err := url.Parse(u)
	if err != nil || pu.Host == "" || pu.User != nil || pu.Fragment != "" {
		return badRequest("webhook.url must be an absolute https URL without user information or fragment")
	}
	if pu.Scheme != "https" && (pu.Scheme != "http" || !o.opts.AlertAllowLoopback || !isLoopbackHost(pu.Hostname())) {
		return badRequest("webhook.url must be https (plain http only to loopback, and only with emserver --alert-allow-loopback-webhooks)")
	}
	// A host written as an address that alerts may not reach is refused now, so the caller learns
	// it at once (ADR-0023 §5a). A name is checked when a delivery resolves it (alert.Destinations).
	host := pu.Hostname()
	if strings.EqualFold(host, "localhost") && !o.opts.AlertAllowLoopback {
		return badRequest("webhook.url must not name this server (localhost); alerts go to public addresses only")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if err := alert.CheckAddr(ip, o.opts.AlertAllowLoopback); err != nil {
			return badRequest("webhook.url names a non-public address; alerts go to public addresses only (" + strings.TrimPrefix(err.Error(), "alert: ") + ")")
		}
	}
	return nil
}

func isLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func (o *orgServer) handleCreateAlertRoute(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	path, p := o.routesFile()
	if p != nil {
		return p
	}
	var in AlertRouteInput
	if p := decodeJSONBody(r, &in); p != nil {
		return p
	}
	rt, p := o.buildRoute(in, in.Name, nil)
	if p != nil {
		return p
	}
	var conflict bool
	_, err := alert.UpdateRoutesFile(path, func(rs *alert.Routes) error {
		if findRoute(rs, rt.Name) >= 0 {
			conflict = true
			return errors.New("exists")
		}
		rs.Routes = append(rs.Routes, rt)
		return nil
	})
	if conflict {
		return newProblem(http.StatusConflict, ProblemConflict, fmt.Sprintf("an alert route named %q already exists; edit it with PUT", rt.Name))
	}
	if err != nil {
		return o.routesWriteError(err, rt)
	}
	after := routeHash(rt)
	setChange(r, "alert-route:"+rt.Name, "", after)
	o.log.Info("alert route created", "route", rt.Name)
	v := routeWithETag(rt)
	h := w.Header()
	h.Set("Location", "/api/v1/alerts/routes/"+rt.Name)
	h.Set(headerETag, v.ETag)
	return writeJSONStatus(w, http.StatusCreated, v)
}

func (o *orgServer) routesWriteError(err error, rt alert.Route) *Problem {
	if strings.Contains(err.Error(), "routes:") && !errors.Is(err, os.ErrPermission) && !strings.Contains(err.Error(), "filelock") {
		// A rule of the whole file (too many routes).
		return badRequest(sanitizeRouteErr(err, rt))
	}
	o.log.Error("writing the alert routes file", "err", sanitizeRouteErr(err, rt))
	return internalError()
}

func (o *orgServer) handleUpdateAlertRoute(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	path, p := o.routesFile()
	if p != nil {
		return p
	}
	name := r.PathValue("name")
	var in AlertRouteInput
	if p := decodeJSONBody(r, &in); p != nil {
		return p
	}
	if in.Name != "" && in.Name != name {
		return badRequest("a route cannot be renamed: name in the body must be absent or equal to the path's")
	}
	var before, after string
	var stored alert.Route
	var fail *Problem
	_, err := alert.UpdateRoutesFile(path, func(rs *alert.Routes) error {
		i := findRoute(rs, name)
		if i < 0 {
			fail = notFound("no alert route of that name")
			return errors.New("not found")
		}
		before = routeHash(rs.Routes[i])
		if fail = checkIfMatch(r, etagFromHash(before)); fail != nil {
			return errors.New("precondition")
		}
		prev := rs.Routes[i]
		rt, p := o.buildRoute(in, name, &prev)
		if p != nil {
			fail = p
			return errors.New("invalid")
		}
		rs.Routes[i], stored, after = rt, rt, routeHash(rt)
		return nil
	})
	if fail != nil {
		if before != "" {
			setChange(r, "alert-route:"+name, before, before)
		}
		return fail
	}
	if err != nil {
		return o.routesWriteError(err, stored)
	}
	setChange(r, "alert-route:"+name, before, after)
	o.log.Info("alert route updated", "route", name)
	v := routeWithETag(stored)
	w.Header().Set(headerETag, v.ETag)
	return writeJSON(w, v)
}

func (o *orgServer) handleDeleteAlertRoute(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	path, p := o.routesFile()
	if p != nil {
		return p
	}
	name := r.PathValue("name")
	var before string
	var fail *Problem
	_, err := alert.UpdateRoutesFile(path, func(rs *alert.Routes) error {
		i := findRoute(rs, name)
		if i < 0 {
			fail = notFound("no alert route of that name")
			return errors.New("not found")
		}
		before = routeHash(rs.Routes[i])
		if fail = checkIfMatch(r, etagFromHash(before)); fail != nil {
			return errors.New("precondition")
		}
		rs.Routes = append(rs.Routes[:i], rs.Routes[i+1:]...)
		return nil
	})
	if fail != nil {
		if before != "" {
			setChange(r, "alert-route:"+name, before, before)
		}
		return fail
	}
	if err != nil {
		return o.routesWriteError(err, alert.Route{})
	}
	setChange(r, "alert-route:"+name, before, "")
	o.log.Info("alert route deleted", "route", name)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleTestAlertRoute sends one delivery-test alert (alert.TestAlert: kind "test", severity info,
// "Delivery test from EvidenceMesh … It carries no test result") to the route's destination, with
// one attempt and the route's filter bypassed, and records it in the store's delivery history.
func (o *orgServer) handleTestAlertRoute(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	rs, p := o.readRoutes()
	if p != nil {
		return p
	}
	name := r.PathValue("name")
	i := findRoute(rs, name)
	if i < 0 {
		return notFound("no alert route of that name")
	}
	rt := rs.Routes[i]
	h := routeHash(rt)
	setChange(r, "alert-route:"+name, h, h) // a test changes nothing; the entry names the route tested
	t := alert.TestAlert(o.opts.Now())
	res := AlertTestResult{Route: name, AlertID: t.ID, Outcome: alert.OutcomeDelivered}
	sink, why := o.routeSink(rt)
	if sink == nil {
		res.Outcome, res.ErrorClass, res.Error = alert.OutcomeFailed, "not-configured", why
		return writeJSON(w, res)
	}
	routed, err := alert.NewRouted(rt.Name, rt.Match, sink)
	if err != nil {
		return internalError()
	}
	d := &alert.Dispatcher{Sinks: []alert.Sink{routed}, History: alert.NewHistory(filepath.Join(o.store.Root, alert.FileHistory))}
	if err := d.SendTest(r.Context(), t, routed); err != nil {
		class, status, _, _ := alert.Classify(err)
		res.Outcome, res.ErrorClass, res.HTTPStatus = alert.OutcomeFailed, class, status
		res.Error = sanitizeRouteErr(err, rt)
	}
	o.log.Info("alert route delivery test", "route", name, "outcome", res.Outcome, "class", res.ErrorClass)
	return writeJSON(w, res)
}

// alertClient is the HTTP client of a test-send: public addresses only, checked when it connects
// (DNS rebinding included), no proxy, no redirect; loopback only for a URL written as loopback and
// only with --alert-allow-loopback-webhooks (alert.Destinations, ADR-0023 §5a).
func (o *orgServer) alertClient() *http.Client {
	return alert.Destinations{AllowLoopback: o.opts.AlertAllowLoopback, Lookup: o.opts.alertLookup}.Client()
}

// routeSink builds a route's destination from the server's environment, or says why it cannot.
// Email needs an SMTP server, which emserver is not configured with: email routes are tested with
// `emctl alerts --test --routes FILE`.
func (o *orgServer) routeSink(rt alert.Route) (alert.Sink, string) {
	switch {
	case rt.Webhook != nil:
		env := rt.Webhook.SecretEnv
		if env == "" {
			env = "EVIDENCEMESH_ALERT_SECRET"
		}
		secret := os.Getenv(env)
		if secret == "" {
			return nil, "the webhook's shared secret is not set on the server (environment variable " + env + ")"
		}
		wh, err := alert.NewWebhook(rt.Webhook.URL, []byte(secret), o.alertClient(), nil)
		if err != nil {
			return nil, sanitizeRouteErr(err, rt)
		}
		return wh, ""
	case rt.Chat != nil:
		u := os.Getenv(rt.Chat.URLEnv)
		if u == "" {
			return nil, "the chat webhook URL is not set on the server (environment variable " + rt.Chat.URLEnv + ")"
		}
		ch, err := alert.NewChat(rt.Chat.Format, u, o.alertClient())
		if err != nil {
			return nil, alert.Redact(strings.ReplaceAll(err.Error(), u, "[url]"))
		}
		return ch, ""
	default:
		return nil, "email routes are tested with `emctl alerts --test --routes FILE` on the server host (emserver has no SMTP settings)"
	}
}

// --- Auditor grants (F-ADM-08, FR-ADM-05) -------------------------------------------------------

// AuditorGrant is one grant as the API shows it: never a token, only whether the holder is one and
// a fingerprint of its hash.
type AuditorGrant struct {
	Name             string   `json:"name"`
	Holder           string   `json:"holder"` // subject, email or token
	Subject          string   `json:"subject,omitempty"`
	Email            string   `json:"email,omitempty"`
	TokenFingerprint string   `json:"tokenFingerprint,omitempty"` // the first 16 hex digits of the token's stored SHA-256
	Runs             []string `json:"runs"`
	AuditLog         bool     `json:"auditLog"`
	Created          string   `json:"created"`
	Expires          string   `json:"expires"`
	Revoked          string   `json:"revoked,omitempty"`
	Status           string   `json:"status"` // active, expired or revoked, at the server's clock now
}

// AuditorGrantList is GET /api/v1/grants.
type AuditorGrantList struct {
	Grants []AuditorGrant `json:"grants"`
}

// AuditorGrantInput is POST /api/v1/grants. Exactly one holder: subject, email, or token: true (a
// grant token is made and shown once in the response).
type AuditorGrantInput struct {
	Name          string   `json:"name"`
	Subject       string   `json:"subject"`
	Email         string   `json:"email"`
	Token         bool     `json:"token"`
	Runs          []string `json:"runs"`
	AuditLog      bool     `json:"auditLog"`
	ExpiresInDays int      `json:"expiresInDays"` // 1 to 365; 0: 30 (FR-ADM-05's default)
}

// AuditorGrantCreated is the answer to POST /api/v1/grants. Token is the grant token, present only
// in this response for a token grant: it is not stored and cannot be shown again (an idempotent
// replay of the request leaves it out).
type AuditorGrantCreated struct {
	Grant AuditorGrant `json:"grant"`
	Token string       `json:"token,omitempty"`
}

func grantView(g grant.Grant, now time.Time) AuditorGrant {
	v := AuditorGrant{Name: g.Name, Holder: g.Holder(), Subject: g.Subject, Email: g.Email, Runs: append([]string{}, g.Runs...),
		AuditLog: g.AuditLog, Created: g.Created, Expires: g.Expires, Revoked: g.Revoked, Status: g.Status(now)}
	if g.SHA256 != "" {
		v.TokenFingerprint = g.SHA256[:16]
	}
	return v
}

// grantHash is the state hash of a stored grant line (it holds the token's SHA-256, never the token).
func grantHash(g grant.Grant) string {
	h, err := stateHash(g)
	if err != nil {
		panic(err)
	}
	return h
}

func (o *orgServer) grantsFile() (string, *Problem) {
	if o.opts.AuditorGrantsFile == "" {
		return "", newProblem(http.StatusNotFound, ProblemNotConfigured,
			"auditor grants are not enabled on this server (emserver --auditor-grants FILE, or auditorGrants in the organisations file)")
	}
	return o.opts.AuditorGrantsFile, nil
}

func (o *orgServer) handleGrants(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	path, p := o.grantsFile()
	if p != nil {
		return p
	}
	gs, err := grant.ReadFile(path)
	if err != nil {
		o.log.Error("reading the auditor grants file", "err", err)
		return newProblem(http.StatusInternalServerError, ProblemInternal, "the auditor grants file cannot be read; see the server log")
	}
	now := o.opts.Now()
	out := AuditorGrantList{Grants: []AuditorGrant{}}
	for _, g := range gs {
		out.Grants = append(out.Grants, grantView(g, now))
	}
	sort.Slice(out.Grants, func(i, j int) bool { return out.Grants[i].Name < out.Grants[j].Name })
	return writeJSON(w, out)
}

func (o *orgServer) handleCreateGrant(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	path, p := o.grantsFile()
	if p != nil {
		return p
	}
	var in AuditorGrantInput
	if p := decodeJSONBody(r, &in); p != nil {
		return p
	}
	switch {
	case !grant.ValidName(in.Name) || tokenLikeRE.MatchString(in.Name):
		return badRequest("name must be 1-64 characters of A-Z a-z 0-9 . _ -, starting with a letter or digit, and must not look like a token")
	case in.ExpiresInDays < 0 || in.ExpiresInDays > int(grant.MaxLifetime/(24*time.Hour)):
		return badRequest(fmt.Sprintf("expiresInDays must be 1 to %d (0: the default, 30)", int(grant.MaxLifetime/(24*time.Hour))))
	case len(in.Subject) > 256 || len(in.Email) > 256:
		return badRequest("subject and email are at most 256 characters")
	}
	runs := in.Runs
	if runs == nil {
		runs = []string{}
	}
	if len(runs) > 0 {
		norm, err := grant.NormalizeRuns(runs)
		if err != nil {
			return badRequest(strings.TrimPrefix(err.Error(), "grant: "))
		}
		// Every run must be one this organisation's verified ledger records (as emctl grants new
		// --store checks): a grant never names another organisation's run.
		snap, p := o.loadSnapshot()
		if p != nil {
			return p
		}
		for _, id := range norm {
			if _, ok := snap.byRun[id]; !ok {
				return badRequest("the ledger records no run " + id)
			}
		}
	}
	now := o.opts.Now()
	days := in.ExpiresInDays
	if days == 0 {
		days = int(grant.DefaultLifetime / (24 * time.Hour))
	}
	g, tok, err := grant.Add(path, grant.Request{Name: in.Name, Subject: in.Subject, Email: in.Email, Token: in.Token, Runs: runs,
		AuditLog: in.AuditLog, Now: now, Expires: now.Add(time.Duration(days) * 24 * time.Hour)})
	switch {
	case errors.Is(err, grant.ErrExists):
		return newProblem(http.StatusConflict, ProblemConflict, fmt.Sprintf("a grant named %q already exists (names are kept after revocation); choose another name", in.Name))
	case err != nil && strings.HasPrefix(err.Error(), "grant: ") && !strings.Contains(err.Error(), "filelock") && !errors.Is(err, os.ErrPermission):
		return badRequest(strings.TrimPrefix(err.Error(), "grant: "))
	case err != nil:
		o.log.Error("writing the auditor grants file", "err", err)
		return internalError()
	}
	setChange(r, "grant:"+g.Name, "", grantHash(g))
	o.log.Info("auditor grant created", "grant", g.Name, "holder", g.Holder(), "runs", len(g.Runs), "auditLog", g.AuditLog, "expires", g.Expires)
	out := AuditorGrantCreated{Grant: grantView(g, now), Token: tok}
	if wc := writeCtxFrom(r); wc != nil && tok != "" {
		// The token is shown once: a replay of this request (Idempotency-Key) answers without it.
		replay := out
		replay.Token = ""
		if b, err := jsonLine(replay); err == nil {
			wc.replayBody = b
		}
	}
	w.Header().Set("Location", "/api/v1/grants")
	return writeJSONStatus(w, http.StatusCreated, out)
}

func (o *orgServer) handleRevokeGrant(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	path, p := o.grantsFile()
	if p != nil {
		return p
	}
	name := r.PathValue("name")
	if !grant.ValidName(name) {
		return notFound("no grant of that name")
	}
	g, err := grant.Revoke(path, name, o.opts.Now())
	switch {
	case errors.Is(err, grant.ErrNoSuchGrant):
		return notFound("no grant of that name")
	case errors.Is(err, grant.ErrAlreadyRevoked):
		if gs, err := grant.ReadFile(path); err == nil {
			for _, g := range gs {
				if g.Name == name {
					setChange(r, "grant:"+name, grantHash(g), grantHash(g))
				}
			}
		}
		return newProblem(http.StatusConflict, ProblemConflict, "the grant was already revoked")
	case err != nil:
		o.log.Error("writing the auditor grants file", "err", err)
		return internalError()
	}
	prev := g
	prev.Revoked = "" // the line as it was: Revoke changes nothing else
	setChange(r, "grant:"+name, grantHash(prev), grantHash(g))
	o.log.Info("auditor grant revoked", "grant", name)
	return writeJSON(w, grantView(g, o.opts.Now()))
}

// --- Roles (read-only; F-WEB-06) -----------------------------------------------------------------

// RolesView is GET /api/v1/admin/roles: the roles file as the server reads it now, and what each
// role may do (ADR-0013). Roles are still edited in the file on the server host. Only a server
// with a roles file can answer it: without one, no caller has users:admin.
type RolesView struct {
	People []RoleAssignment `json:"people"`
	Roles  []RolePerms      `json:"roles"`
}

// RoleAssignment is one line of the roles file.
type RoleAssignment struct {
	Subject string `json:"subject,omitempty"`
	Email   string `json:"email,omitempty"`
	Role    string `json:"role"`
}

// RolePerms is one role and its permissions.
type RolePerms struct {
	Role        string   `json:"role"`
	Permissions []string `json:"permissions"`
}

func (o *orgServer) handleRoles(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	out := RolesView{People: []RoleAssignment{}, Roles: []RolePerms{}}
	for _, role := range authz.Roles {
		out.Roles = append(out.Roles, RolePerms{Role: string(role), Permissions: authz.Sorted(authz.RolePermissions(role))})
	}
	if o.creds.roles != nil {
		es, err := o.creds.roles.Entries()
		if err != nil {
			o.log.Error("reading the roles file", "err", err)
			return newProblem(http.StatusInternalServerError, ProblemInternal, "the roles file cannot be read; see the server log")
		}
		for _, e := range es {
			out.People = append(out.People, RoleAssignment{Subject: e.Subject, Email: e.Email, Role: string(e.Role)})
		}
	}
	return writeJSON(w, out)
}
