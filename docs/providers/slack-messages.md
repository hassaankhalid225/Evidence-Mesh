# Slack channel-message provider (`slack`): messages through the Slack Web API

_Status: built and tested against a contract fake only · 2026-12-15 · Code: `internal/provider/slack`_

This provider seeds synthetic messages into one dedicated **public** test channel and collects them
back, using only documented Slack Web API methods. It covers threads, edits, deletions, reactions
and file attachments. **It has not run against a live workspace.** Every behaviour the code relies
on is cited below. Anything the documentation does not state is marked **UNVERIFIED** and listed
in [§9](#9-unverified-check-against-a-live-workspace) for checking once a workspace exists.

All sources were accessed **2026-12-15**. Method pages are under
`https://docs.slack.dev/reference/methods/<method>`; the older `api.slack.com/methods/<method>`
addresses point to the same reference.

## 1. What is tested

Fixture set `fixtures/slack/slack-messages-core.yaml` (one channel, 27 messages, 25 of them live
after seeding, plus 3 live child items: 2 reactions and 1 file) covers:

| Behaviour | How it is checked |
|---|---|
| Message text survives collection, including `&`, `<`, `>` and line breaks | `exact` text with the marker; `m-escaped`, `m-multiline` |
| A thread and its replies are complete, and each reply points to its parent | `m-thread-root` with 4 replies; reply `parent` must equal the parent's provider ID |
| An edited message is collected with its final text and the edit is flagged | `edit` op (`chat.update`) once and twice; `editFlag=true` |
| A deleted message (top-level or reply) does not appear | `delete` op (`chat.delete`); expected **absent** (§6) |
| Reactions are complete; a removed reaction is gone | `react` / `unreact` (`reactions.add` / `reactions.remove`) |
| A file attachment is complete and unchanged | Collector downloads the file bytes and computes SHA-256 and size itself |
| Pagination edges | 14 generated messages plus the rest, collected with `limit=3`; replies collected in more than one page |
| Server-assigned values are stable | `author` (`user`) and `postedAt` (from `ts`) captured by read-back at seed time |

Offline tests (`go test -race ./internal/provider/slack/...`) run seed → collect → reconcile
against the contract fake (`fakeslack_test.go`) and check:

- clean round trip: **PASS with 0 findings** (25 items matched, 3 children, 3 messages flagged as
  edited); with download off, the file hash is reported missing (FIELD-001), as expected;
- injected provider faults are detected by the existing rules: last message of each page dropped,
  text truncated, reactions stripped, files stripped, replies hidden, edit flag dropped, file bytes
  corrupted;
- the provider-neutral **item defect suite** (`internal/faults`) detects **108/108** applicable
  defect instances (100.00%) on a Slack collection, with **0/10** control false alarms;
- the shared **transport defect suite** detects **34/34** injected instances (100.00%), with
  **0/3** control false alarms (§10);
- HTTP 429 (and `ok:false` with `ratelimited`) and 5xx responses are retried after the
  `Retry-After` delay (exponential backoff when the header is missing); a `Retry-After` above the
  limit fails the run instead of waiting; retries are bounded;
- `response_metadata.next_cursor` is followed verbatim (the fake rejects any cursor it did not
  issue), and a repeated cursor stops the run with an error;
- the token never appears in captures, request records, the seed log or ground truth, is never
  sent in a query string, and is never sent to a host outside the configured API and file hosts;
  the upload URL receives no token;
- unsupported seeding plans are rejected before any request, listing every problem;
- test coverage of the package is **90.7%**.

## 2. Endpoints used

All calls go to `https://slack.com/api/<method>` with `Authorization: Bearer <token>`. Tokens
"cannot be sent as a query parameter" and HTTPS with TLS 1.2 or later is required
(https://docs.slack.dev/apis/web-api). GET arguments go in the query string; POST arguments are
form-encoded (`application/x-www-form-urlencoded`). No GET carries a body: from **2027-02-17**
Slack rejects GET or HEAD requests with a body (HTTP 400, or 403 at the edge)
(https://docs.slack.dev/changelog/2026-11-get-head-requests-with-body). Every response has a
top-level `ok`; failures carry `error`, and a successful response may carry `warning`
(https://docs.slack.dev/apis/web-api).

| Purpose | Request | Scope | Rate tier | Documentation |
|---|---|---|---|---|
| Check the test channel | `GET conversations.info?channel=C…` → `channel {id, name, is_channel, is_private, is_archived}` | `channels:read` | Tier 3 | https://docs.slack.dev/reference/methods/conversations.info |
| Post a message or reply | `POST chat.postMessage` `channel, text, parse=none, unfurl_links=false, unfurl_media=false[, thread_ts]` → `{ok, channel, ts, message}` | `chat:write` | Special (about 1 per second per channel) | https://docs.slack.dev/reference/methods/chat.postMessage |
| Edit | `POST chat.update` `channel, ts, text, parse=none` | `chat:write` | Tier 3 | https://docs.slack.dev/reference/methods/chat.update |
| Delete | `POST chat.delete` `channel, ts` | `chat:write` | Tier 3 | https://docs.slack.dev/reference/methods/chat.delete |
| Add reaction | `POST reactions.add` `channel, name, timestamp` | `reactions:write` | Tier 3 | https://docs.slack.dev/reference/methods/reactions.add |
| Remove reaction | `POST reactions.remove` `channel, name, timestamp` | `reactions:write` | Tier 2 | https://docs.slack.dev/reference/methods/reactions.remove |
| Start file upload | `POST files.getUploadURLExternal` `filename, length` → `{upload_url, file_id}` | `files:write` | Tier 4 | https://docs.slack.dev/reference/methods/files.getUploadURLExternal |
| Upload bytes | `POST <upload_url>` raw bytes, `Content-Type: application/octet-stream`, **no token** → HTTP 200 | — | — | https://docs.slack.dev/messaging/working-with-files |
| Share the file as a message | `POST files.completeUploadExternal` `files=[{"id","title"}], channel_id, initial_comment` | `files:write` | Tier 4 | https://docs.slack.dev/reference/methods/files.completeUploadExternal |
| Find the share's message ts (fallback only) | `GET files.info?file=F…` → `file.shares.public[channel][].ts` | `files:read` | Tier 4 | https://docs.slack.dev/reference/methods/files.info |
| Seed read-back, top-level message | `GET conversations.history?channel&oldest=ts&latest=ts&inclusive=true&limit=1` | `channels:history` | Tier 3 | https://docs.slack.dev/reference/methods/conversations.history |
| Seed read-back, reply | `GET conversations.replies?channel&ts=<parent>&oldest=<reply ts>&inclusive=true&limit=100`, cursor-paged | `channels:history` | Tier 3 | https://docs.slack.dev/reference/methods/conversations.replies |
| Seed verification and stability re-read, top-level message (verify role, §7a) | `GET conversations.history?channel&oldest=ts&latest=ts&inclusive=true&limit=1`, collection token | `channels:history` | Tier 3 | https://docs.slack.dev/reference/methods/conversations.history (section "Retrieving a single message", accessed 2026-12-16) |
| Seed verification and stability re-read, reply (verify role, §7a) | `GET conversations.replies?channel&ts=<reply ts>&oldest=<reply ts>&inclusive=true&limit=100`, cursor-paged, collection token | `channels:history` | Tier 3 | https://docs.slack.dev/reference/methods/conversations.replies (`ts`: "Unique identifier of either a thread's parent message or a message in the thread.", accessed 2026-12-16) |
| List channel messages | `GET conversations.history?channel&limit=P&oldest=<first seeded ts>&inclusive=true`, then `&cursor=<next_cursor>` | `channels:history` | Tier 3 | https://docs.slack.dev/reference/methods/conversations.history , https://docs.slack.dev/apis/web-api/pagination |
| List a thread | `GET conversations.replies?channel&ts=<parent ts>&limit=P`, then `&cursor=…` | `channels:history` | Tier 3 | https://docs.slack.dev/reference/methods/conversations.replies |
| File bytes | `GET <url_private_download or url_private>` with `Authorization: Bearer` | `files:read` | — | https://docs.slack.dev/messaging/working-with-files , https://docs.slack.dev/reference/objects/file-object |

Supporting pages: rate limits https://docs.slack.dev/apis/web-api/rate-limits ; message event and
`edited` https://docs.slack.dev/reference/events/message ; deletions
https://docs.slack.dev/reference/events/message/message_deleted ; edits
https://docs.slack.dev/reference/events/message/message_changed ; threads
https://docs.slack.dev/messaging/retrieving-messages ; escaping
https://docs.slack.dev/messaging/formatting-message-text ; reaction shape
https://docs.slack.dev/reference/methods/reactions.get ; token types
https://docs.slack.dev/authentication/tokens .

Why these arguments:

- **`parse=none`.** chat.postMessage: "By default, URLs will be hyperlinked. Set parse to none to
  remove the hyperlinks." chat.update: `parse` "Defaults to client, unlike chat.postMessage", and
  the original value is overwritten. Both calls therefore send `parse=none` so stored text is not
  rewritten by link formatting.
- **`unfurl_links=false`, `unfurl_media=false`** so no previews are attached to test messages.
- **Escaping.** "Slack uses &, <, and > as control characters"; replace them with `&amp;`, `&lt;`,
  `&gt;`; "only the specific characters shown above will be decoded"
  (formatting-message-text page). The seeder escapes these three; the collector decodes exactly
  these three.
- **Single-message read-back.** The conversations.history page's text says to set `oldest` to the
  `ts`, but its example uses `latest=ts&inclusive=true&limit=1`. Because history returns "The most
  recent messages in the time range ... first", `oldest=ts` alone with `limit=1` returns the newest
  message, not the one asked for. The seeder sets both `oldest` and `latest` to the `ts` with
  `inclusive=true`, which selects exactly one message under either reading.

**Allow-list (PRD FR-REC-02).** The methods above are enforced in code: `slack.Endpoints()`
lists each Web API method with its role (collect, seed, verify) and its reference page. The verify
role may only call `conversations.history` and `conversations.replies` by GET. Every call is
checked against it before a token is requested; anything else (for example `chat.postMessage` from
the collector, or `conversations.history` by POST) fails with an allow-list error. File URLs are
checked twice: the host against `FileHosts`, then the role (the collector may only GET from a file
host, the seeder may only POST an upload). `TestEndpointAllowListStatic` fails the build when the
source names a method that is not on the list (`internal/provider/endpointscan`).

## 3. Scopes (least privilege) and tokens

Use **two tokens**, so the collector can never change evidence. Tokens come from an injected
`slack.TokenSource` (`Token(ctx) (string, error)`), are read just before each request, and are
never logged, stored in evidence or sent anywhere except the configured API host and the
allow-listed file hosts.

| Token | Type | Scopes | Why these | Source |
|---|---|---|---|---|
| Seeder | **User token** (`xoxp-`) of a dedicated test user | `chat:write`, `reactions:write`, `files:write`, `channels:read`, `channels:history`; `files:read` only if the share-lookup fallback is needed | One scope per method in §2. `channels:history` is for the read-back that captures server values. | method pages in §2 |
| Collector | **Bot token** (`xoxb-`) of the same internal app | `channels:history`, `files:read` | Read-only: history, replies and file download. No write scope. | conversations.history, conversations.replies, working-with-files |

Why a **user** token for seeding:

- chat.update: "Any message with a `bot_id` never shows the (edited) label". That statement is
  about the client's label, but whether `edited` is present in API results for bot messages is
  not stated (UNVERIFIED). A user's messages are the case the message event page documents
  ("If the message has been edited after posting, it will include an edited property").
- chat.update and chat.delete act only on messages the token's identity may change (bot token:
  only the bot's own messages; user token: what that user could delete). The seeder only edits and
  deletes its own messages.

Why a **bot** token for collecting: a bot token reads "Any conversation the relevant bot is a
member of" (conversations.history), so the bot must be **invited to the test channel**. It cannot
read any channel it has not joined. A user token would read "all public conversations", which is
wider than needed.

### Scope manifest and `SCOPE_EXCESS` (PRD FR-SEED-04)

The table above is declared in code as `slack.ScopeManifest()` (version
`slack-messages-scopes-2`; version 2 adds the verify role) and recorded in every run's manifest (`configuration.scopes`) and
configuration fingerprint (component `scopes`). `files:read` is declared for the seeder because
the allow-list lets it call `files.info` for the share lookup. `TestScopeManifestMatchesAllowList`
checks, method by method, that each role declares exactly the scopes its allow-listed methods need;
the verify role, which uses the collection token, declares exactly the collect role's scopes, and
the scope its methods need (`channels:history`) is among them.

| Role | Declared scopes | Identity | Source (all accessed 2026-12-15) |
|---|---|---|---|
| seed | `channels:history`, `channels:read`, `chat:write`, `files:read`, `files:write`, `reactions:write` | user token (`xoxp-`) of a dedicated test user | conversations.history, conversations.info, chat.postMessage, files.info, files.getUploadURLExternal, reactions.add pages (§2) |
| collect | `channels:history`, `files:read` | bot token (`xoxb-`), invited to the test channel | conversations.history; working-with-files |
| verify | `channels:history`, `files:read` | the collection bot token (`xoxb-`): the campaign verifies with the provider instance it collects with, so verification adds no token and no scope | conversations.history and conversations.replies "Scopes" (accessed 2026-12-16): `channels:history`. `files:read` is not used by verification; it is held by the shared collection token for file downloads and declared so the verify role's observed grant matches its declaration (no `SCOPE_EXCESS`). |

**How the grant is observed.** "a `x-oauth-scopes` HTTP header will be returned with every
response", listing the calling token's scopes, comma-separated in the example
(https://docs.slack.dev/authentication/installing-with-oauth, section "Appending scopes", accessed
2026-12-16). The connector records the header of the Web API calls each role made in the run's
process; a role that made no call (usually the seeder, which runs earlier) is not observed. File
host requests are not used. **UNVERIFIED** against a live workspace: that the header is sent on
every method for both token types.

`chat:write.public` is **not** requested: it is only needed to post in channels the app has not
joined (chat.postMessage). `channels:join`, `groups:*`, `im:*` and `mpim:*` are not requested:
private channels, DMs and group DMs are out of scope.

## 4. Canonical mapping

| Kind / field | Slack property | Mode | Reason |
|---|---|---|---|
| `chat.channel` | pre-provisioned public channel (`Provider.Channels[containerKey] = "C…"`) | — | Seeding checks it exists, is a channel, is public and is not archived; nothing about it is compared |
| `chat.message.text` | `text`, sent escaped, decoded on collection | exact, marker | Marker `[EM1-…]` appended to the text. At most 4,000 characters after escaping ("limit the text field to 4,000 characters") |
| `.author` | `user` | captured | "The user property is the ID of the user" (message event); set by the service from the token |
| `.postedAt` | `ts` (`"1512085950.000216"`) as an RFC 3339 time with microseconds | captured | Server-assigned; Slack documents no way to set it |
| message provider ID | `<channel ID>/<ts>` | — | `ts` is "the unique (per-channel) timestamp" |
| reply `parent` | `<channel ID>/<thread_ts>` | — | A reply has `thread_ts` ≠ `ts`; a parent has `thread_ts == ts` (retrieving-messages page) |
| `chat.reaction.emoji` | `reactions[].name` | exact, marker | Provider ID = the name (unique per message) |
| `.count` | `reactions[].count` | ignore | Depends on who else reacts; kept as evidence with `users` |
| `chat.file.name` | file `name` | exact, marker | Set from the upload `filename` |
| `.sha256`, `.size` | computed from the downloaded bytes | exact | Slack's own `size` is kept only as `reportedSize`; `mimetype` as `reportedMimetype`; `mode` as evidence |

Each collected message also keeps `subtype` (when present) as evidence. Captured fields come from a
**read-back** of each live message after all seeding steps, so they show the final server state. A
captured field the service did not return is left out of ground truth (never invented).

Observability: `editFlag=true` (the `edited` object), `editHistory=false` ("The original text of
the message is not available", message event page), `deletedVisible=false` ("The original message
will no longer return in history calls", message_deleted page). Order is not asserted
(`ordered=false`, `listOrder: unspecified`): history is newest first, replies are oldest first, and
"Fewer than the requested number of items may be returned", so page boundaries are not at
multiples of the limit. This turns off page-boundary analysis (COMP-005); every missing message is
still a COMP-001 finding.

## 5. Seeding: what is and is not possible

Supported:

- `createContainer` for `chat.channel` (checks a pre-provisioned channel; the Web API channel
  creation scope is not requested);
- `create` for a top-level message or a reply (`parent`), optionally with reaction children and at
  most one file child with inline `content` on a top-level message;
- `edit` of `text`; `delete`; `react` / `unreact`.

Posting is paced at one message-creating call per second (`PostInterval`, default 1 s): "no more
than one message per second per channel" (rate-limits page). The first top-level `ts` is recorded
in ground truth as the collection window start (`Meta["oldest.<container>"]`).

Rejected at seed time, before any request, with every problem listed (`UnsupportedError`):

- **Replies to replies** — Slack threads are one level deep (a reply's `ts` as `thread_ts` is not
  a documented way to nest).
- **Replies to a deleted message**, and **any operation after a delete**.
- **Text longer than 4,000 characters** after escaping (may be split into several messages).
- **More than one file per message**, **files on replies**, an empty file or a file without a name.
- **Editing a file-share message**, or editing any field other than `text`.
- **Deleting a thread parent that has replies** (what history returns afterwards is undocumented)
  and **deleting a file-share message** (whether the file is also removed is undocumented).
- **`restore`, `move`** and other actions — the Web API has no undelete or move for messages.
- **Setting `author` or `postedAt`** — server-assigned.

Write retries: 429 / `ratelimited` responses are retried (the request was refused, so it was not
applied — UNVERIFIED, §9); 5xx responses on POST are **not** retried, because a failed
non-idempotent write might have applied. Every attempt is written to the seed log with its capture.

`files.upload` is not used: the working-with-files guide uses the two-step
`files.getUploadURLExternal` → upload → `files.completeUploadExternal` flow. The upload POST goes to
the `upload_url` without a token, as in the documented example, and only if that URL is https (or
loopback in tests). `files.completeUploadExternal` "can only be called once" per upload, so it is
never retried after a 5xx.

## 6. Collection

- **Recipe.** Only `method: history` (or empty). `pageSize` is 1–999 ("Maximum of 999",
  conversations.history). One history listing per container, then one replies listing for every
  thread parent (`thread_ts == ts`).
- **Window.** `oldest=<first seeded ts>&inclusive=true` ("Only messages after this Unix timestamp
  will be included", `inclusive` includes the boundary). Recorded as `APIMeta.windowOldest.<key>`.
  Messages before the window are not collected; messages after it (from other users) are
  collected and reported as foreign items by the existing rules.
- **Paging.** `response_metadata.next_cursor` is sent back exactly as returned (URL-encoded by the
  client; cursors "typically end with =", sent as `%3D`). "An empty, null, or non-existent
  next_cursor ... indicates no further results" (pagination guide). The collector does not
  compare page sizes with the limit ("Avoid the temptation to check the size of results against
  the limit"). A cursor seen twice in one listing stops the run with an error ("pagination loop").
  `has_more=true` with no cursor is recorded in `APIMeta.hasMoreWithoutCursor`.
- **Page size recorded.** `Collection.PageSize` is the requested `limit`. Item counts of non-final
  pages go to `APIMeta.nonFinalPageItemCounts`, and `APIMeta.pageSizeDeviates` says whether any
  differed from the limit. A smaller page is documented behaviour, not a finding; for a
  non-Marketplace app it also shows the 15-item cap (§7).
- **Replies.** conversations.history does not include replies ("To retrieve a message from a
  thread, check out conversations.replies"); a reply returned by history anyway is skipped and
  counted in `APIMeta.historyRepliesSkipped`. In conversations.replies the parent ("the single
  message referenced by ts") is skipped on every page, and each reply gets
  `parent = <channel>/<thread_ts>`. A parent's `reply_count` that differs from the replies
  collected is recorded in `APIMeta.replyCountMismatch`.
- **Text.** The three documented entities are decoded (`APIMeta.textDecoding`). Nothing else is
  changed.
- **Edits.** A message with an `edited` object is collected as edited. The earlier text is not
  available from the API.
- **Deletions.** Deleted messages are not returned by history ("The original message will no
  longer return in history calls"), so they are expected absent. A recipe with
  `includeDeleted: true` or `includeHistory: true` is accepted but recorded in `APIMeta` as not
  available, with the quoted reason.
- **Reactions** become child items (`emoji`, with `count` and `users` as evidence).
- **Files** become child items. With `downloadContent: true` the collector downloads
  `url_private_download` (or `url_private`) with the collect token and hashes the bytes itself.
  Before sending the token it checks that the URL is https and that its host exactly matches an
  allowed file host (default `files.slack.com`). Redirects are not followed, so the token never
  goes to another host. Remote files (`mode: external` or `is_external`) are never downloaded —
  the token must not be sent to a third-party URL (working-with-files page) — and are recorded in
  `downloadSkipped`. A non-200 download is an error.
- **Retries.** HTTP 429, `ok:false` with `ratelimited`, HTTP 500/502/503/504 and `ok:false` with
  `service_unavailable` or `internal_error` are retried up to `MaxRetries` (default 5), waiting
  `Retry-After` seconds (rate-limits page: HTTP 429 with a `Retry-After` header, example 30), or
  exponential backoff from 1 s when the header is absent. A `Retry-After` above `MaxRetryAfter`
  (default 120 s) fails the run. Throttled and server-error counts go to the collection telemetry
  (XPORT-001). Any other `ok:false` error (for example `not_in_channel`, `missing_scope`,
  `invalid_cursor`, `invalid_auth`) fails the run with the error code.
- **Evidence kept.** Every response body (errors and throttled responses included) goes to the
  capture store; every request is a `RequestRecord` with path and query (never the token), status,
  timing and allow-listed response headers (`provider.SafeResponseHeaders`, which includes
  `x-slack-req-id` and `retry-after`). Request headers are never recorded. `warning` values are
  recorded in `APIMeta.warnings`. Responses larger than 64 MiB are an error.

## 7. Known limitations

`Limitations()` is **empty on purpose**. A `reconcile.Limitation` reclassifies every matching
finding as *expected*. For this recipe each documented caveat either does not fire a rule, or could
only be written as a limitation covering a whole rule for `chat.message`, which would hide real
drift. When a live workspace shows a caveat firing a rule, it will be added with a narrow scope.

| Caveat | Source | Why not a `Limitation` |
|---|---|---|
| Deleted messages are not returned by history | message_deleted event page | Already expected absent (`deletedVisible=false`); no rule fires. |
| Earlier text of edited messages is not available | message event page | Declared `editHistory=false`; no rule fires. |
| Free workspaces: `is_limited` and limited history visibility; data over 1 year deleted (research: 90-day visible history) | conversations.history (`is_limited`); docs/research/02-provider-apis.md [S13][S17] | A limitation would hide every missing message. Seed and collect run minutes apart, well inside any window. A stale fixture would be re-seeded, not excused. |
| Non-Marketplace (unlisted, distributed) apps created or newly installed after 2025-05-29: Tier 1 (1 request per minute) and at most 15 items per history/replies page | https://docs.slack.dev/changelog/2025/05/29/rate-limit-changes-for-non-marketplace-apps | Transport behaviour, not content. The small pages are recorded (`pageSizeDeviates`); retries follow `Retry-After`. Internal apps are not affected, which is why §8 asks for an internal app. Registered as cap `slack-history-non-marketplace` (§7b). |
| "Fewer than the requested number of items may be returned" | conversations.history; pagination guide | Handled by `listOrder: unspecified` (no COMP-005 claim) and recorded as evidence. |
| Reaction `users` "might not always contain all users" | reactions.get | `users` is not compared; `count` is ignored. |
| "Your message may mutate" (chat.postMessage response) | chat.postMessage | A real change to stored text is exactly the drift this test must detect (MEAN-001). Link formatting is avoided with `parse=none`. |
| Text over 4,000 characters may be split; over 40,000 truncated | chat.postMessage | The seeder refuses texts over 4,000 characters. |
| Invalid `limit` values "are currently magically adjusted" | pagination guide | The collector never sends a limit outside 1–999. |
| Cursors expire (`invalid_cursor`) | pagination guide | The listing fails with the error code; it is re-run, not excused. |

### 7a. Settle window and stability re-read (FR-SEED-02, FR-SEED-05)

**Implemented (2026-12-16)** in `internal/provider/slack/verify.go` (`provider.SeedVerifier`,
`provider.SeedSettler`). Plans of this connector pre-register `seedVerification:
read-back-by-provider-id`, `stabilityReRead: re-read-missed-by-provider-id` and the settle window
below (`plan.seedSettle`); the manifest and `collection.json` record them (METHODOLOGY §3a, §3b).

**Read path.** Slack has no "get one message by ID" method. After seeding and before collection,
each seeded message is read back by its provider ID (`<channel>/<ts>`) on the verify role with the
collection token:

- *Top-level message:* the conversations.history section "Retrieving a single message" shows
  `GET /api/conversations.history?channel=C123ABC456&latest=1476909142.000007&inclusive=true&limit=1`
  and says "The most recent messages in the time range are returned first"
  (https://docs.slack.dev/reference/methods/conversations.history, accessed 2026-12-16). As for the
  seeder's read-back (§2), both `oldest` and `latest` are set to the `ts` with `inclusive=true` and
  `limit=1`, which selects exactly that message under either reading of the recipe.
- *Threaded reply:* conversations.history does not return replies ("To retrieve a message from a
  thread, check out conversations.replies", same page). The reply is read with
  conversations.replies, passing **its own** `ts` (documented as "Unique identifier of either a
  thread's parent message or a message in the thread",
  https://docs.slack.dev/reference/methods/conversations.replies, accessed 2026-12-16), with
  `oldest=ts&inclusive=true` and the cursor followed until the reply is found (at most 100
  pages; a repeated cursor stops). Using the reply's own `ts` means a stability re-read of a
  missed reply needs no other ground-truth item.

Compared fields: `container` (the channel read), `kind` and `parent`. The parent comes from
`thread_ts`: "If they are equal, the message is a parent message"
(https://docs.slack.dev/messaging/retrieving-messages, accessed 2026-12-16), so only a `thread_ts`
different from `ts` names a parent (`<channel>/<thread_ts>`). A message is found only when a
returned message has exactly the requested `ts`. Rate-limited (`429` or `ratelimited`) and
unavailable (`5xx`, `service_unavailable`, `internal_error`) responses are retried like collection
requests; any other `ok:false` (for example `thread_not_found`, `channel_not_found`,
`not_in_channel`) is recorded as not found with the HTTP status and the raw response. The read is a
different path from the collector under test, which lists whole channel histories page by page.

**Deleted messages are not read.** "The original message will no longer return in history calls"
(https://docs.slack.dev/reference/events/message/message_deleted) and the catalogue declares
deleted messages not visible (`deletedVisible: false`). No read could prove such a message as
planted, so from rule set `rs-1.6.0` it is not required and is listed in
`results.seedCheck.notObservable` (METHODOLOGY §3a). Reactions and files are children of a
message, not seeded items of their own, so they are not read here; reconciliation tests them.

**Settle window: an EvidenceMesh choice, not a Slack statement.** 30 s window, first wait 1 s,
waits doubling to at most 8 s (`slack.SeedSettle`: `{30000, 1000, 8000, source}`). The
conversations.history and conversations.replies reference pages and the retrieving-messages guide
(all accessed 2026-12-16) say nothing about how soon a posted message can be read back.
**UNVERIFIED** that 30 s is enough on a live workspace. The window cannot produce a PASS or FAIL on
its own: a message still unreadable at the deadline is not proven and the run is
`SEED_INCOMPLETE`. Each round's reads are Tier 3 calls; the backoff keeps a 25-message fixture well
below that tier.

**Stability re-read.** After reconciliation, the messages of every COMP-001 finding not covered by
a limitation are read again the same way. Readable and as planted: the drift is confirmed. Not
readable: the run is `SEED_INCOMPLETE` with the label `tenant-instability-suspected`.

**Identity and scope.** The campaign verifies with the provider instance it collects with, so the
verify role uses the collection bot token: no token and no scope are added (§3). The bot must be
in the test channel, as for collection.

**UNVERIFIED for this read path** (check against a live workspace): what conversations.replies
returns for a reply `ts` (the page documents the argument, not the response shape for it; the
contract fake returns the parent first, then the replies from `oldest`); and the response for a
deleted or unknown reply `ts` (fake: `thread_not_found`, "Value for ts was missing or invalid."
in the method's error table). Any non-matching response counts as not found, never as found.

### 7b. Count caps (silent-cap probes, PRD F-FIX-04, FR-FIX-05)

Registry entries of type `cap` (`Caps()` in `catalogue.go`; generated table in
`docs/methodology/LIMITATIONS.md`). A cap reclassifies no finding: it states what a probe
collection must return, and its probe fixture seeds cap−1, cap and cap+1 items into separate
containers (`docs/architecture/FIXTURE_LANGUAGE.md` §5.1). **No probe has run against a live
tenant yet**; each row is as documented, not as observed.

| Cap ID | Request | Cap | Behaviour | Source (accessed 2026-12-15) | Probe | Status |
|---|---|---|---|---|---|---|
| `slack-history-limit` | `conversations.history`, `limit` | 999 | `page` | "Maximum of 999" — https://docs.slack.dev/reference/methods/conversations.history | `fixtures/probes/slack/slack-messages-cap-history-limit.yaml` (998 / 999 / 1,000), collected at `pageSize: 999` | Collector exists (`history`); needs three more pre-provisioned channels (`cap-n998`, `cap-n999`, `cap-n1000`) and about 3,000 `chat.postMessage` calls |
| `slack-history-non-marketplace` | `conversations.history` / `replies` per request | 15 | `page` | https://docs.slack.dev/changelog/2025/05/29/rate-limit-changes-for-non-marketplace-apps | `fixtures/probes/slack/slack-messages-cap-non-marketplace.yaml` (14 / 15 / 16), collected at `pageSize: 15` | Internal apps (ours) are exempt, so with them this checks paging at a 15-item page; it reaches the cap only with a non-Marketplace distributed app |

Since "Fewer than the requested number of items may be returned", a page cap probe checks the
total returned by the listing, never the size of a page. Not registered: the 4,000 / 40,000
character text limits (a size, not a count; the seeder refuses texts over 4,000 characters), and
`conversations.replies` (no documented maximum beyond its default of 1,000).

## 8. What needs the founder

1. **A Slack workspace used only for testing**, holding no real data. Research notes: a Free
   workspace (US$0, short visible-history horizon) is enough for this recipe; Pro is about
   US$8.75 per user per month billed monthly (docs/research/02-provider-apis.md, Slack rows).
   **Do not use a Slack developer sandbox**: the Developer Program Agreement bars using it to
   "monitor the availability, performance or functionality" without written consent
   (docs/legal/OPEN_QUESTIONS.md item 8).
2. **One internal Slack app** created for that workspace and **not distributed** (internal apps
   keep the normal rate tiers; §7). Add:
   - user token scopes: `chat:write`, `reactions:write`, `files:write`, `channels:read`,
     `channels:history` (and `files:read` only if the share-lookup fallback is ever needed);
   - bot token scopes: `channels:history`, `files:read`.
3. **A dedicated test user** (a separate member account, not the founder's own) who installs the
   app and so provides the user token used for seeding.
4. **One public channel** (for example `em-evidence-test`), with the test user and the app's bot
   both members (`/invite @<bot name>`). Put its ID (`C…`) in `Provider.Channels` under the
   fixture's container key (`test-channel`).
5. **Store both tokens in the secrets manager** and wire them through `slack.TokenSource` at start-up.
   Never put them in the repository, config files or logs. Rotate them if a log ever shows one.
6. Answers to the Slack terms questions (proposed for `docs/legal/OPEN_QUESTIONS.md`) before
   running scheduled monitoring.
7. After the first live run, work through §9 and update the fake and this page.

## 9. UNVERIFIED: check against a live workspace

Each item is also marked in code comments (`UNVERIFIED`). The contract fake follows the
conservative choice shown, and the seeder refuses plans that would depend on a guess.

1. HTTP status of `ok:false` responses (fake: 200). The provider decides on `ok`, not the status.
2. How Slack stores text sent with `&amp;`, `&lt;`, `&gt;` and `parse=none`, and that history
   returns the same entities (fake: stored and returned unchanged). `m-escaped` checks the round
   trip.
3. That line breaks in `text` are kept exactly (fake: kept). `m-multiline` checks it.
4. Emoji alias canonicalisation in reactions (for example `thumbsup` vs `+1`). The fixture uses
   names without aliases.
5. Whether `edited` appears in API results for messages posted with a bot token. The seeder uses a
   user token.
6. Whether the chat.postMessage response `message` carries `user` for a user token. The provider
   captures `author` from the read-back, not from this response.
7. The `ts` format "seconds.six digits" is shown in every example but not specified; how the
   fraction is assigned (fake: strictly increasing). Any other form gets no `postedAt`.
8. Whether conversations.replies returns the parent on every page or only the first, and whether
   it counts towards `limit` (fake: first page only, counted). The collector skips the parent on
   every page either way.
9. Whether `oldest`/`latest` filter the parent in conversations.replies (fake: they filter replies
   only).
10. Whether history returns `reply_count` / `latest_reply` on parents (fake: yes; used only for the
    `replyCountMismatch` evidence note).
11. What history returns after deleting a thread parent with replies (tombstone or nothing). The
    seeder refuses this step; the fake returns 500.
12. Whether chat.delete of a file-share message also deletes the file. Refused by the seeder.
13. chat.update behaviour on file-share messages. Refused by the seeder.
14. Whether one files.completeUploadExternal call with several files makes one message. Refused
    (one file per message).
15. Whether `shares` is filled in the files.completeUploadExternal response. The method page's
    example returns only `{id, title}`; the working-with-files guide shows full file objects with
    `shares`. The seeder uses `shares` when present and otherwise asks files.info (bounded retries).
16. The response to an upload whose length differs from `length` (fake: 400), and to an empty file
    (refused by the seeder).
17. That the upload URL needs no token (the documented example sends none; the provider sends none).
18. The `mimetype` Slack derives for an upload (fake: from the extension). Kept as evidence only.
19. The HTTP status of a file download with a missing or wrong token (fake: 403). Any non-200 is an
    error.
20. The response to `limit` above 999 (fake: capped). The provider never sends one.
21. Whether `has_more` is always consistent with `next_cursor` (fake: yes). The provider follows the
    cursor only; `has_more` without a cursor is recorded.
22. Whether a request refused with 429 / `ratelimited` was not applied (assumed, so writes are
    retried).
23. The error codes chat.postMessage returns for an unknown `thread_ts` and for a reply's `ts` as
    `thread_ts` (fake: `thread_not_found`, `cannot_reply_to_message`).
24. Whether a user token must belong to a channel member to post (fake: yes, `not_in_channel`).
25. The conversations.history page contradicts itself on reading a single message (§2); the
    read-back uses a form that works under both readings.
26. Whether `initial_comment` on files.completeUploadExternal is link-formatted (it has no `parse`
    argument). The fixture's file message has no URL.
27. Whether `Retry-After` is sent with the `ok:false` + `ratelimited` form (the rate-limits page
    documents it for HTTP 429). Backoff is used when it is absent.
28. Whether the `x-oauth-scopes` header is sent on every method for both user and bot tokens, and
    in which format (the example is comma-separated without spaces; commas and spaces are both
    accepted). Without it the role is recorded as not observed (§3, scope manifest).

## 10. How to run

```
GOTOOLCHAIN=local go test -race ./internal/provider/slack/...
```

No network access, workspace or tokens are needed: the tests run against `fakeslack_test.go` on
`127.0.0.1` (one listener for the API, one for files).

`TestTransportDefectSuite` runs the shared transport defect suite (`internal/faults`) through this
collector with a Slack-shaped `JSONShape` (items key `messages`, list = `GET …/conversations.history`,
cursor at `response_metadata.next_cursor`). `faults.JSONShape` reads the cursor only from a
top-level key, so the test wraps the faulty transport with two small adapters that move the
nested cursor to the top level and back. It covers: cursor removed (`x-truncate-pagination`, 22
instances), the first message of every page dropped (`x-drop-first-of-page`, 11), a cursor that
loops back (`x-cursor-repeat`, 1; the collector must stop with an error), and throttling with and
without `Retry-After` plus a server error (controls: only XPORT-001 may fire). Against the fake:
34/34 injected instances detected, 0/3 control false alarms. Once `faults.JSONShape` supports a
dotted cursor path, the adapters can be removed.
