# ADR-0023 — Write API: CSRF, bearer tokens, idempotency keys, If-Match and audited changes

- **Status:** Accepted. Decided under the founder's delegation (ADR-0000).
- **Date:** 2026-12-18
- **Milestone:** M7 (admin).
- **Requirements:**
  - PRD FR-API-03: "Mutating endpoints MUST accept idempotency keys".
  - FR-API-04: API keys are scoped, expiring, revocable and shown once; "audit entry exists".
  - F-WEB-05 / FR-WEB-05: alert subscriptions with test-send.
  - F-WEB-06 / FR-WEB-06: Admin; "each action appears in the audit log".
  - F-ADM-08 / FR-ADM-05: External Auditor grants.
  - FR-FIX-04: a used fixture version is immutable, `409 immutable`.
  - FR-WAT-04: the linker is shown in the audit log.
- **Related:**
  - ADR-0010 (authentication: OIDC sessions, API tokens);
  - ADR-0013 (authorisation; this ADR adds routes to its §1 and §7 tables);
  - ADR-0018 (organisation isolation);
  - ADR-0021 (audit log; **provisional**, see below);
  - `docs/architecture/API.md`; `internal/api/openapi.yaml`.

## Context

The API was read-only until now. `docs/architecture/API.md` ("Planned") held write endpoints back
until three things existed: CSRF protection for browser sessions, idempotency keys (FR-API-03) and
the tamper-evident audit log (FR-ADM-03). The audit log now exists (ADR-0021).

**ADR-0021 is provisional.** It waits for the founder's patent-attorney review of US8510566B1 and
Guardtime's KSI family before public launch (`docs/legal/OPEN_QUESTIONS.md` item 31). This ADR
uses that audit log as it is:
- it does not change the mechanism: the RFC 6962 Merkle tree, the on-demand signed heads and the
  fail-closed `started` entry are unchanged;
- it only adds one optional field to an entry (§6).

If ADR-0021 is reversed (its "How to reverse"), the writes here keep working with whatever log
replaces it, because they depend only on "record before, record after".

The first writes are the administration settings the web app needs (F-WEB-05, F-WEB-06,
F-ADM-08) and fixture registration (FR-FIX-04). Pack generation is not one of them: other work
does it, and it can reuse this ADR's machinery.

## Decision

### 1. CSRF: a per-session synchronizer token, plus an Origin check

A write (any method other than `GET`/`HEAD`) authenticated by the session cookie must pass two
checks; otherwise the answer is `403` with problem type `csrf-refused`:
1. **Token.** The request sends the session's CSRF token in `X-CSRF-Token`. The token is 32
   random bytes, made when the session starts (`startSession`, the one place every sign-in
   method, OIDC and SAML (ADR-0025), stores a session), stored with the server-side session
   and returned by `GET /api/v1/me` as `csrfToken`. A session stored any other way gets its
   token on its first request, so no sign-in method can leave a session without one. The
   comparison takes constant time.
2. **Origin.** The request comes from one of the server's own origins: the OIDC redirect URL's
   origin, the SAML ACS URL's origin and each `--allowed-host` entry as `https` (also `http` for
   loopback hosts). This is
   the same set `POST /auth/logout` uses:
   - `Origin` must name one of them;
   - when a browser sends no `Origin`, `Sec-Fetch-Site: same-origin` is required instead.

This follows the OWASP Cross-Site Request Forgery Prevention Cheat Sheet
(https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html,
accessed 2026-12-18):
- **Synchronizer Token Pattern.** We use it, with the token in a custom request header. The cheat
  sheet says a CSRF token "should not be transmitted in a cookie" for the synchronizer pattern.
  It also says custom request headers cause a CORS preflight, and the server answers no CORS.
- **Signed Double-Submit Cookie.** The cheat sheet recommends it for stateless servers. It was not
  chosen: sessions are already server-side (ADR-0010), so the synchronizer token costs nothing
  extra.
- **Origin/`Sec-Fetch-Site` check.** The cheat sheet lists "Using Standard Headers to Verify
  Origin" under defense in depth, and says Fetch Metadata needs an origin-verification fallback.
  We do both, as a second layer.
- **SameSite.** The session cookie is already `SameSite=Lax` (ADR-0010). The cheat sheet treats
  SameSite as defense in depth only.

