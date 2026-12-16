package pgregistry_test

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

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry/pgregistry"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry/registrytest"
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
	schema := fmt.Sprintf("emr_test_%d_%d", os.Getpid(), schemaSeq.Add(1))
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

func newRegistry(t *testing.T, cfg pq.Config) *pgregistry.Registry {
	t.Helper()
	r := pgregistry.New(isolatedDB(t, cfg))
	if err := r.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return r
}

// TestPostgresConformance runs the shared registry conformance suite (the cases registry.Memory
// and registry.File pass, the concurrent registration race included) against PostgreSQL.
func TestPostgresConformance(t *testing.T) {
	cfg := testConfig(t)
	registrytest.Run(t, func(t *testing.T) registry.Registry { return newRegistry(t, cfg) })
}

// Registry and queue migrations share schema_version and run concurrently without conflict,
// repeat idempotently, and a newer registry schema is refused.
func TestPostgresMigrateWithQueue(t *testing.T) {
	db := isolatedDB(t, testConfig(t))
	r := pgregistry.New(db)
	if v, err := r.SchemaVersion(ctx); err != nil || v != 0 {
		t.Fatalf("fresh schema version %d (%v)", v, err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 6; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); errs <- pgregistry.New(db).Migrate(ctx) }()
		go func() { defer wg.Done(); errs <- pgqueue.New(db, queue.DefaultBackoff).Migrate(ctx) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent Migrate: %v", err)
		}
	}
	ms, err := pgregistry.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	if v, err := r.SchemaVersion(ctx); err != nil || v != len(ms) {
		t.Fatalf("registry schema version %d (%v), want %d", v, err, len(ms))
	}
	var rows int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM schema_version WHERE component = 'fixture-registry'`).Scan(&rows); err != nil || rows != len(ms) {
		t.Fatalf("schema_version has %d registry rows (%v), want %d", rows, err, len(ms))
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM schema_version WHERE component = 'queue'`).Scan(&rows); err != nil || rows == 0 {
		t.Fatalf("the queue's migrations are missing: %d (%v)", rows, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO schema_version (component, version, name) VALUES ('fixture-registry', 999, 'future')`); err != nil {
		t.Fatal(err)
	}
	if err := r.Migrate(ctx); err == nil || !strings.Contains(err.Error(), "newer than this binary") {
		t.Fatalf("newer schema: %v", err)
	}
}

// The table refuses UPDATE, DELETE and TRUNCATE, and its CHECKs refuse what Validate refuses, so
// a registered version cannot be rewritten even by a statement outside this package.
func TestPostgresRowsImmutable(t *testing.T) {
	db := isolatedDB(t, testConfig(t))
	r := pgregistry.New(db)
	if err := r.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	e := registrytest.Entry("m365-mail-core", "1.0.0", "a")
	if _, _, err := r.Register(ctx, e); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`UPDATE fixture_registry SET source_hash = '` + registrytest.Hash("x") + `'`,
		`DELETE FROM fixture_registry`,
		`TRUNCATE fixture_registry`,
		`INSERT INTO fixture_registry VALUES ('Bad Name', '1.0.0', 'sim', 'mail', '` + e.SourceHash + `', '` + e.ExpectedHash + `')`,
		`INSERT INTO fixture_registry VALUES ('ok', '1.0', 'sim', 'mail', '` + e.SourceHash + `', '` + e.ExpectedHash + `')`,
		`INSERT INTO fixture_registry VALUES ('ok', '1.0.0', 'sim', 'mail', 'ABC', '` + e.ExpectedHash + `')`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err == nil {
			t.Errorf("accepted: %s", stmt)
		}
	}
	if got, err := r.Get(ctx, e.Name, e.Version); err != nil || got != e {
		t.Fatalf("entry changed: %+v %v", got, err)
	}
}

func TestPostgresOpenErrorsDoNotLeakDSN(t *testing.T) {
	const pw = "s3cret-Pa55word"
	for _, dsn := range []string{
		"postgres://emuser:" + pw + "@127.0.0.1:notaport/emdb",
		"host=127.0.0.1 port=1 user=emuser password=" + pw + " dbname=emdb connect_timeout=5 sslmode=disable",
		"postgres://emuser:" + pw + "@127.0.0.1:1/emdb?sslmode=bogus",
	} {
		r, err := pgregistry.Open(ctx, dsn)
		if err == nil {
			r.Close()
			t.Errorf("Open succeeded for an unreachable server")
			continue
		}
		msg := fmt.Sprintf("%v %+v", err, err)
		if strings.Contains(msg, pw) || strings.Contains(msg, dsn) || !strings.HasPrefix(err.Error(), "pgregistry: ") {
			t.Errorf("error: %s", msg)
		}
	}
}

func TestMigrationsEmbedded(t *testing.T) {
	ms, err := pgregistry.Migrations()
	if err != nil || len(ms) == 0 || ms[0].Version != 1 || ms[0].Name != "fixture_registry" {
		t.Fatalf("%+v %v", ms, err)
	}
}
