# ADR-0018 — Organisation isolation: one store and one set of credential files per organisation, the organisation taken from the credential

- **Status:** Accepted (delegated, see ADR-0000; not a GATE, so there is no GATE-LOG entry).
  Implemented: `internal/orgs`, `internal/api` (`api.NewMulti`, `internal/api/org.go`),
  `emserver --orgs`, `emctl orgs check`, the web app's organisation switcher.
- **Date:** 2026-12-16
- **Requirements:** PRD F-ADM-06 ("Multi-organisation isolation", Must, M7) and FR-ADM-04
  ("Organisations MUST be isolated: no cross-org reads of packs, subscriptions or audit logs."
  Acceptance: "Multi-tenant authorisation fuzz tests."); NFR-SEC-03 ("Each test tenant isolated;
  one provider identity per tenant per role; least-privilege scopes"); THREAT_MODEL §3.8 row
  "Cross-organisation access; role bypass".
- **Related:** ADR-0010 (authentication), ADR-0013 (authorisation; its Consequences said
  "organisations (FR-ADM-04): one store, one organisation"), ADR-0012 (pack builder; write
  endpoints wait on the audit log), ADR-0014 (one scheduler process per store).

## Context
- `emserver` serves one run store. Its API tokens, roles file and auditor grants file belong to
  that store. A provider of EvidenceMesh to several customers (the SaaS of ADR-0006) today needs
  one `emserver` per customer: one port or host name, one OIDC client registration and redirect
  URL, one process each.
- FR-ADM-04 asks that no organisation can read another's packs, subscriptions or audit logs.
  Everything an organisation owns already lives in its run store or next to it: runs and packs,
  the ledger, the alert outbox and delivery history (subscriptions), the change watcher's link
  log, the store's `keys/` directory. The audit log is not built (FR-ADM-03).
- Write endpoints do not exist and still wait on the audit log (ADR-0013). This ADR adds none.

## Options

**How the server knows a request's organisation**

| Option | For | Against |
|---|---|---|
| A. One `emserver` per organisation (works today) | Isolation by the operating system: separate processes, possibly separate users | One OIDC redirect URL, host name and process each; a person in two organisations signs in twice; no switcher |
| B. Organisation in every path (`/api/v1/orgs/{org}/runs`) | Explicit; caches and logs see it | A client-supplied value: every route must still check it against the credential, and one forgotten check leaks; every route, the OpenAPI document and the web app change |
| C. Organisation from the `Host` header (one sub-domain each) | Natural for SaaS; the `__Host-` cookie is per host | Client-supplied as well; wildcard DNS and certificates; the OIDC redirect URL differs per host |
| **D. Organisation from the credential: each organisation has its own store and credential files, and the server resolves the organisation from the file that holds the credential** | No route takes an organisation, so no route can be given the wrong one; routes, the OpenAPI paths and the web app's calls stay as they are | A credential works in one organisation only; a person in two organisations switches by signing in again |

D is chosen. A stays supported (a single-store `emserver` is unchanged) for operators who want
process isolation.

## Decision

### 1. One configuration file names the organisations
`emserver --orgs FILE` replaces `--store` and the per-store flags (`--key`, `--tsa-root`,
`--key-history`, `--watch-dir`, `--api-tokens`, `--roles`, `--auditor-grants`); giving both is a
usage error. Strict JSON (unknown fields refused, at most 1 MiB, `internal/orgs`):

```json
{"version": 1, "organisations": [
  {"id": "acme", "name": "Acme Forensics", "store": "acme/store",
   "apiTokens": "acme/tokens.jsonl", "roles": "acme/roles.json", "auditorGrants": "acme/grants.jsonl",
   "watchDir": "acme/watch", "keys": ["acme/root-key.pub.pem"], "tsaRoots": [], "keyHistory": ""}
]}
```

- `id`: `[a-z0-9][a-z0-9-]{0,62}`, unique. `name`: 1–100 printable characters, unique.
- `store` is required; every other field is optional and means what the flag of the same name
  means for one store. Relative paths are relative to the configuration file's directory.
- **Nothing an organisation reads may belong to another.** Stores, watcher directories, token,
  roles, grants and key-history files must be distinct (compared after cleaning and with
  `os.SameFile`), and no store or watcher directory may lie inside another organisation's. The
  operator-supplied public keys and TSA roots (`keys`, `tsaRoots`) may be shared: they are public
  trust anchors, and EvidenceMesh may sign every organisation's packs with one publisher key.
  Each store's own `keys/` directory (the default trust material) is per organisation by
  construction.
- An API token or grant token hash may not appear in two organisations' files (checked at
  start). An organisation must have at least one way in: a roles file (with OIDC), a token file
  or a grants file.
