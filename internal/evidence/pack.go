package evidence

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Pack file names. The layout is documented in docs/methodology/VERIFYING_EVIDENCE.md.
const (
	FilePlan             = "plan.json"
	FilePlanEnvelope     = "plan.dsse.json"
	FilePlanTimestamp    = "plan.tsr"
	FileManifest         = "manifest.json"
	FileManifestEnvelope = "manifest.dsse.json"
	FileManifestTS       = "manifest.tsr"
	FileGroundTruth      = "ground-truth.json"
	FileCollection       = "collection.json"
	DirCaptures          = "captures"
	DirKeys              = "keys"
	FileTSARoot          = "tsa/tsa-root.pem"
	FileVerifyGuide      = "VERIFY.md"
)

// NewID returns a random 128-bit identifier in hex.
func NewID(prefix string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b[:])
}

// BuildPlan prepares the plan for a run against ground truth seeded without a pre-registration
// (legacy order: seed, then plan; sealed under reconcile.SealingRuleSet(false)). A run whose plan
// is pre-registered before seeding builds its plan with BuildSeededPlan (ADR-0026).
func BuildPlan(gt *provider.GroundTruth, r provider.Recipe, lims []reconcile.Limitation, engineVersion string, now time.Time) (*Plan, error) {
	root, err := ItemsRoot(gt.Items)
	if err != nil {
		return nil, err
	}
	_, gtHash, err := CanonicalSHA256(gt)
	if err != nil {
		return nil, err
	}
	// Ground truth seeded without a pre-registration cannot show plan-before-seed (ADR-0026):
	// the plan names the newest rule set that does not claim it.
	rs := reconcile.SealingRuleSet(false)
	if lims == nil {
		lims = []reconcile.Limitation{}
	}
	p := &Plan{
		Schema: PlanSchema, PlanID: NewID("plan_"), CreatedAt: model.FormatTime(now),
		Provider: gt.Provider, EvidenceType: gt.FixtureSet.EvidenceType, Tenant: gt.Tenant,
		Fixture:         FixtureRef{gt.FixtureSet.Name, gt.FixtureSet.Version, gt.SourceHash, gt.ExpectedHash},
		GroundTruthRoot: root, GroundTruthItems: len(gt.Items), GroundTruthSHA256: gtHash,
		Recipe: r, RuleSet: rs.ID, RuleCatalogueHash: rs.CatalogueSHA256, Limitations: lims,
		EngineVersion: engineVersion, Acceptance: DefaultAcceptance,
	}
	if err := p.RegisterCriteria(gt, nil); err != nil {
		return nil, err
	}
	return p, nil
}

// SetPathB pre-registers r as the plan's second official path (ADR-0017): the pair must be
// comparable (provider.CheckPathPair), the plan's rule set must have dual-path reconciliation,
// and the plan may carry no listing-cap limitation (a limitation names no collection method, so a
// cap documented for one path could cover a real loss on the other). It adds DualPathAcceptance
// to the verdict policy. Call RegisterCriteria afterwards (the criteria depend on it) and both
// before CommitPlan.
func (p *Plan) SetPathB(r provider.Recipe) error {
	rs, err := reconcile.LookupRuleSet(p.RuleSet)
	if err != nil {
		return err
	}
	if p.PathB != nil {
		return fmt.Errorf("evidence: the plan already registers a second path (%s)", p.PathB.Name)
	}
	if err := checkPathB(rs, p.Recipe, r, p.Limitations); err != nil {
		return err
	}
	cp := r
	p.PathB = &cp
	p.Acceptance = append(append([]string(nil), p.Acceptance...), DualPathAcceptance)
	return nil
}

// RegisterCriteria derives the plan's per-assertion acceptance criteria (DeriveCriteria) from the
// ground truth, the plan's recipe, rule set and baseline, and the optional customer requirement
// profile. Call it again after changing the recipe, the baseline or the profile, and before
// CommitPlan: the criteria are pre-registered with the plan.
func (p *Plan) RegisterCriteria(gt *provider.GroundTruth, profile *RequirementProfile) error {
	rs, err := reconcile.LookupRuleSet(p.RuleSet)
	if err != nil {
		return err
	}
	ac, err := DeriveCriteria(gt, p.Recipe, rs, CriteriaOptions{Baseline: len(p.BaselineSchema) > 0, DualPath: p.PathB != nil}, profile)
	if err != nil {
		return err
	}
	p.AssertionCriteria = ac
	return nil
}

