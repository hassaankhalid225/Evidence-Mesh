# ADR-0024 — Server-side pack generation: asynchronous jobs, an operator-named signing key, fail-closed audit

- **Status:** Accepted (delegated, see ADR-0000; not a GATE, so there is no GATE-LOG entry).
  Implemented 2026-12-18 as **ADR-0012 slice 2**: `internal/api/packjobs.go`,
  `internal/api/idempotency.go`, `cmd/emserver/pack.go` (`--pack-key`, `--kms-key`,
  `--pack-tsa-url`, `--pack-workers`, `--pack-max-jobs`, `--pack-max-bytes`, `--pack-retention`),
  the web app's "Generate pack" (`web/src/routes/Packs.tsx`), `emctl schedule --kms-key` and
  `emctl keys retire-file-key` (§8). KMS paths are tested **only against the contract fake**
  (`internal/kmssign/kmsfake`); there is still no AWS account (ADR-0020 "Not verified").
- **Date:** 2026-12-18
- **Requirements:** PRD UJ-4 steps 4–6, F-WEB-04 / FR-WEB-04, FR-EVD-05, FR-EVD-07, FR-EVD-10,
  FR-EVD-11, FR-API-03 (idempotency), FR-API-04 (scopes), FR-ADM-02 (RBAC), FR-ADM-03 (audit log),
  NFR-PERF-01 (minutes allowed for a pack); THREAT_MODEL §3.8, §3.8b, R5, R6.
- **Related:** ADR-0002 (job queue), ADR-0006 (production keys in a KMS), ADR-0007 (key history),
  ADR-0008 (digest statement), ADR-0012 (pack builder; this ADR answers its slice 2 questions),
  ADR-0013 (authorisation: `pack:generate`), ADR-0018 (organisations), ADR-0020 (AWS KMS signer),
  ADR-0021 (audit log, **provisional**: patent-attorney review pending), ADR-0023 (write API:
  CSRF, `Idempotency-Key`, `If-Match`; written in parallel, see §6).

## Context

ADR-0012 slice 1 gave the web app a read-only preview of a period Validation Evidence Pack and the
exact `emctl bundle` command to build it on a machine that holds the key. Slice 2 — building,
signing, time-stamping and offering the pack from the server — waited on prerequisites that now
exist: token scopes and roles (ADR-0013, `pack:generate`), a KMS signer (ADR-0020) and a
tamper-evident audit log (ADR-0021, provisional). ADR-0012 listed eight open questions; this ADR
answers questions 1 (write endpoints), 4 (audit), 5 (signer custody) and 6 (time-stamping), and
records what is still open.

Building a month's pack copies every run pack of the period, signs, time-stamps and verifies:
seconds to minutes (NFR-PERF-01 allows minutes). That is too long for one HTTP request behind a
proxy, and a browser that reloads must not start a second pack.

## Options

| Option | For | Against |
|---|---|---|
| A. Synchronous `POST` that returns the ZIP | One request | Proxy and browser time-outs on large periods; a retried request builds a second pack; no progress, no cancel |
| **B. Asynchronous job resource: `POST` → `202` + `Location`, `GET` the state, `GET …/download`, `DELETE` to cancel** | Standard HTTP pattern (RFC 9110 §15.3.3); progress and cancel; retries are safe with an idempotency key; the result is stored once and served many times | Job state to persist, a restart to handle, retention to enforce |
| C. Jobs in the ADR-0002 Postgres queue with a separate signing worker | The web-facing process holds no key | No Postgres deployment exists yet; a second process and protocol to build and secure. Kept as the later step (see "Not decided") |
| D. The browser sends the key, or signs locally | Server holds no key | A key in a request or in a browser is exactly what ADR-0006 forbids; refused outright |

## Decision

### 1. Routes (async jobs)

