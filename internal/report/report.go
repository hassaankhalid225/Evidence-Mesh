package report

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

//go:embed templates/*.tmpl
var templates embed.FS

// KindCount is the number of expected items of one kind.
type KindCount struct {
	Kind  string
	Count int
}

// CategoryRow lists the rules covering one error category.
type CategoryRow struct {
	Category string
	Rules    []string
}

// Data is everything the report template shows. It is built only from a pack that verified.
type Data struct {
	GeneratedAt  string
	Plan         evidence.Plan
	Manifest     evidence.Manifest
	Verify       *evidence.Report
	Kinds        []KindCount
	Children     int
	Categories   []CategoryRow
	Findings     []reconcile.Finding
	Limited      []reconcile.Finding // findings reclassified as documented limitations
	Rules        map[string]reconcile.Rule
	Warnings     []string
	ApplyTo      []string
	DoesNotApply []string
	PlanTime     string
	ManifestTime string
	VerdictClass string
	// Seed is the seed verification line (empty when none was performed); SeedIssues lists the
	// seeded items not proven present as planted.
	Seed          string
	SeedIssues    []string
	FailedChecks  int
	RuleSetPinned bool
	// Scopes is the scope manifest table (PRD FR-SEED-04), one row per role; empty when the pack
	// records no scope manifest. ScopeNote names the manifest and how grants were observed.
	Scopes    []ScopeRow
	ScopeNote string
	// Per-assertion acceptance criteria (PRD FR-EVD-03): the plan's criteria with the manifest's
	// assessment; empty for a pack sealed before criteria existed.
	Criteria        []CriterionRow
	CriteriaSummary string // one sentence (CriteriaAssessment.Summary), or NoCriteriaText
	CriteriaMet     string // "23 / 23", or "–" when none are pre-registered
	CriteriaProfile string
	// BuildRows and TSARows show the build that sealed the run and the time-stamp authority seen
	// in plan.tsr (PRD FR-EVD-04; fingerprint components build, dependencies and tsa, check V16);
	// empty when the pack records none.
	BuildRows []ConfigRow
	TSARows   []ConfigRow
	// Paths and CrossPath show a dual official-path run (ADR-0017, PRD FR-REC-05): each path's
	// result against the ground truth, and one sentence on the comparison of the two paths. Empty
	// for a single-path run.
	Paths     []PathRow
	CrossPath string
}

// PathRow is one path of a dual-path run (reconcile.PathResult) with its findings outside
// documented known limitations.
type PathRow struct {
	Path, Recipe, Method, Verdict, VerdictClass    string
	Expected, Collected, Matched, Fields, Findings int
}

// pathRows returns the per-path rows and the cross-path sentence of a dual-path result.
func pathRows(r *reconcile.Result) ([]PathRow, string) {
	if len(r.Paths) == 0 || r.CrossPath == nil {
		return nil, ""
	}
	open := map[string]int{}
	for _, f := range r.Findings {
		if f.Class != reconcile.Expected {
			open[f.Path]++
		}
	}
	rows := make([]PathRow, 0, len(r.Paths))
	for _, p := range r.Paths {
		rows = append(rows, PathRow{Path: p.Path, Recipe: p.Recipe, Method: p.Method, Verdict: string(p.Verdict),
			VerdictClass: strings.ToLower(string(p.Verdict)), Expected: p.Stats.ExpectedItems, Collected: p.Stats.CollectedItems,
			Matched: p.Stats.MatchedItems, Fields: p.Stats.FieldsCompared, Findings: open[p.Path]})
	}
	x := r.CrossPath
	return rows, fmt.Sprintf("Paths compared (rules XPATH-001 and XPATH-002): %s returned by both paths, %d only by path A, %d only by path B; "+
		"%s compared between the paths; %s outside documented limitations. Cross-path result: %s.",
		fmt.Sprintf("%d of %s", x.InBoth, plural(x.ItemsCompared, "item in scope")), x.OnlyA, x.OnlyB,
		plural(x.ValuesCompared, "field value"), plural(x.Disagreements, "disagreement"), x.Verdict)
}

// pathTag names the path a finding is about in a dual-path run: "path A", "path B", or "both
// paths" for a cross-path finding (XPATH-*); empty in a single-path run.
func pathTag(f reconcile.Finding) string {
	switch {
	case f.Path != "":
		return "path " + f.Path
	case strings.HasPrefix(f.Rule, "XPATH-"):
		return "both paths"
	}
	return ""
}

// ConfigRow is one labelled line of the configuration section; Mono marks a hash or identifier.
type ConfigRow struct {
	Key, Value string
	Mono       bool
}