// Writer writes one evidence pack directory.
type Writer struct {
	Dir    string
	Signer Signer
	TSA    Timestamper
	// TSARootPEM, if set, is copied into the pack (development TSAs only; real TSAs are trusted
	// via roots the verifier supplies independently).
	TSARootPEM []byte
	// KeyHistory, if set, is the publisher's key history (keys/history.jsonl), shipped so the pack
	// verifies offline after the key is rotated or revoked (FR-EVD-11, check V17).
	KeyHistory []byte

	// planTSA is the TSA identity observed in the plan's token by CommitPlan; Seal records it.
	planTSA *TSAIdentity
}

func (w *Writer) write(rel string, b []byte) error {
	p := filepath.Join(w.Dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}

// SignAndStamp signs payload in a DSSE envelope and RFC 3161 time-stamps SHA-256 of the
// signature bytes. It returns the envelope JSON and the DER time-stamp token.
func SignAndStamp(ctx context.Context, s Signer, tsa Timestamper, payloadType string, payload []byte) ([]byte, []byte, error) {
	return SignAndStampFile(ctx, s, tsa, payloadType, payload, "")
}

// SignAndStampFile is SignAndStamp for a payload that is also stored at pack path file: a signer
// with a message limit then signs a digest statement for it (ADR-0008).
func SignAndStampFile(ctx context.Context, s Signer, tsa Timestamper, payloadType string, payload []byte, file string) ([]byte, []byte, error) {
	env, err := SignEnvelopeFile(payloadType, payload, file, s)
	if err != nil {
		return nil, nil, err
	}
	sig, err := SignatureBytes(env)
	if err != nil {
		return nil, nil, err
	}
	tok, err := tsa.Timestamp(ctx, sha256Bytes(sig))
	if err != nil {
		return nil, nil, fmt.Errorf("evidence: timestamp: %w", err)
	}
	envJSON, err := MarshalEnvelope(env)
	if err != nil {
		return nil, nil, err
	}
	return envJSON, tok, nil
}

// signAndStamp signs payload, timestamps the signature and writes the three files. It returns
// the time-stamp token.
func (w *Writer) signAndStamp(ctx context.Context, payloadType string, payload []byte, jsonName, envName, tsName string) ([]byte, error) {
	envJSON, tok, err := SignAndStampFile(ctx, w.Signer, w.TSA, payloadType, payload, jsonName)
	if err != nil {
		return nil, err
	}
	for name, b := range map[string][]byte{jsonName: payload, envName: envJSON, tsName: tok} {
		if err := w.write(name, b); err != nil {
			return nil, err
		}
	}
	return tok, nil
}

// CommitPlan signs and timestamps the plan and writes it. It must be called before collection.
// It returns the SHA-256 of the canonical plan payload, which the manifest references. The TSA
// identity observed in the plan's token is kept for Seal (PRD FR-EVD-04).
func (w *Writer) CommitPlan(ctx context.Context, p *Plan) (string, error) {
	payload, h, err := CanonicalSHA256(p)
	if err != nil {
		return "", err
	}
	tok, err := w.signAndStamp(ctx, PayloadTypePlan, payload, FilePlan, FilePlanEnvelope, FilePlanTimestamp)
	if err != nil {
		return "", err
	}
	if w.planTSA, err = TSAIdentityFromToken(w.TSA.Name(), tok); err != nil {
		return "", fmt.Errorf("evidence: TSA identity of the plan's time-stamp: %w", err)
	}
	return h, nil
}

// LoadCommittedPlan reopens the plan an earlier CommitPlan wrote into w.Dir, so that collection
// and sealing can run in a later process (`emctl collect`, `emctl reconcile`; PRD F-CLI-01). The
// plan's envelope must verify with w.Signer's public key and carry exactly plan.json's bytes, and
// plan.json must be canonical JSON: a plan edited or re-signed with another key after it was
// committed is refused. It returns the plan and the SHA-256 of its payload, and records the TSA
// identity of plan.tsr for Seal, as CommitPlan does. The full pack check (time-stamp chain and
// all) is still evidence.Verify on the sealed pack.
func (w *Writer) LoadCommittedPlan() (*Plan, string, error) {
	read := func(name string) ([]byte, error) {
		b, err := os.ReadFile(filepath.Join(w.Dir, filepath.FromSlash(name)))
		if err != nil {
			return nil, fmt.Errorf("evidence: no committed plan in %s: %w", w.Dir, err)
		}
		return b, nil
	}
	payload, err := read(FilePlan)
	if err != nil {
		return nil, "", err
	}
	envJSON, err := read(FilePlanEnvelope)
	if err != nil {
		return nil, "", err
	}
	tok, err := read(FilePlanTimestamp)
	if err != nil {
		return nil, "", err
	}
	env, err := UnmarshalEnvelope(envJSON)
	if err != nil {
		return nil, "", err
	}
	trusted := map[string]ed25519.PublicKey{w.Signer.KeyID(): w.Signer.Public()}
	signed, _, err := VerifyEnvelopeResolved(env, PayloadTypePlan, trusted, DirResolver(w.Dir))
	if err != nil {
		return nil, "", fmt.Errorf("evidence: the committed plan's signature does not verify with signing key %s: %w", w.Signer.KeyID(), err)
	}
	if !bytes.Equal(signed, payload) || !isCanonical(payload) {
		return nil, "", fmt.Errorf("evidence: %s is not the payload its signature covers (edited after it was committed?)", FilePlan)
	}
	var p Plan
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, "", fmt.Errorf("evidence: %s: %w", FilePlan, err)
	}
	if w.planTSA, err = TSAIdentityFromToken(w.TSA.Name(), tok); err != nil {
		return nil, "", fmt.Errorf("evidence: TSA identity of the plan's time-stamp: %w", err)
	}
	return &p, sha256Hex(payload), nil
}

