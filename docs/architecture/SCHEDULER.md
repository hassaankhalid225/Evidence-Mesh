# Scheduler and run history (M4)

_Status: v1 + canary streams (§4.1) (one scheduler process per store and schedule, plus `--worker` processes with the PostgreSQL queue, ADR-0014; queue in the state file or in PostgreSQL) · 2026-12-18 · Owner: engine_

Test streams must run on a cadence without anyone typing `emctl demo`, and a drift that is first
seen as **suspected** must be re-tested soon, not a whole interval later. This document describes
the offline scheduler that does this: `internal/queue` (the job queue of ADR-0002),
`internal/scheduler` (schedule spec, ticks, worker loop, confirmation re-collection) and
`emctl schedule`.

## 1. Moving parts

```
schedule spec (YAML) ──► Tick(now) ──► queue: run jobs ──► worker: Lease ─► Runner ─► Complete / Fail
                                            ▲                                  │
                                            └──── confirm job (now + 10m) ◄────┘ drift event "→ suspected"
```

- **Spec** (`fixtures/schedules/*.yaml`): which streams run, how often, against which tenant.
- **Queue** (`internal/queue`): durable jobs with leases, retries and per-tenant locks. Two
  implementations with the same semantics: `queue.Memory` (saved in the state file) and
  `internal/queue/pgqueue` (PostgreSQL, §5.1). Both pass one conformance suite
  (`internal/queue/queuetest`).
- **Scheduler** (`internal/scheduler`): turns the spec into jobs (`Tick`), runs due jobs
  (`RunNext`, `Drain`, `Once`, `Loop`) through an injected `Runner`, and enqueues confirmation runs.
- **Runner** (`cmd/emctl/schedule.go`): does for one stream exactly what `emctl demo --store` does
  for one fixture set. Both commands call the same function (`runSet`): seed a fresh simulated
  tenant, switch it to the stream's behaviour profile, run the campaign (signed plan → collect →
  reconcile → signed, time-stamped pack), move the pack to `<store>/runs/<runId>`, verify it, and
  append the run to `<store>/ledger.jsonl` with `bundle.Observation`, under the ledger lock (§5.2). Scheduled runs can therefore
  be packed into a period Validation Evidence Pack with `emctl bundle` like any other run.

## 2. Schedule spec

Strict YAML: unknown fields and multiple documents are rejected, as for fixture files.

```yaml
apiVersion: evidencemesh.io/v1
kind: Schedule
metadata:
  name: sim-daily              # [a-z0-9][a-z0-9._-]*; names the state file
spec:
  confirmDelay: 10m            # optional, default 10m, must be > 0
  streams:
    - name: sim-chat-core      # unique per schedule
      fixture: ../sim/sim-chat-core.yaml   # relative to this file
      provider: sim            # only "sim" today
      profile: baseline        # simulated behaviour after seeding (emctl profiles); default baseline
      interval: 24h            # Go duration, at least 1m
      lockKey: sim-tenant      # the tenant: runs with the same key never overlap
      maxAttempts: 3           # optional, 1..10, default 3
    - name: sim-chat-canary
      fixture: ../canary/sim-chat-canary.yaml
      provider: sim
      interval: 1h
      lockKey: sim-tenant
      canaryFor: [sim-chat-core]   # optional: this stream is a canary for these streams (§4.1)
```

`canaryFor` (PRD F-DRF-06) names the streams a canary guards. Each must exist in the schedule,
not be a canary itself or the canary, have the same provider, and run less often than the
canary (a longer `interval`). `emctl schedule` also checks, when it loads the fixture sets, that
a canary's set has at most 25 expanded items (`scheduler.MaxCanaryItems`) and the evidence type
of every stream it guards. Sample: `fixtures/schedules/sim-daily-canary.yaml`.

`emctl schedule` also rejects two streams that use the same fixture set (they would share one
drift stream in the ledger and mix their histories), and a fixture written for another provider.

## 3. Queue semantics (ADR-0002)

