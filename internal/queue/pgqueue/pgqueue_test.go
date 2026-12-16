package pgqueue_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lib/pq"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue/pgqueue"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue/queuetest"
	"github.com/hassaankhalid225/evidence-mesh/internal/scheduler"
)

// DSNEnv names the environment variable with the test database. Tests that need PostgreSQL skip
// when it is empty; scripts/test-postgres.sh starts a throwaway server and sets it.
const DSNEnv = "EVIDENCEMESH_TEST_POSTGRES_DSN"

// RequiredEnv, when set (CI, scripts/test-postgres.sh), turns a missing DSN into a failure, so a
// wiring mistake cannot pass as a skipped test.
const RequiredEnv = "EVIDENCEMESH_TEST_POSTGRES_REQUIRED"

var ctx = context.Background()

// testConfig returns the parsed test DSN, or skips.
func testConfig(t *testing.T) pq.Config {
	t.Helper()
	dsn := os.Getenv(DSNEnv)
	if dsn == "" {
		if os.Getenv(RequiredEnv) != "" {
			t.Fatalf("%s is set but %s is empty", RequiredEnv, DSNEnv)
		}
		t.Skipf("%s is not set (run scripts/test-postgres.sh)", DSNEnv)
	}
	cfg, err := pq.NewConfig(dsn)
	if err != nil {
		t.Fatalf("%s cannot be parsed", DSNEnv)
	}
	return cfg
}

// openDB opens cfg, optionally with a search_path, closed when the test ends.
func openDB(t *testing.T, cfg pq.Config, searchPath string) *sql.DB {
	t.Helper()
	cfg = cfg.Clone()
	if searchPath != "" {
		cfg.Runtime["search_path"] = searchPath
	}
	conn, err := pq.NewConnectorConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(conn)
	db.SetMaxOpenConns(16)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

var schemaSeq atomic.Int64

// isolatedDB returns a handle whose search_path is a new, empty schema in the database of cfg,
// dropped when the test ends. Every test (and every conformance case) gets its own tables.
func isolatedDB(t *testing.T, cfg pq.Config) *sql.DB {
	t.Helper()
	admin := openDB(t, cfg, "")
	schema := fmt.Sprintf("emq_test_%d_%d", os.Getpid(), schemaSeq.Add(1))
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg, schema)
	t.Cleanup(func() { // runs before the handles above are closed (cleanups run last-in first-out)
		_ = db.Close()
		if _, err := admin.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}
	})
	return db
}

func newQueue(t *testing.T, cfg pq.Config, b queue.Backoff) *pgqueue.Queue {
	t.Helper()
	q := pgqueue.New(isolatedDB(t, cfg), b)
	if err := q.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return q
}

// TestPostgresConformance runs the shared queue conformance suite (the same cases queue.Memory
// passes, including the differential transcript and the concurrency cases) against PostgreSQL.
func TestPostgresConformance(t *testing.T) {
	cfg := testConfig(t)
	queuetest.Run(t, func(t *testing.T, b queue.Backoff) queuetest.Queue { return newQueue(t, cfg, b) })
}

// TestPostgresConformanceLinguisticCollation repeats the suite in a database whose default
// collation is ICU en-US, where "a" sorts before "Z". Lease order must still be byte order
// (COLLATE "C" on the ID column). Skipped when the server cannot create such a database.
func TestPostgresConformanceLinguisticCollation(t *testing.T) {
	cfg := testConfig(t)
	admin := openDB(t, cfg, "")
	db := fmt.Sprintf("emq_icu_%d", os.Getpid())
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+db+" TEMPLATE template0 ENCODING 'UTF8' LOCALE_PROVIDER icu ICU_LOCALE 'en-US' LOCALE 'C'"); err != nil {
		t.Skipf("cannot create an ICU database here: %v", err)
	}
	t.Cleanup(func() { // after every handle on the new database is closed (last-in first-out)
		if _, err := admin.ExecContext(ctx, "DROP DATABASE "+db+" WITH (FORCE)"); err != nil {
			t.Errorf("drop database: %v", err)
		}
	})
	icu := cfg.Clone()
	icu.Database = db
	var lessIsLinguistic bool
	if err := openDB(t, icu, "").QueryRowContext(ctx, `SELECT 'a'::text < 'Z'::text`).Scan(&lessIsLinguistic); err != nil {
		t.Fatal(err)
	}
	if !lessIsLinguistic {
		t.Fatal("test database does not use a linguistic collation; the test would prove nothing")
	}
	queuetest.Run(t, func(t *testing.T, b queue.Backoff) queuetest.Queue { return newQueue(t, icu, b) })
}

