# ADR-0002 — Postgres-backed durable job queue instead of Temporal for v1

- **Status:** Accepted (delegated, see ADR-0000)
- **Date:** 2026-12-15

## Context
Test campaigns are scheduled (daily per provider × evidence type), long-running (minutes, with
provider throttling), must retry safely, and must never run two campaigns against the same tenant
concurrently (they would interfere with each other's ground truth).

## Options
| Option | Pros | Cons |
|---|---|---|
| Temporal | Durable workflows, history, retries, visibility UI. | Extra cluster to operate (or Temporal Cloud cost); heavy for a solo founder; harder for customer-run worker. |
| **Postgres queue (`SELECT … FOR UPDATE SKIP LOCKED`)** | Zero extra infra (we need Postgres anyway); transactional with run records; easy to self-host; well understood. | We implement leases, retries, backoff and per-tenant mutual exclusion ourselves. |
| Redis/NATS | Fast. | Another stateful dependency; weaker transactional coupling with run state. |

## Decision
Postgres job table with: `kind`, `payload`, `run_at`, `attempts`, `max_attempts`, `lease_until`,
`lock_key` (tenant ID → per-tenant mutual exclusion via advisory lock; **amended 2026-12-16:** a
partial unique index instead, see the implementation notes below), exponential backoff with
jitter derived from a deterministic seed (job ID) so retries are reproducible in tests.
Campaign steps (seed → settle → collect → reconcile → sign) are **idempotent** and checkpointed
in the run record, so a crashed worker resumes rather than restarts.

For local/offline use (CLI, tests, customer-run worker without a DB) an in-memory implementation of
the same `Queue` interface is provided.

## Consequences
- Revisit if we exceed ~10k jobs/day or need complex human-in-the-loop workflows (then Temporal).
- The queue interface is small (`Enqueue`, `Lease`, `Complete`, `Fail`) so migration is cheap.

## Implementation notes (2026-12-15)
- `internal/queue` implements the interface in memory, with an atomic state file. Two additions:
  an `Inspector` interface (`Get`, `NextDue`) for the scheduler, and `queue.Permanent(err)`, which
  fails a job at once without retries. Per-tenant exclusion uses the job's `lockKey` at lease
  time; a Postgres version would use an advisory lock or `SELECT … FOR UPDATE SKIP LOCKED`.
- Not yet done: the Postgres implementation, and checkpointed campaign steps. A retry re-runs
  the whole fixture set, which is safe because every run seeds a fresh simulated tenant.
- Design and guarantees: `docs/architecture/SCHEDULER.md`.

## Implementation notes (2026-12-16): the PostgreSQL queue
Built: `internal/queue/pgqueue` implements `queue.Queue` and `queue.Inspector` on PostgreSQL;
`emctl schedule --queue-dsn-env NAME` uses it. PostgreSQL documentation cited below is version 16,
all accessed 2026-12-16.

**Same semantics as the in-memory queue, by construction and by test.**
- Storage-independent rules (validation, `FormatID`, `LeaseToken`, expired-lease and failure
  texts, `GivesUp`, `RetryAt` with the existing deterministic `Backoff.Delay`) moved to
  `internal/queue/rules.go`; `queue.Memory` and `pgqueue` both call them.
- `internal/queue/queuetest` is one conformance suite run against `queue.Memory`, a restored
  `queue.Memory`, PostgreSQL, and PostgreSQL in a database whose default collation is ICU `en-US`.
  It includes a 400-step differential transcript (pseudo-random but fixed operations from
  `internal/detrand`) whose every result, `NextDue` and final job must equal `queue.Memory`'s, and
  concurrency cases (many goroutines leasing at once: each job leased exactly once; one winner per
  lock key; 12 workers × 120 jobs with retries and no overlap per job or per lock key), run with
  `-race`. `pgqueue` also replays the scheduler over three simulated days (`scheduler.FakeClock`)
  on both queues and requires the same log, results, stream state and jobs.
- Two edge rules were tightened in both queues so they can agree: times must lie within int64
  nanoseconds (1678–2262), and IDs, kinds, lock keys and worker IDs must be valid UTF-8 without
  NUL. PostgreSQL text types cannot store the character with code zero
  ([datatype-character](https://www.postgresql.org/docs/16/datatype-character.html)); failure
  texts are made storable (U+FFFD) by `queue.FailureText` in both.

**Schema** (`internal/queue/pgqueue/migrations/0001_queue_jobs.sql`, embedded). Table `queue_jobs`;
`Migrate` records applied versions in `schema_version (component, version, name)`.
- Times are `bigint` nanoseconds since the Unix epoch, not `timestamptz`, whose resolution is
  1 microsecond ([datatype-datetime](https://www.postgresql.org/docs/16/datatype-datetime.html));
  `bigint` holds the whole int64 range
  ([datatype-numeric](https://www.postgresql.org/docs/16/datatype-numeric.html)). Jobs therefore
  come back exactly as stored, as from `queue.Memory`.
- `id` and `lock_key` are `COLLATE "C"`: sorting "is done strictly by character code byte values"
  ([collation](https://www.postgresql.org/docs/16/collation.html)), which is Go's string order, so
  ties in lease order are broken identically whatever the database's default collation (tested
  in an ICU `en-US` database, where `'a' < 'Z'`).
- Jobs enqueued without an ID take `job-NNNNNNNNN` from the sequence `queue_job_seq`. A value
  obtained by `nextval` "is not reclaimed for re-use if the calling transaction later aborts"
  ([functions-sequence](https://www.postgresql.org/docs/16/functions-sequence.html)), like
  `queue.Memory`'s counter, which also advances when the insert is then refused.
- Duplicate IDs: `INSERT … ON CONFLICT (id) DO NOTHING` ("simply avoids inserting a row",
  [sql-insert](https://www.postgresql.org/docs/16/sql-insert.html)); zero rows → `ErrDuplicate`.
- `Migrate` runs in one transaction that first takes `pg_advisory_xact_lock` ("Obtains an
  exclusive transaction-level advisory lock, waiting if necessary",
  [functions-admin](https://www.postgresql.org/docs/16/functions-admin.html#FUNCTIONS-ADVISORY-LOCKS)),
  so concurrent callers serialise and later ones find nothing to do; it is idempotent (tested with
  8 concurrent callers) and refuses a schema newer than the binary. Once migrated, the queue runs
  under a role with only `USAGE` on the schema, `SELECT, INSERT, UPDATE` on `queue_jobs`, `SELECT`
  on `schema_version` and `USAGE` on `queue_job_seq` (tested). Never edit an applied migration;
  add `0002_….sql`.

**Lease.** One `READ COMMITTED` transaction:
1. Expire run-out leases: `SELECT … WHERE state = 'leased' AND lease_until_ns <= now ORDER BY id
   FOR UPDATE SKIP LOCKED`, then set each to pending (or failed on its last attempt) with the same
   text as `queue.Memory`.
2. Choose: `SELECT … WHERE state = 'pending' AND run_at_ns <= now AND (lock_key = '' OR (no leased
   job holds the key AND no earlier due pending job of the key exists)) ORDER BY run_at_ns, id
   LIMIT 1 FOR UPDATE OF j SKIP LOCKED`. "With SKIP LOCKED, any selected rows that cannot be
   immediately locked are skipped. Skipping locked rows provides an inconsistent view of the data,
   so this is not suitable for general purpose work, but can be used to avoid lock contention with
   multiple consumers accessing a queue-like table"
   ([sql-select](https://www.postgresql.org/docs/16/sql-select.html#SQL-FOR-UPDATE-SHARE)). In
   READ COMMITTED a locked row that another transaction changed meanwhile is re-checked against
   the `WHERE` clause ([transaction-iso](https://www.postgresql.org/docs/16/transaction-iso.html#XACT-READ-COMMITTED)),
   so a job just leased by someone else is not returned. The "earliest due job of its key" clause
   (row comparison `(run_at_ns, id) < …`,
   [functions-comparisons](https://www.postgresql.org/docs/16/functions-comparisons.html)) stops
   a worker that skipped a tenant's head job, locked by another worker, from taking that tenant's
   next job out of order.
3. `UPDATE … SET state = 'leased', attempts = attempts + 1, lease_until_ns, lease_holder,
   lease_token`. `Complete` and `Fail` check holder, token and `lease_until_ns > now` in the same
   statement (or under `FOR UPDATE`). `NextDue` uses `GREATEST(run_at, holder's lease end)`;
   `GREATEST` ignores NULLs
   ([functions-conditional](https://www.postgresql.org/docs/16/functions-conditional.html)).

No statement reads the database clock: time is the caller's (`scheduler.FakeClock` works; a test
scans every SQL literal for `now()`, `current_timestamp` and similar).

**Per-lock-key exclusion: partial unique index (chosen) vs advisory locks vs NOT EXISTS.**
- *NOT EXISTS alone* is not enough: in READ COMMITTED a query "sees only data committed before
  the query began" ([transaction-iso](https://www.postgresql.org/docs/16/transaction-iso.html)),
  so two transactions can both see a tenant free and both lease one of its jobs. We keep the
  `NOT EXISTS` checks as the normal-path filter, but they are not the guarantee.
- *Advisory locks* do not fit a lease. A transaction-level lock is "automatically released at the
  end of the transaction", but a lease outlives the leasing transaction by the whole run (minutes);
  a session-level lock "is held until explicitly released or the session ends"
  ([explicit-locking](https://www.postgresql.org/docs/16/explicit-locking.html#ADVISORY-LOCKS)),
  which ties the tenant to one open connection for the whole run and does not end when the lease
  expires: a stalled worker with a live connection would block its tenant indefinitely, while the
  queue's contract is that an expired lease frees the job. Advisory keys are integers, so text
  lock keys would have to be hashed (collisions would exclude unrelated tenants), and they share
  a bounded lock table ("Care must be taken not to exhaust this memory", same page).
- *Partial unique index* (chosen): `CREATE UNIQUE INDEX … ON queue_jobs (lock_key) WHERE state =
  'leased' AND lock_key <> ''`. It "enforces uniqueness among the rows that satisfy the index
  predicate, without constraining those that do not"
  ([indexes-partial](https://www.postgresql.org/docs/16/indexes-partial.html), Example 11.3).
  When two transactions race, "if a conflicting row has been inserted by an as-yet-uncommitted
  transaction, the would-be inserter must wait to see if that transaction commits … If it commits
  without deleting the conflicting row again, there is a uniqueness violation"
  ([index-unique-checks](https://www.postgresql.org/docs/16/index-unique-checks.html)). The loser
  gets SQLSTATE `23505 unique_violation`
  ([errcodes-appendix](https://www.postgresql.org/docs/16/errcodes-appendix.html)); `Lease`
  rolls back and tries again (at most 8 times, then reports nothing leasable). The exclusion
  lives in the data next to `lease_until_ns`, so lease expiry ends it exactly as in
  `queue.Memory`, and it holds even against hand-written SQL (tested).

**Differences that remain** (documented, not hidden):
- Under *concurrent* `Lease` calls, a worker can get `ok=false` while another worker holds the
  only candidate row, or get a due job of another lock key before an earlier one that another
  worker is leasing. Sequential behaviour is identical (transcript test); within one lock key the
  order is kept.
- Database failures are errors (`pgqueue: <op>: …`); the in-memory queue has none.
- Connection strings are credentials: `pgqueue.Open` errors never contain the DSN or its password
  (a malformed DSN gives a fixed message; connection errors are redacted and may name only the
  host or socket and the user, as the driver and server report them). Tested in `pgqueue` and
  `emctl`.

**Driver: `github.com/lib/pq` v1.12.3 through `database/sql`, not pgx.** pgx v5 was the expected
choice, and the first version of this package used it. But under our Go 1.24 toolchain the
newest usable pgx is v5.8.0 (v5.9.0 and later declare `go 1.25.0` in their `go.mod` on
proxy.golang.org, checked 2026-12-16), and govulncheck (v1.1.4, run 2026-12-16) reported known
vulnerabilities in it that only Go-1.25-only releases fix, some reachable from our calls:
[GO-2026-5004](https://pkg.go.dev/vuln/GO-2026-5004) (SQL injection via placeholder confusion
with dollar-quoted literals, in pgx's client-side sanitizer),
[GO-2026-4771](https://pkg.go.dev/vuln/GO-2026-4771) and
[GO-2026-4772](https://pkg.go.dev/vuln/GO-2026-4772) (fixed in pgx 5.9.0), and in its dependency
`golang.org/x/text` v0.29.0 [GO-2026-5970](https://pkg.go.dev/vuln/GO-2026-5970) and
[GO-2026-6629](https://pkg.go.dev/vuln/GO-2026-6629) (fixed in v0.39.0 / v0.41.0, which also need
Go 1.25). CI's govulncheck step would fail. `lib/pq` v1.12.3 (2026-04-03, `go 1.21`) is the
other long-established Go driver, has **no dependencies**, and govulncheck reports nothing for it
(2026-12-16). It supports everything used here: `READ COMMITTED` transactions, Unix-socket
hosts, SQLSTATE codes (`pq.Error.Code`), and runtime parameters such as `search_path` in the DSN.
Revisit pgx when the module moves to Go 1.25 (pgx ≥ v5.9.2). The only module added to `emctl`
is `lib/pq`; the release SBOM lists it (generated from the binary); `emverify` and `emserver` do
not link it.

**What lives where with `--queue-dsn-env`.** Jobs: PostgreSQL. Stream state (next slot, active job
IDs, counters): `<store>/schedule/<name>.state.json`, now without the queue snapshot. Runs, ledger,
keys, alert and watcher state: the store, unchanged. The two modes refuse each other's state files
rather than orphan jobs. Stream state and queue are no longer written atomically together; a
crash between the two is covered by deterministic job IDs (the re-enqueue is a duplicate).

**Not done** (follow-ups): several scheduler processes on one store (stream state is still a
file: run one `emctl schedule` per store, as before); one database or schema per store (job IDs
are `<kind>:<stream>:<slot>`, unique per schedule, not across stores); pruning finished jobs;
`LISTEN/NOTIFY` wake-ups; checkpointed campaign steps; connection-pool flags. For a remote
database put `sslmode=verify-full` in the DSN; the scheduler does not enforce TLS.


## Note (2026-12-16): several processes per store and checkpoints — ADR-0014
Two follow-ups above are decided in ADR-0014. **Several processes on one store:** one scheduler
process per store and schedule (an `flock` on `<store>/schedule/<name>.lock`; a second one is
refused), plus any number of `emctl schedule --worker` processes with the PostgreSQL queue, which
only lease and run jobs. Ledger appends from every process go through a lock with a full re-read
and verification of the ledger (`drift.LedgerFile`); alert, watcher, weekly-report and
key-creation writes take their own locks. **Checkpointed campaign steps:** deferred until live
tenants are scheduled; a retry re-runs the whole fixture set against a fresh simulated tenant.
