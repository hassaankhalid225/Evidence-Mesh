package pdf

// Embedded fonts (ADR-0019, PDF/A-2b). The three fonts are the Go fonts by Bigelow & Holmes, taken
// as TrueType data from golang.org/x/image/font/gofont (module golang.org/x/image v0.36.0):
//
//	Regular  Go Regular  (goregular.TTF, PostScript name GoRegular)
//	Bold     Go Bold     (gobold.TTF,    PostScript name Go-Bold)
//	Mono     Go Mono     (gomono.TTF,    PostScript name GoMono)
//
// Licence, from font/gofont/ttfs/README of that module (read 2026-12-16; https://go.dev/blog/go-fonts):
// "They are licensed under the same open source license as the rest of the Go project's software",
// a BSD-style licence that permits redistribution in binary form with or without modification,
// provided the copyright notice, the conditions and the disclaimer are reproduced. The notice is
// reproduced in docs/legal/THIRD_PARTY_NOTICES.md. Every PDF also carries it: the embedded subset
// keeps the font's 'name' table, whose entries 0 (copyright) and 13 (licence description) hold the
// copyright notice, the conditions and the disclaimer. The fonts' OS/2 fsType is 0 ("installable embedding":
// no embedding restriction), checked by TestFontTables.
//
// What is embedded: a subset of each font (ISO 32000-1 9.9, "FontFile2"). Every table of the font
// is kept as it is, except 'glyf' and 'loca': glyphs the document does not show are emptied (their
// outline is removed, their glyph ID stays), so glyph IDs, the 'cmap', the advance widths and the
// hinting programs are unchanged. The subset depends only on which characters the document shows,
// so the same document always gets the same bytes.
//
// Text is encoded with WinAnsiEncoding (one byte per character, ISO 32000-1 Annex D.2). The fonts
// are simple, non-symbolic TrueType fonts with /Encoding /WinAnsiEncoding; a reader maps a code to
// its Unicode character by the encoding and to a glyph by the font's Microsoft Unicode (3,1) 'cmap'
// subtable (ISO 32000-1 9.6.6.4). Each Go font has a glyph for every WinAnsi character, which
// TestFontTables checks.

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"unicode/utf16"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
)

// ttFont is a parsed TrueType font: what the PDF needs from it, and the tables to subset it.
type ttFont struct {
	data       []byte
	recs       []tableRec // table directory, in file order
	unitsPerEm int
	numGlyphs  int
	longLoca   bool     // 'head' indexToLocFormat 1: 32-bit offsets
	loca       []uint32 // numGlyphs+1 byte offsets into 'glyf'
	advances   []uint16 // advance width per glyph, font units
	psName     string   // PostScript name ('name' ID 6)
	fixedPitch bool     // 'post' isFixedPitch

	bbox                       [4]int16 // 'head' xMin, yMin, xMax, yMax
	ascent, descent, capHeight int16    // 'hhea' ascender / descender, 'OS/2' sCapHeight
	fsType                     uint16   // 'OS/2' embedding permissions
	stemV                      int      // see stemWidth

	gid   [256]uint16 // glyph of each WinAnsi code (0: unused code)
	width [256]int    // advance width of each WinAnsi code in 1/1000 em, as written in /Widths
}

type tableRec struct {
	tag          string
	offset, size uint32
}

// fonts are the parsed embedded fonts, indexed by Font. They are compiled into the binary, so a
// parse error is a build defect: the package panics at start-up rather than write a broken file.
var fonts = func() [3]*ttFont {
	var out [3]*ttFont
	for f, data := range map[Font][]byte{Regular: goregular.TTF, Bold: gobold.TTF, Mono: gomono.TTF} {
		t, err := parseTrueType(data)
		if err != nil {
			panic(fmt.Sprintf("pdf: embedded font %d: %v", f, err))
		}
		out[f] = t
	}
	return out
}()

