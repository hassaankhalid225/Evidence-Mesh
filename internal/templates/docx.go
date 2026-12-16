package templates

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
	"time"
)

// DOCX output: a minimal Office Open XML WordprocessingML package written with the standard
// library. The zip entries carry a fixed time-stamp and appear in a fixed order, and the
// properties hold no dates, so the same template always gives the same bytes.

// zipTime is the fixed modification time of every zip entry (the earliest DOS date).
var zipTime = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

const (
	nsW = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsR = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"

	// A4 portrait with 2 cm margins, in twentieths of a point.
	pageW, pageH, margin = 11906, 16838, 1134
	textW                = pageW - 2*margin
)

// DOCXParts lists the package parts in the order they are written.
var DOCXParts = []string{
	"[Content_Types].xml", "_rels/.rels", "docProps/core.xml",
	"word/_rels/document.xml.rels", "word/document.xml", "word/styles.xml", "word/header1.xml",
}

const xmlHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

const contentTypes = xmlHeader + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
	`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
	`<Default Extension="xml" ContentType="application/xml"/>` +
	`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>` +
	`<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>` +
	`<Override PartName="/word/header1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/>` +
	`<Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/>` +
	`</Types>`

const packageRels = xmlHeader + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>` +
	`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/>` +
	`</Relationships>`

const documentRels = xmlHeader + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>` +
	`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/>` +
	`</Relationships>`

const border = `w:val="single" w:sz="4" w:space="0" w:color="808080"`

const styles = xmlHeader + `<w:styles xmlns:w="` + nsW + `">` +
	`<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="Calibri" w:cs="Calibri"/>` +
	`<w:sz w:val="21"/><w:szCs w:val="21"/><w:lang w:val="en-GB"/></w:rPr></w:rPrDefault>` +
	`<w:pPrDefault><w:pPr><w:spacing w:after="100" w:line="264" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults>` +
	`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:qFormat/></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/>` +
	`<w:pPr><w:spacing w:after="80"/></w:pPr><w:rPr><w:b/><w:sz w:val="40"/><w:szCs w:val="40"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Subtitle"><w:name w:val="Subtitle"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/>` +
	`<w:pPr><w:spacing w:after="200"/></w:pPr><w:rPr><w:i/><w:color w:val="404040"/><w:sz w:val="22"/><w:szCs w:val="22"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/>` +
	`<w:pPr><w:keepNext/><w:spacing w:before="320" w:after="120"/><w:outlineLvl w:val="0"/></w:pPr>` +
	`<w:rPr><w:b/><w:sz w:val="28"/><w:szCs w:val="28"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Heading2"><w:name w:val="heading 2"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/>` +
	`<w:pPr><w:keepNext/><w:spacing w:before="200" w:after="80"/><w:outlineLvl w:val="1"/></w:pPr>` +
	`<w:rPr><w:b/><w:sz w:val="23"/><w:szCs w:val="23"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:customStyle="1" w:styleId="Notice"><w:name w:val="Notice"/><w:basedOn w:val="Normal"/><w:qFormat/>` +
	`<w:pPr><w:pBdr><w:top ` + border + `/><w:left ` + border + `/><w:bottom ` + border + `/><w:right ` + border + `/></w:pBdr>` +
	`<w:shd w:val="clear" w:color="auto" w:fill="F2F2F2"/><w:spacing w:before="80" w:after="80"/></w:pPr><w:rPr><w:b/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Quote"><w:name w:val="Quote"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/>` +
	`<w:pPr><w:spacing w:after="20"/><w:ind w:left="567" w:right="567"/></w:pPr><w:rPr><w:i/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:customStyle="1" w:styleId="QuoteSource"><w:name w:val="Quote Source"/><w:basedOn w:val="Normal"/>` +
	`<w:pPr><w:spacing w:after="140"/><w:ind w:left="567"/></w:pPr><w:rPr><w:color w:val="555555"/><w:sz w:val="18"/><w:szCs w:val="18"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="ListBullet"><w:name w:val="List Bullet"/><w:basedOn w:val="Normal"/>` +
	`<w:pPr><w:spacing w:after="40"/><w:ind w:left="360" w:hanging="360"/></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Header"><w:name w:val="header"/><w:basedOn w:val="Normal"/>` +
	`<w:pPr><w:jc w:val="right"/></w:pPr><w:rPr><w:b/><w:color w:val="555555"/><w:sz w:val="17"/><w:szCs w:val="17"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:customStyle="1" w:styleId="TableText"><w:name w:val="Table Text"/><w:basedOn w:val="Normal"/>` +
	`<w:pPr><w:spacing w:after="0"/></w:pPr><w:rPr><w:sz w:val="19"/><w:szCs w:val="19"/></w:rPr></w:style>` +
	`<w:style w:type="character" w:customStyle="1" w:styleId="Hint"><w:name w:val="Hint"/>` +
	`<w:rPr><w:i/><w:color w:val="595959"/><w:sz w:val="17"/><w:szCs w:val="17"/></w:rPr></w:style>` +
	`<w:style w:type="table" w:default="1" w:styleId="TableNormal"><w:name w:val="Normal Table"/><w:uiPriority w:val="99"/><w:semiHidden/>` +
	`<w:tblPr><w:tblInd w:w="0" w:type="dxa"/><w:tblCellMar><w:top w:w="0" w:type="dxa"/><w:left w:w="108" w:type="dxa"/>` +
	`<w:bottom w:w="0" w:type="dxa"/><w:right w:w="108" w:type="dxa"/></w:tblCellMar></w:tblPr></w:style>` +
	`<w:style w:type="table" w:customStyle="1" w:styleId="TemplateTable"><w:name w:val="Template Table"/><w:basedOn w:val="TableNormal"/>` +
	`<w:tblPr><w:tblBorders><w:top ` + border + `/><w:left ` + border + `/><w:bottom ` + border + `/><w:right ` + border + `/>` +
	`<w:insideH ` + border + `/><w:insideV ` + border + `/></w:tblBorders><w:tblCellMar><w:top w:w="40" w:type="dxa"/>` +
	`<w:left w:w="80" w:type="dxa"/><w:bottom w:w="40" w:type="dxa"/><w:right w:w="80" w:type="dxa"/></w:tblCellMar></w:tblPr></w:style>` +
	`</w:styles>`

