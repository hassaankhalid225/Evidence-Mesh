# ADR-0017 — Dual official-path reconciliation (rule set rs-1.5.0)

- **Status:** Accepted (delegated, see ADR-0000; not a GATE, so there is no GATE-LOG entry).
  Implemented: `internal/reconcile` (`XPATH-001`, `XPATH-002`, `RuleSet.DualPath`),
  `internal/campaign`, `internal/evidence` (V09, V10, V12, V13, V14, V16, V18), simulator `export`
  path, Gmail `list` + `list-raw` against the contract fake.
- **Date:** 2026-12-16
- **Related:** PRD F-REC-04 ("Dual official-path recipes (e.g. Graph vs Purview export; Slack Web
  API vs workspace export; Drive API vs Vault)", Should, M5) and FR-REC-05 ("Dual-path recipes MUST
  reconcile both paths against the same ground truth and report per-path results." Acceptance:
  "Pack shows path A and path B verdicts and divergent signatures separately."),
  `docs/architecture/EVIDENCE_PACK_SPEC.md` §10 (adding a rule set), ADR-0004 (evidence signing).

## Context
A collection tool reaches a provider through one official path (for example Gmail
`users.messages.get` with `format=full`). Forensic practice already uses a second, independent
tool or path to check the first: FSNView "runs several file-system parsers on one image and diffs
their DFXML", and differences "immediately note bugs in at least one of the tools" (Nelson,
Steggall, Long 2014, `docs/research/03-prior-art.md` [S22], accessed 2026-12-15). Practitioners
re-collect with a second tool or compare counts; "two tools on the same API inherit the same
provider limits" (`docs/research/04-competition.md` §weaknesses, Metaspike docs [S4], accessed
2026-12-15). EvidenceMesh holds what neither tool has: ground truth. So both paths can be checked
against it in one run, and against each other.

Before this ADR one run had one recipe. Gmail has two collection methods (`list` = `format=full`
plus `attachments.get`, `list-raw` = `format=raw` parsed by us; `docs/providers/gmail-messages.md`
§6, Gmail API reference `users.messages/get`, accessed 2026-12-15), but nothing ran both in one run.

## Options
| Option | Verifiable offline? | Cost | Notes |
|---|---|---|---|
| (a) Two separate packs, compared by a report | Each pack yes; the comparison no (no signed object holds both) | Small | A disagreement is not in any signed result; a reader must trust our report. |
| (b) One pack, second path pre-registered in the plan, both collections and all results in the signed manifest | Yes: the verifier recomputes both paths and the comparison | Medium | Needs a rule set (results and verdicts change). |
| (c) N paths | Yes | Larger | No provider offers more than two official paths we can build today. |

## Decision
**(b)**, for exactly two paths, under a new rule set **`rs-1.5.0`** (switch `DualPath`).

1. **Pre-registration.** The plan gains an optional `pathB` (a `Recipe`); path A is the plan's
   `recipe`. Both are signed and time-stamped before collection (V05, V07), so the second path
   cannot be chosen after the results are seen. The pair must be comparable
   (`provider.CheckPathPair`): same provider and evidence type, same containers (scope) and same
   `includeDeleted`, and a different method and name. A dual-path plan carries no listing-cap
   limitations: a plan limitation names no collection method, so a cap documented for one path
   could hide a real loss on the other (refused at plan time and by V10; future work).
2. **Pack.** `collection.json` gains an optional `pathB`: path B's collection, same shape, without
   seed read-back, stability re-read or a nested `pathB` (one seed verification and one stability
   re-read serve both paths, because they check the tenant, not a path). The pack layout is
   unchanged. The manifest gains `pathB` = `{recipe, collectionRoot, collectionItems, requests}`
   (V09, V12) and a `pathB` configuration-fingerprint component (V16), so a change of the second
   path is "our change" for drift attribution. Raw captures of both paths are in `captures/` (V13).
3. **Results** (`rs-1.5.0`, only in dual-path runs):
   - every ground-truth finding carries `path` (`A` or `B`); the drift signature appends
     `|<path>`, so the same problem on the two paths is tracked separately ("divergent signatures
     separately", FR-REC-05). Single-path runs carry no `path` and keep their signatures;
   - two new catalogue rules compare the paths with each other:
     - **XPATH-001 "Paths disagree on presence"** (completeness, major, `incompleteness`): an item
       or child object in scope is returned by one path and not by the other, and the miss is not
       covered by a documented known limitation;
     - **XPATH-002 "Paths disagree on a value"** (meaning, minor, `inaccuracy:alteration`): an
       item or child returned by both paths has different canonical values for a field the
       catalogue compares (mode not `ignore`), whether or not the fixture set the field.
     Cross-path findings carry no `path` and link no request rows (rows are per collection); their
     `rawRef` is the capture of the observation they cite;
   - `results.paths` lists each path with its recipe name, method, verdict and stats, and
     `results.crossPath` counts the comparison (items compared, in both, only in A, only in B,
     values compared, disagreements). Top-level `stats` stays path A's, except `findingsByRule`,
     which counts every finding of the result.
4. **Verdict policy** (deterministic, added to the plan's `acceptanceCriteria` of a dual-path
   plan). Each path's verdict is the existing policy over its own findings. The cross-path verdict
   is the same policy over the XPATH findings, with degraded transport on either path counting as
   degraded. The run's verdict is the worst of the three in the order FAIL, INCONCLUSIVE, WARN,
   PASS: **FAIL if either path fails against ground truth** (a conclusive failure on one path is
   not hidden by degraded transport on the other); a path disagreement on presence alone fails
   (XPATH-001 always co-occurs with a ground-truth finding on one path unless that path's miss is
   a documented limitation, which XPATH-001 excludes); a value disagreement alone gives WARN.
   SEED_INCOMPLETE (shared seed check or stability re-read) still takes precedence over everything,
   for the run and for each path.
5. **Verifier.** V10 rejects `plan.pathB`, `collection.pathB`, `manifest.pathB`, `results.paths`,
   `results.crossPath` and `findings[].path` under a rule set before `rs-1.5.0`, and inconsistent
   presence, an invalid pair, or a listing cap in a dual-path plan under `rs-1.5.0`. V14 recomputes
   both paths and the comparison from the shipped files under the pack's rule set. V18 resolves a
   path-B finding's request rows against path B's telemetry.
6. **Acceptance criteria `ac-1.1.0`.** Derivation adds one criterion per cross-path rule, only
   when the plan registers a second path (as STRUCT-001 only with a baseline); every other
   criterion counts the findings of both paths. Assessment is unchanged, so `ac-1.0.0` criteria
   in older packs assess exactly as before (V20).

## Consequences
- Simulator: a second official path, `export` (`GET /api/containers/{id}/export`, one response
  per container), and a profile `export-drops-item` where the export silently omits the newest
  item of every container while the listing returns it.
- Gmail: `list` (path A) and `list-raw` (path B) run in one campaign against the contract fake.
  Whether the two formats agree on a live tenant is **UNVERIFIED** (provider doc §9).
- **Not built:** Purview eDiscovery export vs Graph, Vault export vs Drive/Gmail API, Slack
  workspace export vs Web API. They need an E5 tenant, a Workspace edition with Vault, and Slack
  export rights (`docs/product/GAP_AUDIT.md` §5, "E5 / Vault licences"); none exists, so no such path is claimed.
- Per-path listing caps (a `method` on a limitation) are future work; until then a dual-path plan
  cannot carry a listing cap.
