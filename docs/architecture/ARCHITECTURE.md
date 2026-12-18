# EvidenceMesh — Architecture

_Status: Phase 2 (GATE 2, delegated per ADR-0000) · 2026-12-15 · Owner: engine_
_Related: ADR-0001…0006, `FIXTURE_LANGUAGE.md`, `RULES.md`, `EVIDENCE_PACK_SPEC.md`, `THREAT_MODEL.md`, PRD (`docs/product/02-PRD.md`)._

## 0. Read this first: built now vs planned

This document separates what **exists in the repository today** from what is **planned**. Every
diagram marks planned parts. Nothing here should be read as a claim that a planned part works.

| Area | Built now (in code, tested, runs offline in CI) | Planned (not built) |
|---|---|---|
| Fixtures | Fixture language v1 loader and expander (`internal/fixture`), deterministic generators, Unicode and DST corpora, page-edge generator | JSON Schema for editor support, `sizes` corpus |
| Providers | Plugin interfaces (`internal/provider`); **simulated provider** over real HTTP (`internal/provider/sim`) with 14 behaviour profiles (including `seed-item-lost` and `seed-item-lost-during-collection`, tenant-side loss of seeded data, and two eventual-consistency profiles); **seed read-back verification** (`provider.SeedVerifier`, implemented for the simulator: `GET /api/items/{id}`, and against contract fakes for the M365 mail, Gmail and Slack connectors: each provider's documented single-message read) with a pre-registered **settle window** (`provider.SeedSettler`, simulator 2 s; the real connectors 30 s, an EvidenceMesh choice because no provider documents a read-after-write delay) and the **stability re-read** of missed items after collection (FR-SEED-05); **Microsoft 365 mail** over Graph v1.0 with an Entra client-credentials certificate token source (`internal/provider/m365`), tested against a contract fake, not yet run live | Live M365 runs (need a tenant), Slack and Google Workspace connectors; the real connectors' seed read-back and settle window checked against live tenants (FR-SEED-02, FR-SEED-05) |
| Capture store | Content-addressed SHA-256 store, memory and filesystem (`internal/capture`) | Object storage (S3-compatible) backend, retention enforcement |
| Engine | Normalisers (`internal/normalize`), reconciliation rules `rs-1.3.0` (`internal/reconcile`; `rs-1.0.0` plus the SEED_INCOMPLETE verdict, its settle window and the stability re-read, and evidence links on every finding), raw-schema fingerprint, defect injection suite (`internal/faults`), **drift state machine with a hash-chained ledger** (`internal/drift`), **known-limitations registry** with version and content hash, checked against the rule and kind catalogues (`internal/limits`, `docs/methodology/LIMITATIONS.md`) | Drift ledger in Postgres |
| Evidence | Pre-registered signed plan, signed manifest, DSSE + Ed25519, RFC 3161 (HTTP TSA client + local development TSA), sealed pack, offline verifier V01–V22 (V21 only for a renewed pack) with a **signed publisher key history**, **per-item Merkle inclusion proofs** exported on request and verified offline (I01–I12, `emctl proof`, `emverify --proof`) (`internal/evidence`, ADR-0007); HTML and deterministic PDF validation reports for one run and for a period, and the Weekly Drift Report (HTML, JSON, PDF; emailed weekly), with FSR/ISO/SWGDE clause map and wording lint (`internal/report`, PDF writer `internal/report/pdf`, ADR-0011; PDF/A-2b with embedded Go fonts, checked with veraPDF in CI, ADR-0019); verification procedure (`docs/methodology/VERIFYING_EVIDENCE.md`); **period Validation Evidence Pack** over every run in a period with completeness check, gap entries and **signed daily ledger heads** (P11, ADR-0009) (`internal/bundle`) | AWS KMS signer built (`internal/kmssign`, `emctl --kms-key`, ADR-0020) but not yet run against a real AWS key; published key-history heads |
| Orchestration | One run in-process: `campaign.Seed` + `campaign.Run`; **job queue** (ADR-0002, in memory with a state file, `internal/queue`) and **scheduler** with per-tenant exclusion, deterministic retries and confirmation re-collection (`internal/scheduler`, `docs/architecture/SCHEDULER.md`) | Postgres queue, checkpointed campaign steps, several workers per store, gap recording |
| Interfaces | `emctl` (version, keygen, keys, fixtures validate, profiles, demo [--ledger \| --store], defects, schedule, bundle, heads, alerts, watch, drift, rules, report [--pack \| --period]), `emverify`, `scripts/demo.sh`; `emserver` read-only HTTP API v1 (OpenAPI 3.1, `docs/architecture/API.md`); alerts with a signed webhook (`internal/alert`, `docs/architecture/ALERTS.md`) | API authentication and write endpoints, web app (ADR-0005), email/chat alert sinks, OpenAPI-YAML change diff |
| Deployment | Static Go binaries built with `CGO_ENABLED=0 -trimpath`; CI on GitHub Actions | Single binary + Postgres + object storage in a UK region with KMS (ADR-0006) |

The engine is deliberately **offline-first**: every piece that decides a test result can run on a
laptop with no network and no credentials. Real providers will plug into the same interfaces.

---

## 1. System context

EvidenceMesh seeds **known synthetic data** into **its own isolated test tenants**, collects it back
through the official APIs, compares what came back with what was seeded, and publishes signed test
results. Customers receive evidence packs they check offline. EvidenceMesh never touches customer
tenants or customer data in v1 (PRD NFR-PRIV-01).

```mermaid
flowchart LR
  subgraph EM["EvidenceMesh"]
    ENG["Engine + evidence service<br/>(built: CLI, offline)"]
    SVC["emserver: read-only API (built);<br/>scheduler role, web app (PLANNED)"]
  end
  OP["Operator<br/>(founder today)"] -->|emctl| ENG
  ENG -->|seed + collect via official APIs| PT["Provider test tenants<br/>M365 / Slack / Google<br/>(PLANNED; sim provider today)"]
  ENG -->|SHA-256 of signature| TSA["RFC 3161 Time-Stamp Authority<br/>(external; local dev TSA today)"]
  ENG -->|evidence packs| CUST["Customer: quality manager,<br/>eDiscovery lead (P1/P2)"]
  CUST -->|hand pack to| EXP["Independent / opposing expert (P5)"]
  EXP -->|emverify, offline| PACK[("Evidence pack")]
  SVC -.->|alerts, drift feed| CUST
  SVC -.->|vendor drift feed| VEND["Tool vendors (P4)"]
  WATCH["Provider changelogs,<br/>Discovery and CSDL docs (watcher)"] -.-> SVC
```

Actors:

- **Operator** runs `emctl`. Today this is the founder on a workstation.
- **Provider test tenants** are paid, isolated tenants owned by EvidenceMesh (founder action; not
  yet bought). Today the **simulated provider** stands in for them.
- **TSA** gives trusted time. In demos and tests a local development TSA is used; packs say so.
- **Customer** files the pack in their own validation library. The judgement about fitness for
  purpose is theirs, never ours (PRD wording rules; FSR-G-218 §8.2.1).
- **Independent expert** verifies the pack with `emverify` or their own re-implementation, without
  contacting EvidenceMesh.

---

## 2. Containers

```mermaid
flowchart TB
  subgraph built["Built now"]
    EMCTL["emctl (CLI)<br/>cmd/emctl"]
    EMVERIFY["emverify (offline verifier)<br/>cmd/emverify"]
    LIB["Engine library<br/>internal/*"]
    SIM["Simulated provider<br/>HTTP server on 127.0.0.1"]
    FS[("Pack directories +<br/>capture files on disk")]
  end
  subgraph planned["Planned"]
    SRV["emserver (one Go binary;<br/>roles: api, scheduler, worker)"]
    PG[("PostgreSQL:<br/>runs, job queue, drift ledger, audit log")]
    OBJ[("S3-compatible object storage:<br/>captures, packs")]
    KMS["Cloud KMS (signing key)"]
    WEB["Web app (Vite + React SPA,<br/>embedded in emserver)"]
    CONN["Provider connectors<br/>m365 / slack / google"]
  end
  EMCTL --> LIB
  EMVERIFY --> LIB
  LIB --> SIM
  LIB --> FS
  SRV -.-> LIB
  SRV -.-> PG
  SRV -.-> OBJ
  SRV -.-> KMS
  WEB -.-> SRV
  LIB -.-> CONN
```

`emverify` links only the parts it needs (`evidence`, `canon`, `merkle`, `capture`, `reconcile`,
`normalize`, `model`, `provider` types). It opens no sockets and needs no database.

---

## 3. Components (Go packages)

| Package | Responsibility | Key entry points | Status |
|---|---|---|---|
| `internal/canon` | RFC 8785 canonical JSON, integer-only profile, duplicate keys and lone surrogates rejected | `Marshal`, `Canonicalize` | Built |
| `internal/merkle` | RFC 6962 Merkle tree hash, inclusion proofs (RFC 9162 verification), used by item proofs (`evidence.BuildItemProofFS`, `evidence.VerifyItemProof`) | `Root`, `InclusionProof`, `VerifyInclusion` | Built |
| `internal/detrand` | Deterministic PRNG: `block_i = SHA-256(seed ‖ uint64_be(i))` | `NewFromStrings`, `IntN`, `Pick` | Built |
| `internal/model` | Provider-neutral evidence model: items, field types, expectation modes, observability, catalogue | `Item`, `KindSpec`, `SortItems`, `FormatTime`, `ParseTime` | Built |
| `internal/fixture` | Fixture language v1: strict YAML loader, validation, expansion into expected state + seeding steps | `LoadFile`, `LoadDir`, `Parse`, `Expand` | Built |
| `internal/provider` | Plugin interfaces and shared records; per-provider endpoint allow-list with roles (collect, seed, verify, auth) checked before every request (PRD FR-REC-02) | `Provider`, `Seeder`, `Collector`, `Recipe`, `GroundTruth`, `Collection`, `AllowList`, `Endpoint` | Built |
| `internal/provider/endpointscan` | Static half of FR-REC-02: parses a provider package and fails its test when the source builds a request path, or names a URL, that is not on the allow-list | `Scan`, `Check`, `Builder` | Built |
| `internal/provider/sim` | In-memory SaaS tenant with a REST API + seeder/collector client; behaviour profiles emulate provider changes | `NewServer`, `Provider`, `NamedProfiles` | Built |
| `internal/capture` | Content-addressed raw response store | `Store`, `Memory`, `Dir` | Built |
| `internal/normalize` | Named, versioned normalisers (`text/v1`, `html-text/v1`) | `Get` | Built |
| `internal/reconcile` | Rule catalogue `rs-1.3.0`, matching, findings, verdict, seed check (`CheckSeed`), stability check (`CheckStability`), raw-schema fingerprint | `Reconcile`, `CheckSeed`, `Rules`, `Fingerprint` | Built |
| `internal/faults` | Seeded defect suite (item-level and HTTP-transport-level) with controls | `ItemDefects`, `TransportDefects`, `RunItemSuite`, `Summarise` | Built |
| `internal/evidence` | Plan, manifest, DSSE, keys, signed key history (ADR-0007), TSA, pack writer, verifier V01–V22 (V21 archive chain of a renewed pack, V22 run record), archive timestamp renewals (ADR-0022) | `BuildPlan`, `Writer.CommitPlan`, `Writer.Seal`, `Verify`, `RenewArchive`, `CheckArchiveChain` | Built |
| `internal/campaign` | One run: plan → collect → reconcile → seal | `Seed`, `Run` | Built |
| `internal/version` | Build version via `-ldflags` | `Version` | Built |
| `internal/drift` | Drift state machine (§7) and hash-chained, replay-verified ledger | `Tracker.Observe`, `Ledger.Append`, `ReadJSONL` | Built |
| `internal/bundle` | Period Validation Evidence Pack (FR-EVD-05/07): run store, signed index over every run in a period plus the drift ledger, verifier P01–P09 and P13 (run records against the ledger), cross-pack continuity P10, P12 for a renewed pack; `Select` is the run selection the builder, the verifier and the API's pack preview share (ADR-0012) | `Build`, `Select`, `Verify`, `VerifyAfter`, `Store`, `Observation` | Built |
| `internal/queue`, `internal/store` | Postgres job queue and persistence (ADR-0002) | — | Planned |
| `internal/api`, `cmd/emserver` | Read-only HTTP API v1 over one run store, or over several organisations' stores with the organisation taken from the credential (`emserver --orgs`, ADR-0018), OpenAPI 3.1; includes the read-only period pack preview (`GET /api/v1/packs/preview`, ADR-0012) | `Server`, `Options`, `New`, `NewMulti`, `OrgOptions`, `Handler`, `HTTPServer`, `OpenAPI` | Built (read-only; auth planned) |
| `internal/orgs` | The organisations file of `emserver --orgs` and `emctl orgs check` (ADR-0018): strict parsing, no shared or nested stores, watcher directories or credential files, no token in two organisations | `Load`, `Parse`, `Check`, `CheckCredentials` | Built |
| `internal/watch` | Provider change watcher (FR-WAT-01…04) and drift feed (Atom 1.0, JSON Feed 1.1 and RSS 2.0); hash-chained change and link logs (`docs/architecture/CHANGE_WATCHER.md`) | `LoadSources`, `Watcher.Poll`, `Suggest`, `RecordLink`, `RenderDriftFeed`, `RenderDriftJSONFeed`, `RenderDriftRSS` | Built (OpenAPI YAML diff planned) |
| `internal/report` | HTML and PDF validation reports from a verified pack or period pack, Weekly Drift Report, public provider changelog (F-FEED-01, `docs/user-guide/PUBLIC_CHANGELOG.md`); forbidden-terms lint (FR-EVD-12) | `Build`, `RenderHTML`, `RenderPDF`, `RenderPeriodPDF`, `RenderWeeklyPDF`, `BuildChangelog`, `LintText` | Built (PDF/A-2b, ADR-0011, ADR-0019) |
| `internal/wording` | Forbidden-terms lint (PRD FR-EVD-12) shared by every renderer of outward text: reports, Change Events, customer templates, alerts (every channel), drift feeds, weekly report JSON and email, changelog JSON; no module dependencies | `LintText`, `LintHTML`, `LintJSON`, `Check` | Built |
| `internal/report/pdf` | Deterministic stdlib-only PDF writer: A4 layout, tables with repeated headers, clause-map margin column, page numbers; structural check and text extraction | `New`, `Doc.Bytes`, `Validate`, `ExtractText` | Built (ADR-0011) |
| `internal/provider/m365` | Microsoft Graph v1.0 mail connector: seeder (drafts in dedicated folders), collector ($top paging, nextLink verbatim, attachments hashed by us), injected `TokenSource`, https-only with same-origin check; tested against a contract fake only (`docs/providers/m365-mail.md`, 17 items UNVERIFIED until a live tenant exists) | `New`, `Seed`, `Collect`, `Catalogue` | Built (fake-tested) |
| `internal/provider/slack` | Slack channel messages: seeder (test-user token: post, edit, delete, react, upload), collector (bot token: conversations.history/replies, cursor paging, files hashed by us, token only to allow-listed file hosts); tested against a contract fake only (`docs/providers/slack-messages.md`, 27 items UNVERIFIED until a live workspace exists) | `New`, `Seed`, `Collect`, `Catalogue` | Built (fake-tested) |
| `internal/provider/gmail` | Gmail API v1: seeder (insert with labels as containers, trash/untrash, label moves), collector (`list` full + attachments.get, `list-raw` parsed locally, nextPageToken paging), service-account domain-wide delegation through `crypto.Signer`; tested against a contract fake only (`docs/providers/gmail-messages.md`, 18 items UNVERIFIED) | `New`, `Seed`, `Collect`, `Catalogue`, `NewServiceAccount` | Built (fake-tested) |
| `internal/provider/{gdrive,vault}` | Drive and Vault connectors | — | Planned |

Dependency rule (enforced by imports today): `reconcile` depends only on `model`, `normalize` and
`provider` types — never on a concrete provider. `evidence` depends on `reconcile` (to recompute
results during verification) but not on any provider implementation.

```mermaid
flowchart LR
  emctl --> campaign
  emctl --> faults
  emctl --> sim["provider/sim"]
  emverify --> evidence
  campaign --> evidence
  campaign --> reconcile
  campaign --> fixture
  campaign --> provider
  evidence --> reconcile
  evidence --> capture
  evidence --> merkle
  evidence --> canon
  reconcile --> normalize
  reconcile --> model
  reconcile --> provider
  sim --> provider
  sim --> fixture
  provider --> fixture
  provider --> capture
  fixture --> detrand
  fixture --> canon
  fixture --> model
  faults --> detrand
  faults --> reconcile
```

---

## 4. Data flow of one run

```
fixture YAML ──Parse──▶ Set ──Expand──▶ Expanded (expected state, steps, sourceHash, expectedHash)
        ──Seeder.Seed──▶ GroundTruth (+ provider IDs, captured server values, seed log, catalogue)
        ──BuildPlan + CommitPlan──▶ plan.json / plan.dsse.json / plan.tsr   ← signed + timestamped
        ──Collector.Collect──▶ Collection (canonical items + telemetry) + raw captures (SHA-256)
        ──Fingerprint + Reconcile──▶ Result (findings, verdict)
        ──Seal──▶ ground-truth.json, collection.json, captures/, keys/, manifest.* ← signed + timestamped
        ──emverify (offline)──▶ V01–V22 report
```

Step by step (code references in brackets):

1. **Fixture** — a versioned YAML file (`fixtures/sim/*.yaml`). Strict parsing rejects unknown
   fields, anchors/aliases, custom tags and multiple documents [`fixture.Parse`].
2. **Expand** — a pure function: validation, generators seeded by
   `SHA-256(name ‖ 0x00 ‖ version ‖ 0x00 ‖ seed ‖ 0x00 ‖ generatorKey)`, lifecycle fold, markers
   `EM1-<sourceHash[0:8]>-<key>`, items sorted by key, `expectedHash` [`fixture.Expand`].
3. **Seed** — the seeder runs the steps in order against the tenant and records provider IDs,
   server-assigned (`captured`) values and every response body in the capture store; the result is
   the **ground truth**, sorted with `model.SortItems` [`sim.Provider.Seed`, `campaign.Seed`].
4. **Pre-registered plan** — fixes fixture hashes, ground-truth root and hash, recipe, rule set and
   rule catalogue hash, limitations, acceptance criteria and optional baseline schema; it is signed
   (DSSE/Ed25519) and RFC 3161-timestamped **before collection starts** [`evidence.BuildPlan`,
   `Writer.CommitPlan`]. Under rule set `rs-1.8.0` (ADR-0026) this plan is the **seed record**:
   a pre-registration fixing everything known before seeding (fixture and seed-plan hashes,
   expected ground truth without provider-assigned values, recipe, rule set, limitations,
   verdict policy, criteria rules, seed verification, plan version) is signed and time-stamped
   **before step 3** [`evidence.BuildPreRegistration`, `Writer.PreRegister`,
   `campaign.PreRegister`], and the seed record binds the seeded ground truth to it
   [`evidence.BuildSeededPlan`]; V23 checks the order and the binding.
   When the provider implements `provider.SeedVerifier`, the plan pre-registers seed
   verification (`seedVerification`), the stability re-read (`stabilityReRead`) and, when the
   provider declares one (`provider.SeedSettler`), its settle window (`seedSettle`).
4a. **Verify the seed** (FR-SEED-02) — every ground-truth item is read back by the provider ID
   recorded at seed time, through a path other than the collector under test (simulator:
   `GET /api/items/{id}`), raw responses captured; the observations go into the collection as
   `seedReadBack` [`campaign.Run`, `sim.Provider.VerifySeed`]. With a settle window, items not yet
   read back as planted are re-read with backoff until the window ends (no round after the
   deadline), and the read-back records the window followed [`campaign.verifySeedSettled`]. A
   missing or changed seeded item makes the run `SEED_INCOMPLETE` at step 6; collection still runs.
5. **Collect** — the collector pages through every in-scope container with the recipe's page
   size, stores **every raw response body** in the capture store, records each request (method,
   endpoint without credentials, status, page, item count, capture digest, retry flag), counts
   429/5xx and retries, and normalises items onto the canonical model keeping `rawRef` and
   `position` [`sim.Provider.Collect`].
6. **Reconcile** — matching by provider ID then marker; every rule in `rs-1.3.0` runs; documented
   limitations reclassify (never drop) findings; verdict computed by fixed policy; the seed check
   (`reconcile.CheckSeed`) is recorded as `results.seedCheck` and, when incomplete, overrides the
   verdict with `SEED_INCOMPLETE` [`reconcile.Reconcile`]. When the plan has a baseline schema, the raw-response fingerprint is
   compared (STRUCT-001) [`reconcile.Fingerprint`].
6a. **Stability re-read** (FR-SEED-05) — every item of a COMP-001 finding not covered by a
   limitation is read back again by provider ID (`collection.stabilityReadBack`), and the run is
   reconciled again: an item absent or changed on the re-read is `tenant-instability-suspected`
   (`results.stabilityCheck`) and the verdict is `SEED_INCOMPLETE` [`campaign.Run`,
   `reconcile.CheckStability`].
7. **Seal** — refuses to continue if the ground truth changed since the plan; writes ground truth,
   collection, referenced captures, public key, optional development TSA root; computes roots and
   `resultHash`; signs and timestamps the manifest; writes `VERIFY.md` [`Writer.Seal`].
8. **Offline verify** — 16 checks: signatures, timestamps, plan-before-manifest order, plan ↔
   manifest consistency, file and Merkle integrity, capture integrity, and **independent
   recomputation of the result** [`evidence.Verify`, `emverify`].

### 4.1 Sequence for one run (as built)

```mermaid
sequenceDiagram
  autonumber
  actor Op as Operator (emctl demo)
  participant C as campaign
  participant F as fixture
  participant P as Provider (sim over HTTP)
  participant S as capture.Store
  participant E as evidence.Writer
  participant T as TSA
  participant R as reconcile
  participant V as emverify (later, offline)

  Op->>C: Seed(set)
  C->>F: Expand(set, catalogue)
  F-->>C: Expanded (steps, expectedHash)
  C->>P: Seed(expanded)
  P->>S: Put(each response body)
  P-->>C: GroundTruth
  Note over Op,P: (demo --drift) provider behaviour changes here
  Op->>C: Run(config)
  C->>E: BuildPlan + CommitPlan(plan)
  E->>E: JCS(plan), DSSE sign (Ed25519)
  E->>T: Timestamp(SHA-256(signature))
  T-->>E: token (plan.tsr)
  C->>P: Collect(recipe)
  P->>S: Put(each page / blob)
  P-->>C: Collection (+ telemetry)
  C->>R: Fingerprint + Reconcile(gt, col, plan options)
  R-->>C: Result (findings, verdict)
  C->>E: Seal(plan, gt, col, result, store)
  E->>E: write files, roots, resultHash, DSSE sign manifest
  E->>T: Timestamp(SHA-256(signature))
  T-->>E: token (manifest.tsr)
  Op->>V: emverify --key K --tsa-root R pack/
  V->>V: V01..V15 (no network)
```

---

## 5. Determinism guarantees

Same inputs must give the same findings, verdict and `resultHash` on any machine (NFR-DET-01).
How the code achieves this:

| Guarantee | Mechanism | Where |
|---|---|---|
| One byte form per JSON value | RFC 8785 JCS, integer-only profile (±(2^53−1)), duplicate keys and lone surrogates rejected, UTF-16 key order | `internal/canon` |
| No floats anywhere in evidence | Canon rejects them; field values are canonical strings (`model.FieldType`) | `canon`, `model` |
| Stable ordering | Ground-truth items sorted by key/provider ID/marker (recursive); containers sorted; findings sorted by severity then signature; maps emitted via sorted keys; capture digests sorted | `model.SortItems`, `reconcile.result`, `evidence.CapturesRoot` |
| No hidden randomness in expansion | `detrand`: SHA-256 counter-mode stream, rejection sampling, seeded per generator | `internal/detrand`, `fixture/generate.go` |
| Defect suite reproducible | Randomness seeded per (defect, trial) via `detrand` | `internal/faults` |
| Versioned rules | `RuleSetVersion = "rs-1.3.0"` and `RuleCatalogueHash` committed in the plan; V10 checks the pack's rule set is a released one the verifier keeps (registry of released rule sets) and V14 recomputes under it | `reconcile/rules.go`, `reconcile/rulesets.go`, `evidence` |
| Versioned normalisers | Named `text/v1`, `html-text/v1`; names recorded in the manifest | `internal/normalize` |
| Result commitment | `resultHash = SHA-256(JCS(result))`; V14 recomputes it from shipped ground truth + collection | `evidence.ResultHash`, `Verify` |
| Pure engine | `Reconcile` reads no clock, no environment, no network | `internal/reconcile` |
| Byte-exact raw data | Response bodies stored unchanged, named by SHA-256 | `internal/capture` |

What is **intentionally not deterministic** (and is not part of `resultHash`): `planId`, `runId`
(CSPRNG), `createdAt`, `collectionStarted/Ended`, `seededAt`, TSA tokens, simulated provider IDs
across processes, and the Go version / OS / arch recorded in the manifest.

---

## 6. Simulated provider and defect suite (how drift is exercised offline)

The simulated provider is an in-memory tenant with a small REST API (`POST /api/containers`,
`POST /api/containers/{cid}/items`, `GET/PATCH/DELETE /api/items/{id}`, restore, move, children,
paged `GET /api/containers/{cid}/items`, `GET /api/blobs/{sha256}`). `GET /api/items/{id}` is the
seed read-back path: the item as listings render it plus its `containerId`, deleted items
included, 404 when absent. A `Profile` controls behaviour.
The named profiles (`emctl profiles`) emulate provider changes **after** seeding:
`edit-flag-removed`, `edit-history-removed`, `reactions-dropped`, `deleted-hidden`,
`page-off-by-one`, `body-truncated`, `timezone-shift`, `second-precision`, `page-size-capped`,
plus `baseline`; and `seed-item-lost`, which is not a provider change but tenant-side data loss
(the first item created in each container is gone: 404 on read-back, absent from listings), so
runs are `SEED_INCOMPLETE`. The knobs behind it are `lostItemsPerContainer` and `lostItemId`.
`seed-item-lost-during-collection` (`lostAtFirstListing`) loses the first item of each container
when that container is first listed: the pre-collection read-back finds it, the stability re-read
does not (`tenant-instability-suspected`). `SettleOps` emulates eventual consistency of listings by
request count; `visibilityDelay` hides new items from reads by ID and listings for a time after
they were written (on an injectable clock): `visibility-lag-within-settle` (1 s, inside the
simulator's documented 2 s settle window `sim.SeedSettle`) and `visibility-lag-beyond-settle`
(1 h). The simulator does not claim to imitate
any real provider exactly.

The defect suite (`internal/faults`, `emctl defects`) injects known defects into copies of a clean
collection and into the HTTP transport, and runs **controls** (meaningless changes such as CRLF vs
LF) to count false alarms. `scripts/demo.sh` runs in CI and checks: clean run PASS and verifies;
one changed byte is detected; a provider change after seeding gives FAIL and the FAIL pack verifies; seeded data lost after seeding gives SEED_INCOMPLETE;
defect-suite metrics are printed.

---

## 7. Drift state machine (built — `internal/drift`, `RULES.md` "Drift")

Each finding has a **signature** (`reconcile.Finding.Signature()` = `rule|container|key|childKey|field`).
Signatures are tracked per **stream** = `provider/evidenceType/fixture/recipe`. Findings classed
`expected` (documented limitations) or `transport` are not drift. The policy
(`drift.DefaultPolicy`: confirm after 2 consecutive runs, flaky at ≥3 presence flips within 10
runs) is recorded in every ledger entry.

```mermaid
stateDiagram-v2
  [*] --> Suspected: signature not in the previous conclusive run
  Suspected --> Confirmed: present in 2 consecutive conclusive runs
  Suspected --> Resolved: absent in the next conclusive run
  Confirmed --> Resolved: absent in a conclusive run
  Resolved --> Suspected: reappears
  Suspected --> Flaky: ≥3 flips in last 10 runs
  Confirmed --> Flaky: ≥3 flips in last 10 runs
  Resolved --> Flaky: ≥3 flips in last 10 runs
  Flaky --> Confirmed: flips fall below threshold, present ≥2 runs
  Flaky --> Suspected: flips fall below threshold, present
  Flaky --> Resolved: flips fall below threshold, absent
  note right of Suspected
    INCONCLUSIVE and SEED_INCOMPLETE
    runs neither advance nor reset
    anything (FR-DRF-03).
  end note
```

**Ledger.** Every run is appended as an entry containing the observation (stream, run ID, RFC 3161
manifest time, manifest SHA-256, signatures) and the transitions it caused. Entries are
hash-chained (`hash = SHA-256(canonical entry without hash)`, `prevHash` = previous entry). Loading
a ledger checks each entry's hash as written and **replays** every observation through a fresh
tracker. Any edited, removed, reordered or backfilled entry (an observation older than the stream's
latest) is rejected. Planned: confirmation re-collection on first suspicion (FR-DRF-02), and
attributing drift to our own configuration changes using the fingerprint diff (FR-DRF-06).

---

## 8. Planned service architecture

All of this section is **planned** and follows accepted ADRs.

- **`emserver`** (ADR-0003): one Go binary with roles selected by flag — `api`, `scheduler`,
  `worker`. Serves the embedded web SPA (ADR-0005) and an OpenAPI 3.1 API (FR-API-01).
- **Job queue** (ADR-0002): Postgres table with leases (`SELECT … FOR UPDATE SKIP LOCKED`),
  per-tenant mutual exclusion (advisory lock on `lock_key`), deterministic backoff seeded by job ID,
  idempotent checkpointed steps (seed → settle → collect → reconcile → sign). An in-memory queue
  with the same interface keeps CLI and customer-run workers database-free.
- **Persistence**: Postgres for runs, plans, drift ledger, subscriptions, audit log; S3-compatible
  object storage for captures and packs (MinIO locally).
- **Connectors**: `internal/provider/{m365,slack,google}` implementing `Seeder` and `Collector`
  with raw HTTP clients we control (ADR-0001), so request/response bytes are captured exactly.
- **Change watcher**: polls Graph changelog and metadata, Google Discovery documents and release
  feeds, Slack changelog; diffs schema and description text; links change entries to drift events
  by rule (an LLM may summarise but never links or decides; FR-WAT-04).
- **Alerts and feed**: HMAC-signed webhooks for drift transitions and gaps (email planned); an
  Atom feed of confirmed, flaky and resolved drift events and of provider drift candidates. Each
  event says when our own configuration changed between the runs (`docs/architecture/CHANGE_WATCHER.md`).
- **Signing**: `evidence.Signer` has two implementations: the file key and the AWS KMS signer
  (`internal/kmssign`, ADR-0020: key spec `ECC_NIST_EDWARDS25519`, `ED25519_SHA_512`, `RAW`;
  tested against a contract fake only). AWS KMS `Sign` accepts at most 4096 bytes and pure
  Ed25519 requires `RAW` (https://docs.aws.amazon.com/kms/latest/APIReference/API_Sign.html,
  accessed 2026-12-16), so payloads over the limit are signed through a digest statement
  (ADR-0008). `emctl --kms-key` signs with it once `emctl keys add-kms` has added the key to the
  key history.

### 8.1 Deployment view (planned — ADR-0006)

```mermaid
flowchart TB
  subgraph region["Single UK cloud region (ADR-0006)"]
    LB["HTTPS load balancer / TLS"]
    subgraph app["Container or VM"]
      SRVa["emserver --role=api"]
      SRVs["emserver --role=scheduler"]
      SRVw["emserver --role=worker (1..n)"]
    end
    PG[("Managed PostgreSQL")]
    OBJ[("Object storage<br/>(captures, packs; versioned, write-once policy)")]
    KMS["KMS: Ed25519 signing key<br/>(sign-only IAM for workers)"]
    SEC["Secrets manager:<br/>provider tenant credentials"]
  end
  Users["Customers (browser / API)"] --> LB --> SRVa
  SRVa --> PG
  SRVs --> PG
  SRVw --> PG
  SRVw --> OBJ
  SRVw --> KMS
  SRVw --> SEC
  SRVw -->|official APIs| Tenants["Provider test tenants"]
  SRVw -->|RFC 3161| TSAx["External TSA"]
  Packs["Public key history page + emverify releases"] -.-> Users
```

---

## 9. Quality attributes

| Attribute | How it is addressed now | Planned |
|---|---|---|
| Offline verifiability for decades | Standard algorithms only; pack self-contained; verifier needs no network; key history, multi-rule-set verifier and archive timestamp renewals (ADR-0022, V21/P12) built | Migration away from SHA-256 for renewals (ADR-0022 decision 6) |
| Tamper evidence | Every pack file covered by a signature, hash or Merkle root; unexpected files rejected | Fix verifier gaps listed in `EVIDENCE_PACK_SPEC.md` §9 |
| No false alarms | Expectation modes (`captured`, `tolerance`, `normalized`, `presence`, `ignore`); control mutations in defect suite; clean-run e2e test | Drift confirmation, flakiness tracking |
| Security | See `THREAT_MODEL.md`; tamper-evident audit log of every request (ADR-0021) | KMS, SSO, RBAC; RFC 3161 time stamps and retention for the audit log |
| Portability | `CGO_ENABLED=0`, `-trimpath`, Go 1.24 | Signed releases, SBOM, reproducible-build check |

---

## 10. Known inconsistencies between documents and code (updated 2026-12-15)

Recorded here so nobody relies on the wrong source. Code is the source of truth for what exists.
Resolved in this session: the RULES.md table is generated from code and checked by a test
(`emctl rules --write`), `VERIFYING_EVIDENCE.md` exists, the FDL doc matches the loader, demo
recipes use the fixture's `evidenceType`, and STATUS.md is current.

1. _(Resolved 2026-12-18, ADR-0026.)_ PRD FR-EVD-02 says the plan is produced before seeding.
   Under `rs-1.8.0` a pre-registration is signed before seeding and checked by V23; the
   seed-then-plan flow remains only for `emctl probe` and the defect library (`rs-1.7.0` packs, with the run record).
2. ADR-0004 / FR-EVD-11 mention a shipped key history; packs ship only `keys/<keyid>.pub.pem`.
3. _(Resolved.)_ Each collection request now records `startedAt`, `durationMillis` and
   allow-listed response headers (`provider.SafeResponseHeaders`: content metadata, request IDs,
   API version, `Deprecation`/`Sunset`, rate-limit headers). Request headers are never stored.
4. PRD manifest fields not yet present: build digests, auth scopes, region. (The configuration
   fingerprint with component hashes now exists, V16. Per-item inclusion proofs, FR-EVD-13, need
   no new manifest field: they use the item roots the manifest already signs, EVIDENCE_PACK_SPEC
   §14.)
5. KMS signing: decided and built (ADR-0008 digest statements, ADR-0020 KMS signer); not yet
   run against a real AWS key.
