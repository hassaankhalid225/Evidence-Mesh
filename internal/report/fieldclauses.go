package report

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// FieldClause tags one field of a run pack's signed documents (plan.json, manifest.json) with
// clause references (PRD FR-EVD-06: "Each pack field MUST carry tags from the clause map"). A
// field is tagged through the period-report section that presents it, so a field and its section
// can never carry different clauses; or it carries an explicit "none" with the reason.
type FieldClause struct {
	// Path is the JSON path: "plan.<field>" or "manifest.<field>[.<field>]".
	Path string `json:"path"`
	// Section is the ID of the PeriodSections entry whose clause tags apply; empty with None.
	Section string `json:"section,omitempty"`
	// None is the reason no clause applies; empty with Section.
	None string `json:"none,omitempty"`
}

// fieldClauses maps every top-level field of plan.json and manifest.json to the period-report
// section that presents it, or to an explicit none. A nested field carries its parent's tags
// unless it has an entry of its own (Clauses). TestFieldClausesCoverEveryField (reflection over
// evidence.Plan and evidence.Manifest) keeps the list complete as fields are added.
var fieldClauses = []FieldClause{
	{Path: "plan.schema", None: "format identifier of the document, not validation content"},
	{Path: "plan.planId", Section: "plans"},
	{Path: "plan.createdAt", Section: "plans"},
	{Path: "plan.provider", Section: "scope"},
	{Path: "plan.evidenceType", Section: "scope"},
	{Path: "plan.tenant", Section: "scope"},
	{Path: "plan.fixture", Section: "fixtures"},
	{Path: "plan.groundTruthRoot", Section: "fixtures"},
	{Path: "plan.groundTruthItems", Section: "fixtures"},
	{Path: "plan.groundTruthSha256", Section: "fixtures"},
	{Path: "plan.recipe", Section: "plans"},
	{Path: "plan.ruleSet", Section: "methodology"},
	{Path: "plan.ruleCatalogueHash", Section: "methodology"},
	{Path: "plan.limitations", Section: "limitations"},
	{Path: "plan.engineVersion", Section: "configuration"},
	{Path: "plan.acceptanceCriteria", Section: "plans"},
	{Path: "plan.baselineSchema", Section: "plans"},
	{Path: "plan.seedVerification", Section: "plans"},
	{Path: "plan.seedSettle", Section: "plans"},
	{Path: "plan.stabilityReRead", Section: "plans"},
	{Path: "plan.assertionCriteria", Section: "plans"},
	{Path: "plan.assertionCriteria.profile", Section: "requirements"},
	{Path: "plan.pathB", Section: "plans"},
	{Path: "plan.limitationsRegistry", Section: "limitations"},
	{Path: "plan.seedRecord", Section: "plans"},

	{Path: "manifest.schema", None: "format identifier of the document, not validation content"},
	{Path: "manifest.runId", Section: "runs"},
	{Path: "manifest.planPayloadSha256", Section: "integrity"},
	{Path: "manifest.provider", Section: "scope"},
	{Path: "manifest.evidenceType", Section: "scope"},
	{Path: "manifest.tenant", Section: "scope"},
	{Path: "manifest.fixture", Section: "fixtures"},
	{Path: "manifest.groundTruthRoot", Section: "fixtures"},
	{Path: "manifest.groundTruthSha256", Section: "fixtures"},
	{Path: "manifest.recipe", Section: "configuration"},
	{Path: "manifest.versions", Section: "configuration"},
	{Path: "manifest.versions.limitationsRegistry", Section: "limitations"},
	{Path: "manifest.configuration", Section: "configuration"},
	{Path: "manifest.configurationFingerprint", Section: "configuration"},
	{Path: "manifest.collectionStarted", Section: "runs"},
	{Path: "manifest.collectionEnded", Section: "runs"},
	{Path: "manifest.counts", Section: "runs"},
	{Path: "manifest.evidence", Section: "integrity"},
	{Path: "manifest.results", Section: "runs"},
	{Path: "manifest.resultHash", Section: "integrity"},
	{Path: "manifest.tsa", Section: "integrity"},
	{Path: "manifest.verification", Section: "integrity"},
	{Path: "manifest.wording", Section: "specification"},
	{Path: "manifest.criteriaAssessment", Section: "runs"},
	{Path: "manifest.pathB", Section: "runs"},
	{Path: "manifest.seedSettle", Section: "runs"},
	{Path: "manifest.countsByContainer", Section: "runs"},
	{Path: "manifest.drift", Section: "drift"},
	{Path: "manifest.planVersion", Section: "plans"},
}

