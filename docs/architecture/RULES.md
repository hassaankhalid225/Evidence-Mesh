# Reconciliation & drift rule catalogue — rule set `rs-1.1.0`

_Status: draft v1 · 2026-12-15_

Every finding is produced by exactly one rule. Rules are pure functions of
`(expected ground truth, collected items, collection telemetry, previous baseline)`.
No ML. Every rule has: ID, specification, classification, severity, explanation template,
positive tests and negative tests (in `internal/reconcile/*_test.go`).

## Matching (before any rule runs)
Collected items are matched to expected items in this order:
1. **Provider ID** captured at seed time (exact).
2. **Marker** (`EM1-…`) found in the item's marker-bearing field.
A collected item matched by marker but not by ID produces `ID-001`. Items matched by neither are
*unmatched* (candidates for `COMP-002`). Matching is deterministic: ties broken by provider ID order.

## Classification
| Class | Meaning | Default verdict impact |
|---|---|---|
| `completeness` | Evidence is missing, duplicated or truncated | FAIL |
| `meaning` | Evidence is present but says something different (content, edit/delete state, time) | FAIL |
| `structure` | Raw response shape changed (fields added/removed/renamed, types) without loss vs ground truth | WARN |
| `identity` | Identifiers or matching keys changed | WARN |
| `cosmetic` | Formatting-only difference within normaliser tolerance | INFO |
| `expected` | Matches an entry in the known-limitations registry (documented provider limit) | INFO |
| `transport` | Throttling or server errors during collection (telemetry, not an evidence defect) | can make a FAIL INCONCLUSIVE |

Severity: `critical` > `major` > `minor` > `info`.

**Listing order.** COMP-005 compares the positions of missing items with the order the provider
lists them in, declared per kind in the catalogue (`listOrder`): `creation` (default, oldest
first), `creation-desc` (newest first) or `unspecified`. With `unspecified`, with missing items of
different kinds, or with an unknown value, no page-boundary claim is made; the missing items are
still reported one by one as COMP-001.

**Known limitations.** A limitation (`reconcile.Limitation`, listed in the signed plan) matches a
finding when its provider and rule match and, if set, its `field` and `kind` match. The kind of a
finding is the child's kind for child findings, the item's kind for item findings, and the
container's kind (`groundTruth.containerKinds`) for container-level findings such as COMP-006. A
matched finding stays in the results, reclassified as `expected` with severity `info` and an
annotation citing the provider documentation; limitations never remove findings.

## Rules

<!-- BEGIN GENERATED RULE TABLE (emctl rules) -->
Rule set **`rs-1.2.0`**.

| ID | Name | Fires when | Class | Severity | Error category |
|---|---|---|---|---|---|
| COMP-001 | Missing item | An expected item has no match in the collection. | completeness | critical | incompleteness |
| COMP-002 | Unexpected item | A collected item (or child) in scope matches no expected item. | completeness | minor | inaccuracy:existence |
| COMP-003 | Duplicate item | More than one collected item (or child) matches the same expected key. | completeness | major | inaccuracy:existence |
| COMP-004 | Missing child | An expected attachment, version or reaction is absent from a matched item. | completeness | critical | incompleteness |
| COMP-005 | Page-boundary loss pattern | Two or more missing items in a container all sit at page-boundary positions of the expected order. | completeness | critical | incompleteness |
| COMP-006 | Count mismatch | The provider-reported total for a container differs from the number of items collected. | completeness | major | incompleteness |
| MEAN-001 | Content changed | An exact or normalized field differs from ground truth. | meaning | critical | inaccuracy:alteration |
| MEAN-002 | Edit state or history lost | The edit flag or prior versions the provider is declared to expose are missing or wrong. | meaning | critical | misinterpretation |
| MEAN-003 | Deletion state wrong | A deleted item is returned as live, a live item is flagged deleted, or a deleted item is returned when not requested. | meaning | critical | misinterpretation |
| MEAN-004 | Child content changed | A child's content hash or size differs from ground truth. | meaning | critical | inaccuracy:corruption |
| MEAN-005 | Wrong container | An item was collected from a different container than ground truth (e.g. a move not reflected). | meaning | major | inaccuracy:association |
| MEAN-006 | Thread relationship lost | A reply is not linked to its expected parent. | meaning | major | inaccuracy:association |
| TIME-001 | Timestamp shifted | A tolerance-mode timestamp is outside its tolerance (whole-hour shifts are flagged as probable time-zone errors). | meaning | major | inaccuracy:alteration |
| TIME-002 | Timestamp precision reduced | A timestamp equals ground truth truncated to a coarser precision. | cosmetic | minor | inaccuracy:alteration |
| CAPT-001 | Captured value unstable | A value captured at seed time (server-assigned) differs in the collection. | identity | major | inaccuracy:alteration |
| ID-001 | Provider ID changed | An item matched by its marker but not by the provider ID recorded at seed time. | identity | major | inaccuracy:association |
| FIELD-001 | Field missing | A compared field is absent or empty in the collected item. | meaning | major | incompleteness |
| STRUCT-001 | Raw schema changed | The JSON paths/types of raw responses differ from the baseline fingerprint. | structure | minor | misinterpretation |
| ORDER-001 | Order changed | The kind is declared ordered and the collection order differs from creation order. | structure | minor | inaccuracy:association |
| XPORT-001 | Degraded transport | Throttling (429) or server errors (5xx) occurred during collection. | transport | info | none |
<!-- END GENERATED RULE TABLE -->