**One rule for every write** (amended 2026-12-18, merging ADR-0024). The pack job routes
(`POST /api/v1/packs/jobs`, `DELETE /api/v1/packs/jobs/{jobId}`) had their own check: an
`Origin` naming the server, `403 origin-not-allowed`. They now go through this rule like every
other write. It is the stricter of the two (a token **and** the origin), so a session's pack job
create or cancel without `X-CSRF-Token` is now refused with `403 csrf-refused`. ADR-0024 §6 is
amended to match. `POST /auth/logout` keeps its `Origin` check (`origin-not-allowed`): it is a
browser route outside the API and ends the session the token belongs to.

### 2. Bearer tokens need no CSRF token

A request with `Authorization: Bearer emt_…` (API token) or `ema_…` (grant token) is not checked
for CSRF: a browser never attaches that header by itself, so a cross-site page cannot forge it.
The OWASP cheat sheet's CSRF threat model is ambient credentials (cookies).

- A token's scopes still bound what it may write (ADR-0013 §3).
- Among the new permissions, only `alerts:admin` can be a token scope. Grants, fixture
  registration and the roles view are for signed-in people only.
- A grant token has no write permission.

### 3. Idempotency keys (FR-API-03)

Every write accepts an optional `Idempotency-Key` header. This follows the IETF HTTPAPI working
group draft *The Idempotency-Key HTTP Header Field*, **draft-ietf-httpapi-idempotency-key-header-09**
(J. Jena, S. Dalal, D. Tishkin; dated 21 November 2026, expires 25 May 2027; Standards Track;
https://datatracker.ietf.org/doc/draft-ietf-httpapi-idempotency-key-header/ and
https://www.ietf.org/archive/id/draft-ietf-httpapi-idempotency-key-header-09.txt, accessed
2026-12-18).

**What we take from the draft** (read through a summarising fetch, so the wording is
paraphrased; **UNVERIFIED** against the exact draft text):

