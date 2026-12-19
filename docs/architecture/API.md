# EvidenceMesh HTTP API (first slice)

_Status: built; optional authentication (ADR-0010) and authorisation (ADR-0013); writes: pack
generation jobs (ADR-0024) and administration settings (ADR-0023). 2026-12-18._

The API is the foundation the web app (ADR-0005) will use. This first slice serves **one run
store**: test results, drift history, gaps, and the offline verifier's checks for each
run. It does not run tests or change recorded evidence. Its writes all follow ADR-0023 ("Write
endpoints" below): pack generation jobs (`<store>/jobs/`; it signs only a period pack a
`pack:generate` caller asks for, with a key the operator named, ADR-0024, "Pack generation
jobs") and administration settings: alert routes, External Auditor grants and the fixture
registry. With `--orgs` one server serves
several organisations, each from its own run store (see "Organisations" below, ADR-0018).

- Contract: [`internal/api/openapi.yaml`](../../internal/api/openapi.yaml) (OpenAPI 3.1,
  hand-written, the source of truth). The server also serves it at `GET /api/v1/openapi.yaml`.
- Code: `internal/api` (net/http only, Go 1.22 `ServeMux` patterns, no third-party router),
  `cmd/emserver`.

## Run it

```
emctl demo --store /tmp/store --out /tmp/demo     # build a run store
emserver --store /tmp/store                       # listens on 127.0.0.1:8080
curl -s http://127.0.0.1:8080/api/v1/streams
```

Flags: `--addr` (default `127.0.0.1:8080`), `--key PUB.pem` (repeatable), `--tsa-root ROOT.pem`
(repeatable), `--key-history FILE`, `--allowed-host HOST:PORT` (repeatable), `--watch-dir DIR`,
`--public-url URL` (the server's absolute public base URL; it enables the RSS feed and must be an
`http(s)` URL without credentials, query or fragment),
the authentication flags below, `--no-web-app`, `--version`. SIGINT/SIGTERM shut the server down gracefully
(in-flight requests get up to 30 s).

### Authentication flags (ADR-0010)

| Flag | Meaning |
|---|---|
| `--oidc-issuer URL` | OpenID Connect issuer, exactly as in its discovery document. Enables sign-in and the `/auth/*` routes. https unless loopback. |
| `--oidc-client-id ID` | Client ID registered at the identity provider. |
| `--oidc-redirect-url URL` | Registered redirect URI; its path must be `/auth/callback`; https unless loopback. |
| `--oidc-client-secret-env NAME` | Environment variable holding the client secret (default `EVIDENCEMESH_OIDC_CLIENT_SECRET`). The secret is never a flag value and never logged. |
| `--oidc-allow-email E` | Allow this email (exact, ASCII case-insensitive, needs `email_verified: true`). Repeatable. |
| `--oidc-allow-domain D` | Allow emails whose domain (after the last `@`) is exactly `D` (needs `email_verified: true`; subdomains do not match). Repeatable. |
| `--oidc-allow-subject S` | Allow this `sub` claim, exactly. Repeatable. Use this for Microsoft Entra ID, whose tokens normally carry no `email_verified`. A value starting with `saml:` is refused: that prefix names SAML sign-ins (ADR-0025 §5), and an OIDC sign-in whose `sub` starts with `saml:` is refused (403). |
| `--api-tokens FILE` | Enable `Authorization: Bearer emt_…`. The file is JSON Lines `{"name","sha256","created","expires","scopes"}` written by `emctl tokens` (`expires` and `scopes` optional; a line without `scopes` has `read`, ADR-0013); it is re-read when it changes. |
| `--roles FILE` | Give signed-in people their roles (ADR-0013): strict JSON `{"version":1,"people":[{"subject"|"email","role"}]}`, re-read when it changes. Needs `--oidc-issuer` or `--saml-idp-metadata`. Without it every OIDC-allowed person has `read`; SAML requires it. See "Authorisation" below. |
| `--saml-idp-metadata FILE\|URL` | SAML 2.0 sign-in (ADR-0025): the identity provider's metadata, a file or an https URL (http on loopback only) fetched once at start. Enables `/auth/saml/*`. Needs `--roles` (or `--orgs` with roles files): a person may sign in only when a roles file names them. |
| `--saml-acs-url URL` | This server's assertion consumer service URL as the IdP reaches it; path exactly `/auth/saml/acs`; https unless loopback. |
| `--saml-entity-id ID` | This SP's entity ID (the audience of every assertion). Default: the ACS URL's origin + `/auth/saml/metadata`. |
| `--saml-sp-key KEY.pem`, `--saml-sp-cert CERT.pem` | RSA key (≥ 2048 bits, PKCS #1 or #8) that signs AuthnRequests, and its certificate (published in the SP metadata). The key is never logged; a key file readable by others is warned about. |
| `--saml-email-attribute NAME` | The assertion attribute holding the person's email (for `email` entries of the roles file); trusted as verified, so name an attribute only the IdP's administrators control. |
| `--saml-name-attribute NAME` | The attribute holding the display name (optional; shown by `/me`). |
| `--auditor-grants FILE` | Enable External Auditor grants (ADR-0013 §4): JSON Lines `{"name","subject"|"email"|"sha256","runs","created","expires","revoked"}` written by `emctl grants`, re-read when it changes. Enables `Authorization: Bearer ema_…` grant tokens without OIDC; a grant held by a person needs `--roles` to give them `External Auditor`. See "External Auditor grants" below. |
| `--no-auth-behind-proxy` | Allow a non-loopback `--addr` with no authentication because an authenticating reverse proxy is in front. |
| `--trusted-proxy ADDR\|CIDR` | A reverse proxy whose `X-Forwarded-For` is believed, for the sign-in start limits only (ADR-0025 §9): when the TCP peer is a trusted proxy, the client is the rightmost `X-Forwarded-For` entry that is not itself trusted. Repeatable; an address is a /32 or /128. Without it the client is the TCP peer, so behind a proxy every client shares one limit. The audit log still records the TCP peer. |

Rules checked at start (exit 2 on failure): OIDC needs a client ID, a redirect URL, a non-empty
secret variable and **at least one allow rule** (there is no "any signed-in user" default); a
malformed token file, a duplicate name or a duplicate hash is refused; a malformed or missing roles
file, or `--roles` without `--oidc-issuer` or `--saml-idp-metadata`, is refused; SAML needs the
ACS URL, the SP key and certificate, IdP metadata with an RSA ≥ 2048 signing certificate and an
HTTP-Redirect SSO endpoint, and a roles file; `--saml-*` flags without `--saml-idp-metadata` are
refused; a malformed or missing grants file is
refused; a **non-loopback `--addr`
with no authentication is refused** unless `--no-auth-behind-proxy` is given (which cannot be
combined with an auth method). OIDC discovery is tried at start; a failure is logged and retried
at the first sign-in.

```
emctl tokens new --name ci --file /etc/evidencemesh/tokens.jsonl     # prints the token once
export EVIDENCEMESH_OIDC_CLIENT_SECRET=...                            # from your secret store
emserver --store /srv/store --addr 0.0.0.0:8080 --allowed-host em.example.com \
  --oidc-issuer https://accounts.google.com --oidc-client-id 123.apps.googleusercontent.com \
  --oidc-redirect-url https://em.example.com/auth/callback --oidc-allow-domain example.com \
  --api-tokens /etc/evidencemesh/tokens.jsonl
curl -s -H "Authorization: Bearer $TOKEN" https://em.example.com/api/v1/me
```

`emserver` does not terminate TLS: with OIDC on a non-loopback address, put a TLS-terminating
proxy in front (the redirect URL must be https and the session cookie is `Secure`).

## Web app

An `emserver` built with the web app (`make build-full`: the web build, then `go build -tags
webui`; `internal/webui`) also serves the dashboard (`web/`, ADR-0005) at every path outside
`/api/` and `/auth/`: its files, or `index.html` for the app's own routes. A missing path that
looks like a file (it has an extension) is a 404 problem, never the HTML shell. These responses
carry their own CSP (`default-src 'self'`, no inline script or style, no framing, no form
posts); hashed files under `/assets/` are cached for a year, everything else is `no-store`. The
app's files hold no data, so they are served without authentication; every API call it makes is
authenticated as usual, and a 401 sends the browser to the app's sign-in page `/sign-in`, which
lists the server's sign-in methods (`GET /api/v1/auth/methods`) and links to `/auth/login` (OIDC)
or `/auth/saml/login` (SAML) with the page to return to. `--no-web-app` serves the
API only. A plain `go build` has no web app and needs no Node toolchain.

## Authorisation (ADR-0013)

Every route declares the permission it needs, and one check (`internal/api/authorize.go`) runs
after authentication and before the handler. `api.New` refuses a route without a permission.

| Route | Permission |
|---|---|
| `GET /api/v1/health`, `GET /api/v1/openapi.yaml`, `GET /api/v1/auth/methods`, `/auth/*`, web app files | public |
| `GET /api/v1/me` | any authenticated caller |
| `GET /api/v1/alerts/deliveries` | `alerts:admin` |
| `GET`/`POST /api/v1/alerts/routes`, `GET`/`PUT`/`DELETE /api/v1/alerts/routes/{name}`, `POST /api/v1/alerts/routes/{name}/test` | `alerts:admin` (ADR-0023 §7) |
| `GET`/`POST /api/v1/grants`, `POST /api/v1/grants/{name}/revoke` | `auditors:grant` |
| `POST /api/v1/fixtures` | `scenarios:request` (ADR-0013 §7b) |
| `GET /api/v1/admin/roles` | `users:admin` |
| `GET /api/v1/audit`, `GET /api/v1/audit/export` | `audit:read` |
| `GET /api/v1/feed.atom`, `/feed.json`, `/feed.rss` | `feed:read` (implied by `read`) |
| `GET /api/v1/vendor-feed.json` | `feed:vendor` (and `emserver --vendor-feed`) |
| every other route in the table below | `read` |

The drift feeds need `feed:read`, which `read` implies (`authz.Expand`): every caller that reads
drift reads the feeds, and a token with only `feed:read` reads the feeds and nothing else (the
token for a feed reader). The vendor feed preview needs `feed:vendor`, never implied and never
held by an unauthenticated caller; `docs/architecture/FEEDS.md` lists every field of the public,
authenticated and vendor feeds.

`GET /api/v1/drift/issues/change-event` needs `read`, not `pack:generate`, although the PRD
matrix row is "Generate packs / export Change Events": the export renders data a reader already
sees and signs, stores and records nothing (ADR-0013 §7a).

`GET /api/v1/alerts/deliveries` needs `alerts:admin` ("Manage subscriptions"), not `read`: the
delivery history names the configured alert destinations and how they answer, which is
subscription management, not a test result (ADR-0013 §1). It is read only. A loopback server
without authentication (callers have `read` only) answers it with 403; use
`emctl alerts history` there.

The permissions are fixed, one per row of the PRD's RBAC matrix (§9.11):
- `read`, `alerts:admin`, `audit:read`, `feed:read`, `feed:vendor`, `scenarios:request`,
  `auditors:grant` and `users:admin` are in use;
- `pack:generate` and `billing:admin` are reserved for the write endpoints to come.

Who has what:
- **API token:** its scopes, a subset of `read`, `pack:generate`, `alerts:admin`, `feed:read` and
  `feed:vendor`, set with `emctl tokens new --scope` (repeatable), plus what they imply (`read`
  implies `feed:read`). A token without `--scope`, and every token line written before scopes
  existed, has `read` (and so `feed:read`).
- **No authentication configured (loopback):** `read` and `feed:read`.
- **Signed-in person with `--roles`:** the permissions of their role (Owner, Admin, Quality
  Reviewer, Analyst, Viewer, External Auditor; the table is in ADR-0013 §2).
  - A person the roles file does not name has none.
  - So does every person while the file is unreadable or invalid (fail closed).
  - `External Auditor` has none; an active grant opens the runs it names (below).
- **Signed-in person without `--roles`:** `read`, as before.
- **Grant token (`ema_…`):** none; the runs its grant names (below), and `audit:read` when the
  grant was made with `--audit-log`.
- **No authentication configured:** `read` only. Write permissions are never granted to an
  unauthenticated caller.

Roles file entries match the ID token's `sub` exactly, or its email (ASCII case-insensitive) only
when `email_verified` is true. A subject entry wins over an email entry. The file is re-read when
it changes, so role changes apply on the next request. A caller without the permission gets
`403` with problem type `forbidden`. For a token the 403 also carries
`WWW-Authenticate: Bearer error="insufficient_scope", scope="<permission>"` (RFC 6750 §3.1).
Every refusal is logged as `permission denied` with the reason. Configuration how-to:
`docs/user-guide/ACCESS.md`.

### External Auditor grants (ADR-0013 §4, F-ADM-08)

A grant lets one auditor read only the runs it names, until it expires. It gives no permission.

| Route | Open to a grant holder |
|---|---|
| `GET /api/v1/runs/{runId}`, `/report`, `/report.pdf`, `/pack` | yes, for a `runId` an active grant names |
| `GET /api/v1/me` | yes (lists the caller's active grants) |
| `GET /api/v1/audit`, `GET /api/v1/audit/export` | only with an active grant made with `emctl grants new --audit-log` (it gives `audit:read`) |
| every other route | no: `403` |

- **Holder:** a signed-in person whose role is `External Auditor` (matched by subject, or by a
  verified email address), or a grant token sent as `Authorization: Bearer ema_…`.
- **Written on the server host** with `emctl grants new|list|revoke` (no HTTP route; write
  endpoints wait for CSRF protection and idempotency keys). `--audit-log` adds the
  organisation's audit log to a grant; a grant may name no run when it has `--audit-log`.
- **Expiry:**
  - every grant expires: 30 days by default, at most 365;
  - expiry and revocation are checked on every request;
  - an expired or revoked grant token gets `401`; a signed-in auditor without an active grant
    gets `403`.
- **Token storage:** the file holds token hashes only, compared in constant time; token values
  are never logged.
- **Logging:** each request a grant opens is logged as `auditor grant used` (grant, subject,
  run, path), and every request of a grant holder, opened or refused, is an entry in the
  organisation's tamper-evident audit log (see "Audit log" below; FR-ADM-05).
- **Not grantable:** period packs, since the server stores none (ADR-0012 slice 2), and the pack
  preview lists every stream of the ledger.
- **What else a holder sees:** the run detail's `ledger` block (entry count and head hash of
  the whole ledger).

## Organisations (ADR-0018, F-ADM-06, FR-ADM-04)

`emserver --orgs FILE` serves several organisations from one process. Each has its own run
store, key material, change watcher directory and credential files (API tokens, roles, auditor
grants). `--orgs` replaces `--store` and the per-store flags (`--key`, `--tsa-root`,
`--key-history`, `--watch-dir`, `--api-tokens`, `--roles`, `--auditor-grants`); combining them,
or giving `--orgs` with no authentication or with `--no-auth-behind-proxy`, is a usage error
(exit 2). The OIDC flags and `--addr`, `--allowed-host`, `--public-url` stay server-wide.

```json
{"version": 1, "organisations": [
  {"id": "acme", "name": "Acme Forensics", "store": "acme/store",
   "apiTokens": "acme/tokens.jsonl", "roles": "acme/roles.json", "auditorGrants": "acme/grants.jsonl",
   "watchDir": "acme/watch", "keys": ["acme/root-key.pub.pem"]},
  {"id": "beta", "name": "Beta Labs", "store": "beta/store", "apiTokens": "beta/tokens.jsonl"}
]}
```

- **The file** (`internal/orgs`): strict JSON, at most 1 MiB, at most 1000 organisations.
  - `id` matches `[a-z0-9][a-z0-9-]{0,62}`; `name` is 1–100 printable characters. Both are
    unique.
  - `store` is required, and each organisation needs at least one of `apiTokens`, `roles`
    (with OIDC) and `auditorGrants`. The other fields are optional (`watchDir`, `keys`,
    `tsaRoots`, `keyHistory`) and mean what the flag of the same name means.
  - Relative paths are relative to the file's directory.
  - Stores, watcher directories, token, roles, grants and key-history files must be distinct
    (also through hard links and symbolic links). No store or watcher directory may lie inside
    another organisation's. Public keys and TSA roots may be shared.
  - No API token or grant token hash may appear in two organisations' files.
  - `emctl orgs check --config FILE` runs every check without starting a server and prints the
    organisations.
- **The organisation comes from the credential, never from the request.** No route takes an
  organisation; an `org` query parameter is `400` on every API route, and no header selects one.
  - API token (`emt_…`) and grant token (`ema_…`): the organisation whose file holds the token's
    hash. A hash found in two files (possible only if a file was edited after start) is refused
    with `401` and logged as an error.
  - Session: bound at sign-in. `GET /auth/login?org=<id>` asks for an organisation; the
    callback binds it only when that organisation's roles file names the person. Without `org`,
    the first organisation in the file that names the person is used. An unknown `org`, an
    organisation that does not name the person, and a person named by none all get the same
    `403` "Not allowed" page, so organisations cannot be discovered this way.
  - With several organisations, a session needs a roles file entry: an organisation without a
    roles file admits no session, and the single-store rule "no `--roles`: every allowed person
    reads" does not apply.
  - Switching organisation is a new sign-in, which replaces the browser's session.
- **Inside an organisation** everything else is as for one store: the same routes, permissions,
  roles, scopes and grants, read from that organisation's files. Log lines of an organisation's
  handlers carry `org=<id>`.
- **`GET /api/v1/me`** adds `organisation` (`{id, name}`) for every caller and, for a session,
  `organisations`: every organisation whose roles file names the person, in file order. A
  single-store server omits both.
- **Shared between organisations:** the process, the OIDC client and allow-list, the session
  and sign-in limits, the verification slots, the log stream and the operating-system user.
  Use one `emserver` per organisation where that is not acceptable (THREAT_MODEL §3.8d).

## Audit log (ADR-0021, FR-ADM-03, F-ADM-05)

Every request is recorded as one entry in an append-only, tamper-evident audit log per
organisation (`internal/auditlog`, wired in `internal/api/audit.go`). ADR-0021 records the
mechanism and that it is **provisional, pending the founder's patent-attorney review before
public launch**.

- **What an entry says** (`AuditEntry` in `openapi.yaml`): its sequence number and time, the
  organisation, who (`authMethod` session/token/grant/none, `subject`, `email`, `role`), what
  (`action` such as `run.read`, `audit.export`, `auth.sign-in`; `method`; the route template;
  `resources`, the run ID in the path), from where (the peer address the server saw, and a
  truncated, sanitised User-Agent), the result (`status`, `outcome`, and for a refused or failed
  SAML sign-in `reason`, a category such as `signature`, `audience` or `replay`, ADR-0025) and the
  request ID. `reason` is omitted when empty, so entries written before it existed keep their
  canonical form.
- **Never recorded:** request bodies, query strings, headers other than the sanitised
  User-Agent, cookies, tokens, codes or secrets. A filter in a query string is therefore not in
  the entry; the route and the outcome are.
- **What is recorded:** every API request, refused ones included (401 with the route and run
  ID, 403, 400, 404/405 as `not-found`, 429, the Host check's 403 as `request.host-refused`),
  sign-in (`auth.sign-in`: `ok`, `refused` by the allow-list or roles, `failed`), SAML sign-in
  (`auth.saml-sign-in`, the same outcomes with `reason`), the start of a sign-in (`auth.login`,
  `auth.saml-login`) and sign-out. Not recorded: `GET /api/v1/health` and the web app's
  static files.
- **Outcomes:** `ok`, `unauthenticated`, `denied`, `not-found`, `rate-limited`,
  `client-error`, `error`, `started`, `refused`, `failed`.
- **Which log:** the organisation the credential belongs to (ADR-0018). A request refused
  before an organisation is known goes to the server's log: on a single-store server that is the
  organisation's log; with `--orgs` it is a separate log (organisation `_server`) that no API
  route serves (`emctl audit --org _server`).
- **Fail closed:** a request with a method other than `GET`/`HEAD`, and every audit log
  request, first writes an entry with outcome `started`; when that write fails the request is
  refused with `503 audit-unavailable` and the handler never runs. Sign-out is never refused. A
  read's entry is written after the response; when that write fails the read was already
  served and the failure is logged as an error (a gap the log itself cannot show).
- **The tree:** each entry's RFC 8785 canonical JSON is a leaf of an RFC 6962 Merkle tree
  (`internal/merkle`). A tree head (organisation, size, root, time, key ID) is signed in a DSSE
  envelope **on demand only**: on export, `emctl audit head|export`. There are no
  fixed-interval commitments, no chain of heads and no blockchain.

| Method and path | What it returns |
|---|---|
| `GET /api/v1/audit?subject=&action=&outcome=&from=&to=&limit=&cursor=` | The organisation's entries, newest first: `{organisation, treeSize, entries, nextCursor?, signing}`. `subject` exact; `action` exact or a prefix ending in `.` (`run.`); `outcome` one of the outcomes above; `from`/`to` RFC 3339 times; `limit` 1–500, default 100; `cursor` is the `nextCursor` of the previous page. `signing` says whether this server can sign an export. |
| `GET /api/v1/audit/export` | The whole log (`audit-export/v1`): every entry with a tree head signed now over exactly those entries. Attachment `audit-<org>-<entries>.json`. The export's own `started` entry is in it. `503 audit-unavailable` without an audit signing key. |

Both need `audit:read`: Owner, Admin and Quality Reviewer (ADR-0013 §2), and an External
Auditor grant made with `--audit-log`. API tokens cannot have it.

**emserver flags:**
- `--audit-log FILE` keeps the log in an append-only JSON Lines file (fsync per entry; appends
  take an exclusive file lock, so `emctl audit` and several processes can share the file). With `--orgs` it is the server's own log, and each organisation
  names its log in the organisations file (`"auditLog": "acme/audit.jsonl"`).
- `--audit-dsn-env NAME` keeps every log in PostgreSQL instead (the connection string is read
  from the environment variable; the table refuses UPDATE, DELETE and TRUNCATE by trigger).
- Without either the log is in memory (at most 100 000 entries; lost on restart; a warning at
  start).
- `--audit-key KEY.pem` (Ed25519) or `--audit-kms-key KEY` (AWS KMS) signs tree heads; without
  one, exports answer 503.

**Checking it offline:**
- `emverify audit --key PUB.pem [--key-history FILE] [--previous EARLIER] [--json] FILE`
  verifies an export or a head: A01 format, A02 entries well formed and in order, A03 tree head
  signature, A04 key valid at the issue time, A05 entries hash to the signed root, A06 every
  entry's inclusion proof, A07 (with `--previous`) the RFC 6962 consistency proof from the
  earlier head. An edited, deleted, reordered or truncated entry, or a head signed by another
  key, fails. Exit 0 pass, 1 fail, 2 usage.
- `emctl audit head|export|verify|consistency` is the operator side (sign a head now, export,
  verify, prove that a later export extends an earlier one).
- **What it does not prove:** an operator who controls the log and the key can rewrite the
  whole log and sign a new head; only a head published earlier, kept elsewhere and checked with
  `--previous`, shows that. The head's time is the signer's clock (no RFC 3161 token).

## Endpoints

| Method and path | What it returns |
|---|---|
| `GET /api/v1/health` | `{status, version, api}`. Does not read the store. |
| `GET /api/v1/auth/methods` | Public: how people sign in here, `{methods: [{method: "oidc"\|"saml", loginPath, entityId?, metadataUrl?, acsUrl?}]}` (empty with no sign-in for people). The SAML entry carries the SP entity ID, metadata URL and ACS URL, all public in the SP metadata anyway. The web app's sign-in page and Settings read it (ADR-0025). |
| `GET /api/v1/openapi.yaml` | The OpenAPI document (`application/yaml`). |
| `GET /api/v1/me` | The caller: `{method: "session", subject, email?, name?, expiresAt, role?, permissions, grants?}` for a signed-in person (`role` from the roles file; `grants` for an External Auditor on a server with a grants file), `{method: "token", subject: "token:<name>", tokenName, scopes, permissions}` for an API token, `{method: "grant", subject: "grant:<name>", grantName, expiresAt, grants, permissions: []}` for an External Auditor grant token, `{method: "none", permissions: ["read", "feed:read"]}` when the server has no authentication configured. Each `grants` entry is `{name, runs, expiresAt}`. Needs no permission, so a caller refused elsewhere can see why. |
| `GET /api/v1/streams` | Per stream: run count, PASS/WARN/FAIL/INCONCLUSIVE counts (SEED_INCOMPLETE runs are counted as inconclusive), first run time, last run (ID, time, verdict), last PASS run (`lastPass`, null when the stream never passed), open drift issues, gap slots. Sorted by stream. |
| `GET /api/v1/runs?stream=&verdict=&from=&to=&q=&limit=&cursor=` | Runs from the ledger, newest first; `verdict` is one of PASS, WARN, FAIL, INCONCLUSIVE, SEED_INCOMPLETE (manifest time, then run ID, descending). `q` searches every run in the ledger, not one page: a run matches when each whitespace-separated word of `q` is a substring of its run ID or its stream, ignoring case (the web app's table search rule); at most 200 bytes, blank = no search; it combines with the other filters and with the cursor and leaves the order unchanged. The handler already scans the verified ledger's runs for the other filters, so the search needs no index. `limit` 1–200, default 50. Opaque cursor (base64url of the last run's time and ID); a page starts strictly after it, so runs recorded later never shift a page. |
| `GET /api/v1/runs/{runId}` | The ledger record, the pack on disk compared with the ledger's manifest hash, a summary of the signed manifest (including `seedCheck`: seeded items read back, verified, and the keys of those missing or mismatched; null when no seed verification was performed; `criteriaAssessment`: the outcome, counts and IDs of the per-assertion acceptance criteria not met, null when the plan pre-registers none; `build`: the sealing binary's module, Go version, build settings, executable SHA-256 and dependency modules; `tsaIdentity`: the TSA signing certificate and policy seen in `plan.tsr`, both null for packs sealed before they were recorded; `dualPath`: for a dual official-path run (ADR-0017, rule set `rs-1.5.0`), each path's recipe, method, verdict, counts, findings by rule and drift signatures outside documented limitations, and the cross-path comparison (items in both, only in A, only in B, values compared, disagreements, verdict, XPATH signatures), null for a single-path run; and `configurationComponents`: every configuration fingerprint component (PRD FR-EVD-04) with its SHA-256 and, when `described` is true, the readable value it hashes (`detail`, shown only when its canonical JSON hashes to the recorded component hash; a component this server does not know is listed by name and hash with `described: false`), in the engine's order and then by name), and the verifier's full check list (same checks as `emverify`), computed on this request; and `drift`: what this run's own ledger entry recorded about drift, by signature (sorted): the rule, whether the run's findings have the signature (`seen`), and the transition the entry made (`from`/`to`, null when none). Only this run's entry is read, so an External Auditor grant for the run sees nothing of other runs. The web app compares two runs from these (`/runs/compare`) and links each signature to its drift issue. |
| `GET /api/v1/runs/{runId}/report` | The HTML Validation Evidence Report (`report.Build` + `RenderHTML`, as `emctl report --pack`). |
| `GET /api/v1/runs/{runId}/report.pdf` | The same report as PDF (`report.RenderPDF`, ADR-0011), same data and same gate. Attachment. See "Downloads" below. |
| `GET /api/v1/runs/{runId}/pack` | The run's sealed evidence pack as a deterministic ZIP, only when it matches the ledger and verifies on this request. Attachment. See "Downloads" below. |
| `GET /api/v1/drift/events?stream=&limit=&cursor=` | Drift status transitions in ledger order, each with its ledger entry number. Paginated (see below). |
| `GET /api/v1/drift/issues?status=&stream=&limit=&cursor=` | Tracked issues, by stream then signature; `status` is `open` (default: suspected, confirmed or flaky), `all`, `suspected`, `confirmed`, `flaky` or `resolved`. Paginated (see below). |
| `GET /api/v1/drift/issues/detail?stream=&signature=` | One drift issue in detail (PRD F-WEB-02, UJ-2): the issue as listed, its status transitions, open since / resolved at, the rule's description from the rule catalogue, the findings of its signature in the first and last runs that saw it, the affected item's canonical record before (last PASS run before the issue first appeared) and after (first run that saw it), and the configuration fingerprints of those two runs. Query parameters, because signatures contain `|` and streams `/`. See "Drift issue detail" below. |
| `GET /api/v1/drift/issues/raw?stream=&signature=&side=before\|after&providerId=` | The raw provider JSON of one affected item (PRD F-WEB-02, FR-WEB-02) in the baseline run (`before`) or the first run that saw the issue (`after`): the exact bytes of the item's object inside the captured page, as a JSON string, with its JSON Pointer, the capture's SHA-256 and the request metadata row (method, allow-listed path template, status, page, page-token SHA-256, start time). `providerId` only for a signature without a fixture key. See "Raw provider JSON" below. |
| `GET /api/v1/drift/issues/change-event?stream=&signature=&format=json\|html` | The Change Event of one drift issue (PRD FR-DRF-08), as the canonical `change-event/v1` JSON or the same data as an HTML page, for the customer's own impact assessment. Attachment. Built only from verified input: `409 pack-not-verified` when a pack of a run that recorded a transition does not verify, `503 watch-log-unverified` when the change watcher's logs do not. The same bytes as `emctl changeevent --store`. See "Change Event export" below. |
| `GET /api/v1/gaps?stream=&limit=&cursor=` | Ledger gap entries (scheduled slots with no run: `missed`, `skipped`, `failed`), in ledger order. Gaps are never listed as runs. Paginated (see below). |
| `GET /api/v1/packs/preview?from=&to=&streams=` | What `emctl bundle` would put into a period pack for this period and these streams, from the verified ledger: the runs (every verdict, flaky marked), per-stream counts, gaps, drift events, issues open at the period end, plan versions, configuration fingerprints, the limitations registry, blockers, and the exact `emctl bundle` and `emverify` commands. Builds, signs and stores nothing. No parameter excludes a run (ADR-0012). See "Period pack preview" below. |
| `POST /api/v1/packs/jobs` | Create a pack generation job (ADR-0024): `{"kind":"period-pack","from","to"[,"streams"]}` or `{"kind":"run-pack","runId"}`. `202` + `Location` + the job. Needs `pack:generate`. Optional `Idempotency-Key`, `If-Match` (the preview's ETag). See "Pack generation jobs". |
| `GET /api/v1/packs/jobs/{jobId}` | The job: state, step, progress, creator, error or result. Needs `pack:generate`. |
| `DELETE /api/v1/packs/jobs/{jobId}` | Cancel a queued or running job (`409 job-finished` after). Needs `pack:generate`. |
| `GET /api/v1/packs/jobs/{jobId}/download` | The job's result ZIP once succeeded (`409 job-not-finished` before). Attachment. Needs `pack:generate`. |
| `GET /api/v1/heads` | Published ledger heads (ADR-0009) from `<store>/heads.jsonl`, each verified (signature, RFC 3161 time, key valid at that time). Trust is the operator's keys and TSA roots, else the store's `keys/` files; without both, 503 `trust-unavailable`. For each head, `inLedger` says whether the served ledger contains it. `consistent: false` means the ledger was rebuilt or truncated after a head was published. |
| `GET /api/v1/keys/history` | The publisher key history this server verifies packs with (PRD F-EVD-10, ADR-0007), checked on this request with the verifier's own code: keys (status as of the last event), every add / retire / revoke event with its signer, RFC 3161 time and payload hash, and `state` `verified`, `integrity-only`, `unverified` or `not-configured`. See "Publisher key history" below. |
| `GET /api/v1/keys/history.jsonl` | The same history file's exact bytes (attachment `history.jsonl`, `application/octet-stream`, `ETag`, `Repr-Digest`) for offline checking with `emverify --key-history`. 404 without a history; 503 `trust-unavailable` when it does not verify. |
| `GET /api/v1/fixtures` | The store's fixture registry (`<store>/fixtures.jsonl`, PRD FR-FIX-04; `docs/architecture/FIXTURE_LANGUAGE.md` §7): every registered fixture set version with its `sourceHash` (canonical content) and `expectedHash` (expanded expected state), sorted by name and then numeric version; an empty list when no set was registered. Does not use the ledger. A registry file that does not read as valid, unique entries gives 503 `fixture-registry-unverified`. Sets are registered by `emctl` (`fixtures register`, and every `demo --store` and `schedule` run) or with `POST /api/v1/fixtures`. |
| `GET /api/v1/fixtures/{name}/{version}` | One registered version (404 when not registered). `ETag`. |
| `POST /api/v1/fixtures` | Register a version with its two hashes (body: a fixture entry). 201 new, 200 already registered with the same hashes, `409 immutable` with other hashes (FR-FIX-04). Needs `scenarios:request`. |
| `GET /api/v1/alerts/routes` | The alert routes (`--alert-routes FILE`) without secrets: filter, destination kind, webhook `urlFingerprint` and `urlLast4`, environment variable names, and each route's `etag`. 404 `not-configured` without a routes file. Needs `alerts:admin`. |
| `POST /api/v1/alerts/routes` | Create a route (201, `Location`, `ETag`; 409 when the name is taken). Needs `alerts:admin`. |
| `GET`/`PUT`/`DELETE /api/v1/alerts/routes/{name}` | Read, replace or delete one route. `PUT`/`DELETE` need `If-Match` (428 without, 412 when stale); a `PUT` that leaves out the webhook URL keeps it. Needs `alerts:admin`. |
| `POST /api/v1/alerts/routes/{name}/test` | Send one clearly marked delivery-test alert (kind `test`, "It carries no test result") to the route's destination, signed, once; recorded in the delivery history; `outcome` `delivered` or `failed` with a redacted reason. Needs `alerts:admin`. |
| `GET /api/v1/grants` | External Auditor grants (`--auditor-grants FILE`) with status, never tokens (a 16-hex fingerprint of the stored hash). Needs `auditors:grant`. |
| `POST /api/v1/grants` | Create a grant for a subject, an email or a new grant token; the token is in this `201` only. Needs `auditors:grant`. |
| `POST /api/v1/grants/{name}/revoke` | Revoke a grant now (404 unknown, 409 already revoked). Needs `auditors:grant`. |
| `GET /api/v1/admin/roles` | Read-only roles view: who has which role in the roles file, and each role's permissions. Needs `users:admin`. |
| `GET /api/v1/changes?source=&candidates=&limit=&before=` | The change watcher's log (`emserver --watch-dir`; `docs/architecture/CHANGE_WATCHER.md`), newest first. `candidates=true` lists drift candidates only. `limit` 1–200, default 50; `nextBefore` pages to older entries. The hash chain is verified on every request. Without `--watch-dir` the answer is 404. |
| `GET /api/v1/weekly?week=` | The Weekly Drift Report (`docs/architecture/WEEKLY_REPORT.md`) for an ISO week such as `2026-W50` (default: the last complete week, UTC), computed on this request from the verified ledger and, with `--watch-dir`, the verified change log. Same content as `emctl weekly`. |
| `GET /api/v1/weekly/report?week=` | The same report as print-ready HTML (no scripts; the report CSP). |
| `GET /api/v1/weekly/report.pdf?week=` | The same report as PDF (`report.RenderWeeklyPDF`, the file `emctl weekly` writes). Attachment. |
| `GET /api/v1/feed.rss` | The same drift feed items as RSS 2.0 (`application/rss+xml`), with `atom:link rel="self"`. Only with `--public-url` (RSS needs an absolute channel link); 404 otherwise. Deterministic. |
| `GET /api/v1/feed.json` | The same drift feed items as JSON Feed 1.1 (`application/feed+json`, https://www.jsonfeed.org/version/1.1/), with an `_evidencemesh` extension object per item (kind, stream, signature, rule, state, linked changes); `home_page_url` and `feed_url` when `--public-url` is set. Deterministic. |
| `GET /api/v1/alerts/deliveries?state=&deliveryId=&limit=` | The alert delivery history (PRD FR-ALR-03; `<store>/alerts.deliveries.jsonl`, written by `emctl alerts` and `emctl schedule`, `docs/architecture/ALERTS.md` §2): one entry per delivery (alert × destination), newest last attempt first, with its state (`delivered`, `pending`, `failed`), attempt count, first and last attempt times and the last attempt (outcome, HTTP status, error class, redacted error, retry wait or `notBefore`), plus totals by state. `state` filters; `deliveryId` returns one delivery with every attempt in `attempts` (404 if unknown); `limit` 1–500, default 100 (`truncated` when more match). Destinations are named by host only; no URL path or query, secret or payload is recorded. Needs `alerts:admin`. |
| `GET /api/v1/audit?…` | The organisation's audit log, newest first, filtered and paged. Needs `audit:read`. See "Audit log". |
| `GET /api/v1/audit/export` | The whole audit log with a tree head signed now; `emverify audit` checks it offline. Needs `audit:read`. See "Audit log". |
| `GET /api/v1/feed.atom` | The Atom drift feed (`application/atom+xml`): confirmed, flaky and resolved drift events from the verified ledger, with recorded links, plus provider drift candidates when `--watch-dir` is set. With `--public-url` and the web app served, each drift item links to its issue page (FR-ALR-02). Deterministic: the same bytes for the same inputs. Needs `feed:read`. |
| `GET /api/v1/vendor-feed.json?provider=&suspected=&limit=` | The vendor feed **product preview** (F-FEED-03): per drift issue, the signature and rule, transitions, runs and findings, affected items before/after, configuration comparison, change links, reproduction fixture and the signed manifests (DSSE) of the baseline, first-seen and last-seen runs. Only with `--vendor-feed` (404 otherwise; single store only); needs `feed:vendor`. Suspected issues only with `suspected=true`; `limit` 1–50, default 10. `docs/architecture/FEEDS.md` §4. |

Sign-in routes (browser flow, not part of the JSON contract in `openapi.yaml`; the first two only
with `--oidc-issuer`, the `/auth/saml/*` ones only with `--saml-idp-metadata`, sign-out with
either):

| Method and path | What it does |
|---|---|
| `GET /auth/login?next=/path` | Starts the authorization code flow (PKCE S256, state, nonce kept server-side) and redirects (302) to the identity provider. Sets the short-lived `__Host-em_login` cookie that binds the flow to this browser. `next` must be a local path, else `/`. At most 1000 sign-ins in progress (503 `busy`); per client (the TCP peer, IPv6 by /64, or the `X-Forwarded-For` address behind a `--trusted-proxy`) at most 20 starts at once then one every 3 s, and at most 50 sign-ins in progress, OIDC and SAML together (429 `rate-limited` with `Retry-After`); 503 `idp-unavailable` if discovery fails. With `--orgs` it also accepts `org=<id>` (at most once; a malformed ID is 400): the organisation the session should bind to (see "Organisations"). A single-store server answers `org` with 400. |
| `GET /auth/callback` | Checks state (single use, ≤ 10 min, bound to the browser) and `iss`, redeems the code, validates the ID token and the allow-list, starts a session and redirects (303) to `next`. With `--orgs` it binds the session to an organisation that names the person, or answers "Not allowed". Failures render a fixed HTML page: 403 "Not allowed" for the allow-list (and, with `--orgs`, for no matching organisation), 400/502 "Sign-in failed" otherwise. Reasons go to the server log only. |
| `GET /auth/saml/metadata` | The SP metadata (`application/samlmetadata+xml`): entity ID, `AuthnRequestsSigned` and `WantAssertionsSigned` true, the signing certificate, the HTTP-POST ACS. Deterministic. No query. |
| `GET /auth/saml/login?next=/path` | SP-initiated SAML sign-in (ADR-0025): a signed AuthnRequest (RSA-SHA256, HTTP-Redirect binding) and a 302 to the IdP. Sets `__Host-em_saml` (Secure, HttpOnly, SameSite=None, 10 min): a random value that maps, server-side and once, to the request ID, `next` and `org`. `next` and `org` as for `/auth/login`. At most 1000 SAML sign-ins in progress (503 `busy`); the per-client limits of `/auth/login`, shared with it (429 `rate-limited`). |
| `POST /auth/saml/acs` | The IdP's HTTP-POST of `SAMLResponse` (form, ≤ 512 KiB). Takes this browser's pending sign-in (single use, ≤ 10 min) and checks the Response: the assertion signed by an IdP metadata certificate (always required), structure (one assertion; signature wrapping refused), issuer, audience, recipient, destination, `InResponseTo` = the pending request ID, times (2 min skew), replay. Then the roles file (and with `--orgs` the organisation) must name `saml:<NameID>` or the email attribute; starts a session and redirects (303) to `next`. Failures: 400 "Sign-in failed" (or 415 for a body that is not a form), 403 "Not allowed"; the reason category goes to the audit entry (`reason`) and the log, never the assertion. IdP-initiated (unsolicited) responses are refused (`no-request`). |
| `POST /auth/logout` | Needs an `Origin` header naming this server (the redirect URL's origin or an allowed Host); otherwise 403 `origin-not-allowed`. Ends the session, clears the cookie, answers 204. Does not sign out of the identity provider. |

Every ledger-backed response carries a `ledger` object (`verified: true`, entry count, head hash,
SHA-256 of the file, drift policy), so a client can tell which ledger state it is looking at.

`/api/v1/gaps` was added beyond the original brief because the ledger now records gaps
(commit 4ed0ab9); without it a client could not see missing slots.

## Write endpoints (ADR-0023)

Every route other than `GET`/`HEAD` (the table above) is a write: the administration routes and
the pack jobs (`POST`/`DELETE /api/v1/packs/jobs…`, "Pack generation jobs"). All of them:
- **are audited fail-closed** (ADR-0021, provisional pending the patent-attorney review,
  OPEN_QUESTIONS 31). A `started` entry is written before the handler runs (503
  `audit-unavailable` if it cannot be), and the final entry carries `change`: the target
  (`alert-route:ops`, `grant:acme-q4`, `fixture:name@version`) and the SHA-256 of its
  secret-free state before and after (a pack job's entries name its `jobId` instead). Never a
  body, URL or secret.
- **need a CSRF token with a session cookie.** The session's `csrfToken` (from `GET /api/v1/me`)
  goes in `X-CSRF-Token`, and `Origin` must be one of the server's own origins (or, without
  `Origin`, `Sec-Fetch-Site: same-origin`). Otherwise `403 csrf-refused`. API tokens need
  neither.
- **accept `Idempotency-Key`** (FR-API-03, draft-ietf-httpapi-idempotency-key-header-09):
  - one RFC 9651 String in double quotes, 1–255 printable ASCII characters; anything else
    (unquoted, empty, repeated) is `400`;
  - keys are per caller (a hash of the authentication method, subject and key);
  - the same key and the same method, path and body replays the stored response
    (`Idempotent-Replayed: true`);
  - another body gives `422 idempotency-key-reused`;
  - a request still in flight gives `409 idempotency-in-progress`;
  - kept 24 h in memory and lost on restart, except for a pack job create: its record keeps the
    key's hash for the job's retention, across restarts, and a retry gets the job's current
    state.
- **take `application/json` bodies**: at most 64 KiB (413), decoded strictly (an unknown field
  is 400); any other media type is 415.
- **keep secrets write-only.** Webhook URLs are never returned. Grant tokens are returned once.
  Through the API, a route may name only `EVIDENCEMESH_ALERT_*` environment variables.

Webhook routes reach **public addresses only** (ADR-0023 §5a): a URL whose host is written as a
non-public address or `localhost` is `400`; a test-send (and `emctl`'s deliveries of the routes
file) connects only to globally reachable addresses, checked on the address it resolves and
connects to, without a proxy and without following redirects. A refused test-send answers
`outcome: failed`, `errorClass: destination-refused`, naming the kind of address only.
`--alert-allow-loopback-webhooks` (tests) is the one exception: loopback, for a URL written as
loopback.

Alert routes stay in the YAML file `emctl alerts --routes` and `emctl schedule --alert-routes` read,
written atomically under `<file>.lock` (`emserver --alert-routes FILE`, or `alertRoutes` per
organisation; `--alert-allow-loopback-webhooks` allows plain-http webhooks to loopback, for
tests). Those commands read the file when they start: restart a running `emctl schedule` to
pick up a change made in the web app.

FR-API-04 ("audit entry exists"): every request made with an API token is already audited as
`authMethod: token`, `subject: token:<name>`, and a revoked token's request as
`unauthenticated`. Creating and revoking tokens is still `emctl tokens` on the server host.
FR-WAT-04: no link endpoint yet; `emctl watch link` records the linker in the watcher's link
log, and a future endpoint is audited with the authenticated subject (ADR-0023 §9).

## Pagination of drift events, drift issues and gaps

The three lists return one page at a time, in exactly the order the unpaginated lists had (events
and gaps: ledger order, oldest first; issues: stream, then signature). Filters (`stream`, `status`)
apply as before and combine with paging.

- `limit`: 1–500, default 100. Anything else is `400 bad-request`.

  The runs list keeps its own `limit` range (1–200, default 50; its cursor is a time and run ID,
  not a ledger position). The ranges are unchanged so existing clients keep working; every page
  size the web app offers (25, 50, 100, 200, its rows-per-page setting) is accepted by all four
  lists, and `TestContractListLimitsMatchServer` checks the documented ranges against the
  handlers' constants.
- `nextCursor` is **always present**: a string when more items match, `null` on the last page. A
  page with a next cursor is always full, and the last page is never an empty extra page.
- `cursor`: the previous page's `nextCursor`, unchanged, with the same filters. It is opaque to
  clients: base64url without padding (`internal/api/paging.go`).

**Cursor design.** A cursor holds a version, the list it belongs to, a 16-hex-digit hash of the
filters, a ledger position and the hash of one ledger entry (the "anchor"):

| List | Position | Anchor |
|---|---|---|
| events | ledger entry `seq` of the last event returned, and the event's index within that entry | that entry's hash |
| gaps | ledger entry `seq` of the last gap returned | that entry's hash |
| issues | index of the last issue returned in the sorted list of all issues | the ledger's last entry when the first page was served |

The next page starts strictly after the position. Before serving it, the server checks that the
ledger it now serves still has the anchor entry with the same hash. Because each entry's hash covers
the previous entry's hash, a matching anchor proves that every entry up to it is unchanged, so the
pages already returned are still part of the served ledger.

- If the anchor is missing or has another hash (the ledger was replaced, rebuilt or truncated), the
  answer is **`409 ledger-changed`** and the client starts again from the first page. A cursor from
  another ledger therefore fails loudly; it never continues at a position in a different history,
  and no item is skipped without the client being told.
- Events and gaps: the ledger is append-only and these lists are oldest first, so a ledger that only
  grew keeps every earlier position and new items appear on later pages.
- Issues: the issue list is the drift state after the whole ledger, and any new entry can change an
  issue's state. An issue cursor is therefore anchored on the last entry and gives `409` as soon as
  the ledger has grown, instead of mixing two ledger states in one walk.
- A cursor that is not base64url, has the wrong form or a non-canonical spelling, belongs to
  another list, was issued for other filters, or names an event or gap the (matching) entry does not
  have is `400 bad-request`.
- Cursors are not signed: forging one can only select a different starting point in the same
  verified ledger, which the client could ask for anyway. The anchor hash is what catches a cursor
  from a different ledger.

## Entity tags (`ETag` / `If-None-Match`)

The JSON lists computed from the ledger or the change log carry a strong `ETag`: `GET
/api/v1/streams`, `/runs`, `/drift/events`, `/drift/issues`, `/drift/issues/detail`, `/gaps`,
`/packs/preview`, `/heads`, `/changes` and `/weekly`, the fixture registry (`/fixtures`, which
depends only on the registry file), and the Change Event export
(`/drift/issues/change-event`, JSON and HTML). A request whose `If-None-Match` matches (weak comparison, a list of tags, or `*`) gets
`304 Not Modified` with the same `ETag`, the security headers and no body. HEAD behaves the same.

- **The tag is the SHA-256 of the exact response body** (`internal/api/etag.go`). Every body names
  the ledger it was computed from (`ledger.headHash`, `ledger.sha256`) and also depends on the query
  and page, the heads file, the change log and the week. Hashing the body covers all of these
  inputs, including ones added later, so the tag changes whenever any of them changes the response
  (a new ledger entry changes every ledger-derived tag) and never changes otherwise.
- **The response is computed first, from a ledger that verified on this request**, and only then
  compared with `If-None-Match`. An error is never turned into `304`: a ledger that stops verifying
  gives `503 ledger-unverified` even to a client that sends the previous tag or `*`. Problem
  responses carry no `ETag`.
- The saving is bandwidth and client work, not server work: the server still verifies and builds
  the response (the verified ledger snapshot is cached by its SHA-256 anyway).
- Responses keep `Cache-Control: no-store`, so browsers do not store them and do not send
  `If-None-Match` by themselves (the web app fetches with `cache: "no-store"`). Scripts and sync
  jobs that keep the body can send the tag back.
- The downloads (`/runs/{runId}/pack`, `/runs/{runId}/report.pdf`, `/weekly/report.pdf`) are
  tagged the same way, and a pack or report that does not verify is `409` whatever
  `If-None-Match` says (see "Downloads").
- Not tagged: `health`, `openapi.yaml`, `me`, the run detail (it re-verifies the pack each time),
  the HTML reports and the Atom feed.

## Request IDs (`X-Request-Id`)

Every response the server writes carries `X-Request-Id`: 128 bits from `crypto/rand`, as 32
lowercase hex digits, new for every request (`internal/api/requestid.go`). That includes data,
`304`, every problem document, the Host check's `403`, a recovered panic's `500`, the web app's
files and the sign-in routes; it is set before routing, authentication or any handler runs.

- **In problem documents**, as the RFC 9457 §3.2 extension member `requestId`, equal to the
  header. A problem copied out of the browser therefore still names its request.
- **In the log**: one `request` line per request (slog, info), written when the response is
  complete, with `request_id`, `method`, `path`, `status`, `bytes` and `duration`. The path is
  logged **without the query string** (the sign-in callback's query holds the authorisation code
  and `state`); no header, cookie, token or body is logged. The other log lines of a request
  (permission denied, an I/O error behind a `500`) come just before its request line; a
  recovered panic's log line carries the same `request_id`.
- **Client IDs are ignored.** An `X-Request-Id` sent by the client is neither echoed nor logged:
  accepting one would let a caller choose what the server log says (log forging, making one
  request look like another, colliding IDs on purpose). A reverse proxy that assigns its own IDs
  keeps them in its own log.
- The web app shows the ID in its error panels ("Request ID"), so a user can quote it to the
  operator, who finds the request with `grep request_id=<id>` in emserver's log.
- Not covered: a request `net/http` rejects before the handler runs (a malformed request line or
  headers over `MaxHeaderBytes`) gets Go's own plain-text `400`/`431` without an ID.

## Errors

RFC 9457 problem details (`application/problem+json`, `{type, title, status, detail,
requestId}`) for every error, including unknown routes (404) and wrong methods (405 with `Allow`).
`requestId` is the response's `X-Request-Id` (see "Request IDs"). Types are identifiers
under `https://evidencemesh.io/problems/` (the same convention as the schema IDs; RFC 9457
§3.1.1 allows non-resolvable type URIs; the pages are not published).

| Status | Type | When |
|---|---|---|
| 400 | `bad-request` | Unknown, repeated, over-long or malformed query parameter (including a `limit` out of range and a malformed cursor, or one issued by another list or for other filters); malformed run ID. Pack preview: a missing, fractional or empty period, an empty or repeated stream name, a stream the ledger does not record, or any parameter that tries to exclude a run (the detail says that no run can be excluded). |
| 401 | `unauthenticated` | Authentication is configured and the request has no valid session or API token (or the session expired). Sent with `WWW-Authenticate: Bearer`. Unknown paths answer 401 too, so routes cannot be enumerated. |
| 403 | `host-not-allowed` | Host header not in the allow-list. |
| 403 | `forbidden` | The caller is authenticated but lacks the route's permission (ADR-0013): a token without the scope (then also `WWW-Authenticate: Bearer error="insufficient_scope", scope="…"`), a person whose role does not grant it, a person the roles file does not name, any person while the roles file cannot be read. The detail names the missing permission. |
| 403 | `origin-not-allowed` | `POST /auth/logout` without an `Origin` naming this server. |
| 404 | `not-found` | Unknown route, non-canonical path (`..`, `.`, `//`), a run the ledger does not record, or a stream or drift issue signature the ledger does not track. |
| 405 | `method-not-allowed` | Anything but GET/HEAD. |
| 304 | (no body) | `If-None-Match` matches the response's `ETag` (ledger-derived lists and the downloads). |
| 409 | `pack-not-verified` | Report (HTML or PDF), pack download or Change Event requested for a pack that is missing, does not match the ledger's manifest hash, or does not verify; for the pack download also a pack directory that is a symbolic link or holds anything but regular files at evidence-pack-layout paths. |
| 409 | `pack-too-large` | Pack download: the pack is over the server's download limit (256 MiB in total or 65,535 files). Says nothing about whether the pack verifies. |
| 409 | `ledger-changed` | A page cursor's anchor entry is not in the served ledger with the same hash (replaced, rebuilt or truncated ledger), or, for drift issues, the ledger has grown since the first page. Start again from the first page. |
| 503 | `ledger-unverified` | The ledger does not verify, is over the size limit (256 MiB), or is missing while runs exist. No ledger data is served. |
| 503 | `trust-unavailable` | A store trust file (`keys/root-key.pub.pem`, `dev-tsa-root.pem`, `history.jsonl`) is present but unreadable or invalid. There is no silent fallback. |
| 503 | `heads-unverified` | A line of `<store>/heads.jsonl` does not verify. A head that verifies but is missing from the ledger is not an error; it is reported as data. |
| 503 | `fixture-registry-unverified` | `<store>/fixtures.jsonl` does not read as valid entries with unique (name, version). Nothing of it is served; the detail names neither the path nor an entry (the reason is in the server log). |
| 503 | `watch-log-unverified` | The change watcher's change or link log does not verify. No entries are served. |
| 429 | `rate-limited` | `GET /auth/login` or `GET /auth/saml/login`: too many sign-in starts, or sign-ins in progress, from one client (ADR-0025 §9). Sent with `Retry-After` (seconds). |
| 503 | `busy` | The client went away while waiting for a verification slot; or too many sign-ins in progress, clients starting sign-ins (more than 10 000 tracked), or sessions active. |
| 503 | `idp-unavailable` | `GET /auth/login` could not fetch the identity provider's discovery document. |
| 500 | `internal` | Unexpected error (details only in the server log). |

A run pack that **fails** verification is not an error: `GET /api/v1/runs/{runId}` answers 200
with `verification.ok: false` and the failing checks. The verifier's result is data.

## Drift issue detail

`GET /api/v1/drift/issues/detail?stream=<stream>&signature=<signature>` (both required, exact
match, at most 512 characters each; anything missing or extra is `400`; an unknown stream or
signature is `404`). It carries an `ETag` like the lists, and a ledger that does not verify is
`503` whatever `If-None-Match` says. Built only from what the store already holds:

| Part | Source |
|---|---|
| `issue`, `events` | The verified ledger, exactly as in `/drift/issues` and `/drift/events` (this signature only, ledger order). |
| `firstSeenAt` | The ledger time of the run that first saw the signature (`issue.firstSeen`). |
| `openSince` | The time of the run that opened the current episode (the latest event from "not tracked" or `resolved`); `null` while resolved. For an issue that came back, this is later than `firstSeenAt`. |
| `resolvedAt` | The time of the resolving run; `null` unless resolved. |
| `rule` | `reconcile.RuleByID`: name, "fires when" text, class, severity and error category from the rule catalogue, the same source as the generated table in `RULES.md` and `emctl rules`, with the catalogue version. `null` if this server's catalogue has no such rule. |
| `baseline`, `firstSeenRun`, `lastSeenRun` | The stream's last PASS run before `firstSeen` (`null` when there is none), the run that first saw the signature and the run that last saw it. Each run's pack is verified on this request (the same checks as `/runs/{runId}`, the same trust inputs and the same concurrency limit). `pack.state` is `verified`, `missing`, `mismatch` (manifest differs from the ledger), `unverified` (failing checks listed) or `unreadable`. `findings` are the findings with this signature from a verified pack's signed results; empty otherwise. Each finding carries its five links (PRD FR-ENG-06): `rule`, `category` (the error-taxonomy category recorded with the finding; the rule's for a pack of a rule set before `rs-1.3.0`, whose findings carry none), the fixture `key` / `childKey`, `requests` (sequence numbers of the request rows in the pack's `collection.json`; `[]` when none applies or the pack's rule set is older than `rs-1.3.0`, EVIDENCE_PACK_SPEC.md §6.1) and `rawRef` (the raw capture). |
| `items` | When the signature names a fixture item (`rule\|container\|key\|childKey\|field` with a key): that item's canonical record (`collection.json`, `internal/model.Item`) in the baseline run (`before`) and in the first run that saw the issue (`after`), matched the way the engine matches (provider ID recorded at seed time, else the marker), with the number of matches and the recorded request whose raw capture produced it (method, endpoint, status, page, start time, duration, allow-listed response headers). `ground-truth.json` and `collection.json` are hashed as they are read and must equal the hashes in the verified manifest. Without a key, the first run's findings may name collected items by provider ID (an unexpected item: `after` only, at most 25, `itemsOmitted` counts the rest). Container-level issues name no item. |
| `changeLinks` | The links a person recorded between provider change entries and this issue (`emctl watch link`, FR-WAT-04): type (`documented`, `undocumented`, `candidate`), linker, rationale, time, whether it confirms a machine suggestion, and the change entry as in `/changes` (`null` if the change log has no such entry). `state` is `not-configured` (no `--watch-dir`), `verified`, or `unverified` (the link log or change log does not verify: no links are shown, the issue is still served). Links are statements by the named person and decide nothing. |
| `configuration` | The configuration fingerprint components the ledger recorded for the baseline and the first run that saw the issue, their SHA-256 (the manifest's `configurationFingerprint`), and the components that differ, leaving out `tsa` (the TSA identity cannot change what a run collects). `compared: false` when there is no baseline or a ledger entry predates fingerprints. |

What the data does **not** support yet, so the response leaves it out rather than guess:

- **Raw before/after JSON** is not in this response (it would make every detail request read and
  walk whole pages): it is `GET /api/v1/drift/issues/raw`, below, one item and one side at a time.
- **Ground truth "expected" record.** Not returned as a record; each finding carries the expected
  and observed values the rule compared.
- **Recommended action and Change Event export** are not part of this response: they are in the
  Change Event (`GET /api/v1/drift/issues/change-event`, below).
- When each run seeds its own test data (as `emctl demo` and the API's test store do), values
  assigned at seed time (for example `postedAt` in the simulator) differ between the before and
  after records. Only the findings are test results; a difference in the records is not one by
  itself.

## Raw provider JSON

`GET /api/v1/drift/issues/raw?stream=<stream>&signature=<signature>&side=before|after[&providerId=<id>]`
(PRD F-WEB-02, FR-WEB-02; handler `internal/api/rawitem.go`, locator `internal/rawjson`).
`stream` and `signature` as for the detail; `side` is required. Strong `ETag`; a ledger that does
not verify is `503` whatever `If-None-Match` says.

- **Which item.** The one the detail compares: with a fixture key in the signature, the collected
  item matched to it the way the engine matches (provider ID recorded at seed time, else the
  marker; the first match in collection order, `matches` counts them); without one, the collected
  item `providerId` names, which must be named by the first run's findings for this signature
  (otherwise `404`, so the route cannot be used to read arbitrary items). Such an item matches no
  fixture item and has no "before" (`no-item`). `providerId` with a keyed signature is `400`.
- **Which run.** `before`: the stream's last PASS run before the issue first appeared (`no-run`
  when there is none). `after`: the first run that saw it. For a finding of path B of a dual-path
  run (signature ending in `|B`), path B's collection.
- **Verified input only.** The run's pack is verified on this request (the same checks and trust as
  the run detail, sharing the verification slots); `collection.json` is read pinned to the
  verified manifest's hash; the capture `captures/<d[:2]>/<d>` named by the record's `rawRef` is
  read once, must be a regular file and must hash to its name. A pack that cannot be used is
  `pack-unusable` (with `run.pack` as in the detail), a capture that does not hash to its name is
  `capture-unreadable`.
- **Finding the item in the page** (`internal/rawjson.Locate`, a fixed rule): the page must be one
  valid JSON value (`capture-not-json` otherwise, also for a page nested deeper than 64 levels);
  the first object in document order (pre-order) with a member `"id"` whose value is the string
  equal to the provider ID; only if none, and the ID has the form `<container>/<ts>` (the Slack
  connector's message IDs), the first object with `"ts"` equal to the part after the last `/`.
  `location.pointer` is its RFC 6901 JSON Pointer in the page (RFC 6901 §3 escaping), `matchedBy`
  the member, `matches` how many objects satisfy the rule (more than one is shown, not hidden).
  No match is `not-located`.
- **The bytes.** `raw` is the exact, contiguous bytes of that object as they are in the capture,
  never re-encoded (numbers, key order, escapes and spacing unchanged), carried as a JSON string;
  `rawSha256` and `rawBytes` describe them. Bytes that are not valid UTF-8 are not put in a JSON
  string (that would change them; RFC 8259 §8.1): `not-utf8`. The web app shows `raw` as text in a
  `<pre>` (React escapes it) and never as markup; the JSON security headers (`nosniff`, the
  `sandbox` CSP) apply as to every API response.
- **Size limits.** A page over 16 MiB is not read (`too-large`, with the capture's size); an item
  over 1 MiB is not returned inline (`too-large`, with its location, size and hash). Both are in
  `limits`. Every capture is in the run's evidence pack (`GET /api/v1/runs/{runId}/pack`).
- **Request metadata row** (`request`, from the pinned collection's request records): the first
  recorded request whose capture is the page: `seq`, `method`, `pathTemplate` and `origin` (the
  entry of the provider's allow-list, PRD FR-REC-02, that the recorded request URI matches for the
  collect role, after removing the origin's default base path such as `/v1.0`; `null` when no
  entry matches, for example a contract fake with another base path), `status`, `page`,
  `startedAt`, `durationMillis`, `retry`, and `pageTokenParam` / `pageTokenSha256`: when the
  request's query has one of `cursor` (simulator, Slack), `pageToken` (Gmail), `$skiptoken` or
  `$deltatoken` (Microsoft Graph), the parameter's name and the SHA-256 of its URL-decoded value.
  The token itself is never returned. For Microsoft Graph the collector follows
  `@odata.nextLink` verbatim and never parses it; that Graph puts its token in `$skiptoken` is
  UNVERIFIED for this build (no live tenant), and a token in any other parameter gives no hash.
- **Permission:** `read`; not opened by an External Auditor grant (ADR-0013 §4).

## Publisher key history

`GET /api/v1/keys/history` and `GET /api/v1/keys/history.jsonl` (PRD F-EVD-10, FR-EVD-11,
ADR-0007; handler `internal/api/keyhistory.go`).

- **Which history.** The one this server verifies packs with: `emserver --key-history`, else
  `<store>/keys/history.jsonl` (`source`: `operator` or `store`). Without either, `state` is
  `not-configured` and the file route is `404`: each pack is then checked against the copy it
  ships, which shows integrity, not authorship.
- **Checked on every request** with `evidence.EvaluateKeyHistoryLog`, which runs the verifier's own
  checks (`EvaluateKeyHistory`, behind `emverify` V17 and P02) and also returns the event list:
  hash chain (`seq`, `prevHash`), canonical payloads, each event's Ed25519 signature by a key
  added earlier, each RFC 3161 time-stamp against the TSA root, time order, and the root key
  against the publisher key this server uses (`--key`, else the store's `keys/root-key.pub.pem`).
  `verified`: all of that. `trust` and `detail` say where the root key and TSA root came from:
  only operator-supplied trust (`--key`, `--tsa-root`) is independent of the store; trust read
  from the store's `keys/` is in the same trust domain as the history (someone who can write the
  store can replace both), and the detail and the web page say so. `integrity-only`: the history
  checks but there is no root key (the root is taken as the history states it) or no TSA root
  (certificate chains not checked); `detail` says which. `unverified`: it does not verify; no key
  or event is shown, and `detail` gives the verifier's reason (store paths removed).
- **Content.** `keys` in the order they were added: key ID, base64 public key, root flag, added at
  (TSA time) and by, retired at, compromised since, and `status` (`active`, `retired`, `revoked`)
  **as of the history's last event**: no server clock, so the same file always reads the same.
  `log`: every event in chain order with type, key, signer, TSA time, reason, compromised since,
  the SHA-256 of its signed payload (the next event's `prevHash`; the last one is `head`) and
  `counted: false` for an event whose signer was not valid at its time. The file's SHA-256 and
  size. Strong `ETag`.
- **The raw file** (`history.jsonl`): the exact bytes, served only when they verify at least for
  integrity (otherwise `503 trust-unavailable`, as for any invalid store trust file),
  `application/octet-stream` attachment with `ETag` and `Repr-Digest`. Offline: `emverify --key
  root.pub.pem --tsa-root tsa-root.pem --key-history history.jsonl <pack>` (check V17), with the
  root key and TSA root obtained independently.
- **Permission:** `read`; not opened by an External Auditor grant (ADR-0013 §4).

## Change Event export

`GET /api/v1/drift/issues/change-event?stream=<stream>&signature=<signature>&format=json|html`
(PRD F-DRF-07, FR-DRF-08, UJ-2 step 8; code `internal/changeevent`, handler
`internal/api/changeevent.go`). `stream` and `signature` as for the detail; `format` is `json`
(default) or `html`; anything else is `400`.

- **Content.** The format `change-event/v1`, JSON Schema
  `internal/changeevent/change-event-v1.schema.json` (also `components/schemas/ChangeEvent` in
  `openapi.yaml`; a test keeps them equal). What changed (rule ID, name and "fires when" text),
  affected stream, evidence type, recipe and assertion, severity, class and error category, status
  with open since and age, the full state history with ledger entry numbers and run IDs, "did our
  configuration change?", the verified run packs, linked provider change entries with linker and
  rationale verbatim, one fixed non-prescriptive recommended action per rule ID, and the
  customer-decision fields (always `null`, marked `suppliedBy: "customer"`). User guide:
  `docs/user-guide/CHANGE_EVENTS.md`.
- **Verified input only.** The ledger, as for every route. The pack of every run that recorded a
  transition of the issue is verified on this request and matched to the ledger's manifest hash;
  if one is missing, mismatched or does not verify, the answer is `409 pack-not-verified` and no
  Change Event is produced (the detail shows each pack's state instead). With `--watch-dir`, the
  change log and link log must verify (`503 watch-log-unverified`).
- **Deterministic.** No server clock: the age is measured against the newest observation time in the
  ledger. The body is the same bytes `emctl changeevent --store` writes for the same store, watch
  directory and trust material (tested). Strong `ETag` (SHA-256 of the body), `304` on a match,
  computed after verification.
- **Headers.** `Content-Disposition: attachment; filename="change-event-<id>.json"` (or `.html`);
  the HTML has no scripts and gets the report CSP (inline styles only).
- **Permission:** `read` (ADR-0013 §7a).

## Downloads

PRD UJ-3 step 4 ("download the signed run bundle") and FR-WEB-03 ("download → `emverify`
passes"). Three routes return files as `Content-Disposition: attachment; filename="…"` with a
strong `ETag` and an RFC 9530 `Repr-Digest`:

| Route | Body | File name |
|---|---|---|
| `GET /api/v1/runs/{runId}/pack` | `application/zip`: the run's evidence pack | `<runId>.zip` |
| `GET /api/v1/runs/{runId}/report.pdf` | `application/pdf`: `report.RenderPDF` of the data behind `/runs/{runId}/report` | `<runId>-report.pdf` |
| `GET /api/v1/weekly/report.pdf?week=` | `application/pdf`: `report.RenderWeeklyPDF` of the data behind `/weekly` | `weekly-<week>.pdf` |

**The evidence pack (ZIP).** We never hand out unverified material as evidence, so the archive is
served only after the same gate as the run detail and the report: the pack is present, the
SHA-256 of its `manifest.json` equals the hash the ledger recorded, and `evidence.Verify` passes
with the same trust inputs (operator, else store, else pack; see below). Otherwise `409
pack-not-verified` and no bytes; `GET /api/v1/runs/{runId}` lists the failing checks.

- **What is read.** The run directory (`<store>/runs/<runId>`, the run ID matched against its
  pattern first) must be a plain directory, not a symbolic link. It is opened as an `os.Root`, so
  nothing outside it can be opened, and walked without following links. Only regular files at the
  paths of the pack layout (EVIDENCE_PACK_SPEC.md §2, the same rules as check V13) are accepted; a
  symbolic link, any other file type or any other path is a refusal (`409`), not something left
  out silently, because the archive must hold exactly the pack.
- **What is verified is what is served.** Each file is read once into memory. Those bytes are
  written to a private temporary directory (mode 0700, removed afterwards) and the verifier runs on
  that copy, and the archive is built from the same bytes. A pack changed in the store between two
  reads therefore cannot slip unverified bytes into the archive.
- **Limits.** At most 256 MiB in total (`Options.MaxPackBytes`, the same figure as the per-file
  limit for pack files read by the issue detail) and 65,535 files (no ZIP64); over that, `409
  pack-too-large`. The pack is held in memory and on temporary disk while the archive is built;
  downloads share the verification semaphore (at most 4 at once).
- **Deterministic archive.** Entries are the pack's files under the directory `<runId>/`, sorted
  by path; no directory entries; stored without compression (like ADR-0011's uncompressed PDF
  streams, so the bytes do not depend on a compressor's output across Go versions); modification
  time 1980-01-01 00:00:00 written into the MS-DOS date fields (the same fixed time as the DOCX
  templates, without the extended-timestamp extra field Go adds when `Modified` is set); no extra
  fields, comments or data descriptors; "version 2.0", MS-DOS host. The same pack gives
  byte-identical archives (tested across requests and servers).
- **Verifying it.** `emverify` verifies the downloaded ZIP as it is: `emverify --key
  root.pub.pem --tsa-root tsa-root.pem <runId>.zip`, with trust obtained independently. The
  archive is written by `packzip.Write` and read back by `emverify` through `packzip.Read`, which
  share the layout rules (`evidence.PackPathAllowed`), so the server cannot write an archive the
  verifier refuses. `cmd/emverify/zip_test.go` downloads every run's pack through the handler and
  runs `emverify` on the ZIP (PRD FR-WEB-03, UJ-7 step 3). Unzipping and verifying the directory
  still works (VERIFYING_EVIDENCE.md, "Verifying a ZIP archive").

**The PDFs** are rendered by the deterministic writer of ADR-0011 from exactly the data the HTML
endpoints use: the run report behind the same gate (`409` for a missing, mismatched or failing
pack), the weekly report from the verified ledger and change log (`503` if either does not
verify). The run report carries its generation time ("Date of report", `/CreationDate`, from the
server clock), so its bytes and tag change with that time; the weekly PDF has no date and is
byte-identical for the same week and inputs.

**Headers.** `ETag` is the SHA-256 of the exact body, as for the lists; a matching `If-None-Match`
gives `304` with no body, and only after the body was built from material that verified on this
request. `Repr-Digest` follows RFC 9530 §3 (Digest Fields, <https://www.rfc-editor.org/rfc/rfc9530>,
read 2026-12-16): a Structured Fields Dictionary whose key is the algorithm (`sha-256`, registered
as "Active" in §7.2) and whose value is a Byte Sequence (RFC 8941 §3.3.5, base64 between colons):
`Repr-Digest: sha-256=:<base64 of the SHA-256>:`. The body is sent without content coding, so the
representation data is the body. The JSON security headers (including the `sandbox` CSP) apply
unchanged; the files are downloads, not pages.

**Web app.** The run page shows "Download evidence pack (ZIP)" and "Download report (PDF)" next
to the HTML report link when the run detail says the pack verifies, and the Weekly page a
"Download PDF" link. They are plain same-origin `<a href download>` links: the browser sends the
`__Host-em_session` cookie (SameSite=Lax, same origin), and the SPA's CSP restricts fetches and
embedding, not downloads. An API token client sends `Authorization: Bearer` as usual. The server
checks the pack again on every download, so a pack that changed after the page was loaded is
refused with a problem document instead of the file.

**Period packs** are built on the server only by a pack generation job (ADR-0024, "Pack
generation jobs" above), which serves the generated ZIP from `/api/v1/packs/jobs/{jobId}/download`
with the same headers; a pack built by `emctl bundle` elsewhere is not served. `emverify` also
verifies a period pack zipped by hand (`zip -r`, VERIFYING_EVIDENCE.md).

## Period pack preview

`GET /api/v1/packs/preview?from=&to=[&streams=]` (ADR-0012, PRD UJ-4 steps 1–3, FR-WEB-04) shows
what `emctl bundle --from --to [--streams]` would put into a period Validation Evidence Pack. The
server holds no signing key, so it builds, signs and stores nothing; the pack is built on a machine
that holds the key, with the command the preview returns.

**Parameters.**
- `from`, `to`: required RFC 3339 date-times in whole seconds (a fraction is `400`, because the
  pack index records its period in whole seconds). Both ends are inclusive, as in `emctl bundle`.
  `to` must be after `from`. The response gives them in UTC. The web app sends whole UTC days:
  `<first day>T00:00:00Z` to `<day after the last>T00:00:00Z`.
- `streams`: optional, comma-separated full stream names (`provider/evidenceType/fixture/recipe`,
  at most 8192 characters), exactly `--streams`. Without it: every stream the ledger records up to
  `to`, including streams with no run in the period. An empty or repeated name, or a stream the
  ledger does not record up to `to`, is `400`.
- **Nothing else.** Any other parameter (`exclude`, `runs`, `skip`, `verdict`, …) is `400`, with a
  detail saying that no run can be excluded and that only the period and the streams narrow a pack
  (FR-EVD-07).

**Response** (`PackPreview` in `openapi.yaml`):

| Field | Content |
|---|---|
| `ledger` | The verified ledger the preview was computed from (as on every ledger-backed response). |
| `period` | `{from, to, endInclusive: true}`, UTC. |
| `selection` | `streamsRequested` (whether `streams` was given), `streams` (covered, sorted), `leftOut` (streams the ledger records up to `to` that the selection leaves out; the pack still ships the whole ledger, so a reader can see them). |
| `completeness` | `runsCanBeExcluded: false` (fixed by the schema), the completeness and narrowing statements, and the counts: runs, PASS, WARN, FAIL, INCONCLUSIVE, flaky, gap slots. |
| `runs` | Every run in the period on the covered streams, in ledger order: run ID, ledger `seq`, stream, time, verdict, manifest SHA-256, `flaky`, the pack's state on disk, configuration fingerprint, plan (fixture, recipe, rule set, engine and collector versions, plan payload hash). |
| `summary` | Per covered stream: run and verdict counts, flaky runs, first and last run, gap slots. Same numbers as the signed index's summary. |
| `gaps`, `driftEvents`, `openIssuesAtPeriodEnd` | The same shapes as `/gaps`, `/drift/events` and `/drift/issues`, restricted as `emctl bundle` restricts them. |
| `planVersions`, `configurations` | Distinct plan versions and configuration fingerprints, in first-run order, each with its streams or components and run IDs. |
| `limitationsRegistry` | `{version, hash}` of this server's known-limitations registry. |
| `blockers` | Why `emctl bundle` would refuse the selection (no runs, empty ledger, a run pack missing from the store) or why the pack it builds would fail `emverify` (a `manifest.json` that does not match the ledger: P08). Empty when the pack can be built. |
| `commands` | `bundle` and `verify` command lines, the variables they use (`EM_STORE`, `EM_PACK_DIR`, `EM_PUBLISHER_KEY`, `EM_TSA_ROOT`, each explained; the server never returns its own paths) and a note that runs recorded in the period after the preview will be in the pack too. |
| `wording` | The pack index's fixed wording: what a period pack is and is not (`bundle.Wording`). |

**Same selection as the pack.** The runs, summary, gaps, events and open issues come from
`bundle.Select`, the code that `emctl bundle` uses to write the signed index and that `emverify`
uses for P05/P06. Tests: `TestSelectMatchesBuild` (`internal/bundle`), `TestPackPreviewMatchesBundle`
(`internal/api`: the preview equals the built index), `TestPackPreviewCommandBuildsThePreviewedPack`
(`cmd/emctl`: runs the shown command as shown and checks the pack lists exactly the previewed runs
and verifies).

**Flaky.** A run is marked `flaky` when its stream had a drift issue in status `flaky` right after
the run, from the ledger's recorded transitions. A display mark: the pack itself has no per-run
flag, and its ledger carries the same transitions.

**Plan versions** come from each run's `manifest.json` only when its SHA-256 equals the hash in the
verified ledger. Packs are not verified on this request (that is per run on `/runs/{runId}` and in
the built pack by `emverify` P08).

**Not in the preview:** the clause map and the customer requirement profile (`emctl report
--period` renders the clause map from the built pack).

Strong `ETag`, `304`, `503 ledger-unverified`, no clock in the response: as for the lists.

## Pack generation jobs

ADR-0024 (ADR-0012 slice 2). The server builds, signs, time-stamps and verifies a period pack, or
zips one run's evidence pack, in a background job. Every route needs `pack:generate` (Owner,
Admin, Quality Reviewer; tokens created with `--scope pack:generate`).

```
emserver --store S --api-tokens T --pack-key S/keys/signing-key.pem     # development
emserver --store S --api-tokens T --kms-key alias/evidencemesh-pack     # production (ADR-0020)
curl -si -X POST -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: "3f6c…"' -H "If-Match: $PREVIEW_ETAG" \
  -d '{"kind":"period-pack","from":"2026-12-01T00:00:00Z","to":"2026-12-08T00:00:00Z"}' \
  http://127.0.0.1:8080/api/v1/packs/jobs                    # 202, Location: /api/v1/packs/jobs/job_…
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8080/api/v1/packs/jobs/job_…
curl -sOJ -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8080/api/v1/packs/jobs/job_…/download
emverify --key "$EM_PUBLISHER_KEY" --tsa-root "$EM_TSA_ROOT" bundle_….zip
```

- **Signing key:** `--pack-key FILE` or `--kms-key KEY`, mutually exclusive, never from a
  request. Without one, a period-pack create is `503 signing-unavailable` (the preview and
  run-pack exports still work). The key must be valid now in the store's key history.
  `--pack-tsa-url URL` names the RFC 3161 TSA (default: the store's development TSA).
- **Request:** `application/json` (`415` otherwise), no unknown field (there is still no way to
  exclude a run), the same period and stream rules as the preview. Checked against the verified
  ledger before `202`: unknown stream `400`, nothing to pack `409`, unknown run `404`.
- **`Idempotency-Key`**, **CSRF** and the body limit are the write API's ("Write endpoints"
  above): the same key and request from the same caller returns the same job, with its current
  state (the same period and streams however spelled; kept in the job record for the job's
  retention); a different request is `422 idempotency-key-reused`; a malformed key `400`.
  Sessions send the CSRF token and come from this server's origin on `POST` and `DELETE`
  (`403 csrf-refused`); Bearer tokens need neither.
- **`If-Match`** with the preview's `ETag` (period packs; optional, the web app always sends
  it): `412 precondition-failed` when the ledger moved since the preview. The same comparison as
  the alert routes' `If-Match` (strong; `*` matches).
- **Limits:** `--pack-workers` (2), `--pack-max-jobs` per organisation (4; `429 too-many-jobs`
  beyond it, also beyond 200 kept jobs), `--pack-max-bytes` (512 MiB; the job fails
  `pack-too-large`), `--pack-retention` (7 days; then `404`).
- **States:** `queued` → `running` (steps `checking`, `building`/`reading`, `archiving`,
  `verifying`) → `succeeded` | `failed` | `cancelled`. A period pack is verified as `emverify`
  reads it before it is offered; one that fails is never published (`pack-not-verified`). A job
  left running by a stopped server is `failed` with `job-interrupted`; jobs never resume.
- **Several processes over one store:** one owns `<store>/jobs/` (lock file) and runs jobs; others
  show jobs and serve results and answer `503 jobs-unavailable` to create and cancel.
- **Audit:** `packs.job-create`, `packs.job-read`, `packs.job-cancel`, `packs.job-download`;
  create and cancel are recorded before they run and refused (`503 audit-unavailable`) if they
  cannot be.
- **Result:** `{filename, bytes, sha256, download, bundleId|runId, runs, signingKeyId, verify}`,
  `verify` holding the exact `emverify` command. Downloads serve the stored bytes (SHA-256
  re-checked), with `ETag` and `Repr-Digest`.

## Verified data only

- **Ledger.** Each request reads `ledger.jsonl` in full and hashes it. If the SHA-256 equals the
  cached one, the cached verified snapshot (with all derived views) is reused. Otherwise the same
  bytes are verified completely (`drift.ReadJSONL`: hash chain, sequence, policy, replay) and
  cached. Keying on content rather than mtime and size means an in-place edit that keeps both is
  still caught. Parsing the bytes that were hashed means the file cannot change between check and
  use. A failing ledger is never cached. The snapshot is immutable; a mutex guards only the cache
  pointer, so concurrent requests are safe (tested with `-race`).
- **Run packs.** Verified on every detail, report or download request. No cache, because a pack can be
  tampered with at any time. At most 4 verifications run at once (`Options.MaxConcurrentVerify`).
- **Trust inputs**, in order: material the operator passes to `emserver` (`--key`, `--tsa-root`,
  `--key-history`, read once at start), else the store's `keys/` directory (re-read per request
  so key rotations are seen), else the copies shipped in the pack, with the verifier's V01/V04
  warnings. Each run detail says which source was used (`trust`: `operator`, `store` or `pack`).
  **Only `operator` is independent of the store.** Someone who can write the store can also
  replace `keys/root-key.pub.pem`. For independent verification, pin the root key and TSA root
  with flags.
- The pack's `manifest.json` hash is compared with the hash the ledger recorded
  (`pack.matchesLedger`). A report is refused when they differ, so a valid pack swapped in under
  another run's ID is not reported as that run.

## Security posture

- **Authentication (ADR-0010)**, optional, either or both:
  - **OIDC sign-in for people**, backend-for-frontend: the server runs the code flow and keeps
    the session; the browser holds only the opaque `__Host-em_session` cookie (Secure,
    HttpOnly, SameSite=Lax, Path=/). Idle timeout 1 h, absolute 12 h. **Sessions are in memory:
    a restart signs everyone out**, and only one `emserver` process may serve a deployment.
    The ID token is validated per OpenID Connect Core §3.1.3.7 with RS256/ES256 only
    (`internal/oidc`, standard library only).
  - **API tokens for automation**: `Authorization: Bearer emt_…`; the server holds SHA-256 hashes
    only; `emctl tokens new|list|revoke`; tokens expire after 90 days by default
    (`--expires 30d|12h|never`); revocation and expiry take effect on the next request.
  - **Sign-in is an explicit allow-list** (email, domain or subject). There is no "any
    signed-in user" rule.
  - **Authorisation (ADR-0013):** every route declares a permission, checked in one place;
    tokens have scopes, people have roles from `--roles`, deny by default (see "Authorisation"
    above). External Auditor grants open four routes of the named runs only, until they expire.
  - **Public without authentication:** `/api/v1/health`, `/api/v1/openapi.yaml`, `/auth/*`.
    Everything else, including the drift feed (it names the customer's streams), needs a session
    or a token.
  - **Fail closed:** a non-loopback `--addr` with no authentication is refused unless
    `--no-auth-behind-proxy` acknowledges an authenticating proxy. Loopback without
    authentication is allowed, for local use, tests and the demo.
  - **Tamper-evident audit log (ADR-0021):** every request, refused ones included, sign-in and
    sign-out, as signed, offline-verifiable entries per organisation (see "Audit log" above).
  - **Server log** (slog, info/warn, not tamper-evident): sign-in succeeded/refused/failed, signed out, session
    expired, API token used (name only) or rejected. Tokens, cookies, codes, state, nonce, the
    client secret and ID tokens are never logged.
- **DNS-rebinding protection.** For a loopback address, only `localhost`, `127.0.0.1` and
  `[::1]` with the bound port are accepted as Host. Other Hosts get 403. Checked before
  authentication.
- **Writes (ADR-0023).** Only the pack job routes (`POST`/`DELETE /api/v1/packs/jobs…`,
  ADR-0024) and the administration routes above change state, all under one rule: CSRF token and
  own `Origin` for sessions, permission per route, fail-closed audit entries (with before/after
  hashes for the administration writes), idempotency keys, `If-Match` on route edits and on
  period-pack creates. Other methods get 405 (401 first when authentication is configured and the
  request has none). No CORS headers are sent. `POST /auth/logout` checks `Origin`.
- **Headers on every response:** `Content-Security-Policy` (JSON: `default-src 'none';
  frame-ancestors 'none'; base-uri 'none'; form-action 'none'; sandbox`), `X-Content-Type-Options:
  nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Cache-Control: no-store`,
  `Cross-Origin-Resource-Policy` and `Cross-Origin-Opener-Policy: same-origin`; and
  `X-Request-Id` (a fresh random ID; see "Request IDs").
- **The report** is served with `default-src 'none'; style-src 'unsafe-inline'; … sandbox`. The
  template uses an inline `<style>` block and `style` attributes and has no scripts, images or
  forms. Scripts are blocked by `default-src 'none'` and by the sandbox. The sign-in pages
  (`Not allowed`, `Sign-in failed`) use the same policy and reflect nothing from the request.
- **Paths.** A run ID is matched against `^run_[0-9a-f]{32}$` (the format `evidence.NewID("run_")`
  writes) before it is joined into a file path. Non-canonical paths are refused rather than
  redirected. Encoded traversal (`..%2f..%2fetc`) gets 404 or 400 and is tested. Nothing under
  `keys/` (which holds the signing key) is reachable by any route.
- **No path leaks.** Verifier details have the store's absolute path stripped. I/O errors are
  logged, not returned.
- **Timeouts:** ReadHeaderTimeout 5 s, ReadTimeout 15 s, WriteTimeout 2 min (large packs),
  IdleTimeout 2 min, MaxHeaderBytes 32 KiB. A panic in a handler becomes a 500 problem. Calls to
  the identity provider: 10 s each, 1 MiB bodies, redirects only to the same host.
- **Determinism.** Response structs fix the field order and every list is sorted, so the same
  store gives byte-identical responses (problem documents differ only in their random
  `requestId`; data responses carry the ID in the header only, so their bodies and `ETag`s do
  not change). The report's "generated at" time is the only clock input
  (`Options.Now`). Authentication never changes what an authenticated caller sees.

## Tests

- **Writes** (`write_test.go`, ADR-0023): permission denied per PRD role and token scope, CSRF
  refused (no token, wrong token, another session's token, foreign or missing Origin, cross-site
  fetch), idempotent replay / 422 / grant token not replayed, If-Match 428 / 412 / `*`, 409
  conflict and `409 immutable`, a signed test alert verified by a receiver, audit entries with
  before/after hashes, no secret in any response, log line or audit entry, writes isolated per
  organisation. The contract test sends every write with a body and validates each status.

- **Request IDs** (`requestid_test.go`, `contract_test.go`): `X-Request-Id` on a 200, a 304, a
  400, a 404, a 405, the Host check's 403 and the web app's files, 32 hex digits and never
  repeated (also across 200 concurrent requests); every problem's `requestId` equals the header
  (checked by every test that reads a problem); one `request` log line per request, in order,
  with the ID, method, status and the path without its query; a client-supplied `X-Request-Id`,
  a bearer token, a session cookie and a query string never reach the log. The contract test
  checks that every sampled response declares the header in `openapi.yaml` and matches its
  pattern.
- **Contract** (`contract_test.go`): loads `openapi.yaml` with `gopkg.in/yaml.v3`. It checks that
  every path and method in the spec is routed and every route is in the spec. It then sends
  samples to every operation (200s plus 400/404/409/503 against real stores, some tampered) and
  validates each status, media type and JSON body against the declared schema. The validator
  enforces `additionalProperties: false`, so missing **and** undeclared fields fail. It also
  checks that every example validates and every required field is declared. It refuses any schema
  keyword it does not implement, and a negative test shows it rejects bad documents.
- **Authentication** (`auth_test.go`, `internal/oidc`, `internal/apitoken`, `cmd/emserver`):
  a fake identity provider (`internal/oidc/oidctest`: RSA and EC keys, discovery, JWKS, a token
  endpoint that checks the code, the PKCE verifier and the client secret). Covered: the full
  sign-in with a cookie jar against a TLS server ending in `GET /api/v1/me`; wrong, reused and
  expired state; a callback from another browser; `iss` mix-up; nonce, `iss`, `aud`, `exp`;
  `alg: none`, HS256 keyed with the RSA public key, unknown `kid` (and the once-a-minute JWKS
  refetch), weak RSA keys, alg/key mismatches; `email_verified` false or a string; allow-list
  misses, look-alike characters, subdomains; open redirects in `next`; logout without or with a
  foreign `Origin`; idle and absolute expiry; valid, unknown, malformed and revoked tokens; a
  corrupted token file; public endpoints staying public; no secrets in the log; the
  non-loopback refusal and `--no-auth-behind-proxy`. The contract test sends a `401` sample to
  every protected operation and checks that `security` in `openapi.yaml` matches the server.
  It also checks that a 200 carries an `ETag` exactly when the operation declares one (and that it
  is the SHA-256 of the body), sends `304` samples with a matching `If-None-Match` (no body, same
  tag), a `503` that a matching `If-None-Match: *` does not hide, and pagination samples (`limit`,
  `cursor`, `nextCursor`, `400` for a bad or foreign cursor, `409 ledger-changed`).
- **Authorisation** (`authorize_test.go`, `internal/authz`, `internal/apitoken`, `cmd/emctl`,
  `cmd/emserver`):
  - the code's role table equals the PRD §9.11 matrix, read from the PRD file;
  - every role, and a person the roles file does not name, against representative routes and
    `/me`;
  - email entries only with `email_verified`; a subject entry wins over an email entry;
  - reserved permissions follow the matrix, and none is granted without authentication;
  - token scopes: an old token line without `scopes` still reads, a token without `read` gets
    403 with `insufficient_scope`;
  - roles file reload (role change, removal, broken file fails closed, recovery);
  - strict parsing (unknown fields, unknown or misspelled roles, duplicates);
  - start-up refusal of an invalid roles file and of `--roles` without OIDC;
  - `emctl tokens new --scope` validation;
  - every route declares a valid permission, and the route → permission table is pinned.

  The contract test checks that `403` is declared on exactly the operations that need a
  permission, and sends each of them a token without the scope, an External Auditor and an
  unlisted person.
- **External Auditor grants** (`grants_test.go`, `internal/grant`, `cmd/emctl/grantscmd_test.go`,
  `cmd/emserver/main_test.go`, `web/e2e/auditor.spec.ts`):
  - a grant token reads its runs' detail, report, PDF and pack (GET and HEAD); a granted run the
    ledger does not record is 404;
  - another run, an unrecorded run and a malformed run ID are 403 with
    `insufficient_scope`; every other route of the route table is 403;
  - a tampered, unknown or truncated token is 401, as are an expired grant (checked against an
    injected clock, one second before and at expiry) and a revoked one;
  - a broken grants file refuses every grant and recovers when fixed;
  - a signed-in External Auditor reads only their active grants' runs, by subject or verified
    email, and gets 403 after expiry with the session still valid;
  - a grant adds nothing to a Viewer and gives nothing to a person the roles file does not name;
  - `/me` lists exactly the caller's grants; token values never reach the log;
  - the four grant routes are pinned;
  - strict file parsing; `emctl grants` validation (holder, runs, lifetime, `--store`).

  The contract test adds `200` and `403` samples for a grant token, a signed-in auditor with and
  without a grant, and the grant variant of `/me`.
- **Organisations** (`orgs_test.go`, `internal/orgs`, `cmd/emctl/orgscmd_test.go`,
  `cmd/emserver/main_test.go`, `web/e2e/orgs.spec.ts`), FR-ADM-04's acceptance:
  - two organisations with their own stores (different runs), tokens, roles and grants files.
    For **every route of the route table** (each `{runId}` filled with runs of both
    organisations and an unknown one, each route's queries with identifiers of both, and an
    `org` parameter naming the other) and every credential kind of each organisation (API
    token, grant token, Owner session, External Auditor session), the two-organisation server
    gives the same status, headers and body as a single-store server over that organisation's
    store alone (for `/me`, apart from the organisation fields). The other organisation's run
    IDs and ledger hash never appear in an answer unless the request named them. Requests also
    carry an `X-EvidenceMesh-Org`, `X-Organisation` or `Forwarded` header naming the other
    organisation, which nothing reads. A check fails the test if an organisation never sees
    its own data;
  - B's run with A's token or session is `404`, with A's grant token `403`; a grant of A that
    names B's run gets `404`;
  - a Go fuzz test (`FuzzOrgIsolation`) sends any route with arbitrary run, query and one
    arbitrary header with either organisation's credentials and checks the same equality;
  - tokens: each resolves to its own organisation, log lines carry `org=<id>`; a token or grant
    token hash copied into the other organisation's file while running is `401` and logged; a
    broken token file refuses only its own organisation's tokens; no token reaches the log;
  - sessions through the fake identity provider: bound to the first organisation that names
    the person, or to the one `org=` asks for; an unknown or foreign `org`, or a person named
    nowhere, gets the same "Not allowed" page; a malformed `org` is `400`, and a single-store
    server refuses `org`; a person removed from the roles file gets `403` with the session
    still valid; `/me` lists the memberships;
  - every non-public route answers `401` without a credential;
  - an organisation's handlers refuse (`500`) an identity of another organisation on every
    route;
  - start-up refusals: shared stores, token, roles, grants or watcher paths, a store inside
    another, the same token or grant in two organisations, duplicate IDs and names, no
    authentication, OIDC without any roles file, an organisation nobody could reach; in
    `internal/orgs` also hard links, symbolic links and about 30 malformed files;
  - the single-store server is unchanged: every earlier test runs against it.
- **Pagination and ETag** (`paging_test.go`): on a synthetic ledger (three streams, several events
  per entry, issues that appear, resolve and flip, gaps), every page walk with limits 1, 2, 3, 7 and
  500 and every filter returns exactly the unpaginated list in order, with full pages and no empty
  last page; default and maximum limits; 23 malformed, foreign and tampered cursors; a ledger that
  grew (events and gaps continue, issues 409), was rebuilt with other hashes (409), was truncated
  (409) or stopped verifying (503); `304` for GET and HEAD with exact, `W/`, listed and `*` tags;
  tags that change after a new ledger entry or a new change log entry, and a `503` that an old tag
  does not hide.
- **Handlers** (`handlers_test.go`): happy paths on a store built by `bundletest` (real campaigns
  against the simulated provider, the same path as `emctl demo --store`); filters; pagination
  stability when a newer run is added between pages; 400s; path traversal; 404/405; a tampered
  ledger (including an edit that keeps size and mtime) → 503; recovery after restore; a missing
  ledger; a tampered pack → 200 with V12 failing and report 409; a missing or swapped pack; trust
  sources (operator, store, pack, wrong key, corrupt files); Host allow-list; gaps; concurrency
  and determinism.
- **Fixture registry** (`fixtures_test.go`): no registry file gives an empty list; registered
  sets are listed sorted with the hashes of the sets; a store whose ledger does not verify still
  lists its registry; a corrupt registry is `503 fixture-registry-unverified` without the path or
  an entry in the detail; a registry that cannot be read is `500`; unknown parameters are `400`.
  `paging_test.go` checks that the tag does not change with a ledger entry and changes with a
  registration. The contract test adds `200`, `304`, `400`, `403` and `503` samples.
- **Downloads** (`download_test.go`): every run's ZIP holds exactly the pack's files, sorted,
  stored, at 1980-01-01, with no extra field in the central directory or the local headers; it is
  byte-identical across requests and servers; unzipped, it verifies with `evidence.Verify` and
  independently supplied trust; `ETag`, `Repr-Digest`, `Content-Disposition`, `304`, HEAD.
  Refusals (`409`, no download headers, an old tag does not give `304`): a pack that does not
  verify, a wrong operator key, a missing or swapped pack, an extra file, a symbolic link to a
  file outside the pack, a symlinked `captures/` directory, a symlinked run directory, a pack over
  the limit (`pack-too-large`). The PDFs equal `report.RenderPDF` / `RenderWeeklyPDF` of the
  same data byte for byte, and the run PDF has the report's gate.
- **Change Event** (`changeevent_test.go`, `internal/changeevent`, `cmd/emctl/changeeventcmd_test.go`):
  the API serves the same bytes as `changeevent.FromStore` (JSON and HTML), with `ETag`,
  `Content-Disposition` and the report CSP; a tampered link log is `503`, a tampered pack of a run
  that recorded a transition `409`; the `ChangeEvent*` components of `openapi.yaml` equal the JSON
  Schema file. The contract test adds `200`, `304`, `400`, `403`, `404`, `409` and `503` samples.
- **Pack generation jobs** (`packjobs_test.go`, `cmd/emserver/pack_test.go`,
  `cmd/emverify/generate_test.go`, `web/e2e/generate.spec.ts`; ADR-0024 "Tests"): lifecycle and
  progress, the generated period pack and run-pack ZIP verify with `emverify`, request errors,
  signing unavailable (no key, key outside the history, no TSA), permissions, CSRF token and `Origin`,
  fail-closed audit, idempotent replay and `422`, `If-Match` `412`, cancel, limits and size cap,
  retention, restart recovery, a second process over the same store, determinism apart from the
  RFC 3161 token, organisation isolation; `--pack-key` and `--kms-key` (against `kmsfake`).
- **Pack preview** (`packs_test.go`, `cmd/emctl/packpreview_test.go`): the preview equals
  `bundle.Build`'s signed index for all streams, named streams and narrow periods; contents
  (counts, left-out streams, plan versions, configurations, commands, shell quoting); every
  exclusion-style parameter and every malformed period or stream list is `400`; a flaky run is
  marked; blockers for a missing pack, a swapped manifest, no runs and an empty ledger; the
  wording passes the report wording lint; the shown command, run as shown, builds a pack that
  lists exactly the previewed runs and verifies.

## Planned (not built)

1. **Beyond roles and scopes** (authentication, ADR-0010, and authorisation, ADR-0013, are
   built):
   - grants of server-side period packs (grants, granting from the app and an audit entry for
     every External Auditor view are built, ADR-0013 §4, ADR-0021, ADR-0023);
   - identity-provider group claims (ADR-0013 §5, `UNVERIFIED`);
   - managing roles and tokens from the web app (UJ-6; a read-only roles view is built);
   - sessions in Postgres, so a restart does not sign everyone out and several instances can
     run;
   - retention and erasure rules for the audit log, and RFC 3161 time stamps on its tree heads
     (the log itself is built, ADR-0021);
   - per-tenant authorisation once the store is multi-tenant (ADR-0002; several organisations
     on one server, each with its own store, are built: ADR-0018);
   - per-organisation OIDC issuers and allow-lists, and organisation administration over HTTP
     (ADR-0018).
2. **More write endpoints**: trigger a run, acknowledge an issue, link a provider change to a
   drift event (FR-WAT-04), manage API tokens. They reuse ADR-0023's CSRF, idempotency and audit
   machinery. (Pack generation jobs, ADR-0024; alert routes, auditor grants, fixture
   registration and the roles view, ADR-0023: built.)
3. The period report over the API (`report.BuildPeriod`; the preview and generated period-pack
   ZIPs are built: `GET /api/v1/packs/preview`, ADR-0024 jobs). (Published ledger heads: built, `GET /api/v1/heads`;
   the key history: built, `GET /api/v1/keys/history`.)
4. Rate limiting; streaming of large ledgers; caching of per-pack verification keyed on pack
   content. (Pagination of drift events, issues and gaps, and `ETag` / `If-None-Match`: built,
   see above.)
