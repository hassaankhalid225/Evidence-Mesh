package fixture

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// LoadFile reads and strictly parses one fixture set file with the zero Policy (reserved names
// only).
func LoadFile(path string) (*Set, error) { return LoadFileWithPolicy(path, Policy{}) }

// LoadFileWithPolicy is LoadFile with a synthetic-content Policy (tenant domains, allowed numbers).
func LoadFileWithPolicy(path string, p Policy) (*Set, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("fixture: read %s: %w", path, err)
	}
	s, err := ParseWithPolicy(b, p)
	if err != nil {
		return nil, fmt.Errorf("fixture: %s: %w", path, err)
	}
	return s, nil
}

// LoadDir loads every *.yaml / *.yml file in dir (non-recursive), sorted by file name, with the
// zero Policy.
func LoadDir(dir string) ([]*Set, error) { return LoadDirWithPolicy(dir, Policy{}) }

// LoadDirWithPolicy is LoadDir with a synthetic-content Policy.
func LoadDirWithPolicy(dir string, p Policy) ([]*Set, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("fixture: read dir %s: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && (strings.HasSuffix(n, ".yaml") || strings.HasSuffix(n, ".yml")) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var out []*Set
	for _, n := range names {
		s, err := LoadFileWithPolicy(filepath.Join(dir, n), p)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// Parse strictly decodes YAML: unknown fields, anchors/aliases, custom tags, floats, duplicate
// keys and multiple documents are rejected so that what an auditor reads in the file is exactly
// what is expanded (PRD FR-FIX-02). Content that is not provably synthetic is rejected too
// (PRD FR-FIX-06, synthetic.go), with the zero Policy. Every rejection is a *LoadError with a
// stable Code; a rejected file never yields a Set, so nothing it contains reaches expansion.
func Parse(b []byte) (*Set, error) { return ParseWithPolicy(b, Policy{}) }

// ParseWithPolicy is Parse with a synthetic-content Policy. An invalid Policy is an error that is
// not a *LoadError (the file was not looked at).
func ParseWithPolicy(b []byte, p Policy) (*Set, error) {
	synth, err := newSynthChecker(p)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(b, &root); err != nil {
		return nil, decodeError(err)
	}
	if err := checkPlainYAML(&root); err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var strict Set // decoded only to reject unknown fields
	if err := dec.Decode(&strict); err != nil {
		return nil, decodeError(err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, &LoadError{Code: CodeMultipleDocuments, Msg: "multiple documents in one fixture file are not allowed"}
	} else if !errors.Is(err, io.EOF) {
		return nil, &LoadError{Code: CodeMultipleDocuments, Msg: "later document: " + err.Error()}
	}
	// Decode values from the node tree with implicit (untagged) timestamps kept as the literal
	// text written in the file. Otherwise yaml.v3 turns an unquoted value such as 2026-01-01 into a
	// time.Time and a string field would be silently rewritten to "2026-01-01T00:00:00Z".
	// Time-typed fields are still parsed and canonicalised from that text by Expand.
	keepTimestampLiterals(&root)
	// No implicit conversions: yaml.v3 would decode `name: 123` or `name: true` into a string
	// field as its text, and an empty value (null) as the zero value. Both are refused, so a value
	// means what its YAML type says and the JSON Schema (fdl-v1.schema.json) accepts what the
	// loader accepts.
	if len(root.Content) == 1 {
		if err := checkTypes(root.Content[0], reflect.TypeOf(Set{}), ""); err != nil {
			return nil, err
		}
	}
	// Structure first, then content: a file that is not plain FDL gets its structural code.
	if err := synth.checkNode(&root, false); err != nil {
		return nil, err
	}
	var s Set
	if err := root.Decode(&s); err != nil {
		return nil, decodeError(err)
	}
	normaliseValues(&s)
	return &s, nil
}

func keepTimestampLiterals(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!timestamp" && n.Style&yaml.TaggedStyle == 0 {
		n.Tag = "!!str"
	}
	for _, c := range n.Content {
		keepTimestampLiterals(c)
	}
}

// checkTypes refuses a null where a key of the FDL schema expects a value, and a scalar that is
// not a string (an integer or boolean) where it expects a string. t is the Go type the node
// decodes into; path names the key for the message. Values of free-form fields (an item's or
// operation's fields) are typed by the provider catalogue and checked by Expand, so they are not
// looked at here.
func checkTypes(n *yaml.Node, t reflect.Type, path string) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Interface {
		return nil
	}
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		return &LoadError{Code: CodeType, Line: n.Line, Msg: fmt.Sprintf("%s: empty value (null); leave the key out or give a value", path)}
	}
	switch t.Kind() {
	case reflect.String:
		if n.Kind == yaml.ScalarNode && n.Tag != "!!str" {
			return &LoadError{Code: CodeType, Line: n.Line, Msg: fmt.Sprintf("%s: %s %q where a string is expected (quote it if it is text)", path, strings.TrimPrefix(n.Tag, "!!"), n.Value)}
		}
	case reflect.Slice:
		if n.Kind == yaml.SequenceNode {
			for i, c := range n.Content {
				if err := checkTypes(c, t.Elem(), fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
	case reflect.Map:
		if n.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(n.Content); i += 2 {
				if err := checkTypes(n.Content[i+1], t.Elem(), path+"."+n.Content[i].Value); err != nil {
					return err
				}
			}
		}
	case reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return nil // the decoder reports the wrong node kind
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i].Value
			f, ok := yamlField(t, key)
			if !ok {
				continue // the strict decoder reports unknown keys
			}
			p := key
			if path != "" {
				p = path + "." + key
			}
			if err := checkTypes(n.Content[i+1], f.Type, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// yamlField returns the field of struct type t whose yaml tag names key.
func yamlField(t reflect.Type, key string) (reflect.StructField, bool) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if name, _, _ := strings.Cut(f.Tag.Get("yaml"), ","); name == key {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

func checkPlainYAML(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode {
		return &LoadError{Code: CodeAlias, Line: n.Line, Msg: "aliases are not allowed in fixtures"}
	}
	if n.Anchor != "" {
		return &LoadError{Code: CodeAnchor, Line: n.Line, Msg: "anchors are not allowed in fixtures"}
	}
	if n.Tag != "" && !strings.HasPrefix(n.Tag, "!!") {
		return &LoadError{Code: CodeCustomTag, Line: n.Line, Msg: fmt.Sprintf("custom tag %q not allowed", n.Tag)}
	}
	// FDL v1 has no float type (FIXTURE_LANGUAGE.md §2). A float written where a string is
	// expected would otherwise be decoded silently as its text ("1.50" and "1.5" are one float).
	// The tag is the one YAML resolved (1.5, 1e3, .inf, .nan) or one written (!!float); a quoted
	// "1.5" is a string and accepted.
	if n.Kind == yaml.ScalarNode && n.Tag == "!!float" {
		return &LoadError{Code: CodeFloat, Line: n.Line, Msg: fmt.Sprintf("float %q not allowed (FDL v1 has no float type; quote it if it is text)", n.Value)}
	}
	for _, c := range n.Content {
		if err := checkPlainYAML(c); err != nil {
			return err
		}
	}
	return nil
}

// normaliseValues converts YAML-decoded timestamps to RFC 3339 strings so that every field value
// is one of: string, int, bool, []any of strings.
func normaliseValues(s *Set) {
	for i := range s.Spec.Items {
		normaliseItem(&s.Spec.Items[i])
	}
}

func normaliseItem(it *ItemDef) {
	normaliseMap(it.Fields)
	for i := range it.Children {
		normaliseItem(&it.Children[i])
	}
	for i := range it.Lifecycle {
		normaliseMap(it.Lifecycle[i].Fields)
		if it.Lifecycle[i].Child != nil {
			normaliseItem(it.Lifecycle[i].Child)
		}
	}
}

func normaliseMap(m map[string]any) {
	for k, v := range m {
		if t, ok := v.(time.Time); ok {
			m[k] = t.UTC().Format(time.RFC3339Nano)
		}
	}
}
