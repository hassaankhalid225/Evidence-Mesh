# Change watcher and drift feed (M6)

Status: built (`internal/watch`, `emctl watch`). PRD: FR-WAT-01 … FR-WAT-04, FR-DRF-07.

The change watcher records what providers **publish** about their APIs, so that a person reading a
drift event can see which published changes came out around the same time. It never decides
whether a drift event was caused by a change. Verdicts come only from the reconciliation rules
(ground rule 5). The watcher adds context next to them.

## 1. Sources (FR-WAT-01)

Sources are listed in `fixtures/watch/sources.yaml` (`apiVersion: evidencemesh.io/v1`,
`kind: WatchSources`). Every URL comes from `docs/research/02-provider-apis.md`, where it was
fetched and checked, and each entry carries the citation key of that document.

| ID | Provider(s) | Kind | Citation |
|---|---|---|---|
| `graph-changelog` | m365 | RSS feed | [M29-RSS] |
| `graph-metadata` | m365 | OData CSDL XML (`$metadata`, about 1.9 MB), with a focus on the mail types | [M31] |
| `gmail-discovery` | gmail | Discovery JSON | [G1] |
| `drive-discovery` | gdrive | Discovery JSON | [G2] |
| `vault-discovery` | gmail, gdrive | Discovery JSON | [G3] |
| `gmail-release-notes` | gmail | RSS feed | [G6] |
| `workspace-updates` | gmail, gdrive | Atom feed | [G12] |
| `slack-changelog` | slack | Atom feed | [S6] |
| `msgraph-metadata-csdl` | m365 | OData CSDL XML from the `microsoftgraph/msgraph-metadata` repository (clean v1.0 CSDL with descriptions, about 8.4 MB), same focus as `graph-metadata` | [M30] |
| `msgraph-metadata-openapi` | m365 | OpenAPI 3 YAML from the same repository (`openapi/v1.0/openapi.yaml`, about 45 MB), with a focus on the mail paths and schemas | [M30] |
| `admin-reports-discovery` | gmail, gdrive | Discovery JSON of the Admin SDK Reports API `reports_v1` | Google APIs Discovery directory |
| `admin-directory-discovery` | gmail, gdrive | Discovery JSON of the Admin SDK Directory API `directory_v1` | Google APIs Discovery directory |

The four sources added for F-WAT-02 were fetched and checked on 2026-12-18:
- msgraph-metadata: `https://github.com/microsoftgraph/msgraph-metadata` (MIT licence), commit
  `3b4f454d217534ce29fe01d4132dd17a3ce3f415`. The repository's `apis.yaml` names
  `openapi/v1.0/openapi.yaml` as the v1.0 OpenAPI document. The clean CSDL
  (`clean_v10_metadata/cleanMetadataWithDescriptionsv1.0.xml`) carries 16,373 `Description`
  annotations; the live `$metadata` behind `graph-metadata` carries none, so the clean CSDL can
  show documentation-only changes that `graph-metadata` cannot.
- Admin SDK: `https://www.googleapis.com/discovery/v1/apis?name=admin` lists `reports_v1` and
  `directory_v1` with the discovery URLs used above. The `admin.googleapis.com/$discovery/rest`
  form returned the same document. The Reports API is where Workspace audit activity (Gmail,
  Drive) is read, so a change there can affect evidence collection.
- The licence of Google's Discovery documents is `UNVERIFIED`; it is listed in
  `docs/legal/OPEN_QUESTIONS.md`. Only small excerpts are kept as test fixtures
  (`internal/watch/testdata/sources/README.md` records their provenance and SHA-256 of the full
  documents).

Source rules (enforced by `LoadSources` and `checkURL`):
- unknown fields are refused;
- IDs are unique;
- URLs must be `https`, with no user info (credentials) in them. The only exception is `http` on
  loopback, which tests use.

## 2. Fetching

`HTTPFetcher` sends a conditional GET (`If-None-Match`, `If-Modified-Since`) with the user agent
`EvidenceMesh-watch/1`. A `304 Not Modified` response means nothing changed.

Limits:
- a body over 64 MiB is refused;
- redirects are followed by Go's default client (at most 10);
- a failing source records `lastError` and a count of consecutive failures (`failures`) in its
  state and does not stop the other sources. `emctl watch poll` then exits 1.

### Source failure episodes (FR-WAT-01 ops alert)

