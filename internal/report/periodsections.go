package report

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/limits"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// The sections of the period Validation Evidence Report, in the order in which PRD FR-EVD-05
// lists the pack contents, each with its clause tags (FR-EVD-06). Every section is always
// rendered; an empty one says so explicitly. The HTML and PDF renderers take their headings and
// margin clause maps from this list, so the two cannot disagree.

// PeriodSection is one section of the period report.
type PeriodSection struct {
	Letter string
	ID     string
	Title  string
	// Clauses are the clause tags shown in the margin. An entry that starts with "none: " is an
	// explicit "no clause" with its reason (FR-EVD-06).
	Clauses []string
	// SuppliedBy says who supplies the section's content (PRD §9.7 clause map).
	SuppliedBy string
}

// Heading is the section heading, e.g. "I. Performance characteristics".
func (s PeriodSection) Heading() string { return s.Letter + ". " + s.Title }

// ClauseNone starts an explicit "no clause applies" tag.
const ClauseNone = "none: "

// MethodologyVersion is the version of docs/methodology/METHODOLOGY.md the reports refer to.
const MethodologyVersion = "v1"

// PeriodSections lists the period report's sections in order. Clause tags are quoted from
// docs/research/01-standards-validation.md ("What a validation record must contain").
var PeriodSections = []PeriodSection{
	{"A", "scope", "Scope and applicability",
		[]string{"FSR Code 24.12.2 a, m", "FSR-G-218 8.1.1 b", "SWGDE 18-Q-001 §6", "SWGDE 18-Q-001 5.1.2.4"}, "EvidenceMesh"},
	{"B", "requirements", "Customer requirement profile",
		[]string{"FSR Code 24.4.4–24.4.5", "FSR Code 24.12.2 b", "ISO/IEC 17025 7.2.2.4 b"}, "Customer only; never EvidenceMesh"},
	{"C", "specification", "Test specification: what these results can and cannot be used for",
		[]string{"FSR Code 24.5", "FSR Code 24.12.2 b", "SWGDE 18-Q-001 §6"}, "EvidenceMesh"},
	{"D", "plans", "Pre-registered test plans",
		[]string{"FSR Code 24.8.1", "FSR Code 24.9.1, 24.9.5", "FSR Code 24.12.2 e", "ISO/IEC 17025 7.2.2.4 a"},
		"EvidenceMesh (plans); customer (independent plan sign-off)"},
	{"E", "methodology", "Methodology reference and version",
		[]string{"ISO/IEC 17025 7.2.2.4 a", "SWGDE 18-Q-001 §6"}, "EvidenceMesh"},
	{"F", "fixtures", "Fixture summary: test data and expected results",
		[]string{"FSR Code 24.12.2 g, i", "ISO/IEC 17025 7.2.2.4 c", "SWGDE 18-Q-001 §6", "FSR-G-218 7.4.4, 7.4.6"}, "EvidenceMesh"},
	{"G", "configuration", "Configuration fingerprints",
		[]string{"FSR Code 24.12.2 c", "FSR Code 97.4.10", "ISO/IEC 17025 6.4.13 a", "SWGDE 18-Q-001 5.1.2.1"}, "EvidenceMesh"},
	{"H", "runs", "Results: every run and its verdict",
		[]string{"FSR Code 24.12.2 g, i", "ISO/IEC 17025 7.2.2.4 d", "SWGDE 18-Q-001 §6", "SWGDE 18-Q-001 5.1.2.4"}, "EvidenceMesh"},
	{"I", "performance", "Performance characteristics",
		[]string{"ISO/IEC 17025 7.2.2.4 c", "FSR Code 24.12.2 i"}, "EvidenceMesh"},
	{"J", "drift", "Drift: provider behaviour changes detected",
		[]string{"SWGDE 18-Q-001 5.1.2.4", "FSR Code 24.12.2 g"}, "EvidenceMesh"},
	{"K", "anomalies", "Anomalies: flaky signatures, INCONCLUSIVE runs and gaps",
		[]string{"SWGDE 18-Q-001 §6", "FSR Code 24.12.2 j"}, "EvidenceMesh"},
	{"L", "limitations", "Limitations",
		[]string{"FSR Code 24.12.2 j", "FSR Code 97.4.14 f", "SWGDE 18-Q-001 §6", "FSR-G-218 5.1.4"}, "EvidenceMesh"},
	{"M", "references", "References",
		[]string{"FSR Code 24.12.2 k", "SWGDE 18-Q-001 §6"}, "EvidenceMesh"},
	{"N", "personnel", "Personnel and roles",
		[]string{"FSR Code 24.12.2 d", "SWGDE 18-Q-001 §6"}, "EvidenceMesh (system roles); customer (reviewers)"},
	{"O", "integrity", "Signed manifests, time-stamps and raw-data access",
		[]string{"FSR Code 24.12.1", "FSR Code 24.10", "FSR Code 24.14.4"}, "EvidenceMesh"},
	{"P", "clausemap", "Clause map",
		[]string{ClauseNone + "this section lists the clause tags of the sections above"}, "EvidenceMesh"},
}

