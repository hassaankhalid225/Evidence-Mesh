# ADR-0021 — Tamper-evident audit log: RFC 6962 Merkle tree over the entries, tree heads signed on demand

- **Status:** Accepted, **provisional**. Decided under the founder's delegation (ADR-0000; GATE-LOG
  entry "Audit log mechanism and IP posture", 2026-12-18), **pending the founder's patent-attorney
  review before public launch**. See "Founder must re-check" and "How to reverse" below.
- **Date:** 2026-12-18
- **Milestone:** M7 (admin).
- **Requirements:** PRD F-ADM-05 / FR-ADM-03 (tamper-evident, append-only log of every user and
  API action: who, what, when, from where, result; "Audit export verifies; deleting or editing an
  entry is detectable"), FR-ADM-04 (no cross-organisation reads of audit logs), F-ADM-08 /
  FR-ADM-05 ("audit entries for every view" by an External Auditor), RBAC matrix row "View/export
  audit log".
- **Related:** ADR-0004 (DSSE + Ed25519), ADR-0005 (RFC 8785 canonical JSON), ADR-0007 (key
  history), ADR-0010 (authentication), ADR-0013 (authorisation, `audit:read`), ADR-0018
  (organisation isolation), ADR-0020 (KMS signer); `docs/research/05-ip.md` (design-around 1,
  US8510566B1); THREAT_MODEL R-rows on repudiation.

## Context

FR-ADM-03 has waited since the PRD on one thing: its text says "Mechanism chosen in an ADR with
patent-attorney input (05 design-around 1)". `docs/research/05-ip.md` flags **US8510566B1** (EMC,
"Authentic time-stamping for archival storage") as **medium–high** risk: its claim 1, as summarised
there, covers *periodically appending a hash representing a document to a data structure and, at
pre-established intervals, creating a constant-size digest ("commitment")*. A naive audit log —
append every request, commit a digest every N minutes, chain the digests — is close to that
pattern. 05-ip.md also notes the patent's **12th-year maintenance fee was not visible** (due around
February 2025), so it may have lapsed; that is **UNVERIFIED** and is the first thing the attorney
should check.

No patent attorney has been consulted yet (STATUS, "Next steps"). The founder delegated the
decision so the work is not blocked; this ADR records what was decided and how to undo it.

## Decision

### 1. What is recorded

One **entry** per API request and per sign-in event, in the log of the organisation the credential
belongs to (ADR-0018). Fields (`internal/auditlog/entry.go`, OpenAPI `AuditEntry`):