// buildRows renders the pack's build record (nil: none).
func buildRows(b *evidence.BuildRecord) []ConfigRow {
	if b == nil {
		return nil
	}
	exe := ConfigRow{Key: "Build: executable SHA-256", Value: b.ExecutableSHA256, Mono: true}
	if b.ExecutableSHA256 == "" {
		exe = ConfigRow{Key: "Build: executable SHA-256", Value: "not recorded (" + b.ExecutableNote + ")"}
	}
	settings := make([]string, len(b.Settings))
	for i, x := range b.Settings {
		settings[i] = x.Key + "=" + x.Value
	}
	deps := make([]string, len(b.Dependencies))
	for i, d := range b.Dependencies {
		deps[i] = d.String()
	}
	return []ConfigRow{
		{Key: "Build", Value: fmt.Sprintf("%s, module %s %s, %s", b.Path, b.Module.Path, b.Module.Version, b.GoVersion)},
		exe,
		{Key: "Build settings", Value: orText(strings.Join(settings, ", "), "none recorded"), Mono: true},
		{Key: "Dependency modules", Value: orText(strings.Join(deps, ", "), "none"), Mono: true},
	}
}

// tsaRows renders the pack's TSA identity (nil: none).
func tsaRows(t *evidence.TSAIdentity) []ConfigRow {
	if t == nil {
		return nil
	}
	return []ConfigRow{
		{Key: "Time-stamp authority", Value: t.Name},
		{Key: "TSA certificate", Value: fmt.Sprintf("%s, issued by %s, serial %s", t.Subject, t.Issuer, t.Serial)},
		{Key: "TSA certificate SHA-256", Value: t.CertSHA256, Mono: true},
		{Key: "TSA policy", Value: t.Policy, Mono: true},
	}
}

// ScopeRow is one role of the scope manifest table.
type ScopeRow struct {
	Role, Identity, Declared, Granted string
	// Excess is "SCOPE_EXCESS: a, b" when the role was granted more than it declares, else "".
	Excess string
}

// scopeRows renders the pack's scope record (nil: none).
func scopeRows(r *evidence.ScopeRecord) ([]ScopeRow, string) {
	if r == nil {
		return nil, ""
	}
	granted := map[provider.Role]provider.GrantedScopes{}
	for _, g := range r.Granted {
		granted[g.Role] = g
	}
	excess := map[provider.Role][]string{}
	for _, w := range r.Warnings {
		excess[w.Role] = w.Scopes
	}
	var rows []ScopeRow
	for _, rs := range r.Manifest.Roles {
		row := ScopeRow{Role: string(rs.Role), Identity: orText(rs.Identity, "none"),
			Declared: orText(strings.Join(r.Manifest.Declared(rs.Role), ", "), "none ("+rs.Note+")"), Granted: "not observed"}
		if g, ok := granted[rs.Role]; ok {
			row.Granted = orText(strings.Join(g.Scopes, ", "), "none") + " (" + g.Source + ")"
		}
		if x := excess[rs.Role]; len(x) > 0 {
			row.Excess = provider.ScopeExcess + ": " + strings.Join(x, ", ")
		}
		rows = append(rows, row)
	}
	return rows, fmt.Sprintf("Scope manifest %s. Granted scopes observed from: %s. %s is a configuration warning: "+
		"findings and the verdict do not depend on it.", r.Manifest.Version, r.Manifest.Observation, provider.ScopeExcess)
}

// ErrNotVerified is returned when a report is requested for a pack that does not verify.
var ErrNotVerified = errors.New("report: the pack does not verify; a report is only produced for a verified pack")

