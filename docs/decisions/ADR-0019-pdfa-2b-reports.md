# ADR-0019 — PDF/A-2b for the report PDFs: embedded Go fonts, XMP, sRGB output intent, veraPDF in CI

- **Status:** Accepted (delegated, see ADR-0000; not a GATE, so no GATE-LOG entry). Implemented:
  `internal/report/pdf` (`font.go`, `xmp.go`, `pdf.go`), `scripts/verapdf.sh`, CI job `pdfa`.
  Resolves ADR-0011 follow-up 1.
- **Date:** 2026-12-16
- **Requirements:** PRD F-EVD-05, FR-ALR-04 (run, period and weekly report PDFs); ground rule 5
  (deterministic output), ground rule 7 (security), ground rule 2 (no unverified claims).

## Context
ADR-0011 built a small deterministic PDF writer and recorded why its files were not PDF/A: the
standard 14 fonts were named, not embedded; colours were DeviceRGB without an output intent; there
was no XMP metadata; and no validator had been run. Before this change veraPDF 1.30.4 with the
PDF/A-2b profile failed every report PDF on four rules (rule texts as veraPDF prints them):

| veraPDF rule (ISO 19005-2 clause) | What it requires |
|---|---|
| 6.2.11.4.1-1 | "The font programs for all fonts used for rendering within a conforming file shall be embedded within that file, as defined in ISO 32000-1:2008, 9.9" |
| 6.2.4.3-2 | "DeviceRGB shall only be used if a device independent DefaultRGB colour space has been set ..., or if the file has a PDF/A OutputIntent that contains an RGB destination profile" |
| 6.6.2.1-1 | "The Catalog dictionary of a conforming file shall contain the Metadata key whose value is a metadata stream ..." |
| 6.1.7.1-1 | "The value of the Length key ... shall match the number of bytes in the file following the LINE FEED (0Ah) character after the stream keyword and preceding the EOL marker before the endstream keyword" |

ISO 19005 itself is not freely available and was **not** read. Requirements below are taken from
veraPDF's rule texts and the Library of Congress format descriptions; anything else about the ISO
text is **UNVERIFIED**.

## Decision

### Level: PDF/A-2b
PDF/A-2 is "a constrained form of Adobe PDF version 1.7 (as defined in ISO 32000-1)"; "the primary
difference between PDF/A-2 and its predecessor PDF/A-1 is the move to a later underlying version of
PDF (PDF 1.7 as opposed to PDF 1.4)" (Library of Congress, fdd000319,
https://www.loc.gov/preservation/digital/formats/fdd/fdd000319.shtml, accessed 2026-12-16). The
writer is built from ISO 32000-1, which is freely readable and cited throughout the code, so
PDF/A-2 needs no second base specification. Level B ("basic": visual appearance) is what the files
meet; level A needs a tagged logical structure, which the writer does not produce. PDF/A-1b would
also have been reachable (veraPDF's 1b profile fails the new weekly report only on 6.7.11-2,
the declared part number), so it was not chosen for feasibility but for the base specification.

A veraPDF run with the **2u** profile fails the new run and weekly reports only on 6.6.4-3 (the declared
conformance level is B, not U): all text already maps to Unicode through WinAnsiEncoding.
Declaring level U is a possible follow-up; it is not claimed.

### Fonts: subsets of the Go fonts, embedded
- **Fonts.** Go Regular, Go Bold and Go Mono, from `golang.org/x/image/font/gofont` (module
  `golang.org/x/image` v0.36.0, the newest version whose `go.mod` accepts Go 1.24; v0.37.0 and later
  require Go 1.25 or 1.26, checked on `proxy.golang.org`, 2026-12-16). They replace Helvetica,
  Helvetica-Bold and Courier. Their advance widths are close to those (for example `A` is 667
  and 722 units in Go Regular and Go Bold, as in Helvetica and Helvetica-Bold), and Go Mono, like
  Courier, is 600 units per glyph, so the layout changes little.
