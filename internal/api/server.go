package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"path"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/orgs"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// Store key directory files (written by `emctl demo --store`, `emctl schedule` and `emctl keys`).
const (
	DirStoreKeys     = "keys"
	FileStoreRootKey = "root-key.pub.pem"
	FileStoreHistory = "history.jsonl"
	FileStoreTSARoot = "dev-tsa-root.pem"
)

// DefaultAddr is the default listen address: loopback only. emserver refuses a non-loopback
// address unless an authentication method is configured or --no-auth-behind-proxy is given.
const DefaultAddr = "127.0.0.1:8080"

// Defaults for Options.
const (
	DefaultMaxLedgerBytes       = 256 << 20
	DefaultMaxConcurrentVerify  = 4
	defaultRunsLimit            = 50
	maxRunsLimit                = 200
	maxFilterLen                = 512
	cspJSON                     = "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; sandbox"
	cspReport                   = "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; sandbox"
	mediaJSON                   = "application/json"
	mediaHTML                   = "text/html; charset=utf-8"
	mediaYAML                   = "application/yaml"
	headerContentSecurityPolicy = "Content-Security-Policy"
)

// Options configures a Server. The zero value is usable.
type Options struct {
	// TrustedKeysPEM are publisher public keys obtained independently of the store (PEM). When
	// empty, <store>/keys/root-key.pub.pem is read on every verification; when that is missing too,
	// the verifier falls back to the keys shipped in each pack and says so (check V01 warning).
	TrustedKeysPEM [][]byte
	// TSARootsPEM are trusted RFC 3161 TSA root certificates (PEM). When empty,
	// <store>/keys/dev-tsa-root.pem is used if present; otherwise the pack's own root (V04 warning).
	TSARootsPEM [][]byte
	// KeyHistory is the publisher key history obtained independently. When nil,
	// <store>/keys/history.jsonl is used if present; otherwise the copy shipped in each pack.
	KeyHistory []byte
	// AllowedHosts, when non-empty, is the exact list of Host header values accepted (host:port
	// as the client sends it). Other hosts get 403. This blocks DNS-rebinding attacks on a
	// loopback listener. Empty = no Host check.
	AllowedHosts []string
	// MaxLedgerBytes caps the ledger file size read per request (default 256 MiB).
	MaxLedgerBytes int64
	// MaxConcurrentVerify caps concurrent pack verifications and report renderings (default 4).
	MaxConcurrentVerify int
	// MaxPackBytes caps the total size of the pack files read for one ZIP download of a run's
	// evidence pack (default DefaultMaxPackBytes, 256 MiB). The pack is held in memory and copied
	// to a temporary directory for verification while the archive is built.
	MaxPackBytes int64
	// Now is the clock used for report generation times (default time.Now).
	Now func() time.Time
	// Logger receives server-side error details that are not sent to clients (default: discard).
	Logger *slog.Logger
	// PublicURL is the server's absolute public base URL (https://host[:port][/prefix]), from
	// configuration and never from a request. The RSS feed needs it (RSS requires an absolute
	// channel link) and answers 404 without it; the JSON feed then names its home page and own URL.
	PublicURL string
	// VendorFeed switches on the vendor feed preview (F-FEED-03): GET /api/v1/vendor-feed.json,
	// for callers with the permission feed:vendor. Off: the route answers 404. Switching it on is
	// the organisation's vendor-feed entitlement; the permission says who may use it.
	VendorFeed bool
	// WatchDir is the change watcher's directory (emctl watch --dir). When empty, /api/v1/changes
	// answers 404 and the drift feed carries drift events only.
	WatchDir string
	// OIDC, when set, enables sign-in for people (ADR-0010) and the /auth/* routes.
	OIDC *OIDCOptions
	// SAML, when set, enables SAML 2.0 single sign-on for people (ADR-0025) and the /auth/saml/*
	// routes. Like OIDC it starts a server-side session; unlike OIDC it has no allow-list: a
	// person may sign in only when a roles file names them, so it needs one.
	SAML *SAMLOptions
	// APITokensFile, when set, enables API tokens: the JSON Lines file of token hashes written by
	// `emctl tokens` (internal/apitoken). It is re-read when it changes.
	APITokensFile string
	// RolesFile, when set, gives signed-in people their roles (ADR-0013): the JSON file read by
	// authz.ParseRoles, re-read when it changes. It needs OIDC. Without it, every person the
	// allow-list admits has the permission "read" only.
	RolesFile string
	// AuditorGrantsFile, when set, enables External Auditor grants (ADR-0013 §4, FR-ADM-05): the
	// JSON Lines file written by `emctl grants` (internal/grant), re-read when it changes. A grant
	// lets one auditor read only the runs it names until it expires. A grant held by a person
	// applies only when the roles file gives that person the role External Auditor; a grant token
	// (Authorization: Bearer ema_…) needs neither OIDC nor a roles file. Expiry is checked on
	// every request against Now.
	AuditorGrantsFile string
	// AlertRoutesFile, when set, is the alert routes file (YAML, the one `emctl alerts --routes` and
	// `emctl schedule --routes` read) that GET/POST/PUT/DELETE /api/v1/alerts/routes manage
	// (ADR-0023). Unset: those routes answer 404 not-configured.
	AlertRoutesFile string
	// AlertAllowLoopback lets a route written through the API name a webhook on a loopback address
	// or localhost, over http or https, and lets the test-send connect to loopback for a URL
	// written that way (tests and local demos). It is the only exception to the destination rule
	// (ADR-0023 §5a): otherwise a route must be https, may not name a non-public address, and a
	// test-send connects only to public addresses, checked on the resolved address when it
	// connects (alert.Destinations).
	AlertAllowLoopback bool
	// alertLookup resolves webhook host names for test-sends (tests only; nil: the system resolver).
	alertLookup func(ctx context.Context, host string) ([]netip.Addr, error)
	// TrustedProxies are the reverse proxies whose X-Forwarded-For is believed when counting
	// sign-in starts per client (loginlimit.go). Only those limits use it: the audit log still
	// records the TCP peer (ADR-0021). Empty: the peer is the client.
	TrustedProxies []netip.Prefix
	// SPA is the built web app (index.html and assets/), served without authentication for every
	// path outside /api/ and /auth/. Nil = no web app (emserver built without the webui tag).
	SPA fs.FS
	// AuditLog is the tamper-evident audit log (ADR-0021). For New, the store's organisation's log
	// (its organisation must be orgs.DefaultID); it also receives the entries of requests refused
	// before authentication. For NewMulti, the server's own log (organisation auditlog.ServerOrg)
	// for requests that belong to no organisation; each organisation's log is in OrgOptions. Nil:
	// an in-memory log (entries are lost when the process ends; emserver warns at start).
	AuditLog *auditlog.Log
	// AuditSigner signs audit tree heads on demand (GET /api/v1/audit/export). Nil: the export
	// answers 503 audit-unavailable; listing still works.
	AuditSigner evidence.Signer
	// PackSigner signs the period Validation Evidence Packs generated on the server (ADR-0024): a
	// file key (emserver --pack-key) or an AWS KMS key (--kms-key, ADR-0020). It signs only while
	// the organisation's key history says it may. Nil: creating a period-pack job answers 503
	// signing-unavailable; the preview and run-pack exports still work. Never a key sent in a
	// request: no route accepts key material.
	PackSigner evidence.Signer
	// PackTSA time-stamps generated packs (emserver --pack-tsa-url). Nil: each organisation's
	// store development TSA (<store>/keys/dev-tsa-*.pem) when it has one, else 503.
	PackTSA evidence.Timestamper
	// PackTSARootPEM is the TSA root shipped in packs PackTSA stamps; nil for a production TSA,
	// whose root verifiers obtain independently.
	PackTSARootPEM []byte
	// PackJobs bounds the pack job runner (workers, jobs per organisation, result size, retention).
	PackJobs PackJobLimits
}

