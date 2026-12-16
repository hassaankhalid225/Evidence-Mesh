package api

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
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
	// WatchDir is the change watcher's directory (emctl watch --dir). When empty, /api/v1/changes
	// answers 404 and the drift feed carries drift events only.
	WatchDir string
	// OIDC, when set, enables sign-in for people (ADR-0010) and the /auth/* routes.
	OIDC *OIDCOptions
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
	// SPA is the built web app (index.html and assets/), served without authentication for every
	// path outside /api/ and /auth/. Nil = no web app (emserver built without the webui tag).
	SPA fs.FS
}

// Server is the read-only HTTP API over one run store. It is safe for concurrent use.
type Server struct {
	store   bundle.Store
	opts    Options
	trusted []ed25519.PublicKey // operator-supplied keys, parsed at start
	roots   *x509.CertPool      // operator-supplied TSA roots, parsed at start
	log     *slog.Logger
	verify  chan struct{} // semaphore for pack verification
	routes  []route
	mux     *http.ServeMux
	auth    *authState // nil: no authentication configured

	mu    sync.Mutex
	cache *snapshot // last verified ledger, keyed by the SHA-256 of the file bytes
}

type route struct {
	Method  string
	Pattern string // path pattern, as in the OpenAPI document ({name} wildcards)
	// Perm is what the caller needs (ADR-0013): permPublic, permAuthenticated or one of
	// authz.Permissions. New refuses a route without one, so no route can skip the check.
	Perm    authz.Permission
	Handler func(w http.ResponseWriter, r *http.Request) *Problem
}

