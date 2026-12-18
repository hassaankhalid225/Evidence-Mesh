package evidence

// Plan before seed and plan versioning (ADR-0026; rule sets with reconcile.RuleSet.PlanBeforeSeed,
// from rs-1.8.0).
//
// A run's test plan is pre-registered in two signed, RFC 3161 time-stamped documents:
//
//  1. The pre-registration (preregistration.json), signed BEFORE the first seed request. It holds
//     everything that defines the test and can be known before seeding: the fixture's hashes, the
//     hash of the deterministic seed plan (the expanded fixture's steps), the provider's
//     catalogue, the expected ground truth (expected items without provider IDs or values the
//     provider assigns), the recipe and any second path, the rule set and its catalogue hash, the
//     limitations, the verdict policy, the criteria version and requirement profile, and the seed
//     read-back with its settle window. It also carries the plan version and the supersedes link.
//
//  2. plan.json, signed after seeding and before collection as before, is the seed record: it
//     binds the provider IDs (the seeded ground truth, groundTruthSha256) to the pre-registration
//     (plan.seedRecord.preRegistrationSha256) and records when seeding ran.
//
// Check V23 proves the order (the pre-registration's RFC 3161 time is at or before the first seed
// request and at or before the seed record's time-stamp) and the binding (the seed record and the
// seeded ground truth are what the pre-registration expected).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Pre-registration files and schema.
const (
	PreRegistrationSchema        = "https://evidencemesh.io/schemas/pre-registration/v1"
	FilePreRegistration          = "preregistration.json"
	FilePreRegistrationEnvelope  = "preregistration.dsse.json"
	FilePreRegistrationTimestamp = "preregistration.tsr"
)

// FirstPlanVersion is the version of the first plan of a stream.
const FirstPlanVersion = "1.0.0"

// PreRegistration is the test plan as fixed before seeding (ADR-0026).
type PreRegistration struct {
	Schema            string `json:"schema"`
	PreRegistrationID string `json:"preRegistrationId"`
	// CreatedAt is the publisher's clock when the pre-registration was built (self-asserted; the
	// trusted time is preregistration.tsr).
	CreatedAt   string         `json:"createdAt"`
	PlanVersion PlanVersion    `json:"planVersion"`
	Definition  PlanDefinition `json:"definition"`
	// BaselineSchema is the raw-response schema fingerprint of an earlier run (STRUCT-001),
	// pre-registered with the plan. It is an input of this run, not part of the plan's definition,
	// so a baseline that moves with the provider does not make a new plan version.
	BaselineSchema []string `json:"baselineSchema,omitempty"`
	EngineVersion  string   `json:"engineVersion"`
}

// PlanDefinition is what defines a test plan. Two runs with the same definition run the same
// test; a changed definition is a new plan version. It has two parts, so the version can say what
// changed: the subject (what is tested) and the judgement (how results are judged).
type PlanDefinition struct {
	Subject   PlanSubject   `json:"subject"`
	Judgement PlanJudgement `json:"judgement"`
}

// PlanSubject is what is tested: the fixture and its expected ground truth, how it is seeded, and
// the collection method(s).
type PlanSubject struct {
	Provider     string     `json:"provider"`
	EvidenceType string     `json:"evidenceType"`
	Fixture      FixtureRef `json:"fixture"`
	// SeedPlanSHA256 is SHA-256 of the canonical JSON of the expanded fixture's ordered seeding
	// steps (fixture.Expanded.Steps): the deterministic seed plan. Anyone holding the fixture set
	// recomputes it with the same engine version (`emctl fixtures expand`).
	SeedPlanSHA256 string `json:"seedPlanSha256"`
	SeedSteps      int    `json:"seedSteps"`
	// CatalogueSHA256 is SHA-256 of the canonical JSON of the provider's catalogue (what each kind
	// exposes and how each field is compared); groundTruth.catalogue must hash to it.
	CatalogueSHA256 string `json:"catalogueSha256"`
	// ExpectedItems is the number of top-level expected items; ExpectedGroundTruthSHA256 commits to
	// them (ExpectedGroundTruthSHA256 below). The seeded ground truth must give the same values.
	ExpectedItems             int              `json:"expectedItems"`
	ExpectedGroundTruthSHA256 string           `json:"expectedGroundTruthSha256"`
	Recipe                    provider.Recipe  `json:"recipe"`
	PathB                     *provider.Recipe `json:"pathB,omitempty"`
}

