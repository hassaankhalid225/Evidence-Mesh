package watch

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// OData CSDL XML (a Microsoft Graph $metadata document) flattened to the same leaf paths the JSON
// differ uses, so DiffSpecs and the candidate rules apply unchanged (FR-WAT-02).
//
// Path segments name elements by their identity, never by position, so reordering a document
// changes nothing:
//
//	Schema[microsoft.graph].EntityType[message].Property[subject].@Type      = Edm.String
//	Schema[microsoft.graph].EnumType[importance].Member[high].@Value          = 2
//	Schema[microsoft.graph].Function[delta(Collection(graph.message))]...     (overloads by parameter types)
//	Schema[microsoft.graph].Annotations[microsoft.graph.message].Annotation[Org.OData.Core.V1.Revisions]...
//
// Attributes become "@Name" leaves, element text becomes "#text". An element with neither and no
// children is a presence leaf (its own path, empty value). Elements without an identifying
// attribute (Record, Collection, ReturnType) use their tag; repeated siblings get "#2", "#3", … in
// document order (the only position-dependent part: entries of an annotation collection).

// csdlKeyAttr is the attribute that identifies an element among its siblings.
var csdlKeyAttr = map[string]string{
	"Schema":                    "Namespace",
	"Annotations":               "Target",
	"Annotation":                "Term",
	"PropertyValue":             "Property",
	"NavigationPropertyBinding": "Path",
	"Reference":                 "Uri",
	"Include":                   "Namespace",
}

// csdlWrappers carry no meaning of their own and are left out of paths.
var csdlWrappers = map[string]bool{"Edmx": true, "DataServices": true}

type csdlNode struct {
	tag      string
	attrs    []xml.Attr
	text     strings.Builder
	children []*csdlNode
}

// FlattenCSDL parses an OData CSDL XML document. A DTD is refused (no entity expansion) and the
// decoder is strict.
func FlattenCSDL(b []byte) (FlatSpec, error) {
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = true
	root := &csdlNode{}
	stack := []*csdlNode{root}
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("watch: CSDL is not XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return nil, errors.New("watch: CSDL with a DTD refused")
		case xml.StartElement:
			n := &csdlNode{tag: t.Name.Local}
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
					continue
				}
				n.attrs = append(n.attrs, a)
			}
			top := stack[len(stack)-1]
			top.children = append(top.children, n)
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			stack[len(stack)-1].text.Write(t)
		}
	}
	if len(root.children) != 1 || root.children[0].tag != "Edmx" {
		return nil, errors.New("watch: not a CSDL document (no edmx:Edmx root)")
	}
	out := FlatSpec{}
	csdlFlatten(out, "", root.children[0])
	return out, nil
}

// csdlFlatten writes the leaves of n, whose own segment is already in path.
func csdlFlatten(out FlatSpec, path string, n *csdlNode) {
	leaves := 0
	if !csdlWrappers[n.tag] {
		key := csdlKeyFor(n.tag)
		for _, a := range n.attrs {
			if a.Name.Local == key {
				continue // part of the segment
			}
			out[joinPath(path, "@"+a.Name.Local)] = a.Value
			leaves++
		}
		if t := strings.TrimSpace(n.text.String()); t != "" {
			out[joinPath(path, "#text")] = t
			leaves++
		}
		if leaves == 0 && len(n.children) == 0 {
			out[path] = ""
		}
	}
	seen := map[string]int{}
	for _, c := range n.children {
		if csdlWrappers[c.tag] {
			csdlFlatten(out, path, c)
			continue
		}
		seg := c.tag
		if id := c.id(); id != "" {
			seg += "[" + id + "]"
		}
		seen[seg]++
		if seen[seg] > 1 {
			seg += fmt.Sprintf("#%d", seen[seg])
		}
		csdlFlatten(out, joinPath(path, seg), c)
	}
}

func csdlKeyFor(tag string) string {
	if k := csdlKeyAttr[tag]; k != "" {
		return k
	}
	return "Name"
}

func joinPath(prefix, seg string) string {
	if prefix == "" {
		return seg
	}
	return prefix + "." + seg
}

func (n *csdlNode) attr(name string) string {
	for _, a := range n.attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// id is the element's identity: its key attribute, and for actions and functions also the
// parameter types, because OData overloads share a name.
func (n *csdlNode) id() string {
	id := n.attr(csdlKeyFor(n.tag))
	if id != "" && (n.tag == "Action" || n.tag == "Function") {
		var types []string
		for _, c := range n.children {
			if c.tag == "Parameter" {
				types = append(types, c.attr("Type"))
			}
		}
		id += "(" + strings.Join(types, ",") + ")"
	}
	return id
}

// CSDL candidate rules (FR-WAT-03), in addition to the JSON rules in Candidates.
var (
	csdlEnumRE     = regexp.MustCompile(`EnumType\[[^\]]+\]\.Member\[[^\]]+\]\.@Value$`)
	csdlTypeRE     = regexp.MustCompile(`(Property|NavigationProperty)\[[^\]]+\]\.@Type$`)
	csdlNullableRE = regexp.MustCompile(`Property\[[^\]]+\]\.@Nullable$`)
	csdlDescRE     = regexp.MustCompile(`\[(Org\.OData\.Core\.V1\.)?(Long)?Description\]\.@String$`)
	csdlCapRE      = regexp.MustCompile(`Annotation\[Org\.OData\.Capabilities\.V1\.[^\]]+\]`)
)

func csdlCandidate(d Diff) string {
	switch {
	case d.Op == OpAdded && strings.Contains(d.New, "RevisionKind/Deprecated"):
		return "deprecation"
	case d.Op == OpAdded && csdlEnumRE.MatchString(d.Path):
		return "enum value added"
	case d.Op == OpChanged && csdlTypeRE.MatchString(d.Path):
		return "property type changed"
	case d.Op == OpRemoved && csdlTypeRE.MatchString(d.Path):
		return "property removed"
	case d.Op != OpRemoved && csdlNullableRE.MatchString(d.Path):
		return "nullability changed"
	case csdlCapRE.MatchString(d.Path):
		return "query capability changed"
	case d.Op != OpRemoved && csdlDescRE.MatchString(d.Path) && (limitRE.MatchString(d.Old) || limitRE.MatchString(d.New)):
		return "description text about a limit changed"
	}
	return ""
}
