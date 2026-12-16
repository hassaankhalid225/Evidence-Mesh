# Alerts (M4)

EvidenceMesh tells an operator when the drift state of a test stream changes or when a scheduled
slot got no run. Alerts are **test results**, not verdicts about any case or any tool's fitness:
every alert carries that statement (`note`).

Code: `internal/alert`; commands: `emctl alerts`, `emctl schedule --alerts | --alert-webhook URL | --alert-chat slack|teams | --alert-email-to ADDRS | --alert-routes FILE`.

## 1. Source: the ledger is the outbox

Every alert is derived from one drift-ledger entry (`internal/drift`):

| Ledger entry | Alert kind | Severity |
|---|---|---|
| Drift transition to `confirmed` | `drift` | high |
| Drift transition to `flaky` | `drift` | medium |
| Drift transition to `suspected` | `drift` | low |
| Drift transition to `resolved` | `drift` | info |
| Gap `missed` or `failed` | `gap` | medium |
| Gap `skipped` | `gap` | low |
| Run with verdict `SEED_INCOMPLETE` (seeded ground truth not proven intact; PRD FR-SEED-02) | `seed-incomplete` | medium |

A `seed-incomplete` alert is an ops alert: the run gave no PASS/FAIL and changed no drift state,
and the fixture has to be re-seeded. It names the run and the seeded items not proven present
(`seed`). Other runs without transitions yield no alert. One more kind, `test`, comes from no ledger entry (see
"Delivery test" below). The mapping is fixed; alerts decide nothing
(ground rule 5). A `drift` alert says whether **our own configuration** changed between the runs
(`drift.configChanged`); if it did, check that before blaming the provider.

`id` is the first 16 bytes (hex) of SHA-256 of `"<entry hash>:<index>"`, where index is the
transition's position in the entry. The same ledger always gives the same alerts with the same IDs.

## 2. Delivery: at least once, cursor in the store

`<store>/alerts.state.json` holds `{version, next, headHash}`: the next ledger entry to process and
the hash of the last processed one. `alert.Dispatch` processes entries in order and moves the
cursor only after every sink accepted every alert of an entry. A failed delivery stops there; the
next run retries the same entry, so a receiver may see an alert twice and must deduplicate by
`id`.

If the ledger no longer contains the cursor's entry with the same hash, `Dispatch` refuses
(`ErrLedgerReplaced`): alerts were sent from a history that has since been replaced. Investigate
(the published heads, P11, tell you whether the ledger was rebuilt) before deleting the cursor file.

In `emctl schedule`, alerts go out after every job and are best effort: a receiver being down never
stops evidence collection; undelivered alerts stay behind the cursor.

## 3. Sinks

- **Text** (always): one line per alert on standard output.
- **JSON lines** (`alert.JSONLSink`): canonical JSON per line, for example to an append-only file.
- **Signed webhook** (`--webhook URL` / `--alert-webhook URL`): `POST` of the alert as RFC 8785
  canonical JSON, `Content-Type: application/json`. The URL must be `https` (plain `http` only to a
  loopback host). Redirects are not followed. Error messages never repeat the URL (it may carry a
  token). The shared secret comes only from an environment variable (default
  `EVIDENCEMESH_ALERT_SECRET`, at least 32 bytes), never from a flag or a file in the repository.

- **Chat** (`--chat slack|teams` / `--alert-chat slack|teams`, `alert.Chat`): one readable message
  per alert in Slack or Microsoft Teams. The webhook URL is read only from an environment variable
  (default `EVIDENCEMESH_ALERT_CHAT_URL`), because these URLs carry their own secret. The same
  rules as the signed webhook apply: https only, no redirects, errors name the host and never the
  URL. Chat messages are not signed (the chat tool authenticates the sender by its URL), and chat
  tools do not deduplicate: after a retry an alert can appear twice, with the same alert ID.

