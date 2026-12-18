package recipe_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/recipe"
)

// goldenHashes pins the canonical hash (recipe.Hash, the "recipe" fingerprint component) of every
// built-in recipe file. A change to a built-in recipe changes a pinned hash on purpose: update the
// value here in the same commit, and note it in CHANGELOG.md, because runs made with the new recipe
// show "recipe" as our own configuration change in drift attribution (PRD FR-DRF-06).
var goldenHashes = map[string]string{
	"gmail-messages-list-raw.yaml": "8c270cf3839434d162a3370cd06ab89b97d49e289d4f6f2bc438c5bd55c7fe73",
	"gmail-messages-list.yaml":     "85c953409395d592877c6a83badb1200ac849312a779f4d2c6019b51820b0590",
	"m365-mail-list.yaml":          "71e48e66d376e790914524c49be7ca8e67320c9834c4faa3c8415fb002cfbe94",
	"sim-export-all-chat.yaml":     "eab9ce57508568607d16a4a7ae39b2eaddfd6ba931bd26092435cb834be1d745",
	"sim-export-all-files.yaml":    "49be07ac35ea24914d3247c47283b7394c024ed78b8202761c812a0a9a0c0aa9",
	"sim-export-all-mail.yaml":     "3b31cb8904540d6b736add0b52e5a158c29ea985d91f91991782fdb897e8c884",
	"sim-list-all-chat.yaml":       "8b9049b2a97b358e8c5c488abef33d9b3b481de52167b2b3da278f242dad9c8d",
	"sim-list-all-files.yaml":      "e1489bc491b65aa737683fbbb65fccf5b12e9cf9c293c99f1ee75450a1f5bfec",
	"sim-list-all-mail.yaml":       "2c88785a133fa2f76d54c013bdae48f664cefb4d132ef3288b55c76552eaea3c",
	"slack-history.yaml":           "6df61eabc417902f3922ef2684ffa9be254928b30b1c29c7426d4511b8a24422",
}

func TestBuiltinRecipesGolden(t *testing.T) {
	bs, err := recipe.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var files []string
	for _, b := range bs {
		files = append(files, b.File)
		r := b.Document.Recipe()
		h, err := recipe.Hash(r)
		if err != nil {
			t.Fatal(err)
		}
		if goldenHashes[b.File] != h {
			t.Errorf("%s: recipe hash %s, pinned %q", b.File, h, goldenHashes[b.File])
		}
		id := r.Provider + "/" + r.Name + "/" + r.EvidenceType
		if seen[id] {
			t.Errorf("%s: a second built-in recipe %s", b.File, id)
		}
		seen[id] = true
		// Every declared parameter of FR-REC-01 is present.
		if r.Endpoint == "" || r.IDType == "" || r.Provider == "" || r.EvidenceType == "" || r.Method == "" {
			t.Errorf("%s: incomplete recipe %+v", b.File, r)
		}
		if got, err := recipe.Lookup(r.Provider, r.Name, r.EvidenceType); err != nil || !reflect.DeepEqual(got, r) {
			t.Errorf("Lookup(%s) = %+v, %v", id, got, err)
		}
	}
	var want []string
	for f := range goldenHashes {
		want = append(want, f)
	}
	sort.Strings(want)
	if !reflect.DeepEqual(files, want) {
		t.Errorf("built-in files %v, pinned %v", files, want)
	}
	if _, err := recipe.Lookup("sim", "sim-list-all", "contacts"); err == nil {
		t.Error("Lookup found a recipe for an evidence type no built-in declares")
	}
}

// Every collection method a provider declares reads an endpoint of its own allow-list, and every
// provider has at least one method (PRD FR-REC-01, FR-REC-02).
func TestProviderMethodsOnAllowList(t *testing.T) {
	for name, p := range recipe.Providers() {
		if len(p.Methods) == 0 || p.Endpoints.Provider != name {
			t.Errorf("%s: %d methods, allow-list of %q", name, len(p.Methods), p.Endpoints.Provider)
		}
		for _, m := range p.Methods {
			if !recipe.OnAllowList(p.Endpoints, m.Endpoint) || m.IDType == "" || m.Doc == "" || m.MaxPageSize < 0 {
				t.Errorf("%s method %q: %+v", name, m.Method, m)
			}
		}
	}
}

const valid = `apiVersion: evidencemesh.io/v1
kind: Recipe
metadata:
  name: sim-list-some
spec:
  provider: sim
  evidenceType: mail
  method: list
  endpoint: GET /api/containers/{containerId}/items
  containers: [inbox, archive]
  pageSize: 25
  idType: item-id
  settleMillis: 2000
  includeDeleted: false
  includeHistory: true
  downloadContent: false
`