A job has `id, kind, payload (JSON), runAt, attempts, maxAttempts, leaseUntil, lockKey, state,
lastError` plus the lease holder and lease token. States: `pending → leased → done | failed`.

| Operation | Rule |
|---|---|
| `Enqueue` | Adds a pending job. An existing ID is rejected (`ErrDuplicate`), so callers that derive IDs deterministically get idempotent enqueueing. |
| `Lease(worker, now, ttl)` | Returns the earliest due job (`runAt <= now`), ties broken by ID. Skips any job whose lock key is held by another unexpired lease. Increments `attempts`. |
| Lease expiry | A lease that runs out (crashed or stalled worker) returns the job to pending; that lease still counts as an attempt. If it was the last attempt the job fails permanently. |
| `Complete(id, token, now)` | Accepted only from the current lease holder (matching token) before `leaseUntil`. Otherwise `ErrLeaseLost`. |
| `Fail(id, token, now, cause)` | Same holder check. Retries at `now + delay`, or fails permanently after `maxAttempts` or when the cause wraps `queue.ErrPermanent`. |
| `Get`, `NextDue` | Read-only (`Inspector`). `NextDue` is the earliest time a job may become leasable, accounting for held lock keys. |

**Backoff.** The delay after attempt *n* is `min(base·2^(n−1), max)` plus a jitter of up to half
that delay, in whole milliseconds, drawn from `internal/detrand` seeded with
`("queue-backoff", job ID, n)`. Retry times are therefore the same on every replay; a golden test
pins them. Default: base 1m, max 1h.

**Time.** Nothing in `internal/queue` or `internal/scheduler` reads the wall clock. Every
operation takes `now` or a `Clock`; tests use `scheduler.FakeClock`.

## 4. Scheduling rules

- **Job IDs** are `<kind>:<stream>:<scheduled time RFC 3339>`, for example
  `run:sim-chat-core:2026-12-15T09:00:00Z`.
- **First tick**: a stream with no state is due immediately; its next slot is `now + interval`.
- **Tick is idempotent.** A stream never has more than one unfinished run job. If the next slot
  arrives while the previous run is still pending, the slot is skipped (counted in `coalesced`)
  and recorded as a `skipped` gap. A crash between enqueueing and saving the stream state is
  harmless: the same slot gives the same job ID, which the queue rejects as a duplicate.
- **Missed slots** (the scheduler was down) are not replayed. The scheduler runs the **latest** due
  slot (`first + ⌊(now − first)/interval⌋·interval`), records the slots before it as one `missed`
  gap, and the stream continues on its grid. A burst of catch-up runs would hit the provider's
  throttling and is no better evidence than one run; a run labelled with an old slot time would
  misdate the test.
- **Gaps** (FR-DRF-07, NFR-REL-01). Every scheduled slot without a run is handed to
  `Config.Gaps` as a `drift.Gap` with a reason: `missed`, `skipped`, or `failed` (a regular run job
  that failed permanently; its last error goes in `detail`, cut to 300 characters). Failed
  confirmation jobs are not gaps: confirmations are extra runs, not scheduled slots. If the
  recorder returns an error the tick stops before enqueueing, so no slot moves on past an
  unrecorded gap. `emctl schedule` appends each gap to the store's ledger and saves the ledger
  before returning. Slots the ledger already records (the state file was lost after the ledger
  was saved) are left out, so recording is idempotent. Gap entries are hash-chained like runs,
  change no drift state, and are included in period packs (EVIDENCE_PACK_SPEC §12.5, check P05).
- **Tenant exclusion.** Every job carries its stream's `lockKey`, so runs against one tenant never
  overlap, whichever worker leases them.
- **Confirmation re-collection.** When a regular run reports at least one drift transition to
  `suspected` (`drift.Event.To == drift.Suspected`), the scheduler enqueues one job of kind
  `confirm` for the same stream at `now + confirmDelay`. Its payload names the run that raised the
  suspicion. A stream never has more than one unfinished confirmation job. Confirmation runs do
  not schedule further confirmations; this bounds the load on a tenant whose behaviour flaps. A
  confirmation run is an ordinary run: the drift tracker (`internal/drift`, policy
  `Confirmations: 2`) moves the issue to `confirmed` if the finding is still there, or to
  `resolved` if it is gone. The scheduler only decides *when* to re-collect; it never decides a
  drift status or a verdict (ground rule 5).
