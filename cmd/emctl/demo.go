package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/campaign"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/limits"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/recipe"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// simEnv is a simulated tenant served on a loopback port for the lifetime of a command.
type simEnv struct {
	srv  *sim.Server
	prov *sim.Provider
	stop func()
}

func startSim(tenant string, p sim.Profile) (*simEnv, error) {
	srv := sim.NewServer(tenant, p, time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = hs.Serve(ln) }()
	base := "http://" + ln.Addr().String()
	return &simEnv{
		srv:  srv,
		prov: &sim.Provider{BaseURL: base, Client: &http.Client{Timeout: 30 * time.Second}, Tenant: tenant, MaxRetries: 3},
		stop: func() { _ = hs.Close() },
	}, nil
}

// Built-in recipe names of simulated runs (internal/recipe/builtin, PRD F-REC-02).
const (
	simRecipeName  = "sim-list-all"
	simExportName  = "sim-export-all"
	simRecipeOwner = "sim"
)

// simRecipe is the collection recipe used for simulated runs: the committed built-in recipe file
// sim-list-all for the fixture set's evidence type, so the plan, manifest and recipe agree.
func simRecipe(s *fixture.Set) (provider.Recipe, error) {
	return recipe.Lookup(simRecipeOwner, simRecipeName, s.Metadata.EvidenceType)
}

