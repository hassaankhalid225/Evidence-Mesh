# ADR-0026 — Plan before seed, and plan versioning

- **Status:** Accepted (delegated, see ADR-0000; not a GATE, so no GATE-LOG entry). Implemented
  2026-12-18 under rule set `rs-1.8.0`, check **V23**. Tested with the simulator, the three
  connector fakes and development TSAs only. No live tenant and no public TSA was used.
- **Date:** 2026-12-18
- **Requirements:** PRD FR-EVD-02 (pre-registered plan before seeding; a plan edited after a run
  used it is rejected and a new plan version is required), FR-EVD-03 (acceptance criteria per
  assertion), the drift ledger (ADR-0009) and the period pack (P05–P08).
- **Related:** ADR-0004 (DSSE + Ed25519 + RFC 3161), ADR-0007 (publisher key history), ADR-0009
  (published ledger heads), ADR-0017 (dual-path), ADR-0022 (archive chain, V21),
  EVIDENCE_PACK_SPEC §5, §9, §10, §11; METHODOLOGY "Pre-registration".
- **Rule-set numbering.** `rs-1.7.0` (the run record, check V22) was
  released first. `rs-1.8.0` is `rs-1.7.0` **plus** the `PlanBeforeSeed` switch: an `rs-1.8.0`
  pack carries the run record and passes V22 as well as V23. The switch is a separate field in
  `internal/reconcile/rulesets.go`, and every code path keys off that field, not off a version
  string.

## Context

### What the code did before this change (analysis, commit c81d904)

1. `emctl seed`, `emctl demo` and `emctl schedule` **seed first** (`campaign.Seed`, `seedSet`).
2. Then `evidence.BuildPlan(groundTruth, …)` makes `plan.json`. It commits to the **seeded**
   ground truth (`groundTruthSha256`, which includes the provider IDs, and `groundTruthRoot`),
   criteria derived from it, and limitations derived from it.
3. `plan.json` is signed (DSSE/Ed25519) and RFC 3161 time-stamped **after seeding and before
   collection**.
4. V07 compares the plan time only with the manifest time. Nothing in a pack shows when seeding
   happened relative to the plan.
5. EVIDENCE_PACK_SPEC §11 and ARCHITECTURE §10 item 1 list FR-EVD-02 ("before seeding … plan
   token genTime < run start") as not built.
6. Nothing ties two runs' plans together. When a plan changes (a new fixture version, another
   requirement profile, a new limitation), the drift tracker compares the runs as if they ran the
   same test. FR-EVD-02's acceptance ("a new plan version is required and later runs reference
   it") is not met.

So a publisher could seed, look at what the tenant did, and only then fix the expectations. The
plan proved "before collection", not "before seeding".

### Why the order matters

The FSR Code of Practice v2 says acceptance criteria "shall be established in advance of the
experimental part of the validation study or the review of validation data" (24.8.1), and "If a
method is amended during validation, then the validation is invalid" (24.3.7). Both are quoted in
`docs/research/01-standards-validation.md` from the FSR Code PDF,
https://assets.publishing.service.gov.uk/media/68401f4be550203c8209cce9/2025_05_20_Code_of_Practice_final.pdf
(accessed 2026-12-15; not re-read for this ADR). Seeding is part of the experiment: the tenant's
behaviour while seeding (rejected writes, changed values, throttling) is observed data.

### Primary sources read for this ADR (accessed 2026-12-18)

| Source | What it says |
|---|---|
| RFC 3161 §1, https://www.rfc-editor.org/rfc/rfc3161.txt | "A time-stamping service supports assertions of proof that a datum existed before a particular time." |
| RFC 3161 §2.4.2 | "genTime is the time at which the time-stamp token has been created by the TSA." "accuracy represents the time deviation around the UTC time contained in GeneralizedTime." |
| Semantic Versioning 2.0.0, https://semver.org/spec/v2.0.0.html | Summary: "MAJOR version when you make incompatible API changes", "MINOR version when you add functionality in a backward compatible manner", "PATCH version when you make backward compatible bug fixes". Rule 3: "Once a versioned package has been released, the contents of that version MUST NOT be modified. Any modifications MUST be released as a new version." |

