package fixture

import (
	"bytes"
	"errors"
	"fmt"
	"io"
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
	var strict Set // decoded only to reject unknown fields
	if err := dec.Decode(&strict); err != nil {
		return nil, fmt.Errorf("yaml: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, errors.New("yaml: multiple documents in one fixture file are not allowed")
	} else if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("yaml: later document: %w", err)
	}
	// Decode values from the node tree with implicit (untagged) timestamps kept as the literal
	// text written in the file. Otherwise yaml.v3 turns an unquoted value such as 2026-01-01 into a
	// time.Time and a string field would be silently rewritten to "2026-01-01T00:00:00Z".
	// Time-typed fields are still parsed and canonicalised from that text by Expand.
	keepTimestampLiterals(&root)
	var s Set
	if err := root.Decode(&s); err != nil {
		return nil, fmt.Errorf("yaml: %w", err)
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
