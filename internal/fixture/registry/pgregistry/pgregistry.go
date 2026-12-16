// Package pgregistry is the PostgreSQL implementation of the fixture registry
// (internal/fixture/registry; PRD FR-FIX-03, FR-FIX-04). It passes the same conformance suite as
// registry.Memory and registry.File (registrytest):
//
//   - Register is one INSERT … ON CONFLICT (name, version) DO NOTHING: of concurrent registrations
//     of one version exactly one inserts, and the others then read the committed row and compare
//     it (registry.Decide), so a different content is refused as immutable;
//   - triggers refuse UPDATE, DELETE and TRUNCATE on the table (migration 1);
//   - nothing reads the database clock.
//
// Its schema is versioned in the schema_version table shared with the job queue (component
// "fixture-registry"), under the same advisory lock as the queue's migrations, so the two can be
// migrated concurrently in one database. Connection strings are secrets: no error returned by
// this package contains the DSN or its password.
package pgregistry

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/lib/pq"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// component names the registry's rows in schema_version.
const component = "fixture-registry"

// migrateLockKey is the transaction-level advisory lock that serialises schema changes. It is the
// job queue's key (internal/queue/pgqueue), so queue and registry migrations, which may both
// create schema_version, never run at the same time in one database.
const migrateLockKey int64 = 0x456d517565756531

// maxOpenConns bounds the connections one Open makes.
const maxOpenConns = 4

// Registry is a PostgreSQL-backed registry.Registry, safe for concurrent use, also from several
// processes sharing one database.
type Registry struct {
	db      *sql.DB
	owned   bool
	secrets []string
}

var _ registry.Registry = (*Registry)(nil)

// Open connects to the database named by dsn (libpq keyword/value or postgres:// URL) and checks
// the connection. It does not create tables; call Migrate. Errors never contain the DSN.
func Open(ctx context.Context, dsn string) (*Registry, error) {
	cfg, err := pq.NewConfig(dsn)
	if err != nil {
		return nil, errors.New("pgregistry: the registry DSN cannot be parsed (its value is not shown)")
	}
	secrets := []string{dsn}
	if cfg.Password != "" {
		secrets = append(secrets, cfg.Password)
	}
	conn, err := pq.NewConnectorConfig(cfg)
	if err != nil {
		return nil, errors.New("pgregistry: the registry DSN cannot be used (its value is not shown)")
	}
	db := sql.OpenDB(conn)
	db.SetMaxOpenConns(maxOpenConns)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, redact(fmt.Errorf("pgregistry: connect: %w", err), secrets)
	}
	return &Registry{db: db, owned: true, secrets: secrets}, nil
}

// New returns a registry on an existing database handle. Close does not close db.
func New(db *sql.DB) *Registry { return &Registry{db: db} }

// Close releases the connections of a registry made by Open.
func (r *Registry) Close() {
	if r.owned {
		_ = r.db.Close()
	}
}

