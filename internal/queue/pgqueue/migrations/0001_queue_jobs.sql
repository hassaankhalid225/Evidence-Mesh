-- Migration 1 of the PostgreSQL job queue (ADR-0002). Applied once by pgqueue.Migrate, inside a
-- transaction that also records it in schema_version. Never edit an applied migration: add a new
-- numbered file instead.
--
-- Times are int64 nanoseconds since the Unix epoch (UTC), not timestamptz: timestamptz has a
-- resolution of 1 microsecond, and the queue must store the caller's times exactly so that it
-- behaves like the in-memory queue. NULL means "not set" (the zero time.Time).
-- IDs and lock keys use COLLATE "C" so ordering and equality are by byte value, as in Go.
CREATE TABLE queue_jobs (
    id             text COLLATE "C" PRIMARY KEY,
    kind           text NOT NULL CHECK (kind <> ''),
    payload        bytea,
    run_at_ns      bigint NOT NULL,
    attempts       integer NOT NULL CHECK (attempts >= 0),
    max_attempts   integer NOT NULL CHECK (max_attempts >= 1),
    lease_until_ns bigint,
    lock_key       text COLLATE "C" NOT NULL DEFAULT '',
    state          text NOT NULL CHECK (state IN ('pending', 'leased', 'done', 'failed')),
    last_error     text NOT NULL DEFAULT '',
    lease_holder   text NOT NULL DEFAULT '',
    lease_token    text NOT NULL DEFAULT '',
    finished_at_ns bigint,
    CHECK (state <> 'leased' OR (lease_until_ns IS NOT NULL AND lease_token <> ''))
);

-- Per-tenant mutual exclusion: at most one leased job per non-empty lock key. Lease also checks
-- this before choosing a job; the index is the guarantee when two leases race.
CREATE UNIQUE INDEX queue_jobs_one_lease_per_lock_key ON queue_jobs (lock_key)
    WHERE state = 'leased' AND lock_key <> '';

-- Lease scans pending jobs by due time, then ID, and looks up the earliest due job of a lock
-- key; expiry scans leased jobs by lease end.
CREATE INDEX queue_jobs_pending_due ON queue_jobs (run_at_ns, id) WHERE state = 'pending';
CREATE INDEX queue_jobs_pending_lock_key ON queue_jobs (lock_key, run_at_ns, id) WHERE state = 'pending' AND lock_key <> '';
CREATE INDEX queue_jobs_leased_until ON queue_jobs (lease_until_ns) WHERE state = 'leased';

-- IDs for jobs enqueued without one (queue.FormatID). Like queue.Memory's counter, a number is
-- used up even when the insert then fails.
CREATE SEQUENCE queue_job_seq;