// Build verifies the pack and assembles report data.
func Build(packDir string, opts evidence.VerifyOptions, now time.Time) (*Data, error) {
	rep := evidence.Verify(packDir, opts)
	if !rep.OK || rep.Manifest == nil {
		return nil, fmt.Errorf("%w:\n%s", ErrNotVerified, rep.Text())
	}
	var plan evidence.Plan
	if err := readJSON(filepath.Join(packDir, evidence.FilePlan), &plan); err != nil {
		return nil, err
	}
	var gt provider.GroundTruth
	if err := readJSON(filepath.Join(packDir, evidence.FileGroundTruth), &gt); err != nil {
		return nil, err
	}
	// The pack verified (V10), so its rule set is a released one: describe its findings with that
	// rule set's catalogue, not with this build's newest one.
	rs, err := reconcile.LookupRuleSet(plan.RuleSet)
	if err != nil {
		return nil, err
	}
	d := &Data{
		GeneratedAt: now.UTC().Format(time.RFC3339), Plan: plan, Manifest: *rep.Manifest, Verify: rep,
		PlanTime: rep.PlanTime.UTC().Format(time.RFC3339), ManifestTime: rep.ManifestTime.UTC().Format(time.RFC3339),
		Rules: map[string]reconcile.Rule{}, RuleSetPinned: plan.RuleSet == reconcile.RuleSetVersion,
	}
	d.Kinds, d.Children = kindCounts(gt.Items)
	cats := map[string][]string{}
	for _, r := range rs.Rules() {
		d.Rules[r.ID] = r
		if r.Category != reconcile.NotAnError {
			cats[string(r.Category)] = append(cats[string(r.Category)], r.ID)
		}
	}
	for c, ids := range cats {
		d.Categories = append(d.Categories, CategoryRow{c, ids})
	}
	sort.Slice(d.Categories, func(i, j int) bool { return d.Categories[i].Category < d.Categories[j].Category })
	for _, f := range rep.Manifest.Results.Findings {
		if f.Class == reconcile.Expected {
			d.Limited = append(d.Limited, f)
		} else {
			d.Findings = append(d.Findings, f)
		}
	}
	for _, c := range rep.Checks {
		if c.Warning {
			d.Warnings = append(d.Warnings, c.ID+" "+c.Title+": "+c.Detail)
		}
	}
	d.VerdictClass = strings.ToLower(string(rep.Manifest.Results.Verdict))
	d.Seed, d.SeedIssues = seedLines(rep.Manifest.Results.SeedCheck)
	d.ApplyTo = appliesTo(&plan, len(gt.Items), d.Children,
		"The configuration recorded in section B, during the period between the two RFC 3161 time-stamps.")
	d.DoesNotApply = doesNotCover()
	d.Scopes, d.ScopeNote = scopeRows(rep.Manifest.Configuration.Scopes)
	d.BuildRows, d.TSARows = buildRows(rep.Manifest.Configuration.Build), tsaRows(rep.Manifest.Configuration.TSAIdentity)
	d.Criteria = criteriaRows(&plan, rep.Manifest, &gt)
	d.CriteriaSummary, d.CriteriaMet = NoCriteriaText, "–"
	if a := rep.Manifest.CriteriaAssessment; a != nil {
		d.CriteriaSummary = a.Summary()
		d.CriteriaMet = fmt.Sprintf("%d / %d", a.Met, len(a.Criteria))
	}
	d.CriteriaProfile = profileText(plan.AssertionCriteria)
	d.Paths, d.CrossPath = pathRows(&rep.Manifest.Results)
	if b := plan.PathB; b != nil {
		d.ApplyTo = append(d.ApplyTo, fmt.Sprintf("A second official path of the same containers, recipe %q (method %q), "+
			"reconciled against the same ground truth and compared with the first (dual-path run).", b.Name, b.Method))
	}
	return d, nil
}