func TestMigrateIdempotentAndConcurrent(t *testing.T) {
	db := isolatedDB(t, testConfig(t))
	q := pgqueue.New(db, queue.DefaultBackoff)
	if v, err := q.SchemaVersion(ctx); err != nil || v != 0 {
		t.Fatalf("fresh schema version %d (%v)", v, err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- pgqueue.New(db, queue.DefaultBackoff).Migrate(ctx)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent Migrate: %v", err)
		}
	}
	if err := q.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	ms, err := pgqueue.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	if v, err := q.SchemaVersion(ctx); err != nil || v != len(ms) {
		t.Fatalf("schema version %d (%v), want %d", v, err, len(ms))
	}
	var rows int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM schema_version`).Scan(&rows); err != nil || rows != len(ms) {
		t.Fatalf("schema_version has %d rows (%v), want %d", rows, err, len(ms))
	}
	// A database migrated by a newer binary is refused, not modified.
	if _, err := db.ExecContext(ctx, `INSERT INTO schema_version (component, version, name) VALUES ('queue', 999, 'future')`); err != nil {
		t.Fatal(err)
	}
	if err := q.Migrate(ctx); err == nil || !strings.Contains(err.Error(), "newer than this binary") {
		t.Fatalf("newer schema: %v", err)
	}
}

// TestLeastPrivilegeRuntime: once migrated, the queue runs under a role that may only use the
// queue's tables (no CREATE), the grant set documented in ADR-0002's implementation notes.
// Skipped when the test user cannot create roles.
func TestLeastPrivilegeRuntime(t *testing.T) {
	cfg := testConfig(t)
	db := isolatedDB(t, cfg)
	owner := pgqueue.New(db, queue.DefaultBackoff)
	if err := owner.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := db.QueryRowContext(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	role := fmt.Sprintf("emq_runtime_%d", os.Getpid())
	if _, err := db.ExecContext(ctx, "CREATE ROLE "+role+" LOGIN"); err != nil {
		t.Skipf("cannot create a role here: %v", err)
	}
	admin := openDB(t, cfg, schema)
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, "DROP OWNED BY "+role)
		_, _ = admin.ExecContext(ctx, "DROP ROLE "+role)
	})
	for _, g := range []string{
		"GRANT USAGE ON SCHEMA " + schema + " TO " + role,
		"GRANT SELECT, INSERT, UPDATE ON " + schema + ".queue_jobs TO " + role,
		"GRANT SELECT ON " + schema + ".schema_version TO " + role,
		"GRANT USAGE ON SEQUENCE " + schema + ".queue_job_seq TO " + role,
	} {
		if _, err := db.ExecContext(ctx, g); err != nil {
			t.Fatal(err)
		}
	}
	runtime := cfg.Clone()
	runtime.User, runtime.Password = role, ""
	rdb := openDB(t, runtime, schema)
	q := pgqueue.New(rdb, queue.DefaultBackoff)
	if err := q.Migrate(ctx); err != nil {
		t.Fatalf("Migrate on a migrated schema without CREATE privilege: %v", err)
	}
	j, err := q.Enqueue(ctx, queue.Job{Kind: "run", RunAt: queuetest.T0, LockKey: "t"})
	if err != nil {
		t.Fatal(err)
	}
	l, ok, err := q.Lease(ctx, "w", queuetest.T0, time.Minute)
	if err != nil || !ok || l.ID != j.ID {
		t.Fatalf("lease as runtime role: %+v %v %v", l, ok, err)
	}
	if err := q.Fail(ctx, l.ID, l.LeaseToken, queuetest.T0, errors.New("x")); err != nil {
		t.Fatal(err)
	}
	var who string
	if err := rdb.QueryRowContext(ctx, `SELECT current_user`).Scan(&who); err != nil || who != role {
		t.Fatalf("connected as %q (%v), want %s", who, err, role)
	}
	if _, err := rdb.ExecContext(ctx, "CREATE TABLE "+schema+".should_fail (x int)"); err == nil {
		t.Error("runtime role can create tables; the test proves nothing")
	}
}

func TestMigrationsEmbedded(t *testing.T) {
	ms, err := pgqueue.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) == 0 || ms[0].Version != 1 || !strings.Contains(ms[0].SQL, "CREATE TABLE queue_jobs") {
		t.Fatalf("migrations: %+v", ms)
	}
	for _, m := range ms {
		if strings.Contains(strings.ToLower(m.SQL), "now()") || strings.Contains(strings.ToUpper(m.SQL), "CURRENT_TIMESTAMP") {
			t.Errorf("migration %d reads the database clock; time must come from the caller", m.Version)
		}
	}
}

// TestUniqueIndexIsTheGuarantee bypasses the Go code: even a hand-written UPDATE cannot give two
// jobs of one lock key a lease at the same time.
func TestUniqueIndexIsTheGuarantee(t *testing.T) {
	q := newQueue(t, testConfig(t), queue.DefaultBackoff)
	t0 := queuetest.T0
	for _, id := range []string{"a", "b"} {
		if _, err := q.Enqueue(ctx, queue.Job{ID: id, Kind: "run", RunAt: t0, LockKey: "tenant"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, err := q.Lease(ctx, "w", t0, time.Minute); err != nil || !ok {
		t.Fatalf("lease: %v %v", ok, err)
	}
	_, err := pgqueue.DBForTest(q).ExecContext(ctx, `UPDATE queue_jobs SET state = 'leased', lease_until_ns = 1, lease_token = 'x' WHERE id = 'b'`)
	var pe *pq.Error
	if !errors.As(err, &pe) || pe.Code != "23505" {
		t.Fatalf("second lease on one lock key: %v", err)
	}
}

func TestNoDatabaseClockInStatements(t *testing.T) {
	src, err := os.ReadFile("pgqueue.go")
	if err != nil {
		t.Fatal(err)
	}
	mig, err := os.ReadFile("migrate.go")
	if err != nil {
		t.Fatal(err)
	}
	src = append(src, mig...)
	// Every SQL statement is a raw string literal; comments may name the banned functions.
	var sql []string
	for _, m := range regexp.MustCompile("`[^`]*`").FindAllString(string(src), -1) {
		sql = append(sql, strings.ToLower(m))
	}
	if len(sql) < 10 {
		t.Fatalf("found only %d SQL literals", len(sql))
	}
	s := strings.Join(sql, "\n")
	for _, banned := range []string{"now()", "current_timestamp", "clock_timestamp", "statement_timestamp", "transaction_timestamp", "localtimestamp"} {
		if strings.Contains(s, banned) {
			t.Errorf("pgqueue.go uses %s; all time must come from the caller", banned)
		}
	}
}

