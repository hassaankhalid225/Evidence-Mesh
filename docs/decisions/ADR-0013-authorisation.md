# ADR-0013 — Authorisation: permissions, token scopes, roles from a server-side file

- **Status:** Accepted (delegated, see ADR-0000; not a GATE, so there is no GATE-LOG entry).
  Implemented: `internal/authz`, `internal/apitoken` (scopes), `internal/api/authorize.go`,
  `emserver --roles`, `emctl tokens new --scope`; External Auditor grants (§4, amended
  2026-12-16): `internal/grant`, `emserver --auditor-grants`, `emctl grants`; feed permissions
  (§7c, amended 2026-12-18): `feed:read`, `feed:vendor`, `authz.Expand`.
- **Date:** 2026-12-16
- **Requirements:** PRD FR-ADM-02 ("RBAC per matrix below, enforced server-side"), F-ADM-04
  (RBAC), FR-ADM-05 / F-ADM-08 (External Auditor: pack-scoped, time-boxed), FR-API-04 ("API keys
  MUST be scoped (read, pack, alerts-admin)"), UJ-6 steps 2–3; THREAT_MODEL §3.8 and §3.8c.
- **Related:** ADR-0010 (authentication; "scopes come with the write endpoints"), ADR-0012
  (pack builder; slice 2 open questions 2, 3 and 8 are answered here), ADR-0018 (several
  organisations on one server; §6 and §7 below say what changes with `--orgs`).

## Context
- ADR-0010 built authentication: OIDC sign-in with an allow-list, and API tokens stored as
  hashes. Every allowed person and every token could read everything, and there were no write
  endpoints, so nothing else was needed.
- ADR-0012 slice 2 (generating period packs on the server) will add the first write endpoint. It
  lists four prerequisites: write endpoints with CSRF protection, token scopes, roles, and a
  tamper-evident audit log. This ADR builds the second and third, and the single check the write
  endpoints will plug into. **It adds no write endpoint.**
- The PRD §9.11 matrix (as of this ADR):

  | Capability | Owner | Admin | Quality Reviewer | Analyst | Viewer | External Auditor | Service account |
  |---|---|---|---|---|---|---|---|
  | View overview, runs, drift | ✓ | ✓ | ✓ | ✓ | ✓ | pack-scoped | scoped |
  | Generate packs / export Change Events | ✓ | ✓ | ✓ | — | — | — | scoped |
  | Manage subscriptions | ✓ | ✓ | ✓ | ✓ | — | — | scoped |
  | Request custom scenarios | ✓ | ✓ | ✓ | ✓ | — | — | — |
  | Grant External Auditor access | ✓ | ✓ | ✓ | — | — | — | — |
  | Manage users, SSO, API keys | ✓ | ✓ | — | — | — | — | — |
  | View/export audit log | ✓ | ✓ | ✓ | — | — | — | — |
  | Billing | ✓ | — | — | — | — | — | — |

## Options

**Where a person's role comes from**

| Option | For | Against |
|---|---|---|
| A. Identity-provider group or role claim in the ID token | Roles managed where the customer manages people | Not the same across providers (see "Identity-provider groups" below): Google documents no group claim in its ID token; Entra's `groups` claim is optional, holds object IDs, and is replaced by an overage pointer above 200 groups, which needs a Microsoft Graph call. A per-provider mapping, more trust in IdP administrators, and new code paths that no test tenant can check yet |
| **B. A server-side roles file next to the token file** | Same for every provider; explicit; reviewable; re-read on change like the token file; testable offline | One more file for the operator; people are listed twice (allow-list and roles file) |
| C. Both, the file overriding the claim | Flexible | Everything against A, plus precedence rules to get wrong |
| D. A role on each allow-list flag (`--oidc-allow-email a@x=Owner`) | No new file | A restart for every change; flags appear in process listings; no room for later fields |

**Scope names**

| Option | For | Against |
|---|---|---|
| FR-API-04's labels as written: `read`, `pack`, `alerts-admin` (ADR-0012's proposal) | Literal | `pack` does not say whether it means reading or generating; inconsistent separators |
| **`read`, `pack:generate`, `alerts:admin`** | Each name says the action; one `resource:action` pattern for every later permission | Differs in spelling from the PRD; the mapping is 1:1 and stated here |

## Decision

### 1. Permissions: one per matrix row, a fixed set
`internal/authz.Permissions`, in the order of the rows above:

