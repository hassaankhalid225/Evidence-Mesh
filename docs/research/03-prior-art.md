# 03 — Prior art and research deep-dive

_Phase 0, topic 4.3. Written 2026-12-15. Every source was accessed on 2026-12-15. Bracketed tags such as [S1] point to the **Sources** section. Anything not confirmed from a primary or bibliographic source is marked **UNVERIFIED**._

---

## Summary

- **Both papers cited in the brief (§3.2) exist, and their metadata is correct.** Crossref, OpenAlex and doi.org confirm title, authors, journal, volume, article number and DOI for each [S1][S2][S3][S4]. Only small details differ from the brief; they are listed in the verification table.
- **Interpol review (Reedy 2026)**
  - It is open access (CC BY-NC-ND) and we read the full text through PubMed Central [S5].
  - The brief paraphrases it correctly. The review recommends "reusable reference corpora for testing and benchmarking, verification frameworks for correctness and reproducibility and adapter maintenance schedules for updating API connectors, parsers and cloud-provider integrations". It also says cloud providers "present a predictable integrity and operational risk that requires monitoring and regression testing of acquisition tools" [S5].
  - It is a literature review, not an empirical study. It does not cite FOREST.
- **FOREST (Jeong, Kim, Lee, Park 2026)**
  - It is closed access, and we could not read the full text.
  - It is **not** in the open-access DFRWS EU 2026 proceedings block of the same volume. Those are articles 302043–302067, under CC licences; FOREST is article 302070, "all rights reserved" [S2][S6].
  - The deep-dive below is built from:
    - the abstract-level description (Korea University DFRC [S7]; OpenAlex keywords [S3]);
    - the paper's reference list from Crossref [S2];
    - the authors' public code and README on GitHub [S8][S9], which we inspected directly.
- **What FOREST is.** It reverse-engineers *undocumented* REST endpoints from captured client traffic (Fiddler `.saz` files) and generates OpenAPI specifications. It then tracks structural schema changes between service versions using key-path sets and Jaccard similarity. It was evaluated on OneDrive, Teams and Mattermost.
- **What FOREST does not do.**
  - It has no seeded ground truth and does not measure collection completeness.
  - It does not monitor continuously, check behaviour or meaning, sign its outputs, or cover Google Workspace or Slack.
  - It relies on undocumented APIs, which EvidenceMesh's ground rules forbid in the product.
- **The most relevant related work.** No 2023–2026 paper found offers continuous, ground-truth-based drift monitoring of cloud evidence collection. The closest pieces each cover one part of the problem:
  - CATCH (2022): commercial tools miss OneDrive data available to clients [S12].
  - Godefroid et al. (2020): differential regression testing of REST APIs across versions [S15].
  - Azahari et al. (DFRWS EU 2026): "schema drift" breaking forensic extraction for Android apps [S17].
  - Spichiger & Adelstein (2025): losing evidential *meaning* in evolving systems [S18].
  - NIST CFTT Cloud Data Extraction (CDX): a one-off, consumer-account tool test specification [S26][S27].
  - AutoDFBench 1.0 (2026): automated CFTT-style benchmarking, but not for cloud [S20].
- **Mechanisms worth borrowing from other fields:**
  - ISO/IEC 17043 / CLIA proficiency testing: assigned values, stability checks, "test like real specimens" [S36][S37].
  - in-toto / SLSA attestations [S38][S39].
  - Sigstore Rekor and Certificate Transparency (RFC 9162) append-only logs [S40][S42].
  - RFC 3161 timestamps [S41].
  - The continuously-run web-platform-tests dashboard [S44].
  - Financial two-sided reconciliation. EMIR trade repositories are a cautionary case: a silent omission went unnoticed for about two years and affected roughly 100 million trades [S46].

---

## Citation verification

| Cited work (as in brief §3.2) | Exists? | Correct metadata (from Crossref / publisher) | Notes | URL |
|---|---|---|---|---|
| Paul Reedy, "Interpol international forensic science managers symposium digital evidence review 2023–2025", *Forensic Science International: Synergy* 13 (2026) 100702, DOI 10.1016/j.fsisyn.2026.100702 | **Yes — VERIFIED** | Title as cited. Crossref uses a hyphen, "2023-2025". Sole author: Paul Reedy (4th Street Global LLC, Washington DC). Journal: FSI: Synergy. Vol. 13, article 100702. Issue date December 2026; online 13 July 2026 (PMC pub-date). Elsevier PII S2589871X26000458. Licence CC BY-NC-ND 4.0. 354 references. [S1][S5] | Part of the special issue "VSI: Interpol Review 2023-2025" [S5]. It is a literature review, so its recommendations synthesise the literature rather than report new findings. The brief's paraphrase is accurate; exact quotes are in §"Interpol review" below. It does not cite FOREST; its cloud references include CATCH, SWGDE 23-F-004 and Pawlaszczyk 2022 [S5]. Earlier editions: "Interpol review of digital evidence 2016 - 2019", FSI: Synergy 2 (2020), DOI 10.1016/j.fsisyn.2020.01.015, and "Interpol review of digital evidence for 2019–2022", FSI: Synergy 6 (2023) 100313, DOI 10.1016/j.fsisyn.2022.100313 [S10]. **The 2023–2025 review is the latest one.** | https://doi.org/10.1016/j.fsisyn.2026.100702 ; full text https://pmc.ncbi.nlm.nih.gov/articles/PMC13382332/ |
| Jeong, Kim, Lee, Park, "FOREST: Inspecting and tracking RESTful APIs for constructing a cloud forensic knowledge base", *FSI: Digital Investigation* 56 (2026) 302070, DOI 10.1016/j.fsidi.2026.302070 | **Yes — VERIFIED (bibliographic data). Full text NOT read (paywalled).** | Title as cited. Authors: Byeongchan Jeong, Jieon Kim, Sangjin Lee, Jungheum Park, all of Korea University per OpenAlex. Journal: FSI: Digital Investigation. Vol. 56, article 302070. Issue March 2026; online 13 Feb 2026 per OpenAlex/Unpaywall. PII S2666281726000272. 32 references. Funders: Korean National Police Agency (award RS-2025-02653744), MSIT Korea, COMPA. [S2][S3][S4] | The brief guessed this was a DFRWS APAC/EU paper. **Probably not.** Vol. 56 holds the DFRWS EU 2026 proceedings as articles 302043–302067, all CC-licensed. FOREST is 302070, closed access, "© 2026 Elsevier Ltd. All rights are reserved" [S2][S6]. Its track is therefore UNVERIFIED, most likely a regular article. Abstract text is not in Crossref, OpenAlex or Semantic Scholar. The ">90% precision" figure comes from the DFRC lab web page, not from the paper (**UNVERIFIED against the paper**) [S7]. | https://doi.org/10.1016/j.fsidi.2026.302070 ; https://www.sciencedirect.com/science/article/pii/S2666281726000272 ; code https://github.com/dfrc-korea/FOREST |
| (Brief §3.3 / task) "API-based evidence acquisition for cloud-native artifacts" (Roussev et al.) | **Not found under this exact title.** | It merges two real papers. (a) Roussev, Barreto, Ahmed, "API-Based Forensic Acquisition of Cloud Drives", IFIP AICT 484 (2016) 213–235, DOI 10.1007/978-3-319-46279-0_11; arXiv 1603.06542; tool **kumodd** [S11][S13]. (b) Roussev & McCulley, "Forensic analysis of cloud-native artifacts", *Digital Investigation* 16 (2016) S104–S113, DOI 10.1016/j.diin.2016.01.013 [S14]. Separately, Pawlaszczyk et al. wrote "API-based evidence acquisition in the cloud – a survey" [S16]. | Cite the real titles. | see Sources |
| "SFX" (synthetic forensic data generator, named in task) | **Not found — UNVERIFIED.** | No forensic data-synthesis framework called "SFX" was found by search. Real frameworks: hystck, ForTrace, TraceGen, EviPlant, AKF, and the LLM-driven ForTrace extension [S28–S33]. | Do not cite "SFX" unless a source turns up. | — |