- **Email** (`--email-to a@x,b@y --email-from alerts@x --smtp-addr host:port`, prefixed `--alert-`
  in `emctl schedule`; `alert.Email`): one plain-text message per alert over SMTP.
  - TLS is required: `--smtp-tls starttls` (default, usually port 587) refuses a server that does
    not offer STARTTLS, and `implicit` (usually port 465) speaks TLS from the first byte. Plain
    text is allowed only to a loopback address (a local relay). Certificates are checked against
    the system roots; TLS 1.2 or later.
  - `--smtp-user` turns on AUTH PLAIN, only ever over TLS (or loopback). The password comes only
    from an environment variable (default `EVIDENCEMESH_SMTP_PASSWORD`).
  - Headers: `Message-ID: <alert id@sender domain>`, so mail tools can drop the duplicates that
    at-least-once delivery can produce; `X-EvidenceMesh-Alert-Id`; `Auto-Submitted:
    auto-generated` (RFC 3834), so auto-responders do not answer. The subject is Q-encoded and
    stripped of line breaks; addresses must be plain addresses (no display names), so no value
    can add a header.
  - Body: UTF-8, quoted-printable, with the same facts and scope note as the chat messages.
  - A refused recipient or an unreachable server is an error: the cursor stays and the next
    dispatch retries.

### Routes: who gets which alert

The sinks above receive every alert at or above `--min-severity`. A **routes file**
(`--routes FILE`, `--alert-routes FILE` in `emctl schedule`; `alert.LoadRoutes`, `alert.Routed`)
adds destinations that receive only the alerts matching a filter, for example drift on Microsoft
365 mail to the mail-collection team and missed slots to operations (PRD UJ-5 subscriptions by
provider, evidence type, severity and state):

```yaml
version: 1
routes:
  - name: m365-mail-confirmed          # lower-case letters, digits, '-'
    match:
      providers: [m365]                # first part of the stream ID
      evidenceTypes: [mail]            # second part
      kinds: [drift]                   # drift, gap, seed-incomplete
      states: [confirmed, flaky]       # drift alerts only; gap alerts have no state
      minSeverity: medium              # info, low, medium, high
    email: {to: [dfir@lab.example]}    # SMTP server and sender from --smtp-addr, --email-from
  - name: ops-gaps
    match: {kinds: [gap], streams: ["gws/*/*/*"]}   # path.Match patterns; '*' stops at '/'
    chat: {format: slack, urlEnv: EVIDENCEMESH_OPS_SLACK_URL}
  - name: siem
    webhook: {url: "https://siem.lab.example/hook", secretEnv: EVIDENCEMESH_SIEM_SECRET}
```

- Every list is optional; an empty list matches everything, and the lists combine with AND. A
  route applies on top of `--min-severity`. The PRD default "confirmed only" is
  `states: [confirmed]` (or `minSeverity: high`); a route without a filter gets every alert.
- Each route has exactly one destination. The file holds no credentials: a chat URL and a webhook
  secret are read from the environment variables it names (a webhook without `secretEnv` uses
  `EVIDENCEMESH_ALERT_SECRET`). The file is checked as a whole before anything is sent: unknown
  fields, duplicate names, bad patterns, addresses with display names and missing environment
  variables are errors.
- Routing changes who is told, never the alert: the same alerts, IDs and cursor. An alert that a
  route does not match counts as accepted by that route. A matching route that fails stops
  delivery like any sink, so the entry is retried for every sink (receivers deduplicate by ID).
- `emctl alerts --routes FILE --dry-run` prints each pending alert with the routes it would go to
  (or `(no route)`), sends nothing and leaves the cursor where it is.

### Delivery test

`emctl alerts --test` (with the same destination flags and `--routes`) sends one alert of kind
`test`, severity `info`, to every destination: each sink and each route's destination whatever its
filter. It prints `ok` or `FAILED: <error>` per destination, tries them all, and exits 1 if any
failed. It reads no ledger and does not touch the cursor. The test alert's `stream` is
`(delivery test)`, its `ledgerSeq` is -1 (chat and email omit the ledger entry), its summary says
it carries no test result, and its ID is derived from the send time, so each test is a new alert
for receivers that deduplicate by ID. Receivers should accept and ignore kind `test`.



| | Slack incoming webhook | Microsoft Teams Workflows webhook |
|---|---|---|
| Body | `{"text": "..."}` in mrkdwn; `&`, `<`, `>` escaped as `&amp;`, `&lt;`, `&gt;` | `{"type":"message","attachments":[{"contentType":"application/vnd.microsoft.card.adaptive","contentUrl":null,"content":<Adaptive Card 1.2>}]}` |
| Content | title (severity, kind), stream, summary, facts (rule, signature, change, config changed or gap, alert ID, ledger entry, time), the scope note | the same, as TextBlocks and a FactSet; title colour `attention` for high, `warning` for medium |
| Rate | 1 message per second (short bursts allowed); we send at most 1 per second | throttled above 4 requests per second; we wait 300 ms between messages |
| Size | each text field capped at 1,000 characters | 28 KB message limit; each field capped at 1,000 characters, larger bodies refused |
| Success | HTTP 200 `ok` "in most cases"; we accept any 2xx | success status not documented (`UNVERIFIED`); we accept any 2xx |
| Errors | HTTP 400/403/404 with an error name; 429 with `Retry-After` when rate limited | not documented beyond throttling |

