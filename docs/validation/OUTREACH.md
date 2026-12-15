# Outreach kit — research-first, no hard selling

_Created 2026-12-15. For the founder. Replace `{…}` placeholders. Keep every message honest: we are early, we are researching, and we offer a free drift report built on **our own synthetic test tenants**. We never ask for case data._

**Wording rules (brief §2.6):** say "validation evidence", "drift detected", "test results". Never say "court-approved", "guaranteed admissible", "certified", "UKAS-approved" or "FSR-compliant product". Do not claim customers, partners or results we do not have.

**Personalisation hooks (pick one true, checkable fact per message):**
- UK accredited labs: FSR Code v2 §97.4.10 ("any changes in any of the constituent parts ... could invalidate the validation"). FSR-G-218 §9.2.1 ("Ongoing performance testing is recommended to monitor performance drift").
- M365 users: EWS disabled by default from 1 Oct 2026, permanently off 1 Apr 2027. Purview exports skip failed locations without an item list (Microsoft Q&A, Sept 2025).
- Slack collectors: 29 May 2025 rate-limit change (1 req/min, 15 objects for new non-Marketplace installs).
- Google Workspace: Vault exports show a hyperlinked Drive file as of export time, not send time (*In re Uber*, N.D. Cal. 2024).
- Their own public content: a blog post, talk or documentation page they published. Quote the title only and link to it.

---

## 1. LinkedIn connection note (≤ 300 characters)

**Variant A — UK accredited lab (Quality / Technical Manager)**
> Hi {First name}. I'm researching how 17025 labs re-verify cloud collection methods when Microsoft/Google/Slack change their APIs (e.g. EWS ends Apr 2027). Not selling. Would value 20 min of your experience. Happy to share a free drift report in return.

(All three variants are 210–250 characters with a 9-letter first name. Count again after you personalise. Our limit is 300. LinkedIn may set a lower limit or a monthly cap on personalised notes for free accounts (UNVERIFIED), so check the counter in the app and trim if needed.)

**Variant B — eDiscovery collections lead**
> Hi {First name}. I'm studying silent gaps in M365/Workspace/Slack collections after provider changes (e.g. Purview skipping failed locations). Early-stage, not selling. Could I ask about your experience? Free drift report in return.

**Variant C — tool vendor PM**
> Hi {First name}. I run synthetic M365/Workspace/Slack test tenants and track API changes that affect collection completeness. Early research. Would a short chat on how {Company} tracks provider drift be possible?

## 2. LinkedIn follow-up (after they accept)

> Thanks for connecting, {First name}.
>
> Context: I'm a solo engineer building EvidenceMesh. It runs known-answer tests against our own synthetic Microsoft 365, Google Workspace and Slack tenants every week. When a provider change makes a collection miss items or change meaning (edits, deletions, linked-file versions, timestamps), it records "drift detected" with evidence.
>
> It's early. I'm trying to learn whether this matters in practice before I build more. Three questions, if you have a moment:
> 1. When did a provider change last affect one of your cloud collections, and how did you find out?
> 2. How do you re-verify a cloud method today after a tool or provider update?
> 3. Would a weekly drift report from independent test tenants be useful, or noise?
>
> If a 20-minute call is easier, here's a link: {calendar link}. Either way I'll send you our first public drift report when it's out.
>
> {Name}

## 3. Cold email (first touch)

**Subject options (accurate, not clickbait):**
- "Question about re-verifying cloud collection methods at {Company}"
- "EWS shutdown (Apr 2027) and your M365 collection method — research question"
- "20 minutes on Slack/Workspace collection completeness?"

