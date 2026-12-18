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
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/campaign"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// Separate run steps (PRD F-CLI-01, FR-CLI-01): `emctl seed`, `emctl collect` and `emctl
// reconcile` do what `emctl demo` does in one process, one step at a time, sharing their state
// through a run directory so an operator can run and inspect each step. `emctl run` is the three
// steps in order. The pack is the same pack `emctl demo` writes, and verifies the same way.
//
// Run directory (--out, default .em/run):
//
//	run-state.json           which steps are done, and every setting later steps must reuse
//	keys/, dev-tsa-root.pem  publisher key and development TSA root, as in `emctl demo`
//	tenant/                  the simulated tenant, unless --tenant names a shared one (simtenant.go)
//	work/captures/           raw responses of seeding, seed read-back, collection, stability re-read
//	work/<set>/ground-truth.json   what `seed` planted (canonical JSON, pinned by the signed plan)
//	work/<set>/collected.json      what `collect` read (campaign.Collected)
//	<set>/                   the evidence pack: plan.json, plan.dsse.json, plan.tsr after `seed`,
//	                         the rest after `reconcile` (with --store: <store>/runs/<runId>)
//	summary.json             after `reconcile`, as `emctl demo` writes it
//
// Order and reruns. Each step refuses to run out of order (collect needs the signed plans seed
// writes; reconcile needs collect's output) and refuses to run twice: a run directory holds one
// run, collected once against its pre-registered plan. Collecting or reconciling again and keeping
// the preferred result would be choosing results after seeing them, which the signed plan exists
// to rule out; start a new run directory instead. A step that fails leaves the state as it was
// (collect and seed save nothing; reconcile records each pack it sealed, so a retry seals only
// the rest).
const (
	fileRunState   = "run-state.json"
	runStateSchema = "emctl-run-dir/v1"
	dirWork        = "work"
	fileGT         = "ground-truth.json"
	fileCollected  = "collected.json"
)

// Step names, in order.
const (
	stepNameSeed      = "seed"
	stepNameCollect   = "collect"
	stepNameReconcile = "reconcile"
)

// runState is run-state.json.
type runState struct {
	Schema string `json:"schema"`
	// ID names the run directory in a shared tenant's open runs and in the default namespace.
	ID       string        `json:"id"`
	Fixtures string        `json:"fixtures"`
	Sets     []runStateSet `json:"sets"`
	// Tenant is the simulated tenant directory; Namespace the seed namespace this run used.
	Tenant    string `json:"tenant"`
	Namespace string `json:"namespace"`
	// Drift is the simulated behaviour after seeding (applied by collect and reconcile).
	Drift              string `json:"drift"`
	PathB              string `json:"pathB,omitempty"`
	RequirementProfile string `json:"requirementProfile,omitempty"`
	Store              string `json:"store,omitempty"`
	Ledger             string `json:"ledger,omitempty"`
	// Signing: the key directory (or key file / KMS key) and TSA every signing step uses.
	KeyDir string `json:"keyDir"`
	Key    string `json:"key,omitempty"`
	KMSKey string `json:"kmsKey,omitempty"`
	TSAURL string `json:"tsaUrl,omitempty"`
	// Steps lists the finished steps in order with their completion time (local clock; not
	// evidence: the packs carry RFC 3161 times).
	Steps   []runStateStep `json:"steps"`
	Verdict string         `json:"overallVerdict,omitempty"`
}

type runStateStep struct {
	Step string `json:"step"`
	At   string `json:"at"`
}

type runStateSet struct {
	Name         string `json:"name"`
	Version      string `json:"version"`
	SourceHash   string `json:"sourceHash"`
	ExpectedHash string `json:"expectedHash"`
	Items        int    `json:"seededItems"`
	PlanID       string `json:"planId"`
	// PlanVersion is the version of the stream's test plan pre-registered before seeding
	// (ADR-0026).
	PlanVersion string `json:"planVersion,omitempty"`
	// Pack is the pack directory: <out>/<set>, or a pending directory in the store until
	// reconcile moves the sealed pack to <store>/runs/<runId>.
	Pack   string          `json:"pack"`
	RunID  string          `json:"runId,omitempty"`
	Result *demoPackResult `json:"result,omitempty"`
}