| Permission | Matrix row | Used by a route today |
|---|---|---|
| `read` | View overview, runs, drift | every API route except `health`, `openapi.yaml`, `me` and the alert delivery history |
| `pack:generate` | Generate packs / export Change Events | the four pack job routes `POST /api/v1/packs/jobs`, `GET`/`DELETE /api/v1/packs/jobs/{jobId}`, `GET /api/v1/packs/jobs/{jobId}/download` (added 2026-12-18, ADR-0024; the Change Event download stays `read`, §7a) |
| `alerts:admin` | Manage subscriptions | `GET /api/v1/alerts/deliveries` (the alert delivery history; added 2026-12-16, see below); the alert routes, `GET`/`POST /api/v1/alerts/routes`, `GET`/`PUT`/`DELETE …/{name}`, `POST …/{name}/test` (added 2026-12-18, ADR-0023) |
| `scenarios:request` | Request custom scenarios | `POST /api/v1/fixtures` (fixture registration, §7b; added 2026-12-18, ADR-0023) |
| `auditors:grant` | Grant External Auditor access | `GET`/`POST /api/v1/grants`, `POST /api/v1/grants/{name}/revoke` (added 2026-12-18, ADR-0023; `emctl grants` on the server host still works, §4) |
| `users:admin` | Manage users, SSO, API keys | `GET /api/v1/admin/roles` (read-only roles view; added 2026-12-18, ADR-0023) |
| `audit:read` | View/export audit log | `GET /api/v1/audit`, `GET /api/v1/audit/export` (added 2026-12-18, ADR-0021); also given by an External Auditor grant made with `emctl grants new --audit-log` |
| `billing:admin` | Billing | no (reserved) |

Permissions are not hierarchical: `pack:generate` does not include `read`.

### 2. Roles: exactly the PRD's six, with exactly the matrix's ✓ cells
Role names are the PRD's, spelled as in the matrix header (`Owner`, `Admin`,
`Quality Reviewer`, `Analyst`, `Viewer`, `External Auditor`). A role has a permission exactly when
its cell is ✓. `TestMatrixMatchesPRD` (`internal/authz`) reads the table from
`docs/product/02-PRD.md` and fails if the code differs, so a change to the matrix cannot be
missed.

| Role | Permissions |
|---|---|
| Owner | all eight |
| Admin | all except `billing:admin` |
| Quality Reviewer | `read`, `pack:generate`, `alerts:admin`, `scenarios:request`, `auditors:grant`, `audit:read` |
| Analyst | `read`, `alerts:admin`, `scenarios:request` |
| Viewer | `read` |
| External Auditor | none; an active grant opens named runs only (§4) |

The "Service account" column is not a role: a service account is an API token, and its
"scoped" cells are the token scopes (§3).

**Where the matrix is ambiguous, and how this ADR reads it:**
- "pack-scoped" (External Auditor, view row): read access limited to particular packs. This is
  not a permission but a grant that names runs and expires (§4); the role itself grants nothing.
- "scoped" (Service account): the permission is available as an API token scope; a token has it
  only when created with it.
- "Generate packs / export Change Events" is one row and becomes one permission,
  `pack:generate`, covering both actions. If the two must be separated later, that needs a PRD
  change first.
- "Manage subscriptions" is read as alert and feed subscriptions (UJ-5, FR-WEB-05), which is what
  FR-API-04's `alerts-admin` scope and UJ-6's "webhook management" key refer to. This reading is
  an interpretation, not stated in the PRD. Seeing whether those subscriptions deliver (the
  alert delivery history, FR-ALR-03) is read as part of managing them: the history names the
  configured destinations and how they answer, so `GET /api/v1/alerts/deliveries` needs
  `alerts:admin`, not `read` (added 2026-12-16 with that route; a read-only route, so no CSRF or
  audit-log precondition applies).
- "View overview, runs, drift" is read as every read-only route the API has: overview, runs,
  reports, run packs, drift events and issues, gaps, published heads, provider changes, the
  drift feeds, the weekly report and the pack preview (the preview builds and signs nothing,
  ADR-0012), and the Change Event download (§7a). The one read-only route outside it is the
  alert delivery history (`alerts:admin`, above).

### 3. API token scopes
- **The scope set is fixed:** `read`, `pack:generate`, `alerts:admin`
  (`authz.TokenScopes`). These are FR-API-04's `read`, `pack` and `alerts-admin` and the
  matrix's "scoped" cells.
- **Token file:** each line may carry `"scopes": [...]`: non-empty, known, not repeated, in
  the canonical order above. Anything else makes the whole file malformed. A malformed file is
  refused at start, and while running it fails closed, as before (ADR-0010 item 11).
- **Existing tokens:** a line without `scopes` (every token file written before this ADR)
  has **exactly `read`**. No existing token gains a right, and none loses one it uses today.