// esc returns s escaped for XML character data and attribute values.
func esc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s)) // writes to a bytes.Buffer cannot fail
	return b.String()
}

// run writes a text run; line breaks in s become <w:br/>.
func run(b *strings.Builder, s, rPr string) {
	b.WriteString("<w:r>")
	if rPr != "" {
		b.WriteString("<w:rPr>" + rPr + "</w:rPr>")
	}
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			b.WriteString("<w:br/>")
		}
		b.WriteString(`<w:t xml:space="preserve">` + esc(line) + "</w:t>")
	}
	b.WriteString("</w:r>")
}

// para writes a paragraph with an optional style and runs of (text, run properties).
func para(b *strings.Builder, style string, runs ...[2]string) {
	b.WriteString("<w:p>")
	if style != "" {
		b.WriteString(`<w:pPr><w:pStyle w:val="` + style + `"/></w:pPr>`)
	}
	for _, r := range runs {
		run(b, r[0], r[1])
	}
	b.WriteString("</w:p>")
}

func txt(s string) [2]string { return [2]string{s, ""} }

const rCode = `<w:rFonts w:ascii="Consolas" w:hAnsi="Consolas" w:cs="Consolas"/><w:sz w:val="19"/><w:szCs w:val="19"/>`

// codeRuns splits s at backticks: text between backticks is set in a monospaced font, without them.
func codeRuns(s, rPr string) [][2]string {
	var out [][2]string
	for i, part := range strings.Split(s, "`") {
		switch {
		case part == "":
		case i%2 == 1:
			out = append(out, styled(part, rPr+rCode))
		default:
			out = append(out, styled(part, rPr))
		}
	}
	return out
}
func styled(s, rPr string) [2]string { return [2]string{s, rPr} }

const (
	rBold = "<w:b/>"
	rHint = `<w:rStyle w:val="Hint"/>`
	rEx   = `<w:i/><w:color w:val="404040"/>`
)

// cell is one table cell to write.
type cell struct {
	runs   [][2]string
	shaded bool
}

