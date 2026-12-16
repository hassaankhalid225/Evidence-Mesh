package evidence

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Per-assertion acceptance criteria (PRD FR-EVD-03, F-EVD-03).
//
// The plan pre-registers one explicit acceptance criterion per assertion (plan.assertionCriteria),
// derived deterministically from the fixture (the ground truth the plan commits to), the recipe,
// the rule catalogue and an optional customer requirement profile. After the run the manifest
// records, criterion by criterion, whether it is met or not met (manifest.criteriaAssessment).
// The assessment is computed only by the explicit rules below from the reconciliation results;
// it never changes the results, the result hash or the verdict, which follow the rule set's
// verdict policy. The verifier recomputes it (check V20).

// CriteriaVersion identifies the derivation and assessment rules in this file. A change to how
// criteria are derived or assessed needs a new version, and the verifier keeps every released one,
// as it keeps every released rule set.
//
// ac-1.0.0: one criterion per rule of the catalogue (except transport, the field rules and
// STRUCT-001 without a baseline) and one per compared field. ac-1.1.0 (ADR-0017) adds: the
// cross-path rules (XPATH-*) get a criterion only when the plan registers a second path, and in a
// dual-path plan every other criterion counts the findings of both paths. Assessment is the same
// in both versions.
const CriteriaVersion = "ac-1.1.0"

// ReleasedCriteriaVersions lists the criteria versions this verifier can assess, oldest first.
var ReleasedCriteriaVersions = []string{"ac-1.0.0", CriteriaVersion}

// CriteriaOptions are the plan properties the derivation depends on besides the ground truth,
// recipe and rule set.
type CriteriaOptions struct {
	// Baseline: the plan registers a raw-schema baseline (only then is STRUCT-001 assessed).
	Baseline bool
	// DualPath: the plan registers a second official path (only then are XPATH-* assessed).
	DualPath bool
}

// Criterion sources.
const (
	SourceRuleCatalogue      = "rule-catalogue"      // one criterion per rule of the catalogue
	SourceFixtureCatalogue   = "fixture-catalogue"   // one criterion per compared field of a kind
	SourceRequirementProfile = "requirement-profile" // threshold or requirement set by the customer profile
)

// Criterion statuses.
const (
	CriterionMet         = "met"
	CriterionNotMet      = "not-met"
	CriterionNotAssessed = "not-assessed"
)

// Assessment outcomes.
const (
	OutcomeAllMet      = "all-met"
	OutcomeNotAllMet   = "not-all-met"
	OutcomeNotAssessed = "not-assessed"
)

// PurposeBuiltNote is recorded with every criterion set: why a criterion may demand 100%.
const PurposeBuiltNote = "Criteria that demand 100% (at most 0 findings) are used only because the dataset is purpose-built " +
	"for evaluating the method, with known ground truth (FSR-G-218 §7.3.3: \"Acceptance criteria that demand 100 per cent in " +
	"anything other than a data set designed for evaluating a method should not be agreed to.\")."

// AssertionCriteria is the plan's set of per-assertion acceptance criteria.
type AssertionCriteria struct {
	// Version is the CriteriaVersion whose rules derived the criteria and assess them.
	Version string `json:"version"`
	// Profile identifies the customer requirement profile applied; absent when none.
	Profile *ProfileRef `json:"profile,omitempty"`
	// Note is PurposeBuiltNote.
	Note     string      `json:"note"`
	Criteria []Criterion `json:"criteria"`
}

// ProfileRef identifies a customer requirement profile by its ID and the SHA-256 of its
// canonical JSON.
type ProfileRef struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

