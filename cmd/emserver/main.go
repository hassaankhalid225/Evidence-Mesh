// Command emserver serves the EvidenceMesh HTTP API over one run store, or over several
// organisations' run stores (--orgs, ADR-0018). It reads the stores; its writes are pack
// generation jobs (ADR-0024) under <store>/jobs, the administration files of ADR-0023 (alert
// routes, auditor grants, the fixture registry) and the audit log.
//
//	emserver (--store DIR | --orgs FILE) [--addr 127.0.0.1:8080] [--key root.pub.pem]... [--tsa-root root.pem]...
//	         [--key-history history.jsonl] [--allowed-host host:port]... [--trusted-proxy ADDR|CIDR]... [--watch-dir DIR] [--public-url URL]
//	         [--oidc-issuer URL --oidc-client-id ID --oidc-redirect-url URL
//	          [--oidc-client-secret-env NAME] (--oidc-allow-email E | --oidc-allow-domain D | --oidc-allow-subject S)...]
//	         [--saml-idp-metadata FILE|URL --saml-acs-url URL --saml-sp-key KEY.pem --saml-sp-cert CERT.pem
//	          [--saml-entity-id ID] [--saml-email-attribute NAME] [--saml-name-attribute NAME]]
//	         [--api-tokens FILE] [--roles FILE] [--auditor-grants FILE] [--no-auth-behind-proxy] [--no-web-app]
//	         [--audit-log FILE | --audit-dsn-env NAME] [--audit-key KEY.pem | --audit-kms-key KEY]
//	         [--vendor-feed] [--alert-routes FILE] [--alert-allow-loopback-webhooks]
//	         [--pack-key KEY.pem | --kms-key KEY] [--pack-tsa-url URL]
//	         [--pack-workers N] [--pack-max-jobs N] [--pack-max-bytes N] [--pack-retention DURATION]
//
// Authentication (ADR-0010) is optional: OpenID Connect sign-in for people (server-side session,
// opaque cookie) and API tokens for automation (`emctl tokens`). OIDC needs at least one allow
// rule; the client secret is read from an environment variable, never from a flag. On a
// non-loopback --addr with no authentication method, emserver refuses to start unless
// --no-auth-behind-proxy says an authenticating reverse proxy is in front. Loopback with no
// authentication is allowed, as before.
// SAML 2.0 sign-in (ADR-0025) is the other way for people: SP-initiated only, a signed assertion
// required, the same server-side session as OIDC. The identity provider's metadata comes from a
// file or an https URL (fetched once at start); the SP key and certificate from PEM files (the
// key is never logged). It has no allow-list: a person may sign in only when a roles file names
// them, so it needs --roles (or roles files with --orgs). The SP metadata is served at
// /auth/saml/metadata.
// Authorisation (ADR-0013): every route needs a permission. API tokens have the scopes recorded
// with them (`emctl tokens new --scope`); signed-in people have the role --roles gives them (a
// strict JSON file, re-read when it changes; an invalid file stops the start). Without --roles,
// every allowed person can read, as before.
// External Auditor grants (ADR-0013 §4): --auditor-grants names the file `emctl grants` writes. A
// grant lets one auditor (a signed-in External Auditor, or a grant token, Bearer ema_…) read only
// the runs it names until it expires; it is re-read when it changes, and an invalid file stops the
// start.
// Organisations (ADR-0018): --orgs names a JSON file (internal/orgs) listing several
// organisations, each with its own run store, trust material, watch directory, API token, roles
// and grants files; it replaces --store and those per-store flags. A request's organisation is the
// one its credential belongs to; no request parameter names it. Authentication is required.
// Audit log (ADR-0021): every API request, refused ones included, and every sign-in and sign-out
// is recorded in a tamper-evident, append-only log per organisation: in --audit-log FILE (with
// --orgs: the server's own log; each organisation's is its "auditLog" file), in PostgreSQL with
// --audit-dsn-env NAME, or else in memory (a warning at start). --audit-key or --audit-kms-key
// signs tree heads on demand for GET /api/v1/audit/export, which `emverify audit` checks offline.
//
// Write endpoints (ADR-0023): alert routes (--alert-routes FILE, or each organisation's
// "alertRoutes"), auditor grants (the --auditor-grants file) and the fixture registry (the store's
// fixtures.jsonl), each for callers with the matching permission; every write is in the audit log.
//
// Pack generation (ADR-0024): POST /api/v1/packs/jobs builds period Validation Evidence Packs and
// run-pack exports in a bounded worker pool, for callers with pack:generate. Period packs are
// signed with --pack-key FILE or --kms-key KEY (mutually exclusive; never a key sent in a
// request); without one, generation answers 503 and the preview keeps working. In-flight jobs are
// marked failed when emserver restarts.
//
// Vendor feed preview (F-FEED-03): --vendor-feed serves GET /api/v1/vendor-feed.json to callers
// with the permission feed:vendor (single store only).
// When built with -tags webui (make build-full) it also serves the web app at /, unless --no-web-app.
// The API contract is internal/api/openapi.yaml, also served at /api/v1/openapi.yaml.
// SIGINT or SIGTERM shuts the server down gracefully.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/api"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/orgs"
	"github.com/hassaankhalid225/evidence-mesh/internal/version"
	"github.com/hassaankhalid225/evidence-mesh/internal/webui"
)

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, nil))
}

