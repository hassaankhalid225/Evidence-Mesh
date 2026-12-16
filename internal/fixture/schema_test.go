package fixture_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
)

// The FDL JSON Schema (fdl-v1.schema.json, PRD F-FIX-01) is kept in step with the Go loader:
//
//   - every shipped fixture set validates against it (TestSchemaAcceptsShippedFixtures);
//   - the schema is never stricter than the loader: every mutant of a valid file that the schema
//     refuses is also refused by Parse + Expand, the check `emctl fixtures validate` runs
//     (TestSchemaMutationsAgreeWithLoader);
//   - where the loader refuses a structural problem with a code the schema can express
//     (FDL-UNKNOWN-FIELD, FDL-TYPE, FDL-FLOAT), the schema refuses it too, in the mutants and in
//     the negative files of testdata/invalid;
//   - its properties are exactly the yaml keys of the Go types (TestSchemaMatchesGoTypes), and its
//     kind pattern and provider list match the provider catalogues.
//
// No JSON Schema library is a module dependency (go.mod; ADR-0010 keeps the dependency set
// small), so the validator below implements the keywords the schema uses and fails on any other,
// so the schema can never be weaker than it reads (the same approach as the API contract test and
// the change-event and period-report schema tests).

type fdlSchema struct{ root map[string]any }

var fdlKeywords = map[string]bool{
	"$ref": true, "type": true, "enum": true, "const": true, "required": true, "properties": true,
	"additionalProperties": true, "items": true, "oneOf": true, "allOf": true, "if": true, "then": true,
	"not": true, "pattern": true, "minimum": true, "maximum": true, "minLength": true, "maxLength": true,
	"minItems": true, "uniqueItems": true, "minProperties": true, "description": true,
}

func loadFDLSchema(t *testing.T) *fdlSchema {
	t.Helper()
	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(fixture.Schema()))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		t.Fatal(err)
	}
	if root["$schema"] != "https://json-schema.org/draft/2020-12/schema" || root["$id"] != fixture.SchemaURI {
		t.Fatalf("schema header: %v %v", root["$schema"], root["$id"])
	}
	return &fdlSchema{root: root}
}

