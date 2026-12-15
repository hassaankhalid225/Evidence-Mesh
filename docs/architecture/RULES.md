# Reconciliation & drift rule catalogue — rule set `rs-1`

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

Severity: `critical` > `major` > `minor` > `info`.

## Rules

| ID | Name | Fires when | Class | Severity |
|---|---|---|---|---|
| COMP-001 | Missing item | expected item has no match | completeness | critical |
| COMP-002 | Unexpected item | collected item in scope matches nothing | completeness | minor |
| COMP-003 | Duplicate item | >1 collected item matches the same expected key | completeness | major |
| COMP-004 | Missing child | expected attachment / version / reaction / reply absent | completeness | critical |
| COMP-005 | Page-boundary loss | ≥1 missing item sits at a page boundary position (k·pageSize or k·pageSize−1) of the collection order | completeness | critical (annotates COMP-001) |
| COMP-006 | Count mismatch | provider-reported total (if exposed) ≠ items collected | completeness | major |
| MEAN-001 | Content changed | `exact`/`normalized` field differs | meaning | critical |
| MEAN-002 | Edit history flattened | expected item was edited, collection lacks edited flag / prior versions / shows original text | meaning | critical |
| MEAN-003 | Deletion state wrong | expected-deleted item is returned as live, or expected-live item flagged deleted | meaning | critical |
| MEAN-004 | Child content changed | attachment/version content hash differs | meaning | critical |
| TIME-001 | Timestamp shifted | `tolerance` field outside tolerance; if the shift is a whole number of hours (≤14h) the explanation says "probable time-zone/offset shift" | meaning | major |
| TIME-002 | Precision reduced | timestamp precision lower than declared (e.g. ms → s) | cosmetic | minor |
| CAPT-001 | Captured value unstable | a `captured` field differs from its seed-time value | identity | major |
| ID-001 | Provider ID changed | matched by marker only | identity | major |
| FIELD-001 | Field missing | a compared field is absent in the collected item | meaning | major |
| STRUCT-001 | Raw schema changed | JSON-path/type fingerprint of raw responses differs from baseline | structure | minor |
| ORDER-001 | Order changed | recipe asserts an order and collection order differs | structure | minor |
| XPORT-001 | Degraded transport | 429/5xx/timeouts during collection | (telemetry) | marks run INCONCLUSIVE if any completeness finding coincides |

## Verdict
- **FAIL**: any `completeness` or `meaning` finding of severity ≥ major not covered by the known-limitations registry.
- **INCONCLUSIVE**: FAIL conditions only coincide with XPORT-001 or with items still inside the settle window.
- **WARN**: only `structure`/`identity` findings, minor completeness/meaning findings, or `cosmetic` findings of severity ≥ minor (e.g. precision loss).
- **PASS**: otherwise.

## Drift (across runs)
A *finding signature* = `(rule ID, fixture set, item key or field path)`.
- New signature vs previous run → **suspected drift**.
- Same signature in `confirmations` consecutive runs (default 2) or on an immediate confirmation
  re-collection → **confirmed drift** (alerts fire).
- Signature that disappears → **resolved**.
- Signature that flips ≥3 times in 10 runs → **flaky** (tracked separately; never silently dropped).
