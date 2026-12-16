# Change Events

_Format `change-event/v1`. PRD F-DRF-07, FR-DRF-08, UJ-2 steps 6–7. Command: `emctl changeevent`._

A Change Event is one drift issue written out as a file. You can attach it to your own change
impact assessment. It records:

- what EvidenceMesh tests found;
- when it was first seen;
- what has happened to it since.

It comes in two formats from the same data:

- `change-event-<id>.json`, which follows the JSON Schema
  [`change-event-v1.schema.json`](../../internal/changeevent/change-event-v1.schema.json);
- `change-event-<id>.html`, a page for reading and printing, in the style of the run report.

A Change Event is a record of test results. It does not state that any method is valid or fit
for purpose. It does not assess the change for you. Every field that needs a decision is left
empty for the forensic unit to fill in.

## What is in it

| JSON field | What it holds | Where it comes from |
|---|---|---|
| `schema`, `id`, `notice` | The format URI. The issue ID: `ce_` and the first 16 bytes, in hex, of SHA-256 of the stream and the signature. A fixed notice saying what the document is and is not. | Fixed / computed |
| `source` | Ledger entry count, head hash, SHA-256 of the ledger file, drift policy, ledger time, how it was verified. Whether the run packs were verified. The rule set. | Verified drift ledger |
| `whatChanged` | The drift signature. The rule's ID, name and "fires when" text. | Ledger, rule catalogue |
| `affected` | The stream and its parts: provider, evidence type, fixture, recipe. The assertions, which are the signature split into rule, container, item key, child key and field. | Ledger |
| `classification` | Severity, class and error category of the rule. | Rule catalogue |
| `status` | The current state and what it means under the drift policy. The first-seen, last-seen and confirmed-in runs. Open since, resolved at, and age. | Ledger |
| `history` | Every state change of the issue: the ledger entry number, the time, from and to, the run ID, the manifest SHA-256, and our own configuration changes recorded with it. | Ledger |
| `configuration` | Did our own collection configuration change between the last passing run before the issue and the run that first saw it? `yes`, `no` or `not-compared`, with both fingerprints. | Verified run packs |
| `runs` | Each run that recorded a state change: run ID, ledger entry, verdict, manifest time and SHA-256, fingerprint SHA-256, trust warnings from the verifier. | Verified run packs |
| `providerChanges` | Provider change entries linked to the issue. For each link: who linked it and why, **verbatim**, and the change entry itself. `state` is `verified` or `not-supplied`. | Change watcher's verified change and link logs |
| `recommendedAction` | One sentence for the rule, and a note saying it is a suggestion. | Fixed table in code |
| `customerDecisions` | Eight empty fields for the customer. | Never filled in |

**Age** is measured against the ledger's own time, not the clock of the machine that writes the
file. The ledger time is the latest observation time in the ledger. For a resolved issue, age runs
from "open since" to "resolved at" (`ageTo` is `resolved-at`). Otherwise it runs to the ledger
time (`ageTo` is `ledger-time`). "Open since" is the time of the last change from `none` or
`resolved` to an open state. An issue that came back after it was resolved shows its latest
opening.

**Provider changes:** `not-supplied` means no change watcher directory was given. It does not mean
that no provider change exists. The linker and the rationale are what a person or the watcher
wrote. They are shown in quotation marks in the HTML and are not EvidenceMesh's own wording.

### Recommended action

Each rule ID has exactly one sentence. Each sentence:

- starts with "Consider";
- names something to look at in your own collections;
- is the same for every customer.

It never says that a method is invalid, unfit or must stop being used. The full table is
`RecommendedActions` in [`internal/changeevent/actions.go`](../../internal/changeevent/actions.go).
A rule ID that this build's catalogue does not hold gets a general sentence pointing to the rule
catalogue.

### Customer decisions

These fields are always `null`, with `"suppliedBy": "customer"`:

| Field | Label | Reference |
|---|---|---|
| `potentialToInfluenceResults` | Potential to influence the results obtained? | FSR Code of Practice v2, 24.9.19 |
| `impactDecision` | Impact decision, with reasons | FSR Code of Practice v2, 24.9.18 |
| `riskAssessment` | Risk assessment of the change | FSR Code of Practice v2, 24.9.18 |
| `verificationAgainstOriginalValidation` | Verification against the original validation | FSR Code of Practice v2, 24.9.18 |
| `revalidationOrReverification` | Revalidation or re-verification: needed or not, scope, by when | FSR Code of Practice v2, 24.9.19 |
| `actions` | Actions, owners and due dates | — |
| `assessedBy` | Assessed by: name, role and date | — |
| `authorisedBy` | Authorised by: name, role and date | — |

The HTML page shows them as empty rows. For a fuller form, use the change impact assessment
template ([TEMPLATES.md](TEMPLATES.md)). It takes the same facts from the same verified input.

## Get a Change Event

### Command line

```
emctl changeevent (--store DIR | --ledger FILE) --stream S --signature SIG
                  [--watch-dir DIR] [--out DIR]
                  [--key PUB.pem] [--tsa-root ROOT.pem] [--key-history FILE]
```

- `--store DIR` uses the store's `ledger.jsonl` and run packs. Each run that recorded a state
  change of the issue must have a pack that matches the ledger and passes the offline verifier
  checks. Give `--key`, `--tsa-root` and `--key-history` to verify against keys and roots you
  obtained independently. Without them, the verifier's trust warnings are copied into `runs`.
- `--ledger FILE` uses a ledger file alone. Run packs are not checked, `configuration` is
  `not-compared`, and `source.runPacks` says so.
- `--watch-dir DIR` adds the linked provider change entries. The directory must exist, and its
  change log and link log must verify.
- `--out DIR` (default `.`) writes `change-event-<id>.json` and `change-event-<id>.html`. Both are
  produced and checked before either is written. Files that already exist are replaced.

The stream and signature are those shown on the Drift issue page and in
`GET /api/v1/drift/issues`.

### API

```
GET /api/v1/drift/issues/change-event?stream=S&signature=SIG&format=json|html
```

- `format` defaults to `json`.
- The response is a download (`Content-Disposition: attachment`) with an `ETag`. An `If-None-Match`
  that matches returns `304`.
- The server verifies the same input as `emctl changeevent --store` with the server's own trust
  options, so both give the same bytes.
- Errors:
  - `400`: a bad query;
  - `404`: an unknown stream or issue;
  - `409 pack-not-verified`: a run pack that does not verify;
  - `503`: the ledger, the store's trust files or the change watcher logs cannot be used
    (`ledger-unverified`, `trust-unavailable`, `watch-log-unverified`).

The permission is `read` (ADR-0013 §7a). See [API.md](../architecture/API.md#change-event-export).

### Web app

The Drift issue page has an **Export Change Event** section with **JSON** and **HTML** download
links. When a run pack of the issue or the change watcher's link log does not verify, the page
shows why and offers no download.

## Verified input only

A Change Event is built only from input that verifies:

- the drift ledger (hash chain, sequence numbers, policy and replay);
- with `--store` (and in the API), the run pack of every run that recorded a state change of the
  issue, matched to the ledger by manifest SHA-256;
- with `--watch-dir`, the change watcher's change log and link log.

If any of these fails, nothing is written and the command or the API says what failed. A ledger
with one changed byte is refused. The demo checks this (`scripts/demo.sh`, step 9b).

## Same input, same bytes

The output has no clock time, no random values and no machine-specific paths. JSON keys and lists
are in a fixed order. Writing the same issue twice from the same input gives identical files. The
demo checks this too.

The Change Event is **not signed**. To check one, produce it again from the same verified ledger,
run packs and change watcher logs, and compare the bytes. The ledger's SHA-256 and head hash in
`source` say which ledger was used.

## Wording checks

Before anything is written or served:

- the structural check refuses an event whose schema or notice differs, or in which any customer
  field has a value;
- the forbidden-terms lint and the validity-wording lint check every string EvidenceMesh wrote;
- the HTML page is also linted, on a copy where third-party text (rationales, change titles,
  identifiers) is replaced. Text quoted from others is reproduced as written, and the lint checks
  only EvidenceMesh's own wording.
