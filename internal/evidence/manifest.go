package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/merkle"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Schema identifiers.
const (
	PlanSchema     = "https://evidencemesh.io/schemas/test-plan/v1"
	ManifestSchema = "https://evidencemesh.io/schemas/run-manifest/v1"
)

// FixtureRef pins the fixture set a run used.
type FixtureRef struct {
	Name         string `json:"name"`
	Version      string `json:"version"`
	SourceHash   string `json:"sourceHash"`
	ExpectedHash string `json:"expectedHash"`
}

// Plan is the pre-registered test plan. It is signed and timestamped BEFORE collection starts, so
// expectations, acceptance criteria and method cannot be adjusted after results are seen
// (FSR Code 24.8.1 "in advance"; 24.3.7).
type Plan struct {
	Schema            string                 `json:"schema"`
	PlanID            string                 `json:"planId"`
	CreatedAt         string                 `json:"createdAt"`
	Provider          string                 `json:"provider"`
	EvidenceType      string                 `json:"evidenceType"`
	Tenant            string                 `json:"tenant"` // pseudonymous tenant label, never a customer name
	Fixture           FixtureRef             `json:"fixture"`
	GroundTruthRoot   string                 `json:"groundTruthRoot"`
	GroundTruthItems  int                    `json:"groundTruthItems"`
	GroundTruthSHA256 string                 `json:"groundTruthSha256"`
	Recipe            provider.Recipe        `json:"recipe"`
	RuleSet           string                 `json:"ruleSet"`
	RuleCatalogueHash string                 `json:"ruleCatalogueHash"`
	Limitations       []reconcile.Limitation `json:"limitations"`
	EngineVersion     string                 `json:"engineVersion"`
	Acceptance        []string               `json:"acceptanceCriteria"`
	// BaselineSchema is the raw-response schema fingerprint from an earlier run, fixed before
	// collection so STRUCT-001 compares against a pre-registered baseline. Empty = no check.
	BaselineSchema []string `json:"baselineSchema,omitempty"`
	// SeedVerification pre-registers the method used to prove, before collection, that every
	// seeded item still exists as planted (PRD FR-SEED-02): provider.SeedVerificationReadBack when
	// the provider supports it. A run whose plan sets it must record a read-back in the
	// collection, or every seeded item counts as unproven (SEED_INCOMPLETE).
	SeedVerification string `json:"seedVerification,omitempty"`
	// SeedSettle pre-registers the provider's settle window for seed verification (PRD
	// FR-SEED-02): items that cannot yet be read back are polled again, with backoff, until the
	// window ends. The read-back must record following exactly this window, or no seeded item
	// counts as proven. Absent when the provider documents no window.
	SeedSettle *provider.SeedSettle `json:"seedSettle,omitempty"`
	// StabilityReRead pre-registers the stability re-read (PRD FR-SEED-05):
	// provider.StabilityReReadByID when the provider supports seed verification. Every item the
	// collection missed (COMP-001) must then be re-read after collection; one that is absent, or
	// has no recorded re-read, is tenant instability suspected and the verdict is SEED_INCOMPLETE.
	StabilityReRead string `json:"stabilityReRead,omitempty"`
	// AssertionCriteria pre-registers one explicit acceptance criterion per assertion (PRD
	// FR-EVD-03), derived from the ground truth, recipe, rule catalogue and an optional customer
	// requirement profile (criteria.go). The manifest records whether each is met
	// (criteriaAssessment, check V20). Absent in plans built before CriteriaVersion.
	AssertionCriteria *AssertionCriteria `json:"assertionCriteria,omitempty"`
	// PathB pre-registers a second official path to the same evidence (PRD F-REC-04, FR-REC-05;
	// ADR-0017; rule set rs-1.5.0): the run collects the recipe's containers through this recipe
	// too, reconciles both paths against the ground truth and compares them with each other.
	// Absent in single-path plans. Set it with SetPathB, before CommitPlan.
	PathB *provider.Recipe `json:"pathB,omitempty"`
	// SeedRecord makes this plan the signed seed record of a pre-registered run (ADR-0026; rule
	// sets with PlanBeforeSeed, from rs-1.8.0): it names the pre-registration signed before
	// seeding (preregistration.json) and its plan version, and records when seeding ran. The plan
	// still pins the seeded ground truth (groundTruthSha256), so it binds the provider IDs to the
	// pre-registration. Absent in packs under earlier rule sets.
	SeedRecord *SeedRecord `json:"seedRecord,omitempty"`
	// LimitationsRegistry identifies the known-limitations registry state the plan's limitations
	// were taken from (PRD FR-ENG-05 "registry version in plan and manifest", FR-EVD-01 #10).
	// From rule set rs-1.7.0 (RunRecord); absent when the run was given no registry.
	LimitationsRegistry *RegistryRef `json:"limitationsRegistry,omitempty"`
}

