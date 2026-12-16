package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// This file reads back files written by this package: a structural check (Validate) and text
// extraction (ExtractText). They follow ISO 32000-1 7.5 (file structure) for the subset this
// writer produces: one xref section, no object streams, uncompressed content streams. They are not
// a general PDF parser.

var (
	startxrefRE = regexp.MustCompile(`startxref\n(\d+)\n%%EOF\n?$`)
	sizeRE      = regexp.MustCompile(`/Size (\d+)`)
	rootRE      = regexp.MustCompile(`/Root (\d+) 0 R`)
	infoRE      = regexp.MustCompile(`/Info (\d+) 0 R`)
	idRE        = regexp.MustCompile(`/ID \[<([0-9A-F]{32})> <([0-9A-F]{32})>\]`)
	lengthRE    = regexp.MustCompile(`/Length (\d+) >>\nstream\n`)
	kidsRE      = regexp.MustCompile(`/Kids \[([^\]]*)\] /Count (\d+)`)
	contentsRE  = regexp.MustCompile(`/Contents (\d+) 0 R`)
)

// file is a parsed file: the bytes of every object by number.
type file struct {
	objs    [][]byte // objs[i] is the body of object i (between "i 0 obj\n" and "\nendobj"); objs[0] is nil
	trailer string
}

// Validate checks the structure of a file written by this package: the header, that every xref
// entry is exactly 20 bytes and points to "N 0 obj", that every stream's /Length matches, the
// trailer (/Size, /Root to a catalog, /Info, a two-part /ID), and that the page tree lists
// /Count pages, each with a content stream.
func Validate(b []byte) error {
	_, err := parse(b)
	return err
}