// table writes a table whose column widths are proportional to widths.
func table(b *strings.Builder, widths []int, header []cell, rows [][]cell, heights []int) {
	total := 0
	for _, w := range widths {
		total += w
	}
	tw := make([]int, len(widths))
	sum := 0
	for i, w := range widths {
		tw[i] = textW * w / total
		sum += tw[i]
	}
	tw[len(tw)-1] += textW - sum
	b.WriteString(`<w:tbl><w:tblPr><w:tblStyle w:val="TemplateTable"/><w:tblW w:w="` + fmt.Sprint(textW) + `" w:type="dxa"/>`)
	b.WriteString(`<w:tblBorders><w:top ` + border + `/><w:left ` + border + `/><w:bottom ` + border + `/><w:right ` + border + `/>` +
		`<w:insideH ` + border + `/><w:insideV ` + border + `/></w:tblBorders>`)
	b.WriteString(`<w:tblLayout w:type="fixed"/><w:tblLook w:val="04A0" w:firstRow="1" w:lastRow="0" w:firstColumn="0" w:lastColumn="0" w:noHBand="0" w:noVBand="1"/></w:tblPr><w:tblGrid>`)
	for _, w := range tw {
		b.WriteString(`<w:gridCol w:w="` + fmt.Sprint(w) + `"/>`)
	}
	b.WriteString("</w:tblGrid>")
	writeRow := func(cs []cell, head bool, height int) {
		b.WriteString("<w:tr>")
		switch {
		case head:
			b.WriteString("<w:trPr><w:cantSplit/><w:tblHeader/></w:trPr>")
		case height > 0:
			b.WriteString(`<w:trPr><w:cantSplit/><w:trHeight w:val="` + fmt.Sprint(height) + `" w:hRule="atLeast"/></w:trPr>`)
		default:
			b.WriteString("<w:trPr><w:cantSplit/></w:trPr>")
		}
		for i, c := range cs {
			b.WriteString(`<w:tc><w:tcPr><w:tcW w:w="` + fmt.Sprint(tw[i]) + `" w:type="dxa"/>`)
			if c.shaded {
				b.WriteString(`<w:shd w:val="clear" w:color="auto" w:fill="D9D9D9"/>`)
			}
			b.WriteString("</w:tcPr>")
			para(b, "TableText", c.runs...)
			b.WriteString("</w:tc>")
		}
		b.WriteString("</w:tr>")
	}
	writeRow(header, true, 0)
	for i, r := range rows {
		h := 0
		if i < len(heights) {
			h = heights[i]
		}
		writeRow(r, false, h)
	}
	b.WriteString("</w:tbl>")
	para(b, "") // Word needs a paragraph between consecutive tables
}

func headCell(s string) cell { return cell{runs: [][2]string{styled(s, rBold)}, shaded: true} }

func docxFields(b *strings.Builder, f Fields) {
	facts, entries := 0, 0
	for _, r := range f.Rows {
		if r.Origin == Fact {
			facts++
		} else {
			entries++
		}
	}
	head := []cell{headCell("Field"), headCell("Entry")}
	switch {
	case entries == 0:
		head = []cell{headCell("Fact"), headCell("Value copied from verified EvidenceMesh records")}
	case facts == 0:
		head = []cell{headCell("Field"), headCell("Customer entry")}
	}
	var rows [][]cell
	var heights []int
	for _, r := range f.Rows {
		label := cell{runs: [][2]string{styled(r.Label, rBold)}}
		if r.Hint != "" {
			label.runs = append(append(label.runs, txt("\n")), codeRuns(r.Hint, rHint)...)
		}
		var value cell
		switch {
		case r.Origin == Fact && r.Verbatim:
			value.runs = [][2]string{txt(quoted(r.Value))}
		case r.Origin == Fact:
			value.runs = [][2]string{txt(r.Value)}
		}
		rows = append(rows, []cell{label, value})
		h := 0
		if r.Origin == Entry {
			h = 300 * max(r.Lines, 1)
		}
		heights = append(heights, h)
	}
	table(b, []int{36, 64}, head, rows, heights)
}