func (s *runState) done(step string) (string, bool) {
	for _, st := range s.Steps {
		if st.Step == step {
			return st.At, true
		}
	}
	return "", false
}

func (s *runState) mark(step string) {
	s.Steps = append(s.Steps, runStateStep{Step: step, At: stepsNow().UTC().Format(time.RFC3339)})
}

// stepsNow is the clock for step times and period namespaces (tests replace it).
var stepsNow = time.Now

func saveRunState(out string, s *runState) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(out, fileRunState), append(b, '\n'))
}

// loadRunState reads the run directory's state for step, refusing a directory that is not a
// seeded run directory or a step that already ran or whose previous step has not.
func loadRunState(out, step string) (*runState, error) {
	b, err := os.ReadFile(filepath.Join(out, fileRunState))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s is not a seeded run directory (no %s): run `emctl seed --out %s` first; "+
			"%s needs the ground truth and the signed plan that seed writes", out, fileRunState, out, step)
	}
	if err != nil {
		return nil, err
	}
	var s runState
	if err := json.Unmarshal(b, &s); err != nil || s.Schema != runStateSchema {
		return nil, fmt.Errorf("%s: not a %s file", filepath.Join(out, fileRunState), runStateSchema)
	}
	if at, ok := s.done(step); ok {
		return nil, fmt.Errorf("%s: %s already ran at %s. A run directory holds one run, collected once against its signed plan; "+
			"to test again, start a new run directory with `emctl seed --out NEWDIR` (or `emctl run --out NEWDIR`)", out, step, at)
	}
	if step == stepNameReconcile {
		if _, ok := s.done(stepNameCollect); !ok {
			return nil, fmt.Errorf("%s has not been collected yet: run `emctl collect --out %s` first", out, out)
		}
	}
	return &s, nil
}

func (s *runState) workDir(out, set string) string { return filepath.Join(out, dirWork, set) }

func capturesOf(out string) capture.Store {
	return capture.Dir{Root: filepath.Join(out, dirWork, "captures")}
}

// stepFlags are the flags of `emctl seed` and `emctl run`.
type stepFlags struct {
	fixtures, out, drift, key, kmsKey, tsaURL, ledger, store, pathB, profile *string
	tenant, namespace, rotate                                                *string
	keep                                                                     *int
}

func addStepFlags(fs *flag.FlagSet) stepFlags {
	return stepFlags{
		fixtures: fs.String("fixtures", "fixtures/sim", "fixture set file or directory of fixture sets"),
		out:      fs.String("out", ".em/run", "run directory (must not exist, or be empty): the steps share their state here"),
		drift:    fs.String("drift", "baseline", "simulated provider behaviour after seeding, applied when collect starts (see emctl profiles); chosen before the plan is signed because the plan registers the listing caps documented for it"),
		key:      fs.String("key", "", "Ed25519 signing key (PEM). Default: <out>/keys/signing-key.pem (or <store>/keys), created with a key history if missing"),
		kmsKey:   fs.String("kms-key", "", "sign with this AWS KMS Ed25519 key instead (see emctl demo)"),
		tsaURL:   fs.String("tsa-url", "", "RFC 3161 TSA URL. Default: a development TSA kept in the key directory (not trusted by third parties)"),
		ledger:   fs.String("ledger", "", "reconcile appends each run to this drift ledger"),
		store:    fs.String("store", "", "run store: reconcile moves each pack to <store>/runs/<runId> and appends it to <store>/ledger.jsonl (keys in <store>/keys)"),
		pathB:    fs.String("path-b", "", "also collect through this second official path (dual-path run, ADR-0017); the simulator's is \""+sim.MethodExport+"\""),
		profile:  fs.String("requirement-profile", "", "customer requirement profile (JSON, requirement-profile/v1) applied to every plan's acceptance criteria"),
		tenant: fs.String("tenant", "", "simulated tenant directory to seed into. Default: <out>/tenant, a fresh tenant for this run. "+
			"Give one directory to several runs to share a long-lived tenant (see emctl tenant)"),
		namespace: fs.String("namespace", "", "seed namespace (default: chosen by --rotate)"),
		rotate: fs.String("rotate", "run", "namespace rotation: run (a new namespace per run directory), day, week or month "+
			"(one namespace per UTC period, shared by the runs in it)"),
		keep: fs.Int("keep-namespaces", 0, "after seeding, remove the tenant's namespaces except the newest N and those with runs not yet reconciled (0: remove none)"),
	}
}