// CustomerRecords are validation-record items that only the recipient can complete. They are not
// sections of this report; the clause map lists them so nothing is mistaken for being supplied.
var CustomerRecords = []PeriodSection{
	{ID: "review", Title: "Review reports and independent evaluation", Clauses: []string{"FSR Code 24.11", "FSR Code 24.12.2 h"},
		SuppliedBy: "Customer only"},
	{ID: "risk", Title: "Risk assessment", Clauses: []string{"FSR Code 24.12.2 f"},
		SuppliedBy: "Customer (each run report lists the error categories as inputs)"},
	{ID: "statement", Title: "Statement on validity and fitness for the intended use",
		Clauses: []string{"ISO/IEC 17025 7.2.2.4 e", "FSR Code 24.13", "FSR-G-218 8.2.1"}, SuppliedBy: "Customer only; never EvidenceMesh"},
}

// periodSection returns the section with this ID. It panics on an unknown ID (a template bug).
func periodSection(id string) PeriodSection {
	for _, s := range PeriodSections {
		if s.ID == id {
			return s
		}
	}
	panic("report: unknown period section " + id)
}

// StreamScope is one stream's scope statement (sections A and C).
type StreamScope struct {
	Stream  string
	Runs    int
	ApplyTo []string // empty when the stream has no run in the period
}

// PlanVersion is one distinct set of pre-registered plan contents used by runs of a stream.
type PlanVersion struct {
	Stream            string
	Fixture           string // name@version
	Recipe            string
	RuleSet           string
	RuleCatalogueHash string
	EngineVersion     string
	Acceptance        []string
	Limitations       []string // IDs of the known limitations declared in the plan
	Runs              int
	FirstPlan         string // RFC 3339 UTC: earliest plan time-stamp (RFC 3161) among these runs
	LastPlan          string
}

// FixtureSummary describes one fixture used in the period (section F).
type FixtureSummary struct {
	Name, Version, Provider, EvidenceType string
	SourceHash, ExpectedHash              string
	Streams                               []string
	Items, Children                       int
	Kinds                                 []KindCount
	Stress                                []StressCount
}

// StressCount is the number of expected objects with one stress characteristic.
type StressCount struct {
	Label string
	Count int
}

// ConfigVersion is one distinct configuration fingerprint of a stream (section G).
type ConfigVersion struct {
	Stream      string
	SHA256      string
	Runs        int
	FirstRun    string
	LastRun     string
	Engine      string
	Collector   string
	RuleSet     string
	Normalizers string
	// Changed lists the components that differ from the fingerprint listed before it for the same
	// stream; empty for a stream's first fingerprint.
	Changed []string
}

