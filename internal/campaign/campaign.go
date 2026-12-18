// Package campaign runs one evidence-producing test: pre-register the plan, verify the seed,
// collect, reconcile, and seal a signed evidence pack. Seeding is separate (ground truth is long-lived and reused by
// many runs); see Seed.
package campaign

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	Provider    provider.Provider
	GroundTruth *provider.GroundTruth
	Recipe      provider.Recipe
	// PathB, when set, is a second official path to the same evidence (PRD F-REC-04, FR-REC-05;
	// ADR-0017): pre-registered in the plan (plan.pathB), collected after Recipe, and reconciled
	// against the ground truth and against Recipe's collection.
	PathB          *provider.Recipe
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
	// RequirementProfile is the customer requirement profile applied to the plan's per-assertion
	// acceptance criteria (optional; PRD FR-EVD-03).
	RequirementProfile *evidence.RequirementProfile
	Now                func() time.Time
	// Sleep waits during the seed read-back's settle window (default: a real wait that ends early
	// when ctx is done). Tests inject one that advances their clock.
	Sleep func(ctx context.Context, d time.Duration) error
	// Build is the build record sealed into the manifest (PRD FR-EVD-04 build digest and
	// dependency versions). Nil: this process's own build (evidence.CurrentBuild). Tests set a
	// fixed one to compare builds.
	Build *evidence.BuildRecord
	// PreviousPlan is the stream's latest plan version, as the drift ledger records it (ADR-0026):
	// PreRegister gives the same version when the plan's definition is unchanged, and the next
	// one, superseding it, when it changed. Nil: the stream's first plan (1.0.0).
	PreviousPlan *evidence.PlanVersion
	// Registry names the known-limitations registry Limitations come from (PRD FR-ENG-05; plan
	// limitationsRegistry, rule sets from rs-1.7.0). Nil: the plan names none.
	Registry *evidence.RegistryRef
	// DriftPreview, when set, computes the drift-state transitions the run will cause in the drift
	// ledger it is recorded in (PRD FR-EVD-01 #17; drift.Ledger.Preview). It is called after
	// reconciliation and before sealing, with the run's stream (evidence.StreamID) and result, and
	// its record is sealed into the manifest. pv is the run's pre-registered plan version (nil for
	// a plan not pre-registered): the preview must see a plan change exactly as the ledger append
	// will (ADR-0026). Nil: the manifest records no transitions.
	DriftPreview func(stream string, pv *evidence.PlanVersion, res *reconcile.Result) (*evidence.DriftRecord, error)
}

func (c *Config) build() *evidence.BuildRecord {
	if c.Build != nil {
		return c.Build
	}
	return evidence.CurrentBuild()
}

// Outcome of a run.
type Outcome struct {
	Manifest *evidence.Manifest
	Result   *reconcile.Result
	Schema   []string // raw-schema fingerprint of this run (store as next baseline)
	// Collection is the collection as sealed, with the seed read-back and stability re-read.
	Collection *provider.Collection
	PackDir    string
}

// Run executes plan → seed verification (within the provider's settle window) → collect →
// reconcile → stability re-read → seal. Seed verification and the stability re-read run when the
// provider implements provider.SeedVerifier; when either finds a seeded item missing or changed,
// the run still collects and reconciles (findings are evidence too) but its verdict is
// SEED_INCOMPLETE.
//
// Run is CommitPlan, then Planned.Collect, then Planned.Finish in one process. `emctl seed`,
// `emctl collect` and `emctl reconcile` call the three steps separately (PRD F-CLI-01), with
// ResumePlan reopening the signed plan in between; the result is the same pack.
func Run(ctx context.Context, c Config) (*Outcome, error) {
	p, err := CommitPlan(ctx, c)
	if err != nil {
		return nil, err
	}
	col, err := p.Collect(ctx)
	if err != nil {
		return nil, err
	}
	return p.Finish(ctx, col)
}