// kindCounts counts expected objects (items and their children) by kind, sorted by kind, and
// returns the number of child objects.
func kindCounts(items []model.Item) ([]KindCount, int) {
	kinds := map[string]int{}
	children := 0
	for _, it := range items {
		kinds[it.Kind]++
		children += len(it.Children)
		for _, c := range it.Children {
			kinds[c.Kind]++
		}
	}
	out := make([]KindCount, 0, len(kinds))
	for k, n := range kinds {
		out = append(out, KindCount{k, n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out, children
}

// appliesTo is the "this result applies to" statement for one pre-registered plan, shared by the
// run report and the period report. configuration says where the configuration is recorded.
func appliesTo(plan *evidence.Plan, items, children int, configuration string) []string {
	return []string{
		fmt.Sprintf("Provider %q, evidence type %q, collected with recipe %q (method %q, page size %d).",
			plan.Provider, plan.EvidenceType, plan.Recipe.Name, plan.Recipe.Method, plan.Recipe.PageSize),
		configuration,
		fmt.Sprintf("The %s and %s of fixture %s@%s, compared field by field as declared in the fixture.",
			plural(items, "expected item"), plural(children, "child object"), plan.Fixture.Name, plan.Fixture.Version),
	}
}

// doesNotCover is the "this result does not cover" statement, shared by the run report and the
// period report.
func doesNotCover() []string {
	return []string{
		"Evidence types, fields or lifecycle events that the fixture does not declare.",
		"Other configurations (API version, licence tier, tenant policy, collector version) or other dates.",
		"Data volumes, data ages or tenant-specific settings beyond those of the synthetic test tenant.",
		"Any judgement that a method is fit for a particular case. That judgement belongs to the recipient's own validation or verification.",
	}
}

// seedLines describes a seed check for the report: one summary line and one line per issue.
func seedLines(sc *reconcile.SeedCheck) (string, []string) {
	if sc == nil {
		return "", nil
	}
	line := fmt.Sprintf("Seed verification (%s): %d of %d seeded items read back by their recorded provider ID as planted.",
		orText(sc.Method, "pre-registered, no read-back recorded"), sc.Verified, sc.Items)
	if n := len(sc.NotObservable); n > 0 {
		line += fmt.Sprintf(" Not required: %s, deleted, of a kind whose deleted items the provider does not show.",
			plural(n, "seeded item"))
	}
	if !sc.Complete() {
		line += " The ground truth is not proven intact, so this run gives no PASS or FAIL (SEED_INCOMPLETE)."
	}
	var issues []string
	for _, x := range sc.Missing {
		issues = append(issues, fmt.Sprintf("%s (provider ID %s): %s", x.Key, orText(x.ProviderID, "none"), x.Explanation))
	}
	for _, x := range sc.Mismatched {
		issues = append(issues, fmt.Sprintf("%s (provider ID %s): %s expected %q, read back %q.", x.Key, x.ProviderID, x.Field, x.Expected, x.Observed))
	}
	return line, issues
}

func orText(s, alt string) string {
	if s == "" {
		return alt
	}
	return s
}

func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// RenderHTML renders the report and refuses output that breaks the wording rules.
func RenderHTML(d *Data) ([]byte, error) {
	t, err := template.New("report.html.tmpl").Funcs(template.FuncMap{
		"join":     strings.Join,
		"lower":    strings.ToLower,
		"short":    func(s string) string { return shorten(s, 16) },
		"subject":  subject,
		"pathTag":  pathTag,
		"category": category,
		"evidence": evidenceLinks,
		"status":   StatusLabel,
		"purpose":  func() string { return evidence.PurposeBuiltNote },
	}).ParseFS(templates, "templates/report.html.tmpl", "templates/style.tmpl")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, d); err != nil {
		return nil, err
	}
	if v := LintHTML(buf.String()); len(v) > 0 {
		return nil, fmt.Errorf("report: wording rules violated (FR-EVD-12): %q in %q", v[0].Term, v[0].Sentence)
	}
	return buf.Bytes(), nil
}

// shorten cuts s to n bytes followed by an ellipsis (used for hex digests).
func shorten(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// subject names what a finding is about: container / key / child key / field.
func subject(f reconcile.Finding) string {
	parts := []string{}
	for _, p := range []string{f.Container, f.Key, f.ChildKey, f.Field} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " / ")
}

// category is the finding's error-taxonomy category; a finding recorded before findings carried
// their own falls back to its rule's.
func category(f reconcile.Finding) string {
	if f.Category != "" {
		return string(f.Category)
	}
	r, _ := reconcile.RuleByID(f.Rule)
	return string(r.Category)
}

// evidenceLinks names the evidence a finding links (PRD FR-ENG-06): the request rows of
// collection.json (by sequence number) and the raw capture (SHA-256, shortened), e.g.
// "requests 3, 4; capture 1a2b3c4d5e6f…". Long request lists show their first rows and a count.
func evidenceLinks(f reconcile.Finding) string {
	const maxRows = 6
	var parts []string
	if n := len(f.Requests); n > 0 {
		rows := make([]string, 0, maxRows)
		for i, s := range f.Requests {
			if i == maxRows {
				break
			}
			rows = append(rows, strconv.Itoa(s))
		}
		label := "request "
		if n > 1 {
			label = "requests "
		}
		r := label + strings.Join(rows, ", ")
		if n > maxRows {
			r += fmt.Sprintf(" … (%d in all)", n)
		}
		parts = append(parts, r)
	}
	if f.RawRef != "" {
		parts = append(parts, "capture "+shorten(f.RawRef, 12))
	}
	if len(parts) == 0 {
		return "none recorded"
	}
	return strings.Join(parts, "; ")
}

// utcDay shows an RFC 3339 UTC time as "2026-12-15 09:00:00 UTC".
func utcDay(s string) string {
	return strings.Replace(strings.TrimSuffix(s, "Z"), "T", " ", 1) + " UTC"
}

// ExecuteTemplate renders one of this package's HTML templates (templates/<name>, with the shared
// stylesheet) for data assembled by another package, such as the Change Event
// (internal/changeevent), so every page looks the same. It does not lint: the caller must apply
// LintHTML. (The Change Event lints a copy with third-party verbatim text removed, which this
// package cannot tell apart from its own wording.)
func ExecuteTemplate(name string, funcs template.FuncMap, data any) ([]byte, error) {
	t, err := template.New(name).Funcs(funcs).ParseFS(templates, "templates/"+name, "templates/style.tmpl")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
