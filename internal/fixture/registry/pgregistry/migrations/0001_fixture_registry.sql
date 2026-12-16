-- Migration 1 of the PostgreSQL fixture registry (PRD FR-FIX-03, FR-FIX-04). Applied once by
-- pgregistry.Migrate, inside a transaction that also records it in schema_version (component
-- 'fixture-registry'). Never edit an applied migration: add a new numbered file instead.
--
-- Names and versions use COLLATE "C" so equality and ordering are by byte value, as in Go.
-- A registered version is immutable: the application only inserts (INSERT ... ON CONFLICT DO
-- NOTHING), and the triggers below refuse UPDATE, DELETE and TRUNCATE, so a later bug cannot
-- rewrite or drop a registered version. Only a deliberate ALTER TABLE ... DISABLE TRIGGER by the
-- table's owner gets past them.
CREATE TABLE fixture_registry (
    name          text COLLATE "C" NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
    version       text COLLATE "C" NOT NULL CHECK (version ~ '^[0-9]+\.[0-9]+\.[0-9]+$'),
    provider      text NOT NULL CHECK (provider <> ''),
    evidence_type text NOT NULL CHECK (evidence_type <> ''),
    source_hash   text COLLATE "C" NOT NULL CHECK (source_hash ~ '^[0-9a-f]{64}$'),
    expected_hash text COLLATE "C" NOT NULL CHECK (expected_hash ~ '^[0-9a-f]{64}$'),
    PRIMARY KEY (name, version)
);

CREATE FUNCTION fixture_registry_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'fixture_registry rows are immutable (% refused)', TG_OP
        USING ERRCODE = 'integrity_constraint_violation';
END;
$$;

CREATE TRIGGER fixture_registry_no_update_or_delete
    BEFORE UPDATE OR DELETE ON fixture_registry
    FOR EACH ROW EXECUTE FUNCTION fixture_registry_immutable();

CREATE TRIGGER fixture_registry_no_truncate
    BEFORE TRUNCATE ON fixture_registry
    FOR EACH STATEMENT EXECUTE FUNCTION fixture_registry_immutable();