func parse(b []byte) (*file, error) {
	if !bytes.HasPrefix(b, []byte("%PDF-1.")) {
		return nil, errors.New("pdf: no %PDF- header")
	}
	m := startxrefRE.FindSubmatch(b)
	if m == nil {
		return nil, errors.New("pdf: no startxref / %%EOF at the end")
	}
	xref, err := strconv.Atoi(string(m[1]))
	if err != nil || xref <= 0 || xref >= len(b) {
		return nil, fmt.Errorf("pdf: startxref %s out of range", m[1])
	}
	rest := b[xref:]
	if !bytes.HasPrefix(rest, []byte("xref\n0 ")) {
		return nil, fmt.Errorf("pdf: startxref %d does not point to an xref table", xref)
	}
	rest = rest[len("xref\n"):]
	nl := bytes.IndexByte(rest, '\n')
	if nl < 0 {
		return nil, errors.New("pdf: truncated xref")
	}
	var first, count int
	if _, err := fmt.Sscanf(string(rest[:nl]), "%d %d", &first, &count); err != nil || first != 0 || count < 1 {
		return nil, fmt.Errorf("pdf: bad xref subsection header %q", rest[:nl])
	}
	rest = rest[nl+1:]
	if len(rest) < 20*count {
		return nil, errors.New("pdf: truncated xref entries")
	}
	if string(rest[:20]) != "0000000000 65535 f \n" {
		return nil, fmt.Errorf("pdf: bad free entry %q", rest[:20])
	}
	f := &file{objs: make([][]byte, count)}
	for i := 1; i < count; i++ {
		e := string(rest[20*i : 20*i+20])
		if len(e) != 20 || e[10] != ' ' || e[16:] != " n \n" || e[11:16] != "00000" {
			return nil, fmt.Errorf("pdf: xref entry %d is not a 20-byte in-use entry: %q", i, e)
		}
		off, err := strconv.Atoi(e[:10])
		if err != nil || off <= 0 || off >= xref {
			return nil, fmt.Errorf("pdf: xref entry %d offset %q out of range", i, e[:10])
		}
		head := fmt.Sprintf("%d 0 obj\n", i)
		if !bytes.HasPrefix(b[off:], []byte(head)) {
			return nil, fmt.Errorf("pdf: xref entry %d points to %q, not %q", i, firstLine(b[off:]), strings.TrimSpace(head))
		}
		body := b[off+len(head) : xref]
		if lm := lengthRE.FindSubmatchIndex(body); lm != nil && lm[0] < bytes.Index(body, []byte("\nendobj\n")) {
			n, _ := strconv.Atoi(string(body[lm[2]:lm[3]]))
			end := lm[1] + n
			// The data is followed by an end-of-line marker that /Length does not count.
			if end+len("\nendstream\nendobj\n") > len(body) || !bytes.HasPrefix(body[end:], []byte("\nendstream\nendobj\n")) {
				return nil, fmt.Errorf("pdf: object %d: /Length %d does not end at EOL endstream", i, n)
			}
			f.objs[i] = body[:end+len("\nendstream")]
		} else {
			e := bytes.Index(body, []byte("\nendobj\n"))
			if e < 0 {
				return nil, fmt.Errorf("pdf: object %d has no endobj", i)
			}
			f.objs[i] = body[:e]
		}
	}
	tr := rest[20*count:]
	if !bytes.HasPrefix(tr, []byte("trailer\n<<")) {
		return nil, errors.New("pdf: no trailer after the xref entries")
	}
	f.trailer = string(tr)
	sm := sizeRE.FindStringSubmatch(f.trailer)
	if sm == nil || sm[1] != strconv.Itoa(count) {
		return nil, fmt.Errorf("pdf: trailer /Size does not match the %d xref entries", count)
	}
	root, err := f.ref(rootRE, "/Root")
	if err != nil {
		return nil, err
	}
	if !bytes.Contains(f.objs[root], []byte("/Type /Catalog")) {
		return nil, errors.New("pdf: /Root is not a catalog")
	}
	if _, err := f.ref(infoRE, "/Info"); err != nil {
		return nil, err
	}
	if idm := idRE.FindStringSubmatch(f.trailer); idm == nil || idm[1] != idm[2] {
		return nil, errors.New("pdf: trailer /ID is not two equal 16-byte strings")
	}
	pages, err := f.pages(root)
	if err != nil {
		return nil, err
	}
	for _, p := range pages {
		cm := contentsRE.FindSubmatch(f.objs[p])
		if cm == nil {
			return nil, fmt.Errorf("pdf: page object %d has no /Contents", p)
		}
		c, _ := strconv.Atoi(string(cm[1]))
		if c <= 0 || c >= len(f.objs) || lengthRE.Find(f.objs[c]) == nil {
			return nil, fmt.Errorf("pdf: page object %d: /Contents %d is not a stream", p, c)
		}
	}
	return f, nil
}

