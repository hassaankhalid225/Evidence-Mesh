// Package auditlog is EvidenceMesh's tamper-evident, append-only audit log (PRD FR-ADM-03,
// F-ADM-05, F-ADM-08; ADR-0021). The mechanism is provisional: the founder must re-check it with
// the patent attorney before public launch (ADR-0021, GATE-LOG).
//
// What is recorded. One Entry per API request and per sign-in or sign-out: who (subject, email,
// authentication method, role, organisation), what (action, HTTP method, route template, the IDs
// named in the path), when (RFC 3339 UTC), from where (the client address the server saw and a
// truncated user agent), the result (HTTP status and outcome) and the request ID. Never a request
// body, a query string, a header other than the user agent, a cookie, a token or another secret
// (Sanitize* below, and the table and fuzz tests in this package and in internal/api).
//
// How it is tamper-evident. Each organisation's entries form one log, numbered from 0 in the order
// they were appended. The log is the leaf sequence of an RFC 6962 Merkle tree (Certificate
// Transparency, 2013; RFC 9162 §2.1): leaf i is the RFC 8785 canonical JSON of entry i. A signed
// tree head (organisation, tree size, root hash, issue time) is produced on demand only: when the
// log is exported, when an operator runs `emctl audit head`, or when someone with audit:read views
// it. There is no fixed-interval commitment, no chain of interval digests and no blockchain
// (design-around 1 in docs/research/05-ip.md). Anyone holding an export can recompute the tree
// and check the signed head offline (`emverify audit`), and two exports, or an export and an
// earlier head, are shown to be one append-only history with an RFC 6962 consistency proof.
//
// Stores: Memory (tests, and emserver without a configured log), File (append-only JSON Lines,
// fsync'd, locked with internal/filelock) and pgaudit (PostgreSQL). All pass one conformance
// suite (audittest).
package auditlog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
)

// ServerOrg is the organisation of entries that belong to no organisation: on a server with
// several organisations, requests refused before an organisation is known (401, failed sign-in)
// and public routes. It cannot collide with an organisation ID (those never start with "_").
const ServerOrg = "_server"

// Authentication methods (Entry.AuthMethod).
const (
	AuthNone    = "none"    // no credential, or one that did not authenticate
	AuthSession = "session" // a signed-in person (OIDC session)
	AuthToken   = "token"   // an API token (emt_)
	AuthGrant   = "grant"   // an External Auditor grant token (ema_)
)

// Outcomes (Entry.Outcome).
const (
	OutcomeOK              = "ok"              // 1xx-3xx
	OutcomeUnauthenticated = "unauthenticated" // 401
	OutcomeDenied          = "denied"          // 403
	OutcomeNotFound        = "not-found"       // 404, 405
	OutcomeRateLimited     = "rate-limited"    // 429
	OutcomeClientError     = "client-error"    // other 4xx
	OutcomeError           = "error"           // 5xx
	// OutcomeStarted is written before a fail-closed request runs (write methods and the audit
	// routes): the request was authorised and is about to be served. Its result follows in a
	// second entry with the same request ID.
	OutcomeStarted = "started"
	// OutcomeRefused: a sign-in the allow-list or the organisations' roles files did not admit.
	OutcomeRefused = "refused"
	// OutcomeFailed: a sign-in that did not complete (bad state, code exchange or ID token).
	OutcomeFailed = "failed"
)

// Outcomes lists every outcome, for filters and validation.
var Outcomes = []string{OutcomeOK, OutcomeUnauthenticated, OutcomeDenied, OutcomeNotFound, OutcomeRateLimited,
	OutcomeClientError, OutcomeError, OutcomeStarted, OutcomeRefused, OutcomeFailed}

// OutcomeForStatus maps an HTTP status to its outcome.
func OutcomeForStatus(status int) string {
	switch {
	case status == 401:
		return OutcomeUnauthenticated
	case status == 403:
		return OutcomeDenied
	case status == 404 || status == 405:
		return OutcomeNotFound
	case status == 429:
		return OutcomeRateLimited
	case status >= 500:
		return OutcomeError
	case status >= 400:
		return OutcomeClientError
	default:
		return OutcomeOK
	}
}