- **Stability re-read before confirmation** (PRD FR-SEED-05). Every run, the confirmation run
  included, re-reads by ID the items its collection missed (COMP-001). If the tenant no longer
  holds one, the run is SEED_INCOMPLETE (`tenant-instability-suspected`) and neither confirms nor
  resolves anything, so a drift is never confirmed by a run in which the tenant lost the item; the
  issue waits for the next regular run (each scheduled simulator run seeds a fresh tenant). The
  runner prints a `stability` line, and the ledger entry records `stabilityVerified` /
  `tenantInstability` (RULES.md, "Drift").
- **Runner errors** fail the job with backoff and count in the stream's `failures`. A job for a
  stream that is no longer in the spec, or with an unreadable payload, fails permanently without
  calling the runner.
- **Lease lost while running** (the run outlived `leaseTTL`, default 30m): the run's pack and
  ledger entry are kept, the queue hands the job out again, and the stream's state keeps the job
  as unfinished. The re-run is a new, separately recorded run, never a silent overwrite.

### 4.1 Canary streams (PRD F-DRF-06)

A **canary** is a small fixture set (`fixtures/canary/`, golden-pinned like every shipped set)
that runs more often than the full set it guards: in the sample, hourly instead of daily. It
exists to notice a provider change hours earlier; the full set remains the test of record.

How a canary relates to drift confirmation (nothing in `internal/drift` or `internal/reconcile`
changed; verdicts stay deterministic and per run):

- A canary is its own drift stream: its fixture set differs from the full set's, so its runs
  are a different ledger stream (`bundle.StreamID` includes the fixture name). Its drift issues
  are confirmed or resolved **by the canary's own runs**, under the same rules as any stream
  (policy `Confirmations: 2`, flaky detection, stability re-read). The canary gets its own
  confirmation job, as above.
- A canary **never** changes the drift status of the streams it guards, and never confirms
  their drift. A full stream's issue is suspected, confirmed or resolved only by runs of the
  full stream.
- What a canary does change is **when** the full stream is next tested: when a regular canary
  run raises a suspected drift, the scheduler enqueues one job of kind `early` for every stream
  in `canaryFor`, at `now + confirmDelay` (ID `early:<stream>:<time>`, payload naming the canary
  run). It is skipped while that stream has an unfinished run, confirmation or early run (any of
  them tests the stream soon enough); so each guarded stream has at most one pending early run.
- An early run is an ordinary run of the full stream (same runner, same pack, same ledger).
  If it raises a suspected drift itself, the full stream gets its confirmation job as after a
  regular run; the full stream's drift is then confirmed by the full stream's next run.
  It is not a scheduled slot: it does not move the stream's `nextRun`, and if it fails for good
  no gap is recorded (the slot grid is unchanged). Stream state counts it in `earlyRuns`.
- Canary confirmation runs and early runs never trigger further early runs, which bounds the
  extra load on a tenant.

**Coverage of the shipped canaries** (pinned by `TestCanaryCoverage`, which runs every simulated
behaviour profile against the canaries and against the full chat and mail sets): the canaries
give a non-PASS verdict for every profile the full sets do, and for none they do not, with one
documented gap:

| Profile | Full sets | Canaries | Why |
|---|---|---|---|
| `silent-listing-cap` | FAIL (mail) | PASS | The cap is 25 items per listing; no canary container holds more than 10, so the canary cannot cross it. The cap probe `fixtures/probes/sim/sim-chat-listing-cap.yaml` covers it. |

`page-off-by-one` is caught by the mail canary (one container of exactly one full page), not
by the chat canary; edit, history and reaction changes by the chat canary only (mail has no
edits). A new profile the canaries miss fails the test until a canary item is added or the gap
is documented here.

## 5. State and restarts

