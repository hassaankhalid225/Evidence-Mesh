package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc"
)

// Authentication (ADR-0010). Two optional methods: OIDC sign-in for people with a server-side
// session (backend-for-frontend: the browser only ever holds an opaque cookie), and API tokens
// for automation (Authorization: Bearer emt_…; the server holds SHA-256 hashes only). With either
// configured, every route except the public ones needs a valid session or token.

// Cookie names. The __Host- prefix makes browsers refuse the cookie unless it is Secure, has
// Path=/ and no Domain, so a sibling subdomain cannot set or overwrite it.
const (
	SessionCookie = "__Host-em_session"
	loginCookie   = "__Host-em_login"
)

// Session and login limits.
const (
	SessionIdleTimeout     = time.Hour
	SessionAbsoluteTimeout = 12 * time.Hour
	PendingLoginTTL        = 10 * time.Minute
	MaxPendingLogins       = 1000
	MaxSessions            = 10000
	maxCallbackParam       = 4096
	maxNextLen             = 2048
	idpCallTimeout         = 30 * time.Second
)

// Auth paths. Everything under /auth/ is public (it is the sign-in flow itself).
const (
	PathLogin    = "/auth/login"
	PathCallback = "/auth/callback"
	PathLogout   = "/auth/logout"
)

// OIDCOptions configures sign-in for people.
type OIDCOptions struct {
	Issuer       string
	ClientID     string
	ClientSecret string // from the environment; never logged
	RedirectURL  string // must end in /auth/callback; https unless loopback
	// Allow-list. At least one rule is required: there is no "any signed-in user" default.
	// Email and domain rules match only when the ID token says email_verified: true.
	AllowEmails   []string // exact, ASCII case-insensitive
	AllowDomains  []string // the part after the last "@" of the email, exact, ASCII case-insensitive
	AllowSubjects []string // the sub claim, exact
	HTTPClient    *http.Client
}

// identity is the authenticated caller of one request.
type identity struct {
	// org is the ID of the organisation the credential belongs to (ADR-0018): the file that holds
	// the token's hash, or the organisation the session was signed in to.
	org           string
	method        string // "session", "token" or "grant" (an External Auditor grant token)
	subject       string
	email         string
	emailVerified bool
	name          string
	tokenName     string
	expiresAt     time.Time
	// csrf is a session's CSRF token (ADR-0023 §1), shown by /me and required on every write.
	csrf string
	// Authorisation (ADR-0013), filled in by resolvePermissions.
	scopes  []authz.Permission // token: its scopes
	role    authz.Role         // session: the role from the roles file ("" when none)
	roleErr error              // session: the roles file cannot be used
	perms   []authz.Permission // what the caller may do
	// External Auditor grants (ADR-0013 §4): the active grants that let this caller read named
	// runs only. A grant token carries exactly its own grant; an External Auditor session carries
	// every active grant that names the person, looked up on each request.
	grants   []grant.Grant
	grantErr error // session: the grants file cannot be used
	// memberOf: session on a multi-organisation server, the organisations whose roles files name
	// the person (for /me and the web app's switcher).
	memberOf []MeOrganisation
}

type identityKey struct{}

type session struct {
	org                  string // the organisation the session is bound to (ADR-0018 §3)
	method               string // how the person signed in: "oidc" or "saml" (ADR-0025)
	subject, email, name string
	emailVerified        bool // for email entries of the roles file
	created, lastSeen    time.Time
	// csrf is the session's CSRF token (synchronizer token pattern, ADR-0023 §1): random, made by
	// startSession for every sign-in method, given to the web app by GET /api/v1/me and required
	// in X-CSRF-Token on every write.
	csrf string
	// notAfter, when set, ends the session earlier than the absolute timeout: a SAML
	// AuthnStatement's SessionNotOnOrAfter (SAML profiles §4.1.4.3).
	notAfter time.Time
}

func (s *session) expiry() time.Time {
	idle, abs := s.lastSeen.Add(SessionIdleTimeout), s.created.Add(SessionAbsoluteTimeout)
	if !s.notAfter.IsZero() && s.notAfter.Before(abs) {
		abs = s.notAfter
	}
	if idle.Before(abs) {
		return idle
	}
	return abs
}

type pendingLogin struct {
	nonce, verifier, next string
	org                   string   // the organisation asked for with ?org= ("" when none)
	binding               [32]byte // SHA-256 of the login cookie value
	client                string   // loginClient of the start (per-client limit)
	created               time.Time
}

