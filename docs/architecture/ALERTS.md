# Alerts (M4)

EvidenceMesh tells an operator when the drift state of a test stream changes or when a scheduled
slot got no run. Alerts are **test results**, not verdicts about any case or any tool's fitness:
every alert carries that statement (`note`).

Code: `internal/alert`; commands: `emctl alerts`, `emctl alerts history`, `emctl alerts redeliver`,
`emctl schedule --alerts | --alert-webhook URL | --alert-chat slack|teams | --alert-email-to ADDRS | --alert-routes FILE`;
API: `GET /api/v1/alerts/deliveries` (`alerts:admin`).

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
| Run with verdict `SEED_INCOMPLETE` (seeded ground truth not proven intact; PRD FR-SEED-02, or tenant instability found by the stability re-read, FR-SEED-05) | `seed-incomplete` | medium |

A `seed-incomplete` alert is an ops alert: the run gave no PASS/FAIL and changed no drift state,
and the fixture has to be re-seeded. It names the run and the seeded items not proven present
(`seed`). When the stability re-read did not find items the collection missed, the alert also
lists them as `seed.tenantInstability` and its summary says they are `tenant-instability-suspected`
and not confirmed as provider drift. A COMP-001 `drift` alert whose run's re-read found the item
still present says so in its summary (`drift.stabilityVerified`). Other runs without transitions yield no alert. One more kind, `test`, comes from no ledger entry (see
"Delivery test" below). The mapping is fixed; alerts decide nothing
(ground rule 5). A `drift` alert says whether **our own configuration** changed between the runs
(`drift.configChanged`); if it did, check that before blaming the provider.

`id` is the first 16 bytes (hex) of SHA-256 of `"<entry hash>:<index>"`, where index is the
transition's position in the entry. The same ledger always gives the same alerts with the same IDs.

### Second source: change-watcher source events (FR-WAT-01)

A change-watcher source that cannot be fetched is an operations problem. The watcher records one
event per failure episode in its hash-chained `source-events.jsonl` (CHANGE_WATCHER.md §2), and
each event becomes one alert:

| Source event | Alert kind | Severity |
|---|---|---|
| `failing` (first failed poll of an episode) | `watch-source` | medium |
| `recovered` (first successful poll after it, with the number of failed polls) | `watch-source` | info |

`emctl alerts --watch-dir DIR` (default `<store>/watch` when it exists) dispatches them after the
ledger's alerts, under the same lock, with their own cursor `<store>/alerts.watch.state.json`
(same form and the same replaced-history check: `ErrSourceEventsReplaced`). `emctl schedule`
dispatches them after each watcher poll when alerts are on. So a source that fails on every
retry gives one alert, not one per poll. `id` is the first 16 bytes (hex) of SHA-256 of
`"watch:<event hash>:0"`; `ledgerSeq` is `-1` and `entryHash` is the source event's hash. The
alert's `stream` is the fixed text `(change watcher)`. In routes, a `watch-source` alert matches
a `providers` filter through the source's providers and never matches an `evidenceTypes`,
`streams` or `states` filter. `emctl alerts redeliver --delivery ID --watch-dir DIR` can redeliver one.

## 2. Delivery: at least once, retried, recorded (PRD FR-ALR-03)

### Cursor
`<store>/alerts.state.json` holds `{version, next, headHash}`: the next ledger entry to process and
the hash of the last processed one. `alert.Dispatcher` processes entries in order and moves the
cursor past an entry once every delivery of every alert of that entry is settled (delivered, or
failed for good, below). A delivery still pending stops the dispatch after that entry; the next
dispatch continues from the same entry.

If the ledger no longer contains the cursor's entry with the same hash, `Dispatch` refuses
(`ErrLedgerReplaced`): alerts were sent from a history that has since been replaced. Investigate
(the published heads, P11, tell you whether the ledger was rebuilt) before deleting the cursor file.

