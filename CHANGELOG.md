# Changelog

All notable changes are documented here. Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/);
versioning: [SemVer](https://semver.org/).

## [Unreleased]
### Added
- **Write API and administration endpoints** (ADR-0023; PRD FR-API-03, F-WEB-05, F-WEB-06,
  F-ADM-08, FR-FIX-04). The API's first writes, each audited fail-closed in the ADR-0021 log
  (provisional, OPEN_QUESTIONS 31) with a new optional `change` field: target and SHA-256 of
  its secret-free state before and after, never a body, URL or secret.
  - **Protections:** CSRF synchronizer token for session writes (`csrfToken` in `GET /api/v1/me`,
    sent as `X-CSRF-Token`) plus an own-origin `Origin`/`Sec-Fetch-Site` check (`403
    csrf-refused`); bearer tokens exempt. Optional `Idempotency-Key`
    (draft-ietf-httpapi-idempotency-key-header-09): replay, `422` for another body, `409` in
    flight; 24 h, in memory. JSON bodies only (415), 64 KiB (413), strict decoding.
  - **Alert routes** (`alerts:admin`): `GET`/`POST /api/v1/alerts/routes`,
    `GET`/`PUT`/`DELETE /api/v1/alerts/routes/{name}` (`If-Match` required: 428/412),
    `POST …/{name}/test` (a clearly marked, signed delivery-test alert). Webhook URLs are
    write-only (fingerprint and last four characters); routes may name only
    `EVIDENCEMESH_ALERT_*` environment variables. Stored in the existing YAML routes file,
    written atomically under a file lock (`emserver --alert-routes FILE`, `alertRoutes` per
    organisation, `--alert-allow-loopback-webhooks` for tests).
  - **Auditor grants** (`auditors:grant`): `GET`/`POST /api/v1/grants`,
    `POST /api/v1/grants/{name}/revoke`; a new grant token is shown once (not in a replay).
    `grant.Add`/`Revoke` now take a file lock, so `emctl grants` and the app can write together.
  - **Fixture registry:** `POST /api/v1/fixtures` (`scenarios:request`; 201 new, 200 unchanged,
    `409 immutable`) and `GET /api/v1/fixtures/{name}/{version}`.
  - **Roles view:** `GET /api/v1/admin/roles` (`users:admin`, read only).
  - **Web app:** Settings → Administration (`/admin`, F-WEB-06) with a section per area, each
    shown only with its permission (grants, alert routes, signing keys link, audit log and export
    link, read-only roles view); `/admin/alert-routes` (create, edit with `If-Match`, delete and
    test-send after a confirmation dialog, labelled fields with hints) and `/admin/grants` (new
    grant token shown once with a Copy button, revoke after confirmation). Every write sends the
    session's CSRF token and its own `Idempotency-Key`. Vitest tests per page; a Playwright spec
    (`web/e2e/admin.spec.ts`) drives the alert routes page against a real `emserver` and a local
    receiver that checks the test alert's HMAC, then reads the audit log.
  - No new permission: each route uses the PRD matrix row that already describes it.
  - **One write rule** with the pack jobs of ADR-0024: one `Idempotency-Key` parser (an RFC 9651
    String only; an unquoted key is now `400`) and caller-scoped key, one CSRF rule (the pack job
    create and cancel now also need the session's CSRF token; `403 csrf-refused` replaces their
    `origin-not-allowed`), one `If-Match` comparison. A pack job's record still keeps its key for
    the job's retention, across restarts; a replayed create now carries `Idempotent-Replayed`.
    A pack job body over 64 KiB is now `413`.
  - Routes: 36 → 48 (with the four pack job routes of ADR-0024 and ADR-0025's
    `/api/v1/auth/methods`). OpenAPI, API.md, ADR-0013 tables, THREAT_MODEL §3.8f updated. The contract test now sends writes with bodies; a write
    may declare 201/202/204 instead of 200.
  - **Compatibility:** audit entries with `change` need this `emverify`; an older `emverify`
    rejects them as an unknown field. Older logs and exports still verify.
- **Rule set `rs-1.7.0`: the run record** (PRD FR-EVD-01 #7, #8, #10, #17; FR-REC-01, FR-REC-03;
  FR-ENG-05). New packs record, in the signed plan and manifest: the known-limitations registry
  they used (`plan.limitationsRegistry` `{version, hash}`, `versions.limitationsRegistry`, new
  fingerprint component `limitationsRegistry`); the recipe's declared `endpoint`, `idType` and
  `settleMillis`; the seed settle record (`manifest.seedSettle`); expected and retrieved counts
  per container (`manifest.countsByContainer`, also for path B); and the drift-state transitions
  the run causes (`manifest.drift`), previewed against the drift ledger before sealing
  (`drift.Ledger.Preview`; `emctl demo`, `schedule` and `reconcile` with a ledger or store).
  Findings, verdicts and `resultHash` are those of `rs-1.6.0`. Check numbers: V21 and P12 are the
  archive timestamp chain, so the run record is **V22** and its ledger check **P13**.
  - New check **V22** (run record) in `emverify` and the in-repo verifier; **V10** rejects the run
    record in packs of earlier rule sets; older packs verify as before (V22 "not applicable").
  - New period-pack check **P13**: each run's drift transitions equal its ledger entry's events,
    with a warning when another run of the same stream was recorded between preview and append.
    P13 also fails a period pack whose ledger was rebuilt without a run that a later run's
    manifest names as its previous run.
  - Committed test packs `internal/evidence/testdata/rulesets/rs-1.7.0/` (and `drift-record/`).
- **Page-token hashes on request rows** (PRD FR-REC-03): every request row of the simulator, M365,
  Gmail and Slack collectors carries `pageTokenHash`, the SHA-256 of the opaque page token or
  cursor it sent (never the token), and `apiVersion` when known (simulator header, Graph
  `v1.0`/`beta`, Gmail `v1`). V22 checks the form under every rule set.
- **Recipe documents** (PRD F-REC-02, FR-REC-01): versioned YAML/JSON recipe files
  (`apiVersion: evidencemesh.io/v1`, `kind: Recipe`) with a JSON Schema
  (`internal/recipe/recipe-v1.schema.json`), strict parsing and validation against each
  provider's declared methods (endpoint, ID type, page-size bound, settle window) and endpoint
  allow-list. The ten recipes the product ships are committed files with golden hashes
  (`internal/recipe/builtin/`); `emctl demo` and `emctl schedule` run them. New
  `emctl recipes list|show|validate|schema` and `emctl demo --recipe FILE`. `query` and
  `dateRange` are declared but refused by every method of this build. See
  `docs/architecture/RECIPES.md`.
- **Known-limitations registry `lr-1.2.0`** (PRD FR-ENG-05): every entry has an API path, an
  access date and a first-observed date (`not-observed` until a live tenant shows it);
  `LIMITATIONS.md` regenerated.
- **Finding links contract test** (PRD FR-ENG-06): every finding of every simulated behaviour
  profile, on both official paths, carries its rule and category, and its fixture key, request
  rows and raw capture unless a documented exception applies.
- **Per-field clause tags** (PRD FR-EVD-06, partial): `report.FieldClauses` tags every field of
  `plan.json` and `manifest.json`, with a reflection lint; the report layout is unchanged.
- **Server-side pack generation** (ADR-0024, ADR-0012 slice 2; PRD UJ-4 steps 4–6, F-WEB-04 /
  FR-WEB-04). `POST /api/v1/packs/jobs` (`202` + `Location`), `GET`/`DELETE
  /api/v1/packs/jobs/{jobId}`, `GET /api/v1/packs/jobs/{jobId}/download`, all `pack:generate`.
  A job builds, signs, time-stamps and verifies a period pack (exactly `emctl bundle`'s
  selection; no run can be excluded) or exports one run's evidence pack as a ZIP. The server
  verifies every generated ZIP as `emverify` reads it before offering it, and the result carries
  the exact `emverify` command.
  - **Signing key:** `emserver --pack-key FILE` or `--kms-key KEY` (AWS KMS, ADR-0020), mutually
    exclusive, never from a request; it must be valid now in the key history. Without one,
    generating a period pack answers `503 signing-unavailable`; the preview still works.
    `--pack-tsa-url` names the RFC 3161 TSA.
  - **Safety:** `Idempotency-Key` (draft-ietf-httpapi-idempotency-key-header-09; `422` on reuse
    with another request), `If-Match` with the preview's ETag (`412` when the ledger moved),
    the write API's CSRF rule for sessions (ADR-0023), fail-closed audit entries for create and
    cancel, audit entries for reads and downloads.
  - **Limits:** `--pack-workers`, `--pack-max-jobs` (`429 too-many-jobs`), `--pack-max-bytes`
    (`pack-too-large`), `--pack-retention` (7 days). Jobs persist in `<store>/jobs/`; one process
    per store runs them; a restart marks unfinished jobs `failed` (`job-interrupted`).
  - **Web app:** "Generate pack" on the Packs preview with progress, Cancel, download, SHA-256 and
    the `emverify` command. Playwright test `web/e2e/generate.spec.ts` verifies the download with
    `emverify`.
- **`emctl schedule --kms-key`** signs scheduled runs with an AWS KMS key (ADR-0020 follow-up).
- **`emctl keys retire-file-key --kms-key`** retires the store's file key with an ADR-0007
  `retire` event signed by the KMS key, then moves the key files to `keys/retired/`. Packs the
  file key signed before stay verifiable; anything it signs afterwards fails `emverify`.
- **SAML 2.0 single sign-on** (ADR-0025; PRD F-ADM-02 / FR-ADM-01). SP-initiated Web Browser SSO
  next to OIDC, on the same server-side sessions (ADR-0010), roles file (ADR-0013) and
  organisation binding (ADR-0018).
  - **`internal/samlsp`:** a small service provider on `github.com/russellhaering/goxmldsig`
    v1.6.1 and `github.com/beevik/etree` v1.8.1 (new dependencies; `crewjam/saml` was not usable:
    its last Go-1.24 version has GO-2026-6909). Signed AuthnRequests (HTTP-Redirect, RSA-SHA256);
    the assertion must be signed (always), RSA ≥ 2048 and SHA-256 or better; one assertion only and
    signatures only where SAML puts them (signature wrapping refused); comments, DOCTYPE and
    processing instructions refused; issuer, audience, recipient, destination, InResponseTo and
    time checks with 2 minutes' skew; replay cache. No IdP-initiated sign-in, no encrypted
    assertions, no Single Logout.
  - **`emserver` flags:** `--saml-idp-metadata FILE|URL`, `--saml-acs-url`, `--saml-entity-id`,
    `--saml-sp-key`, `--saml-sp-cert`, `--saml-email-attribute`, `--saml-name-attribute`. SAML
    needs `--roles`: only people a roles file names can sign in (subject `saml:<NameID>`, or the
    email attribute).
  - **Routes:** `GET /auth/saml/metadata`, `GET /auth/saml/login`, `POST /auth/saml/acs` (browser
    flow), and the public `GET /api/v1/auth/methods` (OpenAPI and `web/src/api/schema.d.ts`
    updated; route count 36 with the pack routes). The binding cookie `__Host-em_saml` is single use and lasts 10
    minutes.
  - **Audit log:** sign-ins recorded as `auth.saml-sign-in` (`ok`, `refused`, `failed`) with a new
    optional `reason` field (a category such as `unsigned`, `audience`, `replay`), never assertion
    content. Entries without a reason keep their canonical JSON.
  - **Web app:** a `/sign-in` page lists the server's sign-in methods ("Sign in with SSO (SAML)",
    "Sign in with OpenID Connect"); a 401 and organisation switching now go there. Settings shows
    the SP entity ID, metadata URL and ACS URL read only.
  - **Tests:** wrapping, spoofing, unsigned, wrong-key, audience, recipient, expiry, replay and
    InResponseTo cases in Go; `web/e2e/saml.spec.ts` signs in through `emtestidp`, a test IdP
    under `internal/` that release builds never include.
  - **Docs:** ADR-0025, GATE-LOG, `docs/user-guide/ACCESS.md` "Sign-in with SAML 2.0" (Entra ID,
    Okta, Google Workspace; vendor behaviour **UNVERIFIED**, no live tenant used), API.md,
    ADR-0013 route table, ADR-0021 `reason`, THREAT_MODEL §3.8b-SAML and R24.
