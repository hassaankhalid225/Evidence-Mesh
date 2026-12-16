package report

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/version"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/period-report-v1.golden.json")

// ---- schema validator -------------------------------------------------------------------------

// jsonSchema implements the subset of JSON Schema the schema file uses: the subset of the
// change-event and API contract tests plus prefixItems, minItems and "items": false, so that the
// schema fixes the sections' order and number. An unknown keyword fails, so the schema can never be
// weaker than it reads.
type jsonSchema struct{ root map[string]any }

var periodSchemaKeywords = map[string]bool{"$ref": true, "type": true, "enum": true, "required": true, "properties": true,
	"additionalProperties": true, "items": true, "prefixItems": true, "minItems": true, "oneOf": true, "pattern": true,
	"minimum": true, "format": true, "description": true}

func loadPeriodSchema(t *testing.T) *jsonSchema {
	t.Helper()
	root, ok := decodeJSON(t, PeriodReportSchema()).(map[string]any)
	if !ok || root["$schema"] != "https://json-schema.org/draft/2020-12/schema" || root["$id"] != PeriodReportSchemaURI {
		t.Fatalf("schema header: %v %v", root["$schema"], root["$id"])
	}
	return &jsonSchema{root: root}
}

func (v *jsonSchema) validate(schema map[string]any, x any, at string) []string {
	if ref, ok := schema["$ref"].(string); ok {
		def, ok := v.root["$defs"].(map[string]any)[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
		if !ok {
			return []string{at + ": unresolved " + ref}
		}
		schema = def
	}
	var errs []string
	fail := func(f string, a ...any) { errs = append(errs, at+": "+fmt.Sprintf(f, a...)) }
	for k := range schema {
		rootOnly := at == "$" && (k == "$schema" || k == "$id" || k == "title" || k == "$defs")
		if !periodSchemaKeywords[k] && !rootOnly {
			fail("unsupported keyword %q", k)
		}
	}
	if one, ok := schema["oneOf"].([]any); ok {
		n := 0
		for _, alt := range one {
			if len(v.validate(alt.(map[string]any), x, at)) == 0 {
				n++
			}
		}
		if n != 1 {
			fail("matches %d oneOf alternatives", n)
		}
		return errs
	}
	if typ, ok := schema["type"]; ok {
		var types []string
		switch tt := typ.(type) {
		case string:
			types = []string{tt}
		case []any:
			for _, y := range tt {
				types = append(types, y.(string))
			}
		}
		matched := false
		for _, ty := range types {
			matched = matched || isJSONType(x, ty)
		}
		if !matched {
			fail("%T (%v) is not %v", x, x, types)
			return errs
		}
	}
	if enum, ok := schema["enum"].([]any); ok {
		found := false
		for _, e := range enum {
			found = found || fmt.Sprint(e) == fmt.Sprint(x)
		}
		if !found {
			fail("%v not in %v", x, enum)
		}
	}
	switch y := x.(type) {
	case string:
		if p, ok := schema["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(y) {
			fail("%q does not match %s", y, p)
		}
		if schema["format"] == "date-time" {
			if _, err := time.Parse(time.RFC3339Nano, y); err != nil {
				fail("%q is not a date-time", y)
			}
		}
	case json.Number:
		if m, ok := schema["minimum"].(json.Number); ok {
			a, _ := y.Float64()
			b, _ := m.Float64()
			if a < b {
				fail("%v below %v", y, m)
			}
		}
	case []any:
		if m, ok := schema["minItems"].(json.Number); ok {
			if n, _ := m.Int64(); int64(len(y)) < n {
				fail("%d items, want at least %d", len(y), n)
			}
		}
		prefix, _ := schema["prefixItems"].([]any)
		for i := 0; i < len(prefix) && i < len(y); i++ {
			errs = append(errs, v.validate(prefix[i].(map[string]any), y[i], fmt.Sprintf("%s[%d]", at, i))...)
		}
		switch items := schema["items"].(type) {
		case map[string]any:
			for i := len(prefix); i < len(y); i++ {
				errs = append(errs, v.validate(items, y[i], fmt.Sprintf("%s[%d]", at, i))...)
			}
		case bool:
			if !items && len(y) > len(prefix) {
				fail("%d items, at most %d allowed", len(y), len(prefix))
			}
		}
	case map[string]any:
		props, _ := schema["properties"].(map[string]any)
		req, _ := schema["required"].([]any)
		for _, r := range req {
			if _, ok := y[r.(string)]; !ok {
				fail("required %q missing", r)
			}
		}
		keys := make([]string, 0, len(y))
		for k := range y {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if ps, ok := props[k]; ok {
				errs = append(errs, v.validate(ps.(map[string]any), y[k], at+"."+k)...)
				continue
			}
			switch ap := schema["additionalProperties"].(type) {
			case bool:
				if !ap {
					fail("property %q not declared", k)
				}
			case map[string]any:
				errs = append(errs, v.validate(ap, y[k], at+"."+k)...)
			}
		}
	}
	return errs
}

func isJSONType(x any, ty string) bool {
	switch ty {
	case "null":
		return x == nil
	case "boolean":
		_, ok := x.(bool)
		return ok
	case "string":
		_, ok := x.(string)
		return ok
	case "integer":
		n, ok := x.(json.Number)
		if !ok {
			return false
		}
		_, err := strconv.ParseInt(n.String(), 10, 64)
		return err == nil
	case "array":
		_, ok := x.([]any)
		return ok
	case "object":
		_, ok := x.(map[string]any)
		return ok
	}
	return false
}

func decodeJSON(t *testing.T, b []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func mustPeriodJSON(t *testing.T, d *PeriodData) []byte {
	t.Helper()
	b, err := RenderPeriodJSON(d)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ---- period data ------------------------------------------------------------------------------

// periodReports builds period reports from real period packs: the standard drift sequence, a pack
// with a quiet stream, one with flaky signatures, a documented limitation and a gap, and a model
// with every section that can be empty emptied (as in TestPeriodSectionsEmpty).
func periodReports(t *testing.T) map[string]*PeriodData {
	t.Helper()
	out := map[string]*PeriodData{}
	build := func(name string, e *bundletest.Env, from, to time.Time) {
		dir, _ := e.Build(t, from, to)
		d, err := BuildPeriod(dir, PeriodChecks{}, e.Strict(), to.Add(24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		out[name] = d
	}
	build("standard", bundletest.Standard(t), bundletest.T0.Add(-time.Hour), bundletest.T0.Add(3*time.Hour))

	q := bundletest.New(t)
	q.Run(t, bundletest.T0, sim.DefaultProfile())
	q.Set = bundletest.LoadSet(t, "sim-files-core")
	q.Run(t, bundletest.T0.Add(2*time.Hour), sim.DefaultProfile())
	build("quiet-stream", q, bundletest.T0.Add(90*time.Minute), bundletest.T0.Add(3*time.Hour))

	f := bundletest.New(t)
	drifted := sim.NamedProfiles()["edit-flag-removed"]
	for i, p := range []sim.Profile{sim.DefaultProfile(), drifted, sim.DefaultProfile(), drifted, sim.DefaultProfile()} {
		f.Run(t, bundletest.T0.Add(time.Duration(i)*time.Hour), p)
	}
	f.Limitations = []reconcile.Limitation{{ID: "sim-edit-flag", Provider: "sim", Rule: "MEAN-002", Kind: "chat.message", Field: "edited",
		Reason: "Test limitation: the edit flag is not exposed.", Source: "https://example.invalid/sim/edit-flag"}}
	f.Run(t, bundletest.T0.Add(5*time.Hour), drifted)
	f.Gap(t, bundletest.T0.Add(5*time.Hour+30*time.Minute), drift.Gap{From: "2026-12-01T15:00:00Z", To: "2026-12-01T15:00:00Z", Slots: 1,
		Reason: drift.GapSkipped, Detail: "the previous run had not finished"})
	build("flaky-limited-gap", f, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(6*time.Hour))

	// A run whose seeded ground truth could not be read back: SEED_INCOMPLETE, listed with the
	// INCONCLUSIVE runs and left out of N.
	si := bundletest.New(t)
	si.Run(t, bundletest.T0, sim.DefaultProfile())
	si.Run(t, bundletest.T0.Add(time.Hour), sim.NamedProfiles()["seed-item-lost"])
	build("seed-incomplete", si, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(2*time.Hour))

	// Everything that can be empty, emptied (a verified pack never leaves runs, plans, fixtures
	// and configurations empty; the document still states "none" for them).
	e := *out["quiet-stream"]
	e.Runs, e.Plans, e.Fixtures, e.Configs, e.RuleSets, e.Captures = nil, nil, nil, nil, nil, 0
	e.Scopes = append([]StreamScope(nil), e.Scopes...)
	for i := range e.Scopes {
		e.Scopes[i].Runs, e.Scopes[i].ApplyTo = 0, nil
	}
	e.Performance = performance(e.Index.Streams, nil)
	out["all-empty"] = &e
	return out
}

// ---- tests ------------------------------------------------------------------------------------

func TestPeriodJSONValidatesAgainstSchema(t *testing.T) {
	v := loadPeriodSchema(t)
	for name, d := range periodReports(t) {
		if errs := v.validate(v.root, decodeJSON(t, mustPeriodJSON(t, d)), "$"); len(errs) != 0 {
			t.Errorf("%s:\n%s", name, strings.Join(errs, "\n"))
		}
	}
	if errs := v.validate(v.root, decodeJSON(t, mustPeriodJSON(t, goldenPeriodData())), "$"); len(errs) != 0 {
		t.Errorf("golden:\n%s", strings.Join(errs, "\n"))
	}
	// Every $defs entry is used.
	raw := string(PeriodReportSchema())
	for name := range v.root["$defs"].(map[string]any) {
		if !strings.Contains(raw, `"#/$defs/`+name+`"`) {
			t.Errorf("$defs/%s is not used", name)
		}
	}
	// The schema fixes the sections, their order, IDs, letters and titles to PeriodSections.
	prefix := v.root["properties"].(map[string]any)["sections"].(map[string]any)["prefixItems"].([]any)
	if len(prefix) != len(PeriodSections) {
		t.Fatalf("schema has %d sections, PeriodSections %d", len(prefix), len(PeriodSections))
	}
	for i, p := range prefix {
		ref := strings.TrimPrefix(p.(map[string]any)["$ref"].(string), "#/$defs/")
		props := v.root["$defs"].(map[string]any)[ref].(map[string]any)["properties"].(map[string]any)
		s := PeriodSections[i]
		for field, want := range map[string]string{"id": s.ID, "letter": s.Letter, "title": s.Title} {
			if got := props[field].(map[string]any)["enum"].([]any); len(got) != 1 || got[0] != want {
				t.Errorf("schema section %d %s = %v, want %q", i, field, got, want)
			}
		}
	}
}

// TestPeriodJSONSeedIncomplete: a SEED_INCOMPLETE run is a valid verdict in the document, is
// listed under anomalies (section K) and is left out of N (section J), like an INCONCLUSIVE run.
func TestPeriodJSONSeedIncomplete(t *testing.T) {
	d := periodReports(t)["seed-incomplete"]
	if len(d.Inconclusive) != 1 || d.Inconclusive[0].Verdict != reconcile.SeedIncomplete {
		t.Fatalf("anomalies: %+v, want the one SEED_INCOMPLETE run", d.Inconclusive)
	}
	if len(d.Performance) != 1 || d.Performance[0].Runs != 2 || d.Performance[0].N != 1 {
		t.Fatalf("performance: %+v, want 2 runs with N = 1", d.Performance)
	}
	if !strings.Contains(string(mustPeriodJSON(t, d)), `"verdict": "SEED_INCOMPLETE"`) {
		t.Error("the JSON does not carry the SEED_INCOMPLETE verdict")
	}
}

func TestPeriodJSONSchemaRejects(t *testing.T) {
	v := loadPeriodSchema(t)
	base := mustPeriodJSON(t, periodReports(t)["standard"])
	section := func(m map[string]any, i int) map[string]any { return m["sections"].([]any)[i].(map[string]any) }
	for name, mutate := range map[string]func(m map[string]any){
		"sections reordered": func(m map[string]any) {
			s := m["sections"].([]any)
			s[0], s[1] = s[1], s[0]
		},
		"section missing":    func(m map[string]any) { m["sections"] = m["sections"].([]any)[:15] },
		"section added":      func(m map[string]any) { m["sections"] = append(m["sections"].([]any), section(m, 0)) },
		"clauseRefs missing": func(m map[string]any) { delete(section(m, 3), "clauseRefs") },
		"undeclared field":   func(m map[string]any) { m["verdict"] = "fit for purpose" },
		"undeclared in data": func(m map[string]any) { section(m, 7)["data"].(map[string]any)["conclusion"] = "x" },
		"bad verdict": func(m map[string]any) {
			section(m, 7)["data"].(map[string]any)["runs"].([]any)[0].(map[string]any)["verdict"] = "OK"
		},
		"requirements filled": func(m map[string]any) { section(m, 1)["empty"] = false },
		"wrong schema":        func(m map[string]any) { m["schema"] = "https://evidencemesh.io/schemas/period-report/v2" },
		"empty none reason": func(m map[string]any) {
			section(m, 15)["clauseNone"].(map[string]any)["reason"] = " "
		},
		"bad rate": func(m map[string]any) {
			section(m, 8)["data"].(map[string]any)["streams"].([]any)[0].(map[string]any)["itemCompleteness"].(map[string]any)["rate"] = "100%"
		},
	} {
		m := decodeJSON(t, base).(map[string]any)
		mutate(m)
		if errs := v.validate(v.root, m, "$"); len(errs) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestPeriodJSONClauseRefs is the FR-EVD-06 lint of the JSON: every section carries at least one
// clauseRef, or none and an explicit clauseNone with a reason; the tags are those of the HTML/PDF
// margin (PeriodSections); every section is present in FR-EVD-05 order; an empty section says so.
func TestPeriodJSONClauseRefs(t *testing.T) {
	for name, d := range periodReports(t) {
		var doc struct {
			Sections []struct {
				ID             string   `json:"id"`
				Letter         string   `json:"letter"`
				ClauseRefs     []string `json:"clauseRefs"`
				ClauseNone     *struct{ Reason string }
				Empty          bool   `json:"empty"`
				EmptyStatement string `json:"emptyStatement"`
				Data           any    `json:"data"`
			} `json:"sections"`
		}
		if err := json.Unmarshal(mustPeriodJSON(t, d), &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Sections) != len(PeriodSections) {
			t.Fatalf("%s: %d sections, want %d", name, len(doc.Sections), len(PeriodSections))
		}
		for i, s := range doc.Sections {
			want := PeriodSections[i]
			if s.ID != want.ID || s.Letter != want.Letter || s.Data == nil {
				t.Errorf("%s: section %d is %s %s, want %s %s", name, i, s.Letter, s.ID, want.Letter, want.ID)
			}
			hasNone := s.ClauseNone != nil && len(strings.TrimSpace(s.ClauseNone.Reason)) >= 10
			if (len(s.ClauseRefs) == 0) != hasNone {
				t.Errorf("%s: section %s: clauseRefs %v, clauseNone %+v: want at least one tag or an explicit none with a reason",
					name, s.ID, s.ClauseRefs, s.ClauseNone)
			}
			margin := append([]string(nil), s.ClauseRefs...)
			if s.ClauseNone != nil {
				margin = append(margin, ClauseNone+s.ClauseNone.Reason)
			}
			if !reflect.DeepEqual(margin, want.Clauses) {
				t.Errorf("%s: section %s clauses %v, margin %v", name, s.ID, margin, want.Clauses)
			}
			if s.Empty != (s.EmptyStatement != "") {
				t.Errorf("%s: section %s empty %t with statement %q", name, s.ID, s.Empty, s.EmptyStatement)
			}
		}
	}
}

func TestPeriodJSONEmptySections(t *testing.T) {
	empties := func(d *PeriodData) []string {
		r, err := BuildPeriodReport(d)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range r.Sections {
			if s.Empty {
				out = append(out, s.ID)
			}
		}
		return out
	}
	reports := periodReports(t)
	for name, want := range map[string][]string{
		"standard":          {"requirements", "anomalies", "limitations"},
		"quiet-stream":      {"requirements", "drift", "anomalies", "limitations"},
		"flaky-limited-gap": {"requirements"},
		"all-empty":         {"requirements", "plans", "fixtures", "configuration", "runs", "performance", "drift", "anomalies", "limitations"},
	} {
		if got := empties(reports[name]); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: empty sections %v, want %v", name, got, want)
		}
	}
}

// TestPeriodJSONSameModelAsHTML: the JSON and the HTML are two encodings of one PeriodData, so the
// identifiers, counts and rates in one are in the other.
func TestPeriodJSONSameModelAsHTML(t *testing.T) {
	d := periodReports(t)["flaky-limited-gap"]
	h, err := RenderPeriodHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	r, err := BuildPeriodReport(d)
	if err != nil {
		t.Fatal(err)
	}
	html := string(h)
	runs := r.Sections[7].Data.(runsData).Runs
	if len(runs) != len(d.Index.Runs) || r.Totals.Runs != d.Totals.Runs {
		t.Fatalf("%d runs in the JSON, %d in the index", len(runs), len(d.Index.Runs))
	}
	for i, run := range runs {
		if run.RunID != d.Index.Runs[i].RunID || run.ManifestSHA256 != d.Index.Runs[i].ManifestSHA256 || !strings.Contains(html, run.RunID) {
			t.Errorf("run %d: %+v", i, run)
		}
	}
	perf := r.Sections[8].Data.(performanceData).Rows[0]
	if perf.ItemCompleteness.Rate == nil || !strings.Contains(html, *perf.ItemCompleteness.Rate) ||
		!strings.Contains(html, *perf.Repeatability.Rate+" ("+strconv.Itoa(perf.Repeatability.Part)+" / "+strconv.Itoa(perf.Repeatability.Whole)+")") {
		t.Errorf("performance %+v not as in the HTML", perf)
	}
	flaky := r.Sections[10].Data.(anomaliesData).Flaky
	if len(flaky) != len(d.Flaky) || !strings.Contains(html, flaky[0].Pattern) {
		t.Errorf("flaky %+v", flaky)
	}
	for _, s := range r.Sections {
		if !strings.Contains(html, "<h2>"+s.Letter+". "+s.Title+"</h2>") {
			t.Errorf("HTML lacks section %s", s.ID)
		}
	}
}

// TestPeriodJSONDeterministic: the same pack gives the same bytes, and the document has no map
// whose order could vary.
func TestPeriodJSONDeterministic(t *testing.T) {
	e := bundletest.Standard(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(3*time.Hour))
	at := bundletest.T0.Add(24 * time.Hour)
	var docs [][]byte
	for i := 0; i < 2; i++ {
		d, err := BuildPeriod(dir, PeriodChecks{}, e.Strict(), at)
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, mustPeriodJSON(t, d), mustPeriodJSON(t, d))
	}
	for i := 1; i < len(docs); i++ {
		if !bytes.Equal(docs[0], docs[i]) {
			t.Fatalf("output %d differs from output 0", i)
		}
	}
	var noMaps func(reflect.Type, string)
	seen := map[reflect.Type]bool{}
	noMaps = func(ty reflect.Type, at string) {
		if seen[ty] {
			return
		}
		seen[ty] = true
		switch ty.Kind() {
		case reflect.Map:
			t.Errorf("%s is a map", at)
		case reflect.Pointer, reflect.Slice:
			noMaps(ty.Elem(), at)
		case reflect.Struct:
			for i := 0; i < ty.NumField(); i++ {
				noMaps(ty.Field(i).Type, at+"."+ty.Field(i).Name)
			}
		}
	}
	noMaps(reflect.TypeOf(PeriodReport{}), "PeriodReport")
	r, err := BuildPeriodReport(goldenPeriodData())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range r.Sections {
		noMaps(reflect.TypeOf(s.Data), s.ID)
	}
}

func TestPeriodJSONRefusesForbiddenWording(t *testing.T) {
	d := goldenPeriodData()
	d.Applied[0].Reason = "The collection method is court-approved."
	if _, err := RenderPeriodJSON(d); err == nil || !strings.Contains(err.Error(), "court-approved") {
		t.Fatalf("err = %v", err)
	}
	saved := PeriodSections
	defer func() { PeriodSections = saved }()
	PeriodSections = append([]PeriodSection(nil), saved...)
	PeriodSections[2].Clauses = nil
	if _, err := RenderPeriodJSON(goldenPeriodData()); err == nil || !strings.Contains(err.Error(), "clause tags") {
		t.Fatalf("section without clause tags: err = %v", err)
	}
	PeriodSections[2].Clauses = []string{"FSR Code 24.5", ClauseNone + "a reason that is not alone"}
	if _, err := RenderPeriodJSON(goldenPeriodData()); err == nil {
		t.Fatal("tags and an explicit none together accepted")
	}
}

// goldenPeriodData is a hand-made period model that fills every field the document has.
func goldenPeriodData() *PeriodData {
	r1, r2, r3 := "run_"+strings.Repeat("1", 32), "run_"+strings.Repeat("2", 32), "run_"+strings.Repeat("3", 32)
	h := func(c string) string { return strings.Repeat(c, 64) }
	stream := "sim/chat.message/sim-chat-core@1.0.0/sim-list-all"
	sig := "MEAN-002|general|m-edited||edited"
	lim := reconcile.Limitation{ID: "sim-edit-flag", Provider: "sim", Rule: "MEAN-002", Kind: "chat.message", Field: "edited",
		Reason: "Test limitation: the edit flag is not exposed.", Source: "https://example.invalid/sim/edit-flag"}
	idx := bundle.Index{Schema: bundle.Schema, BundleID: "bundle_" + strings.Repeat("a", 32), CreatedAt: "2026-12-02T00:00:00Z",
		PeriodFrom: "2026-12-01T00:00:00Z", PeriodTo: "2026-12-02T00:00:00Z", Streams: []string{"quiet/stream", stream},
		Ledger: bundle.LedgerRef{Entries: 4, HeadHash: h("b"), SHA256: h("c")},
		Runs: []bundle.RunRef{{RunID: r1, Stream: stream, At: "2026-12-01T09:00:00Z", Verdict: reconcile.Pass, ManifestSHA256: h("1")},
			{RunID: r2, Stream: stream, At: "2026-12-01T10:00:00Z", Verdict: reconcile.Fail, ManifestSHA256: h("2")},
			{RunID: r3, Stream: stream, At: "2026-12-01T11:00:00Z", Verdict: reconcile.Inconclusive, ManifestSHA256: h("3")}},
		Summary: []bundle.StreamSummary{{Stream: "quiet/stream"}, {Stream: stream, Runs: 3, Pass: 1, Fail: 1, Inconclusive: 1,
			FirstRun: "2026-12-01T09:00:00Z", LastRun: "2026-12-01T11:00:00Z", GapSlots: 1}},
		DriftEvents: []drift.Event{{Stream: stream, Signature: sig, Rule: "MEAN-002", To: drift.Suspected, RunID: r2, At: "2026-12-01T10:00:00Z",
			ConfigChanged: []string{"engine"}}},
		OpenIssues: []drift.Issue{{Stream: stream, Signature: sig, Rule: "MEAN-002", Status: drift.Flaky, FirstSeen: r2, LastSeen: r2,
			Consecutive: 1, Window: []bool{false, true}}},
		Gaps: []bundle.GapRef{{Stream: stream, RecordedAt: "2026-12-01T12:00:00Z", Gap: drift.Gap{From: "2026-12-01T12:00:00Z",
			To: "2026-12-01T12:00:00Z", Slots: 1, Reason: drift.GapSkipped, Detail: "the previous run had not finished"}}},
		Wording: bundle.Wording}
	runs := []PeriodRun{{RunID: r1, Stream: stream, At: "2026-12-01T09:00:00Z", Verdict: reconcile.Pass, VerdictClass: "pass",
		Criteria: &RunCriteria{Outcome: evidence.OutcomeAllMet, Criteria: 2, Met: 2, NotMetIDs: []string{}}},
		{RunID: r2, Stream: stream, At: "2026-12-01T10:00:00Z", Verdict: reconcile.Fail, VerdictClass: "fail", Findings: 1, Rules: "MEAN-002",
			Criteria: &RunCriteria{Outcome: evidence.OutcomeNotAllMet, Criteria: 2, Met: 1, NotMet: 1, NotMetIDs: []string{"AC-MEAN-002"}}},
		{RunID: r3, Stream: stream, At: "2026-12-01T11:00:00Z", Verdict: reconcile.Inconclusive, VerdictClass: "inconclusive", Findings: 2, Rules: "COMP-001 ×2"}}
	return &PeriodData{
		GeneratedAt: "2026-12-03T08:00:00Z", Index: idx, BundleTime: "2026-12-02T00:01:00Z",
		Verify: &bundle.Report{OK: true, Checks: []evidence.Check{{ID: "P01", Title: "Index signature", OK: true, Detail: "1 signature"},
			{ID: "P02", Title: "Publisher key", OK: true, Warning: true, Detail: "the key was not supplied independently"}}},
		Warnings: []string{"P02 Publisher key: the key was not supplied independently"},
		Streams:  []PeriodStream{{StreamSummary: idx.Summary[0], Quiet: true}, {StreamSummary: idx.Summary[1], OpenIssues: 1}},
		Runs:     runs, Events: idx.DriftEvents, Open: idx.OpenIssues, Gaps: idx.Gaps,
		Totals:     bundle.StreamSummary{Stream: "All streams", Runs: 3, Pass: 1, Fail: 1, Inconclusive: 1, GapSlots: 1},
		Continuity: "the earlier pack's ledger is an unchanged prefix", Heads: "covers 3 of 4 entries", HeadsWarning: false,
		Scopes:       []StreamScope{{Stream: "quiet/stream"}, {Stream: stream, Runs: 3, ApplyTo: []string{"Provider \"sim\"."}}},
		DoesNotCover: doesNotCover(),
		Plans: []PlanVersion{{Stream: stream, Fixture: "sim-chat-core@1.0.0", Recipe: "sim-list-all", RuleSet: "rs-1.0.0",
			RuleCatalogueHash: h("d"), EngineVersion: "dev", Acceptance: []string{"No FAIL finding."}, Limitations: []string{lim.ID}, Runs: 3,
			FirstPlan: "2026-12-01T08:59:00Z", LastPlan: "2026-12-01T10:59:00Z"}},
		RuleSets: []string{"rs-1.0.0"},
		Fixtures: []FixtureSummary{{Name: "sim-chat-core", Version: "1.0.0", Provider: "sim", EvidenceType: "chat.message",
			SourceHash: h("e"), ExpectedHash: h("f"), Streams: []string{stream}, Items: 2, Children: 1,
			Kinds: []KindCount{{"chat.message", 2}, {"chat.reaction", 1}}, Stress: []StressCount{{"with right-to-left script", 1}}}},
		Configs: []ConfigVersion{{Stream: stream, SHA256: h("0"), Runs: 2, FirstRun: "2026-12-01T09:00:00Z", LastRun: "2026-12-01T10:00:00Z",
			Engine: "dev (go1.24)", Collector: "sim/1", RuleSet: "rs-1.0.0", Normalizers: "a, b"},
			{Stream: stream, SHA256: h("9"), Runs: 1, FirstRun: "2026-12-01T11:00:00Z", LastRun: "2026-12-01T11:00:00Z",
				Engine: "dev (go1.24)", Collector: "sim/1", RuleSet: "rs-1.0.0", Normalizers: "a, b", Changed: []string{"engine"}}},
		Performance: []PerfRow{{Stream: "quiet/stream", Reference: []string{}, ItemRate: "–", ChildRate: "–", Repeatability: "–"},
			{Stream: stream, Runs: 3, N: 2, ExpectedItems: 4, MatchedItems: 3, ExpectedChildren: 0, MatchedChildren: 0, ItemRate: "75.00%",
				ChildRate: "–", SameSet: 1, Repeatability: "50.00%", Reference: []string{}, DistinctSets: 2}},
		Criteria: []CriteriaStream{{Stream: "quiet/stream", Rows: []CriteriaPeriodRow{}},
			{Stream: stream, Runs: 3, WithoutCriteria: 1, Rows: []CriteriaPeriodRow{
				{ID: "AC-COMP-001", Criterion: "Every expected item in scope is collected.", Versions: 1, Runs: 2, Met: 2},
				{ID: "AC-MEAN-002", Criterion: "No \"Edit state or history lost\" non-conformity.", Versions: 2, Runs: 2, Met: 1, NotMet: 1}}}},
		Flaky:        []FlakyRow{{Stream: stream, Signature: sig, Rule: "MEAN-002", Pattern: "-X", Flips: 1, Window: "-X"}},
		Inconclusive: runs[2:],
		Applied:      []AppliedLimitation{{Limitation: lim, Streams: []string{stream}, Runs: 3}},
		Observed:     []ObservedLimitation{{Stream: stream, Limitation: lim.ID, Rule: "MEAN-002", Signature: sig, Runs: 1, StreamRuns: 3}},
		References:   []Reference{{"EvidenceMesh test methodology v1", "docs/methodology/METHODOLOGY.md", "Formulas (§8)."}},
		Captures:     7,
	}
}

// TestPeriodJSONGolden pins the exact bytes of the document for a hand-made model. Run
// `go test ./internal/report -run TestPeriodJSONGolden -update` after an intended change, and
// bump PeriodReportSchemaURI if the change is incompatible.
func TestPeriodJSONGolden(t *testing.T) {
	saved := version.Version
	version.Version = "v0.0.0-golden"
	defer func() { version.Version = saved }()
	got := mustPeriodJSON(t, goldenPeriodData())
	path := filepath.Join("testdata", "period-report-v1.golden.json")
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path) // #nosec G304 -- fixed test file
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("period report JSON differs from %s (run with -update after an intended change):\n%s", path, got)
	}
}

// A declared listing cap (rule set rs-1.4.0) keeps its access date and position in the JSON, and
// the document still validates; a limitation without them omits both.
func TestPeriodJSONListingCap(t *testing.T) {
	d := goldenPeriodData()
	d.Applied = append(d.Applied, AppliedLimitation{Limitation: reconcile.Limitation{ID: "sim-cap", Provider: "sim", Rule: "COMP-001",
		Kind: "chat.message", Reason: "cap", Source: "https://example.invalid/cap", AccessDate: "2026-12-15", BeyondListingPosition: 25},
		Streams: []string{"s"}, Runs: 1})
	b := mustPeriodJSON(t, d)
	if v := loadPeriodSchema(t); len(v.validate(v.root, decodeJSON(t, b), "$")) != 0 {
		t.Fatal(v.validate(v.root, decodeJSON(t, b), "$"))
	}
	s := string(b)
	if !strings.Contains(s, `"accessDate": "2026-12-15"`) || !strings.Contains(s, `"beyondListingPosition": 25`) ||
		strings.Count(s, `"beyondListingPosition"`) != 1 || strings.Count(s, `"accessDate"`) != 1 {
		t.Errorf("listing cap not in the JSON: %s", s)
	}
}