// defaultSecretEnv is the default environment variable for the OIDC client secret.
const defaultSecretEnv = "EVIDENCEMESH_OIDC_CLIENT_SECRET"

// oidcOptions builds the OIDC configuration from the flags, or nil when --oidc-issuer is not given.
// The client secret comes from the environment variable named by secretEnv, never from a flag.
func oidcOptions(fs *flag.FlagSet, issuer, clientID, redirectURL, secretEnv string, emails, domains, subjects []string) (*api.OIDCOptions, error) {
	if issuer == "" {
		var stray []string
		fs.Visit(func(f *flag.Flag) {
			if strings.HasPrefix(f.Name, "oidc-") {
				stray = append(stray, "--"+f.Name)
			}
		})
		if len(stray) > 0 {
			return nil, fmt.Errorf("%s given without --oidc-issuer", strings.Join(stray, ", "))
		}
		return nil, nil
	}
	if clientID == "" || redirectURL == "" {
		return nil, errors.New("--oidc-issuer needs --oidc-client-id and --oidc-redirect-url")
	}
	if !strings.HasSuffix(redirectURL, api.PathCallback) {
		return nil, fmt.Errorf("--oidc-redirect-url must end in %s", api.PathCallback)
	}
	if len(emails)+len(domains)+len(subjects) == 0 {
		return nil, errors.New("--oidc-issuer needs at least one --oidc-allow-email, --oidc-allow-domain or --oidc-allow-subject; no default admits every signed-in user")
	}
	secret := os.Getenv(secretEnv)
	if secretEnv == "" || secret == "" {
		return nil, fmt.Errorf("the OIDC client secret must be in the environment variable %q, which is empty or unset", secretEnv)
	}
	return &api.OIDCOptions{Issuer: issuer, ClientID: clientID, ClientSecret: secret, RedirectURL: redirectURL,
		AllowEmails: emails, AllowDomains: domains, AllowSubjects: subjects}, nil
}

func authMethodNames(o api.Options, list []orgs.Organisation) string {
	var m []string
	tokens, grants := o.APITokensFile != "", o.AuditorGrantsFile != ""
	for _, org := range list {
		tokens, grants = tokens || org.APITokens != "", grants || org.AuditorGrants != ""
	}
	if o.OIDC != nil {
		m = append(m, "oidc")
	}
	if o.SAML != nil {
		m = append(m, "saml")
	}
	if tokens {
		m = append(m, "tokens")
	}
	if grants {
		m = append(m, "auditor-grants")
	}
	if len(m) == 0 {
		return "none"
	}
	return strings.Join(m, ",")
}

// shutdownTimeout bounds how long in-flight requests may take after a shutdown signal.
const shutdownTimeout = 30 * time.Second