- **`emctl tokens new --scope S`** is repeatable and checked against the fixed set (exit 2
  otherwise). Without `--scope` the token gets `read`, written out explicitly. `emctl tokens
  list` shows each token's scopes, `read` for old lines.

### 4. External Auditor: run-scoped, expiring grants (amended 2026-12-16)
**As first decided:** FR-ADM-05 says External Auditor access "MUST be pack-scoped and expire
automatically (default 30 days)", with "audit entries for every view". There were no server-side
packs, no grant object and no tamper-evident audit log. Giving the role `read` would have exposed
the whole run store to a person meant to see one pack, so the role granted nothing: `/me` only,
403 everywhere else.

**Amendment (F-ADM-08, the part that can be built now):** grants exist. The role still has no
permission. An active **grant** lets one auditor read the runs it names, and nothing else.

- **What a grant is.** One line of a grants file (`emserver --auditor-grants FILE`), JSON Lines:

  ```json
  {"name":"firm-x","sha256":"…","runs":["run_…"],"created":"2026-12-16T09:00:00Z","expires":"2027-01-15T09:00:00Z"}
  ```

  - `name`: 1–64 of `A-Z a-z 0-9 . _ -`, unique; it names the grant in logs, `/me` and
    `emctl grants revoke`, and stays taken after revocation.
  - **Holder**, exactly one of:
    - `subject`: the ID token's `sub`, exact;
    - `email`: ASCII case-insensitive, and only when the ID token said `email_verified: true`;
    - `sha256`: the SHA-256 of a grant token.
  - `runs`: 1–200 run IDs, sorted, unique.
  - `created`, `expires` (required), `revoked` (set by `emctl grants revoke`).
  - Parsing is strict, like the token file: unknown fields, a missing expiry, an expiry more
    than 365 days after creation, unsorted or repeated runs, duplicate names or hashes make the
    whole file invalid.
- **Who writes it.** `emctl grants new|list|revoke` on the server host (`internal/grant`):
  - mode 0600, atomic rewrite;
  - `new --store DIR` checks that the store's verified ledger records every run.

  **Amended 2026-12-18 (ADR-0023):** `GET`/`POST /api/v1/grants` and
  `POST /api/v1/grants/{name}/revoke` create, list and revoke grants from the web app, with
  `auditors:grant`, CSRF protection, idempotency keys and a fail-closed audit entry; a new grant
  token is shown once. The file and `emctl grants` are unchanged (both take the same lock).
- **Scope: runs, and four routes.** A grant opens `GET` (and `HEAD`) of exactly these routes, for
  a `runId` it names (`grantRoutes` in `internal/api/authorize.go`, pinned by
  `TestGrantRoutesPinned`):
  - `/api/v1/runs/{runId}`;
  - `/api/v1/runs/{runId}/report`;
  - `/api/v1/runs/{runId}/report.pdf`;
  - `/api/v1/runs/{runId}/pack`.

  Each of these routes still declares `read`: the grant is an alternative to the permission, so
  every other caller is unaffected. Every other route answers 403 to a grant holder: the
  lists, streams, drift, gaps, the pack preview, heads, fixtures, changes, feeds, the weekly
  report and alerts. Each of those shows runs or streams that the grant does not name.
  `api.New` refuses a grant route that is not a `GET` of one run needing `read`.
- **Why runs and not period packs.**
  - The server stores no period packs (ADR-0012 slice 2), so there is nothing to name.
  - The pack preview lists every stream of the ledger (`leftOut`), so opening it would disclose
    streams outside the grant.

  To share a period today, name its runs, or hand over the period pack built with
  `emctl bundle`. When server-side packs exist, a grant should name a pack and open its
  download.
- **Holders.**
  - **A signed-in person.** The grant counts only while the roles file gives the person the
    role `External Auditor`. A grant never adds to another role. A person the roles file does
    not name gets nothing from a grant. Without `--roles`, person grants never apply (emserver
    logs a warning).
  - **A grant token.**
    - Format: `ema_` and 43 base64url characters (32 bytes from `crypto/rand`). The prefix
      differs from API tokens (`emt_`), so neither is checked against the other's file.
    - It is printed once by `emctl grants new --token`; the file holds its SHA-256.
    - The presented token's hash is compared with every token grant's hash using
      `crypto/subtle.ConstantTimeCompare`, without stopping at a match.
    - It needs neither OIDC nor a roles file: a grants file alone enables authentication.
- **Expiry.**
  - Every grant expires. The default is 30 days (FR-ADM-05). The maximum is 365 days: this is
    this ADR's choice, because the PRD sets no maximum and a grant should never be effectively
    permanent. `never` is refused.
  - Expiry and revocation are checked on every request against the server's clock
    (`api.Options.Now`, injected in tests).
  - An expired or revoked **grant token** answers 401, like an expired API token.
  - A **signed-in auditor** whose grants expired answers 403 ("you have none"): the session is
    still valid, and `/me` shows an empty `grants` list.
