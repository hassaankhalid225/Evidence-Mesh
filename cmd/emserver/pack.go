package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/api"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/kmssign"
)

// Server-side pack generation (ADR-0024). The period pack signing key is configured by the
// operator, never taken from a request, and never defaults to a file in the store:
//
//   - --pack-key FILE: an Ed25519 private key PEM (as `emctl keys` writes), named explicitly;
//   - --kms-key KEY: an AWS KMS Ed25519 key (ADR-0020; key ID, ARN or alias; credentials from
//     the standard AWS chain), so the private key never leaves KMS.
//
// The two are mutually exclusive. Without either, POST /api/v1/packs/jobs answers 503
// signing-unavailable for period packs (run-pack exports and the preview keep working). The key
// must be valid now in the store's key history (ADR-0007), checked on every create.
//
// --pack-tsa-url names the RFC 3161 TSA that time-stamps each pack index; without it the store's
// development TSA (keys/dev-tsa-*.pem) is used when present, as with `emctl bundle`. With a real
// TSA, give its root with --tsa-root so the server's own verification of the pack passes.

// packConfig is the pack generation flags.
type packConfig struct {
	keyFile, kmsKey, tsaURL string
	workers, maxActive      int
	maxBytes                int64
	retention               time.Duration
}

// packSetup is what openPack made, for the api options and the start log line.
type packSetup struct {
	signer evidence.Signer
	tsa    evidence.Timestamper
	limits api.PackJobLimits
}

// openPack opens the pack signer and checks the limits.
func openPack(ctx context.Context, cfg packConfig, logger *slog.Logger) (*packSetup, error) {
	if cfg.keyFile != "" && cfg.kmsKey != "" {
		return nil, errors.New("use either --pack-key or --kms-key, not both")
	}
	if cfg.workers < 0 || cfg.maxActive < 0 || cfg.maxBytes < 0 || cfg.retention < 0 {
		return nil, errors.New("--pack-workers, --pack-max-jobs, --pack-max-bytes and --pack-retention cannot be negative (0 means the default)")
	}
	if cfg.workers > 64 {
		return nil, errors.New("--pack-workers: at most 64")
	}
	st := &packSetup{limits: api.PackJobLimits{Workers: cfg.workers, MaxActive: cfg.maxActive, MaxBytes: cfg.maxBytes, Retention: cfg.retention}}
	switch {
	case cfg.keyFile != "":
		s, err := evidence.LoadFileSigner(filepath.Clean(cfg.keyFile))
		if err != nil {
			return nil, fmt.Errorf("--pack-key: %w", err)
		}
		st.signer = s
	case cfg.kmsKey != "":
		client, err := kmssign.NewClient(ctx, cfg.kmsKey)
		if err != nil {
			return nil, fmt.Errorf("--kms-key: %w", err)
		}
		s, err := kmssign.Open(ctx, client, cfg.kmsKey)
		if err != nil {
			return nil, fmt.Errorf("--kms-key: %w", err)
		}
		st.signer = s
	default:
		logger.Warn("no pack signing key (--pack-key or --kms-key): generating a period pack answers 503 signing-unavailable; the preview and run-pack exports work (ADR-0024)")
	}
	if cfg.tsaURL != "" {
		u, err := url.Parse(cfg.tsaURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return nil, fmt.Errorf("--pack-tsa-url %q is not an http(s) URL", cfg.tsaURL)
		}
		st.tsa = &evidence.HTTPTSA{URL: cfg.tsaURL, Client: &http.Client{Timeout: 30 * time.Second}}
	}
	return st, nil
}

// apply puts the signer, TSA and limits into the api options.
func (st *packSetup) apply(opts *api.Options) {
	opts.PackSigner, opts.PackTSA, opts.PackJobs = st.signer, st.tsa, st.limits
}

// keyID is the pack key's ID for the start log line ("none" without one).
func (st *packSetup) keyID() string {
	if st.signer == nil {
		return "none"
	}
	return st.signer.KeyID()
}