// Limits on what one entry may hold.
const (
	MaxUserAgent = 200 // bytes kept of the User-Agent header
	MaxSubject   = 256 // bytes of a subject or email
	MaxRoute     = 256
	MaxEntry     = 4096 // bytes of one entry's canonical JSON
)

// TimeLayout is the format of Entry.Time: RFC 3339 in UTC with milliseconds, fixed width, so the
// text sorts in time order.
const TimeLayout = "2006-01-02T15:04:05.000Z"

// Entry is one audit record. Its RFC 8785 canonical JSON is the Merkle leaf (Encode).
type Entry struct {
	// Seq is the entry's position in its organisation's log, from 0: the Merkle leaf index. The
	// store assigns it on append.
	Seq int64 `json:"seq"`
	// Time is when the request arrived (TimeLayout, UTC).
	Time string `json:"time"`
	// Org is the organisation whose log holds the entry (ServerOrg for none).
	Org string `json:"org"`

	// Who.
	AuthMethod string `json:"authMethod"`
	Subject    string `json:"subject,omitempty"` // OIDC sub, "token:NAME" or "grant:NAME"
	Email      string `json:"email,omitempty"`   // a signed-in person's email claim
	Role       string `json:"role,omitempty"`    // the role from the roles file, if any

	// What.
	Action string `json:"action"` // e.g. "run.read", "audit.export", "auth.sign-in"
	Method string `json:"method"`
	Route  string `json:"route,omitempty"` // the route template, e.g. /api/v1/runs/{runId}; empty when no route matched
	// Resources are the IDs the path named, by wildcard name (only values of the expected form;
	// anything else is recorded as "(invalid)").
	Resources map[string]string `json:"resources,omitempty"`
	// Change is set on the final entry of a write that changed (or tried to change) a stored
	// resource (ADR-0023): which resource, and the SHA-256 of its secret-free representation
	// before and after. Never the resource itself, and never a secret.
	Change *Change `json:"change,omitempty"`

	// From where.
	ClientIP  string `json:"clientIp,omitempty"`  // the peer address the server saw (no forwarding header is trusted)
	UserAgent string `json:"userAgent,omitempty"` // truncated, printable ASCII, credential-like text removed

	// Result.
	Status  int    `json:"status"` // HTTP status; 0 for a "started" entry
	Outcome string `json:"outcome"`
	// Reason is the category of a refused or failed sign-in (ADR-0025): a fixed word such as
	// "signature", "audience" or "replay", never anything quoted from the request or assertion.
	// Absent on every other entry (entries written before it existed are unchanged).
	Reason    string `json:"reason,omitempty"`
	RequestID string `json:"requestId,omitempty"`
}