// PerfRow is one stream's performance characteristics (section I, PRD FR-ENG-08). The formulas
// are in docs/methodology/METHODOLOGY.md §8.
type PerfRow struct {
	Stream           string
	Runs             int // runs in the period, INCONCLUSIVE included
	N                int // conclusive runs (verdict other than INCONCLUSIVE)
	ExpectedItems    int // summed over the N conclusive runs
	MatchedItems     int
	ExpectedChildren int
	MatchedChildren  int
	ItemRate         string // MatchedItems / ExpectedItems, truncated to two decimals; "–" if undefined
	ChildRate        string
	SameSet          int      // conclusive runs whose finding-signature set equals the reference set
	Repeatability    string   // SameSet / N, truncated to two decimals; "–" if N = 0
	Reference        []string // the reference (most common) finding-signature set; empty = no findings
	DistinctSets     int
}

// FlakyRow is one signature that was flaky in the period (section K).
type FlakyRow struct {
	Stream, Signature, Rule string
	// Pattern is the signature's presence in the stream's conclusive runs in the period, oldest
	// first: "X" present, "-" absent.
	Pattern string
	Flips   int
	// FlaggedAt lists when the signature became flaky in the period (RFC 3339 UTC).
	FlaggedAt []string
	// Window is the ledger's flaky window at the end of the period (same notation), when the
	// issue was still flaky then; empty otherwise.
	Window string
}

// AppliedLimitation is one known-limitation entry declared in the plans of the period (section L).
type AppliedLimitation struct {
	reconcile.Limitation
	Streams []string
	Runs    int // runs whose plan declared it
}

// ObservedLimitation is one finding signature classed "expected" (covered by a documented
// limitation) in the period's runs (section L).
type ObservedLimitation struct {
	Stream, Limitation, Rule, Signature string
	Runs                                int // runs in which it was observed
	StreamRuns                          int // runs of the stream in the period
}

// Reference is one entry of section M.
type Reference struct {
	Title    string
	Location string
	Note     string
}

// periodInput is one verified run of the period with its verified plan.
type periodInput struct {
	Ref      bundle.RunRef
	Manifest *evidence.Manifest
	Plan     *evidence.Plan
	PlanTime string
}

// loadPeriodInputs pairs each run of the verified index with its verified manifest and plan. The
// plan is read from the run's plan.json and used only if its SHA-256 equals the manifest's
// planPayloadSha256 (the hash V08 checked), so a file changed after verification is refused.
func loadPeriodInputs(dir string, idx *bundle.Index, rep *bundle.Report) ([]periodInput, error) {
	manifests := map[string]*evidence.Manifest{}
	planTimes := map[string]string{}
	for _, rr := range rep.Runs {
		if rr.OK && rr.Report != nil && rr.Report.Manifest != nil {
			manifests[rr.RunID] = rr.Report.Manifest
			planTimes[rr.RunID] = rr.Report.PlanTime.UTC().Format(time.RFC3339)
		}
	}
	out := make([]periodInput, 0, len(idx.Runs))
	for _, r := range idx.Runs {
		m := manifests[r.RunID]
		if m == nil {
			return nil, fmt.Errorf("%w: run %s has no verified manifest", ErrPeriodNotVerified, r.RunID)
		}
		var plan evidence.Plan
		if err := readVerified(filepath.Join(dir, bundle.DirRuns, r.RunID, evidence.FilePlan), m.PlanPayloadSHA256, &plan); err != nil {
			return nil, err
		}
		out = append(out, periodInput{Ref: r, Manifest: m, Plan: &plan, PlanTime: planTimes[r.RunID]})
	}
	return out, nil
}

// readVerified decodes the JSON file at path if its SHA-256 (hex) equals want.
func readVerified(path, want string, v any) error {
	b, err := os.ReadFile(path) // #nosec G304 -- a file inside a period pack that has just been verified
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != want {
		return fmt.Errorf("%w: %s changed after verification", ErrPeriodNotVerified, path)
	}
	return json.Unmarshal(b, v)
}