- **Revocation.** `emctl grants revoke` records the time and keeps the line, so `emctl grants
  list` still shows the grant as `revoked`. A running server refuses it on the next request.
- **Fail closed.** An invalid grants file at start stops `emserver` (exit 2). A file that
  becomes unreadable or invalid while running honours no grant (tokens 401, auditors 403) and is
  logged; fixing it restores access on the next request.
- **Answers.**
  - **403:** problem `forbidden`. The detail says that the grant does not cover this run, or
    that auditor access covers only the four routes. It never names other grants or people. A
    grant token's 403 also carries `WWW-Authenticate: Bearer error="insufficient_scope"`, with
    no `scope` because no scope would open the resource (RFC 6750 §3.1).
  - **`/me`:** `method: grant`, `subject: grant:<name>`, `grantName`, `expiresAt` and
    `grants` for a token. A signed-in External Auditor on a server with a grants file also gets
    `grants` (possibly empty). Each entry lists the grant's name, runs and expiry.
- **Logs.**
  - Each request a grant opens is logged at info: `auditor grant used`, with the grant, subject,
    run, method and path.
  - Refusals are logged as `permission denied`, with one of the reasons `run not in the auditor
    grant`, `route not open to auditor grants`, `no active auditor grant` or `grants file
    unavailable`; rejected tokens with `grant expired`, `grant revoked`, `unknown grant token`
    or `malformed grant token`.
  - Token values are never logged (tested).
- **Not built, and why:**
  - ~~**An audit entry for every view**~~ **Built 2026-12-18 (ADR-0021):** every request of a
    grant holder, opened or refused, is an entry in the organisation's tamper-evident audit log,
    and a grant made with `--audit-log` also gives `audit:read`.
  - ~~Granting from the web app or the API~~ built 2026-12-18 (ADR-0023).
  - **Period-pack grants:** no server-side packs.
  - Telling the auditor that access was granted, or will expire soon.
- **Disclosed to a grant holder beyond the run.** The run detail carries `ledger` (`entries`,
  `headHash`, `sha256`): how many entries the whole ledger has and its head hash, not their
  content. The report and the pack are built from the run's own pack only.

### 5. Where a person's role comes from: a server-side roles file
- **Flag:** `emserver --roles FILE`. It needs `--oidc-issuer`: roles are for signed-in people,
  and tokens have scopes. `--roles` without OIDC is a usage error (exit 2).
- **Format:** strict JSON (unknown fields refused, one object, nothing after it, at most 1 MiB):

  ```json
  {"version": 1, "people": [
    {"subject": "248289761001", "role": "Owner"},
    {"email": "qa@example.com", "role": "Quality Reviewer"}
  ]}
  ```

  - `version` must be 1. `people` is required and may be empty.
  - Each entry has exactly one of `subject` and `email`, and a role from §2, spelled exactly
    (`viewer` and `Service account` are refused).
  - Repeated subjects, and emails that are equal ignoring ASCII case, are refused.
  - JSON was chosen over YAML because it is the token file's format and has no anchors, tags or
    implicit types to restrict.
- **Matching** happens on every request, against the session's subject and email:
  - a `subject` entry matches the ID token's `sub` exactly;
  - an `email` entry matches only when the ID token said `email_verified: true` (the session
    records it), ASCII case-insensitive with no Unicode folding, the same rule as the allow-list;
  - when both kinds of entry match, **the subject entry wins**: the subject is immutable, while
    an address can be reassigned. Microsoft's ID token reference says not to use `email` "for
    authorization" (see References), so Entra deployments should list subjects.
- **The file is admission plus role, not admission alone.** The allow-list (ADR-0010) still
  decides who may sign in. The roles file decides what a signed-in person may do.
- **Reload:** the file is re-read when its size, modification time or identity changes, like
  the token file. A role change or removal applies on the next request, without signing in
  again.
- **Fail closed:**
  - an invalid file at start stops `emserver` (exit 2);
  - a file that becomes unreadable or invalid while running gives nobody a role, so every
    person gets 403 on every route except `/me`; the server logs the error on each refused
    request;
  - fixing the file restores access on the next request.