func docxTable(b *strings.Builder, t Table) {
	widths := make([]int, len(t.Columns))
	head := make([]cell, len(t.Columns))
	for i, c := range t.Columns {
		widths[i] = max(c.Width, 1)
		h := c.Header
		if c.Origin == Entry {
			h += " (customer entry)"
		}
		head[i] = headCell(h)
	}
	var rows [][]cell
	var heights []int
	for _, r := range t.Rows {
		cs := make([]cell, len(r.Cells))
		blank := true
		for i, s := range r.Cells {
			rPr := ""
			if r.Example {
				rPr = rEx
			}
			if s != "" {
				cs[i].runs = [][2]string{styled(s, rPr)}
				blank = false
			}
		}
		rows = append(rows, cs)
		if blank {
			heights = append(heights, 480)
		} else {
			heights = append(heights, 0)
		}
	}
	table(b, widths, head, rows, heights)
}

func documentXML(d *Document) string {
	var b strings.Builder
	b.WriteString(xmlHeader + `<w:document xmlns:w="` + nsW + `" xmlns:r="` + nsR + `"><w:body>`)
	para(&b, "Title", txt(d.Title))
	if d.Subtitle != "" {
		para(&b, "Subtitle", txt(d.Subtitle))
	}
	para(&b, "Notice", txt(d.Notice))
	para(&b, "Quote", txt(quoted(d.ThirdParty.Text)))
	para(&b, "QuoteSource", txt(d.ThirdParty.Cite))
	para(&b, "", styled(fmt.Sprintf("Template set %s, template %s. Customer entries are empty for you to complete. "+
		"Facts were copied by EvidenceMesh from verified records.", SetVersion, d.ID), rHint))
	for _, s := range d.Sections {
		para(&b, "Heading1", txt(s.Heading))
		for _, blk := range s.Blocks {
			switch blk := blk.(type) {
			case Para:
				para(&b, "", codeRuns(blk.Text, "")...)
			case Sub:
				para(&b, "Heading2", txt(blk.Text))
			case Bullets:
				for _, it := range blk.Items {
					para(&b, "ListBullet", codeRuns("•\t"+it, "")...)
				}
			case Quote:
				para(&b, "Quote", txt(quoted(blk.Text)))
				para(&b, "QuoteSource", txt(blk.Cite))
			case Fields:
				docxFields(&b, blk)
			case Table:
				docxTable(&b, blk)
			}
		}
	}
	b.WriteString(`<w:sectPr><w:headerReference w:type="default" r:id="rId2"/>`)
	fmt.Fprintf(&b, `<w:pgSz w:w="%d" w:h="%d"/><w:pgMar w:top="%d" w:right="%d" w:bottom="%d" w:left="%d" w:header="567" w:footer="567" w:gutter="0"/>`,
		pageW, pageH, margin, margin, margin, margin)
	b.WriteString("</w:sectPr></w:body></w:document>")
	return b.String()
}

func headerXML(d *Document) string {
	var b strings.Builder
	b.WriteString(xmlHeader + `<w:hdr xmlns:w="` + nsW + `" xmlns:r="` + nsR + `">`)
	para(&b, "Header", txt(HeaderNotice+" "+d.Title+"."))
	b.WriteString("</w:hdr>")
	return b.String()
}

func coreXML(d *Document) string {
	return xmlHeader + `<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" ` +
		`xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">` +
		`<dc:title>` + esc(d.Title) + `</dc:title>` +
		`<dc:subject>` + esc(d.Subtitle) + `</dc:subject>` +
		`<dc:creator>EvidenceMesh template generator</dc:creator>` +
		`<cp:keywords>` + esc("EvidenceMesh template "+d.ID+", template set "+SetVersion) + `</cp:keywords>` +
		`<dc:description>` + esc(Notice) + `</dc:description>` +
		`</cp:coreProperties>`
}

// RenderDOCX renders a template as a .docx file. It refuses a template that fails Validate or
// Lint. The output depends only on the template: the same template gives the same bytes.
func RenderDOCX(d *Document) ([]byte, error) {
	if err := Check(d); err != nil {
		return nil, err
	}
	parts := map[string]string{
		"[Content_Types].xml":          contentTypes,
		"_rels/.rels":                  packageRels,
		"docProps/core.xml":            coreXML(d),
		"word/_rels/document.xml.rels": documentRels,
		"word/document.xml":            documentXML(d),
		"word/styles.xml":              styles,
		"word/header1.xml":             headerXML(d),
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range DOCXParts {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: zipTime})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(parts[name])); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
