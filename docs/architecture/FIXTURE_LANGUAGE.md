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

YAML (a JSON-compatible subset; anchors, aliases, custom tags, floats, duplicate keys and
multiple documents are rejected). Validation is strict and done in code (`internal/fixture`:
unknown keys are errors, and every expansion problem is reported at once). `emctl fixtures
validate PATH` runs it, including the synthetic-content check (§1.2). A JSON Schema for editors
and other tools describes the same structure (§1.3).

### 1.1 Loader error codes (PRD FR-FIX-02)

The loader runs before expansion. A file it refuses yields no fixture set, so nothing in it
reaches expansion, and the error starts with a stable code (tools match on the code, never on the
message), e.g. `FDL-FLOAT: yaml line 18: float "1.50" not allowed`:

| Code | Refused | Why |
|---|---|---|
| `FDL-ANCHOR` | an anchor (`&name`) on any node | one value reused elsewhere is invisible to a reader of that place |
| `FDL-ALIAS` | an alias (`*name`) to no anchor (an alias to an anchor is refused at the anchor) | as above |
| `FDL-CUSTOM-TAG` | any tag other than the YAML core `!!` tags (`!secret`, `!<tag:…>`) | the meaning of a value would depend on an undeclared interpretation |
| `FDL-FLOAT` | a float scalar: `1.5`, `1e3`, `.inf`, `.nan`, or a `!!float` tag | FDL has no float type (§2); `1.50` and `1.5` are one float, so text written unquoted could change. Quote it (`"1.50"`) if it is text |
| `FDL-UNKNOWN-FIELD` | a key the FDL v1 schema does not define | a misspelt key (`lifecyle:`) would otherwise be ignored silently |
| `FDL-DUPLICATE-KEY` | the same key twice in one mapping | which value wins would be invisible |
| `FDL-MULTIPLE-DOCS` | a second YAML document (`---`) | a reader stopping at the first would see a different set |
| `FDL-TYPE` | a value of the wrong YAML type for its key (`seed: forty-two`); an integer or boolean where a string is expected (`name: 123`, `template: {text: 5}`: no conversion to its text); an empty value (`description:`, `seed: ~`) | the value would mean something other than its YAML type says; leave an optional key out instead of leaving it empty. Values inside `fields` are typed by the provider catalogue and checked at expansion |
| `FDL-SYNTAX` | YAML that is not well formed | |

Negative fixtures for every code are in `internal/fixture/testdata/invalid/` (file name
`<code>.<case>.yaml`); `TestNegativeFixtureFiles` loads each and requires its code. Problems
found later, during expansion (unknown kinds, wrong field types, bad references), are listed
together in one `fixture invalid` error without codes.

### 1.2 Synthetic content (PRD FR-FIX-06, NFR-PRIV-01)

Fixture content must be provably synthetic, so that no real address, name, phone number or network
identifier is seeded into a test tenant or written into a pack. After the structural checks of
§1.1 pass, the loader checks every string value in the file (item fields, lifecycle fields, child
fields, generator templates, container names, descriptions; not keys, integers, booleans or
comments) with fixed rules (`internal/fixture/synthetic.go`). The first problem refuses the file
with one of these codes; the message names the line and at most a domain, never the address,
number or name itself:

| Code | Refused | Accepted |
|---|---|---|
| `FDL-EMAIL-DOMAIN` | an e-mail address (`local@domain`) on any other domain, including look-alikes such as `example.com.zz` or a single-label domain | domains under the RFC 2606 §2 / RFC 6761 §6.2–6.4 TLDs `.test`, `.example`, `.invalid`, `.localhost`, or equal to or under `example.com`, `example.net`, `example.org` (RFC 2606 §3, RFC 6761 §6.5); and the configured tenant domains (exact match) |
| `FDL-URL-DOMAIN` | a URL host (`scheme://host`, user and port ignored) or a `www.` host on any other domain | the same reserved domains; the configured tenant domains and names under them |
| `FDL-IP-ADDRESS` | an IPv4 or IPv6 address (also as a URL host) outside the documentation ranges | `192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24` (RFC 5737 §3) and `2001:db8::/32` (RFC 3849); the IPv6 unspecified and loopback addresses (`::`, `::1`) identify nothing and are ignored |
| `FDL-PHONE-NUMBER` | a run of 7 or more digits joined only by spaces, `-`, `.`, `(`, `)` and an optional leading `+` (phone numbers, and longer identifiers such as account or card numbers) | runs of up to 6 digits; dates and RFC 3339 timestamps (`2026-03-29`, `2026-03-29T00:59:59Z`, `2026-03-29 10:00`); digit runs allow-listed explicitly (compared on their digits only) |
| `FDL-PERSONA` | a person field (`author`, `user`) that does not name a fabricated persona; an address on a tenant domain whose local part is not one | a name from the fabricated-persona list below; a value made only of template placeholders (`"{{word}}"`, generated from the built-in vocabulary); an empty value |

