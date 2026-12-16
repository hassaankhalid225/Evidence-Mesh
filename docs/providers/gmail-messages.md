# Google Workspace Gmail provider (`gmail`): Gmail API v1

_Status: built and tested against a contract fake only · 2026-12-15 · Code: `internal/provider/gmail`_

This provider seeds synthetic messages into one dedicated Google Workspace test mailbox and
collects them back. It uses only documented Gmail API v1 methods and the documented OAuth 2.0
service-account flow. **It has not run against a live Workspace tenant.** Every behaviour the
code relies on is cited below. Anything the documentation does not state is marked
**UNVERIFIED**. Those items are listed in [§9](#9-unverified-check-against-a-live-tenant), to be
checked once a tenant exists.

All sources were accessed **2026-12-15**. Reference pages live under
`https://developers.google.com/workspace/gmail/api/reference/rest/v1/` (shortened below to
`ref/`). The machine-readable Discovery document
`https://gmail.googleapis.com/$discovery/rest?version=v1` (revision `20261210`) was read for
parameter names, defaults, enums and per-method scopes. Every URL is also a `Doc*` constant in
`internal/provider/gmail/catalogue.go`.

## 1. What is tested

Fixture set `fixtures/gmail/gmail-messages-core.yaml` covers 24 messages in 6 user labels: 8
written by hand and 16 generated for page edges.

| Behaviour | How it is checked |
|---|---|
| Subject, text body, From, To and Date survive collection | `exact` subject/from/to/sentAt; body `normalized` with `text/v1` |
| Attachments are complete and unchanged | The collector downloads each attachment (`attachments.get`, or the raw RFC 2822 bytes) and computes SHA-256 and size itself |
| A threaded reply stays linked to its parent | `msg-reply` (`parent: msg-plain`, same subject): seeded with `threadId`, `In-Reply-To` and `References`; parent resolved from `In-Reply-To` within the same `threadId` |
| A trashed message | `delete` = `messages.trash`; expected **present with the TRASH label** when the recipe sets `includeDeleted` (it maps to `includeSpamTrash=true`), and expected **absent** otherwise |
| Trash then restore | `delete` then `restore` (`messages.untrash`) |
| Moving between labels keeps the ID | `move` = `messages.modify` (remove the source label, add the destination label) |
| Unicode subject (RFC 2047), several recipients, empty subject and body | dedicated items |
| Pagination edges | labels holding 2, 3, 4 and 7 messages, collected with `maxResults=3` |
| Server-assigned values are stable | `internalDate` (receivedAt), `threadId` and `labelIds` captured at seed time |

Offline tests (`go test -race ./internal/provider/gmail/...`, coverage **92.6%**) run seed →
collect → reconcile against the contract fake (`fakegmail_test.go`). They check:

- **Clean round trip:** PASS with 0 findings for both collection methods (`list` = format=full
  plus `attachments.get`; `list-raw` = format=raw parsed locally), with and without
  `includeDeleted`. With `list-raw`, the SHA-256 of each collected raw message equals the
  SHA-256 of the bytes that were inserted.
- **Injected provider faults are detected by the existing rules:**

  | Injected fault | Rules that fire |
  |---|---|
  | last message of each page dropped | COMP-001, COMP-005 |
  | body truncated | MEAN-001 |
  | attachments stripped | COMP-004 |
  | attachment corrupted | MEAN-004 |
  | Date shifted by one hour | TIME-001 |
  | user label lost | CAPT-001 (verdict WARN) |
  | thread broken | MEAN-006 |

- **Shared item defect suite** (`internal/faults`) on both methods: **100% detection (91/91
  injected instances), 0/15 control false alarms.**
- **Shared transport defect suite** with a Gmail shape (`messages` / `nextPageToken`): **18/18
  detected, 0/3 control false alarms.**
- **Rate limits:** 429, 403 `rateLimitExceeded` / `userRateLimitExceeded` and 5xx are retried
  with exponential backoff, or after `Retry-After` when it is sent.
  - A `Retry-After` above the limit fails the run. Retries are bounded.
  - 403 `dailyLimitExceeded` is not retried.
  - Seeding retries rate limits only.
- **`nextPageToken`** is sent back verbatim. The fake binds each token to its query and rejects
  any token it did not issue. A repeated token stops the run with an error.
- **Credentials:** the access token, the JWT assertion and the private key never appear in
  captures, request records, the seed log, ground truth or error text. The token is never sent to
  another origin or over plain http (loopback excepted, for tests).
- **Plan checks:** unsupported seeding plans are rejected before any request, and the error lists
  every problem.
- **Malformed and oversize responses** are reported as errors, never as data.

## 2. Endpoints used

`{u}` is the test mailbox's email address (impersonated, see §3a). The base URL is
`https://gmail.googleapis.com` (Discovery `rootUrl`). Every request carries
`Authorization: Bearer …`.

| Purpose | Request | Documentation |
|---|---|---|
| Create container label | `POST /gmail/v1/users/{u}/labels` `{name, labelListVisibility, messageListVisibility}` | ref/users.labels/create, ref/users.labels |
| Insert message | `POST /upload/gmail/v1/users/{u}/messages?uploadType=multipart&internalDateSource=receivedTime`, `multipart/related`: JSON metadata `{labelIds[, threadId]}` + `message/rfc822` | ref/users.messages/insert, guides/uploads, ref/InternalDateSource |
| Delete (seeding) | `POST …/messages/{id}/trash` | ref/users.messages/trash |
| Restore (seeding) | `POST …/messages/{id}/untrash` | ref/users.messages/untrash |
| Move (seeding) | `POST …/messages/{id}/modify` `{addLabelIds, removeLabelIds}` | ref/users.messages/modify |
| Seed read-back | `GET …/messages/{id}?format=full` (or `format=minimal` if insert returned no `threadId`) | ref/users.messages/get |
| Mailbox history position | `GET /gmail/v1/users/{u}/profile` (`historyId`) | ref/users/getProfile |
| Label totals (evidence only) | `GET …/labels/{id}` (`messagesTotal`) | ref/users.labels/get |
| List label | `GET …/messages?labelIds={label}&maxResults=P[&includeSpamTrash=true][&pageToken=…]` | ref/users.messages/list, guides/list-messages |
| Read message | `GET …/messages/{id}?format=full` or `?format=raw` | ref/users.messages/get |
| Seed verification and stability re-read (verify role, §7a) | `GET …/messages/{id}?format=minimal`, collection identity | ref/users.messages/get (accessed 2026-12-16) |
| Attachment bytes | `GET …/messages/{mid}/attachments/{attachmentId}` | ref/users.messages.attachments/get |
| Change history (optional) | `GET …/history?startHistoryId=…&maxResults=500[&pageToken=…]` | ref/users.history/list, guides/sync |

`messages.delete` ("Immediately and permanently deletes the specified message. This operation
cannot be undone. Prefer `messages.trash` instead.") and `messages.import` are **not** used.

Facts the code relies on (all from ref/ pages or Discovery):

- **insert** — "Directly inserts a message into only this user's mailbox similar to IMAP APPEND,
  bypassing most scanning and classification. Does not send a message."
  - Media upload accepts `message/*`, with a maximum size of 157286400 bytes.
  - `internalDateSource` is `receivedTime` or `dateHeader`; insert defaults to `receivedTime`.
    The provider sends `receivedTime` explicitly.
  - `deleted` defaults to false and is never set.
- **list**
  - `maxResults` "defaults to 100. The maximum allowed value for this field is 500."
  - `pageToken` / `nextPageToken`.
  - `resultSizeEstimate` is an "Estimated total number of results".
  - `includeSpamTrash`: "Include messages from SPAM and TRASH in the results", default false.
  - `labelIds`: "Only return messages with labels that match all of the specified label IDs".
  - Each listed message "contains only an `id` and a `threadId`".
- **list-messages guide** — messages are returned "in reverse chronological order (newest first)".
- **Message**
  - `id` is "The immutable ID of the message".
  - `internalDate` is epoch milliseconds and "determines ordering in the inbox".
  - `raw` is the full RFC 2822 message, base64url.
- **MessagePart** — `partId` is "The immutable ID of the message part".
  `body.attachmentId` is used with attachments.get. `body.size` is the byte count "encoding
  notwithstanding".
- **Threading** (threadId field and threads guide): a message joins a thread only if `threadId`
  is given, `References`/`In-Reply-To` follow RFC 2822, and "The Subject headers must match".
- **getProfile** — `historyId`, `messagesTotal`.
- **history.list**
  - Returns history "in chronological order".
  - `maxResults` is at most 500.
  - The start ID is "typically valid for at least a week". An invalid or outdated one returns
    HTTP 404, and the client "should perform a full sync" (sync guide).
- **Error body** — `{"error":{"errors":[{"domain","reason","message"}],"code","message"}}`
  (guides/handle-errors).
- **Multipart upload** — `multipart/related` with exactly two parts, metadata first, then the
  media (guides/uploads). That guide describes simple uploads as for "5 MB or less", so the
  seeder caps each message at 5 MiB.

**Allow-list (PRD FR-REC-02).** The table above is enforced in code: `gmail.Endpoints()` lists
each request with its role (collect, seed, verify, auth) and its reference page. The verify role
may only `GET …/messages/{id}`. Every request is checked
against it before a token is requested; anything else (for example a seeding write from the
collector, `messages.delete`, or `messages.import`) fails with an allow-list error.
`TestEndpointAllowListStatic` fails the build when the source builds a path that is not on the
list (`internal/provider/endpointscan`). The token request (`POST /token` on the token service) is
on the list too.

## 3. Scopes (least privilege) and domain-wide delegation

Use **two service accounts**, so the collector can never change evidence.

| Role | Scope | Why this one | Source |
|---|---|---|---|
| Seeder | `https://www.googleapis.com/auth/gmail.modify` | See note below | ref/ pages, guides/auth/scopes |
| Collector | `https://www.googleapis.com/auth/gmail.readonly` | "View your email messages and settings"; accepted by every method the collector calls | ref/ pages, guides/auth/scopes |

The seeder calls insert, labels.create, trash, untrash, modify, get and getProfile.
`gmail.modify` is the only scope on the scopes page accepted by all of them. Unlike
`https://mail.google.com/`, it "does not allow immediate, permanent deletion, bypassing the
trash". Classification: restricted.

- **Classifications** (https://developers.google.com/workspace/gmail/api/auth/scopes): `gmail.readonly`, `gmail.modify`,
  `gmail.insert`, `gmail.metadata` and `https://mail.google.com/` are **restricted**;
  `gmail.labels` is non-sensitive.
- **`gmail.insert` alone is not enough for the seeder.** It is accepted by insert and import
  only. The 2015 release note says it allows insert/import only, and `gmail.labels` allows label
  operations.
- **Narrower scopes in Discovery only.** The Discovery document also lists `gmail.messages`,
  `gmail.messages.readonly`, `gmail.labels.create` and `gmail.labels.readonly`. They are **not**
  on the scopes page, so whether they can be granted through domain-wide delegation is
  **UNVERIFIED**. They are not the default.
- **Quirk in the modify description.** It mentions a `gmail.modify.restricted` scope for
  admin-configured DWD; that scope does not appear in the scope list (**UNVERIFIED**, not used).

### Scope manifest and `SCOPE_EXCESS` (PRD FR-SEED-04)

The table above is declared in code as `gmail.ScopeManifest()` (version
`gmail-messages-scopes-2`, which adds the verify role; equal to `SeederScopes` and
`CollectorScopes`, and the verify role equal to `CollectorScopes`, a test enforces it) and
recorded in every run's manifest (`configuration.scopes`) and configuration fingerprint
(component `scopes`):

| Role | Declared scope | Identity | Source (accessed) |
|---|---|---|---|
| seed | `https://www.googleapis.com/auth/gmail.modify` | seeder service account, DWD, impersonating the test mailbox | https://developers.google.com/workspace/gmail/api/auth/scopes and the method pages in §2 (2026-12-15) |
| collect | `https://www.googleapis.com/auth/gmail.readonly` | collector service account, DWD, impersonating the test mailbox | same (2026-12-15) |
| verify | `https://www.googleapis.com/auth/gmail.readonly` | the collector service account: the campaign verifies with the provider instance it collects with, so verification adds no identity and no scope | https://developers.google.com/workspace/gmail/api/reference/rest/v1/users.messages/get "Authorization scopes" (2026-12-16): `mail.google.com`, `gmail.modify`, `gmail.readonly`, `gmail.metadata`. `gmail.metadata` would suffice for `format=minimal` but would need a third service account; reusing the collector's scope adds nothing. |

**How the grant is observed.** The campaign collects with the collector's `gmail.Provider`, so its
token source is the collection identity. `ServiceAccount` keeps the `scope` field of the last token
response and the run records it as the grant of the `collect` and `verify` roles (the same
identity does both). The service-account page shows
`scope` in its example response but does not describe it
(https://developers.google.com/identity/protocols/oauth2/service-account, accessed 2026-12-16);
RFC 6749 §5.1 defines it as "The scope of the access token", optional "if identical to the scope
requested by the client" (https://www.rfc-editor.org/rfc/rfc6749#section-5.1). When the field is
absent the requested scopes are recorded, with that source. **UNVERIFIED:** whether Google ever
lists scopes delegated to the service account beyond those requested. So `SCOPE_EXCESS` appears
when the identity is configured to request more than it declares; a broader DWD grant that is not
requested may not be visible. The seeder's grant is not recorded by a run (seeding happens
earlier, with another identity).

## 3a. Authentication: service account, domain-wide delegation, JWT bearer grant

`gmail.ServiceAccount` is the `TokenSource`. No Google SDK is used. Sources:
https://developers.google.com/identity/protocols/oauth2/service-account and
https://docs.cloud.google.com/iam/docs/keys-create-delete.

| What | Value | Source |
|---|---|---|
| Token request | `POST https://oauth2.googleapis.com/token`, form-encoded `grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer&assertion=<JWT>` (RFC 7523) | service-account page |
| JWT header | `{"alg":"RS256","typ":"JWT"}`; RS256 is the only supported algorithm; `kid` (key ID) optional | service-account page |
| JWT claims | `iss` = service-account email, `scope` = space-delimited scopes, `aud` = `https://oauth2.googleapis.com/token` (always), `iat`, `exp` ≤ `iat` + 1 h, `sub` = the impersonated user's email (DWD) | service-account page |
| Encoding | base64url without padding; signature SHA256withRSA (RSASSA-PKCS1-v1_5) | service-account page |
| Response | `access_token`, `scope`, `token_type` `Bearer`, `expires_in` (3600 in the example) | service-account page |
| Errors | e.g. `unauthorized_client`, `access_denied`, `admin_policy_enforced`, `invalid_client`, `deleted_client`, `invalid_grant`, `invalid_scope`, `disabled_client`, `org_internal` | service-account page |
| JSON key file | `type` `service_account`, `project_id`, `private_key_id`, `private_key`, `client_email`, `client_id`, `token_uri`, …; RSA 2048-bit by default | IAM keys page |

How the token source behaves:

- **Caching.** The token is cached and renewed 5 minutes before `expires_in` runs out.
  `Invalidate` drops it.
- **Assertions.** Each refresh signs a new 1-hour assertion through a `crypto.Signer`, so the key
  can live in a KMS or HSM.
- **Key checks.** The key must be RSA of at least 2048 bits.
- **Key-file parsing.** `ParseServiceAccountKey` accepts only an unencrypted PKCS #8 RSA key in a
  `service_account` JSON key file whose `token_uri` is Google's.
- **No secrets in output.** Errors carry the OAuth `error` code and the first line of
  `error_description` (clipped). The assertion, the token and the key never appear in errors,
  logs or evidence.

**Security caveat (documented).** DWD gives the service account "the authority to make API calls
as users in your Workspace domain". The page warns that "Because this feature allows access to
user data without their direct consent, it is critical to follow security best practices" and
"Only grant the necessary OAuth scopes". Whether a DWD grant can be restricted to one mailbox or
organizational unit is **not stated** (UNVERIFIED). The recommendation is therefore a **dedicated
Workspace tenant that holds only the test mailbox** (§8).

**Key handling (documented).** The IAM keys page calls service-account keys a security risk and
less preferred than alternatives such as Workload Identity Federation. It says to store keys
securely and rotate them, and notes that organisation policy can block key creation.

- Keys are never in the repository, fixtures or logs. Tests generate keys at run time.
- Keyless signing (IAM Credentials `signJwt`) would avoid exported keys. It is not implemented,
  and whether it is acceptable for DWD is an open question (§8).

## 4. Canonical mapping

| Kind / field | Gmail source | Mode | Reason |
|---|---|---|---|
| `mail.label` | user label | — | Name `EM <fixture-hash-8> <name>[ <LabelSuffix>]` so repeated runs do not collide; `/` is refused because Gmail uses it for nesting (UNVERIFIED) |
| `mail.message.messageId` | `Message-ID` header `<EM1-xxxxxxxx-key@evidencemesh.invalid>` | exact, **marker** | The marker lives here, not in the subject, so a reply's subject can equal its parent's |
| `.subject` | `Subject` (RFC 2047 encoded when not plain ASCII) | exact | |
| `.body` | `text/plain; charset=utf-8` part | normalized `text/v1` | Sent base64-encoded |
| `.from` | `From` | exact | Settable with insert (a header in the inserted message) |
| `.to` | `To` | exact (ordered list) | |
| `.sentAt` | `Date` | exact (whole seconds) | Settable: it is a header |
| `.receivedAt` | `internalDate` | captured | Server value; with `internalDateSource=receivedTime` it is the insert time |
| `.threadId` | `threadId` | captured | |
| `.labelIds` | `labelIds` (sorted) | captured | System labels (e.g. `SENT`) are assigned by Gmail |
| `mail.attachment.name` | part `filename` | exact, marker | |
| `.contentType` | part `mimeType` | exact | |
| `.sha256`, `.size` | computed from received bytes | exact | `body.size` is kept only as `reportedSize` |

- **Captured values.** These come from a read-back `format=full` GET of every message, trashed
  ones included, after all seeding steps.
- **Child ID.** An attachment's ProviderID is its `partId` (documented immutable). The
  `list-raw` method uses `raw:<MIME path>`.
- **Observability:** `editFlag=false`, `editHistory=false`, `deletedVisible=true`. Trash is
  visible with `includeSpamTrash`.
- **Order:** `listOrder: creation-desc` (documented newest first), with `ordered=false`. This
  turns on page-boundary analysis (COMP-005) but not strict sequence checks.

## 5. Seeding: what is and is not possible

Supported:

- `createContainer` (`mail.label`).
- `create` (`mail.message`, with any number of inline attachments, total message ≤ 5 MiB).
- Replies (`parent`, same subject, parent not trashed).
- `delete` (trash), `restore` (untrash) and `move` (label swap).

Rejected at seed time, before any request, with every problem listed (`UnsupportedError`):

- **`edit`.** Gmail messages are immutable. There is no update method for content.
- **Permanent deletion.** It is never done; `messages.delete` "cannot be undone".
- **Field problems:**
  - setting `receivedAt`, `threadId` or `labelIds` (server-assigned);
  - a `messageId` that is not the marker form;
  - a missing `from` or `sentAt`;
  - an address that is not a bare ASCII address;
  - fractional-second `sentAt`;
  - a subject with control characters or invalid UTF-8.
- **Attachment problems:** names that are not printable ASCII (RFC 2231 encoding is not
  implemented); media types with parameters.
- **Lifecycle problems:** any operation on a trashed message other than `restore`; a live reply
  whose parent ends up trashed.
- **Messages over 5 MiB.** These would need resumable upload, which is not implemented.

Seed metadata records the discovery revision, the insert method and `historyIdAfterSeed`. The
SHA-256 of every inserted RFC 2822 message (`seededRawSha256`) goes to the capture store.

## 6. Collection

- **Paging.**
  - **First request.** `labelIds={label}&maxResults=P`, where P is the recipe `pageSize`. The
    recipe must use 1..500, the documented range.
  - **Next pages.** Each later request repeats the query with `pageToken` set to the previous
    `nextPageToken`, sent verbatim and never parsed.
  - **Loops.** A token that repeats stops the run with an error.
  - **Size estimate.** `resultSizeEstimate` is recorded (`APIMeta.resultSizeEstimate.<label>`)
    but never used as a total, because it is an estimate.
- **Page size recorded.**
  - `maxResults` is a maximum, so the requested value is used for page-boundary analysis.
  - Observed non-final page counts are recorded in `APIMeta.nonFinalPageItemCounts` and
    `APIMeta.pageSizeDeviates`.
- **Order.** "Reverse chronological order (newest first)" (list guide). `internalDate`
  "determines ordering in the inbox". Ties within the same millisecond are UNVERIFIED.
- **Totals.**
  - `labels.get` `messagesTotal` is recorded as `APIMeta.labelMessagesTotal.<label>`.
  - It is **not** a reported total for COMP-006, because whether it counts messages in TRASH or
    SPAM is not documented.
- **Trash.**
  - With `includeDeleted`, `includeSpamTrash=true` is sent and trashed messages are expected
    present.
  - Without it, they are expected absent.
  - Gmail Help says messages in Trash are deleted after 30 days (https://support.google.com/mail/answer/7401).
    Runs must therefore collect within that window, which a seed-then-collect cycle does.
- **Formats.**
  - **`list`**: `format=full`. Text from the decoded `text/plain` part. Attachments via
    `attachments.get` when `downloadContent` is set; without it, sizes and hashes are reported
    missing (FIELD-001), never invented.
  - **`list-raw`**: `format=raw`. The RFC 2822 bytes are hashed (`rawSha256`) and parsed locally.
    The MIME depth is limited to 16.
- **Dual-path runs** (PRD F-REC-04, FR-REC-05; ADR-0017, rule set `rs-1.5.0`). `list` and
  `list-raw` are two documented reads of the same messages (`messages.get` with `format=full` and
  `format=raw`, above), so one run can pre-register `list` as path A and `list-raw` as path B
  (`plan.pathB`, same labels, `includeDeleted` and page size). Each path is reconciled against the
  same ground truth, and the two are compared with each other (XPATH-001, XPATH-002). Tested only
  against the contract fake (`internal/provider/gmail/dualpath_test.go`: both paths agree; a
  `format=full` regression that drops attachment parts fails path A and gives one XPATH-001 per
  attachment, while path B passes). Whether the live service returns the same messages and values
  through both formats is UNVERIFIED (§9, item 20). `emctl demo --path-b` drives only the
  simulator today.
- **Threads.** A reply's parent is resolved from `In-Reply-To` against a collected `Message-ID`
  in the same `threadId`. A broken thread surfaces as MEAN-006.
- **History (optional, `includeHistory`).**
  - `history.list` from `historyIdAfterSeed` counts change records since seeding. The count is
    recorded as evidence (`APIMeta.history`); it is not a verdict input.
  - A 404 is recorded as "full sync required", not as a failure.
- **Edit history.** None: Gmail exposes no edit or version history for message content.
- **Quotas** (guides/quotas, units effective 2026-05-01):
  - Limits are 1,200,000 units per minute per project and 6,000 per minute per user per project.
  - Unit costs: list 5, get 20, get with `format=full`/`raw` 60, attachments.get 20, insert 25,
    trash 20, untrash 5, modify 5, labels.create 5, labels.get 1, getProfile 1, history.list 2.
  - A full collect of this fixture is about 1,600 units; seeding is about 2,100 units.
  - Requests are sequential (429 is also documented for too many concurrent requests).
- **Retries.**
  - **When:** 429, 403 with reason `rateLimitExceeded` or `userRateLimitExceeded`, and 5xx.
    Up to `MaxRetries` (default 5).
  - **How long:** `Retry-After` seconds when present (UNVERIFIED that Gmail sends it). Otherwise
    exponential backoff of 1, 2, 4 … s, capped at 32 s. The documentation describes 1, 2, 4 s and
    `min(2^n + random_ms, max)`; jitter is left out so test results are deterministic.
  - **Limits:** a `Retry-After` above `MaxRetryAfter` (120 s) fails the run.
    `dailyLimitExceeded` and other 403s are not retried.
  - **Seeding** retries only rate-limit responses, because a failed POST might have applied.
- **Evidence kept.**
  - Every response body goes to the capture store.
  - Every request is a `RequestRecord` with path and query, status and timing.
  - Response headers are allow-listed (`provider.SafeResponseHeaders`); request headers are never
    recorded.

## 7. Known limitations

`Limitations()` is **empty on purpose**. A limitation reclassifies a whole rule for a kind, so it
is only added for documented behaviour that the recipe cannot avoid. Every caveat found so far is
avoided instead:

| Caveat | Source | Why not a `Limitation` |
|---|---|---|
| Trash is deleted after 30 days | https://support.google.com/mail/answer/7401 | A COMP-001 limitation would hide every missing message; runs collect well within 30 days |
| `messagesTotal` semantics for TRASH/SPAM undocumented | ref/users.labels | Not used for COMP-006 |
| `resultSizeEstimate` is an estimate | ref/users.messages/list | Recorded only |
| Message IDs | ref/users.messages (`id` "immutable") | Nothing to declare for ID-001 |
| Thread labels are the union of their messages' labels | guides/labels | Labels are captured per message, not per thread |
| History start IDs expire ("typically valid for at least a week") | ref/users.history/list, guides/sync | Only used for evidence; 404 recorded |
| Insert bypasses "most scanning and classification" | ref/users.messages/insert | Seeded mail is not a perfect stand-in for delivered mail; this is noted in validation evidence, not hidden |
| `SENT` is added when the inserted From is the mailbox user | guides/labels | `labelIds` is captured, so it is part of ground truth |

### 7a. Settle window and stability re-read (FR-SEED-02, FR-SEED-05)

**Implemented (2026-12-16)** in `internal/provider/gmail/verify.go` (`provider.SeedVerifier`,
`provider.SeedSettler`). Plans of this connector pre-register `seedVerification:
read-back-by-provider-id`, `stabilityReRead: re-read-missed-by-provider-id` and the settle window
below (`plan.seedSettle`); the manifest and `collection.json` record them (METHODOLOGY §3a, §3b).

**Read path.** After seeding and before collection, every seeded message is read back by the ID
insert returned, on the verify role with the collection identity:
`GET https://gmail.googleapis.com/gmail/v1/users/{userId}/messages/{id}?format=minimal`
(https://developers.google.com/workspace/gmail/api/reference/rest/v1/users.messages/get, accessed
2026-12-16). `minimal` "Returns only email message ID and labels; does not return the email
headers, body, or payload" (Format enum on the same page). It is a different read path from the
collector under test, which lists a label page by page. Compared fields:

- `container`: the fixture label the message carries. The seeder creates one user label per
  container and inserts each message with exactly that label; system labels (`INBOX`, `SENT`,
  `TRASH`, …) are not containers. Several fixture labels are reported sorted and comma-joined, so
  they match no single container (a mismatch); no fixture label reads as an empty container.
- `deleted`: the `TRASH` label is present (§1: a trashed message is expected with the TRASH label).
  The catalogue declares trashed messages visible (`deletedVisible: true`), so trashed seeds are
  read and their deleted state is compared.
- `kind`.

The thread parent is **not** compared: `format=minimal` returns no headers, and the parent link is
`In-Reply-To`, not a property of the message resource. A message is found only when the response
is HTTP 200 with the same `id`. 429, 403 `rateLimitExceeded`/`userRateLimitExceeded` and 500, 502,
503, 504 are retried like collection requests (guides/handle-errors); any other status once
retries are used up is recorded as not found with its status and raw response.

**Settle window: an EvidenceMesh choice, not a Google statement.** 30 s window, first wait 1 s,
waits doubling to at most 8 s (`gmail.SeedSettle`: `{30000, 1000, 8000, source}`). The
messages.get and messages.insert reference pages (both accessed 2026-12-16) say nothing about how
soon an inserted message can be read back. **UNVERIFIED** that 30 s is enough on a live mailbox.
The window cannot produce a PASS or FAIL on its own: a message still unreadable at the deadline is
not proven and the run is `SEED_INCOMPLETE`.

**Stability re-read.** After reconciliation, the messages of every COMP-001 finding not covered by
a limitation are read again the same way. Readable and as planted: the drift is confirmed. Not
readable: the run is `SEED_INCOMPLETE` with the label `tenant-instability-suspected`.

**Identity and scope.** The campaign verifies with the provider instance it collects with, so
verification uses the collector service account and `gmail.readonly`; no identity and no scope are
added (§3).

**UNVERIFIED for this read path** (check against a live mailbox): whether trashing keeps a
message's user labels (the trash page says only "Moves the specified message to the trash",
https://developers.google.com/workspace/gmail/api/reference/rest/v1/users.messages/trash, accessed
2026-12-16; the fake keeps them). If it does not, a trashed seed reads back without its container
and the run is `SEED_INCOMPLETE`, never PASS. Also the status `messages.get` returns for an unknown
or permanently deleted ID (not documented; fake: 404 `notFound`); any non-200 counts as not found.

### 7b. Count caps (silent-cap probes, PRD F-FIX-04, FR-FIX-05)

Registry entries of type `cap` (`Caps()` in `catalogue.go`; generated table in
`docs/methodology/LIMITATIONS.md`). A cap reclassifies no finding: it states what a probe
collection must return, and its probe fixture seeds cap−1, cap and cap+1 items into separate
containers (`docs/architecture/FIXTURE_LANGUAGE.md` §5.1). **No probe has run against a live
tenant yet**; each row is as documented, not as observed.

| Cap ID | Request | Cap | Behaviour | Source (accessed 2026-12-15) | Probe | Status |
|---|---|---|---|---|---|---|
| `gmail-messages-list-max-results` | `users.messages.list`, `maxResults` | 500 | `page` | "The maximum allowed value for this field is 500." — https://developers.google.com/workspace/gmail/api/reference/rest/v1/users.messages/list | `fixtures/probes/gmail/gmail-messages-cap-list.yaml` (499 / 500 / 501), collected at `pageSize: 500` | Collector exists (`list`); needs a live mailbox. Behaviour of `maxResults` > 500 UNVERIFIED (§9 item 10) |

`history.list` (`maxResults` at most 500) is not a listing of messages and has no probe. Not
registered (no kind catalogue yet): Drive `revisions.list` "might be incomplete … Older revisions
might be omitted", Drive `files.export` 10 MB, Vault limits (research [G2], [G3], [G8]).

## 8. What needs the founder

1. **A Google Workspace tenant used only for testing**, with one licensed test user mailbox that
   holds no real data. DWD reach cannot be shown to be limited to one mailbox (§3a), so the tenant
   itself is the isolation boundary.
2. **A Google Cloud project** in that organisation with the **Gmail API enabled**.
3. **Two service accounts**, `em-gmail-seeder` and `em-gmail-collector`. Note each one's OAuth 2
   **client ID** (unique ID).
4. **Keys.** Create one JSON key per service account and store it only in the secrets manager.
   - Hand it to `gmail.ParseServiceAccountKey` at start-up, or give `gmail.ServiceAccount` a
     `crypto.Signer` backed by Cloud KMS or an HSM.
   - Rotate the keys. If organisation policy blocks key creation, decide whether to allow it for
     this project only or to fund keyless signing (open question).
5. **Domain-wide delegation** in the Admin console (super administrator):
   - Go to **Security → Access and data control → API controls → Manage Domain Wide Delegation
     → Add new**.
   - Seeder client ID: `https://www.googleapis.com/auth/gmail.modify`.
   - Collector client ID: `https://www.googleapis.com/auth/gmail.readonly`.
   - Click **Authorize**. The page says the change can take from a few minutes up to 24 hours.
6. **Smoke test.** Run a seed and a collect against the tenant, then work through every §9 item.
7. **Legal and ToS sign-off** on the restricted-scope, DWD and Workspace terms questions logged in
   `docs/legal/OPEN_QUESTIONS.md`.

## 9. UNVERIFIED: check against a live tenant

Each item is also marked `UNVERIFIED` or `GUESS` in code. The contract fake follows the
conservative choice shown in parentheses.

1. The fields in the insert response ("an instance of Message"). (Fake: id, threadId, labelIds.
   The seeder reads `threadId` with `format=minimal` if it is missing; this path is tested.)
2. That the raw message is returned byte-identical to what was inserted
   (`rawSha256 == seededRawSha256`). (Fake: stored verbatim.)
3. Whether `format=raw` responses include `labelIds` and `internalDate`. (Fake: yes. The
   collector does not depend on it for verdict fields other than captured ones.)
4. Whether Gmail decodes RFC 2047 encoded words in `format=full` headers. (The collector decodes
   them itself; raw values are kept if decoding fails.)
5. Whether `Message-ID` is preserved on insert. If Gmail rewrites it, marker matching breaks and
   every message would show as missing, so the first live run will show this immediately.
6. `partId` numbering and whether `attachmentId` is stable across reads. (Fake: regenerated on
   every read; the collector never stores it as an identity.)
7. Whether trashing removes user labels. (Fake: kept, so trashed messages are still listed under
   their label with `includeSpamTrash`.)
8. Whether `labels.get` `messagesTotal` counts TRASH or SPAM messages.
9. Ordering ties for equal `internalDate`. (Fake: insertion order among ties. Only matters for COMP-005.)
10. Behaviour for `maxResults` > 500 (the provider never sends it), and for a forged or
    cross-query `pageToken`.
11. Error reasons for 400/404/409. Whether `Retry-After` is sent on 429/403, and in what format.
12. Whether insert auto-adds labels other than `SENT` (for example `INBOX` or `UNREAD`; the 2015
    release note says import does not).
13. What happens when the threading criteria fail (a new thread is expected).
14. The token endpoint's error JSON shape. Whether `expires_in` is ever a string (both are
    accepted).
15. The PEM encoding of `private_key` in JSON keys. (PKCS #8 "PRIVATE KEY" is expected and the
    only form accepted.)
16. Whether Discovery-only narrow scopes (`gmail.messages.readonly`, `gmail.labels.create`, …)
    work through DWD. What `gmail.modify.restricted` in the modify description refers to.
17. Whether label names containing `/` create nested labels (refused anyway). Whether non-ASCII
    attachment filenames and control characters in subjects round-trip (refused anyway).
18. Whether a DWD grant can be limited to one user or organizational unit.
19. Whether the token response's `scope` ever lists scopes delegated to the service account beyond
    those requested (§3, scope manifest). If not, a broader unrequested DWD grant is invisible to
    `SCOPE_EXCESS`.
20. Whether `format=full` and `format=raw` return the same messages and the same values for every
    compared field (dual-path runs, §6). (Fake: yes, unless a fault is injected into one format.)
    A first live dual-path run will show any difference as XPATH findings.

## 10. How to run

```
GOTOOLCHAIN=local go test -race ./internal/provider/gmail/...
```

No network access, tenant or credentials are needed. The tests run against `fakegmail_test.go`
on `127.0.0.1`, and RSA keys are generated at run time.

`TestTransportDefectSuite` runs the shared transport defect suite (`internal/faults`) with a Gmail
shape: items in `messages`, cursor in `nextPageToken`, list = `GET …/messages`. It covers:

- `nextPageToken` removed;
- the first message of every page dropped;
- a token that repeats (the collector must stop with an error);
- throttling and server-error controls (only XPORT-001 may fire).

Against the fake: 18/18 injected instances detected, 0/3 control false alarms.