// Server is the HTTP API over one run store, or over several organisations' run stores
// (NewMulti, ADR-0018). It is safe for concurrent use.
//
// The Server itself is the front: security headers, the Host check, the web app's files, the
// public routes and authentication. Every other route is served by one organisation's handlers
// (orgServer), chosen from the caller's credential; each organisation's handlers hold its store,
// trust material, credential files and ledger cache, and nothing of any other organisation.
type Server struct {
	opts   Options
	log    *slog.Logger
	auth   *authState   // shared sign-in state (OIDC, sessions); nil: no authentication configured
	orgs   []*orgServer // in configuration order; exactly one for New
	byID   map[string]*orgServer
	multi  bool           // built by NewMulti
	routes []route        // the route table, bound to the first organisation (the same for every one)
	public *http.ServeMux // the public routes: health, the OpenAPI document and /auth/*
	// audit receives the entries of requests that reach no organisation (ADR-0021): the
	// organisation's log on a single-store server, the server's own log with several.
	audit *auditlog.Log
	// runner runs pack generation jobs for every organisation (ADR-0024).
	runner *jobRunner
}

type route struct {
	Method  string
	Pattern string // path pattern, as in the OpenAPI document ({name} wildcards)
	// Perm is what the caller needs (ADR-0013): permPublic, permAuthenticated or one of
	// authz.Permissions. New refuses a route without one, so no route can skip the check.
	Perm    authz.Permission
	Handler func(w http.ResponseWriter, r *http.Request) *Problem
	// Action names what the route does in the audit log (ADR-0021), e.g. "run.read". New refuses
	// a route without one.
	Action string
}

