package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lib/pq"

	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue/pgqueue"
	"github.com/hassaankhalid225/evidence-mesh/internal/scheduler"
)

// The queue DSN is a credential: it is read only from the named environment variable, and no
// output or error of `emctl schedule` may contain it or its password, whatever goes wrong.
func TestScheduleQueueDSNNeverEchoed(t *testing.T) {
	dir := t.TempDir()
	spec := writeSpec(t, dir, "dsn", chatDrifted)
	store := filepath.Join(dir, "store")
	const pw = "s3cret-Pa55word"
	base := []string{"schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z"}
	cases := []struct {
		name, dsn, flag, want string
	}{
		{"unreachable-url", "postgres://emuser:" + pw + "@127.0.0.1:1/emdb?connect_timeout=5&sslmode=disable", "EM_TEST_QUEUE_DSN", "EM_TEST_QUEUE_DSN"},
		{"unreachable-kv", "host=127.0.0.1 port=1 user=emuser password=" + pw + " dbname=emdb connect_timeout=5 sslmode=disable", "EM_TEST_QUEUE_DSN", "EM_TEST_QUEUE_DSN"},
		{"malformed", "postgres://emuser:" + pw + "@127.0.0.1:notaport/emdb", "EM_TEST_QUEUE_DSN", "cannot be parsed"},
		{"unset", "", "EM_TEST_QUEUE_DSN", "EM_TEST_QUEUE_DSN is empty or not set"},
		{"dsn-as-flag", "", "postgres://emuser:" + pw + "@127.0.0.1:1/emdb", "NAME of an environment variable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("EM_TEST_QUEUE_DSN", c.dsn)
			code, out, e := runCLI(append(base, "--queue-dsn-env", c.flag)...)
			if code != 1 || !strings.Contains(e, c.want) {
				t.Errorf("code %d, stderr %q, want %q", code, e, c.want)
			}
			for _, secret := range []string{pw, c.dsn} {
				if secret != "" && (strings.Contains(out, secret) || strings.Contains(e, secret)) {
					t.Errorf("output leaks the DSN:\nstdout %s\nstderr %s", out, e)
				}
			}
		})
	}
}

// TestSchedulePostgresQueue runs the confirmation flow of TestScheduleOnceConfirmsDrift with the
// job queue in PostgreSQL: the jobs are in the database, only stream state is in the state file,
// and the file-backed mode refuses that state file. Skipped unless
// EVIDENCEMESH_TEST_POSTGRES_DSN is set (scripts/test-postgres.sh).
func TestSchedulePostgresQueue(t *testing.T) {
	ctx := context.Background()
	admin, schema := postgresSchema(t, "emctl_test")

	dir := t.TempDir()
	spec := writeSpec(t, dir, "pgdrift", chatDrifted)
	store := filepath.Join(dir, "store")
	pg := []string{"--queue-dsn-env", "EM_TEST_QUEUE_DSN"}
	code, out, e := runCLI(append([]string{"schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z"}, pg...)...)
	if code != 0 {
		t.Fatalf("first pass: %s", e)
	}
	if !strings.Contains(out, "queue postgres (DSN from $EM_TEST_QUEUE_DSN)") || !strings.Contains(out, "enqueue  confirm  chat") {
		t.Errorf("first pass:\n%s", out)
	}
	code, out, e = runCLI(append([]string{"schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:15:00Z"}, pg...)...)
	if code != 0 || !strings.Contains(out, "start    confirm  chat") || !strings.Contains(out, "suspected  -> confirmed") || strings.Contains(out, "start    run") {
		t.Fatalf("second pass should run only the confirmation (code %d, %s):\n%s", code, e, out)
	}
	var done int
	if err := admin.QueryRowContext(ctx, "SELECT count(*) FROM "+schema+".queue_jobs WHERE state = 'done'").Scan(&done); err != nil || done != 2 {
		t.Errorf("done jobs in PostgreSQL: %d (%v), want 2", done, err)
	}
	statePath := filepath.Join(store, "schedule", "pgdrift.state.json")
	b, err := os.ReadFile(statePath)
	if err != nil || strings.Contains(string(b), `"queue"`) {
		t.Errorf("state file should hold stream state only (%v):\n%s", err, b)
	}
	if code, _, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:20:00Z"); code != 1 || !strings.Contains(e, "external") {
		t.Errorf("file-backed run on a PostgreSQL store: code %d err %q", code, e)
	}
}