func (t *ttFont) table(tag string) ([]byte, error) {
	for _, r := range t.recs {
		if r.tag == tag {
			end := uint64(r.offset) + uint64(r.size)
			if end > uint64(len(t.data)) {
				return nil, fmt.Errorf("table %q out of range", tag)
			}
			return t.data[r.offset:end], nil
		}
	}
	return nil, fmt.Errorf("no %q table", tag)
}

// need returns an error unless b has at least n bytes (tables are read at fixed offsets).
func need(b []byte, n int, what string) error {
	if len(b) < n {
		return fmt.Errorf("%s table too short", what)
	}
	return nil
}

// parseTrueType reads the tables named in the OpenType specification
// (https://learn.microsoft.com/en-us/typography/opentype/spec/, accessed 2026-12-16) that the PDF
// needs: head, maxp, hhea, hmtx, loca, glyf, cmap, OS/2, post and name.
func parseTrueType(data []byte) (*ttFont, error) {
	be := binary.BigEndian
	if len(data) < 12 || be.Uint32(data) != 0x00010000 {
		return nil, errors.New("not a TrueType font (sfnt version 1.0)")
	}
	t := &ttFont{data: data}
	n := int(be.Uint16(data[4:]))
	if len(data) < 12+16*n {
		return nil, errors.New("truncated table directory")
	}
	for i := 0; i < n; i++ {
		r := data[12+16*i:]
		t.recs = append(t.recs, tableRec{tag: string(r[:4]), offset: be.Uint32(r[8:]), size: be.Uint32(r[12:])})
	}
	head, err := t.table("head")
	if err != nil {
		return nil, err
	}
	if err := need(head, 54, "head"); err != nil {
		return nil, err
	}
	t.unitsPerEm = int(be.Uint16(head[18:]))
	for i := range t.bbox {
		t.bbox[i] = int16(be.Uint16(head[36+2*i:])) // #nosec G115 -- a signed 16-bit field
	}
	t.longLoca = be.Uint16(head[50:]) == 1
	maxp, err := t.table("maxp")
	if err != nil {
		return nil, err
	}
	if err := need(maxp, 6, "maxp"); err != nil {
		return nil, err
	}
	t.numGlyphs = int(be.Uint16(maxp[4:]))
	hhea, err := t.table("hhea")
	if err != nil {
		return nil, err
	}
	if err := need(hhea, 36, "hhea"); err != nil {
		return nil, err
	}
	t.ascent, t.descent = int16(be.Uint16(hhea[4:])), int16(be.Uint16(hhea[6:])) // #nosec G115 -- signed fields
	nh := int(be.Uint16(hhea[34:]))
	hmtx, err := t.table("hmtx")
	if err != nil {
		return nil, err
	}
	if nh < 1 || nh > t.numGlyphs || len(hmtx) < 4*nh {
		return nil, errors.New("bad hmtx")
	}
	t.advances = make([]uint16, t.numGlyphs)
	for g := range t.advances {
		// Glyphs past numberOfHMetrics share the last advance width (OpenType 'hmtx').
		t.advances[g] = be.Uint16(hmtx[4*min(g, nh-1):])
	}
	loca, err := t.table("loca")
	if err != nil {
		return nil, err
	}
	glyf, err := t.table("glyf")
	if err != nil {
		return nil, err
	}
	t.loca = make([]uint32, t.numGlyphs+1)
	glyfLen := uint64(len(glyf)) // #nosec G115 -- a length is never negative
	for g := range t.loca {
		switch {
		case t.longLoca && len(loca) >= 4*g+4:
			t.loca[g] = be.Uint32(loca[4*g:])
		case !t.longLoca && len(loca) >= 2*g+2:
			t.loca[g] = 2 * uint32(be.Uint16(loca[2*g:]))
		default:
			return nil, errors.New("loca too short")
		}
		if uint64(t.loca[g]) > glyfLen || g > 0 && t.loca[g] < t.loca[g-1] {
			return nil, errors.New("bad loca offsets")
		}
	}
	os2, err := t.table("OS/2")
	if err != nil {
		return nil, err
	}
	if err := need(os2, 90, "OS/2"); err != nil { // version 2 or later: sCapHeight at 88
		return nil, err
	}
	t.fsType = be.Uint16(os2[8:])
	t.capHeight = int16(be.Uint16(os2[88:])) // #nosec G115 -- signed field
	post, err := t.table("post")
	if err != nil {
		return nil, err
	}
	if err := need(post, 16, "post"); err != nil {
		return nil, err
	}
	t.fixedPitch = be.Uint32(post[12:]) != 0
	if t.psName, err = t.postScriptName(); err != nil {
		return nil, err
	}
	lookup, err := t.unicodeCmap()
	if err != nil {
		return nil, err
	}
	for c, r := range winAnsiRune {
		if r == 0 {
			continue
		}
		g := lookup(r)
		if g == 0 || int(g) >= t.numGlyphs {
			return nil, fmt.Errorf("no glyph for %U (WinAnsi code 0x%02X)", r, c)
		}
		t.gid[c] = g
		t.width[c] = t.units(int(t.advances[g]))
	}
	t.stemV = t.stemWidth(lookup('|'))
	return t, nil
}