// Criterion is one explicit acceptance criterion for one assertion.
type Criterion struct {
	// ID is stable for a given rule, kind and field: AC-<rule> or AC-FIELD-<kind>.<field>.
	ID string `json:"id"`
	// Assertion states what is asserted about the collection.
	Assertion string `json:"assertion"`
	// Rules are the catalogue rules whose findings are the non-conformities of this assertion.
	Rules []string `json:"rules"`
	Kind  string   `json:"kind,omitempty"`
	Field string   `json:"field,omitempty"`
	// Population is the number of objects the assertion covers, from the ground truth and recipe
	// at plan time (Unit says what they are); absent when the assertion is about anything the
	// collection returns, not about a pre-registered number of objects.
	Population *int   `json:"population,omitempty"`
	Unit       string `json:"unit,omitempty"`
	// MaxFindings is the largest number of findings of Rules, not covered by a documented known
	// limitation, with which the criterion is still met. 0 = 100% conformity.
	MaxFindings int `json:"maxFindings"`
	// Text is the criterion as one readable sentence.
	Text string `json:"criterion"`
	// PurposeBuilt marks a 100% criterion (MaxFindings 0), justified by the purpose-built dataset.
	PurposeBuilt bool `json:"purposeBuilt"`
	// Requirement is the customer's requirement reference from the profile; absent when none.
	Requirement string `json:"requirement,omitempty"`
	// Source says where the criterion and its threshold come from.
	Source string `json:"source"`
}

// CriteriaAssessment is the manifest's criterion-by-criterion assessment of compliance.
type CriteriaAssessment struct {
	Version string `json:"version"`
	// CriteriaSHA256 is SHA-256 of the canonical JSON of plan.assertionCriteria.
	CriteriaSHA256 string `json:"criteriaSha256"`
	// ResultHash is the manifest's resultHash: the results that were assessed.
	ResultHash string `json:"resultHash"`
	// Outcome is all-met, not-all-met or not-assessed (seed not proven intact).
	Outcome     string `json:"outcome"`
	Met         int    `json:"met"`
	NotMet      int    `json:"notMet"`
	NotAssessed int    `json:"notAssessed"`
	// Unassigned counts findings (other than transport) that fall under no criterion; always 0
	// for criteria derived by this version. A non-zero count makes the outcome not-all-met.
	Unassigned int               `json:"unassignedFindings"`
	Criteria   []CriterionResult `json:"criteria"`
}

// CriterionResult is the assessment of one criterion.
type CriterionResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// Findings are findings of the criterion's rules not covered by a documented known limitation.
	Findings int `json:"findings"`
	// Covered are findings of the criterion's rules reclassified as expected by a limitation.
	Covered int `json:"covered"`
}

// RequirementProfileSchema identifies a customer requirement profile document.
const RequirementProfileSchema = "https://evidencemesh.io/schemas/requirement-profile/v1"

// RequirementProfile is the customer's optional requirement profile: per criterion, the
// customer's requirement reference and, if the customer sets one, a different threshold.
type RequirementProfile struct {
	Schema    string               `json:"schema"`
	ProfileID string               `json:"profileId"`
	Criteria  []ProfileRequirement `json:"criteria"`
}

// ProfileRequirement applies to one criterion ID.
type ProfileRequirement struct {
	ID          string `json:"id"`
	Requirement string `json:"requirement,omitempty"`
	// MaxFindings, if set, replaces the derived threshold.
	MaxFindings *int `json:"maxFindings,omitempty"`
}

// ParseRequirementProfile decodes a requirement profile strictly.
func ParseRequirementProfile(b []byte) (*RequirementProfile, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var p RequirementProfile
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("evidence: requirement profile: %w", err)
	}
	if dec.More() {
		return nil, fmt.Errorf("evidence: requirement profile: trailing data")
	}
	if p.Schema != RequirementProfileSchema {
		return nil, fmt.Errorf("evidence: requirement profile: schema %q, want %q", p.Schema, RequirementProfileSchema)
	}
	if strings.TrimSpace(p.ProfileID) == "" {
		return nil, fmt.Errorf("evidence: requirement profile: profileId is empty")
	}
	seen := map[string]bool{}
	for _, r := range p.Criteria {
		if seen[r.ID] {
			return nil, fmt.Errorf("evidence: requirement profile: criterion %q listed twice", r.ID)
		}
		seen[r.ID] = true
		if r.MaxFindings != nil && *r.MaxFindings < 0 {
			return nil, fmt.Errorf("evidence: requirement profile: criterion %q: maxFindings is negative", r.ID)
		}
	}
	return &p, nil
}

// fieldRules are the rules whose findings concern one compared field of one kind; their findings
// belong to that field's criterion. Every other rule (except transport) has its own criterion.
var fieldRules = map[string]bool{
	"MEAN-001": true, "MEAN-004": true, "TIME-001": true, "TIME-002": true, "CAPT-001": true, "FIELD-001": true,
}