**Fabricated-persona list** (`fixture.Personas()`): single lower-case first names from the
cryptography placeholder cast and role words, none of them a full name: `alice`, `bob`, `bulk`,
`carol`, `clock`, `dave`, `erin`, `eve`, `frank`, `grace`, `heidi`, `intl`, `ivan`, `judy`,
`mallory`, `niaj`, `olivia`, `oncall`, `oscar`, `pager`, `peggy`, `rupert`, `sre`, `sybil`,
`trent`, `trudy`, `victor`, `walter`, `wendy`. Adding one is a code change, reviewed like any other.

**Configuration (no real values committed).** The zero policy (`fixture.Parse`, `LoadFile`,
`LoadDir`) accepts reserved names only; every fixture shipped in `fixtures/` passes it
(`TestShippedFixturesAreSynthetic`). The founder's own test tenant domains and any deliberately
synthetic number are passed in explicitly, never stored in the repository:

```
emctl fixtures validate --tenant-domain <your-test-tenant-domain> [--allow-number <digits>] fixtures/m365
```

(`fixture.Policy{TenantDomains, AllowedNumbers}` with `ParseWithPolicy`, `LoadFileWithPolicy`,
`LoadDirWithPolicy`.) A tenant domain must be a lower-case DNS name with at least two labels. An
address on it is a real mailbox in a real tenant, so its local part must be a fabricated persona;
the persona accounts are created there for testing.