A failing source is an operations problem: drift that its provider documents would go unseen.
The watcher records one event per failure **episode**, not per failed poll, in the hash-chained
log `source-events.jsonl` (`SourceEvent`: source, providers, URL, state, at, failingSince, error,
failures):
- `failing` is appended when a poll fails and the source's last event is not `failing`;
- `recovered` is appended when a poll succeeds and the source's last event is `failing`, with the
  number of failed polls in the episode.

The state is read from the log itself, so a crash between the state file and the log cannot
record an episode twice, and a lost state file does not start a new one. Errors are stored
without control characters and capped at 300 characters. `emctl alerts --watch-dir DIR` (and
`emctl schedule` with alerts on) delivers each event once as a `watch-source` alert through the
configured sinks; see ALERTS.md.

All sources are public documentation pages. No credentials are used, and no tenant data is
touched.

## 3. What is recorded (FR-WAT-02)

Each new item becomes one entry in `changes.jsonl`. This file is a hash-chained log:
- each record has `seq`, `prevHash`, `body` and `hash`;
- `hash = sha256(JCS(seq, prevHash, body))`;
- the chain is verified every time it is loaded, so an edited or reordered entry is refused.

| Kind | When | ID |
|---|---|---|
| `feed-item` | An RSS/Atom item not seen before | `sha256(source, item key)[:12]`, where the item key is the guid/id, else `link\|title\|pubDate` |
| `spec-change` | A Discovery or CSDL document differs from the last stored copy | `sha256(source, old hash, new hash)[:12]` |

Spec diffs flatten the JSON to paths:
- arrays of scalars are compared as sets;
- `revision` and `etag` are ignored, because they change on every publication.

The entry lists each added, removed and changed path, up to 500 paths (`diffCount` has the total).

**CSDL documents** (`kind: csdl`) are flattened to the same kind of leaf paths. Elements are named
by identity, never by position, so reordering the document changes nothing:

```
Schema[microsoft.graph].EntityType[message].Property[subject].@Type   = Edm.String
Schema[microsoft.graph].EnumType[importance].Member[high].@Value       = 2
Schema[microsoft.graph].Action[updateAllMessagesReadState(graph.mailFolder,Edm.Boolean,Edm.Boolean)]…
Schema[…].Annotations[microsoft.graph.message/…].Annotation[Org.OData.Core.V1.Revisions]…
```

- Attributes become `@Name` leaves and element text becomes `#text`.
- Actions and functions are named with their parameter types, because OData overloads share a
  name.
- Elements without an identifying attribute (`Record`, `Collection`) use their tag. Repeated
  siblings get `#2`, `#3`, and so on. This is the only part that depends on position.
- The Graph v1.0 document gives about 34,000 leaves and flattens in under 0.1 s.
- A document with a DTD is refused, as is any document whose root is not `edmx:Edmx`.

**OpenAPI documents** (`kind: openapi`, `FlattenOpenAPI`) are YAML with a single document whose
root is a mapping with `openapi: 3.x`. Anchors and aliases, duplicate keys and non-scalar keys are
refused (no alias expansion). Under `paths` and `components.<section>`, an entry whose key
(followed by `.`) contains a focus string is flattened in full; every other entry becomes one leaf
`<entry>#sha256` holding the SHA-256 of its canonical form (keys sorted), which bounds memory and
time on the 45 MB Graph document. Lists of mappings are keyed by identity (`[in:name]` for
parameters, `[name]`, `[$ref=…]`), so reordering changes nothing; lists of scalars are sets.
Besides the Discovery rules of §4, OpenAPI diffs are flagged when a paging parameter is added
(`$skiptoken`, `$skip`, `$top`, `pageToken`, `cursor`, `skipToken`), when `@odata.nextLink`,
`@odata.deltaLink` or `x-ms-pageable` is added, when `x-ms-deprecation` appears, when a property's
`type` or `$ref` changes or is removed, and when a bound or default value changes.

**Focus.** A spec source may list `focus` strings. All diffs are still recorded, but the candidate
rules run only on diffs whose path contains one of the strings, and those diffs are listed first.
The title also says how many are in focus. For `graph-metadata`, the focus is the entity, complex
and enum types the M365 mail connector reads, plus annotations on them. Without a focus, the many
unrelated Graph areas (Intune, identity governance and others) would flag candidates every week.