// PlanJudgement is how results are judged: rule set, documented limitations, verdict policy,
// acceptance-criteria rules and customer profile, and the seed verification with its settle
// window.
type PlanJudgement struct {
	RuleSet           string                 `json:"ruleSet"`
	RuleCatalogueHash string                 `json:"ruleCatalogueHash"`
	Limitations       []reconcile.Limitation `json:"limitations"`
	// LimitationsRegistry is the known-limitations registry state the limitations come from
	// (plan.limitationsRegistry, rule set rs-1.7.0 run record); nil when the run names none.
	LimitationsRegistry *RegistryRef         `json:"limitationsRegistry,omitempty"`
	Acceptance          []string             `json:"acceptanceCriteria"`
	CriteriaVersion     string               `json:"criteriaVersion"`
	RequirementProfile  *ProfileRef          `json:"requirementProfile,omitempty"`
	SeedVerification    string               `json:"seedVerification,omitempty"`
	SeedSettle          *provider.SeedSettle `json:"seedSettle,omitempty"`
	StabilityReRead     string               `json:"stabilityReRead,omitempty"`
}

// PlanVersion identifies a version of a stream's test plan (ADR-0026). Version is semantic:
// MAJOR.MINOR.PATCH, 1.0.0 for a stream's first plan; a changed subject is the next MAJOR, a
// changed judgement alone the next MINOR (NextPlanVersion); PATCH is reserved and stays 0.
// Supersedes is the definitionSha256 of the version it replaces (absent for a first plan).
type PlanVersion struct {
	Stream           string `json:"stream"`
	Version          string `json:"version"`
	DefinitionSHA256 string `json:"definitionSha256"`
	SubjectSHA256    string `json:"subjectSha256"`
	Supersedes       string `json:"supersedes,omitempty"`
}

// SeedRecord is plan.seedRecord: what binds the seeded ground truth (and so the provider IDs) to
// the pre-registration. plan.json carrying it is signed and time-stamped after seeding.
type SeedRecord struct {
	PreRegistrationSHA256 string      `json:"preRegistrationSha256"`
	PreRegistrationID     string      `json:"preRegistrationId"`
	PlanVersion           PlanVersion `json:"planVersion"`
	// FirstRequestAt is the publisher's clock immediately before the first seed request was sent
	// (no seed request was sent earlier); EndedAt is its clock after the last seed response.
	// Self-asserted; V23 compares FirstRequestAt with the pre-registration's RFC 3161 time.
	FirstRequestAt string `json:"firstRequestAt"`
	EndedAt        string `json:"endedAt"`
	// LogEntries is the number of entries in groundTruth.log (one per seeding request).
	LogEntries int `json:"logEntries"`
}

// SHA256 returns the definition hash.
func (d PlanDefinition) SHA256() (string, error) {
	_, h, err := CanonicalSHA256(d)
	return h, err
}

// SubjectSHA256 returns the subject hash.
func (d PlanDefinition) SubjectSHA256() (string, error) {
	_, h, err := CanonicalSHA256(d.Subject)
	return h, err
}

// Stream returns the stream the definition's runs belong to.
func (d PlanDefinition) Stream() string {
	s := d.Subject
	return StreamID(s.Provider, s.EvidenceType, s.Fixture.Name, s.Recipe.Name)
}

// SeedPlanSHA256 is SHA-256 of the canonical JSON of the ordered seeding steps.
func SeedPlanSHA256(steps []fixture.Step) (string, error) {
	if steps == nil {
		steps = []fixture.Step{}
	}
	_, h, err := CanonicalSHA256(steps)
	return h, err
}

// expectedItem is an item's expectation: everything a seeder copies from the fixture's expected
// item unchanged. Left out: the provider ID, raw reference and listing position (assigned by
// seeding or collection) and every field the catalogue marks captured or does not declare (the
// provider assigns those, or the seeder records them as evidence only).
type expectedItem struct {
	Key       string                      `json:"key"`
	Kind      string                      `json:"kind"`
	Container string                      `json:"container,omitempty"`
	Parent    string                      `json:"parent,omitempty"`
	Marker    string                      `json:"marker,omitempty"`
	Fields    map[string]string           `json:"fields"`
	Expect    map[string]model.ExpectMode `json:"expect,omitempty"`
	Deleted   bool                        `json:"deleted"`
	Edited    bool                        `json:"edited"`
	History   []map[string]string         `json:"history,omitempty"`
	Children  []expectedItem              `json:"children,omitempty"`
}

