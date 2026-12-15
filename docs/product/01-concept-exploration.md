# 01 — Concept exploration (Phase 1)

_Date: 2026-12-15 · Owner: product lead · Status: draft for GATE 1 (delegated, see `docs/decisions/GATE-LOG.md`)_
_Inputs: `EVIDENCEMESH_MASTER_PROMPT.md` §1, §2, §5, §11, §13–§15, §17; `docs/research/00`–`06`; `docs/validation/PILOT_OFFER.md`; `docs/architecture/FIXTURE_LANGUAGE.md`, `RULES.md`; ADR-0004._

**Citation convention.** `(01, S14)` = research file `docs/research/01-…md`, source `[S14]` in that file.
`(06, signal S6)` = row S6 of the "Public failure signals" table in file 06. `ASSUMPTION` = our
hypothesis, not a sourced fact; it must be tested in interviews or pilots. `INFERENCE` = our
reading of a sourced fact. Not legal advice.

---

## 0. What is already decided (inherited, not re-opened here)

| # | Decision | Source |
|---|---|---|
| D1 | We sell **objective, signed, disclosable test evidence** that the customer uses in its own validation: the **Validation Evidence Pack**. We never issue a validation verdict. FSR-G-218 §8.2.1: "A statement from a third party that the method is valid is not an acceptable alternative." | (01, S6); GATE 0 |
| D2 | Lead story: **provider-side change** is not covered by the FSR Code's change-control clauses (97.4.10–12 cover changes the lab makes). SWGDE 18-Q-001 §5.1.2.4 asks for cloud imagers to be tested "At time of use" because "cloud services change often". FSR-G-218 §9.2.1: "Ongoing performance testing is recommended to monitor performance drift". | (01, S2; S14); (06) |
| D3 | Provider order: Microsoft 365 (mail → Teams → OneDrive) → Slack → Google Workspace. | GATE 0 |
| D4 | Customer tiers: service firms (UK accredited DFIR labs, eDiscovery service firms) = core; tool vendors = drift-intelligence feed tier; at-time-of-collection check = v1.x usage feature. | GATE 0 option A + B + C |
| D5 | Every run has a **pre-registered, signed test plan**, a **configuration fingerprint** and **signed retention/hold settings**. Packs verify **offline for 30 years**. The **methodology is public**. | (00) "Implications already applied"; ADR-0004 |

What already exists in code (Go, offline-first): the fixture definition language and expansion,
a deterministic simulated provider, canonical JSON, a Merkle tree, a content-addressed capture
store, a normaliser and **20 reconciliation rules** (`COMP-001…006`, `MEAN-001…006`, `TIME-001/002`,
`CAPT-001`, `ID-001`, `FIELD-001`, `STRUCT-001`, `ORDER-001`, `XPORT-001`) with run verdicts
PASS / WARN / FAIL / INCONCLUSIVE and the suspected → confirmed → resolved / flaky drift states
(`docs/architecture/RULES.md`). The signing design (RFC 8785 JCS, Ed25519 in DSSE envelopes,
RFC 6962-style Merkle, RFC 3161 timestamps) is fixed in ADR-0004.

---

## 1. Reframing the problem (nine framings)

The same engine (seed known data → collect through official paths → reconcile against ground
truth → sign) can be sold as very different products. Each framing below changes the buyer, the
unit of value and the moat.

### Summary scorecard

