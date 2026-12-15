# 06 — Buyers and workflows

_Phase 0 research, topic 4.6. Written 2026-12-15. All sources accessed 2026-12-15 unless stated otherwise._
_Not legal advice. Court summaries are taken from law-firm/bar commentary and one court-order digest; read the full opinions before you quote them to a customer._

---

## Summary

- **The UK has the clearest written driver for us.** The statutory FSR Code of Practice v2 has been in force since 2 October 2025. It names "returning incomplete and/or inaccurate data" as a risk that method validation must address (§97.4.1(b)). It also says that "any changes in any of the constituent parts ... could invalidate the validation" (§97.4.10). The FSR's digital validation guidance (FSR-G-218) says: "Ongoing performance testing is recommended to monitor performance drift" (§9.2.1). That sentence is close to a description of EvidenceMesh.
- **UK compliance is still low, and validation is where it is falling behind.** The FSR Annual Report 2024–25 gives DIG 100 (digital storage devices) an indicative compliance of 33%. Within DIG 100, "validation of methods" fell from 83% (2023) to 58% (2025). The DIG 100 population had 57 organisations, 11 of them commercial. The Digital Forensics Specialist Group (Feb 2026) recorded that "substantial effort is currently spent on validation activity, sometimes disproportionate to the risk". It also said that "clearer guidance on adopting validation from other organisations could streamline processes". Both are signals that shared, reusable validation evidence is wanted.
- **Cloud acquisition is partly outside the FSR Code.** §70.5.1(l)–(m) excludes cloud acquisition that uses login data or a SIM taken from a seized device "but not via the seized or surrendered device itself". Civil eDiscovery is outside the Code completely, because the Code covers criminal justice in England & Wales. So for eDiscovery firms the driver is **defensibility** (court challenges, sanctions), not the regulator.
- **Today's practice is manual and depends on each tool.** We verified five methods: vendor statements and testing-house reports (NIST CFTT), count reconciliation from export reports (Purview Locations.csv/Items.csv), checks with a second tool or a manual check (allowed by FSR §97.4.2), hash verification, and advice to "verify against your own test collection" (Relativity). We found **no public product** that runs these checks continuously across providers.
- **Providers changed a lot in the last 18 months.** Microsoft retired classic Purview eDiscovery (31 Aug 2025). Slack cut `conversations.history` to 1 request/minute and 15 objects for new non-Marketplace installs (29 May 2025). Exchange Web Services became disabled-by-default on 1 Oct 2026 and shuts down permanently on 1 Apr 2027. Google Vault changed how Chat is searched and held. Each change forces customers to re-verify a validated method.
- **We found public failure signals, but not "drift" stories in practitioners' own words.** Court opinions show incomplete Slack collection (Red Wolf, default judgment). They also show Vault exports changing the meaning of linked documents (In re Uber, 2024). Microsoft forums show Purview exports silently skipping failed locations (2025) and a provider-side export regression that Microsoft fixed after a support ticket (2026). Searches of Reddit returned **no** relevant practitioner threads. Interviews must fill this gap.

## Findings

### F1. How cloud collections are validated today (verified practices)