func expectationOf(it model.Item, cat model.Catalogue) expectedItem {
	spec := cat[it.Kind]
	declared := map[string]model.ExpectMode{}
	for _, f := range spec.Fields {
		declared[f.Name] = f.Mode
	}
	fields := map[string]string{}
	for k, v := range it.Fields {
		if mode, ok := declared[k]; ok && mode != model.Captured {
			fields[k] = v
		}
	}
	e := expectedItem{Key: it.Key, Kind: it.Kind, Container: it.Container, Parent: it.Parent, Marker: it.Marker,
		Fields: fields, Expect: it.Expect, Deleted: it.Deleted, Edited: it.Edited, History: it.History}
	for _, c := range it.Children {
		e.Children = append(e.Children, expectationOf(c, cat))
	}
	sort.SliceStable(e.Children, func(i, j int) bool { return e.Children[i].Key < e.Children[j].Key })
	return e
}

// ExpectedGroundTruthSHA256 commits to the expectations of items under catalogue cat: SHA-256 of
// the canonical JSON of each item's expectation (expectedItem), sorted by key then marker. It
// gives the same value for the fixture's expanded items before seeding and for the seeded ground
// truth's items after seeding, because a seeder adds only provider IDs and captured values.
func ExpectedGroundTruthSHA256(items []model.Item, cat model.Catalogue) (string, error) {
	out := make([]expectedItem, 0, len(items))
	for _, it := range items {
		out = append(out, expectationOf(it, cat))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Marker < out[j].Marker
	})
	_, h, err := CanonicalSHA256(out)
	return h, err
}

// PreRegistrationInput is what a pre-registration is built from: the expanded fixture and the
// provider's catalogue, the run's method and judgement, and the stream's previous plan version.
type PreRegistrationInput struct {
	ProviderName string
	Catalogue    model.Catalogue
	Expanded     *fixture.Expanded
	Recipe       provider.Recipe
	PathB        *provider.Recipe
	Limitations  []reconcile.Limitation
	// Registry is the known-limitations registry the limitations come from (nil: none named).
	Registry *RegistryRef
	Profile  *RequirementProfile
	// SeedVerification, SeedSettle and StabilityReRead are set when the provider supports seed
	// verification (campaign.CommitPlan sets them the same way).
	SeedVerification string
	SeedSettle       *provider.SeedSettle
	StabilityReRead  string
	BaselineSchema   []string
	EngineVersion    string
	Now              time.Time
	// Previous is the stream's latest plan version (from the drift ledger), nil for none.
	Previous *PlanVersion
}

// BuildPreRegistration builds the pre-registration of a run under the current rule set
// (reconcile.SealingRuleSet(true)), with the plan version NextPlanVersion gives.
func BuildPreRegistration(in PreRegistrationInput) (*PreRegistration, error) {
	rs := reconcile.SealingRuleSet(true)
	if !rs.PlanBeforeSeed {
		return nil, fmt.Errorf("evidence: rule set %s has no pre-registration before seeding (ADR-0026)", rs.ID)
	}
	exp := in.Expanded
	if exp == nil {
		return nil, errors.New("evidence: pre-registration needs the expanded fixture")
	}
	seedPlan, err := SeedPlanSHA256(exp.Steps)
	if err != nil {
		return nil, err
	}
	_, catHash, err := CanonicalSHA256(in.Catalogue)
	if err != nil {
		return nil, err
	}
	expected, err := ExpectedGroundTruthSHA256(exp.Items, in.Catalogue)
	if err != nil {
		return nil, err
	}
	lims := in.Limitations
	if lims == nil {
		lims = []reconcile.Limitation{}
	}
	acceptance := append([]string(nil), DefaultAcceptance...)
	if in.PathB != nil {
		if err := checkPathB(rs, in.Recipe, *in.PathB, lims); err != nil {
			return nil, err
		}
		acceptance = append(acceptance, DualPathAcceptance)
	}
	var profile *ProfileRef
	if in.Profile != nil {
		_, h, err := CanonicalSHA256(in.Profile)
		if err != nil {
			return nil, err
		}
		profile = &ProfileRef{ID: in.Profile.ProfileID, SHA256: h}
	}
	if in.SeedSettle != nil {
		if err := in.SeedSettle.Validate(); err != nil {
			return nil, fmt.Errorf("evidence: %w", err)
		}
	}
	def := PlanDefinition{
		Subject: PlanSubject{
			Provider: in.ProviderName, EvidenceType: exp.Metadata.EvidenceType,
			Fixture:        FixtureRef{Name: exp.Metadata.Name, Version: exp.Metadata.Version, SourceHash: exp.SourceHash, ExpectedHash: exp.ExpectedHash},
			SeedPlanSHA256: seedPlan, SeedSteps: len(exp.Steps), CatalogueSHA256: catHash,
			ExpectedItems: len(exp.Items), ExpectedGroundTruthSHA256: expected, Recipe: in.Recipe, PathB: in.PathB,
		},
		Judgement: PlanJudgement{
			RuleSet: rs.ID, RuleCatalogueHash: rs.CatalogueSHA256, Limitations: lims, LimitationsRegistry: in.Registry, Acceptance: acceptance,
			CriteriaVersion: CriteriaVersion, RequirementProfile: profile,
			SeedVerification: in.SeedVerification, SeedSettle: in.SeedSettle, StabilityReRead: in.StabilityReRead,
		},
	}
	pv, err := NextPlanVersion(in.Previous, def)
	if err != nil {
		return nil, err
	}
	return &PreRegistration{
		Schema: PreRegistrationSchema, PreRegistrationID: NewID("prereg_"), CreatedAt: model.FormatTime(in.Now),
		PlanVersion: pv, Definition: def, BaselineSchema: in.BaselineSchema, EngineVersion: in.EngineVersion,
	}, nil
}

