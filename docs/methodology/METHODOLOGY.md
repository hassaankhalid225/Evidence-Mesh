# EvidenceMesh test methodology (v1)

_Status: public, versioned with the rule set (`rs-1.0.0`). Last reviewed 2026-12-16.
This is the document a quality manager, examiner, opposing expert or court-appointed reviewer
reads to understand exactly what an EvidenceMesh test proves and what it does not._

> **What we supply:** objective test results (known-answer tests) for use in **your own** method
> validation or verification. **What we do not supply:** a statement that any method is valid, a
> certificate, or any claim about admissibility. FSR-G-218 §8.2.1: "A statement from a third
> party that the method is valid is not an acceptable alternative."

## 1. The question a test answers

> *On date D, when this collection method (provider API + collection recipe + configuration C)
> was used against a tenant holding a known dataset, did it return every item, and did each item
> keep its meaning?*

A test answers this for **one method, one configuration, one dataset and one point in time**.
SWGDE 18-Q-001 v2.1 §5.1.2.4 ("Cloud Imagers") recommends testing with "a combination of known
dataset (when practical) and empirical observation", at the frequency "At time of use", because
"cloud services change often". EvidenceMesh runs these tests on a schedule so that a result exists
close to any date on which you collected.

## 2. How one test works

```
fixture (YAML, versioned)  ──expand──▶  expected dataset (ground truth, hashed)
        │                                         │
        └──seed via official API──▶ test tenant   │
                                                  ▼
            pre-registered test plan ──sign + RFC 3161 time-stamp──▶ (before collection)
                                                  │
         collect with the method under test ──▶ collected records + every raw response
                                                  │
              deterministic reconciliation rules (rs-1.0.0) ──▶ findings + verdict
                                                  │
               signed, time-stamped manifest ──▶ Validation Evidence Pack ──▶ emverify (offline)
```

1. **Known dataset.** A fixture written in the Fixture Definition Language
   (`docs/architecture/FIXTURE_LANGUAGE.md`) declares every item, field, lifecycle event (edit,
   delete, restore, move, reaction, version), and how each field must be compared. Fixtures
   include edge cases: Unicode (combining marks, right-to-left text, emoji, zero-width characters),
   daylight-saving boundaries, empty and large content, and items placed exactly on page boundaries.
   Every item carries a unique marker (`EM1-<hash>-<key>`) so it can be matched even if the
   provider changes its IDs.
2. **Seeding** uses only the provider's official, documented API in a tenant that holds only
   synthetic data. Every seeding response is captured and hashed. Values that only the server
   decides (IDs, server timestamps) are recorded as *captured* values.
3. **Pre-registration.** Before collection starts, a test plan is signed and time-stamped. It
   fixes the expected dataset (Merkle root), the collection recipe, the rule set (with its hash),
   the known limitations and the acceptance criteria. FSR Code 24.8.1 says acceptance criteria
   "shall be established in advance". Nobody, including us, can change the expectations after
   seeing the results without the change showing.
4. **Collection** runs the method under test. Every raw response is stored, addressed by its own
   SHA-256.
5. **Reconciliation** compares the collected records with the expected dataset using explicit
   rules (§3). **No machine learning or language model decides any result.**
6. **Sealing.** A manifest records hashes of everything (ground truth, collection, raw responses),
   the configuration fingerprint (API version headers, tenant settings such as retention and holds,
   software versions), the findings and the verdict. It is signed and time-stamped.
7. **Verification.** Anyone can check the pack offline (`docs/methodology/VERIFYING_EVIDENCE.md`).
   The verifier **recomputes the result** from the recorded data, so a signed but false result
   is detected.

## 3. Rules and verdicts

The rule catalogue is in `docs/architecture/RULES.md`. It is generated from the code, and a test
keeps the two in step. Each rule has an ID, a class (completeness, meaning, structure, identity,
cosmetic, transport), a severity, and an error category based on the SWGDE/FSR error taxonomy
(incompleteness, inaccuracy, misinterpretation).

| Verdict | Meaning |
|---|---|
| **FAIL** | At least one completeness or meaning finding of severity major or above, not covered by a documented known limitation. |
| **INCONCLUSIVE** | FAIL conditions coincided with degraded transport (throttling/server errors); the run is repeated. |
| **WARN** | Only structure/identity findings, minor findings, or cosmetic findings such as reduced timestamp precision. |
| **PASS** | Every expected item was returned and kept its meaning under the declared comparison modes. |