// Register implements registry.Registry.
func (r *Registry) Register(ctx context.Context, e registry.Entry) (registry.Entry, bool, error) {
	if err := registry.Validate(e); err != nil {
		return registry.Entry{}, false, err
	}
	res, err := r.db.ExecContext(ctx, `INSERT INTO fixture_registry
		(name, version, provider, evidence_type, source_hash, expected_hash) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (name, version) DO NOTHING`,
		e.Name, e.Version, e.Provider, e.EvidenceType, e.SourceHash, e.ExpectedHash)
	if err != nil {
		return registry.Entry{}, false, r.wrap("register", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return registry.Entry{}, false, r.wrap("register", err)
	} else if n == 1 {
		return e, true, nil
	}
	existing, err := r.Get(ctx, e.Name, e.Version)
	if err != nil {
		return registry.Entry{}, false, err
	}
	return registry.Decide(&existing, e)
}

const columns = `name, version, provider, evidence_type, source_hash, expected_hash`

func scan(row interface{ Scan(...any) error }) (registry.Entry, error) {
	var e registry.Entry
	err := row.Scan(&e.Name, &e.Version, &e.Provider, &e.EvidenceType, &e.SourceHash, &e.ExpectedHash)
	return e, err
}

// Get implements registry.Registry.
func (r *Registry) Get(ctx context.Context, name, version string) (registry.Entry, error) {
	e, err := scan(r.db.QueryRowContext(ctx, `SELECT `+columns+` FROM fixture_registry WHERE name = $1 AND version = $2`, name, version))
	if errors.Is(err, sql.ErrNoRows) {
		return registry.Entry{}, registry.ErrNotFound
	}
	if err != nil {
		return registry.Entry{}, r.wrap("get", err)
	}
	return e, nil
}

// List implements registry.Registry.
func (r *Registry) List(ctx context.Context) ([]registry.Entry, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+columns+` FROM fixture_registry`)
	if err != nil {
		return nil, r.wrap("list", err)
	}
	defer func() { _ = rows.Close() }()
	out := []registry.Entry{}
	for rows.Next() {
		e, err := scan(rows)
		if err != nil {
			return nil, r.wrap("list", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, r.wrap("list", err)
	}
	registry.SortEntries(out)
	return out, nil
}

// Migration is one embedded, numbered schema change.
type Migration struct {
	Version int
	Name    string
	SQL     string
}

var migrationName = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.sql$`)

// Migrations returns the embedded migrations in version order, numbered 1..n without gaps.
func Migrations() ([]Migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	var out []Migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("pgregistry: migration file %q is not named NNNN_name.sql", e.Name())
		}
		v, _ := strconv.Atoi(m[1])
		body, err := migrationFiles.ReadFile("migrations/" + e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, Migration{Version: v, Name: m[2], SQL: string(body)})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Version < out[b].Version })
	for i, m := range out {
		if m.Version != i+1 {
			return nil, fmt.Errorf("pgregistry: migrations are not numbered 1..%d (found %d at position %d)", len(out), m.Version, i+1)
		}
	}
	return out, nil
}

// SchemaVersion returns the registry schema version recorded in the database, 0 if none.
func (r *Registry) SchemaVersion(ctx context.Context) (int, error) {
	var exists bool
	if err := r.db.QueryRowContext(ctx, `SELECT to_regclass('schema_version') IS NOT NULL`).Scan(&exists); err != nil {
		return 0, r.wrap("schema version", err)
	}
	if !exists {
		return 0, nil
	}
	var v int
	err := r.db.QueryRowContext(ctx, `SELECT coalesce(max(version), 0) FROM schema_version WHERE component = $1`, component).Scan(&v)
	return v, r.wrap("schema version", err)
}

// Migrate brings the registry schema up to the latest embedded migration: idempotent, safe to
// call from several processes at once (one transaction under the advisory lock), and refusing a
// database whose registry schema is newer than this binary.
func (r *Registry) Migrate(ctx context.Context) error {
	ms, err := Migrations()
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return r.wrap("migrate", err)
	}
	err = migrate(ctx, tx, ms)
	if err != nil {
		_ = tx.Rollback()
		return r.wrap("migrate", err)
	}
	return r.wrap("migrate", tx.Commit())
}

func migrate(ctx context.Context, tx *sql.Tx, ms []Migration) error {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, migrateLockKey); err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, schemaVersionExists).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		// The same definition as the job queue's (internal/queue/pgqueue).
		if _, err := tx.ExecContext(ctx, `CREATE TABLE schema_version (
				component text COLLATE "C" NOT NULL,
				version   integer NOT NULL CHECK (version >= 1),
				name      text NOT NULL,
				PRIMARY KEY (component, version))`); err != nil {
			return err
		}
	}
	var current int
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(version), 0) FROM schema_version WHERE component = $1`,
		component).Scan(&current); err != nil {
		return err
	}
	if current > len(ms) {
		return fmt.Errorf("database fixture registry schema is version %d, newer than this binary (%d); upgrade EvidenceMesh", current, len(ms))
	}
	for _, m := range ms[current:] {
		if _, err := tx.ExecContext(ctx, m.SQL); err != nil {
			return fmt.Errorf("migration %d (%s): %w", m.Version, m.Name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version (component, version, name) VALUES ($1, $2, $3)`,
			component, m.Version, m.Name); err != nil {
			return err
		}
	}
	return nil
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

func (r *Registry) wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	return redact(fmt.Errorf("pgregistry: %s: %w", op, err), r.secrets)
}

// schemaVersionExists is the job queue's check (internal/queue/pgqueue): it reads pg_class with
// the statement's snapshot, because to_regclass can answer from a catalog cache not yet refreshed
// after the advisory lock wait, and the CREATE TABLE would then fail with 42P07.
const schemaVersionExists = `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_class c
	JOIN unnest(current_schemas(false)) AS s(name) ON c.relnamespace = s.name::regnamespace
	WHERE c.relname = 'schema_version')`
