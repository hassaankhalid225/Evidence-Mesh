# 01 — Forensic standards and validation practice for cloud evidence collection

- **Phase:** 0 (research). **Brief section:** §4.1 of `EVIDENCEMESH_MASTER_PROMPT.md`.
- **Prepared:** 2026-12-15. **All sources accessed 2026-12-15** unless stated otherwise. Source IDs `[Sn]` resolve to URLs in [Sources](#sources).
- **Conventions.** Text in quotation marks or `>` blocks is a **verbatim quote** from the cited source. Everything else is **paraphrase** or analysis. `UNVERIFIED` = could not be confirmed from a primary or reputable source during this session. `INFERENCE` = our reasoning, not a statement made by the source.
- **Not legal advice.** Sections on US law, UK criminal procedure and admissibility summarise public rules and commentary for product-design purposes only.
- **Research limits.** ISO standards are paywalled. Clause *headings* and *scope* text come from official previews. ISO/IEC 17025:2017 clause text comes from the public "edict of government" copy incorporated by reference into US federal regulations. The session's web-search budget ran out before Australia/NIFS and some secondary checks were done (marked UNVERIFIED).

---

## Summary

1. **FSR Code of Practice v2 is real and in force.** It came into force at 00:01 on 2 October 2025 and replaced v1 (published 5 June 2025; approved by both Houses 29 April and 14 May 2025) [S1][S2]. The general method-validation rules are in **§24 "Methods and method validation"**. The brief's **"§97" is real**: it is the FSA-specific chapter **"97. Digital forensics"**. Clauses **97.4.10–97.4.12** cover changes to tools and patches, and **24.9.18–24.9.19** cover minor changes and revalidation [S2].
2. **The Code requires risk-assessed handling of every tool change.** Quote: "Any proposed change shall be risk assessed at the method level as even a patch in a software tool may adversely affect the operation of a second tool…" (97.4.11). It also says methods "are validated to a specific configuration" (97.4.10). The implementation plan must cover configuration management, dependencies, bugs and patch control (97.4.12) [S2]. **None of this addresses *provider-side* API changes**, where the tool version stays the same but the cloud service changes. That is a gap EvidenceMesh can fill (INFERENCE).
3. **Some cloud acquisition is out of the Code's scope.** FSA DIG 100 *includes* cloud storage "accessed via a submitted/seized device" (70.1.2). It *excludes* cloud acquisition that uses login data taken from a device "but not via the seized or surrendered device itself", acquisition using only the SIM, and COPO (Crime (Overseas Production Orders) Act) acquisitions (70.5.1 i, l, m; repeated at 85.5.1) [S2]. The Code covers only criminal-justice work in England and Wales (FSR Act 2021 s11) [S3]. **Civil eDiscovery is outside it.**
4. **A third-party "statement of validity" is not acceptable under FSR guidance.** FSR-G-218 §8.2.1 says: "A statement from a third party that the method is valid is not an acceptable alternative" [S6]. EvidenceMesh must sell **objective evidence and validation data that the customer's own verification uses** (Code 24.3.2, 24.9.15, 97.4.7). It must not sell a validation verdict.
5. **SWGDE explicitly says cloud tools must be tested at time of use.** SWGDE 18-Q-001 v2.1 (7 Mar 2024) §5.1.2.4 "Cloud Imagers" says testing should use "a combination of known dataset (when practical) and empirical observation". Frequency: "**At time of use**". Tester: "Lab". The stated reason is that "cloud services change often" [S14]. This is the strongest standards-body support found for continuous drift testing.
6. **ISO/IEC 17025:2017 7.2.2.2** says: "When changes are made to a validated method, the influence of such changes shall be determined…". **7.2.1.5** requires verification to be repeated "to the extent necessary" if the method is revised by the issuing body. **7.2.2.4** lists the validation records a lab must keep [S8]. The standard was confirmed in 2023 and is still current [S9].
7. **ISO/IEC 27041:2015 is guidance, not a requirement standard.** Its scope covers validation, "levels of validation required", and how "vendor and third-party testing" can help assurance. It has clauses on Process Verification (5.8), Process Validation (5.9), Review and Maintenance (5.12) and Maintenance of Validation (7.4). Their body text is paywalled (UNVERIFIED). It defines "black box testing" as known inputs compared against predicted outputs [S10]. ISO/IEC 27041, 27042 and 27043 entered systematic review in 2025–2026. 27037 (2012) has been "under review" since 2023 [S9].
8. **NIST CFTT cloud testing is consumer-account and version-specific.** The CDX spec (v1.0 Oct 2022; v1.1 Jan 2025) tests extraction "using account credentials" from Google Drive, iCloud, OneDrive, Gmail, Outlook, Google Maps/Calendar/Contacts and social apps. It does **not** include Slack, Teams, SharePoint, Google Workspace admin/Vault or Microsoft Purview [S17]. DHS lists 8 CDX reports, each tied to an exact build. The brief's "Magnet AXIOM v6.11 report, November 2023" is **verified**: build 6.11.0.34807, listed 11/13/2023 [S19]. Federated Testing has **no cloud module** [S21].
9. **US: authentication and reliability rules support (but do not require) EvidenceMesh-style evidence.** FRE 901(b)(9) accepts "evidence describing a process or system and showing that it produces an accurate result". 902(13) and 902(14) allow self-authentication by a qualified person's certification, including hash matching. The opponent can still challenge, possibly using "a forensic technical expert" [S22][S23]. Amended Rule 702 (1 Dec 2023) requires the proponent to show reliability "more likely than not". The note says judges should receive "the known or potential rate of error" where possible [S24]. **Not legal advice.**
10. **The validation record checklist is concrete and auditable.** FSR Code 24.12.2 (a–m report contents), 24.14 (library), 24.10 (records retained **30 years after last use**), ISO 17025 7.2.2.4 and SWGDE 18-Q-001 §6 together define what EvidenceMesh's report must map to. The library "may be disclosable" and "'Commercial-in-confidence' does not override disclosure requirements" (24.14.4) [S2]. **EvidenceMesh's methodology cannot be secret.**

---

## Findings

### 1. UK Forensic Science Regulator (FSR) Statutory Code of Practice, version 2

#### 1.1 Status, dates, jurisdiction (VERIFIED)
- Version 2 is issued under s2 of the Forensic Science Regulator Act 2021. It was approved by the Secretary of State on 3 March 2025 and laid on 20 March 2025. The House of Commons approved it on 29 April 2025 and the House of Lords on 14 May 2025. Quote: "This Code of Practice comes into force on 00:01 on the 2nd of October 2025, when it replaces version 1." [S2, p.3]
- The GOV.UK page shows "Published: 5 June 2025", "The code of practice comes into force on 2 October 2025" and "Applies to England and Wales" [S1].
- Scope is set by the Act. s11(2) defines forensic science activity purposes as "(a) purposes relating to the detection or investigation of crime in England and Wales; (b) purposes relating to the preparation, analysis or presentation of evidence in criminal proceedings in England and Wales" (or purposes the Secretary of State adds by regulations) [S3]. **INFERENCE:** civil litigation, regulatory and corporate eDiscovery collections are not FSAs (forensic science activities) unless done for criminal purposes in England and Wales.
- UKAS ran a desktop "Transition Template" process for units already accredited to v1. Templates were issued by 23 May 2025 and due back on 21 July 2025. Units not transitioned have the FSR CoP reference removed from their schedule. The bulletin (14 May 2025) does not mention re-validation of methods [S26].

#### 1.2 Method validation — Part B §24 (VERIFIED, verbatim clause numbers from [S2], pp. 61–80)
| Clause | What it says | Quote / paraphrase |
|---|---|---|
| 24.1.1 | All methods must be fit for purpose. This needs validation data, or verification of existing data against the unit's end-user requirement. | Quote: "All methods for examinations/tests used by a forensic unit shall be fit for purpose; this requires validation data, or verification of existing validation data against the forensic unit's end user requirement and that the unit is competent to perform the examination/test." |
| 24.1.2 | Definition of validation | Quote: "Validation is defined here as the process of providing objective evidence that a method or procedure is fit for the specific purpose intended. Validation involves establishing that the method operates in a manner that fulfils the acceptance criteria derived from the end user requirements, that the limitations of the method are properly understood…" |
| 24.1.3 | Definition of verification | Quote: "confirmation, through the documented assessment of existing objective evidence or through experiment, that a method is fit (or remains fit) for the specific purpose intended" |
| 24.1.4 | Fitness for purpose includes a documented understanding of risks (→24.6) | paraphrase |
| 24.1.6 | The SAI (Senior Accountable Individual) is accountable for approving methods. Sign-off can be delegated. | paraphrase |
| 24.2.3 | Standard, widely used methods still need demonstrated validity. If the unit did not validate, it follows the adopted-methods procedure "to demonstrate the method works in its hands". | partial quote |
| **24.2.6** | **External developers and testers** are "encouraged to conduct their validation exercises in a comparable manner to the requirements set out in this Code, as well as making the SOP and data available, which the forensic unit can review…" | quote. **This is the slot EvidenceMesh fits into.** |
| 24.3.1–24.3.2 | Validity can be shown "using data provided by the manufacturer or another forensic unit or a third party". The implementing unit "shall review the data to determine the adequacy, reliability and relevance to the intended use and the end user requirements". | quote |
| 24.3.4 / 24.3.7 | If acceptance criteria are not met, the failure must not be "corrected for in the method during validation". "If a method is amended during validation, then the validation is invalid." | quote |
| **24.3.8** | Required steps: a. end-user requirements; b. specification; c. risk assessment; d. review of requirements and specification; e. acceptance criteria; f. validation plan; g. outcomes; h. assessment of acceptance-criteria compliance; i. report on method validity; j. statement that the method is valid; k. implementation plan | paraphrase of list |
| **24.3.9** | A new validation study is needed when "a. quality control indicates that an established method is changing with time; b. deficiencies have become apparent after the method has been implemented; or c. the end user identifies a change in requirement." | quote. **Provider drift is a case of (a)/(b)** (INFERENCE). |
| 24.4.5 | Each end-user requirement must be a single statement, testable, say *what* not *how*, be marked essential or desirable, and be understandable by non-technical readers | paraphrase |
| 24.5.1–24.5.2 | Specification: technical quality standards (e.g., limits of detection, thresholds), and what the method "can and cannot be used for" | partial quote |
| **24.6.1** | Risk assessment must identify "the possible impact on the CJS of any errors in the method" and where specialist skills are needed to avoid misleading outputs | partial quote |
| 24.6.2 | Recommends process mapping and critical control points, e.g., "Failure Mode Effect Analysis" (FMEA) | partial quote |
| 24.6.6 | Risk assessment "shall be subject to version control" | quote |
| **24.8.1** | Acceptance criteria "shall be established in advance of the experimental part of the validation study or the review of validation data", and be "clearly stated" and based on the specification and risk analysis | quote |
| 24.9.1 | A documented plan must define functional and performance requirements, parameters to study, and acceptance criteria | paraphrase |
| 24.9.3 | Use simulated casework material first | paraphrase |
| 24.9.5 | Plan sign-off by someone with "independence from the development of the method" | partial quote |
| 24.9.8 | Measurement-based parameters include "e. Consistent, reliable, accurate and robust results…", "f. Compatibility with results obtained by other practitioners using different equipment and different methods", and "j. Presence or absence of the analyte(s)…" | partial quotes |
| 24.9.11–24.9.15 | **Verification of adopted methods.** Every 24.3.8 step still applies when reviewing others' data (24.9.12). A unit may verify someone else's validation data against its own requirements. "If the method is to be used in a different way to the original validation study additional evidence may be required" (24.9.15). | partial quote |
| 24.9.17 | The library must include at least a summary of: experimental work or review, results, requirements and specification, risk assessment, competence requirement, assessment plans, statement of completion | paraphrase |
| **24.9.18** | Minor changes "may not always require a full revalidation exercise. However, the impact of the change shall be risk assessed, verified against the original validation and authorised… minor modifications, including software and firmware, might affect the operation." | quote |
| **24.9.19** | "A revalidation exercise shall be carried out when changes are assessed to have the potential to influence the results obtained." | quote |
| **24.10.1** | The validation/verification report summary "shall be retained for 30 years after the last use of the method". The full record must include the plan and its changes, critical results, a comparison against requirements, independent evaluation, and independent sign-off. | partial quote |
| 24.11.1 | Independent evaluation "by personnel not involved in the development of the method or conducting the validation process" | quote |
| **24.12.1–24.12.2** | Report "in sufficient detail to allow independent assessment". Raw data "available for inspection if required". Contents a–m are listed in the checklist below. | partial quote |
| 24.13.1 | "statement of validation/verification completion": "no more than two sides of A4 paper in plain language", covering "strengths, weaknesses, and limitations" | partial quote |
| **24.14.4** | "The information in the library may be disclosable in criminal proceedings… 'Commercial-in-confidence' does not override disclosure requirements… and a refusal to disclose may prevent methods being used." | quote |
| 24.15.1(f) | The implementation plan must include "the monitoring mechanisms to be used to demonstrate that the method remains under satisfactory control during its use" | quote |

#### 1.3 §97 Digital forensics (FSA-specific requirements; VERIFIED [S2] pp. 289–295)
§70.2.1 says DIG 100 compliance requires the Code plus "the FSA specific requirements in section 97 (Digital forensics)", shown by ISO/IEC 17025:2017 accreditation [S2].
- **97.3.1** "A method is a logical sequence of operations or analysis which may include the use of software, hardware, tools and actions by the practitioner."
- **97.3.3** Tools that affect results "will require validation within the method they are deployed, or any existing validation to be verified".
- **97.4.1** For imaging, risks "may include: a. altering data…; b. returning incomplete and/or inaccurate data; or c. incorrectly determining the media to be unreadable."
- **97.4.4** Recommends FMEA. It asks whether a failure "would… be detected without causing harm, e.g. an erroneous result being picked up by a quality control."
- **97.4.5** It is good practice to cross-reference each method stage to its mitigation or control in the risk table.
- **97.4.6** The measurement-based validation route applies to most digital methods, "including… extraction processes using automated tools".
- **97.4.7** An adopted method would usually be supported by "documentation, available validation studies, **testing-house studies** or published papers". It still needs confirmation against the unit's requirements and "a documented demonstration that a method works within acceptable performance parameters".
- **97.4.10** "Methods are validated to a specific configuration; any changes in any of the constituent parts (hardware, firmware, script, operating system etc.) may affect its overall operation and any dependent systems, and could invalidate the validation."
- **97.4.11** "Any proposed change shall be risk assessed at the method level as even a patch in a software tool may adversely affect the operation of a second tool or process using its output, e.g. giving a plausible but incorrect date stamp."
- **97.4.12** The implementation plan "shall include configuration management, dependencies, how identified software/firmware/hardware bugs are to be handled and how patches, etc. are to be controlled."
- **97.4.13–97.4.15** Kiosk dispensation. Among its criteria, the tool must be validated and "users are aware of limitations and false negatives" (97.4.14f).
- **Gap (INFERENCE):** §97 frames change as something the forensic unit *proposes* (patches, firmware). A cloud provider changing an API, a limit or a field is an *unproposed, external* change. The unit cannot risk-assess it before it happens unless it detects it. The Code does not discuss this case explicitly.

#### 1.4 Scope of DIG 100 and cloud exclusions (VERIFIED [S2])
- **70.1.2** "Digital storage media comprises both standalone storage devices, components, remotely stored electronic data (e.g. cloud storage) accessed via a submitted/seized device…"
- **70.3.1 a.iii** includes capturing information "stored on or accessible via the device in digital/electronic format (i.e. cloud storage)".
- **70.5.1** lists things "not covered by the Code", including:
  - (i) "Acquisition of data utilising the Crime (Overseas Production Orders) Act 2019 [97], and the analysis and processing of that data."
  - (j) Data recovery via III, OSINT, SIGINT, COMMINT and GEOINT.
  - (l) "Acquisition of data from cloud storage as a result of login/connection data taken from a device under examination, but not via the seized or surrendered device itself."
  - (m) "Acquisition of data from cloud storage using just the seized or surrendered SIM card, but not via the seized or surrendered device itself."
- The same items appear as exclusions in DIG 101 (85.5.1 b–d). DIG 101 and DIG 102 (network capture) are FSAs "to which the Code does not apply" in v2 (85.2.1, 86.2.1).
- **INFERENCE (needs legal/regulatory confirmation):** Typical eDiscovery-style collection from M365, Google Workspace or Slack uses tenant-admin API credentials and provider exports. It is **not** done "via the seized or surrendered device". In criminal work it would therefore sit outside DIG 100 as currently drafted. The Code does not appear to name tenant-admin API collection explicitly. This is an **Open question**.
- Other in-scope relevance:
  - **26.11** "Use of cloud-based services" requires procedures to determine boundaries, data flows, risks and residual risk.
  - **26.11.2** says evidential data in cloud services "should only be performed from data centres physically located in the UK" [S2].
  - **18.2** Externally provided services: the commissioning unit "remains responsible for the overall quality of the work" (18.2.7) [S2].
  - **31.3.3** Non-compliance annexes must address, among other things, "b. Validity of the method employed" [S2]. **INFERENCE:** units reporting out-of-accreditation cloud work could use EvidenceMesh evidence here.

#### 1.5 Consultation documents (brief's "Annex B" and "FSR-REP-0004 §4.8.35")
- **FSR-REP-0004** = "Report: Statutory consultation on the Code of Practice version 2", Issue 1, Crown Copyright 2025 [S4].
  - Its **Annex B is "List of section changes"**, a section-number mapping. It is not a list of exclusions.
  - **§4.8.35 (VERIFIED, quote):** "Other changes were made to reinforce that the FSA is about seized or surrendered devices or data obtained from such devices, otherwise the FSA could be taken to cover other digital data sources which would not align with accreditation schedules." It does not mention "cloud" by name.
  - **§4.5.19** says validation and verification are "distinct processes and that verification may not require any additional practical work, depending on the extent and review of validation data" [S4].
- The **v1 consultation report (2023)** has "**Annex B: List of Exclusions from this version of the Code**". Under "Digital" it lists the cloud exclusions (login/connection data not via the device; SIM-only), plus COPO and IPA [S5]. **The brief's "Annex B" therefore points at the v1 (2023) report, not the v2 response.**

#### 1.6 FSR guidance documents (still listed as valid; pre-date v2 and refer to the legacy "Codes")
- **FSR-G-201 "Validation", Issue 2.** Issued 22 September 2020; GOV.UK page first published 14 Nov 2014 and updated 22 July 2024 (accessible version) [S7][S7a].
  - §6.4 "Reliability of External Objective Evidence".
  - §6.4.5 "The Regulator is very clear that 'secret science' is not in the interests of transparent justice." [S7]
- **FSR-G-218 "Method Validation in Digital Forensics", Issue 2.** Crown Copyright 2020; GOV.UK page first published 9 June 2016 and updated 22 July 2024 [S6][S6a]. Verbatim extracts from the PDF:
  - §5.1.3: sources of misleading results include "a. Incompleteness – the inability to recover or find all the data", and inaccuracy (existence, alteration, association, corruption) and misinterpretation. These are cited to SWGDE's error-mitigation document.
  - §5.1.4: "the most common in many of the digital forensic applications is likely to be incompleteness… it is important that the forensic unit understands any limitations of the method and discloses them appropriately to the end user."
  - §6.1.3(c): "An update to a method (for example, new equipment, software version)… will require a risk assessment, targeting and usually testing the specific changes. If the risk assessment or testing determines that the change is significant then it may need full re-validation."
  - §6.3.8: "Detailed evaluations of tools… such as produced in the USA by the National Institute of Standards and Technology… can be of great assistance but do not replace the need for validation".
  - §6.4.3: "Small changes in a method such as a software version update, for instance, may change the output format."
  - §6.4.5: "Unmanaged changes can add unnecessary risk, may invalidate the procedure and/or the associated accreditation."
  - §7.3.3: "Acceptance criteria that demand 100 per cent in anything other than a data set designed for evaluating a method should not be agreed to."
  - §7.4.4: test data should include "a. Representative data types…; b. … data or character types… known to have caused problems… to provide this type of stress test; c. The quantity of data should be adequate…"
  - §7.4.6: "Data created for and generated during the validation should be stored for later audit."
  - §8.1.1: the report includes what is and is not validated, data used and accepted limitations, and whether the method is "fully approved, partially accepted or not recommended for use".
  - §8.2.1: "**A statement from a third party that the method is valid is not an acceptable alternative.**"
- **Status note.** The FSR guidance collection says its documents remain valid. This comes from a search-result snippet only, so it is PARTLY verified. FSR-G-218 cross-references legacy Code section numbers (e.g., "section 20.15 of the Codes"), so its clause references do not match v2 numbering.

#### 1.7 Regulator direction of travel (2025–2026)
- **DFSG (Digital Forensics Specialist Group) minutes, 15 May 2026** [S25]:
  - OFSR (Office of the FSR) intends Code **version 3** "to include all FSA's detailed within the Code". DIG 101, DIG 102 and DIG 401 are "expected to be brought into scope" (4.1.1).
  - DIG 100 "currently operates as a device-agnostic FSA, covering data from any source" (4.1.2). **Note:** this wording differs from the Code text and FSR-REP-0004 §4.8.35. Watch for this changing in v3.
  - The data security section "does not adequately address developments such as cloud-based systems, software as a service (SaaS), and platforms which require continuous connectivity" (5.1.2).
- **DFSG minutes, 2 Feb 2026:** "the group should assume that proposed changes would need to developed by the end of 2026" [S25a].
- **INFERENCE:** a v3 consultation could change cloud scope. EvidenceMesh should track it.

### 2. ISO/IEC 17025:2017 — method selection, verification, validation
Status: Edition 3 (2017-11, corrected 2018-03). "Last reviewed and confirmed in 2023. Therefore this version remains current." Stage 90.93 [S9].
Text quoted from the public IBR copy [S8]. Short quotes are for commentary; buy the standard for authoritative use.
- **3.8 verification** = "provision of objective evidence that a given item fulfils specified requirements".
- **3.9 validation** = "verification (3.8), where the specified requirements are adequate for an intended use".
- **7.2.1.3** The lab must use "the latest valid version of a method unless it is not appropriate or possible to do so."
- **7.2.1.5** "The laboratory shall verify that it can properly perform methods before introducing them by ensuring that it can achieve the required performance. Records of the verification shall be retained. If the method is revised by the issuing body, verification shall be repeated to the extent necessary."
- **7.2.1.7** Deviations must be "documented, technically justified, authorized, and accepted by the customer."
- **7.2.2.1** Validate "non-standard methods, laboratory-developed methods and standard methods used outside their intended scope or otherwise modified". Validation must be "as extensive as is necessary". Note 2 lists techniques, including "d) comparison of results achieved with other validated methods" and "e) interlaboratory comparisons".
- **7.2.2.2** "When changes are made to a validated method, the influence of such changes shall be determined and where they are found to affect the original validation, a new method validation shall be performed."
- **7.2.2.3** Performance characteristics must be relevant to customer needs. The note lists e.g. "repeatability or reproducibility, robustness against external influences".
- **7.2.2.4** Records: "a) the validation procedure used; b) specification of the requirements; c) determination of the performance characteristics of the method; d) results obtained; e) a statement on the validity of the method, detailing its fitness for the intended use."
- Related clauses:
  - **6.4.13(a)** equipment records must include "the identity of equipment, including software and firmware version".
  - **7.11.2** changes to software, including "modifications to commercial off-the-shelf software", "shall be authorized, documented and validated before implementation". Note 2 says COTS software "in general use within its designed application range can be considered to be sufficiently validated".
- **INFERENCE:** 7.2.2.2 and 7.11.2 are written for changes the lab makes or knows about. A silent provider API change is an "external influence" that a lab can only manage if it monitors for it (7.2.2.3 note: robustness). ILAC-G19 "Modules in a Forensic Science Process" is cited by the FSR Code [S2 ref 6]. It was not reviewed here.

### 3. ISO/IEC 27037, 27041, 27042, 27043 (paywalled; scope and headings from official previews [S10][S11])
| Standard | Title (verbatim) | Edition / status [S9] | Relevance |
|---|---|---|---|
| ISO/IEC 27037:2012 | "Guidelines for identification, collection, acquisition and preservation of digital evidence" | Ed.1, 2012-10. Confirmed 2018. Systematic review started 2023-07-15 and closed 2023-12-03; outcome not shown (stage 90.60) | Defines "acquisition" as "process of creating a copy of data within a defined set". Defines "digital evidence copy" as one that includes "verification means". Principles include auditability, repeatability, reproducibility and justifiability (§5.3.2–5.3.5, headings only). Scope lists device types; **no cloud/SaaS in its scope list** [S11]. |
| ISO/IEC 27041:2015 | "Guidance on assuring suitability and adequacy of incident investigative method" | Ed.1, 2015-06. Confirmed 2021. Systematic review 2026-04-15 to 2026-09-03; outcome not shown | See below |
| ISO/IEC 27042:2015 | "Guidelines for the analysis and interpretation of digital evidence" | Ed.1, 2015-06. Under systematic review 2026 | Scope: analysis "in a manner which addresses issues of continuity, validity, reproducibility, and repeatability", and "recording sufficient information to allow such processes to be subjected to independent scrutiny" [S11] |
| ISO/IEC 27043:2015 | "Incident investigation principles and processes" | Ed.1, 2015-03. Under systematic review 2025-07-15 to 2025-12-03 | Idealised process models from pre-incident preparation through to closure [S11] |

**ISO/IEC 27041 (what can be verified without buying it):**
- Scope (verbatim, from the preview [S10]): "This International Standard provides guidance on mechanisms for ensuring that methods and processes used in the investigation of information security incidents are 'fit for purpose'. It encapsulates best practice on defining requirements, describing methods, and providing evidence that implementations of methods can be shown to satisfy requirements. It includes consideration of how vendor and third-party testing can be used to assist this assurance process." Aims include "provide guidance on assessing the levels of validation required and the evidence required from a validation exercise" and "give guidance on how external testing and documentation can be incorporated in the validation process."
- Clause headings (verbatim TOC [S10]):
  - 5.5.3 Verification of requirements
  - 5.6.3 Uncertainty and risk evaluation
  - 5.8 Process Verification (5.8.2 processes, 5.8.3 tools)
  - 5.9 Process Validation (5.9.2 Comprehensive validation; 5.9.3 Sufficient validation; 5.9.4 Fully validated processes; 5.9.5 Failed validation)
  - 5.10 Confirmation
  - 5.12 Review and Maintenance
  - 6.2–6.4 In-house / External / Mixed assurance
  - 7.3 Producing Evidence of Validation
  - **7.4 Maintenance of Validation**
  - Annex A Examples
- Definitions seen in the preview:
  - "atomic": "performing a single function only".
  - "**black box testing**": "examining a process by using it to process known inputs and comparing the results against predicted outputs which reflect the requirements for the process".
- **UNVERIFIED:** the body text of 5.9, 5.12 and 7.4, including exactly what 27041 says about re-validation after change. Its normative force is "guidance" (title says "Guidance"), so it **does not "require"** anything in the conformity sense. The brief's phrase "what 27041 requires" should be read as "recommends".

### 4. SWGDE — current relevant documents (VERIFIED from PDFs on swgde.org [S12]–[S16])
| Doc ID | Title (verbatim) | Version / date | Status | Relevance |
|---|---|---|---|---|
| 18-Q-001 | Minimum Requirements for Testing Tools Used in Digital and Multimedia Forensics | **2.1 (March 7, 2024)** | Current | Core: tool categories, test types, frequency, documentation. **§5.1.2.4 Cloud Imagers.** [S14] |
| 12-Q-001 (per site slug) | SWGDE Establishing Confidence in Digital and Multimedia Evidence Forensic Results by Error Mitigation Analysis | **2.0 (November 20, 2018)** | Current | Error taxonomy (incompleteness, inaccuracy: existence, alteration, association, corruption; misinterpretation). Systematic vs random error. [S13] |
| 23-F-004 | Best Practices for Digital Evidence Acquisition, Preservation, and Analysis from Cloud Service Providers | **1.1 (1/13/2025)** | Current (v1 archived) | Cloud acquisition methods, incl. API. Post-acquisition completeness checks. [S15] |
| 21-F-001 | Best Practices for Acquiring Online Content | 1.1 (3/15/2024) | Current | Online/OSINT capture [S16] |
| 22-F-003 | Best Practices for Remote Collection of Digital Evidence from an Endpoint | 2.0 (3/4/2025) | Current | Remote endpoint collection [S16] |
| 18-Q-002 | SWGDE Requirements for Report Writing in Digital and Multimedia Forensics | 1.0 (November 20, 2018) | Current | Report contents [S16] |
| 19-Q-001 | SWGDE Establishing a Quality Management System for a Digital and Multimedia Organization under ISO-IEC 17025 or 17020 | 2.0 (June 17, 2021) | Current | QMS mapping [S16] |
| 10-Q-001 | SWGDE Minimum Requirements for Quality Assurance in the Processing of Digital and Multimedia Evidence | 1 (May 15, 2010) | Listed | QA baseline [S16] |
| 25-F-001 | Position on Timely Preservation via Digital Acquisition | 1.0 (3/3/2025) | Current | Preservation timing [S16] |
| (archived) | Recommended Guidelines for Validation Testing | **v2.0 (2014-09-05)** | **Archived** (archive page) | **The brief's "Recommended Guidelines for Validation Testing" is no longer current.** Superseded in practice by 18-Q-001. Formal supersession statement UNVERIFIED. [S12a] |

**Key SWGDE content (verbatim from [S14] unless noted):**
- §1: "Testing is often referred to as validation or verification testing. This document addresses testing to evaluate whether a tool or procedure performs as expected and to understand the limitations of tools."
- §2: "Testing may be performed in house or results may be adopted from another competent organization."
- §4: "Testing is not necessarily pass/fail. Some faults may be sufficiently severe that the tool is not appropriate for use, but other faults may only lead to limitations on how the tool is used…"
- **§5.1.2.4 Cloud Imagers:** "There are many types of cloud-based services with different APIs and interfaces. The procedures and tools used to gain access to cloud-based data changes frequently. Additionally, cloud services change often, making stored known data subject to change. ▪ Testing type: Testing should use a combination of known dataset (when practical) and empirical observation. Empirical testing should be done by an experienced analyst. ▪ Frequency: At time of use ▪ Tester: Lab"
- §5.1.2.3 Network connection and extraction applications (e.g., F-Response, Nuix): known dataset; "Major releases"; "Lab, 3rd party organization".
- §5.1.2.2 Mobile imagers: "no mobile forensic tools are capable of acquiring all data from all mobile phones"; "Known dataset testing should be supplemented with empirical testing."
- **§6 Documentation of Testing Results:** "Purpose and scope of testing (identify tool or technique); Who performed the testing; Date; Testing procedure used or scenarios; Datasets or other testing material used, including expected results; Results and a description of anomalies and their significance; Identified limitations". "Documentation of 3rd party organization testing should include a reference to the test report or results."
- **Appendix A** defines three test types: Known Dataset ("provides the tool being tested with known input and examines the output…"), Comparison Testing ("at least two tools") and Empirical Testing.
- **Appendix B:** as of 23 March 2018, Federated Testing covered disk imaging, write blocking and mobile acquisition. Vendor testing documentation "will not generally be available".
- **23-F-004 §11** [S15]: "Verify the acquisition has acquired (or the provider has produced) all of the expected data…". "If a provider has digitally signed their production or provided hash values, verify the signature or hash values."
  - §8.2: native export tools "may not be as complete as compared to if the data had been received directly from the cloud service provider through legal process".
  - §12: cloud timestamps "may not be accurately reflective of the original evidence".
  - §8.3: token-based access is "a complex legal issue".
- **12-Q-001 abstract** [S13]: "Digital forensics – being based on computer science – is far more prone to systematic than random errors." "When error rates can be calculated, they should be included in the overall error mitigation analysis."
- SWGDE asks for notification when its documents are introduced as exhibits, and quotes must include the version number (cover page of each doc).

### 5. NIST CFTT (Computer Forensics Tool Testing)
- **Methodology** [S17][S18]. CFTT aims to "establish a methodology for testing computer forensic tools by the development of functional specifications, test procedures, test criteria, and test sets" (CDX spec §1). Requirements → test assertions ("statements of conditions that are then checked after a test case is run") → test cases ("a test protocol and the expected test results"). It is run with DHS S&T, which publishes the reports. The CFTT landing page was updated 1 May 2026 [S18].
- **CDX spec — "Cloud & Remotely Stored Data Extraction (CDX) Using Account Credentials: Specification, Test Assertions, and Test Cases"** [S17]:
  - v1.0 is dated October 2022 (the NIST file path is 2022/10/26). v1.1 is dated January 2025 and "provides additional test assertions to address social media applications: Discord, Reddit, Telegram and Signal."
  - Core requirements CDX-CR-01..05. **CDX-CR-04:** "The tool shall report all extracted artifacts from a cloud-based service."
  - Core assertion **CDX-CA-04:** "The tool presents acquired data accurately and completely." Its conformance indicator: "The tool reports all requested artifacts." CA-05/06 cover English and non-English text rendering, with a fixed multilingual test list.
  - Services tested: "Storage: Google Drive, iCloud, and One Drive; Email: Gmail, and Outlook; Location: Google Maps; Productivity: Google Calendar, Google Contacts, iCloud Contacts; Social Media and Messaging: Facebook, Twitter, WhatsApp, Instagram, TikTok, Discord, Reddit, Telegram, Signal."
  - §5 notes "there are more applications and associated artifacts than is practical to test" and that 2FA can break authentication.
  - Test data "is created dynamically on-the-fly" per **NIST IR 8471** "Cloud Test Data Creation and Population Document", Version 1.0, Draft Stage 1, June 2023, by R. Ayers [S20].
- **Reports** [S19]. The DHS page "Cloud Data Extraction" (last updated 04/10/2025) lists 8 reports. All dates below are listing dates.
  - GMDSoft MD-CLOUD v1.8.13.704 (11/06/2024)
  - Cellebrite PA v10.0.100.93 – UFED Cloud v7.66.0.9 (11/06/2024)
  - Paraben E3 Universal v3.8 Cobalt (09/27/2024)
  - **Magnet Axiom v8.0.0.39753 (09/27/2024)**
  - Oxygen Forensic Detective v16.1.0.172 – Cloud Extractor v10.1.0.114 (05/13/2024)
  - Oxygen v15.5.0.110 – Cloud Extractor v9.5.0.19 (01/04/2024)
  - Cellebrite PA UFED Cloud 7.62.2.9 (01/04/2024)
  - **Magnet Axiom v6.11.0.34807 (11/13/2023)**
- **Federated Testing** [S21] is "an expansion of the Computer Forensics Tool Testing (CFTT) Program". Its test suites cover "disk imaging, forensic media preparation, forensic string search, hardware write blocking" and mobile extraction, with deleted file recovery and file carving planned. **No cloud test suite.** Shared reports are reviewed by CFTT staff before publication. Page updated 13 April 2026.
- **Limits (mix of VERIFIED and INFERENCE):**
  1. Each report names an exact build (VERIFIED). Results apply to that build, and the internal "results apply only to…" wording is UNVERIFIED because DHS PDFs returned 403/404 to our fetcher.
  2. Point-in-time and consumer-credential scope only. No Slack, Teams, SharePoint, Exchange Online mailbox via admin/Graph, Google Workspace domain-wide or Vault, or Purview (VERIFIED from the spec's service list).
  3. Report cadence is roughly 1–5 per year for cloud (VERIFIED from the listing). The lag between tool release and report is UNVERIFIED: AXIOM 6.11's release date was not captured.
  4. Artifact lists are narrow, e.g., OneDrive "Filename / File content…". There are no edit, version, deletion, reaction or permission semantics in the spec excerpt reviewed (INFERENCE from Appendix A excerpt).
  5. FSR-G-218 §6.3.8: NIST evaluations "do not replace the need for validation" [S6].

### 6. What a validation record looks like in practice, and what auditors and opposing experts ask for
- **UK (criminal):** the structure is fixed by FSR Code 24.3.8 steps, the 24.12.2 report contents, the 24.13 statement (≤2 sides A4), the 24.14 library and 24.10 retention [S2]. FSR-G-218 §8 adds what is and isn't validated, accepted limitations, "fully approved, partially accepted or not recommended", and recommendations for use, ongoing QA and impact on other methods [S6]. UKAS assesses this as part of ISO 17025 and FSR schedules [S26].
- **Police Digital Service (PDS) central validation:** PARTLY VERIFIED, from search snippets only. A G-Cloud 14 listing describes PDS Digital Forensics Programme solutions "Validation, Pathway and Automation". A Contracts Finder notice describes a central "validation and GTD service" meant to reduce the ISO 17025/FSR validation burden. A May 2024 "FY25 Validation Services" award went to CCL Forensics. Direct pages returned 403/404, so contents and current status are UNVERIFIED [S27].
- **What an auditor (UKAS/assessor) is likely to ask for** (INFERENCE grounded in the clauses cited):
  - End-user requirements and specification.
  - A risk assessment (FMEA) cross-referenced to controls (97.4.5).
  - Acceptance criteria fixed *before* testing (24.8.1).
  - Evidence the method was not modified during validation (24.3.7).
  - Independent evaluation and sign-off (24.11, 24.10.1e).
  - The exact configuration tested (97.4.10; ISO 6.4.13a).
  - Change control records and impact assessments for every update (24.9.18, 97.4.11–12; ISO 7.2.2.2, 7.11.2).
  - Stored test data (FSR-G-218 7.4.6).
  - Evidence of ongoing monitoring (24.15.1f).
  - Verification records when relying on third-party data (24.3.2; ISO 7.2.1.5).
- **What an opposing expert typically probes** (INFERENCE):
  - Was the tool or method validated for *this* data source, version and configuration on *this* date?
  - What are the known limitations and false negatives (incompleteness is the dominant digital risk per FSR-G-218 §5.1.4)?
  - Was the validation library disclosed? (24.14.4)
  - Is there a known or potential error rate? (FRE 702 note; SWGDE 12-Q-001)
  - Were timestamps and metadata altered? (SWGDE 23-F-004 §12; FSR 97.4.11 date-stamp example)
  - Was the export complete? (23-F-004 §11)
- UK Criminal Practice Directions 2023 direction 7.1.2 (factors for reliability of expert evidence) is cited by FSR Code 24.4.3 and 24.14.1b [S2]. **Its text was not retrieved (UNVERIFIED).**

### 7. United States — authentication, reliability, eDiscovery guidance (summaries; **not legal advice**)
- **FRE 901** [S22]:
  - 901(a): "the proponent must produce evidence sufficient to support a finding that the item is what the proponent claims it is."
  - **901(b)(9):** "Evidence describing a process or system and showing that it produces an accurate result." The advisory note says Example (9) is "designed for situations in which the accuracy of a result is dependent upon a process or system".
- **FRE 902(13)** [S23]: "A record generated by an electronic process or system that produces an accurate result, as shown by a certification of a qualified person that complies with the certification requirements of Rule 902(11) or (12). The proponent must also meet the notice requirements of Rule 902(11)."
- **FRE 902(14)** [S23]: "Data copied from an electronic device, storage medium, or file, if authenticated by a process of digital identification, as shown by a certification of a qualified person…"
  - The 2017 note on hash values: "If the hash values for the original and copy are the same, it is highly improbable that the original and copy are not identical."
  - The certification establishes **authenticity only**. "The opponent remains free to object to admissibility of the proffered item on other grounds—including hearsay, relevance, or in criminal cases the right to confrontation." "A challenge to the authenticity of electronic evidence may require technical information about the system or process at issue, including possibly retaining a forensic technical expert".
  - Quotes above were obtained via LII through a fetch tool. Re-check the wording against LII before any external publication.
- **FRE 702 (amended effective 1 Dec 2023)** [S24]:
  - The proponent must demonstrate "that it is more likely than not that" (a)–(d) are met. (d) is "the expert's opinion reflects a reliable application of the principles and methods to the facts of the case."
  - The 2023 note rejects the view that sufficiency of basis and application of methodology "always go to weight and not admissibility".
  - For forensic evidence, the judge "should (where possible) receive an estimate of the known or potential rate of error of the methodology employed".
  - The 2000 note lists the Daubert factors: testability, peer review, "known or potential rate of error", "existence and maintenance of standards and controls", and general acceptance.
- **Proposed FRE 707 (machine-generated evidence):** published for comment 15 Aug 2025, with comments to 16 Feb 2026. Current status as of Dec 2026 is **UNVERIFIED** (search snippets suggest it is still under committee consideration) [S28].
- **Sedona Conference:**
  - *The Sedona Principles, Third Edition* (October 2017) [S29]. Principle 6, as quoted in a secondary source: "[r]esponding parties are best situated to evaluate the procedures, methodologies, and technologies appropriate for preserving and producing their own electronically stored information" [S29a]. Principle 5 (paraphrase, from catalogue fragment): preservation needs reasonable, good-faith efforts, and parties need not take "every conceivable step" (exact text UNVERIFIED).
  - *Commentary on ESI Evidence & Admissibility, Second Edition* (October 2020; First Edition March 2008). It reflects the 2017 and 2019 FRE amendments including 902(13)–(14), and includes an appendix checklist of authentication methods. It quotes *Lorraine v. Markel* that "it makes little sense to go to all the bother and expense" of e-discovery only to have evidence excluded [S30].
  - *Commentary on Achieving Quality in the E-Discovery Process* (Dec 2013; public comment version May 2009) and *Commentary on Defense of Process* (public comment version Sept 2016; final version date UNVERIFIED) [S31]. Their content on sampling and validation was **not reviewed** in this session.
- **INFERENCE for product:** US courts do not require independent drift monitoring. EvidenceMesh's evidence is most useful as (i) supporting material for a 901(b)(9) or 902(13) showing that the *collection process* "produces an accurate result", (ii) error-rate and limitation data for Rule 702 challenges, and (iii) "defense of process" documentation in eDiscovery disputes.

### 8. EU and other jurisdictions
- **ENFSI-BPM-FIT-01, "Best Practice Manual for the Forensic Examination of Digital Technology", Version 01, November 2015** [S32]:
  - It formally recommends that the Forensic IT WG "only consider validating processes, rather than tools".
  - "no laboratory should seek to directly utilise casework as a primary source of reference test set in order to validate a process as the ground truth will not be known".
  - "even an extremely well constructed test set can only test a very limited (sample) number of possible permutations".
  - It refers to ENFSI QCC-VAL-002 for general validation guidance. No newer FIT edition was found on the ENFSI BPM page (UNVERIFIED whether one exists).
- **Australia (NIFS, AS 5388 series), Canada, others:** **not researched (search budget exhausted). UNVERIFIED.**

---

## Verification of the brief's claims
| Claim (brief §3.2 / §3.3) | Status | Evidence |
|---|---|---|
| UK FSR Code of Practice v2 in force 2 October 2025 | **VERIFIED** | Code p.3 "comes into force on 00:01 on the 2nd of October 2025" [S2]. GOV.UK [S1]. |
| Code v2 "requires method validation and risk assessment when tools change" | **VERIFIED** | 24.9.18 ("impact of the change shall be risk assessed"), 24.9.19 (revalidation), 97.4.10–97.4.12 [S2] |
| "a section around §97" | **VERIFIED** (with clarification) | §97 = "Digital forensics" FSA-specific requirements (pp. 289–295). Change clauses 97.4.10–12. The general validation chapter is §24 [S2]. |
| Scope exclusions for some cloud acquisitions | **VERIFIED** | 70.5.1(l),(m) and (i) COPO; 85.5.1(b)–(d) [S2] |
| "consultation response Annex B" | **PARTLY** | Annex B listing cloud exclusions is in the **v1 (2023)** consultation report [S5]. The **v2** response FSR-REP-0004's Annex B is "List of section changes" [S4]. |
| "FSR-REP-0004 §4.8.35" | **PARTLY** | Exists and is relevant: DIG 100 is "about seized or surrendered devices or data obtained from such devices" [S4]. It does **not** mention cloud explicitly. |
| ISO/IEC 17025 = lab accreditation | **VERIFIED** | Title "General requirements for the competence of testing and calibration laboratories". Confirmed 2023 [S8][S9]. |
| ISO/IEC 27037/27041/27042/27043 = evidence handling / method assurance / analysis / investigation process | **VERIFIED** | Titles and scopes from previews [S10][S11] |
| "Check exactly what 27041 requires for validating methods" | **PARTLY / UNVERIFIED** | 27041 is *guidance* (no "requirements"). Scope and clause headings verified. Body text of 5.9/5.12/7.4 paywalled. |
| NIST CFTT publishes test reports for cloud data extraction tools | **VERIFIED** | DHS "Cloud Data Extraction" page lists 8 reports [S19]; CDX spec [S17] |
| "Magnet AXIOM v6.11 (published November 2023)" | **VERIFIED** (listing date) | "Test Results for Cloud Data Extraction Tool-Magnet Axiom v6.11.0.34807 … 11/13/2023" [S19]. Internal report date UNVERIFIED (PDF not retrievable). |
| CFTT limits: one-off, version-specific, delayed | **PARTLY** | Version-specific and point-in-time: VERIFIED. Federated Testing has no cloud module: VERIFIED [S21]. "Delayed" (release-to-report lag): UNVERIFIED. |
| SWGDE documents on tool validation and error mitigation exist | **VERIFIED** | 18-Q-001 v2.1 (2024); Error Mitigation v2.0 (2018). The "Recommended Guidelines for Validation Testing" v2.0 (2014) is **archived** [S12a][S13][S14]. |
| UK Police Digital Service validation (G-Cloud), police-only | **PARTLY** | Snippets show PDS "Validation" solution on G-Cloud 14 and a central "validation and GTD service" [S27]. Pages not directly retrievable. "Police-only" UNVERIFIED. |
| Interpol review (Reedy 2026), FOREST (2026), Met Magnet £450k orders | **NOT ASSESSED HERE** | Out of scope for this document (see 03-prior-art / 06-buyers) |

---

## What a validation record must contain
A concrete checklist that EvidenceMesh's "validation evidence pack" (`docs/methodology/`, signed run manifest) can map to. Source labels: **[FSR-C]** = FSR Code v2 [S2]; **[FSR-G218]** [S6]; **[ISO17025]** [S8]; **[SWGDE]** = 18-Q-001 v2.1 [S14] unless noted; **[27041]** headings only [S10]; **[CFTT]** [S17]. Items marked ★ are things only the *customer* (forensic unit) can do. EvidenceMesh can supply inputs or templates.

**A. Identification and scope**
1. Title and unique identifier — [FSR-C 24.12.2a]
2. Date of report — [FSR-C 24.12.2m]; date of testing — [SWGDE §6]
3. Purpose and scope of testing (tool/technique identified); what is and is not validated — [SWGDE §6], [FSR-G218 8.1.1b]
4. End-user requirements (single, testable, essential/desirable) ★ (EvidenceMesh supplies templates) — [FSR-C 24.4.4–24.4.5, 24.12.2b], [ISO17025 7.2.2.4b]
5. Specification incl. what the method "can and cannot be used for" — [FSR-C 24.5, 24.12.2b]

**B. Configuration under test**
6. Name, version number and manufacturer of equipment and software used — [FSR-C 24.12.2c], [ISO17025 6.4.13a "software and firmware version"]
7. Full configuration. For cloud, add provider API version/endpoint, auth scopes, tenant settings, region, licence SKU, client library versions (INFERENCE extension) — [FSR-C 97.4.10]
8. Relevant settings used during testing — [SWGDE 5.1.2.1 "Document the relevant settings"]

**C. Risk and acceptance criteria**
9. Risk assessment (method-level, FMEA recommended), version-controlled, cross-referenced to controls — [FSR-C 24.6, 24.12.2f, 97.4.1–97.4.5]
10. Error categories covered: incompleteness; inaccuracy (existence, alteration, association, corruption); misinterpretation — [SWGDE Error Mitigation v2.0], [FSR-G218 5.1.3]
11. Acceptance criteria fixed *before* testing; clearly stated; tolerances — [FSR-C 24.8.1–24.8.2]; avoid 100% criteria except for purpose-built data sets — [FSR-G218 7.3.3]

**D. Plan, data and execution**
12. Validation/verification plan (functional and performance requirements, parameters, criteria); plan sign-off by an independent person ★ — [FSR-C 24.9.1, 24.9.5, 24.12.2e]
13. Validation procedure used — [ISO17025 7.2.2.4a]
14. Datasets or test material, **including expected results** (known dataset / ground truth); stress data (problem characters and types); stored for later audit — [SWGDE §6, App. A], [FSR-G218 7.4.4, 7.4.6], [CFTT CA-05/06 multilingual list]
15. Test cases traceable to requirements and assertions — [CFTT spec structure], [27041 5.5.3 heading]
16. Who performed the testing; personnel names/signatures; for adopted data, the organisation that originally validated — [SWGDE §6], [FSR-C 24.12.2d]

**E. Results**
17. Summary of experimental work and outcomes, detailed enough for independent replication — [FSR-C 24.12.2g]
18. Conformity with acceptance criteria: expected vs actual, pass/fail — [FSR-C 24.12.2i]
19. Determined performance characteristics (e.g., completeness/recall per artifact type, repeatability) — [ISO17025 7.2.2.3–7.2.2.4c]
20. Anomalies and their significance — [SWGDE §6]
21. Limitations/constraints; known false negatives — [FSR-C 24.12.2j, 97.4.14f], [SWGDE §6 "Identified limitations"], [FSR-G218 5.1.4]
22. Raw data available for inspection — [FSR-C 24.12.1]
23. Review reports; independent evaluation by people not involved in development ★ — [FSR-C 24.11, 24.12.2h, 24.12.3]

**F. Conclusion and use**
24. Statement on validity / fitness for intended use ★ (the customer's statement; a third-party statement is "not an acceptable alternative") — [ISO17025 7.2.2.4e], [FSR-C 24.13], [FSR-G218 8.2.1]
25. Status: fully approved / partially accepted / not recommended — [FSR-G218 8.1.1e]
26. Caveats, approved uses, inadvisable circumstances, additional work — [FSR-C 24.13.3]
27. Recommendations incl. ongoing QA regime — [FSR-C 24.12.2l], [FSR-G218 8.1.1g]
28. Related published papers and similar methods; reference to 3rd-party test reports (e.g., CFTT) — [FSR-C 24.12.2k], [SWGDE §6]

**G. Change control and lifecycle**
29. Change/impact assessment for each change, verified against original validation, authorised — [FSR-C 24.9.18, 97.4.11], [ISO17025 7.2.2.2, 7.11.2]
30. Revalidation trigger decision ("potential to influence the results") — [FSR-C 24.9.19]; re-verification when the issuing body revises the method — [ISO17025 7.2.1.5]
31. Monitoring mechanism showing the method "remains under satisfactory control" — [FSR-C 24.15.1f]; maintenance of validation — [27041 7.4 heading]
32. Retention: report summary 30 years after last use of method; full record at least for the method's functional life — [FSR-C 24.10.1, 24.12.4]
33. Disclosability: prepared on the basis that it may be disclosed; no commercial-in-confidence shield — [FSR-C 24.14.4], [FSR-G201 6.4.5 "secret science"]

---

## Vocabulary map
| Term | Definition (source) | Q/P |
|---|---|---|
| Validation | "the process of providing objective evidence that a method or procedure is fit for the specific purpose intended" — FSR Code 24.1.2 [S2]. Glossary: "…a method, process or device…" [S2 §103]. ISO 17025 3.9: "verification (3.8), where the specified requirements are adequate for an intended use" [S8] | Quote |
| Verification | "confirmation, through the documented assessment of existing objective evidence or through experiment, that a method is fit (or remains fit) for the specific purpose intended" — FSR Code 24.1.3. ISO 17025 3.8: "provision of objective evidence that a given item fulfils specified requirements" | Quote |
| Re-verification / revalidation | Revalidation "shall be carried out when changes are assessed to have the potential to influence the results obtained" — FSR Code 24.9.19. Re-verification when an infrequent method's components change or it was last used >12 months ago — 24.2.14 | Quote / Para |
| Method | "A method is a logical sequence of operations or analysis which may include the use of software, hardware, tools and actions by the practitioner." — FSR Code 97.3.1. ISO 17025 7.2.1.1 note: synonymous with "measurement procedure" (ISO/IEC Guide 99) | Quote / Para |
| Process vs tool | ENFSI-FIT-01: validate "processes, rather than tools" [S32]. FSR-G-218 §3.1.1: "A method includes the interaction of the operator and may include multiple tools or none." [S6] | Quote |
| Adopted method | Method validated elsewhere and verified by the unit against its own requirements — FSR Code 24.9.11–24.9.15, 97.4.7 | Para |
| Developmental validation | "The validation typically performed on a new or novel methodology (typically by the developer of the method…)" — FSR Code glossary | Quote |
| End user | "Anyone who works within a forensic unit or the CJS who will receive the output from a forensic unit." — FSR Code glossary | Quote |
| End-user requirement | Single, testable, says what not how, essential/desirable, plain language — FSR Code 24.4.5 | Para |
| Specification | Translates requirements into "what is to be tested in the validation study… what the method can and cannot be used for" — FSR Code 24.5.2 | Quote |
| Acceptance criteria | Set "in advance of the experimental part", "clearly stated", based on specification and risk analysis — FSR Code 24.8.1. No glossary definition found | Quote |
| Risk assessment | Identify "the possible impact on the CJS of any errors in the method" — FSR Code 24.6.1. FMEA suggested — 24.6.2, 97.4.4 | Quote |
| Known limitations | Report "any limitations/constraints applicable" — FSR Code 24.12.2j. "Identified limitations" — SWGDE 18-Q-001 §6. Users aware of "limitations and false negatives" — 97.4.14f | Quote |
| Incompleteness | "the inability to recover or find all the data" — FSR-G-218 5.1.3a. "All the relevant information has not been acquired or found by the tool." — SWGDE Error Mitigation v2.0 | Quote |
| Inaccuracy (existence / alteration / association / corruption) | SWGDE Error Mitigation v2.0 abstract [S13]. FSR-G-218 5.1.3b | Para |
| Systematic vs random error | Digital forensics "is far more prone to systematic than random errors" — SWGDE [S13] | Quote |
| Known dataset test | "provides the tool being tested with known input and examines the output to see if it matches or correctly processes the input" — SWGDE 18-Q-001 App. A | Quote |
| Black box testing | "examining a process by using it to process known inputs and comparing the results against predicted outputs which reflect the requirements for the process" — ISO/IEC 27041 3.2 [S10] | Quote |
| Comparison / empirical testing | SWGDE 18-Q-001 App. A (at least two tools / corroborating output against other data) | Para |
| Test assertion / test case | "statements of conditions that are then checked after a test case is run"; test case = "a test protocol and the expected test results" — NIST CDX [S17] | Quote |
| Acquisition | "process of creating a copy of data within a defined set" — ISO/IEC 27037 3.1 [S11] | Quote |
| Digital evidence copy | A copy that includes "both the digital evidence and verification means" — ISO/IEC 27037 3.6 | Quote |
| Statement of validation completion | Short (≤2 sides A4) plain-language executive summary incl. "strengths, weaknesses, and limitations" — FSR Code 24.13.1. Must come from the implementing organisation, not a third party — FSR-G-218 8.2.1 | Quote |
| Validation/verification library | Specification, supporting literature, risk assessment, plan, report, approval record, statement — FSR Code 24.14.1 | Para |

**Product glossary recommendation (INFERENCE):**
- EvidenceMesh outputs = **"validation evidence" / "verification data" / "test results" / "drift detected"**.
- Never call them "validation", "statement of validity", "certified" or "compliant". Those are the customer's acts.

---

## Sources
All accessed 2026-12-15.
- [S1] GOV.UK, "Forensic science activities: statutory code of practice (version 2)". https://www.gov.uk/government/publications/forensic-science-activities-statutory-code-of-practice-version-2
- [S2] Forensic Science Regulator, *Code of Practice, Version 2* (May 2025), PDF, 388 pp. https://assets.publishing.service.gov.uk/media/68401f4be550203c8209cce9/2025_05_20_Code_of_Practice_final.pdf
- [S3] Forensic Science Regulator Act 2021, s11. https://www.legislation.gov.uk/ukpga/2021/14/section/11
- [S4] FSR, *Report: Statutory consultation on the Code of Practice version 2*, FSR-REP-0004 Issue 1 (2025). https://assets.publishing.service.gov.uk/media/67e12324c6194abe97358c80/Code_of_practice_consultation_response_report_FINAL__1_.pdf ; outcome page https://www.gov.uk/government/consultations/forensic-science-code-of-practice-version-2
- [S5] FSR, *Report on the consultation on the statutory Code of Practice…* (2023), Annex B "List of Exclusions". https://assets.publishing.service.gov.uk/media/63dd03e88fa8f57fc12e2cbf/Code_Consultation_Report_final.pdf
- [S6] FSR, *Method Validation in Digital Forensics*, FSR-G-218 Issue 2. https://assets.publishing.service.gov.uk/media/5f6ca608d3bf7f7231ac65e0/218_Method_Validation_in_Digital_Forensics_Issue_2_New_Base_Final.pdf ; [S6a] page https://www.gov.uk/government/publications/method-validation-in-digital-forensics
- [S7] FSR, *Validation*, FSR-G-201 Issue 2. https://assets.publishing.service.gov.uk/media/5f6b1a3de90e077ca292204f/201_-_FSR-G-201_Validation_Guidance_Issue_2.pdf ; [S7a] page https://www.gov.uk/government/publications/forensic-science-providers-validation
- [S8] ISO/IEC 17025:2017 (public IBR "edict of government" copy). https://law.resource.org/pub/us/cfr/ibr/inc/iec/iec.17025.2017.pdf
- [S9] ISO catalogue lifecycle pages (via committee.iso.org): 17025 https://committee.iso.org/standard/66912.html ; 27037 https://committee.iso.org/standard/44381.html ; 27041 https://committee.iso.org/standard/44405.html ; 27042 https://committee.iso.org/standard/44406.html ; 27043 https://committee.iso.org/standard/44407.html (www.iso.org returned HTTP 403 to our client.)
- [S10] IEC/VDE preview, ISO/IEC 27041:2015 (TOC, intro, scope, defs 3.1–3.2). https://www.vde-verlag.de/iec-normen/preview-pdf/info_isoiec27041%7Bed1.0%7Den.pdf ; IEC webstore https://webstore.iec.ch/publication/22756
- [S11] IEC/VDE previews: ISO/IEC 27037 https://www.vde-verlag.de/iec-normen/preview-pdf/info_isoiec27037%7Bed1.0%7Den.pdf ; 27042 https://www.vde-verlag.de/iec-normen/preview-pdf/info_isoiec27042%7Bed1.0%7Den.pdf ; 27043 https://www.vde-verlag.de/iec-normen/preview-pdf/info_isoiec27043%7Bed1.0%7Den.pdf
- [S12] SWGDE published complete listing. https://www.swgde.org/documents/published-complete-listing/ ; [S12a] archived "Recommended Guidelines for Validation Testing v2" https://www.swgde.org/guidelines-validation-testing-v2-archive/ (PDF https://swgde.org/wp-content/uploads/2025/12/2014-09-05-SWGDE-Recommended-Guidelines-for-Validation-Testing-V2-0.pdf)
- [S13] SWGDE, *Establishing Confidence in Digital and Multimedia Evidence Forensic Results by Error Mitigation Analysis*, v2.0 (2018-11-20). https://www.swgde.org/wp-content/uploads/2023/11/2018-11-20-SWGDE-Establishing-Confidence-in-DME.pdf
- [S14] SWGDE 18-Q-001-2.1, *Minimum Requirements for Testing Tools Used in Digital and Multimedia Forensics*, v2.1 (2024-03-07). https://www.swgde.org/wp-content/uploads/2024/04/2024-03-07-SWGDE-Minimum-Requirements-for-Testing-Tools-Used-in-Digital-and-Multimedia-Forensics-18-Q-001-2.1.pdf
- [S15] SWGDE 23-F-004-1.1, *Best Practices for Digital Evidence Acquisition, Preservation, and Analysis from Cloud Service Providers*, v1.1 (2025-01-13). https://www.swgde.org/wp-content/uploads/2025/02/SWGDE-23-F-004-1.1-Best-Practices-for-Digital-Evidence-Acquisition-Preservation-and-Analysis-from-Cloud-Service-Providers.pdf
- [S16] Other SWGDE PDFs:
  - 21-F-001-1.1 https://www.swgde.org/wp-content/uploads/2024/04/2024-03-15-SWGDE-Best-Practices-for-Acquiring-Online-Content-21-F-001-1.1.pdf
  - 22-F-003-2.0 https://www.swgde.org/wp-content/uploads/2025/03/2025-03-04-Best-Practices-for-Remote-Collection-of-Digital-Evidence-from-an-Endpoint-22-F-003-2.0.pdf
  - 18-Q-002 https://www.swgde.org/wp-content/uploads/2023/11/2018-11-20-SWGDE-Requirements-for-Report-Writin.pdf
  - 19-Q-001 v2.0 https://www.swgde.org/wp-content/uploads/2023/11/2021-06-17-SWGDE-Establishing-a-Quality-Management-System-for-a-Digital-and-Multimedia-Organization-under-ISO-IEC-17025-or-17020_v.2.0.pdf
  - 10-Q-001 https://www.swgde.org/wp-content/uploads/2023/11/2010-05-15-SWGDE-Minimum-Requirements-for-Quality-Assurance-in-the-Processing-of-Digital-and-Multimedia-Evidence.pdf
  - 25-F-001 https://www.swgde.org/wp-content/uploads/2025/03/2025-03-03-Position-on-Timely-Preservation-via-Digital-Acquisition-25-F-001-1.0.pdf
- [S17] NIST CFTT, *Cloud & Remotely Stored Data Extraction (CDX) Using Account Credentials: Specification, Test Assertions, and Test Cases*, v1.1 (Jan 2025) https://www.nist.gov/document/cloud-data-extraction-specification-test-assertions-and-test-cases-v11 ; v1.0 (Oct 2022) https://nist.gov/document/cftt-document-cloud-remotely-stored-data-extraction-cdx-3-using-account-credentials ; report template https://nist.gov/document/cloud-data-extraction-template
- [S18] NIST CFTT program page (updated May 1, 2026). https://www.nist.gov/itl/ssd/software-quality-group/computer-forensics-tool-testing-program-cftt
- [S19] DHS S&T, "Cloud Data Extraction" (CFTT reports list; last updated 04/10/2025). https://www.dhs.gov/science-and-technology/publication/cloud-data-extraction ; CFTT reports hub https://www.dhs.gov/nist-cftt-reports
- [S20] NIST IR 8471, *Cloud Test Data Creation and Population Document*, v1.0 Draft Stage 1 (June 2023). https://www.nist.gov/document/cloud-test-data-creation-and-population-document07june2023version1
- [S21] NIST CSRC, "Federated Testing" (updated April 13, 2026). https://csrc.nist.gov/Projects/mobile-forensics/federated-testing
- [S22] Cornell LII, Federal Rules of Evidence Rule 901. https://www.law.cornell.edu/rules/fre/rule_901
- [S23] Cornell LII, Rule 902 (incl. 2017 Committee Notes). https://www.law.cornell.edu/rules/fre/rule_902
- [S24] Cornell LII, Rule 702 (incl. 2000 and 2023 Committee Notes). https://www.law.cornell.edu/rules/fre/rule_702
- [S25] FSR Digital Forensics Specialist Group minutes, 15 May 2026. https://assets.publishing.service.gov.uk/media/6a72f2508a340ed57ba47700/Digital_Forensics_Specialist_Group_Minutes_15_May_2026.pdf ; [S25a] 2 Feb 2026 https://assets.publishing.service.gov.uk/media/6a579a982f6185941a9a65c3/Digital_Forensics_Specialist_Group_Minutes_2_February_2026.pdf
- [S26] UKAS technical bulletin, "Forensic Science Regulator Code of Practice – Transition from Version 1 to Version 2" (14 May 2025). https://www.ukas.com/resources/technical-bulletins/fsr-cop-transition/
- [S27] Search-result snippets only (pages returned 403/404): G-Cloud listing https://www.applytosupply.digitalmarketplace.service.gov.uk/g-cloud/services/726878665359529 ; Contracts Finder https://www.contractsfinder.service.gov.uk/Notice/5623eb43-d1e1-4c9f-89e5-157937a6944f ; award https://bidstats.uk/tenders/2024/W22/823525647
- [S28] US Courts, Evidence Rules hearing packet Jan 29 2026 (search snippet) https://www.uscourts.gov/sites/default/files/document/jan-29-hearing-schedule-and-testimony-packet.pdf ; Proskauer commentary https://www.proskauer.com/blog/machine-generated-evidence-challenges-the-federal-rules-inside-the-contested-proposed-federal-rule-of-evidence-707
- [S29] The Sedona Conference, *The Sedona Principles* publication page (Third Edition, October 2017). https://thesedonaconference.org/publication/The_Sedona_Principles ; [S29a] secondary quote of Principle 6 in GWU-hosted article https://www.law.gwu.edu/media/17236
- [S30] eDiscovery Today, 26 Oct 2020, on Sedona *Commentary on ESI Evidence & Admissibility, Second Edition*. https://ediscoverytoday.com/2020/10/26/heres-another-sedona-conference-commentary-this-time-on-esi-evidence-admissibility-ediscovery-best-practices/ ; publication page https://d10.thesedonaconference.org/publication/Commentary_on_ESI_Evidence_and_Admissibility (503 at access)
- [S31] Sedona, *Commentary on Achieving Quality in the E-Discovery Process* https://d10.thesedonaconference.org/publication/Commentary_on_Achieving_Quality_in_the_E-Discovery_Process ; *Commentary on Defense of Process* (PCV Sept 2016) https://thesedonaconference.org/sites/default/files/publications/Commentary-on-Defense-of-Process.pdf
- [S32] ENFSI-BPM-FIT-01, *Best Practice Manual for the Forensic Examination of Digital Technology*, Version 01, Nov 2015. https://enfsi.eu/wp-content/uploads/2016/09/1._forensic_examination_of_digital_technology_0.pdf ; BPM index https://enfsi.eu/documents/best-practice-manuals/

---

## Confidence
| Area | Confidence | Why |
|---|---|---|
| FSR Code v2 clauses (§24, §70, §85, §97, §18, §26, §31) | **High** | Read directly from the official PDF text. Clause numbers and quotes copied verbatim. |
| FSR consultation docs (Annex B, §4.8.35) | **High** | Read directly from both PDFs |
| FSR-G-218 / G-201 content | **High** for quoted paragraphs (PDF). **Medium** on currency (pre-v2 guidance, legacy section numbers) |
| ISO/IEC 17025 clauses | **High** | Public IBR copy. Edition status from ISO lifecycle page. |
| ISO/IEC 2704x content | **Medium-low** | Only scope, TOC and early definitions visible. Body paywalled. |
| SWGDE titles, versions, quotes | **High** | Read from current PDFs. Doc number for Error Mitigation taken from site slug (medium). |
| NIST CFTT CDX spec and DHS listing | **High** for spec and listing. **Low** for report internals (PDFs not retrievable) |
| US FRE text | **Medium-high** | Quotes obtained through a fetch tool summarising LII. Re-check before external use. |
| Sedona | **Medium-low** | Titles and dates confirmed. Content mostly secondary. |
| PDS validation, ENFSI currency, Australia | **Low** | Snippets only or not researched |

---

## Open questions
1. **Does tenant-admin API collection (M365 Graph/Purview, Google Vault/Workspace APIs, Slack Discovery API) fall inside or outside FSA DIG 100 in UK criminal work?** 70.5.1(l) excludes cloud acquisition via device-harvested credentials "not via the seized or surrendered device". Admin/consent-based collection is not addressed by name, and DFSG May 2026 calls DIG 100 "device-agnostic". → Ask OFSR or a DFSG member; track the Code v3 consultation (expected 2026–27).
2. Exact text of **ISO/IEC 27041 §5.9, §5.12, §7.4** (validation levels, failed validation, maintenance of validation). → Buy the standard (CHF 100 per ISO page [S9]).
3. Outcome of the **2026 systematic review of ISO/IEC 27041/27042** and the 2025 review of 27043. Status of 27037 after its 2023 review.
4. **Criminal Practice Directions 2023, direction 7.1.2** text (reliability factors), referenced by FSR Code 24.4.3 and 24.14.1b. Not retrieved.
5. **NIST CFTT report internals:** exact report dates, anomaly lists, and whether reports state results apply only to the tested build. DHS PDFs returned 403/404. Is a CDX v2 spec covering enterprise services planned?
6. **PDS central validation service:** scope, whether it covers cloud acquisition, and whether it is available to non-police units.
7. **FRE 707** final status, and whether "machine-generated evidence" could cover automated collection-completeness verdicts.
8. Sedona *Commentary on Defense of Process*: final version and its guidance on validating collection.
9. Australia (AS 5388 series, NIFS), Canada, and ENFSI digital BPM updates since 2015.
10. Will UKAS accept third-party continuous test data as part of a lab's "verification of adopted method" evidence for cloud tools? This needs a conversation with a UKAS assessor or a quality manager (customer discovery).

---

## Implications for EvidenceMesh
Concrete product and report requirements derived from the above (all INFERENCE unless a clause is cited).

1. **Position as evidence for the customer's verification, never as validation itself.** FSR-G-218 8.2.1 rules out third-party validity statements. Code 24.2.6, 24.3.2, 24.9.15 and 97.4.7 welcome external "testing-house" data that the unit reviews.
   - Name the product output something like **"Validation Evidence Pack"**.
   - Ship a **customer-side template** for the 24.13 statement and the 24.9.18 impact assessment, which the customer completes and signs.
   - Wording rule (extends brief §2.6): do not say "validated", "certified" or "FSR-compliant". Do say "test results", "drift detected", "objective evidence for your verification".
2. **Report schema = FSR Code 24.12.2 (a–m) + ISO 17025 7.2.2.4 (a–e) + SWGDE 18-Q-001 §6.** Every pack field should carry a clause tag so a quality manager can map it straight into their validation library (24.14). Use the checklist above as the v1 schema.
3. **Pre-registered, frozen acceptance criteria and test definitions.** Criteria must be set "in advance" (24.8.1), and a method amended during validation invalidates it (24.3.7). So:
   - The signed run manifest must commit to test definitions, criteria and expected results **before** execution, e.g., a hash of the test plan signed and timestamped before the run.
   - Changing a test after seeing results starts a new test version. Do not edit in place.
4. **Configuration fingerprint in every run** (97.4.10; ISO 6.4.13a): tool and version, provider API version or endpoints, auth scopes, tenant config, licence SKU, region, SDK/client versions, run environment. Drift reports must say which component changed.
5. **Change → impact-assessment workflow.** Each detected drift should produce a structured "change event" the customer can attach to their 24.9.18 / 97.4.11 risk assessment. It should state what changed, which artifact classes and assertions are affected, severity, and whether it has "the potential to influence the results" (24.9.19 revalidation trigger). This turns provider drift into the Code's change-control language.
6. **Error taxonomy = SWGDE / FSR-G-218 categories.** Classify every assertion and failure as Incompleteness, Existence, Alteration (incl. timestamps, cf. 97.4.11 and SWGDE 23-F-004 §12), Association, Corruption or Misinterpretation risk. This gives a recognised vocabulary for court and audit.
7. **Golden tenants = "known dataset" / "black box testing".** Document them per SWGDE App. A and ISO 27041 3.2.
   - Include stress data (FSR-G-218 7.4.4b), e.g., CFTT's multilingual list, RTL text, edits, deletes, reactions, versions, permissions.
   - Store test data and results for audit (7.4.6), with raw data inspectable (24.12.1).
   - 100% acceptance criteria are defensible only because the tenant is a *purpose-built* dataset (FSR-G-218 7.3.3). State that explicitly.
8. **Lead the sales story with "time of use" testing.** SWGDE 18-Q-001 §5.1.2.4 says cloud imagers should be tested "At time of use" by the lab. That is costly for labs to do manually and is exactly what continuous monitoring automates. Offer an "at-time-of-collection check" (run canary assertions within N hours of a customer's collection), with the result attached to the case file.
9. **Disclosure-ready by design.** The library may be disclosed and "commercial-in-confidence" does not protect it (24.14.4; FSR-G-201 "secret science").
   - The methodology document, test definitions and per-run results must be releasable to opposing parties.
   - Contracts must allow customers to disclose packs in proceedings.
   - Proprietary test-generation tricks cannot be the basis of a verdict.
10. **Long-term verifiability.** Reports must be kept 30 years after the method's last use (24.10.1).
    - Packs must be self-contained and verifiable offline: embedded public keys, RFC 3161-style timestamps or equivalent, and documented algorithms with a migration plan.
    - Do not depend on EvidenceMesh being in business (cf. 18.2.8 business-continuity for external providers).
11. **Independence as a feature.** The Code wants independent evaluation (24.11) and independent plan sign-off (24.9.5). EvidenceMesh is independent of tool vendors. Record who designed each test vs who reviewed it, and offer an optional independent-reviewer role.
12. **Scope honesty.** Packs should carry a "Scope & applicability" note:
    - UK criminal: the FSR Code applies only to FSAs in England and Wales. Some cloud acquisitions are excluded (70.5.1 i, l, m) and tenant-admin collection status is unclear.
    - US: evidence supports, but does not replace, a qualified person's FRE 902(13)/(14) certification or 901(b)(9) testimony.
    - Civil eDiscovery: aligns with Sedona "defense of process" thinking.
    - **Never claim admissibility.**
13. **Quantified performance for Rule 702 and CFTT familiarity.**
    - Publish per-artifact completeness/recall and observed failure frequencies over time. This gives a "known or potential rate of error" input (FRE 702 2023 note) while respecting SWGDE's warning that software errors are systematic, not random.
    - Mirror CFTT conventions: requirement → assertion → test case IDs, e.g., map our completeness assertion to "CDX-CA-04 presents acquired data accurately and completely", so examiners recognise the structure.
14. **Fill the documented CFTT gap.** The CDX spec covers consumer accounts via credentials. EvidenceMesh should focus first on enterprise surfaces that CFTT does not test: M365 (Exchange Online, OneDrive/SharePoint, Teams, Purview eDiscovery exports), Google Workspace (Vault, Drive, Gmail admin), and Slack (Enterprise/Discovery API).
15. **Data location and security.** If any customer or evidential data ever touches EvidenceMesh, UK forensic units will expect UK data centres and NCSC cloud principles (Code 26.11.2). Design v1 to process **only synthetic test-tenant data**, and offer UK-region storage for packs.
16. **Track the regulator.** Add a standing task: monitor FSR Code v3 drafts and DFSG minutes (cloud/SaaS scope, DIG 102), ISO 2704x review outcomes, SWGDE revisions of 18-Q-001 and 23-F-004, and CFTT CDX spec updates. Changes here change the report schema.