// SealInput is everything needed to finish a pack after collection and reconciliation.
type SealInput struct {
	Plan              *Plan
	PlanPayloadSHA256 string
	GroundTruth       *provider.GroundTruth
	Collection        *provider.Collection
	Result            *reconcile.Result
	Store             capture.Store
	EngineVersion     string
	CollectorVersion  string
	TenantSettings    map[string]string
	// Scopes is the run's scope record (NewScopeRecord); nil when the provider declares none.
	Scopes *ScopeRecord
	// Build identifies the sealing program's build (CurrentBuild); nil records none.
	Build             *BuildRecord
	CollectionStarted time.Time
	CollectionEnded   time.Time
	// Drift is the drift-state transitions the run causes, computed against the drift ledger before
	// sealing (PRD FR-EVD-01 #17); nil when the run is not recorded in a ledger. Sealed only under a
	// rule set with RunRecord (rs-1.7.0).
	Drift *DriftRecord
}

// Seal writes ground truth, collection, captures and public key, then signs and timestamps the
// manifest. It returns the manifest.
func (w *Writer) Seal(ctx context.Context, in SealInput) (*Manifest, error) {
	gtBytes, gtHash, err := CanonicalSHA256(in.GroundTruth)
	if err != nil {
		return nil, err
	}
	colBytes, colHash, err := CanonicalSHA256(in.Collection)
	if err != nil {
		return nil, err
	}
	if gtHash != in.Plan.GroundTruthSHA256 {
		return nil, fmt.Errorf("evidence: ground truth changed after the plan was committed")
	}
	if err := w.write(FileGroundTruth, gtBytes); err != nil {
		return nil, err
	}
	if err := w.write(FileCollection, colBytes); err != nil {
		return nil, err
	}
	if (in.Plan.PathB != nil) != (in.Collection.PathB != nil) {
		return nil, fmt.Errorf("evidence: the plan and the collection disagree on a second path")
	}

	digests := referencedCaptures(in.GroundTruth, in.Collection)
	for _, d := range digests {
		b, err := in.Store.Get(d)
		if err != nil {
			return nil, fmt.Errorf("evidence: capture %s: %w", d, err)
		}
		got, err := (capture.Dir{Root: filepath.Join(w.Dir, DirCaptures)}).Put(b)
		if err != nil {
			return nil, err
		}
		if got != d {
			return nil, fmt.Errorf("evidence: capture store returned %s for digest %s", got, d)
		}
	}
	capRoot, err := CapturesRoot(digests)
	if err != nil {
		return nil, err
	}
	colRoot, err := ItemsRoot(in.Collection.Items)
	if err != nil {
		return nil, err
	}
	pubPEM, err := PublicKeyPEM(w.Signer.Public())
	if err != nil {
		return nil, err
	}
	if err := w.write(DirKeys+"/"+w.Signer.KeyID()+".pub.pem", pubPEM); err != nil {
		return nil, err
	}
	if len(w.TSARootPEM) > 0 {
		if err := w.write(FileTSARoot, w.TSARootPEM); err != nil {
			return nil, err
		}
	}
	if len(w.KeyHistory) > 0 {
		if err := w.write(FileKeyHistory, w.KeyHistory); err != nil {
			return nil, err
		}
	}
	rh, err := ResultHash(in.Result)
	if err != nil {
		return nil, err
	}
	normalizers := normalizersUsed(in.GroundTruth.Cat)
	settings := in.TenantSettings
	if settings == nil {
		settings = map[string]string{}
	}
	m := &Manifest{
		Schema: ManifestSchema, RunID: NewID("run_"), PlanPayloadSHA256: in.PlanPayloadSHA256,
		Provider: in.Plan.Provider, EvidenceType: in.Plan.EvidenceType, Tenant: in.Plan.Tenant,
		Fixture: in.Plan.Fixture, GroundTruthRoot: in.Plan.GroundTruthRoot, GroundTruthSHA256: gtHash,
		Recipe: in.Collection.Recipe,
		Versions: Versions{Engine: in.EngineVersion, RuleSet: in.Result.RuleSet, Collector: in.CollectorVersion,
			Normalizers: normalizers, Go: runtime.Version()},
		Configuration: Configuration{
			APIMeta: nonNil(in.Collection.Telemetry.APIMeta), ProviderMeta: nonNil(in.GroundTruth.Meta),
			TenantSettings: settings, Environment: map[string]string{"os": runtime.GOOS, "arch": runtime.GOARCH},
			Scopes: in.Scopes, Build: in.Build, TSAIdentity: w.planTSA,
		},
		CollectionStarted: model.FormatTime(in.CollectionStarted), CollectionEnded: model.FormatTime(in.CollectionEnded),
		Counts: Counts{ExpectedItems: in.Result.Stats.ExpectedItems, CollectedItems: len(in.Collection.Items),
			MatchedItems: in.Result.Stats.MatchedItems, Requests: len(in.Collection.Telemetry.Requests), Captures: len(digests)},
		Evidence: EvidenceRoots{CollectionRoot: colRoot, CollectionItems: len(in.Collection.Items), CollectionSHA256: colHash,
			CapturesRoot: capRoot, CaptureCount: len(digests)},
		Results: *in.Result, ResultHash: rh, TSA: w.TSA.Name(), Verification: VerificationText, Wording: WordingText,
	}
	if rec := in.Plan.SeedRecord; rec != nil {
		pv := rec.PlanVersion
		m.PlanVersion = &pv
	}
	if b := in.Collection.PathB; b != nil {
		root, err := ItemsRoot(b.Items)
		if err != nil {
			return nil, err
		}
		m.PathB = &PathBRecord{Recipe: b.Recipe, CollectionRoot: root, CollectionItems: len(b.Items), Requests: len(b.Telemetry.Requests)}
	}
	// The complete run record of PRD FR-EVD-01 (rule set rs-1.7.0 and later; checked by V22).
	if rs, err := reconcile.LookupRuleSet(in.Plan.RuleSet); err == nil && rs.RunRecord {
		if r := in.Plan.LimitationsRegistry; r != nil {
			m.Versions.LimitationsRegistry = r.Version
		}
		if rb := in.Collection.SeedReadBack; rb != nil && rb.Settle != nil {
			cp := *rb.Settle
			m.SeedSettle = &cp
		}
		m.CountsByContainer = ContainerCounts(in.GroundTruth, in.Collection)
		if m.PathB != nil {
			m.PathB.CountsByContainer = ContainerCounts(in.GroundTruth, in.Collection.PathB)
		}
		m.Drift = in.Drift
	} else if in.Drift != nil || in.Plan.LimitationsRegistry != nil {
		return nil, fmt.Errorf("evidence: rule set %s does not record drift transitions or a registry version (from rs-1.7.0)", in.Plan.RuleSet)
	}
	if m.CriteriaAssessment, err = AssessCriteria(in.Plan.AssertionCriteria, in.Result, rh, in.GroundTruth); err != nil {
		return nil, err
	}
	if m.Fingerprint, err = ComputeFingerprint(m); err != nil {
		return nil, err
	}
	payload, _, err := CanonicalSHA256(m)
	if err != nil {
		return nil, err
	}
	if _, err := w.signAndStamp(ctx, PayloadTypeManifest, payload, FileManifest, FileManifestEnvelope, FileManifestTS); err != nil {
		return nil, err
	}
	if err := w.write(FileVerifyGuide, []byte(verifyGuide(w.Signer.KeyID()))); err != nil {
		return nil, err
	}
	return m, nil
}