**Fictional phone ranges are not accepted by default.** The ranges usually cited for fiction
(North American `555-0100` to `555-0199`; Ofcom's numbers for drama) are **UNVERIFIED**: their
primary sources (nationalnanpa.com, ofcom.org.uk) could not be fetched on 2026-12-16. Until they
are verified and cited, a fixture that needs a phone-number-like value allow-lists it explicitly.

**Generated content.** Generator output is template text (checked as written, placeholders treated
as separators) combined with the built-in vocabulary and corpora (§6), which
`TestBuiltInVocabularyIsSynthetic` checks with the same rules. Limitations, by design of a
deterministic text check: a host name written without a scheme and without `www.`
(`intranet.zz`) is indistinguishable from a file name (`figures.csv`) and is not detected; a
template that writes digits next to a numeric placeholder (`555-01{{index}}`) is checked without
the placeholder's digits; names in free text (`text: Meeting with …`) are not recognised as names.
Review covers what the rules cannot.

Sources (accessed 2026-12-16): RFC 2606 <https://www.rfc-editor.org/rfc/rfc2606.html>;
RFC 6761 <https://www.rfc-editor.org/rfc/rfc6761.html>; RFC 5737
<https://www.rfc-editor.org/rfc/rfc5737.html>; RFC 3849 <https://www.rfc-editor.org/rfc/rfc3849.html>.
Negative fixtures for each code are in `internal/fixture/testdata/invalid/`.

### 1.3 JSON Schema (PRD F-FIX-01)

`internal/fixture/fdl-v1.schema.json` is a JSON Schema (draft 2020-12, `$id`
`https://evidencemesh.io/schemas/fdl/v1`) of a fixture set. `emctl fixtures schema` prints it. An
editor with a YAML language server can use it, e.g. with a first line
`# yaml-language-server: $schema=<path to fdl-v1.schema.json>`.

It describes the structure: every key and its type, closed objects (unknown keys refused), key,
kind, version, name and cap-ID patterns, the expectation modes and lifecycle operations, what each
operation needs (`move` a `to`, `edit` at least one field, `react` and `addVersion` a `child`,
`unreact` a `childKey`), exactly one generator mode, `containerKind` for `pageEdges` and `caps`,
no `container` with `caps`, no `content` in a `sizes` template, and the numeric bounds that do not
depend on the catalogue (`count` ≤ 5,000, `caps.items` 1–10,000, the seed within ±(2^53−1)).

**The loader is the authority; the schema is never stricter.** A file the schema refuses is also
refused by `emctl fixtures validate`. The loader checks more than a schema can:
- YAML presentation, invisible in JSON: anchors, aliases, custom tags, duplicate keys, several
  documents (§1.1);
- a float with no fraction (`1e3`, `42.0`, `!!float 3`): JSON has one number type and JSON Schema
  counts these as integers, so only the loader's `FDL-FLOAT` refuses them;
- synthetic content (§1.2);
- references (containers, parents, children, `move` targets), unique keys, and the provider's kind
  catalogue: which kinds exist, their field names and types, which lifecycle operations they
  allow, declared size thresholds and registered caps;
- bounds that are sums (`pageSize + offset`, all `sizes` content together).

**Kept in step by tests** (`internal/fixture/schema_test.go`, no JSON Schema library: the module
has none and adds none; the test's validator implements the keywords the schema uses and fails on
any other, like the API contract test):
- every shipped fixture set, probes included, and two "kitchen sink" sets that use every construct
  validate against the schema;
- mutation test: thousands of changes to valid sets (each key removed, an unknown key added, each
  value replaced by an integer, boolean, float, null, string, mapping or list, lists emptied or
  repeated): whatever the schema refuses, the loader refuses; whatever the loader refuses with
  `FDL-UNKNOWN-FIELD`, `FDL-TYPE` or `FDL-FLOAT`, the schema refuses. Under `-race` only the kitchen
  sinks are mutated; CI job `fixture-golden` runs the full set on four platforms;
- the negative files of `testdata/invalid` with those codes are refused by the schema (the two
  integral floats excepted, as above);
- the schema's properties are exactly the YAML keys of the Go types, every object is closed, and
  its kind pattern and provider list match the provider catalogues.

### 1.4 Example

```yaml
apiVersion: evidencemesh.io/v1
kind: FixtureSet
metadata:
  name: sim-mail-core          # [a-z0-9-]+, unique
  version: 1.0.0               # SemVer; any change to items = new version
  provider: sim                # sim | m365 | slack | gmail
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
| **generators** | Deterministic producers of many items (`count` for bulk, `pageEdges`, the `unicode` corpus, the `dst` time-zone corpus, and `sizes` around documented size thresholds). |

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
`expectedHash` exactly (CI test). `emctl fixtures expand FILE` prints the expansion as canonical
JSON (items with markers, seeding steps, both hashes) without seeding anything.

## 5. Pagination edge generators

`pageEdges: { pageSize: P, offsets: [-1, 0, 1] }` creates one container per offset holding
`P+offset` items, plus optional `manyPages: N` (N×P + 1 items). Collectors must request page size P
(recorded in the recipe), so boundary loss shows up as missing items at positions `k·P`.

### 5.1 `caps`: silent-cap probes (PRD F-FIX-04, FR-FIX-05)

A provider may document a **count cap**: at most N items per page (`page`: the rest follows
behind a next link, page token or cursor) or per listing (`listing`: the rest is not returned).
A cap that cuts a listing short without signalling it is a **silent cap**; only a count against
ground truth shows it. Each documented cap is a registry entry of type `cap`
(`docs/methodology/LIMITATIONS.md`), and each has a probe fixture under
`fixtures/probes/<provider>/` built with the `caps` generator:

```yaml
generators:
  - key: cap
    kind: chat.message
    containerKind: chat.channel
    caps: { cap: sim-chat-listing-cap, items: 25, offsets: [-1, 0, 1] }   # channels of 24, 25, 26
    template: { text: "Cap probe {{index}}: {{sentence}}", author: bulk }
```

- One container per offset, keyed and named `<generator key>-n<count>` (a name every provider
  accepts for a folder, label or channel), holding `items + offset` items keyed
  `<container>-<nnnn>`. `containerKind` is required and `container` is not allowed.
- `cap` is the registry ID and `items` its number. The loader checks the shape (an ID made of
  lower-case words joined by `-`; `items` 1–10,000; distinct offsets; every container 0–10,000
  items, so one past Graph's 5,000-message delta cap is reachable). `emctl fixtures validate`
  also refuses a probe whose cap is unknown, belongs to another provider, or has another kind,
  container kind or number (`limits.CheckProbeSet`), so a probe cannot drift from the cap it
  claims to cross.
- `emctl probe caps --coverage` and a test (so CI) fail unless every registry cap has a probe with
  containers of exactly cap−1, cap and cap+1 items.
- **Page size.** A `page` cap is probed with the recipe page size equal to the cap
  (`model.CountCap.ProbePageSize`), so the cap container fills exactly one page and the cap+1
  item must come from the continuation. A `listing` cap is probed with the recipe's own page size.
- **The check** (`limits.EvaluateProbe`, deterministic): each probe container must return exactly
  `ExpectedCount(seeded)` items — all of them for `page`, `min(seeded, cap)` for `listing` — and
  every item not returned must be a COMP-001 finding, with no other finding about the container
  (under rule set `rs-1.4.0` and later, for a `listing` cap, classed `expected` under the cap:
  `docs/methodology/LIMITATIONS.md`). It changes no finding and no verdict. `emctl probe caps`
  runs the simulator's probes offline, with the cap's own limitation: under the
  `silent-listing-cap` profile, cap−1 and cap return everything and cap+1 returns 25 with one
  COMP-001 classed expected (run verdict PASS); under the baseline the cap+1 container returns 26,
  which the probe reports as a difference from the registry (exit status 1).

Probe fixtures today: `fixtures/probes/sim/sim-chat-listing-cap.yaml` (runs offline);
`fixtures/probes/m365/` (`$top` 1,000, delta `$filter` 5,000, `$search` 1,000);
`fixtures/probes/gmail/` (`maxResults` 500); `fixtures/probes/slack/` (`limit` 999, the 15-object
non-Marketplace page). The provider probes need a live test tenant and are not yet run; the delta
and `$search` probes have no collector yet. Sources and `UNVERIFIED` notes are in the registry.

## 6. Built-in corpora

| Generator | Purpose |
|---|---|
| `unicode` | NFC vs NFD forms, RTL text, emoji ZWJ sequences, combining marks, CJK, null-like chars |
| `dst` | Timestamps on EU/US DST transitions, leap day, year boundary, ±14h offsets |
| `count` | Many items from a template, for throttling and paging behaviour |
| `sizes` | Content (an item's own, or one attachment-like child) at size thresholds declared per provider kind (e.g. single-request vs upload-session limits); §6.1 |
| `caps` | Containers of cap−1, cap and cap+1 items around a registered count cap (silent-cap probes); §5.1 |

### 6.1 `sizes`: content at documented size thresholds (PRD F-FIX-02)

A provider kind with content (a `sha256` field) may declare **size thresholds** in its catalogue
(`model.SizeThreshold`): a name, the first size in bytes on the far side of the boundary, and the
documentation it comes from. The `sizes` generator creates one item per offset whose content is
exactly `threshold + offset` bytes:

```yaml
generators:
  - key: att-limit
    kind: mail.message
    container: inbox
    sizes:
      threshold: single-request-upload   # declared by the sized kind's catalogue entry
      offsets: [-1]                      # bytes relative to the threshold; [-1, 0, 1] crosses it
      child:                             # optional: put the content in one child (key "content")
        kind: mail.attachment
        template: {name: "limit-{{size}}.txt", contentType: text/plain}
    template: {subject: "Attachment of {{size}} bytes", body: "{{sentence}}"}
```

- Without `child`, the generated item's own kind is sized and must have a `sha256` field.
- `{{size}}` is the content size in bytes, in both templates. Neither template may set `content`.
- Content is printable ASCII (the hex of a SHA-256 chain seeded with set name, version, seed and
  item key): deterministic, different for every item, stored unchanged by every provider.
- Item keys are `<generator key>-<nnnn>` in offset order. Offsets must be distinct; one item's
  content is at most 64 MiB and one generator's at most 256 MiB.
- A threshold the kind does not declare is a validation error naming the declared ones, so every
  probed size traces back to a cited document. Thresholds are part of the catalogue in the ground
  truth of every pack.

Declared thresholds today:

| Provider | Kind | Name | Bytes | Source |
|---|---|---|---|---|
| m365 | `mail.attachment` | `single-request-upload` | 3,145,728 | [Add attachment](https://learn.microsoft.com/graph/api/message-post-attachments?view=graph-rest-1.0): "limits the size of the attachment you can add to under 3 MB" (accessed 2026-12-15). MB read as 3 × 1024 × 1024 bytes, as the seeder does: UNVERIFIED, the page does not define MB. The seeder has no upload session, so only offsets below 0 are seedable; larger probes are refused before any request. |

No threshold is declared yet for Gmail, Slack or the simulator: none is both documented for the
kind's content and reachable by the seeder (Gmail's 150 MB insert limit applies to the whole
RFC 5322 message, not to one attachment's content).

## 7. Versioning rules
- Any change to items, generators or expectations → bump `metadata.version` (PRD FR-FIX-03).
- Fixture sets are immutable once used in a signed run (PRD FR-FIX-04); the set's canonical hash
  (`sourceHash`) and the hash of its expanded expected state (`expectedHash`) are in every
  manifest (`fixture` in the plan and the run manifest).

How this is enforced:

1. **Golden pins** (`internal/fixture/golden_test.go`). Every fixture set shipped under
   `fixtures/` (simulator, M365, Slack, Gmail and the probes) is pinned by name to its version,
   `sourceHash`, `expectedHash` and item and step counts. A change to a set that keeps its
   version fails with "needs a new metadata.version"; a new version without a new pin fails too,
   and so does a pin without a file. Comments and formatting do not change `sourceHash` (it is
   the hash of the canonical JSON of the parsed set). A change in a provider catalogue that
   changes what the same content expands to changes `expectedHash`, so it also needs a new
   version.
2. **Different OS and architectures** (PRD FR-FIX-01). The CI job `fixture-golden` runs the
   golden, determinism and schema tests on Linux amd64, Linux 386 (32-bit), macOS and Windows,
   with `core.autocrlf` off so Windows checks out the same bytes.
3. **The fixture registry** (`internal/fixture/registry`). A run store keeps
   `<store>/fixtures.jsonl`: one line per registered set version, `{name, version, provider,
   evidenceType, sourceHash, expectedHash}`. Registering the same name and version with the same
   hashes is a no-op; with different hashes it is refused as **immutable** (the HTTP vocabulary
   of FR-FIX-04 is `409 immutable`), with both hash pairs in the message. `emctl demo --store`
   and `emctl schedule` register every set they use before the first run, so a changed set under
   an old version stops the run before anything is signed. `emctl fixtures register --store
   <dir> <paths>` registers by hand; `emctl fixtures list --store <dir> [--json]` lists, and
   `GET /api/v1/fixtures` serves the same list (read only). The registry file is checked
   strictly on every read (complete lines, known fields, valid hashes, unique name and version);
   a file that fails is refused by every operation, not repaired. Writes take the store's file
   lock (ADR-0014) and replace the file atomically. A PostgreSQL implementation
   (`internal/fixture/registry/pgregistry`, table `fixture_registry` with triggers that refuse
   `UPDATE`, `DELETE` and `TRUNCATE`) passes the same conformance tests and is reachable with
   `emctl fixtures register|list --registry-dsn-env <VAR>`; runs do not use it yet (they use the
   store's file).

The registry guards against reusing a version for other content. It is not evidence: the signed
manifest is, and a verifier checks the hashes there.