// loadFixtures summarises each distinct fixture of the period from the ground truth of the first
// run that used it. The ground truth is used only if its SHA-256 equals the verified manifest's
// groundTruthSha256 (the hash V11 checked).
func loadFixtures(dir string, in []periodInput) ([]FixtureSummary, map[evidence.FixtureRef]*FixtureSummary, error) {
	var out []FixtureSummary
	pos := map[evidence.FixtureRef]int{}
	for _, r := range in {
		m := r.Manifest
		if i, ok := pos[m.Fixture]; ok {
			addUnique(&out[i].Streams, r.Ref.Stream)
			continue
		}
		var gt provider.GroundTruth
		if err := readVerified(filepath.Join(dir, bundle.DirRuns, r.Ref.RunID, evidence.FileGroundTruth), m.GroundTruthSHA256, &gt); err != nil {
			return nil, nil, err
		}
		fs := summariseFixture(m, gt.Items)
		fs.Streams = []string{r.Ref.Stream}
		pos[m.Fixture] = len(out)
		out = append(out, fs)
	}
	byRef := map[evidence.FixtureRef]*FixtureSummary{}
	for ref, i := range pos {
		byRef[ref] = &out[i]
	}
	return out, byRef, nil
}

func summariseFixture(m *evidence.Manifest, items []model.Item) FixtureSummary {
	fs := FixtureSummary{Name: m.Fixture.Name, Version: m.Fixture.Version, Provider: m.Provider, EvidenceType: m.EvidenceType,
		SourceHash: m.Fixture.SourceHash, ExpectedHash: m.Fixture.ExpectedHash, Items: len(items)}
	fs.Kinds, fs.Children = kindCounts(items)
	fs.Stress = stressCounts(items)
	return fs
}

// Stress characteristics counted in the expected dataset, in display order. Each counts expected
// objects (items and child objects) that have the characteristic.
var stressChecks = []struct {
	label string
	has   func(model.Item) bool
}{
	{"deleted during the fixture lifecycle", func(it model.Item) bool { return it.Deleted }},
	{"edited during the fixture lifecycle", func(it model.Item) bool { return it.Edited }},
	{"with earlier versions (edit history)", func(it model.Item) bool { return len(it.History) > 0 }},
	{"with text outside ASCII", anyRune(func(r rune) bool { return r > unicode.MaxASCII })},
	{"with right-to-left script", anyRune(isRTL)},
	{"with combining marks", anyRune(func(r rune) bool { return unicode.Is(unicode.Mn, r) })},
	{"with invisible format characters (for example zero-width or direction controls)", anyRune(func(r rune) bool { return unicode.Is(unicode.Cf, r) })},
	{"with characters outside the Basic Multilingual Plane (for example emoji)", anyRune(func(r rune) bool { return r > 0xFFFF })},
}

// anyRune reports whether any current field value of the object has a rune matching f (the answer
// does not depend on the order in which fields are visited).
func anyRune(f func(rune) bool) func(model.Item) bool {
	return func(it model.Item) bool {
		for _, v := range it.Fields {
			for _, r := range v {
				if f(r) {
					return true
				}
			}
		}
		return false
	}
}

func isRTL(r rune) bool {
	return unicode.In(r, unicode.Hebrew, unicode.Arabic, unicode.Syriac, unicode.Thaana, unicode.Nko)
}

func stressCounts(items []model.Item) []StressCount {
	out := make([]StressCount, len(stressChecks))
	for i, c := range stressChecks {
		out[i].Label = c.label
	}
	var visit func(model.Item)
	visit = func(it model.Item) {
		for i, c := range stressChecks {
			if c.has(it) {
				out[i].Count++
			}
		}
		for _, ch := range it.Children {
			visit(ch)
		}
	}
	for _, it := range items {
		visit(it)
	}
	return out
}

// streamScopes builds the scope statement of each covered stream from its runs' verified plans.
func streamScopes(streams []string, in []periodInput, fixtures map[evidence.FixtureRef]*FixtureSummary) []StreamScope {
	out := make([]StreamScope, 0, len(streams))
	for _, s := range streams {
		sc := StreamScope{Stream: s}
		for _, r := range in {
			if r.Ref.Stream != s {
				continue
			}
			sc.Runs++
			items, children := r.Plan.GroundTruthItems, 0
			if f := fixtures[r.Manifest.Fixture]; f != nil {
				items, children = f.Items, f.Children
			}
			for _, l := range appliesTo(r.Plan, items, children,
				"The configurations recorded for this stream in section G, each between the two RFC 3161 time-stamps of the runs listed in section H.") {
				addUnique(&sc.ApplyTo, l)
			}
		}
		out = append(out, sc)
	}
	return out
}