// units converts font units to the 1/1000 em of PDF glyph space, rounded to the nearest integer.
// /Widths and the layout both use these values, so text is measured exactly as it is drawn.
func (t *ttFont) units(v int) int {
	return int(math.Round(float64(v) * 1000 / float64(t.unitsPerEm)))
}

// stemWidth is the FontDescriptor /StemV: "the thickness, measured horizontally, of the dominant
// vertical stems of glyphs in the font" (ISO 32000-1 Table 122). TrueType fonts do not record it,
// so it is measured as the width of the bounding box of the vertical bar '|', a single vertical
// stem in the Go fonts. Readers use it only to synthesise a substitute font, which an embedded font
// never needs. It is 0 when the glyph has no outline (in a subset that does not show '|');
// TestFontTables checks the values for the three fonts.
func (t *ttFont) stemWidth(g uint16) int {
	glyf, _ := t.table("glyf")
	a, b := t.loca[g], t.loca[g+1]
	if g == 0 || b-a < 10 {
		return 0
	}
	x0 := int16(binary.BigEndian.Uint16(glyf[a+2:])) // #nosec G115 -- signed fields
	x1 := int16(binary.BigEndian.Uint16(glyf[a+6:])) // #nosec G115
	return t.units(int(x1) - int(x0))
}

// postScriptName reads name ID 6 from the 'name' table (Windows platform, UTF-16BE; or Macintosh
// platform, Roman).
func (t *ttFont) postScriptName() (string, error) {
	be := binary.BigEndian
	nm, err := t.table("name")
	if err != nil {
		return "", err
	}
	if err := need(nm, 6, "name"); err != nil {
		return "", err
	}
	count, store := int(be.Uint16(nm[2:])), int(be.Uint16(nm[4:]))
	for i := 0; i < count && len(nm) >= 6+12*i+12; i++ {
		r := nm[6+12*i:]
		platform, id := be.Uint16(r), be.Uint16(r[6:])
		size, off := int(be.Uint16(r[8:])), int(be.Uint16(r[10:]))
		if id != 6 || store+off+size > len(nm) {
			continue
		}
		s := nm[store+off : store+off+size]
		switch platform {
		case 3:
			u := make([]uint16, len(s)/2)
			for j := range u {
				u[j] = be.Uint16(s[2*j:])
			}
			return string(utf16.Decode(u)), nil
		case 1:
			return string(s), nil
		}
	}
	return "", errors.New("no PostScript name (name ID 6)")
}

