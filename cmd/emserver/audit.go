package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"

	"github.com/hassaankhalid225/evidence-mesh/internal/api"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog/pgaudit"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/kmssign"
	"github.com/hassaankhalid225/evidence-mesh/internal/orgs"
)

// The tamper-evident audit log (ADR-0021). Where each log is kept:
//
//   - --audit-dsn-env NAME: every log in PostgreSQL (table audit_log, migrated at start), the
//     connection string read from the environment variable NAME, never from a flag.
//   - --store with --audit-log FILE: the store's log in FILE (JSON Lines, append-only, fsync'd).
//   - --orgs: each organisation's log in its "auditLog" file, and the server's own log (requests
//     that belong to no organisation: no or a bad credential, failed sign-ins) in --audit-log.
//   - otherwise in memory: lost when emserver stops, and full (every request refused, reads
//     still served) after auditlog.MaxMemoryEntries entries. emserver warns at start.
//
// --audit-key FILE (an Ed25519 private key PEM, as `emctl keys` writes) or --audit-kms-key KEY
// (AWS KMS, ADR-0020) signs tree heads on demand, for GET /api/v1/audit/export; without one the
// export answers 503 and the log is still recorded.

// envNameRE is the form of an environment variable name.
var envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// auditConfig is the audit flags.
type auditConfig struct {
	logFile, dsnEnv, keyFile, kmsKey string
}

// auditSetup is what openAudit made: the logs for the api options, the signer, and what to close.
type auditSetup struct {
	server *auditlog.Log            // Options.AuditLog (nil: in memory)
	orgs   map[string]*auditlog.Log // OrgOptions.AuditLog by organisation ID (--orgs)
	signer evidence.Signer
	close  func()
	where  string // for the start log line
}

// openAudit opens the audit logs and the tree head signer. orgList is nil for --store.
func openAudit(ctx context.Context, cfg auditConfig, orgList []orgs.Organisation, logger *slog.Logger) (*auditSetup, error) {
	st := &auditSetup{orgs: map[string]*auditlog.Log{}, close: func() {}, where: "memory"}
	if cfg.keyFile != "" && cfg.kmsKey != "" {
		return nil, errors.New("use either --audit-key or --audit-kms-key, not both")
	}
	orgFiles := false
	for _, o := range orgList {
		orgFiles = orgFiles || o.AuditLog != ""
	}
	switch {
	case cfg.dsnEnv != "" && (cfg.logFile != "" || orgFiles):
		return nil, errors.New("--audit-dsn-env keeps every audit log in PostgreSQL; it cannot be combined with --audit-log or organisations' auditLog files")
	case cfg.dsnEnv != "":
		if !envNameRE.MatchString(cfg.dsnEnv) {
			return nil, errors.New("--audit-dsn-env takes the NAME of an environment variable (letters, digits, _), not a connection string")
		}
		dsn := os.Getenv(cfg.dsnEnv)
		if dsn == "" {
			return nil, fmt.Errorf("--audit-dsn-env: environment variable %s is empty or not set", cfg.dsnEnv)
		}
		db, err := pgaudit.Open(ctx, dsn)
		if err != nil {
			return nil, fmt.Errorf("audit database from $%s: %w", cfg.dsnEnv, err)
		}
		if err := db.Migrate(ctx); err != nil {
			db.Close()
			return nil, fmt.Errorf("audit database from $%s: %w", cfg.dsnEnv, err)
		}
		st.close, st.where = db.Close, "postgres ($"+cfg.dsnEnv+")"
		open := func(org string) (*auditlog.Log, error) {
			s, err := db.Log(org)
			if err != nil {
				return nil, err
			}
			return auditlog.New(s), nil
		}
		if orgList == nil {
			if st.server, err = open(orgs.DefaultID); err != nil {
				db.Close()
				return nil, err
			}
		} else {
			if st.server, err = open(auditlog.ServerOrg); err != nil {
				db.Close()
				return nil, err
			}
			for _, o := range orgList {
				if st.orgs[o.ID], err = open(o.ID); err != nil {
					db.Close()
					return nil, err
				}
			}
		}
	default:
		openFile := func(path, org string) (*auditlog.Log, error) {
			f, err := auditlog.OpenFile(filepath.Clean(path), org)
			if err != nil {
				return nil, fmt.Errorf("audit log %s: %w", path, err)
			}
			return auditlog.New(f), nil
		}
		var err error
		if cfg.logFile != "" {
			for _, o := range orgList {
				if o.AuditLog != "" && sameFile(o.AuditLog, cfg.logFile) {
					return nil, fmt.Errorf("--audit-log %s is organisation %q's auditLog; the server's own log needs its own file", cfg.logFile, o.ID)
				}
			}
			org := orgs.DefaultID
			if orgList != nil {
				org = auditlog.ServerOrg
			}
			if st.server, err = openFile(cfg.logFile, org); err != nil {
				return nil, err
			}
			st.where = "file"
		} else {
			logger.Warn("the audit log is kept in memory: it is lost when emserver stops and refuses every request once full; give --audit-log FILE or --audit-dsn-env NAME (ADR-0021)",
				"log", map[bool]string{true: "server", false: "store"}[orgList != nil])
		}
		for _, o := range orgList {
			if o.AuditLog == "" {
				logger.Warn("organisation has no auditLog file in the organisations file: its audit log is kept in memory (ADR-0021)", "org", o.ID)
				continue
			}
			if st.orgs[o.ID], err = openFile(o.AuditLog, o.ID); err != nil {
				return nil, fmt.Errorf("organisation %q: %w", o.ID, err)
			}
			st.where = "file"
		}
	}
	switch {
	case cfg.keyFile != "":
		s, err := evidence.LoadFileSigner(filepath.Clean(cfg.keyFile))
		if err != nil {
			st.close()
			return nil, fmt.Errorf("--audit-key: %w", err)
		}
		st.signer = s
	case cfg.kmsKey != "":
		client, err := kmssign.NewClient(ctx, cfg.kmsKey)
		if err != nil {
			st.close()
			return nil, fmt.Errorf("--audit-kms-key: %w", err)
		}
		s, err := kmssign.Open(ctx, client, cfg.kmsKey)
		if err != nil {
			st.close()
			return nil, fmt.Errorf("--audit-kms-key: %w", err)
		}
		st.signer = s
	default:
		logger.Warn("no audit tree head signing key (--audit-key or --audit-kms-key): GET /api/v1/audit/export answers 503; the log is still recorded")
	}
	return st, nil
}

// sameFile reports whether two paths are one file: the same cleaned path, or os.SameFile.
func sameFile(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA == nil && errB == nil && aa == bb {
		return true
	}
	sa, errA := os.Stat(a)
	sb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(sa, sb)
}

// apply puts the logs and signer into the api options.
func (st *auditSetup) apply(opts *api.Options) {
	opts.AuditLog, opts.AuditSigner = st.server, st.signer
}

// signerKeyID is the signing key's ID for the start log line ("none" without one).
func (st *auditSetup) signerKeyID() string {
	if st.signer == nil {
		return "none"
	}
	return st.signer.KeyID()
}
