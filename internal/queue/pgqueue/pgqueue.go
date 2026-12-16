// Package pgqueue is the PostgreSQL implementation of the ADR-0002 job queue. It implements
// queue.Queue and queue.Inspector with the same semantics as queue.Memory, and passes the same
// conformance suite (internal/queue/queuetest):
//
//   - Lease runs in one READ COMMITTED transaction: it first expires leases that have run out
//     (rows locked with FOR UPDATE SKIP LOCKED, in ID order), then picks the earliest due pending
//     job, ties broken by ID, with SELECT … FOR UPDATE SKIP LOCKED, and marks it leased. A job
//     with a lock key is a candidate only if no leased job holds the key and it is the key's
//     earliest due pending job, so a worker that skips a row another worker is leasing never
//     takes a later job of the same tenant out of order. Workers never wait for each other's rows.
//   - Per-lock-key mutual exclusion is a partial unique index on lock_key over leased rows. Two
//     transactions that race for jobs of one lock key cannot both commit: the second waits for
//     the first and then fails with unique_violation, and Lease tries again (the key is now held,
//     so it picks another job or none).
//   - Retry delays come from queue.Backoff.Delay (deterministic from job ID and attempt), and
//     validation, job IDs, lease tokens and error texts from the shared rules in package queue.
//   - Time is always passed in by the caller. No statement reads the database clock (now(),
//     CURRENT_TIMESTAMP), so a simulated clock (scheduler.FakeClock) works and replays are exact.
//
// Times are stored as int64 nanoseconds since the Unix epoch, IDs and lock keys with COLLATE "C",
// so stored jobs and lease order are byte-for-byte those of queue.Memory.
//
// Connection strings are secrets: no error returned by this package contains the DSN or its
// password. See docs/decisions/ADR-0002-orchestration-postgres-queue.md (implementation notes).
package pgqueue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
)

// Queue is a PostgreSQL-backed queue.Queue and queue.Inspector. It is safe for concurrent use,
// also from several processes sharing one database.
type Queue struct {
	db      *sql.DB
	owned   bool // Close closes db
	backoff queue.Backoff
	secrets []string // redacted from every error
}

var (
	_ queue.Queue     = (*Queue)(nil)
	_ queue.Inspector = (*Queue)(nil)
)

// maxLeaseTries bounds how often Lease retries after losing a lock-key race.
const maxLeaseTries = 8

// maxOpenConns bounds the connections one Open makes; a scheduler needs few.
const maxOpenConns = 8

// Open connects to the database named by dsn (a libpq keyword/value string or a postgres:// URL;
// PostgreSQL settings such as search_path may be given in it) and checks the connection. It
// does not create tables; call Migrate. Errors never contain the DSN or its password.
func Open(ctx context.Context, dsn string, b queue.Backoff) (*Queue, error) {
	cfg, err := pq.NewConfig(dsn)
	if err != nil {
		// The driver's parse errors may quote parts of the connection string; say less.
		return nil, errors.New("pgqueue: the queue DSN cannot be parsed (its value is not shown)")
	}
	secrets := []string{dsn}
	if cfg.Password != "" {
		secrets = append(secrets, cfg.Password)
	}
	conn, err := pq.NewConnectorConfig(cfg)
	if err != nil {
		return nil, errors.New("pgqueue: the queue DSN cannot be used (its value is not shown)")
	}
	db := sql.OpenDB(conn)
	db.SetMaxOpenConns(maxOpenConns)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, redact(fmt.Errorf("pgqueue: connect: %w", err), secrets)
	}
	return &Queue{db: db, owned: true, backoff: b, secrets: secrets}, nil
}

// New returns a queue on an existing database handle (lib/pq or any driver for PostgreSQL).
// Close does not close db.
func New(db *sql.DB, b queue.Backoff) *Queue {
	return &Queue{db: db, backoff: b}
}

// Close releases the connections of a queue made by Open.
func (q *Queue) Close() {
	if q.owned {
		_ = q.db.Close()
	}
}

