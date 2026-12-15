// Package canon produces canonical JSON bytes following RFC 8785 (JSON Canonicalization Scheme,
// "JCS") for the restricted JSON profile EvidenceMesh uses in signed evidence.
//
// Why: a signature is over bytes, not over "the same JSON". Two serialisers can emit the same data
// with different key order or escaping; JCS defines exactly one byte sequence per JSON value so an
// independent verifier can recompute it.
//
// EvidenceMesh profile (stricter than RFC 8785, documented in docs/methodology/VERIFYING_EVIDENCE.md):
//   - Numbers must be integers in the IEEE-754 safe range [-(2^53-1), 2^53-1]. Floats, exponents
//     and "-0" are rejected. For integers in this range RFC 8785 number serialisation is simply the
//     shortest decimal form, so no float formatting algorithm is required to re-implement us.
//   - Duplicate object keys are rejected (RFC 8785 §3.1 requires I-JSON, RFC 7493, which forbids them).
//   - Input must be valid UTF-8; lone surrogates in \u escapes are rejected.
package canon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// maxSafeInteger is 2^53-1, the largest integer exactly representable as an IEEE-754 double.
const maxSafeInteger = 1<<53 - 1

// ErrNotCanonicalisable is wrapped by every error caused by input outside the supported profile.
var ErrNotCanonicalisable = errors.New("canon: input outside the EvidenceMesh JCS profile")

// Marshal encodes v with encoding/json and returns its canonical form.
func Marshal(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("canon: marshal: %w", err)
	}
	return Canonicalize(raw)
}

// Canonicalize parses arbitrary JSON text and returns its canonical RFC 8785 form.
func Canonicalize(in []byte) ([]byte, error) {
	if !utf8.Valid(in) {
		return nil, fmt.Errorf("%w: invalid UTF-8", ErrNotCanonicalisable)
	}
	if err := checkSurrogates(in); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(in))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	// Reject trailing data such as `{} {}`.
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing data after JSON value", ErrNotCanonicalisable)
	}
	var buf bytes.Buffer
	if err := writeValue(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// member is an object member kept in input order until it is sorted for output.
type member struct {
	key string
	val any
}

// object is an ordered list of members; we keep our own type so duplicates can be detected.
type object []member

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotCanonicalisable, err)
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			return parseObject(dec)
		case '[':
			return parseArray(dec)
		default:
			return nil, fmt.Errorf("%w: unexpected delimiter %q", ErrNotCanonicalisable, t)
		}
	case string, bool, nil:
		return t, nil
	case json.Number:
		return parseNumber(t)
	default:
		return nil, fmt.Errorf("%w: unexpected token %T", ErrNotCanonicalisable, tok)
	}
}

func parseObject(dec *json.Decoder) (any, error) {
	var obj object
	seen := map[string]struct{}{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNotCanonicalisable, err)
		}
		key, ok := kt.(string)
		if !ok {
			return nil, fmt.Errorf("%w: object key is not a string", ErrNotCanonicalisable)
		}
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("%w: duplicate object key %q", ErrNotCanonicalisable, key)
		}
		seen[key] = struct{}{}
		val, err := parseValue(dec)
		if err != nil {
			return nil, err
		}
		obj = append(obj, member{key: key, val: val})
	}
	if _, err := dec.Token(); err != nil { // consume '}'
		return nil, fmt.Errorf("%w: %w", ErrNotCanonicalisable, err)
	}
	return obj, nil
}

func parseArray(dec *json.Decoder) (any, error) {
	arr := []any{}
	for dec.More() {
		v, err := parseValue(dec)
		if err != nil {
			return nil, err
		}
		arr = append(arr, v)
	}
	if _, err := dec.Token(); err != nil { // consume ']'
		return nil, fmt.Errorf("%w: %w", ErrNotCanonicalisable, err)
	}
	return arr, nil
}

func parseNumber(n json.Number) (any, error) {
	s := n.String()
	i, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: number %q is not an integer (floats are not allowed in evidence)", ErrNotCanonicalisable, s)
	}
	if s == "-0" {
		return nil, fmt.Errorf("%w: negative zero is not allowed", ErrNotCanonicalisable)
	}
	if i > maxSafeInteger || i < -maxSafeInteger {
		return nil, fmt.Errorf("%w: integer %s outside ±(2^53-1)", ErrNotCanonicalisable, s)
	}
	return i, nil
}