// Planned is a run whose plan is signed, time-stamped and written to Config.PackDir: the plan is
// pre-registered, so collection may start.
type Planned struct {
	c        Config
	w        *evidence.Writer
	plan     *evidence.Plan
	planHash string
}

// Plan returns the committed plan.
func (p *Planned) Plan() *evidence.Plan { return p.plan }

// PlanSHA256 returns the SHA-256 of the committed plan payload (plan.json).
func (p *Planned) PlanSHA256() string { return p.planHash }

// Collected is the output of the collection step: the collection (with the seed read-back) and
// the collection window. It is what `emctl collect` keeps in the run directory for `emctl
// reconcile`.
type Collected struct {
	Collection *provider.Collection `json:"collection"`
	Started    time.Time            `json:"started"`
	Ended      time.Time            `json:"ended"`
}

func (c *Config) defaults() {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Sleep == nil {
		c.Sleep = sleep
	}
}

func (c *Config) writer() *evidence.Writer {
	return &evidence.Writer{Dir: c.PackDir, Signer: c.Signer, TSA: c.TSA, TSARootPEM: c.TSARootPEM, KeyHistory: c.KeyHistory}
}

// CommitPlan builds the plan from ground truth seeded without a pre-registration, the recipe (and
// second path), the limitations and the requirement profile, signs and time-stamps it and writes
// it into c.PackDir. Nothing is collected yet. Such a plan is made after seeding, so it is sealed
// under the rule set before plan-before-seed (reconcile.SealingRuleSet(false)); a run that
// pre-registers its plan before seeding uses PreRegister instead (ADR-0026).
func CommitPlan(ctx context.Context, c Config) (*Planned, error) {
	c.defaults()
	w := c.writer()
	plan, err := evidence.BuildPlan(c.GroundTruth, c.Recipe, c.Limitations, version.Version, c.Now())
	if err != nil {
		return nil, err
	}
	plan.BaselineSchema = c.BaselineSchema
	if c.Registry != nil {
		r := *c.Registry
		plan.LimitationsRegistry = &r
	}
	// A recipe's declared parameters (endpoint, ID type, page size, query, date range, settle
	// window; PRD FR-REC-01) must be ones the provider's method supports, checked before anything
	// is committed.
	if err := checkRecipes(c); err != nil {
		return nil, err
	}
	if c.PathB != nil {
		if err := plan.SetPathB(*c.PathB); err != nil {
			return nil, fmt.Errorf("campaign: second path: %w", err)
		}
	}
	// The criteria depend on the baseline (STRUCT-001), the second path (XPATH-*) and the
	// profile, so they are derived again.
	if err := plan.RegisterCriteria(c.GroundTruth, c.RequirementProfile); err != nil {
		return nil, fmt.Errorf("campaign: acceptance criteria: %w", err)
	}
	if plan.SeedVerification, plan.SeedSettle, plan.StabilityReRead, err = seedMethods(c.Provider); err != nil {
		return nil, err
	}
	planHash, err := w.CommitPlan(ctx, plan)
	if err != nil {
		return nil, fmt.Errorf("campaign: commit plan: %w", err)
	}
	return &Planned{c: c, w: w, plan: plan, planHash: planHash}, nil
}

// seedMethods returns the seed verification, settle window and stability re-read a plan
// registers for provider p: all three when p implements provider.SeedVerifier (the settle window
// when it also declares one), none otherwise.
func seedMethods(p provider.Provider) (string, *provider.SeedSettle, string, error) {
	if _, verifies := p.(provider.SeedVerifier); !verifies {
		return "", nil, "", nil
	}
	var settle *provider.SeedSettle
	if st, ok := p.(provider.SeedSettler); ok {
		if w := st.SeedSettleWindow(); w != nil {
			if err := w.Validate(); err != nil {
				return "", nil, "", fmt.Errorf("campaign: %w", err)
			}
			cp := *w
			settle = &cp
		}
	}
	return provider.SeedVerificationReadBack, settle, provider.StabilityReReadByID, nil
}