// TestOpenErrorsDoNotLeakDSN: the DSN is a credential. Neither a malformed DSN nor a failed
// connection may echo it, or its password, in the error.
func TestOpenErrorsDoNotLeakDSN(t *testing.T) {
	const pw = "s3cret-Pa55word"
	cases := []string{
		"postgres://emuser:" + pw + "@127.0.0.1:notaport/emdb",
		"host=127.0.0.1 port=1 user=emuser password=" + pw + " dbname=emdb connect_timeout=5 sslmode=disable",
		"postgres://emuser:" + pw + "@127.0.0.1:1/emdb?connect_timeout=5&sslmode=disable",
		"host=/nonexistent-socket-dir user=emuser password=" + pw + " dbname=emdb sslmode=disable",
		"postgres://emuser:" + pw + "@127.0.0.1:1/emdb?sslmode=bogus",
	}
	for _, dsn := range cases {
		q, err := pgqueue.Open(ctx, dsn, queue.DefaultBackoff)
		if err == nil {
			q.Close()
			t.Errorf("Open succeeded for an unreachable server")
			continue
		}
		msg := fmt.Sprintf("%v %+v %#v", err, err, err.Error())
		if strings.Contains(msg, pw) || strings.Contains(msg, dsn) {
			t.Errorf("error leaks the DSN or password: %s", msg)
		}
		if !strings.HasPrefix(err.Error(), "pgqueue: ") {
			t.Errorf("error not from pgqueue: %s", err)
		}
	}
}

