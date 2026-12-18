package api

import (
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc"
	"github.com/hassaankhalid225/evidence-mesh/internal/orgs"
	"github.com/hassaankhalid225/evidence-mesh/internal/samlsp"
)

// SAML 2.0 single sign-on for people (ADR-0025, PRD F-ADM-02): SP-initiated web browser SSO with
// a signed AuthnRequest out (HTTP-Redirect binding) and a signed assertion back (HTTP-POST
// binding). A successful sign-in starts the same server-side session as OIDC (ADR-0010 §7), so
// the rest of the server and the web app see no difference. internal/samlsp checks the
// Response; this file binds each sign-in to the browser that started it, maps the person to a
// role and an organisation through the roles files (ADR-0013, ADR-0018), and records the
// outcome in the audit log with a reason category (ADR-0021).

// SAML paths. All are under /auth/, so public (they are the sign-in flow itself).
const (
	PathSAMLMetadata = "/auth/saml/metadata"
	PathSAMLLogin    = "/auth/saml/login"
	PathSAMLACS      = "/auth/saml/acs"
	// PathAuthMethods is the public JSON route that tells the sign-in page which methods exist.
	PathAuthMethods = "/api/v1/auth/methods"
)

// samlCookie binds a SAML sign-in to the browser that started it. It must reach the ACS on the
// identity provider's cross-site form POST, which SameSite=Lax cookies do not, so it is
// SameSite=None (with Secure, HttpOnly and the __Host- prefix). It holds a random value only;
// the server keeps the request ID and the rest under its SHA-256.
const samlCookie = "__Host-em_saml"

// maxACSBody caps the ACS form body: the base64 SAMLResponse of samlsp.MaxMessageBytes and a
// RelayState, with room for form encoding.
const maxACSBody = 512 << 10

// SAMLOptions configures SAML sign-in (emserver --saml-*). The identity provider's metadata, the
// SP key and its certificate are read by the caller (from files or a URL); the key is never
// logged or served.
type SAMLOptions struct {
	// IdPMetadata is the identity provider's SAML metadata document (an EntityDescriptor).
	IdPMetadata []byte
	// ACSURL is this server's assertion consumer service URL as the identity provider reaches it:
	// https (http on loopback hosts only), with the path /auth/saml/acs.
	ACSURL string
	// EntityID is this server's SP entity ID. Empty: the metadata URL, the ACS URL's origin and
	// /auth/saml/metadata.
	EntityID string
	// Key signs AuthnRequests (RSA, at least 2048 bits); Cert is its certificate, published in
	// the SP metadata.
	Key  *rsa.PrivateKey
	Cert *x509.Certificate
	// EmailAttribute names the assertion attribute that holds the person's email address, used
	// for email entries of the roles files (the identity provider is the organisation's own, so
	// the address counts as verified, ADR-0025 §5). Empty: roles by subject only.
	EmailAttribute string
	// NameAttribute names the attribute that holds the display name (shown by /me). Optional.
	NameAttribute string
}

// samlState is the server's SAML service provider and its sign-ins in progress.
type samlState struct {
	sp                  *samlsp.SP
	acs                 *url.URL
	metadataURL         string
	emailAttr, nameAttr string
	// pending sign-ins, keyed by the SHA-256 of the browser's samlCookie value; guarded by the
	// authState mutex.
	pending map[[32]byte]*samlPending
}

type samlPending struct {
	requestID, next, org string
	client               string // loginClient of the start (per-client limit)
	created              time.Time
}

