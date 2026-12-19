package campaign

// Plan before seed (ADR-0026): PreRegister signs and time-stamps the test plan before anything is
// seeded, PreRegistered.Seed seeds the fixture under it, and PreRegistered.CommitPlan signs the
// seed record (plan.json) that binds the provider IDs to it. Collect and Finish follow as for any
// plan.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/version"
)

// MaxClockSkew is how far the local clock may be behind the pre-registration's RFC 3161 time.
// Seeding starts only once the local clock has reached that time, so the first seed request is
// recorded at or after it (check V23); if that would mean waiting longer than this, the clocks
// disagree too much to record a meaningful order and seeding is refused.
const MaxClockSkew = 10 * time.Second

// PreRegistered is a run whose pre-registration is signed, time-stamped and written to
// Config.PackDir: seeding may start.
type PreRegistered struct {
	c       Config
	w       *evidence.Writer
	exp     *fixture.Expanded
	pre     *evidence.PreRegistration
	preHash string
	preTime time.Time
	gt      *provider.GroundTruth
	rec     evidence.SeedRecord
}

// PreRegistration returns the signed pre-registration.
func (p *PreRegistered) PreRegistration() *evidence.PreRegistration { return p.pre }

// Time returns the RFC 3161 time of the pre-registration's token.
func (p *PreRegistered) Time() time.Time { return p.preTime }

// GroundTruth returns the seeded ground truth (nil before Seed).
func (p *PreRegistered) GroundTruth() *provider.GroundTruth { return p.gt }

// Expand expands a fixture set against the provider's catalogue (the deterministic seed plan and
// expected items the pre-registration commits to).
func Expand(p provider.Provider, set *fixture.Set) (*fixture.Expanded, error) {
	return fixture.Expand(set, p.Catalogue())
}

// ExpectedGroundTruth is the ground truth a seeding of exp is expected to give, before seeding:
// the expected items without provider IDs or captured values. Callers use it to derive what the
// plan registers from the fixture alone, such as the documented listing caps of its item kinds
// (limits.CapLimitations).
func ExpectedGroundTruth(p provider.Provider, exp *fixture.Expanded) *provider.GroundTruth {
	items := append([]model.Item(nil), exp.Items...)
	return &provider.GroundTruth{Provider: p.Name(), FixtureSet: exp.Metadata, SourceHash: exp.SourceHash, ExpectedHash: exp.ExpectedHash,
		ContainerIDs: map[string]string{}, ContainerKinds: provider.ContainerKinds(exp), Items: items, Cat: p.Catalogue()}
}

// PreRegister builds the pre-registration of a run of the expanded fixture exp (the recipe and
// second path, limitations, requirement profile, baseline, seed verification and settle window
// the provider declares, and the plan version after c.PreviousPlan), signs and time-stamps it and
// writes it into c.PackDir. Nothing is seeded yet. c.GroundTruth must be nil: the ground truth
// comes from Seed.
func PreRegister(ctx context.Context, c Config, exp *fixture.Expanded) (*PreRegistered, error) {
	c.defaults()
	if c.GroundTruth != nil {
		return nil, errors.New("campaign: a pre-registered run seeds its own ground truth; Config.GroundTruth must be nil")
	}
	seedVer, settle, stability, err := seedMethods(c.Provider)
	if err != nil {
		return nil, err
	}
	pre, err := evidence.BuildPreRegistration(evidence.PreRegistrationInput{
		ProviderName: c.Provider.Name(), Catalogue: c.Provider.Catalogue(), Expanded: exp, Recipe: c.Recipe, PathB: c.PathB,
		Limitations: c.Limitations, Registry: c.Registry, Profile: c.RequirementProfile, SeedVerification: seedVer, SeedSettle: settle,
		StabilityReRead: stability, BaselineSchema: c.BaselineSchema, EngineVersion: version.Version, Now: c.Now(),
		Previous: c.PreviousPlan,
	})
	if err != nil {
		return nil, fmt.Errorf("campaign: pre-registration: %w", err)
	}
	w := c.writer()
	h, t, err := w.PreRegister(ctx, pre)
	if err != nil {
		return nil, fmt.Errorf("campaign: pre-register: %w", err)
	}
	return &PreRegistered{c: c, w: w, exp: exp, pre: pre, preHash: h, preTime: t}, nil
}