| Practice | What it is | Evidence | Gap EvidenceMesh could fill |
|---|---|---|---|
| **Adopting vendor / testing-house validation** | The lab checks the vendor's or a testing house's validation data against its own end-user requirements, then shows the method works "in its hands". | FSR Code v2 §24.3.1 (data "provided by the manufacturer or another forensic unit or a third party"), §97.4.7 ("testing-house studies or published papers"), §24.2.6 (external testers encouraged to validate "in a comparable manner"). FSR-G-218 §6.3.x: the unit "shall review validation records" and must still produce objective evidence. | We would be an independent third party whose data a lab can adopt and verify. The Code explicitly allows this route. |
| **NIST CFTT / DHS cloud extraction reports** | One-off test reports per tool version. Report template: "Except for the following anomalies, the tool acquired and reported all supported cloud-based application data." | DHS lists 8 cloud reports (Nov 2023 – Nov 2024): Magnet AXIOM 6.11 and 8.0, Cellebrite UFED Cloud ×2, Oxygen ×2, Paraben E3, GMDSoft MD-CLOUD. | Reports cover one tool version, are published months later, and have no continuous monitoring. We found no Slack-specific CFTT results. |
| **Count reconciliation from export reports** | Compare search statistics with exported items. Check Locations.csv and Settings.csv (partially indexed items). | Microsoft Learn process-report guidance. Microsoft Q&A (Sept 2025): "if a location fails, no items from it are exported or logged in items.csv, and no separate 'failed items' report exists." | The reconciliation is manual and per case. A failed location is easy to miss. |
| **Known-message / seed tests** | Plant known items and check they come back. | The brief (§3.1) and vendor guidance say to verify against your own test collection (Relativity blog claims Slack and Teams context is kept, "verify against your own test collection"). We found **no public SOP** that describes seed testing for M365, Workspace or Slack. **UNVERIFIED as a common practice.** Ask about it in interviews. | This is our core mechanism: golden tenants with known ground truth. |
| **Second tool / manual check** | Use a suite of tools or visual/manual checks to mitigate risks in the method. | FSR Code v2 §97.4.2. | Expensive. Rarely done for every provider release (UNVERIFIED: interview). |
| **Risk-assessed change control** | Each tool patch or configuration change is risk-assessed. Testing targets the change. | FSR Code v2 §97.4.11–12 (patches, configuration management). FSR-G-218 §6.1.3c, §6.4.3 ("a software version update ... may change the output format"), §6.4.5. | The Code expects change control for **our own tools**. **Provider-side** changes (Graph, Vault, Slack) are not something the lab controls or sees. This is our wedge. |
| **Independent evaluation** | Results must be evaluated by people not involved in the validation. They "may be ... contracted by the forensic unit ... or be wholly independent". | FSR Code v2 §24.11.1–2. | Gives a sales angle for an independent, signed validation pack. Legal and regulator acceptance is still **UNVERIFIED**. |

### F2. Who owns validation

- **UK accredited labs.** The Senior Accountable Individual (SAI) is "accountable for ... approving methods as fit for purpose" and "may delegate authority for signing off the validation" (FSR Code v2 §24.1.6). §24.3.3 says the validation procedure must set out roles and responsibilities. In practice this sits with the **Quality Manager** and **Technical Manager / Head of Digital Forensics**. That is an inference from the Code. We found no job adverts confirming the split (**UNVERIFIED**).
- **eDiscovery service firms.** Job adverts reference "Director, eDiscovery" (Ankura) and "eDiscovery Project Manager" roles that "conduct and oversee defensible forensic collections" (search snippets only, **UNVERIFIED** detail). Forensic Focus lists an "eDiscovery Collections & Forensics Specialist" vacancy in the UK. Likely owner: **Director of Forensic Collections / eDiscovery Operations**.
- **Tool vendors.** Product managers for cloud acquisition and QA leads. Vendors publish documentation that names provider limits. For example, Metaspike's "Known Provider Limitations" lists the Graph `$search` 275-items-per-subfolder cap. That shows vendors track drift themselves.

### F3. How often tools and providers change (verified examples)

| Date | Change | Source |
|---|---|---|
| 7 Jun 2023 | Google Vault: early versions of very large Drive files may be merged. "If you search Vault using Google Drive, you can't access the early versions" (held files excluded). | Vault "What's new" |
| 6 Dec 2023 | Vault adds export of hyperlinked Drive files from Gmail ("Export linked Drive files"). | Vault "What's new" |
| 26 May 2025 / 31 Aug 2025 | Microsoft retires classic Content Search, eDiscovery (Standard) and export cmdlets, then all classic eDiscovery. | Microsoft Learn "Retirement of legacy eDiscovery tools". Tech Community blog |
| 29 May 2025 | Slack: `conversations.history` and `conversations.replies` drop to Tier 1 (1 request/min, max 15 objects) for **new** non-Marketplace apps and new installs. Existing installs and internal apps are not affected. | Slack changelog |
| Undated (live help page) | Vault: "the way Chat messages are searched and held is changing". Chat exports minimise duplicate context messages. A saved search over the same timeframe may return a different message set than an earlier export. Exact date **UNVERIFIED**. | Vault export contents / What's new (search snippet) |
| 24 Nov 2025 | Vault Multi-Party Approval applies to UI exports, "isn't triggered for export requests created using the Vault API". | Vault "What's new" |
| Mar–Apr 2026 | Purview PST exports appear to miss the Top-of-Information-Store folder and emails for about 3 weeks. Microsoft "applied a fix" after a support ticket. | Microsoft Tech Community thread |
| 1 Oct 2026 → 1 Apr 2027 | Exchange Online EWS disabled by default, then permanently off ("no exceptions past April 2027"). Graph support for archive mailboxes is expected GA late Oct to early Nov 2026 (MC1469565), which leaves a gap. | Microsoft Exchange Team blog. MC1469565 mirror |
| 16 Nov 2026 | Slack classic apps deprecation date (moved). | Slack changelog (search snippet; **verify**) |
| Tool side | Magnet AXIOM tested by CFTT at v6.11 (Nov 2023) and v8.0 (Sep 2024). Oxygen Cloud Extractor tested at v9.5 and v10.1 within 5 months (Jan and May 2024). | DHS CFTT index |