| Route | Permission | What it does |
|---|---|---|
| `POST /api/v1/packs/jobs` | `pack:generate` | Create a job: `{"kind":"period-pack","from","to"[,"streams"]}` or `{"kind":"run-pack","runId"}`. **`202 Accepted`**, `Location: /api/v1/packs/jobs/{jobId}`, the job as JSON. |
| `GET /api/v1/packs/jobs/{jobId}` | `pack:generate` | The job: state (`queued`, `running`, `succeeded`, `failed`, `cancelled`), current step and `stepsDone`/`stepsTotal`, times, creator, request, error or result. |
| `GET /api/v1/packs/jobs/{jobId}/download` | `pack:generate` | The result ZIP, once `succeeded` (`409 job-not-finished` before). Same `ETag`, `Repr-Digest` and `Content-Disposition` as every download. |
| `DELETE /api/v1/packs/jobs/{jobId}` | `pack:generate` | Cancel a queued or running job (`409 job-finished` after it finished). |

- **Kinds.** `period-pack` builds, signs, time-stamps, archives and verifies a period pack
  (steps `checking`, `building`, `archiving`, `verifying`, `done`) with exactly
  `emctl bundle`'s selection (`bundle.Select`): same period rules as the preview (RFC 3339, whole
  seconds, both ends inclusive), same `streams`, and no parameter that removes a run (FR-EVD-07;
  an unknown field is `400` with the "no run can be excluded" detail). `run-pack` exports one
  run's already signed evidence pack as a ZIP (`checking`, `reading`, `verifying`, `archiving`,
  `done`); it signs nothing.
- **Request checks before `202`.** The body must be `application/json` (`415` otherwise), at most
  64 KiB, one object, no unknown field. The selection is checked against the verified ledger at
  once: an unknown stream is `400`, an empty selection `409`, an unknown run `404`, and for a
  period pack a server that cannot sign now is `503 signing-unavailable` (§2). A client learns at
  once what the job would fail on.
- **Job ID** `job_` + 24 random hex digits (96 bits, `crypto/rand`): shorter than the 32-character
  identifier runs that the audit log redacts (ADR-0021), so the audit entry can name the job.
- **Bundle ID** of a generated period pack: `bundle_` + the first 32 hex digits of
  SHA-256(`"evidencemesh pack job\x00"` ‖ jobId). It is derived, so a rebuild of the same job
  gives the same bundle ID (§5); the file is `<bundleId>.zip` (`<runId>.zip` for a run pack).
- **Every period pack is verified before it is offered.** The worker reads the finished ZIP back
  with `packzip.Read` and runs `bundle.VerifyFS` with the server's trust inputs (root key, key
  history, TSA roots). A pack that fails any check is never published: the job fails with
  `pack-not-verified` and names the failed checks. The bytes served are the bytes that verified.
- **The result says how to check it.** `result.verify.command` is the exact
  `emverify --key "$EM_PUBLISHER_KEY" --tsa-root "$EM_TSA_ROOT" <file>`, with the two variables
  explained; the note says to obtain both independently of the server. `wording` repeats that the
  result is validation evidence, not a statement that any method is valid.
- **Web app** (FR-WEB-04): on the preview, callers with `pack:generate` see "Generate pack"
  (disabled while the preview lists blockers). The page polls the job once a second, shows the
  step as a progress bar with text, offers Cancel, then the download link, the SHA-256, the
  signing key ID and the `emverify` command. Callers without the permission see why, and the
  `emctl bundle` command still works for them.

### 2. Where the signing key lives

- **The operator names the key; it is never taken from a request.** `emserver --pack-key FILE`
  (an Ed25519 PEM, as `emctl keys` writes) or `emserver --kms-key KEY` (AWS KMS Ed25519 via
  `internal/kmssign`, ADR-0020: key ID, ARN or alias; credentials only from the AWS SDK's default
  chain). The two are **mutually exclusive** (start refused). There is **no default**: the server
  does not pick up `keys/signing-key.pem` from the store on its own. No request field, header or
  upload can supply or choose a key.
- **Without a key**, `emserver` logs a warning at start and a period-pack create answers
  `503 signing-unavailable`, whose detail names `--pack-key` / `--kms-key` and says the preview
  and its `emctl bundle` command still work. Run-pack exports need no key.
- **The key must be valid now in the store's key history** (ADR-0007), checked on every create
  and again when the job runs, as `emctl bundle` does: the history must verify, its root must be
  the trusted publisher key, and `ValidAt(keyID, now)` must hold. A key not in the history, an
  alias now pointing at another KMS key, a retired or a revoked key: `503 signing-unavailable`
  before anything is signed (`TestPackJobSigning` covers no key, a key the history does not hold
  and no TSA; retired and revoked keys go through the same `ValidAt` check as `emctl bundle`).