// crossPathRules compare the two paths of a dual-path run (rs-1.5.0); they have a criterion only
// when the plan registers a second path (ac-1.1.0).
var crossPathRules = map[string]bool{"XPATH-001": true, "XPATH-002": true}

// transportRule is not an assertion about the evidence: degraded transport makes a failing run
// INCONCLUSIVE under the verdict policy, but it is no non-conformity of the collected records.
const transportRule = "XPORT-001"

// DeriveCriteria derives the per-assertion acceptance criteria for a run of recipe r against the
// ground truth gt under the rule set rs. o says whether the plan registers a raw-schema baseline
// (only then is STRUCT-001 assessed) and a second path (only then are the cross-path rules
// assessed). profile is optional. The result depends only on its inputs.
func DeriveCriteria(gt *provider.GroundTruth, r provider.Recipe, rs reconcile.RuleSet, o CriteriaOptions, profile *RequirementProfile) (*AssertionCriteria, error) {
	sc := scopeOf(gt, r)
	ac := &AssertionCriteria{Version: CriteriaVersion, Note: PurposeBuiltNote, Criteria: []Criterion{}}
	for _, rule := range rs.Rules() {
		if rule.ID == transportRule || fieldRules[rule.ID] || (rule.ID == "STRUCT-001" && !o.Baseline) ||
			(crossPathRules[rule.ID] && !o.DualPath) {
			continue
		}
		c := Criterion{ID: "AC-" + rule.ID, Rules: []string{rule.ID}, Source: SourceRuleCatalogue,
			Assertion: fmt.Sprintf("No %q non-conformity (%s fires when %s).", rule.Name, rule.ID, lowerFirst(rule.FiresWhen))}
		switch rule.ID {
		case "COMP-001":
			c.Assertion = "Every expected item in scope is collected."
			c.Population, c.Unit = intp(sc.items), UnitItems
		case "COMP-004":
			c.Assertion = "Every expected child object (attachment, version, reaction) of a collected item is collected."
			c.Population, c.Unit = intp(sc.children), UnitChildren
		case "COMP-005", "COMP-006":
			c.Population, c.Unit = intp(sc.containers), UnitContainers
		case "XPATH-001":
			c.Assertion = "Both pre-registered official paths return the same expected items and child objects in scope."
			c.Population, c.Unit = intp(sc.items), UnitItems
		case "XPATH-002":
			c.Assertion = "Both pre-registered official paths return the same value for every compared field of the items they both return."
		}
		if o.DualPath && !crossPathRules[rule.ID] {
			c.Assertion += " (Checked on each of the two pre-registered paths.)"
		}
		ac.Criteria = append(ac.Criteria, c)
	}
	for _, fk := range sc.fieldKeys() {
		fc := sc.fields[fk]
		c := Criterion{ID: "AC-FIELD-" + fk.kind + "." + fk.field, Kind: fk.kind, Field: fk.field, Rules: fc.rules(),
			Population: intp(fc.values), Unit: UnitValues, Source: SourceFixtureCatalogue,
			Assertion: fmt.Sprintf("Field %q of every expected %s %s.", fk.field, fk.kind, fc.describe())}
		if o.DualPath {
			c.Assertion += " (Checked on each of the two pre-registered paths.)"
		}
		ac.Criteria = append(ac.Criteria, c)
	}
	if err := applyProfile(ac, profile); err != nil {
		return nil, err
	}
	for i := range ac.Criteria {
		ac.Criteria[i].PurposeBuilt = ac.Criteria[i].MaxFindings == 0
		ac.Criteria[i].Text = criterionText(ac.Criteria[i])
	}
	return ac, nil
}

func applyProfile(ac *AssertionCriteria, profile *RequirementProfile) error {
	if profile == nil {
		return nil
	}
	_, h, err := CanonicalSHA256(profile)
	if err != nil {
		return err
	}
	ac.Profile = &ProfileRef{ID: profile.ProfileID, SHA256: h}
	byID := map[string]int{}
	for i, c := range ac.Criteria {
		byID[c.ID] = i
	}
	for _, req := range profile.Criteria {
		i, ok := byID[req.ID]
		if !ok {
			return fmt.Errorf("evidence: requirement profile %q names criterion %q, which this plan does not have", profile.ProfileID, req.ID)
		}
		c := &ac.Criteria[i]
		c.Requirement = req.Requirement
		if req.MaxFindings != nil {
			c.MaxFindings = *req.MaxFindings
			c.Source = SourceRequirementProfile
		}
	}
	return nil
}