The acceptance criterion is **100% agreement**. The dataset is purpose-built with known ground
truth, so any disagreement is reported. Nothing is averaged away.

**Drift.** A finding that was not present in the previous run is a *suspected* drift. It becomes
*confirmed* when it repeats (default: in 2 consecutive runs, or on an immediate re-collection).
Findings that come and go are tracked as *flaky*, never silently dropped. _(Cross-run drift
tracking is planned for M4; single-run tests are implemented now.)_

## 4. How we test the tester (error rates)

A test that never fails proves nothing. We measure the detection ability of the engine itself,
using two suites that run on every code change:

- **Seeded defect suite** (`emctl defects`). It applies 21 item-level defects (dropped items,
  truncated bodies, flattened edit history, lost attachments, shifted timestamps, wrong deletion
  state, broken threads, changed IDs, duplicated items, …) and transport-level defects (truncated
  pagination, the first item of each page dropped, a pagination loop that the collector must
  refuse with an error rather than loop or double-count). Each defect is applied repeatedly, with
  deterministic random choices, to correct collections. It also applies **control** changes that
  must *not* raise findings (line-ending changes in normalised text, re-ordering of unordered items, an unrelated new field, throttling bursts with and without a `Retry-After` header, a transient server error).
- **Provider-change suite.** The simulated provider is switched, after seeding, to behaviours a
  real provider might ship: the edit flag removed, edit history removed, reactions dropped, deleted
  items hidden, an off-by-one error at page boundaries, truncated bodies, a time-zone offset bug,
  reduced timestamp precision, and a page-size cap.

Current results (rule set rs-1.0.0, simulated provider, 3 fixture sets, 279 top-level items):

| Measure | Result |
|---|---|
| Injected defect instances detected | **672 / 672 (100.00%)** |
| Control false alarms | **0 / 39** |
| Clean repeated runs with any finding | **0 / 30** |
| Provider behaviour changes detected with the expected rule and verdict | **9 / 9** (page-size cap correctly PASSes) |

These figures describe the **engine against a simulated provider**. They are not a claim about
any real provider. Results against real provider test tenants will be published per provider
once those tenants run (`docs/STATUS.md`).

## 5. What a PASS does **not** show

Read these limits alongside any result:

1. **Scope.** Only the evidence types, fields, lifecycle events and comparison modes declared in
   the fixture were tested. Anything not declared was not tested.
2. **Configuration.** The result applies to the recorded configuration (API version, recipe,
   tenant settings, licence tier, collector version). FSR Code 97.4.10: methods "are validated to a
   specific configuration".
3. **Synthetic tenants.** Our tenants hold only synthetic data, at a smaller scale than real
   tenants. Behaviour that depends on volume, age of data, licence tier or tenant-specific policy
   may differ.
4. **Time.** A result describes the period of the run. Providers can change behaviour at any
   time, which is why tests repeat. The plan and manifest time-stamps bound when the test ran.
5. **Known limitations.** Documented provider limits are listed in each plan and classed as
   `expected`, not hidden. The versioned registry and its rules are in `LIMITATIONS.md`. A PASS with known limitations is still a PASS *only within them*.
6. **Seeding honesty.** The publisher seeds the tenant. Raw seeding responses are in the pack, so
   a reviewer can check that the tenant holds what the ground truth says. The methodology and rules
   are public.
7. **Not legal advice.** Whether a result supports a particular use in a particular case is for
   the recipient and, where relevant, the court.

## 6. Mapping to common validation records

| Requirement | Where it is met |
|---|---|
| Acceptance criteria fixed in advance (FSR Code 24.8.1) | Signed, time-stamped plan (V05, V07) |
| Raw data available for inspection (FSR Code 24.12.1–24.12.2) | `captures/`, `ground-truth.json`, `collection.json` |
| Specific configuration (FSR Code 97.4.10) | Manifest `configuration`, `versions`, `recipe` |
| Testing at time of use for cloud tools (SWGDE 18-Q-001 v2.1 §5.1.2.4) | Scheduled runs; pack time-stamps |
| Records kept 30 years after last use (FSR Code 24.10) | Offline-verifiable format built on published standards |
| Performance characteristics of the method (ISO/IEC 17025 7.2.2.4 c) | Period Validation Evidence Report, section I; formulas in §8 |