---

## FOREST deep-dive

> **Access limits.** We could not read the full paper; ScienceDirect returned HTTP 403 and Unpaywall reports `oa_status: closed` [S4]. Everything below comes from (i) the abstract-level description on Korea University DFRC's page [S7] and search snippets of the publisher abstract; (ii) the paper's 32-item reference list in Crossref [S2]; (iii) OpenAlex keywords [S3]; and (iv) the **public code and README** in `dfrc-korea/FOREST` and `naaya17/FOREST`, which we read directly [S8][S9]. Claims about the paper's quantitative results, limitations and future work are therefore **UNVERIFIED** unless marked otherwise. Action: get the PDF through a library or from the authors, and re-check this section before GATE 0.

### Problem addressed
Cloud services expose user data through RESTful APIs. Many of these endpoints are **undocumented** (internal endpoints used by first-party clients) and **change without notice**, which hurts the reproducibility of cloud forensic acquisition [S7]. The paper's references put it at the meeting point of two fields:
- cloud forensic acquisition: Roussev 2016; CATCH 2022; Pawlaszczyk 2022;
- REST API testing: RESTler, EvoMaster, RESTTESTGEN, Morest, NAUTILUS, and Godefroid's *Differential regression testing for REST APIs* [S2].

It also cites Spichiger & Adelstein 2025 ("Preserving meaning of evidence from evolving systems") and SOLVE-IT [S2].

### Method (from the DFRC description and the code)
1. **Capture.** Record HTTP(S) traffic from natural user interaction with the official client, as Fiddler `.saz` archives [S7][S8].
2. **Filter.** Keep sessions that match target domains (`target_domains_dict.txt`) and user-data keywords (`user_data_dict.txt`) [S8].
3. **Optional AI classification.** `--use_ai_analysis` sends responses to OpenAI GPT models to flag "user-sensitive" data. The README describes it as optional [S8]; the DFRC page calls it "AI-based filtering" [S7].
4. **Dependency testing.** `test_required_parameters` removes headers, cookies and parameters one at a time to find which are required, i.e. what a replayable request needs [S8].
5. **Spec generation.** Build OpenAPI specifications from the filtered sessions [S8].
6. **Change tracking.** `compare_specs.py` stores the specs in SQLite, groups endpoints across versions by **Jaccard similarity of schema key paths** (default threshold 0.55), and records added and removed request and response keys [S8].
   - We read `extract_key_paths_from_schema()` directly. It **skips `type` keys and `example*` keys by default** (`skip_type=True, skip_example=True`). As released, the tracker therefore sees fields appearing and disappearing, **not type changes and not value or semantic changes** [S8].
7. **Knowledge base.** Results are written up as a SOLVE-IT technique, "Cloud Data Collection via Request (T1024)" [S8][S19]:
   - weakness W1017 ("relevant data is missed"; ASTM error classes INCOMP, INAC-EX);
   - mitigations include "perform full extraction" and "manual verification".

### Providers and data
- The paper evaluates Microsoft OneDrive, Microsoft Teams and Mattermost [S7].
- The public repo ships only **Mattermost 3.7.0 and 10.6.1** captures and specs. The README says: "Datasets for Microsoft Teams and OneDrive are not uploaded to this repository due to privacy considerations" [S8][S9].
- "Across versions" for Mattermost means two self-hosted releases about 7 major versions apart. It is not continuous observation of a live SaaS tenant (inferred from the dataset names [S8]).

### Results (as publicly reported)
- "over 90% precision in identifying forensic endpoints" [S7]. **UNVERIFIED** against the paper. Recall, dataset size and the versions tested for Teams and OneDrive are not given on the page.
- "successfully traced schema-level changes across service versions", with no figure given [S7].

### Limitations and future work
- **UNVERIFIED.** We could not read the paper's own limitations and future-work sections.
- **Limitations we can see from the code and design** [S8]:
  - manual capture;
  - structural-only diffing that ignores types;
  - an LLM in the classification loop;
  - unpublished Teams and OneDrive data;
  - no ground-truth seeding;
  - no scheduler or alerting.

### Repository facts
- `dfrc-korea/FOREST`: about 18 commits, 2 stars at access time [S8].
- `naaya17/FOREST`: about 20 commits, 0 stars [S9].
- Neither shows a licence file on its landing page. **Licence UNVERIFIED**, so do not reuse the code until it is confirmed.

---

## Gap list: what EvidenceMesh must do beyond prior art

Compared with FOREST (and CATCH, NIST CDX and AutoDFBench where relevant), EvidenceMesh must do the following:

1. **Measure completeness and correctness against known ground truth.**
   - FOREST measures how well it *identifies endpoints* (precision) [S7]. It never seeds known items and checks that they come back.
   - EvidenceMesh needs seeded golden tenants with a manifest of expected items, and must reconcile each run item by item and field by field (recall *and* precision of evidence items).
2. **Use official, documented APIs only.**
   - FOREST's core value is discovering *undocumented internal* endpoints from client traffic [S7][S8].
   - Master-prompt ground rule 4 forbids undocumented endpoints in the product. EvidenceMesh may use only public metadata, for example Microsoft's published Graph CSDL/OpenAPI in `microsoftgraph/msgraph-metadata` [S47], plus documented endpoints.
   - FOREST's approach is a *research input*, not a design to copy.
3. **Run continuously and unattended.** FOREST works offline on captures made by hand at chosen versions [S8]. EvidenceMesh needs scheduled runs (for example daily), baselines, regression detection and alerting.
4. **Detect behavioural and semantic drift, not just schema shape.**
   - FOREST compares key-path sets and by default ignores `type` [S8].
   - EvidenceMesh must catch drift that leaves the schema unchanged but alters behaviour or meaning:
     - pagination truncation or limits;
     - throttling side-effects;
     - items missing from delta queries;
     - edit and delete semantics, reactions, versions and revisions;
     - timestamp and time-zone meaning;
     - permission scope effects;
     - export-format changes.
   - Spichiger & Adelstein make the argument for meaning loss [S18]. Azahari et al. show that small schema drift silently breaks extraction queries [S17].
5. **Test the customer's *collection method*, not only the provider API.**
   - CATCH found that commercial tools missed OneDrive data available to clients [S12]. The failure can sit in the collector as well as in the API.
   - EvidenceMesh must run reference collectors, and later customer-chosen tools, against the same ground truth. This is differential and N-version comparison in the style of Godefroid 2020 [S15] and FSNView 2014 [S22].
6. **Give deterministic, inspectable verdicts.**
   - FOREST optionally uses GPT models to classify responses [S8].
   - Ground rule 5 says ML/LLM may only *suggest*. Every pass/fail must come from explicit rules and manifests.