func TestParseValid(t *testing.T) {
	d, err := recipe.Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	want := provider.Recipe{Name: "sim-list-some", Provider: "sim", EvidenceType: "mail", Method: "list",
		Endpoint: "GET /api/containers/{containerId}/items", Containers: []string{"inbox", "archive"}, PageSize: 25,
		IDType: "item-id", SettleMillis: 2000, IncludeHistory: true}
	if got := d.Recipe(); !reflect.DeepEqual(got, want) {
		t.Errorf("recipe %+v", got)
	}
	// JSON is YAML: the same document written as JSON gives the same recipe.
	var generic any
	if err := yaml.Unmarshal([]byte(valid), &generic); err != nil {
		t.Fatal(err)
	}
	j, _ := json.Marshal(generic)
	dj, err := recipe.Parse(j)
	if err != nil || !reflect.DeepEqual(dj.Recipe(), want) {
		t.Errorf("JSON form: %+v, %v", dj, err)
	}
}

// mutate replaces old with new in the valid document (exactly once).
func mutate(t *testing.T, old, new string) string {
	t.Helper()
	if strings.Count(valid, old) != 1 {
		t.Fatalf("%q is not in the valid document once", old)
	}
	return strings.Replace(valid, old, new, 1)
}

// invalidDocs are documents Parse must refuse, with a word the error must contain.
func invalidDocs(t *testing.T) map[string][2]string {
	return map[string][2]string{
		"unknown key":         {mutate(t, "  pageSize: 25\n", "  pageSize: 25\n  pages: 3\n"), "pages"},
		"missing endpoint":    {mutate(t, "  endpoint: GET /api/containers/{containerId}/items\n", ""), "endpoint"},
		"missing pageSize":    {mutate(t, "  pageSize: 25\n", ""), "pageSize"},
		"missing settle":      {mutate(t, "  settleMillis: 2000\n", ""), "settleMillis"},
		"missing idType":      {mutate(t, "  idType: item-id\n", ""), "idType"},
		"missing bool":        {mutate(t, "  downloadContent: false\n", ""), "downloadContent"},
		"wrong apiVersion":    {mutate(t, "evidencemesh.io/v1", "evidencemesh.io/v2"), "apiVersion"},
		"wrong kind":          {mutate(t, "kind: Recipe", "kind: FixtureSet"), "kind"},
		"bad name":            {mutate(t, "name: sim-list-some", "name: Sim List"), "metadata.name"},
		"unknown provider":    {mutate(t, "provider: sim", "provider: dropbox"), "provider"},
		"unknown method":      {mutate(t, "method: list", "method: delta"), "method"},
		"other endpoint":      {mutate(t, "GET /api/containers/{containerId}/items", "GET /api/containers/{containerId}/export"), "endpoint"},
		"off the allow-list":  {mutate(t, "GET /api/containers/{containerId}/items", "GET /api/everything"), "allow-list"},
		"seed endpoint":       {mutate(t, "GET /api/containers/{containerId}/items", "POST /api/containers"), "allow-list"},
		"wrong idType":        {mutate(t, "idType: item-id", "idType: ImmutableId"), "idType"},
		"page size too big":   {mutate(t, "pageSize: 25", "pageSize: 1000"), "pageSize"},
		"page size 0":         {mutate(t, "pageSize: 25", "pageSize: 0"), "pageSize"},
		"settle not window":   {mutate(t, "settleMillis: 2000", "settleMillis: 1000"), "settle"},
		"query":               {mutate(t, "  idType: item-id\n", "  idType: item-id\n  query: \"from:x\"\n"), "query"},
		"date range":          {mutate(t, "  idType: item-id\n", "  idType: item-id\n  dateRange: {from: \"2026-01-01T00:00:00Z\"}\n"), "date range"},
		"empty date range":    {mutate(t, "  idType: item-id\n", "  idType: item-id\n  dateRange: {}\n"), "dateRange"},
		"bad date":            {mutate(t, "  idType: item-id\n", "  idType: item-id\n  dateRange: {from: \"2026-01-01\"}\n"), "dateRange"},
		"duplicate container": {mutate(t, "[inbox, archive]", "[inbox, inbox]"), "containers"},
		"string page size":    {mutate(t, "pageSize: 25", "pageSize: \"25\""), "pageSize"},
		"float page size":     {mutate(t, "pageSize: 25", "pageSize: 25.0"), "float"},
		"null":                {mutate(t, "idType: item-id", "idType:"), "null"},
		"bool as string":      {mutate(t, "includeHistory: true", "includeHistory: \"true\""), "includeHistory"},
		"number as name":      {mutate(t, "evidenceType: mail", "evidenceType: 7"), "evidenceType"},
		"duplicate key":       {mutate(t, "  method: list\n", "  method: list\n  method: list\n"), "method"},
		"anchor":              {mutate(t, "  pageSize: 25\n", "  pageSize: &n 25\n"), "anchor"},
		"two documents":       {valid + "---\n" + valid, "document"},
	}
}