// unicodeCmap returns a lookup in the 'cmap' subtable for platform 3 (Windows), encoding 1 (Unicode
// BMP), format 4: the subtable ISO 32000-1 9.6.6.4 uses for a non-symbolic TrueType font.
func (t *ttFont) unicodeCmap() (func(rune) uint16, error) {
	be := binary.BigEndian
	cm, err := t.table("cmap")
	if err != nil {
		return nil, err
	}
	if err := need(cm, 4, "cmap"); err != nil {
		return nil, err
	}
	var sub []byte
	for i := 0; i < int(be.Uint16(cm[2:])) && len(cm) >= 4+8*i+8; i++ {
		r := cm[4+8*i:]
		if be.Uint16(r) == 3 && be.Uint16(r[2:]) == 1 {
			off := int(be.Uint32(r[4:]))
			if off+14 <= len(cm) && be.Uint16(cm[off:]) == 4 {
				sub = cm[off:]
			}
		}
	}
	if sub == nil {
		return nil, errors.New("no (3,1) format 4 cmap subtable")
	}
	segX2 := int(be.Uint16(sub[6:]))
	if len(sub) < 16+4*segX2 {
		return nil, errors.New("truncated cmap format 4")
	}
	ends, starts := sub[14:], sub[16+segX2:]
	deltas, ranges := sub[16+2*segX2:], sub[16+3*segX2:]
	return func(r rune) uint16 {
		if r < 0 || r > 0xFFFF {
			return 0
		}
		c := uint16(r)
		for s := 0; s < segX2/2; s++ {
			if c > be.Uint16(ends[2*s:]) {
				continue
			}
			start := be.Uint16(starts[2*s:])
			if c < start {
				return 0
			}
			delta, ro := be.Uint16(deltas[2*s:]), int(be.Uint16(ranges[2*s:]))
			if ro == 0 {
				return c + delta // modulo 65536, as the specification says
			}
			// idRangeOffset is relative to its own position in the idRangeOffset array.
			p := 16 + 3*segX2 + 2*s + ro + 2*int(c-start)
			if p+2 > len(sub) {
				return 0
			}
			g := be.Uint16(sub[p:])
			if g == 0 {
				return 0
			}
			return g + delta
		}
		return 0
	}, nil
}

// glyphSet is the set of glyphs a subset keeps for the used WinAnsi codes: .notdef (glyph 0,
// required by the TrueType format), the glyph of each used code, and the components of composite
// glyphs.
func (t *ttFont) glyphSet(used *[256]bool) (map[uint16]bool, error) {
	keep := map[uint16]bool{0: true}
	var stack []uint16
	for c, u := range used {
		if u && t.gid[c] != 0 && !keep[t.gid[c]] {
			keep[t.gid[c]] = true
			stack = append(stack, t.gid[c])
		}
	}
	glyf, _ := t.table("glyf")
	be := binary.BigEndian
	for len(stack) > 0 {
		g := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		a, b := t.loca[g], t.loca[g+1]
		if b-a < 10 {
			continue // empty glyph
		}
		contours := int16(be.Uint16(glyf[a:])) // #nosec G115 -- numberOfContours is a signed field
		if contours >= 0 {
			continue // simple glyph
		}
		// Composite glyph (OpenType 'glyf', "Composite glyph description"): walk its components.
		p := a + 10
		for {
			if p+4 > b {
				return nil, fmt.Errorf("glyph %d: truncated composite", g)
			}
			flags, comp := be.Uint16(glyf[p:]), be.Uint16(glyf[p+2:])
			if int(comp) >= t.numGlyphs {
				return nil, fmt.Errorf("glyph %d: component %d out of range", g, comp)
			}
			if !keep[comp] {
				keep[comp] = true
				stack = append(stack, comp)
			}
			p += 4
			if flags&0x0001 != 0 { // ARG_1_AND_2_ARE_WORDS
				p += 4
			} else {
				p += 2
			}
			switch {
			case flags&0x0008 != 0: // WE_HAVE_A_SCALE
				p += 2
			case flags&0x0040 != 0: // WE_HAVE_AN_X_AND_Y_SCALE
				p += 4
			case flags&0x0080 != 0: // WE_HAVE_A_TWO_BY_TWO
				p += 8
			}
			if flags&0x0020 == 0 { // MORE_COMPONENTS
				break
			}
		}
	}
	return keep, nil
}