**Implication:** at least one material provider change per quarter is plausible across the three providers. We have not measured this rate; it is a hypothesis to test with our own changelog tracking (see 02-provider-apis.md).

### F4. Accreditation and regulatory context

- **FSR Code v2** is in force from 2 Oct 2025 (gov.uk). Statutory enforcement started in 2023. DIG compliance "has been achieved using accreditation since 2017" (FSR Annual Report 2024–25).
- **Revalidation triggers:** §24.3.9 says a new validation study may be needed when "quality control indicates that an established method is changing with time" or when "deficiencies have become apparent after the method has been implemented". Drift detection produces exactly this kind of QC signal.
- **Retention:** validation reports are kept for 30 years after the method was last used (§24.10.1). Signed, durable validation packs fit this requirement.
- **Possible Code v3:** the DFSG minutes (2 Feb 2026) say that if a new Code is issued in 2027, proposed changes "would need [to be] developed by the end of 2026". The FSR validation guidance documents "no longer fully align" with the Code and "will require future review".
- **Which labs are accredited:** the UKAS directory is the authoritative list, but it was Cloudflare-blocked to us. These private digital forensic providers were confirmed via UKAS schedule search snippets: **CY4OR Legal Ltd t/a CYFOR (9196)**, **SYTECH (8765)**, **IntaForensics (7733)**, **Commissum Associates (24471)**, **EX1 Digital Forensic Services (20885)**, **CACI (25971, per search snippet)** and **Forensic Analytics (27956, scope unclear)**. Police units also appear (e.g. North Yorkshire Police 9773). See TARGET_LIST.md.
- **Burden is acknowledged.** The Forensic Focus 2018 survey of UK practitioners found 15.1% reported accreditation costs of £50,000 or more, and only 11.4% were accredited at the time. A 2020 FSI:DI paper (Tully et al.) cites England (2018): ISO 17025's validation requirements are a "near unmanageable" burden for digital forensics.

### F5. Urgency events (dated)

1. **EWS shutdown, 1 Apr 2027.** Any collection method that uses EWS (Metaspike lists EWS as a fallback for the Graph search cap) must change and be re-verified.
2. **Possible FSR Code v3 drafting** by end of 2026 / issue 2027.
3. **Slack rate limits** for new installs. Vendors outside the Marketplace face collection time-outs.
4. **Purview new-experience migration** (completed Aug 2025). Exports, reports and cmdlets changed.
5. **UKAS surveillance visits.** Timing differs for each lab (**UNVERIFIED** per target). Ask in interviews when their next assessment is.

## Public failure signals

Each row is a **signal, not proof**. Most rows are about **preservation** or **process** failures, not provider API drift. We list them because they show courts and practitioners care when cloud collections are incomplete or change meaning.