// authState is the sign-in state the organisations share: the OIDC client, the allow-list, the
// SAML service provider and the sessions. Each organisation's own credential files (tokens,
// roles, grants) are in its orgServer.
type authState struct {
	provider *oidc.Provider
	allow    allowList
	saml     *samlState      // nil: no SAML sign-in (ADR-0025)
	origins  map[string]bool // for POST /auth/logout

	mu       sync.Mutex
	sessions map[[32]byte]*session // keyed by SHA-256 of the session ID
	pending  map[string]*pendingLogin
	buckets  map[string]*loginBucket // sign-in start rate per client (loginlimit.go)
}

type allowList struct {
	emails, domains, subjects map[string]bool
}

// asciiLower lowercases ASCII letters only. Unicode case folding is deliberately not used:
// strings.EqualFold treats U+212A KELVIN SIGN as "k", which would let a look-alike address match.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func newAllowList(o *OIDCOptions) (allowList, error) {
	a := allowList{emails: map[string]bool{}, domains: map[string]bool{}, subjects: map[string]bool{}}
	for _, e := range o.AllowEmails {
		if i := strings.LastIndexByte(e, '@'); i <= 0 || i == len(e)-1 {
			return a, fmt.Errorf("api: allowed email %q is not an email address", e)
		}
		a.emails[asciiLower(e)] = true
	}
	for _, d := range o.AllowDomains {
		if d == "" || strings.ContainsAny(d, "@/ ") {
			return a, fmt.Errorf("api: allowed domain %q must be a bare domain such as example.com", d)
		}
		a.domains[asciiLower(d)] = true
	}
	for _, s := range o.AllowSubjects {
		if s == "" {
			return a, errors.New("api: allowed subject must not be empty")
		}
		if strings.HasPrefix(s, samlSubjectPrefix) {
			return a, fmt.Errorf("api: allowed OIDC subject %q starts with %q, which names SAML sign-ins (ADR-0025)", s, samlSubjectPrefix)
		}
		a.subjects[s] = true
	}
	if len(a.emails)+len(a.domains)+len(a.subjects) == 0 {
		return a, errors.New("api: OIDC needs at least one allow rule (email, domain or subject); there is no default that admits every signed-in user")
	}
	return a, nil
}

// match returns the kind of rule that admits the user, or "" and the reason for refusal.
func (a allowList) match(c *oidc.Claims) (rule, refusal string) {
	if a.subjects[c.Subject] {
		return "subject", ""
	}
	if c.Email == "" {
		return "", "not on the allow-list (no email claim)"
	}
	email := asciiLower(c.Email)
	at := strings.LastIndexByte(email, '@')
	if a.emails[email] || (at > 0 && a.domains[email[at+1:]]) {
		if !c.EmailVerified {
			return "", "email_verified is not true"
		}
		if a.emails[email] {
			return "email", ""
		}
		return "domain", ""
	}
	return "", "not on the allow-list"
}

// normOrigin returns scheme://host:port in lower case with the default port made explicit.
func normOrigin(scheme, hostport string) string {
	scheme = asciiLower(scheme)
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
		switch scheme {
		case "https":
			port = "443"
		default:
			port = "80"
		}
	}
	return scheme + "://" + net.JoinHostPort(asciiLower(strings.Trim(host, "[]")), port)
}