// RegistryRef names one state of the known-limitations registry (internal/limits): its version
// (limits.Version, "lr-MAJOR.MINOR.PATCH") and content hash (limits.Hash, "sha256:<hex>").
type RegistryRef struct {
	Version string `json:"version"`
	Hash    string `json:"hash"`
}

// DefaultAcceptance is the verdict policy recorded in every plan (docs/architecture/RULES.md).
var DefaultAcceptance = []string{
	"SEED_INCOMPLETE if seed verification was performed and any seeded item could not be read back by its recorded provider ID within the pre-registered settle window, or read back with a different identity (kind, container, parent or deletion state), or if an item the collection missed (COMP-001) could not be read back the same way after collection (tenant-instability-suspected); no PASS, WARN or FAIL is given because the ground truth is not proven intact.",
	"FAIL if any completeness or meaning finding of severity >= major is not covered by a documented known limitation.",
	"INCONCLUSIVE if FAIL conditions coincide with degraded transport (HTTP 429/5xx) during collection.",
	"WARN if only structure/identity findings, minor completeness/meaning findings, or cosmetic findings of severity >= minor occur.",
	"PASS otherwise. 100% agreement is required because the dataset is purpose-built with known ground truth.",
}

// DualPathAcceptance is added to the verdict policy of a plan that pre-registers a second path
// (Plan.SetPathB; rule set rs-1.5.0, ADR-0017).
const DualPathAcceptance = "Dual-path run: each path's verdict follows the rules above from its own findings, and the cross-path verdict " +
	"from the findings that compare the paths (XPATH-001, XPATH-002), with degraded transport on either path counting as degraded; " +
	"the run's verdict is the worst of the three in the order FAIL, INCONCLUSIVE, WARN, PASS, so FAIL if either path fails against " +
	"the ground truth. SEED_INCOMPLETE applies to the run and to both paths."

// Versions records software versions involved in a run.
type Versions struct {
	Engine      string   `json:"engine"`
	RuleSet     string   `json:"ruleSet"`
	Collector   string   `json:"collector"`
	Normalizers []string `json:"normalizers"`
	Go          string   `json:"go"`
	// LimitationsRegistry is the known-limitations registry version of the plan
	// (plan.limitationsRegistry.version; PRD FR-EVD-01 #10). From rs-1.7.0; absent when the plan
	// names no registry.
	LimitationsRegistry string `json:"limitationsRegistry,omitempty"`
}

// Configuration is the configuration fingerprint of the method under test (FSR Code 97.4.10:
// methods are validated to a specific configuration).
type Configuration struct {
	APIMeta        map[string]string `json:"apiMeta"`
	ProviderMeta   map[string]string `json:"providerMeta"`
	TenantSettings map[string]string `json:"tenantSettings"` // retention, holds, licence SKU…
	Environment    map[string]string `json:"environment"`
	// Scopes records the provider's declared least-privilege scopes, the scopes its identities
	// were granted and any SCOPE_EXCESS warning (PRD FR-SEED-04). Absent when the provider
	// declares no scope manifest, and in packs sealed before scope recording.
	Scopes *ScopeRecord `json:"scopes,omitempty"`
	// Build identifies the build of the program that sealed the run: main module, Go version,
	// allow-listed build settings, the executable's SHA-256 and the dependency modules (PRD
	// FR-EVD-04 build digest and SDK/client library versions). Absent in packs sealed before
	// build recording, and when the binary carries no Go build information.
	Build *BuildRecord `json:"build,omitempty"`
	// TSAIdentity is the time-stamp authority as observed in the plan's RFC 3161 token (PRD
	// FR-EVD-04 TSA identity). Absent in packs sealed before TSA identity recording.
	TSAIdentity *TSAIdentity `json:"tsaIdentity,omitempty"`
}