7. **Issue signed, timestamped and tamper-evident validation evidence.**
   - FOREST outputs SQLite and JSON [S8].
   - EvidenceMesh must produce signed run manifests: an in-toto/SLSA-style attestation [S38][S39], an RFC 3161 timestamp [S41], and an optional transparency-log entry [S40][S42]. These should be traceable to fixture version, tenant, collector version and API version.
8. **Cover all three providers.** FOREST covers OneDrive, Teams and Mattermost [S7]. NIST CDX covers consumer Google Drive, Gmail, OneDrive and Outlook, not enterprise tenants, Teams or Slack [S26]. EvidenceMesh must cover Microsoft 365 (Exchange, OneDrive/SharePoint, Teams), Google Workspace (Gmail, Drive revisions, Vault) and Slack.
9. **Use publishable, privacy-safe corpora.** FOREST could not publish its Teams and OneDrive data for privacy reasons [S8][S9]. Synthetic golden tenants, populated only with fabricated personas and content, would let EvidenceMesh share fixtures and results with auditors and customers.
10. **Control fixture stability (borrowed from proficiency testing).** EvidenceMesh must show that the golden tenant itself has not drifted, through stability checks and fixture re-verification, before blaming the provider. This mirrors the ISO/IEC 17043 homogeneity and stability assessment [S36].
11. **Control false alarms.** Godefroid et al. note that comparing cloud responses means abstracting over minor differences, out-of-order requests and non-determinism [S15]. EvidenceMesh needs explicit normalisation rules and repeat-run baselines; the STATUS target is 0 false alarms in 10 clean runs.
12. **Attribute drift to a cause.** EvidenceMesh should link each detected drift to provider changelog entries and to public spec diffs (oasdiff-style breaking-change checks on public specs [S48]). FOREST has no change-attribution or notification layer.
13. **Map results to standards and quality systems.**
    - EvidenceMesh should map each result to the requirements its customers answer to: FSR Code, ISO/IEC 17025 method validation (see 01-standards-validation.md), SOLVE-IT weaknesses and mitigations (e.g. W1017) [S19], and NIST CDX assertion CDX-CA-04 "presents acquired data accurately and completely" [S26].
    - FOREST contributes a SOLVE-IT entry but produces no customer-facing validation record.
14. **Run as an independent, ongoing service.** FOREST is a research prototype with no ongoing service or SLA. NIST CDX reports are one-off per tool version [S27].

---

## Related research (grouped)

### A. Interpol review: the passages most relevant to EvidenceMesh

Source: Reedy 2026, full text via PMC [S5].

- **Recommended actions for senior leaders and managers:** "maintain reusable reference corpora for testing and benchmarking, verification frameworks for correctness and reproducibility and adapter maintenance schedules for updating API connectors, parsers and cloud-provider integrations".
- **Agency recommendations:** assign accountable owners for "adapters/APIs - transformations and compatibility", and build shared infrastructure for "reference datasets (validation and benchmarking)".
- **Cloud/SaaS section:** "CSPs continually update their platforms, therefore they present a predictable integrity and operational risk that requires monitoring and regression testing of acquisition tools."
- **Standards section:**
  - "Cloud service providers frequently change their services, configurations and processes which can compromise the efficacy of known datasets."
  - Testing expectations have moved "from relying on static, pre-deployment assurances such as one-off laboratory validation, to empirical validation at the time of use".
  - Senior leaders should set "protocols and thresholds for suspending services pending re-evaluation".
- **Quality section ("Where assurance is breaking"):** "Software updates occur faster than revalidation cycles, tools may change many times between validations, therefore validations quickly become out of date." The review names the risk "defensibility drift".
- **Caveat.** These are synthesised recommendations drawn from about 354 references, many of them about AI. The review is good *market-narrative evidence* that the problem is recognised. It is *not* empirical evidence of how often drift occurs.

### B. Cloud/SaaS acquisition via APIs

| Citation | URL | Summary | Relevance |
|---|---|---|---|
| Roussev, Barreto, Ahmed (2016). API-Based Forensic Acquisition of Cloud Drives. IFIP AICT 484, 213–235. DOI 10.1007/978-3-319-46279-0_11 | https://arxiv.org/abs/1603.06542 | Argues that client-side collection of cloud drives is incomplete and proposes acquisition through the official API. Proof-of-concept tool **kumodd** covers Google Drive, OneDrive, Dropbox and Box [S11][S13]. | Founding work for "collect through official APIs". The same approach makes collectors depend on API behaviour that can drift. |
| Roussev & McCulley (2016). Forensic analysis of cloud-native artifacts. Digital Investigation 16, S104–S113. DOI 10.1016/j.diin.2016.01.013 | https://doi.org/10.1016/j.diin.2016.01.013 | Google Docs state is held as a log of edit actions. Snapshot acquisition "is inherently forensically deficient", and cloud-native artifacts "have no standardized external representation" [S14]. | Supports EvidenceMesh testing versions, revisions and edit history, not just the final state. |
| Roussev, Ahmed, Barreto, McCulley, Shanmughan (2016). Cloud forensics – Tool development studies & future outlook. Digital Investigation 18, 79–95. DOI 10.1016/j.diin.2016.05.001 | https://doi.org/10.1016/j.diin.2016.05.001 | Follow-up describing the tool family (kumodd and related tools). Abstract not retrieved; detail **UNVERIFIED** [S14b]. | Background. |
| Pawlaszczyk, Bochmann, Engler, Klaver, Hummert (2022). API-based evidence acquisition in the cloud – a survey. Open Research Europe 2:69. DOI 10.12688/openreseurope.14784.1 | https://doi.org/10.12688/openreseurope.14784.1 | Surveys 30 cloud storage services, compares acquisition techniques, and presents the CLOUDxTRACT proof of concept [S16]. | Open-access background. Cited by both FOREST and the Interpol review. |
| Yang, Kim, Bang, Lee, Park (2022). CATCH: Cloud Data Acquisition through Comprehensive and Hybrid Approaches. FSI: DI 43, 301442. DOI 10.1016/j.fsidi.2022.301442 | https://doi.org/10.1016/j.fsidi.2022.301442 | Same Korea University group as FOREST. Finds that commercial tools "do not completely identify and collect data that are obviously available through dedicated clients". Proposes a four-step framework (Authentication, Exploration, Filtering, Collection) using Open *and Internal* APIs, demonstrated on OneDrive [S12]. | **Strongest academic evidence that collection incompleteness is real.** It is a one-off comparison, not continuous. The use of internal APIs conflicts with EvidenceMesh rule 4. |
| Hargreaves, van Beek, Casey (2025). SOLVE-IT: a proposed digital forensic knowledge base inspired by MITRE ATT&CK. FSI: DI 52, 301864. DOI 10.1016/j.fsidi.2025.301864 | https://doi.org/10.1016/j.fsidi.2025.301864 | Knowledge base of 104 techniques with weaknesses and mitigations, including "scoping error-focused data sets for a technique" for tool testing [S19]. | EvidenceMesh test cases could be tagged with SOLVE-IT technique, weakness and mitigation IDs (e.g. T1024 / W1017). This is a cheap, credible link to the research community. |

### C. Drift, evolution and loss of meaning in forensic sources