// New returns a server for the run store at storeDir. The directory must exist. Operator-supplied
// trust material in opts is parsed now; a malformed key or root is an error.
func New(storeDir string, opts Options) (*Server, error) {
	if storeDir == "" {
		return nil, errors.New("api: store directory is required")
	}
	st, err := os.Stat(storeDir)
	if err != nil {
		return nil, fmt.Errorf("api: store: %w", err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("api: store %s is not a directory", storeDir)
	}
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
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	s := &Server{store: bundle.Store{Root: filepath.Clean(storeDir)}, opts: opts, log: opts.Logger,
		verify: make(chan struct{}, opts.MaxConcurrentVerify)}
	for i, b := range opts.TrustedKeysPEM {
		k, err := evidence.ParsePublicKeyPEM(b)
		if err != nil {
			return nil, fmt.Errorf("api: trusted key %d: %w", i+1, err)
		}
		s.trusted = append(s.trusted, k)
	}
	if opts.SPA != nil {
		if _, err := fs.Stat(opts.SPA, "index.html"); err != nil {
			return nil, fmt.Errorf("api: web app has no index.html: %w", err)
		}
	}
	if len(opts.TSARootsPEM) > 0 {
		s.roots = x509.NewCertPool()
		for i, b := range opts.TSARootsPEM {
			if !s.roots.AppendCertsFromPEM(b) {
				return nil, fmt.Errorf("api: TSA root %d is not a PEM certificate", i+1)
			}
		}
	}
	s.routes = []route{
		{http.MethodGet, "/api/v1/health", permPublic, s.handleHealth},
		{http.MethodGet, "/api/v1/openapi.yaml", permPublic, s.handleOpenAPI},
		{http.MethodGet, "/api/v1/me", permAuthenticated, s.handleMe},
		{http.MethodGet, "/api/v1/streams", authz.Read, s.handleStreams},
		{http.MethodGet, "/api/v1/runs", authz.Read, s.handleRuns},
		{http.MethodGet, "/api/v1/runs/{runId}", authz.Read, s.handleRun},
		{http.MethodGet, "/api/v1/runs/{runId}/report", authz.Read, s.handleReport},
		{http.MethodGet, "/api/v1/runs/{runId}/report.pdf", authz.Read, s.handleReportPDF},
		{http.MethodGet, "/api/v1/runs/{runId}/pack", authz.Read, s.handlePack},
		{http.MethodGet, "/api/v1/drift/events", authz.Read, s.handleDriftEvents},
		{http.MethodGet, "/api/v1/drift/issues", authz.Read, s.handleDriftIssues},
		{http.MethodGet, "/api/v1/drift/issues/detail", authz.Read, s.handleDriftIssueDetail},
		// Change Event export renders data a reader already sees; it signs and stores nothing
		// (ADR-0013 §7, "Change Event export").
		{http.MethodGet, "/api/v1/drift/issues/change-event", authz.Read, s.handleChangeEvent},
		{http.MethodGet, "/api/v1/gaps", authz.Read, s.handleGaps},
		{http.MethodGet, "/api/v1/packs/preview", authz.Read, s.handlePackPreview},
		{http.MethodGet, "/api/v1/heads", authz.Read, s.handleHeads},
		// The fixture registry lists names, versions and hashes of the fixture sets runs used:
		// part of what a reader of the results already sees in each run's manifest.
		{http.MethodGet, "/api/v1/fixtures", authz.Read, s.handleFixtures},
		{http.MethodGet, "/api/v1/changes", authz.Read, s.handleChanges},
		{http.MethodGet, "/api/v1/feed.atom", authz.Read, s.handleFeed},
		{http.MethodGet, "/api/v1/feed.json", authz.Read, s.handleJSONFeed},
		{http.MethodGet, "/api/v1/feed.rss", authz.Read, s.handleRSSFeed},
		{http.MethodGet, "/api/v1/weekly", authz.Read, s.handleWeekly},
		{http.MethodGet, "/api/v1/weekly/report", authz.Read, s.handleWeeklyReport},
		{http.MethodGet, "/api/v1/weekly/report.pdf", authz.Read, s.handleWeeklyReportPDF},
		// The alert delivery history names the configured destinations and how they answer:
		// subscription management (ADR-0013 §1, "Manage subscriptions"), not a test result.
		{http.MethodGet, "/api/v1/alerts/deliveries", authz.AlertsAdmin, s.handleAlertDeliveries},
	}
	if s.auth, err = newAuth(&opts); err != nil {
		return nil, err
	}
	all := s.routes
	if s.auth != nil && s.auth.provider != nil {
		// The sign-in flow is not part of the JSON API contract (openapi.yaml); see API.md.
		all = append(all[:len(all):len(all)],
			route{http.MethodGet, PathLogin, permPublic, s.handleLogin},
			route{http.MethodGet, PathCallback, permPublic, s.handleCallback},
			route{http.MethodPost, PathLogout, permPublic, s.handleLogout})
	}
	s.mux = http.NewServeMux()
	for _, rt := range all {
		if err := checkRoutePerm(rt); err != nil {
			return nil, err
		}
		h, perm, runScoped := rt.Handler, rt.Perm, grantRoutes[rt.Pattern]
		// The one place permissions are enforced (ADR-0013): every route goes through authorize
		// before its handler runs.
		s.mux.HandleFunc(rt.Method+" "+rt.Pattern, func(w http.ResponseWriter, r *http.Request) {
			if p := s.authorize(w, r, perm, runScoped); p != nil {
				writeProblem(w, p)
				return
			}
			if p := h(w, r); p != nil {
				writeProblem(w, p)
			}
		})
	}
	return s, nil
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

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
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
			s.log.Error("panic serving request", "path", r.URL.Path, "panic", fmt.Sprint(v))
			writeProblem(w, internalError())
		}
	}()
	if len(s.opts.AllowedHosts) > 0 && !s.hostAllowed(r.Host) {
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
		s.serveSPA(w, r) // the app's files hold no data; its API calls are authenticated
		return
	}
	if s.auth != nil && !isPublic(r.URL.Path) {
		id, p := s.authenticate(w, r)
		if p != nil {
			h.Set("WWW-Authenticate", "Bearer")
			writeProblem(w, p)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), identityKey{}, id))
	}
	if _, pattern := s.mux.Handler(r); pattern == "" {
		// Unknown route or wrong method: let the mux decide which (404 or 405 with Allow), then
		// answer with problem+json instead of its text/plain body.
		rec := &statusRecorder{header: http.Header{}}
		s.mux.ServeHTTP(rec, r)
		if allow := rec.header.Get("Allow"); allow != "" {
			h.Set("Allow", allow)
		}
		if rec.status == http.StatusMethodNotAllowed {
			writeProblem(w, newProblem(http.StatusMethodNotAllowed, ProblemMethodNotAllowed,
				"this API is read-only; the resource supports: "+rec.header.Get("Allow")))
			return
		}
		writeProblem(w, notFound("no such resource"))
		return
	}
	s.mux.ServeHTTP(w, r)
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

// acquire takes a verification slot, or gives up when the client goes away.
func (s *Server) acquire(r *http.Request) (func(), *Problem) {
	select {
	case s.verify <- struct{}{}:
		return func() { <-s.verify }, nil
	case <-r.Context().Done():
		return nil, newProblem(http.StatusServiceUnavailable, ProblemBusy, "request cancelled while waiting for a verification slot")
	}
}