// inTx runs fn in one READ COMMITTED transaction and commits, or rolls back on error.
func (q *Queue) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := q.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// redactedError keeps the cause for errors.Is / errors.As but never prints a secret.
type redactedError struct {
	msg   string
	cause error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.cause }

func redact(err error, secrets []string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "[redacted]")
		}
	}
	return &redactedError{msg: msg, cause: err}
}

// wrap is applied to every database error leaving the package.
func (q *Queue) wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	return redact(fmt.Errorf("pgqueue: %s: %w", op, err), q.secrets)
}

// nanos converts a time to the stored form. Callers validate the range first (queue.InRange).
func nanos(t time.Time) int64 { return t.UnixNano() }

// fromNanos converts a stored time back; NULL is the zero time.
func fromNanos(ns *int64) time.Time {
	if ns == nil {
		return time.Time{}
	}
	return time.Unix(0, *ns).UTC()
}

func optNanos(t time.Time) *int64 {
	if t.IsZero() {
		return nil
	}
	n := t.UnixNano()
	return &n
}

const jobColumns = `id, kind, payload, run_at_ns, attempts, max_attempts, lease_until_ns, lock_key,
	state, last_error, lease_holder, lease_token, finished_at_ns`

func scanJob(row interface{ Scan(dest ...any) error }) (queue.Job, error) {
	var (
		j                    queue.Job
		payload              []byte
		runAt                int64
		leaseUntil, finished *int64
		state                string
	)
	if err := row.Scan(&j.ID, &j.Kind, &payload, &runAt, &j.Attempts, &j.MaxAttempts, &leaseUntil, &j.LockKey,
		&state, &j.LastError, &j.LeaseHolder, &j.LeaseToken, &finished); err != nil {
		return queue.Job{}, err
	}
	if len(payload) > 0 {
		j.Payload = payload
	}
	j.RunAt = time.Unix(0, runAt).UTC()
	j.LeaseUntil, j.FinishedAt = fromNanos(leaseUntil), fromNanos(finished)
	j.State = queue.State(state)
	return j, nil
}