- **Production: KMS, not a file.** ADR-0006 keeps production keys out of network-facing hosts;
  `--pack-key` is for development, tests and the E2E suite. With `--kms-key` the process holds
  only the IAM permission of ADR-0020 (`kms:Sign` with `ED25519_SHA_512` + `RAW` and
  `kms:GetPublicKey`, one key): a compromised server can sign while it runs, but cannot take the
  key away. Every signature it makes is in the audit log (§4) and bound to a job.
- **Time-stamping.** `--pack-tsa-url URL` names an RFC 3161 TSA (http or https, 30-second
  timeout). Without it the store's development TSA (`keys/dev-tsa-*.pem`) is used when present,
  as `emctl bundle` does; with neither, `503`. A TSA failure fails the job (closed: no unsigned or
  unstamped pack is ever published); the client creates a new job to retry. With a real TSA the
  operator also gives its root with `--tsa-root`, so the server's own verification passes.
  Which production TSA is still a founder decision (ADR-0012 question 6).
- **One key per server.** With `--orgs` (ADR-0018) the same pack key serves every organisation,
  and it signs only for organisations whose key history holds it (others get `503`). A key per
  organisation is not built (see "Not decided").

### 3. Concurrency, limits, retention and cancel

| Limit | Flag | Default | Over it |
|---|---|---|---|
| Jobs running at once, whole server | `--pack-workers` | 2 (at most 64) | Jobs wait in `queued` |
| Jobs queued or running, per organisation | `--pack-max-jobs` | 4 | `429 too-many-jobs`, `Retry-After: 60` |
| Jobs kept, per organisation | — | 200 | `429 too-many-jobs` |
| Result and evidence read, per job | `--pack-max-bytes` | 512 MiB, capped at what `emverify` reads from a ZIP (`packzip.MaxTotalBytes`) | Job fails `pack-too-large` (sized before anything is copied) |
| Retention after a job finished | `--pack-retention` | 7 days | Record and result deleted; `404` |

- **Persistence.** Each job is `<store>/jobs/<jobId>/job.json` (rewritten atomically: temporary
  file, `fsync`, rename) plus, once succeeded, its result file. The result is written to
  `.result.tmp`, synced, and renamed into place under the records lock in the same step that
  records success, so a reader never sees a partial result. The download re-checks the stored
  file's SHA-256 against the record and refuses to serve a changed file.
- **Cancel.** `DELETE` records `cancelled` at once and cancels the job's context; `bundle.Build`
  checks the context between runs, and the worker removes its work directory and temporary
  result. A cancel racing with success is decided under the records lock: whichever is recorded
  first wins, and a cancelled job's result file is removed.
- **One job runner per store.** The process that owns `<store>/jobs/.lock` (an exclusive
  `filelock`) runs and cancels jobs; another `emserver` over the same store can list them and
  serve their results, and answers `503 jobs-unavailable` to create and cancel. Only a server
  with a pack key takes the lock at start, so a read-only server started first does not stop the
  signing server from generating (`TestPackJobReaderStartsFirst`); a server without a key takes it
  only when asked to create a run-pack export or to cancel a job while the lock is free.
- **Restart.** A job is never resumed half-way: a resumed build could not show that it read the
  ledger once. When the owner starts (or first takes the lock), every job left `queued` or
  `running` is marked `failed` with `job-interrupted`, and its partial files are removed;
  `Server.Close` (on SIGTERM) does the same for jobs still running (`TestPackJobRestart`).
- **Expiry** is enforced on every read (an expired job is `404` even before it is deleted);
  only the owner deletes.

### 4. Permissions and audit

- **All four routes declare `pack:generate`** (ADR-0013 §7): Owner, Admin and Quality Reviewer,
  and API tokens created with `--scope pack:generate`. Analyst, Viewer, External Auditor grants,
  read-only tokens, and every unauthenticated or loopback caller get `403`
  (`TestPackJobPermissions`). Reading a job and downloading its result need the same permission
  as creating it: a generated pack is not opened by an auditor grant (grants of stored period
  packs are future work, ADR-0013 §4).
