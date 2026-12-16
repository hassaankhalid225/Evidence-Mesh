package pdf

import (
	"fmt"
	"strings"
)

// Font is one of the three standard 14 fonts the writer uses (ISO 32000-1 9.6.2.2). None is
// embedded; see ADR-0011.
type Font int

// Fonts.
const (
	Regular Font = iota // Helvetica
	Bold                // Helvetica-Bold
	Mono                // Courier
)

// monoScale makes Courier (600/1000 em per glyph) sit visually with Helvetica of the same size.
const monoScale = 0.88

// Color is an RGB colour. The zero value means the default ink colour.
type Color struct{ R, G, B uint8 }

// Colours of the report style (internal/report/templates/style.tmpl).
var (
	Ink   = Color{0x1b, 0x1f, 0x24}
	Muted = Color{0x5b, 0x64, 0x70}
	Rule  = Color{0xd8, 0xdd, 0xe3}
	Soft  = Color{0xf5, 0xf7, 0xf9}
	Pass  = Color{0x1a, 0x7f, 0x37}
	Warn  = Color{0x9a, 0x67, 0x00}
	Fail  = Color{0xcf, 0x22, 0x2e}
	Inc   = Color{0x6e, 0x40, 0xc9}
	Major = Color{0xbc, 0x4c, 0x00}
	White = Color{0xff, 0xff, 0xfe} // not the zero value, which means Ink
)

// Span is a run of text in one font and colour.
type Span struct {
	Text  string
	Font  Font
	Color Color
}

// Text is a sequence of spans laid out as one flow. A "\n" inside a span forces a line break.
type Text []Span

// T is regular text, B bold, M monospaced.
func T(s string) Span { return Span{Text: s} }

// B is bold text.
func B(s string) Span { return Span{Text: s, Font: Bold} }

// M is monospaced text (identifiers, hashes).
func M(s string) Span { return Span{Text: s, Font: Mono} }

// In returns the span in colour c.
func (s Span) In(c Color) Span { s.Color = c; return s }

// Line is a convenience constructor for Text.
func Line(spans ...Span) Text { return Text(spans) }

// Plain is Text with a single regular span.
func Plain(s string) Text { return Text{T(s)} }

// fallbacks are explicit ASCII spellings for characters outside WinAnsiEncoding that the reports
// use. Any other character outside WinAnsiEncoding is written as [U+XXXX], so nothing is dropped
// silently and nothing is replaced by a look-alike.
var fallbacks = map[rune]string{
	'→': "->", '←': "<-", '↔': "<->", '⇒': "=>", '≥': ">=", '≤': "<=", '≠': "!=", '−': "-",
	'€': "EUR", '\t': " ", ' ': " ", ' ': " ", ' ': " ", ' ': " ", ' ': " ",
	'‐': "-", '‑': "-",
}

var winAnsiCode = func() map[rune]byte {
	m := map[rune]byte{}
	for c, r := range winAnsiRune {
		if r != 0 {
			m[r] = byte(c)
		}
	}
	return m
}()

// Encode converts s (no line breaks) to WinAnsiEncoding. Characters with an entry in fallbacks get
// their ASCII spelling; any other character outside WinAnsiEncoding is written as [U+XXXX]. It
// returns the bytes and the number of [U+XXXX] escapes.
func Encode(s string) ([]byte, int) {
	out := make([]byte, 0, len(s))
	subs := 0
	for _, r := range s {
		if c, ok := winAnsiCode[r]; ok {
			out = append(out, c)
			continue
		}
		if f, ok := fallbacks[r]; ok {
			out = append(out, f...)
			continue
		}
		subs++
		out = append(out, fmt.Sprintf("[U+%04X]", r)...)
	}
	return out, subs
}

// Decode converts WinAnsiEncoding bytes back to a string (unused codes become U+FFFD).
func Decode(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		if r := winAnsiRune[c]; r != 0 {
			sb.WriteRune(r)
		} else {
			sb.WriteRune('�')
		}
	}
	return sb.String()
}

// glyphWidth is the advance width of code c in font f, in 1/1000 em.
func glyphWidth(f Font, c byte) float64 {
	switch f {
	case Bold:
		return float64(helveticaBoldWidths[c])
	case Mono:
		return 600
	default:
		return float64(helveticaWidths[c])
	}
}

// fontSize is the size actually used for font f at nominal size.
func fontSize(f Font, size float64) float64 {
	if f == Mono {
		return size * monoScale
	}
	return size
}

// width of encoded bytes b in font f at nominal size.
func width(b []byte, f Font, size float64) float64 {
	w := 0.0
	for _, c := range b {
		w += glyphWidth(f, c)
	}
	return w * fontSize(f, size) / 1000
}

// piece is encoded text in one font and colour, placed at offset x within its line.
type piece struct {
	b []byte
	f Font
	c Color
	x float64
}

// line is one laid-out line.
type line struct {
	pieces []piece
	w      float64
}

type atomKind int

const (
	atomText atomKind = iota
	atomSpace
	atomBreak
)

type atom struct {
	kind atomKind
	b    []byte
	f    Font
	c    Color
}

