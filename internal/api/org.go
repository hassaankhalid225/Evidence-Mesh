package api

import (
	"crypto/ed25519"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
	"github.com/hassaankhalid225/evidence-mesh/internal/orgs"
)

// Organisations (ADR-0018, PRD F-ADM-06 / FR-ADM-04). One server may serve several organisations.
// Each has its own run store, trust material, change watcher directory and credential files
// (API tokens, roles, auditor grants), and the server builds one set of handlers per organisation
// that holds those and nothing of any other organisation. No route takes an organisation: the
// front (Server) resolves it from the caller's credential and hands the request to that
// organisation's handlers.

// OrgOptions configures one organisation of a multi-organisation server (NewMulti). Each field
// after Name means what the Options field of the same name means for a single store.
type OrgOptions struct {
	ID   string // orgs.IDRE
	Name string // display name, shown by /me and the web app
	// Store is the organisation's run store directory. It must exist.
	Store string

	TrustedKeysPEM    [][]byte
	TSARootsPEM       [][]byte
	KeyHistory        []byte
	WatchDir          string
	APITokensFile     string
	RolesFile         string
	AuditorGrantsFile string
	// AlertRoutesFile is the organisation's alert routes file (ADR-0023), edited through the API.
	AlertRoutesFile string
	// AuditLog is the organisation's audit log (ADR-0021); its organisation must be ID. Nil: an
	// in-memory log.
	AuditLog *auditlog.Log
}

// NewMulti returns a server for several organisations (ADR-0018). opts holds what they share
// (limits, clock, logger, allowed hosts, public URL, OIDC sign-in, web app); its per-store fields
// (trust material, watch directory and credential files) must be empty, because each organisation
// has its own in list.
//
// Authentication is required: an API token or grant token belongs to the organisation whose file
// holds its hash, and a session to the organisation it was signed in to, which must have a roles
// file that names the person.
func NewMulti(list []OrgOptions, opts Options) (*Server, error) {
	if len(opts.TrustedKeysPEM) > 0 || len(opts.TSARootsPEM) > 0 || opts.KeyHistory != nil || opts.WatchDir != "" ||
		opts.APITokensFile != "" || opts.RolesFile != "" || opts.AuditorGrantsFile != "" || opts.AlertRoutesFile != "" {
		return nil, errors.New("api: with several organisations, trust material, the watch directory and credential files are set per organisation (OrgOptions), not in Options")
	}
	if opts.VendorFeed {
		// The vendor-feed entitlement belongs to one organisation; the preview has no per-organisation
		// switch yet, so it is not offered on a multi-organisation server (deny by default).
		return nil, errors.New("api: the vendor feed preview is available on a single-store server only, not with several organisations")
	}
	return build(list, opts, true)
}

// orgServer serves one organisation: its store, trust material, watch directory, credential files
// and verified-ledger cache. Every handler of an organisation is a method of its orgServer.
type orgServer struct {
	id, name string
	multi    bool // part of a multi-organisation server (NewMulti)
	authOn   bool // the server has an authentication method
	store    bundle.Store
	opts     Options             // the server's options with this organisation's per-store fields
	trusted  []ed25519.PublicKey // operator-supplied keys, parsed at start
	roots    *x509.CertPool      // operator-supplied TSA roots, parsed at start
	log      *slog.Logger
	verify   chan struct{} // semaphore for pack verification, shared by every organisation
	creds    orgCreds
	mux      *http.ServeMux
	audit    *auditlog.Log   // this organisation's audit log, and no other's (ADR-0021)
	idem     *idemStore      // this organisation's idempotency keys (ADR-0023 §3)
	origins  map[string]bool // the server's own origins, for the CSRF check (nil: no sign-in)
	jobs     *orgJobs        // this organisation's pack jobs, in its own store (ADR-0024)
	runner   *jobRunner      // the server's worker pool

	mu    sync.Mutex
	cache *snapshot // last verified ledger, keyed by the SHA-256 of the file bytes
}