// FieldClauses returns the clause tags of every field of plan.json and manifest.json, in path
// order: the explicit entries plus, for each nested field of a pack type, its nearest tagged
// ancestor's tags (FR-EVD-06). Each entry carries Section or None.
func FieldClauses() []FieldClause {
	byPath := map[string]FieldClause{}
	for _, f := range fieldClauses {
		byPath[f.Path] = f
	}
	var out []FieldClause
	for _, p := range PackFieldPaths() {
		f, ok := byPath[p]
		for q := p; !ok && strings.Contains(q, "."); {
			q = q[:strings.LastIndex(q, ".")]
			if f, ok = byPath[q]; ok {
				f.Path = p
			}
		}
		if ok {
			out = append(out, f)
		}
	}
	return out
}

// Clauses returns the clause tags of a field: its section's clauses, or ClauseNone and the reason.
func (f FieldClause) Clauses() []string {
	if f.None != "" {
		return []string{ClauseNone + f.None}
	}
	return periodSection(f.Section).Clauses
}

// PackFieldPaths lists the JSON paths of plan.json and manifest.json: every field of
// evidence.Plan and evidence.Manifest, and the fields of the evidence package's own types one
// level below (types of other packages, such as the recipe or the results, are one field each).
func PackFieldPaths() []string {
	var out []string
	pkg := reflect.TypeOf(evidence.Plan{}).PkgPath()
	var walk func(prefix string, t reflect.Type, depth int)
	walk = func(prefix string, t reflect.Type, depth int) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || t.PkgPath() != pkg || depth > 1 {
			return
		}
		for i := range t.NumField() {
			name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
			if name == "" || name == "-" {
				continue
			}
			out = append(out, prefix+"."+name)
			walk(prefix+"."+name, t.Field(i).Type, depth+1)
		}
	}
	walk("plan", reflect.TypeOf(evidence.Plan{}), 0)
	walk("manifest", reflect.TypeOf(evidence.Manifest{}), 0)
	sort.Strings(out)
	return out
}

// checkFieldClauses reports why the field clause map is incomplete or inconsistent: an entry with
// both or neither of Section and None, an unknown section, an entry for no field, or a top-level
// field without an entry of its own (nested fields may inherit).
func checkFieldClauses() error {
	paths := map[string]bool{}
	for _, p := range PackFieldPaths() {
		paths[p] = true
	}
	known := map[string]bool{}
	for _, s := range PeriodSections {
		known[s.ID] = true
	}
	var why []string
	seen := map[string]bool{}
	for _, f := range fieldClauses {
		switch {
		case (f.Section == "") == (f.None == ""):
			why = append(why, f.Path+": needs exactly one of a section or a none reason")
		case f.Section != "" && (!known[f.Section] || f.Section == "clausemap"):
			why = append(why, fmt.Sprintf("%s: unknown section %q", f.Path, f.Section))
		case !paths[f.Path]:
			why = append(why, f.Path+": not a field of plan.json or manifest.json")
		case seen[f.Path]:
			why = append(why, f.Path+": tagged twice")
		}
		seen[f.Path] = true
	}
	for _, p := range PackFieldPaths() {
		if strings.Count(p, ".") == 1 && !seen[p] {
			why = append(why, p+": top-level field without clause tags (PRD FR-EVD-06)")
		}
	}
	if len(why) > 0 {
		return fmt.Errorf("report: field clause map: %s", strings.Join(why, "; "))
	}
	return nil
}