// rotationNamespace returns the namespace scheme picks for run directory id at now.
func rotationNamespace(scheme, id string, now time.Time) (string, error) {
	now = now.UTC()
	switch scheme {
	case "run":
		return id, nil
	case "day":
		return "d-" + now.Format("2006-01-02"), nil
	case "week":
		y, w := now.ISOWeek()
		return fmt.Sprintf("w-%04d-w%02d", y, w), nil
	case "month":
		return "m-" + now.Format("2006-01"), nil
	}
	return "", fmt.Errorf("unknown --rotate %q (have run, day, week, month)", scheme)
}

func newRunID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "rd-" + hex.EncodeToString(b[:]), nil
}

// checkFreshOut refuses an --out that already holds something: a run directory holds one run.
func checkFreshOut(out string) error {
	if _, err := os.Stat(filepath.Join(out, fileRunState)); err == nil {
		return fmt.Errorf("%s is already a run directory (%s): a run directory holds one run; use a new --out", out, fileRunState)
	}
	ents, err := os.ReadDir(out)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(ents) > 0 {
		return fmt.Errorf("%s exists and is not empty, but is not a run directory (no %s; a seed that failed leaves it so): "+
			"use a new --out, or remove it", out, fileRunState)
	}
	return nil
}

func abs(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	return filepath.Abs(p)
}