func (v *fdlSchema) def(ref string) map[string]any {
	d, _ := v.root["$defs"].(map[string]any)[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
	return d
}

// check validates the document against the root schema.
func (v *fdlSchema) check(x any) []string { return v.validate(v.root, x, "$") }

func (v *fdlSchema) validate(schema map[string]any, x any, at string) []string {
	var errs []string
	fail := func(f string, a ...any) { errs = append(errs, at+": "+fmt.Sprintf(f, a...)) }
	for k := range schema {
		rootOnly := at == "$" && (k == "$schema" || k == "$id" || k == "title" || k == "$defs")
		if !fdlKeywords[k] && !rootOnly {
			fail("unsupported keyword %q", k)
		}
	}
	if ref, ok := schema["$ref"].(string); ok {
		d := v.def(ref)
		if d == nil {
			return append(errs, at+": unresolved "+ref)
		}
		errs = append(errs, v.validate(d, x, at)...) // and the sibling keywords below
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
	}
	if all, ok := schema["allOf"].([]any); ok {
		for _, s := range all {
			errs = append(errs, v.validate(s.(map[string]any), x, at)...)
		}
	}
	if cond, ok := schema["if"].(map[string]any); ok {
		if then, ok := schema["then"].(map[string]any); ok && len(v.validate(cond, x, at)) == 0 {
			errs = append(errs, v.validate(then, x, at)...)
		}
	}
	if not, ok := schema["not"].(map[string]any); ok && len(v.validate(not, x, at)) == 0 {
		fail("matches a schema it must not match")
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
			matched = matched || fdlType(x, ty)
		}
		if !matched {
			fail("%T (%v) is not %v", x, x, types)
			return errs
		}
	}
	if c, ok := schema["const"]; ok && !jsonEqual(c, x) {
		fail("%v is not %v", x, c)
	}
	if enum, ok := schema["enum"].([]any); ok {
		found := false
		for _, e := range enum {
			found = found || jsonEqual(e, x)
		}
		if !found {
			fail("%v not in %v", x, enum)
		}
	}
	switch y := x.(type) {
	case string:
		if p, ok := schema["pattern"].(string); ok && !compiled(p).MatchString(y) {
			fail("%q does not match %s", y, p)
		}
		if m, ok := schema["minLength"].(json.Number); ok && int64(utf8.RuneCountInString(y)) < mustInt(m) {
			fail("%q shorter than %v", y, m)
		}
		if m, ok := schema["maxLength"].(json.Number); ok && int64(utf8.RuneCountInString(y)) > mustInt(m) {
			fail("%q longer than %v", y, m)
		}
	case json.Number:
		n, isNum := number(y)
		if m, ok := schema["minimum"].(json.Number); ok {
			if b, _ := number(m); !isNum || n.Cmp(b) < 0 {
				fail("%v below %v", y, m)
			}
		}
		if m, ok := schema["maximum"].(json.Number); ok {
			if b, _ := number(m); !isNum || n.Cmp(b) > 0 {
				fail("%v above %v", y, m)
			}
		}
	case []any:
		if m, ok := schema["minItems"].(json.Number); ok && int64(len(y)) < mustInt(m) {
			fail("%d items, at least %v", len(y), m)
		}
		if schema["uniqueItems"] == true {
			seen := map[string]bool{}
			for _, e := range y {
				b, _ := json.Marshal(e)
				if seen[string(b)] {
					fail("duplicate item %s", b)
				}
				seen[string(b)] = true
			}
		}
		if items, ok := schema["items"].(map[string]any); ok {
			for i, e := range y {
				errs = append(errs, v.validate(items, e, fmt.Sprintf("%s[%d]", at, i))...)
			}
		}
	case map[string]any:
		if m, ok := schema["minProperties"].(json.Number); ok && int64(len(y)) < mustInt(m) {
			fail("%d properties, at least %v", len(y), m)
		}
		for _, r := range asSlice(schema["required"]) {
			if _, ok := y[r.(string)]; !ok {
				fail("required %q missing", r)
			}
		}
		props, _ := schema["properties"].(map[string]any)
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

var patterns sync.Map // pattern → *regexp.Regexp

func compiled(p string) *regexp.Regexp {
	if re, ok := patterns.Load(p); ok {
		return re.(*regexp.Regexp)
	}
	re := regexp.MustCompile(p)
	patterns.Store(p, re)
	return re
}

func asSlice(x any) []any { s, _ := x.([]any); return s }

func mustInt(n json.Number) int64 {
	i, err := strconv.ParseInt(n.String(), 10, 64)
	if err != nil {
		panic(err)
	}
	return i
}

func fdlType(x any, ty string) bool {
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
		// JSON Schema: a number with a zero fractional part (3, 3.0 and 6.02e23 alike).
		f, ok := number(x)
		return ok && f.IsInt()
	case "array":
		_, ok := x.([]any)
		return ok
	case "object":
		_, ok := x.(map[string]any)
		return ok
	}
	return false
}

// number returns x as an exact number when it is a JSON number (not Inf or NaN, which JSON
// cannot represent).
func number(x any) (*big.Float, bool) {
	n, ok := x.(json.Number)
	if !ok {
		return nil, false
	}
	f, _, err := big.ParseFloat(n.String(), 10, 256, big.ToNearestEven)
	return f, err == nil
}

func jsonEqual(a, b any) bool {
	ja, err1 := json.Marshal(a)
	jb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(ja, jb)
}

// yamlToJSON converts a YAML node into the JSON value a schema-aware editor sees: mappings,
// sequences, strings (unquoted timestamps stay their text, as in the loader), integers and floats
// as numbers, booleans and null. Aliases are followed (the loader refuses them separately).
func yamlToJSON(n *yaml.Node) any {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil
		}
		return yamlToJSON(n.Content[0])
	case yaml.AliasNode:
		return yamlToJSON(n.Alias)
	case yaml.MappingNode:
		m := map[string]any{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			m[n.Content[i].Value] = yamlToJSON(n.Content[i+1])
		}
		return m
	case yaml.SequenceNode:
		s := []any{}
		for _, c := range n.Content {
			s = append(s, yamlToJSON(c))
		}
		return s
	}
	switch n.Tag {
	case "!!null":
		return nil
	case "!!bool":
		var b bool
		_ = n.Decode(&b)
		return b
	case "!!int":
		var i int64
		if err := n.Decode(&i); err == nil {
			return json.Number(strconv.FormatInt(i, 10))
		}
		return json.Number(n.Value)
	case "!!float":
		return json.Number(n.Value)
	}
	return n.Value
}