- **Identity-provider groups (not used; future work).** What was checked, accessed 2026-12-16:
  - **Microsoft Entra ID**, ID token claims reference:
    - `roles` is an array of strings, "the set of roles that were assigned to the user";
    - `groups` is an optional claim;
    - above 200 groups in a JWT, the token carries no `groups` claim but an overage pointer
      (`_claim_names` / `_claim_sources`) or `hasgroups`, and the application must call
      Microsoft Graph for the list;
    - the values are group object IDs.
  - **Google**, OpenID Connect documentation: the ID token claims listed are `aud`, `exp`,
    `iat`, `iss`, `sub`, `amr`, `auth_time`, `at_hash`, `azp`, `email`, `email_verified`,
    `family_name`, `given_name`, `hd`, `locale`, `name`, `nonce`, `picture` and `profile`. None
    is a group membership claim. `hd` is the Workspace or Cloud organisation's domain, not a
    group.

  So the two providers do not expose groups in the same way, and reading Entra groups reliably
  needs a Graph call. **`UNVERIFIED` future work:**
  - (a) how to configure Entra app roles or the `groups` claim for this app, and what Entra
    puts in the token for guests;
  - (b) whether and how Google Workspace group membership can be read (an Admin SDK or Cloud
    Identity call is the likely route; not checked);
  - (c) a mapping from claim values to the six roles, with the roles file taking precedence.

### 6. Deny by default: who gets what

| Caller | Configuration | Permissions |
|---|---|---|
| API token | always | its scopes; a line without `scopes`: `read` |
| Signed-in person | `--roles` given, person listed | the role's permissions (§2) |
| Signed-in person | `--roles` given, person not listed | **none** (403 everywhere but `/me`) |
| Signed-in person | `--roles` given, file unreadable or invalid | **none** |
| Signed-in person | no `--roles` | `read`: today's behaviour, so existing deployments keep working; no role is reported |
| Signed-in External Auditor | `--roles` and `--auditor-grants` | none; the runs of their active grants on the four grant routes (§4) |
| Grant token (`ema_…`) | `--auditor-grants` | none; the runs of its grant on the four grant routes, until it expires or is revoked (§4) |
| Anyone | no authentication configured (loopback, or `--no-auth-behind-proxy`) | `read` only. A future write permission is never granted to an unauthenticated caller, even behind a proxy |
| Anyone | authentication configured, no valid session or token | 401 (ADR-0010) before any permission check |
| Signed-in person | `emserver --orgs` (ADR-0018), the session's organisation has no roles file | **none**: with several organisations, membership is explicit, so the "no `--roles`: `read`" row does not apply; such an organisation admits no session at all (ADR-0018 §3) |
| Anyone | `emserver --orgs` with no credential method, or with `--no-auth-behind-proxy` | the server does not start (usage error): with several organisations, authentication is required (ADR-0018 §2) |

**With several organisations (`emserver --orgs`, ADR-0018; added 2026-12-16).** Every row above
applies inside one organisation, with that organisation's token, roles and grants files in place
of the flags. The credential decides the organisation before any permission is checked: an API
token or grant token belongs to the organisation whose file holds its hash, and a session to the
organisation it was bound to at sign-in. A role or scope therefore never reaches another
organisation's data.

**What happens to a person missing from the roles file.** The allow-list may admit a person whom
the roles file does not name. They can still sign in; the decision is made per request, so
adding them to the file later works without a new sign-in. Until then they have no permission:
`/me` shows them signed in with no role and `permissions: []`, the web app shows "(no role)",
and every data route answers 403 with "your account has no role on this server; ask the
server's operator to give you one".

### 7. Route → permission table