Feed parsing is strict:
- a document with a DTD is refused (no entity expansion);
- HTML is stripped from summaries, and a summary is cut at 1000 characters;
- RFC 822 dates with a literal `Z` zone are accepted, because the Graph changelog uses them.

### Baseline

The first poll of a feed records only items published within `--backfill` before now (default
30 days). Older items are remembered as seen but not recorded. The first poll of a spec stores it
as the baseline without recording a change.

### Crash-safe order

For each source the steps run in this order:
1. append the new entries to the change log;
2. commit the new spec copy;
3. save the source state (validators, seen keys).

Entries are de-duplicated by ID against the log. So a crash between steps records nothing twice,
and an entry is never lost: the next poll fetches again and skips IDs already in the log.

## 4. Drift candidates (FR-WAT-03)

A change is flagged as a **drift candidate** by explicit rules only.

**Spec changes** (`Candidates`):

| Rule | Matches |
|---|---|
| enum value added | a new value under an `enum` |
| paging introduced or extended | a new `pageToken`, `nextPageToken`, `cursor`, `next_cursor`, `$skiptoken` or `skipToken` parameter or property |
| ID format changed | the `pattern`, `format` or `type` of a parameter or property whose name ends in `id`/`Id` was added or changed |
| deprecation | a `deprecated` flag was added or changed |
| description text about a limit changed | a changed `description` whose old or new text states a number with a limit word ("maximum", "at most", "up to", "page size", "per request", …) |

**CSDL documents** (`csdlCandidate`, same function):

| Rule | Matches |
|---|---|
| deprecation | an added value `Org.OData.Core.V1.RevisionKind/Deprecated`, which is how Graph marks a deprecation in a `Revisions` annotation |
| enum value added | a new `Member` of an `EnumType` |
| property type changed / property removed | the `@Type` of a `Property` or `NavigationProperty` changed, or was removed |
| nullability changed | a `Nullable` attribute added or changed |
| query capability changed | any change under an `Org.OData.Capabilities.V1.*` annotation |
| description text about a limit changed | a `Description` or `LongDescription` annotation whose text states a number with a limit word |

**Feed items** (`feedCandidates`) are flagged when the title or summary contains one of these words
(case-insensitive, whole word): deprecat…, retire…, removed, removal, breaking, rate limit…,
pagination, paging, page size, cursor, no longer.

The verb "remove" is left out on purpose. The live poll on 2026-12-15 flagged a Slack entry about
bookmark folders only because users "can remove" bookmarks.

Keyword rules give false positives and miss changes that use other words. One such false positive
is the Slack "PR tabs (breaking changes)" entry: it is a product feature, not an API change. A
candidate is something for a person to read, not a finding.

## 5. Links between changes and drift events (FR-WAT-04)

- **Suggestions are made by a rule only.** The rule is `rule:same-provider-within-window`. For each
  drift event, it lists the changes that name the same provider and are dated within `--window`
  of the event (default 7 days), nearest first. An LLM may summarise a changelog, but it never
  creates or accepts a link.
- **A link is recorded by a person.** Run `emctl watch link` with `--linker` and a `--rationale`
  of at least 10 characters. The type is one of:
  - `documented`: the change explains the drift;
  - `undocumented`: no published change explains it;
  - `candidate`: possibly related, not established.

  The change must exist in the log. The link log `links.jsonl` is hash-chained like the change
  log, so every link says who made it, when, why, and whether it confirmed a machine suggestion.

## 6. Drift feed (FR-DRF-07)

`emctl watch feed --ledger L --out feed.xml` writes an Atom 1.0 feed. With `--format json` it
writes the same items as a JSON Feed 1.1 document, and with `--format rss --link URL` as an RSS
2.0 feed (F-FEED-02, FR-FEED-02). `emserver` serves all three: `GET /api/v1/feed.atom`,
`GET /api/v1/feed.json` (`application/feed+json`) and `GET /api/v1/feed.rss`
(`application/rss+xml`).

RSS requires the channel `<link>` to be the absolute URL of the web site the feed belongs to.
The server never takes it from the request's `Host` header. It comes from configuration: `emserver
--public-url https://host[/prefix]` (or `emctl watch feed --link URL`). Without it,
`/api/v1/feed.rss` answers 404 and says why. The same setting gives the JSON feed its
`home_page_url` and `feed_url`, the RSS feed its `<atom:link rel="self">`, and the Atom feed its
`<link rel="self">` and `<link rel="alternate">` (`emctl watch feed --self URL --link URL`).

