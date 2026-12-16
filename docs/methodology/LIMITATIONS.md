# Known-limitations registry (F-ENG-04)

Some providers document behaviour that makes one of our reconciliation rules fire although
collection is working **as the provider documents it**. Such a finding is not drift. The
known-limitations registry lists these behaviours. A finding that matches an entry (same provider,
rule, kind and, when given, field) is reclassified as `expected` with severity `info`. It is
**never dropped**: it stays in the signed results with the annotation
`known-limitation: <reason> (<source>)` and is listed in the report's limitations section.

## Rules for an entry

An entry is added only for behaviour that is documented by the provider and cannot be avoided by
the collection recipe. Each entry:

- has a stable ID starting with its provider's name;
- names a rule that exists in the current rule set (`docs/architecture/RULES.md`);
- names one **kind** from the provider's kind catalogue (and a declared field, when it is limited to
  one). An entry that applied to every kind could hide real drift, so it is refused;
- gives a plain reason and the provider's **https documentation** as its source.

`emctl limitations` checks every rule above before printing, and the test suite does the same.

Documented caveats that **are not** limitations, because a recipe avoids them or because a
limitation would be too broad, are recorded in each provider's document, together with the reason
(see the last column below). Making them limitations would hide every finding of that rule for
that kind, which is worse than reporting it.

## Entries of type `cap` (silent-cap probes, PRD F-FIX-04, FR-FIX-05)

A **cap** is a documented limit on how many items one page or one listing of a container
returns. A **silent cap** is one that cuts a listing short without signalling it: no next link, no
error, and a total that agrees with what came back. Only a count against ground truth shows it.
Cap entries live next to each provider's catalogue (`Caps()`, type `model.CountCap`) and say:

- the request the cap applies to, the number, and its **behaviour**: `page` (at most N per page,
  the rest follows behind a continuation, so a correct collection returns every item) or
  `listing` (at most N per listing, so a correct collection returns the first N and no more);
- the collector of this build that sends the request (`none` when no collector does yet: the
  probe is defined but cannot run);
- the provider's https documentation with its access date, and what is `UNVERIFIED` about it;
- the **probe fixture** that crosses it. The fixture `caps` generator
  (`docs/architecture/FIXTURE_LANGUAGE.md` §5.1) seeds cap−1, cap and cap+1 items into separate
  containers. `emctl fixtures validate` refuses a probe whose number, kind or provider differs
  from the entry it names, and `emctl probe caps --coverage` (and a test, so CI) fails unless
  every cap has a probe with all three containers.

The check is deterministic (`limits.EvaluateProbe`): for each probe container the collection must
return exactly `ExpectedCount(seeded)` items (all of them for `page`; `min(seeded, N)` for
`listing`), and every item it did not return must be a COMP-001 finding with no other finding
about the container. `emctl probe caps` runs the simulator's probes offline.

**A cap reclassifies no finding.** Crossing a `listing` cap still produces one COMP-001 finding
per item not returned, and the run is still FAIL under rule set `rs-1.3.0`: the cap entry
explains the finding, the probe report says it is the documented behaviour, and a cap that moves
(fewer items returned below it) or disappears (more items returned above it) is reported as a
difference. Reclassifying exactly the items beyond a cap as `expected` (PRD FR-ENG-04) needs a
limitation scoped to a listing position, which the engine does not have; it would change
reconciliation results and is left to a future rule set.

## Versioning

The registry has a version (`lr-…`) and a content hash: the SHA-256 of the RFC 8785 canonical
JSON of the version, the entries and (since `lr-1.1.0`) the cap entries. A test pins the hash to the version, so no entry can change
without the version changing. Every run's signed test plan embeds the full list of limitations
that run applied, so an evidence pack does not depend on this document. To check which registry
state a pack used, compare its plan's list with the output of `emctl limitations --json` for the
version in question.

## Registry

The registry below is generated from the code by
`emctl limitations --write docs/methodology/LIMITATIONS.md`; a test fails if this document differs
from the code. The public limitations page (`emctl public`, ADR-0016) is generated from the same
registry and also shows the date each limitation's source was read.

<!-- BEGIN GENERATED LIMITATIONS REGISTRY (emctl limitations) -->
Registry **`lr-1.1.0`**, content hash `sha256:5970bdfcaba2eeb417785051ab6201a0b2c0e56546178c8dedc56e93a6d67cc6`.

| ID | Provider | Rule | Kind | Field | Reason | Source |
|---|---|---|---|---|---|---|
| `m365-mail-immutable-id-archive` | m365 | ID-001 | `mail.message` | (any) | Immutable message IDs change when the item is moved to an archive mailbox or exported and re-imported; the item is still matched by its marker | <https://learn.microsoft.com/graph/outlook-immutable-id> |

Entries of type `cap` (count caps, PRD FR-FIX-05). A cap reclassifies no finding: it states what a probe collection must return (`page`: every item, later pages behind a continuation; `listing`: the first N items only) and names the probe fixture that seeds cap-1, cap and cap+1 items. Collector `none`: no collector of this build sends the capped request yet, so the probe is defined but cannot run.