A time-stamp proves that a datum existed **before** a time. It does not prove when anything
else happened. So the order "plan, then seed" can be proven by a trusted time only on the plan
side; the seed side needs either a trusted time after seeding, or a commitment that makes a
post-seed plan useless.

## Decision (a) — The plan is pre-registered before the first seed write

The test plan is split into two signed, RFC 3161 time-stamped documents.

1. **Pre-registration** (`preregistration.json`, `preregistration.dsse.json`,
   `preregistration.tsr`; payload type
   `application/vnd.evidencemesh.pre-registration+json; version=1`). It is signed and
   time-stamped **before the first seed request**. It holds everything that defines the test and
   can be known before seeding:
   - **subject** (what is tested): provider, evidence type, fixture name/version and hashes,
     `seedPlanSha256` (SHA-256 of the canonical JSON of the expanded fixture's ordered seed steps,
     the deterministic seed plan) and the step count, the provider catalogue hash, the expected
     item count, `expectedGroundTruthSha256`, the recipe and any second path;
   - **judgement** (how results are judged): rule set and rule-catalogue hash, limitations,
     verdict policy, acceptance-criteria version and requirement profile, seed read-back, settle
     window and stability re-read;
   - the **plan version** (decision b).

   `expectedGroundTruthSha256` commits to each expected item **without** what seeding assigns:
   provider ID, raw reference, listing position, and every field the catalogue marks `captured`
   or does not declare. A seeder adds only those, so the same hash is computed from the fixture
   before seeding and from the seeded ground truth afterwards. The three connector fakes (M365,
   Gmail, Slack) and the simulator were checked against this in tests.

2. **Seed record** (`plan.json`, signed and time-stamped after seeding and before collection, as
   before). It keeps every existing field, so every check V01–V22 works unchanged, and adds
   `plan.seedRecord`: the pre-registration's payload hash, ID and plan version, the publisher's
   time of the first seed request and of the end of seeding, and the number of seed log entries.
   It binds the provider IDs (through `groundTruthSha256`) to the pre-registration.

**V23 "Plan precedes seed"** (only under rule sets with `PlanBeforeSeed`) checks:

- the pre-registration's signature, by the key that signed the plan, and its RFC 3161 token
  against the trusted TSA roots;
- its schema, and the definition hash, subject hash and stream recomputed from its content;
- that `plan.seedRecord` names this pre-registration (payload hash, ID, plan version) and that
  every method and judgement field of `plan.json` equals the pre-registered one;
- that the seeded ground truth is the expected one: fixture hashes, catalogue hash, item count,
  `expectedGroundTruthSha256`, and the seed log length;
- that `manifest.planVersion` is the pre-registered version;
- the **order**: pre-registration genTime ≤ `seedRecord.firstRequestAt` ≤ `seedRecord.endedAt`,
  and pre-registration genTime ≤ `plan.tsr` genTime. A failed order check says "PLAN AFTER SEED".

The seeder waits until the publisher's clock has passed the pre-registration's genTime before
the first request (at most `campaign.MaxClockSkew` = 10 s; otherwise it refuses to seed), because
LocalTSA and many TSAs truncate genTime to whole seconds.

### Why this design (options considered)