### Deliveries and their IDs
A **delivery** is one alert to one destination (a remote sink, or a route's destination when the
route matches the alert). Its ID is `DeliveryKey` = the first 16 bytes (hex) of
SHA-256(`"delivery:v1:" + alert id + NUL + destination name`). It depends only on the alert and
the destination, so it is the same on every attempt, in every dispatch and after a restart. The
signed webhook sends it as `Idempotency-Key` (§3); email already carries
`Message-ID: <alert id@domain>`; Slack and Teams take no such key. The standard output and JSON
lines sinks are local: no delivery, no retry, no history; their failure stops the dispatch.

### Retries
Within one dispatch a failing delivery is retried (`alert.RetryPolicy`, defaults in
`alert.DefaultRetryPolicy`; `--retries` and `--retry-base`, `--alert-` prefixed in
`emctl schedule`):

| | Default |
|---|---|
| Attempts per delivery per dispatch | 4 (`--retries 3`) |
| Wait after failed attempt *n* | d = min(30 s, base·2^(n−1)), base 1 s; wait = d/2 + r·d/2, r uniform in [0, 1) ("equal jitter"): 0.5–1 s, 1–2 s, 2–4 s |
| `Retry-After` (seconds or HTTP-date, RFC 9110 §10.2.3) on a retryable answer | waited for when longer than the backoff, up to 2 minutes; a longer one ends the dispatch's attempts and the next dispatch does not try before that time (`notBefore`) |
| Terminal | a delivery still failing 24 hours after its first attempt fails for good |

What is retried is a fixed mapping (`alert.Classify`; the class is recorded):

| Error | Class | Retried |
|---|---|---|
| connection refused, DNS, reset | `network` | yes |
| no answer in time | `timeout` | yes |
| HTTP 408 | `http-408` | yes |
| HTTP 429 | `rate-limited` | yes, `Retry-After` honoured |
| HTTP 5xx | `http-5xx` | yes, `Retry-After` honoured (503) |
| other HTTP 4xx (bad signature, unknown hook, gone) | `http-4xx` | **no**: fails for good at once |
| 1xx, 3xx (redirects are not followed) | `http-other` | no |
| SMTP 4xx reply | `smtp-transient` | yes |
| SMTP 5xx reply (unknown recipient, authentication refused) | `smtp-permanent` | no |
| message cannot be sent as it is (over the Teams size limit, no STARTTLS) | `rejected` | no |
| the webhook or chat host resolves to a non-public address (private, loopback, link-local, CGNAT, unique-local, …; checked at connect time, §5) | `destination-refused` | no |
| anything else | `other` | yes |

The jitter source and the clock are injected (`Dispatcher.Rand`, `Dispatcher.Clock`), so tests
check the exact waits. Jitter only spreads retries in time; it decides nothing (ground rule 5).

If a delivery is still failing after its attempts in a dispatch, it is **deferred**: that
destination is skipped for the rest of the dispatch, the **other destinations still receive the
entry's alerts**, and the cursor stays on the entry. The next dispatch does not send an alert
again to a destination that already accepted it (the history says so).

### Failed for good (dead letter)
A delivery that fails with a non-retryable error, or is still failing 24 hours after its first
attempt, is **failed**: it is not tried again and no longer holds back the cursor, so one broken
destination cannot stop alerts to the others or pile up forever. Once one delivery to a
destination has failed for 24 hours, that destination's other pending deliveries in the same
dispatch get one attempt each and fail for good if it fails, so a long outage does not make every
queued alert wait 24 hours in turn. A failed delivery is surfaced as:
- an ops line on standard output, `ALERT ops    delivery-failed <destination>  alert <id> ...
  [delivery <id>]`, in `emctl alerts` and `emctl schedule`;
- exit code 1 of `emctl alerts`;
- state `failed` in `emctl alerts history` and `GET /api/v1/alerts/deliveries` (`totals.failed`).