// run parses flags and serves until ctx is cancelled. ready, if not nil, receives the bound
// address once the listener is open (used by tests). Exit status: 0 clean shutdown, 1 server
// error, 2 usage error.
func run(ctx context.Context, args []string, stdout, stderr io.Writer, ready chan<- string) int {
	fs := flag.NewFlagSet("emserver", flag.ContinueOnError)
	fs.SetOutput(stderr)
	store := fs.String("store", "", "run store directory (<store>/ledger.jsonl, <store>/runs/, <store>/keys/)")
	orgsFile := fs.String("orgs", "", "organisations file (JSON, ADR-0018): several organisations, each with its own store and credential files; replaces --store and the per-store flags")
	addr := fs.String("addr", api.DefaultAddr, "listen address; keep it on loopback unless an authenticating proxy is in front")
	var keys, roots, hosts, proxies multi
	fs.Var(&keys, "key", "independently obtained publisher root public key (PEM); repeatable. Default: <store>/keys/root-key.pub.pem")
	fs.Var(&roots, "tsa-root", "trusted RFC 3161 TSA root certificate (PEM); repeatable. Default: <store>/keys/dev-tsa-root.pem if present")
	keyHistory := fs.String("key-history", "", "independently obtained key history (history.jsonl). Default: <store>/keys/history.jsonl if present")
	fs.Var(&hosts, "allowed-host", "Host header value to accept (host:port); repeatable. Default for a loopback --addr: localhost, 127.0.0.1 and [::1] with its port")
	fs.Var(&proxies, "trusted-proxy", "address or CIDR of a reverse proxy in front of emserver whose X-Forwarded-For is believed when counting sign-in starts per client; repeatable. The audit log still records the TCP peer")
	publicURL := fs.String("public-url", "", "the server's absolute public base URL (https://host[/prefix]); enables /api/v1/feed.rss and names the site in the JSON feed")
	vendorFeed := fs.Bool("vendor-feed", false, "serve the vendor feed preview (F-FEED-03) at /api/v1/vendor-feed.json to callers with the permission feed:vendor; single store only")
	watchDir := fs.String("watch-dir", "", "change watcher directory (emctl watch --dir); serves /api/v1/changes and adds provider changes to the drift feed")
	issuer := fs.String("oidc-issuer", "", "OpenID Connect issuer URL (exact, as in its discovery document); enables sign-in")
	clientID := fs.String("oidc-client-id", "", "OIDC client ID")
	redirectURL := fs.String("oidc-redirect-url", "", "OIDC redirect URL registered at the provider; must end in /auth/callback (https unless loopback)")
	secretEnv := fs.String("oidc-client-secret-env", defaultSecretEnv, "name of the environment variable holding the OIDC client secret")
	var allowEmails, allowDomains, allowSubjects multi
	fs.Var(&allowEmails, "oidc-allow-email", "allow this email address to sign in (exact, case-insensitive; needs email_verified); repeatable")
	fs.Var(&allowDomains, "oidc-allow-domain", "allow emails in this domain to sign in (exact domain; needs email_verified); repeatable")
	fs.Var(&allowSubjects, "oidc-allow-subject", "allow this subject (the ID token's sub claim) to sign in; repeatable")
	var saml samlFlags
	saml.register(fs)
	tokensFile := fs.String("api-tokens", "", "API token file (JSON Lines of SHA-256 hashes, written by emctl tokens); enables Bearer tokens")
	rolesFile := fs.String("roles", "", "roles file (JSON: which signed-in person has which role, ADR-0013); needs --oidc-issuer or --saml-idp-metadata. Without it every OIDC-allowed person can read")
	grantsFile := fs.String("auditor-grants", "", "External Auditor grants file (JSON Lines, written by emctl grants, ADR-0013 §4): named runs, read-only, until an expiry; enables Bearer ema_ grant tokens")
	alertRoutes := fs.String("alert-routes", "", "alert routes file (YAML, the one emctl alerts --routes reads) managed through /api/v1/alerts/routes (ADR-0023); created on the first change")
	alertLoopback := fs.Bool("alert-allow-loopback-webhooks", false, "let webhooks written through the API name a loopback address or localhost (http or https), and their test alerts reach it (tests and local demos only; every other non-public address stays refused)")
	var audit auditConfig
	fs.StringVar(&audit.logFile, "audit-log", "", "audit log file (JSON Lines, append-only, ADR-0021); with --orgs the server's own log (each organisation's is its auditLog file). Default: in memory")
	fs.StringVar(&audit.dsnEnv, "audit-dsn-env", "", "keep every audit log in PostgreSQL instead: name of the environment variable holding the connection string (never a flag, never printed)")
	fs.StringVar(&audit.keyFile, "audit-key", "", "Ed25519 private key (PEM) that signs audit tree heads for GET /api/v1/audit/export")
	fs.StringVar(&audit.kmsKey, "audit-kms-key", "", "sign audit tree heads with this AWS KMS Ed25519 key instead (key ID, ARN or alias; credentials from the standard AWS chain)")
	var pack packConfig
	fs.StringVar(&pack.keyFile, "pack-key", "", "Ed25519 private key (PEM) that signs period packs generated on the server (ADR-0024); must be valid now in the store's key history")
	fs.StringVar(&pack.kmsKey, "kms-key", "", "sign generated period packs with this AWS KMS Ed25519 key instead (key ID, ARN or alias; credentials from the standard AWS chain)")
	fs.StringVar(&pack.tsaURL, "pack-tsa-url", "", "RFC 3161 TSA that time-stamps generated packs. Default: the store's development TSA (keys/dev-tsa-*.pem) when present")
	fs.IntVar(&pack.workers, "pack-workers", 0, fmt.Sprintf("pack jobs that run at once (default %d)", api.DefaultPackWorkers))
	fs.IntVar(&pack.maxActive, "pack-max-jobs", 0, fmt.Sprintf("queued and running pack jobs per organisation; more is 429 (default %d)", api.DefaultMaxActiveJobs))
	fs.Int64Var(&pack.maxBytes, "pack-max-bytes", 0, fmt.Sprintf("largest pack a job may write, in bytes (default %d)", api.DefaultMaxJobBytes))
	fs.DurationVar(&pack.retention, "pack-retention", 0, fmt.Sprintf("how long a finished pack job and its result are kept (default %s)", api.DefaultPackJobRetention))
	noWebApp := fs.Bool("no-web-app", false, "serve the API only, even when this binary embeds the web app")
	behindProxy := fs.Bool("no-auth-behind-proxy", false, "allow a non-loopback --addr with no authentication, because an authenticating reverse proxy is in front")
	showVersion := fs.Bool("version", false, "print version and exit")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: emserver (--store DIR | --orgs FILE) [--addr 127.0.0.1:8080] [--key PUB.pem]... [--tsa-root ROOT.pem]... [--key-history FILE] [--allowed-host HOST:PORT]... [--trusted-proxy ADDR|CIDR]... [--watch-dir DIR] [--public-url URL]")
		fmt.Fprintln(stderr, "                [--oidc-issuer URL --oidc-client-id ID --oidc-redirect-url URL [--oidc-client-secret-env NAME] --oidc-allow-email|--oidc-allow-domain|--oidc-allow-subject ...]")
		fmt.Fprintln(stderr, "                [--saml-idp-metadata FILE|URL --saml-acs-url URL --saml-sp-key KEY.pem --saml-sp-cert CERT.pem [--saml-entity-id ID] [--saml-email-attribute NAME] [--saml-name-attribute NAME]]")
		fmt.Fprintln(stderr, "                [--api-tokens FILE] [--roles FILE] [--auditor-grants FILE] [--no-auth-behind-proxy] [--no-web-app] [--vendor-feed]")
		fmt.Fprintln(stderr, "                [--audit-log FILE | --audit-dsn-env NAME] [--audit-key KEY.pem | --audit-kms-key KEY]")
		fmt.Fprintln(stderr, "                [--alert-routes FILE] [--alert-allow-loopback-webhooks]")
		fmt.Fprintln(stderr, "                [--pack-key KEY.pem | --kms-key KEY] [--pack-tsa-url URL] [--pack-workers N] [--pack-max-jobs N]")
		fmt.Fprintln(stderr, "                [--pack-max-bytes N] [--pack-retention DURATION]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, "emserver", version.Version)
		return 0
	}
	if (*store == "") == (*orgsFile == "") || fs.NArg() != 0 {
		fs.Usage()
		return 2
	}
	var orgList []orgs.Organisation
	if *orgsFile != "" {
		var stray []string
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "key", "tsa-root", "key-history", "watch-dir", "api-tokens", "roles", "auditor-grants", "no-auth-behind-proxy", "vendor-feed", "alert-routes":
				stray = append(stray, "--"+f.Name)
			}
		})
		if len(stray) > 0 {
			fmt.Fprintf(stderr, "emserver: %s cannot be combined with --orgs: each organisation's files are in the organisations file (and --orgs needs authentication)\n", strings.Join(stray, ", "))
			return 2
		}
		var err error
		if orgList, err = orgs.Load(*orgsFile); err != nil {
			fmt.Fprintln(stderr, "emserver:", err)
			return 2
		}
	}
	logger := slog.New(slog.NewTextHandler(stderr, nil))
	opts := api.Options{Logger: logger, AllowedHosts: hosts, WatchDir: *watchDir, APITokensFile: *tokensFile, RolesFile: *rolesFile,
		AuditorGrantsFile: *grantsFile, PublicURL: *publicURL, VendorFeed: *vendorFeed, AlertRoutesFile: *alertRoutes,
		AlertAllowLoopback: *alertLoopback}
	if !*noWebApp {
		opts.SPA = webui.FS // nil unless built with -tags webui (make build-full)
	}
	oidcOpts, err := oidcOptions(fs, *issuer, *clientID, *redirectURL, *secretEnv, allowEmails, allowDomains, allowSubjects)
	if err != nil {
		fmt.Fprintln(stderr, "emserver:", err)
		return 2
	}
	opts.OIDC = oidcOpts
	for _, v := range proxies {
		p, perr := parseTrustedProxy(v)
		if perr != nil {
			fmt.Fprintln(stderr, "emserver: --trusted-proxy:", perr)
			return 2
		}
		opts.TrustedProxies = append(opts.TrustedProxies, p)
	}
	if opts.SAML, err = saml.options(ctx, fs, logger); err != nil {
		fmt.Fprintln(stderr, "emserver:", err)
		return 2
	}
	if opts.RolesFile != "" && opts.OIDC == nil && opts.SAML == nil {
		fmt.Fprintln(stderr, "emserver: --roles needs --oidc-issuer or --saml-idp-metadata (roles are for signed-in people; API tokens have scopes)")
		return 2
	}
	if opts.SAML != nil && orgList == nil && opts.RolesFile == "" {
		fmt.Fprintln(stderr, "emserver: --saml-idp-metadata needs --roles: SAML has no allow-list, a person may sign in only when the roles file names them (ADR-0025)")
		return 2
	}
	authMethods := authMethodNames(opts, orgList)
	if orgList != nil && authMethods == "none" {
		fmt.Fprintln(stderr, "emserver: --orgs needs authentication (--oidc-issuer or --saml-idp-metadata with roles files, or organisations with apiTokens or auditorGrants): the organisation is taken from the credential")
		return 2
	}
	switch {
	case *behindProxy && authMethods != "none":
		fmt.Fprintln(stderr, "emserver: --no-auth-behind-proxy cannot be combined with --oidc-issuer, --saml-idp-metadata, --api-tokens or --auditor-grants")
		return 2
	case authMethods == "none" && api.LoopbackHosts(*addr) == nil && !*behindProxy:
		fmt.Fprintf(stderr, "emserver: refusing to listen on non-loopback address %s with no authentication.\n"+
			"Configure --oidc-issuer and/or --api-tokens (or --auditor-grants), or, if an authenticating reverse proxy is in front, pass --no-auth-behind-proxy.\n", *addr)
		return 2
	}
	readAll := func(paths []string) ([][]byte, error) {
		var out [][]byte
		for _, p := range paths {
			b, err := os.ReadFile(filepath.Clean(p))
			if err != nil {
				return nil, err
			}
			out = append(out, b)
		}
		return out, nil
	}
	if opts.TrustedKeysPEM, err = readAll(keys); err != nil {
		fmt.Fprintln(stderr, "emserver:", err)
		return 2
	}
	if opts.TSARootsPEM, err = readAll(roots); err != nil {
		fmt.Fprintln(stderr, "emserver:", err)
		return 2
	}
	if *keyHistory != "" {
		if opts.KeyHistory, err = os.ReadFile(filepath.Clean(*keyHistory)); err != nil {
			fmt.Fprintln(stderr, "emserver:", err)
			return 2
		}
	}
	auditLogs, err := openAudit(ctx, audit, orgList, logger)
	if err != nil {
		fmt.Fprintln(stderr, "emserver:", err)
		return 2
	}
	defer auditLogs.close()
	auditLogs.apply(&opts)
	packs, err := openPack(ctx, pack, logger)
	if err != nil {
		fmt.Fprintln(stderr, "emserver:", err)
		return 2
	}
	packs.apply(&opts)
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(stderr, "emserver:", err)
		return 1
	}
	bound := ln.Addr().String()
	if len(hosts) == 0 {
		// Allow-list the Host values a browser sends for the address actually bound (this also
		// resolves port 0). A non-loopback address with no --allowed-host gets no Host check.
		if opts.AllowedHosts = api.LoopbackHosts(bound); opts.AllowedHosts == nil && authMethods == "none" {
			logger.Warn("listening on a non-loopback address with no authentication (--no-auth-behind-proxy) and no --allowed-host; every request must pass through the authenticating proxy", "addr", bound)
		}
	}
	var srv *api.Server
	if orgList != nil {
		srv, err = newMulti(orgList, opts, readAll, auditLogs.orgs)
	} else {
		srv, err = api.New(*store, opts)
	}
	if err != nil {
		_ = ln.Close()
		fmt.Fprintln(stderr, "emserver:", err)
		return 2
	}
	if opts.OIDC != nil {
		dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		if err := srv.DiscoverOIDC(dctx); err != nil {
			logger.Warn("OIDC discovery failed at start; sign-in will retry it", "issuer", opts.OIDC.Issuer, "err", err)
		}
		cancel()
	}
	hs := srv.HTTPServer(bound)
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	roles := "none (every allowed person can read)"
	if opts.RolesFile != "" {
		roles = opts.RolesFile
	} else if opts.OIDC == nil {
		roles = "n/a"
	}
	if entity, mdURL := srv.SAMLEntityID(); entity != "" {
		logger.Info("SAML sign-in enabled", "entityId", entity, "spMetadata", mdURL, "acs", opts.SAML.ACSURL,
			"spKeyBits", opts.SAML.Key.N.BitLen())
	}
	grants := "none"
	if opts.AuditorGrantsFile != "" {
		grants = opts.AuditorGrantsFile
		if opts.RolesFile == "" {
			logger.Warn("--auditor-grants without --roles: grants held by people never apply (they need the role External Auditor); grant tokens work")
		}
	}
	if orgList != nil {
		ids := make([]string, len(orgList))
		for i, o := range orgList {
			ids[i] = o.ID
		}
		logger.Info("emserver listening", "addr", "http://"+bound, "auth", authMethods, "orgs", strings.Join(ids, ","),
			"orgsFile", *orgsFile, "webApp", opts.SPA != nil, "auditLog", auditLogs.where, "auditKey", auditLogs.signerKeyID(),
			"packKey", packs.keyID(), "version", version.Version)
	} else {
		logger.Info("emserver listening", "addr", "http://"+bound, "auth", authMethods, "roles", roles, "auditorGrants", grants,
			"webApp", opts.SPA != nil, "store", *store, "auditLog", auditLogs.where, "auditKey", auditLogs.signerKeyID(),
			"packKey", packs.keyID(), "version", version.Version)
	}
	if ready != nil {
		ready <- bound
	}
	select {
	case err := <-errc:
		fmt.Fprintln(stderr, "emserver:", err)
		return 1
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := hs.Shutdown(sctx); err != nil {
		fmt.Fprintln(stderr, "emserver: shutdown:", err)
		return 1
	}
	// Stop the pack jobs: a running job is recorded as failed (job-interrupted), as after a crash.
	if err := srv.Close(sctx); err != nil {
		fmt.Fprintln(stderr, "emserver: stopping pack jobs:", err)
		return 1
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(stderr, "emserver:", err)
		return 1
	}
	return 0
}