// checkPathB is the check SetPathB makes: rs has dual-path reconciliation, the two recipes are
// comparable paths, and no limitation is a listing cap (ADR-0017).
func checkPathB(rs reconcile.RuleSet, a, b provider.Recipe, lims []reconcile.Limitation) error {
	if !rs.DualPath {
		return fmt.Errorf("evidence: rule set %s has no dual-path reconciliation (from rs-1.5.0)", rs.ID)
	}
	if err := provider.CheckPathPair(a, b); err != nil {
		return fmt.Errorf("evidence: %w", err)
	}
	for _, l := range lims {
		if l.ListingCap() {
			return fmt.Errorf("evidence: a dual-path plan cannot carry the listing cap %s: a limitation names no collection method (ADR-0017)", l.ID)
		}
	}
	return nil
}

// parseSemver parses MAJOR.MINOR.PATCH (decimal, no leading zeros, no sign).
func parseSemver(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		if p == "" || (len(p) > 1 && p[0] == '0') || strings.TrimLeft(p, "0123456789") != "" {
			return out, false
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// NextPlanVersion returns the plan version of definition def, given the stream's previous plan
// version prev (nil: none recorded). The same definition keeps prev unchanged. A changed subject
// is the next MAJOR (x+1.0.0), a changed judgement alone the next MINOR (x.y+1.0); either way
// supersedes names prev's definition. With no previous plan of the stream the version is 1.0.0.
func NextPlanVersion(prev *PlanVersion, def PlanDefinition) (PlanVersion, error) {
	dh, err := def.SHA256()
	if err != nil {
		return PlanVersion{}, err
	}
	sh, err := def.SubjectSHA256()
	if err != nil {
		return PlanVersion{}, err
	}
	next := PlanVersion{Stream: def.Stream(), Version: FirstPlanVersion, DefinitionSHA256: dh, SubjectSHA256: sh}
	if prev == nil || prev.Stream != next.Stream {
		return next, nil
	}
	if err := prev.Validate(); err != nil {
		return PlanVersion{}, fmt.Errorf("evidence: previous plan version: %w", err)
	}
	if prev.DefinitionSHA256 == dh {
		return *prev, nil
	}
	next.Version = bumpVersion(prev.Version, prev.SubjectSHA256 != sh)
	next.Supersedes = prev.DefinitionSHA256
	return next, nil
}

func bumpVersion(v string, major bool) string {
	p, _ := parseSemver(v)
	if major {
		return fmt.Sprintf("%d.0.0", p[0]+1)
	}
	return fmt.Sprintf("%d.%d.0", p[0], p[1]+1)
}

// Validate checks a plan version's own fields.
func (v PlanVersion) Validate() error {
	var bad []string
	if strings.Count(v.Stream, "/") != 3 {
		bad = append(bad, fmt.Sprintf("stream %q is not provider/evidenceType/fixture/recipe", v.Stream))
	}
	if p, ok := parseSemver(v.Version); !ok || p[2] != 0 || p == [3]int{} {
		bad = append(bad, fmt.Sprintf("version %q is not MAJOR.MINOR.0 from 1.0.0", v.Version))
	}
	if !isLowerHex64(v.DefinitionSHA256) || !isLowerHex64(v.SubjectSHA256) {
		bad = append(bad, "definitionSha256 and subjectSha256 must be 64 lowercase hex characters")
	}
	if v.Supersedes != "" && (!isLowerHex64(v.Supersedes) || v.Supersedes == v.DefinitionSHA256) {
		bad = append(bad, "supersedes must be another definition's 64-hex SHA-256")
	}
	if v.Version == FirstPlanVersion && v.Supersedes != "" {
		bad = append(bad, "version 1.0.0 supersedes nothing")
	}
	if len(bad) > 0 {
		return errors.New(strings.Join(bad, "; "))
	}
	return nil
}

// CheckPlanSuccession checks that next may follow prev in one stream's history (the drift
// ledger, ADR-0026): the same definition with exactly the same version record, or a new
// definition that supersedes prev's with the next MAJOR (subject changed) or MINOR (judgement
// changed) version. prev nil (the stream's earlier runs carry no plan version) accepts any valid
// next.
func CheckPlanSuccession(prev, next *PlanVersion) error {
	if next == nil {
		return nil
	}
	if err := next.Validate(); err != nil {
		return fmt.Errorf("plan version %s: %w", next.Version, err)
	}
	if prev == nil {
		return nil
	}
	if prev.Stream != next.Stream {
		return fmt.Errorf("plan version names stream %q, the stream's previous plan %q", next.Stream, prev.Stream)
	}
	if prev.DefinitionSHA256 == next.DefinitionSHA256 {
		if *prev != *next {
			return fmt.Errorf("plan definition %s is recorded as version %s (supersedes %q), earlier as %s (supersedes %q)",
				short(next.DefinitionSHA256), next.Version, next.Supersedes, prev.Version, prev.Supersedes)
		}
		return nil
	}
	if next.Supersedes != prev.DefinitionSHA256 {
		return fmt.Errorf("plan version %s supersedes %q, but the stream's previous plan is %s (definition %s): the supersedes chain is broken",
			next.Version, next.Supersedes, prev.Version, prev.DefinitionSHA256)
	}
	if want := bumpVersion(prev.Version, prev.SubjectSHA256 != next.SubjectSHA256); next.Version != want {
		return fmt.Errorf("plan version %s follows %s, want %s (MAJOR for a changed subject, MINOR for a changed judgement)", next.Version, prev.Version, want)
	}
	return nil
}

// PreRegister signs and time-stamps the pre-registration and writes it into the pack. It must be
// called before the first seed request. It returns the SHA-256 of the canonical payload and the
// RFC 3161 time of its token.
func (w *Writer) PreRegister(ctx context.Context, pre *PreRegistration) (string, time.Time, error) {
	payload, h, err := CanonicalSHA256(pre)
	if err != nil {
		return "", time.Time{}, err
	}
	envJSON, tok, err := SignAndStampFile(ctx, w.Signer, w.TSA, PayloadTypePreRegistration, payload, FilePreRegistration)
	if err != nil {
		return "", time.Time{}, err
	}
	env, err := UnmarshalEnvelope(envJSON)
	if err != nil {
		return "", time.Time{}, err
	}
	sig, err := SignatureBytes(env)
	if err != nil {
		return "", time.Time{}, err
	}
	info, err := VerifyToken(tok, sig, nil)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("evidence: pre-registration time-stamp: %w", err)
	}
	for _, f := range []struct {
		name string
		b    []byte
	}{{FilePreRegistration, payload}, {FilePreRegistrationEnvelope, envJSON}, {FilePreRegistrationTimestamp, tok}} {
		if err := w.write(f.name, f.b); err != nil {
			return "", time.Time{}, err
		}
	}
	return h, info.Time, nil
}

// HasPreRegistration reports whether the pack directory dir holds a pre-registration.
func HasPreRegistration(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, FilePreRegistration))
	return err == nil
}