`emctl alerts redeliver --delivery ID` (with the destination flags or routes file that name the
same destination) sends it again with a fresh retry budget, under the same delivery ID; the alert
is recomputed from the ledger, so it is the alert first sent. Delivery tests cannot be
redelivered. The failure is not forwarded to another destination (not built).

### Delivery history
Every attempt is appended to `<store>/alerts.deliveries.jsonl` (`alert.History`), one JSON line:

| Field | Meaning |
|---|---|
| `v` | 1 |
| `at` | attempt time, UTC, `2006-01-02T15:04:05.000Z` (fixed width, sorts in time order) |
| `deliveryId`, `alertId`, `kind`, `ledgerSeq` | the delivery and its alert (`ledgerSeq` -1 for a delivery test) |
| `destination` | the sink's name: kind and host (`webhook siem.lab.example`, `slack hooks.slack.com`, `email smtp.lab.example:587`, `route <name> (...)`), never a URL path or query |
| `attempt` | 1-based, counted across dispatches |
| `outcome` | `delivered`; `retrying` (again in this dispatch after `retryInMs`); `deferred` (a later dispatch, not before `notBefore` if set); `failed` (terminal) |
| `httpStatus`, `errorClass`, `error` | the receiver's status; the class above; the error text, redacted |

**Never recorded:** a webhook or chat URL (both can carry a credential in the path or query; the
sink names only the host, a receiver echoing the URL back has it replaced by `[redacted]`, and
any remaining URL becomes `[url]`), the webhook secret, the signature, the SMTP password, the
payload. Error texts are capped at 300 bytes, control characters dropped. The progress lines that
`emctl alerts` prints for attempts that did not deliver hold the same fields.

The history is operational data, not evidence: it is not signed or hash-chained, and it is
written under the delivery lock (`alerts.state.json.lock`, ADR-0014) by `emctl alerts`,
`emctl schedule` and `emctl alerts redeliver` (delivery tests append without the lock; each line
is one write). A line cut short by a crash is closed by the next write and then counted as
unreadable and skipped (`unreadableLines`); the worst case is that an alert is sent again. The
dispatcher reads only the lines of alerts not yet behind the cursor; the API reads at most
its ledger size limit (`api.Options.MaxLedgerBytes`, 256 MiB by default) of it. Rotation is not built.

`emctl alerts history [--store DIR] [--state delivered|pending|failed] [--delivery ID]
[--attempts] [--json]` prints one line per delivery (state, attempts, last attempt and, unless
delivered, its outcome and error) or, with `--attempts`, one line per attempt.
`GET /api/v1/alerts/deliveries` serves the same (API.md); it needs `alerts:admin`. The web app's
**Alert deliveries** page (`/alerts`, read only, `web/README.md`) shows it: totals, a state filter,
the deliveries and, per delivery, every attempt. Without `alerts:admin` the page says so.

### Semantics: at least once
- A receiver can get an alert more than once: when it accepted the alert but the answer was lost
  (time-out after acceptance), when the process crashed between the receiver's acceptance and the
  history line, after a `redeliver`, and (for chat) because chat tools do not deduplicate.
  Duplicates always carry the same alert ID and, per destination, the same delivery ID:
  receivers deduplicate on `Idempotency-Key` or on the signed body's `id`.
- A restart resumes from the outbox: the cursor and the history say what is left, and nothing a
  destination is recorded as having accepted is sent to it again.
- An alert is never dropped silently: it is delivered, or its delivery is recorded as `failed`
  and shown as above.
- Ordering: a destination receives alerts in ledger order, except after a `redeliver` and when
  an earlier delivery to it failed for good.