// ResumePlan reopens the plan an earlier CommitPlan wrote into c.PackDir (possibly in another
// process): the plan's signature must verify with c.Signer's public key and its ground-truth
// hash must match c.GroundTruth, so a plan edited, re-signed with another key or paired with
// other ground truth is refused before anything is collected.
func ResumePlan(c Config) (*Planned, error) {
	c.defaults()
	w := c.writer()
	plan, planHash, err := w.LoadCommittedPlan()
	if err != nil {
		return nil, fmt.Errorf("campaign: %w", err)
	}
	_, gtHash, err := evidence.CanonicalSHA256(c.GroundTruth)
	if err != nil {
		return nil, err
	}
	if gtHash != plan.GroundTruthSHA256 {
		return nil, fmt.Errorf("campaign: the ground truth (sha256 %s) is not the one the signed plan pins (%s)", gtHash, plan.GroundTruthSHA256)
	}
	return &Planned{c: c, w: w, plan: plan, planHash: planHash}, nil
}

// Collect runs the seed read-back (within the plan's settle window) and collects through the
// plan's recipe and, in a dual-path run, its second path.
func (p *Planned) Collect(ctx context.Context) (*Collected, error) {
	c, plan := &p.c, p.plan
	var readBack *provider.SeedReadBack
	if plan.SeedVerification != "" {
		sv, ok := c.Provider.(provider.SeedVerifier)
		if !ok {
			return nil, errors.New("campaign: the plan registers a seed read-back, but the provider cannot read items back")
		}
		var err error
		if readBack, err = verifySeedSettled(ctx, sv, c.GroundTruth, c.Store, plan.SeedSettle, c.Now, c.Sleep); err != nil {
			return nil, fmt.Errorf("campaign: seed verification: %w", err)
		}
	}
	started := c.Now()
	col, err := c.Provider.Collect(ctx, c.GroundTruth, plan.Recipe, c.Store)
	if err != nil {
		return nil, fmt.Errorf("campaign: collect: %w", err)
	}
	if plan.PathB != nil {
		// The second path collects the same containers through the other official method, right
		// after the first; one seed verification (above) and one stability re-read (Finish) serve
		// both, because they check the tenant, not a path.
		if col.PathB, err = c.Provider.Collect(ctx, c.GroundTruth, *plan.PathB, c.Store); err != nil {
			return nil, fmt.Errorf("campaign: collect path B (%s): %w", plan.PathB.Name, err)
		}
	}
	ended := c.Now()
	col.SeedReadBack = readBack
	return &Collected{Collection: col, Started: started, Ended: ended}, nil
}

