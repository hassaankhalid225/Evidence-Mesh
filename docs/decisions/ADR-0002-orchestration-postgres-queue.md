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
`lock_key` (tenant ID → per-tenant mutual exclusion via advisory lock), exponential backoff with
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