In the Atom feed (RFC 4287, https://www.rfc-editor.org/rfc/rfc4287, accessed 2026-12-16) every
entry carries its text as `<content type="text">`. RFC 4287 §4.1.1.1 says an entry without
`atom:content` "MUST contain at least one atom:link element with a rel attribute value of
'alternate'", and drift entries have no web page to link to; until 2026-12-16 the text was an
`atom:summary`, which the W3C Feed Validation Service reported as "Missing content or alternate
link". The external validation of all the feeds is described in §6.1.

**Included:**
- drift events that reached `confirmed`, `flaky` or `resolved`. Suspected events are left out,
  because they are not yet confirmed by a second run;
- the links recorded for each event;
- a note when EvidenceMesh's own configuration changed between the runs, so drift we caused is
  not presented as a provider change;
- provider changes flagged as drift candidates.

The feed is deterministic. The same inputs give the same bytes: items are sorted by time, then by
ID, and the feed's `updated` value is the newest item's time, not the clock. Every summary starts
with the fixed note "Test results from EvidenceMesh known-answer testing of evidence collection."

**Wording guard (PRD FR-EVD-12).** Each renderer lints the feed's own text before writing it: the
feed title and description and every item's title and summary. A change entry's title and
summary (the provider's words) and a link's rationale and linker (a named person's words) are
published verbatim and set aside as quotation. A feed whose own wording uses a forbidden term is
refused (`emctl watch feed` exits non-zero; the API answers with an error), in all three formats.

**The two formats hold the same items.** One function builds the entries, and both renderers
write them out, so an item has the same ID, title, time and text in either feed, in the same order.
In the JSON feed (spec: https://www.jsonfeed.org/version/1.1/, accessed 2026-12-16):

| JSON Feed field | Value |
|---|---|
| `version` | `https://jsonfeed.org/version/1.1` |
| `title`, `description`, `authors`, `language` | Feed name, the scope note, "EvidenceMesh", `en` |
| item `id` | The Atom entry ID (`urn:evidencemesh:drift:…` or `urn:evidencemesh:change:…`), stable |
| item `title`, `content_text` | The Atom title and content text |
| item `date_published` | The Atom `updated` time (RFC 3339) |
| item `tags` | The Atom categories |
| item `url` | Change entries: an `http(s)` link from the change log. Drift entries: the issue's page in the web app, only when a web app URL is configured (`emserver --public-url` with the web app served, or `emctl watch feed --app-url URL`) |
| `_evidencemesh` (feed) | `feedId` (the Atom feed ID) and `updated` (newest item, or the epoch when empty) |
| `_evidencemesh` (item) | `kind` (`drift` or `change`); for drift: stream, signature, rule, state, run, configuration changes, linked change IDs; for changes: change ID, providers, the rules that flagged it |

The spec allows extension keys that start with an underscore. A reader that does not know
`_evidencemesh` ignores it. Programs can read the structured fields instead of parsing the text.

In the RSS feed (spec: https://www.rssboard.org/rss-specification, version 2.0.11, accessed
2026-12-16; RSS Best Practices Profile https://www.rssboard.org/rss-profile):

| RSS element | Value |
|---|---|
| channel `title`, `link`, `description`, `language` | Feed name, the public site URL, the scope note, `en` |
| channel `lastBuildDate` | The newest item's time (the epoch when empty), never the clock |
| channel `atom:link rel="self"` | The feed's own URL, with `xmlns:atom` declared on `<rss>`, as the W3C feed validator's documentation shows (https://validator.w3.org/feed/docs/warning/MissingAtomSelfLink.html) |
| item `title`, `description` | The Atom title and content text |
| item `guid isPermaLink="false"` | The Atom entry ID: a URN, so it is not a permalink (the spec's default is `true`) |
| item `pubDate` | RFC 822 with a four-digit year and `+0000`, e.g. `Tue, 15 Dec 2026 09:10:00 +0000` |
| item `category` | The Atom categories |
| item `link` | As the JSON Feed item `url`: a change entry's `http(s)` link, or a drift entry's web app page when configured |

The RSS specification names no media type for feeds. The server uses `application/rss+xml`,
the type in the profile's `atom:link` example.

**Checked against the specifications, offline** (FR-FEED-02). `internal/feedspec` checks every
JSON Feed and RSS document the tests render (empty and full feeds, with and without the site URLs,
and the files `emctl watch feed` writes) against the required elements of each specification,
each rule quoted from the specification text in the package comment (both pages accessed
2026-12-16): JSON Feed 1.1 `version`, `title`, `items`, item `id` (unique) and `content_html` or
`content_text`, RFC 3339 dates, author objects with at least one member, attachment `url` and
`mime_type`, hub `type` and `url`, member types and extension names (`_` and a letter); RSS 2.0
`<rss version="2.0">` with a single `<channel>`, channel `title`, `link` and `description`, a
`title` or `description` per item, RFC 822 dates (two- or four-digit year), `isPermaLink` and
permalink `guid`s, `enclosure` and `source` attributes, and every element the specification does
not list in a declared namespace. Each rule has a negative test. This is not a full validator; the
external validators of §6.1 run on the demo's feeds in CI.

**Public and authenticated feeds (F-FEED-02).** These drift feeds also carry drift that nobody
attributed to a provider, including drift after a change of our own configuration, and name
streams, signatures, runs and the people who linked changes. They need authentication and the
permission `feed:read` (implied by `read`; a token with only `feed:read` reads the feeds and
nothing else): they are the authenticated feeds. The public feeds are the provider changelog's
(`emctl changelog`: `changelog.feed.json` and, with `--site-url`, `changelog.rss`;
`docs/user-guide/PUBLIC_CHANGELOG.md`), which list only what the public changelog lists
(FR-FEED-01), carry provider, evidence-type and rule-level facts only, are static files never
served by emserver, and are checked by the same package. `docs/architecture/FEEDS.md` lists
every field of each feed, and of the vendor feed preview (F-FEED-03).

### 6.1 External validation (FR-FEED-02)

FR-FEED-02's acceptance test is "validate with standard validators". The CI job `feeds` runs
`scripts/feedvalidate.sh` on the five feeds the offline demo writes (`scripts/demo.sh` step 9d,
kept with `DEMO_ARTIFACTS=DIR`): the drift feeds `drift.atom`, `drift.rss`, `drift.json` and the
public changelog feeds `changelog.rss`, `changelog.feed.json`. Everything runs offline: the feeds
are served on 127.0.0.1 by `tools/loopserve` and no third-party service is called. What exists
and was checked (all accessed 2026-12-16):

| Format | Validator | Pinned as |
|---|---|---|
| Atom 1.0, RSS 2.0 | The W3C Feed Validation Service's own code, https://github.com/w3c/feedvalidator (the code behind https://validator.w3.org/feed/; MIT-style licence in its `LICENSE`), run by `tools/feedvalidate/w3c_feedvalidator.py` | Commit `e2700985840aedba33744317f0045dfecb7fd709` (the project has no release tags); Python packages by version and SHA-256 (`tools/feedvalidate/requirements.txt`, `pip --require-hashes`) |
| JSON Feed 1.1 | The JSON Feed Validator linked from https://www.jsonfeed.org/code/ (https://validator.jsonfeed.org), source https://github.com/manton/jsonfeed-validator (MIT): a Sinatra app that checks a feed against its JSON schema for version 1.1 and warns on a missing `home_page_url` or `feed_url` | Commit `162ec51d2f9ddd66be07601d188510b731afe458` (no release tags); Ruby 3.2.8 as its Gemfile requires; every gem in its `Gemfile.lock` checked against the SHA-256 published on rubygems.org (`tools/feedvalidate/jsonfeed-validator-gems.sha256`) and installed from those files only |

The W3C validator does not check JSON Feed, and the JSON Feed validator checks only JSON Feed, so
each format has one external validator. A file fails on any error, and on any warning except one:
`DuplicateUpdated` in the Atom drift feed. Every drift transition recorded by one run has that
run's observation time, so entries of one run share it; the validator's documentation says "If the
two atom:entry elements in question were updated at the same time, then no action is necessary"
(https://validator.w3.org/feed/docs/warning/DuplicateUpdated.html).

**Run here on 2026-12-16:** all five feeds passed (`drift.atom` with five allowed
`DuplicateUpdated` warnings; the other four with no warning). Broken copies failed as expected:
an Atom entry without content, an RSS channel without `description`, and a JSON item without
`title` or with a number as `date_published`. The first run of the W3C validator found a real
defect: Atom drift entries carried their text only in `atom:summary` and had no alternate link
(RFC 4287 §4.1.1.1, see §6), and the feed had no self link; both were fixed.

What this does not cover: the validators check the format, not whether an item's content is
right (that is the job of the tests and of `internal/feedspec`), and the feeds served by
`emserver` are the same renderers' output but are not themselves run through the validators.


## 7. CLI

```
emctl watch poll    [--sources fixtures/watch/sources.yaml] [--dir .em/watch] [--backfill 720h]
emctl watch list    [--dir D] [--candidates]
emctl watch suggest --ledger L [--dir D] [--window 168h]
emctl watch link    --change ID --stream S --signature SIG --type T --linker NAME --rationale TEXT [--from-suggestion]
emctl watch feed    --ledger L --out FILE [--name N] [--format atom|json|rss] [--link URL] [--self URL]

# or, as part of the scheduler: poll after jobs, at most every --watch-interval
emctl schedule --spec S --store DIR --watch-sources fixtures/watch/sources.yaml [--watch-dir DIR/watch] [--watch-interval 24h]
```

Run from the scheduler, the watcher keeps the time of its last poll in `<watch-dir>/poll.json`.
A failing source or poll is printed and retried at the next opportunity. Like alerts, it never
stops test collection. The poll runs when the scheduler persists its state after a job, so with
daily streams the watcher polls at most once a day.

## 8. M6 exit evidence: a real change, captured and explained

Live poll of all seven sources on 2026-12-15:

| Source | Result |
|---|---|
| graph-changelog | 13 new |
| graph-metadata (added after this poll; its first live poll stored the baseline) | — |
| gmail-discovery, drive-discovery, vault-discovery | baseline stored, 0 changes |
| gmail-release-notes | 3 new, 1 candidate |
| workspace-updates | 25 new |
| slack-changelog | 19 new, 2 candidates |

That is 60 entries in total, with the chain verified.

**Captured entry** `a8d4cc7921b91feb6b8924a0`:

| Field | Value |
|---|---|
| Source | `gmail-release-notes` |
| Title | "December 01, 2026" |
| Published | 2026-12-01T08:00:00Z |
| Link | https://developers.google.com/workspace/gmail/docs/release-notes#December_01_2026 |
| Flagged by | the words "breaking" and "no longer" |

Recorded summary, verbatim from the feed:

> Breaking The Gmail Model Context Protocol (MCP) server no longer supports the RAW messageFormat
> in get_message and get_draft for messages or drafts with attachments or non-body parts. Those
> requests now return an error. You can still use RAW for body-only messages and drafts. Use
> PLAIN_TEXT or FULL_CONTENT to read the message or draft body, and use the Gmail API
> users.messages.attachments.get method to get message attachments.

**What it means, as far as the published text says:**
- The change is about the Gmail **MCP server**: its `get_message` and `get_draft` tools.
- It is not a change to the Gmail REST API's `users.messages.get` with `format=RAW`. The text does
  not say that method changed.
- An eDiscovery tool that collected messages with attachments through the MCP server in RAW form
  would now get an error for those messages. That is a loss of exactly the kind EvidenceMesh
  exists to catch.
- EvidenceMesh's own Gmail connector uses the REST API, so this change is not expected to affect
  it. Whether a given customer's tool is affected is for a person to judge. Nothing here was
  tested against the MCP server.

## 9. Limits

- Feed candidates are keyword rules (see §4). They give false positives and miss changes worded
  in other ways.
- The Graph OpenAPI YAML (`msgraph-metadata-openapi`) is diffed in full only inside its focus
  (paths and schemas whose key starts with a focus entry). Every other path or component is one
  leaf holding the SHA-256 of its canonical form: a change there is recorded as "changed", without
  saying which field. Flattening the full 45 MB document took about 2.1 s and about 1 GB of
  allocation on the development machine (27,160 leaves, 21,688 of them hashes).
- Only the focus types of `graph-metadata` produce candidates. A change elsewhere in Graph is
  recorded, but not flagged.
- A provider can change behaviour without publishing anything. Such drift is linked as
  `undocumented`, which is the reason the product tests behaviour and does not only read
  changelogs.
- Polling is pull-only. It runs either through `emctl watch poll` (from cron, or by a person) or
  from `emctl schedule --watch-sources` after jobs. It is not a queued job, so it has no retries
  of its own beyond the next opportunity.