// atoms splits text into words, single spaces and forced breaks. Runs of white space collapse to
// one space, as in the HTML reports.
func atoms(t Text) ([]atom, int) {
	var out []atom
	subs := 0
	for _, sp := range t {
		s := strings.ReplaceAll(sp.Text, "\r\n", "\n")
		s = strings.ReplaceAll(s, "\r", "\n")
		for i, part := range strings.Split(s, "\n") {
			if i > 0 {
				out = append(out, atom{kind: atomBreak})
			}
			b, n := Encode(part)
			subs += n
			start := -1
			for j := 0; j <= len(b); j++ {
				if j < len(b) && b[j] != ' ' {
					if start < 0 {
						start = j
					}
					continue
				}
				if start >= 0 {
					out = append(out, atom{kind: atomText, b: b[start:j], f: sp.Font, c: sp.Color})
					start = -1
				}
				if j < len(b) && (len(out) == 0 || out[len(out)-1].kind != atomSpace) {
					out = append(out, atom{kind: atomSpace, b: []byte{' '}, f: sp.Font, c: sp.Color})
				}
			}
		}
	}
	return out, subs
}

// word is a run of text atoms with no space between them (it may mix fonts).
type word []atom

func (w word) width(size float64) float64 {
	x := 0.0
	for _, a := range w {
		x += width(a.b, a.f, size)
	}
	return x
}

// breakAfter are characters after which a word too long for a line is preferably split.
const breakAfter = "/-_.:,=&?;"

// splitWord breaks a word wider than maxW into chunks that fit, preferring a split after one of
// breakAfter, otherwise between any two characters.
func splitWord(w word, maxW, size float64) []word {
	type ch struct {
		c    byte
		f    Font
		col  Color
		wdth float64
	}
	var cs []ch
	for _, a := range w {
		for _, c := range a.b {
			cs = append(cs, ch{c, a.f, a.c, glyphWidth(a.f, c) * fontSize(a.f, size) / 1000})
		}
	}
	var out []word
	for len(cs) > 0 {
		x, n, soft := 0.0, 0, -1
		for n < len(cs) && (n == 0 || x+cs[n].wdth <= maxW) {
			x += cs[n].wdth
			if strings.IndexByte(breakAfter, cs[n].c) >= 0 && n < len(cs)-1 {
				soft = n + 1
			}
			n++
		}
		if n < len(cs) && soft > n/2 {
			n = soft
		}
		var chunk word
		for _, c := range cs[:n] {
			if k := len(chunk); k > 0 && chunk[k-1].f == c.f && chunk[k-1].c == c.col {
				chunk[k-1].b = append(chunk[k-1].b, c.c)
			} else {
				chunk = append(chunk, atom{kind: atomText, b: []byte{c.c}, f: c.f, c: c.col})
			}
		}
		out = append(out, chunk)
		cs = cs[n:]
	}
	return out
}

// wrap lays t out in lines no wider than maxW at nominal size. It returns the lines and the number
// of [U+XXXX] escapes.
func wrap(t Text, maxW, size float64) ([]line, int) {
	as, subs := atoms(t)
	var lines []line
	var cur line
	var pendingSpace *atom
	flush := func() {
		lines = append(lines, cur)
		cur = line{}
		pendingSpace = nil
	}
	add := func(a atom) {
		n := len(cur.pieces)
		if n > 0 && cur.pieces[n-1].f == a.f && cur.pieces[n-1].c == a.c {
			cur.pieces[n-1].b = append(cur.pieces[n-1].b, a.b...)
		} else {
			cur.pieces = append(cur.pieces, piece{b: append([]byte(nil), a.b...), f: a.f, c: a.c, x: cur.w})
		}
		cur.w += width(a.b, a.f, size)
	}
	place := func(w word) {
		ww := w.width(size)
		if len(cur.pieces) > 0 {
			sw := 0.0
			if pendingSpace != nil {
				sw = width(pendingSpace.b, pendingSpace.f, size)
			}
			if cur.w+sw+ww <= maxW {
				if pendingSpace != nil {
					add(*pendingSpace)
				}
				for _, a := range w {
					add(a)
				}
				pendingSpace = nil
				return
			}
			flush()
		}
		pendingSpace = nil
		if ww <= maxW {
			for _, a := range w {
				add(a)
			}
			return
		}
		chunks := splitWord(w, maxW, size)
		for i, c := range chunks {
			if i > 0 {
				flush()
			}
			for _, a := range c {
				add(a)
			}
		}
	}
	var w word
	for _, a := range as {
		switch a.kind {
		case atomText:
			w = append(w, a)
			continue
		case atomSpace:
			if len(w) > 0 {
				place(w)
				w = nil
			}
			sp := a
			pendingSpace = &sp
		case atomBreak:
			if len(w) > 0 {
				place(w)
				w = nil
			}
			flush()
		}
	}
	if len(w) > 0 {
		place(w)
	}
	if len(cur.pieces) > 0 || len(lines) == 0 {
		lines = append(lines, cur)
	}
	return lines, subs
}

// plainText is the text of lines as a reader extracts it: lines joined by newlines.
func plainText(ls []line) string {
	parts := make([]string, 0, len(ls))
	for _, l := range ls {
		var sb strings.Builder
		for _, p := range l.pieces {
			sb.WriteString(Decode(p.b))
		}
		parts = append(parts, sb.String())
	}
	return strings.Join(parts, "\n")
}
