// Package rawjson finds one item inside a raw provider response, without changing a byte of it.
//
// A pack keeps every provider response whole, content-addressed by its SHA-256 (internal/capture):
// a list page holds many items. To show a reader the raw JSON of one item (PRD F-WEB-02,
// FR-WEB-02), Locate walks the page and returns the exact bytes of the object that carries the
// item's provider ID, with its RFC 6901 JSON Pointer inside the page. Nothing is re-encoded or
// normalised: the bytes returned are a contiguous slice of the stored page, so their SHA-256 can
// be recomputed by anyone who extracts the same slice from the capture.
//
// The rule is fixed and deterministic (no heuristics that depend on the data's size or order of
// arrival):
//
//  1. Walk the page in document order (pre-order: an object before the values inside it).
//  2. The first object with a member "id" whose value is the JSON string equal to the provider ID
//     is the item. Microsoft Graph messages, Gmail messages and the simulator's items carry their
//     ID this way.
//  3. Only if no object matched by rule 2 and the provider ID has the form "<container>/<ts>" (the
//     Slack connector's message IDs, internal/provider/slack messageID), the first object with a
//     member "ts" equal to the part after the last "/" is the item.
//
// Matches counts every object that satisfies the rule that matched, so a page that holds the ID
// twice is reported, not hidden.
package rawjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// MaxDepth is the deepest nesting Locate walks. Provider pages are a few levels deep; a page
// nested deeper than this is refused rather than walked (each level re-reads its bytes).
const MaxDepth = 64

// ErrNotJSON is returned for a page that is not one valid JSON value.
var ErrNotJSON = errors.New("rawjson: the page is not valid JSON")

// ErrTooDeep is returned for a page nested deeper than MaxDepth.
var ErrTooDeep = fmt.Errorf("rawjson: the page is nested deeper than %d levels", MaxDepth)

// Match is where the item sits in the page.
type Match struct {
	// Raw is the exact bytes of the item's JSON object, a slice of the page.
	Raw []byte
	// Pointer is the RFC 6901 JSON Pointer of the object in the page ("" is the whole page).
	Pointer string
	// MatchedBy is the member that identified the object: "id" or "ts".
	MatchedBy string
	// Matches is the number of objects in the page the same rule matches (at least 1).
	Matches int
}

// Locate returns the item with provider ID id in page, or ok=false when the page does not hold
// it. An error means the page could not be walked (not JSON, or too deeply nested).
func Locate(page []byte, id string) (m Match, ok bool, err error) {
	if !json.Valid(page) {
		return Match{}, false, ErrNotJSON
	}
	if id == "" {
		return Match{}, false, nil
	}
	if m, ok, err = locateBy(page, "id", id); err != nil || ok {
		return m, ok, err
	}
	if i := strings.LastIndex(id, "/"); i > 0 && i < len(id)-1 {
		return locateBy(page, "ts", id[i+1:])
	}
	return Match{}, false, nil
}

func locateBy(page []byte, member, want string) (Match, bool, error) {
	w := walker{member: member, want: want}
	if err := w.walk(bytes.TrimSpace(page), "", 0); err != nil {
		return Match{}, false, err
	}
	if w.matches == 0 {
		return Match{}, false, nil
	}
	return Match{Raw: w.raw, Pointer: w.pointer, MatchedBy: member, Matches: w.matches}, true, nil
}

type walker struct {
	member, want string
	matches      int
	raw          []byte
	pointer      string
}

// walk visits the value v (exact bytes) at pointer p.
func (w *walker) walk(v []byte, p string, depth int) error {
	if len(v) == 0 || (v[0] != '{' && v[0] != '[') {
		return nil // a scalar holds no object
	}
	if depth >= MaxDepth {
		return ErrTooDeep
	}
	dec := json.NewDecoder(bytes.NewReader(v))
	dec.UseNumber()
	if _, err := dec.Token(); err != nil { // the opening delimiter
		return ErrNotJSON
	}
	type child struct {
		ptr string
		raw json.RawMessage
	}
	var children []child
	if v[0] == '{' {
		hit := false
		for dec.More() {
			t, err := dec.Token()
			if err != nil {
				return ErrNotJSON
			}
			key, _ := t.(string)
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return ErrNotJSON
			}
			if key == w.member && !hit {
				var s string
				if json.Unmarshal(raw, &s) == nil && s == w.want {
					hit = true
				}
			}
			children = append(children, child{p + "/" + escape(key), raw})
		}
		if hit {
			w.matches++
			if w.matches == 1 {
				w.raw, w.pointer = v, p
			}
		}
	} else {
		for i := 0; dec.More(); i++ {
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return ErrNotJSON
			}
			children = append(children, child{p + "/" + strconv.Itoa(i), raw})
		}
	}
	if _, err := dec.Token(); err != nil && !errors.Is(err, io.EOF) { // the closing delimiter
		return ErrNotJSON
	}
	for _, c := range children {
		if err := w.walk(c.raw, c.ptr, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// escape encodes a member name as a JSON Pointer reference token (RFC 6901 §3: "~" as "~0", then
// "/" as "~1").
func escape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}