| # | Signal | Provider | Type | What happened (short) | Strength | URL |
|---|---|---|---|---|---|---|
| S1 | *Red Wolf Energy Trading v. BIA Capital Mgmt*, D. Mass. 2022 (2022 WL 4112081) | Slack | Incomplete collection | Defendants used a contractor-built program to search Slack. A "mistake" omitted messages. A later search found ≥128 relevant messages that should have been produced. A vendor called the approach "outside of universally accepted standards". The 2019 archive had 87 empty folders. The court entered a default judgment. | **Strong** (court) — self-collection, not API drift | https://bostonbar.org/journal/district-court-cuts-litigants-no-slack-for-failing-to-produce-corporate-instant-messaging-data-resulting-in-default-judgment/ |
| S2 | *In re Uber Techs. Passenger Sexual Assault Litig.*, N.D. Cal. 23 Apr 2024 (2024 WL 1772832), MJ Cisneros | Google Vault | **Changed meaning** | A Vault export shows a hyperlinked Drive document "at the time of the export", not when the message was sent. The court said limitations "have been widely known for many years". | **Strong** — provider export behaviour changes evidential meaning | https://sidley.com/en/-/media/uploads/ediscovery/2024/in-re-uber-technologies-inc-passenger-sexual-assault-litigation-no-23md3084-2024-wl-1772832-nd-cal-a.pdf?la=en |
| S3 | *In re Google Play Store Antitrust Litig.*, N.D. Cal. 2023 (Judge Donato) | Google Chat | Preservation | Chat history settings led to lost chats. The court found intent to prevent use in litigation and awarded fees. | Medium — preservation, not collection | https://www.americanbar.org/groups/litigation/publications/litigation-news/top-stories/2023/google-sanctioned-failing-preserve-internal-chats/ |
| S4 | *Drips Holdings v. Teledrip* (federal court, Ohio, 2022) | Slack | Preservation | Harsh sanctions for deleting Slack messages and changing retention. | Medium — preservation | https://www.paulweiss.com/insights/publications/federal-e-discovery-deletion-of-slack-data-justifies-severe-sanction |
| S5 | Microsoft Q&A, 15–17 Sep 2025 | M365 Purview | Silent incompleteness | Microsoft staff answer: "Purview does not generate a list of failed individual items ... if a location fails, no items from it are exported or logged in items.csv". | **Strong** — documented gap in a provider tool | https://learn.microsoft.com/en-us/answers/questions/5555388/microsoft-purview-e-discovery-export |
| S6 | Microsoft Tech Community, 19 Mar – 21 Apr 2026 | M365 Purview | **Provider regression** | PST exports appeared empty or missing the TOIS folder for about 3 weeks; several tenants were affected. Microsoft "applied a fix" after a support case. | **Strong** — real drift in provider export output | https://techcommunity.microsoft.com/discussions/azurepurview/purview-exports-unreliable-and-missing-top-of-information-store-folder/4503936 |
| S7 | Metaspike Known Provider Limitations | M365 Graph | Silent truncation | The Graph `$search` parameter caps results at 275 items per subfolder. FEC defaults to `$filter`. | **Strong** — documented limit that a naive collector would hit silently | https://metaspikedocs.pages.dev/fec/known-provider-limitations/ |
| S8 | DHS/NIST CFTT, Oxygen Forensic Detective v16.1 / Cloud Extractor v10.1 (May 2024) | M365, Google | Tool anomaly | OneDrive and Outlook authentication failed. Google Drive authentication succeeded "yet no data was extracted" (search snippet). | Medium — version-specific tool result | https://www.dhs.gov/sites/default/files/2024-05/24_0513_st_TestResults_for_CloudDataExtractionTool-Oxygen_ForensicDetective-Cloud%20Extractor_v1010_8171.pdf |
| S9 | Slack changelog, 29 May 2025 | Slack | Provider limit change | 1 request/min and 15 objects for `conversations.history` and `conversations.replies` (new non-Marketplace installs). | **Strong** — dated provider change affecting completeness and time | https://docs.slack.dev/changelog/2025/05/29/rate-limit-changes-for-non-marketplace-apps |
| S10 | Google Vault help: Chat search/hold change | Google Chat | **Changed results** | "A saved Chat search over the same timeframe may return a different message set than an earlier export" (search snippet; date **UNVERIFIED**). | **Strong if confirmed** | https://support.google.com/vault/answer/6099459 |
| S11 | Exchange Team blog, Feb 2026 (updated Dec 2026) | M365 EWS | Forced method change | EWS disabled by default from 1 Oct 2026; permanent shutdown 1 Apr 2027. Mimecast paused a legal-hold function "pending Microsoft's replacement API". | **Strong** — dated, industry-wide | https://techcommunity.microsoft.com/blog/exchange/exchange-online-ews-your-time-is-almost-up/4492361 ; https://mimecastsupport.zendesk.com/hc/en-us/articles/50418638259603 |
| S12 | Microsoft Learn, retirement of classic eDiscovery (26 May / 31 Aug 2025) | M365 Purview | Forced method change | Classic Content Search, eDiscovery Standard and Premium, and export cmdlets retired. | **Strong** | https://learn.microsoft.com/purview/ediscovery-legacy-retirement |
| S13 | Forensic Focus, "The Cloud Attachment Problem" | Email (M365/Google) | Incomplete by format | Standard email export formats preserve the URL "faithfully and the file content not at all". Author and date **UNVERIFIED** (page returned 403). | Medium | https://www.forensicfocus.com/articles/the-cloud-attachment-problem-why-modern-email-investigations-are-missing-critical-evidence/ |
| S14 | Microsoft Q&A, Teams Export API | M365 Teams | Retention boundary | Community answer: export APIs return messages from deleted teams and channels for max 30 days. Messages past retention are not available. | Weak (community) | https://learn.microsoft.com/en-ca/answers/questions/5875443/retrieving-deleted-messages-using-teams-export-api |
| S15 | Microsoft Q&A, 2026, "historical chat messages missing" | M365 Teams | Unexplained loss | User reports chat history missing for all participants. No confirmed cause. | Weak | https://learn.microsoft.com/en-us/answers/questions/5788221/urgent-historical-chat-messages-missing-in-microso |
| S16 | FSR Annual Report 2024–25 | (UK sector) | Validation weakness | DIG 100 "validation of methods" 83% → 58%. The DFSG notes tool validation is a challenge "given how quickly technology and software change" (paraphrase in the fetch summary). | **Strong** (regulator) | https://www.gov.uk/government/publications/forensic-science-regulator-annual-report-for-2024-to-2025/forensic-science-regulator-annual-report-for-2024-to-2025-accessible |
| S17 | DFSG minutes, 2 Feb 2026, §7.2.3 | (UK sector) | Demand for reusable validation | "substantial effort is currently spent on validation activity ... clearer guidance on adopting validation from other organisations could streamline processes." | **Strong** (regulator group) | https://assets.publishing.service.gov.uk/media/6a579a982f6185941a9a65c3/Digital_Forensics_Specialist_Group_Minutes_2_February_2026.pdf |
| S18 | Kroll, "Planned Methodology for Forensically Sound Incident Response in Office 365" | M365 | Method must evolve | A search snippet says the methodology has to be re-evaluated as the platform changes. Page returned 403, so the wording is **UNVERIFIED**. | Weak–medium | https://www.kroll.com/en/publications/planned-methodology-for-forensically-sound-incident-response |
| S19 | Reddit r/computerforensics, r/ediscovery | — | — | Searches with `site:reddit.com` returned **no** relevant threads. We record this as an absence, not as evidence of no pain. | — | (none) |

