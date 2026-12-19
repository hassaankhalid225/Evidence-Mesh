# EvidenceMesh — STATUS

_Last updated: 2026-12-19 (session 1, Wave 2: write API and admin pages, server-side packs, SAML SSO, plan before seed)_

## Current phase
**M1–M4 and M6 done offline; M7 web app built, with Administration pages, server-side pack generation and SAML SSO.** Done so far:
- the offline engine: fixture language, simulated provider, reconciliation, defect suite;
- signed evidence packs, the offline verifier and the HTML reports (one run, or a whole period);
- drift tracking across runs in a tamper-evident ledger, with configuration fingerprints that
  tell "the provider changed" apart from "we changed";
- the **period Validation Evidence Pack**, the deliverable pilots receive: every run of a period
  in one signed package, with proof that no run was left out;
- a **signed publisher key history**: keys can be rotated or revoked, and old evidence still verifies;
- the **scheduler**: test streams run on a cadence, and a suspected drift is re-tested minutes
  later instead of a day later; its job queue can live in **PostgreSQL**;
- the first real connector, **Microsoft 365 mail (Graph)**, with its app-only sign-in, tested
  against a contract fake, plus **Slack channel messages** and **Gmail**, both also tested
  against contract fakes;
- **alerts** (signed webhook, Slack, Teams or email, with routing rules and a delivery test) and
  the **change watcher** with a drift feed in Atom, JSON Feed and RSS;
- the **public provider changelog** with its provider × evidence-type matrix (generated as
  files; publishing waits on a legal question for the founder);
- the **Weekly Drift Report** (JSON + print-ready HTML), written by hand or by the scheduler;
- the **web app** (`web/`): a read-only dashboard over the API (overview, runs, run detail with
  the verifier's checks, drift, drift issue detail with a before/after diff and linked provider
  changes, gaps, weekly report, provider changes, downloads, and a **period pack preview**);
- **customer templates** (DOCX + Markdown) for the customer's own validation records.

**Public demo (simulated data only) is live:** https://evidencemesh-demo.vercel.app, deployed
2026-12-16 with `scripts/vercel-demo.sh --deploy` (ADR-0015).

Live Microsoft 365 runs are **blocked until the founder creates a test tenant** (see below).
Wave 2 is built: write endpoints and the Administration pages (ADR-0023), period packs
generated on the server with a file or KMS key (ADR-0024), SAML SSO (ADR-0025), and the test
plan signed before seeding, with plan versions (ADR-0026, rule set `rs-1.8.0`). What remains
mostly needs the founder: live connector runs need tenants, a live KMS run needs an AWS account.

The founder delegated GATE decisions (ADR-0000). GATEs 0, 1 and 2 are logged in
`docs/decisions/GATE-LOG.md`.

## Done
- **Phase 0 research** (`docs/research/`, summary `00-SYNTHESIS.md`). Main finding: sell
  *objective test evidence* for the customer's own validation, never a "validated" verdict
  (FSR-G-218 §8.2.1). SWGDE 18-Q-001 v2.1 §5.1.2.4 asks for cloud tools to be tested "at time of use".
- **Phase 1** concept exploration and PRD (`docs/product/`). Customer-validation kit
  (`docs/validation/`).
- **Repo foundation**: Go module, Makefile, golangci-lint, CI (gofmt, vet, lint, race tests,
  build, offline demo, govulncheck, gitleaks), ADR-0001…0005.
- **M1 Fixture Definition Language** (`docs/architecture/FIXTURE_LANGUAGE.md`,
  `internal/fixture`): strict YAML, markers, lifecycle operations, generators, Unicode/DST corpora.
  3 simulated fixture sets with 279 top-level items.
- **M1 Simulated provider** (`internal/provider/sim`): REST API with switchable regressions
  (`emctl profiles`).
- **M2 Reconciliation** (`internal/reconcile`): 20 deterministic rules (`rs-1.0.0`). The catalogue
  table in `docs/architecture/RULES.md` is generated from code and checked by a test.
- **M2 Seeded defect suite** (`internal/faults`, `emctl defects`).
- **M3 Signed evidence** (`internal/evidence`, `internal/campaign`): pre-registered plan signed
  (DSSE/Ed25519) and RFC 3161 time-stamped before collection. A manifest commits to ground truth,
  collection, raw captures (RFC 6962 Merkle) and results. The offline verifier runs 16 checks and
  **recomputes the result independently** (17 checks with the key-history check V17).
- **Verifier hardening.** The architecture review found 3 gaps, and all are fixed with regression
  tests. The worst let someone holding the signing key make a FAIL pack display PASS.
- **M4 drift tracking** (`internal/drift`): suspected → confirmed → resolved, plus flaky. Runs are
  kept in a hash-chained ledger that is replayed on load. Edited, removed, reordered or backfilled
  entries are rejected.
- **HTML validation report** (`internal/report`, `emctl report`). It is produced only from a verified
  pack, with a clause map (FSR Code 24.12.2, FSR-G-218, ISO/IEC 17025, SWGDE) and the
  forbidden-terms lint (PRD FR-EVD-12).
- **Configuration fingerprint** (manifest `configurationFingerprint`, verifier check V16): hashes of
  engine, rule set, collector, normalisers, fixture, recipe, API, tenant settings and environment.
  A drift event says which of our own components changed since the last run, if any.
- **Request telemetry**: every HTTP exchange records start time, duration and allow-listed response
  headers (never Authorization or cookies).
- **Period Validation Evidence Pack** (`internal/bundle`, PRD FR-EVD-05/07): `emctl demo --store`
  keeps every run; `emctl bundle` packs a period (every run, the full ledger, a signed and
  time-stamped index). `emverify` checks P01–P09: the run list, summary and drift history are
  recomputed from the hash-chained ledger, so **a failing run cannot be left out**, and a test that
  stopped running is shown with zero runs. P10 (`--previous`) proves a later pack continues an
  earlier one, so a ledger rebuilt by the key holder is caught.
- **Microsoft 365 mail connector** (`internal/provider/m365`, `docs/providers/m365-mail.md`): only
  documented Graph v1.0 endpoints, each cited (accessed 2026-12-15); 17 behaviours marked
  UNVERIFIED until a live tenant. Token injected and never recorded, https-only, same-origin
  check, nextLink followed verbatim, attachments hashed by us. Defect suite 85/85 detected
  against the fake.