In `emctl schedule`, alerts go out after every job and are best effort: a receiver being down never
stops evidence collection; undelivered alerts stay behind the cursor. The retries of one dispatch
add at most a few seconds per failing destination (about 3.5–7 s with the defaults, more only
when a receiver asks with `Retry-After`).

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
  tools do not deduplicate: after a lost answer or a crash an alert can appear twice, with the
  same alert ID.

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
  - An unreachable server or an SMTP 4xx reply is retried (§2); an SMTP 5xx reply (for example
    an unknown recipient) fails the delivery for good.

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
      kinds: [drift]                   # drift, gap, seed-incomplete, watch-source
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

**Managed from the web app (ADR-0023).** With `emserver --alert-routes FILE` (or `alertRoutes`
per organisation), the Settings → Alert routes page and `/api/v1/alerts/routes` create, edit,
delete and test-send routes in the same file. The server writes it atomically under
`<file>.lock`. It applies rules stricter than the file's own:
- webhooks are `https` only (plain `http` to loopback only with `--alert-allow-loopback-webhooks`);
- **public addresses only** (ADR-0023 §5a): a URL whose host is written as a non-public address or
  `localhost` is refused when saved; every route in a routes file, and every test-send, connects
  only to globally reachable addresses, checked on the resolved address at connect time (DNS
  rebinding included), without a proxy and without following redirects. A refused delivery is
  `destination-refused` and is not retried. A loopback receiver is allowed only when the URL is
  written as loopback (and, through the API, only with `--alert-allow-loopback-webhooks`).
  `--webhook` / `--chat` on the command line are the operator's own and are not restricted this
  way: use them for an internal SIEM;
- named environment variables must start with `EVIDENCEMESH_ALERT_`;
- webhook URLs are write-only (the API shows a fingerprint and the last four characters).

Comments in the file are not kept when the server rewrites it. `emctl alerts` and
`emctl schedule` read the file when they start, so restart a running scheduler after a change.

### Delivery test

`emctl alerts --test` (with the same destination flags and `--routes`) sends one alert of kind
`test`, severity `info`, to every destination: each sink and each route's destination whatever its
filter. It prints `ok` or `FAILED: <error>` per destination, tries them all, and exits 1 if any
failed. It reads no ledger and does not touch the cursor. Each test makes one attempt (no retry)
and is recorded in the delivery history when the store directory exists (`delivered` or
`failed`). The test alert's `stream` is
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

A throttled message (429) is retried after its `Retry-After` (§2); a refused one (other 4xx)
fails for good. On top of that, messages are spaced as in the table.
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
| `Idempotency-Key` | the delivery ID (§2) as a Structured Field String, e.g. `"5146c448dcaa85096b075e855d10dfb6"`: the same on every retry of this alert to this endpoint. Not covered by the signature (the body's `id` is) |

`Idempotency-Key` follows the IETF draft "The Idempotency-Key HTTP Header Field"
(draft-ietf-httpapi-idempotency-key-header-09, 2026-11-21, an Internet-Draft, not an RFC: the
field is an RFC 9651 Item whose value is a String),
https://datatracker.ietf.org/doc/draft-ietf-httpapi-idempotency-key-header/ (accessed
2026-12-16). Each retry carries a new timestamp and signature over the same body.
Retry-After: RFC 9110 §10.2.3 (`HTTP-date / delay-seconds`; sent with 503 and 3xx),
https://www.rfc-editor.org/rfc/rfc9110.html#section-10.2.3, and RFC 6585 §4 (429 "MAY include a
Retry-After header"), https://www.rfc-editor.org/rfc/rfc6585.html (both accessed 2026-12-16).

