package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
)

// MarkerPrefix starts every EvidenceMesh marker. The "1" is the marker format version.
const MarkerPrefix = "EM1-"

var (
	keyRE     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	nameRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	versionRE = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
)

// Expanded is the deterministic expansion of a fixture set.
type Expanded struct {
	Metadata Metadata `json:"metadata"`
	// SourceHash is SHA-256 (hex) of the canonical JSON of the parsed fixture set.
	SourceHash string            `json:"sourceHash"`
	Containers []Container       `json:"containers"`
	Items      []model.Item      `json:"items"` // expected final state, sorted by key
	Steps      []Step            `json:"steps"` // ordered seeding plan
	Blobs      map[string]string `json:"-"`     // sha256 hex → content, for seeders
	// ExpectedHash is SHA-256 (hex) of the canonical JSON of {metadata, sourceHash, containers, items}.
	ExpectedHash string `json:"expectedHash"`
}

// Step is one operation of the seeding plan. Seeders execute steps strictly in order.
type Step struct {
	Seq       int               `json:"seq"`
	Action    string            `json:"action"` // createContainer|create|edit|delete|restore|move|react|unreact|addVersion
	Container string            `json:"container,omitempty"`
	Key       string            `json:"key,omitempty"`
	Kind      string            `json:"kind,omitempty"`
	Parent    string            `json:"parent,omitempty"`
	Name      string            `json:"name,omitempty"` // container display name
	Fields    map[string]string `json:"fields,omitempty"`
	Children  []model.Item      `json:"children,omitempty"`
	ChildKey  string            `json:"childKey,omitempty"`
}

// ValidationError lists every problem found in a fixture set (not just the first).
type ValidationError struct{ Problems []string }

func (e *ValidationError) Error() string {
	return "fixture invalid:\n  - " + strings.Join(e.Problems, "\n  - ")
}

type expander struct {
	cat        model.Catalogue
	set        *Set
	hash8      string
	problems   []string
	containers map[string]Container
	items      map[string]*model.Item
	order      []string
	steps      []Step
	blobs      map[string]string
}

func (x *expander) fail(format string, a ...any) {
	x.problems = append(x.problems, fmt.Sprintf(format, a...))
}

// Expand validates s against the provider catalogue and expands it. It is a pure function:
// the same set and catalogue always produce identical output (tested in expand_test.go).
func Expand(s *Set, cat model.Catalogue) (*Expanded, error) {
	srcCanon, err := canon.Marshal(s)
	if err != nil {
		return nil, fmt.Errorf("fixture: canonicalise source: %w", err)
	}
	srcSum := sha256.Sum256(srcCanon)
	srcHash := hex.EncodeToString(srcSum[:])
	x := &expander{
		cat:        cat,
		set:        s,
		hash8:      srcHash[:8],
		containers: map[string]Container{},
		items:      map[string]*model.Item{},
		blobs:      map[string]string{},
	}
	x.validateHeader()
	for _, c := range s.Spec.Containers {
		x.addContainer(c)
	}
	for _, it := range s.Spec.Items {
		x.addItem(it)
	}
	for _, g := range s.Spec.Generators {
		x.runGenerator(g)
	}
	if len(x.problems) > 0 {
		return nil, &ValidationError{Problems: x.problems}
	}

	out := &Expanded{
		Metadata:   s.Metadata,
		SourceHash: srcHash,
		Steps:      x.steps,
		Blobs:      x.blobs,
	}
	for _, c := range x.containers {
		out.Containers = append(out.Containers, c)
	}
	sort.Slice(out.Containers, func(i, j int) bool { return out.Containers[i].Key < out.Containers[j].Key })
	for _, k := range x.order {
		out.Items = append(out.Items, *x.items[k])
	}
	model.SortItems(out.Items)
	h, err := hashExpected(out)
	if err != nil {
		return nil, err
	}
	out.ExpectedHash = h
	return out, nil
}

