# EvidenceMesh — 3-month pilot offer (one page)

_Draft 2026-12-15. Prices are hypotheses from brief §3.5 that we are testing. Change this page whenever interviews teach us something._

## The problem we test for
Microsoft 365, Google Workspace and Slack change APIs, limits and export behaviour without asking you. A collection can still "work" while it quietly misses items or changes meaning. Recent public examples:
- Purview exports skip a failed location without listing the items (Microsoft, 2025).
- Vault exports show linked Drive files as of export time (*In re Uber*, N.D. Cal. 2024).
- Slack's 2025 rate limits for new non-Marketplace apps.
- EWS shuts down permanently on 1 April 2027.

The UK FSR Code v2 asks labs to manage the risk of "returning incomplete and/or inaccurate data" (§97.4.1(b)). FSR guidance recommends "ongoing performance testing ... to monitor performance drift" (FSR-G-218 §9.2.1).

## What the pilot is
For 3 months, EvidenceMesh runs **known-answer tests** against **our own synthetic test tenants**, which contain content we planted and documented. We collect through the official provider APIs and export features in scope, compare the results with ground truth, and report what changed.

**You provide nothing sensitive.** No case data, no client tenants, no credentials. We never connect to your systems.

## Deliverables

| # | Deliverable | Frequency |
|---|---|---|
| 1 | **Weekly Drift Report** (PDF + JSON): per provider and evidence type (mail, files and versions, chats and channels, edits, deletions, reactions, attachments and linked files, timestamps and time zones), PASS / **drift detected** / not tested, with links to the changelog item or notice where one exists | Weekly |
| 2 | **Signed validation pack**: test plan, acceptance criteria, ground-truth manifest, raw results, hashes, tool and API versions, signed run manifest (verifiable offline). Structured so your quality team can review it as third-party validation data and verify it against your own end-user requirements. | Monthly + after any drift event |
| 3 | **Drift alert** within 2 working days of detection (email) | Event-driven |
| 4 | **Method mapping note**: which clauses of your validation procedure each test supports (e.g. FSR Code v2 §24.3.1, §24.3.9, §97.4.7–97.4.12; ISO/IEC 17025 method verification). We map; your quality manager decides. | Once, month 1 |
| 5 | **30-minute review call** | Monthly |
| 6 | **Optional:** your scenario request. Add up to 5 test cases you care about (e.g. "Teams edited message with reaction", "Drive file version linked from Gmail"), built in our synthetic tenants. | Month 1–2 |

**Scope limits (v1):** the three providers above, their official APIs and native export features only. We do **not** test third-party commercial collection tools in v1 (that needs their licences), and we do not give legal advice. Our output is **validation evidence and test results**, not a certificate of admissibility or accreditation. Whether and how you use it is your quality team's decision.

## What we need from you
- A named contact (Quality Manager, Technical Manager or Collections lead).
- Your list of evidence types and acceptance criteria that matter, in a 30-minute kickoff.
- Honest feedback at each monthly call, and a short written outcome at the end of month 3.
- Optional: permission to name you as a pilot customer (off by default).

## Success criteria (agreed at kickoff; examples)
1. At least 1 provider-side drift event or documented limitation reported to you, with evidence, that you **did not already know about**. Or, if no drift happens, 12 consecutive weekly reports delivered with no false alarm.
2. Your quality lead says the monthly pack would reduce your own re-verification effort by **≥ X hours per provider per release** (X set by you at kickoff).
3. You could file the pack in your validation/verification library **without reformatting** (yes/no from your quality lead).
4. Reports arrive on time in ≥ 11 of 12 weeks.

## Price options (pilot, per month, 3-month term)

| Option | What's included | Price |
|---|---|---|
| **Drift Watch** | Weekly Drift Report + alerts (1, 3, 5) | **$500 / month** |
| **Validation Pack** | Everything in Drift Watch + monthly signed validation pack + method mapping note (1–5) | **$1,000 / month** |
| **Validation Pack + Scenarios** | Everything + up to 5 custom synthetic scenarios (1–6) | **$1,500 / month** |

- Founding-pilot terms: price held for 12 months if you continue. Cancel at the end of any month after month 1.
- Invoiced monthly in USD or GBP. Payment by bank transfer or card (provider TBD).
- 100% refund of the last month's fee if fewer than 10 of 12 weekly reports are delivered.

---

## Letter of Intent — TEMPLATE

> **TEMPLATE — NOT LEGAL ADVICE. Have a lawyer in your jurisdiction review before use. The founder is based in Pakistan and is contracting internationally; the governing law, tax (e.g. VAT/GST/withholding) and data-protection terms need professional review.**

**Letter of Intent — EvidenceMesh Pilot**

Date: {date}

From: {Customer legal name}, {registered address} ("Customer")
To: {EvidenceMesh legal entity / founder name}, {address} ("EvidenceMesh")

1. **Purpose.** Customer intends to take part in a 3-month pilot of EvidenceMesh's cloud evidence drift monitoring service, as described in the Pilot Offer dated {date} (attached).
2. **Option and fee.** Customer intends to subscribe to the **{Drift Watch / Validation Pack / Validation Pack + Scenarios}** option at **{USD/GBP amount} per month** for 3 months, starting on or about **{start date}**, subject to a definitive agreement.
3. **No customer data.** The parties expect that EvidenceMesh will use only its own synthetic test tenants, and Customer will provide no case data, client data or credentials.
4. **Nature of output.** Customer understands that EvidenceMesh provides test results and validation evidence about provider behaviour in synthetic tenants. It does not certify the admissibility of any evidence, does not provide legal advice, and does not replace Customer's own method validation responsibilities.
5. **Success criteria.** The parties will agree success criteria at kickoff, based on section "Success criteria" of the Pilot Offer.
6. **Non-binding.** This letter expresses intent only and is **not legally binding**, except paragraphs 7 and 8. Either party may withdraw at any time before a definitive agreement is signed.
7. **Confidentiality.** Each party will keep confidential any non-public information received from the other in connection with this letter.
8. **Publicity.** EvidenceMesh will not name Customer publicly without Customer's prior written consent.

Signed for Customer: ____________________  Name/Title: ____________  Date: ______

Signed for EvidenceMesh: ________________  Name/Title: ____________  Date: ______