A refused or throttled message is an error: the cursor stays and the next dispatch retries
(`Retry-After` is not honoured within one dispatch; the scheduler's next job is minutes later).
Microsoft retired the Office 365 connector webhooks in Teams in May 2026; only Workflows
webhooks ("When a Teams webhook request is received") are supported. Adaptive Card text supports
a subset of Markdown, and alert text is not escaped for it: alert text is built by EvidenceMesh
from rule IDs and synthetic fixture signatures, so the worst case is odd formatting.

Sources:
- Slack, "Sending messages using incoming webhooks",
  https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks (accessed 2026-12-15).
- Slack, "Rate limits", https://docs.slack.dev/apis/web-api/rate-limits ("Incoming webhooks | 1
  per second"; HTTP 429 with `Retry-After`) (accessed 2026-12-15).
- Slack, "Formatting message text", https://docs.slack.dev/messaging/formatting-message-text
  (escaping of `&`, `<`, `>`) (accessed 2026-12-15).
- Microsoft, "Create an Incoming Webhook",
  https://learn.microsoft.com/en-us/microsoftteams/platform/webhooks-and-connectors/how-to/add-incoming-webhook
  (retired in May 2026; "The message size limit is 28 KB"; throttling above four requests per
  second) (accessed 2026-12-15).
- Microsoft, Teams connector reference, https://learn.microsoft.com/en-us/connectors/teams/
  ("When a Teams webhook request is received", POST only, Adaptive Card body schema with
  `contentUrl` null) (accessed 2026-12-15).
- Microsoft 365 Developer Blog, "Retirement of Office 365 connectors within Microsoft Teams",
  https://devblogs.microsoft.com/microsoft365dev/retirement-of-office-365-connectors-within-microsoft-teams/
  (rollout May 18–22, 2026) (accessed 2026-12-15).

Neither format has been tried against a live Slack workspace or Teams tenant yet (`UNVERIFIED`
in practice); tests use local receivers that check the documented shape.

### Webhook headers and verification

| Header | Value |
|---|---|
| `X-EvidenceMesh-Alert-Id` | the alert `id` (deduplicate on it) |
| `X-EvidenceMesh-Timestamp` | Unix seconds when sent |
| `X-EvidenceMesh-Signature` | `v1=` + hex HMAC-SHA256(secret, `<timestamp>` + `.` + `<raw body>`) |

A receiver recomputes the signature over the **raw** body bytes, compares in constant time, and
rejects timestamps more than a few minutes from its clock (replay protection). Go receivers can
call `alert.VerifySignature`. In Python:

```python
import hmac, hashlib, time
def verify(secret: bytes, ts: str, sig: str, body: bytes, tolerance=300) -> bool:
    if abs(time.time() - int(ts)) > tolerance:
        return False
    mac = hmac.new(secret, ts.encode() + b"." + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(sig, "v1=" + mac)
```

## 4. Payload (`https://evidencemesh.io/schemas/alert/v1`)

| Field | Meaning |
|---|---|
| `schema`, `id`, `kind` (`drift` / `gap` / `seed-incomplete` / `test`), `severity` | as above |
| `stream` | `provider/evidenceType/fixture/recipe` |
| `summary` | one plain-English line |
| `ledgerSeq`, `entryHash`, `at` | the source ledger entry and its time |
| `drift` | the `drift.Event` (rule, signature, from, to, run, configChanged) for `drift` alerts |
| `gap` | the `drift.Gap` (from, to, slots, reason, detail) for `gap` alerts |
| `seed` | `{runId, items}` for `seed-incomplete` alerts: the run and the sorted keys of the seeded items not proven present |
| `note` | fixed scope statement |

Alerts contain stream names, rule IDs and fixture item signatures from the synthetic test data,
never customer data (there is none in v1) and never credentials.

## 5. Not built yet

Alert digests and routes managed from the web app (an alerts page, M7).
The weekly summary of the same ledger is the Weekly Drift Report (`WEEKLY_REPORT.md`); it can be
emailed (`WEEKLY_REPORT.md` §6). Delivery from `emserver` (when the scheduler role moves there) will use the same cursor.
