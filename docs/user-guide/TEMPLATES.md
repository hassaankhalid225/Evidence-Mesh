# Customer templates

_Template set 1.0.0. PRD FR-EVD-10 (F-EVD-09) and F-DRF-07. Command: `emctl templates`._

EvidenceMesh supplies objective test results. It does not supply validation. The customer
templates help a forensic unit record its **own** method validation or verification work. They are:

- separate documents, not part of any evidence pack;
- unsigned;
- editable: `.docx` (Word, LibreOffice and most quality-management systems) and `.md`;
- marked on the first page and in the header of every page: **"To be completed and signed by the
  customer."**

Every template starts with this notice:

> To be completed and signed by the customer. EvidenceMesh does not state that any method is valid
> or fit for purpose. This template is unsigned and is not part of any signed EvidenceMesh evidence
> pack.

It is followed by FSR-G-218 Issue 2, §8.2.1: "A statement from a third party that the method is
valid is not an acceptable alternative" [FSR-G-218].

## The four templates

| File | Template | What it is for | Main references |
|---|---|---|---|
| `end-user-requirements` | End-user requirements | Write down what the people who rely on the collection need from it, before reviewing any data. Has a requirements table with three rows marked `EXAMPLE` to replace or delete, and empty rows. | FSR Code 24.4.5 (paraphrase), 24.8.1, 24.3.8 d (paraphrase); FSR-G-218 §7.3.3 |
| `statement-of-completion` | Statement of validation/verification completion | The unit's own short statement at the end of its validation or verification. Headings for strengths, weaknesses, limitations, and caveats are empty. Section 3 lists the EvidenceMesh packs used as validation data. | FSR Code 24.13.1, 24.13.3, 24.3.2, 24.10.1, 24.1.6 (paraphrase); ISO/IEC 17025 7.2.2.4; FSR-G-218 §8.1.1, §8.2.1 |
| `impact-assessment` | Change impact assessment | Assess a change that may affect a method: a drift found by EvidenceMesh tests, or a published provider change. The facts of the drift and of the change entries can be filled in (F-DRF-07). | FSR Code 24.9.18, 24.9.19, 97.4.10, 97.4.11; ISO/IEC 17025 7.2.2.2; FSR-G-218 §6.1.3(c), §5.1.3 (paraphrase) |
| `reviewer-attestation` | Reviewer attestation | Independent review of the unit's record. Lists the packs (with SHA-256) and suggested checks; the result and notes columns are empty. | FSR Code 24.11.1, 24.9.5, 24.3.2, 97.4.10, 24.8.1, 24.12.1 |

The statement of completion should be "no more than two sides of A4 paper in plain language"
(FSR Code 24.13.1). The template is longer than that because it includes guidance (section 1), the
pack facts (section 3) and sources. You can delete the guidance and sources sections from the copy
you sign.

### Headings

- **End-user requirements:** 1. How to use this template · 2. Document control · 3. EvidenceMesh
  test streams (facts) · 4. Requirements · 5. Review and agreement of the requirements · 6. Sources
- **Statement of validation/verification completion:** 1. How to use this template · 2. Document
  control · 3. Validation data supplied by EvidenceMesh (facts) · 4. Other data reviewed · 5. Summary
  of the work · 6. Strengths · 7. Weaknesses · 8. Limitations · 9. Caveats and conditions of use ·
  10. Statement and decision by the unit · 11. Authorisation · 12. Sources
- **Change impact assessment:** 1. How to use this template · 2. Document control · 3. The change:
  facts recorded by EvidenceMesh · 4. Provider change entries (facts from the change watcher) ·
  5. Description of the change · 6. Risk assessment · 7. Decision · 8. Authorisation · 9. Sources
- **Reviewer attestation:** 1. How to use this template · 2. Document control · 3. Reviewer ·
  4. EvidenceMesh packs in the record (facts) · 5. Other material reviewed · 6. Checks performed ·
  7. Findings of the review · 8. Attestation · 9. Sources

