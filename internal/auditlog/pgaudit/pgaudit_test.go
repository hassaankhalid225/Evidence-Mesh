package pgaudit_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/lib/pq"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog/audittest"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog/pgaudit"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry/pgregistry"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue"
	"github.com/hassaankhalid225/evidence-mesh/internal/queue/pgqueue"
)

// The same variables as the queue's PostgreSQL tests; scripts/test-postgres.sh and the CI job
// postgres set them.
const (
	dsnEnv      = "EVIDENCEMESH_TEST_POSTGRES_DSN"
	requiredEnv = "EVIDENCEMESH_TEST_POSTGRES_REQUIRED"
)

var ctx = context.Background()

func testConfig(t *testing.T) pq.Config {
	t.Helper()
	dsn := os.Getenv(dsnEnv)
	if dsn == "" {
		if os.Getenv(requiredEnv) != "" {
			t.Fatalf("%s is set but %s is empty", requiredEnv, dsnEnv)
		}
		t.Skipf("%s is not set (run scripts/test-postgres.sh)", dsnEnv)
	}
	cfg, err := pq.NewConfig(dsn)
	if err != nil {
		t.Fatalf("%s cannot be parsed", dsnEnv)
	}
	return cfg
}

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

// isolatedDB returns a handle whose search_path is a new, empty schema, dropped at the end.
func isolatedDB(t *testing.T, cfg pq.Config) *sql.DB {
	t.Helper()
	admin := openDB(t, cfg, "")
	schema := fmt.Sprintf("ema_test_%d_%d", os.Getpid(), schemaSeq.Add(1))
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, cfg, schema)
	t.Cleanup(func() {
		_ = db.Close()
		if _, err := admin.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}
	})
	return db
}

func migrated(t *testing.T, db *sql.DB) *pgaudit.DB {
	t.Helper()
	d := pgaudit.New(db)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return d
}

// TestPostgresConformance runs the shared audit log conformance suite against PostgreSQL. Each
// case gets its own schema; the organisations' stores share its one table.
func TestPostgresConformance(t *testing.T) {
	cfg := testConfig(t)
	audittest.Run(t, func(t *testing.T) func(string) auditlog.Store {
		d := migrated(t, isolatedDB(t, cfg))
		return func(org string) auditlog.Store {
			s, err := d.Log(org)
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
	})
}

// Audit log, queue and registry migrations share schema_version and run concurrently.
func TestPostgresMigrateWithOthers(t *testing.T) {
	db := isolatedDB(t, testConfig(t))
	var wg sync.WaitGroup
	errs := make(chan error, 18)
	for i := 0; i < 6; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); errs <- pgaudit.New(db).Migrate(ctx) }()
		go func() { defer wg.Done(); errs <- pgqueue.New(db, queue.DefaultBackoff).Migrate(ctx) }()
		go func() { defer wg.Done(); errs <- pgregistry.New(db).Migrate(ctx) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent Migrate: %v", err)
		}
	}
	d := pgaudit.New(db)
	ms, _ := pgaudit.Migrations()
	if v, err := d.SchemaVersion(ctx); err != nil || v != len(ms) {
		t.Fatalf("schema version %d (%v), want %d", v, err, len(ms))
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO schema_version (component, version, name) VALUES ('audit-log', 999, 'future')`); err != nil {
		t.Fatal(err)
	}
	if err := d.Migrate(ctx); err == nil || !strings.Contains(err.Error(), "newer than this binary") {
		t.Fatalf("newer schema: %v", err)
	}
}

// The table refuses UPDATE, DELETE and TRUNCATE; a row edited behind the triggers' back (owner
// disables them) is caught when it is read, and an export no longer matches an earlier head.
func TestPostgresAppendOnly(t *testing.T) {
	db := isolatedDB(t, testConfig(t))
	d := migrated(t, db)
	s, _ := d.Log("acme")
	l := auditlog.New(s)
	for i := 0; i < 4; i++ {
		if _, err := l.Append(ctx, audittest.Entry(i)); err != nil {
			t.Fatal(err)
		}
	}
	signer := audittest.Signer(t)
	before, _, err := l.Export(ctx, signer, audittest.Entry(0).ParsedTime())
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`UPDATE audit_log SET outcome = 'ok' WHERE seq = 1`,
		`DELETE FROM audit_log WHERE seq = 3`,
		`TRUNCATE audit_log`,
		`INSERT INTO audit_log VALUES ('Bad Org', 9, '2026-12-18T09:00:00.000Z', '', 'run.read', 'ok', '{}')`,
		`INSERT INTO audit_log VALUES ('acme', 1, '2026-12-18T09:00:00.000Z', '', 'run.read', 'ok', '{}')`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err == nil {
			t.Errorf("accepted: %s", stmt)
		}
	}
	// The owner disables the triggers and edits an entry consistently (canonical, valid): reads
	// still work, but the log no longer extends the earlier signed export.
	e := audittest.Entry(1)
	e.Org, e.Seq, e.Subject = "acme", 1, "token:someone-else"
	b, err := auditlog.Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{`ALTER TABLE audit_log DISABLE TRIGGER audit_log_no_update_or_delete`,
		`UPDATE audit_log SET entry = '` + string(b) + `', subject = 'token:someone-else' WHERE org = 'acme' AND seq = 1`} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	after, _, err := l.Export(ctx, signer, audittest.Entry(0).ParsedTime())
	if err != nil {
		t.Fatal(err)
	}
	old, _ := auditlog.MarshalExport(before)
	cur, _ := auditlog.MarshalExport(after)
	if r, _ := auditlog.Verify(cur, auditlog.TrustKeys(signer.Public()), old); r.OK {
		t.Fatal("an edited row passed the consistency check against the earlier export")
	}
	// A row whose entry does not match its seq is refused on read.
	e.Seq = 7
	b, _ = auditlog.Encode(e)
	if _, err := db.ExecContext(ctx, `UPDATE audit_log SET entry = '`+string(b)+`' WHERE org = 'acme' AND seq = 2`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Entries(ctx, 0, 0); err == nil {
		t.Fatal("a row with the wrong seq was read")
	}
}

func TestPostgresOpenErrorsDoNotLeakDSN(t *testing.T) {
	const pw = "s3cret-Pa55word"
	for _, dsn := range []string{
		"postgres://emuser:" + pw + "@127.0.0.1:notaport/emdb",
		"host=127.0.0.1 port=1 user=emuser password=" + pw + " dbname=emdb connect_timeout=5 sslmode=disable",
	} {
		d, err := pgaudit.Open(ctx, dsn)
		if err == nil {
			d.Close()
			t.Errorf("Open succeeded for an unreachable server")
			continue
		}
		msg := fmt.Sprintf("%v %+v", err, err)
		if strings.Contains(msg, pw) || strings.Contains(msg, dsn) || !strings.HasPrefix(err.Error(), "pgaudit: ") {
			t.Errorf("error: %s", msg)
		}
	}
}

func TestMigrationsEmbedded(t *testing.T) {
	ms, err := pgaudit.Migrations()
	if err != nil || len(ms) == 0 || ms[0].Version != 1 || ms[0].Name != "audit_log" {
		t.Fatalf("%+v %v", ms, err)
	}
	if _, err := (&pgaudit.DB{}).Log("Not An Org"); err == nil {
		t.Fatal("bad organisation accepted")
	}
}