// subset returns the font program with only the glyphs for the used codes (see the file comment),
// and a six-letter subset tag derived from the kept glyphs (ISO 32000-1 9.6.4: a subset's
// /BaseFont is the tag, a plus sign and the PostScript name). Table checksums and the 'head'
// checkSumAdjustment are recomputed as the OpenType specification describes.
func (t *ttFont) subset(used *[256]bool) ([]byte, string, error) {
	keep, err := t.glyphSet(used)
	if err != nil {
		return nil, "", err
	}
	be := binary.BigEndian
	glyf, _ := t.table("glyf")
	var newGlyf []byte
	newLoca := make([]uint32, t.numGlyphs+1)
	ng := uint16(t.numGlyphs) // #nosec G115 -- numGlyphs comes from a 16-bit field
	for g := range ng {
		newLoca[g] = uint32(len(newGlyf)) // #nosec G115 -- smaller than the original glyf
		if keep[g] {
			newGlyf = append(newGlyf, glyf[t.loca[g]:t.loca[g+1]]...)
			for len(newGlyf)%4 != 0 { // keep offsets even (short loca) and aligned
				newGlyf = append(newGlyf, 0)
			}
		}
	}
	newLoca[t.numGlyphs] = uint32(len(newGlyf)) // #nosec G115
	var locaBytes []byte
	for _, o := range newLoca {
		if t.longLoca {
			locaBytes = be.AppendUint32(locaBytes, o)
		} else {
			locaBytes = be.AppendUint16(locaBytes, uint16(o/2)) // #nosec G115 -- the subset is no larger than the original
		}
	}
	// Lay out the tables in directory order, each padded to four bytes.
	n := len(t.recs)
	out := make([]byte, 12+16*n)
	copy(out, t.data[:12]) // sfnt version, numTables, searchRange, entrySelector, rangeShift
	headAt := -1
	for i, r := range t.recs {
		body, _ := t.table(r.tag)
		switch r.tag {
		case "glyf":
			body = newGlyf
		case "loca":
			body = locaBytes
		case "head":
			body = append([]byte(nil), body...)
			be.PutUint32(body[8:], 0) // checkSumAdjustment is computed last
			headAt = len(out)
		}
		rec := out[12+16*i:]
		copy(rec, r.tag)
		be.PutUint32(rec[4:], checksum(body))
		be.PutUint32(rec[8:], uint32(len(out)))   // #nosec G115 -- fonts are far below 4 GiB
		be.PutUint32(rec[12:], uint32(len(body))) // #nosec G115
		out = append(out, body...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	if headAt < 0 {
		return nil, "", errors.New("no head table")
	}
	be.PutUint32(out[headAt+8:], 0xB1B0AFBA-checksum(out))
	// Subset tag: six upper-case letters from the hash of the font name and the kept glyph IDs.
	ids := make([]int, 0, len(keep))
	for g := range keep {
		ids = append(ids, int(g))
	}
	sort.Ints(ids)
	h := sha256.New()
	h.Write([]byte(t.psName))
	for _, g := range ids {
		_ = binary.Write(h, be, uint16(g)) // #nosec G115 -- glyph IDs are 16-bit
	}
	sum := h.Sum(nil)
	tag := make([]byte, 6)
	for i := range tag {
		tag[i] = 'A' + sum[i]%26
	}
	return out, string(tag), nil
}

// checksum is the OpenType table checksum: the sum of the big-endian uint32 words, the last one
// padded with zero bytes.
func checksum(b []byte) uint32 {
	var s uint32
	for i := 0; i < len(b); i += 4 {
		var w [4]byte
		copy(w[:], b[i:])
		s += binary.BigEndian.Uint32(w[:])
	}
	return s
}
