// Package pgaudit is the PostgreSQL store of the audit log (internal/auditlog; PRD FR-ADM-03,
// ADR-0021). It passes the same conformance suite as auditlog.Memory and auditlog.File
// (audittest):
//
//   - one table, audit_log, holds every organisation's log; a Store is bound to one organisation
//     when it is made (DB.Log) and every statement it runs names that organisation, so one
//     organisation's store never reads another's rows;
//   - Append takes a transaction-level advisory lock for the organisation, reads the next seq
//     and inserts, so concurrent appends from any number of processes get consecutive seqs;
//   - each row keeps the entry's canonical JSON byte for byte (the Merkle leaf); reads decode and
//     check it, and check it against the row's org and seq;
//   - triggers refuse UPDATE, DELETE and TRUNCATE (migration 1);
//   - nothing reads the database clock.
//
// Its schema is versioned in the schema_version table shared with the job queue and the fixture
// registry (component "audit-log"), under the same advisory lock as their migrations. Connection
// strings are secrets: no error returned by this package contains the DSN or its password.
package pgaudit

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/lib/pq"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// component names the audit log's rows in schema_version.
const component = "audit-log"

// migrateLockKey is the job queue's migration lock key (internal/queue/pgqueue), so every
// component's migrations, which may all create schema_version, run one at a time per database.
const migrateLockKey int64 = 0x456d517565756531

// maxOpenConns bounds the connections one Open makes.
const maxOpenConns = 8

// DB is a PostgreSQL database holding audit logs. It is safe for concurrent use.
type DB struct {
	db      *sql.DB
	owned   bool
	secrets []string
}

// Open connects to the database named by dsn (libpq keyword/value or postgres:// URL) and checks
// the connection. It does not create tables; call Migrate. Errors never contain the DSN.
func Open(ctx context.Context, dsn string) (*DB, error) {
	cfg, err := pq.NewConfig(dsn)
	if err != nil {
		return nil, errors.New("pgaudit: the audit log DSN cannot be parsed (its value is not shown)")
	}
	secrets := []string{dsn}
	if cfg.Password != "" {
		secrets = append(secrets, cfg.Password)
	}
	conn, err := pq.NewConnectorConfig(cfg)
	if err != nil {
		return nil, errors.New("pgaudit: the audit log DSN cannot be used (its value is not shown)")
	}
	db := sql.OpenDB(conn)
	db.SetMaxOpenConns(maxOpenConns)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, redact(fmt.Errorf("pgaudit: connect: %w", err), secrets)
	}
	return &DB{db: db, owned: true, secrets: secrets}, nil
}

// New returns a DB on an existing database handle. Close does not close db.
func New(db *sql.DB) *DB { return &DB{db: db} }

// Close releases the connections of a DB made by Open.
func (d *DB) Close() {
	if d.owned {
		_ = d.db.Close()
	}
}

// Log returns organisation org's store (org is an organisation ID or auditlog.ServerOrg).
func (d *DB) Log(org string) (*Store, error) {
	if !auditlog.ValidOrg(org) {
		return nil, fmt.Errorf("pgaudit: %q is not an organisation ID", org)
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte("evidencemesh-audit-log:" + org))
	return &Store{d: d, org: org, lockKey: int64(h.Sum64())}, nil //nolint:gosec // a lock key, any 64 bits
}

// Store is one organisation's audit log in the database.
type Store struct {
	d       *DB
	org     string
	lockKey int64 // the organisation's advisory lock (FNV-1a of a fixed prefix and the ID)
}

var _ auditlog.Store = (*Store)(nil)

// Org implements auditlog.Store.
func (s *Store) Org() string { return s.org }

// Append implements auditlog.Store.
func (s *Store) Append(ctx context.Context, e auditlog.Entry) (auditlog.Entry, error) {
	if _, err := auditlog.Encode(withOrg(e, s.org)); err != nil {
		return auditlog.Entry{}, err // refuse an invalid entry before touching the database
	}
	tx, err := s.d.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return auditlog.Entry{}, s.d.wrap("append", err)
	}
	out, err := s.appendTx(ctx, tx, e)
	if err != nil {
		_ = tx.Rollback()
		return auditlog.Entry{}, s.d.wrap("append", err)
	}
	if err := tx.Commit(); err != nil {
		return auditlog.Entry{}, s.d.wrap("append", err)
	}
	return out, nil
}

func withOrg(e auditlog.Entry, org string) auditlog.Entry {
	e.Org = org
	return e
}