// newAuth builds the shared authentication state; nil when no method is configured (enabled is
// whether any organisation has a credential file or OIDC is configured).
func newAuth(opts *Options, enabled bool) (*authState, error) {
	if !enabled {
		return nil, nil
	}
	a := &authState{sessions: map[[32]byte]*session{}, pending: map[string]*pendingLogin{}, origins: map[string]bool{},
		buckets: map[string]*loginBucket{}}
	if opts.SAML != nil {
		var err error
		if a.saml, err = newSAMLState(opts.SAML, opts.Now()); err != nil {
			return nil, err
		}
		a.origins[normOrigin(a.saml.acs.Scheme, a.saml.acs.Host)] = true
	}
	if o := opts.OIDC; o != nil {
		ru, err := oidc.CheckURL(o.RedirectURL)
		if err != nil {
			return nil, fmt.Errorf("api: OIDC redirect URL: %w", err)
		}
		if ru.Path != PathCallback {
			return nil, fmt.Errorf("api: OIDC redirect URL must have the path %s", PathCallback)
		}
		if a.allow, err = newAllowList(o); err != nil {
			return nil, err
		}
		if a.provider, err = oidc.New(oidc.Config{Issuer: o.Issuer, ClientID: o.ClientID, ClientSecret: o.ClientSecret,
			RedirectURL: o.RedirectURL, HTTPClient: o.HTTPClient, Now: opts.Now}); err != nil {
			return nil, fmt.Errorf("api: %w", err)
		}
		// Origins allowed to POST /auth/logout: the redirect URL's (and the SAML ACS URL's, above).
		a.origins[normOrigin(ru.Scheme, ru.Host)] = true
	}
	if a.people() {
		// And each allowed Host (https; http too for loopback hosts, which is how a local
		// listener is reached).
		for _, h := range opts.AllowedHosts {
			a.origins[normOrigin("https", h)] = true
			host, _, err := net.SplitHostPort(h)
			if err != nil {
				host = h
			}
			if oidc.IsLoopbackHost(host) {
				a.origins[normOrigin("http", h)] = true
			}
		}
	}
	return a, nil
}

// people reports whether people can sign in (OIDC or SAML), so sessions exist.
func (a *authState) people() bool { return a != nil && (a.provider != nil || a.saml != nil) }

// AuthEnabled reports whether any authentication method is configured.
func (s *Server) AuthEnabled() bool { return s.auth != nil }

// DiscoverOIDC fetches the identity provider's configuration now (emserver calls it at start so
// a wrong issuer shows up at once). It is a no-op without OIDC; sign-in retries it on demand.
func (s *Server) DiscoverOIDC(ctx context.Context) error {
	if s.auth == nil || s.auth.provider == nil {
		return nil
	}
	_, err := s.auth.provider.Discover(ctx)
	return err
}

// isPublic reports whether path is served without authentication.
func isPublic(p string) bool {
	return p == "/api/v1/health" || p == "/api/v1/openapi.yaml" || p == PathAuthMethods || strings.HasPrefix(p, "/auth/")
}

func unauthenticated(detail string) *Problem {
	return newProblem(http.StatusUnauthorized, ProblemUnauthenticated, detail)
}

// authenticate returns the caller's organisation and identity, or a 401 problem. An
// Authorization header, when present, is the only credential considered (a bad token is never
// rescued by a cookie). The organisation is the one the credential belongs to (ADR-0018 §3);
// nothing in the request names it.
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (*orgServer, *identity, *Problem) {
	a := s.auth
	if hs := r.Header.Values("Authorization"); len(hs) > 0 {
		if scheme, tok, ok := strings.Cut(hs[0], " "); len(hs) == 1 && ok && strings.EqualFold(scheme, "Bearer") &&
			strings.HasPrefix(strings.TrimSpace(tok), grant.TokenPrefix) {
			return s.authenticateGrant(r, strings.TrimSpace(tok))
		}
		if !s.anyTokens() {
			s.log.Warn("api token rejected", "reason", "API tokens are not enabled", "path", r.URL.Path)
			return nil, nil, unauthenticated("bearer tokens are not enabled on this server")
		}
		scheme, tok, ok := strings.Cut(hs[0], " ")
		if len(hs) != 1 || !ok || !strings.EqualFold(scheme, "Bearer") {
			s.log.Warn("api token rejected", "reason", "malformed Authorization header", "path", r.URL.Path)
			return nil, nil, unauthenticated("the Authorization header must be: Bearer emt_…")
		}
		o, e, reason := s.lookupToken(strings.TrimSpace(tok))
		if o == nil {
			s.log.Warn("api token rejected", "reason", reason, "path", r.URL.Path)
			return nil, nil, unauthenticated("the bearer token is not valid")
		}
		o.log.Info("api token used", "token", e.Name, "method", r.Method, "path", r.URL.Path)
		id := &identity{org: o.id, method: "token", subject: "token:" + e.Name, tokenName: e.Name, scopes: e.EffectiveScopes()}
		o.resolvePermissions(id)
		return o, id, nil
	}
	if a.people() {
		if c, err := r.Cookie(SessionCookie); err == nil {
			if id := s.lookupSession(c.Value); id != nil {
				if o := s.byID[id.org]; o != nil {
					if s.multi {
						id.memberOf = s.memberships(id.subject, id.email, id.emailVerified)
					}
					o.resolvePermissions(id)
					return o, id, nil
				}
			}
			clearCookie(w, SessionCookie)
			return nil, nil, unauthenticated("the session has expired or is not valid; sign in again at " + PathLogin)
		}
	}
	return nil, nil, unauthenticated(s.authHint())
}