func parseYAMLNode(t *testing.T, b []byte) *yaml.Node {
	t.Helper()
	var n yaml.Node
	if err := yaml.Unmarshal(b, &n); err != nil {
		t.Fatalf("yaml: %v", err)
	}
	return &n
}

// loaderAccepts runs what `emctl fixtures validate` runs on one file: Parse, then Expand against
// the catalogue of metadata.provider (an unknown provider is refused).
func loaderAccepts(b []byte) (code string, ok bool) {
	s, err := fixture.Parse(b)
	if err != nil {
		return fixture.LoadErrorCode(err), false
	}
	cat, known := catalogues[s.Metadata.Provider]
	if !known {
		return "", false
	}
	_, err = fixture.Expand(s, cat())
	return "", err == nil
}

func TestSchemaAcceptsShippedFixtures(t *testing.T) {
	v := loadFDLSchema(t)
	for _, p := range shippedFixtureFiles(t) {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if errs := v.check(yamlToJSON(parseYAMLNode(t, b))); len(errs) > 0 {
			t.Errorf("%s: %v", p, errs)
		}
		if _, ok := loaderAccepts(b); !ok {
			t.Errorf("%s: refused by the loader", p)
		}
	}
	for name, src := range kitchenSinks {
		if errs := v.check(yamlToJSON(parseYAMLNode(t, []byte(src)))); len(errs) > 0 {
			t.Errorf("%s: %v", name, errs)
		}
		if code, ok := loaderAccepts([]byte(src)); !ok {
			t.Errorf("%s: refused by the loader (%s)", name, code)
		}
	}
}

// schemaCodes are the loader codes for problems JSON Schema can express. The others are YAML
// presentation (anchors, aliases, tags, duplicate keys, several documents, syntax), invisible in
// the JSON data model, or content rules (FR-FIX-06) that the schema does not repeat. FDL-FLOAT
// is expressible only for a float with a fraction (1.5): JSON has one number type, and to JSON
// Schema 3.0 and 6.02e23 are integers, so integralFloatFiles are accepted by the schema and
// refused by the loader alone.
var schemaCodes = map[string]bool{fixture.CodeUnknownField: true, fixture.CodeType: true, fixture.CodeFloat: true}

var integralFloatFiles = map[string]bool{"FDL-FLOAT.explicit-tag.yaml": true, "FDL-FLOAT.exponent.yaml": true}

// Vice versa: every negative file whose code the schema can express is refused by the schema.
func TestSchemaRefusesNegativeFiles(t *testing.T) {
	v := loadFDLSchema(t)
	dir := filepath.Join("testdata", "invalid")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		code, _, _ := strings.Cut(e.Name(), ".")
		if !schemaCodes[code] {
			continue
		}
		n++
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		errs := v.check(yamlToJSON(parseYAMLNode(t, b)))
		switch {
		case integralFloatFiles[e.Name()] && len(errs) > 0:
			t.Errorf("%s: an integral float is an integer to JSON Schema, yet the schema refuses it: %v", e.Name(), errs)
		case !integralFloatFiles[e.Name()] && len(errs) == 0:
			t.Errorf("%s: the loader refuses it with %s, the schema accepts it", e.Name(), code)
		}
	}
	if n < 8 {
		t.Errorf("only %d negative files with schema-expressible codes", n)
	}
}