// postgresSchema creates a fresh schema in the test database, points $EM_TEST_QUEUE_DSN at it
// and drops it after the test. It skips the test unless EVIDENCEMESH_TEST_POSTGRES_DSN is set
// (scripts/test-postgres.sh), and fails it when EVIDENCEMESH_TEST_POSTGRES_REQUIRED is set too.
func postgresSchema(t *testing.T, prefix string) (*sql.DB, string) {
	t.Helper()
	dsn := os.Getenv("EVIDENCEMESH_TEST_POSTGRES_DSN")
	if dsn == "" {
		if os.Getenv("EVIDENCEMESH_TEST_POSTGRES_REQUIRED") != "" {
			t.Fatal("EVIDENCEMESH_TEST_POSTGRES_REQUIRED is set but EVIDENCEMESH_TEST_POSTGRES_DSN is empty")
		}
		t.Skip("EVIDENCEMESH_TEST_POSTGRES_DSN is not set (run scripts/test-postgres.sh)")
	}
	ctx := context.Background()
	conn, err := pq.NewConnector(dsn)
	if err != nil {
		t.Fatal("EVIDENCEMESH_TEST_POSTGRES_DSN cannot be parsed")
	}
	admin := sql.OpenDB(conn)
	schema := fmt.Sprintf("%s_%d", prefix, os.Getpid())
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close()
	})
	t.Setenv("EM_TEST_QUEUE_DSN", withSearchPath(t, dsn, schema))
	return admin, schema
}

// withSearchPath points the DSN at a schema (lib/pq sends unknown settings to the server).
func withSearchPath(t *testing.T, dsn, schema string) string {
	t.Helper()
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatal("cannot parse the test DSN URL")
		}
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()
		return u.String()
	}
	return dsn + " search_path=" + schema
}