## Generate the templates

```
emctl templates --out DIR [--pack DIR]... [--period DIR]
                [--stream S --signature SIG [--store DIR | --ledger FILE]]
                [--watch-dir DIR [--change-id ID]...]
                [--key PUB.pem] [--tsa-root ROOT.pem] [--key-history FILE]
```

| Flag | Meaning |
|---|---|
| `--out DIR` | Where to write. Existing files are never overwritten; the command stops and writes nothing. |
| `--pack DIR` (repeatable) | A run evidence pack used as validation data. |
| `--period DIR` | A period pack (`emctl bundle`) used as validation data. |
| `--stream S --signature SIG` | The drift issue that fills in the impact assessment. Use the stream and signature shown by `emctl drift`, `emctl watch suggest`, the API or the web app. |
| `--store DIR` | The issue's transitions come from the store's ledger, and every run pack that recorded a transition is verified too. |
| `--ledger FILE` | The issue's transitions come from this ledger (no run packs). |
| (neither) | With `--period`, the issue's transitions come from the period pack. |
| `--watch-dir DIR` | Change-watcher directory. With `--stream`, the change entries linked to the issue (`emctl watch link`) and the links are included. |
| `--change-id ID` (repeatable) | Also include this change entry. Needs `--watch-dir`. |
| `--key`, `--tsa-root`, `--key-history` | Independently obtained trust inputs, as for `emverify`. Without them, packs are checked with the keys shipped inside them and the templates say so. |

Examples:

```
# Blank templates
emctl templates --out templates/

# Statement and reviewer attestation for a month's period pack
emctl templates --out templates/2026-12 --period packs/2026-12 \
  --key keys/root-key.pub.pem --tsa-root keys/tsa-root.pem

# Impact assessment for a confirmed drift, with the provider change linked to it
emctl templates --out templates/drift-1 --store .em/store \
  --stream sim/chat/sim-chat-core/sim-list-all --signature 'COMP-004|general|m-reacted|r-thumbs|' \
  --watch-dir .em/store/watch
```

Output: four `.docx` files, four `.md` files and `templates.json`. The index lists each file with
its size and SHA-256, the template set version, the notice, and the identifiers of the inputs (run
IDs with manifest SHA-256, period pack ID with index SHA-256, the drift issue, change entry IDs).

## Facts and customer entries

Each field and table column is one of three kinds:

| Kind | Who writes it | In generated templates |
|---|---|---|
| **Fact** | EvidenceMesh, copied from a record that verified | Filled in, or "Not supplied when this template was generated." |
| **Guide** | EvidenceMesh: a pre-printed label, for example a check a reviewer may perform | Printed as a label; the answer cells next to it are empty |
| **Customer entry** | The customer | Always empty (only the `EXAMPLE` rows of the requirements table have text, and they are marked) |

### What EvidenceMesh fills in, and from where

Facts are copied only from input that verifies. If any input does not verify, `emctl templates`
stops and writes nothing.