// Change says what a write did to one stored resource (ADR-0023 §6). Target names the resource as
// "kind:name" (e.g. "alert-route:ops", "grant:acme-q1", "fixture:sim-chat-core@1.0.0"). Before and
// After are "sha256:" and 64 lower-case hex digits: the hash of the resource's secret-free
// representation (the same one the API returns, with write-only secrets replaced by their
// fingerprint). Before is empty for a resource the write created, After for one it deleted; both
// are equal when nothing changed (an idempotent repeat, a refused write).
type Change struct {
	Target string `json:"target"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

var (
	changeTargetRE = regexp.MustCompile(`^[a-z][a-z-]{0,31}:[A-Za-z0-9][A-Za-z0-9._@-]{0,127}$`)
	changeHashRE   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// Validate checks a change's form. A target name that looks like a credential (an EvidenceMesh
// token prefix) is refused: names are chosen by clients, and the log must never hold a token.
func (c Change) Validate() error {
	_, name, _ := strings.Cut(c.Target, ":")
	switch {
	case !changeTargetRE.MatchString(c.Target):
		return fmt.Errorf("auditlog: change target %q is not kind:name", c.Target)
	case tokenPrefixRE.MatchString(name):
		return errors.New("auditlog: change target looks like a credential")
	case c.Before != "" && !changeHashRE.MatchString(c.Before), c.After != "" && !changeHashRE.MatchString(c.After):
		return errors.New("auditlog: change hashes must be sha256: and 64 lower-case hex digits")
	case c.Before == "" && c.After == "":
		return errors.New("auditlog: a change has a before or an after hash")
	}
	return nil
}

var tokenPrefixRE = regexp.MustCompile(`(?i)^em[ta]_`)

var (
	orgRE       = regexp.MustCompile(`^([a-z0-9][a-z0-9-]{0,62}|_server)$`)
	actionRE    = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)*$`)
	methodRE    = regexp.MustCompile(`^[A-Z]{1,10}$`)
	requestIDRE = regexp.MustCompile(`^[0-9a-f]{32}$`)
	reasonRE    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	resKeyRE    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,31}$`)
	// credentialRE finds text that looks like a credential: EvidenceMesh API and grant tokens,
	// bearer/basic values, and long runs of base64url-like characters (session IDs, JWT parts).
	credentialRE = regexp.MustCompile(`(?i)(em[ta]_[A-Za-z0-9_-]+|bearer\s+\S+|basic\s+\S+|[A-Za-z0-9_\-+/=.]{32,})`)
)

// ValidOrg reports whether s is an organisation ID or ServerOrg.
func ValidOrg(s string) bool { return orgRE.MatchString(s) }

func knownOutcome(o string) bool {
	for _, k := range Outcomes {
		if k == o {
			return true
		}
	}
	return false
}

func printable(s string) bool {
	for _, c := range s {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return utf8.ValidString(s)
}

// Validate checks an entry's form (not its seq, which the store checks against its position).
func (e Entry) Validate() error {
	t, err := time.Parse(TimeLayout, e.Time)
	switch {
	case e.Seq < 0:
		return errors.New("auditlog: seq is negative")
	case err != nil || t.Format(TimeLayout) != e.Time:
		return fmt.Errorf("auditlog: time %q is not %s", e.Time, TimeLayout)
	case !ValidOrg(e.Org):
		return fmt.Errorf("auditlog: org %q is not an organisation ID", e.Org)
	case e.AuthMethod != AuthNone && e.AuthMethod != AuthSession && e.AuthMethod != AuthToken && e.AuthMethod != AuthGrant:
		return fmt.Errorf("auditlog: unknown auth method %q", e.AuthMethod)
	case len(e.Subject) > MaxSubject || !printable(e.Subject) || len(e.Email) > MaxSubject || !printable(e.Email) || len(e.Role) > 64 || !printable(e.Role):
		return errors.New("auditlog: subject, email or role too long or not printable")
	case !actionRE.MatchString(e.Action) || len(e.Action) > 64:
		return fmt.Errorf("auditlog: action %q is not well formed", e.Action)
	case !methodRE.MatchString(e.Method):
		return fmt.Errorf("auditlog: method %q is not well formed", e.Method)
	case len(e.Route) > MaxRoute || (e.Route != "" && (e.Route[0] != '/' || strings.ContainsAny(e.Route, "?# ") || !printable(e.Route))):
		return fmt.Errorf("auditlog: route %q is not a route template", e.Route)
	case e.ClientIP != "" && net.ParseIP(e.ClientIP) == nil:
		return fmt.Errorf("auditlog: client IP %q is not an IP address", e.ClientIP)
	case len(e.UserAgent) > MaxUserAgent || SanitizeUserAgent(e.UserAgent) != e.UserAgent:
		return errors.New("auditlog: user agent is not sanitised")
	case e.Status != 0 && (e.Status < 100 || e.Status > 599):
		return fmt.Errorf("auditlog: status %d is not an HTTP status", e.Status)
	case !knownOutcome(e.Outcome):
		return fmt.Errorf("auditlog: unknown outcome %q", e.Outcome)
	case (e.Outcome == OutcomeStarted) != (e.Status == 0):
		return errors.New("auditlog: a started entry has status 0, and only it")
	case e.Reason != "" && !reasonRE.MatchString(e.Reason):
		return fmt.Errorf("auditlog: reason %q is not a reason category", e.Reason)
	case e.RequestID != "" && !requestIDRE.MatchString(e.RequestID):
		return errors.New("auditlog: request ID is not 32 lowercase hex digits")
	}
	if e.Change != nil {
		if err := e.Change.Validate(); err != nil {
			return err
		}
	}
	if len(e.Resources) > 8 {
		return errors.New("auditlog: too many resources")
	}
	for k, v := range e.Resources {
		if !resKeyRE.MatchString(k) || len(v) > 128 || !printable(v) || credentialLike(v) {
			return fmt.Errorf("auditlog: resource %q is not well formed", k)
		}
	}
	return nil
}

// credentialLike reports whether s contains something that looks like a credential. Run IDs
// ("run_" and 32 hex digits) do not match: the long-run rule needs 32 characters in one word, and
// "run_…" is 36, so they are checked as a whole first.
func credentialLike(s string) bool {
	if runIDRE.MatchString(s) {
		return false
	}
	return credentialRE.MatchString(s)
}

var runIDRE = regexp.MustCompile(`^run_[0-9a-f]{32}$`)

// Encode returns the entry's RFC 8785 canonical JSON: the Merkle leaf data. It validates first.
func Encode(e Entry) ([]byte, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	b, err := canon.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("auditlog: encode: %w", err)
	}
	if len(b) > MaxEntry {
		return nil, fmt.Errorf("auditlog: entry is %d bytes, more than %d", len(b), MaxEntry)
	}
	return b, nil
}

// Decode parses one entry's canonical JSON strictly: no unknown fields, nothing after it, valid,
// and byte-identical to its re-encoding (so one entry has exactly one leaf).
func Decode(b []byte) (Entry, error) {
	var e Entry
	if len(b) > MaxEntry {
		return e, fmt.Errorf("auditlog: entry is %d bytes, more than %d", len(b), MaxEntry)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return Entry{}, fmt.Errorf("auditlog: entry: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Entry{}, errors.New("auditlog: entry: trailing data")
	}
	c, err := Encode(e)
	if err != nil {
		return Entry{}, err
	}
	if !bytes.Equal(c, b) {
		return Entry{}, errors.New("auditlog: entry is not in canonical form (RFC 8785)")
	}
	return e, nil
}

// SanitizeUserAgent keeps at most MaxUserAgent bytes of printable ASCII from a User-Agent header,
// replaces anything else with "?", and replaces credential-like text with "[redacted]". A client
// cannot put a token into the log by sending it as its user agent.
func SanitizeUserAgent(ua string) string {
	b := []byte(ua)
	for i, c := range b {
		if c < 0x20 || c > 0x7e {
			b[i] = '?'
		}
	}
	s := credentialRE.ReplaceAllString(string(b), "[redacted]")
	if len(s) > MaxUserAgent {
		s = s[:MaxUserAgent]
	}
	return s
}

// SanitizeText keeps at most max bytes of s (cut on a character boundary), with control
// characters replaced by "?". It is for identity fields that come from an identity provider
// (subject, email): those are identifiers, not secrets, and some providers' subjects are long
// opaque strings, so no credential-like text is removed here.
func SanitizeText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return '?'
		}
		return r
	}, s)
	if len(s) > max {
		s = s[:max]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

// ClientIP returns the IP address of a net/http RemoteAddr ("host:port"), or "" when it is not one.
// Forwarding headers (X-Forwarded-For, Forwarded) are never used: a client can set them.
func ClientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return ""
	}
	return ip.String()
}

// FormatTime renders t as Entry.Time.
func FormatTime(t time.Time) string { return t.UTC().Format(TimeLayout) }

// ParsedTime returns Time as a time.Time (the zero time if it does not parse; Validate refuses
// that).
func (e Entry) ParsedTime() time.Time {
	t, _ := time.Parse(TimeLayout, e.Time)
	return t
}
