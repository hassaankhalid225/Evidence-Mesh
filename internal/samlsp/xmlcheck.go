package samlsp

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// Limits on a SAML message before it is parsed into a tree (ADR-0025 §3). A real Response from
// Entra ID, Okta or Google is a few kilobytes and a handful of levels deep; the limits leave room
// for large group claims and refuse anything built to exhaust memory or the stack
// (GO-2026-6816, GO-2026-6819 and GO-2026-6821 are of that kind).
const (
	MaxMessageBytes = 256 << 10 // decoded XML of one Response or metadata document
	MaxDepth        = 24        // element nesting
	MaxElements     = 20000     // elements in one document
	MaxAttrs        = 64        // attributes on one element
)

// prescan checks a document's form with encoding/xml's strict tokenizer before etree parses it:
//
//   - UTF-8 only (no other encoding declaration, no invalid UTF-8);
//   - no DOCTYPE or other directive, no processing instruction except the XML declaration at the
//     very start, no comment anywhere (comments inside signed text are the "comment truncation"
//     attack class; no identity provider needs them);
//   - nesting depth, element count and attributes per element within the limits above;
//   - no element with the same attribute name twice (etree would silently keep one);
//   - every ID attribute (unprefixed "ID") unique in the document (SAML core §1.3.4 makes IDs
//     unique; a duplicate is how signature wrapping hides a second element with the signed ID).
func prescan(b []byte) error {
	if len(b) > MaxMessageBytes {
		return fmt.Errorf("document is %d bytes, more than %d", len(b), MaxMessageBytes)
	}
	if !utf8.Valid(b) {
		return errors.New("document is not valid UTF-8")
	}
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = true
	// No CharsetReader: a declaration naming any encoding other than UTF-8 is an error.
	depth, elements, roots, first := 0, 0, 0, true
	ids := map[string]bool{}
	for {
		tok, err := d.RawToken()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			// Parser errors can quote element names: keep the line only.
			var se *xml.SyntaxError
			if errors.As(err, &se) {
				return fmt.Errorf("not well-formed XML (line %d)", se.Line)
			}
			return errors.New("not well-formed XML")
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			elements++
			if depth == 1 {
				if roots++; roots > 1 {
					return errors.New("more than one root element")
				}
			}
			if depth > MaxDepth {
				return fmt.Errorf("elements nested more than %d deep", MaxDepth)
			}
			if elements > MaxElements {
				return fmt.Errorf("more than %d elements", MaxElements)
			}
			if len(t.Attr) > MaxAttrs {
				return fmt.Errorf("element number %d has more than %d attributes", elements, MaxAttrs)
			}
			seen := make(map[xml.Name]bool, len(t.Attr))
			for _, a := range t.Attr {
				if seen[a.Name] {
					return fmt.Errorf("element number %d repeats an attribute", elements)
				}
				seen[a.Name] = true
				if a.Name.Space == "" && a.Name.Local == "ID" {
					if ids[a.Value] {
						return errors.New("two elements have the same ID")
					}
					ids[a.Value] = true
				}
			}
		case xml.EndElement:
			depth--
		case xml.Comment:
			return errors.New("comments are not accepted")
		case xml.Directive:
			return errors.New("DOCTYPE and other directives are not accepted")
		case xml.ProcInst:
			if !first || t.Target != "xml" {
				return errors.New("processing instructions are not accepted")
			}
			if enc := xmlDeclEncoding(string(t.Inst)); enc != "" && !strings.EqualFold(enc, "utf-8") {
				return errors.New("the XML declaration names an encoding other than UTF-8 (UTF-8 only)")
			}
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(t)) > 0 {
				return errors.New("text outside the root element")
			}
		}
		if _, ws := tok.(xml.CharData); !ws {
			first = false
		}
	}
	if elements == 0 {
		return errors.New("no root element")
	}
	return nil
}

// xmlDeclEncoding returns the encoding named in an XML declaration's content, or "".
func xmlDeclEncoding(inst string) string {
	i := strings.Index(inst, "encoding")
	if i < 0 {
		return ""
	}
	rest := strings.TrimLeft(inst[i+len("encoding"):], " \t\r\n")
	if !strings.HasPrefix(rest, "=") {
		return ""
	}
	rest = strings.TrimLeft(rest[1:], " \t\r\n")
	if rest == "" || (rest[0] != '"' && rest[0] != '\'') {
		return ""
	}
	q := rest[0]
	end := strings.IndexByte(rest[1:], q)
	if end < 0 {
		return ""
	}
	return rest[1 : 1+end]
}
