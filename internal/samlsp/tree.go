package samlsp

import (
	"errors"
	"fmt"

	"github.com/beevik/etree"
)

// parseTree checks b with prescan and parses it into an etree document (strict, no entities).
func parseTree(b []byte) (*etree.Element, error) {
	if err := prescan(b); err != nil {
		return nil, err
	}
	doc := etree.NewDocument()
	if err := doc.ReadFromBytes(b); err != nil {
		return nil, errors.New("not well-formed XML")
	}
	root := doc.Root()
	if root == nil {
		return nil, errors.New("no root element")
	}
	return root, nil
}

// safeName returns a tag for an error detail: the callers pass elements already matched by
// namespace and local name, but a name that is not a short plain word is never echoed.
func safeName(tag string) string {
	if len(tag) == 0 || len(tag) > 40 {
		return "an element"
	}
	for i, c := range tag {
		letter := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
		digit := i > 0 && c >= '0' && c <= '9'
		if !letter && !digit {
			return "an element"
		}
	}
	return tag
}

// is reports whether el is the element {ns}local, resolving its prefix through the tree (so a
// look-alike in another namespace, the GO-2026-6909 class, never matches).
func is(el *etree.Element, ns, local string) bool {
	return el != nil && el.Tag == local && el.NamespaceURI() == ns
}

// children returns el's child elements named {ns}local, in document order.
func children(el *etree.Element, ns, local string) []*etree.Element {
	var out []*etree.Element
	for _, c := range el.ChildElements() {
		if is(c, ns, local) {
			out = append(out, c)
		}
	}
	return out
}

// optChild returns el's only child {ns}local, nil when there is none, and an error when there
// are several.
func optChild(el *etree.Element, ns, local string) (*etree.Element, error) {
	cs := children(el, ns, local)
	switch len(cs) {
	case 0:
		return nil, nil
	case 1:
		return cs[0], nil
	}
	return nil, fmt.Errorf("%s has %d %s elements; at most one is allowed", safeName(el.Tag), len(cs), local)
}

// oneChild returns el's only child {ns}local, or an error when there is none or several.
func oneChild(el *etree.Element, ns, local string) (*etree.Element, error) {
	c, err := optChild(el, ns, local)
	if err == nil && c == nil {
		err = fmt.Errorf("%s has no %s element", safeName(el.Tag), local)
	}
	return c, err
}

// attr returns the value of el's unprefixed attribute name and whether it is present.
func attr(el *etree.Element, name string) (string, bool) {
	for _, a := range el.Attr {
		if a.Space == "" && a.Key == name {
			return a.Value, true
		}
	}
	return "", false
}

// text returns el's text content. el must hold text only: a child element (or anything else that
// is not character data) is an error, so a value can never be split around hidden content.
func text(el *etree.Element) (string, error) {
	s := ""
	for _, t := range el.Child {
		cd, ok := t.(*etree.CharData)
		if !ok {
			return "", fmt.Errorf("%s holds more than text", safeName(el.Tag))
		}
		s += cd.Data
	}
	return s, nil
}

// descendants returns every element below el (not el itself) named {ns}local.
func descendants(el *etree.Element, ns, local string) []*etree.Element {
	var out []*etree.Element
	var walk func(*etree.Element)
	walk = func(e *etree.Element) {
		for _, c := range e.ChildElements() {
			if is(c, ns, local) {
				out = append(out, c)
			}
			walk(c)
		}
	}
	walk(el)
	return out
}