// criterionText is the criterion as one sentence: the assertion and its threshold.
func criterionText(c Criterion) string {
	var b strings.Builder
	b.WriteString(c.Assertion)
	rules := strings.Join(c.Rules, " or ")
	if c.MaxFindings == 0 {
		fmt.Fprintf(&b, " Met when there is no %s finding outside documented known limitations", rules)
	} else {
		fmt.Fprintf(&b, " Met when there are at most %d %s finding%s outside documented known limitations", c.MaxFindings, rules, pluralS(c.MaxFindings))
	}
	if c.Population != nil {
		n, unit := *c.Population, c.Unit
		if n == 1 {
			unit = singularUnit[unit]
		}
		if c.MaxFindings == 0 {
			fmt.Fprintf(&b, " (100%% of %d %s)", n, unit)
		} else {
			fmt.Fprintf(&b, " (of %d %s)", n, unit)
		}
	}
	b.WriteString(".")
	return b.String()
}

// Population units and their singular forms.
const (
	UnitItems      = "expected items"
	UnitChildren   = "expected child objects"
	UnitContainers = "containers in scope"
	UnitValues     = "compared values"
)

var singularUnit = map[string]string{
	UnitItems: "expected item", UnitChildren: "expected child object", UnitContainers: "container in scope", UnitValues: "compared value",
}

func intp(n int) *int { return &n }

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + strings.TrimSuffix(s[1:], ".")
}

// fieldKey names one compared field of one kind.
type fieldKey struct{ kind, field string }

// fieldCount is what the plan knows about one compared field: how many values will be compared
// and under which modes.
type fieldCount struct {
	spec   model.FieldSpec
	child  bool
	values int
	modes  map[model.ExpectMode]bool
}