// TestSchedulePostgresSchedulerAndWorkers runs one scheduler process and two --worker processes
// (ADR-0014) on one store with the queue in PostgreSQL, all at once: every job runs exactly once,
// each run is in the ledger exactly once and the chain verifies, the confirmation enqueued by
// whichever process ran the drifted stream confirms the drift, and the period pack verifies. A
// second scheduler process is refused even with the shared queue: the stream state is one file.
func TestSchedulePostgresSchedulerAndWorkers(t *testing.T) {
	ctx := context.Background()
	admin, schema := postgresSchema(t, "emctl_workers")
	dir := t.TempDir()
	specPath := writeSpec(t, dir, "multi", chatDrifted,
		"{name: files, fixture: FIXTURES/sim/sim-files-core.yaml, provider: sim, interval: 24h, lockKey: t2}",
		"{name: mail, fixture: FIXTURES/sim/sim-mail-core.yaml, provider: sim, interval: 24h, lockKey: t3}")
	store := filepath.Join(dir, "store")
	pg := []string{"--queue-dsn-env", "EM_TEST_QUEUE_DSN"}

	// The scheduler's tick of 09:00, done ahead so that the workers find jobs as soon as they
	// start (the scheduler process below ticks again; its enqueues are duplicates).
	spec, err := scheduler.LoadSpec(specPath)
	if err != nil {
		t.Fatal(err)
	}
	q, err := pgqueue.Open(ctx, os.Getenv("EM_TEST_QUEUE_DSN"), queue.DefaultBackoff)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	if err := q.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ticker, err := scheduler.New(scheduler.Config{Spec: spec, Queue: q, Runner: func(context.Context, scheduler.StreamSpec) (scheduler.RunOutcome, error) {
		return scheduler.RunOutcome{}, errors.New("the ticker runs nothing")
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if jobs, err := ticker.Tick(ctx, time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)); err != nil || len(jobs) != 3 {
		t.Fatalf("tick: %d jobs, %v", len(jobs), err)
	}

	// pass runs the scheduler process and the given number of workers concurrently at time now.
	pass := func(now string, workers int) string {
		var mu sync.Mutex
		var all strings.Builder
		var wg sync.WaitGroup
		for i := 0; i <= workers; i++ {
			args := append([]string{"schedule", "--spec", specPath, "--store", store, "--once", "--now", now}, pg...)
			if i > 0 {
				args = append(args, "--worker")
			}
			wg.Add(1)
			go func(args []string) {
				defer wg.Done()
				code, out, e := runCLI(args...)
				mu.Lock()
				defer mu.Unlock()
				all.WriteString(out)
				if code != 0 {
					t.Errorf("%v: code %d: %s\n%s", args, code, e, out)
				}
			}(args)
		}
		wg.Wait()
		return all.String()
	}
	started := map[string]int{}
	startRE := regexp.MustCompile(`(?m)^start\s+\S+\s+\S+\s+job (\S+) attempt`)
	out1 := pass("2026-12-15T09:00:00Z", 2)
	out2 := pass("2026-12-15T09:15:00Z", 1)
	for _, m := range startRE.FindAllStringSubmatch(out1+out2, -1) {
		started[m[1]]++
	}
	if len(started) != 4 {
		t.Errorf("jobs started: %v, want 3 runs and 1 confirmation", started)
	}
	for id, n := range started {
		if n != 1 {
			t.Errorf("job %s started %d times", id, n)
		}
	}
	if !strings.Contains(out1, "enqueue  confirm  chat") || !strings.Contains(out2, "start    confirm  chat") || !strings.Contains(out2, "suspected  -> confirmed") {
		t.Errorf("confirmation flow:\n--- 09:00\n%s\n--- 09:15\n%s", out1, out2)
	}
	if n := strings.Count(out1, ": worker emctl-"); n != 2 {
		t.Errorf("%d worker start lines, want 2:\n%s", n, out1)
	}
	var done, maxAttempts, holders int
	row := admin.QueryRowContext(ctx, "SELECT count(*), max(attempts), count(DISTINCT lease_holder) FROM "+schema+".queue_jobs WHERE state = 'done' AND lease_holder LIKE 'emctl-%'")
	if err := row.Scan(&done, &maxAttempts, &holders); err != nil || done != 4 || maxAttempts != 1 {
		t.Errorf("done jobs %d (want 4), max attempts %d (want 1), %d holder(s): %v", done, maxAttempts, holders, err)
	}
	t.Logf("jobs were run by %d distinct process(es)", holders)
	checkStore(t, dir, store, 4)

	// With the scheduler's lock held, a second scheduler process is refused; a worker is not.
	held, err := lockScheduler(store, "multi")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Release() }()
	code, _, e := runCLI(append([]string{"schedule", "--spec", specPath, "--store", store, "--once", "--now", "2026-12-15T09:20:00Z"}, pg...)...)
	if code != 1 || !strings.Contains(e, "already the scheduler") {
		t.Errorf("second scheduler with the shared queue: code %d err %q", code, e)
	}
	code, out, e := runCLI(append([]string{"schedule", "--spec", specPath, "--store", store, "--once", "--now", "2026-12-15T09:20:00Z", "--worker"}, pg...)...)
	if code != 0 || !strings.Contains(out, "0 job(s) run") {
		t.Errorf("worker beside a running scheduler: code %d err %q\n%s", code, e, out)
	}
}