`emctl schedule` keeps one state file per schedule: `<store>/schedule/<name>.state.json`. It holds
each stream's next slot, unfinished job IDs and counters, **and** the queue snapshot, in one file
written atomically (temporary file, `fsync`, rename). Stream state and queue can therefore never
disagree after a crash. The file is saved after every tick that enqueued jobs and after every
job. A job that was leased when the process died is re-leased once its lease expires.

`internal/queue` also offers `Memory.SaveFile` / `LoadFile` for using the queue on its own.

### 5.1 Queue in PostgreSQL (`--queue-dsn-env NAME`)

With `--queue-dsn-env NAME` the jobs live in PostgreSQL (ADR-0002, `internal/queue/pgqueue`) and
the state file keeps only the stream state (no `queue` key). Everything else stays where it was:

| What | Where |
|---|---|
| Jobs (pending, leased, done, failed; leases, attempts, last error) | PostgreSQL table `queue_jobs` (+ `schema_version`, sequence `queue_job_seq`) |
| Stream state (next slot, active job IDs, counters, last verdict) | `<store>/schedule/<name>.state.json` |
| Runs, drift ledger, keys, alert / watcher / weekly state | the store, unchanged |

- The connection string is read **only** from the environment variable `NAME`; it is never a flag
  value (a DSN given as `NAME` is refused without being echoed), never logged, and no error
  contains it or its password. The start-up line says `queue postgres (DSN from $NAME)`. PostgreSQL
  settings such as `search_path` or `sslmode` go in the DSN (use `sslmode=verify-full` for a remote
  server).
- The schema is created or upgraded on start (`Migrate`: embedded, versioned, idempotent,
  serialised by an advisory lock). Once migrated, a role without `CREATE` privilege is enough
  (grants in ADR-0002's implementation notes).
- Semantics are those of §3, with time from the scheduler clock (never the database clock), so
  `--now` simulated runs work unchanged. Per-tenant exclusion is a partial unique index over
  leased jobs; leasing uses `SELECT … FOR UPDATE SKIP LOCKED` (details and citations in ADR-0002).
- The file-backed and PostgreSQL modes refuse each other's state files (a file-backed state with
  unfinished jobs, or a PostgreSQL-mode state in file-backed mode) instead of orphaning jobs.
- Stream state and queue are no longer saved in one atomic write. A crash between them is
  harmless for the same reason as in §4: the same slot gives the same job ID, and the queue
  rejects the duplicate.
- Use one database or schema per store: job IDs are unique per schedule, not across stores.

### 5.2 Several processes on one store (ADR-0014)

| Process | Started with | Does | Does not |
|---|---|---|---|
| **Scheduler** (exactly one per store and schedule) | `emctl schedule …` | ticks (enqueues runs, records missed and skipped slots), runs jobs, saves the state file, runs the side tasks (alerts, watcher, weekly report) | — |
| **Worker** (any number; PostgreSQL queue only) | `emctl schedule … --queue-dsn-env NAME --worker` | leases and runs jobs, appends runs and failed-slot gaps to the ledger, enqueues the confirmation of a run it ran | tick, read or write the state file, run side tasks (`--alerts`, `--alert-*`, `--watch-sources`, `--weekly-*` are refused) |

- **Scheduler lock.** The scheduler process holds `<store>/schedule/<name>.lock` (`flock(2)`)
  for its whole life. A second scheduler process for the same store and schedule refuses to
  start and names the holder (`pid N since …`), with either queue. The file-backed queue lives in
  that process's state file, so `--worker` needs `--queue-dsn-env`. The operating system releases
  the lock when the process ends, crash included; lock files are never deleted.
- **Ledger lock.** Every run and gap is appended through `drift.LedgerFile`: lock
  `<store>/ledger.jsonl.lock`, read and verify the ledger, check it still extends the last
  entry this process saw (else refuse: the ledger was replaced or rewritten), append, save
  atomically, unlock. `emctl demo --store` does the same, so it can run beside a scheduler.
  Verification is incremental (ADR-0014 addendum): when the SHA-256 of the bytes this process
  verified last is unchanged, only the entries added since are verified, so an append costs
  about 6 ms on a 5,000-entry ledger instead of about 0.5 s; otherwise the whole ledger is
  verified as before. Readers (`emverify`, `emctl bundle`, the API) always verify it whole.
