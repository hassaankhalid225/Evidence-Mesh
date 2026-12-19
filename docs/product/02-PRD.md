# 02 — Product Requirements Document (PRD) — EvidenceMesh v1

_Date: 2026-12-15 · Owner: product lead · Status: draft for GATE 1 (delegated, see `docs/decisions/GATE-LOG.md`)_
_Companion: `docs/product/01-concept-exploration.md` (why this shape). Brief: `EVIDENCEMESH_MASTER_PROMPT.md`._

**Conventions.** `(01, S14)` = `docs/research/01-…md`, source `[S14]`; `(06, signal S6)` = row S6 of
file 06's failure-signal table. **ASSUMPTION** = hypothesis to validate. **MUST/SHOULD/MAY** in
requirements follow RFC 2119 meaning. Requirement IDs are stable; never renumber, only deprecate.
Not legal advice.

---

> ### Wording rules (applies to UI, reports, packs, feed, marketing, sales calls, contracts)
> | Use | Never use | Why |
> |---|---|---|
> | "Validation Evidence Pack", "test results", "objective evidence for your verification", "drift detected", "known-answer test", "acceptance criterion met / not met" | "validated", "validation certificate", "certified", "FSR-compliant", "ISO 17025 compliant", "accredited" (about us or the customer's method) | FSR-G-218 §8.2.1: "A statement from a third party that the method is valid is not an acceptable alternative." (01, S6) |
> | "supports your FRE 901(b)(9) / 902(13) showing", "input to your Rule 702 error-rate discussion" | "admissible", "court-approved", "court-ready", "guaranteed", "defensible" as a promise | Brief §2 rule 6; we do not certify admissibility (01 "Implications" 12) |
> | "test result: FAIL — criterion AC-3 not met for `teams.chat.edit`" | "the method is invalid / broken / unsafe" | A test result is ours; the judgement on fitness for purpose is the customer's (Code 24.3.8 j, 24.13) |
> | "our synthetic tenants", "tested configuration" | "your data", "your tenant" (v1) | We never touch customer data or tenants in v1 |
> | Quote standards verbatim with document ID **and version** (e.g. "SWGDE 18-Q-001 v2.1 §5.1.2.4") | Paraphrase presented as a quote; ISO 27041 "requires" | SWGDE asks that quotes include the version number (01); 27041 is guidance and its body text is unverified (01, S10) |
> | "independent", "deterministic", "offline-verifiable" — only where true and documented in the methodology | "AI-verified", "ML-detected" | Brief §2 rule 5: ML/LLM never decides correctness |
>
> **Enforcement:** pack and feed generators run a forbidden-terms lint (FR-EVD-12). Exception: verbatim quotations of standards and explicit negations ("this pack is not a statement of validity").

---

## 1. Vision

Every cloud collection relied on in an investigation or a court case can point to **independent,
dated, offline-verifiable evidence** that its collection path returned known data completely and
with its meaning intact **at the time it was used**.

## 2. Positioning statement

**For** forensic quality managers and eDiscovery operations leaders **who** must show that
collections from Microsoft 365, Slack and Google Workspace are still complete and correct after
providers change their APIs, limits and export behaviour, **EvidenceMesh is** an independent
known-answer test service **that** runs daily against synthetic golden tenants and produces signed,
disclosable Validation Evidence Packs and a provider-drift feed. **Unlike** vendor self-checks,
one-off NIST CFTT reports or manual seed tests, EvidenceMesh tests continuously, detects
provider-side change the day it is confirmed, and produces evidence an opposing expert can verify
offline without trusting us.

## 3. Unique value proposition

**"Know when a provider change breaks cloud evidence collection — and hold signed proof of what was
tested, when, against which known data and which pre-set criteria."**

Five properties no current offer combines (04, Summary): continuous · known-answer ground truth ·
cross-provider · independent of the collector · signed and offline-verifiable.

## 4. Goals and non-goals

### 4.1 v1 goals
1. Detect provider-side drift in completeness and meaning for ~40 evidence types across M365, Slack and Google Workspace (brief §17).
2. Produce Validation Evidence Packs a quality manager can file without reformatting (`PILOT_OFFER.md` success criterion 3).
3. Make every result reproducible and verifiable offline for 30 years (Code 24.10.1; ADR-0004).
4. Reach ≥3 paying pilots and a GO decision (`GO_NO_GO.md`).

### 4.2 Non-goals (v1)
From brief §15, plus positioning constraints:
- **No validation verdicts, statements of validity, certificates or admissibility claims.** The customer validates; we supply evidence.
- Testing third-party commercial collection tools (needs their licences) — v2 "Bring your own export" is the lawful route.
- Endpoint or mobile acquisition.
- Evidence review, analysis, AI summarisation of evidence.
- Legal hold, case management.
- Undocumented or reverse-engineered APIs; traffic capture of client apps (03 "Implications" 4).
- Real case data or customer tenants; we never ask for customer credentials.
- On-prem appliance (customer-run worker is post-v1).
- More than 3 providers.
- ML/LLM deciding pass/fail (LLMs MAY suggest fixtures or summarise changelogs only).
- Auto-repairing collections or back-filling gaps: reconciliation reports only; re-collection is a separate run (05 design-around 3).
- Legal advice.

---

## 5. Personas and jobs-to-be-done

| ID | Persona | Context (sourced) | Jobs-to-be-done | Success looks like | Buys? |
|---|---|---|---|---|---|
| **P1** | **Forensic Quality Manager** (or SAI delegate), UK ISO 17025 / FSR-accredited DFIR lab | SAI accountable for approving methods (Code 24.1.6); DIG 100 "validation of methods" 83% → 58% (06, signal S16); UKAS surveillance visits (06 F5) | **J1.1** When a provider changes behaviour, I want to know and get a pre-filled impact assessment, so I can meet 24.9.18 / 97.4.11 without discovering it at audit. **J1.2** When I adopt third-party data, I want it in my library's structure (24.12.2, 24.14), so I can verify it against my end-user requirements (24.3.1–24.3.2) instead of re-testing. **J1.3** When the assessor visits, I want evidence of ongoing monitoring (24.15.1 f). | Pack filed without reformatting; hours per provider release cut; no surprise findings at UKAS visit | **Economic buyer** (quality budget) |
| **P2** | **Principal Examiner** (performs collections, writes statements, may testify) | Opposing experts probe configuration, date, limitations, completeness, error rate (01 §6) | **J2.1** When I collect from M365/Slack/Google for a case, I want evidence the path behaved correctly at that time (SWGDE §5.1.2.4 "At time of use"), so I can answer "was it working that day?". **J2.2** When cross-examined, I want a dated limitations list and an error-rate history, so I can disclose limits rather than be surprised (FSR-G-218 §5.1.4). | Can cite run IDs and limitations in a statement within minutes | **User / champion** |
| **P3** | **eDiscovery Operations Director** (service firm) | Driver is defensibility, not the regulator (06 summary); *Red Wolf* default judgment, *In re Uber* Vault meaning change (06, signals S1, S2); Purview silent failed-location omission (06, signal S5) | **J3.1** When a provider changes, I want an alert before a production goes out, so I avoid re-collection and sanctions risk. **J3.2** When a law-firm client or opposing party challenges process, I want a methodology document and signed test records to show (Sedona "defense of process", 01 §7). | Fewer re-collections; faster response to process challenges | **Economic buyer** (ops budget) |
| **P4** | **Tool-vendor Product Manager**, cloud acquisition | Vendors track limits by hand (Metaspike "Known Provider Limitations"; 06 F2); Mimecast paused a feature pending a Microsoft API (06, signal S11) | **J4.1** When Graph/Vault/Slack behaviour changes, I want signed, reproducible evidence the morning it is confirmed, so my team fixes connectors before customers file tickets. **J4.2** I want a regression corpus I do not have to maintain. | Mean time-to-know a provider change ≪ customer ticket | **Buyer of the drift feed tier** |
| **P5** | **Opposing expert** (reader persona; also UKAS assessor, judge's expert, law-firm litigation support) | Will look for configuration, date, limitations, criteria-set-in-advance, independence, error rate (01 §6) | **J5.1** When handed a pack, I want to verify signatures, hashes, timestamps and the plan-before-run order **without contacting EvidenceMesh**. **J5.2** I want to read exactly what was and was not tested, and the raw data (24.12.1). | Can verify offline in < 30 min with public tools; finds limitations stated, not hidden | **Never buys; must be satisfied** |

Secondary: Head of DFIR / IR practice (06 P3) — weaker pain, values the alert feed more than packs.
UK police units are not a v1 target (central PDS/FCN validation; 04 risk 3).

---

## 6. Core objects (glossary for requirements)

| Object | Definition |
|---|---|
| **Fixture set** | Versioned, immutable YAML description of synthetic evidence (`FIXTURE_LANGUAGE.md`) |
| **Ground-truth manifest** | Seeder output: expected final state of every item, captured provider IDs/times, content hashes, `groundTruthHash` (Merkle root) |
| **Recipe** | Declarative collection parameters: provider, evidence type, official endpoint/export path, scope, date range, query, page size, ID type |
| **Test plan** | Pre-registered, signed, timestamped document fixing fixture set, recipes, assertions, acceptance criteria, rule-set and limitations-registry versions **before** a run |
| **Run** | One execution seed-verify → settle → collect → reconcile → sign against one plan version |
| **Finding** | Output of exactly one rule (`RULES.md`), with class, severity, error-taxonomy tag and links to item/request/capture |
| **Finding signature** | `(rule ID, fixture set, item key or field path)` |
| **Drift event** | A signature's lifecycle: suspected → confirmed → resolved, or flaky |
| **Change entry** | An item from the change watcher (changelog entry or spec diff) |
| **Configuration fingerprint** | Canonical description of everything that could change a result (FR-EVD-04) |
| **Validation Evidence Pack** | Signed bundle for a provider × evidence-type set × period for a customer's validation library |
| **Collection-Time Test Record** (v1.x) | Signed record bracketing a customer's registered collection window with runs before/after |

---

## 7. Core user journeys (brief §11)

### UJ-1 Overview — "Is anything broken right now?" (P1, P2, P3)
1. User signs in via SSO and lands on **Overview**.
2. Sees a provider × evidence-type matrix (rows: M365 mail, Teams, OneDrive, Slack…, Google…; columns: completeness, meaning, structure) with status **Pass / Warn / Fail / Inconclusive / Not tested**, colour **and** icon/text (never colour alone).
3. Each cell shows last run time, last confirmed-pass time and count of open drift events; a **gap** marker appears where scheduled runs did not happen.
4. User filters by provider, evidence type, severity, or "affects my subscriptions only".
5. User clicks a red cell → UJ-2 for its open drift event, or an amber cell → list of suspected/flaky signatures.
6. Header shows ledger continuity ("daily runs since 2027-02-01, 3 gaps") and links to the public changelog.

### UJ-2 Drift detail — "What changed, since when, and what do I do?" (P1, P2, P4)
1. User opens a drift event from Overview, an alert, or the feed.
2. Header: title, state (suspected / confirmed / resolved / flaky), severity, class, SWGDE/FSR error category, **open since** and age, affected provider/evidence types/recipes.
3. **What changed:** plain-language explanation from the rule's template plus affected fixture items (key, marker, kind).
4. **Before / after:** side-by-side canonical and raw JSON diff of last passing run vs first failing run, with request metadata (endpoint, API version, relevant headers, page token positions).
5. **Linked provider changes:** watcher entries with link type (documented / undocumented / candidate) and who linked them.
6. **Configuration fingerprint diff** between baseline and failing run — shows whether anything on *our* side changed.
7. **Recommended action** (non-prescriptive): e.g. "Review recipes using Graph delta with `$filter` on folders > 5,000 items; consider re-verification under 24.9.18". Wording never says the customer's method is invalid.
8. User exports a **Change Event** (JSON + HTML) pre-filled into the impact-assessment template, or adds the event to the next pack.
9. User may subscribe to updates on this event (state changes, resolution).

### UJ-3 Run explorer — "Show me every run and let me download the proof." (P1, P2, P5)
1. User opens **Runs**; table of runs (ID, start/end, provider, evidence types, plan version, rule-set version, verdict, duration, findings count), keyboard-navigable, sortable, filterable.
2. Selects a run → tabs: Summary, Plan (with its own timestamp), Fingerprint, Findings, Telemetry (requests, 429/5xx, retries), Raw captures (content-addressed list), Signatures.
3. Each finding links to fixture item, request, raw capture hash and rule spec.
4. User downloads the **signed run bundle** (manifest DSSE envelope, RFC 3161 tokens, Merkle leaves, raw captures, verification instructions).
5. User copies a one-line `emverify` command shown on the page.

### UJ-4 Validation Evidence Pack — "Give me what goes in my validation file." (P1)
1. User opens **Packs → New pack**.
2. Picks provider(s), evidence types and period (e.g. 2027-03-01 → 2027-03-31) and the customer requirement profile captured at kickoff (end-user requirements + acceptance criteria).
3. System previews included runs, plan versions, drift events, gaps, limitations and the clause map; user cannot remove failing or inconclusive runs from the period (only narrow the period or evidence types, which is itself recorded).
4. User selects format (HTML + PDF + JSON) and optional customer templates (24.13 statement, impact assessment, reviewer attestation) — these are generated as **separate, unsigned, customer-completed** documents.
5. User clicks Generate; pack is assembled, signed and timestamped; target < 5 minutes for one provider-month (ASSUMPTION).
6. User downloads; an audit-log entry records who generated which pack.
7. Optionally user grants an **External Auditor** time-boxed read access to that pack only (P5).

### UJ-5 Alerts and feed — "Tell me where I work." (P2, P3, P4)
1. User opens **Alerts**; creates a subscription: providers, evidence types, minimum severity, states (confirmed only by default; suspected opt-in).
2. Chooses channels: email, Slack webhook, Teams webhook, generic signed webhook, authenticated RSS/JSON feed URL.
3. Sends a test alert; sees delivery status.
4. On confirmation of a matching drift, receives an alert with title, severity, affected types, open-since, and a deep link to UJ-2.
5. Weekly Drift Report arrives by email (PDF + JSON) on a fixed weekday.
6. Public visitors use the **public changelog** and public RSS/JSON without an account.

### UJ-6 Admin — "Control who can do what, and prove it." (Org Owner, Admin)
1. Admin configures OIDC (and SAML where licensed), enforces MFA for non-SSO accounts.
2. Invites users and assigns roles (§9.11 RBAC matrix).
3. Creates scoped API keys (read-only / pack-generation / webhook management) with expiry; secrets shown once.
4. Views the **audit log** (every user and API action), filters, exports signed CSV/JSON.
5. Sees plan, usage (packs generated, seats, later at-time-of-collection records) and data-region information.

### UJ-7 Offline verification by a reader (P5)
1. Reader receives a pack ZIP from the customer (disclosure).
2. Reads `VERIFY.md` inside the pack: algorithms, key IDs, TSA certificate chain, step-by-step OpenSSL + script procedure.
3. Runs `emverify pack.zip` (open-source, no network) or the manual procedure.
4. Verifier reports: envelope signatures ✓, canonical form ✓, Merkle root ✓, per-file hashes ✓, plan timestamp precedes run start ✓, run timestamp ✓, key ID matches published key history ✓.
5. Reader reads scope & applicability, limitations, anomalies, flaky signatures and gaps — all present by construction.

### UJ-8 (v1.x) At-time-of-collection check (P2)
1. Examiner registers a collection: provider, evidence types, recipe class, collection window, case reference (free text, customer-side only, hashed before upload) — no case data.
2. System returns a **Collection-Time Test Record**: last passing run before the window, first run after it, any drift events overlapping it; optionally schedules an on-demand run within N hours.
3. Record is signed, timestamped and downloadable for the case file.

---

## 8. Feature list (MoSCoW for v1)

State audited on 2026-12-16 against commit `979dfd4` (details and gap list: `docs/product/GAP_AUDIT.md`).
`Built` = in the repo with tests, offline (simulated provider or contract fakes); no live provider
run has happened yet. `Partly built` names what is missing. `Blocked` names the founder action
needed. Milestones per brief §8.

| ID | Feature | MoSCoW v1 | Milestone | State |
|---|---|---|---|---|
| **Fixtures** |||||
| F-FIX-01 | Fixture Definition Language v1, JSON Schema, deterministic expansion, `expectedHash` | Must | M1 | Partly built (`internal/fixture`; no JSON Schema for FDL yet) |
| F-FIX-02 | Generators: page edges, bulk, unicode, DST/time-zone, sizes | Must | M1 | Built (`internal/fixture/generate.go`; size thresholds declared for M365 attachments only) |
| F-FIX-03 | Field expectation modes (`exact`, `normalized`, `captured`, `tolerance`, `presence`, `ignore`) | Must | M1 | Built (`model.ExpectMode`) |
| F-FIX-04 | Silent-cap probe sets (5,000 delta `$filter`; 275/1,000 `$search`; 8-month Teams delta; 21/30-day deletes; Drive revision limits; 10 MB export; Slack 15 objects) (02 "Implications" 1) | Must | M2–M5 | Not built (no cap probe fixtures) |
| F-FIX-05 | Provider kind catalogues, ~40 evidence types (02 "Evidence-type catalogue") | Must | M1–M5 | Partly built (3 real evidence types, 10 kinds: M365 mail, Slack messages, Gmail; Teams, OneDrive, Drive, Vault missing) |
| F-FIX-06 | Customer scenario requests (custom fixtures, up to 5 per pilot) | Should | M4 | Not built |
| F-FIX-07 | LLM-suggested fixture ideas (human-authored final, suggest-only) | Could | post-M8 | Not built |
| **Seeding** |||||
| F-SEED-01 | M365 seeder: mail → Teams (delegated tokens) → OneDrive | Must | M1, M5a | Partly built (mail seeder vs contract fake, `provider/m365`; Teams, OneDrive missing; live run needs M365 tenant) |
| F-SEED-02 | Slack seeder (internal app per workspace) | Must | M5b | Blocked: founder's Slack test workspace (seeder built vs contract fake, `provider/slack`) |
| F-SEED-03 | Google Workspace seeder (Gmail, Drive, Vault holds) | Must | M5c | Partly built (Gmail seeder vs contract fake; Drive, Vault holds missing) |
| F-SEED-04 | Ground-truth manifest with captured fields and seeding log | Must | M1 | Built (`provider.GroundTruth` + seed log; sim and 3 connector fakes) |
| F-SEED-05 | Seed verification + tenant stability check (ISO 17043-style) | Must | M2 | Partly built (sim read-back, `SEED_INCOMPLETE`; settle window, stability re-read, connector read-back missing) |
| F-SEED-06 | Retention/hold settings capture per tenant | Must | M1 | Not built (`tenantSettings` slot only) |
| F-SEED-07 | Tenant reset / fixture rotation without losing history | Should | M4 | Built for the simulator (seed namespaces per run or UTC period, `--keep-namespaces`, `emctl tenant list` and `emctl tenant reset`; evidence and ledger untouched); live connectors not built, requirements in `docs/user-guide/RUN_STEPS.md` §3.1 |
| **Recipes and collectors** |||||
| F-REC-01 | Reference collectors per provider/evidence type, official endpoints only | Must | M2, M5 | Partly built (sim + M365 mail, Slack, Gmail vs contract fakes; other types missing; live runs need tenants) |
| F-REC-02 | Declarative collection recipes (casework-like parameters) | Must | M2 | Partly built (`provider.Recipe`, hashed in plan; no recipe file or schema, date range, query, ID type, settle time) |
| F-REC-03 | Content-addressed raw capture store with request metadata | Must | M2 | Built (`internal/capture`, `provider.RequestRecord`) |
| F-REC-04 | Dual official-path recipes (e.g. Graph vs Purview export; Slack Web API vs workspace export; Drive API vs Vault) | Should | M5 | Not built |
| F-REC-05 | Rate-limit-aware collection with telemetry | Must | M2 | Built (Retry-After + deterministic backoff in 3 connectors; telemetry; XPORT-001) |
| F-REC-06 | Native export ingestion (Purview export, Vault export, Slack export) | Should | M5 | Not built |
| **Reconciliation engine** |||||
| F-ENG-01 | Deterministic matching (provider ID, then marker) | Must | M2 | Built (`internal/reconcile`) |
| F-ENG-02 | Rule set `rs-1` (20 rules) with specs and tests | Must | M2 | Built (`rs-1.1.0`; `RULES.md` generated) |
| F-ENG-03 | Run verdicts PASS / WARN / FAIL / INCONCLUSIVE | Must | M2 | Built (plus `SEED_INCOMPLETE`) |
| F-ENG-04 | Known-limitations registry (`expected` class), sourced and versioned | Must | M2 | Built (`internal/limits`, `lr-1.0.0`, 1 entry) |
| F-ENG-05 | Error-taxonomy tag per assertion/finding (Incompleteness, Existence, Alteration, Association, Corruption, Misinterpretation) | Must | M2 | Built (category on every finding from rule set `rs-1.3.0`, from its rule in the catalogue; checked by V18; shown in reports and the API) |
| F-ENG-06 | Seeded defect suite (fault injection: transport + item mutators) | Must | M2 | Built (`internal/faults`, `emctl defects`) |
| F-ENG-07 | Result hash and rule-set versioning | Must | M2 | Built (`resultHash`; registry of released rule sets; the verifier recomputes each pack under the rule set it names) |
| F-ENG-08 | Performance characteristics per evidence type (completeness rate, repeatability over N runs) | Should | M4 | Built (period report section I) |
| **Drift and scheduling** |||||
| F-DRF-01 | Drift states: suspected → confirmed → resolved; flaky | Must | M4 | Built (`internal/drift`) |
| F-DRF-02 | Immediate confirmation re-collection | Must | M4 | Built (scheduler `confirmDelay`) |
| F-DRF-03 | Drift events with open-since, age, severity, class, signatures | Must | M4 | Built (drift issues API and web page) |
| F-DRF-04 | Stability check before confirmation | Must | M4 | Not built (in progress 2026-12-16) |
| F-DRF-05 | Scheduler: daily campaigns, per-tenant mutual exclusion, crash resume (ADR-0002) | Must | M4 | Partly built (`internal/scheduler`, queues; no checkpointed step resume; 30-day soak needs live tenant) |
| F-DRF-06 | Canary fixtures (small, more frequent runs) | Should | M4 | Built: `canaryFor` streams, `fixtures/canary/`, early runs of guarded streams (SCHEDULER.md §4.1) |
| F-DRF-07 | Change Event export pre-filled into impact-assessment template | Must | M4 | Built (`internal/changeevent`, `emctl changeevent`) |
| F-DRF-08 | Internal-change attribution via fingerprint diff | Must | M4 | Built (drift events record `ConfigChanged`; changelog excludes them) |
| **Change watcher** |||||
| F-WAT-01 | Graph changelog RSS ingestion | Must | M6 | Built (`internal/watch`, `emctl watch poll`) |
| F-WAT-02 | Spec diffs: Graph `$metadata` / `msgraph-metadata`; Google Discovery documents (incl. `revision` and description text) | Must | M6 | Built (CSDL, Discovery and OpenAPI diffs: `graph-metadata`, `msgraph-metadata-csdl`, `msgraph-metadata-openapi`, Gmail/Drive/Vault and Admin SDK Reports/Directory Discovery; failing sources raise one ops alert per episode) |
| F-WAT-03 | Google Atom release-note feeds + Workspace Updates; Slack changelog RSS/Atom | Must | M6 | Built (`fixtures/watch/sources.yaml`) |
| F-WAT-04 | Link change entries to drift events (documented / undocumented / candidate) | Must | M6 | Built (`emctl watch suggest`, `link`) |
| F-WAT-05 | Drift-candidate flags for enum additions, new paging, ID-format changes (02, M28) | Should | M6 | Built (`watch.Candidates`) |
| F-WAT-06 | LLM changelog summaries (labelled, never decisive) | Could | M6+ | Not built |
| **Evidence and packs** |||||
| F-EVD-01 | Signed run manifest (JCS, DSSE, Ed25519) with brief §12 fields | Must | M3 | Partly built (manifest lacks settle window, registry version, retention, transitions, personnel) |
| F-EVD-02 | RFC 3161 timestamps for plan and manifest | Must | M3 | Built (`evidence/tsa.go`; dev TSA in demo) |
| F-EVD-03 | Pre-registered signed test plan | Must | M3 | Partly built (signed before collection, not before seeding; no per-assertion criteria) |
| F-EVD-04 | Configuration fingerprint | Must | M3 | Partly built (`fingerprint.go`; no build digests, scopes, SKU, region) |
| F-EVD-05 | Validation Evidence Pack generator (HTML/PDF + JSON) with clause tags | Must | M3 | Built (period pack + report sections A–P, HTML/PDF/JSON) |
| F-EVD-06 | Limitations, anomalies, flaky signatures and gaps sections | Must | M3 | Built (period report sections K, L) |
| F-EVD-07 | `emverify` offline verifier + manual verification procedure | Must | M3 | Built (`cmd/emverify`, `VERIFYING_EVIDENCE.md`) |
| F-EVD-08 | Transparency-log anchoring (Rekor or self-hosted) | Could | post-M8 | Not built |
| F-EVD-09 | Customer templates: end-user requirements, 24.13 statement, impact assessment, reviewer attestation | Must | M3 | Built (`emctl templates`; not yet opened in Word) |
| F-EVD-10 | Key management: KMS-backed signer, public key history page, rotation | Must | M3 (file key), M8 (KMS) | Partly built (file key, signed history, rotation, key history page in the web app and `emctl public`; KMS signer needs AWS account) |
| F-EVD-11 | Per-item Merkle inclusion proofs | Should | M3 | Built (`emctl proof`, `emverify --proof`) |
| F-EVD-12 | Forbidden-terms lint on all generated text | Must | M3 | Built (`internal/wording`) |
| F-EVD-13 | Long-term evidence archive (30-year retention, re-timestamping plan) | Should | M8 | Built (ADR-0022: `emctl archive renew`/`status`, archive timestamp chain checked by V21/P12; not built: SHA-256 migration, revocation checks) |
| **API and CLI** |||||
| F-API-01 | REST API, OpenAPI 3.1, TS types generated (ADR-0005) | Must | M7 | Built (`internal/api`, read-only) |
| F-API-02 | Scoped, expiring API keys | Must | M7 | Built (`emctl tokens --scope --expires`) |
| F-CLI-01 | `emctl` (fixtures, seed, collect, reconcile, run, report, pack, demo) | Must | M1–M3 | Built for the simulator (`seed`, `collect`, `reconcile`, `run` share a run directory, `docs/user-guide/RUN_STEPS.md`; `fixtures expand`); period packs are `emctl bundle`, there is no command named `pack` |
| **Web app** |||||
| F-WEB-01 | Overview (UJ-1) | Must | M7 | Built (Overview matrix) |
| F-WEB-02 | Drift detail with JSON diff viewer (UJ-2) | Must | M7 | Built (raw provider JSON and request metadata added 2026-12-18; "from an alert link" waits for alerts that link to the app) |
| F-WEB-03 | Run explorer (UJ-3) | Must | M7 | Built (Runs, Run, pack ZIP download) |
| F-WEB-04 | Pack builder (UJ-4) | Must | M7 | Partly built (preview only; generation waits on audit log and KMS) |
| F-WEB-05 | Alerts and feed settings (UJ-5) | Must | M7 | Partly built: alert routes editable in the app with test-send and the delivery history (ADR-0023); feed subscription settings missing |
| F-WEB-06 | Admin (UJ-6) | Must | M7 | Partly built: Administration area with auditor grants, alert routes, signing keys link, audit log export and a read-only roles view (ADR-0023); SSO, user, role and API key management still CLI or files |
| F-WEB-07 | Light/dark themes, keyboard navigation, WCAG 2.2 AA | Must | M7 | Partly built (themes, axe in tests, windowed tables; UJ-5 keyboard journey waits for the alert subscription UI) |
| F-WEB-08 | Public limitations registry and methodology pages | Should | M6 | Partly built (Markdown docs only; no public pages) |
| **Alerts and feed** |||||
| F-ALR-01 | Email alerts | Must | M4 | Built (`alert.Email`; no live delivery yet) |
| F-ALR-02 | Slack and Teams incoming-webhook alerts | Should | M7 | Built (`emctl alerts --chat`, Slack or Teams) |
| F-ALR-03 | Generic HMAC-signed webhooks | Must | M7 | Built (HMAC, retries, delivery history) |
| F-ALR-04 | Weekly Drift Report (PDF + JSON) | Must | M4 | Built (`emctl weekly`) |
| F-FEED-01 | Public changelog + daily provider × evidence-type matrix | Must | M6 | Built (`emctl changelog`; publishing waits on legal question 12) |
| F-FEED-02 | RSS and JSON feeds (public and authenticated) | Must | M6 | Partly built (Atom, JSON Feed, RSS served; no external validator run) |
| F-FEED-03 | Detailed vendor feed (signatures, raw diffs, reproduction fixtures, suspected-state opt-in) | Should | M8 | Product preview (`GET /api/v1/vendor-feed.json`, `emserver --vendor-feed`, permission `feed:vendor`; simulator data only; `docs/architecture/FEEDS.md` §4) |
| **Admin, security, accounts** |||||
| F-ADM-01 | OIDC SSO | Must | M7 | Built (`internal/oidc`) |
| F-ADM-02 | SAML SSO | Should | M8 | Not built |
| F-ADM-03 | MFA for non-SSO accounts | Must | M7 | Not built (no local accounts; MFA left to the IdP) |
| F-ADM-04 | RBAC (§9.11) | Must | M7 | Built (`internal/authz`, roles file) |
| F-ADM-05 | Tamper-evident audit log of every user/API action | Must | M7 | Built (ADR-0021; provisional pending the founder's patent-attorney review before public launch): `internal/auditlog`, `GET /api/v1/audit` and `/export`, `emverify audit`, `emctl audit`, web Audit log page. Signed export is JSON; the page's CSV is unsigned |
| F-ADM-06 | Multi-organisation isolation | Must | M7 | Built (ADR-0018): one run store, ledger, audit log and token set per organisation on one server; every route org-scoped |
| F-ADM-07 | Billing-ready accounts: plans, seats, usage meters | Should | M7 | Not built |
| F-ADM-08 | External Auditor role: time-boxed, pack-scoped read access | Should | M7 | Partly built: run-scoped, expiring grants (ADR-0013 §4) with an audit entry for every view, and `--audit-log` grants that open the audit log (ADR-0021); granting from the app built (ADR-0023); period-pack grants missing |
| **Post-v1 (Won't in v1)** |||||
| F-ATC-01 | At-time-of-collection check / Collection-Time Test Record (UJ-8) | Won't (v1.x) | v1.x | Not built (out of v1 scope) |
| F-FPM-01 | Configuration-fingerprint matching against customer-declared setup | Won't (v1.x) | v1.x | Not built (out of v1 scope) |
| F-CRW-01 | Customer-run worker | Won't (v2) | v2 | Not built (out of v1 scope) |
| F-BYO-01 | Bring-your-own export comparison | Won't (v2) | v2 | Not built (out of v1 scope) |
| F-VCP-01 | Vendor Conformance Programme (dated suite results, no "certified") | Won't (v2) | v2 | Not built (out of v1 scope) |
| F-PT-01 | Proficiency-testing rounds (ISO/IEC 17043-style) | Won't (v2+) | v2+ | Not built (out of v1 scope) |
| F-PRV-01 | Providers beyond three (Box, Dropbox, Zoom, WhatsApp Business, Atlassian) | Won't | v2+ | Not built (out of v1 scope) |

---

## 9. Functional requirements and acceptance criteria

### 9.1 Fixtures (F-FIX)
| ID | Requirement | Acceptance criteria |
|---|---|---|
| FR-FIX-01 | Expansion MUST be a pure function of the fixture file. | **Given** fixture set `X@1.0.0`, **when** expanded twice on different OS/architectures, **then** `expectedHash` is byte-identical (CI golden test). |
| FR-FIX-02 | The loader MUST reject YAML anchors, custom tags, floats and unknown fields. | Negative fixtures for each case fail validation with a specific error code; none reach expansion. |
| FR-FIX-03 | Any change to items, generators or expectations MUST change `metadata.version`. | **Given** a registered set whose content hash differs from the registry entry for the same version, **then** CI fails. |
| FR-FIX-04 | A fixture set used in a signed run MUST be immutable. | Attempting to edit or re-register a used version returns `409 immutable`; runs reference the set's canonical hash. |
| FR-FIX-05 | Every documented silent cap in the known-limitations registry MUST have a probe fixture that crosses it. | For each registry entry of type `cap`, a fixture exists with item counts at cap−1, cap, cap+1 (or time-window equivalents). Coverage report in CI. |
| FR-FIX-06 | Fixture content MUST be synthetic. | Validator rejects addresses/domains outside the reserved test domains and EvidenceMesh-owned tenant domains; personas come from a fabricated-persona list. |
| FR-FIX-07 | Each evidence type MUST declare which lifecycle ops and fields are supported and the default expectation mode of each field. | Kind catalogue is schema-validated; a fixture using an unsupported op for a kind fails validation. |

### 9.2 Seeding (F-SEED)
| ID | Requirement | Acceptance criteria |
|---|---|---|
| FR-SEED-01 | The seeder MUST create fixtures only through documented provider APIs and record every created ID, server timestamp and content hash. | Ground-truth manifest lists one entry per expanded item/child with all `captured` fields populated; `groundTruthHash` reproducible from shipped leaves. |
| FR-SEED-02 | The seeder MUST verify the seed after a provider-specific **settle window** via an independent read path before any collection is scored. | **Given** one seeded item is absent at verification, **when** the run continues, **then** the run is marked `SEED_INCOMPLETE`, no drift state advances, and an ops alert fires. |
| FR-SEED-03 | The tenant's retention and hold configuration (M365 retention policies/holds, Slack retention settings, Vault retention rules/holds) MUST be captured at seed time and at collection time and included in the manifest. | Manifest contains `tenantRetention` objects for both moments; **given** they differ, **then** findings are attributed `internal-config-change`, not provider drift. |
| FR-SEED-04 | Provider identities MUST use least-privilege scopes, declared per provider in a scope manifest. | Granted scopes are recorded in the fingerprint; **given** granted ⊋ declared, **then** the run records a `SCOPE_EXCESS` warning and the pack shows it. |
| FR-SEED-05 | Stability check: before a drift is confirmed, the seeded item MUST be re-read via a second path (e.g. direct GET by captured ID). | **Given** COMP-001 fires and the item is also absent on direct read, **then** the event is labelled `tenant-instability-suspected` and not confirmed as provider drift until resolved by re-seed. |
| FR-SEED-06 | Seeding Teams messages MUST use delegated identities as the API requires (02 "Implications" 4); Slack seeding MUST use an internal app per workspace (02, S4). | Provider adapters refuse to start with the wrong identity type; documented in the methodology. |

### 9.3 Collection recipes and collectors (F-REC)
| ID | Requirement | Acceptance criteria |
|---|---|---|
| FR-REC-01 | A recipe MUST declare provider, evidence type, official endpoint or export path, scope, date range, query, page size, ID type (e.g. immutable IDs) and expected settle time. | Recipe validates against schema; its canonical hash appears in the plan and manifest. |
| FR-REC-02 | Collectors MUST call only endpoints on a per-provider allow-list derived from official documentation. | Static test fails the build if a collector references a URL not on the allow-list; runtime guard rejects it. |
| FR-REC-03 | Every request MUST be recorded: endpoint, method, API version, relevant headers (request ID, throttling headers), status, timing, page index, page-token hash, response SHA-256. | Telemetry table has one row per HTTP exchange; each raw capture is retrievable by hash. |
| FR-REC-04 | Throttling (429/503, `Retry-After`) MUST be honoured with deterministic, seeded backoff; degraded transport MUST be recorded (XPORT-001). | **Given** a simulated 429 burst during page 3, **then** the run completes or is INCONCLUSIVE, never FAIL, if missing items coincide with transport errors (`RULES.md`). |
| FR-REC-05 | Dual-path recipes MUST reconcile both paths against the same ground truth and report per-path results. | Pack shows path A and path B verdicts and divergent signatures separately. |

### 9.4 Reconciliation (F-ENG)
| ID | Requirement | Acceptance criteria |
|---|---|---|
| FR-ENG-01 | Rules MUST be pure functions of (expected, collected, telemetry, baseline); output and `result_hash` MUST be deterministic. | Re-running reconciliation on stored inputs reproduces identical findings and `result_hash` (golden test). |
| FR-ENG-02 | Every rule MUST have a written spec, examples, positive and negative tests. | CI check: each rule ID in `RULES.md` has ≥1 positive and ≥1 negative test; missing → fail. |
| FR-ENG-03 | Verdict logic MUST follow `RULES.md` (FAIL / INCONCLUSIVE / WARN / PASS). | Table-driven tests cover each verdict boundary, including settle-window and XPORT coincidence. |
| FR-ENG-04 | A finding matching a known-limitations registry entry MUST be classed `expected`, MUST NOT fail the run, and MUST be listed in the pack's limitations section with the source link. | **Given** a delta `$filter` folder of 5,001 items and a registry entry citing the 5,000 cap (02, M3), **then** the run is not FAIL on that signature and the pack lists the limitation. |
| FR-ENG-05 | Registry entries MUST carry provider, API path, description, source URL, access date, first-observed date and version; changes create a new registry version. | Registry schema validation; registry version in plan and manifest. |
| FR-ENG-06 | Every finding MUST carry an error-taxonomy tag and link to fixture key, request row, raw capture hash and rule ID. | API returns all five links for 100% of findings (contract test). |
| FR-ENG-07 | The seeded defect suite MUST inject at least: drop every Nth item, truncate a page, alter edited text, drop attachments, shift time zone, duplicate items, flatten edit history, resurrect deleted items. | **Detection ≥ 95%** of injected defects (brief §8 M2); **0 false alarms in 10 clean repeat runs**; results published in STATUS and the methodology. |
| FR-ENG-08 | Per evidence type, the engine SHOULD compute completeness rate and repeatability over the last N runs. | Pack includes a performance-characteristics table (ISO 17025 7.2.2.4 c) with N and period stated. |

### 9.5 Drift classification and flakiness (F-DRF)
| ID | Requirement | Acceptance criteria |
|---|---|---|
| FR-DRF-01 | A new finding signature vs the previous scored run MUST create a **suspected** drift event. | **Given** baseline without signature S, **when** run R contains S, **then** event E(S) = suspected, `firstSeen = R`. |
| FR-DRF-02 | A suspected event MUST become **confirmed** after the signature appears in `confirmations` consecutive scored runs (default 2, configurable per plan) **or** on an immediate confirmation re-collection. | **Given** E(S) suspected, **when** the confirmation re-collection reproduces S, **then** E(S) = confirmed and alerts fire within 15 minutes. **Given** it does not reproduce, **then** E(S) stays suspected and its flip counter increments. |
| FR-DRF-03 | INCONCLUSIVE and SEED_INCOMPLETE runs MUST NOT advance or reset confirmation counters. | State-machine tests. |
| FR-DRF-04 | A signature that flips ≥3 times in 10 scored runs MUST be marked **flaky**, tracked separately, shown in the UI and included in packs; it MUST never be silently dropped. | **Given** S present/absent pattern 1,0,1,0,1 within 10 runs, **then** E(S) = flaky; pack "Anomalies" lists it with its pattern. |
| FR-DRF-05 | A confirmed event MUST become **resolved** when its signature is absent from `confirmations` consecutive scored runs; `resolvedAt` and total open duration are recorded. | State-machine tests; the event remains in history and packs for the period. |
| FR-DRF-06 | Before attributing drift to a provider, the fingerprint diff between baseline and run MUST be checked; changes in components we control (collector, rule set, fixture set, normaliser, retention settings) MUST be attributed `internal-change`. | **Given** collector version bumped between runs and S appears, **then** E(S) attribution = internal-change and it is excluded from the public changelog. |
| FR-DRF-07 | The scheduler MUST run each active plan daily, prevent concurrent campaigns per tenant, resume crashed steps idempotently, and record missed runs as **gaps**. | 30 days of unattended runs (M4 exit); gap list matches scheduler log; kill-worker test resumes without duplicate seeding. |
| FR-DRF-08 | A confirmed event MUST be exportable as a **Change Event** (JSON + HTML): what changed, affected evidence types/recipes/assertions, severity, error category, open-since, linked change entries, and a field "potential to influence results?" left for the customer (24.9.19). | Export validates against schema; template renders with all customer-decision fields blank. |

### 9.6 Change watcher (F-WAT)
| ID | Requirement | Acceptance criteria |
|---|---|---|
| FR-WAT-01 | The watcher MUST ingest: Graph changelog RSS; Graph `$metadata` and `msgraph-metadata` OpenAPI; Google Discovery documents (Gmail, Drive, Vault, Admin SDK); Google Atom release-note feeds and Workspace Updates feed; Slack changelog RSS/Atom (02 "Change publication channels"). | Each source polled at least daily; new entries visible within 24 h; source fetch failures alert ops. |
| FR-WAT-02 | Spec diffs MUST cover schema **and description text** (limits live in descriptions; 02 "Implications" 2) and record Discovery `revision`. | **Given** a Discovery doc where only a description's page-size text changed, **then** a change entry is created. |
| FR-WAT-03 | Enum additions, newly introduced paging and ID-format changes MUST be flagged as drift candidates even when labelled non-breaking (02, M28). | Fixture-diff test on synthetic CSDL produces a `candidate` flag. |
| FR-WAT-04 | Change entries MUST be linkable to drift events with link type (documented / undocumented / candidate), linker identity and rationale; automatic suggestions MAY be rule-based (same endpoint and date window); an LLM MAY summarise but MUST NOT create links or decide relevance. | Audit log shows linker; UI labels machine suggestions. M6 exit: ≥1 real documented provider change captured and explained (brief §8). |

### 9.7 Evidence, signing and Validation Evidence Packs (F-EVD)

#### FR-EVD-01 Run manifest contents (brief §12 + research additions)
The signed run manifest (JCS canonical JSON, DSSE, Ed25519; ADR-0004) MUST contain:

| # | Field | Origin |
|---|---|---|
| 1 | `runId` | §12 |
| 2 | provider, evidence type(s) | §12 |
| 3 | fixture set name, version, canonical hash; `groundTruthHash` | §12 |
| 4 | recipe(s) and recipe hashes | §12 |
| 5 | collector, engine, normaliser versions (and build digests) | §12 |
| 6 | API endpoints, API versions, relevant response headers (summary + capture hashes) | §12 |
| 7 | start/end times (UTC, RFC 3339) and settle window | §12 |
| 8 | expected vs retrieved counts per evidence type and container | §12 |
| 9 | findings with classification, severity, error category, links | §12 |
| 10 | rule-set version and known-limitations registry version | §12 |
| 11 | `result_hash`, Merkle root over item and capture hashes | §12, ADR-0004 |
| 12 | signature(s), `keyid`, RFC 3161 token reference | §12, ADR-0004 |
| 13 | verification instructions reference (`VERIFY.md` version) | §12 |
| 14 | **pre-registered test plan hash, plan version and plan timestamp token** | 01 "Implications" 3; Code 24.8.1, 24.3.7 |
| 15 | **configuration fingerprint** (FR-EVD-04) | Code 97.4.10; ISO 17025 6.4.13(a) |
| 16 | **tenant retention and hold settings** at seed and collection time | 02 "Implications" 5 |
| 17 | verdict and drift-state transitions caused by this run | `RULES.md` |
| 18 | personnel/roles: test designer, plan approver, operator (system/human) | SWGDE §6 "Who performed"; Code 24.12.2 d |

**Acceptance:** schema rejects any manifest missing a field; `emverify` checks every hash and signature; a manifest with floats or non-canonical numbers is rejected.

#### Other evidence requirements
| ID | Requirement | Acceptance criteria |
|---|---|---|
| FR-EVD-02 | **Pre-registered plan.** Before seeding, the system MUST produce a test plan (fixture set hash, recipes, assertions with IDs, acceptance criteria with tolerances, `confirmations` N, rule-set and registry versions, customer requirement profile ID), sign it and obtain an RFC 3161 token. | **Given** a run, `emverify` confirms plan token `genTime` < run start time and the manifest's plan hash matches the plan. **Given** a plan edited after any run used it, **then** the edit is rejected; a new plan version is required and later runs reference it. |
| FR-EVD-03 | **Acceptance criteria** MUST be explicit per assertion (e.g. "completeness = 100% of 1,240 expected items; timestamps within ±1 s at ≥ s precision"). 100% criteria MUST carry the note that the dataset is purpose-built (FSR-G-218 §7.3.3; 01). | Plan schema requires a criterion per assertion; pack shows met / not met per criterion. |
| FR-EVD-04 | **Configuration fingerprint** MUST include: collector name/version/build digest; engine and rule-set versions; normaliser versions; fixture set hash; recipe hash; provider API base URL, version (v1.0/beta) and endpoint list; auth model and granted scopes; tenant plan/licence SKUs; tenant region; retention/hold settings hash; SDK/client library versions; run-environment image digest; TSA identity. | Fingerprint is canonical JSON with its own hash; UI and pack show a component-level diff between any two runs. |
| FR-EVD-05 | **Pack contents** MUST include: cover (title, unique ID, date, period, scope); scope & applicability statement; customer requirement profile (as supplied by the customer); test specification ("what this can and cannot be used for"); pre-registered plan(s); methodology reference and version; fixture summary (evidence types, counts, stress data); configuration fingerprint(s); run table with verdicts; performance characteristics; drift events with Change Events; anomalies (flaky signatures, INCONCLUSIVE runs, gaps); limitations (registry entries + observed); references (provider docs, CFTT where relevant); personnel/roles; signed manifests and tokens; raw-data access instructions; `VERIFY.md`; clause map. | Pack schema validation; every section present even if empty ("No drift events in period"). |
| FR-EVD-06 | **Clause tags.** Each pack field MUST carry tags from the clause map below; the HTML/PDF shows them in a margin column and the JSON as `clauseRefs`. | Lint: 100% of pack fields have ≥1 tag or an explicit `none` with reason. |
| FR-EVD-07 | **Completeness of disclosure.** Pack generation MUST NOT allow excluding failing, INCONCLUSIVE or flaky runs inside the selected period. | **Given** a period with one FAIL run, **when** the user tries to deselect it, **then** the UI/API refuses; narrowing the period is allowed and recorded in the pack. |
| FR-EVD-08 | **Offline verifier.** `emverify` MUST verify envelope signature → canonical payload → Merkle root from shipped leaves → per-file hashes → RFC 3161 imprints → plan-before-run order → key ID in the shipped key history, with no network access. | Runs with networking disabled; tamper test: flipping any single byte in any pack file causes a non-zero exit naming the failing check (brief §8 M3). |
| FR-EVD-09 | **Re-implementability.** `VERIFY.md` MUST describe each step so it can be reproduced with OpenSSL and a short script (ADR-0004). | An engineer not on the team reproduces verification of a sample pack from the document alone (M8 exit item). |
| FR-EVD-10 | **Customer templates** (end-user requirements, 24.13 statement of validation/verification completion, 24.9.18 impact assessment, reviewer attestation) MUST be generated as separate, editable, unsigned documents clearly marked "to be completed and signed by the customer". | Templates contain no pre-filled conclusion fields; lint fails if a template contains EvidenceMesh-authored validity language. |
| FR-EVD-11 | **Keys.** Production signing keys MUST live in a KMS/HSM; the public key history (key IDs, validity periods, fingerprints) MUST be published and shipped inside every pack. | Key rotation test: packs signed with a retired key still verify offline. |
| FR-EVD-12 | **Forbidden-terms lint** across packs, reports, feed items and alerts. | Lint fails on "validated", "certified", "compliant", "admissible", "court-approved", "guaranteed" outside verbatim quotes or explicit negations; CI fixture tests both cases. |
| FR-EVD-13 | Packs SHOULD include per-item Merkle inclusion proofs for evidence types selected by the user. | `emverify --item <key>` proves inclusion of one item's leaf. |

**Clause map (pack field → clause; ★ = only the customer can complete it; sources: 01 "What a validation record must contain")**

| Pack section | FSR Code 24.12.2 | ISO/IEC 17025 7.2.2.4 | SWGDE 18-Q-001 v2.1 §6 | Supplied by |
|---|---|---|---|---|
| Title, unique pack ID | (a) title and unique identifier | — | Purpose and scope (identify tool/technique) | EM |
| Customer requirement profile; test specification | (b) requirements and specification | (b) specification of the requirements | Purpose and scope | ★ requirements; EM specification |
| Configuration fingerprint (tools, versions, API, scopes, SKU) | (c) equipment/software name, version, manufacturer | — (see 6.4.13 a) | Testing procedure / settings | EM |
| Personnel and roles | (d) personnel | — | Who performed the testing | EM + ★ reviewer |
| Pre-registered test plan | (e) validation plan | (a) validation procedure used | Testing procedure used or scenarios | EM (plan); ★ plan sign-off by independent person (24.9.5) |
| Error-taxonomy mapping, FMEA inputs | (f) risk assessment | — | — | EM inputs; ★ risk assessment |
| Run table, results summary | (g) summary of experimental work and outcomes | (d) results obtained | Results | EM |
| Review / independent evaluation slot | (h) review reports / independent evaluation | — | — | ★ |
| Criterion-by-criterion results | (i) assessment of compliance with acceptance criteria | (c) performance characteristics | Results and anomalies and their significance | EM |
| Limitations, anomalies, flaky, gaps | (j) limitations/constraints | — | Identified limitations; anomalies | EM |
| References (provider docs, CFTT, methodology) | (k) related papers / similar methods | — | Reference to 3rd-party test report | EM |
| Monitoring cadence and recommendations for ongoing QA | (l) recommendations incl. ongoing QA | — | — | EM (factual cadence) + ★ decision |
| Pack date; test dates | (m) date of report | — | Date | EM |
| Fixture summary with expected results | (supports g, i) | (c) | Datasets or other testing material used, including expected results | EM |
| Statement on validity / fitness for use | (statement per 24.13) | (e) statement on the validity of the method | — | **★ only — never EM** (FSR-G-218 §8.2.1) |

### 9.8 API and CLI (F-API, F-CLI)
| ID | Requirement | Acceptance criteria |
|---|---|---|
| FR-API-01 | Every UI capability MUST be available via the REST API, documented in OpenAPI 3.1; TS client types generated from it. | Contract tests: each UI route's data comes from documented endpoints; spec lint passes. |
| FR-API-02 | List endpoints MUST paginate with stable cursors and deterministic ordering. | Property test: paging through any list yields each item exactly once. |
| FR-API-03 | Mutating endpoints MUST accept idempotency keys. | Repeating a pack-generation request with the same key returns the same pack ID. |
| FR-API-04 | API keys MUST be scoped (read, pack, alerts-admin), expiring, revocable and shown once. | Revoked key → 401 within 60 s; audit entry exists. |
| FR-CLI-01 | `emctl` MUST support `fixtures validate|expand`, `seed`, `collect`, `reconcile`, `run`, `report`, `pack`, `demo`, all offline-capable with the simulated provider. | `make demo` performs seed → collect → reconcile → sign → verify offline in CI. |
| FR-CLI-02 | `emverify` MUST be a standalone, open-source binary with no network or DB dependency. | Builds reproducibly; released with checksums and signatures and an SBOM. |

### 9.9 Web app (F-WEB)
| ID | Requirement | Acceptance criteria |
|---|---|---|
| FR-WEB-01 | Overview MUST show the provider × evidence-type matrix with status text+icon, last run, last pass, open events and gaps (UJ-1). | E2E test with seeded data; status is never conveyed by colour alone (axe + manual check). |
| FR-WEB-02 | Drift detail MUST show items affected, raw before/after diff, request metadata, fingerprint diff, linked change entries and export (UJ-2). | E2E: from an alert link to Change Event download in ≤ 3 clicks. |
| FR-WEB-03 | Run explorer MUST list all runs with filters and allow signed-bundle download (UJ-3). | E2E: download → `emverify` passes. |
| FR-WEB-04 | Pack builder MUST implement FR-EVD-05/07 (UJ-4). | E2E: attempt to exclude FAIL run is refused. |
| FR-WEB-05 | Alerts and feed settings MUST support subscriptions by provider, evidence type, severity and state, with test-send (UJ-5). | E2E: test alert delivered to a mock webhook with valid HMAC. |
| FR-WEB-06 | Admin MUST cover SSO, users, roles, API keys, audit log export (UJ-6). | E2E per action; each action appears in the audit log. |
| FR-WEB-07 | Light/dark themes, full keyboard operation, visible focus, dense tables with virtualisation. | Keyboard-only E2E of UJ-1…UJ-5. |

### 9.10 Alerts and feed (F-ALR, F-FEED)
| ID | Requirement | Acceptance criteria |
|---|---|---|
| FR-ALR-01 | Alerts MUST fire on drift confirmation (and on suspected for opted-in subscribers) within 15 minutes of the state change. | Measured in M4 soak; p95 ≤ 15 min. Pilot commitment remains "within 2 working days" (`PILOT_OFFER.md`). |
| FR-ALR-02 | Alerts MUST contain title, provider, evidence types, severity, class, state, open-since and a deep link; no raw captures in email bodies. | Snapshot tests of templates; forbidden-terms lint passes. |
| FR-ALR-03 | Webhooks MUST be HMAC-SHA256 signed with timestamp and replay window, retried with backoff, and their delivery history visible. | Contract test with a verifying receiver; replay older than window rejected. |
| FR-ALR-04 | Weekly Drift Report (PDF + JSON) MUST be generated per subscription on a fixed weekday, covering every subscribed provider/evidence type with Pass / drift detected / not tested. | 12 consecutive weekly reports in pilot; ≥11/12 on time (`PILOT_OFFER.md`). |
| FR-FEED-01 | Public changelog MUST list only **confirmed, provider-attributed** events (never `internal-change`), with date, provider, evidence type, one-line description, severity, error category and provider-notice link; publication follows a configurable delay. | Unit test: internal-change and suspected events never appear; delay honoured. |
| FR-FEED-02 | RSS 2.0 and JSON Feed 1.1 endpoints MUST exist for public and authenticated feeds. | Feeds validate with standard validators. |
| FR-FEED-03 | Detailed vendor feed SHOULD include signatures, raw before/after, reproduction fixture and signed manifests, in real time. | Vendor-tier API returns these fields; access requires the vendor-feed entitlement. |

### 9.11 Admin, SSO, RBAC, audit (F-ADM)
| ID | Requirement | Acceptance criteria |
|---|---|---|
| FR-ADM-01 | OIDC SSO MUST be supported; SAML SHOULD be; non-SSO accounts MUST use MFA (TOTP or WebAuthn). | Login E2E with a test IdP; MFA enforced on local accounts. |
| FR-ADM-02 | RBAC per matrix below, enforced server-side. | Authorisation tests per role × endpoint; UI hides disallowed actions. |
| FR-ADM-03 | Every user and API action MUST be written to a tamper-evident, append-only audit log (who, what, when, from where, result). Mechanism chosen in an ADR with patent-attorney input (05 design-around 1). **Status:** mechanism chosen in ADR-0021 under founder delegation (RFC 6962 Merkle tree, heads signed on demand only), provisional until the founder's patent-attorney review before public launch. | Audit export verifies; deleting or editing an entry is detectable. |
| FR-ADM-04 | Organisations MUST be isolated: no cross-org reads of packs, subscriptions or audit logs. | Multi-tenant authorisation fuzz tests. |
| FR-ADM-05 | External Auditor access MUST be pack-scoped and expire automatically (default 30 days). | Access denied after expiry; audit entries for every view. |

| Capability | Owner | Admin | Quality Reviewer | Analyst | Viewer | External Auditor | Service account |
|---|---|---|---|---|---|---|---|
| View overview, runs, drift | ✓ | ✓ | ✓ | ✓ | ✓ | pack-scoped | scoped |
| Generate packs / export Change Events | ✓ | ✓ | ✓ | — | — | — | scoped |
| Manage subscriptions | ✓ | ✓ | ✓ | ✓ | — | — | scoped |
| Request custom scenarios | ✓ | ✓ | ✓ | ✓ | — | — | — |
| Grant External Auditor access | ✓ | ✓ | ✓ | — | — | — | — |
| Manage users, SSO, API keys | ✓ | ✓ | — | — | — | — | — |
| View/export audit log | ✓ | ✓ | ✓ | — | — | grant with `--audit-log` (ADR-0021) | — |
| Billing | ✓ | — | — | — | — | — | — |
| Read authenticated drift feeds | ✓ | ✓ | ✓ | ✓ | ✓ | — | scoped |
| Read vendor feed (preview) | ✓ | ✓ | — | — | — | — | scoped |

---

## 10. Non-functional requirements

| ID | Area | Requirement | Measure / acceptance |
|---|---|---|---|
| NFR-SEC-01 | Security | STRIDE threat model (`docs/architecture/THREAT_MODEL.md`) before M3; reviewed at M8. | M8: security review with no critical findings (brief §8). |
| NFR-SEC-02 | Security | Secrets (provider credentials, signing keys, webhook secrets) only in a vault/KMS; never in code, logs or manifests. | Secret scanning in CI; log redaction tests. |
| NFR-SEC-03 | Security | Each test tenant isolated; one provider identity per tenant per role; least-privilege scopes (FR-SEED-04). | Scope manifest reviewed per provider; quarterly access review. |
| NFR-SEC-04 | Supply chain | Reproducible builds, signed releases, SBOM for EvidenceMesh; dependency licence and vulnerability scans. | CI gates; release artefacts carry signatures + SBOM (brief §17). |
| NFR-PRIV-01 | Privacy | **Synthetic data only** in our tenants; fabricated personas; no customer case data stored by default. | FR-FIX-06 validator; data-flow diagram in architecture docs. |
| NFR-PRIV-02 | Privacy | Personal data limited to customer user accounts and audit logs; v1.x collection registrations carry metadata only (case references hashed client-side). | DPIA-lite before first pilot; privacy notice. |
| NFR-REL-01 | Reliability | Daily scheduled runs complete for ≥ 95% of plan-days (ASSUMPTION target); missed runs recorded as gaps, never back-filled. | 30 unattended days at M4 (brief §8). |
| NFR-REL-02 | Reliability | Crash-safe idempotent campaign steps (ADR-0002); no double seeding. | Chaos test: kill worker at each step; run resumes. |
| NFR-REL-03 | Reliability | Web/API availability ≥ 99.5% monthly (ASSUMPTION; not a pilot contractual SLA). | Uptime monitoring. |
| NFR-DET-01 | Determinism | Same inputs → same findings, verdicts, `result_hash`; no wall-clock or unseeded randomness in engine paths. | Golden tests; `detrand` for any pseudo-randomness. |
| NFR-DET-02 | Determinism | Rule sets, fixture sets, registry, normalisers versioned; versions in every manifest. | Schema validation. |
| NFR-AUD-01 | Auditability | Every finding traceable to fixture item, request, raw capture, rule spec (FR-ENG-06). | Contract tests. |
| NFR-AUD-02 | Auditability | Raw captures retained for the life of the pack that references them (Code 24.12.1 raw data "available for inspection"). | Retention policy enforcement test. |
| NFR-LTV-01 | 30-year verifiability | Packs verifiable offline with no EvidenceMesh service; standard algorithms (SHA-256, Ed25519, RFC 3161, RFC 8785) documented; public key and TSA chain shipped in pack. | FR-EVD-08/09. |
| NFR-LTV-02 | 30-year verifiability | Documented algorithm-migration and re-timestamping plan before TSA certificates or algorithms weaken (mechanism: ADR-0022, an RFC 4998-style archive timestamp chain over the whole pack, renewed before the newest TSA certificate expires; the earlier ASSUMPTION is replaced by that design). | ADR-0022 accepted 2026-12-18. |
| NFR-LTV-03 | Business continuity | Customers receive complete packs (not links); escrow of verifier source and key history (Code 18.2.8 business continuity for external providers; 01). | Contract clause; pack self-containment test. |
| NFR-DEP-01 | Deployability | SaaS: single Go binary (`emserver`, roles by flag) + Postgres + S3-compatible storage; web SPA embedded (ADR-0002, ADR-0005). | One-command local stack; IaC for SaaS. |
| NFR-DEP-02 | Deployability | Engine interfaces (queue, signer, store) pluggable so a **customer-run worker** can run later without a central DB. | In-memory queue and file signer exist and pass the same tests. |
| NFR-ACC-01 | Accessibility | WCAG 2.2 AA for all authenticated and public pages; packs' HTML accessible (headings, tables with headers, alt text). | axe-core in CI + manual keyboard/screen-reader pass at M7. |
| NFR-REG-01 | Data region | SaaS hosted in a single **UK or EU region** (decision by ADR); UK-region storage available for UK forensic customers (Code 26.11.2 prefers UK data centres for evidential data; 01). | Region recorded in fingerprint and on the trust page. |
| NFR-PERF-01 | Performance | Pack generation < 5 min for one provider-month; overview loads < 2 s p95 at 1 year of daily history (ASSUMPTION targets). | Load tests at M7. |
| NFR-COST-01 | Cost | Provider tenants ≈ US$82.50/month steady state (02); cloud + tenant budget alerts; cost per run tracked. | Monthly cost report in STATUS. |
| NFR-OBS-01 | Observability | OpenTelemetry traces, structured logs (redacted), run-level metrics. | Dashboards exist before M4 soak. |
| NFR-LEG-01 | Legal | Provider ToS questions resolved or risk-accepted before production monitoring per provider (`docs/legal/OPEN_QUESTIONS.md`); patent-attorney review before commercial launch (05). | Checklist item in M8 exit. |

---

## 11. Success metrics

### 11.1 Product / quality (brief §13; tracked in `docs/STATUS.md`)
| Metric | Definition | Target | Milestone |
|---|---|---|---|
| Defect-suite detection rate | Injected defects detected / injected | ≥ 95% per provider | M2, M5 |
| False-alarm rate | Confirmed drift events on clean repeat runs | 0 / 10 clean runs; published monthly thereafter | M2, M4 |
| Run duration | Median and p95 per plan | Recorded; budget per provider set at M5 | M4 |
| Cost per run | Tenant + compute cost / runs | Recorded; tenants ≈ US$82.50/month (02) | M4 |
| Coverage | Providers; evidence types with fixtures | 3; ~40 | M5 / v1 |
| Unattended run days | Consecutive days with scheduled runs and no manual intervention | 30 | M4 |
| Real drift events found | Confirmed, provider-attributed events in our tenants | ≥ 1 (GO criterion) | by pilot end |
| Ledger continuity | Run-days without gaps / scheduled run-days | ≥ 95% (ASSUMPTION) | M4 onward |
| Watcher linkage | Confirmed events with a linked documented change entry / all confirmed | Record; ≥1 explained real change at M6 | M6 |
| Time to confirm | Median time from first suspected to confirmed | ≤ 24 h (ASSUMPTION) | M4 |

### 11.2 Business (brief §13 + §14)
| Metric | Target | Source |
|---|---|---|
| Interviews | ≥ 20 by day 30 | `GO_NO_GO.md` |
| Paid pilots / LOIs | ≥ 3 at $500–1,500/month by day 30 | `GO_NO_GO.md` |
| Drift events customers did not know about | ≥ 1 per pilot over 3 months | `PILOT_OFFER.md` |
| Hours of manual validation saved | ≥ X per provider per release (X set by customer) | `PILOT_OFFER.md` |
| Time to generate a pack | < 5 min (system) and < 30 min to file (customer) — ASSUMPTION | pilot measurement |
| Pack filed without reformatting | Yes for ≥ 2 of 3 pilots (ASSUMPTION) | pilot exit survey |
| Pilot → paid conversion | ≥ 2 of 3 (ASSUMPTION) | month-3 outcome |
| Monthly logo churn (post-pilot) | < 3% (ASSUMPTION) | billing |
| Public changelog reach | Subscribers / unique visitors per entry — record | analytics |
| Vendor feed interest | ≥ 1 vendor LOI by M8 (ASSUMPTION) | interviews |

---

## 12. Pricing and packaging hypotheses (to validate)

All prices are **hypotheses** (brief §3.5; `PILOT_OFFER.md`). Anchors: Metaspike FEC $1,699
perpetual (04, S1); Cellebrite Endpoint Inspector SaaS $49,000/12 months (04, S12); UK police
validation contracts ~£100–150k per engagement (snippet-level, partly unverified; 04); generic API
monitoring $10–100/month (04). Conclusion from 04: price as **QA/accreditation cost**, not tooling.

| Package | Who | Includes | Price hypothesis |
|---|---|---|---|
| **Pilot — Drift Watch** | Service firms | Weekly Drift Report + alerts (3 months) | $500 / month |
| **Pilot — Validation Pack** | Accredited labs, eDiscovery firms | + monthly signed pack + method mapping note | $1,000 / month |
| **Pilot — Validation Pack + Scenarios** | as above | + up to 5 custom synthetic scenarios | $1,500 / month |
| **Essentials** (post-pilot) | Small labs | 1 provider family (e.g. M365), weekly report, monthly packs, 3 seats | $1,000 / month (ASSUMPTION) |
| **Professional** | Service firms | 3 providers, packs on demand, alerts/webhooks, API, 10 seats, External Auditor access | $2,000 / month (ASSUMPTION) |
| **Enterprise** | Larger firms | Custom scenarios, SAML, UK-region data, priority confirmation runs, quarterly review | $3,000+ / month (ASSUMPTION; brief range $1–3k) |
| **Vendor Drift Feed — Standard** | Tool vendors | Detailed real-time feed for chosen providers, signatures, reproduction fixtures | $3,000 / month (brief range $3–8k) |
| **Vendor Drift Feed — Plus** | Tool vendors | + suspected-state feed, corpus access, custom fixtures for their connectors, briefing | up to $8,000 / month |
| **At-time-of-collection records** (v1.x) | Labs, eDiscovery firms | Collection-Time Test Record per registered collection; on-demand run option | Usage: $25–100 per record or bundles; quota included in Professional (ASSUMPTION) |
| **Public changelog** | Everyone | Delayed headline entries + matrix | Free |

**What to validate (interview guide Q13–Q23 and pilots):**
1. Who signs: quality budget vs operations budget vs vendor product budget; approval time; security questionnaire.
2. Value metric: per provider, per collector/recipe, per seat, or per pack? (00 unknowns)
3. Reaction at $500 / $1,500 / $3,000 per month (interview Q19–Q21) and Van Westendorp bounds (Q22).
4. Whether per-case records can be passed through to law-firm clients (sets usage price).
5. Whether vendors buy a feed or see it as a threat (06 open question 7).
6. Annual prepay vs monthly; USD vs GBP invoicing; tax/withholding for a Pakistan-based seller (`PILOT_OFFER.md` LOI note).
7. Gross margin at 3–10 customers given ~US$82.50/month tenants plus Enterprise-tier tenants (Slack Enterprise / M365 E5 — prices unpublished or UNVERIFIED for required features; 02).

---

## 13. Release plan (brief §8 milestones)

| Milestone | Scope (features) | Exit criteria (brief §8 + this PRD) | Commercial step |
|---|---|---|---|
| **M1 – Fixture language + M365 mail seeder** | F-FIX-01…05 (mail), F-SEED-01 (mail), F-SEED-04, F-SEED-06, F-CLI-01 (partial) | Seeds 200+ items incl. edits, deletions, attachments, pagination edges; ground-truth manifest reproducible | Outreach running; Drift Report 001 published |
| **M2 – Collector + reconciliation** | F-REC-01…03, F-REC-05, F-ENG-01…07, F-SEED-05 | ≥ 95% detection on defect suite; 0 false alarms on 10 clean runs; **paid M365 tenant running daily → ledger clock starts** | Interviews; LOIs |
| **M3 – Signed evidence** | F-EVD-01…07, F-EVD-09, F-EVD-10 (file key), F-EVD-11, F-EVD-12 | Offline verifier confirms signatures and hashes; tamper test detects any change; plan-before-run check works | First sample pack to prospects |
| **M4 – Scheduler + drift history** | F-DRF-01…08, F-ENG-08, F-ALR-01, F-ALR-04, F-FIX-06, F-SEED-07 | 30 days unattended; flaky-vs-real logic documented and measured | **Concierge pilots start** (CLI + emailed packs/reports) |
| **M5 – Providers 2 and 3** (M5a M365 Teams + OneDrive; M5b Slack; M5c Google Workspace) | F-SEED-01 (Teams/OneDrive), F-SEED-02, F-SEED-03, F-REC-04, F-REC-06, F-FIX-04/05 complete | Same acceptance as M2 per provider; per-provider effort measured | Pilot months 2–3 coverage |
| **M6 – Change watcher + drift feed** | F-WAT-01…05, F-FEED-01, F-FEED-02, F-WEB-08 | ≥ 1 real documented provider change captured and explained; public changelog live (after legal check #12) | Public changelog as outreach engine |
| **M7 – Web app** | F-WEB-01…07, F-API-01/02, F-ADM-01, F-ADM-03…08, F-ALR-02, F-ALR-03 | Core journeys UJ-1…UJ-6 pass E2E; WCAG 2.2 AA checks | Pilots move to web app |
| **M8 – Pilot-ready release** | Hardening, F-EVD-10 (KMS), F-EVD-13, F-ADM-02, F-FEED-03, methodology paper, onboarding docs | Security review no criticals; methodology reviewed by ≥1 forensic practitioner; patent-attorney checklist; ToS items resolved/accepted; 3 paying customers or documented direction change (brief §17) | Convert pilots to tiers; vendor feed offer |
| **v1.x** | F-ATC-01, F-FPM-01, F-EVD-08 | Collection-Time Test Records signed and verifiable | Usage pricing test |
| **v2** | F-CRW-01, F-BYO-01, F-VCP-01, F-PT-01, F-PRV-01 | Per-feature PRDs | Platform expansion |

---

## 14. Open questions for customer interviews

Grouped; each maps to `docs/validation/INTERVIEW_GUIDE.md` where possible.
1. **Incidents:** When did a provider change last break or silently alter a cloud collection for you? How did you find out and how long did diagnosis take? (Q1–Q5)
2. **Provider vs tool change:** Do you re-verify after *provider* changes at all, or only after tool updates? (Q8; 06 open question 1)
3. **Effort:** Hours per provider per release spent re-verifying today, and who does it. (Q9)
4. **Adoption of third-party data:** Would your quality system and UKAS assessor accept third-party continuous test evidence as data you adopt and verify (Code 24.3.1, 97.4.7)? What would make you distrust it? (Q16–Q18; 01 open question 10)
5. **Scope:** Is cloud acquisition on your UKAS schedule? Do you consider tenant-admin API collection inside DIG 100? (Q11; 01 open question 1)
6. **Pack format:** Which fields would you need to file the pack without reformatting? PDF, Word, or JSON into a QMS?
7. **Transfer gap:** How would you argue that results on our synthetic tenants apply to a client tenant? Which fingerprint components matter most (plan tier, retention settings, scopes)?
8. **At time of use:** Would a per-case Collection-Time Test Record be used? Could its cost be passed to the client? How many cloud collections per month? (00 unknowns)
9. **eDiscovery:** Do you run seed tests? Has a court, client or opposing expert asked for one? (06 open question 5)
10. **Slack:** Discovery API vs export; did the 2025 rate limits affect you; would you be a Slack Enterprise design partner? (06 open question 6; 02 open question 4)
11. **Vendors:** How does your team learn about Graph/Vault/Slack changes today, in person-hours per month? Would you buy a feed, or see it as a threat? (Q12; 06 open question 7)
12. **Budget and process:** Who signs at $500 / $1,500 / $3,000 per month; security questionnaire; procurement time. (Q13–Q15, Q19–Q23)
13. **Value metric:** Per provider, per collector, per seat, or per case?
14. **Public changelog:** Would you subscribe? Would a public entry about a provider change embarrass a vendor partner or a client?
15. **Proficiency testing:** Would a blind cloud-collection PT round be useful for your 17025 programme? (03 open question 4)
16. **Customer-run worker:** Would you need the engine inside your environment, and when?

---

## 15. Dependencies, risks and assumptions (summary)

| Item | Type | Mitigation / owner |
|---|---|---|
| Paid test tenants (≈ US$82.50/month) need the founder's payment card | Dependency | Founder action (00) |
| Slack Discovery API and Purview eDiscovery features need Enterprise/E5-class tenants | Risk | Design partner; mark coverage gaps in packs (02) |
| Provider ToS on synthetic tenants and publishing results | Risk | `docs/legal/OPEN_QUESTIONS.md` #1–13 before production monitoring / public changelog |
| Patent items (US8510566B1 etc.) | Risk | Per-run self-contained manifests; no ledger chains; attorney review before launch (05) |
| Buyers say "vendor validates it" / "NIST/PDS is enough" | Market risk | Lead with provider-side change and dated ledger (00 risk 1) |
| Infrequent pain → churn | Market risk | Weekly reports, per-case records, monthly packs (00 risk 4) |
| FSR Code v3 may change cloud scope | Regulatory | Watch DFSG minutes and consultations; clause map versioned (01 §1.7) |
| Synthetic tenant ≠ customer tenant | Product limitation | Configuration fingerprint; scope & applicability statement in every pack |