| Field | Content |
|---|---|
| who | `authMethod` (`none`, `session`, `token`, `grant`), `subject` (OIDC `sub`, `token:<name>`, `grant:<name>`), `email` (sessions), `role`, `org` |
| what | `action` (from the route table, e.g. `run.read`, `audit.export`, `auth.sign-in`; `request.unmatched` when no route matched), `method`, `route` (the route **template**, e.g. `/api/v1/runs/{runId}`), `resources` (only `runId` from the path; `(invalid)` when it is not of the run ID form) |
| when | `time`, RFC 3339 UTC with milliseconds, the server's clock |
| from where | `clientIp`: the TCP peer address only (no `X-Forwarded-For` / `Forwarded`: a client controls those); `userAgent`: printable ASCII, credential-like runs (`emt_…`, `ema_…`, `Bearer …`, `Basic …`, long base64-like runs) replaced by `[redacted]`, truncated to 200 characters |
| result | `status` (HTTP), `outcome` (`ok`, `unauthenticated`, `denied`, `not-found`, `rate-limited`, `client-error`, `error`; `started` for a fail-closed pre-entry; `refused` / `failed` for sign-in); `reason` (added 2026-12-18, ADR-0025: the category of a refused or failed SAML sign-in, `^[a-z][a-z0-9-]{0,31}$`, omitted when empty so earlier entries' canonical JSON and leaves are unchanged) |
| correlation | `requestId` (the `X-Request-Id` the response carries) |

**Never recorded: request bodies, query strings, cookies, tokens, other headers or secrets.**
Query-string identifiers (a drift issue's `stream` and `signature`, a week, a delivery ID) are
therefore not in the log; only the path's run ID is. This is a deliberate trade: the query string
is where a client can put anything, and a log that never stores it cannot leak it. Tests:
`TestAuditNoSecrets` (a table of requests with secrets in the query, path, `Authorization`,
`Cookie`, `X-Api-Key`, `Forwarded`, user agent), `FuzzAuditNoSecrets` (a marker anywhere a client
controls never reaches an entry), `FuzzSanitizeUserAgent`.

Refused requests are recorded: 401 (with the route it would have matched), 403 (permission, grant
scope, Host check `request.host-refused`), 404 / 405, 429. Sign-in (success, `refused` by the
allow-list or roles, `failed` flow) and sign-out are recorded with who tried. **Not recorded:** the
health check (no data, no identity; polled by load balancers) and the web app's static files.

**Which log.** An authenticated request goes to its organisation's log. A request with no or a bad
credential, and a failed sign-in, belong to no organisation: on a single-store server they go to
its only log; on a multi-organisation server to a separate **server log** (organisation `_server`),
which no API route serves (operators read it with `emctl audit export --org _server`). Each
organisation's audit view therefore shows its own entries only (FR-ADM-04; `TestAuditMultiOrg`,
`TestOrgIsolationRouteTable`).

### 2. Tamper evidence: an RFC 6962 Merkle tree over the entries

- Each entry's **RFC 8785 canonical JSON** is one leaf. The log's state is the RFC 6962 Merkle Tree
  Hash over all leaves in order: leaf `SHA-256(0x00 ‖ entry)`, node `SHA-256(0x01 ‖ left ‖ right)`
  (RFC 6962 §2.1; RFC 9162 §2.1), reusing `internal/merkle`, which already backs run manifests.
- **Tree heads are signed on demand only**: when someone exports the log
  (`GET /api/v1/audit/export`, `emctl audit export`), asks for a head (`emctl audit head`) — and an
  auditor's view is itself recorded. A tree head is `{organisation, treeSize, rootHash, issuedAt}`
  in a DSSE envelope (payload type `application/vnd.evidencemesh.audit-tree-head+json; version=1`)
  signed with `evidence.Signer` (a file key or AWS KMS, ADR-0020).
- **No fixed-interval commitments, no scheduler that commits digests, no stored chain of digests,
  no genesis-anchored multi-level interval chains, no blockchain.** The server stores entries only;
  nothing is signed or stored unless someone asks.
- **Inclusion proofs** (RFC 9162 §2.1.3) for every entry and **consistency proofs** (RFC 6962
  §2.1.2 `SUBPROOF` to build, RFC 9162 §2.1.4.2 to verify) between two tree heads. The consistency
  code is checked against the 98 consistency probes of the transparency-dev/merkle reference
  implementation (Apache-2.0, commit `1a05e8a571bd41516cd295e8c57ac96c632a7e94`, accessed
  2026-12-18; `internal/merkle/testdata/`).

**What a verifier detects** (`emverify audit`, checks A01–A07, `internal/auditlog/verify.go`):

| Change to the log | Caught by |
|---|---|
| an entry edited, removed, added or reordered inside an export | A05 (recomputed root ≠ signed root), A02 (`seq` ≠ position) |
| a truncated export | A05 (size ≠ signed size) |
| an export signed by another key, or a key outside its validity | A03, A04 (with `--key-history`) |
| an entry covered by an **earlier** export or head edited, removed or reordered, or the log rebuilt | A07 with `--previous` (RFC 6962 consistency proof fails) |
| an organisation's export presented as another's | A01/A03 (organisation is signed) |

### 3. Storage

`auditlog.Store` with three backends and one conformance suite (`audittest.Run`):

- **File** (`emserver --audit-log FILE`; each organisation's `auditLog` in the organisations file):
  JSON Lines, one canonical entry per line, opened `O_APPEND`, `fsync` after each entry, writers
  serialised by `internal/filelock`. At open the whole file is read back and checked; a file that
  shrank, a torn last line or a malformed entry stops emserver from starting.
- **PostgreSQL** (`--audit-dsn-env NAME`): table `audit_log(org, seq, …, entry)`, primary key
  `(org, seq)`, `seq` assigned under a per-organisation advisory transaction lock, and triggers that
  refuse `UPDATE`, `DELETE` and `TRUNCATE`. Migrated with the shared `schema_version` table.
- **Memory** (default; 100,000 entries, then every request is refused): emserver warns at start.

The triggers and file mode are **not** the tamper evidence: a database owner can disable a trigger
and a file owner can rewrite a file. The tamper evidence is the Merkle tree plus a signed head held
by someone else (`TestPostgresAppendOnly` disables the triggers, edits a row, and shows A07 catching
it).

### 4. Failure behaviour (fail closed where it matters)

- Every entry is written **after** the response is complete (deferred in `serveHTTP`), with its own
  10-second context, so writing it can never change or leak into a response.
- **Fail-closed routes** — every method other than GET/HEAD, and the audit routes themselves —
  write a `started` entry **before** the handler runs. If that write fails, the request is refused
  with **503** `audit-unavailable` and the handler never runs. (Today the API has no write
  endpoints; this is the rule they will inherit.)
- **Reads** whose entry cannot be written are served (the response is already gone) and the
  failure is logged as an error with the request ID. Rationale: an audit outage must not take the
  read-only dashboard down; the gap is visible in the server log, and a later export shows exactly
  which requests are on record.
- **Sign-out is never refused**: ending a session must always work.

### 5. Read API and who may read

- `GET /api/v1/audit` — newest first, filters `subject` (exact), `action` (exact or prefix ending
  `.`), `outcome`, `from` / `to` (RFC 3339), cursor paging (`limit` 1–500).
- `GET /api/v1/audit/export` — every entry plus a tree head signed now and the key ID; 503 when no
  `--audit-key` / `--audit-kms-key` is configured.
- Permission `audit:read` (ADR-0013): Owner, Admin, Quality Reviewer (PRD matrix), **and an External
  Auditor grant created with `emctl grants new --audit-log`** (F-ADM-08: an auditor may need to see
  who accessed the evidence). The PRD matrix said "—" for External Auditor; the grant is an explicit,
  time-boxed opt-in by someone with `auditors:grant`, and the matrix row is updated to say so. API
  tokens never get `audit:read`. Every view and export is itself an entry.
- Web app: "Audit log" under Help and settings, offered only with `audit:read`.

### 6. Time

`issuedAt` and entry times are the server's clock. The head is **not** RFC 3161 time-stamped: a
signed head proves what the log held when it was signed according to the signer, not according to
an independent clock. Packs keep their RFC 3161 tokens; audit heads do not need one to detect
edits, and adding one per head is easy later (the same `evidence.Timestamper`).

## Why this follows design-around 1

05-ip.md design-around 1 says, for signed manifests: build a **self-contained** Merkle tree; **do
not keep a standing server-side data structure that hashes are periodically appended to and
committed at fixed intervals; do not build genesis-anchored multi-level interval chains; if a
cross-run log is wanted, use an existing transparency-log design (RFC 6962 / Sigstore) and document
it as the prior-art design; keep a design note citing the lineage.** This decision:

1. Uses the **published RFC 6962 / RFC 9162 Merkle tree and proofs** unchanged, rather than a custom
   scheme; the code follows the RFC algorithms and is checked against an independent reference
   implementation's test vectors.
2. Makes **no commitment at pre-established intervals**: a head exists only when a person or an
   operator command asks for one; there is no timer, no scheduler, no stored series of commitments.
3. Builds **no chain of digests and no genesis anchor**: two heads are related only by an RFC 6962
   consistency proof computed from the entries when a verifier asks.
4. Uses **no blockchain or distributed ledger** (design-around 2).
5. Is this design note, with the lineage below.

It does keep entries in an append-only structure and computes a digest over them — that is what any
tamper-evident log does, and it is exactly what the cited prior art describes. Whether that alone
reads on any live claim is a legal question this ADR cannot answer.

## Lineage (prior art)

| Work | Citation | Verified |
|---|---|---|
| RFC 6962, *Certificate Transparency*, B. Laurie, A. Langley, E. Kasper, June 2013 (Experimental) — Merkle Tree Hash §2.1, audit paths §2.1.1, consistency proofs §2.1.2, signed tree heads §3.5 | https://www.rfc-editor.org/rfc/rfc6962 | Fetched from rfc-editor.org 2026-12-18; title, date, sections and hash formulas checked. |
| RFC 9162, *Certificate Transparency Version 2.0*, B. Laurie, E. Messeri, R. Stradling, December 2021 (Experimental; obsoletes RFC 6962) — inclusion proof verification §2.1.3.2, consistency verification §2.1.4.2 | https://www.rfc-editor.org/rfc/rfc9162 | Fetched from rfc-editor.org 2026-12-18; header and sections checked. |
| S. Haber, W. S. Stornetta, "How to time-stamp a digital document", *Journal of Cryptology*, 1991 | as listed in `docs/research/05-ip.md` | **UNVERIFIED** (05-ip.md cites it from general knowledge; not fetched). |
| D. Bayer, S. Haber, W. S. Stornetta, "Improving the efficiency and reliability of digital time-stamping" (Merkle-tree aggregation), 1993 | as listed in `docs/research/05-ip.md` | **UNVERIFIED** (same). |
| transparency-dev/merkle (Go reference implementation of RFC 6962 proofs), consistency test probes | https://github.com/transparency-dev/merkle, commit `1a05e8a571bd41516cd295e8c57ac96c632a7e94` | Cloned 2026-12-18; probes copied with attribution (Apache-2.0). |

## Residual IP risk

- **US8510566B1** may still be in force (fee status UNVERIFIED). Its independent claims, as
  summarised in 05-ip.md, also cover *verifying existence by checking a server proof against a
  commitment for time T obtained from a trusted medium*. A signed tree head held by an auditor and
  later checked with a consistency proof is functionally near that description even without
  interval commitments. 05-ip.md itself notes validity is doubtful in view of Haber–Stornetta and
  Bayer–Haber–Stornetta; that is an opinion for counsel, not a conclusion here.
- **Guardtime KSI** hash-tree time-stamping patents (US 8,719,576 and family) were not opened
  (05-ip.md); this design does not use calendar-style aggregation, but that has not been checked
  by anyone qualified.
- Other patents may exist that no search here found. **This ADR is not a freedom-to-operate
  opinion.** Nothing here says the design avoids infringement.

## Founder must re-check with the patent attorney before public launch

1. The legal status of US8510566B1 (12th-year maintenance fee, expiry) and, if in force, whether
   on-demand signed heads plus consistency proofs over an append-only entry store read on any claim.
2. Whether Guardtime's KSI family (US 8,719,576 and related) is in force and relevant.
3. Whether the "who / what / when / from where" fields are enough for the customers' audit
   expectations, and whether recording client IP and e-mail needs a privacy notice (NFR-PRIV-02;
   see `docs/legal/OPEN_QUESTIONS.md` item 30 on erasure versus an append-only log).
4. Until then, keep the server's README and marketing silent on "tamper-proof"; say
   "tamper-evident" only, and never "court-approved" or "admissible".

## How to reverse

The mechanism is confined to three places; entries, routes, permissions and the web page do not
depend on it.

- **Drop the Merkle tree and signed heads** (if counsel says so): remove `Log.SignedHead`,
  `Log.Export`'s tree head, `GET /api/v1/audit/export`, `emctl audit head|consistency` and
  `emverify audit`; keep the append-only stores, the recording middleware and the list API. The log
  is then an ordinary append-only audit trail (still fail-closed, still org-isolated); the PRD
  acceptance "deleting or editing an entry is detectable" would then rest on the PostgreSQL
  triggers and operating-system controls only, and the PRD row must say so.
- **Replace it with a third-party transparency log** (05-ip.md design-around 1, last bullet): submit
  each export's root to Sigstore Rekor (or another RFC 6962 log) instead of signing heads locally.
  The leaf format (canonical entry JSON) and the tree are unchanged, so existing exports stay
  verifiable with the current `emverify audit`.
- **Licence**: if a licence is needed, nothing in the log format changes.
- Existing log files and `audit_log` rows remain readable by any of the above: the stores do not
  depend on how heads are made.

## Consequences

- Positive: FR-ADM-03's acceptance is met and tested (`emverify audit` detects edited, deleted,
  reordered and truncated exports and, with `--previous`, any change to what an earlier export
  covered). External Auditor views are recorded (FR-ADM-05). No new dependency.
- Negative: the default in-memory log loses everything on restart (warning at start; production
  must set `--audit-log` or `--audit-dsn-env`). Read failures are served unrecorded (logged).
  Query-string identifiers are not recorded. The append-only design conflicts with data-subject
  erasure requests (legal question 30). Detecting a rewritten log needs an earlier head or export
  kept by someone other than the server's operator — the log is tamper-**evident**, not
  tamper-proof.