// kitchenSinks are valid sets that between them use every construct of the schema: every
// lifecycle operation, children, expectation overrides, replies, and every generator mode.
var kitchenSinks = map[string]string{
	"sim": `apiVersion: evidencemesh.io/v1
kind: FixtureSet
metadata: {name: sink-sim, version: 1.0.0, provider: sim, evidenceType: mixed, description: every construct}
spec:
  seed: 3
  containers:
    - {key: general, kind: chat.channel, name: General}
    - {key: inbox, kind: mail.folder}
    - {key: archive, kind: mail.folder, name: Archive}
    - {key: shared, kind: file.folder}
  items:
    - key: m1
      kind: mail.message
      container: inbox
      fields: {subject: Hello, body: Body text, from: alice@example.test, to: [bob@example.test], sentAt: 2026-03-29T00:59:59Z}
      expect: {body: normalized}
      children:
        - {key: a1, kind: mail.attachment, fields: {name: a.txt, content: abc}}
      lifecycle:
        - {op: move, to: archive}
        - {op: delete}
        - {op: restore}
    - key: c1
      kind: chat.message
      container: general
      fields: {text: hi, author: alice}
      lifecycle:
        - {op: edit, fields: {text: edited}}
        - op: react
          child: {key: r1, kind: chat.reaction, fields: {emoji: eyes, user: bob}}
        - {op: unreact, childKey: r1}
    - {key: c2, kind: chat.message, parent: c1, fields: {text: reply, author: bob}}
    - key: f1
      kind: file.document
      container: shared
      fields: {name: f.txt, content: one}
      lifecycle:
        - op: addVersion
          child: {key: v1, kind: file.version, fields: {content: first}}
          fields: {content: two}
  generators:
    - {key: bulk, kind: chat.message, container: general, count: 3, template: {text: "{{sentence}}", author: "{{word}}"}}
    - {key: pe, kind: mail.message, containerKind: mail.folder, pageEdges: {pageSize: 3, offsets: [-1, 0, 1], manyPages: 2}, template: {subject: "PE {{index}}"}}
    - {key: uni, kind: chat.message, container: general, corpus: unicode, template: {text: "{{unicode}}", author: bulk}}
    - {key: dst, kind: mail.message, container: inbox, corpus: dst, template: {subject: "DST {{index}}", sentAt: "{{time}}"}}
    - {key: timed, kind: mail.message, container: inbox, count: 2, baseTime: 2026-01-01T00:00:00Z, stepSeconds: 60, template: {subject: "T {{index}}", sentAt: "{{time}}"}}
    - {key: cap, kind: chat.message, containerKind: chat.channel, caps: {cap: sim-chat-listing-cap, items: 3, offsets: [-1, 0, 1]}, template: {text: "Cap {{index}}", author: bulk}}
`,
	"m365": `apiVersion: evidencemesh.io/v1
kind: FixtureSet
metadata: {name: sink-m365, version: 1.0.0, provider: m365, evidenceType: mail}
spec:
  seed: 4
  containers:
    - {key: inbox, kind: mail.folder, name: Inbox}
  generators:
    - key: att
      kind: mail.message
      container: inbox
      sizes:
        threshold: single-request-upload
        offsets: [-1]
        child: {kind: mail.attachment, template: {name: "limit-{{size}}.txt", contentType: text/plain}}
      template: {subject: "Attachment of {{size}} bytes", body: "{{sentence}}"}
`,
}

var mutationBases = map[string]bool{
	"m365-mail-core.yaml": true, "slack-messages-core.yaml": true, "gmail-messages-core.yaml": true, "sim-chat-listing-cap.yaml": true,
}

// mutant is one change to a valid document's YAML node tree.
type mutant struct {
	desc  string
	apply func(n *yaml.Node)
}

// maxMutatedElements bounds how many elements of one sequence, and entries of one free-form map
// (freeForm), are mutated: later ones repeat the same shapes.
const maxMutatedElements = 3

var freeForm = map[string]bool{"fields": true, "expect": true, "template": true}

func scalarNode(tag, value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value}
}