// TestSchedulerReplayMatchesMemory runs the scheduler over three simulated days (FakeClock) with
// runs that fail, raise suspected drift and outlive their lease, once on queue.Memory and once
// on PostgreSQL, and requires the same log, results, stream state and final jobs.
func TestSchedulerReplayMatchesMemory(t *testing.T) {
	cfg := testConfig(t)
	b := queue.Backoff{Base: time.Minute, Max: time.Hour}
	want := replay(t, queue.NewMemory(b))
	got := replay(t, newQueue(t, cfg, b))
	if got.log != want.log {
		t.Fatalf("scheduler log differs:\n--- postgres\n%s\n--- memory\n%s", got.log, want.log)
	}
	if !reflect.DeepEqual(got.results, want.results) {
		t.Fatalf("results differ:\n got %+v\nwant %+v", got.results, want.results)
	}
	if !reflect.DeepEqual(got.states, want.states) {
		t.Fatalf("stream states differ:\n got %+v\nwant %+v", got.states, want.states)
	}
	if !reflect.DeepEqual(got.jobs, want.jobs) {
		t.Fatalf("final jobs differ:\n got %+v\nwant %+v", got.jobs, want.jobs)
	}
	if len(want.results) < 10 || !strings.Contains(want.log, "retry") || !strings.Contains(want.log, "confirm") {
		t.Fatalf("replay too thin to compare (%d results):\n%s", len(want.results), want.log)
	}
}

type replayOut struct {
	log     string
	results []string
	states  map[string]scheduler.StreamState
	jobs    []queue.Job
}

func replay(t *testing.T, q scheduler.JobQueue) replayOut {
	t.Helper()
	clock := scheduler.NewFakeClock(queuetest.T0)
	spec := &scheduler.Spec{Name: "replay", ConfirmDelay: 10 * time.Minute, Streams: []scheduler.StreamSpec{
		{Name: "chat", Provider: "sim", Interval: 6 * time.Hour, LockKey: "tenant-1", MaxAttempts: 3},
		{Name: "files", Provider: "sim", Interval: 8 * time.Hour, LockKey: "tenant-2", MaxAttempts: 2},
		{Name: "mail", Provider: "sim", Interval: 6 * time.Hour, LockKey: "tenant-1", MaxAttempts: 3},
	}}
	calls := map[string]int{}
	runner := func(_ context.Context, s scheduler.StreamSpec) (scheduler.RunOutcome, error) {
		calls[s.Name]++
		n := calls[s.Name]
		clock.Advance(time.Duration(5+n%7) * time.Minute) // runs take simulated time
		switch {
		case s.Name == "files" && n%4 == 2:
			return scheduler.RunOutcome{}, errors.New("provider throttled")
		case s.Name == "files" && n%9 == 5:
			clock.Advance(45 * time.Minute) // outlives its 30m lease
		case s.Name == "chat" && n%5 == 3:
			return scheduler.RunOutcome{RunID: fmt.Sprintf("%s-%d", s.Name, n), Verdict: "FAIL",
				Events: []drift.Event{{Stream: s.Name, Signature: "COMP-004|x", From: drift.None, To: drift.Suspected}}}, nil
		}
		return scheduler.RunOutcome{RunID: fmt.Sprintf("%s-%d", s.Name, n), Verdict: "PASS"}, nil
	}
	var log bytes.Buffer
	var gaps []string
	s, err := scheduler.New(scheduler.Config{Spec: spec, Queue: q, Runner: runner, Log: &log, LeaseTTL: 30 * time.Minute,
		Gaps: func(_ context.Context, st scheduler.StreamSpec, g drift.Gap) error {
			gaps = append(gaps, fmt.Sprintf("%s %+v", st.Name, g))
			return nil
		}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out replayOut
	err = s.Loop(ctx, clock, scheduler.LoopOptions{Until: queuetest.T0.Add(72 * time.Hour), MaxSleep: 72 * time.Hour,
		OnResult: func(r scheduler.Result) {
			e := ""
			if r.Err != nil {
				e = r.Err.Error()
			}
			c := ""
			if r.Confirm != nil {
				c = r.Confirm.ID
			}
			out.results = append(out.results, fmt.Sprintf("%s attempt %d lease %s until %s | %s %s | err %q | confirm %s",
				r.Job.ID, r.Job.Attempts, r.Job.LeaseToken, r.Job.LeaseUntil.Format(time.RFC3339Nano),
				r.Outcome.RunID, r.Outcome.Verdict, e, c))
		}})
	if err != nil {
		t.Fatal(err)
	}
	out.log = log.String() + strings.Join(gaps, "\n")
	out.states = s.States()
	seen := map[string]bool{}
	for _, line := range out.results {
		id := strings.Fields(line)[0]
		if !seen[id] {
			seen[id] = true
			j, err := q.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			out.jobs = append(out.jobs, j)
		}
	}
	return out
}