func newSAMLState(o *SAMLOptions, now time.Time) (*samlState, error) {
	acs, err := oidc.CheckURL(o.ACSURL)
	if err != nil {
		return nil, fmt.Errorf("api: SAML ACS URL: %w", err)
	}
	if acs.Path != PathSAMLACS || acs.RawQuery != "" || acs.Fragment != "" {
		return nil, fmt.Errorf("api: SAML ACS URL must be the server's origin and the path %s", PathSAMLACS)
	}
	idp, err := samlsp.ParseIdPMetadata(o.IdPMetadata, now)
	if err != nil {
		return nil, fmt.Errorf("api: %w", err)
	}
	st := &samlState{acs: acs, metadataURL: acs.Scheme + "://" + acs.Host + PathSAMLMetadata,
		emailAttr: o.EmailAttribute, nameAttr: o.NameAttribute, pending: map[[32]byte]*samlPending{}}
	entity := o.EntityID
	if entity == "" {
		entity = st.metadataURL
	}
	if st.sp, err = samlsp.New(samlsp.Config{EntityID: entity, ACSURL: o.ACSURL, Key: o.Key, Cert: o.Cert, IdP: idp}); err != nil {
		return nil, fmt.Errorf("api: %w", err)
	}
	return st, nil
}

// SAMLEntityID returns the SP entity ID and the metadata URL, or "" when SAML is off.
func (s *Server) SAMLEntityID() (entityID, metadataURL string) {
	if s.auth == nil || s.auth.saml == nil {
		return "", ""
	}
	return s.auth.saml.sp.EntityID, s.auth.saml.metadataURL
}

