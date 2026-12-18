# Legal & terms-of-service open questions (not legal advice)

This file collects legal and terms-of-service questions raised during research. Nothing here is legal advice. A qualified lawyer must review these questions before launch.

## Provider ToS (from 02-provider-apis)

Source details are in `docs/research/02-provider-apis.md`. All sources were accessed 2026-12-15.

### Microsoft 365

1. **Dev sandbox and "production use".** The Microsoft 365 Developer Program terms (last updated
   2026-02-23) say: "You may not use the Services for production use". They also bar renting,
   leasing, reselling or sublicensing the Services to third parties.
   (https://learn.microsoft.com/en-us/office/developer-program/terms-and-conditions)
   - Is a continuous, customer-facing drift-monitoring service run from an E5 developer sandbox
     "production use"?
   - Is publishing signed validation results from it a "use for the benefit of" third parties?
   - Working assumption: yes to both. Use dev sandboxes only to build EvidenceMesh, and use paid
     tenants for monitoring.
2. **Commercial tenant terms for synthetic data.** Do the Microsoft Product Terms or the Online
   Services terms limit automated creation of synthetic mail, chat and files, or benchmarking and
   publishing service behaviour? Not reviewed (UNVERIFIED).
3. **Accounts that are not real people.** Does licensing named test users that are not real
   people comply with per-user licensing rules (for example Business Basic)?
4. **Seeding with delegated tokens.** Teams message seeding needs delegated tokens for each test
   user. Application sends are allowed only in migration mode (`Teamwork.Migrate.All`).
   - Are automated sign-ins to test users acceptable under the terms and Entra policies?
   - Is any MFA or Conditional Access exemption acceptable for a test tenant?

### Google Workspace

5. **"External AI agents or similar access tools".** From 2027-02-01, these must use Workspace
   MCP servers or `gwscli`, and when calling REST directly they get Standard Tier quotas.
   (https://developers.google.com/workspace/gmail/release-notes)
   - Is a deterministic, non-AI evidence collector an "access tool" under this rule?
   - Does Google define "external" anywhere?
6. **Google APIs Terms of Service and Workspace terms.** Do they restrict:
   - automated synthetic data generation;
   - benchmarking or publishing API behaviour; or
   - using trial tenants (14-day trial) for commercial testing?
   Not reviewed (UNVERIFIED).
7. **Vault exports and test data.** Is a Vault export of EvidenceMesh-owned test data, re-published
   as signed evidence, subject to any confidentiality restriction?

### Slack

8. **Developer Program Agreement (last updated 2024-05-01).** Without Slack's prior written
   consent it bars using the Developer Services:
   - "for production purposes";
   - to "monitor the availability, performance or functionality of the Developer Services"; or
   - "for any other benchmarking or competitive purposes".
   It also bars submitting personal data.
   (https://slack.com/terms-of-service/slack-developer-program)
   - Working assumption: EvidenceMesh **must not** run drift monitoring in Slack developer
     sandboxes without written consent.
   - Should we ask Slack for consent?
9. **Paid-plan terms.** Do the Slack Main Services Agreement or Acceptable Use Policy (both hosted
   as Salesforce PDFs) contain similar benchmarking or monitoring restrictions for paid
   workspaces? Not reviewed (UNVERIFIED).
10. **API Terms of Service (updated 2025-05-29).**
    - The terms say commercial distribution must go through the Slack Marketplace and add
      Discovery API–specific terms.
    - Can EvidenceMesh use an *internal* app in its own workspaces, and also offer customers a
      collector, without Marketplace listing?
    - What do the Discovery API terms allow for a validation vendor? Discovery use is limited to
      "eDiscovery, archiving, and DLP" use cases.
11. **Discovery API access.** Lawful access for testing appears to need an Enterprise customer
    org or Slack partner status. Can a design-partner customer lawfully let EvidenceMesh test in
    their Enterprise org, and what data processing agreement is needed?

### Cross-provider

12. **Publishing a "provider behaviour changelog".** Could a public changelog derived from testing
    provider services breach any provider's terms (benchmark or publicity clauses) or create
    trademark issues?
    _Update 2026-12-16:_ `emctl changelog` now generates the changelog as files
    (`docs/user-guide/PUBLIC_CHANGELOG.md`). Nothing is published; this question still gates
    publication.
13. **Retention of signed test results.** Seeded fixtures contain no personal data. Confirm that
    test-user display names and email addresses in signed manifests are not personal data under
    GDPR. The founder is in Pakistan and sells internationally.

### Added 2026-12-15 with the Microsoft Graph mail connector

14. **Microsoft APIs Terms of Use for automated drift monitoring.** The mail connector
    (`internal/provider/m365`, `docs/providers/m365-mail.md`) seeds drafts into a dedicated test
    mailbox and lists them back on a schedule with two app-only registrations (Mail.ReadWrite for
    the seeder, Mail.Read for the collector, scoped with RBAC for Applications). Do the Microsoft
    APIs Terms of Use, or the Product Terms for a paid tenant, restrict running this continuously
    as a commercial service, or publishing signed results about Graph's behaviour? Not reviewed
    (UNVERIFIED). Nothing has been run against Microsoft yet; all tests use a local fake.
15. **Test-mailbox content inside evidence packs.** Packs carry raw Graph responses and
    attachment bytes as captures, and ground truth records the test mailbox address. All of it is
    EvidenceMesh-authored synthetic data in a dedicated mailbox. Confirm with item 13 that this
    holds no personal data, and decide how long packs are kept.

### Added 2026-12-15 with the Slack channel-message connector

16. **Slack API Terms and Developer Policy for automated drift monitoring.** The connector seeds
    a dedicated public channel with a test user's token. It then reads the channel back on a
    schedule with a bot token (`docs/providers/slack-messages.md`). Two questions:
    - Do the API Terms (updated 2025-05-29) or the Developer Policy restrict running this
      continuously as a commercial service?
    - Do they restrict publishing signed test results about how the Slack API behaves?

    Not reviewed (UNVERIFIED). Nothing has been run against Slack yet.
17. **Internal app versus distributed app for customers.** EvidenceMesh's own test workspace
    uses an internal app, which keeps the normal rate tiers. A collector installed in a
    customer's workspace would be a distributed app. Without a Marketplace listing, a
    distributed app gets Tier 1 (one request a minute) and 15 items per history or replies page
    (Slack changelog, 2025-05-29). Questions:
    - Is a Marketplace listing required, or advisable?
    - Can each customer instead create their own internal app from a manifest we supply?

    This extends item 10.
18. **Dedicated test user and seat.** Does a non-human "test user" member, whose user token is
    used for seeding, comply with the workspace plan's seat licence and the Acceptable Use
    Policy?
19. **Message and file captures in evidence packs.** Packs hold raw Slack API responses,
    including user IDs and file URLs, and the downloaded file bytes. All of this is synthetic
    content written by EvidenceMesh in a dedicated workspace. Together with item 13:
    - confirm that it holds no personal data;
    - decide how long packs are kept, and whether they may be shared with customers.
20. **Free-plan data deletion.** Free workspaces delete messages and files older than one year
    (from 2024-08-26; `docs/research/02-provider-apis.md` [S13]).
    Is it acceptable to keep ground truth and captures for content that Slack itself has deleted?
    Or should test results from a Free workspace be marked as short-horizon only?

### Added 2026-12-15 with the Gmail connector

21. **Restricted scopes.** Two questions about the Google API Services User Data Policy and its
    restricted-scope verification and security assessment:
    - Does an internal service account with domain-wide delegation, authorised by an admin and
      using `gmail.modify` and `gmail.readonly` (both restricted) on our own test tenant, fall
      under them?
    - Does selling the monitoring service change the answer?

    See `docs/providers/gmail-messages.md`.
22. **Customer-run deployments.** When a customer runs EvidenceMesh with domain-wide delegation
    in their own tenant, is the app "ours", which would need verification, or theirs?
23. **Workspace terms.** Do the Google Workspace Terms or the Acceptable Use Policy allow
    automated, synthetic test traffic, and test mailboxes, in a paid tenant used only for
    monitoring?
24. **Developer policies.** Do the Google APIs Terms of Service or the developer policies restrict
    either of these:
    - automated use;
    - benchmarking that compares how provider APIs behave?

    Does any upcoming policy for automated or AI agents (item 5) apply to a deterministic
    collector?
25. **Key-based or keyless delegation.** Google discourages service-account keys, and an org
    policy can block them. Is keyless signing (IAM Credentials signJwt) required or advisable, and
    does it change any terms? The connector signs through `crypto.Signer`, so either works.
26. **Quota and billing.** Does sustained monitoring stay within the default quotas (6,000 units a
    minute per user)? If not, which paid or scaled tiers are needed, and under which terms?
27. **Fonts in PDF reports.** *Changed 2026-12-16 (ADR-0019).* The original question (glyph
    widths extracted from Adobe's Core 35 AFM files, then in `internal/report/pdf/metrics.go`) no
    longer applies: the Adobe data was removed. The PDFs now embed subsets of the Go fonts (Go
    Regular, Go Bold, Go Mono, from `golang.org/x/image`), under a BSD-style licence whose condition
    reads "Redistributions in binary form must reproduce the above copyright notice, this list of
    conditions and the following disclaimer in the documentation and/or other materials provided
    with the distribution" (`font/gofont/ttfs/README`, read 2026-12-16). Each embedded subset keeps the
    font's `name` table (copyright, name ID 0; licence, name ID 13), and
    `docs/legal/THIRD_PARTY_NOTICES.md` reproduces the full licence. Open: does a report PDF sent
    to a customer count as a binary redistribution of the font, and if so, is the notice inside
    the embedded font enough, or must the licence text also travel with the PDF or the product
    documentation we give customers? The same notices file covers the embedded sRGB ICC profile
    (sRGB2014.icc, International Color Consortium; terms in that file).

### Added 2026-12-18 with the msgraph-metadata and Admin SDK watcher sources and the feeds

28. **Excerpts of Google Discovery documents as test fixtures.** The watcher's tests keep a small
    trimmed excerpt of the Admin SDK Reports API Discovery document
    (`internal/watch/testdata/sources/admin-reports-v1.excerpt.json`, fetched 2026-12-18 from
    `https://www.googleapis.com/discovery/v1/apis/admin/reports_v1/rest`). The document itself
    states no licence, and we did not find the terms that cover Discovery documents (UNVERIFIED).
    Is keeping such an excerpt in a public repository allowed, or must it be replaced by a
    synthetic document of the same shape? (The msgraph-metadata excerpts are under the MIT
    licence of `microsoftgraph/msgraph-metadata`.)
29. **Vendor feed to a third party.** The vendor feed preview (F-FEED-03,
    `docs/architecture/FEEDS.md` §4) gives a tool vendor signed manifests that name test tenants,
    and records collected from them. Over simulator data there is nothing to protect. Before it
    carries runs against real test tenants: does sharing those records with a vendor need terms
    with the vendor (confidentiality, use limits), and do any provider terms restrict passing on
    data read through their APIs, even test data?

### Added 2026-12-18 with the tamper-evident audit log (ADR-0021)

30. **Personal data in an append-only audit log.** Each audit entry records the caller's OIDC
    subject, e-mail address, role, client IP address and a truncated user agent, and the log is
    append-only by design (deleting an entry is what it must detect). Open: what lawful basis and
    retention period apply (NFR-PRIV-02 lists audit logs as personal data); how a data-subject
    erasure or rectification request is answered for an append-only log (for example: keep the
    entry, record the request, or pseudonymise identifiers before they are logged, which would
    change the log format); whether customers' auditors may see other users' IP addresses through
    an External Auditor grant that includes the audit log; and what the privacy notice must say.
31. **Patent position of the audit log mechanism.** ADR-0021 chose an RFC 6962 Merkle tree over the
    entries with tree heads signed on demand, following 05-ip.md design-around 1, *provisionally*.
    The founder must have a patent attorney check US8510566B1 (status and claims) and Guardtime's
    KSI family before public launch; ADR-0021 "How to reverse" lists the fallback designs.

### Added 2026-12-18 with server-side pack generation (ADR-0024)

34. **Signing in the customer's name on a hosted server.** With `emserver --kms-key` the server
    signs period packs with the publisher key of the organisation whose store it serves. When
    EvidenceMesh hosts that server (or the KMS key) for a customer, who is the "publisher" of the
    pack, and what must the contract say about signing authority, key custody (whose AWS account
    holds the key), who may trigger a signature (`pack:generate`), and liability for a pack signed
    by a compromised server? Not legal advice; needs counsel before a hosted offering.
35. **Generated packs kept on the server.** A generated pack (every run pack of the period,
    including raw provider items from test tenants) is kept in the store's `jobs/` directory for
    the retention period (7 days by default) and can be downloaded by any `pack:generate` caller
    of that organisation. Open: whether data-processing terms must name this copy and its
    retention, and whether customers need a shorter or zero retention option.

### Added 2026-12-18 with plan-before-seed and plan versioning (ADR-0026)

_(Items 32–33 and 36–37 are reserved: not used on this branch.)_

38. **Does pre-registration as built meet "in advance" for a customer's accreditation?** Under
    `rs-1.8.0` the test definition, including the expected ground truth and the acceptance rules,
    is signed and RFC 3161 time-stamped before the first seed request (V23). FSR Code 24.8.1 asks
    for acceptance criteria "established in advance of the experimental part of the validation
    study". Whether an assessor (UKAS or another accreditation body) treats this pre-registration,
    made by the tool's publisher rather than by the customer, as the customer's own
    "established in advance" is not known. Ask an assessor or a customer's quality manager.
    Wording rule still applies: the pack is validation evidence for the customer's own
    verification, not a statement that a method is valid.
39. **Provider audit logs to corroborate seed times.** V23 proves the pre-registration's time with
    a trusted time-stamp, but the first seed request time is the publisher's clock. The providers'
    own creation times or audit logs (Microsoft Purview audit, Google Workspace admin audit, Slack
    audit logs) could corroborate it independently. Open: whether their terms allow using those
    records as evidence in packs, which extra scopes or plans that needs (Slack audit logs need an
    Enterprise plan: UNVERIFIED), and whether it conflicts with least-privilege (CLAUDE.md rule 7).