## 7. Change control

The rule set, fixture language and pack format are versioned. Any change that could alter a
verdict gets a new rule-set version and a new rule-catalogue hash. Older packs remain verifiable
with the rule set they name. Changes are listed in `CHANGELOG.md`.

## 8. Performance characteristics over a period

The period Validation Evidence Report (`emctl report --period`, section I) gives each test stream
two kinds of **descriptive test statistics** over the runs of the period (PRD FR-ENG-08;
ISO/IEC 17025 7.2.2.4 c lists "determination of the performance characteristics of the method"
among the validation records). They describe what the tests observed. They are **not** a
statement that any method is fit for a purpose, and EvidenceMesh sets no threshold for them.

Every input comes from the verified period pack: the index (P02–P06) and the run manifests
(P08), whose results the verifier recomputed (V14). The computation uses integers only, visits
runs in ledger order and has no randomness, so the same pack always gives the same figures.

**Definitions** for one stream *S* and the pack's period [*from*, *to*]:

| Symbol | Definition |
|---|---|
| *R* | The runs of *S* in the period pack (manifest time-stamp in [*from*, *to*]). |
| *C*, *N* | *C* = the runs in *R* whose verdict is not INCONCLUSIVE; *N* = \|*C*\|. An INCONCLUSIVE run had degraded transport, so its result says nothing about the provider; it is listed under anomalies instead. |
| *E*(r), *M*(r) | `results.stats.expectedItems` and `matchedItems` of run r: expected items, and expected items that were returned and identified (by provider ID or marker). Whether an item kept its meaning is measured by the findings, not here. |
| *Ec*(r), *Mc*(r) | `expectedChildren` and `matchedChildren`: child objects (attachments, reactions, …) of the items that were returned, and those of them that were returned. |
| *F*(r) | The set of finding signatures (`rule\|container\|key\|childKey\|field`) of run r, leaving out findings classed `expected` (documented limitations) or `transport`. This is the set the drift tracker uses. |

**Formulas**

- Item completeness = Σ<sub>r∈C</sub> *M*(r) / Σ<sub>r∈C</sub> *E*(r).
- Child-object completeness = Σ<sub>r∈C</sub> *Mc*(r) / Σ<sub>r∈C</sub> *Ec*(r).
- For each distinct set *X* among {*F*(r) : r ∈ *C*}: count(*X*) = \|{r ∈ *C* : *F*(r) = *X*}\|.
  The **reference set** *X\** is the set with the largest count; when several sets share the
  largest count, it is the one whose first run comes earliest in ledger order.
- Repeatability = count(*X\**) / *N*.

**Display.** A ratio *a*/*b* is shown as the percentage ⌊10000·*a*/*b*⌋ / 100 with two decimals,
next to *a* and *b*. It is truncated, never rounded up, so a rate below 100% is never shown as
100.00%. A ratio with *b* = 0 is shown as "–". When *N* = 0 the stream's figures are "not
computed". *N*, the number of runs and the period are always stated.

**Worked example** (also a unit test, `internal/report/periodsections_test.go`): a stream has four
runs. Runs 1 and 4 PASS with no findings and 10 of 10 items; run 2 FAILs with 9 of 10 items and
the finding `COMP-001|c|a||`; run 3 is INCONCLUSIVE. Child objects: 4 of 4, 3 of 4, 3 of 3.
Then *N* = 3; item completeness = 29/30 = **96.66%**; child-object completeness = 10/11 =
**90.90%**; the sets are {} twice and {`COMP-001|c|a||`} once, so *X\** = {} and repeatability =
2/3 = **66.66%**.

**How to read them.**

1. Repeatability measures how consistent the results were, not whether they were correct. A
   stream that misses the same item in every run has 100% repeatability and less than 100%
   completeness.
2. A small *N* says little. The figures cover only the period, the configurations and the
   synthetic tenant of these runs (§5).
3. Completeness is a recall-style figure for presence only. The findings and verdicts (§3) show
   whether returned items kept their meaning.

The same report lists **flaky signatures** with their presence pattern: one character per
conclusive run of the stream in the period, oldest first, `X` when the signature was present and
`-` when it was absent, with the number of changes between neighbouring runs ("flips").
