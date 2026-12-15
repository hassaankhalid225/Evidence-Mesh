package fixture

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// LoadFile reads and strictly parses one fixture set file.
func LoadFile(path string) (*Set, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("fixture: read %s: %w", path, err)
	}
	s, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("fixture: %s: %w", path, err)
	}
	return s, nil
}

// LoadDir loads every *.yaml / *.yml file in dir (non-recursive), sorted by file name.
func LoadDir(dir string) ([]*Set, error) {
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
		s, err := LoadFile(filepath.Join(dir, n))
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// Parse strictly decodes YAML: unknown fields, anchors/aliases, custom tags and multiple documents
// are rejected so that what an auditor reads in the file is exactly what is expanded.
func Parse(b []byte) (*Set, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(b, &root); err != nil {
		return nil, fmt.Errorf("yaml: %w", err)
	}
	if err := checkPlainYAML(&root); err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var s Set
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("yaml: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, errors.New("yaml: multiple documents in one fixture file are not allowed")
	}
	normaliseValues(&s)
	return &s, nil
}

func checkPlainYAML(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return fmt.Errorf("yaml line %d: anchors and aliases are not allowed in fixtures", n.Line)
	}
	if n.Tag != "" && !strings.HasPrefix(n.Tag, "!!") {
		return fmt.Errorf("yaml line %d: custom tag %q not allowed", n.Line, n.Tag)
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