// simPathB returns the recipe of a second official path to the same containers as simRecipe
// (dual-path runs, ADR-0017): the simulator's export path (built-in recipe sim-export-all). Only
// "export" is a second path.
func simPathB(s *fixture.Set, method string) (*provider.Recipe, error) {
	if method != sim.MethodExport {
		return nil, fmt.Errorf("unknown --path-b %q: the simulator's second official path is %q", method, sim.MethodExport)
	}
	if s == nil {
		return nil, nil // method check only
	}
	r, err := recipe.Lookup(simRecipeOwner, simExportName, s.Metadata.EvidenceType)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// loadRecipeFile loads and validates a recipe document (`--recipe`) for simulated runs.
func loadRecipeFile(path string) (*provider.Recipe, error) {
	d, err := recipe.LoadFile(path)
	if err != nil {
		return nil, err
	}
	r := d.Recipe()
	if r.Provider != simRecipeOwner {
		return nil, fmt.Errorf("recipe %s is for provider %q; this command runs against the simulator (%q)", path, r.Provider, simRecipeOwner)
	}
	return &r, nil
}

func loadSets(dir string) ([]*fixture.Set, error) {
	sets, err := fixture.LoadDir(dir)
	if err != nil {
		return nil, err
	}
	if len(sets) == 0 {
		return nil, fmt.Errorf("no fixture sets in %s", dir)
	}
	sort.Slice(sets, func(i, j int) bool { return sets[i].Metadata.Name < sets[j].Metadata.Name })
	return sets, nil
}

// demoSummary is written to <out>/summary.json for scripts and CI.
type demoSummary struct {
	Drift   string           `json:"drift"`
	KeyID   string           `json:"keyId"`
	TSA     string           `json:"tsa"`
	Packs   []demoPackResult `json:"packs"`
	Verdict string           `json:"overallVerdict"`
}

type demoPackResult struct {
	Set      string         `json:"set"`
	Dir      string         `json:"dir"`
	Verdict  string         `json:"verdict"`
	Findings int            `json:"findings"`
	ByRule   map[string]int `json:"findingsByRule"`
	Items    int            `json:"expectedItems"`
	Verified bool           `json:"verified"`
}

func cmdDemo(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fixtures := fs.String("fixtures", "fixtures/sim", "directory of fixture sets")
	out := fs.String("out", ".em/demo", "output directory (one evidence pack per fixture set)")
	driftName := fs.String("drift", "baseline", "provider behaviour after seeding; see `emctl profiles`")
	keyPath := fs.String("key", "", "Ed25519 signing key (PEM). Default: <out>/keys/signing-key.pem (or <store>/keys), created with a key history if missing")
	kmsKey := fs.String("kms-key", "", "sign with this AWS KMS Ed25519 key instead (key ID, ARN or alias; added to the key history by `emctl keys add-kms`; credentials from the standard AWS chain)")
	tsaURL := fs.String("tsa-url", "", "RFC 3161 TSA URL. Default: a development TSA kept in the key directory (not trusted by third parties)")
	ledgerPath := fs.String("ledger", "", "append each run to this drift ledger (JSONL, hash-chained) and print drift transitions")
	storeDir := fs.String("store", "", "run store: keep every run's pack in <store>/runs/<runId> and the ledger in <store>/ledger.jsonl (for `emctl bundle`)")
	pathB := fs.String("path-b", "", "also collect every fixture set through this second official path and reconcile both paths "+
		"against the ground truth and against each other (dual-path run, rule set rs-1.5.0, ADR-0017); the simulator's is \""+sim.MethodExport+"\"")
	profilePath := fs.String("requirement-profile", "", "customer requirement profile (JSON, requirement-profile/v1) applied to every plan's acceptance criteria; "+
		"every criterion it names must exist in each fixture set's plan")
	recipePath := fs.String("recipe", "", "collect with this recipe document (YAML or JSON, recipe/v1; see `emctl recipes`) instead of the built-in "+
		simRecipeName+"; its evidence type must match every fixture set's")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var userRecipe *provider.Recipe
	if *recipePath != "" {
		var err error
		if userRecipe, err = loadRecipeFile(*recipePath); err != nil {
			return err
		}
	}
	if *pathB != "" {
		if _, err := simPathB(nil, *pathB); err != nil {
			return err
		}
	}
	var reqProfile *evidence.RequirementProfile
	if *profilePath != "" {
		b, err := os.ReadFile(*profilePath)
		if err != nil {
			return err
		}
		if reqProfile, err = evidence.ParseRequirementProfile(b); err != nil {
			return err
		}
	}
	profile, ok := sim.NamedProfiles()[*driftName]
	if !ok {
		return fmt.Errorf("unknown --drift %q (have %s)", *driftName, strings.Join(sim.ProfileNames(), ", "))
	}
	sets, err := loadSets(*fixtures)
	if err != nil {
		return err
	}
	if userRecipe != nil {
		for _, s := range sets {
			if s.Metadata.EvidenceType != userRecipe.EvidenceType {
				return fmt.Errorf("recipe %s collects evidence type %q; fixture set %s is %q", *recipePath, userRecipe.EvidenceType, s.Metadata.Name, s.Metadata.EvidenceType)
			}
		}
	}
	if *storeDir != "" {
		if *ledgerPath != "" {
			return errors.New("use either --store or --ledger, not both")
		}
		// A set used in a signed run is immutable (PRD FR-FIX-04): register every set before
		// anything is seeded or signed, and stop if one changed under a registered version.
		if err := registerInStore(ctx, *storeDir, sets, stdout); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(*out, 0o750); err != nil {
		return err
	}
	// With --store, the key and the development TSA live in the store so that every run in it is
	// signed by one publisher key and stamped under one TSA root, and a period pack built from the
	// store verifies against a single --key and --tsa-root.
	keyDir := filepath.Join(*out, "keys")
	if *storeDir != "" {
		keyDir = filepath.Join(*storeDir, "keys")
	}
	pub, err := openSigningPublisher(ctx, *keyPath, keyDir, *tsaURL, *kmsKey)
	if err != nil {
		return err
	}
	if pub.TSARoot != nil {
		if err := os.WriteFile(filepath.Join(*out, "dev-tsa-root.pem"), pub.TSARoot, 0o600); err != nil {
			return err
		}
	}

	if *storeDir != "" {
		if *ledgerPath, err = openStore(*storeDir); err != nil {
			return err
		}
	}
	var ledger ledgerAppender // nil: no ledger
	if *ledgerPath != "" {
		// Appends go through the ledger lock (ADR-0014), so a scheduler or another demo writing
		// the same store at the same time cannot lose this run or break the chain.
		lf, _, err := drift.OpenLedgerFile(*ledgerPath, drift.DefaultPolicy)
		if err != nil {
			return fmt.Errorf("ledger: %w", err)
		}
		ledger = lf
	}

	// Pre-register every set's test plan, then seed it against a correctly behaving tenant
	// (ADR-0026: the plan is signed and time-stamped before the first seed request), then
	// (optionally) switch the provider's behaviour — the situation EvidenceMesh exists to detect:
	// the collector is unchanged, the provider changed underneath it.
	env, err := startSim("demo-tenant", sim.DefaultProfile())
	if err != nil {
		return err
	}
	defer env.stop()
	store := capture.NewMemory()
	prepared := make([]*preparedSet, 0, len(sets))
	defer func() {
		for _, p := range prepared {
			p.cleanup()
		}
	}()
	for _, s := range sets {
		p, err := prepareSet(ctx, setRun{Prov: env.prov, Set: s, Captures: store,
			Pub: pub, PackDir: filepath.Join(*out, s.Metadata.Name), Store: *storeDir, Ledger: ledger, Profile: reqProfile, SimProfile: profile.Name,
			PathB: *pathB, Recipe: userRecipe}, stdout)
		if err != nil {
			return err
		}
		prepared = append(prepared, p)
	}
	switchBehaviour(env, profile, stdout)

	sum := demoSummary{Drift: *driftName, KeyID: pub.Signer.KeyID(), TSA: pub.TSA.Name(), Verdict: "PASS"}
	rank := map[string]int{"PASS": 0, "WARN": 1, "INCONCLUSIVE": 2, "SEED_INCOMPLETE": 3, "FAIL": 4}
	for _, p := range prepared {
		name := p.r.Set.Metadata.Name
		res, err := p.run(ctx, stdout)
		if err != nil {
			return err
		}
		o := res.Outcome
		v := string(o.Result.Verdict)
		if rank[v] > rank[sum.Verdict] {
			sum.Verdict = v
		}
		sum.Packs = append(sum.Packs, demoPackResult{Set: name, Dir: res.Dir, Verdict: v, Findings: len(o.Result.Findings),
			ByRule: o.Result.Stats.FindingsByRule, Items: o.Result.Stats.ExpectedItems, Verified: res.Report.OK})
	}
	b, err := json.MarshalIndent(sum, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*out, "summary.json"), append(b, '\n'), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\noverall test result: %s  (signing key %s, TSA %s)\n", sum.Verdict, short(sum.KeyID), sum.TSA)
	fmt.Fprintf(stdout, "verify a pack offline: emverify --key %s --tsa-root %s %s\n",
		pub.verifyKey(), filepath.Join(*out, "dev-tsa-root.pem"), sum.Packs[0].Dir)
	return nil
}

// switchBehaviour changes the simulated provider's behaviour after seeding.
func switchBehaviour(env *simEnv, p sim.Profile, stdout io.Writer) {
	env.srv.SetProfile(p)
	if p.Name != "baseline" {
		fmt.Fprintf(stdout, "provider behaviour changed after seeding: %s\n", p.Name)
	}
}

// openStore prepares a run store and returns its ledger path.
func openStore(dir string) (string, error) {
	if err := os.MkdirAll(filepath.Join(dir, bundle.DirRuns), 0o750); err != nil {
		return "", err
	}
	return bundle.Store{Root: dir}.LedgerPath(), nil
}

// setRun is one fixture set to pre-register, seed and run into an evidence pack (ADR-0026).
type setRun struct {
	Prov     provider.Provider
	Set      *fixture.Set
	Captures capture.Store
	// Pub signs and time-stamps the pack and supplies the key history it ships.
	Pub *publisher
	// PackDir is where the pack is written when Store is empty.
	PackDir string
	// Store is a run store root: the pack is kept in <Store>/runs/<runId>.
	Store string
	// Ledger, when set, receives the run.
	Ledger ledgerAppender
	// Profile is the customer requirement profile applied to the plan's acceptance criteria
	// (optional, PRD FR-EVD-03).
	Profile *evidence.RequirementProfile
	// SimProfile names the simulated behaviour the tenant runs under. The plan registers the
	// listing caps documented for it (limits.CapLimitations; PRD FR-ENG-04).
	SimProfile string
	// PathB, when set, is the method of a second official path (simPathB; dual-path run,
	// ADR-0017).
	PathB string
	// Recipe, when set, replaces the built-in recipe (simRecipe) of path A (`emctl demo --recipe`).
	Recipe *provider.Recipe
}

// ledgerAppender records a run in a drift ledger: a *drift.LedgerFile (previewed, then appended
// and saved, under the ledger lock). Preview computes the transitions a run will cause, sealed
// into its manifest (rule set rs-1.7.0, PRD FR-EVD-01 #17).
type ledgerAppender interface {
	Append(drift.Observation) (drift.Entry, error)
	Preview(drift.Observation) (drift.Preview, error)
}

// setResult is the outcome of runSet.
type setResult struct {
	Outcome *campaign.Outcome
	Dir     string
	Report  *evidence.Report
	Events  []drift.Event
}

// preparedSet is a fixture set whose test plan is pre-registered (signed and time-stamped into its
// pack directory) and whose fixture is seeded under it (ADR-0026). run finishes it.
type preparedSet struct {
	r       setRun
	dir     string
	pre     *campaign.PreRegistered
	cleanup func() // removes a pending store directory that was never sealed; a no-op after
}

// prepareSet creates the set's pack directory (a uniquely named pending directory in the store,
// or r.PackDir), pre-registers the set's test plan into it, versioned against the stream's latest
// plan in the ledger, and seeds the fixture.
func prepareSet(ctx context.Context, r setRun, stdout io.Writer) (*preparedSet, error) {
	name := r.Set.Metadata.Name
	p := &preparedSet{r: r, dir: r.PackDir, cleanup: func() {}}
	if r.Store != "" {
		// A fresh, uniquely named directory: several processes may write runs of the same fixture
		// set into one store (ADR-0014), and none may remove another's half-written pack. The
		// name never matches a run ID, so listings and period packs ignore it.
		pending, err := mkdirUnique(filepath.Join(r.Store, bundle.DirRuns), ".pending-"+name+"-")
		if err != nil {
			return nil, err
		}
		// Removes a failed run's leftovers; a no-op once the pack is renamed into place.
		p.dir, p.cleanup = pending, func() { _ = os.RemoveAll(pending) }
	} else if err := os.RemoveAll(p.dir); err != nil {
		return nil, err
	}
	cfg, exp, err := setConfig(r, p.dir, stdout)
	if err != nil {
		p.cleanup()
		return nil, err
	}
	if cfg.PreviousPlan, err = latestPlan(r.Ledger, bundle.StreamID(cfg.Recipe.Provider, exp.Metadata.EvidenceType, name, cfg.Recipe.Name)); err != nil {
		p.cleanup()
		return nil, err
	}
	if p.pre, err = campaign.PreRegister(ctx, cfg, exp); err != nil {
		p.cleanup()
		return nil, fmt.Errorf("pre-register %s: %w", name, err)
	}
	pv := p.pre.PreRegistration().PlanVersion
	fmt.Fprintf(stdout, "prereg   %-18s plan %s signed and time-stamped %s, before seeding%s\n",
		name, pv.Version, p.pre.Time().UTC().Format(time.RFC3339), supersedesNote(pv))
	gt, err := p.pre.Seed(ctx)
	if err != nil {
		p.cleanup()
		return nil, fmt.Errorf("seed %s: %w", name, err)
	}
	fmt.Fprintf(stdout, "seeded   %-18s %4d items\n", name, len(gt.Items))
	return p, nil
}

// supersedesNote says which plan definition a plan version supersedes, if any.
func supersedesNote(pv evidence.PlanVersion) string {
	if pv.Supersedes == "" {
		return ""
	}
	return " (supersedes plan definition " + short(pv.Supersedes) + ")"
}

// latestPlan is the stream's latest plan version in the ledger (ADR-0026), nil without a ledger or
// a plan recorded for the stream.
func latestPlan(l ledgerAppender, stream string) (*evidence.PlanVersion, error) {
	if lf, ok := l.(*drift.LedgerFile); ok {
		led, err := lf.Update(func(*drift.Ledger) error { return nil })
		if err != nil {
			return nil, fmt.Errorf("ledger: %w", err)
		}
		return led.LatestPlan(stream), nil
	}
	return nil, nil
}

// run commits the seed record (plan.json), collects, reconciles and seals the pack, moves it into
// the run store, verifies it, and appends the run to the drift ledger.
func (p *preparedSet) run(ctx context.Context, stdout io.Writer) (*setResult, error) {
	defer p.cleanup()
	name := p.r.Set.Metadata.Name
	planned, err := p.pre.CommitPlan(ctx)
	if err != nil {
		return nil, fmt.Errorf("plan %s: %w", name, err)
	}
	col, err := planned.Collect(ctx)
	if err != nil {
		return nil, fmt.Errorf("run %s: %w", name, err)
	}
	o, err := planned.Finish(ctx, col)
	if err != nil {
		return nil, fmt.Errorf("run %s: %w", name, err)
	}
	return finishSet(name, p.r.Store, p.r.Ledger, p.dir, o, stdout)
}

// runSet runs one fixture set into a store: pre-register its plan, seed, commit the seed record,
// collect, reconcile and seal a signed pack, move it into the run store, verify it, and append the
// run to the drift ledger. `emctl schedule` runs fixture sets through this one function (`emctl
// demo` runs the same two halves, prepareSet and run, with the behaviour switched in between);
// `emctl seed`, `collect` and `reconcile` run the same pieces (setConfig, campaign steps,
// finishSet) as separate steps. afterSeed, if not nil, runs between seeding and the plan commit.
func runSet(ctx context.Context, r setRun, afterSeed func(), stdout io.Writer) (*setResult, error) {
	p, err := prepareSet(ctx, r, stdout)
	if err != nil {
		return nil, err
	}
	if afterSeed != nil {
		afterSeed()
	}
	return p.run(ctx, stdout)
}

// simTenantSettings are the tenant settings recorded in every simulated run's configuration.
func simTenantSettings() map[string]string {
	return map[string]string{"retention": "none (simulated tenant)", "holds": "none"}
}

// setConfig is the campaign configuration of one fixture set with its pack in dir, and its
// expansion: the recipe (r.Recipe, or the simulator's built-in recipe file), the listing caps
// documented for the simulated behaviour and the fixture's item kinds (registered in the plan
// before seeding), the limitations registry the run used, the drift-transition preview (rule set
// rs-1.7.0 and later), the optional second path and requirement profile, and the publisher.
func setConfig(r setRun, dir string, stdout io.Writer) (campaign.Config, *fixture.Expanded, error) {
	name := r.Set.Metadata.Name
	exp, err := campaign.Expand(r.Prov, r.Set)
	if err != nil {
		return campaign.Config{}, nil, fmt.Errorf("%s: %w", name, err)
	}
	rec := r.Recipe
	if rec == nil {
		builtin, err := simRecipe(r.Set)
		if err != nil {
			return campaign.Config{}, nil, err
		}
		rec = &builtin
	}
	lims := limits.CapLimitations(campaign.ExpectedGroundTruth(r.Prov, exp), rec.Method, r.SimProfile)
	for _, l := range lims {
		fmt.Fprintf(stdout, "limits   %-18s plan registers the documented listing cap %s (%s)\n", name, l.ID, l.Scope())
	}
	var pathB *provider.Recipe
	if r.PathB != "" {
		if pathB, err = simPathB(r.Set, r.PathB); err != nil {
			return campaign.Config{}, nil, err
		}
		fmt.Fprintf(stdout, "paths    %-18s path A %s (%s), path B %s (%s)\n", name, rec.Name, rec.Method, pathB.Name, pathB.Method)
	}
	regHash, err := limits.Hash()
	if err != nil {
		return campaign.Config{}, nil, err
	}
	return campaign.Config{
		Provider: r.Prov, Recipe: *rec, PathB: pathB, Store: r.Captures, Limitations: lims,
		Registry:     &evidence.RegistryRef{Version: limits.Version, Hash: regHash},
		DriftPreview: driftPreview(r.Ledger),
		Signer:       r.Pub.Signer, TSA: r.Pub.TSA, TSARootPEM: r.Pub.TSARoot, KeyHistory: r.Pub.History, PackDir: dir,
		TenantSettings: simTenantSettings(), RequirementProfile: r.Profile,
	}, exp, nil
}

// finishSet takes a sealed pack in dir: it moves it into the run store (store not empty) as
// runs/<runId>, verifies it, prints the run's lines and appends it to the drift ledger (ledger
// not nil).
func finishSet(name, store string, ledger ledgerAppender, dir string, o *campaign.Outcome, stdout io.Writer) (*setResult, error) {
	if store != "" {
		final := bundle.Store{Root: store}.RunDir(o.Manifest.RunID)
		if err := os.Rename(dir, final); err != nil {
			return nil, err
		}
		dir = final
	}
	rep := evidence.Verify(dir, evidence.VerifyOptions{})
	fmt.Fprintf(stdout, "run      %-18s verdict %-12s findings %-4d pack %s (self-check: %s)\n",
		name, o.Result.Verdict, len(o.Result.Findings), dir, okText(rep.OK))
	if !rep.OK {
		return nil, errors.New("freshly written pack failed verification:\n" + rep.Text())
	}
	printSeedChecks(stdout, name, o)
	if line := reconcile.PathsSummary(o.Result); line != "" {
		fmt.Fprintf(stdout, "paths    %-18s %s\n", name, line)
	}
	if sc := o.Manifest.Configuration.Scopes; sc != nil && len(sc.Warnings) > 0 {
		fmt.Fprintf(stdout, "scopes   %-18s %s (configuration warning; the verdict does not depend on it)\n",
			name, evidence.ScopeWarningsText(sc.Warnings))
	}
	res := &setResult{Outcome: o, Dir: dir, Report: rep}
	if ledger != nil {
		var err error
		if res.Events, err = recordRun(ledger, dir, o, rep, stdout); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// printSeedChecks prints, when they did anything, the settle rounds of the seed read-back (PRD
// FR-SEED-02) and the stability re-read of the items the collection missed (FR-SEED-05).
func printSeedChecks(stdout io.Writer, name string, o *campaign.Outcome) {
	if o.Collection != nil && o.Collection.SeedReadBack != nil {
		if st := o.Collection.SeedReadBack.Settle; st != nil && st.Rounds > 1 {
			fmt.Fprintf(stdout, "settle   %-18s seed read-back took %d rounds within the %d ms settle window (until %s)\n",
				name, st.Rounds, st.Window.WindowMillis, st.Deadline)
		}
	}
	if sc := o.Result.StabilityCheck; sc != nil {
		line := fmt.Sprintf("stability %-17s %d item(s) the collection missed re-read by ID after collection: %d still present",
			name, sc.Items, sc.Verified)
		if bad := sc.IncompleteKeys(); len(bad) > 0 {
			line += fmt.Sprintf(", %d absent or changed (%s: %s)", len(bad), reconcile.TenantInstabilitySuspected, strings.Join(bad, ", "))
		}
		fmt.Fprintln(stdout, line)
	}
}

// mkdirUnique creates a new directory parent/prefix<random hex> (mode 0750, like run
// directories) that no other process can have chosen too.
func mkdirUnique(parent, prefix string) (string, error) {
	for range 10 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		p := filepath.Join(parent, prefix+hex.EncodeToString(b[:]))
		err := os.Mkdir(p, 0o750)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("could not create a unique directory in %s", parent)
}

// driftPreview returns the campaign hook that previews a run against the ledger it will be
// recorded in (nil without a ledger). The observation carries no time or manifest hash yet: they
// do not change the transitions (drift.Ledger.Preview).
func driftPreview(l ledgerAppender) func(string, *evidence.PlanVersion, *reconcile.Result) (*evidence.DriftRecord, error) {
	if l == nil {
		return nil
	}
	return func(stream string, pv *evidence.PlanVersion, res *reconcile.Result) (*evidence.DriftRecord, error) {
		o := drift.ObservationFromResult(stream, "run_preview", "", "", res)
		o.Plan = pv // a plan change is a comparison boundary (ADR-0026), in the preview as in the ledger
		p, err := l.Preview(o)
		if err != nil {
			return nil, err
		}
		return p.Record(stream, drift.DefaultPolicy), nil
	}
}

// recordRun appends a verified run to the drift ledger. The observation time is the manifest's
// RFC 3161 time, not the local clock.
func recordRun(l ledgerAppender, dir string, o *campaign.Outcome, rep *evidence.Report, stdout io.Writer) ([]drift.Event, error) {
	mb, err := os.ReadFile(filepath.Join(dir, evidence.FileManifest))
	if err != nil {
		return nil, err
	}
	m := o.Manifest
	var change *drift.PlanChange
	if pv := m.PlanVersion; pv != nil {
		prev, err := latestPlan(l, pv.Stream)
		if err != nil {
			return nil, err
		}
		if prev != nil {
			change = drift.ChangeOf(prev, pv)
		}
	}
	e, err := l.Append(bundle.Observation(m, mb, rep.ManifestTime, o.Result))
	if err != nil {
		return nil, err
	}
	if change != nil {
		fmt.Fprintf(stdout, "plan     %-18s test plan changed: %s -> %s; drift states restart and runs are not compared across the change (ADR-0026)\n",
			m.Fixture.Name, planOrNone(change.From), planOrNone(change.To))
	}
	for _, ev := range e.Events {
		note := ""
		if len(ev.ConfigChanged) > 0 {
			note = "  [our configuration changed: " + strings.Join(ev.ConfigChanged, ", ") + "]"
		}
		if pc := ev.PlanChanged; pc != nil {
			note += "  [test plan changed: " + planOrNone(pc.From) + " -> " + planOrNone(pc.To) + "; compared across a plan change]"
		}
		fmt.Fprintf(stdout, "drift    %-18s %-10s -> %-10s %s%s\n", m.Fixture.Name, orNew(ev.From), ev.To, ev.Signature, note)
	}
	return e.Events, nil
}

// planOrNone names a plan version, or says the run had none pre-registered (ADR-0026).
func planOrNone(v string) string {
	if v == "" {
		return "none pre-registered"
	}
	return v
}

func orNew(s drift.Status) string {
	if s == drift.None {
		return "new"
	}
	return string(s)
}

func okText(ok bool) string {
	if ok {
		return "verified"
	}
	return "FAILED"
}

func short(s string) string {
	if len(s) > 16 {
		return s[:16]
	}
	return s
}

func transportOrDefault(rt http.RoundTripper) http.RoundTripper {
	if rt == nil {
		return http.DefaultTransport
	}
	return rt
}
