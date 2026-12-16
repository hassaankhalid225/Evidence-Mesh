package pgqueue

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// component names the queue's rows in schema_version, so other components can version their own
// tables in the same table later.
const component = "queue"

// migrateLockKey is the transaction-level advisory lock that serialises concurrent Migrate calls
// on one database (any 64-bit constant private to EvidenceMesh; "EmQueue1" in ASCII).
const migrateLockKey int64 = 0x456d517565756531

// Migration is one embedded, numbered schema change.
type Migration struct {
	Version int
	Name    string
	SQL     string
}

var migrationName = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.sql$`)

// Migrations returns the embedded migrations in version order. Versions start at 1 and have no
// gaps; a broken set is a programming error and panics in tests.
func Migrations() ([]Migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	var out []Migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("pgqueue: migration file %q is not named NNNN_name.sql", e.Name())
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
			return nil, fmt.Errorf("pgqueue: migrations are not numbered 1..%d (found %d at position %d)", len(out), m.Version, i+1)
		}
	}
	return out, nil
}

// SchemaVersion returns the queue schema version recorded in the database, 0 if none.
func (q *Queue) SchemaVersion(ctx context.Context) (int, error) {
	var exists bool
	if err := q.db.QueryRowContext(ctx, `SELECT to_regclass('schema_version') IS NOT NULL`).Scan(&exists); err != nil {
		return 0, q.wrap("schema version", err)
	}
	if !exists {
		return 0, nil
	}
	var v int
	err := q.db.QueryRowContext(ctx, `SELECT coalesce(max(version), 0) FROM schema_version WHERE component = $1`, component).Scan(&v)
	return v, q.wrap("schema version", err)
}

// Migrate brings the queue schema up to the latest embedded migration. It is idempotent and safe
// to call from several processes at once: all of it runs in one transaction that first takes a
// transaction-level advisory lock, so callers queue up and later ones find nothing to do. A
// database whose schema is newer than this binary is refused rather than touched.
func (q *Queue) Migrate(ctx context.Context) error {
	ms, err := Migrations()
	if err != nil {
		return err
	}
	err = q.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, migrateLockKey); err != nil {
			return err
		}
		// Only create schema_version when it is missing, so that a role without CREATE privilege
		// can run an already migrated queue.
		var exists bool
		if err := tx.QueryRowContext(ctx, schemaVersionExists).Scan(&exists); err != nil {
			return err
		}
		if !exists {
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
			return fmt.Errorf("database queue schema is version %d, newer than this binary (%d); upgrade EvidenceMesh", current, len(ms))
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
	})
	return q.wrap("migrate", err)
}

// schemaVersionExists reports whether a schema_version table is on the search path. It reads
// pg_class with the statement's snapshot rather than calling to_regclass: to_regclass looks the
// name up in the backend's catalog cache, which a transaction that waited on the advisory lock
// may not have refreshed since another session created the table, so it could answer false and
// the CREATE TABLE would then fail with 42P07 (seen with concurrent Migrate calls).
const schemaVersionExists = `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_class c
	JOIN unnest(current_schemas(false)) AS s(name) ON c.relnamespace = s.name::regnamespace
	WHERE c.relname = 'schema_version')`
