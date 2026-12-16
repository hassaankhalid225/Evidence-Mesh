package pdf

import (
	"bytes"
	"crypto/sha256"
	"encoding/ascii85"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func sample(rows int) *Doc {
	d := New(Meta{Title: "Sample (test) report \\ one", Subject: "Unit test", Footer: "Test results only. Scope note for the footer.",
		Created: time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)})
	d.Title("Sample report")
	d.Subtitle(Line(T("Run "), M("run-0001"), T(" · subtitle")))
	d.Box(Notice, Line(B("What this report is. "), T("A notice box with enough words to wrap onto a second line inside the box, which is drawn with a border.")))
	d.Badge(Plain("Recorded test result:"), "PASS", Pass)
	d.Stats([]Stat{{Value: "10 / 10", Label: "items matched"}, {Value: "3", Label: "findings", Color: Fail}})
	d.Section("A. Identification and scope", []string{"FSR Code 24.12.2 a, m", "FSR Code 24.5", "SWGDE 18-Q-001 §6"})
	d.KeyValues([]KV{{Key: "Unique identifier", Value: Line(M("run-0001"))}, {Key: "Collection period", Value: Plain("2026-12-15T09:00:00Z → 2026-12-15T09:01:00Z")}})
	d.Heading(Plain("This result applies to"))
	d.List([]Text{Plain("First item."), Plain("Second item.")}, false)
	t := Table{Columns: []Column{{Header: "Row", Width: 1}, {Header: "Value", Width: 3}, {Header: "Count", Width: 1, Align: Right}}}
	for i := 0; i < rows; i++ {
		t.Rows = append(t.Rows, []Text{Plain(fmt.Sprintf("row-%03d", i)), Line(M(fmt.Sprintf("value %d with a long hash 4f1c0e9a8b7d6c5e4f3a2b1c0d9e8f7a6b5c4d3e2f1a0b9c8d7e6f5a4b3c2d1e0f", i))), Plain(strconv.Itoa(i))})
	}
	d.Table(t)
	d.EndSection()
	d.Para(Plain("End."))
	return d
}

