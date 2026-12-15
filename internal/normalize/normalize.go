// Package normalize holds the named, versioned normalisers used by "normalized" field
// expectations. A normaliser may only remove differences that carry no evidential meaning; each one
// is documented here and its name is recorded in every manifest that uses it.
package normalize

import (
	"fmt"
	"html"
	"regexp"
	"strings"
)

// Func normalises a field value.
type Func func(string) string

var registry = map[string]Func{
	// text/v1: CRLF and CR → LF; trailing whitespace on each line removed; leading/trailing blank
	// lines removed. Does NOT change Unicode normalisation form, case, or inner whitespace.
	"text/v1": textV1,
	// html-text/v1: tags removed, entities decoded, <br> and block ends become LF, then text/v1.
	"html-text/v1": htmlTextV1,
}

// Get returns the normaliser for name.
func Get(name string) (Func, error) {
	f, ok := registry[name]
	if !ok {
		return nil, fmt.Errorf("normalize: unknown normaliser %q", name)
	}
	return f, nil
}

func textV1(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

var (
	brRE    = regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|li|tr|h[1-6])>`)
	tagRE   = regexp.MustCompile(`(?s)<[^>]*>`)
	styleRE = regexp.MustCompile(`(?is)<(style|script|head)[^>]*>.*?</(style|script|head)>`)
)

func htmlTextV1(s string) string {
	s = styleRE.ReplaceAllString(s, "")
	s = brRE.ReplaceAllString(s, "\n")
	s = tagRE.ReplaceAllString(s, "")
	return textV1(html.UnescapeString(s))
}