- **Audit (ADR-0021).** Every request to these routes is an audit entry with its action:
  `packs.job-create`, `packs.job-read`, `packs.job-cancel`, `packs.job-download`. Create and
  cancel are **fail-closed**: their "started" entry is written before the handler runs, and if the
  audit log cannot record it the request is refused (`503 audit-unavailable`) and no job is
  created. The create's entry names the new job (`jobId`, a server-made value); downloads name it
  from the path. No request body, key or token is ever recorded. ADR-0021 is **provisional**
  pending the founder's patent-attorney review; if its mechanism changes, these entries move with
  it. Without `--audit-log` the log is in memory (emserver warns at start): operators who
  generate packs should give a log file.
- **Who made it.** The job record keeps the creator's authentication method and subject (token
  name or OIDC subject), shown on the job and in the web app.
- **Organisations** (ADR-0018): jobs live in the organisation's own store; another organisation's
  job ID is `404` (`TestOrgPackJobIsolation`).

### 5. Determinism

- **Inputs fixed at create:** the normalised request (sorted streams, UTC whole-second bounds),
  the job's creation time (used as the pack's build time), the bundle ID derived from the job ID,
  and the signing key. The ZIP writer (`packzip`) is deterministic: fixed entry order, fixed
  timestamps and modes.
- **What still differs between two builds of the same job:** only `bundle.tsr`, the RFC 3161
  token over the index (RFC 3161 §2.4.2: `genTime`, `serialNumber` and the TSA's signature differ
  per request). `TestPackJobDeterminism` builds one job twice and checks every other file is
  byte-identical. Ed25519 signatures are deterministic for a given key and message (RFC 8032
  §5.1.6); that AWS KMS's `ED25519_SHA_512` signatures are byte-identical for repeated requests is
  **UNVERIFIED** (no live test) and does not drive any verdict: the verifier checks the signature,
  not its bytes.
- **A download serves stored bytes**, never a rebuild: every download of a job is the same file,
  with the same SHA-256 the job record shows.
- **A later job for the same period can hold more runs.** The selection is read when the job runs;
  runs recorded meanwhile are included (never hidden). `If-Match` (§6) lets the client insist on
  the preview it saw.

### 6. Idempotency, `If-Match` and cross-site requests

