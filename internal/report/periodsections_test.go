package report

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// run builds one hand-made period input: a run of stream with a verdict, item and child counts,
// findings and a plan declaring lims.
func run(stream, id string, v reconcile.Verdict, items, matched, children, matchedChildren int, fs []reconcile.Finding, lims ...reconcile.Limitation) periodInput {
	m := &evidence.Manifest{RunID: id, Provider: "sim", Results: reconcile.Result{Verdict: v, Findings: fs,
		Stats: reconcile.Stats{ExpectedItems: items, MatchedItems: matched, ExpectedChildren: children, MatchedChildren: matchedChildren}}}
	return periodInput{Ref: bundle.RunRef{RunID: id, Stream: stream, Verdict: v, At: "2026-12-01T09:00:00Z"}, Manifest: m,
		Plan: &evidence.Plan{Limitations: lims}, PlanTime: "2026-12-01T08:59:00Z"}
}

func finding(rule, key string, class reconcile.Class) reconcile.Finding {
	return reconcile.Finding{Rule: rule, Container: "c", Key: key, Class: class}
}

// TestPerformanceFormulas checks section I against values computed by hand (METHODOLOGY.md §8).
func TestPerformanceFormulas(t *testing.T) {
	missA := finding("COMP-001", "a", reconcile.Completeness)
	in := []periodInput{
		// Stream s: 3 conclusive runs and 1 INCONCLUSIVE run (left out).
		run("s", "r1", reconcile.Pass, 10, 10, 4, 4, nil),
		run("s", "r2", reconcile.Fail, 10, 9, 4, 3, []reconcile.Finding{missA,
			finding("MEAN-002", "b", reconcile.Expected),      // a documented limitation: not in the signature set
			{Rule: "XPORT-001", Class: reconcile.Transport}}), // transport telemetry: not in the signature set
		run("s", "r3", reconcile.Inconclusive, 10, 0, 4, 0, []reconcile.Finding{missA}),
		run("s", "r4", reconcile.Pass, 10, 10, 3, 3, []reconcile.Finding{finding("MEAN-002", "b", reconcile.Expected)}),
		// Stream t: a tie between two sets, one run each; the set seen first is the reference.
		run("t", "r5", reconcile.Fail, 5, 4, 0, 0, []reconcile.Finding{missA, missA}),
		run("t", "r6", reconcile.Pass, 5, 5, 0, 0, nil),
	}
	got := performance([]string{"q", "s", "t"}, in)
	want := []PerfRow{
		// q: no run at all.
		{Stream: "q", Reference: []string{}, ItemRate: "–", ChildRate: "–", Repeatability: "–"},
		// s: items (10+9+10)/(10+10+10) = 29/30 = 96.666…% → 96.66%; children (4+3+3)/(4+4+3) = 10/11 = 90.909…% → 90.90%;
		// sets: {} in r1 and r4, {COMP-001|c|a||} in r2 → reference {} with 2 of 3 runs = 66.66%.
		{Stream: "s", Runs: 4, N: 3, ExpectedItems: 30, MatchedItems: 29, ExpectedChildren: 11, MatchedChildren: 10,
			ItemRate: "96.66%", ChildRate: "90.90%", SameSet: 2, Repeatability: "66.66%", Reference: []string{}, DistinctSets: 2},
		// t: items 9/10 = 90.00%; children 0/0 undefined; sets tie 1–1 → the first (r5's) is the reference; 1/2 = 50.00%.
		{Stream: "t", Runs: 2, N: 2, ExpectedItems: 10, MatchedItems: 9, ItemRate: "90.00%", ChildRate: "–", SameSet: 1,
			Repeatability: "50.00%", Reference: []string{"COMP-001|c|a||"}, DistinctSets: 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("performance\n got %+v\nwant %+v", got, want)
	}
	// Order of runs inside a stream matters only for the tie-break.
	swapped := performance([]string{"t"}, []periodInput{in[5], in[4]})
	if swapped[0].Repeatability != "50.00%" || len(swapped[0].Reference) != 0 {
		t.Errorf("tie-break with the clean run first: %+v", swapped[0])
	}
}

func TestRate(t *testing.T) {
	for _, c := range []struct {
		part, whole int
		want        string
	}{{2, 3, "66.66%"}, {1, 1, "100.00%"}, {99999, 100000, "99.99%"}, {0, 5, "0.00%"}, {1, 0, "–"}, {1, 8, "12.50%"}} {
		if got := rate(c.part, c.whole); got != c.want {
			t.Errorf("rate(%d, %d) = %q, want %q", c.part, c.whole, got, c.want)
		}
	}
}

func TestFlakySignatures(t *testing.T) {
	sig := "COMP-001|c|a||"
	f := []reconcile.Finding{finding("COMP-001", "a", reconcile.Completeness)}
	in := []periodInput{
		run("s", "r1", reconcile.Fail, 1, 0, 0, 0, f),
		run("s", "r2", reconcile.Pass, 1, 1, 0, 0, nil),
		run("s", "r3", reconcile.Inconclusive, 1, 0, 0, 0, f), // not counted
		run("s", "r4", reconcile.Fail, 1, 0, 0, 0, f),
		run("s", "r5", reconcile.Pass, 1, 1, 0, 0, nil),
	}
	idx := &bundle.Index{
		DriftEvents: []drift.Event{{Stream: "s", Signature: sig, Rule: "COMP-001", From: drift.Suspected, To: drift.Flaky, At: "2026-12-05T09:00:00Z"},
			{Stream: "s", Signature: "other", To: drift.Suspected}},
		OpenIssues: []drift.Issue{{Stream: "s", Signature: sig, Rule: "COMP-001", Status: drift.Flaky, Window: []bool{true, false, true, false}},
			{Stream: "u", Signature: "old", Rule: "MEAN-001", Status: drift.Flaky, Window: []bool{false, true}}},
	}
	got := flakySignatures(idx, in)
	want := []FlakyRow{
		{Stream: "s", Signature: sig, Rule: "COMP-001", Pattern: "X-X-", Flips: 3, FlaggedAt: []string{"2026-12-05T09:00:00Z"}, Window: "X-X-"},
		{Stream: "u", Signature: "old", Rule: "MEAN-001", Pattern: "", Flips: 0, Window: "-X"}, // flagged before the period, no run in it
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("flaky\n got %+v\nwant %+v", got, want)
	}
}

func TestLimitationsSections(t *testing.T) {
	l1 := reconcile.Limitation{ID: "sim-b", Provider: "sim", Rule: "MEAN-002", Kind: "k", Reason: "r", Source: "https://example.invalid/b"}
	l2 := reconcile.Limitation{ID: "sim-a", Provider: "sim", Rule: "COMP-001", Kind: "k", Reason: "r", Source: "https://example.invalid/a"}
	exp := reconcile.Finding{Rule: "MEAN-002", Container: "c", Key: "b", Field: "edited", Class: reconcile.Expected, Limitation: "sim-b"}
	in := []periodInput{
		run("s", "r1", reconcile.Pass, 1, 1, 0, 0, []reconcile.Finding{exp, exp}, l1),
		run("s", "r2", reconcile.Pass, 1, 1, 0, 0, nil, l1, l2),
		run("t", "r3", reconcile.Pass, 1, 1, 0, 0, []reconcile.Finding{exp, finding("COMP-001", "x", reconcile.Completeness)}, l1),
	}
	applied := appliedLimitations(in)
	if len(applied) != 2 || applied[0].ID != "sim-a" || applied[0].Runs != 1 || applied[1].ID != "sim-b" || applied[1].Runs != 3 ||
		!reflect.DeepEqual(applied[1].Streams, []string{"s", "t"}) {
		t.Errorf("applied = %+v", applied)
	}
	observed := observedLimitations(in)
	want := []ObservedLimitation{
		{Stream: "s", Limitation: "sim-b", Rule: "MEAN-002", Signature: "MEAN-002|c|b||edited", Runs: 1, StreamRuns: 2},
		{Stream: "t", Limitation: "sim-b", Rule: "MEAN-002", Signature: "MEAN-002|c|b||edited", Runs: 1, StreamRuns: 1},
	}
	if !reflect.DeepEqual(observed, want) {
		t.Errorf("observed\n got %+v\nwant %+v", observed, want)
	}
	if len(appliedLimitations(nil)) != 0 || len(observedLimitations(nil)) != 0 {
		t.Error("limitations from no runs")
	}
}

func TestStressCounts(t *testing.T) {
	items := []model.Item{
		{Kind: "m", Deleted: true, Fields: map[string]string{"body": "plain"}},
		{Kind: "m", Edited: true, History: []map[string]string{{"body": "old"}},
			Fields:   map[string]string{"body": "\u05e9\u05dc\u05d5\u05dd e\u0301 a\u200bb \U0001F600"},
			Children: []model.Item{{Kind: "r", Fields: map[string]string{"emoji": "\u00e9"}}}},
	}
	got := map[string]int{}
	for _, s := range stressCounts(items) {
		got[s.Label] = s.Count
	}
	want := map[string]int{
		"deleted during the fixture lifecycle": 1, "edited during the fixture lifecycle": 1, "with earlier versions (edit history)": 1,
		"with text outside ASCII": 2, "with right-to-left script": 1, "with combining marks": 1,
		"with invisible format characters (for example zero-width or direction controls)": 1,
		"with characters outside the Basic Multilingual Plane (for example emoji)":        1,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stress counts\n got %v\nwant %v", got, want)
	}
}

// TestPeriodSectionsClauseTags is the FR-EVD-06 lint: every section has at least one clause tag
// or an explicit "none" with a reason, and the sections follow FR-EVD-05's order with unique IDs.
func TestPeriodSectionsClauseTags(t *testing.T) {
	ids := map[string]bool{}
	for i, s := range append(append([]PeriodSection{}, PeriodSections...), CustomerRecords...) {
		if len(s.Clauses) == 0 || s.SuppliedBy == "" || ids[s.ID] {
			t.Errorf("section %q: clauses %v, supplied by %q, duplicate %t", s.ID, s.Clauses, s.SuppliedBy, ids[s.ID])
		}
		ids[s.ID] = true
		for _, c := range s.Clauses {
			if strings.HasPrefix(c, "none") && len(strings.TrimSpace(strings.TrimPrefix(c, ClauseNone))) < 10 {
				t.Errorf("section %q: %q is a none without a reason", s.ID, c)
			}
		}
		if i < len(PeriodSections) && s.Letter != string(rune('A'+i)) {
			t.Errorf("section %q has letter %q, want %q", s.ID, s.Letter, string(rune('A'+i)))
		}
	}
	order := []string{"scope", "requirements", "specification", "plans", "methodology", "fixtures", "configuration", "runs",
		"performance", "drift", "anomalies", "limitations", "references", "personnel", "integrity", "clausemap"}
	for i, id := range order {
		if PeriodSections[i].ID != id {
			t.Errorf("section %d is %q, want %q (FR-EVD-05 order)", i, PeriodSections[i].ID, id)
		}
	}
}

// renderBoth renders d as HTML and PDF (twice, byte-identical) and returns both texts.
func renderBoth(t *testing.T, name string, d *PeriodData) (string, string) {
	t.Helper()
	h, err := RenderPeriodHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	if v := LintHTML(string(h)); len(v) > 0 {
		t.Errorf("forbidden wording in the HTML: %v", v)
	}
	if bytes.Contains(h, []byte("ZgotmplZ")) {
		t.Error("template produced an unsafe-content placeholder")
	}
	_, text := renderTwice(t, name, func() ([]byte, error) { return RenderPeriodPDF(d) })
	return string(h), text
}

// wantSections checks that every section heading and its clause tags are in both renderings.
func wantSections(t *testing.T, html, pdfText string) {
	t.Helper()
	for _, s := range PeriodSections {
		if !strings.Contains(html, "<h2>"+s.Heading()+"</h2>") {
			t.Errorf("HTML lacks section %q", s.Heading())
		}
		wantAll(t, pdfText, s.Heading())
		for _, c := range s.Clauses {
			if !strings.Contains(html, c) {
				t.Errorf("HTML lacks clause %q of %s", c, s.ID)
			}
			wantAll(t, pdfText, c)
		}
	}
}

func TestPeriodSectionsEmpty(t *testing.T) {
	// A period pack always holds at least one run (bundle.Build refuses an empty one). Here the chat
	// stream is covered with zero runs and the files stream has one PASS run.
	e := bundletest.New(t)
	e.Run(t, bundletest.T0, sim.DefaultProfile())
	e.Set = bundletest.LoadSet(t, "sim-files-core")
	e.Run(t, bundletest.T0.Add(2*time.Hour), sim.DefaultProfile())
	dir, _ := e.Build(t, bundletest.T0.Add(90*time.Minute), bundletest.T0.Add(3*time.Hour))
	d, err := BuildPeriod(dir, PeriodChecks{}, e.Strict(), bundletest.T0.Add(4*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Runs) != 1 || len(d.Scopes) != 2 || d.Scopes[0].Runs != 0 || d.Performance[0].N != 0 || d.Performance[1].N != 1 {
		t.Fatalf("quiet stream: runs %d, scopes %+v, performance %+v", len(d.Runs), d.Scopes, d.Performance)
	}
	quiet := []string{
		"No run in this period: no result in this pack applies to this stream for the period.",
		"not computed: no conclusive run of this stream in the period",
		"None: no finding signature was flaky in this period.",
		"None: no INCONCLUSIVE run in this period.",
		"None: no scheduled slot without a run was recorded in this period.",
		"None: no plan in this period declared a known limitation.",
		"None: no finding was classed expected in this period.",
		"No drift state changes in this period.",
		"Supplied by the customer.", "EvidenceMesh does not fill in this section.",
		"Signed packs of format version 1 record no named personnel.",
	}
	html, text := renderBoth(t, "period-quiet", d)
	wantSections(t, html, text)
	for _, w := range quiet {
		if !strings.Contains(html, w) {
			t.Errorf("HTML lacks %q", w)
		}
		wantAll(t, text, w)
	}

	// The renderers also state "none" for sections a verified pack never leaves empty.
	d.Runs, d.Plans, d.Fixtures, d.Configs, d.RuleSets, d.Captures = nil, nil, nil, nil, nil, 0
	for i := range d.Scopes {
		d.Scopes[i].Runs, d.Scopes[i].ApplyTo = 0, nil
	}
	d.Performance = performance(d.Index.Streams, nil)
	html, text = renderBoth(t, "period-empty", d)
	wantSections(t, html, text)
	for _, w := range append(quiet,
		"None: no run, and therefore no pre-registered plan, in this period.",
		"none: no run in this period",
		"None: no run, and therefore no fixture, in this period.",
		"None: no run in this period.",
		"None: no run was recorded in this period.") {
		if !strings.Contains(html, w) {
			t.Errorf("HTML lacks %q", w)
		}
		wantAll(t, text, w)
	}
}

func TestPeriodSectionsNonEmpty(t *testing.T) {
	// Flaky: base, drift, base, drift, base gives a signature that flips 3 times (DefaultPolicy).
	e := bundletest.New(t)
	drifted := sim.NamedProfiles()["edit-flag-removed"]
	for i, p := range []sim.Profile{sim.DefaultProfile(), drifted, sim.DefaultProfile(), drifted, sim.DefaultProfile()} {
		e.Run(t, bundletest.T0.Add(time.Duration(i)*time.Hour), p)
	}
	// A documented limitation then covers the same finding in a later run.
	lim := reconcile.Limitation{ID: "sim-edit-flag", Provider: "sim", Rule: "MEAN-002", Kind: "chat.message", Field: "edited",
		Reason: "Test limitation: the edit flag is not exposed.", Source: "https://example.invalid/sim/edit-flag"}
	e.Limitations = []reconcile.Limitation{lim}
	e.Run(t, bundletest.T0.Add(5*time.Hour), drifted)
	e.Gap(t, bundletest.T0.Add(5*time.Hour+30*time.Minute), drift.Gap{From: "2026-12-01T15:00:00Z", To: "2026-12-01T15:00:00Z", Slots: 1,
		Reason: drift.GapSkipped, Detail: "the previous run had not finished"})
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(6*time.Hour))
	d, err := BuildPeriod(dir, PeriodChecks{}, e.Strict(), bundletest.T0.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	// The sixth run's findings are classed expected (documented limitation), so the signature is absent there.
	// The limitation is a new test plan (1.0.0 → 1.1.0, ADR-0026): at that plan change the flaky
	// window restarts and the absent signatures resolve with the change flagged, so no flaky issue is
	// open at the period end (Window empty).
	if len(d.Flaky) != 3 || d.Flaky[0].Pattern != "-X-X--" || d.Flaky[0].Flips != 4 || len(d.Flaky[0].FlaggedAt) != 1 || d.Flaky[0].Window != "" {
		t.Fatalf("flaky = %+v", d.Flaky)
	}
	resolvedAtChange := 0
	for _, ev := range d.Index.DriftEvents {
		if ev.To == drift.Resolved && ev.PlanChanged != nil && ev.PlanChanged.From == "1.0.0" && ev.PlanChanged.To == "1.1.0" {
			resolvedAtChange++
		}
	}
	if resolvedAtChange != 3 || len(d.Index.PlanChanges) != 1 || d.Index.PlanChanges[0].To != "1.1.0" {
		t.Fatalf("plan change: %d resolutions flagged, index plan changes %+v", resolvedAtChange, d.Index.PlanChanges)
	}
	if len(d.Applied) != 1 || d.Applied[0].ID != lim.ID || d.Applied[0].Runs != 1 || len(d.Observed) != 3 || d.Observed[0].Runs != 1 || d.Observed[0].StreamRuns != 6 {
		t.Fatalf("limitations: applied %+v, observed %+v", d.Applied, d.Observed)
	}
	if len(d.Plans) != 2 || d.Plans[0].Runs != 5 || d.Plans[1].Runs != 1 || !reflect.DeepEqual(d.Plans[1].Limitations, []string{lim.ID}) {
		t.Fatalf("plans = %+v", d.Plans)
	}
	if len(d.Configs) != 1 || d.Configs[0].Runs != 6 || len(d.Fixtures) != 1 || d.Fixtures[0].Items == 0 || d.Captures == 0 {
		t.Fatalf("configs %+v, fixtures %+v, captures %d", d.Configs, d.Fixtures, d.Captures)
	}
	// Six conclusive runs; the sixth has the drift findings classed expected, so its set is empty like the
	// three baseline runs: 4 of 6 runs share the empty set.
	p := d.Performance[0]
	if p.N != 6 || p.ItemRate != "100.00%" || p.SameSet != 4 || p.Repeatability != "66.66%" || len(p.Reference) != 0 || p.DistinctSets != 2 {
		t.Fatalf("performance = %+v", p)
	}
	// An INCONCLUSIVE run cannot be produced by the simulator here; render one to cover the section.
	d.Inconclusive = []PeriodRun{{RunID: "run_" + strings.Repeat("0", 32), Stream: d.Runs[0].Stream, At: d.Runs[0].At,
		Verdict: reconcile.Inconclusive, VerdictClass: "inconclusive", Findings: 2, Rules: "COMP-001 ×2"}}
	html, text := renderBoth(t, "period-full", d)
	wantSections(t, html, text)
	for _, w := range []string{"-X-X--", lim.ID, lim.Source, "MEAN-002|general|m-edited||edited", "1 of 6", "66.66% (4 / 6)",
		"100.00% (390 / 390)", "skipped: the previous run had not finished", "COMP-001 ×2", d.Fixtures[0].SourceHash,
		"with right-to-left script", "Provider: sim", "This report is not a CFTT test report."} {
		if !strings.Contains(html, w) {
			t.Errorf("HTML lacks %q", w)
		}
		wantAll(t, text, w)
	}
}

// TestPeriodSectionsDeterministic builds the report twice from the same pack: the data and the PDF
// must be identical.
func TestPeriodSectionsDeterministic(t *testing.T) {
	e := bundletest.Standard(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(3*time.Hour))
	at := bundletest.T0.Add(24 * time.Hour)
	a, err := BuildPeriod(dir, PeriodChecks{}, e.Strict(), at)
	if err != nil {
		t.Fatal(err)
	}
	b, err := BuildPeriod(dir, PeriodChecks{}, e.Strict(), at)
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]any{{a.Scopes, b.Scopes}, {a.Plans, b.Plans}, {a.Fixtures, b.Fixtures}, {a.Configs, b.Configs},
		{a.Performance, b.Performance}, {a.Flaky, b.Flaky}, {a.Applied, b.Applied}, {a.Observed, b.Observed}, {a.References, b.References}} {
		if !reflect.DeepEqual(pair[0], pair[1]) {
			t.Errorf("two builds differ: %+v / %+v", pair[0], pair[1])
		}
	}
	pa, err := RenderPeriodPDF(a)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := RenderPeriodPDF(b)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pa, pb) {
		t.Error("two builds from the same pack give different PDFs")
	}
	ha, _ := RenderPeriodHTML(a)
	hb, _ := RenderPeriodHTML(b)
	if !bytes.Equal(ha, hb) {
		t.Error("two builds from the same pack give different HTML")
	}
}

// TestPeriodSectionsUseOnlyVerifiedFiles: a plan or ground-truth file that does not hash to what
// the verified manifest commits to is refused.
func TestPeriodSectionsUseOnlyVerifiedFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(path, []byte(`{"planId":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var p evidence.Plan
	if err := readVerified(path, strings.Repeat("0", 64), &p); !errors.Is(err, ErrPeriodNotVerified) {
		t.Fatalf("err = %v, want ErrPeriodNotVerified", err)
	}
	sum := sha256.Sum256([]byte(`{"planId":"x"}`))
	if err := readVerified(path, hex.EncodeToString(sum[:]), &p); err != nil || p.PlanID != "x" {
		t.Fatalf("matching hash: err %v, plan %+v", err, p)
	}
}