// BuildSeededPlan builds plan.json, the seed record, for ground truth gt seeded under the
// pre-registration pre (payload SHA-256 preSHA256): method and judgement are the
// pre-registration's, the ground-truth fields and acceptance criteria come from gt (and the
// pre-registered requirement profile), and seedRecord binds gt to pre. It refuses ground truth
// that is not what pre expects, before anything is signed.
func BuildSeededPlan(pre *PreRegistration, preSHA256 string, gt *provider.GroundTruth, profile *RequirementProfile,
	rec SeedRecord, now time.Time) (*Plan, error) {
	if problems := groundTruthProblems(pre, gt); len(problems) > 0 {
		return nil, fmt.Errorf("evidence: the seeded ground truth is not what the pre-registration expects: %s", strings.Join(problems, "; "))
	}
	root, err := ItemsRoot(gt.Items)
	if err != nil {
		return nil, err
	}
	_, gtHash, err := CanonicalSHA256(gt)
	if err != nil {
		return nil, err
	}
	s, j := pre.Definition.Subject, pre.Definition.Judgement
	rec.PreRegistrationSHA256, rec.PreRegistrationID, rec.PlanVersion = preSHA256, pre.PreRegistrationID, pre.PlanVersion
	rec.LogEntries = len(gt.Log)
	p := &Plan{
		Schema: PlanSchema, PlanID: NewID("plan_"), CreatedAt: model.FormatTime(now),
		Provider: s.Provider, EvidenceType: s.EvidenceType, Tenant: gt.Tenant, Fixture: s.Fixture,
		GroundTruthRoot: root, GroundTruthItems: len(gt.Items), GroundTruthSHA256: gtHash,
		Recipe: s.Recipe, RuleSet: j.RuleSet, RuleCatalogueHash: j.RuleCatalogueHash, Limitations: j.Limitations,
		EngineVersion: pre.EngineVersion, Acceptance: j.Acceptance, BaselineSchema: pre.BaselineSchema,
		SeedVerification: j.SeedVerification, SeedSettle: j.SeedSettle, StabilityReRead: j.StabilityReRead,
		PathB: s.PathB, SeedRecord: &rec, LimitationsRegistry: j.LimitationsRegistry,
	}
	if err := p.RegisterCriteria(gt, profile); err != nil {
		return nil, err
	}
	if problems := planProblems(pre, p); len(problems) > 0 {
		return nil, fmt.Errorf("evidence: the seed record does not match the pre-registration: %s", strings.Join(problems, "; "))
	}
	return p, nil
}

