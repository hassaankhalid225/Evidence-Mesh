package pdf

import (
	_ "embed" // the sRGB ICC profile
	"fmt"
	"strings"
)

// srgbICC is the ICC's sRGB profile "sRGB2014.icc" (ICC v2, display class 'mntr', 3,024 bytes,
// SHA-256 384b832de3412066743b52a75ee906b6fb9fb8d9e09e936fc2c43223815c6e0a), downloaded on
// 2026-12-16 from https://registry.color.org/rgb-registry/profiles/sRGB2014.icc, linked from the
// ICC's sRGB profiles page https://registry.color.org/rgb-registry/srgbprofiles (www.color.org
// redirects there). It is embedded unchanged. Its copyright tag reads "Copyright International
// Color Consortium, 2015"; the ICC profile library (https://registry.color.org/profile-library/,
// "Licensing", accessed 2026-12-16) says: "Where ICC is the copyright owner, the following license
// terms apply: 'This profile is made available by the International Color Consortium, and may be
// copied, distributed, embedded, made, used, and sold without restriction. Altered versions of
// this profile shall have the original identification and copyright information removed and shall
// not be misrepresented as the original profile.'" TestICCProfile pins the hash.
//
// It is the destination profile of the PDF/A output intent: the report colours are DeviceRGB,
// which PDF/A-2 allows only with an RGB output intent. The profile is a display ('mntr') profile,
// as an output intent's profile must be an output or monitor profile.
//
//go:embed sRGB2014.icc
var srgbICC []byte

// xmp is the document's XMP metadata packet (ISO 16684-1) for PDF/A-2b: the PDF/A identification
// (pdfaid:part 2, pdfaid:conformance B) and, for every Info dictionary entry written, its XMP
// equivalent with the same value, as PDF/A requires: /Title as dc:title, /Subject as
// dc:description, /Creator as xmp:CreatorTool, /Producer as pdf:Producer and /CreationDate as
// xmp:CreateDate. There is no clock and no random document ID in it, so it is deterministic.
//
// The packet is ASCII: characters outside ASCII are written as XML character references, and the
// xpacket "begin" attribute is empty, which the XMP specification allows and reads as UTF-8.
func xmp(m Meta) string {
	var b strings.Builder
	b.WriteString(`<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?>` + "\n")
	b.WriteString(`<x:xmpmeta xmlns:x="adobe:ns:meta/">` + "\n")
	b.WriteString(`<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` + "\n")
	b.WriteString(`<rdf:Description rdf:about=""` +
		` xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/"` +
		` xmlns:dc="http://purl.org/dc/elements/1.1/"` +
		` xmlns:xmp="http://ns.adobe.com/xap/1.0/"` +
		` xmlns:pdf="http://ns.adobe.com/pdf/1.3/">` + "\n")
	b.WriteString("<pdfaid:part>2</pdfaid:part>\n<pdfaid:conformance>B</pdfaid:conformance>\n")
	b.WriteString("<dc:format>application/pdf</dc:format>\n")
	alt := func(name, v string) {
		fmt.Fprintf(&b, "<%s><rdf:Alt><rdf:li xml:lang=\"x-default\">%s</rdf:li></rdf:Alt></%s>\n", name, xmlText(v), name)
	}
	if m.Title != "" {
		alt("dc:title", m.Title)
	}
	if m.Subject != "" {
		alt("dc:description", m.Subject)
	}
	fmt.Fprintf(&b, "<xmp:CreatorTool>%s</xmp:CreatorTool>\n", xmlText(Creator))
	if !m.Created.IsZero() {
		// The same instant as /CreationDate (D:YYYYMMDDHHmmSS+00'00), in the XMP date format.
		fmt.Fprintf(&b, "<xmp:CreateDate>%s</xmp:CreateDate>\n", m.Created.UTC().Format("2006-01-02T15:04:05+00:00"))
	}
	fmt.Fprintf(&b, "<pdf:Producer>%s</pdf:Producer>\n", xmlText(Producer))
	b.WriteString("</rdf:Description>\n</rdf:RDF>\n</x:xmpmeta>\n")
	b.WriteString(`<?xpacket end="r"?>`)
	return b.String()
}

// xmlText escapes s for XML character data and writes every character outside printable ASCII as
// a numeric character reference, so the packet stays ASCII. Characters that XML 1.0 does not allow
// (most control characters) are dropped; the Info dictionary drops them too (see infoText).
func xmlText(s string) string {
	var b strings.Builder
	for _, r := range infoText(s) {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r >= 0x20 && r < 0x7f:
			b.WriteRune(r)
		default:
			fmt.Fprintf(&b, "&#x%X;", r)
		}
	}
	return b.String()
}

// infoText is the text of an Info dictionary or XMP value: s without the characters XML 1.0 does
// not allow (C0 controls other than tab, line feed and carriage return, U+FFFE and U+FFFF), so
// that both carry exactly the same value. Invalid UTF-8 becomes U+FFFD.
func infoText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return -1
		}
		return r
	}, s)
}