// affected returns the number of rows an INSERT or UPDATE changed.
func affected(res sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func isUniqueViolation(err error) bool {
	var pe *pq.Error
	return errors.As(err, &pe) && pe.Code == "23505" // unique_violation
}

// Enqueue implements queue.Queue.
func (q *Queue) Enqueue(ctx context.Context, j queue.Job) (queue.Job, error) {
	j, err := queue.PrepareNew(j)
	if err != nil {
		return queue.Job{}, err
	}
	if j.ID == "" {
		var n int64
		if err := q.db.QueryRowContext(ctx, `SELECT nextval('queue_job_seq')`).Scan(&n); err != nil {
			return queue.Job{}, q.wrap("enqueue", err)
		}
		j.ID = queue.FormatID(n)
	}
	var payload any // NULL when empty
	if len(j.Payload) > 0 {
		payload = []byte(j.Payload)
	}
	res, err := q.db.ExecContext(ctx, `INSERT INTO queue_jobs (id, kind, payload, run_at_ns, attempts, max_attempts, lock_key, state)
		VALUES ($1, $2, $3, $4, 0, $5, $6, 'pending') ON CONFLICT (id) DO NOTHING`,
		j.ID, j.Kind, payload, nanos(j.RunAt), j.MaxAttempts, j.LockKey)
	n, err := affected(res, err)
	if err != nil {
		return queue.Job{}, q.wrap("enqueue", err)
	}
	if n == 0 {
		return queue.Job{}, fmt.Errorf("%w: %s", queue.ErrDuplicate, j.ID)
	}
	return j, nil
}

// Lease implements queue.Queue.
func (q *Queue) Lease(ctx context.Context, worker string, now time.Time, ttl time.Duration) (queue.Job, bool, error) {
	if err := queue.CheckLease(worker, now, ttl); err != nil {
		return queue.Job{}, false, err
	}
	now = now.UTC()
	for try := 0; try < maxLeaseTries; try++ {
		j, ok, err := q.leaseOnce(ctx, worker, now, ttl)
		if isUniqueViolation(err) {
			continue // another worker took this job's lock key first; choose again
		}
		if err != nil {
			return queue.Job{}, false, q.wrap("lease", err)
		}
		return j, ok, nil
	}
	return queue.Job{}, false, nil // persistent contention: nothing leasable for us right now
}

func (q *Queue) leaseOnce(ctx context.Context, worker string, now time.Time, ttl time.Duration) (j queue.Job, ok bool, err error) {
	err = q.inTx(ctx, func(tx *sql.Tx) error {
		if err := expireLeases(ctx, tx, now); err != nil {
			return err
		}
		var (
			id       string
			attempts int
		)
		err := tx.QueryRowContext(ctx, `SELECT j.id, j.attempts FROM queue_jobs j
			WHERE j.state = 'pending' AND j.run_at_ns <= $1
			  AND (j.lock_key = '' OR (
			        NOT EXISTS (SELECT 1 FROM queue_jobs h
			                    WHERE h.state = 'leased' AND h.lock_key = j.lock_key)
			    AND NOT EXISTS (SELECT 1 FROM queue_jobs e
			                    WHERE e.state = 'pending' AND e.lock_key = j.lock_key AND e.run_at_ns <= $1
			                      AND (e.run_at_ns, e.id) < (j.run_at_ns, j.id))))
			ORDER BY j.run_at_ns, j.id
			LIMIT 1
			FOR UPDATE OF j SKIP LOCKED`, nanos(now)).Scan(&id, &attempts)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		attempts++
		row := tx.QueryRowContext(ctx, `UPDATE queue_jobs
			SET state = 'leased', attempts = $2, lease_until_ns = $3, lease_holder = $4, lease_token = $5
			WHERE id = $1 RETURNING `+jobColumns,
			id, attempts, nanos(now.Add(ttl)), worker, queue.LeaseToken(worker, id, attempts))
		if j, err = scanJob(row); err != nil {
			return err
		}
		ok = true
		return nil
	})
	if err != nil {
		return queue.Job{}, false, err
	}
	return j, ok, nil
}

// expireLeases returns jobs whose lease ran out to pending (the attempt stays counted), or fails
// them when that was the last attempt, as queue.Memory does at the start of every Lease. Rows
// another transaction holds are skipped; that transaction is expiring or finishing them.
func expireLeases(ctx context.Context, tx *sql.Tx, now time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, lease_holder, lease_until_ns, attempts, max_attempts FROM queue_jobs
		WHERE state = 'leased' AND lease_until_ns <= $1 ORDER BY id FOR UPDATE SKIP LOCKED`, nanos(now))
	if err != nil {
		return err
	}
	type expired struct {
		id, holder        string
		until             int64
		attempts, maxAtts int
	}
	var list []expired
	for rows.Next() {
		var e expired
		if err := rows.Scan(&e.id, &e.holder, &e.until, &e.attempts, &e.maxAtts); err != nil {
			_ = rows.Close()
			return err
		}
		list = append(list, e)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, e := range list {
		msg := queue.ExpiredLeaseText(e.holder, time.Unix(0, e.until), e.attempts)
		state, finished := queue.Pending, (*int64)(nil)
		if e.attempts >= e.maxAtts {
			state, finished = queue.Failed, optNanos(now)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE queue_jobs SET state = $2, last_error = $3, lease_token = '', finished_at_ns = $4
			WHERE id = $1`, e.id, string(state), msg, finished); err != nil {
			return err
		}
	}
	return nil
}

// holderError tells ErrNotFound from ErrLeaseLost after a holder check matched no row.
func (q *Queue) holderError(ctx context.Context, id string) error {
	var one int
	err := q.db.QueryRowContext(ctx, `SELECT 1 FROM queue_jobs WHERE id = $1`, id).Scan(&one)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("%w: %s", queue.ErrNotFound, id)
	case err != nil:
		return q.wrap("lookup", err)
	}
	return fmt.Errorf("%w: %s", queue.ErrLeaseLost, id)
}