- **Other shared files.** Packs are written into a uniquely named `runs/.pending-<set>-<random>`
  directory; the first signing key and the development TSA are created under
  `<store>/keys/keys.lock`; alert delivery holds `alerts.state.json.lock`, a watcher poll holds
  `<watch>/watch.lock`, the weekly report holds `<weekly-out>/.weekly.lock`. A side task that
  finds its lock busy is skipped and retried after the next job.
- **Lease holders.** With PostgreSQL each process leases as `emctl-<host>-<pid>-<n>` (recorded
  only in `queue_jobs.lease_holder`), so the queue says which process ran a job.
- **Determinism.** Verdicts depend only on their own run; drift status on one stream's entries
  in order. Runs of one stream share a lock key and never overlap, and the ledger refuses an
  entry older than its stream's latest, so each stream's entries are in time-stamp order whatever
  process appends them. Only the interleaving of different streams in the ledger depends on
  timing, as it did with one process.
- **Limits.** Confirmation de-duplication ("at most one unfinished confirmation per stream") holds
  per process: two regular runs of one stream finished by different processes while a
  confirmation is pending can each enqueue one (still at most one per regular run). The state
  file's counters count the scheduler process's own jobs; the ledger is the record. Workers do
  not take over when the scheduler stops (slots are then recorded as missed): run it under a
  supervisor. Keep the store on a local filesystem: `flock` over NFS or SMB is **UNVERIFIED**.
  On Windows the locks are `LockFileEx` locks (ADR-0014 addendum "Windows file locks"; a
  crashed holder's lock is released by Windows, though not necessarily at once). On platforms
  with neither `flock(2)` nor `LockFileEx` (solaris, aix, plan9, wasm) every lock-guarded write
  is refused with a message saying so (ADR-0014).

Tests: `scripts/test-postgres.sh` starts a throwaway PostgreSQL 16 cluster (Unix socket only, in a
temporary directory it removes afterwards), sets `EVIDENCEMESH_TEST_POSTGRES_DSN` and runs the
queue tests and the `emctl` PostgreSQL tests (one runs a scheduler and two workers at once).
Without that variable those tests skip; CI runs them against a `postgres:16` service container
(job `postgres`).

## 6. Running it

```
make build
# one tick, run everything that is due, exit (cron-friendly)
bin/emctl schedule --spec fixtures/schedules/sim-daily.yaml --store .em/store --once
# keep running on the wall clock until interrupted (Ctrl-C saves state and exits)
bin/emctl schedule --spec fixtures/schedules/sim-daily.yaml --store .em/store
# the same with the job queue in PostgreSQL (the DSN only ever in the environment)
EM_QUEUE_DSN='host=/run/postgresql dbname=evidencemesh' \
  bin/emctl schedule --spec fixtures/schedules/sim-daily.yaml --store .em/store --once --queue-dsn-env EM_QUEUE_DSN
# with the PostgreSQL queue, more processes on the same store run jobs in parallel (other tenants)
EM_QUEUE_DSN='host=/run/postgresql dbname=evidencemesh' \
  bin/emctl schedule --spec fixtures/schedules/sim-daily.yaml --store .em/store --queue-dsn-env EM_QUEUE_DSN --worker
# replay three days of schedule on a simulated clock, without waiting
bin/emctl schedule --spec fixtures/schedules/sim-daily.yaml --store .em/sim --until 72h --now 2026-12-15T09:00:00Z
# then, as for any run store
bin/emctl drift --ledger .em/store/ledger.jsonl
bin/emctl bundle --store .em/store --out .em/period
```

`--now` starts a simulated scheduler clock (sleeping advances it instantly) and needs `--once` or
`--until`. The simulated clock decides only *when* jobs are due. The time recorded in each pack and
in the drift ledger is still the RFC 3161 time-stamp of the run, so a simulated schedule cannot
backdate test results. `scripts/demo.sh` step 8 runs `--once` twice with a drifted profile and
shows the confirmation run moving the drift from suspected to confirmed 15 simulated minutes later.

Output: one line per scheduling decision (`enqueue`, `skip`, `start`, `done`, `retry`, `failed`,
`lease`), the runner's usual `seeded` / `run` / `drift` lines, and a final table of each stream's
next run, run count, confirmation count, last verdict and pending confirmation.

Four optional side tasks run when the scheduler saves its state after a job. All are best effort:
a failure is printed and retried later, and never stops test collection.
- `--alerts` / `--alert-webhook URL` sends new drift and gap alerts (`ALERTS.md`).
- `--watch-sources FILE` polls the provider change watcher, at most every `--watch-interval`
  (default 24h), into `--watch-dir` (default `<store>/watch`). The output line is
  `watch    N source(s): … new change(s), … drift candidate(s), … failed`
  (`CHANGE_WATCHER.md` §7).
- `--weekly-out DIR` writes the Weekly Drift Report of the last complete ISO week (by the scheduler
  clock) into `DIR` once (HTML, JSON and PDF), so a report appears after the first job of each
  Monday (UTC). The output line is
  `weekly   2026-W50: … drift detected, … under confirmation, … not tested -> …html`
  (`WEEKLY_REPORT.md`).
- `--weekly-email-to ADDRS` (with `--weekly-out`) then emails that report once, PDF and JSON
  attached, over the `--alert-email-from` / `--alert-smtp-*` settings; the send is recorded in
  `weekly-<week>.sent.json` (`WEEKLY_REPORT.md` §6).
- `--changelog-out DIR` keeps the public provider changelog (`changelog.html`, `changelog.json`;
  `docs/user-guide/PUBLIC_CHANGELOG.md`) current in `DIR`, after the watcher poll. It computes the
  changelog as of the scheduler clock with `--changelog-delay` (default 168h, as `emctl changelog`)
  from the store's ledger and the change and link logs in `--watch-dir` (default `<store>/watch`),
  and writes it only when its content changed: the files on disk, given the new as-of time and
  cutoff, would not be the same bytes. So a pass rewrites them after a new ledger, change or link
  entry, or when time alone changes them (the delay lets an entry through, a matrix cell goes
  stale); an idle pass leaves them alone, and `asOf` in the file is the last time anything in it
  changed. Each file is written to a temporary file in `DIR` and renamed, HTML first, so a reader
  never sees a half-written file. The output line is
  `changelog as of …: N entries; withheld … internal change(s), … not attributed by a person, … within the publication delay -> DIR/changelog.{html,json} (not published: …)`.
  It only writes files; publishing stays the founder's decision (legal question #12). Without a
  link log (`links.jsonl`, created by the first `emctl watch link`) the scheduler refuses to start
  with an error that says so; a link log that goes missing later is a `changelog not written (will
  retry)` line. `--changelog-delay` without `--changelog-out` is refused.

## 7. What is not built yet

- **Scheduler failover.** One scheduler process per store and schedule ticks (§5.2); a worker
  does not take over when it stops. Several hosts on one store (network filesystem) are not
  supported.
- **Checkpointed, resumable campaign steps** (deferred, ADR-0014). A retried or re-leased job
  re-runs the whole fixture set (fresh seeding, new run ID). Operators can run the steps
  separately with `emctl seed` / `collect` / `reconcile` (`docs/user-guide/RUN_STEPS.md`), but
  the scheduler does not use them. Revisit when live tenants are
  scheduled and a re-run after a crash becomes costly.
- **Pruning.** Finished jobs stay in the state file (or in `queue_jobs`). At a daily cadence this
  is a few hundred small records a year; pruning can be added when it matters.
- **Real providers.** Only `provider: sim` is accepted. Scheduling the Microsoft 365 connector
  needs the live tenant and a credential source (see `docs/STATUS.md`).
