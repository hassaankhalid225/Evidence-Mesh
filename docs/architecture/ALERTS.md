# Alerts (M4)

EvidenceMesh tells an operator when the drift state of a test stream changes or when a scheduled
slot got no run. Alerts are **test results**, not verdicts about any case or any tool's fitness:
every alert carries that statement (`note`).

Code: `internal/alert`; commands: `emctl alerts`, `emctl schedule --alerts | --alert-webhook URL`.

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

A run without transitions yields no alert. The mapping is fixed; alerts decide nothing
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
| `schema`, `id`, `kind` (`drift` / `gap`), `severity` | as above |
| `stream` | `provider/evidenceType/fixture/recipe` |
| `summary` | one plain-English line |
| `ledgerSeq`, `entryHash`, `at` | the source ledger entry and its time |
| `drift` | the `drift.Event` (rule, signature, from, to, run, configChanged) for `drift` alerts |
| `gap` | the `drift.Gap` (from, to, slots, reason, detail) for `gap` alerts |
| `note` | fixed scope statement |

Alerts contain stream names, rule IDs and fixture item signatures from the synthetic test data,
never customer data (there is none in v1) and never credentials.

## 5. Not built yet

Email and chat-tool sinks, per-stream routing, alert digests, and an alerts page in the web app
(M7). The weekly summary of the same ledger is the Weekly Drift Report (`WEEKLY_REPORT.md`); it is
written to files, not sent. Delivery from `emserver` (when the scheduler role moves there) will use the same cursor.