// New returns a server for the run store at storeDir. The directory must exist. Operator-supplied
// trust material in opts is parsed now; a malformed key or root is an error. The store is served
// as one organisation (internal ID "default") and the server behaves as it did before
// organisations existed (ADR-0018 §5).
func New(storeDir string, opts Options) (*Server, error) {
	if storeDir == "" {
		return nil, errors.New("api: store directory is required")
	}
	if opts.RolesFile != "" && opts.OIDC == nil && opts.SAML == nil {
		return nil, errors.New("api: a roles file needs OIDC or SAML sign-in (roles are for people; API tokens have scopes)")
	}
	if opts.SAML != nil && opts.RolesFile == "" {
		return nil, errors.New("api: SAML sign-in needs a roles file: a person may sign in only when it names them (ADR-0025)")
	}
	if opts.AuditLog == nil {
		opts.AuditLog = memoryAuditLog(orgs.DefaultID)
	}
	if opts.AuditLog.Org() != orgs.DefaultID {
		return nil, fmt.Errorf("api: the audit log is organisation %q's; a single store's is %q", opts.AuditLog.Org(), orgs.DefaultID)
	}
	org := OrgOptions{ID: orgs.DefaultID, Store: storeDir, TrustedKeysPEM: opts.TrustedKeysPEM, TSARootsPEM: opts.TSARootsPEM,
		KeyHistory: opts.KeyHistory, WatchDir: opts.WatchDir, APITokensFile: opts.APITokensFile, RolesFile: opts.RolesFile,
		AuditorGrantsFile: opts.AuditorGrantsFile, AlertRoutesFile: opts.AlertRoutesFile, AuditLog: opts.AuditLog}
	return build([]OrgOptions{org}, opts, false)
}