// Counts summarises the run.
type Counts struct {
	ExpectedItems  int `json:"expectedItems"`
	CollectedItems int `json:"collectedItems"`
	MatchedItems   int `json:"matchedItems"`
	Requests       int `json:"requests"`
	Captures       int `json:"captures"`
}

// EvidenceRoots commits to every artefact in the pack.
type EvidenceRoots struct {
	CollectionRoot   string `json:"collectionRoot"`
	CollectionItems  int    `json:"collectionItems"`
	CollectionSHA256 string `json:"collectionSha256"`
	CapturesRoot     string `json:"capturesRoot"`
	CaptureCount     int    `json:"captureCount"`
}

// PathBRecord commits the manifest to the second path of a dual-path run (ADR-0017): its recipe
// (as recorded in collection.pathB, equal to plan.pathB) and the Merkle root and number of its
// collected items (collection.pathB.items, RFC 6962 as collectionRoot).
type PathBRecord struct {
	Recipe          provider.Recipe `json:"recipe"`
	CollectionRoot  string          `json:"collectionRoot"`
	CollectionItems int             `json:"collectionItems"`
	Requests        int             `json:"requests"`
	// CountsByContainer is ContainerCounts of path B's collection (rs-1.7.0, V22).
	CountsByContainer []ContainerCount `json:"countsByContainer,omitempty"`
}

// ContainerCount is the expected and retrieved number of top-level items of one container (PRD
// FR-EVD-01 #8), computed by ContainerCounts.
type ContainerCount struct {
	Container string `json:"container"`
	// Kind is the container's kind from the fixture (groundTruth.containerKinds); empty when the
	// ground truth does not record one.
	Kind string `json:"kind,omitempty"`
	// Expected counts the ground-truth items of the container that the collection must return:
	// the container is in the recipe's scope and the item is not deleted, or is deleted and its
	// kind exposes deleted items and the recipe asks for them (the reconciliation engine's rule).
	Expected int `json:"expected"`
	// Retrieved counts the collection's top-level items in the container, duplicates included.
	Retrieved int `json:"retrieved"`
}

// DriftRecord is the drift-state transitions a run caused (PRD FR-EVD-01 #17), computed before
// the manifest was sealed against the drift ledger's state for the run's stream, the same way the
// ledger computes them when the run is recorded (internal/drift). A period pack's P13 checks that
// the ledger entry of the run shows the same transitions.
type DriftRecord struct {
	// Stream is the run's test stream (StreamID of the manifest).
	Stream string `json:"stream"`
	// Policy is the ledger's drift policy (drift.Policy).
	Policy DriftPolicy `json:"policy"`
	// LedgerEntries is the number of ledger entries the transitions were computed after.
	LedgerEntries int `json:"ledgerEntries"`
	// PreviousRun is the run ID of the stream's latest run recorded in the ledger then; empty for
	// the stream's first run.
	PreviousRun string `json:"previousRun,omitempty"`
	// Transitions in signature order; empty when the run changes no drift state (an INCONCLUSIVE or
	// SEED_INCOMPLETE run changes none).
	Transitions []DriftTransition `json:"transitions"`
	// PlanChanged is set when the run's test plan version differs from that of the stream's
	// previous conclusive run (ADR-0026; rule sets with PlanBeforeSeed): drift states restart and
	// the transitions are not a comparison under one plan. "" names a run without a plan version.
	PlanChanged *DriftPlanChange `json:"planChanged,omitempty"`
}

// DriftPlanChange is a change of a stream's test plan version (drift.PlanChange, ADR-0026).
type DriftPlanChange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DriftPolicy mirrors drift.Policy (confirmations, flaky window and flips).
type DriftPolicy struct {
	Confirmations int `json:"confirmations"`
	FlakyWindow   int `json:"flakyWindow"`
	FlakyFlips    int `json:"flakyFlips"`
}

// DriftTransition is one drift-state change of one finding signature: from "" (untracked),
// suspected, confirmed, resolved or flaky to one of the last four.
type DriftTransition struct {
	Signature string `json:"signature"`
	Rule      string `json:"rule"`
	From      string `json:"from"`
	To        string `json:"to"`
}