// Finish reconciles the collection against the ground truth, re-reads by ID the items the
// collection missed (stability re-read), records the scopes and seals the signed, time-stamped
// manifest into the pack.
func (p *Planned) Finish(ctx context.Context, cd *Collected) (*Outcome, error) {
	c, plan, col := &p.c, p.plan, cd.Collection
	if (plan.PathB != nil) != (col.PathB != nil) {
		return nil, errors.New("campaign: the collection and the signed plan disagree on a second path")
	}
	schema, sources, err := reconcile.FingerprintSources(col, c.Store)
	if err != nil {
		return nil, err
	}
	opts := reconcile.Options{
		Limitations: plan.Limitations, BaselineSchema: plan.BaselineSchema, CurrentSchema: schemaIf(plan.BaselineSchema, schema),
		SeedVerification: plan.SeedVerification != "", SeedSettle: plan.SeedSettle, StabilityReRead: plan.StabilityReRead != "",
	}
	if opts.CurrentSchema != nil {
		opts.CurrentSchemaSources = sources
	}
	// Results are computed under the rule set the plan names: the current one for a pre-registered
	// plan, the one before plan-before-seed for a plan built after seeding (SealingRuleSet).
	rs, err := reconcile.LookupRuleSet(plan.RuleSet)
	if err != nil {
		return nil, fmt.Errorf("campaign: %w", err)
	}
	res := reconcile.ReconcileUnder(rs, c.GroundTruth, col, opts)
	// Stability re-read (PRD FR-SEED-05): read every item the collection missed back again by its
	// recorded provider ID, so an item the tenant lost is not confirmed as provider drift. The
	// keys come from the deterministic result, so the verifier derives the same set.
	sv, verifies := c.Provider.(provider.SeedVerifier)
	if keys := reconcile.StabilityKeys(res.Findings); verifies && plan.StabilityReRead != "" && len(keys) > 0 {
		if col.StabilityReadBack, err = sv.VerifySeed(ctx, subGroundTruth(c.GroundTruth, keys), c.Store); err != nil {
			return nil, fmt.Errorf("campaign: stability re-read: %w", err)
		}
		res = reconcile.ReconcileUnder(rs, c.GroundTruth, col, opts)
	}
	// Scope manifest (PRD FR-SEED-04): record the declared least-privilege scopes and the scopes
	// the identities were granted; SCOPE_EXCESS is a configuration warning, never a finding.
	var scopes *evidence.ScopeRecord
	if sr, ok := c.Provider.(provider.ScopeReporter); ok {
		granted, err := sr.GrantedScopes(ctx)
		if err != nil {
			return nil, fmt.Errorf("campaign: granted scopes: %w", err)
		}
		if scopes, err = evidence.NewScopeRecord(sr.ScopeManifest(), granted); err != nil {
			return nil, fmt.Errorf("campaign: scope manifest: %w", err)
		}
	}
	var driftRec *evidence.DriftRecord
	if c.DriftPreview != nil {
		stream := evidence.StreamID(plan.Provider, plan.EvidenceType, plan.Fixture.Name, plan.Recipe.Name)
		var pv *evidence.PlanVersion
		if rec := plan.SeedRecord; rec != nil {
			v := rec.PlanVersion
			pv = &v
		}
		if driftRec, err = c.DriftPreview(stream, pv, res); err != nil {
			return nil, fmt.Errorf("campaign: drift preview: %w", err)
		}
	}
	m, err := p.w.Seal(ctx, evidence.SealInput{
		Plan: plan, PlanPayloadSHA256: p.planHash, GroundTruth: c.GroundTruth, Collection: col, Result: res,
		Store: c.Store, EngineVersion: version.Version, CollectorVersion: c.Provider.Name() + "/" + version.Version,
		TenantSettings: c.TenantSettings, Scopes: scopes, Build: c.build(), CollectionStarted: cd.Started, CollectionEnded: cd.Ended,
		Drift: driftRec,
	})
	if err != nil {
		return nil, fmt.Errorf("campaign: seal: %w", err)
	}
	return &Outcome{Manifest: m, Result: res, Schema: schema, PackDir: c.PackDir, Collection: col}, nil
}

// checkRecipes checks the run's recipes against the methods the provider declares
// (provider.MethodDescriber), when it declares them, and its seed settle window.
func checkRecipes(c Config) error {
	md, ok := c.Provider.(provider.MethodDescriber)
	if !ok {
		return nil
	}
	var settle *provider.SeedSettle
	if st, ok := c.Provider.(provider.SeedSettler); ok {
		settle = st.SeedSettleWindow()
	}
	for _, r := range []*provider.Recipe{&c.Recipe, c.PathB} {
		if r == nil {
			continue
		}
		if err := provider.CheckRecipe(*r, md.Methods(), settle); err != nil {
			return fmt.Errorf("campaign: recipe %s: %w", r.Name, err)
		}
	}
	return nil
}

// schemaIf returns cur only when a baseline exists (so STRUCT-001 compares like with like).
func schemaIf(base, cur []string) []string {
	if len(base) == 0 {
		return nil
	}
	return cur
}

