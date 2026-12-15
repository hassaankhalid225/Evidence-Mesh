# EvidenceMesh HTTP API (first slice)

_Status: built, read-only, no authentication. 2026-12-15._

The API is the foundation the web app (ADR-0005) will use. This first slice serves **one run
store** read-only: test results, drift history, gaps, and the offline verifier's checks for each
run. It does not run tests, sign anything or change the store.

- Contract: [`internal/api/openapi.yaml`](../../internal/api/openapi.yaml) (OpenAPI 3.1,
  hand-written, the source of truth). The server also serves it at `GET /api/v1/openapi.yaml`.
- Code: `internal/api` (net/http only, Go 1.22 `ServeMux` patterns, no third-party router),
  `cmd/emserver`.

## Run it

```
emctl demo --store /tmp/store --out /tmp/demo     # build a run store
emserver --store /tmp/store                       # listens on 127.0.0.1:8080
curl -s http://127.0.0.1:8080/api/v1/streams
```

Flags: `--addr` (default `127.0.0.1:8080`), `--key PUB.pem` (repeatable), `--tsa-root ROOT.pem`
(repeatable), `--key-history FILE`, `--allowed-host HOST:PORT` (repeatable), `--version`.
SIGINT/SIGTERM shut the server down gracefully (in-flight requests get up to 30 s).

## Endpoints