## Verdict
Evaluated in this order; the first that applies is the verdict.
- **SEED_INCOMPLETE** (since `rs-1.1.0`, PRD FR-SEED-02): seed verification was performed and at
  least one seeded item was not proven present as planted (`results.seedCheck.missing` or
  `.mismatched` is not empty). Seed verification runs when the plan pre-registers it
  (`plan.seedVerification`) or a read-back is recorded; a pre-registered check with no read-back
  leaves every item unproven. Findings are still computed and kept. See "Seed verification" below.
- **FAIL**: any `completeness` or `meaning` finding of severity ≥ major not covered by the known-limitations registry.
- **INCONCLUSIVE**: FAIL conditions coincide with degraded transport (XPORT-001: throttling or
  server errors during collection). _(Planned: also when missing items are still inside a
  provider's documented settle window.)_
- **WARN**: only `structure`/`identity` findings, minor completeness/meaning findings, or `cosmetic` findings of severity ≥ minor (e.g. precision loss).
- **PASS**: otherwise.

## Seed verification (`reconcile.CheckSeed`)
A pure function of the ground truth and the provider's read-back (`collection.json` →
`seedReadBack`). For each ground-truth item, in key order:

| Outcome | When | Recorded in |
|---|---|---|
| missing | no provider ID recorded at seed time; no read recorded for the key (or for another provider ID); the read did not find the item (404, 5xx after retries, malformed response) | `seedCheck.missing` (with HTTP status and raw capture digest) |
| mismatched | the item was read back but an identity field the read path declares (`compared`: `container`, `deleted`, `kind`, `parent`) differs from ground truth | `seedCheck.mismatched` (one entry per field, with expected and observed values) |
| verified | otherwise | counted in `seedCheck.verified` |

Content fields, children and timestamps are **not** compared here; they are reconciliation's job.
Lists are sorted by key, provider ID, then field, so the result hash is independent of read order.
Examples and tests: `internal/reconcile/seed_test.go` (positive, each negative case, precedence,
determinism), `internal/e2e/seed_test.go` (simulated provider end to end).

## Drift (across runs)
_Implemented in `internal/drift` (`emctl demo --ledger`, `emctl drift`). Every run is appended to a
hash-chained ledger; loading a ledger replays it and rejects any edited, removed, reordered or
backfilled entry._

A *finding signature* = `(rule ID, fixture set, item key or field path)`.
- New signature vs previous run → **suspected drift**.
- Same signature in `confirmations` consecutive runs (default 2) or on an immediate confirmation
  re-collection → **confirmed drift** (alerts fire).
- Signature that disappears → **resolved**.
- Signature that flips ≥3 times in 10 runs → **flaky** (tracked separately; never silently dropped).
- INCONCLUSIVE and SEED_INCOMPLETE runs neither advance nor reset any of these counters
  (FR-DRF-03); a SEED_INCOMPLETE run raises a `seed-incomplete` ops alert instead.
