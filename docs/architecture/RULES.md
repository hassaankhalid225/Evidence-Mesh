# Reconciliation & drift rule catalogue — rule set `rs-1.6.0`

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
annotation citing the provider documentation; limitations never remove findings. From rule set
`rs-1.4.0`, a limitation with `beyondListingPosition` N is a documented **listing cap**
(generated from a registry cap, `docs/methodology/LIMITATIONS.md`): it matches a COMP-001
finding only for an item the cap documents as not returned, that is at 0-based position N or
later of the kind's declared listing order among the container's items expected present, or,
for an `unspecified` order, any item not returned when exactly N of the container's n > N items
were returned. It adds the annotation `listing-cap: …`, and COMP-005 page-boundary analysis
leaves the items it covers out. Under earlier rule sets it matches nothing.

**Evidence links** (since `rs-1.3.0`, PRD FR-ENG-06, NFR-AUD-01). Every finding carries its rule ID, its rule's
error-taxonomy `category`, the fixture key of its subject, and links to the evidence: `rawRef`
(the raw capture of the collected item) and `requests` (the sequence numbers of the request rows in
`collection.json`). The rows are chosen by a fixed rule, never by judgement: a throttled or
server-error row for XPORT-001; every row that returned `rawRef` for a finding about a collected
item; every row made for the container for a finding about something absent (COMP-001, COMP-005,
COMP-006); the first row whose response shows a new path for STRUCT-001. Links change no verdict.
Field definitions: `EVIDENCE_PACK_SPEC.md` §6.1; the verifier checks them (V18).

## Rules

<!-- BEGIN GENERATED RULE TABLE (emctl rules) -->
Rule set **`rs-1.6.0`**.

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
| XPATH-001 | Paths disagree on presence | An item or child object in scope is returned by one pre-registered official path and not by the other, and the miss is not covered by a documented known limitation. | completeness | major | incompleteness |
| XPATH-002 | Paths disagree on a value | An item or child object returned by both official paths has different canonical values for a compared field. | meaning | minor | inaccuracy:alteration |
<!-- END GENERATED RULE TABLE -->

## Verdict
Evaluated in this order; the first that applies is the verdict.
- **SEED_INCOMPLETE** (since `rs-1.1.0`, PRD FR-SEED-02; extended in `rs-1.2.0`, FR-SEED-02 settle
  window and FR-SEED-05): seed verification was performed and at least one seeded item was not
  proven present as planted (`results.seedCheck.missing` or `.mismatched` is not empty), **or** the
  stability re-read was performed and at least one item the collection missed was not proven
  present after collection (`results.stabilityCheck`, label `tenant-instability-suspected`). Seed
  verification runs when the plan pre-registers it (`plan.seedVerification`) or a read-back is
  recorded; a pre-registered check with no read-back leaves every item unproven. The stability
  re-read runs when the plan pre-registers it (`plan.stabilityReRead`) and there is at least one
  COMP-001 finding, or when a re-read is recorded. Findings are still computed and kept. See
  "Seed verification" and "Stability re-read" below.
- **FAIL**: any `completeness` or `meaning` finding of severity ≥ major not covered by the known-limitations registry.
- **INCONCLUSIVE**: FAIL conditions coincide with degraded transport (XPORT-001: throttling or
  server errors during collection). _(Planned: also when missing items are still inside a
  provider's documented settle window.)_
- **WARN**: only `structure`/`identity` findings, minor completeness/meaning findings, or `cosmetic` findings of severity ≥ minor (e.g. precision loss).
- **PASS**: otherwise.

## Dual official-path runs (since `rs-1.5.0`, PRD F-REC-04, FR-REC-05, ADR-0017)
A plan may pre-register a second official path (`plan.pathB`) next to its recipe (path A). Both
paths collect the same containers; each is reconciled against the same ground truth by every rule
above, and each finding carries its path (`path`: `A` or `B`; the drift signature ends in `|A` or
`|B`). The two paths are then compared with each other, item by item in ground-truth order:

- **XPATH-001** fires once per item (or child object of an item returned by both) in scope that
  one path returned and the other did not, unless the miss on that path is a COMP-001 (COMP-004)
  finding classed `expected` by a documented known limitation. `expected` / `observed` say
  `returned` or `not returned` for path A / path B; `rawRef` is the capture of the item returned.
- **XPATH-002** fires once per field (mode not `ignore`) of an item or child returned by both paths
  whose canonical value differs between them or is set on one path only, whether or not the
  fixture sets the field. `expected` is path A's value, `observed` path B's (`(absent)` when
  unset); `rawRef` is path B's item.

Cross-path findings carry no `path` and no request rows. Verdicts: each path's verdict is the
policy above over its own findings; the cross-path verdict is the policy over the XPATH findings,
with degraded transport on either path counting as degraded; the run's verdict is the worst of the
three in the order **FAIL, INCONCLUSIVE, WARN, PASS** (a conclusive FAIL on one path is not hidden
by degraded transport on the other). SEED_INCOMPLETE (one seed check and one stability re-read
serve both paths; the re-read covers the COMP-001 items of either path) still comes first, for the
run and for each path. XPATH-001 never changes the verdict on its own (the path that misses an
item has a ground-truth finding); XPATH-002 alone gives WARN. Results: `results.paths` (per path:
recipe, method, verdict, stats) and `results.crossPath` (counts and the cross-path verdict).

## Seed verification (`reconcile.CheckSeed`)
A pure function of the ground truth and the provider's read-back (`collection.json` →
`seedReadBack`). For each ground-truth item, in key order:

| Outcome | When | Recorded in |
|---|---|---|
| not observable (since `rs-1.6.0`) | the item is deleted and its kind's catalogue entry declares deleted items not visible (`observability.deletedVisible: false`, `reconcile.DeletedNotObservable`): no read can prove it, so it is not required | `seedCheck.notObservable` (not counted in `items`) |
| missing | no provider ID recorded at seed time; no read recorded for the key (or for another provider ID); the read did not find the item (404, 5xx after retries, malformed response) | `seedCheck.missing` (with HTTP status and raw capture digest) |
| mismatched | the item was read back but an identity field the read path declares (`compared`: `container`, `deleted`, `kind`, `parent`) differs from ground truth | `seedCheck.mismatched` (one entry per field, with expected and observed values) |
| verified | otherwise | counted in `seedCheck.verified` |

**Settle window** (since `rs-1.2.0`). When the plan pre-registers one (`plan.seedSettle`), these
outcomes come first, in this order:

| Outcome | When | Explanation |
|---|---|---|
| missing (every item) | the read-back's `settle` record is absent, records another window, has `rounds` < 1, an unparseable time, or a `deadline` other than `startedAt` + window; or the plan pre-registers no window but the read-back records one | "does not record following the settle window pre-registered in the plan" |
| missing | the item's read has `round` > 1 and its `readAt` is after the deadline (or unparseable, or no window is pre-registered) | "read back only in a re-read round that the pre-registered settle window does not cover" |
| missing | not found after the last round | "could not be read back … within the pre-registered settle window (HTTP n)" |

The engine (`campaign.verifySeedSettled`) re-reads the items not yet proven (missing or mismatched,
with a provider ID) after waiting `firstBackoffMillis`, doubling up to `maxBackoffMillis`, each
wait capped at the time left; no round starts after the deadline. These waits decide nothing;
only the rules above do. Examples and tests: `internal/reconcile/stability_test.go`
(`TestCheckSeedSettle*`), `internal/campaign/settle_test.go` (fake clock, boundary).

## Stability re-read (`reconcile.CheckStability`, since `rs-1.2.0`)
PRD FR-SEED-05. The items to re-read are the item keys of the COMP-001 findings not reclassified
as `expected` (`reconcile.StabilityKeys`, sorted, unique). The check is the seed check above,
restricted to those items (parents are still resolved through the whole ground truth), on the
re-read recorded in `collection.json` → `stabilityReadBack`, with no settle window. A missing or
mismatched item is labelled `tenant-instability-suspected` (`stabilityCheck.label`) and makes the
verdict SEED_INCOMPLETE; with the plan's `stabilityReRead` set and no re-read recorded, every
item to re-read is missing. `stabilityCheck.keys` lists the items to re-read. Tests:
`internal/reconcile/stability_test.go` (present keeps FAIL; absent, deleted since, not covered,
not recorded; limitation-covered keys; order independence).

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
- Stability re-read (FR-SEED-05): a COMP-001 signature only counts in a run whose stability
  re-read found the item present; otherwise that run is SEED_INCOMPLETE (above) and counts for
  nothing. Each run's ledger entry records `stabilityVerified` (missed items found present) and
  `tenantInstability` (missed items not found); a COMP-001 event carries `stabilityVerified: true`
  when its run's re-read found the item. Runs of providers without seed verification record
  neither, and their COMP-001 events carry no flag.
