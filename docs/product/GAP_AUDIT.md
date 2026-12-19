# Gap audit: PRD features and requirements against the code

_Audit date: 2026-12-16 · Commit audited: `979dfd4` (branch `claude/loving-archimedes-lnaboj`)_
_Scope: every `F-` row of `02-PRD.md` §8 and every `FR-` requirement of §9 (NFR rows not audited)._

**How this was checked.** Each row was compared with the code and tests in `internal/`, `cmd/`,
`web/`, `scripts/`, the architecture and user-guide documents, `CHANGELOG.md` and the "Done"
list in `docs/STATUS.md`. A row is **Built** only when code and tests for it exist in the repo.
Everything here runs offline (simulated provider or contract fakes): **no live provider run has
happened yet**, so every connector behaviour stays `UNVERIFIED` until the founder's tenants exist.
The §8 "State" column of `02-PRD.md` carries the short result.

**Legend.**
- *Buildable now*: **Yes** = can be built and tested offline with the simulator or contract
  fakes. **Code yes; live no (X)** = the code can be built now, but proving it against a real
  provider needs founder action X. **No (X)** = blocked on founder action X.
- *Size*: S = up to about a day; M = a few days; L = a week or more (rough).
- **In progress (2026-12-16)**: other work under way on this date; not counted in the top 10.

## 1. Summary (§8 feature rows, 88 in total)