func TestParseRefuses(t *testing.T) {
	for name, c := range invalidDocs(t) {
		t.Run(name, func(t *testing.T) {
			_, err := recipe.Parse([]byte(c[0]))
			if err == nil || !strings.Contains(err.Error(), c[1]) {
				t.Errorf("error %v, want one naming %q", err, c[1])
			}
		})
	}
}

// --- JSON Schema (recipe-v1.schema.json) ----------------------------------------------------------

// The schema is kept in step with the loader as the fixture schema is (internal/fixture
// schema_test.go): every built-in recipe validates; a document the schema refuses is refused by
// Parse too (the schema is never stricter); structural mistakes the schema can express are
// refused by both; and its properties are exactly the yaml keys of the Go types. No JSON Schema
// library is a module dependency (ADR-0010), so the validator below implements only the keywords
// the schema uses and fails on any other.

var keywords = map[string]bool{"type": true, "const": true, "enum": true, "required": true, "properties": true,
	"additionalProperties": true, "items": true, "pattern": true, "minimum": true, "minLength": true,
	"minProperties": true, "uniqueItems": true, "description": true}

func loadSchema(t *testing.T) map[string]any {
	t.Helper()
	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(recipe.Schema()))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		t.Fatal(err)
	}
	if root["$schema"] != "https://json-schema.org/draft/2020-12/schema" || root["$id"] != recipe.SchemaURI {
		t.Fatalf("schema header %v %v", root["$schema"], root["$id"])
	}
	return root
}

func validate(s map[string]any, x any, at string) []string {
	var errs []string
	fail := func(f string, a ...any) { errs = append(errs, at+": "+fmt.Sprintf(f, a...)) }
	for k := range s {
		rootOnly := at == "$" && (k == "$schema" || k == "$id" || k == "title")
		if !keywords[k] && !rootOnly {
			fail("unsupported keyword %q", k)
		}
	}
	if ty, ok := s["type"].(string); ok {
		okType := map[string]bool{
			"object": isMap(x), "array": isSlice(x), "string": isString(x), "boolean": isBool(x), "integer": isInt(x),
		}[ty]
		if !okType {
			fail("not %s: %v", ty, x)
			return errs
		}
	}
	if c, ok := s["const"]; ok && fmt.Sprint(c) != fmt.Sprint(x) {
		fail("not %v", c)
	}
	if e, ok := s["enum"].([]any); ok {
		found := false
		for _, v := range e {
			found = found || fmt.Sprint(v) == fmt.Sprint(x)
		}
		if !found {
			fail("%v not in enum", x)
		}
	}
	if p, ok := s["pattern"].(string); ok {
		if str, _ := x.(string); !regexp.MustCompile(p).MatchString(str) {
			fail("%q does not match %s", str, p)
		}
	}
	if m, ok := s["minLength"].(json.Number); ok {
		if n, _ := m.Int64(); int64(len(x.(string))) < n {
			fail("shorter than %d", n)
		}
	}
	if m, ok := s["minimum"].(json.Number); ok {
		if n, _ := m.Int64(); int64(x.(int)) < n {
			fail("below %d", n)
		}
	}
	if obj, ok := x.(map[string]any); ok {
		props, _ := s["properties"].(map[string]any)
		for _, r := range asSlice(s["required"]) {
			if _, ok := obj[r.(string)]; !ok {
				fail("missing %s", r)
			}
		}
		if m, ok := s["minProperties"].(json.Number); ok {
			if n, _ := m.Int64(); int64(len(obj)) < n {
				fail("fewer than %d properties", n)
			}
		}
		for k, v := range obj {
			ps, ok := props[k].(map[string]any)
			if !ok {
				if s["additionalProperties"] == false {
					fail("unknown property %q", k)
				}
				continue
			}
			errs = append(errs, validate(ps, v, at+"."+k)...)
		}
	}
	if arr, ok := x.([]any); ok {
		seen := map[string]bool{}
		for i, v := range arr {
			if s["uniqueItems"] == true && seen[fmt.Sprint(v)] {
				fail("duplicate item %v", v)
			}
			seen[fmt.Sprint(v)] = true
			if is, ok := s["items"].(map[string]any); ok {
				errs = append(errs, validate(is, v, fmt.Sprintf("%s[%d]", at, i))...)
			}
		}
	}
	return errs
}

