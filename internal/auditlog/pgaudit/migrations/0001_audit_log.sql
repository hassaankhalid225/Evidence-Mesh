-- Migration 1 of the PostgreSQL audit log (PRD FR-ADM-03, ADR-0021). Applied once by
-- pgaudit.Migrate, inside a transaction that also records it in schema_version (component
-- 'audit-log'). Never edit an applied migration: add a new numbered file instead.
--
-- One row per entry. entry holds the entry's RFC 8785 canonical JSON exactly as the Merkle leaf
-- hashes it (text, not jsonb: jsonb would reorder keys and change the bytes). The other columns
-- repeat fields of entry for filtering and are checked against it when a row is read.
-- org and seq: one log per organisation, numbered from 0 without gaps (seq is assigned under a
-- per-organisation advisory lock, and the primary key refuses a repeated seq).
-- The log is append-only: the triggers below refuse UPDATE, DELETE and TRUNCATE, so a later bug
-- cannot rewrite or drop an entry. Only a deliberate ALTER TABLE ... DISABLE TRIGGER by the
-- table's owner gets past them, and an export's signed tree head and consistency check then show
-- the change (ADR-0021).
CREATE TABLE audit_log (
    org      text COLLATE "C" NOT NULL CHECK (org ~ '^([a-z0-9][a-z0-9-]{0,62}|_server)$'),
    seq      bigint NOT NULL CHECK (seq >= 0),
    time     text COLLATE "C" NOT NULL CHECK (time ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{3}Z$'),
    subject  text COLLATE "C" NOT NULL,
    action   text COLLATE "C" NOT NULL,
    outcome  text COLLATE "C" NOT NULL,
    entry    text NOT NULL CHECK (length(entry) <= 4096),
    PRIMARY KEY (org, seq)
);

CREATE FUNCTION audit_log_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_log is append-only (% refused)', TG_OP
        USING ERRCODE = 'integrity_constraint_violation';
END;
$$;

CREATE TRIGGER audit_log_no_update_or_delete
    BEFORE UPDATE OR DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION audit_log_append_only();

CREATE TRIGGER audit_log_no_truncate
    BEFORE TRUNCATE ON audit_log
    FOR EACH STATEMENT EXECUTE FUNCTION audit_log_append_only();