| # | Framing | Who pays | Why now | Moat | Build effort | Verdict |
|---|---|---|---|---|---|---|
| R1 | Cloud evidence **drift monitor** | Service-firm ops / quality budget | ~1 evidence-relevant provider change every 1–2 months (02) | Longitudinal history | M | **Core engine; not the headline name** |
| R2 | **Known-answer test lab** for cloud evidence | Quality managers (accredited labs) | SWGDE "known dataset" + "at time of use" (01, S14) | Golden-tenant fleet + corpus | M | **Core mechanism; lead with it in methodology** |
| R3 | **Provider-change intelligence feed** | Tool-vendor product teams | Microsoft calls paging/enum/ID changes "backward compatible" (02, M28) | Signed ledger + failure signatures | S (on top of R1) | **Tier 2 (vendor feed)** |
| R4 | **Collection validation evidence as a service** | Accredited labs, eDiscovery firms | FSR-G-218 §8.2.1 forbids verdicts but Code 24.3.1/97.4.7 welcome third-party data (01) | Clause-mapped, disclosable format | M | **Headline offer (Validation Evidence Pack)** |
| R5 | **Continuous ISO 17025 method-validation evidence** | Quality managers | DIG 100 "validation of methods" 83% → 58% (06, signal S16) | Standards mapping + retention | S (packaging of R4) | **Positioning language for UK/EU labs** |
| R6 | **Differential tester** between collection tools | Labs, vendors | ISO 17025 7.2.2.1 Note 2 "comparison of results achieved with other validated methods" (01, S8); CATCH found tools miss OneDrive data (03, S12) | Neutral ground truth | L (needs tool licences) | **Defer to v2 as "Bring your own export"** |
| R7 | **Public cloud-evidence behaviour changelog** | Nobody directly (marketing); sponsors later | No public, dated, test-backed record exists (04) | First-mover dated history | S | **Build now as free marketing layer of R3** |
| R8 | **At-time-of-collection check** | Per case (labs, eDiscovery firms; possibly passed to law-firm clients) | SWGDE §5.1.2.4 "At time of use" (01, S14) | Ledger density + case-file integration | M | **v1.x usage feature** |
| R9 | **Proficiency-testing (PT) scheme** for cloud collection | Accredited labs (PT budgets) | ISO 17025 7.2.2.1 Note 2 lists "interlaboratory comparisons" (01, S8); ISO/IEC 17043 model exists (03, S36) | Accreditation as PT provider (open question) | L | **v2+ exploration** |

### R1 — Drift monitor ("Cloud Evidence Drift Monitor", the brief's working name)
- **Problem statement:** "Did anything change in how M365/Google/Slack return evidence since last week?"
- **Who pays:** eDiscovery operations directors and DFIR practice heads. Budget = operations / tooling.
- **Why now:** 23 verified evidence-relevant changes 2023–2026 across the three providers (02, "Real change examples"); EWS permanent shutdown 2027-04-01 (02, M32); Purview PST exports missing the Top-of-Information-Store folder for ~3 weeks in Mar–Apr 2026 (06, signal S6).
- **Moat:** history that cannot be produced retroactively (see §4).
- **Effort:** M. The engine exists offline; real provider seeders/collectors and a scheduler are the work (M1–M4).
- **Weakness:** "monitoring" invites comparison with $10–100/month API monitors (04, "Pricing signals"). A monitor alone does not speak to the quality manager's library.
- **Verdict:** keep as the **engine and the ops-facing view**. Do not lead pricing or naming with "monitor".

### R2 — Known-answer test lab for cloud evidence
- **Problem statement:** "Prove, against data whose content is known in advance, that this collection path returns all of it with its meaning intact."
- **Who pays:** Forensic Quality Managers; Technical Managers.
- **Why now:** SWGDE 18-Q-001 App. A defines the "Known Dataset" test; §5.1.2.4 asks for "a combination of known dataset (when practical) and empirical observation" for cloud imagers (01, S14). ISO/IEC 27041 defines black-box testing as known inputs vs predicted outputs (01, S10). NIST CFTT CDX covers consumer accounts only and not Teams, Slack, SharePoint, Vault or Purview (01, S17).
- **Moat:** curated fixture corpus (~40 artefact types, 02 "Evidence-type catalogue") and a warm, paid tenant fleet (≈ US$82.50/month for all three providers, 02).
- **Effort:** M.
- **Verdict:** **this is the mechanism we explain in the methodology**. It is the word examiners recognise; it is what separates us from count-reconciliation (Theta Lake, Purview Items.csv) (04, S31; 06, signal S5).

### R3 — Provider-change intelligence feed
- **Problem statement:** "Tell my product team, with evidence, when a provider behaviour change affects collection, before my customers find it."
- **Who pays:** product managers / heads of engineering at collection-tool vendors (Metaspike, Magnet, Relativity, Cellebrite and others; 06 persona P4).
- **Why now:** Microsoft's breaking-change policy treats new enum members, newly introduced paging and ID format changes as "backward compatible" (02, M28). The Slack OpenAPI repo was archived 2024-03-27, so only behaviour tests detect Slack drift (02, S22). The Vault release-notes feed has had no entry since 2020-06-01 while the Vault discovery document kept changing (02, G11, G3).
- **Moat:** signed, dated ledger + failure-signature library + time advantage (we see it the morning it happens).
- **Effort:** S on top of R1 + change watcher (M6).
- **Risk:** vendors may see us as a threat or build in-house (00, risk 2); few buyers.
- **Verdict:** **Tier 2 product.** It turns the main competitive risk ("vendors add it as a feature") into revenue (04, "Implications" 3).