// groundTruthProblems lists how gt differs from what pre expects.
func groundTruthProblems(pre *PreRegistration, gt *provider.GroundTruth) []string {
	s := pre.Definition.Subject
	var out []string
	if gt.Provider != s.Provider || gt.FixtureSet.EvidenceType != s.EvidenceType || gt.FixtureSet.Name != s.Fixture.Name || gt.FixtureSet.Version != s.Fixture.Version {
		out = append(out, "provider, evidence type or fixture differ")
	}
	if gt.SourceHash != s.Fixture.SourceHash || gt.ExpectedHash != s.Fixture.ExpectedHash {
		out = append(out, "groundTruth sourceHash/expectedHash differ from the pre-registered fixture")
	}
	if _, h, err := CanonicalSHA256(gt.Cat); err != nil || h != s.CatalogueSHA256 {
		out = append(out, fmt.Sprintf("groundTruth.catalogue hashes to %s, pre-registered %s", short(h), short(s.CatalogueSHA256)))
	}
	if len(gt.Items) != s.ExpectedItems {
		out = append(out, fmt.Sprintf("%d ground-truth items, %d expected", len(gt.Items), s.ExpectedItems))
	}
	if h, err := ExpectedGroundTruthSHA256(gt.Items, gt.Cat); err != nil || h != s.ExpectedGroundTruthSHA256 {
		out = append(out, fmt.Sprintf("the ground truth's expectations hash to %s, pre-registered expectedGroundTruthSha256 %s", short(h), short(s.ExpectedGroundTruthSHA256)))
	}
	return out
}