// Seed seeds the pre-registered fixture into the provider (capture store c.Store) and returns the
// ground truth. It first waits, at most MaxClockSkew, until the local clock has reached the
// pre-registration's RFC 3161 time, then records that clock reading as the first seed request
// time (every seed request is sent after it) and the time seeding ended. It runs once.
func (p *PreRegistered) Seed(ctx context.Context) (*provider.GroundTruth, error) {
	if p.gt != nil {
		return nil, errors.New("campaign: the pre-registered fixture is already seeded")
	}
	c := &p.c
	if wait := p.preTime.Sub(c.Now()); wait > 0 {
		if wait > MaxClockSkew {
			return nil, fmt.Errorf("campaign: the local clock is %s behind the pre-registration's time-stamp (%s); "+
				"refusing to seed, since the first seed request would be recorded before it (more than %s skew)",
				wait.Round(time.Millisecond), p.preTime.UTC().Format(time.RFC3339), MaxClockSkew)
		}
		if err := c.Sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
	first := c.Now().UTC()
	if first.Before(p.preTime) {
		return nil, fmt.Errorf("campaign: the local clock (%s) has not reached the pre-registration's time-stamp (%s); refusing to seed",
			first.Format(time.RFC3339Nano), p.preTime.UTC().Format(time.RFC3339))
	}
	gt, err := c.Provider.Seed(ctx, p.exp, c.Store)
	if err != nil {
		return nil, fmt.Errorf("campaign: seed: %w", err)
	}
	ended := c.Now().UTC()
	gt.SeededAt = ended.Format(time.RFC3339)
	p.gt = gt
	p.rec = evidence.SeedRecord{FirstRequestAt: model.FormatTime(first), EndedAt: model.FormatTime(ended)}
	return gt, nil
}

// CommitPlan signs and time-stamps plan.json, the seed record: the pre-registration's method and
// judgement, the seeded ground truth and its acceptance criteria, and seedRecord binding them
// (evidence.BuildSeededPlan). Ground truth that is not what the pre-registration expects is
// refused before anything is signed.
func (p *PreRegistered) CommitPlan(ctx context.Context) (*Planned, error) {
	if p.gt == nil {
		return nil, errors.New("campaign: seed the pre-registered fixture before committing its plan")
	}
	c := p.c
	c.GroundTruth = p.gt
	plan, err := evidence.BuildSeededPlan(p.pre, p.preHash, p.gt, c.RequirementProfile, p.rec, c.Now())
	if err != nil {
		return nil, fmt.Errorf("campaign: %w", err)
	}
	planHash, err := p.w.CommitPlan(ctx, plan)
	if err != nil {
		return nil, fmt.Errorf("campaign: commit plan: %w", err)
	}
	return &Planned{c: c, w: p.w, plan: plan, planHash: planHash}, nil
}

// RunPreRegistered is a whole pre-registered run in one process: PreRegister, Seed, CommitPlan,
// Collect and Finish. afterSeed, if not nil, runs between seeding and the plan commit (tests and
// demos change the provider's behaviour there).
func RunPreRegistered(ctx context.Context, c Config, exp *fixture.Expanded, afterSeed func(*provider.GroundTruth)) (*Outcome, error) {
	pr, err := PreRegister(ctx, c, exp)
	if err != nil {
		return nil, err
	}
	gt, err := pr.Seed(ctx)
	if err != nil {
		return nil, err
	}
	if afterSeed != nil {
		afterSeed(gt)
	}
	p, err := pr.CommitPlan(ctx)
	if err != nil {
		return nil, err
	}
	col, err := p.Collect(ctx)
	if err != nil {
		return nil, err
	}
	return p.Finish(ctx, col)
}