func render(t *testing.T, d *Doc) []byte {
	t.Helper()
	b, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDeterministic(t *testing.T) {
	a, b := render(t, sample(30)), render(t, sample(30))
	if !bytes.Equal(a, b) {
		t.Fatal("the same document rendered twice differs")
	}
	c := render(t, sample(31))
	id := regexp.MustCompile(`/ID \[<([0-9A-F]+)>`)
	if bytes.Equal(id.Find(a), id.Find(c)) {
		t.Error("different documents share a file identifier")
	}
	if bytes.Contains(a, []byte("CreationDate")) != true || !bytes.Contains(a, []byte("(D:20261215093000+00'00)")) {
		t.Error("CreationDate from Meta missing")
	}
	noDate := New(Meta{Title: "x"})
	noDate.Para(Plain("x"))
	if bytes.Contains(render(t, noDate), []byte("CreationDate")) {
		t.Error("CreationDate written without one in Meta")
	}
	// Bytes is repeatable on the same document.
	d := sample(3)
	if !bytes.Equal(render(t, d), render(t, d)) {
		t.Error("Bytes twice on one document differs")
	}
}

// TestStructure checks the cross-reference table independently of Validate.
func TestStructure(t *testing.T) {
	b := render(t, sample(80))
	if !bytes.HasPrefix(b, []byte("%PDF-1.7\n")) || !bytes.HasSuffix(b, []byte("%%EOF\n")) {
		t.Fatal("header or EOF marker missing")
	}
	sx := regexp.MustCompile(`startxref\n(\d+)\n%%EOF\n$`).FindSubmatch(b)
	if sx == nil {
		t.Fatal("no startxref")
	}
	off, _ := strconv.Atoi(string(sx[1]))
	lines := strings.Split(string(b[off:]), "\n")
	if lines[0] != "xref" {
		t.Fatalf("startxref points to %q", lines[0])
	}
	var first, n int
	if _, err := fmt.Sscanf(lines[1], "%d %d", &first, &n); err != nil || first != 0 {
		t.Fatalf("subsection %q", lines[1])
	}
	for i := 1; i < n; i++ {
		e := lines[2+i] + "\n"
		if len(e) != 20 {
			t.Fatalf("entry %d is %d bytes", i, len(e))
		}
		o, _ := strconv.Atoi(e[:10])
		if !bytes.HasPrefix(b[o:], []byte(fmt.Sprintf("%d 0 obj\n", i))) {
			t.Fatalf("entry %d -> %q", i, b[o:o+12])
		}
	}
	trailer := strings.Join(lines[2+n:], "\n")
	if !strings.Contains(trailer, fmt.Sprintf("/Size %d ", n)) || !strings.Contains(trailer, "/Root 1 0 R") {
		t.Fatalf("trailer %q", trailer)
	}
	if !bytes.Contains(b, []byte("1 0 obj\n<< /Type /Catalog /Pages 2 0 R")) {
		t.Error("object 1 is not the catalog")
	}
	for _, m := range regexp.MustCompile(`(?s)/Length (\d+) >>\nstream\n`).FindAllSubmatchIndex(b, -1) {
		l, _ := strconv.Atoi(string(b[m[2]:m[3]]))
		if !bytes.HasPrefix(b[m[1]+l:], []byte("\nendstream\n")) {
			t.Fatalf("stream at %d: /Length %d wrong", m[0], l)
		}
	}
	if err := Validate(b); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(b); i++ {
		if c := b[i]; (c < 0x20 || c > 0x7e) && c != '\n' && i > 20 {
			t.Fatalf("non-ASCII byte 0x%02x at %d (only the binary marker line may have one)", c, i)
		}
	}
}

func TestValidateRejects(t *testing.T) {
	good := render(t, sample(2))
	mut := func(f func([]byte) []byte) []byte { return f(append([]byte(nil), good...)) }
	cases := map[string][]byte{
		"no header": mut(func(b []byte) []byte { return b[1:] }),
		"truncated": mut(func(b []byte) []byte { return b[:len(b)-10] }),
		"size":      mut(func(b []byte) []byte { return regexp.MustCompile(`/Size \d+`).ReplaceAll(b, []byte("/Size 99")) }),
		"length": mut(func(b []byte) []byte {
			return regexp.MustCompile(`/Length (\d)`).ReplaceAllFunc(b, func(m []byte) []byte { return []byte("/Length 9") })
		}),
		"shifted": mut(func(b []byte) []byte { return bytes.Replace(b, []byte("3 0 obj\n"), []byte("3 0 obj \n"), 1) }),
		"root":    mut(func(b []byte) []byte { return bytes.Replace(b, []byte("/Root 1 0 R"), []byte("/Root 3 0 R"), 1) }),
		"id": mut(func(b []byte) []byte {
			return regexp.MustCompile(`/ID \[<[0-9A-F]+>`).ReplaceAll(b, []byte("/ID [<00>"))
		}),
	}
	// Point the first in-use xref entry one byte late.
	cases["bad offset"] = mut(func(b []byte) []byte {
		i := bytes.Index(b, []byte("xref\n0 "))
		j := i + bytes.Index(b[i:], []byte(" 65535 f \n")) + len(" 65535 f \n")
		o, _ := strconv.Atoi(string(b[j : j+10]))
		copy(b[j:j+10], fmt.Sprintf("%010d", o+1))
		return b
	})
	for name, b := range cases {
		if err := Validate(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestEscapingAndFallbacks(t *testing.T) {
	d := New(Meta{Title: `Title (with) \ backslash`, Subject: "Café → résumé"})
	d.Para(Plain(`a (paren) and \backslash\ and ) unbalanced ( ok`))
	d.Para(Plain("arrow → ge ≥ emoji 😀 cjk 漢 euro € accent é dash – quote “x” nbsp\u00a0x zw\u200bx"))
	b := render(t, d)
	if !bytes.Contains(b, []byte(`(a \(paren\) and \\backslash\\ and \) unbalanced \( ok) Tj`)) {
		t.Error("literal string escaping")
	}
	if !bytes.Contains(b, []byte(`/Title (Title \(with\) \\ backslash)`)) {
		t.Error("Info /Title escaping")
	}
	if !bytes.Contains(b, []byte("/Subject <FEFF00430061006600E9")) {
		t.Error("non-ASCII Info string not UTF-16BE hex")
	}
	pages, err := ExtractText(b)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(pages, "\n")
	for _, want := range []string{
		`a (paren) and \backslash\ and ) unbalanced ( ok`,
		"arrow -> ge >= emoji [U+1F600] cjk [U+6F22] euro € accent é dash – quote “x” nbsp x zw[U+200B]x",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("extracted text lacks %q:\n%s", want, got)
		}
	}
	if d.Escaped() != 3 {
		t.Errorf("escaped = %d, want 3 (emoji, CJK, zero-width space)", d.Escaped())
	}
	// Every encoded byte round-trips.
	for r := rune(0x20); r < 0x2200; r++ {
		b, _ := Encode(string(r))
		if _, fb := fallbacks[r]; !fb && len(b) == 1 && Decode(b) != string(r) {
			t.Fatalf("%U does not round-trip", r)
		}
	}
}

// TestMetrics checks the widths read from the embedded fonts against values read independently
// with fontTools 4 (hmtx advance of the glyph that the (3,1) cmap gives, times 1000/2048, rounded).
func TestMetrics(t *testing.T) {
	for _, c := range []struct {
		f    Font
		r    rune
		want int
	}{
		{Regular, ' ', 278}, {Regular, 'A', 667}, {Regular, 'i', 247}, {Regular, '€', 556},
		{Bold, ' ', 278}, {Bold, 'A', 722}, {Bold, 'i', 289}, {Bold, '€', 556},
		{Mono, 'A', 600}, {Mono, 'i', 600},
	} {
		b, _ := Encode(string(c.r))
		if got := glyphWidth(c.f, b[0]); len(b) != 1 || got != float64(c.want) {
			t.Errorf("font %d %q: width %v, want %d", c.f, c.r, got, c.want)
		}
	}
	for f := range fonts {
		for c, r := range winAnsiRune {
			if r != 0 && (fonts[f].width[c] == 0 || fonts[f].gid[c] == 0) {
				t.Errorf("font %d: code 0x%02X (%c) has no glyph or width", f, c, r)
			}
			if r == 0 && fonts[f].width[c] != 0 {
				t.Errorf("font %d: unused code 0x%02X has a width", f, c)
			}
		}
	}
	if w := width([]byte("AAAA"), Regular, 10); w != 26.68 {
		t.Errorf("width = %v", w)
	}
}

func TestWrap(t *testing.T) {
	long := strings.Repeat("abcdef0123", 20)
	ls, _ := wrap(Text{T("short words then "), M(long), T(" and a path sim/chat/sim-chat-core/sim-list-all")}, 120, 9)
	var all strings.Builder
	for _, l := range ls {
		if l.w > 120.001 {
			t.Errorf("line %q is %.2f wide", plainText([]line{l}), l.w)
		}
		all.WriteString(plainText([]line{l}))
	}
	if !strings.Contains(strings.ReplaceAll(all.String(), " ", ""), long) {
		t.Error("hard-split word lost characters")
	}
	ls, _ = wrap(Plain("one\ntwo  three"), 500, 9)
	if len(ls) != 2 || plainText(ls) != "one\ntwo three" {
		t.Errorf("forced break / space collapse: %q", plainText(ls))
	}
	if ls, _ := wrap(nil, 100, 9); len(ls) != 1 || len(ls[0].pieces) != 0 {
		t.Error("empty text should give one empty line")
	}
}

func TestLongTablePageBreaks(t *testing.T) {
	b := render(t, sample(150))
	pages, err := ExtractText(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) < 4 {
		t.Fatalf("150 rows on %d pages", len(pages))
	}
	next := 0
	for i, p := range pages {
		if !strings.Contains(p, fmt.Sprintf("Page %d of %d", i+1, len(pages))) {
			t.Errorf("page %d lacks its page number", i+1)
		}
		if !strings.Contains(p, "Scope note for the footer.") {
			t.Errorf("page %d lacks the footer", i+1)
		}
		rows := regexp.MustCompile(`row-(\d{3})`).FindAllStringSubmatch(p, -1)
		if len(rows) > 0 && !regexp.MustCompile(`(?m)^RowValueCount$`).MatchString(p) {
			t.Errorf("page %d has table rows but no repeated header row:\n%s", i+1, p)
		}
		if i > 0 && len(rows) > 0 && !strings.Contains(p, "CLAUSE MAP (CONT.)") {
			t.Errorf("page %d continues the section without its clause map", i+1)
		}
		for _, r := range rows {
			n, _ := strconv.Atoi(r[1])
			if n != next {
				t.Fatalf("row %d after row %d", n, next-1)
			}
			next++
		}
	}
	if next != 150 {
		t.Errorf("%d rows extracted", next)
	}
}

func TestRowTallerThanAPage(t *testing.T) {
	d := New(Meta{Title: "t"})
	var words []string
	for i := 0; i < 2500; i++ {
		words = append(words, fmt.Sprintf("w%04d", i))
	}
	d.Table(Table{Columns: []Column{{Header: "Detail", Width: 1}}, Rows: [][]Text{{Plain(strings.Join(words, " "))}}})
	b := render(t, d)
	pages, err := ExtractText(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) < 2 {
		t.Fatal("a row taller than a page was not split")
	}
	all := strings.Join(pages, " ")
	for _, w := range []string{"w0000", "w1234", "w2499"} {
		if !strings.Contains(all, w) {
			t.Errorf("%s lost", w)
		}
	}
}

func TestTextLog(t *testing.T) {
	d := sample(5)
	b := render(t, d)
	pages, _ := ExtractText(b)
	strip := func(s string) string { return strings.Join(strings.Fields(s), "") }
	ext := strip(strings.Join(pages, ""))
	pos := 0
	for _, block := range strings.Split(d.Text(), "\n\n") {
		if strings.HasPrefix(block, "Clause map: ") {
			continue // the margin column is drawn line by line beside the section
		}
		i := strings.Index(ext[pos:], strip(block))
		if i < 0 {
			t.Fatalf("block %q not found in order in the extracted text", block)
		}
		if block != d.meta.Footer {
			pos += i
		}
	}
}

// TestExternalTools checks the files with qpdf, pdftotext and veraPDF when they are installed
// (they are development tools, not runtime dependencies).
func TestExternalTools(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.pdf")
	if err := os.WriteFile(path, render(t, sample(120)), 0o600); err != nil {
		t.Fatal(err)
	}
	ran := false
	if q, err := exec.LookPath("qpdf"); err == nil {
		ran = true
		out, err := exec.Command(q, "--check", path).CombinedOutput() // #nosec G204 -- test tool
		if err != nil || !strings.Contains(string(out), "No syntax or stream encoding errors") {
			t.Errorf("qpdf --check: %v\n%s", err, out)
		}
	}
	if p, err := exec.LookPath("pdftotext"); err == nil {
		ran = true
		out, err := exec.Command(p, "-layout", path, "-").CombinedOutput() // #nosec G204 -- test tool
		if err != nil || strings.Contains(string(out), "Syntax Error") || !strings.Contains(string(out), "row-119") ||
			!strings.Contains(string(out), "2026-12-15T09:00:00Z -> 2026-12-15T09:01:00Z") {
			t.Errorf("pdftotext: %v\n%s", err, out)
		}
	}
	// veraPDF (https://verapdf.org) checks PDF/A-2b conformance when it is on PATH; the pdfa CI job
	// installs it (scripts/verapdf.sh).
	if v, err := exec.LookPath("verapdf"); err == nil {
		ran = true
		out, err := exec.Command(v, "--flavour", "2b", "--format", "text", path).CombinedOutput() // #nosec G204 -- test tool
		if err != nil || !regexp.MustCompile(`(?m)^PASS .*sample\.pdf 2b$`).Match(out) {
			t.Errorf("veraPDF: %v\n%s", err, out)
		}
	}
	if !ran {
		t.Skip("none of qpdf, pdftotext and verapdf is installed")
	}
}

// TestPDFAParts checks the parts PDF/A-2b needs that this package writes (ADR-0019): the catalog
// points to the XMP metadata and the output intent, the XMP identifies PDF/A-2b and repeats every
// Info entry with the same value, the output intent embeds the sRGB profile, and the three fonts are
// embedded TrueType subsets whose /Widths match the font programs. Conformance itself is checked
// by veraPDF (TestExternalTools when it is installed, and the pdfa CI job).
func TestPDFAParts(t *testing.T) {
	d := New(Meta{Title: "Café & <Report>", Subject: "Line one\tline two – ü",
		Created: time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)})
	d.Para(Line(T("Regular "), B("bold "), M("mono-0123 "), T("euro € bullet •")))
	b := render(t, d)
	f, err := parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(f.objs[1], []byte("/Metadata 7 0 R /OutputIntents [8 0 R]")) {
		t.Errorf("catalog: %s", f.objs[1])
	}
	// XMP: unfiltered, ASCII, PDF/A-2b, and the same values as the Info dictionary.
	meta := f.objs[7]
	if !bytes.HasPrefix(meta, []byte("<< /Type /Metadata /Subtype /XML /Length ")) || bytes.Contains(meta, []byte("/Filter")) {
		t.Fatalf("metadata stream dictionary: %.80s", meta)
	}
	var x struct {
		Desc struct {
			Part        string `xml:"http://www.aiim.org/pdfa/ns/id/ part"`
			Conformance string `xml:"http://www.aiim.org/pdfa/ns/id/ conformance"`
			Title       alt    `xml:"http://purl.org/dc/elements/1.1/ title"`
			Description alt    `xml:"http://purl.org/dc/elements/1.1/ description"`
			CreatorTool string `xml:"http://ns.adobe.com/xap/1.0/ CreatorTool"`
			CreateDate  string `xml:"http://ns.adobe.com/xap/1.0/ CreateDate"`
			Producer    string `xml:"http://ns.adobe.com/pdf/1.3/ Producer"`
		} `xml:"RDF>Description"`
	}
	packet := meta[bytes.Index(meta, []byte("stream\n"))+len("stream\n") : len(meta)-len("\nendstream")]
	if err := xml.Unmarshal(packet[bytes.Index(packet, []byte("<x:xmpmeta")):bytes.Index(packet, []byte("<?xpacket end"))], &x); err != nil {
		t.Fatal(err)
	}
	got := x.Desc
	if got.Part != "2" || got.Conformance != "B" || got.Title.Li != "Café & <Report>" || got.Description.Li != "Line one\tline two – ü" ||
		got.CreatorTool != Creator || got.Producer != Producer || got.CreateDate != "2026-12-15T09:30:00+00:00" {
		t.Errorf("XMP: %+v", got)
	}
	for _, want := range []string{"/Title " + infoString("Café & <Report>"), "/Subject " + infoString("Line one\tline two – ü"),
		"/Creator (" + Creator + ")", "/Producer (" + Producer + ")", "/CreationDate (D:20261215093000+00'00)"} {
		if !bytes.Contains(f.objs[6], []byte(want)) {
			t.Errorf("Info lacks %s: %s", want, f.objs[6])
		}
	}
	if !bytes.Contains(f.objs[8], []byte("/S /GTS_PDFA1")) || !bytes.Contains(f.objs[9], []byte("/N 3 /Filter /ASCII85Decode")) {
		t.Errorf("output intent: %s %.60s", f.objs[8], f.objs[9])
	}
	if icc := ascii85Body(t, f.objs[9]); !bytes.Equal(icc, srgbICC) {
		t.Error("the embedded ICC profile differs from sRGB2014.icc")
	}
	// Fonts: subset TrueType with WinAnsiEncoding; the descriptor points to the program.
	for i, ps := range []string{"GoRegular", "Go-Bold", "GoMono"} {
		fd := f.objs[3+i]
		if !regexp.MustCompile(`^<< /Type /Font /Subtype /TrueType /BaseFont /[A-Z]{6}\+`+ps+` /FirstChar 32 /LastChar 255 /Widths \[`).Match(fd) ||
			!bytes.Contains(fd, []byte("/Encoding /WinAnsiEncoding /FontDescriptor "+strconv.Itoa(10+i)+" 0 R")) {
			t.Errorf("font %d: %s", i, fd)
		}
		if !bytes.Contains(f.objs[10+i], []byte("/FontFile2 "+strconv.Itoa(13+i)+" 0 R")) {
			t.Errorf("font descriptor %d: %s", i, f.objs[10+i])
		}
		prog := ascii85Body(t, f.objs[13+i])
		if !bytes.Contains(f.objs[13+i], []byte(fmt.Sprintf("/Length1 %d ", len(prog)))) {
			t.Errorf("font program %d: /Length1 is not the decoded length %d", i, len(prog))
		}
		sub, err := parseTrueType(prog)
		if err != nil {
			t.Fatalf("embedded font %d does not parse: %v", i, err)
		}
		if sub.width != fonts[i].width || sub.psName != ps {
			t.Errorf("embedded font %d: widths or name differ from the original", i)
		}
		if checksum(prog) != 0xB1B0AFBA {
			t.Errorf("embedded font %d: checkSumAdjustment wrong", i)
		}
		// Glyphs shown keep their outline; glyphs not shown are emptied.
		outline := func(r rune) bool {
			c, _ := Encode(string(r))
			g := sub.gid[c[0]]
			return sub.loca[g+1] > sub.loca[g]
		}
		if !outline([]rune{'P', 'b', 'm'}[i]) || outline('Q') {
			t.Errorf("embedded font %d: subset keeps the wrong glyphs", i)
		}
	}
	if !outlineIn(t, f.objs[13], '€') || !outlineIn(t, f.objs[13], '•') {
		t.Error("Euro sign or bullet not in the regular subset")
	}
}

// alt is an XMP language alternative (rdf:Alt) with one x-default entry.
type alt struct {
	Li string `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# Alt>li"`
}

// ascii85Body decodes the ASCII85 data of a stream object.
func ascii85Body(t *testing.T, obj []byte) []byte {
	t.Helper()
	data := obj[bytes.Index(obj, []byte("stream\n"))+len("stream\n") : len(obj)-len("\nendstream")]
	data = bytes.TrimSuffix(data, []byte("~>"))
	out := make([]byte, 4*len(data))
	n, _, err := ascii85.Decode(out, data, true)
	if err != nil {
		t.Fatal(err)
	}
	return out[:n]
}

func outlineIn(t *testing.T, obj []byte, r rune) bool {
	sub, err := parseTrueType(ascii85Body(t, obj))
	if err != nil {
		t.Fatal(err)
	}
	c, _ := Encode(string(r))
	g := sub.gid[c[0]]
	return sub.loca[g+1] > sub.loca[g]
}

// TestFontTables checks the embedded fonts as the ADR records them: PostScript names, embedding
// permitted without restriction (OS/2 fsType 0), a glyph for every WinAnsi character, 1/1000-em
// metrics for the font descriptor.
func TestFontTables(t *testing.T) {
	for f, want := range []struct {
		ps    string
		fixed bool
		stemV int
	}{{"GoRegular", false, 77}, {"Go-Bold", false, 107}, {"GoMono", true, 72}} {
		ft := fonts[f]
		if ft.psName != want.ps || ft.fixedPitch != want.fixed || ft.fsType != 0 || ft.unitsPerEm != 2048 || ft.stemV != want.stemV {
			t.Errorf("font %d: %s fixed=%v fsType=%d upem=%d stemV=%d", f, ft.psName, ft.fixedPitch, ft.fsType, ft.unitsPerEm, ft.stemV)
		}
	}
	if _, err := parseTrueType([]byte("not a font")); err == nil {
		t.Error("garbage parsed as a font")
	}
	if _, err := parseTrueType(fonts[Regular].data[:2000]); err == nil {
		t.Error("truncated font parsed")
	}
}

// TestICCProfile pins the embedded sRGB profile: the ICC's sRGB2014.icc, unchanged (its licence
// does not allow an altered copy under the original identification).
func TestICCProfile(t *testing.T) {
	sum := sha256.Sum256(srgbICC)
	if hex.EncodeToString(sum[:]) != "384b832de3412066743b52a75ee906b6fb9fb8d9e09e936fc2c43223815c6e0a" {
		t.Fatal("sRGB2014.icc changed")
	}
	if len(srgbICC) != 3024 || string(srgbICC[12:20]) != "mntrRGB " || srgbICC[8] != 2 ||
		!bytes.Contains(srgbICC, []byte("Copyright International Color Consortium, 2015")) {
		t.Error("not the ICC v2 display-class sRGB profile")
	}
}

// TestGoldenSHA256 pins the bytes of one document, so that any change to the output (layout,
// fonts, subsetting, metadata) is a deliberate one. Update the hash only together with the change
// that explains it.
func TestGoldenSHA256(t *testing.T) {
	sum := sha256.Sum256(render(t, sample(40)))
	const want = "d4ec111fb0e29acce0822df98c228dd65efe4eabcdfbb59387f9dbbe7c9f5866"
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Errorf("sample PDF SHA-256 %s, want %s", got, want)
	}
}
