# 00 — Research synthesis (Phase 0)

_Date: 2026-12-15 · Inputs: `01`–`06` research files, `docs/validation/*` · Status: GATE 0 (delegated, see GATE-LOG)_

## In one paragraph
The problem is real, recognised by regulators and researchers, and unsolved as a product. The UK
regulator's own guidance recommends "ongoing performance testing … to monitor performance drift"
(FSR-G-218 §9.2.1), SWGDE says cloud imagers should be tested "at time of use" because "cloud
services change often" (18-Q-001 v2.1 §5.1.2.4), and the 2026 Interpol review calls for "regression
testing of acquisition tools" and "adapter maintenance schedules". Providers ship an
evidence-relevant change roughly every 1–2 months across M365, Google and Slack, several of them
*silent* (caps, truncation, retention) and some explicitly classed as "backward compatible" by the
provider. Nobody sells continuous, independent, known-answer testing. **But** a UK regulator rule
changes our positioning: a third party's statement that a method is valid "is not an acceptable
alternative" (FSR-G-218 §8.2.1). EvidenceMesh must therefore sell **objective, signed, disclosable
test evidence that the customer uses in their own validation** — not a validation verdict.

## Top 15 insights
1. **Sell evidence, not verdicts.** FSR-G-218 §8.2.1 rejects third-party validity statements; Code
   24.9.15 / 97.4.7 welcome external test data the unit reviews. Product output = *Validation
   Evidence Pack* + customer-completed impact-assessment template. (01)
2. **"At time of use" is the killer requirement.** SWGDE 18-Q-001 §5.1.2.4 asks labs to test cloud
   imagers at time of use — manually that is expensive; continuous monitoring makes it cheap. Offer an
   "at-time-of-collection" check attached to the case file. (01)
3. **Provider-side change is the uncovered gap in the FSR Code.** 97.4.10–12 cover tool patches and
   configuration changes the *lab* makes; nothing covers the *cloud service* changing under an
   unchanged tool. (01)
4. **Silent truncation is documented by the providers themselves**: Graph delta+`$filter` ≤ 5,000
   messages; Teams chat delta ≤ 8 months; Drive revision lists "might be incomplete"; Graph `$search`
   caps (275 per subfolder per Metaspike vs 1,000 per Microsoft — conflicting, test it). (02)
5. **"Backward compatible" ≠ evidence-safe.** Microsoft's breaking-change policy counts new enum
   values, newly introduced paging and ID format changes as non-breaking. Changelog watching alone
   misses drift; behaviour testing is required. (02)
6. **Retention configuration is part of ground truth.** Edits/deletes in Teams, Slack, Vault only
   exist if retention/holds are set; each run must sign the tenant's retention/hold settings. (02)
7. **Slack has no maintained schema** (OpenAPI repo archived 2024-03-27) → only behaviour tests can
   detect Slack drift. Collector must be an *internal app* per workspace (2025-05-29 rate limits). (02)
8. **Cheap lawful tenants exist (~US$82.50/month all three)**; free dev sandboxes forbid production
   monitoring (M365 developer terms; Slack Developer Program Agreement). Slack Discovery API needs
   Enterprise or partner status — the biggest coverage gap. (02)
9. **Real failure signals exist**: Purview PST exports missing folders/mail for ~3 weeks
   (Mar–Apr 2026, fixed after a ticket); Purview silently omitting failed locations from Items.csv;
   *In re Uber* (2024) Vault exports changing linked-document meaning; *Red Wolf* (2022) incomplete
   Slack search → default judgment; Dutch government audit (2026-07-06) finding no end-to-end
   completeness check on an M365 backup. (04, 06)
10. **UK validation compliance is falling**: "validation of methods" in DIG 100 fell 83% → 58%
    (FSR Annual Report 2024–25); DFSG (Feb 2026) wants to "adopt validation from other organisations".
    Shared, reusable evidence is wanted. (06)
11. **Competition: Low for the exact offer, Medium with substitutes.** Nobody combines continuous +
    known-answer + cross-provider + independent + signed. Closest: Metaspike (self-checks, published
    limitations), Magnet (budget/lock-in), Theta Lake/Global Relay (continuous count reconciliation in
    FS archiving). NIST CFTT cloud reports are consumer-account only and the newest is 2024-11-06. (04)
12. **Prior art validates the thesis but leaves the product gap.** FOREST (real, 2026) tracks
    *undocumented* endpoint schemas from captured traffic — no ground truth, no completeness, no
    signing, no Google/Slack. ADARE found undocumented output drift across 25 Autopsy versions. (03)
13. **Disclosure and 30-year retention shape the evidence format.** Validation libraries "may be
    disclosable" and commercial-in-confidence doesn't override that (Code 24.14.4); report summaries
    are kept 30 years after last use (24.10.1). Methodology must be public; packs must verify offline
    without us. (01)