- **Licence.** `font/gofont/ttfs/README` of the module (read 2026-12-16): the fonts "were created
  by the Bigelow & Holmes foundry specifically for the Go project" and "are licensed under the same
  open source license as the rest of the Go project's software", a BSD-style licence that permits
  redistribution in binary form, with or without modification, if the copyright notice, the
  conditions and the disclaimer are reproduced (also https://go.dev/blog/go-fonts, accessed
  2026-12-16: "They are licensed under the same open source license as the rest of the Go
  project's software"). The notice is reproduced in `docs/legal/THIRD_PARTY_NOTICES.md`; each
  embedded subset keeps the font's `name` table, whose entries 0 and 13 hold the copyright notice
  and the full licence. The fonts' OS/2 `fsType` is 0 (installable embedding: no restriction),
  checked by a test. The licence is clearer than the AFM-data question of ADR-0011
  (`docs/legal/OPEN_QUESTIONS.md` #27), which this change removes: the Adobe width tables are gone.
- **How they are embedded.** Simple TrueType fonts (ISO 32000-1 9.6.3) with
  `/Encoding /WinAnsiEncoding`, `/Flags` Nonsymbolic (plus FixedPitch for Go Mono), `/Widths` for
  codes 32–255 taken from the font's `hmtx` table (rounded to 1/1000 em; the layout uses the same
  numbers, so text is measured exactly as it is drawn), and the font program as `FontFile2`.
  The subset keeps every table of the font; only `glyf` and `loca` are rebuilt, with the outlines of
  glyphs the document does not show removed (glyph IDs, `cmap`, widths and hinting stay). The
  `head` checksum adjustment and table checksums are recomputed. The subset tag is six letters
  from a hash of the font name and the kept glyph IDs. Each Go font has a glyph for every
  WinAnsi character, so the Euro sign is now shown from the font (it was spelt "EUR"). Characters
  outside WinAnsiEncoding are still written `[U+XXXX]` (ADR-0011); the Go fonts also cover Greek
  and Cyrillic, which a composite (Type 0) font with a `ToUnicode` map could show later.
- **StemV.** ISO 32000-1 Table 122 requires `/StemV`; TrueType does not record it. It is measured
  as the bounding-box width of the glyph `|` (one vertical stem in these fonts): 77, 107 and 72.
  Readers use it only to synthesise a substitute, which an embedded font never needs.

### Colour: an sRGB output intent
The report colours stay DeviceRGB, with a PDF/A output intent (`/S /GTS_PDFA1`,
`/OutputConditionIdentifier (sRGB IEC61966-2.1)`) whose destination profile is the ICC's
**sRGB2014.icc**, embedded unchanged: ICC v2, device class `mntr` (display), 3,024 bytes, SHA-256
`384b832d…815c6e0a`, from https://registry.color.org/rgb-registry/profiles/sRGB2014.icc (linked from
https://registry.color.org/rgb-registry/srgbprofiles, downloaded 2026-12-16). Its copyright tag
reads "Copyright International Color Consortium, 2015", and the ICC profile library says
(https://registry.color.org/profile-library/, "Licensing", accessed 2026-12-16): "Where ICC is the
copyright owner, the following license terms apply: 'This profile is made available by the
International Color Consortium, and may be copied, distributed, embedded, made, used, and sold
without restriction. Altered versions of this profile shall have the original identification and
copyright information removed and shall not be misrepresented as the original profile.'" The
`sRGB_v4_ICC_preference.icc` profile from the same page was not used: it is of class `colorspace`,
and the page itself notes that "some applications fail to recognize colorspace class profiles".
That an output intent profile must be of output or display class is **UNVERIFIED** against
ISO 19005-2; the display-class profile passes veraPDF.

### Metadata: XMP
An unfiltered `/Type /Metadata /Subtype /XML` stream referenced from the catalog holds an XMP
packet with `pdfaid:part` 2 and `pdfaid:conformance` B, `dc:format`, and for each Info entry its XMP
counterpart with the same value: `/Title`–`dc:title`, `/Subject`–`dc:description`,
`/Creator`–`xmp:CreatorTool`, `/Producer`–`pdf:Producer`, `/CreationDate`–`xmp:CreateDate`
(the same instant, `+00:00`). No `xmpMM:DocumentID` or other random value. The packet is ASCII
(XML character references) with an empty `begin` attribute, which XMP reads as UTF-8. Control
characters XML cannot carry are dropped from both Info and XMP values, so they stay equal.

### File structure
Header `%PDF-1.7`; the binary comment line as before; stream `/Length` excludes the EOL before
`endstream` (6.1.7.1). Font programs and the ICC profile are binary, so they are written with the
`ASCII85Decode` filter: the file stays ASCII (as ADR-0011 chose), and, unlike Flate, the encoded
bytes depend only on the data, never on a compressor's version. Producer is now
`EvidenceMesh internal/report/pdf v2`.

### Determinism
Nothing new depends on the clock or on randomness: the subset depends only on the characters
shown, the tag on the subset, the XMP on the report data. A test pins the SHA-256 of a sample
document, and the CI job `fixture-golden` runs it on Linux amd64, Linux 386, macOS arm64 and
Windows amd64. To make that hold on arm64, products in the layout are wrapped in explicit
`float64()` conversions: the Go specification allows fusing `x*y+z` into one rounding, the arm64
compiler did so at nine places (found with `go tool objdump`), and "an explicit floating-point type
conversion rounds to the precision of the target type, preventing fusion". An arm64 build of the
package now has no `FMADD`/`FMSUB` instruction; the 386 build gives the same golden hash.

### Validation: veraPDF in CI
`scripts/verapdf.sh` installs **veraPDF 1.30.4** (greenfield installer,
https://software.verapdf.org/releases/1.30/verapdf-greenfield-1.30.4-installer.zip, listed on
2026-11-09), pinned by SHA-256 `04415ef3…3eadcc23` and checked against its OpenPGP signature
(`.asc`) with the veraPDF key committed in `tools/verapdf/verapdf-signing-key.asc` (from
https://software.verapdf.org/keys/KEY; fingerprint `13DD 102B 4DD6 9354 D12D E5A8 3184 8632 78B1
7FE7`, as published on https://docs.verapdf.org/install/; both accessed 2026-12-16; the key
expires 2027-07-20). It validates with `--flavour 2b` and fails unless every file passes. The CI
job `pdfa` runs it on the demo's run, period and weekly PDFs and on the seven report test renders
(`EM_PDF_OUT`). `TestExternalTools` also runs veraPDF when it is on `PATH`.

**Run here on 2026-12-16** (OpenJDK 21): the signature verified ("Good signature" from key
`13DD…7FE7`), and all ten files passed the PDF/A-2b profile: the demo's `drift-report.pdf`,
`period2.report.pdf` and `weekly-2026-W51.pdf`, and the test renders `run`, `period`,
`period-gaps`, `weekly`, `weekly-empty`, `weekly-next` and `weekly-unicode`.

## Consequences
- The reports may be described as **PDF/A-2b, checked with veraPDF**. That is a statement about the
  file format (archival suitability), not about the evidence; the wording rules still apply
  ("validation evidence", never "admissible").
- Files are larger: three font subsets of about 28–35 KB each (35–44 KB ASCII85-encoded) and the
  3 KB profile. In the demo: weekly report 136 KB (was 16 KB), run report 233 KB (40 KB), period
  report 344 KB (46 KB).
- Readers no longer substitute fonts: every reader draws the same glyphs.
- One new module dependency, `golang.org/x/image` (only the three font data packages are
  imported; they have no imports). `docs/legal/THIRD_PARTY_NOTICES.md` records the fonts and the
  ICC profile.
- Layout differs slightly from v1 files (Go widths instead of Helvetica widths), so a v1 PDF and a
  v2 PDF of the same report differ; the JSON and HTML are unchanged.

## Follow-ups
1. Declare level U (veraPDF 2u fails only on the declared level), after checking the [U+XXXX]
   fallback text against the 2u rules once more.
2. Unicode text beyond WinAnsi (Greek, Cyrillic) with a Type 0 font and `ToUnicode`.
3. Refresh the pinned veraPDF key before 2027-07-20, and veraPDF itself when a release changes
   the PDF/A-2b profile.