// planVersions groups each stream's runs by the content of their pre-registered plans (everything
// except the per-run identifiers and ground-truth hashes), in order of first use.
func planVersions(streams []string, in []periodInput) []PlanVersion {
	var out []PlanVersion
	for _, s := range streams {
		pos := map[string]int{}
		for _, r := range in {
			if r.Ref.Stream != s {
				continue
			}
			p := r.Plan
			lim := make([]string, 0, len(p.Limitations))
			for _, l := range p.Limitations {
				lim = append(lim, l.ID)
			}
			pv := PlanVersion{Stream: s, Fixture: p.Fixture.Name + "@" + p.Fixture.Version, Recipe: recipeText(p.Recipe),
				RuleSet: p.RuleSet, RuleCatalogueHash: p.RuleCatalogueHash, EngineVersion: p.EngineVersion,
				Acceptance: append([]string{}, p.Acceptance...), Limitations: lim}
			kb, _ := json.Marshal(pv) // a struct of strings: cannot fail; field order is fixed
			key := string(kb)
			i, ok := pos[key]
			if !ok {
				i = len(out)
				pos[key] = i
				pv.FirstPlan, pv.LastPlan = r.PlanTime, r.PlanTime
				out = append(out, pv)
			}
			out[i].Runs++
			if r.PlanTime < out[i].FirstPlan {
				out[i].FirstPlan = r.PlanTime
			}
			if r.PlanTime > out[i].LastPlan {
				out[i].LastPlan = r.PlanTime
			}
		}
	}
	return out
}

func recipeText(r provider.Recipe) string {
	return fmt.Sprintf("%s — method %s, page size %d, include deleted %t, include history %t, download content %t",
		r.Name, r.Method, r.PageSize, r.IncludeDeleted, r.IncludeHistory, r.DownloadContent)
}

// configVersions lists each stream's distinct configuration fingerprints in order of first use.
func configVersions(streams []string, in []periodInput) []ConfigVersion {
	var out []ConfigVersion
	for _, s := range streams {
		pos := map[string]int{}
		var prev map[string]string
		for _, r := range in {
			if r.Ref.Stream != s {
				continue
			}
			m := r.Manifest
			fp := m.Fingerprint
			i, ok := pos[fp.SHA256]
			if !ok {
				norm := append([]string(nil), m.Versions.Normalizers...)
				sort.Strings(norm)
				cv := ConfigVersion{Stream: s, SHA256: fp.SHA256, FirstRun: r.Ref.At, Engine: m.Versions.Engine + " (" + m.Versions.Go + ")",
					Collector: m.Versions.Collector, RuleSet: m.Versions.RuleSet, Normalizers: strings.Join(norm, ", ")}
				if prev != nil {
					cv.Changed = evidence.DiffFingerprints(prev, fp.Components)
				}
				prev = fp.Components
				i = len(out)
				pos[fp.SHA256] = i
				out = append(out, cv)
			}
			out[i].Runs++
			out[i].LastRun = r.Ref.At
		}
	}
	return out
}

// signatureSet is the run's finding-signature set as the drift tracker sees it: findings classed
// expected (documented limitations) or transport are left out (drift.ObservationFromResult).
func signatureSet(m *evidence.Manifest) []string {
	o := drift.ObservationFromResult("", "", "", "", &m.Results)
	if o.Signatures == nil {
		return []string{}
	}
	return o.Signatures
}