- **Slack channel-message connector** (M5, `internal/provider/slack`,
  `docs/providers/slack-messages.md`), tested against a contract fake only:
  - seeds through chat.postMessage/update/delete, reactions and file upload with a dedicated
    test user's token, and collects through conversations.history/replies with a read-only bot
    token;
  - handles threads, edits, deletions and reactions; files are downloaded and SHA-256 hashed,
    with a token sent only to an allow-listed Slack file host;
  - pages with a cursor, and handles 429 with Retry-After.

  Results: item defect suite 108/108 detected, transport suite 34/34, 0 control false alarms;
  coverage 90.7 %. Fixture: `fixtures/slack/slack-messages-core.yaml`. 27 items are marked
  UNVERIFIED until a live workspace exists (doc §9). The transport suite now reaches nested
  cursors (`faults.JSONShape.CursorPath`, `faults.SlackShape`).
- **Gmail connector** (M5, `internal/provider/gmail`, `docs/providers/gmail-messages.md`),
  tested against a contract fake only:
  - **Seeding:** `users.messages.insert`, labels as containers, trash/untrash and label moves.
    Gmail messages are immutable, so an edit is refused. Permanent delete is never used.
  - **Collection:** `list` (format=full plus attachments.get) or `list-raw` (format=raw, parsed
    by us), with nextPageToken paging.
  - **Retries:** 429 and 403 rate limits are retried with a deterministic backoff.
  - **Sign-in:** a service account with domain-wide delegation (RS256 JWT bearer through
    `crypto.Signer`, so the key can stay in a vault).
  - **Results:** item defect suite 91/91 detected, transport suite 18/18, 0 control false alarms;
    coverage 92.7%.
  - **Fixture:** `fixtures/gmail/gmail-messages-core.yaml` (24 messages in 6 labels).
  - **UNVERIFIED:** 18 behaviours (doc §9). The most important: whether Message-ID survives
    insert, which the marker depends on.
- **No redirects with credentials**: the M365, Slack and Gmail clients never follow a redirect,
  so a token or signed assertion goes only to the origin it was checked against (tests for each).
- **Robustness fixes found by new tests**: the simulator and both collectors stop on a repeated
  pagination cursor instead of looping forever; oversize Graph responses are an error, never
  silently truncated; `emctl fixtures validate` uses each fixture's own provider catalogue.
- **Engine changes from the M365 work**: kind-scoped known limitations also cover container-level
  findings; each kind declares its listing order, and page-boundary analysis (COMP-005) is skipped
  when the order is not documented (M365 messages: UNVERIFIED item 8).
- **Signed publisher key history** (PRD FR-EVD-11, ADR-0007, verifier check V17 and P02): every key
  event is signed and RFC 3161 time-stamped in a hash chain. Revocation voids what a compromised
  key signed after the compromise, and nothing before it. `emctl keygen`, `emctl keys
  show|init|rotate|revoke`. The demo rotates the key between two period packs and verifies runs
  signed by both keys against the root key alone.
- **Period Validation Evidence Report** (`emctl report --period DIR [--previous DIR]`):
  completeness, results by stream, drift timeline, open issues, every run and every integrity
  check, built only from a period pack that verifies.
- **M4 scheduler** (`internal/queue`, `internal/scheduler`, `emctl schedule`,
  `docs/architecture/SCHEDULER.md`): an ADR-0002 job queue (in memory with an atomic state file).
  Runs of one tenant never overlap, retries are deterministic, and missed slots are never
  replayed in a burst. A suspected drift enqueues one confirmation run `confirmDelay`
  later (demo: confirmed 15 minutes after first seen).
- **PostgreSQL job queue** (ADR-0002, `internal/queue/pgqueue`, `emctl schedule --queue-dsn-env`):
  the same queue semantics as the in-memory queue, checked by one shared conformance suite (a
  step-by-step differential transcript plus concurrency cases). Leasing uses `FOR UPDATE SKIP
  LOCKED`, and a partial unique index keeps one tenant's runs from overlapping. Times come only
  from the caller, so simulated clocks still work. The DSN is read only from an environment
  variable and never printed. Driver `lib/pq` (pgx releases for Go 1.24 have known
  vulnerabilities; revisit on Go 1.25). Tested locally against PostgreSQL 16
  (`scripts/test-postgres.sh`); CI job `postgres` uses a digest-pinned `postgres:16` service.
  Not yet: several scheduler processes per store (stream state is still a file), pruning
  finished jobs, enforcing TLS (put `sslmode=verify-full` in the DSN).
- **Gaps are recorded** (FR-DRF-07): every scheduled slot without a run (scheduler down, previous
  run still going, or run failed for good) is a hash-chained ledger entry. Period packs list
  them and the verifier checks none was left out (P05); the period report has a "slots without
  a run" figure and table. A missing day is shown, not hidden.