// StreamID is the drift-ledger stream of runs with these coordinates (bundle.StreamOf).
func StreamID(provider, evidenceType, fixture, recipe string) string {
	return provider + "/" + evidenceType + "/" + fixture + "/" + recipe
}

// DriftSignatures returns the drift signatures of a result: the sorted, unique
// reconcile.Finding.Signature of every finding not classed expected or transport (documented
// known limitations and transport telemetry are not drift), with each one's rule.
// drift.ObservationFromResult builds its observations from it.
func DriftSignatures(r *reconcile.Result) ([]string, map[string]string) {
	sigs, rules := []string{}, map[string]string{}
	for _, f := range r.Findings {
		if f.Class == reconcile.Expected || f.Class == reconcile.Transport {
			continue
		}
		s := f.Signature()
		if _, ok := rules[s]; !ok {
			rules[s] = f.Rule
			sigs = append(sigs, s)
		}
	}
	sort.Strings(sigs)
	return sigs, rules
}

// ContainerCounts returns, for every container of the ground truth in the collection recipe's
// scope and every container the collection returned items in, the expected and retrieved number
// of top-level items (PRD FR-EVD-01 #8), sorted by container key. Nil when there is none.
func ContainerCounts(gt *provider.GroundTruth, col *provider.Collection) []ContainerCount {
	inScope := func(c string) bool {
		return len(col.Recipe.Containers) == 0 || slices.Contains(col.Recipe.Containers, c)
	}
	counts := map[string]*ContainerCount{}
	get := func(c string) *ContainerCount {
		if counts[c] == nil {
			counts[c] = &ContainerCount{Container: c, Kind: gt.ContainerKinds[c]}
		}
		return counts[c]
	}
	for c := range gt.ContainerIDs {
		if inScope(c) {
			get(c)
		}
	}
	for _, it := range gt.Items {
		if !inScope(it.Container) {
			continue
		}
		cc := get(it.Container)
		if !it.Deleted || (gt.Cat[it.Kind].Observability.DeletedVisible && col.Recipe.IncludeDeleted) {
			cc.Expected++
		}
	}
	for _, it := range col.Items {
		get(it.Container).Retrieved++
	}
	if len(counts) == 0 {
		return nil
	}
	out := make([]ContainerCount, 0, len(counts))
	for _, c := range counts {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Container < out[j].Container })
	return out
}

// Manifest is the signed record of one run.
type Manifest struct {
	Schema            string            `json:"schema"`
	RunID             string            `json:"runId"`
	PlanPayloadSHA256 string            `json:"planPayloadSha256"`
	Provider          string            `json:"provider"`
	EvidenceType      string            `json:"evidenceType"`
	Tenant            string            `json:"tenant"`
	Fixture           FixtureRef        `json:"fixture"`
	GroundTruthRoot   string            `json:"groundTruthRoot"`
	GroundTruthSHA256 string            `json:"groundTruthSha256"`
	Recipe            provider.Recipe   `json:"recipe"`
	Versions          Versions          `json:"versions"`
	Configuration     Configuration     `json:"configuration"`
	Fingerprint       ConfigFingerprint `json:"configurationFingerprint"`
	CollectionStarted string            `json:"collectionStarted"`
	CollectionEnded   string            `json:"collectionEnded"`
	Counts            Counts            `json:"counts"`
	Evidence          EvidenceRoots     `json:"evidence"`
	Results           reconcile.Result  `json:"results"`
	ResultHash        string            `json:"resultHash"`
	TSA               string            `json:"tsa"`
	Verification      string            `json:"verification"`
	Wording           string            `json:"wording"`
	// CriteriaAssessment is the criterion-by-criterion assessment of compliance with the plan's
	// assertionCriteria (PRD FR-EVD-03; FSR Code 24.12.2 i), computed from the results by the
	// explicit rules of AssessCriteria and recomputed by check V20. It is outside results, so it
	// changes neither resultHash nor the verdict. Absent when the plan has no criteria.
	CriteriaAssessment *CriteriaAssessment `json:"criteriaAssessment,omitempty"`
	// PathB records the second path of a dual-path run (rule set rs-1.5.0; checked by V09 and
	// V12, fingerprint component "pathB"). Absent in single-path runs.
	PathB *PathBRecord `json:"pathB,omitempty"`
	// PlanVersion is the version of the stream's test plan this run followed, as pre-registered
	// (ADR-0026; rule sets with PlanBeforeSeed): the drift ledger records it, so a plan change is
	// flagged and runs of different plan versions are never silently compared. Checked by V23.
	// Absent in packs under earlier rule sets.
	PlanVersion *PlanVersion `json:"planVersion,omitempty"`

	// The fields below complete the run record of PRD FR-EVD-01 (rule set rs-1.7.0, RunRecord;
	// checked by V22). Each is absent in packs sealed under earlier rule sets.

	// SeedSettle is the seed settle window the seed read-back followed (FR-EVD-01 #7): a copy of
	// collection.seedReadBack.settle, whose window is the plan's seedSettle. Absent when the plan
	// pre-registered no settle window.
	SeedSettle *provider.SeedSettleRecord `json:"seedSettle,omitempty"`
	// CountsByContainer is the expected and retrieved number of items per container of path A
	// (FR-EVD-01 #8; ContainerCounts), recomputed by V22. Path B's are in pathB.countsByContainer.
	CountsByContainer []ContainerCount `json:"countsByContainer,omitempty"`
	// Drift is the drift-state transitions the run caused (FR-EVD-01 #17). Present when the run
	// was sealed with a drift ledger (emctl demo --store or --ledger, emctl schedule); the ledger
	// entry that records the run carries the same transitions (P13).
	Drift *DriftRecord `json:"drift,omitempty"`
}