// performance computes the performance characteristics of each stream over its conclusive runs
// in the period (METHODOLOGY.md §8). Every figure is an integer count or a ratio of two counts.
func performance(streams []string, in []periodInput) []PerfRow {
	out := make([]PerfRow, 0, len(streams))
	for _, s := range streams {
		row := PerfRow{Stream: s, Reference: []string{}}
		count := map[string]int{}
		var order []string // distinct sets in order of first occurrence
		sets := map[string][]string{}
		for _, r := range in {
			if r.Ref.Stream != s {
				continue
			}
			row.Runs++
			if r.Ref.Verdict == reconcile.Inconclusive {
				continue
			}
			row.N++
			st := r.Manifest.Results.Stats
			row.ExpectedItems += st.ExpectedItems
			row.MatchedItems += st.MatchedItems
			row.ExpectedChildren += st.ExpectedChildren
			row.MatchedChildren += st.MatchedChildren
			set := signatureSet(r.Manifest)
			key := strings.Join(set, "\n")
			if _, ok := count[key]; !ok {
				order = append(order, key)
				sets[key] = set
			}
			count[key]++
		}
		row.ItemRate = rate(row.MatchedItems, row.ExpectedItems)
		row.ChildRate = rate(row.MatchedChildren, row.ExpectedChildren)
		row.DistinctSets = len(order)
		// The reference set is the most common one; a tie goes to the set that occurred first.
		for _, k := range order {
			if count[k] > row.SameSet {
				row.SameSet, row.Reference = count[k], sets[k]
			}
		}
		row.Repeatability = rate(row.SameSet, row.N)
		out = append(out, row)
	}
	return out
}

// rate formats part/whole as a percentage truncated (never rounded up) to two decimals, so a rate
// below 100% is never shown as 100.00%. It returns "–" when whole is 0 (undefined).
func rate(part, whole int) string {
	if whole <= 0 {
		return "–"
	}
	bp := int64(part) * 10000 / int64(whole)
	return fmt.Sprintf("%d.%02d%%", bp/100, bp%100)
}

// flakySignatures lists every signature that became flaky in the period or was flaky at its end,
// with its presence pattern over the stream's conclusive runs in the period.
func flakySignatures(idx *bundle.Index, in []periodInput) []FlakyRow {
	type key struct{ stream, sig string }
	rows := map[key]*FlakyRow{}
	get := func(stream, sig, rule string) *FlakyRow {
		k := key{stream, sig}
		if rows[k] == nil {
			rows[k] = &FlakyRow{Stream: stream, Signature: sig, Rule: rule}
		}
		return rows[k]
	}
	for _, e := range idx.DriftEvents {
		if e.To == drift.Flaky {
			r := get(e.Stream, e.Signature, e.Rule)
			r.FlaggedAt = append(r.FlaggedAt, e.At)
		}
	}
	for _, i := range idx.OpenIssues {
		if i.Status == drift.Flaky {
			get(i.Stream, i.Signature, i.Rule).Window = presence(i.Window)
		}
	}
	out := make([]FlakyRow, 0, len(rows))
	for k, r := range rows {
		var seen []bool
		for _, p := range in {
			if p.Ref.Stream != k.stream || p.Ref.Verdict == reconcile.Inconclusive {
				continue
			}
			found := false
			for _, s := range signatureSet(p.Manifest) {
				if s == k.sig {
					found = true
					break
				}
			}
			seen = append(seen, found)
		}
		r.Pattern = presence(seen)
		r.Flips = flips(seen)
		out = append(out, *r)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Stream != out[b].Stream {
			return out[a].Stream < out[b].Stream
		}
		return out[a].Signature < out[b].Signature
	})
	return out
}

