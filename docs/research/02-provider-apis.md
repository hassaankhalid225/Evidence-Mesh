# 02 — Provider APIs, limits, change history and lawful test tenants

Research for EvidenceMesh (Cloud Evidence Drift Monitor), brief §4.2. Written 2026-12-15.

**Citation convention.** Claims cite a source ID in square brackets, for example [M12]. Every
source ID resolves to a URL in the [Sources](#sources) section. **All sources were accessed
2026-12-15.** Sources marked *(search summary)* were seen only through a web-search result
summary and not opened directly, so treat them as lower confidence. `UNVERIFIED` means it could
not be confirmed in a primary source during this research. *Inference* means my own reading of
documented behaviour, not a provider statement.

---

## Summary

1. **All three providers document behaviour that silently changes what a collection contains.**
   Three examples:
   - Graph message delta with `$filter` returns at most 5,000 messages [M3].
   - Teams chat delta only returns the last eight months [M18].
   - The Drive revisions list "might be incomplete" for files with long histories and may omit
     older revisions [G8].
   None of these produces an error. They are the core evidence-completeness risks
   EvidenceMesh should test for.
2. **Microsoft's own breaking-change policy counts several completeness-relevant changes as
   "backward compatible"**: new enum members, *introducing paging to an existing collection*, and
   changes in the length or format of opaque IDs [M28]. A collector can lose data without
   Microsoft announcing a breaking change. Drift detection cannot rely on breaking-change notices
   alone.
3. **Slack cut `conversations.history` / `conversations.replies` from Tier 3 to 1 request per
   minute and 15 objects per request** for commercially distributed non-Marketplace apps
   (2025-05-29) [S4]. Internal customer-built apps are exempt [S4][S5]. EvidenceMesh's Slack
   collector must be either an internal app in each test workspace or a Marketplace-approved app.
4. **Teams export APIs are no longer metered (from 2025-08-25)** [M21]. The `model` payment
   parameter was removed from `getAllMessages` and related methods on 2026-04-01 [M29-RSS]. A
   Teams licence on the exported users is still required [M16]. Edit history and deletes older
   than 21 days need a Purview retention policy or hold, read through `getAllRetainedMessages`
   [M16].
5. **Big platform retirements in the window:**
   - Purview classic eDiscovery, including the classic Export tool, retired 2025-08-31 [M26].
   - EWS in Exchange Online is disabled by default from 2026-10-01 and permanently disabled from
     2027-04-01 [M32]. EWS is a documented fallback in at least one forensic mail collector [V1].
6. **Google is changing quotas and access tiers in 2026–2027.**
   - Gmail and Drive moved to "quota units" on 2026-05-01. Drive adds a 1 TB/day per-user
     egress cap [G6][G7].
   - Scaled-Tier billing and Standard-Tier enforcement start 2027-04-01 [G5].
   - "External AI agents or similar access tools" must use Workspace MCP servers or `gwscli` from
     2027-02-01 [G6]. *Inference:* a non-AI collector should be unaffected, but the wording is
     vague → legal/ToS open question.
7. **Machine-readable change feeds exist for all three providers**:
   - Graph changelog RSS, `$metadata` and the `msgraph-metadata` OpenAPI repo [M29][M30][M31].
   - Google Discovery documents (each with a `revision` date) and Atom release-note feeds
     [G1–G3][G6][G7][G16].
   - Slack changelog RSS/Atom [S5][S6].

   Slack's OpenAPI spec repo was **archived on 2024-03-27** [S22], so Slack drift must be found
   by behaviour testing, not schema diffs.

   The Google Vault API release-notes feed has had no entry since 2020-06-01 [G11], yet the
   Vault Discovery document shows newer fields (Gemini exports, `useNewExport`,
   `exportLinkedDriveFiles`) [G3]. *Inference:* diffing schemas catches changes that release
   notes miss.
8. **Test tenants.**
   - The free Microsoft 365 E5 developer sandbox now needs a Visual Studio Professional or
     Enterprise subscription, an eligible partner tier, or Premier/Unified Support. It lasts up
     to 90 days, and its terms forbid "production use" [M33][M34].
   - Slack developer sandboxes are free, but the Developer Program Agreement forbids using them
     to "monitor the availability, performance or functionality of the Developer Services"
     without consent. Discovery API is not available in them unless you are in the partner
     program [S14][S16].
   - So **production drift monitoring needs paid tenants**.
9. **Cheapest lawful steady-state setup: about US$82.50 per month** — M365 Business Basic ×3,
   Google Workspace Business Plus ×2 on an annual plan (for Vault), Slack Pro ×2 billed monthly.
   It is about US$55 per month without Google Vault. Free dev sandboxes are only for building
   the product. Slack Discovery API (Enterprise) has no published price and is the largest
   coverage gap.
10. **The brief's "275 items per subfolder" claim is verified as a Metaspike statement** about
    Graph `$search` [V1]. Microsoft's own page says a message `$search` "returns up to 1,000
    results" [M10]. The two numbers differ. A fixture should measure this directly.

---

## Microsoft 365

### Mail (Exchange Online via Graph)

| Evidence type | Endpoint | Pagination | Limits | Edit / delete / version semantics | Known gaps | Source |
|---|---|---|---|---|---|---|
| Mailbox messages (all folders, incl. Deleted Items, Clutter) | `GET /users/{id}/messages`, `GET /users/{id}/mailFolders/{id}/messages` | `@odata.nextLink` (use whole URL; do not derive `$skip`) | Default page 10; `$top` 1–1000; large pages may cause HTTP 504; bodies returned only as HTML unless `Prefer: outlook.body-content-type` | `lastModifiedDateTime`, `receivedDateTime`, `sentDateTime` are UTC ISO 8601 | `$filter` + `$orderby` restrictions (`InefficientFilter`) | [M1][M8] |
| Incremental sync per folder | `GET .../mailFolders/{id}/messages/delta` | `@odata.nextLink` / `@odata.deltaLink`; `Prefer: odata.maxpagesize` | Only `receivedDateTime ge/gt` filter; **with `$filter` only up to 5,000 messages returned**; only `$orderby=receivedDateTime desc` | Deletions and moves out of the folder appear as `@removed` with `reason: deleted` | Delta is per folder. A move between folders shows as remove + add. *Inference:* the 5,000 cap silently truncates | [M2][M3] |
| Stable item identity | `Prefer: IdType="ImmutableId"` header on every request | n/a | Case-sensitive | ID stays the same across folder moves. **Changes if moved to archive mailbox, or exported and re-imported** | Default IDs change on move. Fixtures must test both ID types | [M4] |
| Soft-deleted items | Well-known folder `recoverableitemsdeletions` | as above | — | Holds items deleted from Deleted Items or shift+deleted | Only `recoverableitemsdeletions` is a documented well-known name. Purges/Versions/DiscoveryHolds subfolders are not in the well-known list (UNVERIFIED whether reachable through Graph) | [M7] |
| Headers / provenance | `internetMessageHeaders` (needs `$select`), `internetMessageId` | — | — | — | Headers not returned by default | [M8] |
| Full MIME | `GET /messages/{id}/$value` | — | — | MIME is generated: "Outlook does not save messages in MIME format" | *Inference:* MIME is a rendering, not the stored original, so hashes may differ from the original SMTP message | [M9] |
| File attachments | `GET .../attachments/{id}`, `/$value` | — | Upload: <3 MB single POST, 3–150 MB upload session; reading is not limited by size | — | — | [M5][M6] |
| Item attachments (attached email/event/contact) | `GET .../attachments/{id}?$expand=microsoft.graph.itemattachment/item`; `/$value` returns MIME / vCard / iCal | — | Nested attachments up to 30 levels | — | Reference (cloud link) attachments: `$value` returns HTTP 405, so the linked file is not collected | [M6] |
| Search | `$search` on messages; Microsoft Search API | — | Microsoft: `$search` "returns up to 1,000 results". Metaspike: "Graph API limits search results to 275 items per subfolder" | — | Search API: own mailbox only (no delegated mailboxes); `total` is the page count, not the total hits. The 275 vs 1,000 conflict is unresolved | [M10][M11][V1] |
| Full-fidelity item export | `POST /admin/exchange/mailboxes/{id}/exportItems` (v1.0 from 2026-05-06) | — | Max 20 items per request; global cloud only | Opaque stream "isn't intended for parsing", only for re-import | Not a forensic format; cannot be verified independently without re-import | [M27][M29-RSS] |
| Throttling | Outlook service | — | Per app per mailbox: 10,000 requests / 10 min; 4 concurrent; 150 MB upload / 5 min. JSON batch sends at most 4 requests to Outlook in parallel | — | 429 + `Retry-After`; some services omit `Retry-After` | [M12] |
| Legacy EWS | EWS | — | Disabled by default from 2026-10-01 for tenants without an allow-list; fully and permanently disabled 2027-04-01 | — | Collectors with an EWS path lose it | [M32] |

### OneDrive / SharePoint (Graph)

| Evidence type | Endpoint | Pagination | Limits | Edit / delete / version semantics | Known gaps | Source |
|---|---|---|---|---|---|---|
| File versions | `GET /drives/{d}/items/{i}/versions` | `@odata.nextLink` | Versioning may be per edit, per save, manual or never; versions "may be retained for a finite period" per admin settings | — | Version history depends on tenant/library configuration | [M13] |
| Version retention rules | SharePoint admin: version history limits (Automatic / manual count / count + expiry) | — | Example in docs: 500 major versions; UI minimum 100 versions / 30 days, lower via API | Versions over the limit are **permanently deleted, bypassing the recycle bin**; trim jobs likewise; retention policies or eDiscovery holds override limits | Version loss is silent and configuration-driven | [M15] |
| Changes | `GET /drives/{d}/root/delta`, `?token=latest` | `@odata.nextLink` / `@odata.deltaLink`; **HTTP 410 Gone** when a token is too old | — | Shows the latest state per item, not each change; deleted items carry a `deleted` facet; on OneDrive for Business deletes omit `name` and `ctag` | Same item can appear several times; `parentReference.path` not returned; intermediate renames are lost | [M14] |
| Shared-with-me / recent | `drive/sharedWithMe`, `drive/recent` | — | Deprecated 2025-11-12; "will stop returning data after November 2026" | — | Custodian "shared with me" evidence via these endpoints is gone | [M29-RSS] |
| Throttling | SharePoint/OneDrive limits are documented separately | — | Graph page defers to the SharePoint throttling article | — | — | [M12] |

### Teams (Graph)

| Evidence type | Endpoint | Pagination | Limits | Edit / delete / version semantics | Known gaps | Source |
|---|---|---|---|---|---|---|
| All chat messages of a user (1:1, group, meeting chats) | `GET /users/{id}/chats/getAllMessages` (application permission `Chat.Read.All`) | `@odata.nextLink` with `$skiptoken`; `$top` is "a maximum hint", recommended max 250; pages can be short | Date filter on `lastModifiedDateTime`; filters on sender type / system messages | `lastModifiedDateTime`, `lastEditedDateTime`, `deletedDateTime` | Returns copies of channel messages the user *saved* (with `chatId` null) and duplicates across participants; order not guaranteed | [M16][M17] |
| Channel messages (all) | `GET /teams/{id}/channels/getAllMessages` | as above | Bulk retrieval: 1000 rps per app, 200 rps per app per tenant | — | — | [M12][M16] |
| User-deleted messages | export APIs | — | Accessible up to **21 days** after deletion; deleted teams/channels/users up to 30 days | `deletedDateTime` set | After 21 days, needs a hold or retention policy | [M16] |
| Edit history and old deletes | `GET /users/{id}/chats/getAllRetainedMessages`, `/teams/{id}/channels/getAllRetainedMessages` (v1.0 since 2024-09-25) | as above | 1000 / 200 rps | Previous edited versions exported **only if a Teams retention policy is set**; deleted channel messages max 30 days | No retention policy means no edit history | [M16][M29-RSS] |
| Message activity history | `messageHistory` property (`chatMessageHistoryItem`) | — | — | Records reaction added/removed/changed | — | [M19] |
| Reactions | `reactions` on chatMessage | — | — | "Reaction Edit History" supported by export API | Reactions "customized with color changes" not supported; Purview: reactions before 2022-06-01 not available (search summary) | [M16][V4] |
| Per-chat listing | `GET /chats/{id}/messages` | `@odata.nextLink` | `$top` max **50**; orderby `lastModifiedDateTime`/`createdDateTime` desc only; 20 rps per app per tenant, 1 rps per chat | — | — | [M20][M12] |
| Chat delta | `GET /users/{id}/chats/getAllMessages/delta` (new endpoint from 2024-10-02) | nextLink / deltaLink | `$top` max 50; filter only `lastModifiedDateTime gt` | — | **"Delta only returns messages within the last eight months"** | [M18][M29-RSS] |
| Hosted content (inline images) | `GET /chats/{id}/messages/{id}/hostedContents/{id}/$value` | — | 60 rps per app per tenant | — | Attachments may appear as links in the body; use the `attachments` collection | [M12][M16] |
| Targeted (bot-to-user) messages | `getAllTargetedMessages` (beta) | — | — | Exportable after clients purge them (24 h) | New message class from 2026 | [M16][M29-RSS] |
| Seeding constraints | `POST /chats/{id}/messages` | — | Application permission only `Teamwork.Migrate.All` (migration mode). Normal sends need **delegated** `ChatMessage.Send`. `softDelete` is delegated-only | — | Fixtures need interactive/delegated tokens per test user | [M22][M23] |
| Licensing / metering | — | — | Teams APIs **not metered since 2025-08-25**; Teams licence on exported users required; "Evaluation mode" when no model is declared | — | — | [M21][M16] |

### Purview eDiscovery (Graph `security/cases/ediscoveryCases`)

| Evidence type | Endpoint | Pagination | Limits | Edit / delete / version semantics | Known gaps | Source |
|---|---|---|---|---|---|---|
| Cases, custodians, holds, searches | `/security/cases/ediscoveryCases/...` | `@odata.nextLink` | **5 requests per minute per app per tenant** (any operation) | Holds preserve edits/deletes in Teams and SharePoint (see above) | Licensing is "determined by Purview eDiscovery configuration" — no explicit SKU on the API page | [M12][M25] |
| Search export | `POST .../searches/{id}/exportResult` → 202 + `Location` | Poll the operation | `exportFormat`: `pst`, `msg`, `eml` (**eml deprecated**); `exportCriteria` `searchHits`/`partiallyIndexed`; `additionalOptions` incl. `cloudAttachments`, `allDocumentVersions`, `htmlTranscripts`, `teamsAndYammerConversations` | — | Defaults differ from UI; partially indexed items excluded unless asked | [M24] |
| Classic tools | Classic Content Search / eDiscovery Standard / Premium, Export tool | — | Retired 2025-08-31 (except 21Vianet guidance) | — | Old SOPs and scripts broke | [M26] |

---

## Google Workspace

| Evidence type | Endpoint | Pagination | Limits | Edit / delete / version semantics | Known gaps | Source |
|---|---|---|---|---|---|---|
| Gmail messages list | `users.messages.list` | `pageToken` / `nextPageToken` | `maxResults` default 100, **max 500**; `includeSpamTrash` default excludes SPAM and TRASH | — | Forgetting `includeSpamTrash=true` silently drops trash and spam | [G1] |
| Gmail message content | `users.messages.get?format=raw|full|metadata|minimal` | — | 20 quota units, **60 for full/raw/html** (from 2026-05-01 tiering); 6,000 units/min per user per project; 1,200,000/min per project; 403 "User rate limit exceeded" | `raw` = whole RFC 2822 message base64url | — | [G1][G4][G5][G6] |
| Gmail time | `internalDate` vs `Date` header | — | — | `internalDate` = time Google accepted the message ("more reliable than the Date header"); **for API-migrated mail it can be set from the Date header** | Seeded/imported fixtures can carry back-dated `internalDate` | [G1] |
| Gmail change feed | `users.history.list` | `pageToken` | `maxResults` max 500; `historyId` "typically valid for at least a week, but in some rare circumstances … only a few hours"; HTTP 404 means a full sync is needed | IDs increase but are not contiguous | A collector that skips the 404 full-sync loses changes | [G1] |
| Gmail threads / labels / attachments | `users.threads.get` (40 units, 120 full), `users.labels.*`, `users.messages.attachments.get` (20 units) | — | — | Labels are mutable state, not history | — | [G1][G4] |
| Drive files | `files.list` | `pageToken` | `pageSize` max 1000 (default 100 for shared drives) | Trash state via `trashed` (UNVERIFIED wording not re-checked) | — | [G2] |
| Drive changes | `changes.list` | `pageToken` | `pageSize` max 1000 | — | — | [G2] |
| Drive revisions | `revisions.list`, `revisions.get` | `pageToken` | `pageSize` default 200, max 1000; `keepForever` max **200** revisions per file | Binary revisions **auto-purged 30 days after newer content** unless `keepForever`; may be purged earlier at 100 revisions; only binary revisions can be deleted | **"The list of revisions … might be incomplete for files with a large revision history … Older revisions might be omitted"**; `md5Checksum` only for binary files | [G2][G8] |
| Google-native doc export | `files.export` | — | **Exported content limited to 10 MB** | `exportLinks` on revisions for Docs Editors files | Large Docs/Sheets cannot be exported via `files.export` | [G2] |
| Download behaviour | `files.download` | Long-running operation | From 2024-09-13 returns an LRO; from 2026-05-01 1 TB/day egress per user | — | — | [G7] |
| Vault matters, holds, exports | `matters.*`, `matters.holds.*`, `matters.exports.create` | `pageToken` | ≤**20 exports in progress per organisation**; 600 matter reads/min per org; per project: 20 export writes/min, 120 export reads/min; 429 on excess; exports available 15 days (search summary) | Gmail/Groups/Chat/Voice/Calendar/Gemini formats: `MBOX`, `PST`, `ICS`, `XML`, `JSON`; Drive `versionDate` exports last version saved before 00:00 UTC on that date | Since 2023-06-07, early versions of very large Docs/Sheets/Slides/Forms/Sites **not under hold may be merged**, and Vault returns the earliest merged version; Multi-Party Approval (2025-11-24) applies to UI exports only, not API | [G3][G9][G10][G18] |
| Vault export integrity | `Export.cloudStorageSink.files[].md5Hash`, `ExportStats` | — | — | — | Export MD5 is provider-supplied, not independent | [G3] |
| Admin Data Export (Takeout for orgs) | Admin console | — | Super-admin account ≥30 days old; ready ≥48 h, typically 72 h, up to 14 days; Google bucket data deleted after 60 days; >1000 users: contact support | Deleted data excluded unless held by Vault | Accounts created <24 h before excluded; incremental exports (2026-06) only for Enterprise Plus with Assured Controls | [G13][G19] |

---

## Slack

| Evidence type | Endpoint | Pagination | Limits | Edit / delete / version semantics | Known gaps | Source |
|---|---|---|---|---|---|---|
| Channel history | `conversations.history` | Cursor (`response_metadata.next_cursor`) and/or `oldest`/`latest` + `has_more` | Tier 3 (50+/min); `limit` default 100, max 999. **Non-Marketplace distributed apps: Tier 1, 1 request/min, limit max/default 15**. Internal apps and Marketplace apps not affected | Messages at exactly `oldest`/`latest` are excluded unless `inclusive` | Threads not included — use replies. Boundary exclusion is an off-by-one risk | [S1][S3][S4] |
| Thread replies | `conversations.replies` | Cursor or `latest` loop | Tier 3; default 1000, "recommend no more than 200"; same non-Marketplace cut | Parent keeps `thread_ts` even if all replies deleted | — | [S2][S8] |
| Edits | `edited` property on message (`user`, `ts`); `message_changed` event | — | — | **"The original text of the message is not available"** in the Web API | Edit history only via exports/Discovery/Oversight with retention set to keep edits | [S7] |
| Deletes | `message_deleted` hidden subtype (`deleted_ts`) in events | — | — | Hidden subtypes "should not be displayed" | *Inference:* Web API history does not return deleted content | [S7] |
| Reactions | `reactions` on message; `reactions.get` | — | — | `count` accurate; **user list "possibly incomplete"** | Reactor identity may be truncated | [S7][S12] |
| Files | `files` on messages; `files.list` | — | Free plan: file links export only last 90 days | — | JSON exports contain file links, not files | [S11][S12] |
| Workspace exports | Admin export tool | — | Free/Pro: public channels only; Business+: apply for all-conversation export, scheduled weekly/monthly; Enterprise: self-serve after Support enables | Edits/deletes appear (`message_changed`, `previous`, `editor_id`) **only if retention keeps them** | Export "will not differentiate between messages in a thread and messages sent to a channel"; TXT timestamps GMT | [S11][S12] |
| Discovery API | `discovery.*` (org-level) | — | Enterprise plans only; Org Owner must request enablement; for eDiscovery, archiving, DLP use only; via approved partner apps | Includes edited/deleted content if retention or legal hold preserved it; JSON | Not in developer sandboxes unless in partner program; method-level reference and rate limits UNVERIFIED (not found publicly) | [S9][S14] |
| Admin Oversight API | `oversight.chat.info`, etc. | — | Enterprise; request via `exports@slack.com`; `oversight.chat.info` 100 requests/hour; "not meant for bulk collection" | Returns full edit/deletion history if the org keeps edits/deletes | — | [S10] |
| Free plan retention | — | — | 90 days visible; data older than 1 year deleted from 2024-08-26 | — | Free test workspaces lose old fixtures | [S13][S17] |

---

## Change publication channels

| Provider | Channel | Format / machine-readable | Notes | Source |
|---|---|---|---|---|
| Microsoft | Graph API changelog | **RSS** `https://developer.microsoft.com/en-us/graph/changelog/rss` (≈5 MB, 2,840 items back to 2019, tagged v1.0/beta and workload) | Best single feed; entries are terse "Added/Removed/Deprecated" lines | [M29] |
| Microsoft | Graph CSDL `$metadata` | XML, `https://graph.microsoft.com/v1.0/$metadata` (≈1.9 MB, fetched HTTP 200 without auth) | Diff daily for schema drift | [M31] |
| Microsoft | `microsoftgraph/msgraph-metadata` GitHub | OpenAPI YAML (`openapi/v1.0/openapi.yaml`, ≈45 MB) and clean CSDL (`clean_v10_metadata/...`) | Used to generate SDKs; git history gives dated diffs | [M30] |
| Microsoft | Versioning and breaking-change policy | HTML | 24-month deprecation notice for GA APIs; beta can break without notice; **list of "backward compatible" changes includes new enum members, introducing paging, ID format changes** | [M28] |
| Microsoft | Exchange Team blog, Purview docs, Message Center (`/admin/serviceAnnouncement/`, 240 req/60 s) | HTML; Message Center is a Graph API (tenant-scoped) | Retirements (EWS, classic eDiscovery) were announced here, not mainly in the Graph changelog | [M32][M26][M12] |
| Google | API Discovery documents | JSON with `revision` (e.g. Gmail `20261210`, Drive `20261211`, Vault `20261210`) | Field descriptions contain limits (page sizes, `keepForever` 200, export 10 MB) → diff text and schema | [G1][G2][G3] |
| Google | Per-API release notes | **Atom**: `developers.google.com/feeds/gmail-release-notes.xml`, `drive-release-notes.xml`, `admin-sdk-release-notes.xml`, `workspace-release-notes.xml`, `vault-release-notes.xml` | Vault feed last entry 2020-06-01 despite later schema changes → incomplete | [G6][G7][G11][G16] |
| Google | Workspace Updates blog | Blogger Atom `workspaceupdates.googleblog.com/feeds/posts/default` | Product/Vault behaviour changes (e.g. Chat external-space Vault copies) | [G12] |
| Google | "What's new in Vault" | HTML | Dated Vault behaviour changes | [G10] |
| Slack | Developer changelog | **RSS/Atom** `https://docs.slack.dev/changelog/rss.xml`, `atom.xml` (last ~20 entries); legacy `https://api.slack.com/changelog.rss` (458 items, through Aug 2025) | Legacy feed kept the original text of the rate-limit post, which mentioned enforcement for existing installs on 2026-03-03; the current page says existing installs are not affected — an edited announcement | [S5][S6][S4] |
| Slack | OpenAPI spec `slackapi/slack-api-specs` | JSON (OpenAPI 2.0) | **Archived 2024-03-27**, read-only → no reliable machine-readable schema | [S22] |

---

## Real change examples 2023–2026

All verified in the cited source. "Impact" is my evidence-completeness reading (*inference*).

| # | Date | Provider | Change | Evidence impact | Source |
|---|---|---|---|---|---|
| 1 | 2023-03-16 | Microsoft | eDiscovery (beta): `getDownloadUrl` deprecated; `exportFileMetadata` added; `fileInfo` export option and `azureBlobContainer` deprecated | Export download path changed; tools using the old method fail or miss files | [M29-RSS] |
| 2 | 2023-05-16 | Slack | `team.accessLogs` gained cursor pagination | Access-log collection that ignores cursors becomes incomplete | [S5] |
| 3 | 2023-06-07 | Google | Vault: early versions of very large Docs/Sheets/Slides/Forms/Sites not under hold may be merged; Vault returns earliest merged version | Version-level evidence silently coarsened | [G10] |
| 4 | 2023-07-06 | Slack | Breaking changes to stars/saved items and reminders APIs | "Starred/saved" user-intent artefacts changed shape | [S19] |
| 5 | 2024-04 | Microsoft | `Search-Mailbox` cmdlet no longer available | Legacy mailbox search/export scripts stop | [M26] |
| 6 | 2024-04-09 → 2025-11-12 | Slack | `files.upload` deprecated (new apps blocked 2024-05-16; retirement moved from 2025-03-11 to 2025-11-12) | Fixture seeding and file-message shape change (async upload flow) | [S18][S5] |
| 7 | 2024-08-26 | Slack | Free workspaces: messages/files older than 1 year deleted, unrecoverable | Evidence disappears by policy; tools see "missing" history | [S13] |
| 8 | 2024-09-13 | Google | Drive `files.download` returns a long-running operation | Synchronous download code breaks or times out | [G7] |
| 9 | 2024-10-02 | Microsoft | `chatMessage: delta` moved to a new endpoint covering all of a user's chats; delta limited to 8 months | Incremental collectors on the old pattern miss data; >8-month history needs `getAllMessages` | [M29-RSS][M18] |
| 10 | 2024-10-16 | Microsoft | eDiscovery `purgeType` enum member `permanentlyDeleted` removed, `permanentlyDelete` added (v1.0) | Enum rename in GA API — strict parsers fail | [M29-RSS] |
| 11 | 2024-10-24 | Microsoft | `chatMessageReaction` gained `displayName` and `reactionContentUrl` for custom emoji (v1.0) | Reaction meaning now depends on new fields; old collectors lose custom reaction identity | [M29-RSS] |
| 12 | 2025-01-14 | Microsoft | New `chatMessageAttachment` content types: `forwardedMessageReference`, Loop components (`fluidEmbedCard`, `codesnippet`) | Forwarded/Loop content not rendered by old parsers | [M29-RSS] |
| 13 | 2025-05-29 | Slack | `conversations.history`/`replies` cut to 1 req/min, 15 objects for non-Marketplace distributed apps; enforcement on existing installs first announced for 2026-03-03, later withdrawn | Collection 100× slower; partial pulls if timeouts | [S4][S5] |
| 14 | 2025-06-10 | Microsoft | eDiscovery (beta): `optimizedPartitionSize` removed from export options | Export job definitions fail | [M29-RSS] |
| 15 | 2025-08-25 | Microsoft | Teams APIs no longer metered; `model` query parameter removed from `getAllMessages` / `getAllRetainedMessages` / update (2026-04-01) | Cost model and request shape changed; requests with `model=` may fail | [M21][M29-RSS] |
| 16 | 2025-08-26 | Slack | `allow_message_deletion` removed from `team.preferences.list` | Evidence about deletion permissions no longer available there | [S20] |
| 17 | 2025-08-31 | Microsoft | All classic eDiscovery experiences (Content Search, Standard, Premium) and the classic Export tool retired | Documented SOPs and tools replaced; export behaviour changed | [M26] |
| 18 | 2025-11-12 | Microsoft | `drive/sharedWithMe` and `drive/recent` deprecated; stop returning data after Nov 2026 | Custodian "shared with me" scoping loses its API | [M29-RSS] |
| 19 | 2025-11-24 | Google | Vault Multi-Party Approval for exports — UI only, not API | UI and API export procedures now differ | [G10] |
| 20 | 2026-05-01 | Google | Gmail/Drive quota units; full/raw `messages.get` costs 3× metadata; Drive 1 TB/day egress per user | Large collections throttled differently; partial collections under quota | [G4][G6][G7] |
| 21 | 2026-10-01 | Microsoft | EWS disabled by default (full shutdown 2027-04-01) | EWS-based collection paths fail | [M32] |
| 22 | 2026-11-04 | Microsoft (beta) | `chatMessage.hasReplies` property removed; replaced by an annotation that is *omitted when unknown* | "No replies" vs "unknown" ambiguity | [M29-RSS] |
| 23 | announced 2026-11-20, effective mid-Feb 2027 | Google | Vault keeps a per-organisation copy of Chat external spaces / group DMs; edits and deletes before the first org user joined not included | Search results "reflect what your organization holds, not what that user saw" — meaning of a custodian export changes | [G12] |

---

## Test tenants and costs

| Provider | Option | Eligibility / constraints | Price (USD) | Fit for EvidenceMesh | Source |
|---|---|---|---|---|---|
| Microsoft | M365 E5 developer sandbox (free) | Visual Studio Professional/Enterprise subscriber, ISV Success / eligible MAICPP tier, or Premier/Unified Support. Billing account (MCA + Azure subscription) required. 25 licences, ≤90 days, may need recreating every 90 days, not EUDB. Terms: "You may not use the Services for production use"; no resale/sublicensing. (Jan 2024 change restricted it to VS Enterprise subscribers — search summary — Professional now also listed) | $0 (but needs qualifying subscription/partner status) | Building and spikes only | [M33][M34][M37] |
| Microsoft | Business Basic | Exchange, OneDrive/SharePoint, Teams | $7.00/user/month annual since 2026-07-01 (was $6.00); monthly billing of annual term +5% since 2025-04-01 (search summary) | Mail, files, Teams baseline | [M35][M36] |
| Microsoft | Business Premium / E3 / E5 | Purview retention/hold features needed for Teams edit history and eDiscovery tests — exact SKU entitlement UNVERIFIED | Premium $22; M365 E3 $39; E5 $60 (from 2026-07-01) | Needed for retention-dependent fixtures | [M35] |
| Google | Business Starter | No Vault | $7 annual / $8.40 Flexible per user/month | Gmail/Drive API only | [G14][G15] |
| Google | Business Plus | Includes Vault; ≤300 users; 14-day trial | $22 annual / $26.40 Flexible | Needed for Vault fixtures | [G14][G15] |
| Google | Free dev domain | Only Education demo domains (Classroom-oriented) or via Partner Advantage; no general free Workspace dev sandbox found | — | Not suitable | [G17] |
| Slack | Developer sandbox | Free; Enterprise org; up to 2 active, 10 per 30 days; 6 months (basic: 1 month); 8 members; Free-plan message/file policies; Discovery API not available unless partner program; Developer Program Agreement bars production use and use to "monitor the availability, performance or functionality" or benchmarking without consent | $0 | Building only | [S14][S16][S23] |
| Slack | Partner sandbox | Salesforce Partner Program + Developer Program; 45 users, 10 workspaces, no message limits | UNVERIFIED | Possible route to Discovery API (UNVERIFIED) | [S15] |
| Slack | Free | 90-day visible history, data >1 year deleted; public-channel export only | $0 | Short-horizon Web API fixtures | [S13][S17] |
| Slack | Pro | Public-channel export; private/DM export by application | $8.75 monthly / $7.25 annual per user/month | Web API + basic export | [S17][S11] |
| Slack | Business+ | Can apply for all-conversation and scheduled exports | $18 monthly / $15 annual | Export fixtures | [S17][S11] |
| Slack | Enterprise (Grid / Enterprise+) | Discovery API, Admin Oversight API | "Contact sales" | Discovery fixtures | [S9][S10][S17] |

**Recommendation (cheapest lawful steady state, monthly):**

- **Microsoft 365:** 3 × Business Basic on an annual term, billed monthly. That is US$21.00, or
  about US$22.05 with the 5% surcharge. Three users give a sender, a recipient and a third chat
  member.
  - Add one Business Premium or E5 seat (US$22 or US$60) only when retention-dependent fixtures
    are built. Which SKU is needed is still UNVERIFIED.
  - Use the free E5 developer sandbox for development if the founder qualifies.
- **Google Workspace:** 2 × Business Plus on an annual plan for Vault coverage = US$44.00, or
  US$52.80 on Flexible. Without Vault: 2 × Business Starter Flexible = US$16.80. A domain name is
  needed (cost UNVERIFIED).
- **Slack:** 2 × Pro billed monthly = US$17.50, or US$0 on Free for the first 90-day-horizon
  tests.
  - The collector must be an **internal app** in the workspace so it keeps Tier 3 limits.
  - Discovery API coverage needs an Enterprise customer or partner arrangement — open question.
- **Total:** about **US$82.50/month** (M365 $21 + Google $44 + Slack $17.50). The lean variant
  without Vault, using Slack Free, is about **US$37.80/month**. Using Slack Pro instead of Free
  makes it about US$55.30. Do not use the free developer sandboxes for production monitoring.

---

## Evidence-type catalogue

Fixture types EvidenceMesh should seed and reconcile. Each row gives the API that exposes it.

| # | Provider | Evidence/artefact fixture | Exposing API |
|---|---|---|---|
| 1 | M365 | Plain inbound message with custom `X-` header | Graph `messages` + `internetMessageHeaders` [M8] |
| 2 | M365 | Message moved between folders (ID stability, default vs immutable) | Graph + `Prefer: IdType="ImmutableId"` [M4] |
| 3 | M365 | Draft edited several times then sent (only final state expected) | Graph `messages` (`isDraft`, `lastModifiedDateTime`) [M8] |
| 4 | M365 | Message deleted → Deleted Items → shift-deleted (Recoverable Items) | Graph `deleteditems`, `recoverableitemsdeletions` [M7] |
| 5 | M365 | Large file attachment (>3 MB, ≤150 MB) | Graph attachments / upload session [M5][M6] |
| 6 | M365 | Item attachment (email inside email, nested) | Graph `itemAttachment` `$expand`, `/$value` [M6] |
| 7 | M365 | Reference (cloud link) attachment | Graph `referenceAttachment` (expect 405 on `$value`) [M6] |
| 8 | M365 | >5,000 messages in folder with delta `$filter` (truncation probe) | Graph message delta [M3] |
| 9 | M365 | >275 and >1,000 search hits in one folder (search cap probe) | Graph `$search` [M10][V1] |
| 10 | M365 | MIME round-trip hash of seeded message | Graph `/$value` [M9] |
| 11 | M365 | OneDrive file with 5 versions, one restored | Graph `versions` [M13] |
| 12 | M365 | File renamed twice + moved (delta collapse) | Graph drive delta [M14] |
| 13 | M365 | File deleted (delta `deleted` facet, missing `name`) | Graph drive delta [M14] |
| 14 | M365 | Versions exceeding library limit (silent trimming) | Graph `versions` + SharePoint limits [M15] |
| 15 | M365 | Teams 1:1 chat message edited (with/without retention policy) | `getAllMessages`, `getAllRetainedMessages` [M16] |
| 16 | M365 | Teams chat message soft-deleted, collected at day 1 and day 22 | `getAllMessages` (`deletedDateTime`), retained APIs [M16][M23] |
| 17 | M365 | Channel threaded reply edited after a reaction | `channels/getAllMessages`, `messageHistory` [M16][M19] |
| 18 | M365 | Custom-emoji reaction added then changed | `chatMessageReaction.displayName/reactionContentUrl` [M29-RSS] |
| 19 | M365 | Inline image (hosted content) in chat | `hostedContents/$value` [M12] |
| 20 | M365 | Forwarded message / Loop component attachment | `chatMessageAttachment` content types [M29-RSS] |
| 21 | M365 | System/control message (member added) | `$filter=messageType eq 'systemEventMessage'` [M17] |
| 22 | M365 | Purview eDiscovery export (PST vs MSG; with `allDocumentVersions`, `cloudAttachments`) | `exportResult` [M24] |
| 23 | Google | Message in TRASH and SPAM (`includeSpamTrash`) | Gmail `messages.list` [G1] |
| 24 | Google | Message with back-dated `Date` header vs `internalDate` (imported) | Gmail `messages.insert/import`, `internalDate` [G1] |
| 25 | Google | Multi-label thread; label removed later | Gmail `threads.get`, `history.list` [G1] |
| 26 | Google | `raw` RFC 2822 hash of seeded message | Gmail `messages.get?format=raw` [G1] |
| 27 | Google | History gap: stale `historyId` → 404 → full sync | Gmail `history.list` [G1] |
| 28 | Google | Binary file with >100 revisions, some `keepForever` | Drive `revisions.list` [G2][G8] |
| 29 | Google | Google Doc with long revision history (incomplete-list probe) | Drive `revisions.list`, `exportLinks` [G8] |
| 30 | Google | Google Sheet export >10 MB | Drive `files.export` [G2] |
| 31 | Google | Trashed then restored file | Drive `files.list` / `changes.list` [G2] |
| 32 | Google | Vault export of held user (MBOX and PST) with linked Drive files | Vault `exports.create` (`exportLinkedDriveFiles`) [G3][G10] |
| 33 | Google | Vault Drive export with `versionDate` | Vault `DriveOptions.versionDate` [G3] |
| 34 | Slack | Channel message edited twice (only last text + `edited.ts` expected) | `conversations.history` [S1][S7] |
| 35 | Slack | Threaded reply edited after reaction | `conversations.replies`, `reactions.get` [S2][S7] |
| 36 | Slack | Thread whose replies were all deleted (parent keeps `thread_ts`) | `conversations.replies` [S8] |
| 37 | Slack | Message deleted (absent in Web API, present in export if retention keeps) | Web API vs export [S7][S12] |
| 38 | Slack | Reaction by >N users (truncated reactor list) | `reactions` on message [S7] |
| 39 | Slack | File shared in channel (export has link, not file) | `files`, export [S12] |
| 40 | Slack | Messages at exact `oldest`/`latest` boundaries (`inclusive`) | `conversations.history` [S1] |
| 41 | Slack | Public vs private channel vs DM in Pro/Business+ export | Workspace export [S11] |
| 42 | Slack | Edited/deleted message via Discovery API (Enterprise only) | Discovery API [S9] |

---

## Sources

All accessed 2026-12-15.

**Microsoft**
- [M1] https://learn.microsoft.com/en-us/graph/api/user-list-messages?view=graph-rest-1.0 (updated 2026-06-19)
- [M2] https://learn.microsoft.com/en-us/graph/api/message-delta?view=graph-rest-1.0
- [M3] https://learn.microsoft.com/en-us/graph/delta-query-messages
- [M4] https://learn.microsoft.com/en-us/graph/outlook-immutable-id
- [M5] https://learn.microsoft.com/en-us/graph/outlook-large-attachments
- [M6] https://learn.microsoft.com/en-us/graph/api/attachment-get?view=graph-rest-1.0
- [M7] https://learn.microsoft.com/en-us/graph/api/resources/mailfolder?view=graph-rest-1.0
- [M8] https://learn.microsoft.com/en-us/graph/api/resources/message?view=graph-rest-1.0
- [M9] https://learn.microsoft.com/en-us/graph/outlook-get-mime-message
- [M10] https://learn.microsoft.com/en-us/graph/search-query-parameter
- [M11] https://learn.microsoft.com/en-us/graph/search-concept-messages
- [M12] https://learn.microsoft.com/en-us/graph/throttling-limits (updated 2026-11-19)
- [M13] https://learn.microsoft.com/en-us/graph/api/driveitem-list-versions?view=graph-rest-1.0
- [M14] https://learn.microsoft.com/en-us/graph/api/driveitem-delta?view=graph-rest-1.0
- [M15] https://learn.microsoft.com/en-us/sharepoint/document-library-version-history-limits
- [M16] https://learn.microsoft.com/en-us/microsoftteams/export-teams-content (updated 2026-12-09)
- [M17] https://learn.microsoft.com/en-us/graph/api/chats-getallmessages?view=graph-rest-1.0
- [M18] https://learn.microsoft.com/en-us/graph/api/chatmessage-delta?view=graph-rest-1.0
- [M19] https://learn.microsoft.com/en-us/graph/api/resources/chatmessage?view=graph-rest-1.0
- [M20] https://learn.microsoft.com/en-us/graph/api/chat-list-messages?view=graph-rest-1.0
- [M21] https://learn.microsoft.com/en-us/graph/metered-api-list
- [M22] https://learn.microsoft.com/en-us/graph/api/chat-post-messages?view=graph-rest-1.0
- [M23] https://learn.microsoft.com/en-us/graph/api/chatmessage-softdelete?view=graph-rest-1.0
- [M24] https://learn.microsoft.com/en-us/graph/api/security-ediscoverysearch-exportresult?view=graph-rest-1.0
- [M25] https://learn.microsoft.com/en-us/graph/api/resources/ediscovery-ediscoveryapioverview?view=graph-rest-1.0
- [M26] https://learn.microsoft.com/en-us/purview/ediscovery-legacy-retirement (updated 2026-12-08)
- [M27] https://learn.microsoft.com/en-us/graph/api/mailbox-exportitems?view=graph-rest-1.0
- [M28] https://learn.microsoft.com/en-us/graph/versioning-and-support
- [M29] https://developer.microsoft.com/en-us/graph/changelog — [M29-RSS] https://developer.microsoft.com/en-us/graph/changelog/rss (individual dated entries cited by date)
- [M30] https://github.com/microsoftgraph/msgraph-metadata (README and `openapi/v1.0/openapi.yaml` fetched via raw.githubusercontent.com)
- [M31] https://graph.microsoft.com/v1.0/$metadata
- [M32] https://techcommunity.microsoft.com/blog/exchange/exchange-online-ews-your-time-is-almost-up/4492361 (published 2026-02-05)
- [M33] https://learn.microsoft.com/en-us/office/developer-program/microsoft-365-developer-program-faq (updated 2026-12-11)
- [M34] https://learn.microsoft.com/en-us/office/developer-program/terms-and-conditions (last updated 2026-02-23)
- [M35] https://www.microsoft.com/licensing/news/2026-m365-packaging-pricing-updates
- [M36] https://learn.microsoft.com/en-us/partner-center/announcements/2025-march *(search summary)*
- [M37] https://devblogs.microsoft.com/microsoft365dev/stay-ahead-of-the-game-with-the-latest-updates-to-the-microsoft-365-developer-program/ *(search summary)*

**Google**
- [G1] https://www.googleapis.com/discovery/v1/apis/gmail/v1/rest (revision 20261210)
- [G2] https://www.googleapis.com/discovery/v1/apis/drive/v3/rest (revision 20261211)
- [G3] https://vault.googleapis.com/$discovery/rest?version=v1 (revision 20261210)
- [G4] https://developers.google.com/workspace/gmail/api/reference/quota
- [G5] https://developers.google.com/workspace/gmail/api/guides/quotas
- [G6] https://developers.google.com/workspace/gmail/release-notes ; feed https://developers.google.com/feeds/gmail-release-notes.xml
- [G7] https://developers.google.com/workspace/drive/release-notes ; feed https://developers.google.com/feeds/drive-release-notes.xml
- [G8] https://developers.google.com/workspace/drive/api/guides/manage-revisions
- [G9] https://developers.google.com/workspace/vault/limits
- [G10] https://knowledge.workspace.google.com/vault/getting-started/whats-new-in-vault?hl=en
- [G11] https://developers.google.com/feeds/vault-release-notes.xml
- [G12] https://workspaceupdates.googleblog.com/feeds/posts/default (post "Expanded Google Vault support for external spaces and group conversations in Google Chat", 2026-11-20: https://workspaceupdates.googleblog.com/2026/11/expanded-google-vault-support-for-external-spaces-and-group-conversations-in-Google-Chat.html, read from the feed)
- [G13] https://knowledge.workspace.google.com/admin/migrate/export-all-your-organizations-data
- [G14] https://workspace.google.com/pricing
- [G15] https://knowledge.workspace.google.com/admin/billing/ai-features-and-pricing-updates-for-google-workspace-business-editions?hl=en *(search summary)*
- [G16] https://developers.google.com/feeds/workspace-release-notes.xml ; https://developers.google.com/feeds/admin-sdk-release-notes.xml
- [G17] https://support.google.com/a/answer/6254870 *(search summary)*
- [G18] https://support.google.com/vault/answer/2473458 *(search summary)*
- [G19] https://workspaceupdates.googleblog.com/2026/06/streamline-your-data-backups-with-incremental-exports-for-Google-Workspace.html

**Slack**
- [S1] https://docs.slack.dev/reference/methods/conversations.history
- [S2] https://docs.slack.dev/reference/methods/conversations.replies
- [S3] https://docs.slack.dev/apis/web-api/rate-limits
- [S4] https://docs.slack.dev/changelog/2025/05/29/rate-limit-changes-for-non-marketplace-apps (also https://docs.slack.dev/changelog/2025/06/03/rate-limits-clarity)
- [S5] https://api.slack.com/changelog.rss
- [S6] https://docs.slack.dev/changelog/rss.xml ; https://docs.slack.dev/changelog/atom.xml ; https://docs.slack.dev/changelog/
- [S7] https://docs.slack.dev/reference/events/message (and `/message_changed`, `/message_deleted`)
- [S8] https://docs.slack.dev/messaging/retrieving-messages
- [S9] https://slack.com/help/articles/360002079527-A-guide-to-Slacks-Discovery-APIs
- [S10] https://docs.slack.dev/admins/admin-oversight-api
- [S11] https://slack.com/help/articles/201658943-Export-your-workspace-data
- [S12] https://slack.com/help/articles/220556107-How-to-read-Slack-data-exports
- [S13] https://slack.com/help/articles/29414264463635 *(search summary)*
- [S14] https://docs.slack.dev/tools/developer-sandboxes/
- [S15] https://docs.slack.dev/tools/partner-sandboxes/
- [S16] https://slack.com/terms-of-service/slack-developer-program (last updated 2024-05-01)
- [S17] https://slack.com/pricing
- [S18] https://api.slack.com/changelog/2024-04-a-better-way-to-upload-files-is-here-to-stay ; https://docs.slack.dev/changelog/2025/03/17/files-upload-extension
- [S19] https://api.slack.com/changelog/2023-07-its-later-already-for-stars-and-reminders
- [S20] https://docs.slack.dev/changelog/2025/08/26/field-deprecation
- [S21] https://docs.slack.dev/changelog/2025/12/08/classic-apps-deprecation-paused
- [S22] https://github.com/slackapi/slack-api-specs
- [S23] https://slack.com/blog/developers/developer-program-launch *(search summary; launch dated 2025-02-05)*

**Forensic vendors**
- [V1] https://metaspikedocs.pages.dev/fec/known-provider-limitations/
- [V2] https://relativitydev.github.io/relativity-trace-documentation/docs/administrator_guide/collection/all_data_sources/chat_data_sources/microsoft_office_365_teams_chat_via_collect.html *(search summary: "Last version of edited messages is captured")*
- [V3] https://help.relativity.com/RelativityOne/Content/Relativity/Processing/SupportedFileTypes-Teams.htm *(search summary: edited/deleted messages consolidated during RSMF conversion, so counts differ)*
- [V4] https://learn.microsoft.com/en-us/purview/edisc-search-teams *(search summary: reactions before 2022-06-01 unavailable; reaction history needs legal hold)*

### Documented limits from forensic vendors (section D)

- **Metaspike FEC** [V1] lists four limitations and says they "are not specific to Forensic Email
  Collector (FEC) but apply globally to all email clients":
  - Yahoo/AOL IMAP caps folder listings at 100,000 items per subfolder.
  - Yahoo/AOL In-place Search is capped at 1,000 items per subfolder.
  - Graph `search` is limited to 275 items per subfolder. FEC defaults to `filter` for this
    reason.
  - Some on-prem Exchange 2013 versions cap In-place search at 250 items.
- **Relativity** (search summaries only):
  - The Trace Teams collection captures only the last version of edited messages [V2].
  - RelativityOne processing consolidates edited and deleted Teams messages, so counts differ
    between raw and RSMF [V3].
- **Vendor partner caveat.** Slack itself warns that Discovery API partners "may not support
  the collection of all of the data" [S9].
- These vendor statements are signals, not provider documentation. EvidenceMesh fixtures should
  test each one directly.

---

## Confidence

- **High:**
  - Limits quoted directly from provider docs fetched today [M1–M28][G1–G9][S1–S16].
  - Change-feed entries read from the raw RSS/Atom feeds [M29-RSS][S5][S6].
  - Discovery-document field descriptions [G1–G3].
- **Medium:**
  - Prices: the pricing pages change often, and regional prices vary.
  - The Slack rate-limit enforcement history: the edited announcement wording differs between
    the feed and the current page.
  - The Teams metering removal: one Microsoft page.
- **Low / search-summary only:** [M36][M37][G15][G17][G18][S13][S23][V2–V4].
- **UNVERIFIED:**
  - Which M365 SKU minimally enables Teams retention policies and eDiscovery Graph API for
    fixtures.
  - Slack Discovery API method reference and rate limits.
  - Partner sandbox cost and Discovery API availability in partner sandboxes.
  - Whether Google Business editions can be mixed in one tenant.
  - Domain registration cost.
  - Gmail/Drive trash auto-delete windows (not re-checked).

## Open questions

1. Does running a continuous, customer-facing drift monitor in an M365 E5 dev sandbox count as
   "production use" [M34]? Working assumption: yes. Use paid tenants for production.
2. Which M365 SKU is the minimum for:
   - Teams retention policies, so `getAllRetainedMessages` shows edit history [M16]; and
   - Purview eDiscovery Graph APIs [M25]?
3. Can an internal Slack app in EvidenceMesh-owned workspaces keep Tier 3 limits forever? Slack
   reserves the right to change this, and the 2026-03-03 enforcement idea was announced and then
   withdrawn [S4][S5].
4. How can EvidenceMesh get lawful Discovery API access for testing: an Enterprise customer's
   org, Slack's partner program, or a partner sandboxes route [S14][S15]?
5. Does Google's 2027-02-01 rule for "external AI agents or similar access tools" [G6] cover a
   deterministic collector? EvidenceMesh does not use AI to collect.
6. The Graph `$search` cap: is it 275 per subfolder [V1] or up to 1,000 [M10]? It needs an
   empirical fixture.
7. Can Recoverable Items subfolders beyond `recoverableitemsdeletions` be reached through Graph
   [M7]?
8. Vault export retention (15 days) and the provider-supplied MD5 [G3][G18]: how do we
   independently hash on download?

## Implications for EvidenceMesh

1. **Test silent caps, not just errors.** Build probes that cross every documented cap and check
   the count against ground truth:
   - 5,000 (Graph delta `$filter`), 275/1,000 (search), 8 months (Teams delta);
   - 21/30 days (Teams deletes), 200/100/30 days (Drive revisions), 10 MB (Drive export);
   - 15 objects / 1 per minute (Slack non-Marketplace).
2. **Run a change watcher with four inputs.** None of them is enough alone:
   - Graph changelog RSS;
   - nightly diffs of `$metadata`, `msgraph-metadata` OpenAPI and Google Discovery documents
     (including `revision` and description text — limits live in descriptions);
   - Google Atom release-note feeds and the Workspace Updates feed;
   - Slack changelog RSS/Atom.
   Treat enum additions and new paging as **drift candidates** even though Microsoft calls them
   backward compatible [M28].
3. **Behaviour tests are required for Slack.** There is no maintained schema [S22].
4. **Plan the collector identity per provider:**
   - Slack: an internal app per test workspace (rate limits).
   - Teams: delegated tokens for seeding (application send is migration-only [M22]).
   - M365 mail: immutable IDs.
   - Google: a dedicated Cloud project with quota headroom before Scaled-Tier changes in April
     2027.
5. **Retention configuration is part of ground truth.** Edit and delete evidence in Teams, Slack
   and Vault exists only if retention or holds are configured [M16][S12][S9][G10]. Each test run
   must record and sign the tenant's retention and hold settings alongside results.
6. **Budget:**
   - About US$80/month for steady-state paid tenants. Free dev sandboxes are only for building.
   - Slack Discovery API needs a design partner with an Enterprise org, or Slack partner
     status. Make this an early customer-discovery question.
7. **Sell the change log as the product.** The 23 verified changes above show that a provider
   change affecting evidence completeness lands roughly every 1–2 months across the three
   providers. A public "cloud evidence behaviour changelog" is a credible marketing asset.