**Body:**
> Hi {First name},
>
> I'm {Name}, a software engineer researching one specific problem: cloud collections that still "work" after Microsoft, Google or Slack change something, but quietly miss items or change meaning.
>
> Two public examples:
> - Microsoft confirmed in 2025 that if a Purview export location fails, its items are simply absent from Items.csv, with no item-level failure list.
> - A 2024 US court order (*In re Uber*) described Vault exports showing linked Drive documents as they stood at export time, not when the message was sent.
>
> {One line tied to them, e.g. "Because {Company} is UKAS-accredited for digital forensics, I'd guess FSR Code §97.4.10–12 makes every such change a re-verification question for you." / "I saw your post on {topic}."}
>
> I'm building a service that tests this continuously on our own synthetic tenants (never client data). It produces a weekly drift report and signed validation evidence that a lab could review and adopt as third-party validation data. It's early, and I'm not selling anything today. I'd value 20 minutes of your experience: how you validate cloud methods now, and whether this would help or just add noise.
>
> In return I'll send you our first drift report, free.
>
> Would {two specific slots, their time zone} work?
>
> {Name}
> {Role}, EvidenceMesh
> {Postal business address — required by CAN-SPAM for commercial email}
> If you'd prefer not to hear from me again, just reply "no thanks" and I won't contact you again.

## 4. Follow-up email (5–7 working days later, same thread)

> Hi {First name}, a quick follow-up in case this got buried.
>
> One concrete thing I can share now: {one new verified fact, e.g. "Slack moved conversations.history to 1 request/minute and 15 objects for new non-Marketplace installs on 29 May 2025, and a Marketplace listing changes that." or "Microsoft's Graph support for archive mailboxes (needed after EWS) was scheduled for late Oct–early Nov 2026."}
>
> If cloud collection validation isn't your area, could you tell me who at {Company} owns it? If the timing's wrong, no problem. I won't follow up again after this.
>
> {Name}
> {Postal address} · Reply "no thanks" to opt out.

**Stop after this email.** Two emails plus one LinkedIn thread is the maximum.

## 5. Message to a tool-vendor product manager (LinkedIn InMail or email)

> Hi {First name},
>
> I run a small set of synthetic Microsoft 365, Google Workspace and Slack tenants, seeded with known content (edits, deletions, reactions, threads, linked files, versions, time zones). I re-collect them on a schedule through the official APIs and diff the results against ground truth. The aim is to spot provider-side changes that affect completeness or meaning, for example Graph `$search` capping at 275 items per folder (your peers at Metaspike document this), Slack's 2025 Tier-1 limits, or EWS going away.
>
> I'm not testing {Company}'s product. That would need your licence and permission, and it's out of scope. I'm researching whether vendors would find a **provider-drift feed** useful: dated, reproducible notices with the test case and raw evidence, delivered before your customers hit the problem.
>
> Would you spare 20 minutes to tell me how {Company} learns about provider changes today, and what it costs you? I'll share our drift log so far, free, whatever you decide.
>
> {Name}

## 6. Community post (Forensic Focus forum / LinkedIn post / r/computerforensics / r/ediscovery)

_Check each community's rules on self-promotion first. Post as a question, disclose your interest, and do not include a sales link._

> **Title:** How do you re-verify cloud collections (M365 / Workspace / Slack) after provider changes?
>
> Disclosure: I'm building a tool in this area, so I have an interest. I'm asking to learn, not to sell.
>
> Providers keep changing collection behaviour. Classic Purview eDiscovery was retired in Aug 2025. Slack cut `conversations.history` limits for new non-Marketplace apps in May 2025. EWS is permanently off from 1 Apr 2027. Vault exports show linked Drive files as of export time.
>
> For those who validate methods (17025 / FSR Code, or defensibility in civil matters):
> 1. Do you re-test when the **provider** changes, or only when your **tool** version changes?
> 2. What do you actually do: seed/known-message tests, count reconciliation, a second tool, rely on vendor/NIST CFTT reports?
> 3. Have you seen a collection come back incomplete or subtly different after a provider change? How did you spot it?
>
> I'll summarise the answers (anonymised) and post them back here.

---

## Cadence

| Day | Channel | Action |
|---|---|---|
| 0 | LinkedIn | Connection note (Variant A/B/C) |
| 2–3 | LinkedIn | If accepted: follow-up message (§2) |
| 5 | Email | Cold email (§3), only if a business address is published by the organisation for this purpose, or the role's address is published by the person/company. See compliance notes. |
| 10–12 | Email | Follow-up (§4). Then stop. |
| 14 | — | Mark "no response". Re-approach only if there is a new trigger (they post, speak, or a major provider change happens), and no earlier than 90 days. |
| Weekly | Community | One post or comment per community per month at most |