| Citation | URL | Summary | Relevance |
|---|---|---|---|
| Azahari, Oliveri, Balzarotti (2026). Resilience of forensic evidence acquisition under database schema drift. FSI: DI 56, 302059 (DFRWS EU 2026). DOI 10.1016/j.fsidi.2026.302059 | https://doi.org/10.1016/j.fsidi.2026.302059 | First longitudinal study of schema drift in 320 versions of 20 Android apps (2022–2025). "even minor schema drift can invalidate extractions or may miss newly introduced artifacts". Calls for "adaptive, drift-aware forensic tools" [S17]. | Closest peer-reviewed analogue to EvidenceMesh's thesis, but for on-device databases rather than cloud APIs. Strong citation for the methodology document. |
| Spichiger & Adelstein (2025). Preserving meaning of evidence from evolving systems. FSI: DI 52, 301867. DOI 10.1016/j.fsidi.2025.301867 | https://doi.org/10.1016/j.fsidi.2025.301867 | Argues that preserving the trace alone is not enough. Without preserved *reference data* about how the system behaved, evidence loses meaning and uncertainty grows. Proposes an expanded definition of preservation and a definition of "Reference Data" [S18]. | EvidenceMesh's dated record of provider behaviour (spec snapshots, test outcomes) is a form of preserved reference data. Useful framing for marketing and methodology. |
| Reedy (2026), Interpol review (above) | [S5] | "defensibility drift"; regression testing after provider updates. | Problem recognition. |

### D. Forensic tool testing, validation frameworks, differential and dual-tool verification

| Citation | URL | Summary | Relevance |
|---|---|---|---|
| NIST CFTT, *Cloud & Remotely Stored Data Extraction (CDX) Using Account Credentials: Specification, Test Assertions, and Test Cases* v1.1 (Jan 2025) | https://www.nist.gov/itl/ssd/software-quality-group/computer-forensics-tool-testing-program-cftt/cftt-technical/cloud | Core assertions CDX-CA-01…06, including CA-04 "presents acquired data accurately and completely". Test categories are Storage (Google Drive, iCloud, OneDrive), Email (Gmail, Outlook), Location, Productivity and Social/Messaging. Test data is "created dynamically on-the-fly" [S26]. | Defines the assertion EvidenceMesh would check continuously. Scope is consumer accounts; there is no Teams, SharePoint, Workspace admin, Vault or Slack. |
| NIST IR 8471, *Cloud Test Data Creation and Population Document* v1.1 (R. Ayers, Jan 2025), DOI 10.6028/NIST.IR.8471 | https://doi.org/10.6028/NIST.IR.8471 | Step-by-step manual population of test accounts (e.g. two Gmail and two Outlook accounts, sent and draft mail, attachments, Spanish and Arabic text) [S27]. | Template for golden-tenant population. EvidenceMesh would automate it and keep it as a versioned manifest. |
| NIST CFTT cloud test reports (published by DHS S&T): e.g. Magnet AXIOM v6.11.0.34807 (13 Dec 2023), Oxygen v15.5 (4 Jan 2024), GMDSoft MD-CLOUD and Cellebrite (6 Nov 2024) | same NIST page; e.g. https://www.dhs.gov/sites/default/files/2023-11/23_1113_st_test_results_for_cloud_data_extraction_tool_magnet_axiom%20v6.11.0.34807.pdf | Nine cloud tool reports are listed, dated Sept 2023 to Nov 2024 [S26]. The AXIOM report is dated May 2023 inside the PDF and listed by NIST as published 13 Dec 2023 [S26][S27b]. | One-off and version-specific, published months after testing. Exactly the gap a continuous service fills. |
| NIST CFTT Federated Testing project | https://www.nist.gov/itl/ssd/software-quality-group/computer-forensics-tool-testing-program-cftt/federated-testing | Lets labs run CFTT methodology themselves. Includes a **Cloud Data Extraction report template**; sharing results with NIST is optional [S25]. | EvidenceMesh output could be formatted to fit the Federated Testing template, lowering adoption friction. |
| Wickramasekara et al. (2026). AutoDFBench 1.0: a benchmarking framework for digital forensic tool testing and generated code evaluation. FSI: DI 56, 302055 (DFRWS EU 2026). DOI 10.1016/j.fsidi.2026.302055 | https://doi.org/10.1016/j.fsidi.2026.302055 | Automates CFTT-area benchmarks (string search, deleted file recovery, carving, registry, SQLite): 63 test cases, 10,968 scenarios, ground truth, a REST API, and precision/recall/F1 scoring [S20]. | Shows automated ground-truth benchmarking is valued by the field. **No cloud coverage**, so it is a gap EvidenceMesh can fill. |
| Nelson, Steggall, Long (2014). Cooperative mode: comparative storage metadata verification applied to the Xbox 360. Digital Investigation 11, S46–S56. DOI 10.1016/j.diin.2014.05.004 | https://doi.org/10.1016/j.diin.2014.05.004 | FSNView runs several file-system parsers on one image and diffs their DFXML. Differences "immediately note bugs in at least one of the tools" [S22]. | Precedent for **N-version / dual-tool differential verification** in forensics. EvidenceMesh can run two independent collectors (e.g. Graph API vs Purview export) against the same tenant. |
| Godefroid, Lehmann, Polishchuk (2020). Differential regression testing for REST APIs. ISSTA 2020, 312–323. DOI 10.1145/3395363.3397374 | https://doi.org/10.1145/3395363.3397374 | Compares behaviour across 17 versions of Azure networking APIs (2016–2019) and found 14 regressions: 5 in specs, 9 in services. Notes the difficulties of non-determinism and minor differences [S15]. | **Closest software-engineering prior art for API drift detection.** EvidenceMesh adds forensic ground truth and evidential meaning. |
| Atlidakis, Godefroid, Polishchuk (2019). RESTler: stateful REST API fuzzing. ICSE 2019, 748–758. DOI 10.1109/ICSE.2019.00083 | https://doi.org/10.1109/ICSE.2019.00083 | Spec-driven stateful request-sequence generation. Tested on GitLab and on Azure and Office365 services [S21]. | Technique for generating fixture-population sequences, used only against our own test tenants. |
| Horsman (2019). Tool testing and reliability issues in the field of digital forensics. Digital Investigation 28, 163–175. DOI 10.1016/j.diin.2019.01.009 | https://doi.org/10.1016/j.diin.2019.01.009 | Discussion of tool-testing practice and reliability (abstract not retrieved; detail **UNVERIFIED**) [S23]. | Background on why practitioners struggle to test tools. |
| Horsman (2024). Commentary: Can I use that tool? FSI: DI 51, 301843. DOI 10.1016/j.fsidi.2024.301843 | https://doi.org/10.1016/j.fsidi.2024.301843 | Five sub-questions, including "does the tool do it properly?" and "should I use the tool?" [S23b]. | EvidenceMesh reports could answer "does it do it properly *today*?" |
| Brunty (2022). Validation of forensic tools and methods: a primer for the digital forensics examiner. WIREs Forensic Science 5(2) e1474. DOI 10.1002/wfs2.1474 | https://doi.org/10.1002/wfs2.1474 | Primer on validation test plans and legal baselines [S24]. | Background for 01-standards-validation. |
| Yoo, Park, Jeong (2026). Preserving evidence integrity in full file system extractions: assessing hash inconsistencies… J. Forensic Sci. 71(5) 2070–2087. DOI 10.1111/1556-4029.70362 | https://doi.org/10.1111/1556-4029.70362 | Repeated acquisitions show which file classes change between runs [S24b]. | Shows that a repeatability baseline is needed before flagging drift, i.e. which differences are expected noise. |

### E. Forensic reference datasets and synthetic ground-truth generators