| Draft | What it says | What we do |
|---|---|---|
| §2.1 | The value is a Structured Field String (RFC 9651). | Parse it as one RFC 9651 §3.3.3 sf-string (https://www.rfc-editor.org/rfc/rfc9651, accessed 2026-12-18 by ADR-0024): double quotes, printable ASCII, `\"` and `\\` the only escapes, 1–255 characters after unescaping. An unquoted, empty, repeated or longer value is `400`. (Until 2026-12-18 an unquoted value was accepted as a leniency; ADR-0024's stricter parser replaced it when the two were merged.) |
| §2.2 | Keys are opaque to the server; UUIDs are suggested. | Treat keys as opaque. |
| §2.3 | No expiry is mandated; the resource should publish its policy. | Keep keys for 24 hours (published here, in `openapi.yaml` and in API.md). |
| §2.4 | The server may fingerprint the request payload. | Fingerprint = SHA-256 of the method, the path and the exact body bytes. |
| §2.7 | A required key that is missing → `400`; same key with a different payload → `422`; same key while the first request is still in flight → `409`. | Same `422` and `409`. The key is optional here, so a missing key is never `400`. |

The draft is an Internet-Draft, not an RFC, and may change. If it changes, the status codes are
the part to re-check.

**Behaviour:**
- **Scope.** A key belongs to one caller: it is stored as the SHA-256 of the authentication
  method, the subject and the key (the draft's composite key; never the key itself). One caller
  can never replay another caller's response.
- **Same key, same fingerprint.** The stored status, `Content-Type`, `Location`, `ETag` and body
  are replayed. The replay also carries `Idempotent-Replayed: true` (our own header, not from the
  draft) and changes nothing.
- **Server errors.** `5xx` responses are not stored, so a retry runs again. A response body over
  256 KiB is not stored either.
- **Grant creation.** The stored body leaves out the grant token (§5), so a replay never shows the
  token again.
- **Storage.** Keys live in memory, per organisation, at most 10,000 each (oldest dropped first),
  and are lost on restart.
- **Restart limit.** A retry after a restart is not deduplicated. For every administration
  write, repeating it is harmless:
  - a repeated create gives `409 conflict` (alert route, grant), or `200 unchanged` for a fixture;
  - a repeated revoke gives `409`;
  - a repeated delete gives `404`.
- **Pack jobs: the job record is the stored result** (ADR-0024 §6, merged 2026-12-18). A repeated
  pack job create would build and sign a second pack, so it must be deduplicated across restarts.
  For `POST /api/v1/packs/jobs` (`durableIdem` in the code) the same parser and caller-scoped hash
  are used, but the result is not kept in memory: the job's record holds the key's hash and the
  request's fingerprint for the job's retention (7 days by default). A retry with the same key
  and request answers the job with its current state (`202`, `Idempotent-Replayed: true`); with
  another request `422`. The fingerprint there is the normalised request (the same period and
  streams however spelled), not the body bytes. The records lock serialises creates, so the
  `409 in progress` case does not arise. This is the stricter of the two behaviours (durable),
  kept rather than weakened to 24 h in memory. There is one parser, one key scope, one set of
  problem types and one replay marker; the two places a result is kept are chosen by what the
  write's result is.
- **Audit.** A replay is audited as its own request. Its `change` names the same target with
  before = after.

### 4. Optimistic concurrency: `ETag` and `If-Match` on alert routes

- A route's `ETag` is the SHA-256 of the RFC 8785 canonical JSON of its secret-free view, in
  quotes. It is sent on `GET`, on create and on update, and as `etag` in the list.
- It is a version tag, not a digest of the body. `openapi.yaml` declares it as the
  `ResourceVersion` header, separate from the read-only lists' `ETag`.
- `PUT` and `DELETE` need `If-Match`:
  - **missing** → `428 precondition-required`. RFC 6585 §3 (https://www.rfc-editor.org/rfc/rfc6585.html,
    accessed 2026-12-18): 428 exists "to avoid the 'lost update' problem".
  - **another version** → `412 precondition-failed`, and nothing changes. RFC 9110 §13.1.1
    (https://www.rfc-editor.org/rfc/rfc9110.html, accessed 2026-12-18): the server must not
    perform the request when the condition is false, and may answer 412.
  - **`*`** → matches any current route, as in RFC 9110.
- The check and the change happen under the routes file's lock (§8), so two editors cannot both
  succeed against the same version.
- **One comparison** (`ifMatchHolds`, strong, `*` matches, a weak `W/` tag never matches) is used
  by every write that takes `If-Match`: here, where it is required, and by a period-pack job
  create (ADR-0024 §6), where it is optional (a create, not an edit of the job) and carries the
  preview's `ETag`.
- Grants have no `If-Match`. Revoking is a one-way state change, and a second revoke is `409`.
  The fixture registry is append-only.

### 5. Secrets are write-only

**Webhook URLs** (they often embed a token, e.g. chat incoming-webhook URLs):
- never returned;
- shown as `urlFingerprint` (`sha256:` plus the first 16 hex digits) and `urlLast4`;
- on `PUT`, leaving `webhook.url` out keeps the stored URL;
- removed from validation error texts.

**Signing secrets and chat webhook URLs** stay in environment variables on the server. A route
names the variable. Through the API the name must match `^EVIDENCEMESH_ALERT_[A-Z0-9_]{1,100}$`,
so a caller with `alerts:admin` cannot point a route at another of the server's secrets (the OIDC
client secret, the database DSN) and have it sent as a webhook URL or used as a signing key.

**Grant tokens:**
- shown once, in the `201` that creates them;
- stored as SHA-256 only (as before);
- listed as the first 16 hex digits of that hash.

**What never appears** in a response, a log line or an audit entry: a body, a URL, a secret or a
token (`TestWriteAuditAndSecrets`).

### 5a. Webhook destinations: public addresses only, checked when the connection is made

*Added 2026-12-18; closes THREAT_MODEL R26, which was left open in the first version of this ADR.*

The test-send makes the server `POST` at once to a URL that any `alerts:admin` caller wrote, and
`emctl schedule` later delivers real alerts to the same routes. Without a check that is a
server-side request forgery (SSRF) path into the server's own network: the cloud instance
metadata service (169.254.169.254), private services, the host itself.

- **What is refused.** Every address that is not globally reachable unicast: loopback,
  RFC 1918 private ranges, link-local (169.254.0.0/16, metadata included; fe80::/10), shared
  address space / CGNAT (100.64.0.0/10), unique-local (fc00::/7), multicast, unspecified and
  broadcast, the documentation, benchmarking, reserved and "this network" blocks, and the IPv6
  blocks that embed an IPv4 address (NAT64 64:ff9b::/96 and 64:ff9b:1::/48, 6to4 2002::/16, the
  IETF protocol block 2001::/23 with Teredo). An IPv4-mapped IPv6 address is checked as its IPv4
  address. The list follows the IANA IPv4 and IPv6 Special-Purpose Address Registries
  (https://www.iana.org/assignments/iana-ipv4-special-registry/, accessed 2026-12-18, last
  updated 2026-12-08; https://www.iana.org/assignments/iana-ipv6-special-registry/, accessed
  2026-12-18, last updated 2025-10-09): every block marked not globally reachable, plus the
  translation and tunnelling blocks above (some marked globally reachable or N/A) because they can
  carry a private IPv4 address. `internal/alert/destination.go`, `alert.CheckAddr`.
- **Where it is checked: at dial time, on the address connected to.** `alert.Destinations`
  builds the HTTP client of every webhook and chat delivery made by the test-send and by `emctl`
  for the routes file. Its dialer resolves the name, checks every address, and connects to a
  checked address; the `net.Dialer` `Control` hook checks the address once more just before the
  socket connects. A check made only when the route is saved, or a separate lookup before the
  request, would leave DNS rebinding open (a name that resolves to a public address at the check
  and to 10.0.0.1 at the connection). Here no connection is ever made to an address that was not
  checked.
- **Also at write time,** for early feedback only: a route whose URL host is written as a
  non-public address, or `localhost`, is refused with `400`. A name is accepted and checked when
  a delivery resolves it.
- **Redirects** are never followed (they never were): the 3xx is the delivery's answer
  (`http-other`), so a public receiver cannot bounce a signed alert to a private address. Even a
  followed redirect would go through the same dialer.
- **No proxy** for these deliveries: an HTTP(S) proxy resolves the name itself, and the check would
  see only the proxy's address. A deployment that must send through an egress proxy cannot use
  routes-file webhooks until a proxy-aware policy exists (not built).
- **The one opt-out** is `emserver --alert-allow-loopback-webhooks`, for tests and local demos: a
  URL written as a loopback address or `localhost` may then be saved and reached, and only
  loopback. A name that resolves to loopback is still refused. `emctl` applies the same
  loopback rule to the routes file (a hand-written local receiver keeps working; a route saved
  through the API can only name loopback when emserver had the flag).
- **Not restricted:** `emctl alerts --webhook` / `--chat` and `emctl schedule --alert-webhook` /
  `--alert-chat`, which only the operator on the host can give: an internal SIEM stays reachable
  there. A routes-file webhook to an internal SIEM is now refused (`destination-refused`, not
  retried); move it to `--webhook`.
- **What a caller learns.** A refused delivery is `errorClass: destination-refused` with the kind
  of address ("a private (RFC 1918) address"), never the URL, the resolved address or the name,
  so the test-send cannot be used to map the server's network. Email routes are unchanged (SMTP
  goes to the operator's configured server, not to a route's host).

### 6. Every write is audited with what it changed

Every write goes through ADR-0021's fail-closed path: a `started` entry before the handler runs,
`503 audit-unavailable` if it cannot be written, and the final entry after the response.

The final entry gains an optional `change` object:
- **`target`** — `kind:name`: `alert-route:ops`, `grant:acme-q4`, `fixture:sim-chat-core@1.0.0`;
- **`before`, `after`** — `sha256:<hex>` of the target's secret-free state as RFC 8785 canonical
  JSON:
  - `before` is absent for a creation;
  - `after` is absent for a deletion;
  - equal hashes mean nothing changed (a refused write, a replay, a test send, an unchanged
    fixture).

The hashes let an investigator match an entry to a known configuration without the log holding
the configuration. For a grant, the state hashed is the stored line, which holds the token's
SHA-256, never the token.

Each route has its own audit action, e.g. `alerts.route-create`, `grant.revoke`,
`fixture.register` (`TestRoutesDeclarePermissions` requires one for every route). Path names and
versions are recorded in `resources` (`name`, `version`), checked against a strict pattern and
never anything token-like.

**Compatibility.** `auditlog.Entry` validation accepts entries with or without `change`, so every
existing log and export still verifies. An `emverify` built before this change rejects an export
that contains `change` (unknown field): verify new exports with the matching `emverify`.

### 7. Permissions: the existing ones, no new names

No new permission is added. Each write maps to the PRD §9.11 matrix row that already describes
it, so the roles holding it are exactly the PRD's (`TestMatrixMatchesPRD` is unchanged):

| Route | Permission (matrix row) | Roles (PRD) | Token scope? |
|---|---|---|---|
| `GET/POST /api/v1/alerts/routes`, `GET/PUT/DELETE …/{name}`, `POST …/{name}/test` | `alerts:admin` (Manage subscriptions) | Owner, Admin, Quality Reviewer, Analyst | yes (`alerts:admin`) |
| `GET/POST /api/v1/grants`, `POST /api/v1/grants/{name}/revoke` | `auditors:grant` (Grant External Auditor access) | Owner, Admin, Quality Reviewer | no |
| `POST /api/v1/fixtures` | `scenarios:request` (Request custom scenarios), as ADR-0013 §7b recommended | Owner, Admin, Quality Reviewer, Analyst | no |
| `GET /api/v1/fixtures/{name}/{version}` | `read` (like the list) | as `read` | yes |
| `GET /api/v1/admin/roles` (read-only roles view) | `users:admin` (Manage users, SSO, API keys) | Owner, Admin | no |

**Why reuse:** a new name (say `alerts:write`) would split a matrix row the PRD does not split,
and would need a PRD change first (ADR-0013 §2). Reading routes and editing them under one
permission matches the matrix: it has one "Manage subscriptions" row, not view and edit rows.

**Viewing grants.** `GET /api/v1/grants` needs `auditors:grant`, not `read`: the list names
auditors and the runs they may see.

The web app shows each Administration section only when `/me` lists the permission. The server
enforces it on every route regardless (`TestWritePermissions`).

### 8. Storage: the existing files, written atomically under a lock

**Alert routes** stay in the YAML file `emctl alerts --routes` reads:
- given to the server with `emserver --alert-routes FILE`, or `alertRoutes` per organisation in
  the organisations file (ADR-0018: each organisation has its own file; files are never shared);
- a change takes the cross-process lock `<file>.lock` (`internal/filelock`, which also works on
  Windows);
- it re-reads the file, applies the change, writes a temporary file in the same directory,
  `fsync`s it and renames it over the original. `os.Rename` replaces the target on Windows too.
- the API is stricter than the file:
  - webhooks must be `https`; plain `http` only to a loopback address, and only with
    `--alert-allow-loopback-webhooks`;
  - a host written as a non-public address or `localhost` is refused (§5a);
  - the variable-name rule of §5;
  - at most 20 recipients and 50 values per filter;
  - at most 200 routes.

**Auditor grants** use the grants file `emctl grants` writes. `grant.Add` and `grant.Revoke` now
take `<file>.lock` too, so the web app and the CLI can change it at the same time.

**Fixture registry** — `<store>/fixtures.jsonl`, through `internal/fixture/registry` (already
locked and append-only):
- a new version → `201`;
- the same version with the same hashes → `200`;
- other hashes → `409 immutable` (FR-FIX-04).

The server does not see the fixture set and cannot recompute its hashes. The registry guards
version reuse; the signed run manifest is the evidence.

**Test send** (`POST …/{name}/test`):
- sends `alert.TestAlert`: kind `test`, severity `info`, the text "Delivery test from
  EvidenceMesh … It carries no test result";
- signed like every webhook, sent once, bypassing the route's filter;
- recorded in the delivery history;
- email routes cannot be tested from `emserver` (it has no SMTP settings). The answer says so and
  points to `emctl alerts --test`.

### 9. FR-API-04 and FR-WAT-04

**FR-API-04 ("audit entry exists"): already met, no change.** Every request authenticated by an
API token is recorded with `authMethod: token` and `subject: token:<name>`
(`internal/api/audit_test.go`, the `token` case). A revoked or expired token's request is
recorded as `unauthenticated`. Creating, expiring and revoking tokens is still done with
`emctl tokens` on the server host, so those actions are in the file, not in the audit log.
Moving them to the API would be a later write endpoint under `users:admin`.

**FR-WAT-04 ("audit log shows linker"): no link endpoint added.** `watch.RecordLink` (used by
`emctl watch link`) records the linker in the watcher's hash-chained link log. An HTTP endpoint
needs two decisions that are not small:
- which permission links a change to a drift event — the PRD matrix has no row for it;
- how the watch directory's lock is shared with `emctl watch poll`.

These are left to a later change. When it is built, it goes through §1–§6 unchanged, so its
audit entry records the authenticated subject as the linker automatically.

## Consequences

- **The API is no longer read-only.** `openapi.yaml`, API.md and ADR-0013's tables list the 12
  new routes (31 → 43).
- **Contract test.** It now sends each write with a body and checks every declared success and
  error status against the schema. A write may declare `201` or `204` instead of `200`.
- **Web app.** It reads `csrfToken` from `/me` and sends it on every write, together with an
  `Idempotency-Key` per user action.
- **`emctl schedule` and `emctl alerts`** read the routes file when they start. A route changed
  in the web app reaches a running scheduler only after it restarts (or on its next start). This
  is a known limit, recorded in API.md.
- **Residual risks:**
  - SSRF through webhook routes is closed by §5a (THREAT_MODEL R26, closed 2026-12-18). Left:
    deliveries cannot go through an egress proxy; an attacker-controlled public receiver still
    learns that the server sent a test alert, and when (as any receiver does).
  - Idempotency keys are lost on restart (§3).
  - The CSRF origin set comes from the OIDC redirect URL, the SAML ACS URL (ADR-0025) and
    `--allowed-host`. A deployment that
    serves the web app from another origin must list that host there.

## Options considered

| Option | Pros | Cons |
|---|---|---|
| **A. Synchronizer token in `/me` + Origin check (chosen)** | Server-side sessions already exist; token never in a cookie; two independent layers | One extra field in `/me`; the web client must send a header |
| B. Signed double-submit cookie | Stateless | We are not stateless; adds a second cookie and an HMAC key |
| C. Origin/`Sec-Fetch-Site` check only | No client change | OWASP lists it as defense in depth, not a primary defence |
| D. New permissions (`alerts:write`, `grants:write`, …) | Finer control | Splits PRD matrix rows; needs a PRD change first (ADR-0013 §2) |
| E. Database store for routes and grants | Transactions | The CLI and the scheduler read the files; two sources of truth |

## How to reverse

- **Remove a write route.** Delete it from the route table in `internal/api/server.go`, from
  `openapi.yaml` and from ADR-0013 §7. The files keep working with `emctl`.
- **Switch CSRF to double-submit (option B).** Replace `checkCSRF` in `internal/api/write.go`
  and `csrfToken` in `/me`. Nothing is stored.
- **Drop `change` from audit entries.** Stop calling `setChange`. Entries without it are what
  ADR-0021 originally wrote, and old entries with it still verify with the current `emverify`.

## References (all accessed 2026-12-18)

- OWASP, Cross-Site Request Forgery Prevention Cheat Sheet,
  https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html
- J. Jena, S. Dalal, D. Tishkin, *The Idempotency-Key HTTP Header Field*,
  draft-ietf-httpapi-idempotency-key-header-09 (21 November 2026),
  https://www.ietf.org/archive/id/draft-ietf-httpapi-idempotency-key-header-09.txt — Internet-Draft,
  work in progress; quoted clauses summarised, **UNVERIFIED** against the exact text.
- RFC 6585 §3, 428 Precondition Required, https://www.rfc-editor.org/rfc/rfc6585.html
- RFC 9110 §13.1.1 If-Match and §15.5.13 412, https://www.rfc-editor.org/rfc/rfc9110.html
- RFC 9651 §3.3.3, Structured Field Values for HTTP, sf-string, https://www.rfc-editor.org/rfc/rfc9651
  (the parser and its citation come from ADR-0024 §6, accessed 2026-12-18; not fetched again
  here).
- IANA IPv4 Special-Purpose Address Registry, https://www.iana.org/assignments/iana-ipv4-special-registry/
  (last updated 2026-12-08) and IANA IPv6 Special-Purpose Address Registry,
  https://www.iana.org/assignments/iana-ipv6-special-registry/ (last updated 2025-10-09): the
  blocks §5a refuses.
- RFC 8785, JSON Canonicalization Scheme (ADR-0005).