// stepSeed is `emctl seed`: for every fixture set, pre-register (sign and time-stamp) its test plan
// before anything is seeded (ADR-0026), seed it into the simulated tenant, record the ground truth,
// and sign and time-stamp the seed record (plan.json) that binds the provider IDs to the
// pre-registration. Nothing is collected.
func stepSeed(ctx context.Context, f stepFlags, stdout io.Writer) error {
	out := *f.out
	if err := checkFreshOut(out); err != nil {
		return err
	}
	if *f.pathB != "" {
		if _, err := simPathB(nil, *f.pathB); err != nil {
			return err
		}
	}
	if *f.store != "" && *f.ledger != "" {
		return errors.New("use either --store or --ledger, not both")
	}
	var reqProfile *evidence.RequirementProfile
	if *f.profile != "" {
		b, err := os.ReadFile(*f.profile)
		if err != nil {
			return err
		}
		if reqProfile, err = evidence.ParseRequirementProfile(b); err != nil {
			return err
		}
	}
	profile, ok := sim.NamedProfiles()[*f.drift]
	if !ok {
		return fmt.Errorf("unknown --drift %q (have %s)", *f.drift, strings.Join(sim.ProfileNames(), ", "))
	}
	sets, err := loadFixturePaths([]string{*f.fixtures}, fixture.Policy{})
	if err != nil {
		return err
	}
	if len(sets) == 0 {
		return fmt.Errorf("no fixture sets in %s", *f.fixtures)
	}
	for _, s := range sets {
		if s.Metadata.Provider != "sim" {
			return fmt.Errorf("fixture set %s is for provider %q: emctl seed runs against the simulated provider only (live tenants are not connected yet)",
				s.Metadata.Name, s.Metadata.Provider)
		}
	}
	id, err := newRunID()
	if err != nil {
		return err
	}
	ns := *f.namespace
	if ns == "" {
		if ns, err = rotationNamespace(*f.rotate, id, stepsNow()); err != nil {
			return err
		}
	}
	if !sim.NamespacePattern.MatchString(ns) {
		return fmt.Errorf("--namespace %q must match %s", ns, sim.NamespacePattern)
	}
	if *f.keep < 0 {
		return errors.New("--keep-namespaces must be 0 or more")
	}
	st := &runState{Schema: runStateSchema, ID: id, Drift: profile.Name, PathB: *f.pathB, Namespace: ns, Key: *f.key, KMSKey: *f.kmsKey, TSAURL: *f.tsaURL}
	for _, p := range []struct {
		dst *string
		src string
	}{
		{&st.Fixtures, *f.fixtures}, {&st.Store, *f.store}, {&st.Ledger, *f.ledger}, {&st.RequirementProfile, *f.profile},
	} {
		if *p.dst, err = abs(p.src); err != nil {
			return err
		}
	}
	if st.Key != "" {
		if st.Key, err = abs(st.Key); err != nil {
			return err
		}
	}
	if st.Store != "" {
		if err := registerInStore(ctx, st.Store, sets, stdout); err != nil {
			return err
		}
		if _, err := openStore(st.Store); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(out, 0o750); err != nil {
		return err
	}
	st.KeyDir = filepath.Join(out, "keys")
	if st.Store != "" {
		st.KeyDir = filepath.Join(st.Store, "keys")
	}
	if st.KeyDir, err = abs(st.KeyDir); err != nil {
		return err
	}
	pub, err := openSigningPublisher(ctx, st.Key, st.KeyDir, st.TSAURL, st.KMSKey)
	if err != nil {
		return err
	}
	if pub.TSARoot != nil {
		if err := os.WriteFile(filepath.Join(out, "dev-tsa-root.pem"), pub.TSARoot, 0o600); err != nil {
			return err
		}
	}
	tenantDir := *f.tenant
	if tenantDir == "" {
		tenantDir = filepath.Join(out, "tenant")
	}
	if st.Tenant, err = abs(tenantDir); err != nil {
		return err
	}
	tn, err := openDiskTenant(st.Tenant, true)
	if err != nil {
		return err
	}
	saved := false
	defer func() {
		if !saved {
			tn.close() // a failed seed leaves the tenant as it was
		}
	}()
	// Seeding happens against a correctly behaving tenant, in this run's namespace.
	tn.env.srv.SetProfile(sim.DefaultProfile())
	if err := tn.env.srv.SetNamespace(ns); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "tenant   %s (%s), namespace %s\n", tn.env.srv.Tenant(), st.Tenant, ns)
	captures := capturesOf(out)
	// The run's ledger (with --store or --ledger) gives each stream's latest plan version, which
	// the new pre-registration versions against (ADR-0026).
	var ledger *drift.Ledger
	if lp := st.Ledger; lp != "" || st.Store != "" {
		if st.Store != "" {
			lp = bundle.Store{Root: st.Store}.LedgerPath()
		}
		if ledger, err = drift.LoadFile(lp, drift.DefaultPolicy); err != nil {
			return fmt.Errorf("ledger: %w", err)
		}
	}
	for _, s := range sets {
		name := s.Metadata.Name
		pack := filepath.Join(out, name)
		if st.Store != "" {
			// As runSet: a uniquely named pending directory in the store, renamed to
			// runs/<runId> by reconcile once the pack is sealed.
			if pack, err = mkdirUnique(filepath.Join(st.Store, bundle.DirRuns), ".pending-"+name+"-"); err != nil {
				return err
			}
		}
		if pack, err = abs(pack); err != nil {
			return err
		}
		cfg, exp, err := setConfig(setRun{Prov: tn.env.prov, Set: s, Captures: captures, Pub: pub, Profile: reqProfile,
			SimProfile: profile.Name, PathB: st.PathB}, pack, stdout)
		if err != nil {
			return err
		}
		if ledger != nil {
			cfg.PreviousPlan = ledger.LatestPlan(bundle.StreamID(cfg.Recipe.Provider, exp.Metadata.EvidenceType, name, cfg.Recipe.Name))
		}
		// Plan before seed (ADR-0026): the pre-registration is signed and time-stamped into the
		// pack, then the fixture is seeded, then the seed record (plan.json) binds the provider
		// IDs to it.
		pre, err := campaign.PreRegister(ctx, cfg, exp)
		if err != nil {
			return fmt.Errorf("pre-register %s: %w", name, err)
		}
		pv := pre.PreRegistration().PlanVersion
		fmt.Fprintf(stdout, "prereg   %-18s plan %s signed and time-stamped %s, before seeding%s\n",
			name, pv.Version, pre.Time().UTC().Format(time.RFC3339), supersedesNote(pv))
		gt, err := pre.Seed(ctx)
		if err != nil {
			return fmt.Errorf("seed %s: %w", name, err)
		}
		fmt.Fprintf(stdout, "seeded   %-18s %4d items\n", name, len(gt.Items))
		gtBytes, _, err := evidence.CanonicalSHA256(gt)
		if err != nil {
			return err
		}
		wd := st.workDir(out, name)
		if err := os.MkdirAll(wd, 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(wd, fileGT), gtBytes, 0o600); err != nil {
			return err
		}
		planned, err := pre.CommitPlan(ctx)
		if err != nil {
			return fmt.Errorf("plan %s: %w", name, err)
		}
		fmt.Fprintf(stdout, "plan     %-18s seed record signed and time-stamped %s -> %s\n", name, planned.Plan().PlanID, pack)
		st.Sets = append(st.Sets, runStateSet{Name: name, Version: s.Metadata.Version, SourceHash: exp.SourceHash, ExpectedHash: exp.ExpectedHash,
			Items: len(gt.Items), PlanID: planned.Plan().PlanID, PlanVersion: pv.Version, Pack: pack})
	}
	tn.openRun(ns, st.ID)
	if rep := tn.rotate(*f.keep); len(rep.Namespaces) > 0 {
		fmt.Fprintf(stdout, "rotate   removed namespace(s) %s: %d container(s), %d item(s), %d blob(s) (evidence and ledger untouched)\n",
			strings.Join(rep.Namespaces, ", "), rep.Containers, rep.Items, rep.Blobs)
	}
	saved = true
	if err := tn.save(); err != nil {
		return err
	}
	st.mark(stepNameSeed)
	if err := saveRunState(out, st); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "seeded   %d fixture set(s) into %s; next: emctl collect --out %s\n", len(st.Sets), out, out)
	return nil
}