// orgCreds are an organisation's credential files.
type orgCreds struct {
	tokens *apitoken.Set  // nil: no API tokens
	roles  *authz.RoleSet // nil: no roles file
	grants *grant.Set     // nil: no External Auditor grants
}

func newOrgServer(oo OrgOptions, opts Options, multi, authOn bool, verify chan struct{}) (*orgServer, error) {
	at := "api: "
	if multi {
		at = fmt.Sprintf("api: organisation %q: ", oo.ID)
	}
	if oo.Store == "" {
		return nil, errors.New(at + "store directory is required")
	}
	st, err := os.Stat(oo.Store)
	if err != nil {
		return nil, fmt.Errorf("%sstore: %w", at, err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%sstore %s is not a directory", at, oo.Store)
	}
	opts.TrustedKeysPEM, opts.TSARootsPEM, opts.KeyHistory, opts.WatchDir = oo.TrustedKeysPEM, oo.TSARootsPEM, oo.KeyHistory, oo.WatchDir
	opts.APITokensFile, opts.RolesFile, opts.AuditorGrantsFile = oo.APITokensFile, oo.RolesFile, oo.AuditorGrantsFile
	opts.AlertRoutesFile = oo.AlertRoutesFile
	o := &orgServer{id: oo.ID, name: oo.Name, multi: multi, authOn: authOn, store: bundle.Store{Root: filepath.Clean(oo.Store)},
		opts: opts, log: opts.Logger, verify: verify, audit: oo.AuditLog, idem: newIdemStore(),
		jobs: &orgJobs{dir: filepath.Join(filepath.Clean(oo.Store), DirStoreJobs)}}
	if o.audit == nil {
		o.audit = memoryAuditLog(oo.ID)
	}
	if o.audit.Org() != oo.ID {
		return nil, fmt.Errorf("%sthe audit log given is organisation %q's", at, o.audit.Org())
	}
	if multi {
		o.log = opts.Logger.With("org", oo.ID)
	}
	for i, b := range oo.TrustedKeysPEM {
		k, err := evidence.ParsePublicKeyPEM(b)
		if err != nil {
			return nil, fmt.Errorf("%strusted key %d: %w", at, i+1, err)
		}
		o.trusted = append(o.trusted, k)
	}
	if len(oo.TSARootsPEM) > 0 {
		o.roots = x509.NewCertPool()
		for i, b := range oo.TSARootsPEM {
			if !o.roots.AppendCertsFromPEM(b) {
				return nil, fmt.Errorf("%sTSA root %d is not a PEM certificate", at, i+1)
			}
		}
	}
	if oo.APITokensFile != "" {
		if o.creds.tokens, err = apitoken.Open(oo.APITokensFile); err != nil {
			return nil, fmt.Errorf("%sAPI tokens: %w", at, err)
		}
	}
	if oo.AuditorGrantsFile != "" {
		if o.creds.grants, err = grant.Open(oo.AuditorGrantsFile); err != nil {
			return nil, fmt.Errorf("%sauditor grants: %w", at, err)
		}
	}
	if oo.RolesFile != "" {
		if opts.OIDC == nil && opts.SAML == nil {
			return nil, errors.New(at + "a roles file needs OIDC or SAML sign-in (roles are for people; API tokens have scopes)")
		}
		if o.creds.roles, err = authz.OpenRoles(oo.RolesFile); err != nil {
			return nil, fmt.Errorf("%sroles: %w", at, err)
		}
	}
	return o, nil
}

// checkOrgs checks a multi-organisation configuration before anything is opened: well-formed,
// unique IDs and names, authentication configured, and no store, watch directory or credential
// file shared by two organisations (orgs.Check compares the files on disk).
func checkOrgs(list []OrgOptions, opts Options) error {
	if len(list) == 0 {
		return errors.New("api: no organisation configured")
	}
	ids, names := map[string]bool{}, map[string]bool{}
	paths := make([]orgs.Organisation, 0, len(list))
	credentials := false
	for _, o := range list {
		if !orgs.IDRE.MatchString(o.ID) {
			return fmt.Errorf("api: organisation ID %q is not well formed (%s)", o.ID, orgs.IDRE)
		}
		if ids[o.ID] || (o.Name != "" && names[o.Name]) {
			return fmt.Errorf("api: organisation %q: its ID or name is used twice", o.ID)
		}
		ids[o.ID], names[o.Name] = true, o.Name != ""
		credentials = credentials || o.APITokensFile != "" || o.AuditorGrantsFile != "" || (o.RolesFile != "" && (opts.OIDC != nil || opts.SAML != nil))
		paths = append(paths, orgs.Organisation{ID: o.ID, Store: filepath.Clean(o.Store), WatchDir: cleanOrEmpty(o.WatchDir),
			APITokens: cleanOrEmpty(o.APITokensFile), Roles: cleanOrEmpty(o.RolesFile), AuditorGrants: cleanOrEmpty(o.AuditorGrantsFile),
			AlertRoutes: cleanOrEmpty(o.AlertRoutesFile)})
	}
	if !credentials {
		return errors.New("api: several organisations need authentication (OIDC or SAML with roles files, API tokens or auditor grants): the organisation is taken from the credential")
	}
	// The same lexical and on-disk distinctness the organisations file gets (orgs.Parse, orgs.Check).
	owner := map[string]string{}
	for _, o := range paths {
		for _, p := range []string{o.Store, o.WatchDir, o.APITokens, o.Roles, o.AuditorGrants, o.AlertRoutes} {
			if p == "" {
				continue
			}
			if prev, dup := owner[p]; dup && prev != o.ID {
				return fmt.Errorf("api: organisations %q and %q share %s; each organisation needs its own", prev, o.ID, p)
			}
			owner[p] = o.ID
		}
	}
	if err := orgs.Check(paths); err != nil {
		return err
	}
	_, err := orgs.CheckCredentials(paths)
	return err
}

func cleanOrEmpty(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

// checkOrgCredentials refuses an organisation nobody can reach. people is whether people can sign
// in (OIDC or SAML). (A token or grant token hash held by two organisations is refused earlier, by
// orgs.CheckCredentials in checkOrgs.)
func checkOrgCredentials(list []*orgServer, people bool) error {
	if people {
		roles := false
		for _, o := range list {
			roles = roles || o.creds.roles != nil
		}
		if !roles {
			return errors.New("api: sign-in for people (OIDC or SAML) with several organisations needs a roles file in at least one: a session belongs to an organisation whose roles file names the person")
		}
	}
	for _, o := range list {
		if o.creds.tokens == nil && o.creds.grants == nil && (o.creds.roles == nil || !people) {
			return fmt.Errorf("api: organisation %q has no API tokens, no auditor grants and no roles file with OIDC or SAML sign-in: nobody could reach it", o.id)
		}
	}
	return nil
}

// anyTokens reports whether any organisation accepts API tokens.
func (s *Server) anyTokens() bool {
	for _, o := range s.orgs {
		if o.creds.tokens != nil {
			return true
		}
	}
	return false
}

// anyGrants reports whether any organisation has an auditor grants file.
func (s *Server) anyGrants() bool {
	for _, o := range s.orgs {
		if o.creds.grants != nil {
			return true
		}
	}
	return false
}

// lookupToken finds the organisation whose token file holds tok. The token is looked up in every
// organisation's file; it resolves only when exactly one file holds it (valid or expired). A file
// that cannot be used refuses its own organisation's tokens only. reason is "" on success.
func (s *Server) lookupToken(tok string) (o *orgServer, e apitoken.Entry, reason string) {
	held := 0 // files that hold the token, valid or expired
	malformed, expired := false, false
	var unavailable []*orgServer
	for _, c := range s.orgs {
		if c.creds.tokens == nil {
			continue
		}
		ce, err := c.creds.tokens.Lookup(tok)
		switch {
		case err == nil:
			held++
			o, e = c, ce
		case errors.Is(err, apitoken.ErrMalformed):
			malformed = true
		case errors.Is(err, apitoken.ErrExpired):
			held++
			expired = true
		case errors.Is(err, apitoken.ErrUnknown):
		default:
			unavailable = append(unavailable, c)
		}
	}
	switch {
	case malformed:
		return nil, apitoken.Entry{}, "malformed token"
	case held > 1:
		s.log.Error("an API token is held by several organisations' token files; refused (a token belongs to one organisation)")
		return nil, apitoken.Entry{}, "token in several organisations"
	case o != nil:
		return o, e, ""
	case expired:
		return nil, apitoken.Entry{}, "expired token"
	case len(unavailable) > 0:
		for _, c := range unavailable {
			c.log.Error("API token file cannot be used; refusing every token", "file", c.creds.tokens.Path())
		}
		return nil, apitoken.Entry{}, "token file unavailable"
	}
	return nil, apitoken.Entry{}, "unknown token"
}

// lookupGrantToken finds the organisation whose grants file holds tok, like lookupToken.
func (s *Server) lookupGrantToken(tok string) (o *orgServer, g grant.Grant, reason string) {
	held := 0
	var why string
	var unavailable []*orgServer
	now := s.opts.Now()
	for _, c := range s.orgs {
		if c.creds.grants == nil {
			continue
		}
		cg, err := c.creds.grants.LookupToken(tok, now)
		switch {
		case err == nil:
			held++
			o, g = c, cg
		case errors.Is(err, grant.ErrMalformed):
			return nil, grant.Grant{}, "malformed grant token"
		case errors.Is(err, grant.ErrExpired):
			held++
			why = "grant expired"
		case errors.Is(err, grant.ErrRevoked):
			held++
			why = "grant revoked"
		case errors.Is(err, grant.ErrUnknown):
		default:
			unavailable = append(unavailable, c)
		}
	}
	switch {
	case held > 1:
		s.log.Error("a grant token is held by several organisations' grants files; refused (a grant belongs to one organisation)")
		return nil, grant.Grant{}, "grant token in several organisations"
	case o != nil:
		return o, g, ""
	case why != "":
		return nil, grant.Grant{}, why
	case len(unavailable) > 0:
		for _, c := range unavailable {
			c.log.Error("auditor grants file cannot be used; refusing every grant", "file", c.creds.grants.Path())
		}
		return nil, grant.Grant{}, "grants file unavailable"
	}
	return nil, grant.Grant{}, "unknown grant token"
}

// member reports whether organisation o's roles file names the person (any role). A roles file
// that cannot be used names nobody (fail closed).
func (o *orgServer) member(subject, email string, emailVerified bool) bool {
	if o.creds.roles == nil {
		return false
	}
	_, ok, err := o.creds.roles.Lookup(subject, email, emailVerified)
	return ok && err == nil
}

// sessionOrg chooses the organisation a new session is bound to (ADR-0018 §3): the requested one
// when its roles file names the person, or, with none requested, the first organisation in
// configuration order whose roles file names the person. A single-store server has one
// organisation and no membership check (its behaviour before organisations). "" means refused.
func (s *Server) sessionOrg(subject, email string, emailVerified bool, requested string) string {
	if !s.multi {
		return s.orgs[0].id
	}
	if requested != "" {
		if o := s.byID[requested]; o != nil && o.member(subject, email, emailVerified) {
			return o.id
		}
		return ""
	}
	for _, o := range s.orgs {
		if o.member(subject, email, emailVerified) {
			return o.id
		}
	}
	return ""
}

// memberships lists the organisations whose roles files name the person, in configuration order.
func (s *Server) memberships(subject, email string, emailVerified bool) []MeOrganisation {
	out := []MeOrganisation{}
	for _, o := range s.orgs {
		if o.member(subject, email, emailVerified) {
			out = append(out, MeOrganisation{ID: o.id, Name: o.name})
		}
	}
	return out
}

// memoryAuditLog returns an empty in-memory audit log for org (an ID already checked).
func memoryAuditLog(org string) *auditlog.Log {
	m, err := auditlog.NewMemory(org)
	if err != nil {
		panic(err) // org was validated by the caller
	}
	return auditlog.New(m)
}