// mutants lists changes at every value node of root (paths of Content indices): each key removed
// and an unknown key added (mappings), replacement by scalars of every YAML type, an empty string,
// null, a mapping and a sequence, and for sequences emptied and first element repeated.
func mutants(root *yaml.Node) []struct {
	path []int
	m    mutant
} {
	var out []struct {
		path []int
		m    mutant
	}
	add := func(path []int, desc string, f func(n *yaml.Node)) {
		out = append(out, struct {
			path []int
			m    mutant
		}{append([]int(nil), path...), mutant{desc, f}})
	}
	var walk func(n *yaml.Node, path []int, where string)
	walk = func(n *yaml.Node, path []int, where string) {
		replace := func(desc string, repl func() *yaml.Node) {
			add(path, where+": "+desc, func(x *yaml.Node) { *x = *repl() })
		}
		if len(path) > 0 { // not the document's root mapping
			replace("int", func() *yaml.Node { return scalarNode("!!int", "7") })
			replace("bool", func() *yaml.Node { return scalarNode("!!bool", "true") })
			replace("float", func() *yaml.Node { return scalarNode("!!float", "1.5") })
			replace("null", func() *yaml.Node { return scalarNode("!!null", "null") })
			replace("string", func() *yaml.Node { return scalarNode("!!str", "x y") })
			switch n.Tag {
			case "!!int": // bounds
				replace("negative int", func() *yaml.Node { return scalarNode("!!int", "-3") })
				replace("zero", func() *yaml.Node { return scalarNode("!!int", "0") })
				replace("large int", func() *yaml.Node { return scalarNode("!!int", "20000") })
			case "!!str": // patterns, lengths and enumerations
				replace("empty string", func() *yaml.Node { return scalarNode("!!str", "") })
				replace("key-like string", func() *yaml.Node { return scalarNode("!!str", "zz-key") })
			}
			replace("mapping", func() *yaml.Node {
				return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{scalarNode("!!str", "a"), scalarNode("!!str", "b")}}
			})
			replace("sequence", func() *yaml.Node {
				return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{scalarNode("!!str", "x")}}
			})
		}
		switch n.Kind {
		case yaml.MappingNode:
			add(path, where+": unknown key", func(x *yaml.Node) {
				x.Content = append(x.Content, scalarNode("!!str", "zzUnknown"), scalarNode("!!str", "x"))
			})
			for i := 0; i+1 < len(n.Content); i += 2 {
				if freeForm[where[strings.LastIndexByte(where, '.')+1:]] && i == 2*maxMutatedElements {
					break // the entries of one free-form map all have the same schema
				}
				key := n.Content[i].Value
				add(path, where+": without "+key, func(x *yaml.Node) {
					x.Content = append(append([]*yaml.Node(nil), x.Content[:i]...), x.Content[i+2:]...)
				})
				walk(n.Content[i+1], append(path, i+1), where+"."+key)
			}
		case yaml.SequenceNode:
			add(path, where+": emptied", func(x *yaml.Node) { x.Content = nil })
			if len(n.Content) > 0 {
				add(path, where+": first repeated", func(x *yaml.Node) { x.Content = append(x.Content, cloneNode(x.Content[0])) })
			}
			for i, c := range n.Content {
				if i == maxMutatedElements {
					break // later elements of a shipped set repeat the same shapes
				}
				walk(c, append(path, i), fmt.Sprintf("%s[%d]", where, i))
			}
		}
	}
	walk(root.Content[0], nil, "$")
	return out
}

func cloneNode(n *yaml.Node) *yaml.Node {
	c := *n
	c.Content = nil
	for _, x := range n.Content {
		c.Content = append(c.Content, cloneNode(x))
	}
	return &c
}

func nodeAt(root *yaml.Node, path []int) *yaml.Node {
	n := root.Content[0]
	for _, i := range path {
		n = n.Content[i]
	}
	return n
}

// The schema is never stricter than the loader, and refuses what the loader refuses with a
// schema-expressible code. Mutation bases: the kitchen sinks, the shipped M365, Slack and Gmail
// sets and the simulator's cap probe. The simulator core sets use no construct the simulator
// kitchen sink lacks, and the provider probes have the cap probe's shape with thousands of items.
func TestSchemaMutationsAgreeWithLoader(t *testing.T) {
	v := loadFDLSchema(t)
	bases := map[string][]byte{}
	for name, src := range kitchenSinks {
		bases["sink-"+name] = []byte(src)
	}
	for _, p := range shippedFixtureFiles(t) {
		if raceDetector || !mutationBases[filepath.Base(p)] {
			continue // under -race, the kitchen sinks only: the full run is in CI job fixture-golden
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		bases[filepath.Base(p)] = b
	}
	var mu sync.Mutex
	total, bothRefuse, loaderOnly := 0, 0, 0
	t.Run("bases", func(t *testing.T) {
		for name, src := range bases {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				n, both, only := mutateBase(t, v, name, src)
				mu.Lock()
				total, bothRefuse, loaderOnly = total+n, bothRefuse+both, loaderOnly+only
				mu.Unlock()
			})
		}
	})
	t.Logf("%d mutants: %d refused by both, %d refused by Parse only (content checks; Expand-only refusals are not counted)", total, bothRefuse, loaderOnly)
	if total < 500 || bothRefuse < total/2 {
		t.Errorf("%d mutants, %d refused by both: the mutation test exercises too little", total, bothRefuse)
	}
}