// resumeSet reopens one set's ground truth and signed plan in a run directory. ledger, when not
// nil (the reconcile step), previews the drift transitions the run will cause, so Finish seals
// them into the manifest's run record (rule set rs-1.7.0, PRD FR-EVD-01 #17).
func resumeSet(st *runState, out string, s runStateSet, prov provider.Provider, pub *publisher, ledger ledgerAppender) (*campaign.Planned, error) {
	b, err := os.ReadFile(filepath.Join(st.workDir(out, s.Name), fileGT))
	if err != nil {
		return nil, fmt.Errorf("%s: ground truth: %w", s.Name, err)
	}
	var gt provider.GroundTruth
	if err := json.Unmarshal(b, &gt); err != nil {
		return nil, fmt.Errorf("%s: ground truth: %w", s.Name, err)
	}
	p, err := campaign.ResumePlan(campaign.Config{Provider: prov, GroundTruth: &gt, Store: capturesOf(out),
		Signer: pub.Signer, TSA: pub.TSA, TSARootPEM: pub.TSARoot, KeyHistory: pub.History, PackDir: s.Pack, TenantSettings: simTenantSettings(),
		DriftPreview: driftPreview(ledger)})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.Name, err)
	}
	if p.Plan().PlanID != s.PlanID {
		return nil, fmt.Errorf("%s: the plan in %s is %s, the run directory recorded %s", s.Name, s.Pack, p.Plan().PlanID, s.PlanID)
	}
	return p, nil
}