| Route | Permission |
|---|---|
| `GET /api/v1/health` | public |
| `GET /api/v1/openapi.yaml` | public |
| `GET /auth/login`, `GET /auth/callback`, `POST /auth/logout` | public |
| `GET /auth/saml/metadata`, `GET /auth/saml/login`, `POST /auth/saml/acs` | public (added 2026-12-18, ADR-0025; only with `--saml-idp-metadata`) |
| `GET /api/v1/auth/methods` | public (added 2026-12-18, ADR-0025: which sign-in methods the server offers; no data) |
| `GET /api/v1/me` | any authenticated caller (no permission) |
| `GET /api/v1/streams` | `read` |
| `GET /api/v1/runs` | `read` |
| `GET /api/v1/runs/{runId}` | `read`, or an active auditor grant naming `{runId}` (§4) |
| `GET /api/v1/runs/{runId}/report` | `read`, or an active auditor grant naming `{runId}` (§4) |
| `GET /api/v1/runs/{runId}/report.pdf` | `read`, or an active auditor grant naming `{runId}` (§4) |
| `GET /api/v1/runs/{runId}/pack` | `read`, or an active auditor grant naming `{runId}` (§4) |
| `GET /api/v1/drift/events` | `read` |
| `GET /api/v1/drift/issues` | `read` |
| `GET /api/v1/drift/issues/detail` | `read` |
| `GET /api/v1/drift/issues/raw` | `read` (added 2026-12-18: the raw JSON of an item the detail already compares) |
| `GET /api/v1/drift/issues/change-event` | `read` (§7a) |
| `GET /api/v1/gaps` | `read` |
| `GET /api/v1/packs/preview` | `read` |
| `POST /api/v1/packs/jobs` | `pack:generate` (added 2026-12-18, ADR-0024; a write: recorded fail-closed before it runs, and a signed-in person's request must carry the session's CSRF token and come from this server's origin, ADR-0023 §1) |
| `GET /api/v1/packs/jobs/{jobId}` | `pack:generate` (ADR-0024) |
| `DELETE /api/v1/packs/jobs/{jobId}` | `pack:generate` (ADR-0024; a write, as for `POST`) |
| `GET /api/v1/packs/jobs/{jobId}/download` | `pack:generate` (ADR-0024; not opened by an auditor grant) |
| `GET /api/v1/heads` | `read` |
| `GET /api/v1/keys/history`, `keys/history.jsonl` | `read` (added 2026-12-18: the publisher key history is trust material meant to be public; not opened by an auditor grant, like every route outside §4) |
| `GET /api/v1/fixtures`, `GET /api/v1/fixtures/{name}/{version}` | `read` (§7b) |
| `POST /api/v1/fixtures` | `scenarios:request` (§7b; added 2026-12-18, ADR-0023) |
| `GET`/`POST /api/v1/alerts/routes`, `GET`/`PUT`/`DELETE /api/v1/alerts/routes/{name}`, `POST /api/v1/alerts/routes/{name}/test` | `alerts:admin` (added 2026-12-18, ADR-0023) |
| `GET`/`POST /api/v1/grants`, `POST /api/v1/grants/{name}/revoke` | `auditors:grant` (added 2026-12-18, ADR-0023; listing names auditors and their runs, so it is not `read`) |
| `GET /api/v1/admin/roles` | `users:admin` (added 2026-12-18, ADR-0023; read only) |
| `GET /api/v1/changes` | `read` |
| `GET /api/v1/feed.atom`, `feed.json`, `feed.rss` | `feed:read`, implied by `read` (§7c; `read` until 2026-12-18) |
| `GET /api/v1/vendor-feed.json` | `feed:vendor` (§7c), and only with `emserver --vendor-feed` |
| `GET /api/v1/weekly`, `weekly/report`, `weekly/report.pdf` | `read` |
| `GET /api/v1/audit`, `audit/export` | `audit:read` (added 2026-12-18, ADR-0021), or an active auditor grant made with `--audit-log`; both are recorded before they are served |
| Web app files (outside `/api/` and `/auth/`) | public (they hold no data; ADR-0010) |

With `emserver --orgs` (ADR-0018) the table is the same for every organisation. No route takes an
organisation: an `org` query parameter is refused with 400 by every route's strict query check,
and `GET /auth/login` and `GET /auth/saml/login` alone accept `org`, to choose the organisation a
session binds to.

`/api/v1/me` needs no permission on purpose: it is how a caller who gets 403 elsewhere learns who
the server thinks they are and what they may do.

### 7a. Change Event download: `read`, not `pack:generate` (added 2026-12-16)
`GET /api/v1/drift/issues/change-event` (F-DRF-07, FR-DRF-08) declares `read`. The matrix row
"Generate packs / export Change Events" is read as follows:
- **What the download is:** a JSON or HTML rendering of one drift issue, built on the request from
  the verified ledger, the verified run packs and the verified watcher logs. Everything in it is
  already visible with `read`:
  - the issue detail (`/drift/issues/detail`);
  - the public rule catalogue;
  - a fixed table of one recommended-action sentence per rule.

  It signs nothing, stores nothing and records nothing on the server. In this it is like the pack
  preview, which is `read` while "Generate packs" is `pack:generate`.
- **What "export Change Events" in the matrix means here:** adding a Change Event to evidence,
  that is, a signed Change Event or one recorded in the next pack (UJ-2 step 8, "adds the event
  to the next pack"). That action is not built. When it is, its route declares `pack:generate`.
- **Why not gate the download:** `pack:generate` is never given to unauthenticated or loopback
  callers (§6). Gating would block the download in the default local deployment, while
  `emctl changeevent` writes the same bytes from the same store anyway.

This is a reading of the matrix row, not a split of it, so no PRD change is needed.
**Consequence to note:** Analyst and Viewer (and any `read` token) can download a Change Event,
although the matrix shows "—" for them on this row. If the founder reads the row as covering the
download too, the change is small:
- the route's `Perm` in `internal/api/server.go`;
- the pinned permission in `authorize_test.go`;
- the 403 description in `openapi.yaml`;
- the web control, which would then follow `/me`'s `permissions`.

### 7b. Fixture registry: `read` to list; `scenarios:request` to register (added 2026-12-16, amended 2026-12-18)
`GET /api/v1/fixtures` (PRD FR-FIX-04) declares `read`. It lists the name, version, provider,
evidence type and two hashes of each fixture set version the store's runs used. Each run's signed
manifest already shows a reader the same name, version and hashes, so the list grants nothing
new. It signs, stores and records nothing.

Registering a set version changes the store, so it would be a write endpoint, and write endpoints
wait for CSRF protection, idempotency keys and the tamper-evident audit log (FR-ADM-03;
`docs/architecture/API.md`, "Planned"). Registration therefore stays in `emctl` (`fixtures
register`, and `demo --store` and `schedule` before their runs), which needs filesystem access to
the store. When `POST /api/v1/fixtures` is built, it should declare `scenarios:request`:
- the closest matrix row is "Request custom scenarios", and a fixture set is the scenario a run
  executes;
- Owner, Admin, Quality Reviewer and Analyst hold it; Viewer and External Auditor do not;
- it is never given to unauthenticated or loopback callers (§6);
- registering is append-only: a registered version cannot be changed or removed through it.

This is a recommendation for the future route, not a decision built in code. `pack:generate` was
considered and not chosen: registering a fixture set produces no pack.

**Amended 2026-12-18 (ADR-0023):** `POST /api/v1/fixtures` is built with `scenarios:request`, as
recommended above, behind the write protections of ADR-0023 (CSRF, idempotency keys, fail-closed
audit entries). `emctl` registration is unchanged.

### 7c. Feeds: `feed:read` and `feed:vendor` (amended 2026-12-18)

F-FEED-02 asks for an authenticated feed that "requires a token with the feed permission", and
FR-FEED-03 for a vendor feed whose access "requires the vendor-feed entitlement". Two rows were
added to the PRD §9.11 matrix, and so two permissions (appended after `billing:admin`, so the
order of the existing ones is unchanged):

| Row | Permission | Owner | Admin | QR | Analyst | Viewer | External Auditor | Service account |
|---|---|---|---|---|---|---|---|---|
| Read authenticated drift feeds | `feed:read` | ✓ | ✓ | ✓ | ✓ | ✓ | — | scoped |
| Read vendor feed (preview) | `feed:vendor` | ✓ | ✓ | — | — | — | — | scoped |

- `GET /api/v1/feed.{atom,json,rss}` need `feed:read`. **`read` implies `feed:read`**
  (`authz.Expand`, applied to token scopes; the roles and the unauthenticated and no-roles-file
  defaults list it). Options considered: (a) keep the feeds on `read`: no feed-only token, so a
  token kept in a feed reader could read every run and pack; (b) a separate `feed:read` that
  `read` does not imply: every existing read token would lose the feeds, a breaking change for
  no security gain, since the feed shows only what `/api/v1/drift/*` shows a reader; (c) chosen:
  a separate `feed:read` that `read` implies. It adds least privilege (a feed-only token) and
  breaks nothing. Implication is one-way and fixed in code; no other permission implies another.
- `GET /api/v1/vendor-feed.json` needs `feed:vendor`, never implied, never given to an
  unauthenticated caller, and answered only when the server runs with `--vendor-feed` (404
  otherwise). The switch is the organisation's vendor-feed entitlement; the permission says who
  may use it. Owner and Admin hold it because the feed carries signed manifests that name test
  tenants; QR, Analyst and Viewer read the same data through `read` already but have no reason to
  hold an entitlement meant for a third party. On a multi-organisation server (`--orgs`) the
  preview is refused at start: an entitlement belongs to one organisation and the orgs file has
  no per-organisation switch yet.
- External Auditor grants open no feed (§4: `grantRoutes` is unchanged).

### 8. One central check
- Each route in `internal/api/server.go` declares its permission (`route.Perm`): `read`, a
  reserved permission, "public" or "authenticated".
- `api.New` refuses to build a server with a route whose permission is empty, unknown, or
  disagrees with the public paths of authentication. A route cannot be registered without one.
- Every route's handler is wrapped in one place by `authorize`, which runs after authentication
  and before the handler.
- Tests:
  - `TestRoutesDeclarePermissions` pins the table above and checks the refusals;
  - the contract test checks that `openapi.yaml` declares `403` on exactly the operations that
    need a permission, and sends a 403 sample to each of them (a token without the scope, an
    External Auditor, an unlisted person).
- Unknown paths still answer 401 without credentials (ADR-0010) and 404 with them; routing
  comes before authorisation. An authenticated caller without the permission can therefore tell
  a known route (403) from an unknown one (404). This reveals nothing new: the routes are listed
  in the public `openapi.yaml`.

### 9. Errors, `/me`, logging
- **403 problem** `https://evidencemesh.io/problems/forbidden` (RFC 9457, in `openapi.yaml` as
  `components/responses/Forbidden`). The detail names the missing permission and the role or
  token, never other people or the roles file's path.
- **Tokens:** a token without the scope also gets
  `WWW-Authenticate: Bearer error="insufficient_scope", scope="<permission>"`. RFC 6750 §3.1
  defines `insufficient_scope`: the resource server "SHOULD respond with the HTTP 403
  (Forbidden) status code and MAY include the "scope" attribute". RFC 6750 §3 requires the
  header when the request "does not contain an access token that enables access to the protected
  resource".
- **Sessions:** a session 403 carries no `WWW-Authenticate`, because RFC 6750 describes tokens
  sent in the `Authorization` header, not cookies.
- **`GET /api/v1/me`** reports:
  - `permissions` for every caller, in canonical order;
  - for a person, `role` when the roles file gives one;
  - for a token, `scopes`;
  - with no authentication configured, `{"method":"none","permissions":["read"]}`.

  The web app shows the role next to the signed-in identity.
- **Log** (slog, warn): `permission denied` with reason (`token scope missing`,
  `no role in the roles file`, `role does not grant the permission`, `roles file unavailable`),
  subject, role, token name, permission, method and path. Token values are never logged (tested).
  `emserver` logs the roles file path at start.

## Consequences
- **Existing deployments keep working:**
  - old token files read as before;
  - without `--roles`, every allowed person reads as before;
  - `/me` gains fields, and the web app handles both.
- **ADR-0012 slice 2 can plug in:**
  - its routes declare `pack:generate` (or `alerts:admin`);
  - Owner, Admin and Quality Reviewer and tokens with that scope pass;
  - everyone else, and every unauthenticated caller, gets 403.
- **Write endpoints (built 2026-12-18, ADR-0023 and ADR-0024):** CSRF protection for session
  callers (the session's CSRF token and an own-origin check), the tamper-evident audit log
  (ADR-0021, provisional pending patent-attorney review) and idempotency keys exist, shared by
  every write: the pack job routes (ADR-0024) and the administration writes (alert routes,
  grants, fixture registration). They use the permissions already in §1, so the matrix is
  unchanged.
- **Not built:**
  - managing roles and tokens from the web app (UJ-6; F-WEB-06): both files are edited on the
    server host, so whoever can write them holds every right, and they belong with the
    operator's configuration (THREAT_MODEL §3.8c);
  - the audit entry for every External Auditor view (FR-ADM-05; needs the audit log), granting
    from the app, and grants of server-side period packs (§4);
  - identity-provider group claims (§5, `UNVERIFIED`);
  - per-organisation OIDC issuers and allow-lists, and organisation administration over HTTP
    (ADR-0018). Organisations themselves are built (FR-ADM-04; ADR-0018, amended 2026-12-16):
    `emserver --orgs` serves several, each from its own store and credential files.
- FR-ADM-02's acceptance criterion "UI hides disallowed actions" has nothing to hide yet: there
  are no actions. `/me`'s `permissions` gives the web app what it needs when there are.
- People are listed in two places (allow-list flags and the roles file). Accepted: the allow-list
  can admit a whole domain while the roles file names the few who need more than nothing.

## References
- PRD `docs/product/02-PRD.md`: §9.11 (FR-ADM-02, FR-ADM-05, the RBAC matrix), §9.8 (FR-API-04),
  §8 (F-ADM-04, F-ADM-08), UJ-6.
- RFC 6750, The OAuth 2.0 Authorization Framework: Bearer Token Usage, §3 and §3.1
  (`insufficient_scope`): https://www.rfc-editor.org/rfc/rfc6750 (accessed 2026-12-16).
- Microsoft identity platform, "ID token claims reference" (`roles`, `groups` as an optional
  claim, `hasgroups`, the groups overage claim at 200 for JWTs, `email` not to be used for
  authorisation, `sub`/`oid` for identifying users):
  https://learn.microsoft.com/en-us/entra/identity-platform/id-token-claims-reference (page
  updated 2026-12-05; accessed 2026-12-16).
- Google, "OpenID Connect" (ID token payload claims; `hd`; no group claim listed):
  https://developers.google.com/identity/openid-connect/openid-connect (accessed 2026-12-16).
- ADR-0010 (authentication), ADR-0012 (pack builder), `docs/architecture/API.md`
  ("Authorisation"), `docs/user-guide/ACCESS.md`.