- **`Idempotency-Key`** follows draft-ietf-httpapi-idempotency-key-header-09
  (https://datatracker.ietf.org/doc/html/draft-ietf-httpapi-idempotency-key-header, accessed
  2026-12-18):
  - §2.1: the header is an Item Structured Header Field whose value MUST be a String; parsed as an
    RFC 9651 §3.3.3 sf-string (https://www.rfc-editor.org/rfc/rfc9651, accessed 2026-12-18). A
    malformed, repeated, empty or over-255-character key is `400` (the draft's §2.7 uses `400` for a
    missing required key; here the header is optional and `400` is for a malformed one).
  - §2.4 and §5: the server stores a fingerprint of the request (SHA-256 of the normalised
    request's RFC 8785 JSON) and scopes the key to the caller (SHA-256 of authentication method,
    subject and key: the draft's composite key). The same key and request from the same caller
    returns the same job (`202` again, nothing new created or audited as created); the same key
    with a different request is **`422 idempotency-key-reused`** (§2.7).
  - §2.7's `409` for "a retry while the original is still being processed" does not arise: the
    create writes the job record under the records lock before answering, so a retry always finds
    it and is answered with the same job.
  - §2.3 expiry: a key lives as long as its job record (the retention of §3, default 7 days).
  - The web app sends a random key per "Generate pack" click and keeps it across retries.
- **`If-Match`** on a period-pack create carries the preview's `ETag`. The server recomputes the
  preview of the same selection and compares strongly (RFC 9110 §13.1.1,
  https://www.rfc-editor.org/rfc/rfc9110, accessed 2026-12-18; `*` matches): a mismatch is
  **`412 precondition-failed`** — the ledger moved since the person looked at what they approved.
  `If-Match` on a run-pack create is `400`. The web app always sends it.
- **CSRF.** A signed-in person's write (`POST`, `DELETE`) must carry an `Origin` that names this
  server (as `POST /auth/logout` already does; the session cookie is `SameSite=Lax`); otherwise
  `403 origin-not-allowed`. Bearer tokens are not sent by a browser on its own, so they need no
  `Origin`. *Superseded 2026-12-18 by ADR-0023 §1 (token and origin, `csrf-refused`); see
  "Unified with ADR-0023" below.*
- **Unified with ADR-0023 (amended 2026-12-18).** The local helpers (`internal/api/idempotency.go`,
  `checkWriteOrigin`, `checkIfMatch` in `packjobs.go`) are gone; the pack job routes use the write
  API's shared ones (`internal/api/write.go`). Where the two differed, the stricter behaviour was
  kept:
  - **CSRF:** a signed-in person's create or cancel now needs the session's CSRF token
    (`X-CSRF-Token`, from `GET /api/v1/me`) **and** this server's origin (`Origin`, or
    `Sec-Fetch-Site: same-origin`); otherwise `403 csrf-refused` (it was `403
    origin-not-allowed` with an `Origin` check only). The web app sends the token.
  - **Idempotency-Key:** the parser above (strict sf-string) and the caller-scoped hash are now
    the write API's, for every write. Durability is kept: the job record stays the key's stored
    result for the job's retention, across restarts (ADR-0023 §3 "Pack jobs"). A replay now also
    carries `Idempotent-Replayed: true`.
  - **If-Match:** the comparison is the write API's `ifMatchHolds`; it stays optional on a
    period-pack create and `400` on a run-pack create.
  - **Body size:** a create body over 64 KiB is now refused by the write API with `413` before
    the job code reads it (it was `400`).

### 7. Errors

RFC 9457 problem details with these new types: `signing-unavailable` (503), `job-not-finished`
(409), `job-finished` (409), `too-many-jobs` (429), `idempotency-key-reused` (422),
`precondition-failed` (412), `unsupported-media-type` (415), `job-interrupted` (a failed job's
error), `jobs-unavailable` (503). A failed job carries `{type, detail}`; internal errors say only
"see the server log".

### 8. Retiring the file key once signing moved to KMS (ADR-0020 follow-up)

ADR-0020 left the store's file key valid after `emctl keys add-kms`, because no command could
retire it with a KMS-signed event. Both follow-ups are now built:

- **`emctl schedule --kms-key KEY`** signs scheduled runs (and their pack index statements) with
  the KMS key, under the same history check as `emctl bundle --kms-key`.
- **`emctl keys retire-file-key --dir DIR --kms-key KEY [--reason TEXT] [--tsa-url URL]`**
  appends an ordinary ADR-0007 `retire` event for the file key, **signed by the KMS key** and
  time-stamped, so no change to the history format or to either verifier is needed. It:
  1. refuses unless the KMS key may sign now and the file key is in the history and neither
     retired nor revoked;
  2. waits for the next whole second: a key is valid strictly before its `retiredAt`, and RFC 3161
     times are whole seconds, so a run signed earlier in the same second must still verify;
  3. appends the event, re-evaluates the history and confirms the file key's `retiredAt` is set;
  4. moves the private and public key files to `keys/retired/<keyId16>.pem` / `.pub.pem`, so no
     command picks the file key up again (`emctl keys show` works without a file key).
- **Verifier behaviour** (`TestRetiredFileKeyHistoryVerifies`, `TestScheduleKMSAndRetireFileKey`):
  runs and packs signed by the file key before retirement still verify (FR-EVD-11); a pack signed
  by the file key after retirement fails ("after it was retired"); a retire event whose payload is
  edited fails its signature check; a retire event signed by a key the history never added is
  refused by `AppendKeyEvent`.

## Consequences

- UJ-4 steps 4–6 work in the browser: preview, generate, download, verify offline, with an audit
  entry for who generated and who downloaded which pack.
- **The server's trust changes**: a server with `--pack-key` or `--kms-key` can sign in the
  publisher's name. Mitigations: the operator names the key; the key must be valid in the
  history; KMS keeps the private key out of the host; only `pack:generate` callers can trigger it;
  each signature is bound to an audited job; every pack is verified before it is offered; there is
  still no way to leave a run out. THREAT_MODEL §3.8 records the residual.
- The API is no longer read-only. The OpenAPI document lists the four routes, their headers and
  problem types; the contract test checks them.
- Each store gains a `jobs/` directory. It is not part of any pack and is never shipped.
- `emserver` now links `internal/kmssign` (the AWS SDK); `emverify` still does not.

## Not decided (open)

- **A separate signing worker** (ADR-0012 question 5 b; ADR-0002 queue) so the web-facing process
  holds no signing right at all. Worth doing once a Postgres deployment exists.
- **A key per organisation** with `--orgs`.
- **Automatic P10 continuity** against the previous pack of the same streams (ADR-0012 question 1).
- **Periods whose `to` is in the future** are accepted (the pack holds the runs recorded so far,
  and its signed index states the period); whether the server should refuse them is open.
- **HTML/PDF period reports and templates from the server** (ADR-0012 question 7): still
  `emctl report --period` and `emctl templates`.
- **Grants of stored period packs** to External Auditors (ADR-0012 question 8).
- The production TSA (founder decision) and a live KMS test (ADR-0020 "Not verified").
- Legal: signing on a customer's behalf and keeping generated packs on the server
  (`docs/legal/OPEN_QUESTIONS.md` 34–35).

## Tests

- `internal/api/packjobs_test.go`: `TestPackJobLifecycle` (create → progress → download → verify
  offline; audit entries), `TestPackJobRequests` (415/400/404/409, no exclusion),
  `TestPackJobSigning` (no key, a key the history never added, no TSA: 503),
  `TestPackJobPermissions` (roles, scopes, grants, unauthenticated, Origin, fail-closed audit),
  `TestPackJobIdempotency` (replay, 422, per-caller scope, malformed 400), `TestPackJobIfMatch`
  (match, `*`, 412, run-pack 400), `TestPackJobCancel`, `TestPackJobLimits` (429, size cap,
  retention), `TestPackJobRestart`, `TestPackJobReaderStartsFirst`, `TestPackJobDeterminism`,
  `TestOrgPackJobIsolation`; route table, contract, organisation and grant tests updated.
- `cmd/emserver/pack_test.go`: generation with `--pack-key` and with `--kms-key` (kmsfake), no key
  (503, preview works), flag errors.
- `cmd/emverify/generate_test.go`: a server-generated period pack and run-pack ZIP verify with
  `emverify`; a history with a KMS-signed retirement of the file key verifies.
- `cmd/emctl/kms_retire_test.go`: `schedule --kms-key`, `keys retire-file-key`, tampered event.
- `web/src/routes/generate.test.tsx` (vitest) and `web/e2e/generate.spec.ts` (Playwright through
  `scripts/e2e.sh`, with a file key generated in the E2E store and a token scoped
  `read` + `pack:generate`; the downloaded ZIP verifies with `emverify`).

## References

- RFC 9110 HTTP Semantics, §13.1.1 `If-Match`, §15.3.3 `202 Accepted`, §15.5.13 `412`:
  https://www.rfc-editor.org/rfc/rfc9110 (accessed 2026-12-18).
- draft-ietf-httpapi-idempotency-key-header-09, §2.1, §2.3, §2.4, §2.7, §5:
  https://datatracker.ietf.org/doc/html/draft-ietf-httpapi-idempotency-key-header (accessed
  2026-12-18). An Internet-Draft, not an RFC: it may change.
- RFC 9651 Structured Field Values for HTTP, §3.3.3 Strings: https://www.rfc-editor.org/rfc/rfc9651
  (accessed 2026-12-18).
- RFC 8032 EdDSA, §5.1.6 (deterministic Ed25519 signing): https://www.rfc-editor.org/rfc/rfc8032
  (accessed 2026-12-18).
- RFC 3161 Time-Stamp Protocol, §2.4.2 (`TSTInfo`: `serialNumber`, `genTime`):
  https://www.rfc-editor.org/rfc/rfc3161 (accessed 2026-12-18).
- RFC 9457 Problem Details for HTTP APIs: https://www.rfc-editor.org/rfc/rfc9457 (accessed
  2026-12-18).
- `docs/architecture/API.md` ("Pack generation jobs"), `docs/user-guide/PERIOD_PACKS.md`,
  `docs/user-guide/KMS_SIGNING.md`.