func isMap(x any) bool    { _, ok := x.(map[string]any); return ok }
func isSlice(x any) bool  { _, ok := x.([]any); return ok }
func isString(x any) bool { _, ok := x.(string); return ok }
func isBool(x any) bool   { _, ok := x.(bool); return ok }
func isInt(x any) bool    { _, ok := x.(int); return ok }
func asSlice(x any) []any { s, _ := x.([]any); return s }

func decodeGeneric(t *testing.T, doc string) (any, bool) {
	t.Helper()
	var x any
	if err := yaml.Unmarshal([]byte(doc), &x); err != nil {
		return nil, false
	}
	return x, true
}

func TestSchemaAcceptsBuiltins(t *testing.T) {
	s := loadSchema(t)
	bs, err := recipe.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range append(bs, recipe.BuiltinFile{File: "valid"}) {
		src := []byte(valid)
		if b.Document != nil {
			if src, err = recipe.BuiltinFileBytes(b.File); err != nil {
				t.Fatal(err)
			}
		}
		x, _ := decodeGeneric(t, string(src))
		if errs := validate(s, x, "$"); len(errs) > 0 {
			t.Errorf("%s: %v", b.File, errs)
		}
	}
}

// The schema is never stricter than Parse; structural mistakes the schema can express are refused
// by it too.
func TestSchemaAgreesWithParse(t *testing.T) {
	s := loadSchema(t)
	structural := map[string]bool{"unknown key": true, "missing endpoint": true, "missing pageSize": true, "missing settle": true,
		"missing idType": true, "missing bool": true, "wrong apiVersion": true, "wrong kind": true, "bad name": true,
		"unknown provider": true, "string page size": true, "bool as string": true, "number as name": true,
		"empty date range": true, "bad date": true, "duplicate container": true}
	for name, c := range invalidDocs(t) {
		x, ok := decodeGeneric(t, c[0])
		if !ok {
			continue // not YAML a schema can be applied to
		}
		errs := validate(s, x, "$")
		if structural[name] && len(errs) == 0 {
			t.Errorf("%s: the schema accepts a structurally invalid recipe", name)
		}
		if len(errs) > 0 {
			if _, err := recipe.Parse([]byte(c[0])); err == nil {
				t.Errorf("%s: the schema refuses (%v) what Parse accepts", name, errs)
			}
		}
	}
}

// The schema's properties are exactly the yaml keys of the Go types.
func TestSchemaMatchesGoTypes(t *testing.T) {
	s := loadSchema(t)
	keys := func(t reflect.Type) []string {
		var out []string
		for i := 0; i < t.NumField(); i++ {
			n, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
			out = append(out, n)
		}
		sort.Strings(out)
		return out
	}
	props := func(m map[string]any) []string {
		var out []string
		for k := range m["properties"].(map[string]any) {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	top := s["properties"].(map[string]any)
	for _, c := range []struct {
		schema map[string]any
		typ    reflect.Type
	}{
		{s, reflect.TypeOf(recipe.Document{})},
		{top["metadata"].(map[string]any), reflect.TypeOf(recipe.Metadata{})},
		{top["spec"].(map[string]any), reflect.TypeOf(recipe.Spec{})},
		{top["spec"].(map[string]any)["properties"].(map[string]any)["dateRange"].(map[string]any), reflect.TypeOf(provider.DateRange{})},
	} {
		got, want := props(c.schema), keys(c.typ)
		if c.typ == reflect.TypeOf(provider.DateRange{}) {
			want = []string{"from", "to"} // json tags of provider.DateRange
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: schema properties %v, Go keys %v", c.typ, got, want)
		}
	}
	var names []string
	for n := range recipe.Providers() {
		names = append(names, n)
	}
	sort.Strings(names)
	var enum []string
	for _, v := range top["spec"].(map[string]any)["properties"].(map[string]any)["provider"].(map[string]any)["enum"].([]any) {
		enum = append(enum, v.(string))
	}
	if !reflect.DeepEqual(enum, names) {
		t.Errorf("schema providers %v, recipe.Providers %v", enum, names)
	}
}