// mutateBase checks every mutant of one valid document and counts them.
func mutateBase(t *testing.T, v *fdlSchema, name string, src []byte) (total, bothRefuse, loaderOnly int) {
	{
		orig := parseYAMLNode(t, src)
		for _, mu := range mutants(orig) {
			doc := cloneNode(orig)
			mu.m.apply(nodeAt(doc, mu.path))
			text, err := yaml.Marshal(doc)
			if err != nil {
				t.Fatalf("%s %s: marshal: %v", name, mu.m.desc, err)
			}
			total++
			schemaErrs := v.check(yamlToJSON(parseYAMLNode(t, text)))
			if len(schemaErrs) == 0 {
				// The schema accepts it: the loader may refuse it for a reason the schema cannot
				// express (references, catalogue, content), but not with a schema-expressible code.
				if _, err := fixture.Parse(text); err != nil {
					loaderOnly++
					if code := fixture.LoadErrorCode(err); schemaCodes[code] {
						t.Errorf("%s %s: the loader refuses it with %s, the schema accepts it", name, mu.m.desc, code)
					}
				}
				continue
			}
			bothRefuse++
			if _, loaderOK := loaderAccepts(text); loaderOK {
				t.Errorf("%s %s: the schema refuses (%s) what the loader accepts", name, mu.m.desc, schemaErrs[0])
			}
		}
	}
	return total, bothRefuse, loaderOnly
}

// Every Go field the loader decodes is a schema property with a matching type, and the schema
// declares nothing the Go types lack; every object is closed (additionalProperties false).
func TestSchemaMatchesGoTypes(t *testing.T) {
	v := loadFDLSchema(t)
	seen := map[reflect.Type]bool{}
	var walk func(rt reflect.Type, s map[string]any, at string)
	walk = func(rt reflect.Type, s map[string]any, at string) {
		for rt.Kind() == reflect.Pointer {
			rt = rt.Elem()
		}
		if ref, ok := s["$ref"].(string); ok {
			s = v.def(ref)
			if s == nil {
				t.Fatalf("%s: unresolved %s", at, ref)
			}
		}
		switch rt.Kind() {
		case reflect.Struct:
			if s["additionalProperties"] != false {
				t.Errorf("%s: object is not closed", at)
			}
			props, _ := s["properties"].(map[string]any)
			goKeys := map[string]bool{}
			for i := 0; i < rt.NumField(); i++ {
				f := rt.Field(i)
				name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
				goKeys[name] = true
				ps, ok := props[name].(map[string]any)
				if !ok {
					t.Errorf("%s: Go field %s (yaml %q) is not in the schema", at, f.Name, name)
					continue
				}
				if seen[f.Type] && f.Type.Kind() != reflect.String {
					continue // recursive types (ItemDef) are checked once
				}
				seen[f.Type] = true
				walk(f.Type, ps, at+"."+name)
			}
			for k := range props {
				if !goKeys[k] {
					t.Errorf("%s: schema property %q has no Go field", at, k)
				}
			}
		case reflect.Slice:
			if s["type"] != "array" {
				t.Errorf("%s: Go slice, schema type %v", at, s["type"])
			}
			items, ok := s["items"].(map[string]any)
			if !ok {
				t.Errorf("%s: array without items", at)
				return
			}
			walk(rt.Elem(), items, at+"[]")
		case reflect.Map:
			if s["type"] != "object" {
				t.Errorf("%s: Go map, schema type %v", at, s["type"])
			}
			ap, ok := s["additionalProperties"].(map[string]any)
			if !ok {
				t.Errorf("%s: map without an additionalProperties schema", at)
				return
			}
			if rt.Elem().Kind() != reflect.Interface {
				walk(rt.Elem(), ap, at+"{}")
			}
		case reflect.String:
			if !stringsOnly(v, s) {
				t.Errorf("%s: Go string, schema %v", at, s)
			}
		case reflect.Int, reflect.Int64:
			if s["type"] != "integer" {
				t.Errorf("%s: Go integer, schema type %v", at, s["type"])
			}
		default:
			t.Errorf("%s: Go kind %s not handled", at, rt.Kind())
		}
	}
	walk(reflect.TypeOf(fixture.Set{}), v.root, "$")
}