// authenticateGrant checks an External Auditor grant token (Authorization: Bearer ema_…). The
// token must name an unrevoked grant whose expiry is after the server's clock now, in exactly one
// organisation's grants file; the grant's runs are all the caller may read (authorize). The token
// itself is never logged.
func (s *Server) authenticateGrant(r *http.Request, tok string) (*orgServer, *identity, *Problem) {
	if !s.anyGrants() {
		s.log.Warn("auditor grant token rejected", "reason", "auditor grants are not enabled", "path", r.URL.Path)
		return nil, nil, unauthenticated("auditor grant tokens are not enabled on this server")
	}
	o, g, reason := s.lookupGrantToken(tok)
	if o == nil {
		s.log.Warn("auditor grant token rejected", "reason", reason, "path", r.URL.Path)
		return nil, nil, unauthenticated("the bearer token is not valid")
	}
	id := &identity{org: o.id, method: "grant", subject: "grant:" + g.Name, expiresAt: g.ExpiresAt(), grants: []grant.Grant{g}}
	o.resolvePermissions(id)
	return o, id, nil
}

func (s *Server) authHint() string {
	login := PathLogin
	if s.auth.provider == nil {
		login = PathSAMLLogin
	}
	switch {
	case s.auth.people() && s.anyTokens():
		return "sign in at " + login + " or send Authorization: Bearer <API token>"
	case s.auth.people():
		return "sign in at " + login
	default:
		return "send Authorization: Bearer <API token>"
	}
}

func sessionKey(cookieValue string) ([32]byte, bool) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(cookieValue)
	if err != nil || len(raw) != 32 {
		return [32]byte{}, false
	}
	return sha256.Sum256(raw), true
}

// lookupSession returns the session's identity and extends its idle timeout, or nil when the
// session is unknown or expired (an expired session is deleted).
func (s *Server) lookupSession(cookieValue string) *identity {
	key, ok := sessionKey(cookieValue)
	if !ok {
		return nil
	}
	a, now := s.auth, s.opts.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	ss := a.sessions[key]
	if ss == nil {
		return nil
	}
	if !now.Before(ss.expiry()) {
		delete(a.sessions, key)
		s.log.Info("session expired", "subject", ss.subject)
		return nil
	}
	ss.lastSeen = now
	if ss.csrf == "" {
		// A session stored by a path other than startSession still gets a CSRF token, so that no
		// sign-in method can leave the web app unable to write (or writing without one).
		if t, err := newCSRFToken(); err == nil {
			ss.csrf = t
		}
	}
	return &identity{org: ss.org, method: "session", subject: ss.subject, email: ss.email, emailVerified: ss.emailVerified, name: ss.name,
		expiresAt: ss.expiry(), csrf: ss.csrf}
}