func presence(seen []bool) string {
	var b strings.Builder
	for _, s := range seen {
		if s {
			b.WriteByte('X')
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

func flips(seen []bool) int {
	n := 0
	for i := 1; i < len(seen); i++ {
		if seen[i] != seen[i-1] {
			n++
		}
	}
	return n
}

// appliedLimitations lists the known-limitation entries declared in the period's plans, by ID.
// When two plans declare the same ID with different content, both versions are listed.
func appliedLimitations(in []periodInput) []AppliedLimitation {
	pos := map[reconcile.Limitation]int{}
	var out []AppliedLimitation
	for _, r := range in {
		for _, l := range r.Plan.Limitations {
			i, ok := pos[l]
			if !ok {
				i = len(out)
				pos[l] = i
				out = append(out, AppliedLimitation{Limitation: l})
			}
			addUnique(&out[i].Streams, r.Ref.Stream)
			out[i].Runs++
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out
}

// observedLimitations lists the finding signatures classed "expected" in the period's runs.
func observedLimitations(in []periodInput) []ObservedLimitation {
	type key struct{ stream, lim, sig string }
	runs := map[string]int{}
	rows := map[key]*ObservedLimitation{}
	for _, r := range in {
		runs[r.Ref.Stream]++
		seen := map[key]bool{}
		for _, f := range r.Manifest.Results.Findings {
			if f.Class != reconcile.Expected {
				continue
			}
			k := key{r.Ref.Stream, f.Limitation, f.Signature()}
			if seen[k] {
				continue
			}
			seen[k] = true
			if rows[k] == nil {
				rows[k] = &ObservedLimitation{Stream: k.stream, Limitation: k.lim, Rule: f.Rule, Signature: k.sig}
			}
			rows[k].Runs++
		}
	}
	out := make([]ObservedLimitation, 0, len(rows))
	for _, r := range rows {
		r.StreamRuns = runs[r.Stream]
		out = append(out, *r)
	}
	sort.Slice(out, func(a, b int) bool {
		x, y := out[a], out[b]
		if x.Stream != y.Stream {
			return x.Stream < y.Stream
		}
		if x.Limitation != y.Limitation {
			return x.Limitation < y.Limitation
		}
		return x.Signature < y.Signature
	})
	return out
}

// references lists the documents a reader needs to interpret the period's results.
func references(in []periodInput) []Reference {
	out := []Reference{
		{"EvidenceMesh test methodology " + MethodologyVersion, "docs/methodology/METHODOLOGY.md",
			"What a test shows and does not show; the performance-characteristics formulas (§8)."},
		{"Verifying evidence packs", "docs/methodology/VERIFYING_EVIDENCE.md",
			"How to repeat every integrity check offline, without EvidenceMesh software."},
		{"Evidence pack format", "docs/architecture/EVIDENCE_PACK_SPEC.md", "Every file and field of run packs and period packs."},
		{"Reconciliation rule catalogue", "docs/architecture/RULES.md", "Each rule ID used in this report, its class, severity and error category."},
		{"Known-limitations registry", "docs/methodology/LIMITATIONS.md", "The documented provider limitations and their sources."},
	}
	docs := map[string]string{}
	for _, p := range limits.Providers() {
		docs[p.Name] = p.Caveats
	}
	var provs []string
	for _, r := range in {
		addUnique(&provs, r.Manifest.Provider)
	}
	sort.Strings(provs)
	for _, p := range provs {
		if d, ok := docs[p]; ok {
			out = append(out, Reference{"Provider documentation: " + p, d,
				"The provider endpoints the collector uses, with their sources, and the behaviours still marked UNVERIFIED."})
		} else {
			note := "No provider document is registered for this provider in this EvidenceMesh build."
			if p == simProvider {
				note = "The simulated provider used for demonstrations and tests (internal/provider/sim). It is not a cloud service, and no provider documentation applies."
			}
			out = append(out, Reference{"Provider: " + p, "–", note})
		}
	}
	out = append(out, Reference{"NIST Computer Forensics Tool Testing (CFTT): Cloud & Remotely Stored Data Extraction (CDX) Using Account Credentials, specification v1.1 (Jan 2025)",
		"https://www.nist.gov/document/cloud-data-extraction-specification-test-assertions-and-test-cases-v11",
		"Third-party test programme, listed for comparison (accessed 2026-12-15). CFTT test reports are tied to specific tool builds (docs/research/01-standards-validation.md). This report is not a CFTT test report."})
	return out
}

// simProvider is the simulated provider's name (sim.Provider.Name).
const simProvider = "sim"

func addUnique(list *[]string, s string) {
	for _, x := range *list {
		if x == s {
			return
		}
	}
	*list = append(*list, s)
}