| Citation | URL | Summary | Relevance |
|---|---|---|---|
| Garfinkel, Farrell, Roussev, Dinolt (2009). Bringing science to digital forensics with standardized forensic corpora. Digital Investigation 6, S2–S11. DOI 10.1016/j.diin.2009.06.016 | https://doi.org/10.1016/j.diin.2009.06.016 | Argues for standard corpora and gives a taxonomy; origin of Digital Corpora [S34]. | Intellectual basis for golden corpora. |
| Grajeda, Breitinger, Baggili (2017). Availability of datasets for digital forensics – and what is missing. Digital Investigation 22, S94–S105. DOI 10.1016/j.diin.2017.06.004 | https://doi.org/10.1016/j.diin.2017.06.004 | 715 papers analysed. Of papers that created their own datasets, only 3.8% released them [S35]. | Evidence of a dataset gap; supports publishing EvidenceMesh fixtures. |
| NIST CFReDS portal | https://cfreds.nist.gov/ | Documented simulated-evidence datasets for tool validation, proficiency testing and training. Includes all CFTT and Federated Testing datasets [S34b]. We found no cloud-tenant datasets via search (**UNVERIFIED** absence). | Possible publication channel for an EvidenceMesh public fixture set. |
| Digital Corpora (digitalcorpora.org) | https://digitalcorpora.org/ | Public corpora of disk images and scenarios. The site was unreachable from our environment (connection reset), so its current contents are **UNVERIFIED**. | Background. |
| Göbel, Schäfer, Hachenberger, Türr, Baier (2020). A Novel Approach for Generating Synthetic Datasets for Digital Forensics (**hystck**). IFIP AICT 589, 73–93. DOI 10.1007/978-3-030-56223-6_5 | https://doi.org/10.1007/978-3-030-56223-6_5 | Simulates human-computer interaction to generate traffic and OS/app artifacts with ground truth [S28]. | Pattern: a scenario script becomes artifacts plus a ground-truth log. |
| Göbel, Maltan, Türr, Baier, Mann (2022). ForTrace – a holistic forensic data set synthesis framework. FSI: DI 40, 301344. DOI 10.1016/j.fsidi.2022.301344 | https://doi.org/10.1016/j.fsidi.2022.301344 | Extends hystck to persistent, volatile and network traces. Scenarios are YAML-driven [S29]. | Model for a declarative fixture language (YAML scenario → seeded tenant → expected manifest). |
| Du, Hargreaves, Sheppard, Scanlon (2021). TraceGen: user activity emulation for digital forensic test image generation. FSI: DI 38, 301133. DOI 10.1016/j.fsidi.2021.301133 | https://doi.org/10.1016/j.fsidi.2021.301133 | Automated emulation that adds realistic background "wear-and-tear". Real data lacks known ground truth [S30]. | Golden tenants need background noise as well as target items, so tests resemble real collections. |
| Scanlon, Du, Lillis (2017). EviPlant. Digital Investigation 20, S29–S36. DOI 10.1016/j.diin.2017.01.010 | https://doi.org/10.1016/j.diin.2017.01.010 | Base images plus "evidence packages" produced by diffing, for efficient distribution [S31]. | Pattern: distribute fixture *deltas* against a base tenant. |
| Gonzales, LaTourrette, Doherty (2025). AKF: a modern synthesis framework for building datasets in digital forensics. FSI: DI 55, 302004. DOI 10.1016/j.fsidi.2025.302004 | https://doi.org/10.1016/j.fsidi.2025.302004 | Modular synthesiser that documents datasets with the **CASE** standard [S32]. | CASE/UCO is a candidate format for EvidenceMesh's ground-truth manifests and provenance. |
| Plankl, Göbel, Baier (2026). Addressing the dataset gap problem with Generative AI: towards LLM-driven forensic scenarios for dataset generation. FSI: DI 56, 302053 (DFRWS EU 2026). DOI 10.1016/j.fsidi.2026.302053 | https://doi.org/10.1016/j.fsidi.2026.302053 | LLMs generate ForTrace scenario configurations. Discusses risks such as hallucination and stochasticity [S33]. | Fits rule 5: an LLM may *suggest* fixtures, but the manifest stays authoritative. |

None of these generators targets **SaaS tenants** (M365, Workspace, Slack) as far as the abstracts show. They all synthesise host, disk, network or mobile traces. A SaaS-tenant fixture generator is an open niche.

### F. API evolution, deprecation and breaking-change detection

| Citation | URL | Summary | Relevance |
|---|---|---|---|
| Li, Xiong, Liu, Zhang (2013). How does web service API evolution affect clients? ICWS 2013, 300–307. DOI 10.1109/ICWS.2013.48 | https://doi.org/10.1109/ICWS.2013.48 | Studied 5 web APIs with 256 changed elements and derived 16 change patterns. Clients of web APIs "often do not have the option not to upgrade" [S49]. | Change-pattern taxonomy to seed EvidenceMesh's drift taxonomy. |
| Espinha, Zaidman, Gross (2015). Web API growing pains: loosely coupled yet strongly tied. J. Systems & Software 100, 27–43. DOI 10.1016/j.jss.2014.10.014 | https://doi.org/10.1016/j.jss.2014.10.014 | Empirical study of how web API changes affect client developers (abstract not retrieved; detail **UNVERIFIED**) [S50]. | Background. |
| Sohan, Anslow, Maurer (2015). A case study of web API evolution. IEEE SERVICES 2015, 245–252. DOI 10.1109/SERVICES.2015.43 | https://doi.org/10.1109/SERVICES.2015.43 | Studies how changes are made, documented and *communicated*; finds communication often insufficient [S51]. | Supports the claim that changelogs alone are an unreliable drift signal. |
| Yasmin, Tian, Yang (2020). A first look at the deprecation of RESTful APIs: an empirical study. ICSME 2020, 151–161. DOI 10.1109/ICSME46990.2020.00024 | https://arxiv.org/abs/2008.12808 | RADA tool detects deprecated elements in OpenAPI specs (2,224 specs of 1,368 APIs from APIs.guru) [S52]. | Static spec-deprecation analysis, one input signal for EvidenceMesh. |
| Serbout & Pautasso (2024). How are web APIs versioned in practice? J. Web Engineering, 465–506. DOI 10.13052/jwe1540-9589.2341 | https://doi.org/10.13052/jwe1540-9589.2341 | 603,293 API specs (2015–2023). More than 50 version-identifier formats [S53]. | Version labels are inconsistent, so EvidenceMesh should fingerprint behaviour rather than trust version strings. |
| Schmiedmayer, Bauer, Bruegge (2023). Reducing the impact of breaking changes to web service clients during web API evolution. MOBILESoft 2023. DOI 10.1109/MOBILSoft59058.2023.00008 | https://doi.org/10.1109/MOBILSoft59058.2023.00008 | Auto-generated migration guides from OpenAPI evolution patterns [S54]. | Background. |
| Godefroid et al. 2020 (above) | [S15] | Differential regression testing across versions. | Core technique. |

### G. Schema and contract drift tools (practitioner tools)