- **Alerts** (M4, `internal/alert`, `docs/architecture/ALERTS.md`): every drift transition and
  every gap becomes an alert with a fixed severity, derived from the ledger (the ledger is the
  outbox, so nothing is lost when a receiver is down). Sinks: text, JSON lines, and a signed
  webhook (HMAC-SHA256 with timestamp, https only, no redirects, secret from an environment
  variable), Slack or Microsoft Teams messages (`--chat slack|teams`, webhook URL from an
  environment variable, paced to each tool's documented rate limit), and email over SMTP with
  STARTTLS or implicit TLS (`--email-to`). `emctl alerts`, or
  `emctl schedule --alerts` to send them after every job. A routes file (`--routes`) sends
  matching alerts to further destinations by provider, evidence type, stream, kind, state and
  severity; `--dry-run` shows where each pending alert would go; `--test` sends a delivery-test
  alert to every destination.
- **API authentication** (ADR-0010, `docs/architecture/API.md`): people sign in with OpenID
  Connect through the server (authorization code + PKCE, state bound to the browser, nonce,
  RFC 9207 issuer check). The browser holds only an opaque HttpOnly session cookie, never a
  token. Access needs an explicit allow-list (email, domain or subject); there is no
  "anyone who can sign in" default. Automation uses API tokens (`emctl tokens new|list|revoke`)
  stored only as SHA-256 hashes, expiring after 90 days by default (`--expires`). `emserver` refuses a non-loopback address without
  authentication unless `--no-auth-behind-proxy` says a proxy authenticates. The ID token check
  is hand-written on the standard library (RS256/ES256 only, key type bound to alg) and tested
  against a fake identity provider, including alg-confusion and "none" attacks. Not built yet:
  token scopes, roles, MFA checks beyond the identity provider's, a tamper-evident
  audit log, sessions that survive a restart.
- **Release builds** (FR-CLI-02, `docs/RELEASING.md`): `make release VERSION=…` builds emverify,
  emctl and emserver for six platforms from the committed tree, with `SHA256SUMS` and a
  CycloneDX 1.6 SBOM per binary (`tools/sbom`, from the binary's own build information). CI job
  `reproducible` builds everything twice from two paths and fails unless the bytes match.
  Signing releases waits for a founder decision (release key; see "Founder actions").
- **Web app, first slice** (M7, ADR-0005, `web/README.md`): Vite + React + TypeScript (strict)
  single-page app over API v1, with types generated from `openapi.yaml` (CI fails on drift).
  Pages: overview with the ledger and published heads, runs with filters and cursor paging, run
  detail with every verifier check and the report link, drift issues and events, gaps, the weekly
  report, provider changes. It never shows data from before a failed verification: a
  `ledger-unverified` answer clears every cached ledger view. It works under a strict CSP (no
  inline scripts or styles) and passed axe-core (WCAG 2.2 A/AA) on every page in both themes.
  A 401 sends the browser to the server's sign-in. `make build-full` embeds it in `emserver`,
  which serves it at `/` under its own strict CSP (checked in Chromium: no console errors).
- **Downloads** (UJ-3): `GET /api/v1/runs/{runId}/pack` serves a run's evidence pack as a
  deterministic ZIP (stored, sorted, fixed dates) only when it verifies on the request; the ZIP is
  built from the same bytes that were verified, symlinks and extra files are refused, and the
  unzipped pack passes `emverify`. The run report and the weekly report are served as PDF. ETag,
  `Repr-Digest` (RFC 9530). The web app links them on the Run and Weekly pages. Not yet: period
  packs on the server; `emverify` reads a directory, not the ZIP.
- **Drift issue detail** (F-WEB-02, UJ-2; `GET /api/v1/drift/issues/detail`, page
  `/drift/issue`): the issue's state history, open since and age, the rule's catalogue text, the
  runs compared (last PASS before the issue, first and latest run that saw it, each pack verified
  on the request), the findings for the signature, the affected items' canonical records before
  and after as a side-by-side line diff (marked with +/- text, not only colour), and our
  configuration fingerprint before and after ("No change on our side" or the changed
  components). Not shown, because the store does not keep it per item: raw provider JSON (packs
  keep whole pages, referenced by hash) and page tokens. Provider changes a person linked to the
  issue (`emctl watch link`) are shown with the linker's name and rationale.
- **Weekly Drift Report** (FR-ALR-04, `internal/report/weekly.go`,
  `docs/architecture/WEEKLY_REPORT.md`): per ISO week and stream, a status from fixed rules
  (drift detected, under confirmation, pass, inconclusive, not tested), the drift transitions,
  the issues open at week end, missed slots, and the provider changes flagged as drift candidates
  that week. Rebuilt by replaying the verified ledger, so the same ledger always gives the same
  JSON. `emctl weekly`, or `emctl schedule --weekly-out DIR` to write last week's report once
  each Monday; `GET /api/v1/weekly` serves it as JSON or HTML. It can be emailed with the PDF and JSON
  attached (`emctl weekly --email-to`, `emctl schedule --weekly-email-to`): the scheduler sends
  each week once and writes `weekly-<week>.sent.json` (hashes, recipient count); a PDF that does
  not render from the JSON is never sent (`docs/architecture/WEEKLY_REPORT.md` §6).
- **PDF reports** (F-EVD-05, FR-ALR-04, ADR-0011, `internal/report/pdf`): the run, period and
  weekly reports also render as PDF with a small writer built on the Go standard library
  (A4, clause-map margin, header rows repeated across pages, "Page N of M"). The same data gives
  a byte-identical PDF (no clock; `/ID` from the content), every PDF passes a structural check
  and the wording lint, and `qpdf --check` is clean. `emctl weekly` writes `.pdf` with `.html` and
  `.json`; `emctl report --pdf` for run and period reports. PDF/A-2b since ADR-0019 (embedded Go
  fonts, XMP, sRGB output intent; veraPDF in CI).
- **Known-limitations registry** (F-ENG-04, `internal/limits`, `docs/methodology/LIMITATIONS.md`):
  one versioned, hashed list of the providers' documented limitations (one entry today, for M365
  immutable IDs; Gmail and Slack caveats are avoided by their recipes and recorded in their
  provider documents). Entries are checked against the rule and kind catalogues; the document is
  generated (`emctl limitations --write`).
- **Customer templates** (FR-EVD-10, F-EVD-09, F-DRF-07, `internal/templates`,
  `docs/user-guide/TEMPLATES.md`): `emctl templates` writes four editable, unsigned documents
  (DOCX and Markdown) marked "To be completed and signed by the customer": end-user requirements,
  statement of validation/verification completion (FSR Code 24.13), change impact assessment
  (24.9.18) and reviewer attestation, plus `templates.json` with hashes. Facts come only from
  verified packs, ledgers and the change log; the impact assessment can be pre-filled with a drift
  issue's history. Assessment, conclusion, decision and authorisation fields can never be
  pre-filled (structural check), and a validity-language lint runs on all our text. Every clause
  and quotation traces to `docs/research/01-standards-validation.md`. Checked in LibreOffice and
  pandoc; not yet opened in Microsoft Word (`UNVERIFIED`).
- **Period pack preview** (UJ-4 slice 1, F-WEB-04, ADR-0012, `GET /api/v1/packs/preview`, web
  **Packs** page, `docs/user-guide/PERIOD_PACKS.md`): shows what `emctl bundle` would put in a
  period pack, from the verified ledger: runs with verdicts (flaky marked), counts, gaps, drift
  events, open issues, plan versions, configurations, the limitations registry, blockers, and the
  exact `emctl bundle` / `emverify` commands. No parameter can exclude a run (FR-EVD-07). The
  selection is `bundle.Select`, shared with the builder and the verifier; a test runs the shown
  command and checks the pack holds exactly the previewed runs. Period bounds are whole seconds
  everywhere (the CLI and the builder now refuse fractions too). Generating the pack on the
  server (slice 2: write endpoint, audit log, signer custody) is not built.
- **Authorisation** (ADR-0013, FR-ADM-02, FR-API-04, `docs/user-guide/ACCESS.md`): every API
  route declares the permission it needs and one central check enforces it (the server refuses
  to start with a route that declares none). API tokens carry scopes (`read`, `pack:generate`,
  `alerts:admin`; old token files mean `read`; `emctl tokens new --scope`). Signed-in people get
  the PRD §9.11 roles from a strict roles file (`emserver --roles`, re-read on change, fails
  closed); a test checks the role table against the PRD matrix. Deny by default: a person not
  in the file has no permission, and External Auditor has none until pack-scoped grants exist.
  A refusal is a 403 `forbidden` problem (`WWW-Authenticate: insufficient_scope` for tokens);
  `/api/v1/me` reports role, scopes and permissions, and the web app shows the role.
  Identity-provider group claims are not used (`UNVERIFIED` future work).
- **Public provider changelog** (F-FEED-01, `emctl changelog`, `docs/user-guide/PUBLIC_CHANGELOG.md`):
  HTML and JSON listing only confirmed drift with no configuration change in the episode and a
  person-recorded documented or undocumented link, after a publication delay (default 7 days).
  Writes files only; publishing waits on legal question #12 (founder). It includes the
  provider × evidence-type matrix as of the cutoff; drift we cannot attribute to a provider is
  shown as "under review", never as the provider's. `emctl schedule --changelog-out DIR` keeps the
  files current after each pass (atomic writes; rewritten only when the content changes, so an
  idle pass leaves them alone; a missing link log stops the schedule at start-up).
- **Change watcher and drift feed** (M6, `internal/watch`, `docs/architecture/CHANGE_WATCHER.md`):
  `emctl watch poll` reads 8 published sources (Graph changelog and `$metadata` CSDL,
  Gmail/Drive/Vault Discovery documents, Gmail release notes, Workspace updates, Slack changelog) into a hash-chained change
  log; fixed rules flag drift candidates; links to drift events are suggested by rule and
  recorded only by a named person with a reason; `emctl watch feed` writes a deterministic Atom
  drift feed. M6 exit: a live poll captured 60 entries, among them the 2026-12-01 Gmail release
  note that the Gmail MCP server no longer returns RAW for messages with attachments (§8 of the
  doc explains it without guessing impact). `emserver --watch-dir` serves the change log
  (`/api/v1/changes`) and the feed (`/api/v1/feed.atom`, and the same items as JSON Feed 1.1 at
  `/api/v1/feed.json` and as RSS 2.0 at `/api/v1/feed.rss` with `--public-url`, F-FEED-02; not yet
  run through an external feed validator). `GET /api/v1/heads` verifies the
  published ledger heads and says whether the served ledger still contains each.
- **HTTP API, first slice** (`internal/api`, `cmd/emserver`, `docs/architecture/API.md`):
  read-only over one run store, with an OpenAPI 3.1 contract (`internal/api/openapi.yaml`) and a
  contract test (every route is in the spec and every response is validated against its schema).
  Endpoints: health, the spec itself, streams, runs (cursor pagination), run detail with the
  verifier's checks, run report (HTML, strict CSP), drift events, drift issues, gaps. Ledger data
  is served only from a ledger that verifies (503 otherwise); a failing pack is shown as data.
  Drift events, issues and gaps are paginated (`limit`, `cursor`). A cursor is anchored to a
  ledger entry's hash, so a cursor from a replaced ledger gets 409 `ledger-changed` instead of
  silently skipping items. Ledger-derived JSON carries a strong `ETag` (SHA-256 of the body), and
  `If-None-Match` gives 304. Authentication: see the entry above. The Host header is checked
  against DNS rebinding.
- **Published ledger heads** (ADR-0009, NFR-REL-01): `emctl heads` signs and time-stamps the
  ledger's current head each day; `emverify --heads` (P11) fails a period pack whose ledger was
  rebuilt after a head was published, even for a customer who has no earlier pack. The demo
  shows a rebuilt ledger caught this way.
- **Microsoft Entra sign-in for Graph** (`m365.ClientCredentials`): the client-credentials grant
  with a certificate (a PS256-signed client assertion), built from the Entra documentation (cited,
  accessed 2026-12-15). The key sits behind `crypto.Signer`, so a vault or HSM can hold it. Tokens
  are cached and never logged.
- **Transport defect suite for any provider shape** (`faults.JSONShape`, `faults.GraphShape`):
  dropped cursors, dropped items, a pagination loop the collector must refuse, and throttling
  with or without `Retry-After`. It runs through the simulator (`emctl defects`) and through the
  Graph collector (15/15 detected, 0/3 control false alarms).
- **Several scheduler processes per store** (ADR-0014): one scheduler process per store and
  schedule (held by an OS file lock; it ticks, owns the state file and runs the side tasks) plus
  any number of `emctl schedule --worker` processes on the PostgreSQL queue. Every ledger append
  takes `<ledger>.lock`, re-reads and verifies the whole chain and refuses a rewritten ledger,
  then writes atomically; before this, two writers silently lost entries (a test reproduces it).
  The check is incremental: a writer keeps the SHA-256 of the prefix it verified and replays only
  new lines, falling back to a full verification on any mismatch (about 5.5 ms per append on
  5,000 entries instead of about 470 ms; a property test compares it with a full replay).
  Pack staging directories, key creation, the alert cursor, the watcher logs and the weekly
  output are locked or uniquely named too. Uses `flock(2)` from the standard library: Linux and
  macOS only. On Windows the commands that write a store now refuse to run (`emverify` and
  read-only commands still work); whether `flock` holds over NFS/SMB is `UNVERIFIED`.
- **Change Event export** (F-DRF-07, FR-DRF-08, F-WEB-02; `docs/user-guide/CHANGE_EVENTS.md`):
  `change-event/v1` JSON (with a JSON Schema) and HTML for one drift issue, from a verified
  ledger and verified run packs only: what changed, state history, our-configuration comparison,
  linked provider changes, a non-prescriptive recommended action per rule, and eight
  customer-decision fields that are always empty. `emctl changeevent`,
  `GET /api/v1/drift/issues/change-event` (permission `read`, ADR-0013 §7a; the founder may
  prefer `pack:generate`, see the PRD matrix), and an "Export Change Event" section on the web
  Drift issue page.
- **Period report, complete** (FR-EVD-05/06, F-ENG-08): every FR-EVD-05 section A–P in HTML and
  PDF with clause tags, including performance characteristics per stream (item and
  child-object completeness, repeatability over the N conclusive runs; formulas in
  METHODOLOGY.md §8). Values only from the verified period pack; pack format unchanged.
- **`emverify` verifies a pack ZIP directly** (FR-CLI-02, UJ-7): run and period packs, read in
  memory under strict archive rules and caps (no extraction), new check Z01; the server's pack
  download and the reader share one layout rule (`internal/packzip`).
- **Public demo on Vercel** (ADR-0015, `scripts/vercel-demo.sh`, `deploy/vercel/`): the real
  API and web app over a simulated run store (a week of runs, one drift suspected → confirmed →
  resolved), public keys only, a "simulated data" banner on every page; the demo server refuses
  any non-`sim/` stream or private key. Staged and run locally; the first Vercel deploy needs the
  founder's Vercel token.
- **Seed verification and `SEED_INCOMPLETE`** (PRD FR-SEED-02, FR-DRF-03): before collection,
  every seeded item is read back by the provider ID recorded at seed time (simulator:
  `GET /api/items/{id}`). If any is missing or reads back with a different kind, container, parent
  or deletion state, the run is `SEED_INCOMPLETE`: no PASS/FAIL, no drift-state change, a
  `seed-incomplete` ops alert, and it counts as inconclusive in summaries. The plan pre-registers
  the check, so stripping the read-back from a pack cannot turn the run into a FAIL; `emverify`
  recomputes it. Rule set `rs-1.1.0` (same 20 rules). Try it: `emctl demo --drift seed-item-lost`.
  Not yet: a settle window before the read-back, and read-back for the M365, Slack and Gmail
  connectors (methodology §3a lists what it proves and does not).
- **Period report as JSON** (FR-EVD-05/06): `emctl report --period DIR --format json` writes
  `period-report/v1` (embedded JSON Schema): sections A–P in order, each with `clauseRefs` or a
  `clauseNone` reason, from the same verified model as the HTML/PDF; golden-file tested.
- **Item inclusion proofs** (F-EVD-11 / FR-EVD-13): `emctl proof --pack DIR|ZIP --item KEY`
  exports a self-contained proof (`item-proof/v1`) that one item was part of a sealed run, without
  the other items; `emverify --proof FILE` checks it offline (I01–I12) against the roots the signed
  manifest already carries, so existing v1 packs can produce proofs. Merkle code checked against
  the 98 transparency-dev/merkle reference probes (Apache-2.0 test data, attributed). Demo step 4b.
- **Alert retries and delivery history** (FR-ALR-03): per-destination outbox, bounded retries with
  exponential backoff and jitter, Retry-After honoured, no retry on permanent errors, a stable
  `Idempotency-Key` per alert × destination, a terminal `failed` state after 24 h (ops alert,
  `emctl alerts redeliver`), an append-only redacted history (`emctl alerts history`,
  `GET /api/v1/alerts/deliveries`, permission `alerts:admin`). At-least-once, documented in
  ALERTS.md §2. Web page "Alert deliveries" (read-only; 403 explains the `alerts:admin` need).
- **Overview matrix** (FR-WEB-01): provider × evidence-type table with status text + icon, last
  run, last PASS, open drift issues and gaps, "not tested" cells; built from `GET /api/v1/streams`.
- **Wording guard everywhere** (FR-EVD-12): shared `internal/wording` lint now also guards every
  alert channel (a refused alert is a permanent "rejected" delivery), the Atom/JSON/RSS drift
  feeds, weekly JSON and email, and changelog JSON; provider text is quoted verbatim and skipped.
- **Endpoint allow-list** (FR-REC-02): per-provider list of official endpoints (with doc source);
  a runtime guard refuses any other request before a token is fetched, and a static scan fails the
  build if provider code builds an unlisted path. Query parameters are not covered (threat model).
- **Fixture loader codes and size generator** (FR-FIX-02, F-FIX-02): every loader refusal has a
  stable code (`FDL-*`), floats are refused, 16 negative fixtures; a `sizes` generator at size
  thresholds declared per kind (only M365 attachments so far; 3 MB read as 3×1024×1024 UNVERIFIED).
- **`--as-of`** on `emctl report`: byte-identical run and period reports for a fixed time.
- **Browser E2E tests** (`make e2e`, `web/e2e`, 28 Playwright tests in Chromium against emserver
  on a simulated store): matrix + axe in both themes, pack ZIP → `emverify`, FAIL run cannot be
  excluded, Change Event in 3 clicks, keyboard journeys, CSP. Found and fixed two accessibility
  bugs (focus after navigation, checkbox target size). CI job `e2e`.
- **Settle window and stability re-read** (FR-SEED-02, FR-SEED-05; rule set `rs-1.2.0`): the
  seed read-back polls within a pre-registered, provider-specific window (sim 2 s; M365, Gmail,
  Slack not configured: no documented value cited); before a COMP-001 drift is confirmed the
  item is re-read by ID, and an item gone from our own tenant is `tenant-instability-suspected`
  (SEED_INCOMPLETE), never provider drift.
- **Every released rule set verifies** (F-ENG-07): append-only registry (`rs-1.0.0`, `rs-1.1.0`,
  `rs-1.2.0`) with frozen catalogue hash and per-behaviour switches; V14 recomputes under the
  pack's own rule set; an unknown rule set fails with a specific message; real packs from each
  rule set are committed as test data. `emverify --rule-sets`.
- **Synthetic-content validator** (FR-FIX-06, NFR-PRIV-01): fixtures may only use reserved test
  domains (RFC 2606/6761), documentation IP ranges and fabricated personas; phone-number-like
  strings refused unless allow-listed (fictional ranges UNVERIFIED). New `FDL-*` codes.
- **Feature audit** (`docs/product/GAP_AUDIT.md`, PRD status column refreshed 2026-12-16).
- **Finding traceability** (FR-ENG-06, NFR-AUD-01; rule set `rs-1.3.0`): every finding carries
  an error category and links to the request rows and raw capture that produced it; verifier V18
  checks the links (rs-1.3.0 packs only; older packs recompute unchanged). Evidence column in the
  run report; category and request rows in the drift issue API and web page.
- **Silent-cap probes** (F-FIX-04, FR-FIX-05): every documented count cap (Graph `$top` 1,000,
  delta `$filter` 5,000, `$search` 1,000, Gmail `maxResults` 500, Slack `limit` 999 and the
  15-object page, the simulator's 25-item listing cap) is a `cap` entry in the known-limitations
  registry (`lr-1.1.0`) with source and access date, and has a probe fixture at cap−1, cap and
  cap+1. `emctl probe caps [--coverage]` runs the deterministic count check; coverage is a test
  in CI. No Teams/Drive probes; no live runs.
- **Documented listing caps classed `expected`** (FR-ENG-04; rule set **`rs-1.4.0`**, switch
  `ListingCaps`): an item missing beyond a documented listing cap is `expected` and does not fail
  the run; one missing before the cap still fails. Where the provider does not document the
  listing order, items are covered only when exactly N were returned. Earlier rule sets recompute
  unchanged; committed `rs-1.4.0` packs include a listing-cap run (PASS, one expected finding).
  No live cap is in any plan yet (no M365 delta or `$search` collector).
- **Scope manifests and `SCOPE_EXCESS`** (FR-SEED-04, part of F-EVD-04): each connector declares
  its least-privilege scopes per role with sources; each run records the granted scopes in the
  signed manifest and the fingerprint; verifier **V19** recomputes the warning. M365 grants are
  not observable (the token response carries none), so M365 packs record declarations only.
- **Per-assertion acceptance criteria** (FR-EVD-03): the signed plan pre-registers one criterion
  per rule and per compared field (criteria version `ac-1.0.0`, 100% criteria carry the FSR-G-218
  §7.3.3 purpose-built note; optional customer requirement profile); the manifest records met /
  not met per criterion; verifier **V20** recomputes it. Shown in the run and period reports, the
  API and the web run page. Verdict and result hash unchanged.
- **Fixture versioning enforced** (F-FIX-01, FR-FIX-01/03/04): JSON Schema for the Fixture
  Definition Language (`emctl fixtures schema`), kept in step with the loader by tests; all 13
  shipped sets pinned by version and hash; a CI job runs the golden hashes on Linux amd64/386,
  macOS and Windows; an immutable fixture registry (store file, memory, PostgreSQL with triggers)
  that refuses a changed set under a used version, checked before every `demo --store` and
  `schedule` run; `GET /api/v1/fixtures`. Open: no `POST` returning `409 immutable` (write
  endpoints wait on the audit log). Also fixed a concurrent-migration race in PostgreSQL.
- **Public methodology and limitations pages** (F-WEB-08, ADR-0016): `emctl public` writes static,
  accessible, deterministic HTML with every limitation's source and access date. Publishing them
  is a founder decision.
- **Feed checks** (F-FEED-02, FR-FEED-02): offline tests against JSON Feed 1.1 and RSS 2.0 (specs
  read 2026-12-16); the public changelog now has its own JSON Feed and RSS. Not run through an
  external validator (third-party service).
- **Build, dependencies and TSA identity in the fingerprint** (F-EVD-04 / FR-EVD-04): the
  sealing binary's executable SHA-256, Go build info and linked modules, and the TSA certificate
  seen in `plan.tsr`, all checked by V16. A build or dependency change counts as "we changed";
  a TSA renewal is not attributable. Not built: tenant SKU and region (need live tenants).
- **Compare any two runs** (FR-EVD-04): `/runs/compare` in the web app lists every fingerprint
  component of both runs and the differing values (shown only when they hash to the recorded
  component hash); `configurationComponents` in the run detail API.
- **External Auditor grants** (F-ADM-08, part buildable now): CLI-managed, expiring grants
  (`emctl grants new|list|revoke`) open exactly the named runs' detail, reports and pack to one
  auditor (signed-in subject/email or an `ema_` token stored hashed); everything else is refused.
  Not built: a tamper-evident audit entry per view (needs the audit log), grants from the web
  app, period-pack grants.
- **Dual official-path runs** (F-REC-04 / FR-REC-05, ADR-0017; rule set **`rs-1.5.0`**, rules
  XPATH-001/002): a run can collect the same containers through two pre-registered official
  paths; each is reconciled against ground truth and against the other; the pack shows per-path
  verdicts and divergent signatures. Simulator `export` path and Gmail `list` vs `list-raw`
  (contract fake). Not built: Purview, Vault and Slack-export paths (need licensed tenants).
- **Several organisations on one server** (F-ADM-06 / FR-ADM-04, ADR-0018): `emserver --orgs`
  serves organisations each with its own store, keys and credential files; the organisation comes
  from the credential, never from the request; a route-table test and a fuzz test prove no
  cross-organisation reads. `emctl orgs check`. Not built: per-organisation sign-in providers,
  organisation admin over HTTP, per-organisation audit log (no audit log yet).
- **Professional, user-controlled web UI** (`docs/product/03-DESIGN-SYSTEM.md`): grouped sidebar
  (collapsible, drawer on phones), breadcrumbs, Ctrl/Cmd+K command palette and `?` shortcuts;
  Settings page (theme, density, motion, UTC or local time, rows per page, auto-refresh,
  shortcuts, saved views; this browser only); list tables with search, column sort, column
  toggle and formula-safe CSV export; filters, sort and compare ticks kept in the URL; Getting
  started page, inline `?` help, loading placeholders, Try again on errors; print styles; light
  and dark tokens checked for WCAG 2.2 AA. Read-only: no write endpoints. Not built: search and
  sort beyond the loaded rows, rows-per-page on Drift and Gaps, request IDs (server sends none).
- **Seed read-back for the real connectors** (FR-SEED-02, FR-SEED-05; rule set **`rs-1.6.0`**):
  M365 mail (`GET /users/{u}/messages/{id}`), Slack (`conversations.history` single-message recipe,
  `conversations.replies` for replies) and Gmail (`users.messages.get?format=minimal`) implement
  `provider.SeedVerifier` and `SeedSettler`; settle window 30 s (our choice, UNVERIFIED against the
  providers, can only lead to SEED_INCOMPLETE). rs-1.6.0: deleted items of a kind the provider
  never shows are listed as not observable instead of being required. Tested against the contract
  fakes only; no live tenant.
- **PDF/A-2b reports and external feed validation** (ADR-0019): embedded Go fonts, XMP, sRGB output
  intent; CI jobs `pdfa` (veraPDF 1.30.4, pinned and signature-checked) and `feeds` (W3C feed
  validator code for Atom/RSS, JSON Feed Validator), both run offline. The validator found and we
  fixed missing `atom:content` and links in the Atom drift feed.
- **Windows file locks** (ADR-0014 addendum): `LockFileEx` in `internal/filelock`; CI job
  `go-windows`. Cross-compiled here; first real run is in CI.
- **AWS KMS signer** (M8, ADR-0020): Ed25519 KMS keys (`ECC_NIST_EDWARDS25519`, `ED25519_SHA_512`,
  RAW), no pack-format change; `emctl --kms-key`, `emctl keys add-kms`; least-privilege IAM policy
  in `docs/user-guide/KMS_SIGNING.md`. Tested against a KMS contract fake only (no AWS account).
- **Request IDs, paging and search**: `X-Request-Id` on every response (in problem bodies and the
  request log; the query string is never logged); rows per page on Drift and Gaps; `GET
  /api/v1/runs?q=` server-side search; the web app loads pages on demand (main chunk 397 kB, was
  560 kB) with a bundle-size check in `npm run check`.
- **Tamper-evident audit log** (ADR-0021, **provisional**: patent-attorney review pending,
  OPEN_QUESTIONS 31; design-around 1 of `05-ip.md`): every API request, refused ones included, and
  every sign-in, recorded per organisation in an RFC 6962 Merkle log (`internal/auditlog`, file or
  PostgreSQL). Never recorded: bodies, query strings, cookies, tokens. Tree heads are signed only
  when an export is made. `audit:read` permission, auditor grants with `--audit-log`, web Audit log
  page with filters, JSON export checked offline by `emverify audit` (A01–A07).
- **Long-term archive** (ADR-0022): `emctl archive renew` adds an RFC 3161 timestamp over the
  previous one before a TSA certificate or algorithm weakens; checks V21 (run pack) and P12
  (period pack). Older packs verify unchanged.
- **Recipes and manifest completeness** (rule set **`rs-1.7.0`**): versioned recipe files
  (`internal/recipe`, JSON Schema, 10 built-in recipes with pinned hashes, `emctl recipes`),
  checked against each provider's documented page-size maxima and settle window before a plan is
  committed. Request rows carry a SHA-256 of the page token (never the token) and the API version.
  The manifest records the settle window, counts per container, the limitations registry version
  (`lr-1.2.0`: API path, access date, first observed for every entry) and the drift transitions;
  checks V22 and P13. Every plan and manifest field has clause tags (`report.FieldClauses`).
  Pending: retention at seed and collection (#16, needs live tenants) and personnel (#18, founder).
- **CLI steps**: `emctl seed`, `collect`, `reconcile` and `run` as separate steps sharing one set
  directory; `emctl canary`; `emctl tenant list|reset` for the simulator.
- **Feeds and alerts**: alert deep links into the web app; vendor feed preview (`feed:vendor`).
- **Web evidence views**: raw provider JSON (before/after, request details, download) on drift
  issues; drift list on run detail; signing key history page; virtualised gap tables (10,000 rows).
- **Write API and Administration pages** (ADR-0023): alert routes (create, edit, delete,
  test-send), auditor grants, fixture sets (`409 immutable` once used) and a read-only roles
  view. Every write needs a CSRF token and an Origin or `Sec-Fetch-Site` check, takes an
  `Idempotency-Key` (RFC 9651 string; a reused key with another body is 422, one still running
  409) and `If-Match`, and is written to the audit log with before/after state hashes.
  Webhook routes reach **public addresses only**, checked when the connection is made (SSRF;
  THREAT_MODEL R26). Behaviour change: routes-file webhooks to internal addresses are refused
  too; an internal SIEM stays reachable through `emctl alerts --webhook`, and
  `--alert-allow-loopback-webhooks` exists for local tests only (ADR-0023 §5a).
- **Server-side pack generation** (ADR-0024, ADR-0012 slice 2): `POST` a period, the server
  builds and signs the pack as a job (`emserver --pack-key FILE` or `--kms-key KEY`), the web
  app's "Generate pack" downloads it, and `emverify` verifies it. Also `emctl schedule --kms-key`
  and `emctl keys retire-file-key` (a KMS-signed retire event). KMS is tested against the
  contract fake only (no AWS account).
- **SAML 2.0 SSO** (ADR-0025): own service provider in `internal/samlsp` (goxmldsig, etree;
  crewjam/saml rejected for GO-2026-6909), signed assertions only, replay and audience checks,
  per-client limits on sign-in starts (R25), operator guide for Entra ID, Okta and Google.
  Tested against a test IdP; no real IdP run yet.
- **Plan before seed** (ADR-0026, rule set **`rs-1.8.0`**): the test plan is hashed and
  timestamped before seeding, so expectations cannot be edited after the data is seen (check
  V23); plan versions are compared across runs and shown on the run page.
- **CLIs**: `emctl` (bundle, demo [--ledger | --store], defects, drift, fixtures, keygen, keys,
  profiles, report [--pack | --period], rules, schedule) and `emverify` (single-run and period
  packs, `--key-history`).
- **Phase 2 docs**: `ARCHITECTURE.md`, `THREAT_MODEL.md`, `EVIDENCE_PACK_SPEC.md`, ADR-0006.
- **Methodology** (`docs/methodology/METHODOLOGY.md`) and a re-implementable verification
  procedure (`docs/methodology/VERIFYING_EVIDENCE.md`).

## Next steps
1. Requested vs observed page size: the M365 collector records the item counts of non-final
   pages as evidence. It deliberately still uses the requested size for page-boundary analysis,
   because a service cap of P−1 cannot be told apart from one item lost per page (see
   `docs/providers/m365-mail.md` §6). Revisit once a live tenant shows Graph's paging behaviour.
2. KMS signer (M8, ADR-0020): built, with `emserver`, `emctl schedule --kms-key` and
   `emctl keys retire-file-key`, all tested against the contract fake. Next: a live run against
   a real AWS key (needs an AWS account).
3. M365 streams in `emctl schedule` once a tenant exists. Several scheduler processes per store
   are done (ADR-0014); deferred there: checkpointed campaign steps (revisit with live tenants),
   and scheduler failover (Windows file locks are done, ADR-0014 addendum).
   Incremental ledger verification is done (a locked append on 5,000 entries: about 5.5 ms,
   was about 470 ms).
4. First live M365 run once the founder has the tenant, the app registrations and the certificate.
5. Pack builder slice 2 (ADR-0012) is done (ADR-0024). Next: the clause map and the
   customer requirement profile in the pack preview (UJ-4 steps 2–3), and a SAML run against a
   real IdP tenant (Entra ID, Okta or Google) once the founder has one.
6. Seed verification for the real connectors is built against fakes (`rs-1.6.0`); next a live run
   per connector to measure the real settle time and replace the UNVERIFIED 30 s choice.
7. Alerts: routes are managed in the web app (ADR-0023). Next: a first live Slack, Teams or
   email delivery, and a founder decision on whether an internal SIEM webhook needs an opt-in
   (internal addresses are refused now). Change watcher: an OpenAPI YAML differ if ever needed.

## Founder actions (things only you can do)
1. **Buy test tenants** (about US$82.50/month in total; see `docs/research/00-SYNTHESIS.md`). Start
   with Microsoft 365 Business Basic: the drift ledger can only start once a real tenant runs
   daily, and history cannot be backfilled.
2. **Start customer discovery** with `docs/validation/OUTREACH.md` and `TARGET_LIST.md`
   (goal: 20 interviews, 3 pilots/LOIs in 30 days).
3. Record the Find a Tender notice IDs for the Met Police order (research item marked partially verified).
4. Ask a patent attorney to look at US8510566B1 (time-stamping commitments; flagged medium–high in
   `docs/research/05-ip.md`) before public launch. The same attorney should review the
   tamper-evident audit log: it is now **built provisionally** (ADR-0021, RFC 6962 Merkle log,
   tree heads signed only on export, design-around 1 of `05-ip.md`) because FR-ADM-03 requires
   "Mechanism chosen in an ADR with patent-attorney input". If the attorney advises a change, the
   mechanism is replaced before public launch (OPEN_QUESTIONS 31).
5. Decide how releases are signed and where they are published (`docs/RELEASING.md` §4):
   Sigstore keyless from a release workflow, or a dedicated offline Ed25519 release key kept
   apart from the evidence key. Publishing needs the licence decision too.
6. Review the provider ToS questions in `docs/legal/OPEN_QUESTIONS.md`. New in this session:
   - items 14–15: Graph terms for automated monitoring, and test-mailbox content inside packs;
   - items 16–20: Slack API terms, internal or distributed app, the test-user seat, captures
     inside packs, and Free-plan deletion;
   - items 21–26: Gmail restricted scopes, customer-run delegation, Workspace terms, developer
     policies, key-based or keyless delegation, and quotas.
   - item 27: Adobe font metric data in the PDF writer (notice kept; is an extract covered?).
7. For the first live Microsoft 365 run: one licensed test mailbox with no real data, two app
   registrations (seeder Mail.ReadWrite, collector Mail.Read) with certificate credentials kept in
   a secrets manager, and Exchange RBAC for Applications scoped to that mailbox
   (`docs/providers/m365-mail.md` §8).
   For the first live Slack run, set up the following (`docs/providers/slack-messages.md` §8):
   - a Free or Pro test workspace (not a developer sandbox; see item 8 of OPEN_QUESTIONS);
   - one internal app;
   - a dedicated test user, whose user token does the seeding;
   - a bot token for collection, with the bot invited to one public test channel;
   - both tokens kept in a secrets manager.

   For the first live Gmail run, set up the following (`docs/providers/gmail-messages.md` §8):
   - a dedicated Google Workspace test tenant (delegation may not be limitable to one user);
   - one test mailbox;
   - a service account with domain-wide delegation for `gmail.modify` (seeder) and
     `gmail.readonly` (collector), with its key or keyless signing kept in a secrets manager.
8. Choose a licence before any public release (currently proprietary placeholder).
9. Choose where to publish the daily ledger heads (`heads.jsonl`, ADR-0009), for example a public
   Git repository plus Internet Archive snapshots. Until they are public, P11 only protects
   customers you send the file to directly.
10. Answer the new legal questions in `docs/legal/OPEN_QUESTIONS.md`: 28–31 (audit log),
   34–35 (server-side pack generation) and 38–39 (plan pre-registration).
11. Delete the unused Vercel project "web" (the demo is the "evidencemesh-demo" project).

## Metrics
| Metric | Value | Target |
|---|---|---|
| Defect-suite detection rate | **100.00%** (672/672 instances) | ≥95% |
| Control false alarms | **0 / 39** | 0 |
| False alarms on clean repeat runs | **0 / 30** (10 per fixture set) | 0 / 10 |
| Simulated provider regressions detected | **9 / 9** | all |
| Test coverage | reconcile 98.0%, fixture 96.6%, api 94.4%, watch 93.3%, gmail 92.7%, alert 92.5%, slack 90.7%, queue 95.2%, scheduler 91.1%, drift 89.1%, emserver 88.9%, report 88.7%, bundle 86.7%, m365 83.8%, evidence 75.3%, emctl 75.2%, emverify 68.5% | — |
| M365 connector defect suite (against fake) | items **85 / 85**, transport **15 / 15** detected; 0 / 18 control false alarms | ≥95% |
| Slack connector defect suite (against fake) | items **108 / 108**, transport **34 / 34** detected; 0 / 13 control false alarms | ≥95% |
| Gmail connector defect suite (against fake) | items **91 / 91**, transport **18 / 18** detected; 0 / 18 control false alarms | ≥95% |
| Known verifier gaps open | 0 (3 found in review, 3 fixed) | 0 |
| Providers covered (real) | 3 built and fake-tested (M365 mail, Slack messages, Gmail), 0 run live | 3 |
| Evidence/artefact types with fixtures | 3 simulated sets + M365 mail (folder, message, attachment) + Slack (channel, message, reaction, file) + Gmail (label, message, attachment) | ~40 |
| Unattended run days | 0 | 30 |
| Real drift events found | 0 | ≥1 |
| Customer interviews | 0 | 20 by day 30 |
| Paid pilots / LOIs | 0 | 3 by day 30 |

## How to run
Needs Go 1.24+. No network or credentials.
```
make check          # gofmt, vet, golangci-lint, race tests
make build          # bin/emctl, bin/emverify, bin/emserver
make demo           # full offline demo (scripts/demo.sh)
make web-check      # web app (Node 22.12+): API type drift, typecheck, lint, tests, build
make web-dev        # web app on http://127.0.0.1:5173, with emserver running on :8080
make build-full     # binaries with the web app embedded: bin/emserver --store DIR serves it at /
bin/emctl demo --out .em/demo --drift edit-flag-removed   # simulate a provider change
bin/emctl demo --out .em/demo --drift seed-item-lost      # seeded data lost: SEED_INCOMPLETE, not FAIL
bin/emverify --key .em/demo/keys/signing-key.pub.pem --tsa-root .em/demo/dev-tsa-root.pem .em/demo/sim-chat-core
bin/emctl defects   # seeded defect suite
bin/emctl demo --out .em/demo --ledger .em/ledger.jsonl --drift reactions-dropped  # run twice to confirm drift
bin/emctl drift --ledger .em/ledger.jsonl
bin/emctl report --pack .em/demo/sim-chat-core --out report.html
# period pack: keep runs in a store, then bundle and verify the period
bin/emctl demo --out .em/demo --store .em/store              # repeat with --drift … to create history
bin/emctl bundle --store .em/store --out .em/period          # default period: last 30 days
bin/emverify --key .em/store/keys/root-key.pub.pem --tsa-root .em/store/keys/dev-tsa-root.pem .em/period
bin/emverify --key … --tsa-root … --previous .em/period-earlier .em/period   # continuity (P10)
bin/emctl report --period .em/period --key .em/store/keys/root-key.pub.pem --tsa-root .em/store/keys/dev-tsa-root.pem
# publisher keys: signed history, rotation, revocation
bin/emctl keys show --dir .em/store/keys
bin/emctl keys rotate --dir .em/store/keys
bin/emverify --key .em/store/keys/root-key.pub.pem --key-history .em/store/keys/history.jsonl …
# scheduler: run the sample schedule once (simulated clock), state kept in the store
bin/emctl schedule --spec fixtures/schedules/sim-daily.yaml --store .em/store --once --now 2026-12-15T09:00:00Z
# daily ledger head (publish heads.jsonl), and the period check against it (P11)
bin/emctl heads --store .em/store
# alerts for drift transitions and gaps since the last delivery (text; add --webhook URL with
# the secret in EVIDENCEMESH_ALERT_SECRET for a signed webhook, or --chat slack|teams with the
# chat webhook URL in EVIDENCEMESH_ALERT_CHAT_URL, or --email-to ADDRS --email-from ADDR
# --smtp-addr HOST:PORT for email)
bin/emctl alerts --store .em/store
# provider change watcher (network; public documentation only) and the Atom drift feed
bin/emctl watch poll --dir .em/watch
bin/emctl watch list --dir .em/watch --candidates
bin/emctl watch feed --dir .em/watch --ledger .em/store/ledger.jsonl --out .em/feed.xml
# weekly drift report (last complete ISO week; --week 2026-W50 for another)
bin/emctl weekly --store .em/store --out .em/weekly
bin/emverify --key … --tsa-root … --heads .em/store/heads.jsonl .em/period
# read-only HTTP API over a run store (loopback; see docs/architecture/API.md)
bin/emserver --store .em/store --addr 127.0.0.1:8080
curl -s http://127.0.0.1:8080/api/v1/streams
```