| Fact | Source | How it is verified |
|---|---|---|
| Run ID, test plan ID, stream, fixture and version, rule set, verdict, findings not covered by a documented limitation (count and rule IDs), documented limitations named in the plan, plan and manifest time-stamps, manifest SHA-256, configuration fingerprint SHA-256 | `--pack` | `evidence.Verify` (checks V01–V22, as `emverify`) |
| Period pack ID, period, streams, run and verdict counts, gap slots, drift events, open issues, index SHA-256, ledger head hash, index time-stamp | `--period` | `bundle.Verify` (checks P01–P09 and P13, including every run pack in it) |
| Verifier checks that passed with a caveat (for example a key shipped inside the pack) | `--pack`, `--period` | Copied from the verifier; check titles are quoted verbatim |
| Drift issue: stream, signature, rule ID and name, class, severity, error category, every recorded transition (time, from, to, run ID, manifest SHA-256), status at the end of the record | `--store`, `--ledger` or `--period` | Ledger hash chain and replay (`drift.LoadFile`) or the period pack; with `--store`, each run pack of a transition is verified and must match its ledger entry |
| **Configuration attribution:** components of EvidenceMesh's own configuration fingerprint that differed from the stream's previous conclusive run, per transition | Ledger events (`configChanged`) | As above. "none recorded" means no component differed, or there was no earlier conclusive run |
| Change entries: ID, watched source, providers, kind, title (verbatim, in quotation marks), link, published date as stated by the source, time recorded by the watcher, drift-candidate rules | `--watch-dir` | Change-log hash chain (`watch.LoadChanges`) |
| Links between a change entry and the issue: type, who recorded it (verbatim), when, whether it confirmed a machine suggestion, rationale (verbatim) | `--watch-dir` with `--stream` | Link-log hash chain (`watch.LoadLinks`) |

Local file paths are never written into the templates, so the same records give the same files on
any machine.

The same drift issue facts are also available as a machine-readable Change Event
(`emctl changeevent`, [CHANGE_EVENTS.md](CHANGE_EVENTS.md)).

### What EvidenceMesh never fills in

Everything in these sections is empty: document control, requirements (except the marked
examples), other data reviewed, summary of the work, strengths, weaknesses, limitations, caveats
and conditions of use, the statement and decision, the description of the change, the risk
assessment, the decision on revalidation, reviewer findings, and every name, role, signature and
date.

## How this is enforced

- **Structure.** Each section has a kind: guidance, facts, customer entry, assessment, conclusion,
  decision, authorisation or sources. `templates.Validate` refuses a template in which a customer
  entry has text, a fact appears outside a facts section, or an assessment, conclusion, decision or
  authorisation section holds anything other than empty customer entries and guide labels. Example
  rows are allowed only in customer-entry sections and must start with `EXAMPLE`. The renderers
  call it, so such a template is never written. Tests: `TestNoPrefilledConclusionFields`,
  `TestValidateRefusesPrefilledFields`.
- **Wording.** `templates.Lint` applies the forbidden-terms lint (`report.LintText`, FR-EVD-12)
  and a validity-language lint (`LintValidity`: "valid", "validity", "fit for purpose", "fitness
  for", "approved", "reliable", "accurate", "suitable", "meets the requirements" and close
  variants) to every EvidenceMesh-authored string. As in the forbidden-terms lint, a term is
  allowed inside quotation marks or after a negation in the same sentence. Quotations of standards
  and verbatim third-party facts are not EvidenceMesh-authored and are not checked for validity
  language. Tests: `TestLintValidity`, `TestLintCatchesAuthoredValidityLanguage`.
- **Determinism.** The same inputs give byte-identical files: no wall-clock time; DOCX zip entries
  carry a fixed time-stamp (1980-01-01) in a fixed order; the DOCX properties hold no dates; runs,
  change entries and links are sorted. Tests: `TestRenderIsDeterministic` and the CLI test.

## The DOCX files

Written with the Go standard library (`archive/zip`, `encoding/xml` escaping). Parts:
`[Content_Types].xml`, `_rels/.rels`, `docProps/core.xml`, `word/_rels/document.xml.rels`,
`word/document.xml`, `word/styles.xml` (Title, Heading 1–2, Quote, a table style) and
`word/header1.xml` (the notice on every page). Page size A4. The tests unzip each file and parse
every part with `encoding/xml`. When installed, pandoc 3.1.3 and LibreOffice 24.2 convert each file
in the tests; LibreOffice PDF renderings were also checked by eye. Microsoft Word has not been
tried (`UNVERIFIED`).

## Clause references