## Personas and buying process

### P1. Quality Manager / SAI, UK accredited digital forensic lab (Tier A)
- **Job:** keep the UKAS 17025 scope and FSR compliance. Approve method validation and verification. Handle non-conforming work.
- **Pain hypothesis:** every tool or provider change needs a risk assessment and targeted testing (§97.4.11, FSR-G-218 §6.1.3c). Cloud methods are partly excluded or awkward to scope.
- **Trigger events:** UKAS surveillance visit, new tool version, provider deprecation (EWS), a defence expert challenge.
- **Buying process (hypothesis, UNVERIFIED):** small or mid firms (often under 100 staff) where the SAI or a director signs. The cost is weighed against analyst hours spent on validation. A security questionnaire is likely.
- **Budget owner:** Managing Director / SAI. Quality budget.

### P2. Director of Forensic Collections / eDiscovery Operations, service firm (Tier A/B)
- **Job:** defensible collections at scale across M365, Workspace and Slack, usually through Purview, Vault, Slack Discovery API, RelativityOne Collect, Cellebrite Endpoint Inspector or similar.
- **Pain hypothesis:** silent gaps (S5–S7) and re-collection cost when a provider changes. Sanctions risk lands on their law-firm client (S1).
- **Buying process:** operations budget. They need a pilot and a reference. Law-firm clients may ask for a methodology document.
- **Budget owner:** COO / VP Operations / Practice Lead.

### P3. Head of DFIR / Incident Response practice (Tier B)
- **Job:** BEC and insider investigations in M365 and Workspace. Speed matters more than formal validation unless the lab is accredited.
- **Pain hypothesis:** weaker. They care more about log availability and retention than export completeness. They may value a drift **feed** (alerts) more than signed packs.