- **Plan before seed and plan versioning** (ADR-0026; PRD FR-EVD-02; rule set `rs-1.8.0`, check
  V23). The test plan is now pre-registered **before the first seed request**:
  `preregistration.json` (signed, DSSE payload type `…pre-registration+json; version=1`, and RFC
  3161 time-stamped in `preregistration.tsr`) fixes the fixture and seed-plan hashes, the expected
  ground truth without provider-assigned values (`expectedGroundTruthSha256`), the recipe and any
  second path, the rule set, limitations, verdict policy, criteria rules and seed verification.
  `plan.json` becomes the seed record (`plan.seedRecord`) that binds the provider IDs to it.
  - **V23 "Plan precedes seed"** checks the signature and token, recomputes the definition
    hashes, the binding of seed record and seeded ground truth, `manifest.planVersion`, and the
    order (pre-registration time ≤ first seed request ≤ end of seeding; ≤ the seed record's
    time-stamp). A failure says `PLAN AFTER SEED`. The first seed request is the publisher's
    clock (limits: METHODOLOGY §3e; OPEN_QUESTIONS 38–39).
  - **Plan versions:** `planVersion {stream, version, definitionSha256, subjectSha256,
    supersedes}`; `1.0.0` first, a changed subject the next MAJOR, a changed judgement the next
    MINOR. The drift ledger enforces the supersedes chain on append and replay; a plan change is
    a comparison boundary (counts and windows restart, confirmed goes back to suspected, events
    carry `planChanged`); period packs list `planChanges` (P06) and P08 compares each run's plan
    version with the ledger.
  - `emctl seed`, `emctl demo` and `emctl schedule` pre-register first and print the plan version
    and any plan change. The seed-then-plan flow (`emctl probe`, defect library) seals `rs-1.7.0`
    packs, which keep the run record (`reconcile.SealingRuleSet`). Older packs verify unchanged.
  - `rs-1.8.0` is `rs-1.7.0` plus `PlanBeforeSeed`: packs carry both the run record (V22) and the
    pre-registration (V23). The pre-registration also fixes the limitations registry reference.
    The drift preview sealed in `manifest.drift` sees the plan change as the ledger does, and
    records it (`manifest.drift.planChanged`, checked by V22 and P13).
  - **API and web app:** the run detail gains `plan` (plan version, pre-registration time, first
    seed request, V23 pass / fail / not-checked) and `planChanged`; drift events gain
    `planChanged`. OpenAPI and `web/src/api/schema.d.ts` updated; the run page shows a Test plan
    section.
  - Committed test packs `internal/evidence/testdata/rulesets/rs-1.8.0/` (`pack/`,
    `plan-change/`).
  - Run reports: a closing note of up to three lines is kept on one page.
- **Tamper-evident audit log** (ADR-0021; PRD F-ADM-05, FR-ADM-03, FR-ADM-05; provisional pending
  the founder's patent-attorney review before public launch). `emserver` records every request
  (refused ones included: 401, 403, 400, 404/405, 429, the Host check), sign-in, sign-in start and
  sign-out as one append-only entry per organisation: who, what (action, method, route template,
  run ID), when, from where (peer address, sanitised User-Agent), the result and the request ID.
  Never request bodies, query strings, cookies, tokens or secrets. Not recorded: the health check
  and the web app's files.
  - **Mechanism:** each entry's RFC 8785 canonical JSON is a leaf of an RFC 6962 Merkle tree; tree
    heads are signed (DSSE) **on demand only** (export, `emctl audit head`); inclusion and
    consistency proofs per RFC 6962 / RFC 9162. No fixed-interval commitments, no chain of heads,
    no blockchain (design-around 1 of `docs/research/05-ip.md`).
  - **Fail closed:** write methods and the audit routes are recorded before they run and refused
    with `503 audit-unavailable` when they cannot be; sign-out is never refused.
  - **Stores** (`internal/auditlog`): in memory (default, 100 000 entries, warned at start),
    `emserver --audit-log FILE` (JSON Lines, fsync, file lock, checked on open), or
    `--audit-dsn-env NAME` (PostgreSQL, `internal/auditlog/pgaudit`, triggers refuse UPDATE,
    DELETE and TRUNCATE). `--audit-key KEY.pem` or `--audit-kms-key KEY` signs heads. With
    `--orgs`, each organisation's `auditLog` file, and a separate `_server` log for requests
    refused before an organisation is known.
  - **API:** `GET /api/v1/audit` (newest first; `subject`, `action` or `action.` prefix,
    `outcome`, `from`, `to`, `limit` 1–500, `cursor`) and `GET /api/v1/audit/export` (the whole
    log with a signed tree head), both needing `audit:read` (now in use: Owner, Admin, Quality
    Reviewer). OpenAPI and `web/src/api/schema.d.ts` updated.
  - **CLIs:** `emverify audit [--key] [--key-history] [--previous EARLIER] [--json] FILE` (checks
    A01–A07: format, entries, signature, key validity, root, inclusion proofs, consistency with an
    earlier head); `emctl audit head|export|verify|consistency`.
  - **External Auditor grants:** `emctl grants new --audit-log` gives the grant `audit:read`; a
    grant with it may name no run. Every view by a grant holder is now an audit entry.
  - **Web app:** an Audit log page (filters, table with search, sort and CSV, load more, Export
    button), shown in the navigation and command palette only with `audit:read`.
  - `internal/merkle`: RFC 6962 consistency proofs (`ConsistencyProof`, `VerifyConsistency`),
    tested against the transparency-dev/merkle test vectors (Apache-2.0).
  - Tests: tamper cases (edited, deleted, reordered, inserted, truncated entries; wrong key;
    wrong organisation), consistency proofs, store conformance (memory, file, PostgreSQL),
    cross-organisation isolation, no secrets in entries (including a fuzz test), fail-closed
    behaviour, emserver restart persistence, CLI exit codes, web unit tests and an e2e test.
  - Docs: ADR-0021, GATE-LOG entry, `docs/architecture/API.md` "Audit log",
    `THREAT_MODEL.md` §3.8e and R22–R23, `docs/user-guide/ACCESS.md` "The audit log",
    `docs/legal/OPEN_QUESTIONS.md` items 30–31 (personal data in an append-only log; patent
    position).
  - **Not built:** RFC 3161 time stamps on heads (the head's time is the signer's clock),
    retention and erasure, recording query-string parameters, and recording a read whose entry
    failed after the response was sent (logged as an error instead).
- **Long-term archive and re-timestamping** (PRD F-EVD-13, NFR-LTV-02, ADR-0022). `emctl archive
  renew PACK (--tsa-url URL | --dev-tsa DIR)` adds an RFC 3161 archive timestamp to a run pack or
  period pack directory: `archive-timestamps/NNNN.json`, a canonical statement over the pack digest
  (SHA-256 of the sorted `sha256sum` listing of every file) and every earlier timestamp token, and
  `NNNN.tsr`, a token over it. Sealed files are never changed; the pack must verify first; a
  renewal made after a timestamp it must preserve has expired is refused. `emctl archive status`
  prints the chain and the renew-before date. The design follows the Evidence Record idea of
  RFC 4998 (read 2026-12-18, with RFC 3161 §4, RFC 6283 and ETSI TS 119 512 V1.2.1), not its
  ASN.1 syntax.
  - New verifier checks, only for renewed packs: **V21** (run pack) and **P12** (period pack):
    numbering, canonical statement, known schema and hash algorithm, pack digest, the exact
    covered tokens, each renewal token chained to the supplied roots, time order, and that each
    renewal was made while the timestamps it preserves were still valid (RFC 4998 §5.3).
    `emverify` warns when the newest renewal's TSA certificate has expired. Packs without
    renewals verify exactly as before; a verifier that predates this fails a renewed pack at V13
    or P09 rather than accepting it. Specified in EVIDENCE_PACK_SPEC §15 and VERIFYING_EVIDENCE.
  - Not checked: revocation of TSA certificates; whether an algorithm was weak at renewal time
    (UNVERIFIED). Not built: a `hashAlgorithm` other than SHA-256 (migration), redundant chains,
    export as an RFC 4998 / RFC 6283 evidence record.
  - `LocalTSA` gets an explicit certificate validity window (`NewLocalTSAValidBetween`, for expiry
    tests) and an RFC 3161 HTTP handler (`LocalTSA.ServeHTTP`) so tests exercise `HTTPTSA` without
    a public TSA.
- **Every released rule set verified through `emverify`** (PRD F-ENG-07, already built): a test
  runs the binary's entry point on the committed pack of every released rule set (`rs-1.0.0` …
  `rs-1.6.0`, plus the listing-cap and dual-path packs): each verifies, recomputed under its own
  rule set, and each fails when a record, the verdict or a timestamp is changed.
- **Separate run steps** (PRD F-CLI-01, FR-CLI-01; `docs/user-guide/RUN_STEPS.md`). `emctl seed`
  seeds the simulated tenant and signs each fixture set's plan into a run directory (`--out`,
  default `.em/run`); `emctl collect` reads the seed back and collects against the signed plan;
  `emctl reconcile` reconciles, seals, verifies and records the packs (store and ledger as
  `emctl demo`); `emctl run` is the three in order. The packs are the ones `emctl demo` writes.
  Steps refuse to run out of order (collect before a signed plan exists, reconcile before
  collect, a plan edited or signed by another key) and refuse to run twice: a run directory holds
  one run, collected once against its pre-registered plan. A failed reconcile records each pack
  it sealed, so a retry never seals a set twice.
  - `campaign.Run` is now `CommitPlan` → `Planned.Collect` → `Planned.Finish`; `ResumePlan` and
    `evidence.Writer.LoadCommittedPlan` reopen a signed plan in a later process (signature
    checked against the signing key, payload unchanged, TSA identity restored). `emctl demo`
    and `emctl schedule` behave as before.
  - `emctl fixtures expand FILE [--out F]` prints a set's canonical expansion (expected state,
    markers, seeding steps, source and expected hashes).
- **Simulated tenant reset and fixture rotation** (PRD F-SEED-07, simulator only). The steps
  share a simulated tenant saved in a tenant directory (`sim.Server.Snapshot` /
  `RestoreServer`; default `<out>/tenant`, `--tenant DIR` to share one between runs). Seeds go
  into a namespace per run (`--rotate run`, default) or per UTC day/week/month, or `--namespace`.
  `--keep-namespaces N` and `emctl tenant reset --tenant DIR (--namespace NS | --keep N | --all)`
  remove old namespaces (containers, items, files only they used), never one whose run is not
  yet reconciled unless `--force`; `emctl tenant list` shows them. Evidence packs, captures and
  the ledger are untouched. What a live-tenant reset would need (Graph, Gmail, Slack, cited) is
  documented and not built.
- **Canary streams** (PRD F-DRF-06, SCHEDULER.md §4.1). A schedule stream with `canaryFor: [...]`
  is a canary: a small fixture set (at most 25 items, same evidence type) running more often
  than the streams it guards. A suspected drift in a regular canary run is confirmed on the
  canary's own stream as before, and also runs each guarded stream early (job kind `early`,
  `confirmDelay` later, at most one pending per stream, not a scheduled slot). A canary never
  changes a guarded stream's drift status or verdict; drift and verdict rules are unchanged.
  New fixture sets `fixtures/canary/sim-chat-canary.yaml` and `sim-mail-canary.yaml` (golden
  pinned), sample schedule `fixtures/schedules/sim-daily-canary.yaml`, and `TestCanaryCoverage`
  pinning which simulated provider changes the canaries detect (gap: `silent-listing-cap`).
- **Watcher sources from msgraph-metadata and the Admin SDK** (F-WAT-02, FR-WAT-01).
  `msgraph-metadata-csdl` (clean v1.0 CSDL with descriptions) and `msgraph-metadata-openapi`
  (`openapi/v1.0/openapi.yaml`, about 45 MB) from `microsoftgraph/msgraph-metadata`, and the
  Discovery documents of the Admin SDK Reports (`reports_v1`) and Directory (`directory_v1`)
  APIs, all checked 2026-12-18 (citations in `docs/architecture/CHANGE_WATCHER.md` §1). New
  source kind `openapi` (`watch.FlattenOpenAPI`): strict YAML (no anchors or aliases, no
  duplicate keys), identity-keyed lists, full flattening inside the focus and one SHA-256 leaf per
  path or component outside it; new candidate rules for paging parameters, `@odata.nextLink` /
  `deltaLink` / `x-ms-pageable`, `x-ms-deprecation`, property type changes and bounds. Tests use
  real excerpts served by `httptest` (`internal/watch/testdata/sources/README.md` gives source
  URLs, dates, commit and full-document SHA-256s).
- **Ops alert for a failing watcher source** (FR-WAT-01 "source fetch failures alert ops"). The
  watcher records one `failing` and one `recovered` event per failure episode in the hash-chained
  `source-events.jsonl`; `emctl alerts --watch-dir` (and `emctl schedule` after each poll)
  delivers each once as a `watch-source` alert through every sink and route, with its own cursor
  `alerts.watch.state.json`. A source that fails on every retry raises one alert, not one per poll.
- **Deep links in alerts** (FR-ALR-02). `emctl alerts --app-url URL` (`--alert-app-url` in
  `emctl schedule`) adds `link`, the alert's web app page, to every alert (signed with the
  webhook payload; an "Open in EvidenceMesh" line in chat and email, a Teams button). No link
  without the flag. The alert schema stays `alert/v1`: `link`, `watch` and the kind
  `watch-source` are optional additions under the versioning rule now written in ALERTS.md §4.
- **Feed permissions and field documentation** (F-FEED-02). New permission and token scope
  `feed:read` for `GET /api/v1/feed.{atom,json,rss}`; `read` implies it, so nothing that read the
  feeds before loses them, and a `feed:read`-only token reads the feeds and nothing else. Drift
  feed items link to their web app issue page when emserver serves the web app with
  `--public-url` (`emctl watch feed --app-url`). `docs/architecture/FEEDS.md` lists every field of
  the public changelog feeds (provider, evidence-type and rule-level facts only; static files,
  never served by emserver) and of the authenticated feeds; a new test checks that no stream,
  signature, run or linker reaches the public feeds.
- **Vendor feed, product preview** (F-FEED-03, FR-FEED-03). `GET /api/v1/vendor-feed.json`, only
  with `emserver --vendor-feed` and the new permission `feed:vendor` (Owner, Admin, or a token
  with that scope; never implied; single-store servers only). Per issue: signature and rule,
  transitions, runs and findings, affected items before/after, configuration comparison, change
  links, reproduction fixture (fixture set, recipe, expected records) and the signed manifests
  (DSSE) of the baseline, first-seen and last-seen runs; suspected issues on opt-in
  (`suspected=true`). Computed on each request from the verified ledger and packs. Tested over
  simulator data only.