// rules lists the field rules that can report a non-conformity of this field, sorted.
func (fc *fieldCount) rules() []string {
	set := map[string]bool{"FIELD-001": true}
	if fc.child {
		if fc.spec.Name == "sha256" || fc.spec.Name == "size" {
			set["MEAN-004"] = true
		} else {
			set["MEAN-001"] = true
		}
	}
	for m := range fc.modes {
		switch {
		case fc.child || m == model.Presence:
		case fc.spec.Type == model.Time && m == model.Captured:
			set["CAPT-001"], set["TIME-002"] = true, true
		case fc.spec.Type == model.Time && (m == model.Tolerance || m == model.Exact):
			// MEAN-001 when a value is not a valid timestamp.
			set["MEAN-001"], set["TIME-001"], set["TIME-002"] = true, true, true
		case m == model.Captured:
			set["CAPT-001"] = true
		default:
			set["MEAN-001"] = true
		}
	}
	out := make([]string, 0, len(set))
	for r := range set {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// describe says how the field is compared, from its catalogue declaration.
func (fc *fieldCount) describe() string {
	if fc.child {
		return "child object is collected equal to ground truth"
	}
	modes := make([]string, 0, len(fc.modes))
	for m := range fc.modes {
		modes = append(modes, string(m))
	}
	sort.Strings(modes)
	parts := make([]string, 0, len(modes))
	for _, m := range modes {
		parts = append(parts, modeText(fc.spec, model.ExpectMode(m)))
	}
	return "is collected " + strings.Join(parts, "; or, where the fixture declares it for an item, ")
}

func modeText(fs model.FieldSpec, m model.ExpectMode) string {
	switch m {
	case model.Presence:
		return "with a value (present and not empty)"
	case model.Captured:
		return "equal to the value captured when it was seeded"
	case model.Normalized:
		return fmt.Sprintf("equal to ground truth after %s normalisation", fs.Normalizer)
	case model.Tolerance:
		if fs.Type == model.Time && fs.ToleranceSeconds > 0 {
			return fmt.Sprintf("within ±%d s of ground truth, without loss of timestamp precision", fs.ToleranceSeconds)
		}
		if fs.Type == model.Time {
			return "equal to ground truth (tolerance 0 s), without loss of timestamp precision"
		}
		return "equal to ground truth"
	}
	if fs.Type == model.Time {
		return "equal to ground truth, without loss of timestamp precision"
	}
	return "equal to ground truth"
}

// scope is what the plan knows about the objects a run is expected to collect.
type scope struct {
	items, children, containers int
	fields                      map[fieldKey]*fieldCount
	order                       []fieldKey
}

func (s *scope) fieldKeys() []fieldKey { return s.order }

// scopeOf counts, from the ground truth and the recipe, the items the run is expected to return
// (in a container in scope; deleted ones only when they are visible and requested), their child
// objects, the containers in scope and the values of each compared field. The rules are those of
// the reconciliation engine (an item in scope and expected present; a field compared unless its
// mode is ignore, and, except for presence, only when the fixture sets it).
func scopeOf(gt *provider.GroundTruth, r provider.Recipe) *scope {
	inScope := func(container string) bool {
		if len(r.Containers) == 0 {
			return true
		}
		for _, c := range r.Containers {
			if c == container {
				return true
			}
		}
		return false
	}
	s := &scope{fields: map[fieldKey]*fieldCount{}}
	containers := map[string]bool{}
	for c := range gt.ContainerIDs {
		if inScope(c) {
			containers[c] = true
		}
	}
	add := func(kind string, spec model.FieldSpec, child bool, mode model.ExpectMode) {
		k := fieldKey{kind, spec.Name}
		fc := s.fields[k]
		if fc == nil {
			fc = &fieldCount{spec: spec, child: child, modes: map[model.ExpectMode]bool{}}
			s.fields[k] = fc
		}
		fc.values++
		fc.modes[mode] = true
	}
	for _, it := range gt.Items {
		if !inScope(it.Container) {
			continue
		}
		if it.Container != "" {
			containers[it.Container] = true
		}
		spec := gt.Cat[it.Kind]
		if it.Deleted && (!spec.Observability.DeletedVisible || !r.IncludeDeleted) {
			continue
		}
		s.items++
		for _, fs := range spec.Fields {
			mode := fs.Mode
			if m, ok := it.Expect[fs.Name]; ok {
				mode = m
			}
			if mode == model.Ignore {
				continue
			}
			if _, set := it.Fields[fs.Name]; mode == model.Presence || set {
				add(it.Kind, fs, false, mode)
			}
		}
		for _, c := range it.Children {
			s.children++
			for _, fs := range gt.Cat[c.Kind].Fields {
				if _, set := c.Fields[fs.Name]; set && fs.Mode != model.Ignore {
					add(c.Kind, fs, true, fs.Mode)
				}
			}
		}
	}
	s.containers = len(containers)
	for k := range s.fields {
		s.order = append(s.order, k)
	}
	// Kinds in name order; fields in the catalogue's declaration order within a kind.
	sort.Slice(s.order, func(i, j int) bool {
		a, b := s.order[i], s.order[j]
		if a.kind != b.kind {
			return a.kind < b.kind
		}
		return fieldIndex(gt.Cat[a.kind], a.field) < fieldIndex(gt.Cat[b.kind], b.field)
	})
	return s
}

func fieldIndex(k model.KindSpec, name string) int {
	for i, f := range k.Fields {
		if f.Name == name {
			return i
		}
	}
	return len(k.Fields)
}

// CriterionOf returns the ID of the criterion a finding falls under ("" for transport findings,
// which are no assertion about the evidence, and for a finding no criterion covers). gt resolves
// the kind of the item or child object a field finding is about.
func CriterionOf(ac *AssertionCriteria, gt *provider.GroundTruth, f reconcile.Finding) string {
	if ac == nil || f.Rule == transportRule {
		return ""
	}
	want := "AC-" + f.Rule
	if fieldRules[f.Rule] {
		want = "AC-FIELD-" + kindOf(gt, f) + "." + f.Field
	}
	for _, c := range ac.Criteria {
		if c.ID == want && contains(c.Rules, f.Rule) {
			return c.ID
		}
	}
	return ""
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// kindOf returns the kind of the item (or child object) a finding is about, from the ground truth.
func kindOf(gt *provider.GroundTruth, f reconcile.Finding) string {
	for _, it := range gt.Items {
		if it.Key != f.Key || f.Key == "" {
			continue
		}
		if f.ChildKey == "" {
			return it.Kind
		}
		for _, c := range it.Children {
			if c.Key == f.ChildKey {
				return c.Kind
			}
		}
	}
	return ""
}

// AssessCriteria assesses every pre-registered criterion against the results res, which carry the
// hash resultHash, with the explicit rules of CriteriaVersion:
//
//   - verdict SEED_INCOMPLETE: every criterion is not-assessed (the ground truth is not proven
//     intact, so there is nothing to compare against);
//   - otherwise a criterion is met when the number of findings that fall under it (CriterionOf)
//     and are not covered by a documented known limitation is at most its maxFindings, and not-met
//     otherwise.
//
// The outcome is all-met when every criterion is met and no finding falls under no criterion.
func AssessCriteria(ac *AssertionCriteria, res *reconcile.Result, resultHash string, gt *provider.GroundTruth) (*CriteriaAssessment, error) {
	if ac == nil {
		return nil, nil
	}
	if !knownCriteriaVersion(ac.Version) {
		return nil, fmt.Errorf("evidence: acceptance criteria version %q is not known to this build (knows %s)",
			ac.Version, strings.Join(ReleasedCriteriaVersions, ", "))
	}
	_, h, err := CanonicalSHA256(ac)
	if err != nil {
		return nil, err
	}
	a := &CriteriaAssessment{Version: ac.Version, CriteriaSHA256: h, ResultHash: resultHash, Criteria: []CriterionResult{}}
	open, covered := map[string]int{}, map[string]int{}
	for _, f := range res.Findings {
		if f.Rule == transportRule {
			continue
		}
		id := CriterionOf(ac, gt, f)
		switch {
		case id == "":
			a.Unassigned++
		case f.Class == reconcile.Expected:
			covered[id]++
		default:
			open[id]++
		}
	}
	notAssessed := res.Verdict == reconcile.SeedIncomplete
	for _, c := range ac.Criteria {
		cr := CriterionResult{ID: c.ID, Findings: open[c.ID], Covered: covered[c.ID]}
		switch {
		case notAssessed:
			cr.Status = CriterionNotAssessed
			a.NotAssessed++
		case cr.Findings <= c.MaxFindings:
			cr.Status = CriterionMet
			a.Met++
		default:
			cr.Status = CriterionNotMet
			a.NotMet++
		}
		a.Criteria = append(a.Criteria, cr)
	}
	switch {
	case notAssessed:
		a.Outcome = OutcomeNotAssessed
	case a.NotMet == 0 && a.Unassigned == 0:
		a.Outcome = OutcomeAllMet
	default:
		a.Outcome = OutcomeNotAllMet
	}
	return a, nil
}

func knownCriteriaVersion(v string) bool {
	for _, k := range ReleasedCriteriaVersions {
		if k == v {
			return true
		}
	}
	return false
}

// criteriaProblems lists what makes a pre-registered criteria set unusable under rule set rs:
// an unknown version, a missing note, duplicate or empty IDs, a rule the rule set does not have,
// or a negative threshold. Empty when well formed.
func criteriaProblems(ac *AssertionCriteria, rs reconcile.RuleSet) []string {
	var out []string
	if !knownCriteriaVersion(ac.Version) {
		out = append(out, fmt.Sprintf("criteria version %q is not known to this verifier (knows %s)", ac.Version, strings.Join(ReleasedCriteriaVersions, ", ")))
	}
	if ac.Note != PurposeBuiltNote {
		out = append(out, "criteria note is not the purpose-built dataset note")
	}
	seen := map[string]bool{}
	for _, c := range ac.Criteria {
		switch {
		case c.ID == "" || seen[c.ID]:
			out = append(out, fmt.Sprintf("criterion ID %q is empty or repeated", c.ID))
		case len(c.Rules) == 0:
			out = append(out, fmt.Sprintf("criterion %s names no rule", c.ID))
		case (c.Population == nil) != (c.Unit == ""):
			out = append(out, fmt.Sprintf("criterion %s: population and unit must be given together", c.ID))
		case c.MaxFindings < 0:
			out = append(out, fmt.Sprintf("criterion %s has a negative threshold", c.ID))
		case c.PurposeBuilt != (c.MaxFindings == 0):
			out = append(out, fmt.Sprintf("criterion %s: purposeBuilt does not match its threshold", c.ID))
		}
		seen[c.ID] = true
		for _, r := range c.Rules {
			if _, ok := rs.Rule(r); !ok {
				out = append(out, fmt.Sprintf("criterion %s names rule %s, which %s does not have", c.ID, r, rs.ID))
			}
		}
	}
	return out
}

// checkCriteria is check V20: the assessment in the manifest is exactly the one the explicit rules
// give for the pre-registered criteria and the recomputed results.
func checkCriteria(plan *Plan, man *Manifest, rs reconcile.RuleSet, res *reconcile.Result, gt *provider.GroundTruth) (bool, string) {
	switch {
	case plan.AssertionCriteria == nil && man.CriteriaAssessment == nil:
		return true, "not applicable: the plan pre-registers no per-assertion acceptance criteria (packs sealed before " + CriteriaVersion + ")"
	case plan.AssertionCriteria == nil:
		return false, "the manifest carries a criteria assessment, but the plan pre-registers no criteria"
	case man.CriteriaAssessment == nil:
		return false, "the plan pre-registers acceptance criteria, but the manifest carries no assessment"
	}
	p := criteriaProblems(plan.AssertionCriteria, rs)
	for _, c := range plan.AssertionCriteria.Criteria {
		for _, r := range c.Rules {
			if crossPathRules[r] && (plan.PathB == nil || plan.AssertionCriteria.Version == "ac-1.0.0") {
				p = append(p, fmt.Sprintf("criterion %s names cross-path rule %s, but the plan registers no second path under %s criteria", c.ID, r, plan.AssertionCriteria.Version))
			}
		}
	}
	if len(p) > 0 {
		return false, strings.Join(p, "; ")
	}
	want, err := AssessCriteria(plan.AssertionCriteria, res, man.ResultHash, gt)
	if err != nil {
		return false, err.Error()
	}
	wb, err1 := canon.Marshal(want)
	gb, err2 := canon.Marshal(man.CriteriaAssessment)
	if err1 != nil || err2 != nil {
		return false, "assessment cannot be canonicalised"
	}
	if !bytes.Equal(wb, gb) {
		return false, fmt.Sprintf("recorded assessment differs from the recomputed one: recomputed %s (%d met, %d not met, %d not assessed), recorded %s (%d met, %d not met, %d not assessed)",
			want.Outcome, want.Met, want.NotMet, want.NotAssessed,
			man.CriteriaAssessment.Outcome, man.CriteriaAssessment.Met, man.CriteriaAssessment.NotMet, man.CriteriaAssessment.NotAssessed)
	}
	return true, fmt.Sprintf("%s: %d criteria pre-registered; recomputed %s (%d met, %d not met, %d not assessed)",
		want.Version, len(plan.AssertionCriteria.Criteria), want.Outcome, want.Met, want.NotMet, want.NotAssessed)
}

// Summary states the assessment in one sentence, for terminals and reports.
// It does not name the criteria version; callers that need it add it.
func (a *CriteriaAssessment) Summary() string {
	n := len(a.Criteria)
	switch a.Outcome {
	case OutcomeAllMet:
		return fmt.Sprintf("All %d pre-registered criteria met.", n)
	case OutcomeNotAssessed:
		return fmt.Sprintf("None of the %d pre-registered criteria assessed, because the seeded ground truth is not proven intact (SEED_INCOMPLETE).", n)
	}
	var ids []string
	for _, c := range a.Criteria {
		if c.Status == CriterionNotMet {
			ids = append(ids, c.ID)
		}
	}
	s := fmt.Sprintf("%d of %d pre-registered criteria not met", a.NotMet, n)
	if len(ids) > 0 {
		s += " (" + strings.Join(ids, ", ") + ")"
	}
	if a.Unassigned > 0 {
		s += fmt.Sprintf("; %d finding(s) fall under no criterion", a.Unassigned)
	}
	return s + "."
}