// handleSAMLMetadata serves the SP metadata (SAML metadata §2.4.4) for the identity provider's
// administrator: entity ID, ACS URL, the request-signing certificate. Public by design.
func (s *Server) handleSAMLMetadata(w http.ResponseWriter, r *http.Request) *Problem {
	if r.URL.RawQuery != "" {
		return badRequest("the SAML metadata takes no query parameters")
	}
	h := w.Header()
	h.Set("Content-Type", "application/samlmetadata+xml")
	h.Set("Content-Disposition", `inline; filename="evidencemesh-sp-metadata.xml"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(s.auth.saml.sp.Metadata())
	return nil
}

// handleSAMLLogin starts SP-initiated sign-in: a signed AuthnRequest to the identity provider,
// with its request ID kept server-side under a random value the browser holds in samlCookie.
// The query parameters are those of GET /auth/login: next, and org on a multi-organisation server.
func (s *Server) handleSAMLLogin(w http.ResponseWriter, r *http.Request) *Problem {
	next, org, p := s.loginQuery(r)
	if p != nil {
		return p
	}
	a, st, now := s.auth, s.auth.saml, s.opts.Now()
	// Per-client limits first, before the RSA signature or any state (loginlimit.go).
	client, p := s.admitLogin(w, r, now)
	if p != nil {
		return p
	}
	target, reqID, err := st.sp.AuthnRequestURL(now)
	if err != nil {
		s.log.Error("saml sign-in: AuthnRequest", "err", err)
		return internalError()
	}
	binding, err := oidc.RandomString(32)
	if err != nil {
		s.log.Error("saml sign-in: random", "err", err)
		return internalError()
	}
	a.mu.Lock()
	if len(st.pending) >= MaxPendingLogins {
		for k, pl := range st.pending {
			if now.Sub(pl.created) >= PendingLoginTTL {
				delete(st.pending, k)
			}
		}
	}
	if len(st.pending) >= MaxPendingLogins {
		a.mu.Unlock()
		s.log.Warn("saml sign-in refused: too many sign-ins in progress", "limit", MaxPendingLogins)
		return newProblem(http.StatusServiceUnavailable, ProblemBusy, "too many sign-ins in progress; try again in a few minutes")
	}
	st.pending[sha256.Sum256([]byte(binding))] = &samlPending{requestID: reqID, next: next, org: org, client: client, created: now}
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: samlCookie, Value: binding, Path: "/", MaxAge: int(PendingLoginTTL / time.Second),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteNoneMode})
	w.Header().Set("Location", target)
	w.WriteHeader(http.StatusFound)
	return nil
}

// loginQuery reads the query of a sign-in start: next (a local path, else "/") and, on a
// multi-organisation server, org (an organisation ID; whether it exists and names the person is
// decided at the end of the sign-in, with one answer for both, so organisations cannot be
// enumerated here).
func (s *Server) loginQuery(r *http.Request) (next, org string, p *Problem) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return "", "", badRequest("malformed query string")
	}
	for k, v := range q {
		switch {
		case !s.multi && (k != "next" || len(v) != 1):
			return "", "", badRequest("the only query parameter is next, given once")
		case s.multi && ((k != "next" && k != "org") || len(v) != 1):
			return "", "", badRequest("the query parameters are next and org, each given at most once")
		}
	}
	org = q.Get("org")
	if _, given := q["org"]; given && !orgs.IDRE.MatchString(org) {
		return "", "", badRequest("org must be an organisation ID")
	}
	return safeNext(q.Get("next")), org, nil
}

// takeSAMLPending removes and returns the browser's pending SAML sign-in (single use), or nil.
func (s *Server) takeSAMLPending(r *http.Request) *samlPending {
	c, err := r.Cookie(samlCookie)
	if err != nil || len(c.Value) > 64 {
		return nil
	}
	key := sha256.Sum256([]byte(c.Value))
	a := s.auth
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.saml.pending[key]
	delete(a.saml.pending, key)
	return p
}

// Reason categories of a SAML sign-in the server itself refuses (internal/samlsp has the rest).
const (
	samlReasonNoRequest  = "no-request"  // no sign-in of this browser is waiting (cookie missing, unknown, used or expired)
	samlReasonBadForm    = "bad-form"    // not a form POST with one SAMLResponse
	samlReasonNotAllowed = "not-allowed" // no roles file names the person, or not the organisation asked for
)

// handleSAMLACS is the assertion consumer service: the identity provider's HTTP-POST of the
// Response. The browser must hold the samlCookie of a sign-in started here less than
// PendingLoginTTL ago (single use); the Response must answer that sign-in's AuthnRequest and pass
// every check of samlsp.ParseResponse; and a roles file must name the person. Then a session
// starts exactly as after OIDC sign-in. Every outcome is an audit entry (action auth.saml-sign-in)
// with a reason category; nothing from the Response is logged but the reason, a fixed detail and,
// on success or refusal by role, the person's subject and email.
func (s *Server) handleSAMLACS(w http.ResponseWriter, r *http.Request) *Problem {
	rec := auditFrom(r.Context())
	clear := func() {
		http.SetCookie(w, &http.Cookie{Name: samlCookie, Value: "", Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteNoneMode})
	}
	failed := func(status int, reason, detail string) *Problem {
		s.log.Warn("sign-in failed", "method", "saml", "reason", reason, "detail", detail)
		if rec != nil {
			rec.outcome, rec.reason = auditlog.OutcomeFailed, reason
		}
		clear()
		writePage(w, status, "Sign-in failed", "Sign-in did not complete. Please start again.", true)
		return nil
	}
	// The pending sign-in is taken first, so a Response that fails any later check also uses it up.
	pending := s.takeSAMLPending(r)
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/x-www-form-urlencoded" {
		return failed(http.StatusUnsupportedMediaType, samlReasonBadForm, "not an HTML form POST")
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxACSBody))
	if err != nil {
		return failed(http.StatusRequestEntityTooLarge, samlReasonBadForm, "form body larger than the limit")
	}
	form, err := url.ParseQuery(string(body))
	if err != nil || len(form["SAMLResponse"]) != 1 || len(form["RelayState"]) > 1 || len(form.Get("RelayState")) > 80 {
		// RelayState is at most 80 bytes (SAML bindings §3.5.3); this server sends none and ignores it.
		return failed(http.StatusBadRequest, samlReasonBadForm, "the form must carry exactly one SAMLResponse (and at most one RelayState of at most 80 bytes)")
	}
	now := s.opts.Now()
	if pending == nil || now.Sub(pending.created) >= PendingLoginTTL {
		// No sign-in of this browser is waiting: unsolicited (IdP-initiated) sign-in, a replayed
		// form, another browser's Response, or a sign-in older than PendingLoginTTL.
		return failed(http.StatusBadRequest, samlReasonNoRequest, "no SAML sign-in of this browser is waiting (IdP-initiated sign-in is not supported)")
	}
	st := s.auth.saml
	as, err := st.sp.ParseResponse(form.Get("SAMLResponse"), samlsp.Expect{RequestID: pending.requestID, RequestIssued: pending.created}, now)
	if err != nil {
		var se *samlsp.Error
		if errors.As(err, &se) {
			return failed(http.StatusBadRequest, string(se.Reason), se.Detail)
		}
		return failed(http.StatusBadRequest, string(samlsp.ReasonMalformed), "unexpected error")
	}
	// The person: the NameID, prefixed so that it can never equal an OIDC subject in a roles
	// file; the email and name from the configured attributes.
	subject := samlSubjectPrefix + as.NameID
	email := strings.TrimSpace(as.Attribute(st.emailAttr))
	if st.emailAttr == "" {
		email = ""
	}
	name := ""
	if st.nameAttr != "" {
		name = as.Attribute(st.nameAttr)
	}
	verified := email != ""
	if rec != nil {
		rec.authMethod, rec.subject, rec.email = auditlog.AuthNone, subject, email
	}
	org := s.sessionOrg(subject, email, verified, pending.org)
	if o := s.byID[org]; o == nil || !o.member(subject, email, verified) {
		if rec != nil {
			rec.outcome, rec.reason = auditlog.OutcomeRefused, samlReasonNotAllowed
		}
		s.log.Warn("sign-in refused", "method", "saml", "reason", "no roles file names this person, or not the organisation asked for",
			"subject", subject, "email", email, "requestedOrg", pending.org)
		clear()
		writePage(w, http.StatusForbidden, "Not allowed", "This account is not allowed to use this EvidenceMesh server. Ask its operator for access.", false)
		return nil
	}
	ss := &session{org: org, method: "saml", subject: subject, email: email, emailVerified: verified, name: name, notAfter: as.SessionNotOnOrAfter}
	if p := s.startSession(w, r, ss); p != nil {
		return p
	}
	s.log.Info("sign-in succeeded", "method", "saml", "subject", subject, "email", email, "org", org)
	if rec != nil {
		rec.authMethod, rec.authOrg = auditlog.AuthSession, s.byID[org]
	}
	clear()
	w.Header().Set("Location", pending.next)
	w.WriteHeader(http.StatusSeeOther)
	return nil
}

// samlSubjectPrefix starts the subject of every SAML-signed-in person (roles files name them as
// "saml:" and the NameID).
const samlSubjectPrefix = "saml:"

// AuthMethods is GET /api/v1/auth/methods: how people can sign in to this server, for the web
// app's sign-in page and Settings. Public: it says only what the sign-in routes themselves show.
type AuthMethods struct {
	Methods []AuthMethod `json:"methods"`
}

// AuthMethod is one way to sign in.
type AuthMethod struct {
	Method    string `json:"method"`    // "oidc" or "saml"
	LoginPath string `json:"loginPath"` // where to send the browser (with ?next=… and, with several organisations, &org=…)
	// SAML only: what the identity provider's administrator needs (all public in the SP metadata).
	EntityID    string `json:"entityId,omitempty"`
	MetadataURL string `json:"metadataUrl,omitempty"`
	ACSURL      string `json:"acsUrl,omitempty"`
}

func (s *Server) handleAuthMethods(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	out := AuthMethods{Methods: []AuthMethod{}}
	if s.auth != nil && s.auth.provider != nil {
		out.Methods = append(out.Methods, AuthMethod{Method: "oidc", LoginPath: PathLogin})
	}
	if s.auth != nil && s.auth.saml != nil {
		st := s.auth.saml
		out.Methods = append(out.Methods, AuthMethod{Method: "saml", LoginPath: PathSAMLLogin, EntityID: st.sp.EntityID,
			MetadataURL: st.metadataURL, ACSURL: st.sp.ACSURL})
	}
	return writeJSON(w, out)
}
