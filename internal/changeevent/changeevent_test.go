package changeevent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
	"github.com/hassaankhalid225/evidence-mesh/internal/templates"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// ---- fixtures ---------------------------------------------------------------------------------

// issueOf returns the stream and signature of the drift issue on item m-edited (the env's
// ledger tracks one issue per edited item of the fixture).
func issueOf(t *testing.T, e *bundletest.Env) (string, string) {
	t.Helper()
	l, _, err := ReadLedger(e.Store.LedgerPath())
	if err != nil {
		t.Fatal(err)
	}
	for stream, iss := range l.Tracker.Issues {
		for sig := range iss {
			if sig == "MEAN-002|general|m-edited||edited" {
				return stream, sig
			}
		}
	}
	t.Fatal("no drift issue on m-edited")
	return "", ""
}

// openEnv: baseline, then the edit flag removed twice (confirmed, still open).
func openEnv(t *testing.T) *bundletest.Env {
	t.Helper()
	e := bundletest.New(t)
	e.Run(t, bundletest.T0, sim.DefaultProfile())
	e.Run(t, bundletest.T0.Add(time.Hour), sim.NamedProfiles()["edit-flag-removed"])
	e.Run(t, bundletest.T0.Add(2*time.Hour), sim.NamedProfiles()["edit-flag-removed"])
	return e
}