func setCookie(w http.ResponseWriter, name, value string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: int(maxAge / time.Second),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

// safeNext returns next when it is a local path, else "/". A local path starts with exactly one
// "/", has no backslash and no control character (browsers drop tabs and newlines, so "/\t/x"
// would become "//x"), and parses with no scheme or host.
func safeNext(next string) string {
	if next == "" || len(next) > maxNextLen || next[0] != '/' || strings.HasPrefix(next, "//") || strings.ContainsRune(next, '\\') {
		return "/"
	}
	for _, c := range next {
		if c < 0x20 || c == 0x7f {
			return "/"
		}
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return next
}

// handleLogin starts the authorization code flow: state, nonce and PKCE verifier are kept
// server-side; the browser gets a short-lived cookie that binds the flow to it.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) *Problem {
	// next, and the organisation asked for (ADR-0018 §3): whether it exists and names the person
	// is decided at the callback, with the same answer for both.
	next, org, p := s.loginQuery(r)
	if p != nil {
		return p
	}
	// Per-client limits first, before discovery or any state (loginlimit.go).
	client, p := s.admitLogin(w, r, s.opts.Now())
	if p != nil {
		return p
	}
	state, err1 := oidc.RandomString(32)
	nonce, err2 := oidc.RandomString(32)
	binding, err3 := oidc.RandomString(32)
	verifier, challenge, err4 := oidc.PKCE()
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		s.log.Error("sign-in: random", "err", err)
		return internalError()
	}
	ctx, cancel := context.WithTimeout(r.Context(), idpCallTimeout)
	defer cancel()
	authURL, err := s.auth.provider.AuthCodeURL(ctx, state, nonce, challenge)
	if err != nil {
		s.log.Error("sign-in: identity provider discovery failed", "issuer", s.auth.provider.Issuer(), "err", err)
		return newProblem(http.StatusServiceUnavailable, ProblemIdPUnavailable, "the identity provider cannot be reached; try again later")
	}
	a, now := s.auth, s.opts.Now()
	a.mu.Lock()
	if len(a.pending) >= MaxPendingLogins {
		for k, p := range a.pending {
			if now.Sub(p.created) >= PendingLoginTTL {
				delete(a.pending, k)
			}
		}
	}
	if len(a.pending) >= MaxPendingLogins {
		a.mu.Unlock()
		s.log.Warn("sign-in refused: too many sign-ins in progress", "limit", MaxPendingLogins)
		return newProblem(http.StatusServiceUnavailable, ProblemBusy, "too many sign-ins in progress; try again in a few minutes")
	}
	a.pending[state] = &pendingLogin{nonce: nonce, verifier: verifier, next: next, org: org, binding: sha256.Sum256([]byte(binding)), client: client, created: now}
	a.mu.Unlock()
	setCookie(w, loginCookie, binding, PendingLoginTTL)
	w.Header().Set("Location", authURL)
	w.WriteHeader(http.StatusFound)
	return nil
}

// takePending removes and returns the pending login for state (single use), or nil.
func (s *Server) takePending(state string) *pendingLogin {
	a := s.auth
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.pending[state]
	delete(a.pending, state)
	return p
}