A receiver recomputes the signature over the **raw** body bytes, compares in constant time,
rejects timestamps more than a few minutes from its clock (replay protection), and answers 2xx
to a duplicate it has already processed (a 4xx would make the delivery fail for good). Go receivers can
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
| `schema`, `id`, `kind` (`drift` / `gap` / `seed-incomplete` / `test` / `watch-source`), `severity` | as above |
| `stream` | `provider/evidenceType/fixture/recipe` |
| `summary` | one plain-English line |
| `ledgerSeq`, `entryHash`, `at` | the source ledger entry and its time |
| `drift` | the `drift.Event` (rule, signature, from, to, run, configChanged) for `drift` alerts |
| `gap` | the `drift.Gap` (from, to, slots, reason, detail) for `gap` alerts |
| `seed` | `{runId, items, tenantInstability?}` for `seed-incomplete` alerts: the run, the sorted keys of the seeded items not proven present, and (optional) those of them the stability re-read did not find after collection |
| `watch` | `{seq, source, providers, url, state, failingSince, error?, failures}` for `watch-source` alerts: the source event's sequence number, the source's ID, providers and public URL, `failing` or `recovered`, when the episode began, the fetch error (control characters removed, at most 300 characters; quoted verbatim) and the number of failed polls (on `recovered`) |
| `link` | optional: the alert's page in the web app (below); absent when no web app URL is configured |
| `note` | fixed scope statement |

### Deep links to the web app (FR-ALR-02)

With `emctl alerts --app-url URL` (`--alert-app-url` in `emctl schedule`), every alert carries
`link`, the page in the web app where a person acts on it. The URL must be `http(s)` without
credentials, query or fragment; a trailing `/` is dropped. Without the flag there is no link.

| Kind | Page |
|---|---|
| `drift` | `URL/drift/issue?stream=…&signature=…` (the issue's detail page) |
| `seed-incomplete` | `URL/runs/<runId>` |
| `gap` | `URL/gaps?stream=…` |
| `watch-source` | `URL/changes?source=<source>` |
| `test` | `URL/alerts` (the delivery history) |

The link is part of the payload, so the signed webhook signs it. Chat messages add an "Open in
EvidenceMesh" line (and a Teams `Action.OpenUrl` button); email adds the same line. The link
never changes an alert's ID: IDs come from the ledger or source event only, so turning links on
or off does not resend anything.

### Payload versioning

`alert/v1` grows only by **optional** fields and **new kinds**: a receiver must ignore fields it
does not know and must not fail on a kind it does not know (it may drop the alert). `link`,
`watch` and the kind `watch-source` were added this way (2026-12-18), so the schema URL stays
`https://evidencemesh.io/schemas/alert/v1`. Removing or renaming a field, changing a field's
meaning or type, or making a new field required needs `alert/v2`, announced in the CHANGELOG.

Alerts contain stream names, rule IDs and fixture item signatures from the synthetic test data,
never customer data (there is none in v1) and never credentials.

### Wording guard (PRD FR-EVD-12)

Every sink lints its own rendering of an alert before sending it: the canonical JSON (webhook,
JSONL), the Slack text, the Teams card, the email subject and body, and the text line
(`alert.Lint`, using the shared forbidden-terms lint in `internal/wording`). Each line of a
chat or email message is checked on its own, so a negation in one fact never excuses a term in
another. A gap's `detail` is recorded verbatim (for example the last error of a failed run) and
is set aside as quotation; everything else in an alert is EvidenceMesh's own wording or an
identifier. An alert that breaks the rules is not sent: the delivery fails for good with error
class `rejected` (§2), shows in the delivery history with the term and sentence, and can be
redelivered once the wording is fixed. Tests check every alert kind and drift state in every
channel, and that an injected term is refused by each sink before anything reaches the receiver.
The weekly report email (`Email.SendMail`) is refused the same way when its subject or text
breaks the rules.

## 5. Not built yet

Alert digests. Feed subscription settings in the web app (routes are managed there, ADR-0023;
test-send from the server covers webhooks and chats, not email, which needs SMTP settings
`emserver` does not have). Forwarding a failed
delivery to another destination, and rotating the delivery history.
The weekly summary of the same ledger is the Weekly Drift Report (`WEEKLY_REPORT.md`); it can be
emailed (`WEEKLY_REPORT.md` §6). Delivery from `emserver` (when the scheduler role moves there) will use the same cursor.