func (s *Store) appendTx(ctx context.Context, tx *sql.Tx, e auditlog.Entry) (auditlog.Entry, error) {
	// One appender per organisation at a time, across every process; released at commit.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, s.lockKey); err != nil {
		return auditlog.Entry{}, err
	}
	var next int64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(seq) + 1, 0) FROM audit_log WHERE org = $1`, s.org).Scan(&next); err != nil {
		return auditlog.Entry{}, err
	}
	e.Org, e.Seq = s.org, next
	b, err := auditlog.Encode(e)
	if err != nil {
		return auditlog.Entry{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_log (org, seq, time, subject, action, outcome, entry)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, s.org, next, e.Time, e.Subject, e.Action, e.Outcome, string(b)); err != nil {
		return auditlog.Entry{}, err
	}
	return e, nil
}

// Entries implements auditlog.Store.
func (s *Store) Entries(ctx context.Context, from int64, limit int) ([]auditlog.Entry, error) {
	if from < 0 {
		from = 0
	}
	q := `SELECT seq, entry FROM audit_log WHERE org = $1 AND seq >= $2 ORDER BY seq`
	args := []any{s.org, from}
	if limit > 0 {
		q += ` LIMIT $3`
		args = append(args, limit)
	}
	rows, err := s.d.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, s.d.wrap("entries", err)
	}
	defer func() { _ = rows.Close() }()
	out := []auditlog.Entry{}
	want := from
	for rows.Next() {
		var seq int64
		var text string
		if err := rows.Scan(&seq, &text); err != nil {
			return nil, s.d.wrap("entries", err)
		}
		e, err := auditlog.Decode([]byte(text))
		if err != nil {
			return nil, fmt.Errorf("%w: organisation %q seq %d: %w", auditlog.ErrCorrupt, s.org, seq, err)
		}
		if seq != want || e.Seq != seq || e.Org != s.org {
			return nil, fmt.Errorf("%w: organisation %q: row seq %d holds entry seq %d of %q, want seq %d", auditlog.ErrCorrupt, s.org, seq, e.Seq, e.Org, want)
		}
		out = append(out, e)
		want++
	}
	if err := rows.Err(); err != nil {
		return nil, s.d.wrap("entries", err)
	}
	return out, nil
}

// Size implements auditlog.Store.
func (s *Store) Size(ctx context.Context) (int64, error) {
	var n int64
	err := s.d.db.QueryRowContext(ctx, `SELECT coalesce(max(seq) + 1, 0) FROM audit_log WHERE org = $1`, s.org).Scan(&n)
	return n, s.d.wrap("size", err)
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
			return nil, fmt.Errorf("pgaudit: migration file %q is not named NNNN_name.sql", e.Name())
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
			return nil, fmt.Errorf("pgaudit: migrations are not numbered 1..%d (found %d at position %d)", len(out), m.Version, i+1)
		}
	}
	return out, nil
}

// SchemaVersion returns the audit log schema version recorded in the database, 0 if none.
func (d *DB) SchemaVersion(ctx context.Context) (int, error) {
	var exists bool
	if err := d.db.QueryRowContext(ctx, schemaVersionExists).Scan(&exists); err != nil {
		return 0, d.wrap("schema version", err)
	}
	if !exists {
		return 0, nil
	}
	var v int
	err := d.db.QueryRowContext(ctx, `SELECT coalesce(max(version), 0) FROM schema_version WHERE component = $1`, component).Scan(&v)
	return v, d.wrap("schema version", err)
}

// Migrate brings the audit log schema up to the latest embedded migration: idempotent, safe to
// call from several processes at once (one transaction under the advisory lock), and refusing a
// database whose audit log schema is newer than this binary.
func (d *DB) Migrate(ctx context.Context) error {
	ms, err := Migrations()
	if err != nil {
		return err
	}
	tx, err := d.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return d.wrap("migrate", err)
	}
	if err := migrate(ctx, tx, ms); err != nil {
		_ = tx.Rollback()
		return d.wrap("migrate", err)
	}
	return d.wrap("migrate", tx.Commit())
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
		return fmt.Errorf("database audit log schema is version %d, newer than this binary (%d); upgrade EvidenceMesh", current, len(ms))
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

func (d *DB) wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	return redact(fmt.Errorf("pgaudit: %s: %w", op, err), d.secrets)
}

// schemaVersionExists is the job queue's check (internal/queue/pgqueue): it reads pg_class with
// the statement's snapshot, because to_regclass can answer from a catalog cache not yet refreshed
// after the advisory lock wait, and the CREATE TABLE would then fail with 42P07.
const schemaVersionExists = `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_class c
	JOIN unnest(current_schemas(false)) AS s(name) ON c.relnamespace = s.name::regnamespace
	WHERE c.relname = 'schema_version')`
