package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lib/pq"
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
	schema := fmt.Sprintf("emctl_test_%d", os.Getpid())
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close()
	})
	t.Setenv("EM_TEST_QUEUE_DSN", withSearchPath(t, dsn, schema))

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
