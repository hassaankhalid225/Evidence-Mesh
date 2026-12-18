// Package pdf is a small, deterministic PDF writer for EvidenceMesh reports (ADR-0011). It lays out
// A4 pages with a title, headings, paragraphs, lists, boxes, key-value lists and tables (the header
// row repeats after a page break), a clause-map margin column, a running header and a footer with
// "Page N of M".
//
// The output depends only on what the caller adds: there is no clock, no randomness and no map
// iteration in the output path. The same calls give byte-identical files, so a PDF's SHA-256 can
// be recorded. Text uses three embedded Go fonts (Go Regular, Go Bold, Go Mono; font.go) with
// WinAnsiEncoding; characters outside it get an explicit ASCII spelling (→ is written "->") or
// are shown as [U+XXXX].
//
// The files are written to conform to PDF/A-2b (ISO 19005-2, level B; ADR-0019): embedded font
// subsets, an sRGB output intent with an embedded ICC profile, and XMP metadata that identifies the
// PDF/A part and conformance level and repeats the Info dictionary. CI checks the demo's files with
// veraPDF (scripts/verapdf.sh); this package does not validate PDF/A itself.
package pdf

import (
	"bytes"
	"crypto/sha256"
	"encoding/ascii85"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// A4 page geometry in points.
const (
	PageWidth    = 595.28
	PageHeight   = 841.89
	marginLeft   = 50.0
	marginRight  = 50.0
	marginTop    = 58.0
	marginBottom = 74.0
	contentWidth = PageWidth - marginLeft - marginRight
	clauseWidth  = 92.0
	clauseGap    = 14.0

	bodySize  = 9.0
	smallSize = 7.6
	tableSize = 7.8
	leading   = 1.38
)

// Meta is the document metadata.
type Meta struct {
	Title   string    // Info /Title and the running header
	Subject string    // Info /Subject
	Header  string    // running header on every page (default: Title)
	Footer  string    // scope note printed on every page, next to "Page N of M"
	Created time.Time // Info /CreationDate; omitted when zero. Pass a time from the report data, never the clock.
}

// Doc is a document being laid out.
type Doc struct {
	meta  Meta
	pages []*bytes.Buffer
	cur   *bytes.Buffer
	y     float64 // top of the next block on the current page
	sec   *section
	log   []string // text blocks in reading order, for the wording lint
	subs  int
	used  [3][256]bool // codes shown in each font: the embedded subsets keep their glyphs
}

// section is a part of the document with a clause-map margin column.
type section struct {
	clauses []string
	page    int     // page on which the margin column was last drawn
	bottom  float64 // lowest y of the margin column on that page
}

// New starts a document.
func New(m Meta) *Doc {
	if m.Header == "" {
		m.Header = m.Title
	}
	d := &Doc{meta: m}
	d.newPage()
	return d
}

// Escaped is the number of characters written as [U+XXXX] so far (outside WinAnsiEncoding and
// without an ASCII spelling).
func (d *Doc) Escaped() int { return d.subs }

// Text is every text block of the document in reading order, separated by blank lines (running
// header and footer once). It is what the wording lint checks.
func (d *Doc) Text() string {
	blocks := append([]string{}, d.log...)
	if d.meta.Footer != "" {
		blocks = append(blocks, d.meta.Footer)
	}
	return strings.Join(blocks, "\n\n")
}

func (d *Doc) record(s string) {
	if strings.TrimSpace(s) != "" {
		d.log = append(d.log, s)
	}
}

// width available to the main column.
func (d *Doc) width() float64 {
	if d.sec != nil && len(d.sec.clauses) > 0 {
		return contentWidth - clauseWidth - clauseGap
	}
	return contentWidth
}

func (d *Doc) newPage() {
	d.cur = &bytes.Buffer{}
	d.pages = append(d.pages, d.cur)
	d.y = PageHeight - marginTop
	if d.sec != nil && len(d.sec.clauses) > 0 {
		d.drawClauses(true)
	}
}

// space returns the room left on the current page.
func (d *Doc) space() float64 { return d.y - marginBottom }

// atTop reports whether nothing has been placed on the current page yet.
func (d *Doc) atTop() bool { return d.y >= PageHeight-marginTop-0.01 }

// ensure starts a new page unless h points fit.
func (d *Doc) ensure(h float64) {
	if h > d.space() && !d.atTop() {
		d.newPage()
	}
}

func (d *Doc) gap(h float64) {
	if !d.atTop() {
		d.y -= h
	}
}

// --- drawing primitives -------------------------------------------------------------------------

// noFMA: the Go specification lets a compiler fuse x*y+z into one fused multiply-add with a
// single rounding ("Floating-point operators"), and the arm64 compiler does so, which can change a
// layout value in its last bit and so, rarely, a line or page break. "An explicit floating-point
// type conversion rounds to the precision of the target type, preventing fusion", so every
// product that is added to or subtracted from something in the layout is wrapped in float64().
// The result: the same bytes on amd64, 386 and arm64 (TestGoldenSHA256 runs on all of them in CI;
// `go tool objdump` of an arm64 build of this package shows no FMADD/FMSUB instruction).

func num(x float64) string {
	s := strconv.FormatFloat(math.Round(x*100)/100, 'f', 2, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "-0" || s == "" {
		return "0"
	}
	return s
}

func rgb(c Color) string {
	if c == (Color{}) {
		c = Ink
	}
	f := func(v uint8) string { return strconv.FormatFloat(float64(v)/255, 'f', 3, 64) }
	return f(c.R) + " " + f(c.G) + " " + f(c.B)
}

// escape writes b as the body of a PDF literal string (ISO 32000-1 7.3.4.2): (, ) and \ are
// escaped, and bytes outside printable ASCII are written as octal escapes so the file stays ASCII.
func escape(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		switch {
		case c == '(' || c == ')' || c == '\\':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		case c < 0x20 || c > 0x7e:
			fmt.Fprintf(&sb, "\\%03o", c)
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

func fontName(f Font) string {
	switch f {
	case Bold:
		return "/F2"
	case Mono:
		return "/F3"
	}
	return "/F1"
}

// drawLine writes one laid-out line with its baseline at y, starting at x.
func (d *Doc) drawLine(l line, x, y, size float64) {
	for _, p := range l.pieces {
		if len(p.b) == 0 {
			continue
		}
		for _, c := range p.b {
			d.used[p.f][c] = true
		}
		fmt.Fprintf(d.cur, "BT %s rg %s %s Tf %s %s Td (%s) Tj ET\n",
			rgb(p.c), fontName(p.f), num(fontSize(p.f, size)), num(x+p.x), num(y), escape(p.b))
	}
}

func (d *Doc) fillRect(x, y, w, h float64, c Color) {
	fmt.Fprintf(d.cur, "%s rg %s %s %s %s re f\n", rgb(c), num(x), num(y), num(w), num(h))
}

func (d *Doc) strokeRect(x, y, w, h float64, c Color, lw float64, dashed bool) {
	dash := ""
	if dashed {
		dash = "[3 2] 0 d "
	}
	fmt.Fprintf(d.cur, "q %s%s w %s RG %s %s %s %s re S Q\n", dash, num(lw), rgb(c), num(x), num(y), num(w), num(h))
}

// hline draws a horizontal rule of length w from the left margin.
func (d *Doc) hline(w, y float64, c Color, lw float64) {
	fmt.Fprintf(d.cur, "q %s w %s RG %s %s m %s %s l S Q\n", num(lw), rgb(c), num(marginLeft), num(y), num(marginLeft+w), num(y))
}

func (d *Doc) vline(x, y1, y2 float64, c Color, lw float64) {
	fmt.Fprintf(d.cur, "q %s w %s RG %s %s m %s %s l S Q\n", num(lw), rgb(c), num(x), num(y1), num(x), num(y2))
}

func (d *Doc) wrap(t Text, w, size float64) []line {
	ls, n := wrap(t, w, size)
	d.subs += n
	return ls
}

// --- blocks -------------------------------------------------------------------------------------

// flow writes wrapped lines at x within width w, breaking pages between lines.
func (d *Doc) flow(ls []line, x, size float64) {
	lead := float64(size * leading) // see noFMA
	for _, l := range ls {
		d.ensure(lead)
		d.drawLine(l, x, d.y-size, size)
		d.y -= lead
	}
}

// Title writes the document title.
func (d *Doc) Title(s string) {
	ls := d.wrap(Text{B(s)}, d.width(), 19)
	d.flow(ls, marginLeft, 19)
	d.record(plainText(ls))
	d.y -= 2
}

// Subtitle writes a muted line under the title.
func (d *Doc) Subtitle(t Text) {
	ls := d.wrap(recolor(t, Muted), d.width(), bodySize)
	d.flow(ls, marginLeft, bodySize)
	d.record(plainText(ls))
	d.y -= 8
}

func recolor(t Text, c Color) Text {
	out := make(Text, len(t))
	for i, s := range t {
		if s.Color == (Color{}) {
			s.Color = c
		}
		out[i] = s
	}
	return out
}

// Section ends the current section and starts a new one with a heading. When clauses are given,
// they are shown in a margin column next to the section on every page it spans (PRD FR-EVD-06).
func (d *Doc) Section(title string, clauses []string) {
	d.EndSection()
	ls := d.wrap(Text{B(title)}, contentWidth, 12.5)
	h := float64(float64(len(ls))*12.5*1.3) + 8 // see noFMA
	d.gap(16)
	d.ensure(h + 4*bodySize*leading) // keep the heading with what follows
	d.flow(ls, marginLeft, 12.5)
	d.y -= 2
	d.hline(contentWidth, d.y, Rule, 0.6)
	d.y -= 8
	d.record(plainText(ls))
	if len(clauses) > 0 {
		d.sec = &section{clauses: clauses}
		d.drawClauses(false)
	}
}

// EndSection ends the clause-map margin column, if any; following content uses the full width.
func (d *Doc) EndSection() {
	if d.sec == nil {
		return
	}
	if d.sec.page == len(d.pages)-1 && d.sec.bottom < d.y {
		d.y = d.sec.bottom
	}
	d.sec = nil
}

// drawClauses draws the clause map in the margin column at the current position.
func (d *Doc) drawClauses(continued bool) {
	x := marginLeft + contentWidth - clauseWidth
	y := d.y
	head := "CLAUSE MAP"
	if continued {
		head = "CLAUSE MAP (CONT.)"
	}
	top := y
	ls := d.wrap(Text{B(head)}, clauseWidth-8, 6.4)
	for _, l := range ls {
		d.drawLine(l, x+8, y-6.4, 6.4)
		y -= 6.4 * leading
	}
	y -= 2
	for _, c := range d.sec.clauses {
		cl := d.wrap(Text{T(c).In(Muted)}, clauseWidth-8, 7.2)
		for _, l := range cl {
			d.drawLine(l, x+8, y-7.2, 7.2)
			y -= 7.2 * leading
		}
	}
	d.vline(x+1, top, y+2, Rule, 1.5)
	if !continued {
		d.record("Clause map: " + strings.Join(d.sec.clauses, "; "))
	}
	d.sec.page = len(d.pages) - 1
	d.sec.bottom = y - 6
}

// Heading writes a sub-heading.
func (d *Doc) Heading(t Text) {
	ls := d.wrap(recolor(t, Ink), d.width(), 10)
	for i := range ls {
		for j := range ls[i].pieces {
			if ls[i].pieces[j].f == Regular {
				ls[i].pieces[j].f = Bold
			}
		}
	}
	d.gap(8)
	d.ensure(float64(float64(len(ls))*10*leading) + 3*bodySize*leading) // see noFMA
	d.flow(ls, marginLeft, 10)
	d.y -= 1
	d.record(plainText(ls))
}

// Para writes a paragraph.
func (d *Doc) Para(t Text) {
	ls := d.wrap(t, d.width(), bodySize)
	d.flow(ls, marginLeft, bodySize)
	d.y -= 5
	d.record(plainText(ls))
}

// Small writes a paragraph in small muted type. A note of up to three lines is kept on one page.
func (d *Doc) Small(t Text) {
	ls := d.wrap(recolor(t, Muted), d.width(), smallSize)
	if len(ls) <= 3 {
		d.ensure(float64(len(ls)) * float64(smallSize*leading))
	}
	d.flow(ls, marginLeft, smallSize)
	d.y -= 5
	d.record(plainText(ls))
}

// List writes a bulleted or numbered list.
func (d *Doc) List(items []Text, ordered bool) {
	indent := 14.0
	for i, it := range items {
		marker := "\x95" // bullet in WinAnsiEncoding
		if ordered {
			marker = strconv.Itoa(i+1) + "."
		}
		ls := d.wrap(it, d.width()-indent, bodySize)
		d.ensure(bodySize * leading)
		d.drawLine(line{pieces: []piece{{b: []byte(marker), f: Regular, c: Muted}}}, marginLeft+2, d.y-bodySize, bodySize)
		d.flow(ls, marginLeft+indent, bodySize)
		d.y -= 2
		d.record(plainText(ls))
	}
	d.y -= 3
}

// BoxStyle selects the look of a Box.
type BoxStyle int

// Box styles, as in the HTML reports.
const (
	Notice  BoxStyle = iota // blue: what the report is
	Warning                 // amber: trust warnings
	ToDo                    // dashed: to be completed by the recipient
)

// Box writes blocks inside a shaded, bordered box. Each block starts on a new line.
func (d *Doc) Box(style BoxStyle, blocks ...Text) {
	var cell Text
	for i, b := range blocks {
		if i > 0 {
			cell = append(cell, T("\n"))
		}
		cell = append(cell, b...)
	}
	fill, border, dashed := Color{0xf0, 0xf6, 0xff}, Color{0xb6, 0xd4, 0xfe}, false
	switch style {
	case Warning:
		fill, border = Color{0xff, 0xf8, 0xe6}, Color{0xf0, 0xd5, 0x8a}
	case ToDo:
		fill, border, dashed = Color{0xfb, 0xfb, 0xfc}, Color{0x9a, 0xa4, 0xaf}, true
		cell = recolor(cell, Muted)
	}
	d.gap(3)
	d.table(Table{Columns: []Column{{Width: 1}}, Rows: [][]Text{{cell}}, NoHeader: true},
		bodySize, 8, &boxLook{fill: fill, border: border, dashed: dashed})
	d.y -= 6
}

// Stat is one figure of a Stats row.
type Stat struct {
	Value string
	Label string
	Color Color
}

// Stats writes a row of figures in boxes.
func (d *Doc) Stats(stats []Stat) {
	if len(stats) == 0 {
		return
	}
	g := 8.0
	w := (d.width() - float64(g*float64(len(stats)-1))) / float64(len(stats)) // see noFMA
	var labels [][]line
	maxL := 1
	for _, s := range stats {
		ls := d.wrap(Text{T(strings.ToUpper(s.Label)).In(Muted)}, w-14, 6.4)
		labels = append(labels, ls)
		if len(ls) > maxL {
			maxL = len(ls)
		}
	}
	h := 10 + 15 + 4 + float64(float64(maxL)*6.4*leading) + 6 // see noFMA
	d.gap(4)
	d.ensure(h)
	for i, s := range stats {
		x := marginLeft + float64(float64(i)*(w+g)) // see noFMA
		d.strokeRect(x, d.y-h, w, h, Rule, 0.8, false)
		vl := d.wrap(Text{B(s.Value).In(s.Color)}, w-14, 14)
		d.drawLine(vl[0], x+7, d.y-10-14*0.8, 14)
		y := d.y - 10 - 15 - 4
		for _, l := range labels[i] {
			d.drawLine(l, x+7, y-6.4, 6.4)
			y -= 6.4 * leading
		}
		d.record(plainText(vl[:1]) + " " + strings.ReplaceAll(plainText(labels[i]), "\n", " "))
	}
	d.y -= h + 8
}

// Badge writes prefix followed by a coloured status badge with a white label.
func (d *Doc) Badge(prefix Text, label string, c Color) {
	size := bodySize
	pl := d.wrap(prefix, d.width()-120, size)
	bl := d.wrap(Text{B(label).In(White)}, 200, 9.5)
	h := 16.0
	d.gap(2)
	d.ensure(h + 4)
	x := marginLeft
	base := d.y - h + 4.6
	if len(pl) > 0 {
		d.drawLine(pl[0], x, base, size)
		x += pl[0].w + 6
	}
	bw := bl[0].w + 16
	d.fillRect(x, d.y-h, bw, h, c)
	d.drawLine(bl[0], x+8, base, 9.5)
	d.y -= h + 8
	d.record(plainText(pl[:1]) + " " + plainText(bl[:1]))
}

// KV is one row of a key-value list.
type KV struct {
	Key   string
	Value Text
}

// KeyValues writes a two-column list with shaded keys.
func (d *Doc) KeyValues(rows []KV) {
	t := Table{Columns: []Column{{Width: 0.3}, {Width: 0.7}}, NoHeader: true, KeyColumn: true}
	for _, r := range rows {
		t.Rows = append(t.Rows, []Text{{B(r.Key)}, r.Value})
	}
	d.Table(t)
}

// Align is a column's horizontal alignment.
type Align int

// Alignments.
const (
	Left Align = iota
	Right
)

// Column describes a table column.
type Column struct {
	Header string
	Width  float64 // relative width
	Align  Align
}

// Table is a table. The header row repeats on every page the table spans.
type Table struct {
	Columns   []Column
	Rows      [][]Text
	NoHeader  bool
	KeyColumn bool // shade the first column like a header
}

type boxLook struct {
	fill, border Color
	dashed       bool
}

// Table writes a table.
func (d *Doc) Table(t Table) {
	d.gap(2)
	d.table(t, tableSize, 4, nil)
	d.y -= 6
}

func (d *Doc) table(t Table, size, pad float64, box *boxLook) {
	if len(t.Columns) == 0 {
		return
	}
	avail := d.width()
	ws := columnWidths(t, avail, size, pad)
	xs := make([]float64, len(t.Columns))
	x := marginLeft
	for i := range t.Columns {
		xs[i] = x
		x += ws[i]
	}
	lead := float64(size * leading) // see noFMA
	layout := func(cells []Text, bold bool) [][]line {
		out := make([][]line, len(t.Columns))
		for i := range t.Columns {
			var cell Text
			if i < len(cells) {
				cell = cells[i]
			}
			if bold {
				cell = Text{B(plainSpan(cell))}
			}
			out[i] = d.wrap(cell, ws[i]-2*pad, size)
		}
		return out
	}
	var header [][]line
	if !t.NoHeader {
		hs := make([]Text, len(t.Columns))
		for i, c := range t.Columns {
			hs[i] = Plain(c.Header)
		}
		header = layout(hs, true)
		var parts []string
		for _, h := range header {
			parts = append(parts, plainText(h))
		}
		d.record(strings.Join(parts, "\n\n"))
	}
	height := func(cells [][]line) float64 {
		n := 1
		for _, c := range cells {
			if len(c) > n {
				n = len(c)
			}
		}
		return float64(float64(n)*lead) + float64(2*pad) // see noFMA
	}
	drawRow := func(cells [][]line, fill bool) {
		h := height(cells)
		if box != nil {
			d.fillRect(marginLeft, d.y-h, avail, h, box.fill)
			d.strokeRect(marginLeft, d.y-h, avail, h, box.border, 0.8, box.dashed)
		} else {
			if fill {
				d.fillRect(marginLeft, d.y-h, avail, h, Soft)
			} else if t.KeyColumn {
				d.fillRect(xs[0], d.y-h, ws[0], h, Soft)
			}
			d.hline(avail, d.y-h, Rule, 0.6)
		}
		for i, c := range cells {
			for j, l := range c {
				lx := xs[i] + pad
				if t.Columns[i].Align == Right {
					lx = xs[i] + ws[i] - pad - l.w
				}
				d.drawLine(l, lx, d.y-pad-float64(float64(j)*lead)-size, size) // see noFMA
			}
		}
		d.y -= h
	}
	drawHeader := func() {
		if header != nil {
			drawRow(header, true)
		}
	}
	headerH := 0.0
	if header != nil {
		headerH = height(header)
	}
	// Keep the header with the first row (or with its first line, if the row is taller than a page).
	first := lead + float64(2*pad) // see noFMA
	if len(t.Rows) > 0 {
		escaped := d.subs // measuring only: the row is laid out again below
		if h := height(layout(t.Rows[0], false)); h <= PageHeight-marginTop-marginBottom-headerH {
			first = h
		}
		d.subs = escaped
	}
	d.ensure(headerH + first)
	drawHeader()
	for _, r := range t.Rows {
		cells := layout(r, false)
		var parts []string
		for _, c := range cells {
			parts = append(parts, plainText(c))
		}
		d.record(strings.Join(parts, "\n\n"))
		for {
			h := height(cells)
			if h <= d.space() {
				drawRow(cells, false)
				break
			}
			full := PageHeight - marginTop - marginBottom - headerH
			if h <= full && !d.atTop() {
				d.newPage()
				drawHeader()
				continue
			}
			// Split the row: as many lines as fit here, the rest on the next page.
			n := int(math.Floor((d.space() - 2*pad) / lead))
			if n < 1 {
				d.newPage()
				drawHeader()
				continue
			}
			first := make([][]line, len(cells))
			rest := make([][]line, len(cells))
			for i, c := range cells {
				k := n
				if k > len(c) {
					k = len(c)
				}
				first[i], rest[i] = c[:k], c[k:]
			}
			drawRow(first, false)
			cells = rest
			d.newPage()
			drawHeader()
		}
	}
}

// columnWidths shares the available width among the columns in proportion to their relative
// widths, but gives each column at least the width of its longest word in a proportional font
// (header included), so that words are not split; identifiers in the monospaced font may still be
// split. When the minimum widths do not fit, they are scaled down together.
func columnWidths(t Table, avail, size, pad float64) []float64 {
	n := len(t.Columns)
	minW := make([]float64, n)
	longest := func(i int, txt Text) {
		for _, sp := range txt {
			if sp.Font == Mono {
				continue
			}
			for _, w := range strings.Fields(sp.Text) {
				b, _ := Encode(w)
				if x := width(b, sp.Font, size) + 2*pad + 0.5; x > minW[i] {
					minW[i] = math.Min(x, avail/2)
				}
			}
		}
	}
	for i, c := range t.Columns {
		if !t.NoHeader {
			longest(i, Text{B(c.Header)})
		}
		for _, r := range t.Rows {
			if i < len(r) {
				longest(i, r[i])
			}
		}
	}
	sumMin := 0.0
	for _, m := range minW {
		sumMin += m
	}
	ws := make([]float64, n)
	if sumMin >= avail {
		for i := range ws {
			ws[i] = avail * minW[i] / sumMin
		}
		return ws
	}
	fixed := make([]bool, n)
	for {
		rest, rel := avail, 0.0
		for i, c := range t.Columns {
			if fixed[i] {
				rest -= minW[i]
			} else {
				rel += c.Width
			}
		}
		changed := false
		for i, c := range t.Columns {
			if fixed[i] {
				ws[i] = minW[i]
				continue
			}
			ws[i] = rest * c.Width / rel
			if ws[i] < minW[i] {
				fixed[i], changed = true, true
			}
		}
		if !changed {
			return ws
		}
	}
}

// plainSpan is the concatenated text of t.
func plainSpan(t Text) string {
	var sb strings.Builder
	for _, s := range t {
		sb.WriteString(s.Text)
	}
	return sb.String()
}

// --- file assembly ------------------------------------------------------------------------------

// infoString encodes an Info dictionary text string: a literal string when s is printable ASCII,
// otherwise UTF-16BE with a byte order mark (ISO 32000-1 7.9.2.2), written in hex.
func infoString(s string) string {
	s = infoText(s) // the same value as in the XMP metadata
	ascii := true
	for _, r := range s {
		if r < 0x20 || r > 0x7e {
			ascii = false
			break
		}
	}
	if ascii {
		return "(" + escape([]byte(s)) + ")"
	}
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2, 2+2*len(u))
	b[0], b[1] = 0xfe, 0xff
	for _, c := range u {
		b = append(b, byte(c>>8), byte(c))
	}
	return "<" + strings.ToUpper(hex.EncodeToString(b)) + ">"
}

// Producer names this writer in the Info dictionary and the XMP metadata (pdf:Producer). v2 is
// the PDF/A-2b format of ADR-0019; v1 (ADR-0011) did not embed its fonts.
const Producer = "EvidenceMesh internal/report/pdf v2"

// Creator is the Info /Creator and the XMP xmp:CreatorTool.
const Creator = "EvidenceMesh"

// Bytes finishes the document (running header and footer with page numbers) and returns the file.
func (d *Doc) Bytes() ([]byte, error) {
	d.EndSection()
	body := d.cur
	defer func() { d.cur = body }()
	n := len(d.pages)
	streams := make([][]byte, n)
	for i, p := range d.pages {
		var b bytes.Buffer
		b.Write(p.Bytes())
		d.cur = &b
		if d.meta.Header != "" {
			hl, _ := wrap(Text{T(d.meta.Header).In(Muted)}, contentWidth, 7)
			d.drawLine(hl[0], marginLeft, PageHeight-34, 7)
			d.hline(contentWidth, PageHeight-40, Rule, 0.5)
		}
		d.hline(contentWidth, marginBottom-14, Rule, 0.5)
		pn := fmt.Sprintf("Page %d of %d", i+1, n)
		pl, _ := wrap(Text{T(pn).In(Muted)}, 90, 7)
		d.drawLine(pl[0], marginLeft+contentWidth-pl[0].w, marginBottom-25, 7)
		if d.meta.Footer != "" {
			fl, _ := wrap(Text{T(d.meta.Footer).In(Muted)}, contentWidth-100, 6.6)
			y := marginBottom - 25.0
			for _, l := range fl {
				d.drawLine(l, marginLeft, y, 6.6)
				y -= 6.6 * leading
			}
		}
		streams[i] = b.Bytes()
	}
	// Object numbers are fixed: 1 catalog, 2 page tree, 3-5 fonts, 6 Info, 7 XMP metadata,
	// 8 output intent, 9 ICC profile, 10-12 font descriptors, 13-15 font programs, then a page and
	// its content stream per page.
	const firstPage = 16
	var out bytes.Buffer
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	// PDF/A-2 is based on ISO 32000-1 (PDF 1.7). The comment line after the header has four bytes
	// above 127, which ISO 19005 asks for so that the file is recognised as binary.
	out.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	kids := make([]string, n)
	for i := range kids {
		kids[i] = fmt.Sprintf("%d 0 R", firstPage+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R /Lang (en) /Metadata 7 0 R /OutputIntents [8 0 R] >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	var programs [3][]byte
	var baseFonts [3]string
	for f := range fonts {
		prog, tag, err := fonts[f].subset(&d.used[f])
		if err != nil {
			return nil, err // a bug in this package or a corrupt font
		}
		programs[f], baseFonts[f] = prog, tag+"+"+fonts[f].psName
		obj(fontDict(fonts[f], baseFonts[f], 10+f))
	}
	info := []string{}
	if d.meta.Title != "" {
		info = append(info, "/Title "+infoString(d.meta.Title))
	}
	if d.meta.Subject != "" {
		info = append(info, "/Subject "+infoString(d.meta.Subject))
	}
	info = append(info, "/Creator ("+Creator+")", "/Producer "+infoString(Producer))
	if !d.meta.Created.IsZero() {
		info = append(info, "/CreationDate ("+d.meta.Created.UTC().Format("D:20060102150405")+"+00'00)")
	}
	obj("<< " + strings.Join(info, " ") + " >>")
	// The metadata stream is not filtered (PDF/A-2 6.6.2.1) and is plain ASCII (see xmp).
	obj(stream("/Type /Metadata /Subtype /XML", []byte(xmp(d.meta))))
	obj("<< /Type /OutputIntent /S /GTS_PDFA1 /OutputConditionIdentifier (sRGB IEC61966-2.1) " +
		"/RegistryName (http://www.color.org) /Info (sRGB IEC61966-2.1) /DestOutputProfile 9 0 R >>")
	obj(stream("/N 3 /Filter /ASCII85Decode", ascii85Data(srgbICC)))
	for f := range fonts {
		obj(fontDescriptor(fonts[f], baseFonts[f], 13+f))
	}
	for f := range fonts {
		obj(stream(fmt.Sprintf("/Length1 %d /Filter /ASCII85Decode", len(programs[f])), ascii85Data(programs[f])))
	}
	for i, s := range streams {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %s %s] /Resources << /Font << /F1 3 0 R /F2 4 0 R /F3 5 0 R >> /ProcSet [/PDF /Text] >> /Contents %d 0 R >>",
			num(PageWidth), num(PageHeight), firstPage+1+2*i))
		obj(stream("", s))
	}
	// The file identifier is derived from the content, so it is the same for the same document
	// (ISO 32000-1 14.4 allows any method; uniqueness comes from the content hash).
	sum := sha256.Sum256(out.Bytes())
	id := strings.ToUpper(hex.EncodeToString(sum[:16]))
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 6 0 R /ID [<%s> <%s>] >>\nstartxref\n%d\n%%%%EOF\n",
		len(offsets)+1, id, id, xref)
	if err := Validate(out.Bytes()); err != nil {
		return nil, err // a bug in this package; never hand out a broken file
	}
	return out.Bytes(), nil
}

// stream is a stream object with the given dictionary entries. /Length comes last and counts the
// data only: the end-of-line marker before "endstream" is not part of it (ISO 32000-1 7.3.8.1;
// PDF/A-2 6.1.7.1 requires the exact count).
func stream(dict string, data []byte) string {
	if dict != "" {
		dict += " "
	}
	return fmt.Sprintf("<< %s/Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
}

// ascii85Data encodes binary data (font programs, the ICC profile) with the ASCII85Decode filter
// (ISO 32000-1 7.4.3) in lines of 80 characters, ending with the "~>" end-of-data marker, so that
// the file stays ASCII after its binary-marker comment line. ASCII85 is used instead of Flate
// compression because its output is fixed by the data alone, whatever the Go version.
func ascii85Data(b []byte) []byte {
	enc := make([]byte, ascii85.MaxEncodedLen(len(b)))
	enc = enc[:ascii85.Encode(enc, b)]
	var out bytes.Buffer
	for len(enc) > 80 {
		out.Write(enc[:80])
		out.WriteByte('\n')
		enc = enc[80:]
	}
	out.Write(enc)
	out.WriteString("~>")
	return out.Bytes()
}

// fontDict is the font dictionary of a simple TrueType font (ISO 32000-1 9.6.3) over codes 32-255
// of WinAnsiEncoding. /Widths holds the advance widths of the embedded font, so PDF/A-2 6.2.11.5
// (widths consistent with the font program) holds by construction.
func fontDict(t *ttFont, baseFont string, descriptor int) string {
	ws := make([]string, 0, 224)
	for c := 32; c <= 255; c++ {
		ws = append(ws, strconv.Itoa(t.width[c]))
	}
	return fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /%s /FirstChar 32 /LastChar 255 /Widths [%s] /Encoding /WinAnsiEncoding /FontDescriptor %d 0 R >>",
		baseFont, strings.Join(ws, " "), descriptor)
}

// fontDescriptor is the font descriptor (ISO 32000-1 9.8) with the embedded font program. Flags:
// bit 6 Nonsymbolic (the font uses the standard Latin character set), plus bit 1 FixedPitch for Go
// Mono. Metrics come from the font's 'head', 'hhea' and 'OS/2' tables, in 1/1000 em.
func fontDescriptor(t *ttFont, baseFont string, program int) string {
	flags := 32
	if t.fixedPitch {
		flags |= 1
	}
	return fmt.Sprintf("<< /Type /FontDescriptor /FontName /%s /Flags %d /FontBBox [%d %d %d %d] /ItalicAngle 0 /Ascent %d /Descent %d /CapHeight %d /StemV %d /FontFile2 %d 0 R >>",
		baseFont, flags, t.units(int(t.bbox[0])), t.units(int(t.bbox[1])), t.units(int(t.bbox[2])), t.units(int(t.bbox[3])),
		t.units(int(t.ascent)), t.units(int(t.descent)), t.units(int(t.capHeight)), t.stemV, program)
}
