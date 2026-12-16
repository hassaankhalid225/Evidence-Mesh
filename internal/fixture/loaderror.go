package fixture

import (
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Loader error codes (PRD FR-FIX-02, FR-FIX-06). A code is stable across releases: tools and tests match on
// the code, never on the message. FIXTURE_LANGUAGE.md §1.1 lists them.
const (
	CodeSyntax            = "FDL-SYNTAX"        // not well-formed YAML
	CodeAnchor            = "FDL-ANCHOR"        // a YAML anchor (&name)
	CodeAlias             = "FDL-ALIAS"         // a YAML alias (*name)
	CodeCustomTag         = "FDL-CUSTOM-TAG"    // a tag other than the YAML core "!!" tags
	CodeFloat             = "FDL-FLOAT"         // a floating-point scalar (1.5, 1e3, .inf, .nan, !!float)
	CodeUnknownField      = "FDL-UNKNOWN-FIELD" // a key the FDL v1 schema does not define
	CodeDuplicateKey      = "FDL-DUPLICATE-KEY" // the same key twice in one mapping
	CodeType              = "FDL-TYPE"          // a value of the wrong YAML type for its key
	CodeMultipleDocuments = "FDL-MULTIPLE-DOCS" // more than one YAML document in the file

	// Synthetic-content codes (PRD FR-FIX-06, NFR-PRIV-01; synthetic.go, FIXTURE_LANGUAGE.md §1.2).
	CodeEmailDomain = "FDL-EMAIL-DOMAIN" // an e-mail address on a domain that is not reserved or a configured tenant domain
	CodeURLDomain   = "FDL-URL-DOMAIN"   // a URL or www host that is not reserved or a configured tenant domain
	CodeIPAddress   = "FDL-IP-ADDRESS"   // an IP address outside the documentation ranges
	CodePhoneNumber = "FDL-PHONE-NUMBER" // a phone-number-like digit run (7+ digits) not allow-listed
	CodePersona     = "FDL-PERSONA"      // a person field, or a tenant-domain address, not naming a fabricated persona
)

// LoadError is a fixture file the loader refuses. Parse returns no Set with it, so a refused file
// never reaches expansion.
type LoadError struct {
	Code string // one of the Code* constants
	Line int    // 1-based line of the offending node; 0 when unknown
	Msg  string
}

func (e *LoadError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%s: yaml line %d: %s", e.Code, e.Line, e.Msg)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Msg)
}

// LoadErrorCode returns the loader error code carried by err ("" when err is not a LoadError).
func LoadErrorCode(err error) string {
	var le *LoadError
	if errors.As(err, &le) {
		return le.Code
	}
	return ""
}

// decodeError classifies a yaml.v3 decoding error. A *yaml.TypeError may hold several problems;
// the code is the one of the first, and the message keeps them all.
func decodeError(err error) error {
	var te *yaml.TypeError
	if !errors.As(err, &te) || len(te.Errors) == 0 {
		msg := strings.TrimPrefix(err.Error(), "yaml: ")
		// yaml.v3 refuses an alias to an anchor it has not seen while parsing. An alias to an
		// anchor defined earlier is refused by checkPlainYAML at the anchor (CodeAnchor).
		if strings.Contains(msg, "unknown anchor") {
			return &LoadError{Code: CodeAlias, Msg: msg}
		}
		return &LoadError{Code: CodeSyntax, Msg: msg}
	}
	code := CodeType
	first := te.Errors[0]
	switch {
	case strings.Contains(first, "not found in type"):
		code = CodeUnknownField
	case strings.Contains(first, "already defined"):
		code = CodeDuplicateKey
	}
	return &LoadError{Code: code, Msg: strings.Join(te.Errors, "; ")}
}
