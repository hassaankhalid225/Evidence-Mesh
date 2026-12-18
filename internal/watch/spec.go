package watch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Spec diffing (FR-WAT-02, FR-WAT-03) for JSON API descriptions such as Google Discovery
// documents. A document is flattened to leaf paths so a change to any value, description text
// included (limits are often stated only there), becomes a Diff.

// Diff operations.
const (
	OpAdded   = "added"
	OpRemoved = "removed"
	OpChanged = "changed"
)

// Diff is one changed leaf of a spec.
type Diff struct {
	Path string `json:"path"`
	Op   string `json:"op"`
	Old  string `json:"old,omitempty"`
	New  string `json:"new,omitempty"`
}

// volatileKeys change on every publication without changing the API; they are recorded (revision)
// or ignored (etag), never diffed.
var volatileKeys = map[string]bool{"revision": true, "etag": true}

// FlatSpec is a flattened JSON document: leaf path → canonical JSON value.
type FlatSpec map[string]string

// Flatten parses a JSON document. Object keys become path segments ("a.b"); arrays of objects are
// indexed ("a[0]"); arrays of scalars are treated as sets keyed by value ("enum[FOO]"), so adding
// a value is one addition rather than a shift of every later index. revision is returned apart.
func Flatten(b []byte) (FlatSpec, string, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, "", fmt.Errorf("watch: spec is not JSON: %w", err)
	}
	if dec.More() {
		return nil, "", fmt.Errorf("watch: spec has trailing data")
	}
	root, ok := v.(map[string]any)
	if !ok {
		return nil, "", fmt.Errorf("watch: spec is not a JSON object")
	}
	rev, _ := root["revision"].(string)
	out := FlatSpec{}
	flatten(out, "", root)
	return out, rev, nil
}

func flatten(out FlatSpec, prefix string, v any) {
	join := func(k string) string {
		if prefix == "" {
			return k
		}
		return prefix + "." + k
	}
	switch t := v.(type) {
	case map[string]any:
		if len(t) == 0 {
			out[prefix] = "{}"
		}
		for k, c := range t {
			if prefix == "" && volatileKeys[k] {
				continue
			}
			flatten(out, join(escapeKey(k)), c)
		}
	case []any:
		if len(t) == 0 {
			out[prefix] = "[]"
			return
		}
		scalars := true
		for _, c := range t {
			switch c.(type) {
			case map[string]any, []any:
				scalars = false
			}
		}
		for i, c := range t {
			if scalars {
				out[prefix+"["+scalarText(c)+"]"] = "true"
			} else {
				flatten(out, prefix+"["+strconv.Itoa(i)+"]", c)
			}
		}
	default:
		b, _ := json.Marshal(t)
		out[prefix] = string(b)
	}
}

func escapeKey(k string) string {
	return strings.NewReplacer(".", `\.`, "[", `\[`, "]", `\]`).Replace(k)
}

func scalarText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// DiffSpecs compares two flattened specs; the result is sorted by path.
func DiffSpecs(old, cur FlatSpec) []Diff {
	var out []Diff
	for p, v := range cur {
		if o, ok := old[p]; !ok {
			out = append(out, Diff{Path: p, Op: OpAdded, New: v})
		} else if o != v {
			out = append(out, Diff{Path: p, Op: OpChanged, Old: o, New: v})
		}
	}
	for p, o := range old {
		if _, ok := cur[p]; !ok {
			out = append(out, Diff{Path: p, Op: OpRemoved, Old: o})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

var (
	enumRE     = regexp.MustCompile(`\.enum\[[^\]]*\]$`)
	pagingRE   = regexp.MustCompile(`(^|\.)(parameters|properties)\.(pageToken|nextPageToken|cursor|next_cursor|\$skiptoken|skipToken)(\.|$)`)
	idFormatRE = regexp.MustCompile(`(^|\.)(properties|parameters)\.([A-Za-z]*[iI]d)\.(pattern|format|type)$`)
	limitRE    = regexp.MustCompile(`(?i)\b(max(imum)?|limit(ed|s)?|at most|up to|no more than|default(s)? (is|to)|page size)\b[^.]*\d|\d[^.]*\b(max(imum)?|limit|items|results|bytes|MB|KB|per (page|request|call))\b`)
	deprecRE   = regexp.MustCompile(`(^|\.)deprecated$`)
)

// Candidates returns the reasons a set of spec diffs is a drift candidate (FR-WAT-03): changes the
// provider may label backward compatible but that can change what a collector receives. The
// rules are fixed and only flag; a person decides relevance (FR-WAT-04).
func Candidates(diffs []Diff) []string {
	seen := map[string]bool{}
	var out []string
	add := func(reason, path string) {
		r := reason + ": " + path
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	for _, d := range diffs {
		switch {
		case d.Op == OpAdded && enumRE.MatchString(d.Path):
			add("enum value added", d.Path)
		case d.Op == OpAdded && pagingRE.MatchString(d.Path):
			add("paging introduced or extended", d.Path)
		case d.Op != OpRemoved && idFormatRE.MatchString(d.Path):
			add("ID format changed", d.Path)
		case d.Op != OpRemoved && deprecRE.MatchString(d.Path):
			add("deprecation", d.Path)
		case strings.HasSuffix(d.Path, ".description") && d.Op == OpChanged && (limitRE.MatchString(d.Old) || limitRE.MatchString(d.New)):
			add("description text about a limit changed", d.Path)
		default:
			if r := csdlCandidate(d); r != "" {
				add(r, d.Path)
			} else if r := openAPICandidate(d); r != "" {
				add(r, d.Path)
			}
		}
	}
	sort.Strings(out)
	return out
}
