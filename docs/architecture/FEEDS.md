# Feeds: public, authenticated and vendor (F-FEED-02, F-FEED-03)

EvidenceMesh has three feeds. They differ in who may read them and in what they carry. This page
lists every field of each, so that nobody has to read code to know what leaves the system.

| Feed | PRD | Where | Who may read it | Carries |
|---|---|---|---|---|
| Public changelog feeds | F-FEED-01, F-FEED-02 | Static files written by `emctl changelog` (`changelog.feed.json`, and `changelog.rss` with `--site-url`). **Never served by emserver** | Anyone, once published. Publishing waits on legal question #12 (`docs/legal/OPEN_QUESTIONS.md`) | Provider, evidence-type and rule-level facts only |
| Authenticated drift feeds | F-FEED-02 | `GET /api/v1/feed.atom`, `/feed.json`, `/feed.rss` (and `emctl watch feed`) | Permission `feed:read` (implied by `read`) | Full detail: streams, signatures, runs, links and who made them |
| Vendor feed (product preview) | F-FEED-03 | `GET /api/v1/vendor-feed.json`, only with `emserver --vendor-feed` | Permission `feed:vendor`, never implied | Full issue detail, before/after items, reproduction fixture, signed manifests |

All three hold test results. Their fixed texts say so and pass the wording guard (FR-EVD-12):
"drift detected", "test results"; never a statement about a provider's quality or about any
method's validity or admissibility.

## 1. Why the public feed is a static file

The server that holds run packs and ledgers exposes no data without authentication: only health,
the OpenAPI document, the sign-in routes and the web app's static files are public. Keeping the public feed out of that server keeps the trust boundary
simple: the public feed is computed by `emctl changelog`, reviewed, and copied to a public site by
a person. A leak of tenant detail through the public feed would need a change to the changelog
builder, which `TestPublicChangelogFeedsCarryNoTenantDetail` guards.

## 2. Public changelog feeds: every field

Built by `internal/report/changelogfeed.go` from the public changelog (FR-FEED-01 rules: confirmed,
attributed by a named person, no own configuration change in the episode, publication delay
passed). An entry's source fields are in `docs/user-guide/PUBLIC_CHANGELOG.md` §2.

JSON Feed 1.1 (`changelog.feed.json`):

| Field | Value |
|---|---|
| `version` | `https://jsonfeed.org/version/1.1` |
| `title` | `EvidenceMesh provider changelog` |
| `home_page_url`, `feed_url` | `<site>changelog.html`, `<site>changelog.feed.json`; only with `--site-url` |
| `description` | The fixed changelog note (what an entry is and is not) |
| `authors` | `[{"name": "EvidenceMesh"}]` |
| `language` | `en` |
| item `id` | `urn:evidencemesh:changelog:` + 24 hex characters of a SHA-256 over stream, signature and confirmation time. The hash is one-way: the stream and signature are not in the feed |
| item `url` | `<site>changelog.html#e-<hash>`; only with `--site-url` |
| item `title` | `Drift detected: <provider> <evidenceType>, <rule ID>` |
| item `content_text` | The fixed note; the date, provider and evidence type; the rule's description; severity, error category and class; each provider notice's title and `http(s)` link, or "No provider notice found (undocumented)"; the resolution time when resolved |
| item `date_published` | The confirmation time (RFC 3339) |
| item `tags` | Exactly `[provider, evidenceType, severity, attribution]` |

RSS 2.0 (`changelog.rss`, needs `--site-url`): channel `title`, `link` (the changelog page),
`description`, `language`, `lastBuildDate` (newest entry; never the clock), `atom:link rel="self"`;
item `title`, `link`, `description`, `guid isPermaLink="false"`, `pubDate` and `category` with the
same values as the JSON Feed item.

**Not in the public feeds:** the stream (its fixture-set and recipe parts), the drift signature
(its container, item key and field), run IDs, manifest hashes, tenant names, configuration
fingerprints, the names of the people who linked a change and their rationale, change-log IDs,
suspected drift, drift caused by our own configuration, and anything within the publication
delay. `TestPublicChangelogFeedsCarryNoTenantDetail` checks the item fields, the tags and the
absence of streams, signatures, runs and linkers.