// Complete implements queue.Queue.
func (q *Queue) Complete(ctx context.Context, id, token string, now time.Time) error {
	if err := queue.CheckTime(now); err != nil {
		return err
	}
	now = now.UTC()
	n, err := affected(q.db.ExecContext(ctx, `UPDATE queue_jobs
		SET state = 'done', finished_at_ns = $3, lease_token = '', last_error = ''
		WHERE id = $1 AND state = 'leased' AND lease_token = $2 AND $2 <> '' AND lease_until_ns > $3`,
		id, token, nanos(now)))
	if err != nil {
		return q.wrap("complete", err)
	}
	if n == 0 {
		return q.holderError(ctx, id)
	}
	return nil
}

// Fail implements queue.Queue.
func (q *Queue) Fail(ctx context.Context, id, token string, now time.Time, cause error) error {
	if err := queue.CheckTime(now); err != nil {
		return err
	}
	now = now.UTC()
	var result error
	err := q.inTx(ctx, func(tx *sql.Tx) error {
		var attempts, maxAttempts int
		err := tx.QueryRowContext(ctx, `SELECT attempts, max_attempts FROM queue_jobs
			WHERE id = $1 AND state = 'leased' AND lease_token = $2 AND $2 <> '' AND lease_until_ns > $3
			FOR UPDATE`, id, token, nanos(now)).Scan(&attempts, &maxAttempts)
		if errors.Is(err, sql.ErrNoRows) {
			result = errLeaseCheck
			return nil
		}
		if err != nil {
			return err
		}
		msg := queue.FailureText(cause)
		if queue.GivesUp(attempts, maxAttempts, cause) {
			_, err = tx.ExecContext(ctx, `UPDATE queue_jobs SET state = 'failed', finished_at_ns = $2, lease_token = '', last_error = $3
				WHERE id = $1`, id, nanos(now), msg)
			return err
		}
		runAt, err := queue.RetryAt(q.backoff, id, attempts, now)
		if err != nil {
			return callerError{err} // a rule of the queue, not a database error
		}
		_, err = tx.ExecContext(ctx, `UPDATE queue_jobs SET state = 'pending', run_at_ns = $2, lease_token = '', last_error = $3
			WHERE id = $1`, id, nanos(runAt), msg)
		return err
	})
	var ce callerError
	if errors.As(err, &ce) {
		return ce.error
	}
	if err != nil {
		return q.wrap("fail", err)
	}
	if errors.Is(result, errLeaseCheck) {
		return q.holderError(ctx, id)
	}
	return nil
}

// errLeaseCheck marks a Fail whose holder check matched no row (sentinel inside this package).
var errLeaseCheck = errors.New("lease check failed")

// callerError carries a queue rule violation out of a transaction function unchanged.
type callerError struct{ error }

// Get implements queue.Inspector.
func (q *Queue) Get(ctx context.Context, id string) (queue.Job, error) {
	j, err := scanJob(q.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM queue_jobs WHERE id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return queue.Job{}, fmt.Errorf("%w: %s", queue.ErrNotFound, id)
	}
	if err != nil {
		return queue.Job{}, q.wrap("get", err)
	}
	return j, nil
}

// NextDue implements queue.Inspector. A pending job whose lock key is held becomes leasable when
// that lease ends, so its due time is the later of its run_at and the holder's lease end.
func (q *Queue) NextDue(ctx context.Context) (time.Time, bool, error) {
	var next *int64
	err := q.db.QueryRowContext(ctx, `WITH held AS (
			SELECT lock_key, max(lease_until_ns) AS until FROM queue_jobs
			WHERE state = 'leased' AND lock_key <> '' GROUP BY lock_key)
		SELECT min(CASE WHEN j.state = 'pending' THEN GREATEST(j.run_at_ns, h.until) ELSE j.lease_until_ns END)
		FROM queue_jobs j LEFT JOIN held h ON j.lock_key <> '' AND h.lock_key = j.lock_key
		WHERE j.state IN ('pending', 'leased')`).Scan(&next)
	if err != nil {
		return time.Time{}, false, q.wrap("next due", err)
	}
	if next == nil {
		return time.Time{}, false, nil
	}
	return time.Unix(0, *next).UTC(), true, nil
}