// stringsOnly reports whether schema s admits only strings: type string, a string const, or an
// enum of strings.
func stringsOnly(v *fdlSchema, s map[string]any) bool {
	if ref, ok := s["$ref"].(string); ok {
		s = v.def(ref)
	}
	if s["type"] == "string" {
		return true
	}
	if _, ok := s["const"].(string); ok {
		return true
	}
	enum, ok := s["enum"].([]any)
	for _, e := range enum {
		if _, isStr := e.(string); !isStr {
			return false
		}
	}
	return ok && len(enum) > 0
}

// The schema's kind pattern admits every kind of every provider catalogue, and its provider list
// is exactly the providers with a catalogue (those `emctl fixtures validate` expands).
func TestSchemaKindsAndProviders(t *testing.T) {
	v := loadFDLSchema(t)
	kindRE := regexp.MustCompile(v.def("#/$defs/kindName")["pattern"].(string))
	var providers []string
	for p, cat := range catalogues {
		providers = append(providers, p)
		for kind := range cat() {
			if !kindRE.MatchString(kind) {
				t.Errorf("%s: kind %q does not match the schema's %s", p, kind, kindRE)
			}
		}
	}
	sort.Strings(providers)
	var enum []string
	for _, e := range v.def("#/$defs/metadata")["properties"].(map[string]any)["provider"].(map[string]any)["enum"].([]any) {
		enum = append(enum, e.(string))
	}
	if strings.Join(enum, ",") != strings.Join(providers, ",") {
		t.Errorf("schema providers %v, catalogues %v", enum, providers)
	}
}

// The validator itself refuses bad documents and unknown keywords (negative control).
func TestSchemaValidatorRejects(t *testing.T) {
	v := loadFDLSchema(t)
	good := yamlToJSON(parseYAMLNode(t, []byte(validYAML)))
	if errs := v.check(good); len(errs) > 0 {
		t.Fatalf("valid document refused: %v", errs)
	}
	for name, src := range map[string]string{
		"wrong apiVersion":     strings.Replace(validYAML, "evidencemesh.io/v1", "evidencemesh.io/v2", 1),
		"bad version":          strings.Replace(validYAML, "version: 1.0.0", "version: v1", 1),
		"unknown provider":     strings.Replace(validYAML, "provider: sim", "provider: teams", 1),
		"bad item key":         strings.Replace(validYAML, "key: m1", "key: M1", 1),
		"bad expect mode":      validYAML + "      expect: {text: fuzzy}\n",
		"float field":          strings.Replace(validYAML, "text: hello", "text: 1.5", 1),
		"nested field mapping": strings.Replace(validYAML, "text: hello", "text: {a: b}", 1),
		"move without to":      validYAML + "      lifecycle: [{op: move}]\n",
		"edit without fields":  validYAML + "      lifecycle: [{op: edit}]\n",
		"two generator modes":  validYAML + "  generators: [{key: g, kind: chat.message, container: general, count: 2, corpus: dst, template: {text: x}}]\n",
		"no generator mode":    validYAML + "  generators: [{key: g, kind: chat.message, container: general, template: {text: x}}]\n",
		"caps with container":  validYAML + "  generators: [{key: g, kind: chat.message, container: general, containerKind: chat.channel, caps: {cap: a-b, items: 2, offsets: [0]}, template: {text: x}}]\n",
		"sizes sets content":   validYAML + "  generators: [{key: g, kind: chat.message, container: general, sizes: {threshold: t, offsets: [0]}, template: {content: x}}]\n",
	} {
		if errs := v.check(yamlToJSON(parseYAMLNode(t, []byte(src)))); len(errs) == 0 {
			t.Errorf("%s: accepted", name)
		}
		if _, ok := loaderAccepts([]byte(src)); ok {
			t.Errorf("%s: the loader accepts it", name)
		}
	}
	if errs := v.validate(map[string]any{"format": "date-time"}, "x", "$.x"); len(errs) == 0 {
		t.Error("an unsupported keyword passed")
	}
}
