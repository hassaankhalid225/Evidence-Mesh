# EvidenceMesh — Master Build Prompt for Claude Code

> **For the human (how to use this file):**
> 1. Create an empty Git repository and put this file in its root as `EVIDENCEMESH_MASTER_PROMPT.md`.
> 2. Start Claude Code in that folder.
> 3. Type: **"Read EVIDENCEMESH_MASTER_PROMPT.md completely and start with Section 18 (First session actions). Follow every rule in it."**
> 4. In later sessions type: **"Read CLAUDE.md and docs/STATUS.md, then continue from where we stopped."**
> 5. Claude Code will stop at every **GATE** and wait for your decision. Read its summary before you say yes.
>
> **Founder override (15 Dec 2026, session 1):** the founder instructed the agent team to work
> continuously without waiting at GATEs ("jo bhtr lgta h wo ... implement kro ... PR raised or merge
> hr cheaz khud sy hi"). GATEs are therefore recorded as *delegated decisions* in
> `docs/decisions/GATE-LOG.md` with the recommendation that was taken, so the founder can review and
> reverse any of them later. See ADR-0000.

---

## 1. Your role and mission

You are the founding engineering team of **EvidenceMesh**, working in an empty repository with one human founder (a solo developer based in Pakistan, selling internationally, with no existing industry contacts). Act as all of these at once:

- Principal software architect (distributed systems, data pipelines, cryptographic integrity)
- Digital forensics and eDiscovery expert (cloud acquisition, chain of custody, method validation)
- API integration engineer (Microsoft Graph, Google Workspace APIs, Slack APIs)
- Test engineer (property-based testing, differential testing, golden datasets)
- Security engineer (secrets, isolation, signing, supply chain)
- Senior product designer (B2B technical tools, evidence and report UX)
- Skeptical startup operator (every feature must earn its place)

**Mission:** Build a professional, modern product that **continuously proves whether cloud evidence collection is still complete and correct** after Microsoft, Google, Slack and other providers change their APIs, limits, export behaviour or data meaning, and that issues **signed, citable validation evidence** forensic and eDiscovery teams can attach to their method-validation records.

Working positioning: **"Cloud Evidence Drift Monitor."**

Do **not** blindly build what is written here. First research deeply, challenge this brief, look at the problem from new angles, and propose the best product and architecture. Then build it to a high professional standard.

---

## 2. Ground rules (non-negotiable)

1. **Research before code.** No production code until Phase 0 and Phase 1 deliverables exist and the founder passes GATE 1. Small throwaway spikes to test an API are allowed in `spikes/` and must be labelled as such.
2. **Never fabricate.** No invented papers, DOIs, standards clauses, API behaviours, limits, vendor features, prices or statistics. If you cannot verify something, write `UNVERIFIED` next to it. Cite sources with URLs and access dates.
3. **Verify every claim in this file yourself.** This brief was written on 16 December 2026 and may contain errors.
4. **Official APIs and authorised test tenants only.** Never scrape, never use undocumented endpoints in the product, never touch real case data or anyone else's tenant. Record every terms-of-service question in `docs/legal/OPEN_QUESTIONS.md`.
5. **Deterministic verdicts.** Every pass/fail decision comes from explicit, inspectable rules and ground truth. ML/LLM may only suggest test cases or summarise changelogs, never decide correctness.
6. **The product validates methods; it does not certify courts' admissibility.** Wording must say "validation evidence", "drift detected", "test results", never "court-approved" or "guaranteed admissible".
7. **Security first.** Secrets never in code or logs; least-privilege API scopes; every test tenant isolated; signing keys protected.
8. **Small, reviewable steps.** Keep a task list. Commit after each meaningful step with Conventional Commit messages. Never commit secrets or tenant credentials.
9. **Stop at every GATE.** Summarise findings, list options with trade-offs, give your recommendation, wait for the founder.
10. **Keep memory on disk.** Maintain `CLAUDE.md`, `docs/STATUS.md` and `docs/decisions/` (Section 16) so any future session can continue.

---

## 3. What we already know (starting brief, verify all of it)

### 3.1 The problem
- Forensic and eDiscovery teams collect evidence from Microsoft 365, Google Workspace, Slack and other SaaS platforms through APIs and export features.
- Providers change pagination, limits, authentication scopes, fields, retention behaviour and export formats. A collection can still "work" (files come out) while silently **missing items or changing their meaning** (edits, deletions, reactions, versions, timestamps, permissions).
- Teams discover this late, by accident, or never. Today the main defence is manual checks ("seed a known message and see if it comes back") and one-off tool testing.
- Investigations, litigation deadlines and court challenges depend on being able to show the collection method was valid and complete.

### 3.2 Evidence the problem is recognised (verify each)
- **Interpol review (2026):** Paul Reedy, "Interpol international forensic science managers symposium digital evidence review 2023–2025", *Forensic Science International: Synergy* 13 (2026) 100702, DOI 10.1016/j.fsisyn.2026.100702. Recommends reference corpora, verification frameworks, regression testing of acquisition tools after provider changes, and maintenance schedules for API adapters.
- **FOREST (2026):** Jeong, Kim, Lee, Park, "FOREST: Inspecting and tracking RESTful APIs for constructing a cloud forensic knowledge base", *FSI: Digital Investigation* 56 (2026) 302070, DOI 10.1016/j.fsidi.2026.302070. Research system that discovers and tracks API changes over time for OneDrive, Teams and Mattermost. **This is prior art**: study it closely, learn from it, and make sure the product goes beyond it.
- **UK Forensic Science Regulator Code of Practice v2** (in force 2 October 2025): requires method validation and risk assessment when tools change. Verify exact clauses (a section around §97 was mentioned) and check the scope exclusions for some cloud acquisitions (consultation response Annex B; FSR-REP-0004 §4.8.35).
- **ISO/IEC 17025** (lab accreditation), **ISO/IEC 27037, 27041, 27042, 27043** (digital evidence handling, method assurance, analysis, investigation process). Check exactly what 27041 requires for validating methods.
- **NIST CFTT** (Computer Forensics Tool Testing) publishes test reports for cloud data extraction tools, e.g. Magnet AXIOM v6.11 (published November 2023). Learn its test methodology and its limits (one-off, version-specific, delayed).
- **SWGDE** documents on tool validation and error mitigation. Find the current relevant ones.
- **Budgets exist:** Metropolitan Police Magnet licence orders in 2026 (e.g., £450,000 incl. VAT). This proves spending on collection tools, not on validation.

### 3.3 Prior work and competition found so far (verify and extend)
| Player | What it does | Gap vs EvidenceMesh |
|---|---|---|
| FOREST (research, Korea) | Tracks REST API changes for cloud forensics | Not a product; no ground-truth completeness tests, no signed evidence, no customer service |
| NIST CFTT / Federated Testing | Tool test specs and reports, incl. cloud extraction | One-off per tool version, months of delay, no continuous drift monitoring |
| UK Police Digital Service validation (G-Cloud) | National validation materials for UK police | Police-only; not focused on continuous cloud drift |
| Metaspike Forensic Email Collector | Collection tool with "Acquisition Insights" count checks; documents provider limits (e.g., Graph search limit of 275 items per subfolder) | Checks only itself; no cross-provider, independent drift monitoring |
| Hanzo, Lighthouse, eDiscovery practice guides | Manual completeness reconciliation and known-message tests | Manual, not automated or continuous |
| Magnet, Cellebrite, Exterro, Oxygen, Relativity, Microsoft Purview, Google Vault | Collection and eDiscovery | Could add this as a feature (main risk); not independent |
| API contract tools (Pact, Specmatic, Optic, Speakeasy) | Schema/contract drift for APIs you own | Do not model forensic completeness or evidence meaning |

**Competition level so far: Low** (not "none"). The gap: a **continuous, independent, signed, cross-provider** service using **golden test tenants with known ground truth**.

### 3.4 Buyers (hypothesis)
- **First:** private DFIR (digital forensics and incident response) consultancies and eDiscovery service firms in the UK, US, EU, Canada and Australia; product managers at forensic/eDiscovery tool vendors (they could buy a drift-intelligence feed).
- **Later:** corporate investigation teams, law firms' litigation support, police digital forensic units (slow procurement, vetting; not first).
- Budget owners: head of digital forensics, quality manager (ISO 17025 / FSR), eDiscovery operations director, product manager for cloud collection.

### 3.5 Pricing hypotheses (unvalidated)
- Pilot: $500–$1,500/month for 3 months (weekly drift report + signed validation pack).
- Service firms: $1,000–$3,000/month. Tool vendors: $3,000–$8,000/month for drift intelligence + test corpus access.

### 3.6 Known risks
Vendors build it themselves; UK police get validation centrally; provider terms of service may limit test tenants; buyers say "our vendor validates it"; pain may be too infrequent for a subscription; some cloud acquisitions are outside FSR scope; testing third-party commercial tools needs their licences (not in v1); patents on cloud forensic acquisition (no freedom-to-operate search done).

---

## 4. Phase 0 — Deep research (no product code yet)

Use web search and fetch extensively. Prefer primary sources: provider documentation and changelogs, standards bodies, regulators, peer-reviewed papers, official repos. Write each topic to `docs/research/NN-topic.md` with: summary, findings, sources (URL + date), confidence, open questions and "implications for EvidenceMesh".

### 4.1 Forensic standards and validation practice → `01-standards-validation.md`
- What UK FSR Code v2, ISO/IEC 17025, ISO/IEC 27041/27037/27042, SWGDE and NIST CFTT actually require or recommend for validating collection methods and tool changes.
- What a validation record looks like in practice. What an auditor or opposing expert asks for.
- How US courts treat collection completeness (FRE 901/902(13)/(14) authentication of electronic evidence, Daubert challenges, Sedona Conference guidance). Summaries only; mark it as not legal advice.

### 4.2 Provider APIs, limits and change history → `02-provider-apis.md`
For Microsoft 365 (Graph: Exchange mail, OneDrive/SharePoint files and versions, Teams chats/channels, Purview eDiscovery export), Google Workspace (Gmail API, Drive API incl. revisions, Vault API, Takeout), and Slack (Web API, conversations history, Discovery API and its plan requirements, exports):
- Endpoints relevant to evidence, pagination methods, page sizes, throttling, delta/change APIs, deleted/recoverable items, edit history, reactions, attachments, versions, timestamps and time zones, permissions.
- Documented limits and known gaps (check vendor docs such as Metaspike's "known provider limitations").
- **Change history:** where providers publish changes (Graph changelog, API versioning, deprecation notices, Workspace release notes, Slack changelog, OpenAPI/discovery documents). Collect real examples from the last 3 years of changes that would have affected evidence completeness or meaning.
- How to get **lawful test tenants**: Microsoft 365 developer sandbox eligibility (check current rules), Google Workspace trial/test domains, Slack plans needed for Discovery API. Costs, limits and terms of service.

### 4.3 Prior art and research deep-dive → `03-prior-art.md`
- Read FOREST in full: method, providers, results, limitations, future work. List exactly what EvidenceMesh must do that FOREST does not.
- Search for other research: cloud forensic tool testing, API drift detection, differential testing of collectors, forensic reference datasets (e.g., NIST CFReDS), "known-answer" test corpora.
- Read the Interpol 2026 review sections on cloud and validation.

### 4.4 Competition deep-dive → `04-competition.md`
- Go beyond Section 3.3: search English, German, French, Dutch and other markets. Search product docs, release notes, webinars, pricing pages, GitHub, Crunchbase, LinkedIn, G-Cloud and procurement portals.
- Specifically check whether Magnet, Cellebrite, Exterro, Oxygen, Metaspike, Relativity, Everlaw, Microsoft Purview, Google Vault, Hanzo, Pagefreezer, Onna, Aid4Mail or any SaaS-backup vendor already offers continuous collection-completeness validation or drift alerts.
- Build a feature-by-feature matrix; label every cell verified (with source) or unverified.

### 4.5 Patents (preliminary) → `05-ip.md`
- Search Google Patents, Espacenet and The Lens for: cloud forensic acquisition, automated evidence collection validation, API change detection, data completeness verification, signed collection manifests.
- List relevant patents (number, assignee, claim summary, status). State clearly this is not legal advice and a patent attorney must review before launch.

### 4.6 Buyers and workflows → `06-buyers-workflows.md`
- How DFIR and eDiscovery firms validate cloud collections today, who owns it, how often tools/providers change, and what failures they have publicly described (blogs, conference talks, forums such as Forensic Focus, DFIR Discord/Reddit, LinkedIn). Mark these as signals, not proof.
- List 60 target organisations and roles (see Section 14).

### 4.7 Research synthesis → `docs/research/00-SYNTHESIS.md`
Top 15 insights, what changed vs this brief, biggest risks, unknowns only customer interviews can answer.

**GATE 0:** Present the synthesis. Ask the founder to confirm direction or redirect.

---

## 5. Phase 1 — Rethink the product (think in new ways)

Write `docs/product/01-concept-exploration.md`:

1. **Reframe the problem at least five ways**, e.g. "drift monitor", "known-answer test lab for cloud evidence", "provider-change intelligence feed", "collection validation as a service", "continuous ISO 17025 method-validation evidence", "differential tester between two collection tools", "a public cloud-evidence behaviour changelog". For each: who pays, why now, moat, build effort.
2. **First principles:** What is the minimum a forensic examiner must show to defend a cloud collection? What would make that 10× faster and more convincing?
3. **Learn from analogous fields:** clinical lab proficiency testing and external quality assessment, NIST CFTT, conformance testing (e.g., protocol interoperability labs), chaos engineering, software supply-chain attestations (in-toto, SLSA, Sigstore), financial reconciliation.
4. **Moat thinking:** accumulated reference corpus, provider-change history and failure signatures across tools. How to build this data asset from day one (e.g., a public free drift changelog as marketing plus a paid detailed feed).
5. **Wedge and expansion:** smallest product that proves value in a 3-month pilot, and the path to a platform (more providers, customer "bring your own export" comparison, vendor certification programme, proficiency tests).

Then write `docs/product/02-PRD.md`:
- Vision, positioning, unique value proposition, non-goals.
- Personas and jobs-to-be-done.
- Core user journeys (Section 11).
- Feature list with priority (Must/Should/Could/Won't for v1).
- Functional requirements with acceptance criteria.
- Non-functional requirements: security, privacy, reliability, determinism, auditability, deployability (SaaS plus customer-run worker), accessibility.
- Success metrics (Section 13).
- Pricing and packaging hypotheses to validate.
- Open questions for customer interviews.

**GATE 1:** Present the recommended product shape and v1 scope. Wait for approval.

---

## 6. Phase 2 — Architecture and decisions

Write `docs/architecture/ARCHITECTURE.md` (Mermaid diagrams) and one ADR per major decision in `docs/decisions/ADR-NNNN-title.md` (context, options, decision, consequences).

### 6.1 Logical architecture (starting proposal — improve it)
1. **Fixture definition language**: a declarative, versioned format (e.g., YAML/JSON with a JSON Schema) that describes ground-truth evidence: messages, threads, edits, deletions and restores, attachments, file versions, reactions, mentions, permissions, sharing, time-zone and daylight-saving edge cases, Unicode, very large items, and **pagination edge cases** (page size −1, exactly, +1, many pages).
2. **Seeder**: creates fixtures in isolated test tenants through official APIs, records exactly what was created (IDs, hashes, timestamps) as the **ground-truth manifest**, and verifies the seed.
3. **Reference collectors**: one per provider and evidence type, using official APIs; configurable "collection recipes" (scope, date range, query, method).
4. **Capture store**: raw API responses and exports stored content-addressed (SHA-256), with request metadata (endpoint, API version, headers, timing, pagination tokens).
5. **Normaliser**: maps provider-specific data into a canonical evidence model while keeping the original raw values.
6. **Reconciliation engine**: compares collected data against ground truth and against previous runs: missing items, extra items, field-level changes, meaning changes (e.g., edited vs original text, deleted flags), timestamp precision, ordering, duplicates, pagination anomalies, throttling side effects.
7. **Drift classifier**: classifies each difference (breaking completeness / meaning change / cosmetic / expected), with severity and an explanation.
8. **Change watcher**: monitors provider changelogs, deprecation notices and machine-readable API descriptions (OpenAPI/discovery documents) and diffs them; links documented changes to observed behaviour changes.
9. **Scheduler/orchestrator**: durable scheduled test campaigns with retries and rate-limit awareness.
10. **Evidence service**: signed run manifests (ground-truth hash, recipe, collector version, API metadata, results, exceptions), Merkle trees for large datasets, trusted timestamps (e.g., RFC 3161), append-only audit log, human-readable validation reports (PDF/HTML) mapped to FSR/ISO 17025/ISO 27041 vocabulary (verified wording only).
11. **Application layer**: API (OpenAPI-documented), web dashboard, CLI, webhooks/alerts (email, Slack/Teams), drift feed (RSS/JSON).
12. **Customer-run worker (later v1 or v2)**: same engine running inside a customer's environment so no data leaves it; optional "bring your own export" comparison of a customer's tool output against the ground truth.

### 6.2 Technology stack (default — justify or replace via ADRs)
- **Core services and workers:** Go (single binaries, good concurrency, easy cross-platform workers) or Rust; decide via ADR.
- **Provider integration and analysis scripts:** Go or Python; keep one main language if possible for a solo founder.
- **Workflow orchestration:** Temporal, or a simpler durable queue (e.g., Postgres-backed) for v1; decide via ADR.
- **Database:** PostgreSQL. **Object storage:** S3-compatible (MinIO locally).
- **Web app:** TypeScript, React, a modern meta-framework or Vite SPA, TanStack Query, a high-quality component system (e.g., shadcn/ui + Radix + Tailwind), data tables, a JSON/diff viewer.
- **Signing:** Sigstore-style or X.509 with keys in a KMS/HSM (cloud KMS for SaaS, file-based or PKCS#11 for self-hosted), RFC 3161 timestamping.
- **Auth:** OIDC/SAML SSO, RBAC, MFA, audit of every user action.
- **Infra:** Docker, infrastructure as code (Terraform/OpenTofu), CI/CD, a single cloud region at first (EU or UK region recommended for data-protection reasons; decide via ADR).
- **Observability:** OpenTelemetry, structured logs, health checks, run-level metrics.

### 6.3 Hardest technical challenges (address early)
1. Getting lawful, stable test tenants per provider within budget.
2. Defining ground truth for things that change by design (server timestamps, IDs, retention) without false alarms.
3. Distinguishing real drift from flakiness (throttling, eventual consistency, indexing delays).
4. Modelling meaning, not just structure (e.g., an edit history silently flattened).
5. Making signed evidence that an independent expert can verify offline.
6. Keeping per-provider maintenance cost low (a clean provider SDK/plugin model).

**GATE 2:** Present architecture, ADRs and the risk-reduction plan.

---

## 7. Phase 3 — Repository foundation

Suggested structure (adapt via ADR):

```
/
├── CLAUDE.md
├── README.md
├── LICENSE                      # proprietary by default — ask founder
├── docs/ (STATUS.md, research/, product/, architecture/, decisions/, legal/, validation/, methodology/, user-guide/)
├── fixtures/                    # fixture definitions + JSON Schema
├── services/
│   ├── api/
│   ├── orchestrator/
│   ├── evidence/                # signing, manifests, reports
│   └── watcher/                 # changelog/API-description monitoring
├── providers/                   # m365/, google/, slack/ — seeders + collectors + normalisers
├── engine/                      # normaliser core, reconciliation, drift classifier
├── apps/web/
├── cli/
├── tests/ (unit, property, integration, e2e)
├── deploy/ (docker, terraform)
├── spikes/                      # throwaway experiments, clearly labelled
└── .github/workflows/
```

Quality bars from day one:
- Formatting and linting enforced in CI; pre-commit hooks; Conventional Commits; semantic versioning; CHANGELOG.
- Unit, property-based and golden-file tests; integration tests against recorded responses; live tests against test tenants on a schedule (never in normal CI).
- Dependency licence check, vulnerability scan, secret scanning in CI.
- Reproducible builds; signed releases; SBOM for EvidenceMesh itself.

---

## 8. Phase 4+ — Build milestones (each ends with a demo and a GATE)

| Milestone | Goal | Acceptance criteria |
|---|---|---|
| **M1 – Fixture language + one provider seeder** | Define fixtures; seed Microsoft 365 mail (or the provider research picks) | Seeds 200+ items incl. edits, deletions, attachments, pagination edges; ground-truth manifest reproducible |
| **M2 – Reference collector + reconciliation** | Collect via official API; reconcile against ground truth | Detects ≥95% of deliberately injected defects (missing, altered, duplicated items) in a seeded defect suite; zero false alarms on 10 clean repeat runs |
| **M3 – Signed evidence** | Signed manifests, trusted timestamps, PDF/HTML validation report | Independent offline verification script confirms signature and hashes; tamper test detects any change |
| **M4 – Scheduler + drift history** | Daily runs, history, drift classification, alerts | 30 days of unattended runs; flaky-vs-real drift logic documented and measured |
| **M5 – Providers 2 and 3** | Google Workspace and Slack (or research-chosen) | Same acceptance as M2 per provider; per-provider effort measured |
| **M6 – Change watcher + drift feed** | Monitor changelogs/API descriptions; link to observed changes; publish a feed | At least one real documented provider change captured and explained |
| **M7 – Web app** | Dashboard, run explorer, diff viewer, reports, SSO/RBAC, billing-ready accounts | Core journeys pass E2E tests; accessibility checks (WCAG 2.2 AA target) |
| **M8 – Pilot-ready release** | Hardening, docs, methodology paper, onboarding | Security review with no critical findings; methodology document reviewed by at least one forensic practitioner |

Later: customer-run worker, "bring your own export" comparison of third-party tools, more providers (Box, Dropbox, Zoom, WhatsApp Business, Atlassian), vendor certification programme, proficiency tests, public benchmark.

---

## 9. Engineering standards

- **Correctness first:** every reconciliation and drift rule has a written specification, examples and tests including negative cases.
- **Explainability:** every finding links to the exact fixture item, request, response and rule.
- **Determinism:** stable ordering, no hidden randomness, versioned rule sets and fixture sets; result hash recorded in the manifest.
- **Security:** threat model (STRIDE) in `docs/architecture/THREAT_MODEL.md`; isolated tenants; least-privilege scopes; secrets in a vault; signed updates; strict input handling.
- **Privacy:** only synthetic data in our tenants; no customer case data stored by default; clear data-flow diagram.
- **Cost control:** respect provider rate limits; budgets and alerts for cloud and tenant costs.
- **Documentation:** API docs, admin guide, user guide, rule catalogue, **methodology document** (what a test proves and what it does not), known-limitations page.

---

## 10. Methodology document (core sales asset)

Create `docs/methodology/METHODOLOGY.md` early and keep it current. It must explain, in language a forensic quality manager and an opposing expert can follow:
- Test design (ground truth, fixtures, edge cases), what is measured and how.
- How drift is classified and how flakiness is handled.
- How signatures, hashes and timestamps can be verified independently.
- Limits: what EvidenceMesh does **not** prove (e.g., it does not test a customer's specific commercial tool in v1; it does not guarantee admissibility).
- Mapping to FSR Code / ISO 17025 / ISO 27041 vocabulary, using verified wording only.

---

## 11. UX and design standards (modern, high-class)

- Calm, dense, fast, keyboard-friendly; dark and light themes; built for experts who must defend results.
- Core journeys:
  1. **Overview:** health per provider and evidence type (green/amber/red), last run, open drift.
  2. **Drift detail:** what changed, since when, which items, raw before/after, linked provider changelog entry, severity, recommended action.
  3. **Run explorer:** every run, recipe, versions, results, download signed manifest.
  4. **Validation pack:** pick provider + period → generate signed report for the customer's validation file.
  5. **Alerts and feed:** subscribe by provider and severity; email, Slack/Teams, webhook, RSS/JSON.
  6. **Admin:** users, SSO, roles, audit log, API keys.
- Create a small design system first (tokens, typography, components) in `docs/product/DESIGN_SYSTEM.md`, and wireframes before screens.

---

## 12. Signed run manifest specification (draft — refine with research)

Each run manifest should contain at minimum: run ID; provider and evidence type; fixture set version and ground-truth hash; collection recipe; collector and engine versions; API endpoints, versions and relevant headers; start/end times; expected vs retrieved counts; list of differences with classification; rule-set version; result hash; signature; trusted timestamp; verification instructions. Formats: signed JSON (machine-readable) and PDF/HTML (human-readable).

---

## 13. Test corpus and success metrics

- **Seeded defect suite:** automatically inject known defects (drop every Nth item, truncate pages, alter edited text, lose attachments, shift time zones, duplicate items) to measure detection.
- Track in `docs/STATUS.md`: detection rate on the defect suite, false-alarm rate on clean runs, run duration, cost per run, providers and evidence types covered, unattended run days, real drift events found.
- Business metrics for pilots: drift events found that customers did not know about, hours of manual validation saved, time to generate a validation pack.

---

## 14. Support the founder's customer validation (in parallel, starting in week 1)

The founder must prove people will pay (target by day 30: at least 3 paid pilots or signed letters of intent at about $500–$1,500/month; at least 20 interviews). Help with:
- `docs/validation/TARGET_LIST.md`: about 60 targets: UK/US/EU/Canada/Australia DFIR consultancies, eDiscovery service firms, and product managers at forensic tool vendors. Roles: Director of Digital Forensics, Forensic Quality Manager, eDiscovery Operations Director, Principal Forensic Examiner, Product Manager for Cloud Collection. Sources: LinkedIn, Forensic Focus, conference speaker/exhibitor lists (e.g., Magnet User Summit, Techno Security, DFRWS, Relativity Fest), CREST/ISO 17025 accredited lab lists.
- `docs/validation/OUTREACH.md`: short outreach messages (no hard selling, research-first).
- `docs/validation/INTERVIEW_GUIDE.md`: questions that measure behaviour: last time a provider change broke a collection, how it was found, time to diagnose, re-collection, deadline impact, current validation method and hours per provider/release, who owns it, budget, value of signed independent evidence, price reaction at $500/$1,500/$3,000 per month.
- `docs/validation/DRIFT_REPORT_001.md`: a first public "Cloud Evidence Drift Report" from early spike data and documented provider limits, to use as outreach content.
- `docs/validation/PILOT_OFFER.md`: 3-month pilot: weekly drift report + signed validation pack.
- `docs/validation/GO_NO_GO.md`: GO = ≥3 paid pilots/LOIs and ≥1 real drift case observed in our tenants. NO-GO = buyers say "our vendor handles it" / "NIST/PDS is enough", or nobody pays more than $500/month. Record the result.

---

## 15. Exclusions for v1

Testing third-party commercial collection tools (needs their licences), endpoint or mobile acquisition, evidence review or analysis, legal hold, case management, AI summarisation of evidence, undocumented APIs, real case data, on-prem appliance, more than 3 providers.

---

## 16. Session continuity (very important)

Create and maintain:
- **`CLAUDE.md`**: short project summary, ground rules from Section 2, repo map, how to build/test, current phase, links to key docs. Keep it under ~150 lines.
- **`docs/STATUS.md`**: current phase, done, in progress, next steps, open questions for the founder, metrics table, last-updated date.
- **`docs/decisions/`**: one ADR per decision.
- **`docs/research/`**: never delete research; add dated updates.

At the **end of every session**: update STATUS.md, commit, and print a short summary (simple English) of what changed and what is next.
At the **start of every session**: read CLAUDE.md and STATUS.md first, then continue. Do not redo research unless sources are older than 3 months or the founder asks.

---

## 17. Definition of done for v1 (commercially usable)

- Three providers (default: Microsoft 365, Google Workspace, Slack) with about 40 evidence/artefact types covered by fixtures.
- Daily unattended runs with drift detection, classification and alerts; ≥95% detection on the seeded defect suite; documented false-alarm rate.
- Signed, independently verifiable manifests and validation reports.
- Web app with SSO/RBAC, run explorer, drift detail, validation packs; API and CLI; drift feed.
- Methodology document reviewed by at least one forensic practitioner.
- Security review done; signed releases; SBOM for EvidenceMesh.
- At least 3 paying pilot customers, or a documented decision with the founder to change direction.

---

## 18. First session actions (do these now, in order)

1. Create a task list for Phase 0 and Phase 1.
2. Create `CLAUDE.md` and `docs/STATUS.md` skeletons and commit them.
3. Run Phase 0 research topic by topic (4.1 → 4.7). Write each file as you go and commit after each one. Use many searches; follow primary sources; record every source.
4. Draft `docs/validation/TARGET_LIST.md`, `OUTREACH.md` and `INTERVIEW_GUIDE.md` early so the founder can start contacting people this week.
5. Write `docs/research/00-SYNTHESIS.md`.
6. Stop at **GATE 0**: give the founder a concise summary in simple English: what you confirmed, what was wrong in this brief, new ideas, biggest risks, which test tenants to create first and their cost, and your recommended next steps. Wait for approval.
