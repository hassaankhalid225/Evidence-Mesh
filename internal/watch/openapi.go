package watch

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// OpenAPI 3 documents (YAML or JSON), such as the Microsoft Graph description published in the
// microsoftgraph/msgraph-metadata repository (openapi/v1.0/openapi.yaml, about 45 MB), flattened
// to the same leaf paths the JSON differ uses, so DiffSpecs and the candidate rules apply
// unchanged (FR-WAT-02).
//
// The Graph document is too large to diff leaf by leaf on every poll (it has about 1,450 paths
// and 10,000 component entries; parsing it alone takes about 430 MB of memory). So only the parts
// a source names in its focus are flattened in full; every other path item and component entry
// becomes one leaf holding the SHA-256 of its content:
//
//	paths./me/messages.get.parameters[query:$select].description = "Select properties to be returned"
//	components.schemas.microsoft\.graph\.message.allOf[1].properties.bodyPreview.type = "string"
//	paths./admin#sha256                                       = "5b0c…" (outside the focus)
//
// Every change anywhere in the document is therefore still recorded (as a changed hash naming the
// path item or component that changed), and the focus parts are recorded value by value.
//
// Lists of objects that all carry a "name" (OpenAPI parameters, tags) or a "$ref" are keyed by it
// ("[query:$top]", "[$ref=#/components/parameters/top]") instead of by position, so inserting one
// parameter is one addition, not a shift of every later index. Lists of scalars are sets, as in
// Flatten. A document with YAML anchors or aliases is refused (no alias expansion), as is one that
// is not a single OpenAPI 3 document.

// openAPIEntryHash is the suffix of the leaf that stands for a whole path item or component entry
// outside the focus.
const openAPIEntryHash = "#sha256"