// sleep waits d or until ctx is done.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// subGroundTruth returns a copy of gt holding only the items with the given keys (the rest of the
// ground truth, such as container IDs, is shared).
func subGroundTruth(gt *provider.GroundTruth, keys []string) *provider.GroundTruth {
	want := make(map[string]bool, len(keys))
	for _, k := range keys {
		want[k] = true
	}
	sub := *gt
	sub.Items = nil
	for _, it := range gt.Items {
		if want[it.Key] {
			sub.Items = append(sub.Items, it)
		}
	}
	return &sub
}

// verifySeedSettled runs the seed read-back (PRD FR-SEED-02). With a settle window it then
// re-reads the items not yet read back as planted, with doubling backoff, until every item is
// proven or the window (counted from the start of the first round) leaves no time for another
// round; no round starts after the deadline. Every round's raw responses stay referenced. The
// read-back records the window it followed (Settle) so reconcile.CheckSeed can check it against
// the plan. The function decides nothing: the verdict comes from reconcile.CheckSeed alone.
func verifySeedSettled(ctx context.Context, sv provider.SeedVerifier, gt *provider.GroundTruth, store capture.Store,
	settle *provider.SeedSettle, now func() time.Time, sleepFn func(context.Context, time.Duration) error) (*provider.SeedReadBack, error) {
	var start time.Time
	if settle != nil {
		start = now().UTC()
	}
	rb, err := sv.VerifySeed(ctx, gt, store)
	if err != nil || settle == nil {
		return rb, err
	}
	window := time.Duration(settle.WindowMillis) * time.Millisecond
	deadline := start.Add(window)
	rec := &provider.SeedSettleRecord{Window: *settle, StartedAt: start.Format(time.RFC3339Nano),
		Deadline: deadline.Format(time.RFC3339Nano), Rounds: 1}
	rb.Settle = rec
	backoff := time.Duration(settle.FirstBackoffMillis) * time.Millisecond
	maxBackoff := time.Duration(settle.MaxBackoffMillis) * time.Millisecond
	for {
		pending := pendingKeys(gt, rb, settle)
		if len(pending) == 0 {
			return rb, nil
		}
		left := deadline.Sub(now())
		if left <= 0 {
			return rb, nil
		}
		if err := sleepFn(ctx, min(backoff, left)); err != nil {
			return nil, err
		}
		backoff = min(2*backoff, maxBackoff)
		at := now().UTC()
		if at.After(deadline) {
			return rb, nil
		}
		again, err := sv.VerifySeed(ctx, subGroundTruth(gt, pending), store)
		if err != nil {
			return nil, err
		}
		rec.Rounds++
		byKey := make(map[string]provider.SeedRead, len(again.Items))
		for _, r := range again.Items {
			byKey[r.Key] = r
		}
		for i, old := range rb.Items {
			r, ok := byKey[old.Key]
			if !ok {
				continue
			}
			r.Round, r.ReadAt = rec.Rounds, at.Format(time.RFC3339Nano)
			r.EarlierCaptureRefs = old.EarlierCaptureRefs
			if old.CaptureRef != "" && !slices.Contains(r.EarlierCaptureRefs, old.CaptureRef) {
				r.EarlierCaptureRefs = append(append([]string(nil), r.EarlierCaptureRefs...), old.CaptureRef)
			}
			rb.Items[i] = r
		}
	}
}

// pendingKeys returns the keys of the items not yet read back as planted that another round could
// change: items with a recorded provider ID that are missing or mismatched.
func pendingKeys(gt *provider.GroundTruth, rb *provider.SeedReadBack, settle *provider.SeedSettle) []string {
	hasPID := map[string]bool{}
	for _, it := range gt.Items {
		if it.ProviderID != "" {
			hasPID[it.Key] = true
		}
	}
	var out []string
	for _, k := range reconcile.CheckSeed(gt, rb, settle).IncompleteKeys() {
		if hasPID[k] {
			out = append(out, k)
		}
	}
	return out
}