func hashExpected(e *Expanded) (string, error) {
	b, err := canon.Marshal(struct {
		Metadata   Metadata     `json:"metadata"`
		SourceHash string       `json:"sourceHash"`
		Containers []Container  `json:"containers"`
		Items      []model.Item `json:"items"`
	}{e.Metadata, e.SourceHash, e.Containers, e.Items})
	if err != nil {
		return "", fmt.Errorf("fixture: canonicalise expected state: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func (x *expander) validateHeader() {
	s := x.set
	if s.APIVersion != APIVersion {
		x.fail("apiVersion must be %q, got %q", APIVersion, s.APIVersion)
	}
	if s.Kind != "FixtureSet" {
		x.fail("kind must be FixtureSet, got %q", s.Kind)
	}
	if !nameRE.MatchString(s.Metadata.Name) {
		x.fail("metadata.name %q must match %s", s.Metadata.Name, nameRE)
	}
	if !versionRE.MatchString(s.Metadata.Version) {
		x.fail("metadata.version %q must be MAJOR.MINOR.PATCH", s.Metadata.Version)
	}
	if s.Metadata.Provider == "" || s.Metadata.EvidenceType == "" {
		x.fail("metadata.provider and metadata.evidenceType are required")
	}
}

// Marker returns the marker for an item key in this set.
func (x *expander) marker(key string) string { return MarkerPrefix + x.hash8 + "-" + key }

func (x *expander) addContainer(c Container) {
	if !keyRE.MatchString(c.Key) {
		x.fail("container key %q must match %s", c.Key, keyRE)
		return
	}
	if _, dup := x.containers[c.Key]; dup {
		x.fail("duplicate container key %q", c.Key)
		return
	}
	if _, ok := x.cat[c.Kind]; !ok {
		x.fail("container %q: unknown kind %q for provider %q", c.Key, c.Kind, x.set.Metadata.Provider)
		return
	}
	if c.Name == "" {
		c.Name = c.Key
	}
	x.containers[c.Key] = c
	x.steps = append(x.steps, Step{Seq: len(x.steps), Action: "createContainer", Container: c.Key, Kind: c.Kind, Name: c.Name})
}

func (x *expander) addItem(def ItemDef) {
	where := fmt.Sprintf("item %q", def.Key)
	if !keyRE.MatchString(def.Key) {
		x.fail("%s: key must match %s", where, keyRE)
		return
	}
	if _, dup := x.items[def.Key]; dup {
		x.fail("%s: duplicate key", where)
		return
	}
	spec, ok := x.cat[def.Kind]
	if !ok {
		x.fail("%s: unknown kind %q", where, def.Kind)
		return
	}
	container := def.Container
	if def.Parent != "" {
		p, ok := x.items[def.Parent]
		if !ok {
			x.fail("%s: parent %q must be defined before the reply", where, def.Parent)
			return
		}
		if container != "" && container != p.Container {
			x.fail("%s: reply must live in its parent's container %q", where, p.Container)
		}
		container = p.Container
	}
	if _, ok := x.containers[container]; !ok {
		x.fail("%s: unknown container %q", where, container)
		return
	}

	item := &model.Item{Key: def.Key, Kind: def.Kind, Container: container, Parent: def.Parent, Marker: x.marker(def.Key), Position: -1}
	fields, ok := x.canonFields(where, spec, def.Fields, true)
	if !ok {
		return
	}
	x.applyMarker(spec, fields, item.Marker)
	item.Fields = fields

	for fname, mode := range def.Expect {
		if _, ok := spec.Field(fname); !ok {
			x.fail("%s: expect override for unknown field %q", where, fname)
		}
		switch model.ExpectMode(mode) {
		case model.Exact, model.Normalized, model.Captured, model.Tolerance, model.Presence, model.Ignore:
		default:
			x.fail("%s: invalid expect mode %q for field %q", where, mode, fname)
		}
	}

	var children []model.Item
	for _, cd := range def.Children {
		c, ok := x.child(where, spec, cd)
		if !ok {
			return
		}
		children = append(children, c)
	}
	item.Children = children
	if !x.uniqueChildIdentities(where, item) {
		return
	}

	x.steps = append(x.steps, Step{
		Seq: len(x.steps), Action: "create", Container: container, Key: def.Key, Kind: def.Kind,
		Parent: def.Parent, Fields: copyMap(fields), Children: cloneItems(children),
	})

	for i, op := range def.Lifecycle {
		x.applyOp(fmt.Sprintf("%s lifecycle[%d]", where, i), spec, item, op)
	}
	if len(def.Expect) > 0 {
		item.Expect = map[string]model.ExpectMode{}
		for f, m := range def.Expect {
			item.Expect[f] = model.ExpectMode(m)
		}
	}
	x.items[def.Key] = item
	x.order = append(x.order, def.Key)
}

func (x *expander) child(where string, parent model.KindSpec, cd ItemDef) (model.Item, bool) {
	cw := fmt.Sprintf("%s child %q", where, cd.Key)
	if !keyRE.MatchString(cd.Key) {
		x.fail("%s: key must match %s", cw, keyRE)
		return model.Item{}, false
	}
	if !contains(parent.ChildKinds, cd.Kind) {
		x.fail("%s: kind %q is not a child kind of %q", cw, cd.Kind, parent.Kind)
		return model.Item{}, false
	}
	cs, ok := x.cat[cd.Kind]
	if !ok {
		x.fail("%s: unknown kind %q", cw, cd.Kind)
		return model.Item{}, false
	}
	f, ok := x.canonFields(cw, cs, cd.Fields, true)
	if !ok {
		return model.Item{}, false
	}
	return model.Item{Key: cd.Key, Kind: cd.Kind, Fields: f, Position: -1}, true
}

func (x *expander) uniqueChildIdentities(where string, it *model.Item) bool {
	seenKey := map[string]bool{}
	seenID := map[string]bool{}
	for _, c := range it.Children {
		if seenKey[c.Key] {
			x.fail("%s: duplicate child key %q", where, c.Key)
			return false
		}
		seenKey[c.Key] = true
		mf := x.cat[c.Kind].MarkerField()
		if mf == "" {
			continue
		}
		id := c.Kind + "\x00" + c.Fields[mf]
		if seenID[id] {
			x.fail("%s: children of kind %q must have distinct %q values (it identifies them)", where, c.Kind, mf)
			return false
		}
		seenID[id] = true
	}
	return true
}

func (x *expander) applyOp(where string, spec model.KindSpec, item *model.Item, op Op) {
	if !spec.AllowsOp(op.Op) {
		x.fail("%s: operation %q not supported for kind %q", where, op.Op, spec.Kind)
		return
	}
	step := Step{Seq: len(x.steps), Action: op.Op, Container: item.Container, Key: item.Key, Kind: item.Kind}
	switch op.Op {
	case "edit":
		f, ok := x.canonFields(where, spec, op.Fields, false)
		if !ok {
			return
		}
		if len(f) == 0 {
			x.fail("%s: edit needs at least one field", where)
			return
		}
		item.History = append(item.History, copyMap(item.Fields))
		for k, v := range f {
			item.Fields[k] = v
		}
		x.applyMarker(spec, item.Fields, item.Marker)
		item.Edited = true
		step.Fields = map[string]string{}
		for k := range f {
			step.Fields[k] = item.Fields[k]
		}
	case "delete":
		if item.Deleted {
			x.fail("%s: item already deleted", where)
			return
		}
		item.Deleted = true
	case "restore":
		if !item.Deleted {
			x.fail("%s: restore of an item that is not deleted", where)
			return
		}
		item.Deleted = false
	case "move":
		if _, ok := x.containers[op.To]; !ok {
			x.fail("%s: move to unknown container %q", where, op.To)
			return
		}
		item.Container = op.To
		step.Container = op.To
	case "react", "addVersion":
		if op.Child == nil {
			x.fail("%s: %s needs child", where, op.Op)
			return
		}
		c, ok := x.child(where, spec, *op.Child)
		if !ok {
			return
		}
		if op.Op == "addVersion" {
			f, ok := x.canonFields(where, spec, op.Fields, false)
			if !ok {
				return
			}
			item.History = append(item.History, copyMap(item.Fields))
			for k, v := range f {
				item.Fields[k] = v
			}
			x.applyMarker(spec, item.Fields, item.Marker)
			step.Fields = f
		}
		item.Children = append(item.Children, c)
		if !x.uniqueChildIdentities(where, item) {
			return
		}
		step.Children = []model.Item{c}
	case "unreact":
		idx := -1
		for i, c := range item.Children {
			if c.Key == op.ChildKey {
				idx = i
			}
		}
		if idx < 0 {
			x.fail("%s: unreact of unknown child %q", where, op.ChildKey)
			return
		}
		item.Children = append(item.Children[:idx], item.Children[idx+1:]...)
		step.ChildKey = op.ChildKey
	default:
		x.fail("%s: unknown operation %q", where, op.Op)
		return
	}
	x.steps = append(x.steps, step)
}

// applyMarker embeds the item's marker into the kind's marker field: "<value> [<marker>]".
func (x *expander) applyMarker(spec model.KindSpec, fields map[string]string, marker string) {
	mf := spec.MarkerField()
	if mf == "" {
		return
	}
	v := fields[mf]
	v = strings.TrimSuffix(v, " ["+marker+"]")
	if v == "" {
		fields[mf] = "[" + marker + "]"
		return
	}
	if v == "["+marker+"]" {
		fields[mf] = v
		return
	}
	fields[mf] = v + " [" + marker + "]"
}

// canonFields converts YAML values to canonical strings according to the kind's field types.
// The pseudo-field "content" is turned into sha256 + size when the kind declares those fields.
func (x *expander) canonFields(where string, spec model.KindSpec, in map[string]any, requireSettable bool) (map[string]string, bool) {
	out := map[string]string{}
	ok := true
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, name := range keys {
		raw := in[name]
		if name == "content" {
			s, isStr := raw.(string)
			_, hasSHA := spec.Field("sha256")
			if !isStr || !hasSHA {
				x.fail("%s: pseudo-field content needs a string value and a kind with a sha256 field", where)
				ok = false
				continue
			}
			sum := sha256.Sum256([]byte(s))
			h := hex.EncodeToString(sum[:])
			x.blobs[h] = s
			out["sha256"] = h
			if _, hasSize := spec.Field("size"); hasSize {
				out["size"] = strconv.Itoa(len(s))
			}
			continue
		}
		fs, known := spec.Field(name)
		if !known {
			x.fail("%s: unknown field %q for kind %q", where, name, spec.Kind)
			ok = false
			continue
		}
		if requireSettable && !fs.Settable {
			x.fail("%s: field %q is server-assigned and cannot be set by a fixture", where, name)
			ok = false
			continue
		}
		v, err := canonValue(fs.Type, raw)
		if err != nil {
			x.fail("%s: field %q: %v", where, name, err)
			ok = false
			continue
		}
		out[name] = v
	}
	return out, ok
}

// canonValue renders a YAML-decoded value in the canonical textual form for its declared type.
func canonValue(t model.FieldType, v any) (string, error) {
	switch t {
	case model.String:
		s, ok := v.(string)
		if !ok {
			return "", fmt.Errorf("expected string, got %T", v)
		}
		return s, nil
	case model.Int:
		switch n := v.(type) {
		case int:
			return strconv.Itoa(n), nil
		case int64:
			return strconv.FormatInt(n, 10), nil
		}
		return "", fmt.Errorf("expected integer, got %T", v)
	case model.Bool:
		b, ok := v.(bool)
		if !ok {
			return "", fmt.Errorf("expected boolean, got %T", v)
		}
		return strconv.FormatBool(b), nil
	case model.Time:
		s, ok := v.(string)
		if !ok {
			return "", fmt.Errorf("expected RFC 3339 timestamp, got %T", v)
		}
		ts, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return "", fmt.Errorf("expected RFC 3339 timestamp: %w", err)
		}
		return model.FormatTime(ts), nil
	case model.StringList:
		list, ok := v.([]any)
		if !ok {
			return "", fmt.Errorf("expected list of strings, got %T", v)
		}
		ss := make([]string, 0, len(list))
		for _, e := range list {
			s, ok := e.(string)
			if !ok {
				return "", errors.New("list elements must be strings")
			}
			ss = append(ss, s)
		}
		b, err := canon.Marshal(ss)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	return "", fmt.Errorf("unsupported field type %q", t)
}

// MarshalJSON keeps Expanded output stable for golden files.
func (e *Expanded) MarshalJSON() ([]byte, error) {
	type alias Expanded
	b, err := json.Marshal((*alias)(e))
	if err != nil {
		return nil, err
	}
	return canon.Canonicalize(b)
}

func copyMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneItems(in []model.Item) []model.Item {
	out := make([]model.Item, len(in))
	for i, it := range in {
		out[i] = it
		out[i].Fields = copyMap(it.Fields)
	}
	return out
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