| ID | Provider | Kind (container) | Request | Cap | Behaviour | Collector | Probe | Description | Source | UNVERIFIED |
|---|---|---|---|---|---|---|---|---|---|---|
| `gmail-messages-list-max-results` | gmail | `mail.message` (`mail.label`) | `GET /gmail/v1/users/{u}/messages?labelIds={label}&maxResults=500, then pageToken` | 500 | `page` | list | `fixtures/probes/gmail/gmail-messages-cap-list.yaml` | maxResults "defaults to 100. The maximum allowed value for this field is 500."; further messages follow behind nextPageToken. | <https://developers.google.com/workspace/gmail/api/reference/rest/v1/users.messages/list> (accessed 2026-12-15) | - |
| `m365-mail-delta-filter` | m365 | `mail.message` (`mail.folder`) | `GET /users/{u}/mailFolders/{id}/messages/delta?$filter=receivedDateTime ge {t}` | 5000 | `listing` | none | `fixtures/probes/m365/m365-mail-cap-delta-filter.yaml` | Message delta with $filter returns at most 5,000 messages (docs/research/02-provider-apis.md [M3]). | <https://learn.microsoft.com/en-us/graph/delta-query-messages> (accessed 2026-12-15) | That the cap is silent (no error, no signal in the response) is an inference, not a Microsoft statement. No collector uses delta yet, so the probe is defined but cannot run. |
| `m365-mail-list-top` | m365 | `mail.message` (`mail.folder`) | `GET /users/{u}/mailFolders/{id}/messages?$top=1000, then @odata.nextLink` | 1000 | `page` | list | `fixtures/probes/m365/m365-mail-cap-list-top.yaml` | "Use $top to customize the page size, within the range of 1 and 1000"; further messages follow behind @odata.nextLink (paging). | <https://learn.microsoft.com/graph/api/user-list-messages?view=graph-rest-1.0> (accessed 2026-12-15) | What the service does with a $top above 1000 (error, cap or ignore) is not documented; the collector never sends one. |
| `m365-mail-search` | m365 | `mail.message` (`mail.folder`) | `GET /users/{u}/mailFolders/{id}/messages?$search="{term}"` | 1000 | `listing` | none | `fixtures/probes/m365/m365-mail-cap-search.yaml` | A message $search "returns up to 1,000 results" (docs/research/02-provider-apis.md [M10]). | <https://learn.microsoft.com/en-us/graph/search-query-parameter> (accessed 2026-12-15) | A third-party vendor states 275 items per subfolder for Graph $search (research [V1]); the two numbers conflict and only a live probe can settle it. Silence is not documented. No collector uses $search yet, so the probe is defined but cannot run. |
| `sim-chat-listing-cap` | sim | `chat.message` (`chat.channel`) | `GET /api/containers/{id}/items?limit=P[&cursor=…]` | 25 | `listing` | list | `fixtures/probes/sim/sim-chat-listing-cap.yaml` | Under the simulated behaviour profile silent-listing-cap, one listing of a container returns at most 25 items across all its pages, with no next cursor and a total that agrees; the rest is not returned and nothing signals it. Each item not returned is a COMP-001 finding. | `internal/provider/sim/server.go` | - |
| `slack-history-limit` | slack | `chat.message` (`chat.channel`) | `GET conversations.history?channel={c}&limit=999, then cursor` | 999 | `page` | history | `fixtures/probes/slack/slack-messages-cap-history-limit.yaml` | limit: "Maximum of 999"; further messages follow behind response_metadata.next_cursor. "Fewer than the requested number of items may be returned", so pages may be smaller; the listing must still return every message. | <https://docs.slack.dev/reference/methods/conversations.history> (accessed 2026-12-15) | - |
| `slack-history-non-marketplace` | slack | `chat.message` (`chat.channel`) | `GET conversations.history?channel={c}&limit=15, then cursor` | 15 | `page` | history | `fixtures/probes/slack/slack-messages-cap-non-marketplace.yaml` | Commercially distributed non-Marketplace apps created or newly installed from 2025-05-29: at most 15 objects per conversations.history / conversations.replies request (and Tier 1 rate limits); later pages follow behind the cursor. | <https://docs.slack.dev/changelog/2025/05/29/rate-limit-changes-for-non-marketplace-apps> (accessed 2026-12-15) | Internal customer-built apps, which EvidenceMesh uses, are documented as exempt, so this probe checks paging at a 15-item page size rather than the cap itself; it reaches the cap only when run with a non-Marketplace distributed app. |

| Provider | Limitations | Documented caveats that are not limitations |
|---|---|---|
| gmail | 0 | `docs/providers/gmail-messages.md` |
| m365 | 1 | `docs/providers/m365-mail.md` |
| slack | 0 | `docs/providers/slack-messages.md` |
<!-- END GENERATED LIMITATIONS REGISTRY -->

## Not covered by this registry

- **Silent caps** are not limitations (they reclassify nothing); they are the cap entries above.
  No probe has run against a live tenant yet, so every provider cap is as documented, not as
  observed. Caps the research names but that have no kind catalogue yet (Teams 8-month chat
  delta, Teams 21/30-day deleted-message windows, Drive revision limits, Drive 10 MB export) and
  size caps (Slack 4,000/40,000-character text) have no entry: see the provider documents.
- **Limitations of the simulated provider** (`sim`): the simulator has no documented provider
  behaviour to cite, so it has no limitation entries. Its one cap entry,
  `sim-chat-listing-cap`, documents the silent cap of its own `silent-listing-cap` behaviour
  profile; its source is the repository file that implements it.
