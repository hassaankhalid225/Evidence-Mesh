# Fixture Definition Language (FDL) — v1 specification

_Status: draft v1 · 2026-12-15 · Owner: engine_

A **fixture set** is a declarative, versioned description of synthetic evidence that EvidenceMesh
creates in an isolated test tenant. After seeding it becomes **ground truth**: the exact, signed
statement of what *should* come back from a correct collection.

Design goals:
1. **Deterministic** — expanding the same fixture set always yields byte-identical expectations
   (no wall-clock, no unseeded randomness).
2. **Meaning-aware** — fixtures express lifecycle (edit, delete, restore, react, move, version), not
   just final state, so the engine can detect when a collection flattens history.
3. **Explicit about what cannot be known in advance** — server-assigned IDs and timestamps are
   declared as such and *captured at seed time*, instead of being guessed (prevents false alarms).
4. **Edge cases are first-class** — pagination boundaries, Unicode, DST, large items are generated,
   not hand-typed.
5. **Provider-neutral core, provider-specific kinds** — the reconciliation engine never needs to know
   the provider; providers map their data onto the canonical model.

## 1. File format

YAML (a JSON-compatible subset; anchors, aliases, custom tags and multiple documents are
rejected). Validation is strict and done in code (`internal/fixture`: unknown keys are errors, and
every problem is reported at once). `emctl fixtures validate PATH` runs it. A JSON Schema
for editor support is planned.

```yaml
apiVersion: evidencemesh.io/v1
kind: FixtureSet
metadata:
  name: sim-mail-core          # [a-z0-9-]+, unique
  version: 1.0.0               # SemVer; any change to items = new version
  provider: sim                # sim | m365 | google | slack
  evidenceType: mail           # provider-specific evidence type
  description: Core mailbox behaviours
spec:
  seed: 7                      # deterministic generator seed
  containers:
    - key: inbox
      kind: mail.folder
      name: Inbox
  items:
    - key: msg-plain
      kind: mail.message
      container: inbox
      fields:
        subject: "Quarterly figures"
        body: "Please find the figures attached."
        from: alice@example.test
        to: [bob@example.test]
        sentAt: 2026-03-29T00:59:59Z       # DST edge (EU switch day)
      attachments:
        - key: att-1
          name: figures.csv
          contentType: text/csv
          content: "q,rev\n1,100\n"
      lifecycle:
        - op: edit                          # only where the provider supports edits
          fields: { body: "Figures attached (corrected)." }
  generators:
    - key: page-edge
      kind: mail.message
      container: inbox
      pageEdges: { pageSize: 10, offsets: [-1, 0, 1] }   # creates 9, 10, 11-item containers
    - key: bulk
      kind: mail.message
      container: inbox
      count: 120
      template:
        subject: "Bulk {{index}} — {{word}}"
        body: "{{sentence}}"
```

## 2. Core concepts

| Concept | Meaning |
|---|---|
| **key** | Stable logical identifier chosen by us. Unique within the set. Never sent to the provider as an ID. |
| **marker** | `EM1-<set-hash-8>-<key>` embedded in a provider-visible field (subject, filename, text). Lets the collector match items even if provider IDs change. |
| **kind** | `<domain>.<type>` e.g. `mail.message`, `chat.message`, `file.document`. Each provider declares which kinds it supports. |
| **container** | Mailbox folder, channel, drive folder… items live in exactly one container at the end of their lifecycle. |
| **fields** | Canonical field values. Types: string, integer, boolean, RFC 3339 UTC timestamp, list of strings. No floats. |
| **children** | `attachments`, `versions`, `reactions`, `replies` — each with their own keys. |
| **lifecycle** | Ordered operations applied after creation: `edit`, `delete`, `restore`, `move`, `react`, `unreact`, `addVersion`. Replies are ordinary items with a `parent` key. Final expected state = fold(lifecycle). |
| **generators** | Deterministic producers of many items (`count` for bulk, `pageEdges`, the `unicode` corpus and the `dst` time-zone corpus; size classes are planned). |

## 3. Field expectation modes

Every canonical field has an expectation mode (defaults come from the provider's kind catalogue;
a fixture may override per item with `expect:`):

| Mode | Rule applied by reconciliation | Example |
|---|---|---|
| `exact` | Collected value must equal expected value byte for byte. | subject, attachment SHA-256 |
| `normalized` | Equal after the kind's declared normaliser (e.g. CRLF→LF, trim trailing whitespace, HTML→text). Normaliser name is recorded in the manifest. | HTML mail body |
| `captured` | Unknown before seeding; captured by the seeder from the provider's response; must be **stable** in every later collection. | provider ID, server receive time |
| `tolerance` | Timestamp within ±N seconds of expected/captured value and at ≥ declared precision. | sentAt (seconds precision) |
| `presence` | Field must exist and be non-empty; value not compared. | change keys, etags |
| `ignore` | Not compared (documented reason required). | provider-internal counters |

This is the main defence against false alarms (brief §6.3 challenge 2): nothing that legitimately
changes by design is compared exactly, and every relaxation is written down and versioned.

## 4. Expansion and ground truth

`Expand(fixtureSet) → ExpandedSet` is a pure function:
1. Validate schema and referential integrity (containers, keys, lifecycle ops allowed for kind).
2. Run generators with a PRNG seeded by `SHA-256(name ‖ version ‖ seed ‖ generator.key)`.
3. Fold lifecycles to compute the **expected final state** of every item and child.
4. Assign markers.
5. Sort items by key; canonicalise (RFC 8785); hash → `expectedHash`.

After seeding, the seeder emits the **ground-truth manifest**: `expectedHash`, every item's captured
fields (provider IDs, server times), content hashes, and the seeding log. In evidence packs,
`groundTruthRoot` is the RFC 6962 Merkle root over the items' canonical JSON leaves, and
`groundTruthSha256` is the hash of the whole ground-truth file (`docs/architecture/EVIDENCE_PACK_SPEC.md`). Re-expanding the same set version must reproduce
`expectedHash` exactly (CI test).

## 5. Pagination edge generators

`pageEdges: { pageSize: P, offsets: [-1, 0, 1] }` creates one container per offset holding
`P+offset` items, plus optional `manyPages: N` (N×P + 1 items). Collectors must request page size P
(recorded in the recipe), so boundary loss shows up as missing items at positions `k·P`.

## 6. Built-in corpora

| Generator | Purpose |
|---|---|
| `unicode` | NFC vs NFD forms, RTL text, emoji ZWJ sequences, combining marks, CJK, null-like chars |
| `dst` | Timestamps on EU/US DST transitions, leap day, year boundary, ±14h offsets |
| `count` | Many items from a template, for throttling and paging behaviour |
| `sizes` _(planned)_ | Bodies/attachments at size thresholds declared per provider kind (e.g. inline vs upload-session limits) |

## 7. Versioning rules
- Any change to items, generators or expectations → bump `metadata.version`.
- Fixture sets are immutable once used in a signed run; the set's canonical hash is in every manifest.