// openStepTenant reopens the run's tenant with its drift profile, and the run's publisher.
func openStepTenant(ctx context.Context, st *runState) (*diskTenant, *publisher, error) {
	pub, err := openSigningPublisher(ctx, st.Key, st.KeyDir, st.TSAURL, st.KMSKey)
	if err != nil {
		return nil, nil, err
	}
	profile, ok := sim.NamedProfiles()[st.Drift]
	if !ok {
		return nil, nil, fmt.Errorf("run state names unknown profile %q", st.Drift)
	}
	tn, err := openDiskTenant(st.Tenant, false)
	if err != nil {
		return nil, nil, err
	}
	tn.env.srv.SetProfile(profile)
	return tn, pub, nil
}

// stepCollect is `emctl collect`: read every seeded item back (seed verification), then collect
// every set through its plan's recipe (and second path), against the tenant as it behaves now.
// Nothing is reconciled or signed.
func stepCollect(ctx context.Context, out string, stdout io.Writer) error {
	st, err := loadRunState(out, stepNameCollect)
	if err != nil {
		return err
	}
	tn, pub, err := openStepTenant(ctx, st)
	if err != nil {
		return err
	}
	saved := false
	defer func() {
		if !saved {
			tn.close()
		}
	}()
	if st.Drift != "baseline" {
		fmt.Fprintf(stdout, "provider behaviour changed after seeding: %s\n", st.Drift)
	}
	for _, s := range st.Sets {
		p, err := resumeSet(st, out, s, tn.env.prov, pub, nil)
		if err != nil {
			return err
		}
		cd, err := p.Collect(ctx)
		if err != nil {
			return fmt.Errorf("collect %s: %w", s.Name, err)
		}
		b, err := json.Marshal(cd)
		if err != nil {
			return err
		}
		file := filepath.Join(st.workDir(out, s.Name), fileCollected)
		if err := writeFileAtomic(file, append(b, '\n')); err != nil {
			return err
		}
		line := fmt.Sprintf("collect  %-18s %4d items, %d requests", s.Name, len(cd.Collection.Items), len(cd.Collection.Telemetry.Requests))
		if b := cd.Collection.PathB; b != nil {
			line += fmt.Sprintf("; path B %d items, %d requests", len(b.Items), len(b.Telemetry.Requests))
		}
		fmt.Fprintf(stdout, "%s -> %s\n", line, file)
	}
	saved = true
	if err := tn.save(); err != nil {
		return err
	}
	st.mark(stepNameCollect)
	if err := saveRunState(out, st); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "collected %d fixture set(s); next: emctl reconcile --out %s\n", len(st.Sets), out)
	return nil
}