| Option | Pros | Cons |
|---|---|---|
| **A. Pre-registration + seed record (chosen)** | Plan and expectations fixed before any tenant write; the seed record keeps the plan's existing content, so V01–V22 and every older reader are unchanged; the expected-ground-truth commitment makes adjusting expectations after seeding detectable whatever the clocks say | Two more files per pack; the first-request time is the publisher's clock |
| B. Move all of `plan.json` before seeding | One document | `plan.json` commits to provider IDs (`groundTruthSha256`, `groundTruthRoot`), which do not exist before seeding; every check that reads them would change meaning |
| C. Keep the plan after seeding and add a third token at seed start | Small change | The plan's content is still fixed after the tenant was observed; the order of the *expectations* is not proven |
| D. Ask the provider for a trusted seed time (audit log) | Independent seed time | Provider-specific, needs extra scopes, not offline-verifiable by a third party; recorded as OPEN_QUESTIONS 39 |

### What V23 proves and does not prove

- **Proves** (trusted time): the definition, including the expected ground truth and the
  acceptance rules, existed before the TSA's genTime, and that genTime is not after the seed
  record's time-stamp, which was made after seeding ended.
- **Proves** (commitment): the seeded ground truth is the one the pre-registration expected, so
  expectations cannot have been fitted to what seeding produced.
- **Does not prove** with a trusted time that no seed write happened before the pre-registration:
  `firstRequestAt` is the publisher's clock. A publisher could seed early, discard the result and
  seed again. Its effect is limited (the expectations were still fixed in advance), but it is not
  excluded cryptographically. Independent corroboration is the provider's own creation times or
  audit log (OPEN_QUESTIONS 39).
- **Does not prove** that the pre-registered acceptance criteria are adequate for a customer's
  purpose, or that "in advance" in the sense of the customer's accreditation is met
  (OPEN_QUESTIONS 38).

## Decision (b) — Plan versioning: a recorded plan change inside the same stream

Every pre-registration carries `planVersion`:

- `stream` — `provider/evidenceType/fixture/recipe`, the drift ledger stream;
- `version` — semantic `MAJOR.MINOR.PATCH`; `1.0.0` for a stream's first plan; a changed
  **subject** is the next MAJOR, a changed **judgement** alone the next MINOR; PATCH is reserved
  and stays 0 (the definition is content-addressed, so there is no "fix without change");
- `definitionSha256`, `subjectSha256` — hashes of the canonical definition and subject;
- `supersedes` — the `definitionSha256` of the version it replaces (absent for 1.0.0).

The same definition keeps the same version record. A changed definition can never reuse a
version (SemVer rule 3 above). The version is chosen by `NextPlanVersion` from the stream's last
recorded plan in the drift ledger. The baseline schema is outside the definition, because it is a
reference for MEAN-003, not part of the test (so a new baseline does not bump the version).

### Options considered

| Option | Pros | Cons |
|---|---|---|
| **A. Recorded plan change in the same stream (chosen)** | Stream identity still drives scheduling, gaps, period completeness (P05) and alerts; a confirmed drift cannot be "laundered" by tweaking the plan to start a clean series; the change is visible in the ledger, on events and in the period pack | The tracker must treat the change as a boundary |
| B. New ledger series per plan version | Simple: every series has one plan | Gaps and completeness break at every plan change; a publisher could hide a confirmed issue by bumping the plan; auditors must join series by hand |
| C. No versions, only the plan hash per run | Least code | FR-EVD-02 acceptance not met; changes invisible |

### Drift comparisons across a plan change

Runs under different plan versions are **never silently compared**:

- the ledger's `Append` and its replay (`ReadJSONL`) enforce the chain: same definition → the
  identical version record; otherwise `supersedes` must name the stream's last recorded plan and
  the version must be its exact next MAJOR or MINOR. A broken chain is refused ("supersedes chain
  is broken"). The ledger is hash-chained, so editing a link needs re-hashing every later entry,
  which published heads (ADR-0009) expose;
- the tracker treats a plan change, including a change to or from a run with no plan version, as
  a **comparison boundary**: confirmation counts and flaky windows of the stream's issues restart,
  an issue confirmed under the old plan and seen again goes back to *suspected* (it must be
  confirmed again under the new plan), and every event caused by that run carries
  `planChanged {from, to, supersedes}`;
- the run's own drift record (`manifest.drift`, the run record of `rs-1.7.0`) is previewed against
  the ledger before sealing. The preview passes the run's plan version to the tracker, so it sees
  the same boundary, and records it as `manifest.drift.planChanged {from, to}`. V22 checks it
  against the pack (from ≠ to, `to` is the manifest's plan version, there is a previous run and the
  verdict is conclusive); V10 rejects it under a rule set without the switch; P13 checks it
  against the ledger replay (`drift.Ledger.ComparisonPlanChanges`, which follows the tracker:
  conclusive runs only). `drift.Ledger.PlanChanges`, used by the period index (P06) and the API,
  lists every change between consecutive runs of a stream, gaps excluded, inconclusive runs
  included, because the index reports what was run, not what was compared;
- `emctl` prints "[test plan changed: X -> Y; compared across a plan change]" on such a run;
- the period pack's index lists `planChanges` (stream, run, time, from, to, supersedes); P06
  recomputes them from the ledger, and P08 requires each run pack's `manifest.planVersion` to
  equal the ledger's record of it.

### Caveat

Two runs of one stream with **different** definitions scheduled concurrently can both pick the
same next version; the second to append is refused by the chain check. Scheduled runs of one
stream never overlap (ADR-0014: they share a lock key), but a manual `emctl demo --store` or
`emctl seed` beside the scheduler can. A refused append is reported as an error, never dropped
silently; the run can be repeated, and then picks the next version from the ledger.

## Interaction with other rule sets

- **rs-1.6.0 seed read-back.** Unchanged. The read-back, settle window and stability re-read are
  part of the pre-registered judgement, so a changed settle window is a new MINOR version.
- **rs-1.7.0 (run record, V22).** Kept: V22 checks the run record; V23 checks the
  pre-registration. An `rs-1.8.0` pack must satisfy both. The pre-registration's judgement also
  fixes the limitations registry reference (`limitationsRegistry`), so the registry a run was
  judged against is fixed before seeding too, and a new registry version is a new MINOR plan
  version.
- **V21 (archive chain, ADR-0022).** `preregistration.tsr` is one more token for the archive
  chain to cover (the archive renewal test now counts 7 earlier tokens instead of 5).
- **Older rule sets.** A pack sealed under `rs-1.0.0` … `rs-1.7.0` has no V23 and verifies as
  before (committed test packs). A pack that carries pre-registration files, `plan.seedRecord`
  or `manifest.planVersion` under a rule set without the switch fails V10 ("… is present, but a
  plan pre-registered before seeding is not part of rs-x").
- **Legacy flow.** Code that still seeds before planning (`campaign.Run`, `evidence.BuildPlan`
  without a pre-registration, used by `emctl probe` and the defect library) seals under
  `reconcile.SealingRuleSet(false)`, the newest rule set without the switch: `rs-1.7.0`. That
  flow can record the run record (`campaign.Config.Registry` and `DriftPreview` are set by the
  same callers either way), so it keeps V22. It cannot produce an `rs-1.8.0` pack, so it can never
  pass or skip V23.

## Consequences

- `emctl seed`, `emctl demo` and `emctl schedule` pre-register first, then seed, then sign the
  seed record. The API run detail shows the plan version and the V23 result.
- Packs grow by three small files.
- `emverify` (the library verifier) checks V23 offline with no new inputs.

## How to reverse

Release a later rule set without `PlanBeforeSeed` and seal new packs under it; packs sealed
under `rs-1.8.0` keep verifying (EVIDENCE_PACK_SPEC §10 rule 1). The ledger accepts runs with no
plan version (they are a plan-change boundary). Nothing stored has to change.

## Founder must re-check

- Whether a customer's accreditation body accepts this as "established in advance"
  (OPEN_QUESTIONS 38).
- Whether provider audit logs or creation times may be used to corroborate seed times, and the
  scopes that needs (OPEN_QUESTIONS 39).