- `emctl orgs check --config FILE` runs the same checks without starting a server.

### 2. Isolation by construction in the server
- `api.NewMulti` builds **one handler set per organisation** at start. Each closes over its own
  store, trust material, watcher directory, credential files and verified-ledger cache, and holds
  no reference to any other organisation. Handlers are the same code as for one store.
- **No route takes an organisation.** The front of the server authenticates the request, takes
  the organisation from the credential (§3), and hands the request to that organisation's
  handlers. Every route's strict query check refuses an `org` parameter (400); no header is read.
- Defence in depth: each organisation's permission check refuses (500, logged) an identity whose
  organisation is not its own, so a dispatch bug fails closed.
- Public routes (`health`, `openapi.yaml`, `/auth/*`) and the web app's files carry no
  organisation data and stay public.
- With `--orgs`, authentication is required: no credential method at all, or
  `--no-auth-behind-proxy`, is a usage error, because a proxy cannot tell us the organisation
  through a channel we trust.
- Log lines of an organisation's handlers carry `org=<id>`.

### 3. How each credential binds to exactly one organisation
- **API token (`emt_`)** and **grant token (`ema_`):** the presented token's hash is looked up in
  every organisation's file. Found in exactly one: that organisation. Found (valid, expired or
  revoked) in more than one: refused with 401 and logged as an error, never resolved to either.
  A broken file in one organisation refuses that organisation's tokens only.
- **Session:** bound at sign-in to one organisation, recorded server-side in the session; the
  cookie carries no organisation. `GET /auth/login?org=<id>` asks for one; the callback binds it
  only when that organisation's roles file names the person (any role). Without `org`, the first
  organisation in the file that names the person is chosen. A person named by none, or an
  unknown or foreign `org`, gets the same "Not allowed" page (no enumeration of organisations).
  In multi-organisation mode **membership is explicit**: without a roles file, an organisation
  admits no session (the single-store default "every allowed person can read" does not apply).
  The OIDC allow-list still decides who may sign in at all.
- **Switching** is a new sign-in (`/auth/login?org=B`), which ends the browser's earlier session
  (ADR-0010: one browser, one session).
- **Person grants** (External Auditor) are read from the session's organisation's grants file
  only.

### 4. `/me` and the web app
- In multi-organisation mode `GET /api/v1/me` adds `organisation` (`{id, name}`) for every
  caller and, for a session, `organisations`: the organisations whose roles files name the
  person (re-read per request). Single-store mode omits both, so its answer is unchanged.
- The web app shows the organisation's name in the header. When `organisations` has more than
  one entry it offers a select; choosing one navigates to `/auth/login?org=<id>&next=/`, a full
  page load that also drops every cached answer of the previous organisation.

### 5. Backwards compatibility
`emserver --store DIR` with the existing flags builds exactly one organisation with the internal
ID `default`, and behaves as before: same routes, same `/me`, same defaults (no roles file:
every allowed person reads; loopback with no authentication: `read`). `api.New` is unchanged.

## Consequences
- **Gained (THREAT_MODEL §3.8d):** a credential of organisation A cannot name organisation B's
  data at all: B's store is not reachable from A's handlers, and no request field selects an
  organisation. Tests iterate the route table and show that A's credential answers exactly what a
  single-store server over A's store answers, and never anything from B (also as a Go fuzz test,
  FR-ADM-04's acceptance).
- **Shared, not isolated:** the process and its memory, the OIDC client and allow-list, the
  session and pending-login limits, the verification slots (`MaxConcurrentVerify`), the log
  stream and the operating-system user that reads every store. A heavy organisation can slow the
  others (availability); separate processes (option A) remain the answer where that matters.
- **Not built:** organisation administration over HTTP (a write), per-organisation OIDC issuers
  or allow-lists, the audit log per organisation (FR-ADM-03, waits on the founder), and the
  scheduler: `emctl schedule` already runs per store, so each organisation's store gets its own
  scheduler process (ADR-0014).

## References
- PRD `docs/product/02-PRD.md` §8 (F-ADM-06), §9.11 (FR-ADM-04), §10 (NFR-SEC-03).
- ADR-0010, ADR-0013, `docs/architecture/API.md` ("Organisations"),
  `docs/user-guide/ACCESS.md` ("Several organisations on one server").