**Volume:** about 15 new Tier-A/B contacts per working day. Aim for 20 interviews by day 30 (brief §14). At a 10–15% reply rate (hypothesis), that needs ~150–200 contacts.

## Tracking table (copy to a spreadsheet; keep only what you need)

| ID | Org (# in TARGET_LIST) | Role/title | Channel | Hook used | D0 sent | D3 | D5 email | D11 follow-up | Reply? (Y/N/opt-out) | Interview booked | Interview done | Score (0–15, see INTERVIEW_GUIDE) | Pilot/LOI stage | Notes | Opt-out recorded? |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| T001 | 1 CYFOR | Quality Manager | LinkedIn | FSR §97.4.10 | | | | | | | | | | | |

Keep a separate **suppression list** (organisation + role + date of opt-out). Check it before every send.

## Compliance notes for cold B2B outreach (not legal advice)

**UK — PECR + UK GDPR**
- PECR's electronic-mail marketing rule does **not** apply to **corporate subscribers** (companies, LLPs, Scottish partnerships, some government bodies). B2B marketing emails to them are allowed without prior consent. The ICO still recommends a "do not email" list. https://ico.org.uk/for-organisations/direct-marketing-and-privacy-and-electronic-communications/business-to-business-marketing/
- **Sole traders and some partnerships count as individuals.** Do not cold-email them without consent. Many small forensic consultancies are sole traders: check Companies House first.
- **UK GDPR still applies** to named employees' work emails. Rely on legitimate interests, record a short legitimate-interests assessment, tell them where you got their details, and honour objections at once. The ICO says this guidance is under review after the Data (Use and Access) Act 2025.
- Every message must identify you and give a valid contact and opt-out address. https://ico.org.uk/for-organisations/direct-marketing-and-privacy-and-electronic-communications/guide-to-pecr/electronic-and-telephone-marketing/electronic-mail-marketing/

**US — CAN-SPAM** (https://www.ftc.gov/business-guidance/resources/can-spam-act-compliance-guide-business)
- Applies to all commercial email, with **no B2B exception**.
- Rules: no deceptive headers or subject lines; identify the message as an ad where required; include a **valid physical postal address**; give a clear opt-out and honour it within **10 business days**; you stay liable even if a vendor sends for you.
- A purely research request with no commercial content may be outside "commercial" email. Do not rely on this: our messages mention a service, so treat them as commercial.

**Canada — CASL** (https://crtc.gc.ca/eng/com500/guide.htm ; https://crtc.gc.ca/eng/com500/faq500.htm)
- CASL needs consent before sending, unlike CAN-SPAM. **Implied consent by conspicuous publication** applies only if the person (or someone authorised) published the address, with no "no unsolicited messages" statement, **and** the message relates to their business role. Harvesting from third-party directories is not allowed. Keep proof of each element.
- Safer route for Canadian targets: LinkedIn first, and email only after they reply.

**Australia — Spam Act 2003** (https://www.acma.gov.au/avoid-sending-spam)
- Consent is needed. Inferred consent from a **conspicuously published** work address is possible only if there is no statement declining messages and the message is relevant to the person's role. ACMA says the sender must prove consent, and inferred consent is "not as reliable" as express consent. Include sender identification and a working unsubscribe.

**EU**
- Rules differ by country. In **Germany**, UWG §7 generally requires **prior express consent even for B2B advertising email** (https://www.gesetze-im-internet.de/uwg_2004/__7.html). Use LinkedIn or a community post for German, and to be safe Dutch, Belgian and Swiss, targets until a person agrees to email contact.
- GDPR applies to all EU contacts: lawful basis (legitimate interests), Art. 14 transparency (tell them the source of their data), Art. 21 right to object.

**Practical rule for EvidenceMesh:** LinkedIn first, email second, and only to UK corporate bodies, US businesses, or people who replied. Always include identity, postal address and a one-line opt-out. Keep the suppression list forever.