// referencedCaptures returns sorted unique capture digests referenced by seeding, seed
// verification (every settle round), collection (both paths of a dual-path run) and the stability
// re-read.
func referencedCaptures(gt *provider.GroundTruth, col *provider.Collection) []string {
	set := map[string]bool{}
	for _, l := range gt.Log {
		if l.CaptureRef != "" {
			set[l.CaptureRef] = true
		}
	}
	cols := []*provider.Collection{col}
	if col.PathB != nil {
		cols = append(cols, col.PathB)
	}
	for _, c := range cols {
		for _, r := range c.Telemetry.Requests {
			if r.CaptureRef != "" {
				set[r.CaptureRef] = true
			}
		}
	}
	for _, rb := range []*provider.SeedReadBack{col.SeedReadBack, col.StabilityReadBack} {
		if rb == nil {
			continue
		}
		for _, r := range rb.Items {
			if r.CaptureRef != "" {
				set[r.CaptureRef] = true
			}
			for _, d := range r.EarlierCaptureRefs {
				set[d] = true
			}
		}
	}
	var walk func([]model.Item)
	walk = func(items []model.Item) {
		for _, it := range items {
			if it.RawRef != "" {
				set[it.RawRef] = true
			}
			walk(it.Children)
		}
	}
	for _, c := range cols {
		walk(c.Items)
	}
	out := make([]string, 0, len(set))
	for d := range set {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

func normalizersUsed(cat model.Catalogue) []string {
	set := map[string]bool{}
	for _, k := range cat {
		for _, f := range k.Fields {
			if f.Normalizer != "" {
				set[f.Normalizer] = true
			}
		}
	}
	out := []string{}
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func nonNil(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func verifyGuide(keyID string) string {
	return "# Verifying this EvidenceMesh evidence pack\n\n" +
		"This pack contains objective test results. It is not a statement that any method is valid and makes no claim about admissibility.\n\n" +
		"1. Obtain the publisher's public key **independently** (not only from `keys/`). Its key ID (SHA-256 of the raw Ed25519 key) is:\n\n" +
		"   `" + keyID + "`\n\n" +
		"2. Run: `emverify . --key <publisher-key.pem> [--tsa-root <tsa-root.pem>]`\n" +
		"3. Or follow docs/methodology/VERIFYING_EVIDENCE.md to re-implement every check with standard tools.\n\n" +
		"Files: plan.* (pre-registered test plan, signed + RFC 3161 timestamped before collection), manifest.* (signed run record),\n" +
		"ground-truth.json, collection.json, captures/ (raw provider responses named by SHA-256), keys/, tsa/.\n"
}
