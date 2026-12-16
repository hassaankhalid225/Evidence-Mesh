// Package campaign runs one evidence-producing test: pre-register the plan, verify the seed,
// collect, reconcile, and seal a signed evidence pack. Seeding is separate (ground truth is long-lived and reused by
// many runs); see Seed.
package campaign

import (
	"context"
	"fmt"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/version"
)

// Seed expands a fixture set and seeds it, stamping SeededAt with the real time.
func Seed(ctx context.Context, p provider.Provider, set *fixture.Set, store capture.Store, now func() time.Time) (*fixture.Expanded, *provider.GroundTruth, error) {
	exp, err := fixture.Expand(set, p.Catalogue())
	if err != nil {
		return nil, nil, err
	}
	gt, err := p.Seed(ctx, exp, store)
	if err != nil {
		return exp, nil, err
	}
	gt.SeededAt = now().UTC().Format(time.RFC3339)
	return exp, gt, nil
}

// Config for one run.
type Config struct {
	Provider       provider.Provider
	GroundTruth    *provider.GroundTruth
	Recipe         provider.Recipe
	Store          capture.Store
	Signer         evidence.Signer
	TSA            evidence.Timestamper
	TSARootPEM     []byte // development TSA root to ship in the pack (optional)
	KeyHistory     []byte // publisher key history to ship in the pack (optional, FR-EVD-11)
	PackDir        string
	Limitations    []reconcile.Limitation
	TenantSettings map[string]string
	// Baseline raw-schema fingerprint from a previous run (optional) for STRUCT-001.
	BaselineSchema []string
	Now            func() time.Time
}

// Outcome of a run.
type Outcome struct {
	Manifest *evidence.Manifest
	Result   *reconcile.Result
	Schema   []string // raw-schema fingerprint of this run (store as next baseline)
	PackDir  string
}

// Run executes plan → seed verification → collect → reconcile → seal. Seed verification runs
// when the provider implements provider.SeedVerifier; when it finds a seeded item missing or
// changed, the run still collects and reconciles (findings are evidence too) but its verdict is
// SEED_INCOMPLETE.
func Run(ctx context.Context, c Config) (*Outcome, error) {
	if c.Now == nil {
		c.Now = time.Now
	}
	w := &evidence.Writer{Dir: c.PackDir, Signer: c.Signer, TSA: c.TSA, TSARootPEM: c.TSARootPEM, KeyHistory: c.KeyHistory}
	plan, err := evidence.BuildPlan(c.GroundTruth, c.Recipe, c.Limitations, version.Version, c.Now())
	if err != nil {
		return nil, err
	}
	plan.BaselineSchema = c.BaselineSchema
	sv, verifies := c.Provider.(provider.SeedVerifier)
	if verifies {
		plan.SeedVerification = provider.SeedVerificationReadBack
	}
	planHash, err := w.CommitPlan(ctx, plan)
	if err != nil {
		return nil, fmt.Errorf("campaign: commit plan: %w", err)
	}
	var readBack *provider.SeedReadBack
	if verifies {
		if readBack, err = sv.VerifySeed(ctx, c.GroundTruth, c.Store); err != nil {
			return nil, fmt.Errorf("campaign: seed verification: %w", err)
		}
	}
	started := c.Now()
	col, err := c.Provider.Collect(ctx, c.GroundTruth, c.Recipe, c.Store)
	if err != nil {
		return nil, fmt.Errorf("campaign: collect: %w", err)
	}
	ended := c.Now()
	col.SeedReadBack = readBack
	schema, err := reconcile.Fingerprint(col, c.Store)
	if err != nil {
		return nil, err
	}
	res := reconcile.Reconcile(c.GroundTruth, col, reconcile.Options{
		Limitations: plan.Limitations, BaselineSchema: plan.BaselineSchema, CurrentSchema: schemaIf(plan.BaselineSchema, schema),
		SeedVerification: plan.SeedVerification != "",
	})
	m, err := w.Seal(ctx, evidence.SealInput{
		Plan: plan, PlanPayloadSHA256: planHash, GroundTruth: c.GroundTruth, Collection: col, Result: res,
		Store: c.Store, EngineVersion: version.Version, CollectorVersion: c.Provider.Name() + "/" + version.Version,
		TenantSettings: c.TenantSettings, CollectionStarted: started, CollectionEnded: ended,
	})
	if err != nil {
		return nil, fmt.Errorf("campaign: seal: %w", err)
	}
	return &Outcome{Manifest: m, Result: res, Schema: schema, PackDir: c.PackDir}, nil
}

// schemaIf returns cur only when a baseline exists (so STRUCT-001 compares like with like).
func schemaIf(base, cur []string) []string {
	if len(base) == 0 {
		return nil
	}
	return cur
}