func writeValue(buf *bytes.Buffer, v any) error {
	switch t := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if t {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case int64:
		buf.WriteString(strconv.FormatInt(t, 10))
	case string:
		return writeString(buf, t)
	case []any:
		buf.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeValue(buf, e); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case object:
		// RFC 8785 §3.2.3: sort member names by their UTF-16 code units.
		sorted := make(object, len(t))
		copy(sorted, t)
		sort.Slice(sorted, func(i, j int) bool { return lessUTF16(sorted[i].key, sorted[j].key) })
		buf.WriteByte('{')
		for i, m := range sorted {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeString(buf, m.key); err != nil {
				return err
			}
			buf.WriteByte(':')
			if err := writeValue(buf, m.val); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return fmt.Errorf("%w: unsupported value %T", ErrNotCanonicalisable, v)
	}
	return nil
}

// writeString serialises s as RFC 8785 §3.2.2.2 requires (identical to ECMAScript JSON.stringify):
// only '"', '\\' and control characters U+0000..U+001F are escaped; \b \t \n \f \r use their short
// forms; other controls use lowercase \u00xx; everything else is emitted as raw UTF-8.
// writeString never fails for valid UTF-8; the error return keeps call sites uniform.
func writeString(buf *bytes.Buffer, s string) error {
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\t':
			buf.WriteString(`\t`)
		case '\n':
			buf.WriteString(`\n`)
		case '\f':
			buf.WriteString(`\f`)
		case '\r':
			buf.WriteString(`\r`)
		default:
			if r < 0x20 {
				fmt.Fprintf(buf, `\u%04x`, r)
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
	return nil
}

// lessUTF16 compares two strings by UTF-16 code unit sequence, as RFC 8785 requires. This differs
// from Go's byte-wise (UTF-8) order for characters above U+FFFF versus U+E000..U+FFFF.
func lessUTF16(a, b string) bool {
	ua := utf16.Encode([]rune(a))
	ub := utf16.Encode([]rune(b))
	for i := 0; i < min(len(ua), len(ub)); i++ {
		if ua[i] != ub[i] {
			return ua[i] < ub[i]
		}
	}
	return len(ua) < len(ub)
}

// checkSurrogates rejects \uXXXX escapes that encode an unpaired UTF-16 surrogate. encoding/json
// would silently replace them with U+FFFD, which would change the evidence being signed.
func checkSurrogates(in []byte) error {
	inString := false
	for i := 0; i < len(in); i++ {
		c := in[i]
		if !inString {
			if c == '"' {
				inString = true
			}
			continue
		}
		switch c {
		case '"':
			inString = false
		case '\\':
			if i+1 >= len(in) {
				return nil // malformed; the JSON parser reports it
			}
			if in[i+1] != 'u' {
				i++ // skip the escaped character
				continue
			}
			cp, ok := hex4(in, i+2)
			if !ok {
				return nil // malformed; the JSON parser reports it
			}
			switch {
			case cp >= 0xD800 && cp <= 0xDBFF: // high surrogate: must be followed by \u low surrogate
				lo, ok := hex4(in, i+8)
				if i+7 >= len(in) || in[i+6] != '\\' || in[i+7] != 'u' || !ok || lo < 0xDC00 || lo > 0xDFFF {
					return fmt.Errorf("%w: unpaired high surrogate escape", ErrNotCanonicalisable)
				}
				i += 11
			case cp >= 0xDC00 && cp <= 0xDFFF:
				return fmt.Errorf("%w: unpaired low surrogate escape", ErrNotCanonicalisable)
			default:
				i += 5
			}
		}
	}
	return nil
}

func hex4(in []byte, at int) (rune, bool) {
	if at+4 > len(in) {
		return 0, false
	}
	v, err := strconv.ParseUint(string(in[at:at+4]), 16, 32)
	if err != nil {
		return 0, false
	}
	return rune(v), true
}