**Note on the other changelog files.** `changelog.json` and `changelog.html` (F-FEED-01) do carry
each entry's `stream` and `signature`, and the feed items link to `changelog.html`. A stream is
`provider/evidenceType/fixture/recipe`, made of EvidenceMesh's own fixture-set and recipe names;
it names no tenant. Whether those files should drop them before publication is part of the
publication decision (legal question #12) and is not changed here.

## 3. Authenticated drift feeds: every field

Built by `internal/watch/driftfeed.go`; `docs/architecture/CHANGE_WATCHER.md` §6 has the
per-format tables. Items are drift transitions to confirmed, flaky or resolved (suspected ones
are left out) and provider changes flagged as drift candidates.

| Part | Fields |
|---|---|
| Feed | title (`EvidenceMesh drift feed: <name>`), description, author, language, `updated` (newest item), self and home links (with `--public-url` / `--link` / `--self`) |
| Drift item | ID `urn:evidencemesh:drift:<hash>`; title `Drift <state>: <rule> (<provider>)`; time; tags `drift`, state, provider; text with the rule, state, signature, stream and run, the configuration components that changed between the runs, and every link (type, change ID, the linker's name and rationale); link to the issue's web app page when configured (FR-ALR-02) |
| Drift item, JSON `_evidencemesh` | `kind: drift`, `stream`, `signature`, `rule`, `state`, `runId`, `configChanged`, `linkedChanges` |
| Change item | ID `urn:evidencemesh:change:<id>`; the provider's title and summary (verbatim), the rules that flagged it, providers, the provider's `http(s)` link |
| Change item, JSON `_evidencemesh` | `kind: change`, `changeId`, `providers`, `candidateBecause` |

**Access.** Permission `feed:read`. `read` implies it (`authz.Expand`): the drift feed shows only
what `GET /api/v1/drift/*` already shows a reader, so every token and role that reads drift keeps
the feed. An API token created with only `--scope feed:read` reads the three feed routes and
nothing else; this is the token to put in a feed reader. Roles: Owner, Admin, Quality Reviewer,
Analyst and Viewer have it; External Auditor does not (a grant never opens a feed). Without
authentication configured (loopback) callers have `read` and `feed:read`.

**Deep links.** With `emserver --public-url URL` and the web app served, each drift item links to
`URL/drift/issue?stream=…&signature=…`; `emctl watch feed --app-url URL` does the same for a feed
file. Without a web app URL, drift items have no link. The page is the one an alert's deep link
opens (ALERTS.md §4).

## 4. Vendor feed (product preview): every field

`GET /api/v1/vendor-feed.json` (`internal/api/vendorfeed.go`). **Product preview:** the schema is
`https://evidencemesh.io/schemas/vendor-feed/v0`, `preview` is always `true`, and fields may change
without a version bump until the feed leaves preview. It has been built and tested over simulator
data only.

**Entitlement and access.** The server answers only when started with `--vendor-feed` (404
otherwise); that switch is the organisation's vendor-feed entitlement. The caller needs the
permission `feed:vendor`: an API token created with `--scope feed:vendor`, or a person whose role
is Owner or Admin. `feed:vendor` is never implied by another permission and never held by an
unauthenticated caller. A token with only `feed:vendor` reads the vendor feed and nothing else.
The preview is offered on a single-store server only; `emserver --orgs` refuses `--vendor-feed`.

**Real time.** The feed is computed from the verified ledger and packs on every request: no
publication delay (unlike the public changelog). There is no push; a vendor polls, and an
`ETag` / `If-None-Match` answers `304` when nothing changed. Alert webhooks are the push channel.

Query parameters: `provider` (the stream's first part, e.g. `m365`), `suspected=true` (opt in to
suspected issues; default false), `limit` (1–50, default 10; each issue verifies up to three
packs). Order: newest activity first (time of the run that last saw the issue), then stream,
then signature.

| Field | Value |
|---|---|
| `schema`, `preview`, `notice` | Schema URL, `true`, the fixed preview notice |
| `ledger` | The verified ledger's state (as in every API answer) |
| `provider`, `includesSuspected` | The filter and the opt-in, echoed |
| `items[]` | One per issue (below) |
| `itemsOmitted` | Matching issues beyond `limit` |
| item `provider`, `evidenceType` | From the stream |
| item `issue` | Stream, **signature**, rule, status, first and last run, confirming run, consecutive count, window (as `GET /api/v1/drift/issues`) |
| item `rule` | The rule's catalogue entry (ID, name, fires-when, class, severity, category, rule set) |
| item `firstSeenAt`, `openSince`, `resolvedAt`, `events` | When it started, the current episode, resolution, and every transition |
| item `baseline`, `firstSeenRun`, `lastSeenRun` | Each run's ID, time, verdict, pack state and the findings of this signature |
| item `items[]` | The affected items: key, kind, container, marker, and **before** (baseline run) and **after** (first run that saw it): the canonical record exactly as the verified pack's `collection.json` holds it, the number of matches, and the recorded request (method, endpoint, status, page; only allow-listed response headers are ever recorded) |
| item `configuration` | The configuration fingerprints of the baseline and first run and the components that changed |
| item `changeLinks` | Provider change entries people linked to the issue, with the linker's name and rationale |
| item `reproduction` | The **reproduction fixture** from the first run's verified pack: fixture set (name, version, source and expected hashes), recipe, ground-truth Merkle root, and the expected (seeded) record of each affected fixture item; `null` when that pack does not verify |
| item `manifests[]` | The **signed manifests** of the baseline, first-seen and (when different) last-seen runs: role, run ID, the manifest SHA-256 the ledger records, and the pack's `manifest.dsse.json` (DSSE, Ed25519) whose payload hashes to it; `envelope` is `null` when the pack does not verify on this request |
| item `link` | The issue's web app page (server with `--public-url` and the web app) |

**What a vendor can check.** Decode the envelope's payload (base64): it is `manifest.json`. Its
SHA-256 equals `manifestSha256`; its signature verifies with the publisher's public key, obtained
independently as for any pack (`docs/methodology/VERIFYING_EVIDENCE.md`). The full pack (raw
captures, timestamps) needs `read` and `GET /api/v1/runs/{runId}/pack`; the vendor feed does not
open it.

**Raw before/after.** The records are canonical items, not the providers' raw HTTP bodies. The raw
captures are in the signed pack; the feed names the request each record came from.

**Tenant data.** Each signed manifest names the test tenant of its run (`tenant`), because the
signature covers the whole manifest. Give `feed:vendor` only to a vendor who may see the test
tenants' names. Over simulator data these are simulator tenants.

**Not in the vendor feed:** the packs' raw files, other streams' data, alert destinations,
anything about people other than the linkers named in change links.