### P4. Product Manager, cloud acquisition, at a forensic/eDiscovery tool vendor (Tier A for "drift intelligence feed")
- **Job:** keep connectors working as Graph, Vault and Slack change. Feed CFTT-style testing.
- **Evidence they track this:** Metaspike documents provider limits publicly. Relativity documents per-source requirements (e.g. Teams "Requires enhanced licensing (E5) and access to Microsoft Protected APIs"). Mimecast paused a feature pending a Microsoft API.
- **Risk:** they build it in-house (brief §3.6). Our offer must be cheaper than one engineer's time on test tenants.
- **Budget owner:** VP Product / Head of Engineering.

### Budget anchors (verified only where stated)
- Cellebrite Endpoint Inspector SaaS is listed on AWS Marketplace at $49,000 for 12 months (50 mobile / 1,000 computers). This is a vendor listing and may not be current. It shows tool spend per customer. https://aws.amazon.com/marketplace/pp/prodview-5tjndzcb7hjck
- The brief's Met Police £450k Magnet order: **not verified in this document**.
- 15.1% of UK practitioners surveyed in 2018 said accreditation cost ≥ £50k (Forensic Focus).

## Sources (all accessed 2026-12-15)

- FSR Code of Practice v2 (accessible): https://www.gov.uk/government/publications/forensic-science-activities-statutory-code-of-practice-version-2/forensic-science-activities-statutory-code-of-practice-version-2-accessible
- FSR Code v2 publication page: https://www.gov.uk/government/publications/forensic-science-activities-statutory-code-of-practice-version-2
- FSR-G-218 Method validation in digital forensics: https://gov.uk/government/publications/method-validation-in-digital-forensics/method-validation-in-digital-forensics-accessible
- FSR Annual Report 2024–25: https://www.gov.uk/government/publications/forensic-science-regulator-annual-report-for-2024-to-2025/forensic-science-regulator-annual-report-for-2024-to-2025-accessible
- DFSG minutes 2 Feb 2026: https://assets.publishing.service.gov.uk/media/6a579a982f6185941a9a65c3/Digital_Forensics_Specialist_Group_Minutes_2_February_2026.pdf
- UKAS schedules (Cloudflare-blocked to direct fetch; seen via search snippets): https://www.ukas.com/download-schedule/9196/Testing ; /8765/Testing/ ; /7733/Testing ; /24471/Testing ; /20885/Testing ; /27956/Testing ; /9773/Testing
- UKAS CACI case study: https://www.ukas.com/resources/resources/case-study-caci
- DHS CFTT cloud data extraction index: https://dhs.gov/science-and-technology/publication/cloud-data-extraction
- NIST cloud data extraction template: https://www.nist.gov/document/cloud-data-extraction-template
- Metaspike Known Provider Limitations: https://metaspikedocs.pages.dev/fec/known-provider-limitations/
- Slack rate-limit changelog: https://docs.slack.dev/changelog/2025/05/29/rate-limit-changes-for-non-marketplace-apps
- Google Vault What's new: https://knowledge.workspace.google.com/vault/getting-started/whats-new-in-vault
- Google Vault export contents: https://support.google.com/vault/answer/6099459
- Microsoft legacy eDiscovery retirement: https://learn.microsoft.com/purview/ediscovery-legacy-retirement
- Microsoft partially indexed items: https://learn.microsoft.com/purview/edisc-ref-partially-indexed-items
- Microsoft Q&A Purview export failures: https://learn.microsoft.com/en-us/answers/questions/5555388/microsoft-purview-e-discovery-export
- Tech Community Purview TOIS thread: https://techcommunity.microsoft.com/discussions/azurepurview/purview-exports-unreliable-and-missing-top-of-information-store-folder/4503936
- Exchange Team EWS blog: https://techcommunity.microsoft.com/blog/exchange/exchange-online-ews-your-time-is-almost-up/4492361
- MC1469565 (Graph archive mailbox support): https://mc.merill.net/message/MC1469565
- Mimecast EWS FAQ: https://mimecastsupport.zendesk.com/hc/en-us/articles/50418638259603
- Boston Bar Journal on Red Wolf: https://bostonbar.org/journal/district-court-cuts-litigants-no-slack-for-failing-to-produce-corporate-instant-messaging-data-resulting-in-default-judgment/
- Sidley digest of In re Uber: https://sidley.com/en/-/media/uploads/ediscovery/2024/in-re-uber-technologies-inc-passenger-sexual-assault-litigation-no-23md3084-2024-wl-1772832-nd-cal-a.pdf?la=en
- ABA on Google Play sanctions: https://www.americanbar.org/groups/litigation/publications/litigation-news/top-stories/2023/google-sanctioned-failing-preserve-internal-chats/
- Paul Weiss on Drips v. Teledrip: https://www.paulweiss.com/insights/publications/federal-e-discovery-deletion-of-slack-data-justifies-severe-sanction
- Forensic Focus cloud attachment article: https://www.forensicfocus.com/articles/the-cloud-attachment-problem-why-modern-email-investigations-are-missing-critical-evidence/
- Forensic Focus ISO 17025 survey: https://www.forensicfocus.com/legal/challenges-of-iso-17025-accreditation-survey-results/
- Tully et al. 2020 (via BCU/Sommer search context): https://core.ac.uk/download/287605737.pdf
- RelativityOne Collect data sources: https://help.relativity.com/RelativityOne/Content/Collect/Data_sources/Data_sources.htm
- Magnet AXIOM cloud acquisition docs: https://www.magnetforensics.com/docs/axiom/html/Content/en-us/acquire-cloud/acquire-cloud-user-account.htm
- Cellebrite Endpoint Inspector: https://cellebrite.com/en/products/cellebrite-endpoint-inspector/
- Microsoft Teams Export API Q&A: https://learn.microsoft.com/en-ca/answers/questions/5875443/retrieving-deleted-messages-using-teams-export-api