| Method and path | What it returns |
|---|---|
| `GET /api/v1/health` | `{status, version, api}`. Does not read the store. |
| `GET /api/v1/openapi.yaml` | The OpenAPI document (`application/yaml`). |
| `GET /api/v1/streams` | Per stream: run count, PASS/WARN/FAIL/INCONCLUSIVE counts, first run time, last run (ID, time, verdict), open drift issues, gap slots. Sorted by stream. |
| `GET /api/v1/runs?stream=&verdict=&from=&to=&limit=&cursor=` | Runs from the ledger, newest first (manifest time, then run ID, descending). `limit` 1–200, default 50. Opaque cursor (base64url of the last run's time and ID); a page starts strictly after it, so runs recorded later never shift a page. |
| `GET /api/v1/runs/{runId}` | The ledger record, the pack on disk compared with the ledger's manifest hash, a summary of the signed manifest, and the verifier's full check list (same checks as `emverify`), computed on this request. |
| `GET /api/v1/runs/{runId}/report` | The HTML Validation Evidence Report (`report.Build` + `RenderHTML`, as `emctl report --pack`). |
| `GET /api/v1/drift/events?stream=` | Drift status transitions in ledger order, each with its ledger entry number. |
| `GET /api/v1/drift/issues?status=&stream=` | Tracked issues; `status` is `open` (default: suspected, confirmed or flaky), `all`, `suspected`, `confirmed`, `flaky` or `resolved`. |
| `GET /api/v1/gaps?stream=` | Ledger gap entries (scheduled slots with no run: `missed`, `skipped`, `failed`), in ledger order. Gaps are never listed as runs. |
| `GET /api/v1/heads` | Published ledger heads (ADR-0009) from `<store>/heads.jsonl`, each verified (signature, RFC 3161 time, key valid at that time). Trust is the operator's keys and TSA roots, else the store's `keys/` files; without both, 503 `trust-unavailable`. For each head, `inLedger` says whether the served ledger contains it. `consistent: false` means the ledger was rebuilt or truncated after a head was published. |
| `GET /api/v1/changes?source=&candidates=&limit=&before=` | The change watcher's log (`emserver --watch-dir`; `docs/architecture/CHANGE_WATCHER.md`), newest first. `candidates=true` lists drift candidates only. `limit` 1–200, default 50; `nextBefore` pages to older entries. The hash chain is verified on every request. Without `--watch-dir` the answer is 404. |
| `GET /api/v1/weekly?week=` | The Weekly Drift Report (`docs/architecture/WEEKLY_REPORT.md`) for an ISO week such as `2026-W50` (default: the last complete week, UTC), computed on this request from the verified ledger and, with `--watch-dir`, the verified change log. Same content as `emctl weekly`. |
| `GET /api/v1/weekly/report?week=` | The same report as print-ready HTML (no scripts; the report CSP). |
| `GET /api/v1/feed.atom` | The Atom drift feed (`application/atom+xml`): confirmed, flaky and resolved drift events from the verified ledger, with recorded links, plus provider drift candidates when `--watch-dir` is set. Deterministic: the same bytes for the same inputs. |

Every ledger-backed response carries a `ledger` object (`verified: true`, entry count, head hash,
SHA-256 of the file, drift policy), so a client can tell which ledger state it is looking at.

`/api/v1/gaps` was added beyond the original brief because the ledger now records gaps
(commit 4ed0ab9); without it a client could not see missing slots.

## Errors

RFC 9457 problem details (`application/problem+json`, `{type, title, status, detail}`) for every
error, including unknown routes (404) and wrong methods (405 with `Allow`). Types are identifiers
under `https://evidencemesh.io/problems/` (the same convention as the schema IDs; RFC 9457
§3.1.1 allows non-resolvable type URIs; the pages are not published).

| Status | Type | When |
|---|---|---|
| 400 | `bad-request` | Unknown, repeated, over-long or malformed query parameter; malformed run ID. |
| 403 | `host-not-allowed` | Host header not in the allow-list. |
| 404 | `not-found` | Unknown route, non-canonical path (`..`, `.`, `//`), or a run the ledger does not record. |
| 405 | `method-not-allowed` | Anything but GET/HEAD. |
| 409 | `pack-not-verified` | Report requested for a pack that is missing, does not match the ledger's manifest hash, or does not verify. |
| 503 | `ledger-unverified` | The ledger does not verify, is over the size limit (256 MiB), or is missing while runs exist. No ledger data is served. |
| 503 | `trust-unavailable` | A store trust file (`keys/root-key.pub.pem`, `dev-tsa-root.pem`, `history.jsonl`) is present but unreadable or invalid. There is no silent fallback. |
| 503 | `heads-unverified` | A line of `<store>/heads.jsonl` does not verify. A head that verifies but is missing from the ledger is not an error; it is reported as data. |
| 503 | `watch-log-unverified` | The change watcher's change or link log does not verify. No entries are served. |
| 503 | `busy` | The client went away while waiting for a verification slot. |
| 500 | `internal` | Unexpected error (details only in the server log). |

A run pack that **fails** verification is not an error: `GET /api/v1/runs/{runId}` answers 200
with `verification.ok: false` and the failing checks. The verifier's result is data.

## Verified data only

- **Ledger.** Each request reads `ledger.jsonl` in full and hashes it. If the SHA-256 equals the
  cached one, the cached verified snapshot (with all derived views) is reused. Otherwise the same
  bytes are verified completely (`drift.ReadJSONL`: hash chain, sequence, policy, replay) and
  cached. Keying on content rather than mtime and size means an in-place edit that keeps both is
  still caught. Parsing the bytes that were hashed means the file cannot change between check and
  use. A failing ledger is never cached. The snapshot is immutable; a mutex guards only the cache
  pointer, so concurrent requests are safe (tested with `-race`).
- **Run packs.** Verified on every detail or report request. No cache, because a pack can be
  tampered with at any time. At most 4 verifications run at once (`Options.MaxConcurrentVerify`).
- **Trust inputs**, in order: material the operator passes to `emserver` (`--key`, `--tsa-root`,
  `--key-history`, read once at start), else the store's `keys/` directory (re-read per request
  so key rotations are seen), else the copies shipped in the pack, with the verifier's V01/V04
  warnings. Each run detail says which source was used (`trust`: `operator`, `store` or `pack`).
  **Only `operator` is independent of the store.** Someone who can write the store can also
  replace `keys/root-key.pub.pem`. For independent verification, pin the root key and TSA root
  with flags.
- The pack's `manifest.json` hash is compared with the hash the ledger recorded
  (`pack.matchesLedger`). A report is refused when they differ, so a valid pack swapped in under
  another run's ID is not reported as that run.