// watchDir writes a change log with two entries and links one of them to the issue, with a
// rationale that quotes words the wording rules forbid in EvidenceMesh's own text.
func watchDir(t *testing.T, stream, sig string) string {
	t.Helper()
	dir := t.TempDir()
	c := &watch.Chain{}
	for _, ch := range []watch.Change{
		{ID: "000000000000000000000001", Source: "example-rss", Providers: []string{"sim"}, Kind: watch.ChangeFeedItem,
			Title: "Edit history is now validated and guaranteed", Link: "https://example.test/1",
			Published: "2026-12-01T00:00:00Z", ObservedAt: "2026-12-01T09:00:00Z"},
		{ID: "000000000000000000000002", Source: "example-rss", Providers: []string{"sim"}, Kind: watch.ChangeFeedItem,
			Title: "Unrelated", ObservedAt: "2026-12-01T10:00:00Z"},
	} {
		if _, err := c.Append(ch); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Save(watch.ChangeLogPath(dir)); err != nil {
		t.Fatal(err)
	}
	cs, err := watch.LoadChanges(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []watch.Link{
		{ChangeID: "000000000000000000000001", Stream: stream, Signature: sig, Type: watch.LinkCandidate, Linker: "A. Analyst",
			Rationale: "The provider says the method is court-approved and valid; same week as the drift.", At: "2026-12-02T10:00:00Z", FromSuggestion: true},
		{ChangeID: "000000000000000000000002", Stream: stream, Signature: "OTHER|x||| ", Type: watch.LinkDocumented, Linker: "B",
			Rationale: "another issue entirely", At: "2026-12-02T11:00:00Z"},
	} {
		if err := watch.RecordLink(dir, l, cs); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func copyTree(t *testing.T, src string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "copy")
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		b, err := os.ReadFile(p) // #nosec G304 -- test temp dir
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func flip(t *testing.T, path, needle string) {
	t.Helper()
	b, err := os.ReadFile(path) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(b, []byte(needle))
	if i < 0 {
		t.Fatalf("%q not in %s", needle, path)
	}
	b[i+len(needle)-1] ^= 1
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustJSON(t *testing.T, ev *ChangeEvent) []byte {
	t.Helper()
	b, err := JSON(ev)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mustHTML(t *testing.T, ev *ChangeEvent) []byte {
	t.Helper()
	b, err := RenderHTML(ev)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ---- content ----------------------------------------------------------------------------------

func TestFromStoreResolvedIssue(t *testing.T) {
	e := bundletest.Standard(t)
	stream, sig := issueOf(t, e)
	ev, err := FromStore(e.Store.Root, stream, sig, "", e.Strict())
	if err != nil {
		t.Fatal(err)
	}
	rule, _ := reconcile.RuleByID("MEAN-002")
	if ev.WhatChanged.Rule != (Rule{ID: rule.ID, Name: rule.Name, FiresWhen: rule.FiresWhen, InCatalogue: true}) || ev.WhatChanged.Signature != sig {
		t.Errorf("what changed: %+v", ev.WhatChanged)
	}
	if ev.Classification != (Classification{Severity: string(rule.Severity), Class: string(rule.Class), ErrorCategory: string(rule.Category)}) {
		t.Errorf("classification: %+v", ev.Classification)
	}
	a := ev.Affected
	if a.Stream != stream || a.Provider != "sim" || a.EvidenceType == "" || a.Fixture == "" || a.Recipe == "" ||
		len(a.Assertions) != 1 || a.Assertions[0].ID != sig || a.Assertions[0].Rule != "MEAN-002" || a.Assertions[0].ItemKey == "" {
		t.Errorf("affected: %+v", a)
	}
	// History: the three transitions of runs 1–3, with their ledger entries (seq = run index).
	if len(ev.History) != 3 {
		t.Fatalf("history: %+v", ev.History)
	}
	for i, h := range ev.History {
		want := []string{"suspected", "confirmed", "resolved"}[i]
		if h.LedgerEntry != i+1 || h.RunID != e.Runs[i+1] || h.To != want || len(h.ManifestSHA256) != 64 || h.ConfigChanged == nil {
			t.Errorf("history[%d]: %+v", i, h)
		}
	}
	if ev.History[0].From != "none" {
		t.Errorf("first transition from %q", ev.History[0].From)
	}
	s := ev.Status
	if s.Current != "resolved" || s.ResolvedAt == nil || *s.ResolvedAt != ev.History[2].At || s.OpenSince != ev.History[0].At ||
		s.AgeTo != AgeToResolvedAt || s.FirstSeenRun != e.Runs[1] || s.ConfirmedInRun != e.Runs[2] || s.LastSeenRun != e.Runs[2] {
		t.Errorf("status: %+v", s)
	}
	// Two hours between the suspected and the resolving run (time-stamps a few seconds apart).
	if s.AgeSeconds < 7100 || s.AgeSeconds > 7300 || !strings.HasPrefix(s.Age, "2 hours") {
		t.Errorf("age %d %q", s.AgeSeconds, s.Age)
	}
	if ev.Source.Ledger.Entries != 4 || len(ev.Source.Ledger.HeadHash) != 64 || len(ev.Source.Ledger.SHA256) != 64 ||
		ev.Source.Ledger.Time < ev.History[2].At || !ev.Source.RunPacks.Verified || ev.Source.RuleSet != reconcile.RuleSetVersion {
		t.Errorf("source: %+v", ev.Source)
	}
	if len(ev.Runs) != 3 || ev.Runs[0].RunID != e.Runs[1] || ev.Runs[0].LedgerEntry != 1 || ev.Runs[0].Verdict != "FAIL" ||
		ev.Runs[0].ManifestSHA256 != ev.History[0].ManifestSHA256 || len(ev.Runs[0].TrustWarnings) != 0 {
		t.Errorf("runs: %+v", ev.Runs)
	}
	c := ev.Configuration
	if c.Answer != ConfigUnchanged || c.Baseline == nil || c.Baseline.RunID != e.Runs[0] || c.FirstSeen.RunID != e.Runs[1] ||
		!c.Baseline.Recorded || c.Baseline.SHA256 != c.FirstSeen.SHA256 || len(c.Changed) != 0 || c.Detail == "" {
		t.Errorf("configuration: %+v", c)
	}
	if ev.ProviderChanges.State != ChangesNotSupplied || len(ev.ProviderChanges.Links) != 0 {
		t.Errorf("provider changes: %+v", ev.ProviderChanges)
	}
	if ev.RecommendedAction.Text != RecommendedActions["MEAN-002"] || ev.RecommendedAction.Rule != "MEAN-002" {
		t.Errorf("recommended action: %+v", ev.RecommendedAction)
	}
	if ev.ID != IssueID(stream, sig) || !regexp.MustCompile(`^ce_[0-9a-f]{32}$`).MatchString(ev.ID) {
		t.Errorf("id %q", ev.ID)
	}
}

func TestFromStoreOpenIssueAndLinks(t *testing.T) {
	e := openEnv(t)
	stream, sig := issueOf(t, e)
	ev, err := FromStore(e.Store.Root, stream, sig, watchDir(t, stream, sig), e.Strict())
	if err != nil {
		t.Fatal(err)
	}
	s := ev.Status
	if s.Current != "confirmed" || s.ResolvedAt != nil || s.AgeTo != AgeToLedgerTime || ev.Source.Ledger.Time != ev.History[1].At {
		t.Errorf("status: %+v, ledger time %s", s, ev.Source.Ledger.Time)
	}
	if s.AgeSeconds < 3500 || s.AgeSeconds > 3700 || !strings.Contains(s.Meaning, "2 or more consecutive") {
		t.Errorf("age %d, meaning %q", s.AgeSeconds, s.Meaning)
	}
	// Only the link recorded for this issue, with the linker and rationale verbatim.
	pc := ev.ProviderChanges
	if pc.State != ChangesVerified || len(pc.Links) != 1 {
		t.Fatalf("provider changes: %+v", pc)
	}
	l := pc.Links[0]
	if l.Linker != "A. Analyst" || l.Rationale != "The provider says the method is court-approved and valid; same week as the drift." ||
		l.Type != "candidate" || !l.FromSuggestion || l.Change.Title != "Edit history is now validated and guaranteed" || l.Change.Link != "https://example.test/1" {
		t.Errorf("link: %+v", l)
	}
	// Verbatim third-party text is not ours: it does not trip the wording lint, and it is shown
	// in quotation marks.
	page := string(mustHTML(t, ev))
	for _, want := range []string{"“A. Analyst”", "“The provider says the method is court-approved and valid; same week as the drift.”",
		"“Edit history is now validated and guaranteed”", `href="https://example.test/1"`} {
		if !strings.Contains(page, want) {
			t.Errorf("HTML lacks %s", want)
		}
	}
}

// ---- schema -----------------------------------------------------------------------------------

// validator implements the subset of JSON Schema the schema file uses (the same subset as the
// API's contract test). An unknown keyword fails, so the schema can never be weaker than it reads.
type validator struct{ root map[string]any }

var schemaKeywords = map[string]bool{"$ref": true, "type": true, "enum": true, "required": true, "properties": true,
	"additionalProperties": true, "items": true, "oneOf": true, "pattern": true, "minimum": true, "format": true, "description": true}

func loadSchema(t *testing.T) *validator {
	t.Helper()
	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(Schema()))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		t.Fatal(err)
	}
	if root["$schema"] != "https://json-schema.org/draft/2020-12/schema" || root["$id"] != SchemaURI {
		t.Fatalf("schema header: %v %v", root["$schema"], root["$id"])
	}
	return &validator{root: root}
}

func (v *validator) validate(schema map[string]any, x any, at string) []string {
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
		if !schemaKeywords[k] && !rootOnly {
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
			matched = matched || jsonType(x, ty)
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
		if items, ok := schema["items"].(map[string]any); ok {
			for i, e := range y {
				errs = append(errs, v.validate(items, e, fmt.Sprintf("%s[%d]", at, i))...)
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

func jsonType(x any, ty string) bool {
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

func decode(t *testing.T, b []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// events builds every kind of event the tests use: resolved, open with links, ledger only.
func events(t *testing.T) map[string]*ChangeEvent {
	t.Helper()
	out := map[string]*ChangeEvent{}
	std := bundletest.Standard(t)
	stream, sig := issueOf(t, std)
	var err error
	if out["resolved"], err = FromStore(std.Store.Root, stream, sig, "", std.Strict()); err != nil {
		t.Fatal(err)
	}
	if out["ledger-only"], err = FromLedgerFile(std.Store.LedgerPath(), stream, sig, ""); err != nil {
		t.Fatal(err)
	}
	if out["shipped-trust"], err = FromStore(std.Store.Root, stream, sig, "", evidence.VerifyOptions{}); err != nil {
		t.Fatal(err)
	}
	open := openEnv(t)
	stream, sig = issueOf(t, open)
	if out["open-linked"], err = FromStore(open.Store.Root, stream, sig, watchDir(t, stream, sig), open.Strict()); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOutputValidatesAgainstSchema(t *testing.T) {
	v := loadSchema(t)
	for name, ev := range events(t) {
		if errs := v.validate(v.root, decode(t, mustJSON(t, ev)), "$"); len(errs) != 0 {
			t.Errorf("%s: %s", name, strings.Join(errs, "\n"))
		}
	}
	// Every $defs entry is used, and every struct field has a schema property (the validator's
	// additionalProperties: false already fails an undeclared output field).
	raw := string(Schema())
	for name := range v.root["$defs"].(map[string]any) {
		if !strings.Contains(raw, `"#/$defs/`+name+`"`) {
			t.Errorf("$defs/%s is not used", name)
		}
	}
}

func TestSchemaRejects(t *testing.T) {
	v := loadSchema(t)
	ev := events(t)["open-linked"]
	base := mustJSON(t, ev)
	for name, mutate := range map[string]func(m map[string]any){
		"customer value set": func(m map[string]any) {
			m["customerDecisions"].(map[string]any)["potentialToInfluenceResults"].(map[string]any)["value"] = "no"
		},
		"customer field missing": func(m map[string]any) { delete(m["customerDecisions"].(map[string]any), "impactDecision") },
		"supplied by us": func(m map[string]any) {
			m["customerDecisions"].(map[string]any)["actions"].(map[string]any)["suppliedBy"] = "evidencemesh"
		},
		"undeclared field":      func(m map[string]any) { m["verdict"] = "valid" },
		"history entry missing": func(m map[string]any) { delete(m["history"].([]any)[0].(map[string]any), "ledgerEntry") },
		"bad status":            func(m map[string]any) { m["status"].(map[string]any)["current"] = "fixed" },
		"wrong schema":          func(m map[string]any) { m["schema"] = "https://evidencemesh.io/schemas/change-event/v2" },
		"bad run id":            func(m map[string]any) { m["history"].([]any)[0].(map[string]any)["runId"] = "run_x" },
	} {
		m := decode(t, base).(map[string]any)
		mutate(m)
		if errs := v.validate(v.root, m, "$"); len(errs) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
}

// ---- customer fields --------------------------------------------------------------------------

func TestCustomerFieldsAlwaysEmpty(t *testing.T) {
	// The struct, the schema and the output agree on the set of customer fields.
	var structFields []string
	for _, f := range customerFields(NewCustomerDecisions()) {
		structFields = append(structFields, f.name)
	}
	v := loadSchema(t)
	props := v.root["properties"].(map[string]any)["customerDecisions"].(map[string]any)["properties"].(map[string]any)
	var schemaFields []string
	for k := range props {
		if k != "note" {
			schemaFields = append(schemaFields, k)
		}
	}
	sort.Strings(structFields)
	sort.Strings(schemaFields)
	if !reflect.DeepEqual(structFields, schemaFields) || len(structFields) < 8 {
		t.Fatalf("customer fields: struct %v, schema %v", structFields, schemaFields)
	}
	for _, want := range []string{"potentialToInfluenceResults", "impactDecision"} {
		if !strings.Contains(strings.Join(structFields, " "), want) {
			t.Errorf("no customer field %s", want)
		}
	}
	for name, ev := range events(t) {
		cd := decode(t, mustJSON(t, ev)).(map[string]any)["customerDecisions"].(map[string]any)
		for k, f := range cd {
			if k == "note" {
				continue
			}
			field := f.(map[string]any)
			if v, ok := field["value"]; !ok || v != nil || field["suppliedBy"] != SuppliedByCustomer || field["label"] == "" {
				t.Errorf("%s: customer field %s = %v", name, k, field)
			}
		}
		page := string(mustHTML(t, ev))
		if n := strings.Count(page, `<td class="entry"></td>`); n != len(structFields) {
			t.Errorf("%s: %d empty customer entry cells, want %d", name, n, len(structFields))
		}
	}
	// A value in any customer field is refused by Validate and by both renderers.
	ev := events(t)["resolved"]
	val := "no potential"
	rv := reflect.ValueOf(&ev.CustomerDecisions).Elem()
	for i := 0; i < rv.NumField(); i++ {
		f, ok := rv.Field(i).Interface().(CustomerField)
		if !ok {
			continue
		}
		bad := *ev
		cdv := reflect.ValueOf(&bad.CustomerDecisions).Elem()
		f.Value = &val
		cdv.Field(i).Set(reflect.ValueOf(f))
		if err := Validate(&bad); !errors.Is(err, ErrCustomerField) {
			t.Errorf("%s: Validate = %v", rv.Type().Field(i).Name, err)
		}
		if _, err := JSON(&bad); err == nil {
			t.Errorf("%s: JSON accepted a value", rv.Type().Field(i).Name)
		}
		if _, err := RenderHTML(&bad); err == nil {
			t.Errorf("%s: HTML accepted a value", rv.Type().Field(i).Name)
		}
	}
	unmarked := *ev
	unmarked.CustomerDecisions.Actions.SuppliedBy = "evidencemesh"
	if Validate(&unmarked) == nil {
		t.Error("a customer field not marked as supplied by the customer was accepted")
	}
}

// ---- determinism ------------------------------------------------------------------------------

func TestDeterministic(t *testing.T) {
	e := openEnv(t)
	stream, sig := issueOf(t, e)
	wd := watchDir(t, stream, sig)
	build := func(root, wdir string) ([]byte, []byte) {
		ev, err := FromStore(root, stream, sig, wdir, e.Strict())
		if err != nil {
			t.Fatal(err)
		}
		return mustJSON(t, ev), mustHTML(t, ev)
	}
	j1, h1 := build(e.Store.Root, wd)
	j2, h2 := build(e.Store.Root, wd)
	// A copy of the store and the watch directory elsewhere: no path, clock or order leaks in.
	j3, h3 := build(copyTree(t, e.Store.Root), copyTree(t, wd))
	if !bytes.Equal(j1, j2) || !bytes.Equal(j1, j3) || !bytes.Equal(h1, h2) || !bytes.Equal(h1, h3) {
		t.Fatal("the same inputs gave different bytes")
	}
	if !bytes.HasSuffix(j1, []byte("}\n")) || bytes.Count(j1, []byte("\n  \"")) < 10 {
		t.Errorf("JSON is not indented with a trailing newline")
	}
	for _, s := range [][]byte{j1, h1} {
		if bytes.Contains(s, []byte(e.Store.Root)) || bytes.Contains(s, []byte(wd)) {
			t.Error("output contains a local path")
		}
	}
	// A run added later changes the ledger time, the head and the age, nothing about the past.
	e.Run(t, bundletest.T0.Add(5*time.Hour), sim.NamedProfiles()["edit-flag-removed"])
	j4, _ := build(e.Store.Root, wd)
	var a, b ChangeEvent
	if err := json.Unmarshal(j1, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(j4, &b); err != nil {
		t.Fatal(err)
	}
	if b.Source.Ledger.HeadHash == a.Source.Ledger.HeadHash || b.Status.AgeSeconds <= a.Status.AgeSeconds ||
		!reflect.DeepEqual(a.History, b.History) || a.ID != b.ID || a.Status.OpenSince != b.Status.OpenSince {
		t.Errorf("after a later run: %+v vs %+v", a.Status, b.Status)
	}
}

// ---- wording ----------------------------------------------------------------------------------

func TestWordingLint(t *testing.T) {
	for name, ev := range events(t) {
		if p := Lint(ev); len(p) != 0 {
			t.Errorf("%s: %+v", name, p)
		}
		// The HTML passes the report lint on its own wording (verbatim text removed) ...
		sc, err := scrubbed(ev)
		if err != nil {
			t.Fatal(err)
		}
		probe, err := report.ExecuteTemplate("changeevent.html.tmpl", htmlFuncs, sc)
		if err != nil {
			t.Fatal(err)
		}
		if v := report.LintHTML(string(probe)); len(v) != 0 {
			t.Errorf("%s: HTML: %+v", name, v)
		}
		if v := templates.LintValidity(htmlText(string(probe))); len(v) != 0 {
			t.Errorf("%s: HTML validity: %+v", name, v)
		}
		page := string(mustHTML(t, ev))
		if strings.Contains(strings.ToLower(page), "<script") || !strings.Contains(html.UnescapeString(page), Notice) {
			t.Errorf("%s: page has a script or lacks the notice", name)
		}
	}
	// Our own text with a forbidden term is refused by both renderers.
	for _, mutate := range []func(ev *ChangeEvent){
		func(ev *ChangeEvent) { ev.RecommendedAction.Text = "Your method is validated." },
		func(ev *ChangeEvent) { ev.Status.Meaning = "The collection is reliable." },
		func(ev *ChangeEvent) { ev.CustomerDecisions.ImpactDecision.Label = "Admissible?" },
	} {
		ev := *events(t)["resolved"]
		mutate(&ev)
		if _, err := JSON(&ev); err == nil {
			t.Errorf("JSON accepted forbidden wording: %+v", ev.RecommendedAction)
		}
		if _, err := RenderHTML(&ev); err == nil {
			t.Error("HTML accepted forbidden wording")
		}
	}
}

func TestRecommendedActions(t *testing.T) {
	prescriptive := regexp.MustCompile(`(?i)\b(must|should|shall|invalid|invalidates?|unfit|not fit|stop|do not use|unusable|unreliable)\b`)
	for _, r := range reconcile.Rules() {
		s, ok := RecommendedActions[r.ID]
		if !ok {
			t.Errorf("%s: no recommended action", r.ID)
			continue
		}
		if !strings.HasPrefix(s, "Consider ") || !strings.HasSuffix(s, ".") || strings.Count(s, ". ") != 0 {
			t.Errorf("%s: not one sentence starting with \"Consider\": %q", r.ID, s)
		}
		if m := prescriptive.FindString(s); m != "" {
			t.Errorf("%s: prescriptive or judging word %q: %q", r.ID, m, s)
		}
		if v := report.LintText(s); len(v) != 0 {
			t.Errorf("%s: %+v", r.ID, v)
		}
		if v := templates.LintValidity(s); len(v) != 0 {
			t.Errorf("%s: %+v", r.ID, v)
		}
	}
	if len(RecommendedActions) != len(reconcile.Rules()) {
		t.Errorf("%d recommended actions for %d rules", len(RecommendedActions), len(reconcile.Rules()))
	}
	if RecommendedActionFor("NOPE-001") != recommendedActionUnknown || len(templates.LintValidity(recommendedActionUnknown)) != 0 {
		t.Error("unknown rule")
	}
}

// ---- refusal ----------------------------------------------------------------------------------

func TestRefusesUnverifiedInput(t *testing.T) {
	e := bundletest.Standard(t)
	stream, sig := issueOf(t, e)
	opts := e.Strict()

	// A tampered ledger: nothing is built, from the store or from the ledger file.
	badLedger := copyTree(t, e.Store.Root)
	flip(t, filepath.Join(badLedger, "ledger.jsonl"), `"verdict":"P`)
	if _, err := FromStore(badLedger, stream, sig, "", opts); !errors.Is(err, templates.ErrNotVerified) {
		t.Errorf("tampered ledger (store): %v", err)
	}
	if _, err := FromLedgerFile(filepath.Join(badLedger, "ledger.jsonl"), stream, sig, ""); !errors.Is(err, templates.ErrNotVerified) {
		t.Errorf("tampered ledger (file): %v", err)
	}
	if _, err := FromLedgerFile(filepath.Join(t.TempDir(), "missing.jsonl"), stream, sig, ""); !errors.Is(err, templates.ErrNotVerified) {
		t.Errorf("missing ledger: %v", err)
	}
	// A tampered run pack of a run that recorded a transition.
	badPack := copyTree(t, e.Store.Root)
	flip(t, filepath.Join(badPack, "runs", e.Runs[2], evidence.FileCollection), `"items":[{`)
	if _, err := FromStore(badPack, stream, sig, "", opts); !errors.Is(err, templates.ErrNotVerified) {
		t.Errorf("tampered pack: %v", err)
	}
	// A pack missing from the store.
	noPack := copyTree(t, e.Store.Root)
	if err := os.Rename(filepath.Join(noPack, "runs", e.Runs[1]), filepath.Join(noPack, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	if _, err := FromStore(noPack, stream, sig, "", opts); !errors.Is(err, templates.ErrNotVerified) {
		t.Errorf("missing pack: %v", err)
	}
	// A pack signed by a key the verifier does not trust.
	other := bundletest.New(t)
	if _, err := FromStore(e.Store.Root, stream, sig, "", other.Strict()); !errors.Is(err, templates.ErrNotVerified) {
		t.Errorf("untrusted key: %v", err)
	}
	// A tampered link log.
	wd := watchDir(t, stream, sig)
	flip(t, watch.LinkLogPath(wd), `"linker":"A`)
	if _, err := FromStore(e.Store.Root, stream, sig, wd, opts); !errors.Is(err, templates.ErrNotVerified) {
		t.Errorf("tampered link log: %v", err)
	}
	// An issue the ledger does not track.
	if _, err := FromStore(e.Store.Root, stream, "MEAN-001|x|y||z", "", opts); !errors.Is(err, ErrNoIssue) {
		t.Errorf("unknown issue: %v", err)
	}
	if _, err := FromLedgerFile(e.Store.LedgerPath(), "nope", sig, ""); !errors.Is(err, ErrNoIssue) {
		t.Errorf("unknown stream: %v", err)
	}
	// From the ledger alone: built, and it says the packs were not checked.
	ev, err := FromLedgerFile(e.Store.LedgerPath(), stream, sig, "")
	if err != nil {
		t.Fatal(err)
	}
	if ev.Source.RunPacks.Verified || len(ev.Runs) != 0 || len(ev.History) != 3 {
		t.Errorf("ledger only: %+v %+v", ev.Source.RunPacks, ev.Runs)
	}
	// Build itself refuses facts that do not match the ledger, or that are missing.
	l, sum, err := ReadLedger(e.Store.LedgerPath())
	if err != nil {
		t.Fatal(err)
	}
	runs, err := VerifyRuns(l, e.Store, stream, sig, opts)
	if err != nil {
		t.Fatal(err)
	}
	wrong := append([]templates.RunFacts(nil), runs...)
	wrong[0].ManifestSHA256 = strings.Repeat("0", 64)
	if _, err := Build(Input{Ledger: l, LedgerSHA256: sum, Stream: stream, Signature: sig, Runs: wrong, RunPacksVerified: true}); !errors.Is(err, templates.ErrNotVerified) {
		t.Errorf("mismatched run facts: %v", err)
	}
	if _, err := Build(Input{Ledger: l, LedgerSHA256: sum, Stream: stream, Signature: sig, Runs: runs[:2], RunPacksVerified: true}); err == nil {
		t.Error("missing run facts accepted")
	}
	if _, err := Build(Input{Ledger: l, Stream: stream, Signature: sig, Runs: runs}); err == nil {
		t.Error("run facts without RunPacksVerified accepted")
	}
}

func TestFormatAge(t *testing.T) {
	for sec, want := range map[int64]string{0: "less than a minute", 59: "less than a minute", 60: "1 minute",
		3600: "1 hour", 7260: "2 hours 1 minute", 90061: "1 day 1 hour 1 minute", 172800: "2 days"} {
		if got := FormatAge(sec); got != want {
			t.Errorf("FormatAge(%d) = %q, want %q", sec, got, want)
		}
	}
}

// The status meaning uses the ledger's own policy.
func TestStatusMeaning(t *testing.T) {
	p := drift.Policy{Confirmations: 3, FlakyWindow: 8, FlakyFlips: 4}
	for s, want := range map[drift.Status]string{drift.Suspected: "3 consecutive", drift.Confirmed: "3 or more",
		drift.Flaky: "at least 4 times within the last 8", drift.Resolved: "absent"} {
		if got := statusMeaning(s, p); !strings.Contains(got, want) || len(templates.LintValidity(got)) != 0 {
			t.Errorf("%s: %q", s, got)
		}
	}
}

// PRD FR-EVD-04 / FR-DRF-06: "Did our configuration change?" answers yes for a changed build
// digest or dependency list, and no when only the TSA identity differs (it cannot change what a
// run collects).
func TestConfigurationAttributionBuildAndTSA(t *testing.T) {
	cfg := func(build, deps, tsa string) map[string]string {
		return map[string]string{"recipe": "r", "build": build, "dependencies": deps, "tsa": tsa}
	}
	for _, c := range []struct {
		name    string
		first   map[string]string
		answer  string
		changed []string
	}{
		{"build digest", cfg("b2", "d1", "t1"), ConfigChanged, []string{"build"}},
		{"dependency versions", cfg("b1", "d2", "t1"), ConfigChanged, []string{"dependencies"}},
		{"TSA only", cfg("b1", "d1", "t2"), ConfigUnchanged, []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := &drift.Ledger{Entries: []drift.Entry{
				{Observation: drift.Observation{Stream: "s", RunID: "run_a", Verdict: reconcile.Pass, Config: cfg("b1", "d1", "t1")}},
				{Observation: drift.Observation{Stream: "s", RunID: "run_b", Verdict: reconcile.Fail, Config: c.first}},
			}}
			got := configuration(l, "s", "run_b")
			if got.Answer != c.answer || !reflect.DeepEqual(got.Changed, c.changed) {
				t.Fatalf("answer %s changed %v, want %s %v", got.Answer, got.Changed, c.answer, c.changed)
			}
		})
	}
}