## Confidence

| Claim | Confidence |
|---|---|
| FSR Code v2 clauses quoted (§24.x, §70.5.1, §97.x) | **High** (read from the gov.uk text) |
| FSR Annual Report numbers | **High-medium** (taken from a summarised fetch; re-check before external use) |
| DFSG minutes quotes | **High** (PDF text extracted) |
| Provider changes (Slack, EWS, Purview retirement, Vault dated entries) | **High** |
| Vault Chat "different message set" sentence and date | **Medium / date UNVERIFIED** |
| List of UKAS-accredited private providers | **Medium** (UKAS directory blocked; based on schedule snippets) |
| Seed/known-message testing is a common practice | **Low (UNVERIFIED)** |
| Personas' budget and process | **Low (hypothesis)** |
| Court case summaries | **Medium** (secondary sources; read the full opinions) |

## Open questions (interviews must answer)

1. Do labs validate **provider-side** changes at all, or only their own tool versions?
2. How many hours per provider per tool release does validation take today?
3. Would a UKAS assessor or the FSR accept third-party continuous test evidence as "verification of existing validation data" (§24.3.1, §97.4.7)? Ask a UKAS assessor or the OFSR directly.
4. Are cloud acquisitions on any private lab's UKAS scope today? The schedules we saw were device-focused.
5. Do eDiscovery firms run seed tests? Who signs off? Has a court or opposing expert ever asked for one?
6. Which collection tools do targets use for Slack (Discovery API vs export) and do the May 2025 limits affect them?
7. Will vendors pay for a drift feed, or see it as a threat or a free CFTT-like input?
8. Confirm the date and wording of the Vault Chat search change.

## Implications for EvidenceMesh

1. **Lead with UK accredited labs, using the Code's own words:** §97.4.1(b) "incomplete and/or inaccurate data", §97.4.10 configuration change "could invalidate the validation", FSR-G-218 §9.2.1 "monitor performance drift". Map each deliverable to the clause it supports in the methodology document.
2. **Position the signed pack as "third-party validation data the unit can verify and adopt"** (§24.3.1, §97.4.7). Never as approval or accreditation. Say "validation evidence", never "court-approved".
3. **The wedge is provider-side change.** The lab controls and change-manages its own tools. It does not see Graph, Vault or Slack changes. Our weekly drift report fills that gap.
4. **Use EWS (1 Apr 2027) as the dated hook** for outreach in Q1 2027. Offer a free "EWS→Graph cut-over check" on our synthetic tenants.
5. **Build first test cases on the documented failure modes:** Graph `$search` 275 cap, Purview failed-location skip, Vault linked-document versioning, Slack Tier-1 pagination, Teams deleted-message 30-day window, Vault Chat context grouping.
6. **eDiscovery firms buy defensibility, not compliance.** Use S1 and S2 in their messaging. Sell a methodology document plus a drift feed before signed packs.
7. **Tool vendors** get a separate offer: a drift-intelligence feed and test corpus. Validate early whether they see it as a threat.
8. The **absence of practitioner forum posts** means we must generate evidence ourselves: a public Drift Report and interviews.