| Tool | URL | What it does | Fit for EvidenceMesh |
|---|---|---|---|
| **oasdiff** | https://github.com/oasdiff/oasdiff | CLI that diffs OpenAPI specs. `breaking` reports client-breaking changes; `changelog` lists all consumer-visible changes. GitHub Action available. Apache-2.0, about 1.5k stars [S48]. | Good for diffing **public provider specs** (e.g. Graph OpenAPI from msgraph-metadata [S47]). Cheap early-warning signal. Says nothing about completeness. |
| **Optic** | https://github.com/opticdev/optic | OpenAPI linting, diffing, traffic-based spec generation. **Archived 12 Jan 2026**; "Optic Labs is now part of Atlassian". MIT [S55]. | Do not build on it, as it is unmaintained. Note for 04-competition: the brief lists Optic as a live player. |
| **Specmatic** | https://specmatic.io/ | Turns OpenAPI and other specs into executable contract tests and mocks, with backward-compatibility checks [S56]. Licence of the core is **UNVERIFIED**. | Designed for APIs you own. |
| **Pact** | https://docs.pact.io/ | Consumer-driven contract testing by example. Pact's own docs say it is **not** a good fit for "public APIs", for providers that will not use Pact, or where "you cannot control the data being used to generate the provider's responses" [S57][S58]. | Confirms that contract-testing tools do not address third-party SaaS evidence completeness. Good line for positioning. |

---

## Borrowable mechanisms from analogous fields

| Field / mechanism | What it is (sourced) | What EvidenceMesh can borrow |
|---|---|---|
| **External quality assessment / proficiency testing — ISO/IEC 17043:2023** | 2nd edition (May 2023), "Conformity assessment — General requirements for the competence of proficiency testing providers". Covers **homogeneity and stability assessment of PT items** and **determination of assigned values** with their uncertainty (TOC clauses 7.3.2 and 7.2.3; Annex B) [S36]. ISO 13528 is the statistical companion (general knowledge, **UNVERIFIED** here). | (1) Each fixture item has an **assigned value**: the expected item plus its fields. (2) **Stability testing**: before calling drift, re-verify that the golden tenant still holds the fixtures, e.g. with an independent second reader. (3) Run in **rounds** with published, anonymised aggregate results. Positions EvidenceMesh as a "PT provider for cloud collection methods", which may later support ISO/IEC 17043 accreditation (open question). |
| **CLIA proficiency testing (42 CFR 493.801)** | Labs must test PT samples "in the same manner as it tests patient specimens", must not refer PT samples to other labs or share results before the deadline, must keep records for 2 years, and must sign an attestation by analyst and director [S37]. | Customers run their *real* collection workflow against the golden tenant, "test like casework". A signed analyst/QA-manager attestation is attached to the EvidenceMesh pack, and records are retained. |
| **Conformance-test programmes (OpenID Foundation)** | Free, open conformance suite. Implementers self-certify and may then use the "OpenID Certified" mark. Fee schedule exists; third-party auditors are in development [S43]. | An open, publicly runnable test definition with a paid, signed certification layer. Freemium plus trust mark (wording must avoid "court-approved"). |
| **Continuous interoperability dashboard (web-platform-tests / wpt.fyi)** | Aims to run WPT in Chrome, Edge, Firefox and Safari "daily", with results on a public dashboard [S44]. | Daily runs across providers, with a public provider × artifact-type "drift matrix" as a marketing and intelligence asset. Lets vendors' product managers see their exposure. |
| **Software supply-chain attestation (in-toto, SLSA provenance)** | in-toto attestation framework; CNCF graduated 23 Apr 2025 [S38]. SLSA Provenance `predicateType` is `https://slsa.dev/provenance/v1`, with `buildDefinition` (externalParameters / internalParameters), `runDetails.builder.id`, `resolvedDependencies` and `byproducts` (v1.1 page retired; v1.2 current) [S39]. | Model the run manifest as an **in-toto Statement**: `subject` = digests of the collection output and report; custom predicate (e.g. `evidencemesh.dev/validation-run/v1`) with fixture manifest digest, tenant ID, collector name and version, API versions, rules version, and verdicts. Reuses existing verifier tooling and a vocabulary auditors in software already know. |
| **Transparency logs (Sigstore Rekor)** | Append-only, verifiable log (built on Trillian). Auditors check consistency; monitors watch for entries. Public instance has a 99.5% SLO [S40]. | Publish a hash of each signed run manifest to a transparency log, public or self-hosted. This proves that results were not back-dated or quietly deleted, i.e. that EvidenceMesh did not hide a failed run. |
| **Certificate Transparency (RFC 9162, obsoletes RFC 6962)** | Append-only Merkle tree logs; Signed Tree Heads; inclusion and consistency proofs; monitors and auditors. An SCT is a promise to include an entry within the Maximum Merge Delay. Status: Experimental [S42]. | (1) Consistency proofs as the mechanism for "our history of results is append-only". (2) The *monitor* role: customers or third parties can watch the log for runs about their tool or provider. (3) The SCT-style receipt maps to a "receipt now, inclusion later" design. |
| **Trusted timestamping (RFC 3161, updated by RFC 5816)** | A TSA signs a token over a hash (`messageImprint`) with `genTime`, `serialNumber`, `policy` and `nonce`. The TSA must "not examine the imprint", so content stays private [S41]. | Timestamp every manifest with an independent RFC 3161 TSA, proving existence at a time without disclosing content. This is well understood in legal and eDiscovery settings. |
| **Two-sided reconciliation in financial reporting (EMIR trade repositories)** | Trade repositories run "pairing and matching processes to identify both sides of reported trades and to reconcile the data submitted by or on behalf of each counterparty… internally and externally with other TRs (Inter-TR Reconciliation)". In an ESMA enforcement decision (8 Jul 2021), DTCC's repository found that trades expiring on their first reporting day were silently excluded from regulatory reports and reconciliation "since inception on 12th February 2014". About 100 million trades were extrapolated to be affected; the defect was identified in January 2016 [S46]. | (1) **Pair and match** expected items against collected items with explicit break categories (missing, extra, field mismatch), as in finance "break management". (2) A cautionary tale for sales material: a regulated pipeline "worked" while silently dropping a whole class of records for about two years. That is the same failure mode as cloud collection drift. |

---

## Sources

All accessed **2026-12-15**.