| State | Rows |
|---|---|
| Built | 39 |
| Partly built | 22 |
| Not built (v1 scope) | 18 |
| Not built (Won't in v1, out of scope) | 7 |
| Blocked (founder action) | 2 |

Work in progress on the audit date, by other agents (not marked Built anywhere):
- **Playwright E2E tests** for the web app (the E2E acceptance criteria of FR-WEB-01…07).
- **Seed settle window** (FR-SEED-02) and the **FR-SEED-05 stability re-read** before a drift is
  confirmed (F-SEED-05, F-DRF-04).

**Changes since the audit commit** (same day). The tables below are the
audit as of `979dfd4` and are not re-counted; these rows moved:
- **Built:** Playwright E2E (28 tests, CI job `e2e`); settle window and stability re-read for the
  simulator (`rs-1.2.0`); FR-FIX-06 synthetic-content validator; FR-ENG-06 finding traceability
  (`rs-1.3.0`, V18); FR-SEED-04 scope manifest and `SCOPE_EXCESS` (V19; M365 grants are not
  observable, so no M365 warning is possible); FR-EVD-03 per-assertion acceptance criteria (V20).
- **Partly built:** F-FIX-04 / FR-FIX-05 silent-cap probes (registry `lr-1.1.0`, probes at
  cap−1/cap/cap+1, coverage test; no Teams/Drive probes, no live runs); F-EVD-03 (criteria done;
  plan still signed after seeding, no plan versioning); F-EVD-04 (granted scopes done; build
  digests, SKU, region, SDK versions, TSA identity still missing).
- **Built (later the same day, head `72495cd`):** FR-ENG-04 for listing caps (`rs-1.4.0`);
  F-FIX-01 JSON Schema; FR-FIX-01 cross-OS golden job (defined; not yet run, CI billing);
  FR-FIX-03 pins for all 13 sets; F-WEB-08 public pages (generated, not published);
  F-FEED-02 / FR-FEED-02 offline spec checks and public changelog feeds.
- **Built (head `b10df75`):** FR-EVD-04 fingerprint diff between any two runs in the UI;
  F-EVD-04 build digest, dependency versions and TSA identity (SKU and region still need tenants).
- **Built (head `a3fea15`):** F-REC-04 / FR-REC-05 dual-path reconciliation for the simulator and
  Gmail (`rs-1.5.0`); Purview/Vault/Slack-export paths still need tenants.
- **Built:** F-ADM-06 / FR-ADM-04 organisation isolation (ADR-0018; audit-log isolation waits on the
  audit log).
- **Partly built:** F-ADM-08 External Auditor grants (scoped, expiring, CLI-managed; no audit
  entry per view until the audit log exists).
- **Built:** web UI overhaul (app shell, command palette, settings, sortable and exportable
  tables, URL filter state, saved views, help page); still read-only, so F-WEB-05/06 do not move.
- **Built (2026-12-16, evening):** F-SEED-05 / FR-SEED-02 / FR-SEED-05 read-back, settle window and
  stability re-read for M365, Slack and Gmail against fakes (`rs-1.6.0`); F-FEED-02 / FR-FEED-02
  external validators in CI (W3C feed validator code, JSON Feed Validator); PDF/A-2b reports
  (ADR-0019); Windows file locks; request IDs, server-side runs search, rows per page on Drift and
  Gaps. **Partly built:** F-EVD-10 / FR-EVD-11 AWS KMS signer (ADR-0020) built against a fake; a
  live AWS key and server-side signing remain.
- **Partly built:** FR-FIX-04 (immutable registry enforced in `emctl` and three stores; no HTTP
  `POST` / `409 immutable` until the audit log exists); FR-FEED-02 not run through an external
  validator.

- **Built (2026-12-18, Wave 1):** F-ADM-05 / FR-ADM-03 tamper-evident audit log (ADR-0021,
  **provisional** until the patent-attorney review, OPEN_QUESTIONS 31); with it F-ADM-08 audit
  entries per view and FR-API-04's audit entry; F-EVD-13 long-term archive re-timestamping
  (ADR-0022, V21/P12); F-CLI-01 separate seed/collect/reconcile/run steps, canary and tenant reset;
  F-WEB-02 raw JSON evidence and F-WEB-07 key history page; F-WAT-02 / FR-ALR-02 alert deep links;
  F-FEED-03 vendor feed preview; F-REC-02 / FR-REC-01 recipe files (query and date range declared
  but refused); FR-REC-03 page-token hashes; FR-ENG-05 registry fields (`lr-1.2.0`); FR-ENG-06
  was already built (`rs-1.3.0`, V18), now tested across every behaviour profile.
  **Partly built:** F-EVD-01 / FR-EVD-01 (`rs-1.7.0`: settle window, counts per container,
  registry version, drift transitions; retention #16 needs live tenants, personnel #18 is a
  founder decision); FR-EVD-06 clause tags for every plan and manifest field (not yet shown per
  field in reports or written into packs).
- **Built (2026-12-19, Wave 2):** write endpoints and the Administration pages (F-WEB-05,
  F-WEB-06, FR-API-03, FR-API-04 idempotency keys, FR-FIX-04 `409 immutable`, F-ADM-08 auditor
  grants from the web; ADR-0023) with dial-time SSRF protection for webhook routes; server-side
  pack generation with a file or KMS key (F-WEB-04, FR-WEB-04, ADR-0024) plus F-EVD-10 /
  FR-EVD-11 `emctl schedule --kms-key` and `emctl keys retire-file-key`; SAML SSO (F-ADM-02,
  ADR-0025); plan signed before seeding and plan versioning (F-EVD-03, ADR-0026, `rs-1.8.0`, V23).
  **Not yet run live:** KMS (no AWS account), SAML (tested against a test IdP only).

## 2. Feature rows (§8) that are not fully built

| ID | What is missing | Buildable now? | Size |
|---|---|---|---|
| F-FIX-01 | JSON Schema for the Fixture Definition Language (`FIXTURE_LANGUAGE.md`: "planned"). | Yes | S |
| F-FIX-04 | No silent-cap probe fixture sets; the limitations registry has no `cap` entries. | Code yes; live no (tenants: the caps are provider behaviour) | M |
| F-FIX-05 | 3 real evidence types (M365 mail, Slack messages, Gmail; 10 kinds) of ~40. Teams, OneDrive, Drive, Vault and the rest have no catalogue. | Code yes; live no (M365, Workspace tenants) | L |
| F-FIX-06 | Customer scenario requests: no intake, no per-pilot custom fixture flow. | Yes (process + fixture files); needs pilots to matter | M |
| F-FIX-07 | LLM-suggested fixture ideas (Could). | Yes | M |
| F-SEED-01 | Teams (delegated identity) and OneDrive seeders; mail seeder tested against a contract fake only. | Code yes; live no (M365 tenant, app registrations) | L |
| F-SEED-02 | Seeder built against a contract fake; never run against Slack. | No (Slack test workspace, internal app, tokens) | — |
| F-SEED-03 | Drive and Vault-hold seeders; Gmail seeder tested against a contract fake only. | Code yes; live no (Workspace tenant with Vault) | L |
| F-SEED-05 | Settle window and stability re-read: **in progress (2026-12-16)**. Read-back by ID exists for the simulator only; the M365, Slack and Gmail connectors do not implement `provider.SeedVerifier`. | Yes (connector read-back vs fakes) | M |
| F-SEED-06 | Retention/hold capture: only an operator-supplied `tenantSettings` map exists. | Code yes; live no (tenants) | M |
| F-SEED-07 | Tenant reset / fixture rotation. | Yes (sim), live no | M |
| F-REC-01 | Collectors for every other evidence type; live runs. | Code yes; live no (tenants) | L |
| F-REC-02 | Recipes are a Go struct (`provider.Recipe`), hashed in the plan; no recipe file or schema, and no date range, query, ID type or settle time fields. | Yes | M |
| F-REC-04 | Dual official-path recipes and per-path results (Gmail has `list` and `list-raw` methods, but nothing reconciles two paths in one run). | Partly (sim + fakes); Purview/Vault paths need E5/Vault tenants | L |
| F-REC-06 | Native export ingestion (Purview, Vault, Slack export). | Slack export from its documented format: yes; Purview/Vault: no (E5, Vault licences) | L |
| F-ENG-07 | One `emverify` binary checks only its own rule set: a pack made with an older rule set fails V10 (`VERIFYING_EVIDENCE.md`, "planned, not built"). | Yes | M |
| F-DRF-04 | Stability check before confirmation: **in progress (2026-12-16)**. | — | — |
| F-DRF-05 | Checkpointed, idempotent campaign steps (kill-worker test, no double seeding) deferred; the 30-day unattended soak needs a live tenant. | Code yes; soak no (M365 tenant) | M |
| F-DRF-06 | Canary fixtures (small, more frequent streams). | Yes | S |
| F-WAT-02 | No `msgraph-metadata` OpenAPI diff and no Admin SDK Discovery document. | Yes (network fetch of public docs) | S |
| F-WAT-06 | LLM changelog summaries (Could). | Yes | M |
| F-EVD-01 | Manifest lacks: settle window (#7), counts per container (#8), registry version (#10), retention at seed and collection (#16), drift transitions (#17), personnel/roles (#18) (`EVIDENCE_PACK_SPEC.md` §11). | Yes (format version bump) | M |
| F-EVD-03 | Plan is signed after seeding, before collection (documented deviation); no explicit acceptance criterion per assertion; no "edit after use is rejected" plan versioning. | Yes (needs an ADR on plan-before-seed) | M |
| F-EVD-04 | Fingerprint lacks build digests, granted scopes, SKU, region, SDK versions, TSA identity as components. | Digests, scopes, TSA: yes; SKU, region: live no (tenants) | M |
| F-EVD-08 | Transparency-log anchoring (Could). | Code yes; choice of log and where heads are published is a founder decision (Founder action 9) | M |
| F-EVD-10 | KMS-backed signer; public key history web page. | KMS: no (AWS account); history page: yes | M |
| F-EVD-13 | Long-term archive and re-timestamping plan (NFR-LTV-02 ADR not written). | Yes (ADR + re-timestamp tool) | M |
| F-CLI-01 | No separate `seed`, `collect`, `reconcile`, `run`, `fixtures expand` commands (`demo` does the whole chain). | Yes | M |
| F-WEB-02 | Raw provider JSON and request metadata are not shown (the store keeps whole pages by hash, not per item). | Yes | M |
| F-WEB-04 | Preview only; generating a pack on the server waits on the audit log and server-side signing (ADR-0012 slice 2). | No (patent-attorney input for the audit log; AWS account for KMS) | L |
| F-WEB-05 | Read-only delivery history; no subscription editing or test-send in the UI (routes are a CLI file). | Partly: UI yes; write endpoints wait on the audit log | M |
| F-WEB-06 | No admin UI (users, SSO, keys, audit export); CLI and roles file only. | Partly: UI yes; audit export blocked (patent-attorney input) | L |
| F-WEB-07 | No table virtualisation; keyboard-only E2E is part of the Playwright work **in progress (2026-12-16)**. | Yes | M |
| F-WEB-08 | Limitations registry and methodology exist as Markdown only; no public pages. | Yes (static pages; publishing site is a founder choice) | S |
| F-FEED-02 | Feeds not run through an external validator (FR-FEED-02 acceptance); no separate public vs authenticated feed. | Yes | S |
| F-FEED-03 | Detailed vendor feed. | Yes (sim data); sale needs a vendor customer | L |
| F-ADM-02 | SAML SSO (Should, M8). | Yes (test IdP) | L |
| F-ADM-03 | MFA for non-SSO accounts: there are no local accounts; MFA is left to the identity provider. | Yes, if local accounts are wanted at all (product decision) | M |
| F-ADM-05 | Tamper-evident audit log. | No (patent-attorney input, FR-ADM-03 and `05-ip.md` design-around 1) | M |
| F-ADM-06 | Multi-organisation isolation (one run store per server today). | Yes | L |
| F-ADM-07 | Plans, seats, usage meters (`billing:admin` permission reserved only). | Yes; pricing is a founder decision | M |
| F-ADM-08 | External Auditor role exists with no permissions; no pack-scoped, expiring grants. | Grants: yes; audit entries per view: no (audit log) | M |

**Won't in v1 (not built, out of scope by design):** F-ATC-01, F-FPM-01, F-CRW-01, F-BYO-01,
F-VCP-01, F-PT-01, F-PRV-01.

**Built, but going live waits on the founder:** F-FEED-01 (public changelog files are generated;
publishing waits on legal question 12), F-ALR-01/02 (no live email, Slack or Teams delivery yet),
F-EVD-09 (templates not yet opened in Microsoft Word), F-EVD-02 (demo uses the dev TSA; choice of
production TSA).

## 3. Requirement rows (§9) that are not fully met

FR rows not listed here are met by code and tests at this commit (offline).

| ID | What is missing | Buildable now? | Size |
|---|---|---|---|
| FR-FIX-01 | Golden `expectedHash` test runs in CI on one OS/architecture only (ubuntu); no cross-OS/arch job. | Yes | S |
| FR-FIX-03 | Golden hashes pin the three simulator sets only; the M365, Slack and Gmail fixture sets are not pinned to their version. | Yes | S |
| FR-FIX-04 | No fixture registry and no `409 immutable` (runs do reference the canonical hash). | Yes | M |
| FR-FIX-05 | No `cap` entries and no cap−1/cap/cap+1 probes; no coverage report. | Code yes; live no (tenants) | M |
| FR-FIX-06 | No synthetic-content validator (reserved domains, fabricated-persona list). | Yes | S |
| FR-SEED-02 | Settle window: **in progress (2026-12-16)**. Independent read-back missing for M365, Slack, Gmail. | Yes (vs fakes) | M |
| FR-SEED-03 | No retention/hold capture at seed and collection time; no `internal-config-change` attribution from it. | Code yes; live no (tenants) | M |
| FR-SEED-04 | No scope manifest, granted scopes not in the fingerprint, no `SCOPE_EXCESS` warning. | Yes (token responses in the fakes carry scopes) | M |
| FR-SEED-05 | **In progress (2026-12-16).** | — | — |
| FR-SEED-06 | Adapters do not refuse a wrong identity type (Slack internal app / user token for seeding not enforced); Teams not built. | Slack: yes; Teams: code yes, live no (M365 tenant) | S |
| FR-REC-01 | Recipe schema, recipe file, and the missing fields (see F-REC-02). | Yes | M |
| FR-REC-03 | Request rows lack a page-token hash; API version is kept only when a response header carries it. | Yes | S |
| FR-REC-05 | Dual-path reconciliation (see F-REC-04). | Partly | L |
| FR-ENG-04 | Mechanism built; the 5,000-item delta `$filter` acceptance example cannot run (no cap entry, no M365 delta recipe). | Code yes; live no | M |
| FR-ENG-05 | Registry entries lack API path, access date and first-observed date; plan and manifest carry the entries, not the registry version. | Yes | S |
| FR-ENG-06 | A finding links rule, fixture key and raw capture, but not the request row; the error category comes from the rule catalogue, not the finding; no contract test for all five links. | Yes | S |
| FR-DRF-07 | Kill-worker resume test and 30 days unattended (see F-DRF-05). | Test yes; soak no (M365 tenant) | M |
| FR-WAT-01 | `msgraph-metadata` OpenAPI and Admin SDK Discovery not polled; a failed fetch is printed and retried but raises no ops alert. | Yes | S |
| FR-WAT-04 | Linker identity and rationale are recorded in the link log; the "audit log shows linker" part waits on the audit log. | No (patent-attorney input) | S |
| FR-EVD-01 | Fields #7, #8, #10, #16, #17, #18 missing (see F-EVD-01). | Mostly yes; #16 live no | M |
| FR-EVD-02 | Plan made after seeding; plan edit lock/versioning across runs not built. | Yes (ADR first) | M |
| FR-EVD-03 | No per-assertion acceptance criteria; pack does not show met / not met per criterion. | Yes | M |
| FR-EVD-04 | Fingerprint components missing (see F-EVD-04); no fingerprint diff between two arbitrary runs in the UI (drift detail compares the runs of one issue). | Mostly yes | M |
| FR-EVD-06 | Clause tags are per section (`clauseRefs` / `clauseNone`), not per field. | Yes | S |
| FR-EVD-09 | Reproduction of verification by an engineer outside the team (M8 exit). | No (founder must find an independent engineer) | — |
| FR-EVD-11 | Production keys in KMS/HSM (key history and rotation are built). | No (AWS account) | M |
| FR-API-03 | No mutating endpoints yet, so no idempotency keys. | No (write endpoints wait on the audit log) | S |
| FR-API-04 | Scopes, expiry, revocation (file re-read on change) and show-once built; the audit entry is missing. | No (audit log) | S |
| FR-CLI-01 | Missing subcommands (see F-CLI-01); `make demo` does run seed → collect → reconcile → sign → verify. | Yes | M |
| FR-CLI-02 | Reproducible builds, checksums and SBOM built; release signatures and open-source licence not decided. | No (founder: release signing, Founder actions 5 and 8) | S |
| FR-WEB-01 | Built; its E2E test is part of the Playwright work **in progress (2026-12-16)**. | — | — |
| FR-WEB-02 | Raw before/after JSON and request metadata missing; 3-click E2E **in progress (2026-12-16)**. | Yes | M |
| FR-WEB-03 | Built (Go test unzips the download and verifies it); browser E2E **in progress (2026-12-16)**. | — | — |
| FR-WEB-04 | Server-side generation (see F-WEB-04). | No (audit log, KMS) | L |
| FR-WEB-05 | No subscription settings or test-send in the UI (CLI `emctl alerts --test` exists). | Partly (write endpoints wait on the audit log) | M |
| FR-WEB-06 | No admin UI; no audit log. | Partly (audit log blocked) | L |
| FR-WEB-07 | No table virtualisation; keyboard-only E2E **in progress (2026-12-16)**. | Yes | M |
| FR-ALR-01 | Code path built (scheduler `--alerts`, `confirmDelay`); p95 ≤ 15 min not measured. | No (M4 soak on a live tenant) | S |
| FR-ALR-02 | Alerts carry no deep link to the web app. | Yes | S |
| FR-ALR-04 | Weekly report is per run store (Monday), not per subscription; 12-week pilot record not started. | Per-subscription: yes; 12 weeks: no (pilot customers) | M |
| FR-FEED-02 | No external validator run; no separate public and authenticated feeds. | Yes | S |
| FR-FEED-03 | Not built (see F-FEED-03). | Yes | L |
| FR-ADM-01 | OIDC built; SAML and MFA not (see F-ADM-02, F-ADM-03). | Yes | L |
| FR-ADM-03 | Not built. | No (patent-attorney input) | M |
| FR-ADM-04 | Not built (see F-ADM-06). | Yes | L |
| FR-ADM-05 | No pack-scoped, expiring auditor grants; per-view audit entries wait on the audit log. | Grants: yes; audit: no | M |

## 4. Top 10 items buildable now (offline), ranked

Excludes the work in progress on 2026-12-16 (Playwright E2E, seed settle window, FR-SEED-05).

1. **Seed read-back for the M365, Slack and Gmail connectors** (FR-SEED-02, F-SEED-05; M) —
   `SEED_INCOMPLETE` protects simulated runs only; it must work before the first live run, or a
   lost seed item reads as provider drift. Coordinate with the in-progress settle-window work.
2. **Verifier that checks every released rule set** (F-ENG-07; M) — today a new rule set makes
   every older pack fail V10, which breaks the 30-year offline verification promise.
3. **Missing manifest fields: personnel/roles, registry version, settle window, counts per
   container, drift transitions** (F-EVD-01; M) — the signed manifest is the core deliverable and
   FSR Code 24.12.2 (d) asks for personnel.
4. **Per-assertion acceptance criteria, met / not met in the pack** (FR-EVD-03, F-EVD-03; M) —
   clause (i) "assessment of compliance with acceptance criteria" is what a quality reviewer reads
   first.
5. **Scope manifest, granted scopes in the fingerprint, `SCOPE_EXCESS` warning** (FR-SEED-04,
   F-EVD-04; M) — least privilege must be provable before tenant credentials exist; the fakes
   already return scopes.
6. **Retention/hold capture at seed and collection time, with `internal-config-change`
   attribution** (F-SEED-06, FR-SEED-03; M) — a Must for M1; without it a retention change in our
   own tenant can be reported as provider drift.
7. **Declarative recipe files with a schema** (F-REC-02, FR-REC-01; M) — recipes are Go code
   today; pilots need to read and pin "how we collected" as a document.
8. **Silent-cap probe fixtures and `cap` registry entries** (F-FIX-04, FR-FIX-05, FR-ENG-04; M) —
   documented caps are the product's main drift story; the fixtures and the cap−1/cap/cap+1
   check can be written and tested against the simulator now, then confirmed live.
9. **Finding traceability: request-row link and error category on every finding** (FR-ENG-06,
   NFR-AUD-01; S) — small change that closes an audit-trail gap in every pack.
10. **Synthetic-content validator for fixtures** (FR-FIX-06, NFR-PRIV-01; S) — guards against a
    real address or name entering a test tenant or a pack before live seeding starts.

Next candidates (all buildable now): FDL JSON Schema (F-FIX-01, S); alert deep links (FR-ALR-02,
S); feed validation (FR-FEED-02, S); `msgraph-metadata` and Admin SDK sources plus a fetch-failure
alert (F-WAT-02, FR-WAT-01, S); checkpointed campaign steps with a kill-worker test (F-DRF-05, M);
`emctl seed|collect|reconcile|run` (F-CLI-01, M); re-timestamping ADR and tool (F-EVD-13, M).

## 5. Founder-blocked items, by blocker

| Blocker (founder action) | Rows |
|---|---|
| Test tenants (M365, Slack workspace, Workspace with Vault) and app registrations | F-SEED-01/02/03 live runs, F-REC-01 live, F-FIX-04/05 live confirmation, F-DRF-05 soak, FR-ALR-01 measurement, FR-SEED-03 live, F-EVD-04 SKU/region |
| Patent-attorney input on the audit-log mechanism | F-ADM-05, FR-ADM-03, FR-API-03, FR-API-04 (audit part), FR-WAT-04 (audit part), F-WEB-04/05/06 write paths |
| AWS account for the KMS signer | F-EVD-10, FR-EVD-11, F-WEB-04 server-side signing |
| Release signing and licence decision | FR-CLI-02 |
| Legal question 12 (publishing the changelog) | F-FEED-01 go-live |
| An independent engineer for the verification re-implementation test | FR-EVD-09 |
| E5 / Vault licences | F-REC-04, F-REC-06 (Purview and Vault paths) |