// planProblems lists how the seed record plan differs from the pre-registration in what the
// pre-registration fixes.
func planProblems(pre *PreRegistration, p *Plan) []string {
	s, j := pre.Definition.Subject, pre.Definition.Judgement
	var out []string
	diff := func(what string, same bool) {
		if !same {
			out = append(out, what)
		}
	}
	diff("provider", p.Provider == s.Provider)
	diff("evidenceType", p.EvidenceType == s.EvidenceType)
	diff("fixture", p.Fixture == s.Fixture)
	diff("recipe", reflect.DeepEqual(p.Recipe, s.Recipe))
	diff("pathB", reflect.DeepEqual(p.PathB, s.PathB))
	diff("ruleSet", p.RuleSet == j.RuleSet)
	diff("ruleCatalogueHash", p.RuleCatalogueHash == j.RuleCatalogueHash)
	diff("limitations", canonEqual(p.Limitations, j.Limitations))
	diff("limitationsRegistry", reflect.DeepEqual(p.LimitationsRegistry, j.LimitationsRegistry))
	diff("acceptanceCriteria", reflect.DeepEqual(p.Acceptance, j.Acceptance))
	diff("seedVerification", p.SeedVerification == j.SeedVerification)
	diff("seedSettle", reflect.DeepEqual(p.SeedSettle, j.SeedSettle))
	diff("stabilityReRead", p.StabilityReRead == j.StabilityReRead)
	diff("baselineSchema", reflect.DeepEqual(nilIfEmpty(p.BaselineSchema), nilIfEmpty(pre.BaselineSchema)))
	if ac := p.AssertionCriteria; ac == nil {
		out = append(out, "assertionCriteria absent")
	} else {
		diff("assertionCriteria.version", ac.Version == j.CriteriaVersion)
		diff("assertionCriteria.profile", reflect.DeepEqual(ac.Profile, j.RequirementProfile))
	}
	return out
}

func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

// canonEqual reports whether a and b have the same canonical JSON.
func canonEqual(a, b any) bool {
	_, ha, err1 := CanonicalSHA256(a)
	_, hb, err2 := CanonicalSHA256(b)
	return err1 == nil && err2 == nil && ha == hb
}

// preRegistrationCheck is the outcome of V23 for one pack.
type preRegistrationCheck struct {
	ok      bool
	detail  string
	pre     *PreRegistration
	preTime time.Time
}