- [S1] Crossref record, 10.1016/j.fsisyn.2026.100702 — https://api.crossref.org/works/10.1016/j.fsisyn.2026.100702 ; resolves via https://doi.org/10.1016/j.fsisyn.2026.100702 to PII S2589871X26000458 (accessed 2026-12-15)
- [S2] Crossref record incl. reference list and funders, 10.1016/j.fsidi.2026.302070 — https://api.crossref.org/works/10.1016/j.fsidi.2026.302070 ; resolves via https://doi.org/10.1016/j.fsidi.2026.302070 to PII S2666281726000272 (accessed 2026-12-15)
- [S3] OpenAlex records for both DOIs (affiliations, keywords, publication dates) — https://api.openalex.org/works/doi:10.1016/j.fsidi.2026.302070 ; https://api.openalex.org/works/doi:10.1016/j.fsisyn.2026.100702 (accessed 2026-12-15)
- [S4] Unpaywall (FOREST oa_status closed, published 2026-02-13) — https://api.unpaywall.org/v2/10.1016/j.fsidi.2026.302070 ; Semantic Scholar (DBLP key journals/di/JeongKLP26) — https://api.semanticscholar.org/graph/v1/paper/DOI:10.1016/j.fsidi.2026.302070 (accessed 2026-12-15)
- [S5] Reedy P. (2026), full text, PMC13382332 (JATS XML via NCBI E-utilities) — https://pmc.ncbi.nlm.nih.gov/articles/PMC13382332/ ; https://eutils.ncbi.nlm.nih.gov/entrez/eutils/efetch.fcgi?db=pmc&id=13382332&rettype=xml (accessed 2026-12-15)
- [S6] Crossref listing of FSI: DI March 2026 items (vol. 56, licences) — https://api.crossref.org/journals/2666-2817/works?filter=from-pub-date:2026-03-01,until-pub-date:2026-03-31 (accessed 2026-12-15)
- [S7] Korea University DFRC, Cloud & Virtual Asset research page (FOREST description, ">90% precision") — http://dfrc.korea.ac.kr/CloudVirtualAsset (accessed 2026-12-15)
- [S8] FOREST code and README, dfrc-korea — https://github.com/dfrc-korea/FOREST ; raw files https://raw.githubusercontent.com/dfrc-korea/FOREST/main/README.md , …/compare_specs.py , …/db_schema.py , …/solve-it/T1024.md (accessed 2026-12-15)
- [S9] FOREST mirror, naaya17 — https://github.com/naaya17/FOREST (accessed 2026-12-15)
- [S10] Crossref search, earlier Interpol digital-evidence reviews (10.1016/j.fsisyn.2020.01.015; 10.1016/j.fsisyn.2022.100313) — https://api.crossref.org/works?query.bibliographic=Interpol+review+digital+evidence+Reedy (accessed 2026-12-15)
- [S11] Roussev, Barreto, Ahmed (2016), DOI 10.1007/978-3-319-46279-0_11 — https://doi.org/10.1007/978-3-319-46279-0_11 (accessed 2026-12-15)
- [S12] Yang et al. (2022) CATCH, DOI 10.1016/j.fsidi.2022.301442 — https://doi.org/10.1016/j.fsidi.2022.301442 (abstract via OpenAlex) (accessed 2026-12-15)
- [S13] arXiv 1603.06542 (kumodd) — https://arxiv.org/abs/1603.06542 (accessed 2026-12-15)
- [S14] Roussev & McCulley (2016) — https://doi.org/10.1016/j.diin.2016.01.013 ; [S14b] Roussev et al. (2016) — https://doi.org/10.1016/j.diin.2016.05.001 (accessed 2026-12-15)
- [S15] Godefroid, Lehmann, Polishchuk (2020) — https://doi.org/10.1145/3395363.3397374 (accessed 2026-12-15)
- [S16] Pawlaszczyk et al. (2022) — https://doi.org/10.12688/openreseurope.14784.1 (accessed 2026-12-15)
- [S17] Azahari, Oliveri, Balzarotti (2026) — https://doi.org/10.1016/j.fsidi.2026.302059 ; EURECOM record https://www.eurecom.fr/en/node/4899646 (accessed 2026-12-15)
- [S18] Spichiger & Adelstein (2025) — https://doi.org/10.1016/j.fsidi.2025.301867 (accessed 2026-12-15)
- [S19] Hargreaves, van Beek, Casey (2025) SOLVE-IT — https://doi.org/10.1016/j.fsidi.2025.301864 ; https://github.com/SOLVE-IT-DF/solve-it (accessed 2026-12-15)
- [S20] Wickramasekara et al. (2026) AutoDFBench 1.0 — https://doi.org/10.1016/j.fsidi.2026.302055 ; preprint https://arxiv.org/html/2512.16965v1 (accessed 2026-12-15)
- [S21] Atlidakis, Godefroid, Polishchuk (2019) RESTler — https://doi.org/10.1109/ICSE.2019.00083 (accessed 2026-12-15)
- [S22] Nelson, Steggall, Long (2014) — https://doi.org/10.1016/j.diin.2014.05.004 (accessed 2026-12-15)
- [S23] Horsman (2019) — https://doi.org/10.1016/j.diin.2019.01.009 ; [S23b] Horsman (2024) — https://doi.org/10.1016/j.fsidi.2024.301843 (accessed 2026-12-15)
- [S24] Brunty (2022) — https://doi.org/10.1002/wfs2.1474 ; [S24b] Yoo, Park, Jeong (2026) — https://doi.org/10.1111/1556-4029.70362 (accessed 2026-12-15)
- [S25] NIST CFTT Federated Testing — https://www.nist.gov/itl/ssd/software-quality-group/computer-forensics-tool-testing-program-cftt/federated-testing (accessed 2026-12-15)
- [S26] NIST CFTT Cloud Data Extraction page and CDX spec v1.1 (Jan 2025) — https://www.nist.gov/itl/ssd/software-quality-group/computer-forensics-tool-testing-program-cftt/cftt-technical/cloud ; https://www.nist.gov/system/files/documents/2025/01/17/Cloud%20Data%20Extraction%20Specification%20Test%20Assertions%20and%20Test%20Cases%20v1.1.pdf (accessed 2026-12-15)
- [S27] NIST IR 8471 v1.1 — https://www.nist.gov/system/files/documents/2025/01/17/Cloud%20Test%20Data%20Creation%20and%20Population%20Document_Version1.1.pdf ; https://doi.org/10.6028/NIST.IR.8471 ; [S27b] DHS S&T AXIOM v6.11 report — https://www.dhs.gov/sites/default/files/2023-11/23_1113_st_test_results_for_cloud_data_extraction_tool_magnet_axiom%20v6.11.0.34807.pdf (accessed 2026-12-15)
- [S28] Göbel et al. (2020) hystck — https://doi.org/10.1007/978-3-030-56223-6_5 ; https://dl.ifip.org/hal-03657236 (accessed 2026-12-15)
- [S29] Göbel et al. (2022) ForTrace — https://doi.org/10.1016/j.fsidi.2022.301344 (accessed 2026-12-15)
- [S30] Du et al. (2021) TraceGen — https://doi.org/10.1016/j.fsidi.2021.301133 (accessed 2026-12-15)
- [S31] Scanlon, Du, Lillis (2017) EviPlant — https://doi.org/10.1016/j.diin.2017.01.010 (accessed 2026-12-15)
- [S32] Gonzales, LaTourrette, Doherty (2025) AKF — https://doi.org/10.1016/j.fsidi.2025.302004 (accessed 2026-12-15)
- [S33] Plankl, Göbel, Baier (2026) — https://doi.org/10.1016/j.fsidi.2026.302053 (accessed 2026-12-15)
- [S34] Garfinkel et al. (2009) — https://doi.org/10.1016/j.diin.2009.06.016 ; [S34b] NIST CFReDS — https://cfreds.nist.gov/ ; https://catalog.data.gov/dataset/computer-forensic-reference-data-set-portal (accessed 2026-12-15)
- [S35] Grajeda, Breitinger, Baggili (2017) — https://doi.org/10.1016/j.diin.2017.06.004 (accessed 2026-12-15)
- [S36] ISO/IEC 17043:2023 (catalogue page https://www.iso.org/standard/80864.html returned 403; edition and TOC confirmed from preview/TOC copies) — https://webstore.ansi.org/preview-pages/ISO/preview_ISO+IEC+17043-2023.pdf ; https://www.din.de/de/mitwirken/normenausschuesse/nqsz/veroeffentlichungen/wdc-beuth:din21:368496588/toc-3439856/download (accessed 2026-12-15)
- [S37] 42 CFR § 493.801 (CLIA PT enrollment and testing of samples) — https://www.law.cornell.edu/cfr/text/42/493.801 (accessed 2026-12-15)
- [S38] CNCF, in-toto graduation announcement (23 Apr 2025) — https://www.cncf.io/announcements/2025/04/23/cncf-announces-graduation-of-in-toto-security-framework-enhancing-software-supply-chain-integrity-across-industries/ (accessed 2026-12-15)
- [S39] SLSA Provenance spec v1.1 — https://slsa.dev/spec/v1.1/provenance (accessed 2026-12-15)
- [S40] Sigstore, Rekor overview — https://docs.sigstore.dev/logging/overview/ (accessed 2026-12-15)
- [S41] RFC 3161 — https://www.rfc-editor.org/rfc/rfc3161 (accessed 2026-12-15)
- [S42] RFC 9162 — https://www.rfc-editor.org/rfc/rfc9162 (accessed 2026-12-15)
- [S43] OpenID Foundation certification — https://openid.net/certification/ (accessed 2026-12-15)
- [S44] wpt.fyi about page — https://wpt.fyi/about (accessed 2026-12-15)
- [S46] ESMA Board of Supervisors Decision 2021/6 (ESMA41-356-187), DTCC Derivatives Repository, 8 Jul 2021, paras 6, 123–124 — https://www.esma.europa.eu/sites/default/files/library/esma41-356-187_decision_-_dtcc_derivatives_repository.pdf (accessed 2026-12-15)
- [S47] microsoftgraph/msgraph-metadata — https://github.com/microsoftgraph/msgraph-metadata (accessed 2026-12-15)
- [S48] oasdiff — https://github.com/oasdiff/oasdiff (accessed 2026-12-15)
- [S49] Li et al. (2013) — https://doi.org/10.1109/ICWS.2013.48 (accessed 2026-12-15)
- [S50] Espinha et al. (2015) — https://doi.org/10.1016/j.jss.2014.10.014 (accessed 2026-12-15)
- [S51] Sohan et al. (2015) — https://doi.org/10.1109/SERVICES.2015.43 (accessed 2026-12-15)
- [S52] Yasmin et al. (2020) — https://doi.org/10.1109/ICSME46990.2020.00024 ; https://arxiv.org/abs/2008.12808 (accessed 2026-12-15)
- [S53] Serbout & Pautasso (2024) — https://doi.org/10.13052/jwe1540-9589.2341 (accessed 2026-12-15)
- [S54] Schmiedmayer et al. (2023) — https://doi.org/10.1109/MOBILSoft59058.2023.00008 (accessed 2026-12-15)
- [S55] Optic repository (archived 12 Jan 2026) — https://github.com/opticdev/optic (accessed 2026-12-15)
- [S56] Specmatic — https://specmatic.io/ (accessed 2026-12-15)
- [S57] Pact docs — https://docs.pact.io/ (accessed 2026-12-15)
- [S58] Pact, "What is Pact good for?" — https://docs.pact.io/getting_started/what_is_pact_good_for (accessed 2026-12-15)

Note: [S45] intentionally unused.

---

## Confidence

| Finding | Confidence | Why |
|---|---|---|
| Both cited papers exist with the stated metadata | **High** | DOI resolution plus Crossref, OpenAlex and Semantic Scholar all agree. |
| Interpol review content as quoted | **High** | Full text read from PMC JATS XML. |
| FOREST method (traffic capture → OpenAPI → key-path diff) | **High for the released code; medium for the paper** | We read the code directly. The paper itself was not read. |
| FOREST quantitative results (>90% precision) | **Low / UNVERIFIED** | Lab web page only. |
| FOREST is not a DFRWS proceedings paper | **Medium** | Inferred from licence and article-number block; not confirmed. |
| "No prior work does continuous, ground-truth cloud-collection drift monitoring" | **Medium** | Absence of evidence after targeted searches of Crossref, OpenAlex and the web. Not a systematic review; Google Scholar was not queried directly. |
| NIST CDX scope (consumer services; assertions) | **High** | Spec PDF read. |
| Analogous-field mechanisms | **High** for RFCs, SLSA, CLIA, ESMA (primary text read); **medium** for ISO/IEC 17043 (TOC and previews only) | — |

---

## Open questions

1. **FOREST full text.** What are its actual precision/recall figures, dataset sizes, Teams/OneDrive versions compared, limitations and future-work section? Does it propose continuous monitoring? *Action:* get the PDF through a library or email the corresponding author (B. Jeong). Re-check the gap list before GATE 1.
2. Does the FOREST code have a licence? Licence UNVERIFIED; do not reuse code until confirmed.
3. Is there grey literature (Forensic Focus, vendor blogs, DFIR talks) reporting real cloud-collection drift incidents? Handed to 04-competition and 06-buyers-workflows.
4. Would an ISO/IEC 17043-style "proficiency testing for cloud collection" offering be accreditable, and is it attractive to ISO 17025 labs? Ask quality managers in interviews.
5. Is the CASE/UCO ontology (used by AKF and SOLVE-IT) the right format for fixture manifests and run results, or should the format be in-toto-native with a CASE export?
6. Would NIST CFTT accept EvidenceMesh-generated reports through Federated Testing, and does the CDX v1.1 assertion set need extending to enterprise SaaS (Teams, Slack, Vault)? A possible collaboration route.
7. Is "SFX" a real dataset framework? Not found; confirm with whoever wrote the task list.
8. Does Microsoft's `msgraph-metadata` history give a usable daily spec diff (commit cadence UNVERIFIED)? Handed to 02-provider-apis.

---

## Implications for EvidenceMesh

1. **The narrative is confirmed with real, citable sources.** The Interpol 2026 review gives quotable support for "monitoring and regression testing of acquisition tools" and "adapter maintenance schedules". Azahari et al. 2026 and CATCH 2022 give empirical evidence that drift and incompleteness happen. Use these in the methodology document (§10) and outreach, quoted accurately and without overstating.
2. **FOREST is complementary, not competing.**
   - It answers "what endpoints exist and did their shape change?" using undocumented APIs.
   - EvidenceMesh answers "does my collection method still return all known items with correct meaning?" using documented APIs and ground truth.
   - Positioning: "FOREST-style spec tracking is one input signal; EvidenceMesh adds known-answer verification and signed evidence."
   - Keep the brief's §3.3 gap statement, corrected: FOREST is a peer-reviewed research prototype with public code. Its Teams/OneDrive data is unpublished, and its diffing is structural-only.
3. **Architecture choices this research supports:**
   - a declarative fixture language in the style of ForTrace YAML scenarios, with TraceGen-style background noise;
   - a **pair/match reconciliation engine** with break categories;
   - **differential / N-version** comparison between two official collection paths;
   - spec diffing with oasdiff as a cheap pre-signal;
   - **in-toto Statement** run manifests with an RFC 3161 timestamp and optional transparency log;
   - a stability check on golden tenants before any drift verdict;
   - SOLVE-IT and CDX assertion IDs on every test case.
4. **Avoid:**
   - capturing traffic to find undocumented endpoints (conflicts with rule 4 and probably provider terms);
   - letting an LLM classify responses as pass/fail (rule 5);
   - building on Optic (archived).
5. **Product opportunity confirmed by gaps.**
   - No synthetic-data framework targets SaaS tenants, and NIST CDX does not cover enterprise collaboration platforms or Slack.
   - A published, versioned **SaaS golden-tenant corpus** plus a **daily public drift matrix** (as wpt.fyi does for browsers) could be both product and marketing.
6. **Correct the brief:**
   - §3.2 FOREST is probably not a DFRWS paper, and its public data covers Mattermost only.
   - The Interpol review was published online in July 2026, in the Dec 2026 volume.
   - "API-based evidence acquisition for cloud-native artifacts" is not a real title.
   - "SFX" was not found.
   - Optic is archived and part of Atlassian; update 04-competition.