// handleCallback finishes the flow: it checks state (single use, unexpired, bound to this
// browser), redeems the code with the PKCE verifier, validates the ID token and the allow-list,
// and starts a session with a fresh ID.
func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) *Problem {
	// fail ends the flow with a fixed page; the reason goes to the log only.
	rec := auditFrom(r.Context()) // the sign-in's audit entry (ADR-0021)
	fail := func(status int, reason string, attrs ...any) {
		s.log.Warn("sign-in failed", append([]any{"reason", reason}, attrs...)...)
		if rec != nil {
			rec.outcome = auditlog.OutcomeFailed
		}
		clearCookie(w, loginCookie)
		writePage(w, status, "Sign-in failed", "Sign-in did not complete. Please start again.", true)
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		fail(http.StatusBadRequest, "malformed query string")
		return nil
	}
	for _, k := range []string{"code", "state", "iss", "error"} {
		if len(q[k]) > 1 || len(q.Get(k)) > maxCallbackParam {
			fail(http.StatusBadRequest, "repeated or over-long parameter "+k)
			return nil
		}
	}
	pending := s.takePending(q.Get("state"))
	if pending == nil {
		fail(http.StatusBadRequest, "unknown or already used state")
		return nil
	}
	now := s.opts.Now()
	if now.Sub(pending.created) >= PendingLoginTTL {
		fail(http.StatusBadRequest, "sign-in took longer than "+PendingLoginTTL.String())
		return nil
	}
	c, err := r.Cookie(loginCookie)
	if err != nil {
		fail(http.StatusBadRequest, "no sign-in cookie (the flow was started in another browser)")
		return nil
	}
	if sum := sha256.Sum256([]byte(c.Value)); subtle.ConstantTimeCompare(sum[:], pending.binding[:]) != 1 {
		fail(http.StatusBadRequest, "sign-in cookie does not match the state")
		return nil
	}
	// RFC 9207: when the provider names itself, it must be the configured issuer (mix-up defence).
	if iss, ok := q["iss"]; ok && iss[0] != s.auth.provider.Issuer() {
		fail(http.StatusBadRequest, "iss parameter is not the configured issuer")
		return nil
	}
	if e := q.Get("error"); e != "" {
		fail(http.StatusBadRequest, "the identity provider returned an error", "error", sanitize(e))
		return nil
	}
	code := q.Get("code")
	if code == "" {
		fail(http.StatusBadRequest, "no code")
		return nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), idpCallTimeout)
	defer cancel()
	raw, err := s.auth.provider.Exchange(ctx, code, pending.verifier)
	if err != nil {
		fail(http.StatusBadGateway, "code exchange failed", "err", err)
		return nil
	}
	claims, err := s.auth.provider.VerifyIDToken(ctx, raw, pending.nonce)
	if err != nil {
		fail(http.StatusBadRequest, "ID token rejected", "err", err)
		return nil
	}
	if rec != nil {
		// Who tried to sign in, for the entries below (refused or succeeded).
		rec.authMethod, rec.subject, rec.email = auditlog.AuthNone, claims.Subject, claims.Email
	}
	// Subjects starting with "saml:" are SAML sign-ins (ADR-0025 §5): an OIDC sub of that form
	// could otherwise match a roles-file or grant entry meant for a SAML NameID. Bare OIDC subs
	// stay as they are, so existing roles files keep working.
	if strings.HasPrefix(claims.Subject, samlSubjectPrefix) {
		if rec != nil {
			rec.outcome = auditlog.OutcomeRefused
		}
		s.log.Warn("sign-in refused", "reason", "the OIDC subject starts with \"saml:\", which names SAML sign-ins", "subject", claims.Subject)
		clearCookie(w, loginCookie)
		writePage(w, http.StatusForbidden, "Not allowed", "This account is not allowed to use this EvidenceMesh server. Ask its operator for access.", false)
		return nil
	}
	rule, refusal := s.auth.allow.match(claims)
	if rule == "" {
		if rec != nil {
			rec.outcome = auditlog.OutcomeRefused
		}
		s.log.Warn("sign-in refused", "reason", refusal, "subject", claims.Subject, "email", claims.Email)
		clearCookie(w, loginCookie)
		writePage(w, http.StatusForbidden, "Not allowed", "This account is not allowed to use this EvidenceMesh server. Ask its operator for access.", false)
		return nil
	}
	// The session is bound to one organisation (ADR-0018 §3): on a multi-organisation server, the
	// one asked for, or the first, whose roles file names the person.
	org := s.sessionOrg(claims.Subject, claims.Email, claims.EmailVerified, pending.org)
	if org == "" {
		if rec != nil {
			rec.outcome = auditlog.OutcomeRefused
		}
		s.log.Warn("sign-in refused", "reason", "no organisation's roles file names this person, or not the one asked for",
			"subject", claims.Subject, "email", claims.Email, "requestedOrg", pending.org)
		clearCookie(w, loginCookie)
		writePage(w, http.StatusForbidden, "Not allowed", "This account is not allowed to use this EvidenceMesh server. Ask its operator for access.", false)
		return nil
	}
	ss := &session{org: org, method: "oidc", subject: claims.Subject, email: claims.Email, emailVerified: claims.EmailVerified, name: claims.Name}
	if p := s.startSession(w, r, ss); p != nil {
		return p
	}
	s.log.Info("sign-in succeeded", "method", "oidc", "subject", claims.Subject, "email", claims.Email, "rule", rule, "org", org)
	if rec != nil {
		// Recorded in the organisation's log: the session belongs to it from now on.
		rec.authMethod, rec.authOrg = auditlog.AuthSession, s.byID[org]
	}
	clearCookie(w, loginCookie)
	w.Header().Set("Location", pending.next)
	w.WriteHeader(http.StatusSeeOther)
	return nil
}

// startSession stores ss as a new session with a fresh random ID and sets the session cookie.
// It also makes the session's CSRF token (ADR-0023 §1), so every sign-in method (OIDC, SAML)
// gives the web app a token for its writes. A session cookie this browser already holds is ended
// first (one browser, one session, and no session fixation). The caller writes the redirect.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, ss *session) *Problem {
	id, err := oidc.RandomString(32)
	if err != nil {
		s.log.Error("sign-in: random", "err", err)
		return internalError()
	}
	if ss.csrf, err = newCSRFToken(); err != nil {
		s.log.Error("sign-in: random", "err", err)
		return internalError()
	}
	key, _ := sessionKey(id)
	now := s.opts.Now()
	ss.created, ss.lastSeen = now, now
	a := s.auth
	a.mu.Lock()
	if old, err := r.Cookie(SessionCookie); err == nil {
		if k, ok := sessionKey(old.Value); ok {
			delete(a.sessions, k)
		}
	}
	if len(a.sessions) >= MaxSessions {
		for k, other := range a.sessions {
			if !now.Before(other.expiry()) {
				delete(a.sessions, k)
			}
		}
	}
	if len(a.sessions) >= MaxSessions {
		a.mu.Unlock()
		s.log.Error("sign-in refused: session limit reached", "limit", MaxSessions)
		return newProblem(http.StatusServiceUnavailable, ProblemBusy, "too many active sessions")
	}
	a.sessions[key] = ss
	a.mu.Unlock()
	setCookie(w, SessionCookie, id, SessionAbsoluteTimeout)
	return nil
}