// newMulti reads each organisation's trust material and builds the multi-organisation server.
func newMulti(list []orgs.Organisation, opts api.Options, readAll func([]string) ([][]byte, error), auditLogs map[string]*auditlog.Log) (*api.Server, error) {
	out := make([]api.OrgOptions, 0, len(list))
	for _, o := range list {
		oo := api.OrgOptions{ID: o.ID, Name: o.Name, Store: o.Store, WatchDir: o.WatchDir, APITokensFile: o.APITokens,
			RolesFile: o.Roles, AuditorGrantsFile: o.AuditorGrants, AlertRoutesFile: o.AlertRoutes, AuditLog: auditLogs[o.ID]}
		var err error
		if oo.TrustedKeysPEM, err = readAll(o.Keys); err != nil {
			return nil, fmt.Errorf("organisation %q: %w", o.ID, err)
		}
		if oo.TSARootsPEM, err = readAll(o.TSARoots); err != nil {
			return nil, fmt.Errorf("organisation %q: %w", o.ID, err)
		}
		if o.KeyHistory != "" {
			if oo.KeyHistory, err = os.ReadFile(filepath.Clean(o.KeyHistory)); err != nil {
				return nil, fmt.Errorf("organisation %q: %w", o.ID, err)
			}
		}
		out = append(out, oo)
	}
	return api.NewMulti(out, opts)
}

// parseTrustedProxy reads a --trusted-proxy value: an IP address or a CIDR prefix.
func parseTrustedProxy(v string) (netip.Prefix, error) {
	if strings.Contains(v, "/") {
		p, err := netip.ParsePrefix(v)
		if err != nil {
			return netip.Prefix{}, fmt.Errorf("%q is not an address or CIDR prefix", v)
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(v)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%q is not an address or CIDR prefix", v)
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}