// VerificationText is embedded in every manifest.
const VerificationText = "Verify offline with `emverify <pack-dir> --key <publisher-public-key.pem> --tsa-root <tsa-root.pem>`, " +
	"or re-implement the procedure in docs/methodology/VERIFYING_EVIDENCE.md (DSSE/Ed25519, RFC 8785, RFC 6962 Merkle, RFC 3161)."

// WordingText states what the pack is and is not.
const WordingText = "Objective test results for use in the recipient's own method validation or verification. " +
	"This is not a statement that any method is valid, and it makes no claim about admissibility."

// sha256Hex returns lowercase hex SHA-256.
func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// ItemsRoot returns the RFC 6962 Merkle root (hex) over the canonical JSON of each item, in order.
func ItemsRoot(items []model.Item) (string, error) {
	leaves := make([][]byte, len(items))
	for i, it := range items {
		b, err := canon.Marshal(it)
		if err != nil {
			return "", fmt.Errorf("evidence: canonicalise item %d: %w", i, err)
		}
		leaves[i] = b
	}
	r := merkle.Root(leaves)
	return hex.EncodeToString(r[:]), nil
}

// CapturesRoot returns the Merkle root over sorted capture digests (leaf = 32 raw digest bytes).
func CapturesRoot(sortedDigests []string) (string, error) {
	leaves := make([][]byte, len(sortedDigests))
	for i, d := range sortedDigests {
		b, err := hex.DecodeString(d)
		if err != nil || len(b) != sha256.Size {
			return "", fmt.Errorf("evidence: bad capture digest %q", d)
		}
		leaves[i] = b
	}
	r := merkle.Root(leaves)
	return hex.EncodeToString(r[:]), nil
}

// RuleCatalogueHash is SHA-256 of the canonical JSON of the rule catalogue of the current rule
// set (reconcile.RuleSetVersion), recorded in every new plan. The verifier compares a pack's hash
// with the frozen hash of the rule set the pack names (reconcile.LookupRuleSet), not with this.
func RuleCatalogueHash() (string, error) { return reconcile.CatalogueSHA256(reconcile.Rules()) }

// ResultHash is SHA-256 of the canonical JSON of a reconciliation result.
func ResultHash(r *reconcile.Result) (string, error) {
	b, err := canon.Marshal(r)
	if err != nil {
		return "", err
	}
	return sha256Hex(b), nil
}

// CanonicalSHA256 returns the canonical bytes of v and their SHA-256.
func CanonicalSHA256(v any) ([]byte, string, error) {
	b, err := canon.Marshal(v)
	if err != nil {
		return nil, "", err
	}
	return b, sha256Hex(b), nil
}