// stepReconcile is `emctl reconcile`: reconcile each collection against its ground truth (with
// the stability re-read), seal the signed, time-stamped pack, verify it, and record it (store,
// ledger). The result exists only inside a sealed pack, never as an unsigned intermediate file.
func stepReconcile(ctx context.Context, out string, stdout io.Writer) error {
	st, err := loadRunState(out, stepNameReconcile)
	if err != nil {
		return err
	}
	tn, pub, err := openStepTenant(ctx, st)
	if err != nil {
		return err
	}
	saved := false
	defer func() {
		if !saved {
			tn.close()
		}
	}()
	ledgerPath := st.Ledger
	if st.Store != "" {
		if ledgerPath, err = openStore(st.Store); err != nil {
			return err
		}
	}
	var ledger ledgerAppender
	if ledgerPath != "" {
		lf, _, err := drift.OpenLedgerFile(ledgerPath, drift.DefaultPolicy)
		if err != nil {
			return fmt.Errorf("ledger: %w", err)
		}
		ledger = lf
	}
	sum := demoSummary{Drift: st.Drift, KeyID: pub.Signer.KeyID(), TSA: pub.TSA.Name(), Verdict: "PASS"}
	rank := map[string]int{"PASS": 0, "WARN": 1, "INCONCLUSIVE": 2, "SEED_INCOMPLETE": 3, "FAIL": 4}
	for i := range st.Sets {
		s := &st.Sets[i]
		if s.Result == nil { // not sealed by an earlier, failed attempt
			p, err := resumeSet(st, out, *s, tn.env.prov, pub, ledger)
			if err != nil {
				return err
			}
			b, err := os.ReadFile(filepath.Join(st.workDir(out, s.Name), fileCollected))
			if err != nil {
				return fmt.Errorf("%s: collection: %w", s.Name, err)
			}
			var cd campaign.Collected
			if err := json.Unmarshal(b, &cd); err != nil || cd.Collection == nil {
				return fmt.Errorf("%s: %s is not a collection", s.Name, fileCollected)
			}
			o, err := p.Finish(ctx, &cd)
			if err != nil {
				return fmt.Errorf("reconcile %s: %w", s.Name, err)
			}
			res, err := finishSet(s.Name, st.Store, ledger, s.Pack, o, stdout)
			if err != nil {
				return err
			}
			s.Pack, s.RunID = res.Dir, o.Manifest.RunID
			s.Result = &demoPackResult{Set: s.Name, Dir: res.Dir, Verdict: string(o.Result.Verdict), Findings: len(o.Result.Findings),
				ByRule: o.Result.Stats.FindingsByRule, Items: o.Result.Stats.ExpectedItems, Verified: res.Report.OK}
			// Recorded at once: a retry after a later set fails must not seal this set twice.
			if err := saveRunState(out, st); err != nil {
				return err
			}
		}
		if rank[s.Result.Verdict] > rank[sum.Verdict] {
			sum.Verdict = s.Result.Verdict
		}
		sum.Packs = append(sum.Packs, *s.Result)
	}
	b, err := json.MarshalIndent(sum, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "summary.json"), append(b, '\n'), 0o600); err != nil {
		return err
	}
	tn.doneRun(st.Namespace, st.ID)
	saved = true
	if err := tn.save(); err != nil {
		return err
	}
	st.Verdict = sum.Verdict
	st.mark(stepNameReconcile)
	if err := saveRunState(out, st); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\noverall test result: %s  (signing key %s, TSA %s)\n", sum.Verdict, short(sum.KeyID), sum.TSA)
	fmt.Fprintf(stdout, "verify a pack offline: emverify --key %s --tsa-root %s %s\n",
		pub.verifyKey(), filepath.Join(out, "dev-tsa-root.pem"), sum.Packs[0].Dir)
	return nil
}

func cmdSeed(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	fs.SetOutput(stderr)
	f := addStepFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return errUsage
	}
	return stepSeed(ctx, f, stdout)
}

// outOnly parses the flags of collect and reconcile: only --out.
func outOnly(name string, args []string, stderr io.Writer) (string, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", ".em/run", "run directory written by emctl seed")
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return "", errUsage
	}
	return *out, nil
}

func cmdCollect(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	out, err := outOnly("collect", args, stderr)
	if err != nil {
		return err
	}
	return stepCollect(ctx, out, stdout)
}

func cmdReconcile(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	out, err := outOnly("reconcile", args, stderr)
	if err != nil {
		return err
	}
	return stepReconcile(ctx, out, stdout)
}

// cmdRun is `emctl run`: seed, collect and reconcile (which signs) one after the other, through
// the run directory, exactly as the three commands would.
func cmdRun(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	f := addStepFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return errUsage
	}
	if err := stepSeed(ctx, f, stdout); err != nil {
		return err
	}
	if err := stepCollect(ctx, *f.out, stdout); err != nil {
		return err
	}
	return stepReconcile(ctx, *f.out, stdout)
}