// build makes the server for list (one organisation for New, any number for NewMulti).
func build(list []OrgOptions, opts Options, multi bool) (*Server, error) {
	if opts.MaxLedgerBytes <= 0 {
		opts.MaxLedgerBytes = DefaultMaxLedgerBytes
	}
	if opts.MaxConcurrentVerify <= 0 {
		opts.MaxConcurrentVerify = DefaultMaxConcurrentVerify
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.PublicURL != "" {
		if err := watch.CheckFeedURL(opts.PublicURL); err != nil {
			return nil, fmt.Errorf("api: public URL: %w", err)
		}
		opts.PublicURL = strings.TrimRight(opts.PublicURL, "/")
	}
	if opts.Logger == nil {
		// DiscardHandler reports every level disabled, so no log record (the per-request line
		// included) is even formatted when nobody reads the log.
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.SPA != nil {
		if _, err := fs.Stat(opts.SPA, "index.html"); err != nil {
			return nil, fmt.Errorf("api: web app has no index.html: %w", err)
		}
	}
	s := &Server{opts: opts, log: opts.Logger, multi: multi, byID: map[string]*orgServer{}, audit: opts.AuditLog,
		runner: newJobRunner(opts.PackJobs)}
	if multi {
		if err := checkOrgs(list, opts); err != nil {
			return nil, err
		}
		if s.audit == nil {
			s.audit = memoryAuditLog(auditlog.ServerOrg)
		}
		if s.audit.Org() != auditlog.ServerOrg {
			return nil, fmt.Errorf("api: the server's own audit log must be organisation %q's, not %q's", auditlog.ServerOrg, s.audit.Org())
		}
	}
	credentials := false
	for _, o := range list {
		credentials = credentials || o.APITokensFile != "" || o.AuditorGrantsFile != ""
	}
	var err error
	if s.auth, err = newAuth(&opts, opts.OIDC != nil || opts.SAML != nil || credentials); err != nil {
		return nil, err
	}
	verify := make(chan struct{}, opts.MaxConcurrentVerify)
	for _, oo := range list {
		o, err := newOrgServer(oo, opts, multi, s.auth != nil, verify)
		if err != nil {
			s.releaseJobs()
			return nil, err
		}
		if s.auth != nil {
			o.origins = s.auth.origins
		}
		o.runner = s.runner
		// A server with a pack signing key takes the store's jobs directory now when it exists, so
		// jobs a previous process left queued or running are marked failed at start (ADR-0024
		// "Restart"). A server without one does not: started first, it would otherwise hold the
		// directory and leave the signing server over the same store unable to generate.
		if opts.PackSigner != nil {
			if _, err := o.ownJobs(false); err != nil {
				s.releaseJobs()
				return nil, fmt.Errorf("api: organisation %q: pack jobs: %w", o.id, err)
			}
		}
		s.orgs = append(s.orgs, o)
		s.byID[o.id] = o
	}
	if multi {
		if err := checkOrgCredentials(s.orgs, opts.OIDC != nil || opts.SAML != nil); err != nil {
			return nil, err
		}
	}
	s.routes = s.routeTable(s.orgs[0])
	public := []route{}
	for _, rt := range s.routes {
		if rt.Perm == permPublic {
			public = append(public, rt)
		}
	}
	// The sign-in flows are not part of the JSON API contract (openapi.yaml); see API.md.
	if s.auth != nil && s.auth.provider != nil {
		public = append(public,
			route{http.MethodGet, PathLogin, permPublic, s.handleLogin, "auth.login"},
			route{http.MethodGet, PathCallback, permPublic, s.handleCallback, "auth.sign-in"})
	}
	if s.auth != nil && s.auth.saml != nil {
		public = append(public,
			route{http.MethodGet, PathSAMLMetadata, permPublic, s.handleSAMLMetadata, "auth.saml-metadata"},
			route{http.MethodGet, PathSAMLLogin, permPublic, s.handleSAMLLogin, "auth.saml-login"},
			route{http.MethodPost, PathSAMLACS, permPublic, s.handleSAMLACS, "auth.saml-sign-in"})
	}
	if s.auth.people() {
		public = append(public, route{http.MethodPost, PathLogout, permPublic, s.handleLogout, "auth.sign-out"})
	}
	s.public = http.NewServeMux()
	for _, rt := range public {
		if err := checkRoutePerm(rt); err != nil {
			return nil, err
		}
		h, pattern, action := rt.Handler, rt.Pattern, rt.Action
		s.public.HandleFunc(rt.Method+" "+rt.Pattern, func(w http.ResponseWriter, r *http.Request) {
			auditFrom(r.Context()).matched(r, pattern, action)
			if p := h(w, r); p != nil {
				writeProblem(w, p)
			}
		})
	}
	for _, o := range s.orgs {
		o.mux = http.NewServeMux()
		for _, rt := range s.routeTable(o) {
			if err := checkRoutePerm(rt); err != nil {
				return nil, err
			}
			if rt.Perm == permPublic {
				continue // served by the front, with no organisation
			}
			h, perm, runScoped := rt.Handler, rt.Perm, grantRoutes[rt.Pattern]
			pattern, action, closed, write := rt.Pattern, rt.Action, failClosed(rt.Method, rt.Pattern), isWrite(rt.Method)
			durable := durableIdem[rt.Method+" "+rt.Pattern]
			// The one place permissions are enforced (ADR-0013): every route goes through authorize
			// before its handler runs. The audit record learns the route first, so a refusal is
			// recorded with it (ADR-0021).
			o.mux.HandleFunc(rt.Method+" "+rt.Pattern, func(w http.ResponseWriter, r *http.Request) {
				auditFrom(r.Context()).matched(r, pattern, action)
				if p := o.authorize(w, r, perm, runScoped); p != nil {
					writeProblem(w, p)
					return
				}
				if write {
					// CSRF, the fail-closed audit entry, the body limit and idempotency (ADR-0023).
					o.serveWrite(w, r, h, durable)
					return
				}
				if closed {
					if p := o.auditBefore(r); p != nil {
						writeProblem(w, p)
						return
					}
				}
				if p := h(w, r); p != nil {
					writeProblem(w, p)
				}
			})
		}
	}
	return s, nil
}

// routeTable is the route table with every non-public handler bound to organisation o. Public
// handlers belong to the front and see no organisation.
func (s *Server) routeTable(o *orgServer) []route {
	return []route{
		{http.MethodGet, "/api/v1/health", permPublic, s.handleHealth, "health.read"},
		{http.MethodGet, "/api/v1/openapi.yaml", permPublic, s.handleOpenAPI, "openapi.read"},
		// How people sign in (ADR-0025): for the web app's sign-in page and Settings. Public.
		{http.MethodGet, PathAuthMethods, permPublic, s.handleAuthMethods, "auth.methods-read"},
		{http.MethodGet, "/api/v1/me", permAuthenticated, o.handleMe, "me.read"},
		{http.MethodGet, "/api/v1/streams", authz.Read, o.handleStreams, "streams.list"},
		{http.MethodGet, "/api/v1/runs", authz.Read, o.handleRuns, "runs.list"},
		{http.MethodGet, "/api/v1/runs/{runId}", authz.Read, o.handleRun, "run.read"},
		{http.MethodGet, "/api/v1/runs/{runId}/report", authz.Read, o.handleReport, "run.report"},
		{http.MethodGet, "/api/v1/runs/{runId}/report.pdf", authz.Read, o.handleReportPDF, "run.report-pdf"},
		{http.MethodGet, "/api/v1/runs/{runId}/pack", authz.Read, o.handlePack, "run.pack-download"},
		{http.MethodGet, "/api/v1/drift/events", authz.Read, o.handleDriftEvents, "drift.events-list"},
		{http.MethodGet, "/api/v1/drift/issues", authz.Read, o.handleDriftIssues, "drift.issues-list"},
		{http.MethodGet, "/api/v1/drift/issues/detail", authz.Read, o.handleDriftIssueDetail, "drift.issue-read"},
		// The raw JSON of an item the detail already compares, read from the same verified packs.
		{http.MethodGet, "/api/v1/drift/issues/raw", authz.Read, o.handleDriftIssueRaw, "drift.issue-raw-read"},
		// Change Event export renders data a reader already sees; it signs and stores nothing
		// (ADR-0013 §7, "Change Event export").
		{http.MethodGet, "/api/v1/drift/issues/change-event", authz.Read, o.handleChangeEvent, "drift.change-event-export"},
		{http.MethodGet, "/api/v1/gaps", authz.Read, o.handleGaps, "gaps.list"},
		{http.MethodGet, "/api/v1/packs/preview", authz.Read, o.handlePackPreview, "packs.preview"},
		// Server-side pack generation (ADR-0024): "Generate packs" in the PRD §9.11 matrix. The
		// create and cancel are fail-closed writes (ADR-0021) under the write rules of ADR-0023.
		{http.MethodPost, "/api/v1/packs/jobs", authz.PackGenerate, o.handleCreatePackJob, "packs.job-create"},
		{http.MethodGet, "/api/v1/packs/jobs/{jobId}", authz.PackGenerate, o.handlePackJob, "packs.job-read"},
		{http.MethodDelete, "/api/v1/packs/jobs/{jobId}", authz.PackGenerate, o.handleCancelPackJob, "packs.job-cancel"},
		{http.MethodGet, "/api/v1/packs/jobs/{jobId}/download", authz.PackGenerate, o.handlePackJobDownload, "packs.job-download"},
		{http.MethodGet, "/api/v1/heads", authz.Read, o.handleHeads, "heads.read"},
		// The publisher key history is public trust material (F-EVD-10): any reader may see it.
		{http.MethodGet, "/api/v1/keys/history", authz.Read, o.handleKeyHistory, "keys.history-read"},
		{http.MethodGet, "/api/v1/keys/history.jsonl", authz.Read, o.handleKeyHistoryFile, "keys.history-download"},
		// The fixture registry lists names, versions and hashes of the fixture sets runs used:
		// part of what a reader of the results already sees in each run's manifest.
		{http.MethodGet, "/api/v1/fixtures", authz.Read, o.handleFixtures, "fixtures.list"},
		{http.MethodGet, "/api/v1/fixtures/{name}/{version}", authz.Read, o.handleFixture, "fixture.read"},
		// Registering a fixture set version (FR-FIX-04): "Request custom scenarios" (ADR-0013 §7b,
		// ADR-0023 §7). Append-only: a registered version is never changed or removed.
		{http.MethodPost, "/api/v1/fixtures", authz.ScenariosRequest, o.handleRegisterFixture, "fixture.register"},
		{http.MethodGet, "/api/v1/changes", authz.Read, o.handleChanges, "changes.list"},
		{http.MethodGet, "/api/v1/feed.atom", authz.FeedRead, o.handleFeed, "feed.atom"},
		{http.MethodGet, "/api/v1/feed.json", authz.FeedRead, o.handleJSONFeed, "feed.json"},
		{http.MethodGet, "/api/v1/feed.rss", authz.FeedRead, o.handleRSSFeed, "feed.rss"},
		// The vendor feed preview (F-FEED-03): full issue detail, signed manifests and the
		// reproduction fixture, for a vendor given the feed:vendor permission.
		{http.MethodGet, "/api/v1/vendor-feed.json", authz.FeedVendor, o.handleVendorFeed, "vendor-feed.read"},
		{http.MethodGet, "/api/v1/weekly", authz.Read, o.handleWeekly, "weekly.read"},
		{http.MethodGet, "/api/v1/weekly/report", authz.Read, o.handleWeeklyReport, "weekly.report"},
		{http.MethodGet, "/api/v1/weekly/report.pdf", authz.Read, o.handleWeeklyReportPDF, "weekly.report-pdf"},
		// The alert delivery history names the configured destinations and how they answer:
		// subscription management (ADR-0013 §1, "Manage subscriptions"), not a test result.
		{http.MethodGet, "/api/v1/alerts/deliveries", authz.AlertsAdmin, o.handleAlertDeliveries, "alerts.deliveries-list"},
		// Alert routes (F-WEB-05): subscription management, the same row (ADR-0023 §7).
		{http.MethodGet, "/api/v1/alerts/routes", authz.AlertsAdmin, o.handleAlertRoutes, "alerts.routes-list"},
		{http.MethodPost, "/api/v1/alerts/routes", authz.AlertsAdmin, o.handleCreateAlertRoute, "alerts.route-create"},
		{http.MethodGet, "/api/v1/alerts/routes/{name}", authz.AlertsAdmin, o.handleAlertRoute, "alerts.route-read"},
		{http.MethodPut, "/api/v1/alerts/routes/{name}", authz.AlertsAdmin, o.handleUpdateAlertRoute, "alerts.route-update"},
		{http.MethodDelete, "/api/v1/alerts/routes/{name}", authz.AlertsAdmin, o.handleDeleteAlertRoute, "alerts.route-delete"},
		{http.MethodPost, "/api/v1/alerts/routes/{name}/test", authz.AlertsAdmin, o.handleTestAlertRoute, "alerts.route-test"},
		// External Auditor grants (F-ADM-08): "Grant External Auditor access" (ADR-0023 §7).
		{http.MethodGet, "/api/v1/grants", authz.AuditorsGrant, o.handleGrants, "grants.list"},
		{http.MethodPost, "/api/v1/grants", authz.AuditorsGrant, o.handleCreateGrant, "grant.create"},
		{http.MethodPost, "/api/v1/grants/{name}/revoke", authz.AuditorsGrant, o.handleRevokeGrant, "grant.revoke"},
		// The roles file, read-only (F-WEB-06): "Manage users, SSO, API keys" (ADR-0023 §7).
		{http.MethodGet, "/api/v1/admin/roles", authz.UsersAdmin, o.handleRoles, "roles.read"},
		// The tamper-evident audit log of this organisation (ADR-0021): "View/export audit log" in
		// the PRD §9.11 matrix. Both routes are fail-closed: each view is itself recorded before
		// it is served (F-ADM-08).
		{http.MethodGet, "/api/v1/audit", authz.AuditRead, o.handleAudit, "audit.list"},
		{http.MethodGet, "/api/v1/audit/export", authz.AuditRead, o.handleAuditExport, "audit.export"},
	}
}

// Close stops the pack job runner: no new job starts, running and queued jobs are cancelled and
// recorded as failed ("interrupted"), and each store's jobs directory is released. It waits for
// the jobs to stop until ctx ends. The HTTP handler keeps answering reads.
func (s *Server) Close(ctx context.Context) error {
	err := s.runner.close(ctx)
	s.releaseJobs()
	return err
}

// releaseJobs releases every organisation's jobs directory lock.
func (s *Server) releaseJobs() {
	for _, o := range s.orgs {
		o.jobs.mu.Lock()
		if o.jobs.lock != nil {
			_ = o.jobs.lock.Release()
			o.jobs.lock = nil
		}
		o.jobs.mu.Unlock()
	}
}

// Handler returns the HTTP handler: security headers, Host check, routing, and problem+json for
// every error including unknown routes and wrong methods.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.serveHTTP)
}

// HTTPServer returns an http.Server for addr with conservative timeouts and header limits.
func (s *Server) HTTPServer(addr string) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      2 * time.Minute, // a large pack can take a while to verify
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    32 << 10,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
}