Clause numbers and quotations come only from `docs/research/01-standards-validation.md`, where
they were checked against the primary documents (accessed 2026-12-15). Text in quotation marks is
verbatim; other references are paraphrases and are labelled as such in the templates.

| Reference | Used for | In the research file |
|---|---|---|
| FSR Code 24.1.6 | SAI accountable for approving methods; sign-off can be delegated (paraphrase) | §1.2 |
| FSR Code 24.3.2 | "shall review the data to determine the adequacy, reliability and relevance to the intended use and the end user requirements" | §1.2 |
| FSR Code 24.3.8 d | Review of requirements and specification (paraphrase) | §1.2 |
| FSR Code 24.4.5 | End-user requirement: single, testable, what not how, essential or desirable, plain language (paraphrase) | §1.2 |
| FSR Code 24.8.1 | Acceptance criteria "shall be established in advance of the experimental part of the validation study or the review of validation data" | §1.2 |
| FSR Code 24.9.5 | Plan sign-off by someone with "independence from the development of the method" | §1.2 |
| FSR Code 24.9.18 | Minor changes "may not always require a full revalidation exercise. However, the impact of the change shall be risk assessed, verified against the original validation and authorised" | §1.2 |
| FSR Code 24.9.19 | "A revalidation exercise shall be carried out when changes are assessed to have the potential to influence the results obtained." | §1.2 |
| FSR Code 24.10.1 | Report summary "shall be retained for 30 years after the last use of the method" | §1.2 |
| FSR Code 24.11.1 | Independent evaluation "by personnel not involved in the development of the method or conducting the validation process" | §1.2 |
| FSR Code 24.12.1 | Raw data available for inspection | §1.2 |
| FSR Code 24.13.1 | Statement of completion: "no more than two sides of A4 paper in plain language", "strengths, weaknesses, and limitations" | §1.2 |
| FSR Code 24.13.3 | Caveats, uses, inadvisable circumstances, additional work (paraphrase; listed in the research checklist only, see below) | "What a validation record must contain", item 26 |
| FSR Code 97.4.10, 97.4.11 | Configuration and change risk assessment (verbatim) | §1.3 |
| FSR-G-218 §5.1.3 | Error categories (paraphrase) | §1.6 |
| FSR-G-218 §6.1.3(c), §7.3.3, §8.1.1, §8.2.1 | Verbatim | §1.6 |
| ISO/IEC 17025:2017 7.2.2.2, 7.2.2.4 | Verbatim | §2 |

### Open points

- **FSR Code 24.13.3** is referenced in the research file's checklist, not in its verbatim clause
  table. The template only points to it ("see FSR Code of Practice v2, 24.13.3") and does not
  quote it.
- **FSR-G-218** pre-dates Code v2 and cites legacy Code section numbers. The research file marks
  its currency as partly verified.
- The FSR Code applies to forensic science activities in England and Wales. Outside that scope,
  use the structure your own quality system requires. The templates are not legal advice.
- Microsoft Word rendering: `UNVERIFIED` (checked with LibreOffice and pandoc only).

## Sources

- [FSR Code] Forensic Science Regulator, *Code of Practice, Version 2* (May 2025; in force
  2 October 2025). <https://assets.publishing.service.gov.uk/media/68401f4be550203c8209cce9/2025_05_20_Code_of_Practice_final.pdf>
  (accessed 2026-12-15).
- [FSR-G-218] Forensic Science Regulator, *Method Validation in Digital Forensics*, FSR-G-218
  Issue 2. <https://assets.publishing.service.gov.uk/media/5f6ca608d3bf7f7231ac65e0/218_Method_Validation_in_Digital_Forensics_Issue_2_New_Base_Final.pdf>
  (accessed 2026-12-15).
- [ISO/IEC 17025] ISO/IEC 17025:2017 (public copy incorporated by reference).
  <https://law.resource.org/pub/us/cfr/ibr/inc/iec/iec.17025.2017.pdf> (accessed 2026-12-15).