14. **Pre-registration matters.** Acceptance criteria must be set in advance (24.8.1); amending a
    method during validation invalidates it (24.3.7). Sign and timestamp the test plan *before* each
    run. (01)
15. **No patent blocker found**; one medium–high item (US8510566B1, time-stamping commitments) needs
    a status check by an attorney; design-arounds recorded (self-contained per-run Merkle manifest +
    RFC 3161, no ledger, report-only reconciliation, no ML verdicts). (05)

## What changed versus the brief
| Brief said | Research found | Action |
|---|---|---|
| Product issues "signed validation evidence" | Third-party validity statements are not acceptable to FSR (G-218 §8.2.1) | Output renamed **Validation Evidence Pack**; never "validated"/"certified"/"FSR-compliant" |
| FSR §97 clause | Real: "97. Digital forensics"; key clauses 97.4.1(b), 97.4.10–12, 24.9.18–19 | Map report fields to clause numbers |
| "Consultation response Annex B" lists cloud exclusions | That Annex B is in the **v1 (2023)** consultation report; v2's Annex B is a change list | Cite the Code itself: 70.5.1 (i)(l)(m) |
| FSR-REP-0004 §4.8.35 cloud exclusion | Exists but does not mention cloud | Removed from claims |
| SWGDE "Recommended Guidelines for Validation Testing" | Archived (2014); current is 18-Q-001 v2.1 | Cite 18-Q-001 |
| ISO 27041 "requires" | It is guidance; clause text paywalled | Say "recommends"; buy the standard before quoting |
| Met Police £450k Magnet order | Partially verified via Find a Tender snippets; support award £6.978m verified | Founder to record notice IDs |
| Optic as an active contract tool | Archived Jan 2026 (Atlassian) | Updated in 04 |
| Roussev "API-based evidence acquisition…" title | Conflation of two 2016 papers | Corrected in 03 |
| Metaspike 275-item Graph search cap | Metaspike claim; Microsoft docs say 1,000 for `$search` | Make it a fixture: settle it empirically |

## Biggest risks
1. **"Our vendor / NIST / PDS validates it"** — free substitutes. Mitigation: lead with *provider*
   change (not tool change), dated drift ledger, at-time-of-use checks.
2. **Vendors add it as a feature** (Metaspike, Magnet, Relativity). Mitigation: sell the drift feed
   *to* vendors; independence is the moat; start recording signed history now (cannot be backfilled).
3. **Terms of service**: production monitoring in sandboxes is forbidden → paid tenants from day one;
   13 open ToS questions in `docs/legal/OPEN_QUESTIONS.md`.
4. **Infrequent pain** → subscription churn. Mitigation: ~1–2 evidence-relevant changes/month observed;
   tie price to accreditation/QA budgets; per-case at-time-of-use checks as usage revenue.
5. **Scope**: UK FSR covers criminal work in England & Wales and excludes some cloud acquisitions;
   civil eDiscovery driver is defensibility. Two different sales stories.
6. **Slack Discovery API access** needs Enterprise/partner status.
7. **Founder distance from market** (no contacts). Mitigation: research-first outreach with real drift
   report content; 66 named target organisations ready.

## Unknowns only customer interviews can answer
- How often a provider change has *actually* broken a collection for them, and how they found out.
- Whether quality managers would put third-party test evidence into their validation library.
- Who pays (quality/accreditation budget vs eDiscovery ops vs tool vendor product team) and how much.
- Per-provider vs per-collector pricing; value of at-time-of-collection checks per case.
- Whether vendors would buy a drift feed or see it as a threat.
- Slack Enterprise access via a design partner.

## Recommended first test tenants (founder action — needs payment card; agents cannot do this)
| Order | Tenant | Plan | Cost/month (annual) | Why first |
|---|---|---|---|---|
| 1 | Microsoft 365 | 3 × Business Basic | ≈ US$21 | Largest market; mail + OneDrive + Teams; EWS shutdown & Purview changes are live hooks |
| 2 | Slack | 2 × Pro (internal app collector) | ≈ US$17.50 | Behaviour-only drift; edit/delete semantics; cheapest |
| 3 | Google Workspace | 2 × Business Plus (Vault) | ≈ US$44 | Vault + Drive revisions; quota changes 2026–27 |
| — | Total | | **≈ US$82.50** | Sources and caveats in `02-provider-apis.md` |

## Implications already applied to the build
- Rule catalogue gains an **error-taxonomy column** (Incompleteness / Existence / Alteration /
  Association / Corruption / Misinterpretation) — SWGDE/FSR vocabulary.
- Manifest gains a **pre-registered, signed test plan** (hash + timestamp before execution), a
  **configuration fingerprint** and **tenant retention/hold settings**.
- Evidence format designed for **offline, 30-year verification** (ADR-0004).
- Fixture backlog includes **silent-cap probes** (5,000 / 1,000 / 275 / 8 months / 21 days).