// FlattenOpenAPI parses an OpenAPI 3 document and flattens it (see above). focus lists strings; a
// path item ("paths.<path>") or component entry ("components.<section>.<name>", keys escaped as
// in Flatten) is flattened in full when its path followed by "." contains one of them.
func FlattenOpenAPI(b []byte, focus []string) (FlatSpec, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("watch: OpenAPI document is not YAML or JSON: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("watch: OpenAPI source holds more than one YAML document")
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("watch: OpenAPI document is not a mapping")
	}
	root := doc.Content[0]
	pairs, err := mappingPairs(root)
	if err != nil {
		return nil, err
	}
	version := ""
	for _, p := range pairs {
		if p.key == "openapi" && p.val.Kind == yaml.ScalarNode {
			version = p.val.Value
		}
	}
	if !strings.HasPrefix(version, "3.") {
		return nil, fmt.Errorf("watch: not an OpenAPI 3 document (openapi: %q)", version)
	}
	inFocus := func(entry string) bool {
		for _, f := range focus {
			if strings.Contains(entry+".", f) {
				return true
			}
		}
		return false
	}
	out := FlatSpec{}
	entry := func(path string, n *yaml.Node) error {
		if inFocus(path) {
			return flattenYAML(out, path, n)
		}
		h := sha256.New()
		if err := hashYAML(h, n); err != nil {
			return err
		}
		out[path+openAPIEntryHash] = strconv.Quote(hex.EncodeToString(h.Sum(nil)))
		return nil
	}
	for _, p := range pairs {
		k := escapeKey(p.key)
		switch {
		case p.key == "paths" && p.val.Kind == yaml.MappingNode:
			items, err := mappingPairs(p.val)
			if err != nil {
				return nil, err
			}
			for _, it := range items {
				if err := entry("paths."+escapeKey(it.key), it.val); err != nil {
					return nil, err
				}
			}
		case p.key == "components" && p.val.Kind == yaml.MappingNode:
			sections, err := mappingPairs(p.val)
			if err != nil {
				return nil, err
			}
			for _, sec := range sections {
				if sec.val.Kind != yaml.MappingNode {
					if err := flattenYAML(out, "components."+escapeKey(sec.key), sec.val); err != nil {
						return nil, err
					}
					continue
				}
				names, err := mappingPairs(sec.val)
				if err != nil {
					return nil, err
				}
				for _, n := range names {
					if err := entry("components."+escapeKey(sec.key)+"."+escapeKey(n.key), n.val); err != nil {
						return nil, err
					}
				}
			}
		default:
			if err := flattenYAML(out, k, p.val); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

type yamlPair struct {
	key string
	val *yaml.Node
}

// mappingPairs returns a mapping's entries in document order. Keys must be scalars and unique;
// anchors and aliases are refused.
func mappingPairs(n *yaml.Node) ([]yamlPair, error) {
	if err := noAlias(n); err != nil {
		return nil, err
	}
	out := make([]yamlPair, 0, len(n.Content)/2)
	seen := make(map[string]bool, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if err := noAlias(k); err != nil {
			return nil, err
		}
		if k.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("watch: OpenAPI line %d: a mapping key is not a scalar", k.Line)
		}
		if seen[k.Value] {
			return nil, fmt.Errorf("watch: OpenAPI line %d: duplicate key %q", k.Line, k.Value)
		}
		seen[k.Value] = true
		out = append(out, yamlPair{k.Value, v})
	}
	return out, nil
}

func noAlias(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return fmt.Errorf("watch: OpenAPI line %d: YAML anchors and aliases are refused", n.Line)
	}
	return nil
}

// flattenYAML writes the leaves of n under prefix, with the conventions of Flatten.
func flattenYAML(out FlatSpec, prefix string, n *yaml.Node) error {
	if err := noAlias(n); err != nil {
		return err
	}
	join := func(k string) string {
		if prefix == "" {
			return k
		}
		return prefix + "." + k
	}
	switch n.Kind {
	case yaml.MappingNode:
		pairs, err := mappingPairs(n)
		if err != nil {
			return err
		}
		if len(pairs) == 0 {
			out[prefix] = "{}"
		}
		for _, p := range pairs {
			if err := flattenYAML(out, join(escapeKey(p.key)), p.val); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		if len(n.Content) == 0 {
			out[prefix] = "[]"
			return nil
		}
		scalars := true
		for _, c := range n.Content {
			if err := noAlias(c); err != nil {
				return err
			}
			scalars = scalars && c.Kind == yaml.ScalarNode
		}
		if scalars {
			for _, c := range n.Content {
				out[prefix+"["+c.Value+"]"] = "true"
			}
			return nil
		}
		keys := listKeys(n)
		for i, c := range n.Content {
			k := strconv.Itoa(i)
			if keys != nil {
				k = keys[i]
			}
			if err := flattenYAML(out, prefix+"["+k+"]", c); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		var v any
		if err := n.Decode(&v); err != nil {
			return fmt.Errorf("watch: OpenAPI line %d: %w", n.Line, err)
		}
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("watch: OpenAPI line %d: %w", n.Line, err)
		}
		out[prefix] = string(b)
	default:
		return fmt.Errorf("watch: OpenAPI line %d: unexpected YAML node", n.Line)
	}
	return nil
}

// listKeys returns identity keys for a list of mappings: "in:name" (or "name" without "in") when
// every element has a scalar name, "$ref=<target>" for reference elements, nil when any element
// has neither or two elements share a key (the list is then indexed by position).
func listKeys(n *yaml.Node) []string {
	keys := make([]string, len(n.Content))
	seen := map[string]bool{}
	for i, c := range n.Content {
		if c.Kind != yaml.MappingNode {
			return nil
		}
		var name, in, ref string
		for j := 0; j+1 < len(c.Content); j += 2 {
			k, v := c.Content[j], c.Content[j+1]
			if v.Kind != yaml.ScalarNode {
				continue
			}
			switch k.Value {
			case "name":
				name = v.Value
			case "in":
				in = v.Value
			case "$ref":
				ref = v.Value
			}
		}
		switch {
		case name != "" && in != "":
			keys[i] = in + ":" + name
		case name != "":
			keys[i] = name
		case ref != "":
			keys[i] = "$ref=" + ref
		default:
			return nil
		}
		keys[i] = strings.NewReplacer("[", `\[`, "]", `\]`).Replace(keys[i])
		if seen[keys[i]] {
			return nil
		}
		seen[keys[i]] = true
	}
	return keys
}

// hashYAML writes a canonical form of n into h: mappings with keys sorted (so reordering is not a
// change), sequences in order, scalars with their resolved tag. Every part is length-prefixed.
func hashYAML(h hash.Hash, n *yaml.Node) error {
	if err := noAlias(n); err != nil {
		return err
	}
	str := func(s string) {
		var l [8]byte
		binary.BigEndian.PutUint64(l[:], uint64(len(s)))
		_, _ = h.Write(l[:])
		_, _ = h.Write([]byte(s))
	}
	switch n.Kind {
	case yaml.MappingNode:
		pairs, err := mappingPairs(n)
		if err != nil {
			return err
		}
		sort.Slice(pairs, func(i, j int) bool { return pairs[i].key < pairs[j].key })
		str("map:" + strconv.Itoa(len(pairs)))
		for _, p := range pairs {
			str(p.key)
			if err := hashYAML(h, p.val); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		str("seq:" + strconv.Itoa(len(n.Content)))
		for _, c := range n.Content {
			if err := hashYAML(h, c); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		str("scalar:" + n.ShortTag())
		str(n.Value)
	default:
		return fmt.Errorf("watch: OpenAPI line %d: unexpected YAML node", n.Line)
	}
	return nil
}

var (
	// openAPIPagingParamRE: a paging parameter added to an operation (OpenAPI parameters are keyed
	// by in:name, see listKeys).
	openAPIPagingParamRE = regexp.MustCompile(`\.parameters\[([a-z]+:)?(\$skiptoken|\$skip|\$top|pageToken|cursor|skipToken)\]\.name$`)
	// openAPIPagingPropRE: an @odata.nextLink or @odata.deltaLink property, or an x-ms-pageable
	// extension, appearing in a schema or operation.
	openAPIPagingPropRE = regexp.MustCompile(`(\.properties\.@odata\\\.(nextLink|deltaLink)\.|\.x-ms-pageable\.)`)
	// openAPIDeprecationRE: Microsoft's x-ms-deprecation extension.
	openAPIDeprecationRE = regexp.MustCompile(`\.x-ms-deprecation(\.|$)`)
	// openAPIPropertyRE: the type or reference of a schema property.
	openAPIPropertyRE = regexp.MustCompile(`\.properties\.[^.]+\.(type|\$ref)$`)
	// boundRE: a bound or default of a parameter or property (Discovery documents and OpenAPI
	// schemas state page sizes this way, e.g. Admin SDK Reports maxResults "maximum": "1000").
	boundRE = regexp.MustCompile(`(^|\.)(parameters|properties)[.\[].*\.(maximum|minimum|maxItems|maxLength|default)$`)
)

// openAPICandidate applies the FR-WAT-03 rules specific to OpenAPI and to bounds and defaults; "" when
// none matches. Called after the JSON and CSDL rules.
func openAPICandidate(d Diff) string {
	switch {
	case d.Op == OpAdded && openAPIPagingParamRE.MatchString(d.Path):
		return "paging introduced or extended"
	case d.Op == OpAdded && openAPIPagingPropRE.MatchString(d.Path):
		return "paging introduced or extended"
	case d.Op != OpRemoved && openAPIDeprecationRE.MatchString(d.Path):
		return "deprecation"
	case d.Op != OpAdded && openAPIPropertyRE.MatchString(d.Path):
		return "property type changed or removed"
	case d.Op != OpRemoved && boundRE.MatchString(d.Path):
		return "bound or default value changed"
	}
	return ""
}