- PRD §9.11 matrix rows "Read authenticated drift feeds" and "Read vendor feed (preview)";
  ADR-0013 §7c records the decision. Open legal questions 28 (Google Discovery excerpts) and 29
  (vendor feed to a third party).

- **Raw provider JSON on drift issues** (PRD F-WEB-02, FR-WEB-02). New read-only
  `GET /api/v1/drift/issues/raw?stream&signature&side=before|after[&providerId]` returns the exact
  bytes of one affected item, cut from the page the collector captured (found by its provider ID:
  the first object whose `id` equals it, or for a Slack message the `ts`; `internal/rawjson`, RFC
  6901 pointer), as a JSON string (never markup), with the capture's SHA-256 and the request
  metadata row: method, allow-list path template (`AllowList.Template`, new
  `internal/provider/allowlists`), status, page, SHA-256 of the page token when the request carried
  one (`cursor`, `pageToken`, `$skiptoken`, `$deltatoken`; the token itself is never returned),
  start time. The run's pack is verified on the request and the capture re-hashed; limits 16 MiB
  per page, 1 MiB per item; states say why a side is not shown. Read permission, organisation
  scoped; `providerId` must be named by the issue's findings. The drift issue page shows it behind
  "Show raw provider JSON": request rows, the before / after JSON as a line diff, exact-byte
  downloads. Graph's `$skiptoken` / `$deltatoken` as page-token parameters are UNVERIFIED (no
  live Graph collector yet).
- **Run detail lists its drift** (`RunDetail.drift`): every finding signature the run's own ledger
  entry observed or changed, with the status change recorded, linked to the drift issue in the
  web app ("Drift recorded by this run").
- **Publisher key history page** (PRD F-EVD-10, ADR-0007). `GET /api/v1/keys/history` shows the
  history the server verifies packs with, checked on each request with the verifier's code
  (`evidence.EvaluateKeyHistoryLog`, new): keys with status as of the last event, every add /
  retire / revoke event with signer, RFC 3161 time, payload SHA-256 and whether it counted, and the
  state `verified`, `integrity-only`, `unverified` or `not-configured`.
  `GET /api/v1/keys/history.jsonl` serves the exact file (503 when it does not verify). New web app
  page "Signing keys" (`/keys`) with the download and the `emverify --key-history` command.
  `emctl public --key-history --key --tsa-root` also writes a static `keys.html` and the history
  next to it, only for a history that verifies against that root key and TSA root (ADR-0016
  addendum).
- **Windowed tables** (PRD F-WEB-07, FR-WEB-07). `DataTable` draws only the visible rows (plus 12)
  of lists over 200 rows, keeps `aria-rowcount` / `aria-rowindex`, Tab / Shift+Tab through rows
  beyond the window, print of all rows, and search, sort and CSV export over all rows. No new
  dependency (`web/src/lib/virtual.ts`).
- **E2E**: Overview → raw provider JSON in 3 clicks; keyboard-only Overview → Runs → run detail →
  drift issue → raw JSON; a 10,000-row table (windowed, responsive, CSV of all rows, no CSP
  report); the Signing keys page; the public `keys.html`.
- **Windows file locks** (ADR-0014 addendum). `internal/filelock` now locks with `LockFileEx` /
  `UnlockFileEx` on Windows (exclusive; `Acquire` waits, `TryAcquire` uses
  `LOCKFILE_FAIL_IMMEDIATELY`), so `emctl schedule` (scheduler and `--worker` processes),
  `demo --store/--ledger`, `alerts`, `watch poll|link`, the fixture registry and key directory
  creation run on Windows with the same protection against a second process as on Linux and
  macOS, instead of being refused. The lock covers one byte beyond the holder note, so messages
  still name the holding process. Platforms with neither `flock(2)` nor `LockFileEx` (solaris,
  illumos, aix, plan9, wasm) still refuse. Build constraints are now explicit for the three cases
  (unix flock, windows, other).
  - CI job **`go-windows`** (`windows-latest`, `GOTOOLCHAIN=local`, actions pinned by SHA): `go vet`
    for Windows, the tests of `internal/filelock`, `internal/drift`, `internal/fixture/registry`,
    `internal/watch`, `internal/scheduler`, and the multi-process tests of `cmd/emctl`.
  - New `filelock` tests: a waiting `Acquire` returns once the holder releases; the holder note
    is readable while the lock is held; platforms without a lock refuse with `ErrUnsupported`.
    The cross-process test retries for up to 10 s after the child exits, because Windows releases
    a dead process's locks "depending upon available system resources" (Microsoft Learn).
  - **Dependency:** `golang.org/x/sys` **v0.41.0** (pinned in `go.mod`/`go.sum`; newest release
    that builds with Go 1.24, later ones require Go 1.25). Linked only into Windows builds; the
    Linux and macOS binaries and their SBOMs are unchanged.
  - Not verified on a Windows machine before merge: the code was cross-compiled
    (`GOOS=windows go vet ./...`, `go test -c`); the `go-windows` job is its first real run. That
    `LockFileEx` reports a held lock as `ERROR_LOCK_VIOLATION` is UNVERIFIED from documentation
    and tested there.
- **PDF/A-2b report PDFs** (ADR-0019). The run, period and weekly report PDFs embed subsets of
  the Go fonts (Go Regular, Bold, Mono; BSD-style licence, `docs/legal/THIRD_PARTY_NOTICES.md`),
  carry XMP metadata (`pdfaid:part` 2, `pdfaid:conformance` B, matching the Info dictionary) and
  an sRGB output intent (ICC `sRGB2014.icc`). Output stays byte-for-byte deterministic (new golden
  SHA-256). `€` is now shown as the euro sign, not `EUR`.
- CI job **`pdfa`**: veraPDF 1.30.4 (pinned by SHA-256, OpenPGP signature checked against the
  committed veraPDF key, `scripts/verapdf.sh`) validates the demo's PDFs and the report test
  renders against PDF/A-2b and fails on any non-conformance. All ten files pass here.
- CI job **`feeds`** (FR-FEED-02, "validate with standard validators"): the demo's drift feeds
  (Atom, RSS, JSON Feed) and changelog feeds (RSS, JSON Feed) run through the W3C Feed
  Validation Service's code (Atom, RSS) and the JSON Feed Validator (JSON Feed), both pinned by
  commit, run offline (`scripts/feedvalidate.sh`, `docs/architecture/CHANGE_WATCHER.md` §6.1).
- Demo step 9d writes the drift and changelog feeds from a simulated provider changelog served on
  the loopback interface (`tools/loopserve`); `DEMO_ARTIFACTS=DIR` keeps the PDFs and feeds.
- The PDF writer's golden hash is checked on Linux (amd64, 386), macOS and Windows.
- **AWS KMS signer** (M8, ADR-0020; PRD FR-EVD-10/11). Tested against a local contract fake
  only: no AWS account has been used yet.
  - AWS KMS offers Ed25519 (key spec `ECC_NIST_EDWARDS25519`, algorithm `ED25519_SHA_512`,
    `MessageType: RAW`; AWS docs accessed 2026-12-16), so **the pack format does not change**: a
    KMS signature is a plain Ed25519 signature, and `emverify` and the in-repo verifier are
    unchanged. No ECDSA P-256 signature type was added; P-256 and RSA KMS keys are refused.
  - `internal/kmssign`: an `evidence.Signer` with the documented 4096-byte message limit (larger
    payloads are signed through ADR-0008 digest statements). It checks the key's spec, usage,
    algorithms and SPKI public key with `GetPublicKey`, pins the key ARN, and refuses any
    signature that is not 64 bytes, names another key or algorithm, or fails local verification.
  - Credentials only from the AWS SDK default chain (official `aws-sdk-go-v2`, pinned); no wire
    logging; at most 3 attempts per call, so throttling surfaces as an error.
  - `emctl keys add-kms --dir DIR --kms-key REF` adds the KMS key to the signed key history;
    `emctl demo|bundle|heads --kms-key REF` sign with it only while the history allows it.
  - `internal/kmssign/kmsfake`: an `httptest` server speaking the KMS JSON protocol for `Sign`
    and `GetPublicKey`, used for end-to-end and negative tests (KMS errors, bounded throttling,
    wrong key spec, wrong algorithm label, tampered statements, key not in the history).
  - Docs: `docs/user-guide/KMS_SIGNING.md` (setup and the least-privilege IAM policy:
    `kms:Sign` with `ED25519_SHA_512`/`RAW` conditions and `kms:GetPublicKey` on one key);
    THREAT_MODEL §3.2a, R6 closed, R21 added.