// checkPlanBeforeSeed is check V23 (rule sets with PlanBeforeSeed, ADR-0026). It verifies the
// pre-registration's signature (by the plan's signing key) and RFC 3161 token, then that:
//   - the pre-registration is well formed: known schema, definition and subject hashes and the
//     stream recomputed, a valid plan version;
//   - plan.json is its seed record: seedRecord names the pre-registration's payload hash, ID and
//     plan version, and every method and judgement field equals the pre-registered one;
//   - the seeded ground truth is the expected one: fixture hashes, catalogue hash, item count,
//     expected-ground-truth commitment, and as many seed log entries as the record states;
//   - the manifest names the same plan version;
//   - the order holds: the pre-registration's time-stamp is at or before the first seed request
//     (seedRecord.firstRequestAt, publisher clock) and at or before plan.tsr (trusted), and the
//     first request is not after the end of seeding.
func checkPlanBeforeSeed(fsys fs.FS, sc signedCore, plan *Plan, man *Manifest, gt *provider.GroundTruth, gtOK bool, planTime time.Time) preRegistrationCheck {
	var bad []string
	fail := func(format string, a ...any) { bad = append(bad, fmt.Sprintf(format, a...)) }
	out := preRegistrationCheck{}
	read := func(name string) []byte {
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			fail("%s missing: a pack under a rule set with plan-before-seed must carry its pre-registration", name)
			return nil
		}
		return b
	}
	payload, envJSON, tok := read(FilePreRegistration), read(FilePreRegistrationEnvelope), read(FilePreRegistrationTimestamp)
	if payload == nil || envJSON == nil || tok == nil {
		out.detail = strings.Join(bad, "; ")
		return out
	}
	env, err := UnmarshalEnvelope(envJSON)
	if err != nil {
		out.detail = "pre-registration envelope: " + err.Error()
		return out
	}
	signed, kid, err := VerifyEnvelopeResolved(env, PayloadTypePreRegistration, sc.trusted, FSResolver(fsys))
	switch {
	case err != nil:
		fail("pre-registration signature: %v", err)
	case !bytes.Equal(signed, payload) || !isCanonical(payload):
		fail("%s is not the canonical payload its signature covers", FilePreRegistration)
	case sc.planEnv == nil || len(sc.planEnv.Signatures) == 0 || sc.planEnv.Signatures[0].KeyID != kid:
		fail("the pre-registration is not signed by the key that signed the plan (key %s)", short(kid))
	}
	if sig, err := SignatureBytes(env); err != nil {
		fail("pre-registration signature bytes: %v", err)
	} else if info, err := VerifyToken(tok, sig, sc.roots); err != nil {
		fail("pre-registration time-stamp: %v", err)
	} else {
		out.preTime = info.Time
	}
	var pre PreRegistration
	if err := json.Unmarshal(payload, &pre); err != nil {
		fail("%s: %v", FilePreRegistration, err)
		out.detail = strings.Join(bad, "; ")
		return out
	}
	out.pre = &pre
	if pre.Schema != PreRegistrationSchema {
		fail("pre-registration schema %q is not %s", pre.Schema, PreRegistrationSchema)
	}
	pv := pre.PlanVersion
	if err := pv.Validate(); err != nil {
		fail("planVersion: %v", err)
	}
	if dh, err := pre.Definition.SHA256(); err != nil || dh != pv.DefinitionSHA256 {
		fail("planVersion.definitionSha256 %s is not the definition's hash %s", short(pv.DefinitionSHA256), short(dh))
	}
	if sh, err := pre.Definition.SubjectSHA256(); err != nil || sh != pv.SubjectSHA256 {
		fail("planVersion.subjectSha256 %s is not the subject's hash %s", short(pv.SubjectSHA256), short(sh))
	}
	if pv.Stream != pre.Definition.Stream() {
		fail("planVersion.stream %q is not the definition's stream %q", pv.Stream, pre.Definition.Stream())
	}
	rec := plan.SeedRecord
	if rec == nil {
		fail("plan.json has no seedRecord: nothing binds the seeded ground truth to the pre-registration")
	} else {
		if rec.PreRegistrationSHA256 != sha256Hex(payload) || rec.PreRegistrationID != pre.PreRegistrationID {
			fail("plan.seedRecord names pre-registration %s (sha256 %s), the pack holds %s (sha256 %s)",
				rec.PreRegistrationID, short(rec.PreRegistrationSHA256), pre.PreRegistrationID, short(sha256Hex(payload)))
		}
		if rec.PlanVersion != pv {
			fail("plan.seedRecord.planVersion differs from the pre-registration's")
		}
		if gtOK && rec.LogEntries != len(gt.Log) {
			fail("plan.seedRecord.logEntries %d, ground truth has %d seed log entries", rec.LogEntries, len(gt.Log))
		}
	}
	if p := planProblems(&pre, plan); len(p) > 0 {
		fail("plan.json differs from the pre-registration in: %s", strings.Join(p, ", "))
	}
	if gtOK {
		if p := groundTruthProblems(&pre, gt); len(p) > 0 {
			fail("ground truth: %s", strings.Join(p, "; "))
		}
	}
	if man.PlanVersion == nil || *man.PlanVersion != pv {
		fail("manifest.planVersion differs from the pre-registration's")
	}
	// Order.
	order := "order not established"
	if rec != nil && !out.preTime.IsZero() {
		first, err1 := time.Parse(time.RFC3339Nano, rec.FirstRequestAt)
		ended, err2 := time.Parse(time.RFC3339Nano, rec.EndedAt)
		switch {
		case err1 != nil || err2 != nil:
			fail("plan.seedRecord firstRequestAt %q / endedAt %q are not RFC 3339 times", rec.FirstRequestAt, rec.EndedAt)
		default:
			if out.preTime.After(first) {
				fail("PLAN AFTER SEED: the pre-registration was time-stamped %s, after the first seed request at %s",
					out.preTime.UTC().Format(time.RFC3339), rec.FirstRequestAt)
			}
			if first.After(ended) {
				fail("seedRecord.firstRequestAt %s is after endedAt %s", rec.FirstRequestAt, rec.EndedAt)
			}
			if !planTime.IsZero() && out.preTime.After(planTime) {
				fail("the pre-registration was time-stamped %s, after the seed record (plan.tsr, %s)",
					out.preTime.UTC().Format(time.RFC3339), planTime.UTC().Format(time.RFC3339))
			}
			order = fmt.Sprintf("pre-registered %s (RFC 3161) ≤ first seed request %s (publisher clock) ≤ seeding ended %s; seed record time-stamped %s",
				out.preTime.UTC().Format(time.RFC3339), rec.FirstRequestAt, rec.EndedAt, planTime.UTC().Format(time.RFC3339))
		}
	}
	if len(bad) > 0 {
		out.detail = strings.Join(bad, "; ")
		return out
	}
	sup := "first version of the stream's plan"
	if pv.Supersedes != "" {
		sup = "supersedes definition " + short(pv.Supersedes)
	}
	out.ok = true
	out.detail = fmt.Sprintf("plan %s of %s (definition %s, %s); %s; seed record and ground truth match the pre-registration",
		pv.Version, pv.Stream, short(pv.DefinitionSHA256), sup, order)
	return out
}