## Security posture

- **No authentication yet.** The default listen address is loopback. Anything else must sit
  behind a reverse proxy that authenticates every request. Name the proxy's Host with
  `--allowed-host`. `emserver` warns when it listens on a non-loopback address without one.
- **DNS-rebinding protection.** For a loopback address, only `localhost`, `127.0.0.1` and
  `[::1]` with the bound port are accepted as Host. Other Hosts get 403.
- **Read-only.** There are no write endpoints, and other methods get 405. No CORS headers are sent.
- **Headers on every response:** `Content-Security-Policy` (JSON: `default-src 'none';
  frame-ancestors 'none'; base-uri 'none'; form-action 'none'; sandbox`), `X-Content-Type-Options:
  nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Cache-Control: no-store`,
  `Cross-Origin-Resource-Policy` and `Cross-Origin-Opener-Policy: same-origin`.
- **The report** is served with `default-src 'none'; style-src 'unsafe-inline'; … sandbox`. The
  template uses an inline `<style>` block and `style` attributes and has no scripts, images or
  forms. Scripts are blocked by `default-src 'none'` and by the sandbox.
- **Paths.** A run ID is matched against `^run_[0-9a-f]{32}$` (the format `evidence.NewID("run_")`
  writes) before it is joined into a file path. Non-canonical paths are refused rather than
  redirected. Encoded traversal (`..%2f..%2fetc`) gets 404 or 400 and is tested. Nothing under
  `keys/` (which holds the signing key) is reachable by any route.
- **No path leaks.** Verifier details have the store's absolute path stripped. I/O errors are
  logged, not returned.
- **Timeouts:** ReadHeaderTimeout 5 s, ReadTimeout 15 s, WriteTimeout 2 min (large packs),
  IdleTimeout 2 min, MaxHeaderBytes 32 KiB. A panic in a handler becomes a 500 problem.
- **Determinism.** Response structs fix the field order and every list is sorted, so the same
  store gives byte-identical responses. The report's "generated at" time is the only clock input
  (`Options.Now`).

## Tests

- **Contract** (`contract_test.go`): loads `openapi.yaml` with `gopkg.in/yaml.v3`. It checks that
  every path and method in the spec is routed and every route is in the spec. It then sends
  samples to every operation (200s plus 400/404/409/503 against real stores, some tampered) and
  validates each status, media type and JSON body against the declared schema. The validator
  enforces `additionalProperties: false`, so missing **and** undeclared fields fail. It also
  checks that every example validates and every required field is declared. It refuses any schema
  keyword it does not implement, and a negative test shows it rejects bad documents.
- **Handlers** (`handlers_test.go`): happy paths on a store built by `bundletest` (real campaigns
  against the simulated provider, the same path as `emctl demo --store`); filters; pagination
  stability when a newer run is added between pages; 400s; path traversal; 404/405; a tampered
  ledger (including an edit that keeps size and mtime) → 503; recovery after restore; a missing
  ledger; a tampered pack → 200 with V12 failing and report 409; a missing or swapped pack; trust
  sources (operator, store, pack, wrong key, corrupt files); Host allow-list; gaps; concurrency
  and determinism.

## Planned (not built)

1. **Authentication and authorisation**: OIDC sessions for the web app, scoped API tokens for
   automation, per-tenant authorisation once the store is multi-tenant (Postgres, ADR-0002).
2. **Write endpoints**: trigger a run, acknowledge an issue, build a period pack. Each will need
   auth, CSRF protection for browser sessions, and an audit log first.
3. **Web app** (ADR-0005): the Vite SPA embedded into `emserver`, with TypeScript types generated
   from `openapi.yaml`.
4. Period packs and their report over the API (`bundle.Verify`, `report.BuildPeriod`), and the
   key history. (Published ledger heads: built, `GET /api/v1/heads`.)
5. Pagination for drift events, issues and gaps (they are returned whole today); rate limiting;
   `ETag` on the ledger SHA-256; streaming of large ledgers; caching of per-pack verification
   keyed on pack content.