// LoopbackHosts returns the Host header values a browser sends for a loopback listen address
// (127.0.0.1, ::1 and localhost with the port). It returns nil when addr is not a loopback address.
func LoopbackHosts(addr string) []string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil
	}
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil
	}
	out := []string{net.JoinHostPort("localhost", port), net.JoinHostPort("127.0.0.1", port), net.JoinHostPort("::1", port)}
	if ip != nil && !ip.Equal(net.IPv4(127, 0, 0, 1)) && !ip.Equal(net.IPv6loopback) {
		out = append(out, net.JoinHostPort(host, port))
	}
	return out
}

func (s *Server) serveHTTP(rw http.ResponseWriter, r *http.Request) {
	// First of all: the request ID header (so every response below carries it) and the request
	// log line, written when this function returns, after any recovered panic's 500.
	w, r, logRequest := s.withRequestID(rw, r)
	defer logRequest()
	// Then the audit record (ADR-0021), written after the response (and after a recovered panic's
	// 500, deferred below), so writing it can never change the response.
	rec := s.newAuditRecord(r)
	r = r.WithContext(context.WithValue(r.Context(), auditKey{}, rec))
	defer s.writeAudit(rec, w)
	h := w.Header()
	h.Set(headerContentSecurityPolicy, cspJSON)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler { //nolint:errorlint // sentinel compared by identity, as net/http does
				panic(v)
			}
			s.log.Error("panic serving request", "request_id", requestIDFrom(r.Context()), "path", r.URL.Path, "panic", fmt.Sprint(v))
			writeProblem(w, internalError())
		}
	}()
	if len(s.opts.AllowedHosts) > 0 && !s.hostAllowed(r.Host) {
		rec.action = "request.host-refused"
		writeProblem(w, newProblem(http.StatusForbidden, ProblemHostNotAllowed,
			"the Host header is not one this server answers to (DNS-rebinding protection); see --allowed-host"))
		return
	}
	// Refuse non-canonical paths outright instead of redirecting: "..", "." and empty segments
	// never name a resource here.
	if p := r.URL.Path; p == "" || p[0] != '/' || path.Clean(p) != p {
		writeProblem(w, notFound("no such resource (the path is not in canonical form)"))
		return
	}
	if s.opts.SPA != nil && isSPAPath(r.URL.Path) {
		rec.skip = true  // static files, not API actions
		s.serveSPA(w, r) // the app's files hold no data; its API calls are authenticated
		return
	}
	if r.URL.Path == "/api/v1/health" {
		rec.skip = true // no data, no identity; polled by load balancers (ADR-0021)
	}
	if isPublic(r.URL.Path) {
		serveRoute(w, r, s.public) // no organisation: health, the OpenAPI document, sign-in
		return
	}
	// The organisation comes from the credential, never from the request (ADR-0018): a server
	// without authentication has exactly one organisation (New; NewMulti requires authentication).
	org := s.orgs[0]
	if s.auth != nil {
		o, id, p := s.authenticate(w, r)
		if p != nil {
			s.auditUnauthenticated(rec, r)
			h.Set("WWW-Authenticate", "Bearer")
			writeProblem(w, p)
			return
		}
		org = o
		r = r.WithContext(context.WithValue(r.Context(), identityKey{}, id))
		rec.id = id
	}
	rec.org = org
	serveRoute(w, r, org.mux)
}