- **Request IDs** (API). Every response carries `X-Request-Id` (128 random bits from
  `crypto/rand`, 32 hex digits, new per request), errors included; every problem document repeats
  it as `requestId`; emserver writes one `request` log line per request with the ID, method, path
  (without query), status, size and duration, and never a header, token, cookie or body. A
  client-supplied `X-Request-Id` is ignored. Documented in `openapi.yaml` (header on every
  response) and `docs/architecture/API.md` ("Request IDs"); the web app's error panels show the
  ID (from the header, else from the problem's `requestId`).
- **Runs search over every run** (API and web). `GET /api/v1/runs?q=` keeps runs where each word
  of `q` is a case-insensitive substring of the run ID or stream (at most 200 bytes; same order,
  works with the cursor and the other filters). The web Runs search box now sends `q`, so it finds
  runs beyond the loaded page; a new search starts from the first page.
- **Rows per page on Drift and Gaps** (web). The drift issues, drift events and gaps lists ask the
  server for the Settings page size, and each has its own selector ("Issues per page" `limit`,
  "Events per page" `elimit`, gaps `limit`), kept in the URL; a new size reloads that list from
  its first page. The API already paged these lists (`limit` 1–500, default 100) and is
  unchanged; a contract test pins every list's documented limits to the server's and checks that
  all accept the web app's largest page size (200).
- **Smaller first download** (web). Every page is a separate chunk loaded on first use
  (`lazyRouteComponent`, a dynamic import), with the page skeleton while a slow chunk loads. The
  entry chunk is 397 kB (125 kB gzip), down from 560 kB, so Vite no longer warns; `npm run
  check:bundle` (part of `npm run check`) keeps it within 500 kB. emserver embeds and serves the
  chunks unchanged under the same CSP.
- **Seed verification for the real connectors** (PRD FR-SEED-02, FR-SEED-05): Microsoft 365
  mail, Gmail and Slack implement `provider.SeedVerifier` and `provider.SeedSettler`, so their
  plans pre-register the seed read-back, the settle window and the stability re-read of missed
  items, like the simulator's. Tested against the contract fakes only, not live tenants.
  - Read paths (each cited in the provider doc §7a, accessed 2026-12-16): M365
    `GET /users/{u}/messages/{id}?$select=id,parentFolderId` (folder and kind compared); Gmail
    `GET …/messages/{id}?format=minimal` (fixture label, trashed state and kind); Slack, which has
    no get-by-ID method, the documented single-message `conversations.history` recipe
    (`oldest=latest=ts`, `inclusive=true`, `limit=1`), and `conversations.replies` with the
    reply's own `ts` for a threaded reply (channel, kind and thread parent).
  - Each read uses a new, allow-listed `verify` role with the collection identity; scope
    manifests `m365-mail-scopes-2`, `gmail-messages-scopes-2` and `slack-messages-scopes-2`
    declare that identity's existing permission for it. **No new OAuth scope or permission.**
  - Settle window 30 s (backoff 1, 2, 4, then 8 s) for all three. It is an **EvidenceMesh
    choice, not a provider statement**: none of the three providers documents a read-after-write
    delay. Its `source` says so and that 30 s is UNVERIFIED; the window can make a run
    SEED_INCOMPLETE, never PASS or FAIL by itself.
  - Rule set **`rs-1.6.0`**: a seeded item that is deleted and of a kind whose catalogue declares
    deleted items not visible (Slack messages; M365 messages) is no longer required by the seed
    or stability check; it is listed in `seedCheck.notObservable` / `stabilityCheck.notObservable`
    instead of making the run SEED_INCOMPLETE. Same 22 rules and catalogue hash as `rs-1.5.0`.
    Verifier V10 rejects `notObservable` in a pack of an earlier rule set. Run report lists the
    not-required items. Committed test pack `internal/evidence/testdata/rulesets/rs-1.6.0/`.
  - Contract fakes gained verification-only failures, late visibility and a pre-collection hook,
    for positive and negative tests (visible, missing, visible only after the settle window,
    retries and error paths, stability re-read confirming drift or suspecting tenant
    instability, allow-list and scopes).
- **Dual official-path runs** (PRD F-REC-04, FR-REC-05; ADR-0017), rule set **`rs-1.5.0`**.
  - The signed plan can pre-register a second official path to the same containers
    (`plan.pathB`: same provider, evidence type, containers and deleted-item setting, another
    method). One run collects both paths (`collection.json` → `pathB`, `manifest.pathB`,
    fingerprint component `pathB`).
  - Each path is reconciled against the same ground truth by the same rules; findings carry
    `path` `A` or `B` (drift signatures end in `|A` or `|B`). The two paths are then compared by
    two new rules: **XPATH-001** (an item or child in scope returned by one path and not the
    other, unless a documented limitation covers the miss) and **XPATH-002** (a compared field
    differs between the paths). `results.paths` gives each path's verdict and statistics,
    `results.crossPath` the comparison.
  - Verdict: the worst of path A, path B and the cross-path verdict (FAIL, INCONCLUSIVE, WARN,
    PASS); SEED_INCOMPLETE still takes precedence. A single-path run is computed exactly as under
    `rs-1.4.0`. New catalogue (22 rules), hash `72b00a14…5f7a1`; earlier rule sets keep their
    frozen catalogue and every earlier committed test pack still verifies.
  - Verifier: V09 (path B as pre-registered), V10 (no dual-path field before `rs-1.5.0`;
    consistency, comparable pair, no listing cap, path tags under it), V12 (path B root, item and
    request counts), V13 (path B captures), V14 (both paths and the comparison recomputed), V18
    (path-B findings link path B's request rows). Criteria version **`ac-1.1.0`**: AC-XPATH-001/002
    only in dual-path plans.
  - Shown in the run report (HTML and PDF: path B's recipe, a per-path results table, the
    comparison, each finding's path), `emverify` output and V14 detail, and the API run detail
    (`manifest.dualPath`, shown on the web run page).
  - Simulator: export path (`GET /api/containers/{id}/export`, method `export`) and profile
    `export-drops-item` (the export path silently omits the newest item of every container).
    `emctl demo --path-b export`.
  - Gmail: `list` (`format=full`) and `list-raw` (`format=raw`) run as two paths against the
    contract fake; live agreement is UNVERIFIED.
  - Committed test packs `internal/evidence/testdata/rulesets/rs-1.5.0/` (seed-item-lost) and
    `rs-1.5.0/dual-path/` (export-drops-item: FAIL, path A PASS, path B FAIL).
  - **Not built:** Purview eDiscovery export, Google Vault export and Slack workspace export
    paths (they need E5 / Vault licences or workspace export on real tenants); per-path listing
    caps.
- **Several organisations on one server** (PRD F-ADM-06, FR-ADM-04; ADR-0018). `emserver --orgs
  FILE` serves several organisations, each from its own run store, key material, change watcher
  directory and API token, roles and auditor grants files, in place of `--store` and the
  per-store flags.
  - The organisation is taken from the credential, never from the request: a token belongs to
    the organisation whose file holds its hash, and a session to the organisation it was bound
    to at sign-in (`/auth/login?org=<id>`; the person must be named in that organisation's roles
    file). No route takes an organisation; an `org` query parameter is 400.
  - Each organisation has its own handler set built at start; its permission check refuses an
    identity of another organisation (500, logged).
  - The organisations file (`internal/orgs`) is strict JSON. Stores, watcher directories and
    credential files may not be shared or nested (also through hard and symbolic links), and a
    token or grant token may not be in two organisations' files. `emctl orgs check --config FILE`
    runs the same checks without starting a server.
  - `GET /api/v1/me` adds `organisation` and, for a session, `organisations` (multi-organisation
    servers only). The web app shows the organisation's name in the header and, for a person in
    several, switches by signing in again.
  - Tests: for every route of the route table and every credential kind, a credential of one
    organisation gets exactly what a single-store server over its own store answers, and
    nothing of the other organisation's (`TestOrgIsolationRouteTable`, `FuzzOrgIsolation`);
    token and session binding; start-up refusals; E2E with two organisations
    (`web/e2e/orgs.spec.ts`).
  - `emserver --store` and `api.New` are unchanged. **Not built:** per-organisation OIDC issuers
    and allow-lists, organisation administration over HTTP, the per-organisation audit log.
- **Compare any two runs' configuration** (PRD FR-EVD-04) in the web app: `/runs/compare?a=&b=`
  shows every configuration fingerprint component of both runs side by side with its hash, which
  components changed or are recorded for one run only, and the changed values as a line diff.
  Reached by ticking two runs on the Runs page, from a run page ("Compare with another run") or
  from a drift issue's configuration section. Components are compared generically, so components
  added to the fingerprint later are shown by name and hash. E2E: `web/e2e/compare.spec.ts`.
- API: the run detail's manifest summary gains `configurationComponents` (name, SHA-256,
  `described`, `detail`): the value a component hashes is given only when its canonical JSON
  hashes to the recorded component hash; an unknown component is listed with `described: false`.
- Configuration fingerprint: **build digest, dependency modules and TSA identity** (PRD
  F-EVD-04 / FR-EVD-04). Each run records `configuration.build` (the sealing binary's main
  package and module, Go version, allow-listed build settings, the SHA-256 of the running
  executable, and every module linked into it, from `runtime/debug.ReadBuildInfo`) and
  `configuration.tsaIdentity` (subject, issuer, serial and SHA-256 of the certificate that signed
  `plan.tsr`, and the token's TSA policy OID, with the TSA's name). New optional fingerprint
  components `build`, `dependencies` and `tsa`, hashed only when present, so older packs (and the
  committed rule-set test packs) recompute exactly as before. V16 also checks that the build
  record is well formed and reads the TSA identity again from `plan.tsr`; a `manifest.tsr` signed
  by another certificate passes with a warning. Shown in the run report (HTML and PDF, section B),
  `emverify` output and the API run detail (`manifest.build`, `manifest.tsaIdentity`; null for
  older packs). Free-text build flags (`-ldflags`, `CGO_*FLAGS`) are not recorded. Rule set,
  results and verdicts are unchanged. **Not built:** tenant licence SKUs and region (need live
  tenants).
- **External Auditor grants** (PRD F-ADM-08, FR-ADM-05; ADR-0013 §4, amended): an expiring grant
  lets one auditor read only the runs it names: each run's detail, HTML and PDF report and
  evidence pack. Every other route and run answers 403.
  - `emserver --auditor-grants FILE` reads a strict JSON Lines grants file, re-read when it
    changes and fail-closed when invalid.
  - `emctl grants new|list|revoke` writes it:
    - the holder is a signed-in person whose role is `External Auditor` (`--subject`, or a
      verified `--email`), or a grant token (`--token`, `Bearer ema_…`, printed once, stored as
      SHA-256, compared in constant time, never logged);
    - every grant expires (default 30 days, at most 365, no `never`);
    - `--store` checks the runs against the verified ledger;
    - revocation is recorded and applies on the next request.
  - Expiry is checked on every request against the server's clock. An expired or revoked token
    gets 401; a signed-in auditor without an active grant gets 403.
  - `GET /api/v1/me` gains `method: grant` and a `grants` list (OpenAPI `MeGrant`).
  - The web app shows "Your auditor access" with the granted runs and their expiry, and hides
    the main navigation for an auditor. E2E: `web/e2e/auditor.spec.ts`.
  - **Not built:** the tamper-evident audit entry per view (needs the audit log, FR-ADM-03);
    each view is logged with slog (`auditor grant used`) only. Also not built: granting from the
    app, and grants of period packs (the server stores none).
- Rule set **`rs-1.4.0`** (PRD FR-ENG-04): documented **listing caps** are known limitations. A
  registry cap of behaviour `listing` generates a COMP-001 limitation (`limits.CapLimitation`) with
  the cap's ID, kind, source, access date and `beyondListingPosition` = its number; a `page` cap
  generates none. A plan registers it when its collector sends the capped request
  (`limits.CapLimitations`; the simulator's cap only under the `silent-listing-cap` profile; the
  Graph delta `$filter` and `$search` caps have no collector yet, so no plan carries them). Under
  `rs-1.4.0` the engine classes `expected` only the COMP-001 finding of an item the cap documents
  as not returned: at position N or later of the kind's documented listing order, or, where the
  order is undocumented, every item not returned when exactly N were returned. An item missing
  before the cap still fails the run. Covered items are left out of page-boundary analysis
  (COMP-005), annotated `listing-cap: …`, and cite the source's access date. Same 20 rules and
  catalogue hash; earlier rule sets recompute exactly as before, and V10 rejects a plan
  limitation with `beyondListingPosition` or `accessDate` in a pack of an earlier rule set. New
  optional plan fields `limitations[].accessDate` and `.beyondListingPosition`.
- Committed `rs-1.4.0` test packs: `internal/evidence/testdata/rulesets/rs-1.4.0/` (the standard
  `seed-item-lost` run) and `rs-1.4.0/listing-cap/` (the simulator's cap probe under
  `silent-listing-cap`: PASS with one COMP-001 finding classed `expected`).
- Run and period reports show each limitation's scope ("items after the first N of one container
  listing") and its source with the access date; the period JSON (`period-report/v1`) gains
  optional `accessDate` and `beyondListingPosition` in `limitations.declared[]`.
- Public methodology and known-limitations pages (PRD F-WEB-08, ADR-0016): `emctl public
  [--docs DIR] [--out DIR]` writes `methodology.html` and `limitations.html`, static and
  self-contained, generated from `METHODOLOGY.md`, `LIMITATIONS.md` and the registry of the build
  (`internal/publicpages`). Every limitation and count cap shows its source link and access date
  (a repository source is named as such); a stale `LIMITATIONS.md`, a missing access date or
  forbidden wording is refused. A strict Markdown subset renderer (standard library) refuses
  constructs it does not know. The pages use the web app's colour tokens (light and dark), allow
  nothing but their own style element by CSP, and are deterministic (source hashes in the
  footer). Each provider package exports `DocsAccessDate`. Publishing the pages is a founder
  decision. E2E: `web/e2e/public.spec.ts` (axe in light and dark, keyboard, CSP, sources).
- Public feeds of the provider changelog (F-FEED-02 / FR-FEED-02): `emctl changelog` also writes
  `changelog.feed.json` (JSON Feed 1.1) and, with `--site-url URL`, `changelog.rss` (RSS 2.0). They
  list only the public changelog's entries; the `emserver` drift feeds remain the authenticated
  feeds. Not yet written by `emctl schedule --changelog-out`.
- Offline feed checks (FR-FEED-02, `internal/feedspec`): the required elements of JSON Feed 1.1 and
  RSS 2.0, each rule quoted from the specification (accessed 2026-12-16), with a negative test per
  rule; the drift feeds (renderers and `emctl watch feed` output) and the changelog feeds are
  checked. Not yet run through an external validator (`UNVERIFIED`).
- JSON Schema (draft 2020-12) for the Fixture Definition Language v1 (PRD F-FIX-01):
  `internal/fixture/fdl-v1.schema.json`, `$id https://evidencemesh.io/schemas/fdl/v1`, printed by
  `emctl fixtures schema`. Kept in step with the Go loader by tests: every fixture under
  `fixtures/` (probes included) and two "kitchen sink" sets validate; every negative test file of
  an unknown field or a wrong type is refused by both; 500+ generated mutations of shipped sets
  must get the same answer from schema and loader wherever the schema refuses (the loader is the
  authority and checks more: references, catalogue kinds, integral floats such as `3.0`, which
  JSON Schema counts as integers); the schema's properties match the Go types. The validator is
  a small test-only subset (no new dependency). FIXTURE_LANGUAGE §1.3.
- Golden `expectedHash` pins for every shipped fixture set (PRD FR-FIX-03): M365, Slack and Gmail
  sets and the probes now pinned with the simulator's, by name, version, `sourceHash`,
  `expectedHash` and counts. A content change without a new `metadata.version` fails; so does a
  new version without a pin.
- CI job `fixture-golden` (PRD FR-FIX-01): the golden, determinism and schema tests on Linux
  amd64, Linux 386, macOS and Windows (actions pinned by commit SHA, `core.autocrlf` off).
- Fixture registry (PRD FR-FIX-04; `internal/fixture/registry`, FIXTURE_LANGUAGE §7): each
  fixture set version with its `sourceHash` and `expectedHash`; the same name and version with
  other content is refused as **immutable**. Stores: memory, the run store's
  `<store>/fixtures.jsonl` (file lock, atomic writes, strict reading that fails closed) and
  PostgreSQL (`pgregistry`, migration `0001_fixture_registry.sql`; rows cannot be updated or
  deleted), all under one conformance suite; `scripts/test-postgres.sh` runs the PostgreSQL one.
  `emctl demo --store` and `emctl schedule` register their sets before the first run, so a changed
  set under a used version stops the run before anything is signed. `emctl fixtures register
  --store <dir> | --registry-dsn-env <VAR>` and `emctl fixtures list [--json]`.
- `GET /api/v1/fixtures` (permission `read`): the store's fixture registry, with `ETag`; 503
  `fixture-registry-unverified` for a registry file that does not verify. Read only: registering
  over HTTP (`409 immutable`) waits for the write-endpoint prerequisites (ADR-0013 §7b recommends
  `scenarios:request` for it).
- Silent-cap probes (PRD F-FIX-04, FR-FIX-05): registry entries of type **cap**
  (`model.CountCap`, `Caps()` next to each provider catalogue) with request, number, behaviour
  (`page`: the rest follows behind a continuation; `listing`: the rest is not returned), the
  collector that reaches the request, source URL and access date, and what is `UNVERIFIED`. The
  known-limitations registry is now **`lr-1.1.0`**: its hash covers the caps, and
  `LIMITATIONS.md` and `emctl limitations --json` list them. Entries: Graph `$top` 1,000,
  message delta `$filter` 5,000 and `$search` 1,000 (both without a collector yet); Gmail
  `maxResults` 500; Slack `limit` 999 and the 15-object non-Marketplace page; the simulator's own
  25-item silent listing cap. (Introduced without reclassifying any finding under `rs-1.3.0`;
  `rs-1.4.0`, above, classes the items beyond a listing cap as `expected`.)
- Fixture `caps` generator (FIXTURE_LANGUAGE §5.1): containers of cap−1, cap and cap+1 items around
  a named registry cap (up to 10,000 items per container). Probe fixtures for every cap under
  `fixtures/probes/`. `emctl fixtures validate` refuses a probe whose cap is unknown or whose
  number, kind or provider differ from the registry.
- `emctl probe caps`: runs the simulator's cap probes offline and applies the deterministic count
  check (`limits.EvaluateProbe`: exactly the documented count per container, the rest COMP-001
  findings and nothing else; under `rs-1.4.0` those findings must also be classed `expected`
  under the cap, counted as `covered`, and the cap probe's run verdict is PASS); exit status 1
  when a probe differs from the registry. `--coverage`
  fails unless every cap has a probe crossing it (also a test, so CI).
- Simulator knob `SilentListingCap` and profile `silent-listing-cap`: a listing returns at most 25
  items with no next cursor and an agreeing total. `emctl demo --fixtures fixtures/probes/sim
  --drift silent-listing-cap` seals a verifiable pack with one COMP-001 finding (PASS under
  `rs-1.4.0`, the finding classed `expected`; the demo prints the registered cap on a `limits` line).
- Scope manifests and `SCOPE_EXCESS` (PRD FR-SEED-04; part of F-EVD-04/FR-EVD-04 "granted
  scopes"). Every connector declares its least-privilege API scopes per role (seed, collect,
  verify), each cited to the provider's documentation with an access date
  (`sim/m365/gmail/slack.ScopeManifest()`; tables in `docs/providers/*.md` §3). Each run records
  the declared manifest, the scopes the identities were granted and the derived warnings in the
  signed manifest (`configuration.scopes`) and adds an optional `scopes` component to the
  configuration fingerprint. Granted scopes come from the token response's `scope` (Gmail
  collector; the simulator's new `POST /oauth/token`) or Slack's `x-oauth-scopes` header; M365
  grants are not observable (the token response carries none and Microsoft says not to read the
  token), so M365 packs record the declared permissions only. A role granted a scope it does not
  declare gives `SCOPE_EXCESS <role>: <extra scopes, sorted>`; fewer scopes give no warning. New
  verifier check **V19** recomputes the warnings and passes with a caveat when one is recorded;
  the run report (HTML and PDF section B), `emverify`, `emctl demo` and the API/web run detail
  (as the V19 check) show it. The warning is configuration-level: findings, verdict and result
  hash are unchanged, so there is **no rule-set change** (still `rs-1.3.0`) and committed packs
  `rs-1.0.0`..`rs-1.3.0` verify as before (V19 "not recorded"). Simulator profile knobs
  `ExtraScopes` / `WithheldScopes` and the named profile `scope-excess`
  (`emctl demo --drift scope-excess`).
- Per-assertion acceptance criteria (PRD FR-EVD-03 / F-EVD-03), criteria version **`ac-1.0.0`**
  (no rule-set change; results, `resultHash` and verdicts unchanged): the signed plan
  pre-registers one explicit criterion per assertion (`plan.assertionCriteria`), derived by a
  fixed rule from the fixture and the rule catalogue: one per rule except transport (STRUCT-001
  only with a registered baseline) and one per compared field of each kind, each with its
  population ("100% of 209 expected items") and the purpose-built note (FSR-G-218 §7.3.3). An
  optional customer requirement profile (`requirement-profile/v1`, `emctl demo
  --requirement-profile FILE`) adds requirement references and thresholds; the plan records its
  ID and SHA-256. The manifest records the met / not met / not assessed assessment
  (`criteriaAssessment`, outside `results`). New verifier check **V20** "Acceptance criteria
  assessed" checks the criteria and recomputes the assessment from the recomputed results; packs
  without criteria (all committed rule-set test packs) pass it as "not applicable". Shown in the
  run report (HTML and PDF sections C and E), the period report (HTML, PDF and period-report/v1
  section H: `runs[].criteria`, `acceptanceCriteria`), the API run detail
  (`manifest.criteriaAssessment`) and the web app's run page. EVIDENCE_PACK_SPEC §5.1, §6.2, V20.
- Finding traceability (PRD FR-ENG-06, NFR-AUD-01), rule set **`rs-1.3.0`** (switch
  `FindingTrace`; same 20 rules and catalogue hash, no verdict changes): every finding carries
  its rule's error-taxonomy `category` and `requests`, the sequence numbers of the request rows in
  `collection.json` whose responses are its evidence, beside the fixture key, `rawRef` and rule ID
  it already had. Rows are chosen by a fixed rule per finding (`reconcile.linkRequests`); a new
  schema path (STRUCT-001) links the first response showing it (`reconcile.FingerprintSources`);
  COMP-003, ORDER-001 and a new STRUCT-001 path also carry a `rawRef`. New verifier check **V18**
  "Finding evidence links resolve": category matches the rule, every linked row is in
  `collection.json`, every linked capture is in the pack. Packs of `rs-1.0.0` to `rs-1.2.0`
  recompute exactly as before: their findings have no links, V18 passes as "not applicable", and
  V10 fails if a finding in them carries `category` or `requests`. An `rs-1.3.0` test pack is
  committed (`internal/evidence/testdata/rulesets/rs-1.3.0`). Shown in the run report (HTML and
  PDF "Evidence" column), the API drift issue detail (`category`, `requests`; for an older pack
  the category comes from the rule catalogue and `requests` is empty) and the web app's drift
  issue page. Manifest schema stays v1 (optional fields, pre-release note in EVIDENCE_PACK_SPEC
  §10).
- Multi-rule-set verification (PRD F-ENG-07, EVIDENCE_PACK_SPEC §10 rule 4): a registry of
  released rule sets (`internal/reconcile/rulesets.go`) keeps, per rule set, its frozen catalogue
  and catalogue hash, the verdicts it can give and the behaviour that differs between rule sets.
  `emverify` recomputes a pack's results (V14) under the rule set the pack names, so packs sealed
  under `rs-1.0.0` verify again. V10 ("Rule set released and known to this verifier") fails with
  the reason for an unknown rule set ("newer than this verifier" or "not a released rule set"),
  and for a pack that contradicts its rule set (for example `SEED_INCOMPLETE`, a seed check or a
  seed read-back in an `rs-1.0.0` pack, a settle window or stability re-read in an `rs-1.1.0`
  pack, or finding evidence links in an `rs-1.2.0` pack); V14 then fails without a recomputation. `emverify
  --rule-sets` lists the rule sets a build has. Real packs sealed by the `rs-1.0.0`, `rs-1.1.0`,
  `rs-1.2.0` and `rs-1.3.0` builds are committed as test data and must keep verifying. Procedure for adding a rule set:
  EVIDENCE_PACK_SPEC §10.
- Browser end-to-end tests of the web app against the real server (PRD FR-WEB-01..04, FR-WEB-07
  in part): `make e2e` / `scripts/e2e.sh` builds `emserver` with the app embedded, writes a
  simulated store with fixed scheduler clocks (a missed day, a confirmed and resolved drift, an
  open drift, a polled local change feed linked to an issue), starts the server on a free loopback
  port and runs Playwright in Chromium (`web/e2e`, 28 tests): the Overview matrix with status text
  and icon and axe-core in light and dark themes; run filters and the evidence pack ZIP download
  verified by `emverify` (a changed copy fails); a Change Event download 3 clicks from the
  Overview; the pack preview refusing to exclude a FAIL run (app and API); gaps, weekly, provider
  changes, the alerts:admin 403 explanation, the CSP, the theme and keyboard-only journeys. CI job
  `e2e`. Dev dependencies `@playwright/test` and `playwright-core` 1.63.0, `@axe-core/playwright`
  4.14.1. web/README.md, "E2E tests", lists what is not covered yet and why.
- Settle window before the seed read-back (PRD FR-SEED-02). A seed verifier may declare a
  provider-specific window (`provider.SeedSettler`); the plan pre-registers it
  (`plan.seedSettle`: window, first and maximum backoff in milliseconds, source), so it cannot be
  changed after the results are known. Items not yet read back as planted are re-read with
  doubling backoff until all are proven or the window, counted from the first round, ends; no
  round starts after the deadline; every round's raw responses ship in the pack. The read-back
  records the window it followed (`seedReadBack.settle`, per-read `round`, `readAt`,
  `earlierCaptureRefs`); `reconcile.CheckSeed` proves nothing when the record does not match the
  plan and ignores a read from a round after the deadline. Simulator: documented window 2 s,
  knob `Profile.VisibilityDelay` with an injectable clock, profiles
  `visibility-lag-within-settle` (scored as usual) and `visibility-lag-beyond-settle`
  (SEED_INCOMPLETE). Microsoft 365, Gmail and Slack: not configured, because no official
  documentation stating a read-after-write delay has been cited (UNVERIFIED) and they do not
  implement seed verification yet.
- Stability re-read before a drift is confirmed (PRD FR-SEED-05). After collection, every item
  of a COMP-001 finding not covered by a limitation is read back again by provider ID
  (`collection.stabilityReadBack`, pre-registered as `plan.stabilityReRead`);
  `reconcile.CheckStability` records `results.stabilityCheck`. An item absent or changed on the
  re-read is labelled `tenant-instability-suspected` and the run is SEED_INCOMPLETE, so it is
  never confirmed as provider drift; a pre-registered re-read that is missing leaves the items
  unproven. The drift ledger records `tenantInstability` and `stabilityVerified` per run and
  `stabilityVerified` on COMP-001 events; the `seed-incomplete` alert lists the items as tenant
  instability and a COMP-001 drift alert says the item was still present on a direct read;
  `emctl demo` and `emctl schedule` print `settle` and `stability` lines; `emverify` prints the
  re-read. Simulator knob `Profile.LostAtFirstListing`, profile
  `seed-item-lost-during-collection`. `scripts/demo.sh` step 5c. METHODOLOGY §3a and §3b,
  RULES.md, EVIDENCE_PACK_SPEC §5, §6.1, §10, §11.
- Synthetic-content check in the fixture loader (PRD FR-FIX-06, NFR-PRIV-01): a fixture whose
  content is not provably synthetic is refused before expansion with a stable code:
  `FDL-EMAIL-DOMAIN` and `FDL-URL-DOMAIN` (addresses and hosts must be on RFC 2606 / RFC 6761
  reserved domains or on a test tenant domain passed explicitly), `FDL-IP-ADDRESS` (RFC 5737 /
  RFC 3849 documentation ranges only), `FDL-PHONE-NUMBER` (no run of 7+ digits unless
  allow-listed; fictional phone ranges are UNVERIFIED and not accepted by default) and
  `FDL-PERSONA` (`author`, `user` and tenant-domain local parts from a fabricated-persona list).
  `emctl fixtures validate --tenant-domain D --allow-number N`; `fixture.Policy` with
  `ParseWithPolicy`, `LoadFileWithPolicy`, `LoadDirWithPolicy`. No real tenant domain is
  committed. All shipped fixtures pass unchanged; negative fixtures for each code in
  `internal/fixture/testdata/invalid`. FIXTURE_LANGUAGE.md §1.2.
- `emctl report --as-of RFC3339` (with `--period` or `--pack`, HTML, JSON and PDF): fixes the
  report time (`generatedAt`, section A `reportDate`) so two reports of the same pack are
  byte-identical. UTC with a `Z` suffix and whole seconds only; anything else exits 2. Default
  stays the current time. PERIOD_PACKS.md §3.
- Endpoint allow-list for every provider integration (PRD FR-REC-02): `provider.AllowList` with
  one entry per documented endpoint (role collect, seed, verify or auth; method; path template;
  documentation link) for Microsoft 365, Gmail, Slack and the simulator. Every request, including
  server-returned nextLinks and file URLs, is checked before a token is requested; a request off
  the list, or on it for another role (a seeding write from the collector), fails with an
  allow-list error. `internal/provider/endpointscan` fails the build when provider source builds a
  path that is not on the list or names a URL off the listed origins. Rule set unchanged
  (`rs-1.1.0`): no verdict depends on it.
- Fixture loader error codes (PRD FR-FIX-02): every refused fixture file fails with a stable code
  (`FDL-ANCHOR`, `FDL-ALIAS`, `FDL-CUSTOM-TAG`, `FDL-FLOAT`, `FDL-UNKNOWN-FIELD`,
  `FDL-DUPLICATE-KEY`, `FDL-MULTIPLE-DOCS`, `FDL-TYPE`, `FDL-SYNTAX`) before expansion; negative
  fixture files for each code in `internal/fixture/testdata/invalid`. FIXTURE_LANGUAGE.md §1.1.
- `sizes` fixture generator (PRD F-FIX-02): content exactly at, below or above a size threshold
  declared, with its source, in the provider's kind catalogue (`model.SizeThreshold`). The
  Microsoft 365 `mail.attachment` kind declares the single-request upload limit ("under 3 MB").
  FIXTURE_LANGUAGE.md §6.1.
- Overview: provider × evidence-type matrix (PRD FR-WEB-01, UJ-1). Rows are providers, columns
  evidence types, grouped from `GET /api/v1/streams` (no API change). Each cell shows the most
  severe latest verdict of its test streams as text and icon (never colour alone), the last run
  and last PASS with links, open drift issues and gap slots with links; a combination without a
  test stream or without a run says "not tested". The status rules are printed with the table.
- Forbidden-terms lint (PRD FR-EVD-12) on every outward text that lacked it: alerts in every
  channel (webhook and JSONL JSON, Slack, Teams, email, text line), the Atom, JSON Feed and RSS
  drift feeds, the weekly report JSON and email subject and text, the public changelog JSON, and
  any mail sent by `Email.SendMail`. Each renderer lints its own output and refuses it; a refused
  alert is a failed delivery (class `rejected`) in the delivery history. Verbatim third-party
  text (a gap's recorded detail, a provider change's title and summary, a link's rationale) is set
  aside as quotation, as the PRD wording rules allow. The lint moved to `internal/wording` (no
  dependencies; `report.LintText` and `report.LintHTML` remain) and gained `LintJSON`.
- Alert delivery retries and delivery history (PRD FR-ALR-03, ALERTS.md §2). Each alert to each
  destination is a delivery with a stable ID, sent by the signed webhook as `Idempotency-Key`.
  Within a dispatch a failing delivery is retried up to 4 times with exponential backoff and
  equal jitter (`--retries`, `--retry-base`; `--alert-` prefixed in `emctl schedule`);
  `Retry-After` on 429/503 is honoured; HTTP 4xx other than 408/429, SMTP 5xx and unsendable
  messages are not retried. A delivery still failing 24 hours after its first attempt, or refused
  for good, is `failed`: it stops holding back the alert cursor, is printed as an
  `ALERT ops delivery-failed` line and makes `emctl alerts` exit 1. A destination that accepted an
  alert is no longer sent it again because another destination was down. Every attempt is
  appended to `<store>/alerts.deliveries.jsonl` (time, destination host, outcome, HTTP status,
  error class, redacted error; never a URL path or query, secret or payload).
  `emctl alerts history` lists deliveries or attempts; `emctl alerts redeliver --delivery ID`
  resends a failed one; delivery tests are recorded too.
- Web app **Alert deliveries** page (`/alerts`, `/alerts/:deliveryId`) over
  `GET /api/v1/alerts/deliveries`: totals by state, a state filter, the deliveries with their last
  outcome, and one delivery's every attempt (time, destination kind and host, outcome, HTTP status,
  error class, redacted error, retry wait or `notBefore`). Read only. A 403 says the page needs the
  `alerts:admin` permission. web/README.md.
- `GET /api/v1/alerts/deliveries`: the alert delivery history, read only. The first route that
  needs `alerts:admin` (ADR-0013 "Manage subscriptions"); a caller with `read` only, including a
  loopback server without authentication, gets 403.
- Per-item Merkle inclusion proofs (PRD F-EVD-11 / FR-EVD-13): `emctl proof --pack DIR|ZIP
  (--item KEY | --provider-id ID | --index N) [--tree collection|ground-truth]` exports a
  self-contained proof (schema `item-proof/v1`) that one item record was part of a sealed run,
  without the other items; `emverify --proof FILE [--item KEY] [--run RUNID]` verifies it offline
  with checks I01–I12. Proofs use the roots and counts the signed manifest and plan already carry,
  so every existing v1 pack can produce them. EVIDENCE_PACK_SPEC.md §14; VERIFYING_EVIDENCE.md;
  demo step 4b. The Merkle code is tested against the 98 inclusion-proof probes of the
  transparency-dev/merkle reference implementation.
- Period Validation Evidence Report as JSON: `emctl report --period DIR --format json` writes
  schema `period-report/v1` (`internal/report/period-report-v1.schema.json`, embedded) from the
  same model as the HTML and PDF. Every FR-EVD-05 section A–P is present in order with its clause
  tags as `clauseRefs`, or `[]` with an explicit `clauseNone` reason (FR-EVD-06), plus `empty` and
  `emptyStatement`. Deterministic bytes (golden test); wording lint on every string; tests validate
  real period packs against the schema. EVIDENCE_PACK_SPEC.md §12.6.1.
- Public demo on Vercel (ADR-0015): `scripts/vercel-demo.sh` stages a read-only demo (the real API and web app over a simulated run store, public keys only, a "simulated data" banner) and deploys it with `--deploy`; `deploy/vercel/server` refuses any non-simulated stream or private key.
- Project brief, Phase 0 research, product concept and PRD, ADR-0000…0005, GATE log.
- Fixture Definition Language v1 and three simulated fixture sets (mail, chat, files).
- Simulated provider with switchable behaviour regressions.
- Reconciliation rule set `rs-1.0.0` (20 rules); rule table in RULES.md generated from code.
- Seeded defect suite (21 item defects, transport defects, controls).
- Signed evidence packs: pre-registered plan, DSSE/Ed25519 signatures, RFC 3161 time-stamps,
  RFC 6962 Merkle commitments, offline verifier with independent result recomputation.
- `emctl` and `emverify` CLIs; offline demo script used by CI.
- Public methodology and verification procedure.
- Configuration fingerprint in every manifest (verifier V16); drift events name our own
  configuration changes.
- Request telemetry: start time, duration, allow-listed response headers.
- Period Validation Evidence Pack: `emctl demo --store`, `emctl bundle`, `emverify` checks P01–P09
  (completeness: no run in the period can be left out) and P10 (`--previous`, continuity between
  packs). Persisted development TSA for run stores.
- Microsoft 365 mail connector (Graph v1.0), tested against a contract fake.
- Slack channel-message connector (`internal/provider/slack`): conversations.history/replies,
  threads, edits, deletions, reactions, file upload and download with SHA-256, cursor paging,
  429/Retry-After. Contract fake, fixture `slack-messages-core`, `docs/providers/slack-messages.md`.
  Transport defects reach nested cursors (`faults.JSONShape.CursorPath`, `faults.SlackShape`).
- Gmail connector (`internal/provider/gmail`): labels, attachments, threads, trash/restore,
  label moves, nextPageToken paging, rate-limit retries, optional history evidence; service
  account with domain-wide delegation (RS256 via `crypto.Signer`); fixture `gmail-messages-core`;
  `docs/providers/gmail-messages.md`; `faults.GmailShape`.
- Kind-scoped known limitations also cover container-level findings (`GroundTruth.ContainerKinds`).
- Declared listing order per kind (`creation`, `creation-desc`, `unspecified`); COMP-005
  page-boundary analysis is skipped when the order is not documented (M365 messages).
- Signed publisher key history (FR-EVD-11, ADR-0007): verifier check V17 and the P02 extension;
  `emverify --key-history`; `emctl keygen` starts a history; `emctl keys show|init|rotate|revoke`;
  every pack ships `keys/history.jsonl`.
- Period Validation Evidence Report: `emctl report --period DIR [--previous DIR]`, produced only
  from a period pack that verifies.
- M4 job queue (ADR-0002, in memory with a state file) and scheduler: `emctl schedule` runs
  streams on a cadence and re-collects a suspected drift after `confirmDelay`.
- Transport defect suite for any provider's list shape (`faults.GraphShape`), with a pagination
  loop defect the collector must refuse and a throttling control without `Retry-After`; run
  through the Graph collector.
- Digest-statement signatures (ADR-0008): a signer with a message limit (for example a KMS) signs a
  small statement naming the payload file's type, SHA-256 and size; verifiers accept both forms.
- Microsoft Entra client-credentials token source with a certificate credential (PS256 client
  assertion) for Graph.
- Gap entries in the drift ledger (FR-DRF-07): the scheduler records every scheduled slot without
  a run (`missed`, `skipped`, `failed`); period packs list them (`gaps`, `gapSlots`), P05 checks
  them, and the period report shows them.
- Published ledger heads (ADR-0009, NFR-REL-01): `emctl heads` appends a signed, time-stamped
  `{entries, headHash}` to `<store>/heads.jsonl`; `emverify --heads` and `emctl report --heads`
  add check P11 (the pack's ledger extends every head published before it).
- Alerts (`internal/alert`, `emctl alerts`, `emctl schedule --alerts | --alert-webhook`): drift
  transitions and gaps from the ledger, delivered at least once with a cursor; text, JSON lines
  and HMAC-signed webhook sinks.
- Change watcher and drift feed (`internal/watch`, `emctl watch poll|list|suggest|link|feed`):
  RSS/Atom, Discovery-document and OData CSDL (Graph `$metadata`) sources with conditional GET
  and an optional candidate focus, hash-chained change and link
  logs, rule-based drift candidates (FR-WAT-03), rule-based link suggestions and person-recorded
  links (FR-WAT-04), deterministic Atom drift feed. API: `GET /api/v1/changes` and
  `GET /api/v1/feed.atom` (`emserver --watch-dir`).
- `emctl schedule --watch-sources FILE [--watch-dir DIR] [--watch-interval 24h]`: the scheduler
  also polls the change watcher after jobs (best effort, never stops collection).
- `emctl schedule --changelog-out DIR [--changelog-delay 168h]`: the scheduler keeps the public
  provider changelog files current, as of its clock; rewritten atomically and only when their
  content changes. Files only, never published (legal question #12).
- Per-stream last PASS (FR-WEB-01): `GET /api/v1/streams` adds `lastPass` (the newest PASS run,
  null when the stream never passed); the web app's Overview shows a "Last PASS" column and links
  the PASS run when it is older than the last run.
- Reproducible release builds (FR-CLI-02): `make release VERSION=…` / `scripts/release.sh` builds
  emverify, emctl and emserver for linux, darwin and windows (amd64, arm64) from the committed
  tree, with `SHA256SUMS` and a CycloneDX 1.6 SBOM per binary (`tools/sbom`, from the binary's
  embedded build information, deterministic). CI job `reproducible` (`make release-check`)
  builds every binary twice from two paths and fails unless they are byte-identical.
  `docs/RELEASING.md` explains how to check a release; signing is a founder decision.
- API token expiry (FR-API-04, part): `emctl tokens new --expires 90d|12h|never` (default 90
  days) stores `expires` in the token file; the server refuses an expired token from that instant
  (log reason `expired token`); `emctl tokens list` shows expiry.
- Email alert sink (`alert.Email`, `emctl alerts --email-to`, `emctl schedule --alert-email-to`):
  one plain-text message per alert over SMTP with STARTTLS or implicit TLS (plain text only to
  loopback), optional AUTH PLAIN with the password from an environment variable, and a
  Message-ID derived from the alert ID for de-duplication.
- Chat alert sinks (`alert.Chat`, `emctl alerts --chat slack|teams`, `emctl schedule
  --alert-chat`): Slack incoming webhooks (escaped mrkdwn text) and Microsoft Teams Workflows
  webhooks (Adaptive Card 1.2), paced to each tool's documented rate limit; the webhook URL comes
  only from an environment variable and never appears in errors.
- API authentication (ADR-0010): OpenID Connect sign-in for people (authorization code flow
  with PKCE S256, state and nonce; ID tokens validated per OpenID Connect Core §3.1.3.7 with
  RS256/ES256 only; standard library only, `internal/oidc`) with server-side sessions and an
  opaque `__Host-em_session` cookie; explicit allow-list (`--oidc-allow-email`, `-domain`,
  `-subject`); API tokens for automation (`Authorization: Bearer emt_…`, SHA-256 hashes only,
  `emctl tokens new|list|revoke`, `internal/apitoken`); `GET /auth/login`, `GET /auth/callback`,
  `POST /auth/logout` (Origin check), `GET /api/v1/me`; `401 unauthenticated` with
  `WWW-Authenticate: Bearer` and `securitySchemes` in `openapi.yaml`; audit log lines.
  `emserver` now refuses a non-loopback `--addr` without authentication unless
  `--no-auth-behind-proxy` is given.
- `emserver` serves the web app at `/` when built with it (`make build-full`, `-tags webui`),
  with its own strict CSP; `--no-web-app` turns it off.
- Web app first slice (`web/`, M7): read-only dashboard over API v1 with generated API types,
  strict CSP, WCAG 2.2 AA checks; `make web-check`, `make web-dev`; CI job `web`.
- Weekly Drift Report (FR-ALR-04): `emctl weekly` writes `weekly-<week>.json` and `.html` for an
  ISO week from the verified ledger and change log; `emctl schedule --weekly-out DIR` writes the
  last complete week's report once.
- `GET /api/v1/weekly` and `GET /api/v1/weekly/report`: the Weekly Drift Report as JSON and HTML.
- `GET /api/v1/heads`: published ledger heads, verified, with whether the served ledger still
  contains each (`consistent: false` reveals a rebuilt ledger).
- `emserver` and the read-only HTTP API v1 (`internal/api`): OpenAPI 3.1 contract; streams, runs,
  run detail with verification checks, HTML report, drift events and issues, gaps; RFC 9457
  errors; 503 when the ledger does not verify; security headers, Host allow-list, no CORS,
  loopback by default.
- API pagination for `GET /api/v1/drift/events`, `/api/v1/drift/issues` and `/api/v1/gaps`
  (`limit` 1–500, default 100; `cursor`; `nextCursor`, null on the last page), in the same
  order as before. Cursors are anchored on the hash of a ledger entry: a cursor from a replaced,
  rebuilt or truncated ledger (or, for issues, a ledger that grew) gives `409 ledger-changed`
  instead of silently skipping items.
- Strong `ETag` (SHA-256 of the body) and `If-None-Match` → `304` on the ledger-derived JSON
  lists (streams, runs, drift events and issues, gaps, heads, changes, weekly). The ledger is
  verified before the comparison, so `503 ledger-unverified` is never hidden by a `304`.
- Web app: "Load more" on the Drift and Gaps pages (`useInfiniteQuery`); a `409 ledger-changed`
  hides the pages loaded so far and offers to load the list again from the first page.
- PDF reports (PRD F-EVD-05, FR-ALR-04; ADR-0011): a deterministic, standard-library-only PDF writer
  (`internal/report/pdf`: A4 layout, tables whose header repeats after a page break, clause-map
  margin column, "Page N of M", structural check and text extraction) and `report.RenderPDF`,
  `RenderPeriodPDF`, `RenderWeeklyPDF` with the same wording, clause maps and scope statements as
  the HTML, checked by the same wording lint. The same data gives a byte-identical file.
  `emctl weekly` and `emctl schedule --weekly-out` also write `weekly-<week>.pdf`;
  `emctl report --pdf` writes the run or period report as PDF next to the HTML and prints its
  SHA-256. Not PDF/A yet (fonts not embedded).
- Weekly Drift Report by email (FR-ALR-04): `emctl weekly --email-to` and `emctl schedule
  --weekly-email-to` send the report with the PDF and JSON attached (the files on disk; the PDF must
  render from the JSON or nothing is sent), a plain-text summary with the SHA-256 of each
  attachment and the ledger head hash, and a Message-ID derived from the report. The scheduler sends
  each week once and records it in `weekly-<week>.sent.json`. New `alert.MailMessage` (deterministic
  MIME multipart) and `Email.SendMail`, over the alert email transport.
- Alert routing (PRD UJ-5): `emctl alerts --routes FILE` and `emctl schedule --alert-routes FILE`
  send matching alerts to further webhooks, Slack/Teams chats or email addresses, filtered by
  provider, evidence type, stream pattern, kind, drift state and severity. The file names
  environment variables for credentials and is checked before anything is sent.
  `emctl alerts --dry-run` shows which routes each pending alert would go to.
- Known-limitations registry (F-ENG-04, `internal/limits`): the providers' documented limitations
  gathered under a version (`lr-1.0.0`) and a content hash pinned by a test; every entry is checked
  (ID, rule in the rule set, a kind and field from the provider's catalogue, a reason, an https
  provider source). `emctl limitations [--json | --write FILE]`;
  `docs/methodology/LIMITATIONS.md` is generated from the code and a test keeps it current.
- `emctl alerts --test`: one delivery-test alert (kind `test`, no ledger entry, no test result) to
  every destination, routes included whatever their filter; reports each and exits 1 on any
  failure (PRD FR-WEB-05 test-send).
- Customer templates (FR-EVD-10, F-EVD-09, F-DRF-07): `emctl templates` writes four separate,
  editable, unsigned documents as DOCX and Markdown, marked "To be completed and signed by the
  customer": end-user requirements, statement of validation/verification completion (FSR Code
  24.13), change impact assessment (24.9.18) and reviewer attestation, plus `templates.json` with
  the SHA-256 of each file. Facts are copied only from verified run packs, period packs, drift
  ledgers and the change-watcher log; the impact assessment is pre-filled with a drift issue's
  transitions, run IDs, manifest hashes, our configuration-change attribution and linked provider
  change entries. A structural check refuses any pre-filled assessment, conclusion, decision or
  authorisation field, and a validity-language lint extends the forbidden-terms lint. Output is
  byte-identical for the same inputs. `internal/templates`, `docs/user-guide/TEMPLATES.md`;
  demo step 9.
- Drift issue detail (PRD F-WEB-02, UJ-2): `GET /api/v1/drift/issues/detail?stream=&signature=`
  returns one issue with its transitions, open since / resolved at, the rule's catalogue
  description, the findings of its signature in the first and last runs that saw it, the
  affected item's canonical record before (last PASS run before the issue appeared) and after
  (first run that saw it) with the recorded request, and the configuration fingerprint
  comparison. Packs are verified on the request; one that is missing, mismatched or unverified
  contributes nothing and says why. `ETag`/`304` like the lists. Web app: `/drift/issue` page
  (header, what changed, side-by-side JSON line diff marked with -/+ text, our configuration,
  state history), linked from the Drift page's issues and events and the Weekly page's open
  issues. Linked provider changes (`changeLinks`, from the watcher's verified link log, with
  who linked them and why) are shown with the issue. Not yet: raw response bodies, page tokens.
  The recommended action and the Change Event export are in the Change Event (below).
- Downloads (PRD UJ-3 "download the proof", FR-WEB-03): `GET /api/v1/runs/{runId}/pack` serves
  the run's evidence pack as a deterministic ZIP (entries sorted, stored, fixed 1980-01-01 time,
  no extra fields) only when the pack matches the ledger and verifies on the request; the server
  reads each file once (regular files at pack-layout paths only, through `os.Root`), verifies
  exactly those bytes and archives them; otherwise `409 pack-not-verified` (or `409
  pack-too-large` over the 256 MiB download limit). `GET /api/v1/runs/{runId}/report.pdf` and
  `GET /api/v1/weekly/report.pdf?week=` serve the PDFs of ADR-0011 from the same data and gate as
  the HTML reports. Each download carries `ETag` (SHA-256, `304` on `If-None-Match`), an RFC 9530
  `Repr-Digest` and `Content-Disposition: attachment`. Web app: "Download evidence pack (ZIP)"
  and "Download report (PDF)" on the run page (with the `emverify` command for the unzipped
  pack), "Download PDF" on the Weekly page. Not built: period packs over the API.
- JSON and RSS drift feeds (F-FEED-02): `GET /api/v1/feed.json` (JSON Feed 1.1,
  `application/feed+json`) and `GET /api/v1/feed.rss` (RSS 2.0, `application/rss+xml`), and
  `emctl watch feed --format json|rss`. Every format holds the same items as the Atom feed, built
  by one function. The JSON feed adds an `_evidencemesh` extension with each item's structured
  fields. RSS needs an absolute site link, so `emserver --public-url` (new) enables it; the URL
  comes from configuration, never from the request. Deterministic; OpenAPI schemas and contract
  test. The web app links to the Atom and JSON feeds.
- Public provider changelog (F-FEED-01, FR-FEED-01): `emctl changelog` writes `changelog.html`
  and `changelog.json` listing only confirmed drift with no configuration change anywhere in the
  episode and a person-recorded `documented` or `undocumented` link, after a publication delay
  (`--delay`, default 7 days). Each entry has the date, provider, evidence type, a one-line
  description, the rule's severity, class and error category, and the provider notices.
  Deterministic for a given `--as-of`. Writes files only: publishing waits on legal question #12.
  Guide: `docs/user-guide/PUBLIC_CHANGELOG.md`. It also holds the provider × evidence-type
  matrix as of the cutoff (not tested / drift published / drift under review, never shown as the
  provider's / inconclusive / no confirmed drift), by fixed rules printed with it.
- PostgreSQL job queue (ADR-0002, `internal/queue/pgqueue`): `queue.Queue` and `queue.Inspector`
  with the in-memory queue's semantics (lease order, expiry, deterministic backoff, max attempts,
  permanent failures, per-lock-key exclusion). Leasing with `SELECT … FOR UPDATE SKIP LOCKED`;
  per-tenant exclusion by a partial unique index; times stored as int64 nanoseconds and IDs with
  `COLLATE "C"`; time only from the caller, so simulated clocks work. Embedded, versioned
  migration (`schema_version`, idempotent, advisory-locked `Migrate`). Driver `github.com/lib/pq`
  v1.12.3 (no dependencies); pgx was not used because the releases that build with Go 1.24 have
  known vulnerabilities (ADR-0002 implementation notes).
- Shared queue conformance suite (`internal/queue/queuetest`), run against the in-memory and the
  PostgreSQL queue: a differential transcript compared step by step, and concurrency cases under
  `-race`. `scripts/test-postgres.sh` runs the PostgreSQL tests against a throwaway local
  PostgreSQL 16 cluster; CI job `postgres` runs them against a `postgres:16` service container.
- `emctl schedule --queue-dsn-env NAME` keeps the job queue in PostgreSQL; the DSN is read only
  from that environment variable and never printed. Stream state stays in the state file.
- Period pack preview (PRD UJ-4 steps 1–3, F-WEB-04, ADR-0012): `GET
  /api/v1/packs/preview?from=&to=[&streams=]` shows what `emctl bundle` would put into a period
  pack, from the verified ledger: every run of the period and streams with its verdict (flaky runs
  marked), per-stream counts, gaps, drift events, issues open at the period end, plan versions,
  configuration fingerprints, the known-limitations registry, blockers, and the exact `emctl
  bundle` and `emverify` commands (with `$EM_…` placeholders, never server paths). Builds, signs
  and stores nothing. No parameter excludes a run: any other parameter is `400` saying so, and
  `completeness.runsCanBeExcluded` is always `false` (FR-EVD-07). Whole-second RFC 3339 periods,
  both ends inclusive; `ETag`/`304`. The selection is `bundle.Select`, now shared by `emctl
  bundle`, `emverify` (P05/P06) and the preview; tests show the preview equals the built index
  and that the shown command builds a pack with exactly the previewed runs. Web app: **Packs**
  page (UTC day range, stream checkboxes, runs labelled "Included, cannot be excluded", copyable
  commands). User guide `docs/user-guide/PERIOD_PACKS.md`. Not built: generating the pack on the
  server (ADR-0012 slice 2).
- `emctl bundle` and `bundle.Build` refuse period bounds with fractional seconds, and the default
  `--to` (now) is truncated to the second. The pack index records its period to the second, so a
  fraction made the index and the run selection disagree and the pack failed P05.
- Authorisation (FR-ADM-02, FR-API-04, ADR-0013), enforced server-side in one place:
  - every API route declares a permission, and `api.New` refuses one that does not;
  - permissions follow the PRD §9.11 matrix (`internal/authz`; a test reads the matrix from the
    PRD); all current routes need `read`, and `pack:generate`, `alerts:admin` and the rest are
    reserved for write endpoints.
  - **API token scopes:** `emctl tokens new --scope read|pack:generate|alerts:admin`
    (repeatable, default `read`); `emctl tokens list` shows them; token lines without `scopes`
    keep working with exactly `read`.
  - **Roles for people:** `emserver --roles FILE`, a strict JSON file (subject or verified email
    → Owner, Admin, Quality Reviewer, Analyst, Viewer, External Auditor), re-read when it
    changes; an invalid file stops the start, and a file broken while running refuses everyone.
    A person the file does not name, and an External Auditor (until pack-scoped grants exist),
    get no permission. Without `--roles` every allowed person can read, as before.
  - **Errors:** a missing permission is `403` with the new problem type `forbidden` (tokens also
    get `WWW-Authenticate: Bearer error="insufficient_scope"`).
  - **`GET /api/v1/me`** now reports `role`, `scopes` and `permissions`; the web app shows the
    role next to the signed-in person and explains a 403.
  - User guide `docs/user-guide/ACCESS.md`.
- Several processes per run store (ADR-0014):
  - `emctl schedule` holds `<store>/schedule/<name>.lock` and refuses a second scheduler process
    for the same store and schedule, naming the holder;
  - `emctl schedule --worker` (with `--queue-dsn-env`) adds processes that only lease and run
    jobs; each process leases under its own holder ID (`emctl-<host>-<pid>-<n>`);
  - `drift.LedgerFile`: every ledger append locks `<ledger>.lock`, re-reads and verifies the
    whole ledger, refuses a ledger that no longer extends what the process saw, and saves
    atomically; `internal/filelock` (`flock(2)` from Go's standard library);
  - alert delivery, change-watcher polls and links, the scheduler's weekly report and the
    creation of a store's first key and development TSA each hold a lock;
  - checkpointed campaign steps are deferred (ADR-0014).
- `emverify` verifies a ZIP archive directly (PRD UJ-7, FR-WEB-03 "download → emverify passes"):
  `emverify [flags] PACK` takes a run pack or period pack as a directory or a ZIP, recognised by
  its signature; `--previous` too. The archive is read under strict rules (regular files under
  one top-level directory and inside the pack layout; no `..`, absolute paths, backslashes,
  colons, symbolic links, duplicate or case-colliding names, encryption, or methods other than
  Store and Deflate) and limits (100,000 entries, 256 MiB per file, 1 GiB in all, 64 MiB of
  central directory); a refused archive exits 2 with the reason. Files are decompressed once into
  memory and verified there (`evidence.VerifyFS`, `bundle.VerifyFS`), never extracted. New check
  Z01 reports the archive and fails on a CRC-32 mismatch. `internal/packzip` holds the writer the
  server uses for `GET /api/v1/runs/{runId}/pack` and the reader, sharing one set of layout rules
  (`evidence.PackPathAllowed`, `bundle.PathAllowed`). Documented in VERIFYING_EVIDENCE.md
  ("Verifying a ZIP archive"), with the manual `unzip` alternative.
- Period Validation Evidence Report: every pack-content section of PRD FR-EVD-05, in its order
  (A–P), in HTML and PDF, each with its clause tags in the margin (FR-EVD-06) and an explicit
  "none" statement when empty:
  - scope and applicability (cover), customer requirement profile (a placeholder supplied by
    the customer, never filled in), test specification ("applies to / does not cover", shared
    with the run report), pre-registered plans grouped by content, methodology version and rule
    sets, fixture summary (objects by kind, stress data), configuration fingerprints with the
    components that changed, run table;
  - **performance characteristics** per stream (F-ENG-08, FR-ENG-08): item and child-object
    completeness and repeatability over the N conclusive runs of the period, with N and the
    period stated; deterministic formulas in METHODOLOGY.md §8;
  - drift, anomalies (flaky signatures with their presence pattern, INCONCLUSIVE runs, gaps),
    limitations (entries declared in the plans and findings observed under them), references,
    personnel and roles, integrity checks with raw-data access, and a clause map that also lists
    the records only the customer completes.

  Every value comes from the verified period pack: the verified index and run manifests, and
  plan and ground-truth files used only when they hash to what the verified manifest commits
  to. The signed pack format is unchanged.
- Change Event export (PRD F-DRF-07, FR-DRF-08, F-WEB-02; `docs/user-guide/CHANGE_EVENTS.md`):
  - format `change-event/v1` (`internal/changeevent`, JSON Schema
    `change-event-v1.schema.json`). It records one drift issue:
    - what changed and what is affected;
    - severity, class and error category;
    - open since and age, measured against the ledger's time;
    - the full state history with ledger entry numbers and run IDs;
    - the configuration fingerprint comparison and the verified runs;
    - linked provider change entries with linker and rationale verbatim;
    - one fixed, non-prescriptive recommended action per rule ID;
    - eight customer-decision fields, always `null` and marked `suppliedBy: "customer"`;
  - an HTML rendering in the report style;
  - checks: a structural check refuses an event whose customer fields have a value; the
    forbidden-terms and validity-wording lints run on every string EvidenceMesh wrote;
  - deterministic output: canonical JSON, no clock, and identical bytes from the same input;
  - `emctl changeevent (--store DIR | --ledger FILE) --stream S --signature SIG [--watch-dir DIR]
    [--out DIR]`: built only from a verified ledger and verified run packs (and verified
    watcher logs); anything else is refused and nothing is written. Demo step 9b checks a
    repeated export and a refused tampered ledger;
  - `GET /api/v1/drift/issues/change-event?stream=&signature=&format=json|html`: an attachment
    with `ETag`/`304`; `409 pack-not-verified` or `503` when input does not verify. Permission
    `read` (ADR-0013 §7a);
  - web: an "Export Change Event" section with JSON and HTML downloads on the Drift issue page.
  - `report.ExecuteTemplate` renders another package's report template with the shared style.
- Seed verification and the `SEED_INCOMPLETE` verdict (PRD FR-SEED-02, FR-DRF-03):
  - `provider.SeedVerifier`: before collection every seeded item is read back by the provider ID
    recorded at seed time; the simulator implements it with a new read-back endpoint
    `GET /api/items/{id}` (404 when absent); raw read-back responses ship in the pack;
  - `reconcile.CheckSeed` compares the read-back with the ground truth (kind, container, parent,
    deletion state; sorted, deterministic) and records `results.seedCheck`; if any seeded item is
    missing or mismatched the verdict is `SEED_INCOMPLETE`, never PASS, WARN or FAIL (findings are
    kept); the plan pre-registers it (`seedVerification`) and `emverify` recomputes it (V14);
  - SEED_INCOMPLETE runs change no drift state, raise a `seed-incomplete` ops alert naming the
    items, and are counted as inconclusive in period packs, the period report (HTML, PDF and JSON: listed
    under anomalies, left out of N), the API, the weekly report and the provider changelog matrix; the API run detail and the web app show the seed check, the run
    list can be filtered by `SEED_INCOMPLETE`, and the run report has a seed verification section;
  - simulator fault knobs `lostItemsPerContainer` and `lostItemId`, and the named profile
    `seed-item-lost` (`emctl demo --drift seed-item-lost`).
- **Web app redesign: a professional, user-controlled dashboard** (no new dependency; no new API
  endpoint, nothing written to the server).
  - Design system refresh (`docs/product/03-DESIGN-SYSTEM.md`): new light and dark tokens with the
    checked WCAG 2.2 AA contrast pairs, density, elevation and print styles; the public pages use
    the same tokens.
  - App shell: grouped sidebar with icons (collapsible, remembered; a drawer on phones), top bar
    with breadcrumbs, the organisation name or switcher, Refresh with last-updated time and
    optional auto-refresh, a command palette (Ctrl/Cmd+K: pages, streams, runs, drift issues) and
    keyboard shortcuts (`?`, `g` then a page key; single-key shortcuts can be turned off).
  - User control: Settings page (theme, density, motion, UTC or local time with its offset,
    default page size, auto-refresh, shortcuts, saved views; this browser only); every list can be
    searched, sorted, narrowed to chosen columns and exported as CSV (formula-injection guard);
    filters, search, sort, page size and the runs ticked for comparison live in the URL, so a
    reload or a shared link keeps them; saved views; copy buttons for run IDs and hashes.
  - Help: a Getting started page with the usual path and a glossary, inline `?` help next to
    technical terms, one-line page summaries, loading placeholders, Try again on errors (with the
    server's request ID when it sends one), clearer empty states, print styles for report pages.

### Changed
- `make test` / `make check` and the CI `go` job's test step run `go test` with
  `-timeout 30m` (Go's default is 10 minutes per test binary; `internal/api` under `-race` on a
  loaded machine needed about 7 minutes alone).
- The alert delivery history API and web page know the alert kind `watch-source`.
- `GET /api/v1/me` now lists `feed:read` among the permissions of every caller that has `read`.
- Report PDFs: header `%PDF-1.7`, Producer `EvidenceMesh internal/report/pdf v2`; text widths
  are the Go fonts' (layout differs slightly from v1 files; JSON and HTML unchanged). Files are
  larger (demo weekly report 136 KB, was 16 KB). The Adobe AFM width tables were removed
  (`docs/legal/OPEN_QUESTIONS.md` item 27 changed accordingly).
- Atom drift feed: entries carry `<content type="text">` instead of `<summary>`, and the feed
  has `self` and `alternate` links when a site URL is set (`emctl watch feed --self/--link`,
  `emserver --public-url`).
- Drift attribution ("the provider changed" or "we changed", FR-DRF-06): a changed `build` or
  `dependencies` component is our change; the `tsa` component is never counted
  (`evidence.NotAttributableComponents`), because the time-stamp authority cannot change what a
  run collects. Applies to drift events, the drift issue detail ("No change on our side") and the
  Change Event export ("Did our configuration change?").
- The fixture loader refuses implicit string conversions and empty values (FDL-TYPE): an
  unquoted number or boolean where text is expected (`name: 123`), and `null` or an empty value
  for any key. Quote the text or leave the key out. No shipped fixture changed.
- `scripts/vercel-demo.sh` copies the store's `fixtures.jsonl` with the ledger.
- Rule set `rs-1.2.0`: SEED_INCOMPLETE also when the read-back does not follow the plan's settle
  window and when the stability re-read does not find an item the collection missed; the 20 rules
  and the rule catalogue hash are unchanged. Packs and plans gained optional fields within v1
  (`plan.seedSettle`, `plan.stabilityReRead`, `results.stabilityCheck`,
  `collection.stabilityReadBack`, `seedReadBack.settle`); the drift ledger gained optional
  `observation.tenantInstability`, `observation.stabilityVerified` and `events[].stabilityVerified`
  (older entries replay unchanged). A verifier built for `rs-1.1.0` stops at V10 on new packs.
- Fixture files with an unquoted float (`1.5`, `1e3`, `.inf`, `.nan`, `!!float`) are now refused
  by the loader (`FDL-FLOAT`); FDL v1 never had a float type, but such a value used to reach a
  string field as its text. Quote it if it is text. All shipped fixture sets load unchanged.
- Verifier checks V11 and V12 also require the number of ground-truth and collected items to
  equal the signed counts (`plan.groundTruthItems`, `manifest.evidence.collectionItems`), which
  item proofs use as tree sizes. Packs written by EvidenceMesh always had matching counts.
- A locked ledger append (`drift.LedgerFile`) verifies only the entries added since the process
  last verified the ledger, after checking the SHA-256 of the bytes it verified then; any
  mismatch falls back to the full verification, which refuses the same tampered ledgers as
  before. About 6 ms instead of about 0.49 s per append on a 5,000-entry ledger
  (`BenchmarkLedgerFileAppend5000`). Appended entries are verified against the replayed ledger
  before they are saved. Readers and verifiers are unchanged (ADR-0014 addendum).
- Rule set `rs-1.1.0`: `rs-1.0.0` plus the SEED_INCOMPLETE verdict; the 20 rules and the rule
  catalogue hash are unchanged. Packs sealed under `rs-1.0.0` are recomputed under `rs-1.0.0`
  (multi-rule-set verification, above).
- On platforms without `flock(2)` in Go's standard library (Windows among them), emctl refuses
  the writes that now need a lock (`schedule`, `demo --store/--ledger`, `alerts`, `watch
  poll|link`, creating a key directory) instead of running them unprotected (ADR-0014).
- `Ledger.SaveFile` writes a uniquely named temporary file and syncs it before the rename.
- Both job queues refuse times outside the int64-nanosecond range (years 1678–2262) and IDs, kinds,
  lock keys and worker IDs that are not valid UTF-8 or contain NUL; failure texts are stored with
  such characters replaced by U+FFFD.
- After downtime the scheduler runs the latest due slot (not the oldest) and records the slots
  before it as one missed gap.
- `emverify --previous` with a path that is neither a directory nor a ZIP archive is now a usage
  error (exit 2) instead of a failed P10 (exit 1).
- The verifiers read packs through `io/fs` (`evidence.VerifyFS`, `bundle.VerifyFS`,
  `capture.FS`); `evidence.Verify(dir)` and `bundle.Verify(dir)` are unchanged wrappers.

### Security
- **Alert webhooks reach public addresses only** (ADR-0023 §5a; closes THREAT_MODEL R26, SSRF).
  The test-send (`POST /api/v1/alerts/routes/{name}/test`) and every `emctl` delivery to a route
  of a routes file connect only to globally reachable addresses: loopback, RFC 1918, link-local
  (the cloud metadata address included), CGNAT, unique-local, NAT64/6to4/Teredo, documentation,
  reserved and multicast addresses are refused (IANA special-purpose registries). The check is
  made by the dialer on the address it resolves and connects to, and again in
  `net.Dialer.Control`, so DNS rebinding cannot pass; these deliveries use no proxy and follow no
  redirect. A refused delivery is the new error class `destination-refused` (not retried), naming
  the kind of address only. The API also refuses a route whose host is written as a non-public
  address or `localhost` (`400`). `emserver --alert-allow-loopback-webhooks` (tests) is the one
  exception: loopback, for a URL written as loopback. **Breaking:** a routes-file webhook to an
  internal SIEM is now refused; give it with `--webhook` / `--alert-webhook` (the operator's own,
  not restricted). Routes-file deliveries no longer use `HTTPS_PROXY`.
- **Sign-in start limits** (security review of the SAML change, ADR-0025 §9; ADR-0010 note).
  `GET /auth/login` and `GET /auth/saml/login` could be called without credentials until the
  1000 pending sign-ins were taken, locking everyone out for 10 minutes. Both now share a
  per-client limit: 20 starts at once then one every 3 s, and at most 50 sign-ins in progress per
  client; beyond that `429 rate-limited` with `Retry-After`, audited as `rate-limited`. Clients are
  told apart by TCP peer (IPv6 by /64); new `emserver --trusted-proxy ADDR|CIDR` (repeatable) uses
  the rightmost untrusted `X-Forwarded-For` entry behind a named proxy, for these limits only.
- SAML: a failed sign-in's server-log detail is at most 200 printable ASCII bytes and no longer
  repeats element or attribute names, parser messages or XML-signature library errors taken from
  the posted response.
- OIDC sign-ins whose subject starts with `saml:` are refused (and `--oidc-allow-subject saml:…`
  is a start-up error), so an OIDC subject can never match a roles-file entry meant for a SAML
  user. Bare OIDC subjects are unchanged.
- SAML: an assertion of more than 900 elements is refused as `malformed` with that limit named
  (goxmldsig's namespace traversal stops at 1000 nodes); an attribute may have at most 800
  values (was 1000, which could not be reached).
- The M365, Slack and Gmail HTTP clients never follow redirects, so credentials go only to the
  origin they were checked against.
- CI: GitHub Actions pinned to commit SHAs; govulncheck pinned to v1.11.0.

### Fixed
- EVIDENCE_PACK_SPEC §10 named `rs-1.5.0` as the rule set of new packs; it is `rs-1.6.0`.
- Atom drift feed: entries had no `atom:content` and no alternate link, which RFC 4287 §4.1.1.1
  forbids; found by the W3C feed validator.
- Report PDFs: stream `/Length` counted the end-of-line before `endstream` (veraPDF rule
  6.1.7.1-1).
- Report PDFs: layout arithmetic could be fused into multiply-add instructions on arm64 and
  give different bytes than on amd64; the products are now rounded explicitly.
- PostgreSQL migrations: concurrent `Migrate` calls (job queue with job queue, or with the
  fixture registry) failed about once in ten with `42P07 relation "schema_version" already
  exists`, because `to_regclass` answered from a catalog cache not refreshed after the advisory
  lock wait. The check now reads `pg_class` with the statement's snapshot.
- Web app: after client-side navigation, focus went to `<body>` instead of the new page's
  heading (the previous page's heading was focused just before it unmounted); found by the E2E
  keyboard test. Focus now moves on the router's `onRendered` event.
- Web app: the Packs page's stream checkboxes were smaller than 24 px and closer than 24 px
  apart (axe `target-size`, WCAG 2.2 2.5.8); found by the E2E axe check. They are now spaced.
- Two processes writing one run store (`emctl schedule` and `emctl demo --store`, or two of
  either) silently lost ledger entries: each saved its own copy of the ledger and the last save
  won, leaving a valid but shorter chain. They could also delete each other's half-written pack
  (`runs/.pending-<set>`) and, on a fresh store, both create a signing key (ADR-0014).
- The large number in the period report's "slots without a run" card rendered at body size when it was not zero.
- Fixture loader: malformed second YAML document accepted; date-like text rewritten as a
  timestamp; lifecycle edits could set server-assigned fields.
- Page-boundary analysis now uses the provider-applied page size.
- Kind-scoped known limitations now match the child kind for child findings.
- Simulator and collectors no longer loop forever on a repeated pagination cursor; a zero-value
  simulator profile pages normally.
- `emctl fixtures validate` uses the catalogue of the provider each fixture names.
- `emctl demo --store` now prints the verify command with the store's key, not `<out>/keys`.