func firstLine(b []byte) string {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

func (f *file) ref(re *regexp.Regexp, name string) (int, error) {
	m := re.FindStringSubmatch(f.trailer)
	if m == nil {
		return 0, fmt.Errorf("pdf: trailer has no %s", name)
	}
	n, _ := strconv.Atoi(m[1])
	if n <= 0 || n >= len(f.objs) {
		return 0, fmt.Errorf("pdf: trailer %s %d is not an object", name, n)
	}
	return n, nil
}

// pages returns the page object numbers in order.
func (f *file) pages(root int) ([]int, error) {
	pm := regexp.MustCompile(`/Pages (\d+) 0 R`).FindSubmatch(f.objs[root])
	if pm == nil {
		return nil, errors.New("pdf: catalog has no /Pages")
	}
	pt, _ := strconv.Atoi(string(pm[1]))
	if pt <= 0 || pt >= len(f.objs) {
		return nil, errors.New("pdf: /Pages is not an object")
	}
	km := kidsRE.FindSubmatch(f.objs[pt])
	if km == nil {
		return nil, errors.New("pdf: page tree has no /Kids and /Count")
	}
	var out []int
	for _, ref := range regexp.MustCompile(`(\d+) 0 R`).FindAllSubmatch(km[1], -1) {
		n, _ := strconv.Atoi(string(ref[1]))
		if n <= 0 || n >= len(f.objs) || !bytes.Contains(f.objs[n], []byte("/Type /Page ")) {
			return nil, fmt.Errorf("pdf: /Kids entry %d is not a page", n)
		}
		out = append(out, n)
	}
	if strconv.Itoa(len(out)) != string(km[2]) {
		return nil, fmt.Errorf("pdf: /Count %s but %d kids", km[2], len(out))
	}
	return out, nil
}

// ExtractText returns the text shown on each page of a file written by this package, page by page
// in drawing order. Text drawn on the same baseline is joined; each new baseline starts a new line.
func ExtractText(b []byte) ([]string, error) {
	f, err := parse(b)
	if err != nil {
		return nil, err
	}
	root, _ := f.ref(rootRE, "/Root")
	pages, err := f.pages(root)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(pages))
	for _, p := range pages {
		cm := contentsRE.FindSubmatch(f.objs[p])
		c, _ := strconv.Atoi(string(cm[1]))
		s := f.objs[c]
		lm := lengthRE.FindIndex(s)
		text, err := showText(s[lm[1] : len(s)-len("\nendstream")])
		if err != nil {
			return nil, fmt.Errorf("pdf: page object %d: %w", p, err)
		}
		out = append(out, text)
	}
	return out, nil
}

// showText interprets the text operators of a content stream: "x y Td" positions, "(...) Tj" shows.
func showText(s []byte) (string, error) {
	var sb strings.Builder
	var nums []string
	var lastY string
	var pending []byte
	have := false
	for i := 0; i < len(s); {
		switch s[i] {
		case ' ', '\n', '\r', '\t':
			i++
		case '(':
			str, n, err := literal(s[i:])
			if err != nil {
				return "", err
			}
			pending, have = str, true
			i += n
		case '[':
			j := bytes.IndexByte(s[i:], ']')
			if j < 0 {
				return "", errors.New("unterminated array")
			}
			i += j + 1
		default:
			j := i
			for j < len(s) && s[j] != ' ' && s[j] != '\n' && s[j] != '(' && s[j] != '[' {
				j++
			}
			tok := string(s[i:j])
			i = j
			switch tok {
			case "Td":
				if len(nums) >= 2 {
					y := nums[len(nums)-1]
					if lastY != "" && y != lastY {
						sb.WriteByte('\n')
					}
					lastY = y
				}
			case "Tj":
				if !have {
					return "", errors.New("operator Tj without a string")
				}
				sb.WriteString(Decode(pending))
				have = false
			}
			if _, err := strconv.ParseFloat(tok, 64); err == nil {
				nums = append(nums, tok)
			} else {
				nums = nums[:0]
			}
		}
	}
	return sb.String(), nil
}

// literal parses a PDF literal string at the start of s (ISO 32000-1 7.3.4.2) and returns its bytes
// and the number of input bytes consumed.
func literal(s []byte) ([]byte, int, error) {
	var out []byte
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '(':
			if depth > 0 {
				out = append(out, c)
			}
			depth++
		case ')':
			depth--
			if depth == 0 {
				return out, i + 1, nil
			}
			out = append(out, c)
		case '\\':
			i++
			if i >= len(s) {
				return nil, 0, errors.New("dangling backslash")
			}
			switch e := s[i]; e {
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case '(', ')', '\\':
				out = append(out, e)
			default:
				if e >= '0' && e <= '7' {
					v, n := 0, 0
					for n < 3 && i+n < len(s) && s[i+n] >= '0' && s[i+n] <= '7' {
						v = v*8 + int(s[i+n]-'0')
						n++
					}
					out = append(out, byte(v))
					i += n - 1
				}
			}
		default:
			out = append(out, c)
		}
	}
	return nil, 0, errors.New("unterminated string")
}
