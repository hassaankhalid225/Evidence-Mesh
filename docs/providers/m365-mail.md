# Microsoft 365 mail provider (`m365`): Exchange Online through Microsoft Graph v1.0

_Status: built and tested against a contract fake only · 2026-12-15 · Code: `internal/provider/m365`_

This provider seeds synthetic mail into a dedicated test mailbox and collects it back, using only
documented Microsoft Graph v1.0 endpoints. **It has not run against a live tenant.** Every
behaviour the code relies on is cited below. Anything the documentation does not state is marked
**UNVERIFIED** and listed in [§9](#9-unverified-check-against-a-live-tenant) for checking once a
tenant exists.

All sources were accessed **2026-12-15**. Links use `learn.microsoft.com/graph/...` (the
`/en-us/` locale form resolves to the same pages).

## 1. What is tested

Fixture set `fixtures/m365/m365-mail-core.yaml` (22 messages in 6 folders) covers:

| Behaviour | How it is checked |
|---|---|
| Message subject, text body and To recipients survive collection | `exact` subject and recipients; body `normalized` with `html-text/v1` |
| Attachments are complete and unchanged | Collector downloads each file attachment's raw bytes and computes SHA-256 and size itself |
| A draft edited after creation is collected in its final state | `edit` op (PATCH while the message is a draft) |
| A deleted message does not appear in its folder | `delete` op; deleted items are expected **absent** (see §6) |
| A moved message is collected from the destination folder, with the same ID | `move` op with immutable IDs |
| Empty subject and empty body | `msg-empty-body` |
| Pagination edges | page-edge folders holding 2, 3, 4 and 7 messages, collected with `$top=3` |
| Server-assigned values are stable | `receivedDateTime`, `sentDateTime`, `from`, `internetMessageId`, `isDraft` captured at seed time |

Offline tests (`go test -race ./internal/provider/m365/...`) run seed → collect → reconcile
against the contract fake (`fakegraph_test.go`) and check:

- clean round trip: **PASS with 0 findings**, with and without attachment download;
- injected provider faults are detected by the existing rules: last item of each page dropped
  (COMP-001, COMP-006; COMP-005 deliberately not claimed, see §9 item 8), body truncated
  (MEAN-001), attachments stripped (COMP-004);
- the provider-neutral item defect suite (`internal/faults`) detects 100% of applicable defects on
  an m365 collection, with 0 control false alarms;
- 429 and 503 responses are retried after the `Retry-After` delay (exponential backoff when the
  header is missing); a `Retry-After` above the limit fails the run instead of waiting; retries
  are bounded;
- `@odata.nextLink` is followed verbatim (the fake rejects any `$skip` it did not issue);
- the bearer token never appears in captures, request records, the seed log or ground truth, and
  is never sent to a host other than the configured Graph origin;
- unsupported seeding plans are rejected before any request, listing every problem.

## 2. Endpoints used

`{u}` is the test mailbox's user ID or userPrincipalName. Every request carries
`Authorization: Bearer …` and `Prefer: IdType="ImmutableId"`; message reads also carry
`Prefer: outlook.body-content-type="text"`.

| Purpose | Request | Expected result | Documentation |
|---|---|---|---|
| Create test folder | `POST /users/{u}/mailFolders` `{displayName}` | 201 mailFolder | https://learn.microsoft.com/graph/api/user-post-mailfolders?view=graph-rest-1.0 |
| Create message (draft) in folder | `POST /users/{u}/mailFolders/{id}/messages` `{subject, body:{contentType:"text",content}, toRecipients}` | 201 message (doc example shows 200; both accepted) | https://learn.microsoft.com/graph/api/mailfolder-post-messages?view=graph-rest-1.0 |
| Add file attachment | `POST /users/{u}/messages/{id}/attachments` `{"@odata.type":"#microsoft.graph.fileAttachment", name, contentType, contentBytes}` | 201 attachment; "under 3 MB" | https://learn.microsoft.com/graph/api/message-post-attachments?view=graph-rest-1.0 , https://learn.microsoft.com/graph/api/resources/fileattachment?view=graph-rest-1.0 |
| Edit draft | `PATCH /users/{u}/messages/{id}` | 200 message; subject/body/toRecipients "Updatable only if isDraft = true" | https://learn.microsoft.com/graph/api/message-update?view=graph-rest-1.0 |
| Delete | `DELETE /users/{u}/messages/{id}` | 204 | https://learn.microsoft.com/graph/api/message-delete?view=graph-rest-1.0 |
| Move | `POST /users/{u}/messages/{id}/move` `{destinationId}` | 201 message | https://learn.microsoft.com/graph/api/message-move?view=graph-rest-1.0 |
| Seed read-back | `GET /users/{u}/messages/{id}?$select=…` | 200 message | https://learn.microsoft.com/graph/api/message-get?view=graph-rest-1.0 |
| Seed verification and stability re-read (verify role, §7a) | `GET /users/{u}/messages/{id}?$select=id,parentFolderId` | 200 message ("If successful, this method returns a 200 OK response code and message object") | https://learn.microsoft.com/graph/api/message-get?view=graph-rest-1.0 (accessed 2026-12-16) |
| Folder item count | `GET /users/{u}/mailFolders/{id}?$select=id,displayName,totalItemCount` | 200 mailFolder | https://learn.microsoft.com/graph/api/mailfolder-get?view=graph-rest-1.0 |
| List messages | `GET /users/{u}/mailFolders/{id}/messages?$top=P&$select=…`, then each `@odata.nextLink` verbatim | 200 `{value, @odata.nextLink}` | https://learn.microsoft.com/graph/api/mailfolder-list-messages?view=graph-rest-1.0 , https://learn.microsoft.com/graph/api/user-list-messages?view=graph-rest-1.0 , https://learn.microsoft.com/graph/paging |
| List attachments | `GET /users/{u}/messages/{id}/attachments` | 200 `{value}` (file attachments include `contentBytes`) | https://learn.microsoft.com/graph/api/message-list-attachments?view=graph-rest-1.0 |
| Attachment raw bytes | `GET /users/{u}/messages/{id}/attachments/{id}/$value` | 200 raw bytes | https://learn.microsoft.com/graph/api/attachment-get?view=graph-rest-1.0 |

Supporting pages: message resource https://learn.microsoft.com/graph/api/resources/message?view=graph-rest-1.0 ;
mailFolder resource https://learn.microsoft.com/graph/api/resources/mailfolder?view=graph-rest-1.0 ;
immutable IDs https://learn.microsoft.com/graph/outlook-immutable-id ;
body format https://learn.microsoft.com/graph/outlook-create-send-messages ;
errors https://learn.microsoft.com/graph/errors ; throttling https://learn.microsoft.com/graph/throttling .

`$select` lists only properties documented on the message resource: `id, subject, body, from,
toRecipients, sentDateTime, receivedDateTime, internetMessageId, isDraft, parentFolderId,
hasAttachments`. The list page recommends `$select` because large pages "may trigger the gateway
timeout (HTTP 504)".

**Allow-list (PRD FR-REC-02).** The table above is enforced in code: `m365.Endpoints()` lists
each request with its role (collect, seed, verify, auth) and its documentation page. The verify
role may only `GET /users/{u}/messages/{id}`. Every request, every
`@odata.nextLink` included, is checked against it before a token is requested; anything else, such
as a seeding write from the collector or a nextLink to another path, fails the run with an
allow-list error. `TestEndpointAllowListStatic` fails the build when the source builds a path that
is not on the list (`internal/provider/endpointscan`). The token request
(`POST /{tenant}/oauth2/v2.0/token` on the authority) is on the list too.

## 3. Permissions (least privilege) and scoping

Use **two app registrations**, so the collector can never change evidence:

| App | Graph application permission | Why this one | Source |
|---|---|---|---|
| Seeder | `Mail.ReadWrite` | Least privileged (and only) permission listed for create folder, create message, add attachment, update, delete and move. It does not include sending mail. | pages in §2; https://learn.microsoft.com/exchange/permissions-exo/application-rbac (role table) |
| Collector | `Mail.Read` | List messages and get folder accept `Mail.ReadBasic.All`, but that excludes "the body, previewBody, attachments" (RBAC role table). List attachments and get attachment list `Mail.Read` as least privileged. | list/get/attachment pages in §2 |

`Mail-Advanced.ReadWrite` is **not** needed: from **2026-12-31** Microsoft restricts updates to
"sensitive" properties (subject, body, recipients…) of **non-draft** messages to apps holding a
`Mail-Advanced.ReadWrite*` permission, but "Draft messages will continue to be updateable with the
current Mail.ReadWrite permissions" — https://devblogs.microsoft.com/microsoft365dev/graph-api-updates-to-sensitive-email-properties/ (post dated 2026-03-26).
This provider only edits drafts.

**Scope both apps to the test mailbox only** with *RBAC for Applications in Exchange Online*, which
"replaces Application Access Policies" (https://learn.microsoft.com/exchange/permissions-exo/application-rbac):

1. `New-ServicePrincipal -AppId … -ObjectId …` (IDs from Entra **Enterprise applications**, not App
   registrations).
2. A management scope (e.g. `New-ManagementScope -RecipientRestrictionFilter …` matching only the
   test mailbox) or an administrative unit containing only that mailbox.
3. `New-ManagementRoleAssignment -App … -Role "Application Mail.ReadWrite"` (seeder) /
   `"Application Mail.Read"` (collector) with `-CustomResourceScope` or
   `-RecipientAdministrativeUnitScope`.
4. Check with `Test-ServicePrincipalAuthorization -Identity … -Resource <mailbox>`.

Two warnings from that page: Entra ID consent and Exchange RBAC grants are a **union** — if the
same permission is also consented tenant-wide in Entra ID there is "no effective resource
scoping", so do **not** also grant tenant-wide `Mail.Read`/`Mail.ReadWrite` admin consent. And
permission changes take **30 minutes to 2 hours** to apply (cache).

### Scope manifest and `SCOPE_EXCESS` (PRD FR-SEED-04)

The table above is declared in code as `m365.ScopeManifest()` (version `m365-mail-scopes-2`; version 2
adds the verify role) and
recorded in every run's manifest (`configuration.scopes`) and configuration fingerprint
(component `scopes`):

| Role | Declared permission | Identity | Source (accessed) |
|---|---|---|---|
| seed | `Mail.ReadWrite` | seeder app registration, application permission, RBAC-scoped to the test mailbox | https://learn.microsoft.com/graph/api/message-post-attachments?view=graph-rest-1.0 (2026-12-16): Application, least privileged `Mail.ReadWrite`, higher "Not available" |
| collect | `Mail.Read` | collector app registration, application permission, RBAC-scoped to the test mailbox | https://learn.microsoft.com/graph/api/message-list-attachments?view=graph-rest-1.0 (2026-12-16): Application `Mail.Read`; https://learn.microsoft.com/graph/api/mailfolder-list-messages?view=graph-rest-1.0 (2026-12-16): least privileged `Mail.ReadBasic.All`, higher `Mail.ReadWrite, Mail.Read` |
| verify | `Mail.Read` | the collector app registration: the campaign verifies with the provider instance it collects with, so verification adds no identity and no permission | https://learn.microsoft.com/graph/api/message-get?view=graph-rest-1.0 (2026-12-16): Application permissions "Mail.ReadBasic.All, Mail.Read". `Mail.ReadBasic.All` would suffice for `id` and `parentFolderId`, but it would need a third app registration; reusing the collector's `Mail.Read` adds nothing. |

**Granted permissions are not observed.** The client-credentials success response carries only
`token_type`, `expires_in` and `access_token`, and the page warns: "Don't attempt to validate or
read tokens for any API you don't own"
(https://learn.microsoft.com/en-us/entra/identity-platform/v2-oauth2-client-creds-grant-flow,
accessed 2026-12-16). The connector therefore reports no grant and a run can raise no
`SCOPE_EXCESS` for M365; the pack records the declared permissions only. The grant is checked by
an Exchange administrator with `Test-ServicePrincipalAuthorization` (RBAC page above). No more
privileged Graph read of the app's own permissions is used.

## 3a. Authentication: client credentials with a certificate

`m365.ClientCredentials` is the `TokenSource` for app-only access. No SDK is used. Sources
(accessed 2026-12-15, both pages updated 2026-12-05):
https://learn.microsoft.com/en-us/entra/identity-platform/v2-oauth2-client-creds-grant-flow and
https://learn.microsoft.com/en-us/entra/identity-platform/certificate-credentials.

| What | Value | Source |
|---|---|---|
| Token request | `POST https://login.microsoftonline.com/{tenant}/oauth2/v2.0/token`, form-encoded | client-credentials page |
| Parameters | `scope=https://graph.microsoft.com/.default`, `client_id`, `client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer`, `client_assertion`, `grant_type=client_credentials` (no `client_secret`) | client-credentials page |
| Assertion header | `alg` PS256 ("Should be PS256"; PSS padding), `typ` JWT, `x5t#S256` = base64url SHA-256 of the certificate DER | certificate-credentials page |
| Assertion claims | `aud` = the token endpoint, `iss` = `sub` = client ID, `jti` a new GUID, `nbf` = `iat` = now, `exp` = `nbf` + 5 min ("5-10 minutes after nbf at most") | certificate-credentials page |
| Response | `token_type` (bearer), `expires_in` (seconds), `access_token`; no refresh token in this flow | client-credentials page |
| Errors | HTTP 400 with `error`, `error_description`, `error_codes`, `trace_id`, `correlation_id` | client-credentials page |

Behaviour: the token is cached and renewed 5 minutes before `expires_in` runs out ("When the token
expires, repeat the request"); `Invalidate` drops it. Every request gets a new assertion and
`jti`. The token endpoint must be https. Errors carry the documented error fields, with the
description cut to its first line and 200 characters; the assertion and the token never appear in
errors, logs or evidence. The key must be RSA of at least 2048 bits and must match the certificate.

UNVERIFIED (the pages do not say): whether RS256 or EC keys are also accepted; whether `jti` is
checked for replay; a minimum key size; whether `expires_in` can be a string (both are accepted).

## 4. Canonical mapping

| Kind / field | Graph property | Mode | Reason |
|---|---|---|---|
| `mail.folder` | mailFolder (`displayName` only writable on create) | — | Folder display name is `EM <fixture-hash-8> <name>[ <FolderSuffix>]` so repeated runs do not collide |
| `mail.message.subject` | `subject` | exact, marker | Marker `[EM1-…]` appended to the subject |
| `.body` | `body.content` | normalized `html-text/v1` | Seeded as text; list "returns message bodies in only HTML format" unless the text preference is honoured |
| `.to` | `toRecipients[].emailAddress.address` | exact (ordered list) | |
| `.from` | `from.emailAddress.address` | captured | Set by the service for drafts ("Outlook sets the from and sender properties to the same signed-in user"); not settable by the seeder |
| `.sentAt` / `.receivedAt` | `sentDateTime` / `receivedDateTime` | captured | Server-assigned UTC ISO 8601; Graph documents no way to set them on create |
| `.messageId` | `internetMessageId` | captured | |
| `.isDraft` | `isDraft` | captured | Seeded messages are drafts |
| `mail.attachment.name` | `name` | exact, marker | |
| `.contentType` | `contentType` | exact | |
| `.sha256`, `.size` | computed from `/$value` bytes (or decoded `contentBytes` when download is off) | exact | Graph's own `size` is kept only as `reportedSize`: the add-attachment example returns `size: 1008` for a few bytes of content |

Captured fields are taken from a **read-back GET** of each live message after all seeding steps,
so the values reflect the final server state. A captured field the service did not return is
left out of ground truth (never invented); if it appears or changes later, reconciliation reports it.

Observability: `editFlag=false`, `editHistory=false`, `deletedVisible=false` (§6). Order is not
asserted (`ordered=false`): the default order of a folder listing is not documented.

## 5. Seeding: what is and is not possible

Supported: `createContainer` (mail.folder), `create` (mail.message with up to N file attachments
under 3 MB each, inline `content` only), `edit` (subject, body, to — drafts only), `delete`, `move`.

Rejected at seed time, before any request, with every problem listed (`UnsupportedError`):

- **`restore`** — Graph documents no undelete for messages.
- **Setting `from`, `sentAt`, `receivedAt`, `messageId`, `isDraft`** — server-assigned. The
  create page's example request body includes `receivedDateTime`/`sentDateTime` placeholders, but
  nothing states that the service honours them (UNVERIFIED), so the provider never sends them and
  captures the server's values instead. Consequence: fixtures cannot place messages at DST or
  calendar edges in mail time; the `dst` corpus is only usable for text fields here.
- **Non-draft (received/sent) messages** — creating a message yields a draft. A real received
  message would need sending mail (`Mail.Send`) or import (`MailboxItem.ImportExport`), both out of
  scope and more privileged.
- **Replies/threads** (items with `parent`), **reactions**, **versions**.
- **Attachments ≥ 3 MB** — need an upload session (not implemented).
- **Any operation on a message after it was deleted** — it now lives in Deleted Items.

## 6. Collection

- **Paging.** First request: `$top=P` (recipe `pageSize`, 1–1000, the documented range) with
  `$select`. Every later request is the `@odata.nextLink` URL **exactly as returned** ("apply the
  entire URL"; "Don't try to extract the `$skip` value"). A nextLink whose scheme/host differs from
  the configured Graph base URL is refused, so the token cannot leak to another host.
- **Page size recorded.** `Collection.PageSize` is the requested `$top`, which the documentation
  says the service applies. The paging guide also says "A page of results might contain zero or
  more results", so item counts of non-final pages are recorded in
  `APIMeta.nonFinalPageItemCounts` and `APIMeta.pageSizeDeviates` as evidence. Honest limit: from
  counts alone a service-side page cap cannot be told apart from items lost at page ends, so the
  requested size would be used for page-boundary analysis (COMP-005). COMP-005 is currently off
  for Graph because the listing order is undocumented (§9 item 8).
- **Body format.** Requested as text; the `Preference-Applied` response header (documented for
  message GET) is recorded in `APIMeta.preferenceApplied` (`(absent)` when not echoed).
- **Totals.** `mailFolder.totalItemCount` is recorded as the provider-reported total (COMP-006).
- **Attachments** are listed for **every** message, not only when `hasAttachments` is true
  (`hasAttachments` "doesn't include inline attachments"). File attachments are hashed from the
  bytes received; item and reference attachments are listed without a hash (a reference
  attachment's `$value` "returns HTTP 405").
- **Deleted messages** are not returned by a folder listing: "deleteditems — The folder items are
  moved to when they're deleted". The fixture's deleted messages are therefore expected absent; a
  recipe with `includeDeleted: true` is accepted but recorded in `APIMeta.includeDeleted` as not
  available. Collecting Deleted Items / Recoverable Items is a separate, future recipe.
- **Retries.** 429, 500, 502, 503 and 504 on GETs are retried up to `MaxRetries` (default 5),
  waiting `Retry-After` seconds ("Wait the number of seconds specified in the Retry-After
  header"), or exponential backoff when the header is absent ("some services omit Retry-After"
  per the throttling guidance). A `Retry-After` above `MaxRetryAfter` (default 120 s) fails the
  run. Seeding retries only 429 and 503, because a failed non-idempotent POST might have applied.
- **Evidence kept.** Every response body (errors and throttled responses included) goes to the
  capture store; every request is a `RequestRecord` with path+query, status, timing and
  allow-listed response headers (`provider.SafeResponseHeaders`). Request headers are never
  recorded.

## 7. Known limitations

Encoded as `reconcile.Limitation` in `Limitations()` (findings are reclassified as *expected*,
never dropped):

| ID | Rule | Kind | Reason | Source |
|---|---|---|---|---|
| `m365-mail-immutable-id-archive` | ID-001 | mail.message | Immutable IDs change when the item is moved to an archive mailbox or exported and re-imported | https://learn.microsoft.com/graph/outlook-immutable-id |

Documented caveats **not** encoded as limitations, and why:

| Caveat | Source | Why not a `Limitation` |
|---|---|---|
| `totalItemCount` counts items "irrespective of their item types" | https://learn.microsoft.com/graph/api/resources/mailfolder?view=graph-rest-1.0 | A COMP-006 limitation cannot be scoped by kind (container findings have no item key), so it would hide real count drift. Seeded folders hold only seeded messages. |
| List returns bodies "in only HTML format" unless the text preference applies | user-list-messages page | Reclassifying MEAN-001 on `body` would hide truncation. `preferenceApplied` is recorded instead. |
| Default message IDs change on move | message resource (`id`) | Avoided by sending `Prefer: IdType="ImmutableId"` on every request. |
| Message delta with `$filter` returns at most 5,000; `$search` "up to 1,000 results" | docs/research/02-provider-apis.md [M3][M10] | Not used by the `list` recipe. Registered as cap entries with probe fixtures (§7b); a cap reclassifies no finding. |
| Outlook throttling: 10,000 requests per 10 minutes and 4 concurrent requests per app per mailbox | docs/research/02-provider-apis.md [M12] (https://learn.microsoft.com/graph/throttling-limits) | Transport behaviour (XPORT-001), not a content finding. The provider is sequential. |
| Unsafe HTML is removed from HTML bodies unless `Prefer: outlook.allow-unsafe-html` | https://learn.microsoft.com/graph/outlook-create-send-messages | Bodies are seeded and read as text. |
| Message MIME (`/$value`) is generated, not stored | docs/research/02-provider-apis.md [M9] | MIME is not collected by this recipe. |

### 7a. Settle window and stability re-read (FR-SEED-02, FR-SEED-05)

**Implemented (2026-12-16)** in `internal/provider/m365/verify.go` (`provider.SeedVerifier`,
`provider.SeedSettler`). Plans of this connector pre-register `seedVerification:
read-back-by-provider-id`, `stabilityReRead: re-read-missed-by-provider-id` and the settle window
below (`plan.seedSettle`); the manifest and `collection.json` record them (METHODOLOGY §3a, §3b).

**Read path.** After seeding and before collection, every seeded message is read back by the
immutable ID recorded at seed time with `GET /users/{u}/messages/{id}?$select=id,parentFolderId`
on the verify role. "GET /users/{id | userPrincipalName}/messages/{id}" and "If successful, this
method returns a 200 OK response code and message object" (https://learn.microsoft.com/graph/api/message-get?view=graph-rest-1.0,
accessed 2026-12-16). `parentFolderId` is "The unique identifier for the message's parent
mailFolder" (https://learn.microsoft.com/graph/api/resources/message?view=graph-rest-1.0, accessed
2026-12-16). It is a different read path from the collector under test, which lists folders.
Compared fields: `container` (the folder) and `kind`. A message is found only when the response is
HTTP 200 with the same `id` (with `Prefer: IdType="ImmutableId"` on every request the ID does not
change on move, https://learn.microsoft.com/graph/outlook-immutable-id). 429, 500, 502, 503 and
504 are retried like collection requests; any other status (for example 404) once retries are
used up is recorded as not found with its status and raw response.

**Deleted messages are not read.** The catalogue declares deleted messages not visible
(`deletedVisible: false`), and where a Graph `DELETE` puts a message is not documented (§9 item 7;
the delete page says only "204 No Content", https://learn.microsoft.com/graph/api/message-delete?view=graph-rest-1.0,
accessed 2026-12-16). No read could prove such a message as planted, so from rule set `rs-1.6.0`
it is not required and is listed in `results.seedCheck.notObservable` (METHODOLOGY §3a).

**Settle window: an EvidenceMesh choice, not a Microsoft statement.** 30 s window, first wait
1 s, waits doubling to at most 8 s (`m365.SeedSettle`: `{30000, 1000, 8000, source}`). No Microsoft
Graph page found states how soon a message created through Graph can be read back by ID: the
get-message and create-message pages
(https://learn.microsoft.com/graph/api/message-get?view=graph-rest-1.0 ,
https://learn.microsoft.com/graph/api/mailfolder-post-messages?view=graph-rest-1.0 , both accessed
2026-12-16) say nothing about it, and a search of learn.microsoft.com the same day found no such
statement for Outlook mail (the eventual-consistency guidance found is about Entra directory
objects, not mail, so it is not used). **UNVERIFIED** that 30 s is enough on a live tenant. The
window cannot produce a PASS or FAIL on its own: a message still unreadable at the deadline is not
proven and the run is `SEED_INCOMPLETE`.

**Stability re-read.** After reconciliation, the messages of every COMP-001 finding not covered by
a limitation are read again the same way (same verify role and endpoint). Readable and as planted:
the drift is confirmed. Not readable: the run is `SEED_INCOMPLETE` with the label
`tenant-instability-suspected`.

**Identity and permission.** The campaign verifies with the provider instance it collects with, so
verification uses the collector's token and `Mail.Read`; no identity and no permission are added
(§3).

**UNVERIFIED for this read path** (check against a live tenant): that `parentFolderId` returned by
a message read uses the same ID format as the folder ID returned when the test folder was created
(both requested with the immutable-ID preference; a different format reads as a container
mismatch, so the run is `SEED_INCOMPLETE`, never PASS); the status Graph returns for an unknown
message ID (§9 item 14; any non-200 counts as not found).

### 7b. Count caps (silent-cap probes, PRD F-FIX-04, FR-FIX-05)

Registry entries of type `cap` (`Caps()` in `catalogue.go`; generated table in
`docs/methodology/LIMITATIONS.md`). A cap reclassifies no finding: it states what a probe
collection must return, and its probe fixture seeds cap−1, cap and cap+1 items into separate
containers (`docs/architecture/FIXTURE_LANGUAGE.md` §5.1). **No probe has run against a live
tenant yet**; each row is as documented, not as observed.

| Cap ID | Request | Cap | Behaviour | Source (accessed 2026-12-15) | Probe | Status |
|---|---|---|---|---|---|---|
| `m365-mail-list-top` | list messages, `$top` | 1,000 | `page` | "within the range of 1 and 1000" — https://learn.microsoft.com/graph/api/user-list-messages?view=graph-rest-1.0 | `fixtures/probes/m365/m365-mail-cap-list-top.yaml` (999 / 1,000 / 1,001), collected at `pageSize: 1000` | Collector exists (`list`); needs a live tenant. Behaviour of `$top` > 1000 UNVERIFIED (§9 item 10) |
| `m365-mail-delta-filter` | message delta with `$filter` | 5,000 | `listing` | research [M3] — https://learn.microsoft.com/en-us/graph/delta-query-messages | `fixtures/probes/m365/m365-mail-cap-delta-filter.yaml` (4,999 / 5,000 / 5,001) | No delta collector yet: defined, cannot run. That the cap is silent is an inference (UNVERIFIED) |
| `m365-mail-search` | message `$search` | 1,000 | `listing` | research [M10] — https://learn.microsoft.com/en-us/graph/search-query-parameter | `fixtures/probes/m365/m365-mail-cap-search.yaml` (999 / 1,000 / 1,001, all matching `capprobe`) | No `$search` collector yet. A vendor's 275-per-subfolder figure (research [V1]) conflicts: UNVERIFIED until probed |

Seeding the probes is about 3,000, 15,000 and 3,000 POSTs; plan them against the Outlook throttling
limits (§7). Not registered (no kind catalogue yet): Teams chat delta limited to 8 months, Teams
deleted messages readable for 21 days, OneDrive/SharePoint version limits (research [M15],
[M16], [M18]).

## 8. What needs the founder

1. **A Microsoft 365 tenant** (research recommends Business Basic; see
   `docs/research/02-provider-apis.md` §test tenants) with one **licensed, dedicated test mailbox**
   holding no real data.
2. **Two app registrations** (seeder, collector) with certificate credentials kept in the secrets
   manager — never in the repository.
3. **Exchange RBAC for Applications** assignments scoped to the test mailbox (§3), done by an
   Exchange administrator, **without** tenant-wide admin consent for the same Mail permissions.
4. **The certificate and private key** for each app, stored in the secrets manager and handed to
   `m365.ParseCertificateAndKey` (PEM; PKCS #8 or PKCS #1 RSA, unencrypted) at start-up, or
   given to `m365.ClientCredentials` as a `crypto.Signer` backed by a key vault or HSM. The token
   source itself is written (§3a).
5. A decision on whether automated drift monitoring of a paid tenant raises any Microsoft APIs
   Terms of Use question (to be logged in `docs/legal/OPEN_QUESTIONS.md`).

## 9. UNVERIFIED: check against a live tenant

Each item is also marked in code comments (`UNVERIFIED`). The contract fake follows the
conservative choice shown.

1. `POST /mailFolders/{id}/messages` creates a **draft** in that folder (`isDraft: true`). The page
   does not say; `user-post-messages` is titled "Create draft message". (Fake: draft.)
2. Server values on a new draft: `receivedDateTime` set? `sentDateTime` null? `from` set to the
   mailbox owner for an app-only draft? `internetMessageId` assigned before sending? (Fake:
   received = created, sent = null, from = mailbox, Message-ID set.)
3. Whether `receivedDateTime`/`sentDateTime` in a create request are honoured (the doc example
   sends placeholders). The provider never sends them.
4. Exact text→HTML conversion when the text preference is not applied. With `<br>` followed by a
   line break, `html-text/v1` sees an extra blank line and reports MEAN-001 on multi-line bodies
   (shown by `TestPreferenceNotAppliedIsRecorded`). If live Graph ignores
   `Prefer: outlook.body-content-type="text"` on list requests, a whitespace-collapsing normaliser
   (new version, e.g. `html-text/v2`) is needed.
5. Whether `Prefer: IdType="ImmutableId"` and `Prefer: outlook.body-content-type="text"` are both
   honoured when sent as two `Prefer` header lines.
6. Whether the move response returns the same immutable ID (expected per the immutable-ID page).
7. Whether a Graph `DELETE` puts the message in **Deleted Items** or directly in Recoverable Items
   (the mailFolder page says Deleted Items is where "items are moved to when they're deleted"; the
   delete page does not say).
8. Default order of `GET …/mailFolders/{id}/messages` (not documented). The catalogue therefore
   declares `listOrder: unspecified` for `mail.message`, which turns off page-boundary analysis
   (COMP-005); every missing message is still a COMP-001 finding. Once a live tenant shows the
   order, declare `creation-desc` (or `creation`), or request an explicit `$orderby`. (Fake:
   creation order.)
9. Format of `@odata.nextLink` for messages (`$skip` vs `%24skip`, which parameters) and whether
   `$skip` exceeds the page size for a folder with only messages. The provider never parses it.
10. Behaviour for `$top` > 1000 (error, cap or ignore). The provider rejects such recipes.
11. Whether `contentType` sent when adding a file attachment is stored as sent.
12. What `fileAttachment.size` measures (the doc example's 1008 bytes for tiny content suggests
    it is not the content length). Recorded as `reportedSize` only.
13. Whether attachment lists can be paged (`@odata.nextLink`); followed if present.
14. Error codes for: invalid token (401), unknown mailbox/item (404), duplicate folder name, PATCH
    of a non-draft, oversized attachment. The provider reports any code; the fake's codes are
    placeholders.
15. Whether Exchange preserves subjects with control characters, combining marks and astral
    characters exactly (the `unicode` corpus is not yet in the m365 fixture; add it once checked).
16. That RBAC-for-Applications scoping works for client-credentials tokens without tenant-wide
    consent, and that out-of-scope mailboxes are refused (verify with
    `Test-ServicePrincipalAuthorization` and a negative request).
17. That `Retry-After` on Outlook 429/503 responses is in seconds.

## 10. How to run

```
GOTOOLCHAIN=local go test -race ./internal/provider/m365/...
```

No network access, tenant or credentials are needed: the tests run against `fakegraph_test.go`
on `127.0.0.1`.

`TestTransportDefectSuite` runs the shared transport defect suite (`internal/faults`,
`faults.GraphShape`) through this collector with Graph-shaped responses. It covers four cases:
`@odata.nextLink` removed, the first message of every page dropped, a nextLink that loops back
(the collector must stop with an error), and throttling with and without `Retry-After` (controls:
only XPORT-001 may fire, and the backoff is used when no `Retry-After` is sent). Against the
fake: 15/15 injected instances detected, 0/3 control false alarms.