// serveRoute dispatches r on mux. An unknown route or wrong method gets problem+json: the mux
// decides which (404, or 405 with Allow) and its text/plain body is replaced.
func serveRoute(w http.ResponseWriter, r *http.Request, mux *http.ServeMux) {
	if _, pattern := mux.Handler(r); pattern == "" {
		rec := &statusRecorder{header: http.Header{}}
		mux.ServeHTTP(rec, r)
		if allow := rec.header.Get("Allow"); allow != "" {
			w.Header().Set("Allow", allow)
		}
		if rec.status == http.StatusMethodNotAllowed {
			writeProblem(w, newProblem(http.StatusMethodNotAllowed, ProblemMethodNotAllowed,
				"the resource supports: "+rec.header.Get("Allow")))
			return
		}
		writeProblem(w, notFound("no such resource"))
		return
	}
	mux.ServeHTTP(w, r)
}

func (s *Server) hostAllowed(host string) bool {
	for _, a := range s.opts.AllowedHosts {
		if strings.EqualFold(a, host) {
			return true
		}
	}
	return false
}

// statusRecorder captures what the mux's own 404/405 handlers write.
type statusRecorder struct {
	header http.Header
	status int
}

func (r *statusRecorder) Header() http.Header         { return r.header }
func (r *statusRecorder) Write(b []byte) (int, error) { return len(b), nil }
func (r *statusRecorder) WriteHeader(code int)        { r.status = code }

// writeJSON writes v as compact JSON. Field order is fixed by the response structs and every slice
// is sorted before it gets here, so equal store contents give byte-identical responses.
func writeJSON(w http.ResponseWriter, v any) *Problem {
	b, err := json.Marshal(v)
	if err != nil {
		return internalError()
	}
	w.Header().Set("Content-Type", mediaJSON)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(b, '\n'))
	return nil
}

// writeJSONStatus writes v as compact JSON with status (201 Created for a new resource).
func writeJSONStatus(w http.ResponseWriter, status int, v any) *Problem {
	b, err := jsonLine(v)
	if err != nil {
		return internalError()
	}
	w.Header().Set("Content-Type", mediaJSON)
	w.WriteHeader(status)
	_, _ = w.Write(b)
	return nil
}

// jsonLine is v's compact JSON and a newline, as writeJSON sends it.
func jsonLine(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// acquire takes a verification slot, or gives up when the client goes away.
func (s *orgServer) acquire(r *http.Request) (func(), *Problem) {
	select {
	case s.verify <- struct{}{}:
		return func() { <-s.verify }, nil
	case <-r.Context().Done():
		return nil, newProblem(http.StatusServiceUnavailable, ProblemBusy, "request cancelled while waiting for a verification slot")
	}
}