// newCSRFToken is a session's CSRF token: 32 random bytes, base64url without padding.
func newCSRFToken() (string, error) { return oidc.RandomString(32) }

// handleLogout ends the session. Cross-site request forgery defence: the Origin header must be
// one of the server's own origins (SameSite=Lax alone does not stop a same-site sibling).
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) *Problem {
	origin := r.Header.Get("Origin")
	u, err := url.Parse(origin)
	if origin == "" || err != nil || u.Host == "" || !s.auth.origins[normOrigin(u.Scheme, u.Host)] {
		s.log.Warn("sign-out refused", "reason", "missing or foreign Origin header")
		return newProblem(http.StatusForbidden, ProblemOriginNotAllowed, "sign-out needs an Origin header naming this server")
	}
	if c, err := r.Cookie(SessionCookie); err == nil {
		if key, ok := sessionKey(c.Value); ok {
			a := s.auth
			a.mu.Lock()
			ss := a.sessions[key]
			delete(a.sessions, key)
			a.mu.Unlock()
			if ss != nil {
				s.log.Info("signed out", "subject", ss.subject)
				if rec := auditFrom(r.Context()); rec != nil {
					rec.authMethod, rec.subject, rec.email, rec.authOrg = auditlog.AuthSession, ss.subject, ss.email, s.byID[ss.org]
				}
			}
		}
	}
	clearCookie(w, SessionCookie)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *orgServer) handleMe(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	id, _ := r.Context().Value(identityKey{}).(*identity)
	if id == nil {
		return writeJSON(w, MeResponse{Method: "none", Permissions: authz.Sorted(unauthenticatedPermissions)})
	}
	out := MeResponse{Method: id.method, Subject: id.subject, Email: id.email, Name: id.name, TokenName: id.tokenName,
		Role: string(id.role), Permissions: authz.Sorted(id.perms)}
	if id.method == "token" {
		out.Scopes = authz.Sorted(id.scopes)
	}
	if id.method == "session" {
		out.CSRFToken = id.csrf
	}
	if id.method == "grant" || (id.role == authz.ExternalAuditor && s.creds.grants != nil) {
		// Only the caller's own active grants: what it may read, and until when.
		gs := []MeGrant{}
		for _, g := range id.grants {
			gs = append(gs, MeGrant{Name: g.Name, Runs: append([]string{}, g.Runs...), AuditLog: g.AuditLog, ExpiresAt: g.Expires})
		}
		out.Grants = &gs
		if id.method == "grant" {
			out.GrantName = id.grants[0].Name
		}
	}
	if !id.expiresAt.IsZero() {
		out.ExpiresAt = id.expiresAt.UTC().Format(time.RFC3339)
	}
	if s.multi {
		// The caller's own organisation, and for a person the organisations they may switch to
		// (ADR-0018 §4). A single-store server answers as before organisations existed.
		out.Organisation = &MeOrganisation{ID: s.id, Name: s.name}
		if id.method == "session" {
			ms := append([]MeOrganisation{}, id.memberOf...)
			out.Organisations = &ms
		}
	}
	return writeJSON(w, out)
}

// sanitize keeps a provider-supplied value short and printable for the log.
func sanitize(s string) string {
	if len(s) > 64 {
		s = s[:64]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r > 0x7e {
			return '?'
		}
		return r
	}, s)
}

// writePage writes a minimal HTML page with fixed text (nothing from the request is reflected).
func writePage(w http.ResponseWriter, status int, title, message string, retry bool) {
	h := w.Header()
	h.Set(headerContentSecurityPolicy, cspReport)
	h.Set("Content-Type", mediaHTML)
	w.WriteHeader(status)
	link := ""
	if retry {
		link = `<p><a href="` + PathLogin + `">Sign in again</a></p>`
	}
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>%s · EvidenceMesh</title></head>`+
		`<body style="font-family:system-ui,sans-serif;max-width:36rem;margin:4rem auto;padding:0 1rem"><h1>%s</h1><p>%s</p>%s</body></html>`+"\n",
		title, title, message, link)
}