### R4 — Collection validation evidence as a service (the headline)
- **Problem statement:** "Give my quality team third-party test data they can review, adopt and verify against our own end-user requirements, in the format our library and assessor expect."
- **Who pays:** accredited labs' quality budget; eDiscovery firms' defensibility budget.
- **Why now:** FSR Code 24.2.6 encourages external testers to validate "in a comparable manner" and make "the SOP and data available"; 24.3.1–24.3.2 allow data "provided by the manufacturer or another forensic unit or a third party"; 97.4.7 names "testing-house studies" (01). DFSG (Feb 2026): "clearer guidance on adopting validation from other organisations could streamline processes" (06, signal S17).
- **Moat:** clause-tagged, disclosure-ready, offline-verifiable format + independence.
- **Effort:** M (pack generator, templates, report rendering; M3).
- **Verdict:** **Headline offer.** Product noun = **Validation Evidence Pack**. Never "validation as a service", never a "certificate".

### R5 — Continuous ISO/IEC 17025 method-validation evidence
- **Problem statement:** "Keep my method under demonstrable control between formal validations."
- **Hooks:** ISO 17025 7.2.2.2 (influence of changes "shall be determined") and 7.2.1.5 (verification repeated "to the extent necessary" when the method is revised) (01, S8); FSR Code 24.15.1(f) "monitoring mechanisms … to demonstrate that the method remains under satisfactory control" and 24.3.9(a) "quality control indicates that an established method is changing with time" (01).
- **Who pays / why now:** as R4; UK sector validation compliance is falling (06, signal S16).
- **Effort:** S (it is R4's framing plus a monitoring-record export).
- **Verdict:** **use as positioning language** for accredited labs ("evidence of ongoing monitoring for 24.15.1(f)"), not as a separate SKU. Never imply the pack satisfies 17025 on its own.

### R6 — Differential tester between collection tools
- **Problem statement:** "Tool A and tool B both collected the same golden tenant; where do they disagree with ground truth?"
- **Who pays:** labs running dual-tool verification (FSR Code 97.4.2 allows a second tool or manual check; 06 F1); vendors benchmarking.
- **Why now:** CATCH (2022) found commercial tools missed OneDrive data (03, S12); ADARE found undocumented output drift across 25 Autopsy versions (04, S37).
- **Moat:** neutral ground truth; but the method is published research (Godefroid 2020, FSNView; 03).
- **Effort:** L. Testing third-party commercial tools needs their licences and is a v1 exclusion (brief §15).
- **Verdict:** **defer**. Ship the lawful subset in v2 as **"Bring your own export"** (BYO): the customer runs its own licensed tool against a golden tenant and uploads the output; we reconcile against ground truth. Dual-path comparison of two *official* paths (e.g. Graph vs Purview export) is in scope for v1 as a recipe option.

### R7 — Public cloud-evidence behaviour changelog
- **Problem statement:** "Where can anyone see, dated and evidenced, how cloud evidence behaviour changed?"
- **Who pays:** nobody directly. It feeds outreach (the founder has no industry contacts; 00 risk 7) and creates prior art (05, design-around 8).
- **Why now:** no public, test-backed changelog exists (04). The web-platform-tests dashboard shows the model: daily runs, public matrix (03, S44).
- **Moat:** first dated entry wins; it compounds with R3.
- **Effort:** S (a renderer over the drift ledger; the free first issue is `docs/validation/DRIFT_REPORT_001.md`).
- **Risk:** provider ToS on publishing test results (legal open question 12, `docs/legal/OPEN_QUESTIONS.md`).
- **Verdict:** **build now** as the free layer of R3, behind a legal check.

### R8 — At-time-of-collection check
- **Problem statement:** "For this case, collected on this date with this recipe, show that the path behaved correctly at that time."
- **Who pays:** per case — the lab or eDiscovery firm, possibly re-billed to the law-firm client (ASSUMPTION).
- **Why now:** SWGDE 18-Q-001 §5.1.2.4 — frequency "At time of use", tester "Lab" (01, S14). Doing this manually per case is costly; with a daily ledger it becomes a lookup plus an optional on-demand run.
- **Mechanism (new):** **run bracketing**. The customer registers only metadata (provider, evidence types, recipe class, collection window — never case data). We return a signed **Collection-Time Test Record** citing the last passing run before the window, the first run after it, and any confirmed drift in between; optionally an on-demand run within N hours.
- **Effort:** M (registration API, record type, on-demand scheduling).
- **Verdict:** **v1.x usage feature** (D4). It is also the best retention lever against "infrequent pain" churn (00, risk 4).

### R9 — Proficiency-testing scheme for cloud collection
- **Problem statement:** "Show that *our people and our process* collect a blind golden tenant correctly."
- **Who pays:** accredited labs' PT/ILC budget.
- **Why now:** ISO 17025 7.2.2.1 Note 2 lists "interlaboratory comparisons" (01, S8). ISO/IEC 17043:2023 covers assigned values and homogeneity/stability of PT items (03, S36). Whether a cloud-collection PT scheme is accreditable is an open question (03, open question 4).
- **Effort:** L (customer access to our tenants raises ToS questions; scoring design; possible 17043 accreditation).
- **Verdict:** **v2+ exploration**; ask quality managers in interviews.

### What the framings teach us
1. The **unit of value** differs: a *pack* (R4/R5), an *alert* (R1/R3), a *record per case* (R8), a *score* (R9). One engine, one ledger, several outputs.
2. The **buyer with an explicit written duty** is the UK accredited lab (Code §24, §97). The **buyer with the biggest budget** is the tool vendor (R3). The **buyer with the most frequent pain** is the eDiscovery firm (R1/R8). We lead with the duty, monetise breadth with the feed, and create frequency with per-case records.
3. **Everything public that can be public should be** (methodology, changelog headlines), because disclosure law makes secrecy worthless (Code 24.14.4: "'Commercial-in-confidence' does not override disclosure requirements"; 01) and because public history is marketing.

---

## 2. First principles

### 2.1 The minimum an examiner must show to defend a cloud collection

Derived from the clause checklist in (01, "What a validation record must contain") and what an
opposing expert typically probes (01, §6). Seven things, in the order an opposing expert attacks:

| # | Must show | Source of the duty | Typical evidence today | Gap |
|---|---|---|---|---|
| E1 | **Which method, which configuration, which date.** Tool and version, API path, scopes, tenant settings. | FSR 97.4.10 "validated to a specific configuration"; ISO 17025 6.4.13(a) "software and firmware version" (01) | Tool log, case notes | Provider API version, scopes and tenant retention settings are rarely recorded (INFERENCE) |
| E2 | **The method was tested with known data against criteria fixed in advance**, for *this* data source. | FSR 24.8.1 (criteria "in advance"), 24.3.7 (no amending during validation); SWGDE App. A known dataset (01) | One-off in-house validation, vendor statement, CFTT report | CFTT is consumer-only and tied to one build; newest cloud report 2024-11-06 (04, S20) |
| E3 | **The known limitations and false negatives**, disclosed. | FSR 24.12.2(j); 97.4.14(f); FSR-G-218 §5.1.4 "the most common … is likely to be incompleteness" (01) | Vendor docs (e.g. Metaspike "Known Provider Limitations") (04, S4) | Static, hand-maintained, not dated per collection |
| E4 | **The method was still behaving as tested at time of use.** | SWGDE §5.1.2.4 "At time of use"; FSR 24.15.1(f); FSR-G-218 §9.2.1 (01, 06) | Nothing, or an ad-hoc seed test | **The uncovered gap** — provider-side change between validations |
| E5 | **This collection is complete relative to its scope.** | SWGDE 23-F-004 §11 "Verify the acquisition has acquired … all of the expected data" (01, S15) | Count reconciliation (Purview Items.csv, Vault counts) | Purview omits failed locations silently (06, signal S5); provider grades its own homework (04) |
| E6 | **Integrity of what was collected** (hashes, verification means). | ISO 27037 "digital evidence copy" includes "verification means" (01, S11); FRE 902(14) hash note (01, S23) | Tool hashes, Vault MD5 | Mostly solved by tools; not our differentiator (04, "Implications" 6) |
| E7 | **A known or potential error rate.** | FRE 702 (2023 note) "known or potential rate of error"; SWGDE 12-Q-001 "systematic" errors (01, S24, S13) | Rarely available | No longitudinal per-artefact failure data exists (INFERENCE) |

E1–E5 and E7 are where EvidenceMesh supplies **inputs**. The *decision* that the method is fit
for purpose (24.3.8 j, the 24.13 statement, ISO 17025 7.2.2.4 e) is always the customer's.

### 2.2 What would make this 10× faster and more convincing

| Lever | Today (INFERENCE from 01/06) | With EvidenceMesh | Faster / more convincing because |
|---|---|---|---|
| L1 Known dataset ready-made | Examiner builds test mailbox, plants items by hand | Versioned fixture sets with lifecycle (edit, delete, react, version) and edge generators (page edges, Unicode, DST) (`FIXTURE_LANGUAGE.md`) | Zero setup; covers stress data FSR-G-218 §7.4.4(b) asks for (01) |
| L2 Continuous instead of on-demand | Seed test only for high-stakes matters (04, "Substitutes" 1) | Daily runs; E4 becomes a lookup | "At time of use" costs seconds, not hours |
| L3 Pre-registered criteria | Criteria often written after testing (ASSUMPTION) | Plan signed + RFC 3161 timestamped *before* the run; verifier checks the order | Directly answers 24.8.1 and 24.3.7; impossible to argue the goalposts moved |
| L4 Clause-tagged pack | Quality manager re-formats into the library | Fields tagged to FSR 24.12.2 a–m, ISO 17025 7.2.2.4 a–e, SWGDE §6 | Filed "without reformatting" (pilot success criterion 3, `PILOT_OFFER.md`) |
| L5 Change → impact assessment | Provider change noticed late or never (06 F1) | Each confirmed drift produces a structured change event pre-filled into a 24.9.18 / 97.4.11 impact-assessment template | Turns provider drift into the Code's own change-control language (01, "Implications" 5) |
| L6 Offline verification | "Trust our PDF" | `emverify` + a documented OpenSSL procedure; keys published; works without us for 30 years (ADR-0004; Code 24.10.1) | An opposing expert can check it alone — independence made testable |
| L7 Longitudinal error data | None | Per-artefact pass history and failure frequencies across runs | Supplies E7 without pretending software errors are random (SWGDE 12-Q-001; 01) |
| L8 Bracketing | None | Collection-Time Test Record (R8) | Evidence *for this case* without touching case data |

**The 10× claim to test in interviews (ASSUMPTION):** today's per-provider-per-release
re-verification takes an examiner days (interview Q9 measures this); our target is that a quality
manager can assemble E1–E5 + E7 for a provider/period in **under 30 minutes**, mostly review time.

### 2.3 What EvidenceMesh does *not* prove (must be stated in every pack)
- It tests **our synthetic tenants**, not the customer's tenant. Transfer to the customer's case rests on the **configuration fingerprint** match (same API path, scopes, plan tier, retention settings), which the customer must assess.
- In v1 it tests **official provider APIs and native exports** with our reference collectors, not the customer's commercial tool (brief §15).
- 100% acceptance criteria are defensible only because the tenant is a purpose-built dataset (FSR-G-218 §7.3.3; 01).
- It makes **no statement of validity and no admissibility claim**.

---

## 3. Learning from analogous fields

Each row names the **specific mechanism** we borrow and the product feature that implements it
(feature IDs refer to `02-PRD.md`).

| Field | What it does (sourced) | Mechanism borrowed | Our feature |
|---|---|---|---|
| **Clinical EQA / proficiency testing — ISO/IEC 17043:2023** | PT providers determine **assigned values** with uncertainty and assess **homogeneity and stability** of PT items (TOC 7.2.3, 7.3.2) (03, S36) | (a) Each fixture item and field has an assigned value with an expectation mode (`exact`, `normalized`, `tolerance`, `captured`…). (b) **Stability check:** before a drift is confirmed, re-verify that the golden tenant still holds the fixture via an independent read path, so we never blame the provider for our own tenant drifting. (c) Rounds → v2 PT scheme (R9). | F-FIX-03, F-DRF-04, F-PT (Won't v1) |
| **CLIA proficiency testing (42 CFR 493.801)** | PT samples tested "in the same manner as it tests patient specimens"; signed attestation by analyst and director; records retained 2 years (03, S37) | (a) "Test like casework": recipes mirror real collection parameters (scope, date range, page size, query). (b) Pack includes a customer **reviewer attestation slot** (analyst + quality manager) the customer signs. | F-REC-02, F-EVD-09 |
| **NIST CFTT** | Requirements → test assertions → test cases with expected results; CDX-CA-04 "The tool presents acquired data accurately and completely"; report template "Except for the following anomalies, the tool acquired and reported all supported…" (01, S17; 06 F1) | (a) Stable **assertion IDs** traceable to requirements, cross-referenced to CDX assertions where they match. (b) Anomaly-list report style examiners already know. (c) Version-specific results — but continuous. | F-EVD-04, F-EVD-06 |
| **Conformance-test programmes (OpenID Foundation)** | Free, open conformance suite; implementers self-certify, then may use a mark; fee schedule (03, S43) | Open test definitions + paid, signed results. For vendors: a **Conformance Programme** that publishes "tested against suite vX on date Y" results — never "certified" (wording rule). | F-VCP (v2) |
| **Chaos engineering** (general engineering practice; not covered in the research files) | Deliberately inject faults to prove that monitoring detects them, against a stated steady state | **Seeded defect suite** (brief §13): drop every Nth item, truncate pages, alter edited text, lose attachments, shift time zones, duplicate items — run continuously to measure our own detection rate (≥95%) and publish it. Also **canary fixtures**: tiny fixtures run more often than the full suite. | F-ENG-06, F-DRF-06 |
| **Software supply chain — in-toto / SLSA** | in-toto Statement = `subject` digests + typed `predicate`; SLSA provenance records `buildDefinition`, `resolvedDependencies`, `builder.id` (03, S38, S39) | Run manifest as an attestation: subject = digests of outputs; predicate = fixture set hash, recipe, collector version, API versions, rule-set version, results. DSSE envelope (ADR-0004). The **configuration fingerprint** mirrors `resolvedDependencies`. | F-EVD-01…03 |
| **Sigstore Rekor / Certificate Transparency (RFC 9162)** | Append-only Merkle logs; inclusion and consistency proofs; monitors watch for entries (03, S40, S42) | **"We did not hide a failed run."** Optional publication of each manifest hash to a transparency log; consistency proofs show the ledger is append-only. Design-around note: use an existing log, no home-grown periodic chain (05, design-around 1). | F-EVD-08 (Could in v1) |
| **RFC 3161 trusted timestamping** | TSA signs a hash with `genTime`; the TSA does "not examine the imprint" (03, S41) | Timestamp the **pre-registered plan** and the **run manifest** separately, so plan-before-run ordering is provable offline. | F-EVD-02 |
| **Financial reconciliation (EMIR trade repositories)** | Pairing and matching both sides; DTCC's repository silently excluded a class of trades "since inception" (~100 million trades, found after about two years) (03, S46) | (a) **Pair-and-match with break categories** (missing, extra, duplicate, field mismatch) → our COMP/MEAN rules. (b) **Break ageing:** a confirmed drift has an open-since date and age. (c) The cautionary tale for sales: a regulated pipeline "worked" while silently dropping a class of records. | F-ENG-02, F-DRF-03 |
| **web-platform-tests dashboard (wpt.fyi)** | Runs WPT in major browsers "daily" with a public results dashboard (03, S44) | **Public provider × evidence-type matrix**, updated daily, as free marketing and as the vendor feed's front page. | F-FEED-01 |
| **ISO 17025 interlaboratory comparison** | "comparison of results achieved with other validated methods" and "interlaboratory comparisons" as validation techniques (01, S8, 7.2.2.1 Note 2) | Dual-official-path recipes in v1 (Graph vs Purview export); BYO export in v2. | F-REC-04, F-BYO (v2) |

---

## 4. Moat thinking

Disclosure law means **the method cannot be the moat**: the library "may be disclosable" and
commercial-in-confidence does not protect it (Code 24.14.4); FSR-G-201 §6.4.5: "'secret science'
is not in the interests of transparent justice" (01, S7). Open research (FOREST, Puma, ADARE,
AutoDFBench) is commoditising the technique (04, risk 6). The moat must therefore be
**operations, history, independence and relationships** (04, "Moat summary").

### 4.1 The longitudinal signed drift ledger (cannot be backfilled)
- Every run produces a manifest timestamped by an external RFC 3161 TSA. A run that did not happen in March 2027 cannot be produced in 2028. **History is a function of when we started recording**, so the ledger clock should start as early as possible — on a paid M365 tenant at M2, before the product is "finished" (00, risk 2 mitigation).
- Optional transparency-log anchoring makes deletion of unfavourable runs detectable (§3).
- The ledger is what makes R3, R7 and R8 possible. A late competitor can copy the code, not the dated observations.
- **Asset metric:** ledger depth = run-days × provider × evidence type, with continuity (gaps are shown, never hidden).

### 4.2 The failure-signature library
- A **finding signature** = `(rule ID, fixture set, item key or field path)` (`RULES.md`). Every confirmed drift event stores its signature set, raw before/after captures, linked provider changelog entry and the minimal reproducing fixture.
- Over time this becomes a **catalogue of how cloud evidence fails**: e.g. "Graph delta with `$filter` stops at 5,000" (02, M3), "Teams chat delta returns 8 months" (02, M18), "Purview omits failed locations" (06, signal S5). Each entry is tagged with the SWGDE/FSR error category (Incompleteness, Existence, Alteration, Association, Corruption, Misinterpretation) (00, "Implications").
- The **known-limitations registry** (rule class `expected`) is the public, versioned subset: documented limits that are expected and disclosed, not alarms.
- Value to vendors: a regression suite they cannot assemble cheaply; value to labs: an E3 limitations list dated per provider.

### 4.3 Public free changelog + paid detailed feed
| Layer | Audience | Content | Timing | Price |
|---|---|---|---|---|
| **Public changelog** (R7) | Everyone; outreach | Date, provider, evidence type, one-line description, severity, error category, link to provider notice | Published after confirmation; delay to be decided (ASSUMPTION: 7–14 days to protect the paid feed) | Free |
| **Detailed feed** (R3) | Vendor PMs, service firms | Signatures, raw before/after, reproduction fixture, recipe, affected API path and scopes, signed run manifests, watcher linkage | Real time on confirmation (and "suspected" for vendors who opt in) | Vendor tier |
| **Validation Evidence Pack** (R4) | Quality managers | Clause-tagged, signed pack for a provider/period | Monthly + after each drift | Service-firm tiers |

**Constraint:** the public delay must never apply to information a customer needs for disclosure
in proceedings; packs and the methodology stay fully releasable. Legal check needed on
publishing provider behaviour (`docs/legal/OPEN_QUESTIONS.md` #12).

### 4.4 Other compounding assets
- **Golden-tenant fleet** across plan tiers (Business Basic vs Premium/E5 retention; Slack Pro vs Business+ vs Enterprise; Google Starter vs Plus with Vault) — each tier changes what evidence exists (02 "Implications" 5). Kept warm, paid, ToS-checked.
- **Independence**, documented: separation of test design, ground truth and collector; recorded designer vs reviewer (Code 24.11; 01 "Implications" 11). A vendor cannot credibly do this for itself (04, risk 1).
- **Relationships:** vendors as feed customers rather than competitors; later PDS/FCN as partners for a cloud ground-truth module (04, "Implications" 4).
- **Own prior art:** publishing the methodology and changelog early creates dated prior art; the founder decides first whether to file anything, because publication destroys novelty outside the US (05, design-around 8).

---

## 5. Wedge and expansion

### 5.1 The wedge
**"M365 Drift Watch + Validation Evidence Pack" for UK accredited DFIR labs and eDiscovery
service firms**, built entirely on our synthetic tenants, delivered weekly, with no customer data
and no customer credentials.

Why this wedge:
- M365 is the largest market and carries the live dated hooks: EWS shutdown 2027-04-01, classic eDiscovery retirement, Purview PST regression (02, M32, M26; 06, signal S6).
- The UK lab has a written duty that names the risk (97.4.1(b) "returning incomplete and/or inaccurate data") (06). The eDiscovery firm has court cases (*Red Wolf*, *In re Uber*) (06, signals S1, S2).
- No integration with the customer → short security review, fast start (ASSUMPTION).
- Pilot pricing $500–1,500/month is far below the UK validation contract sizes (PDS validation award ~£151k for ~3 months, snippet-only, 04) but above a Metaspike perpetual licence ($1,699, 04, S1), so it must be framed as **QA/accreditation cost**, not tooling (04, "Implications" 8).

### 5.2 Three-month pilot definition
Aligned with `docs/validation/PILOT_OFFER.md`; this section adds the product scope.

| Item | Definition |
|---|---|
| Customer | 1 named quality or collections lead; 3 pilots targeted (GO criterion, `GO_NO_GO.md`) |
| Providers / evidence types | Month 1: M365 **mail** (messages, folders/moves, drafts, deletions incl. Recoverable Items, file/item/reference attachments, MIME round-trip, delta `$filter` 5,000 probe, `$search` 275/1,000 probe) (02 catalogue #1–10). Month 2: **Teams** chat/channel (edits, soft-deletes at day 1 and 22, reactions incl. custom emoji, hosted content, system messages) (#15–21). Month 3: **OneDrive** (versions, renames/moves, deletes, version trimming) (#11–14). Slack and Google offered as "preview" only if M5 lands early. |
| Cadence | Daily runs; weekly Drift Report (PDF + JSON); signed pack monthly and after any confirmed drift; email alert within 2 working days of confirmation |
| Customer inputs | 30-minute kickoff: their evidence types, acceptance criteria and end-user requirements (fed into the pre-registered plan); up to 5 custom scenarios (top option) |
| Delivery mode | **Concierge**: CLI + generated HTML/PDF packs, emailed; the web app is not required (it lands at M7) |
| Success criteria | ≥1 drift event or documented limitation the customer did not know, **or** 12 clean weeks with zero false alarms; pack filed "without reformatting"; measured hours saved per provider per release ≥ X (customer sets X); ≥11/12 reports on time (`PILOT_OFFER.md`) |
| Product proof we need | ≥95% detection on the seeded defect suite; 0 false alarms in 10 clean runs; 30 unattended days (brief §8 M2/M4) |
| Exit | Written outcome at month 3 → convert to a service-firm tier or record NO-GO reason by segment |

### 5.3 Expansion path to a platform

```
Stage 0  (now → M4)   Public Drift Report + concierge pilots on M365 mail; ledger clock starts
Stage 1  (M5 → M8)    3 providers (M365 full → Slack → Google), change watcher, public changelog,
                      web app, API/CLI, alerts, SSO/RBAC  = v1 (brief §17)
Stage 2  (v1.x)       At-time-of-collection checks (run bracketing, usage-priced)
                      Vendor drift-intelligence feed (detailed, real-time)
                      Configuration-fingerprint matching ("how close is my setup to a tested one?")
Stage 3  (v2)         Customer-run worker (engine inside the customer's environment, same signing)
                      Bring-your-own-export comparison (customer's licensed tool vs ground truth)
                      Vendor Conformance Programme (published, dated suite results — no "certified")
                      Proficiency-testing rounds (ISO/IEC 17043-style; accreditation TBD)
Stage 4               More providers: Box, Dropbox, Zoom, WhatsApp Business, Atlassian (brief §8)
                      Slack Discovery API and Purview eDiscovery exports at Enterprise tiers via design partners
```

Ordering logic: each stage reuses the ledger and engine; Stage 2 needs ledger density (daily
runs), Stage 3 needs trust and customer environments, Stage 4 needs per-provider effort data from M5.

---

## 6. Recommended product shape

**EvidenceMesh is an independent known-answer test service for cloud evidence collection. It
runs daily against synthetic golden tenants, records a signed drift ledger, and turns that ledger
into three outputs: Validation Evidence Packs for quality files, a drift feed for teams and tool
vendors, and (v1.x) per-case Collection-Time Test Records.**

- **Headline offer:** Validation Evidence Pack (R4) with "continuous ISO 17025 / FSR method-monitoring evidence" (R5) as the language for UK/EU labs. Mechanism explained as known-answer testing (R2).
- **Engine and ops view:** drift monitor (R1). It is not the product name and not the price anchor.
- **Free layer:** public cloud-evidence behaviour changelog and daily provider × evidence-type matrix (R7).
- **Tier 2:** provider-change intelligence feed for tool vendors (R3).
- **v1.x:** at-time-of-collection check via run bracketing (R8).
- **v2+:** BYO export comparison (lawful slice of R6), vendor conformance programme, proficiency tests (R9), customer-run worker, more providers.
- **Non-negotiables:** synthetic data only; official APIs only; deterministic rules decide every result; pre-registered signed plan before every run; configuration fingerprint and retention settings in every manifest; offline verification for 30 years; public methodology; no validity statements, no admissibility claims.

**v1 scope (brief §17, re-cut):** M365 (mail, Teams, OneDrive), Slack (Web API + workspace
export; Discovery API only via a design partner) and Google Workspace (Gmail, Drive revisions,
Vault) — about 40 evidence types; daily unattended runs; drift classification with flakiness
handling; change watcher; signed manifests and packs; web app (overview, drift detail, run
explorer, packs, alerts and feed, admin); API, CLI and `emverify`; public changelog.
