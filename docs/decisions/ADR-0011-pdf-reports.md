# ADR-0011 — PDF reports: a small deterministic PDF writer in the repository

- **Status:** Accepted (delegated, see ADR-0000; not a GATE: the brief's GATEs are the phase
  gates 0–2, so there is no GATE-LOG entry). Implemented: `internal/report/pdf` (writer, layout,
  structural check, text extraction), `report.RenderPDF`, `report.RenderPeriodPDF`,
  `report.RenderWeeklyPDF`, `emctl report --pdf`, `emctl weekly` (always writes the PDF).
  The section "PDF/A: not claimed" below is superseded by ADR-0019 (PDF/A-2b, checked with
  veraPDF in CI).
- **Date:** 2026-12-16
- **Requirements:** PRD F-EVD-05 ("Validation Evidence Pack generator (HTML/PDF + JSON) with
  clause tags"), F-ALR-04 / FR-ALR-04 ("Weekly Drift Report (PDF + JSON)"), FR-EVD-06 (clause tags
  "in a margin column" of the HTML/PDF), FR-EVD-12 (wording lint); ground rule 5 (deterministic
  output) and ground rule 7 (security first).

## Context
Only HTML reports existed (`internal/report`). The PRD asks for PDF: pilots file the report with
their method-validation records, and the weekly report is meant to arrive by email as PDF + JSON.
A PDF that is part of an evidence record should be reproducible: the same report data should give
the same bytes, so its SHA-256 can be written down and checked later.

Criteria, in priority order:
1. **Deterministic bytes:** no wall-clock dates (a `/CreationDate` only when the report data has a
   date), a file identifier derived from the content, stable ordering.
2. **Archival suitability** (PDF/A).
3. **No runtime network access and no browser** in the Go binaries.
4. **Licence cleanliness**, in particular of any embedded font.
5. Maintenance burden and code size.

## Options
Library facts below were read from primary sources on 2026-12-15: `https://proxy.golang.org/<module>/@latest`
(latest version and its publication time), `https://pkg.go.dev/v1/package/<module>?licenses=true`
(licence as detected by pkg.go.dev), and the module source zip from the Go module proxy (README,
LICENSE, `go.mod`, code). GitHub itself was not reachable from this environment, so whether a
repository is *archived* on GitHub is **UNVERIFIED** unless its README says so.

| Option | Determinism (1) | PDF/A (2) | Runtime deps (3) | Licence (4) | Size / upkeep (5) |
|---|---|---|---|---|---|
| **(a) Pure-stdlib writer in the repository** | Full control: no clock, content-derived `/ID`, uncompressed streams (no dependence on a compressor's output across Go versions) | Not now (fonts not embedded, see below); the follow-up is ours to build | None (stdlib only) | Our code; width tables extracted from Adobe's AFM files, whose notice permits use and redistribution with or without modification (below) | About 1,650 lines for the writer, layout engine and checks, plus about 600 for the three report renderers; we maintain it |
| (b1) `github.com/go-pdf/fpdf` | Possible but opt-in: its README says reproducible files need `SetCatalogSort()` and `SetCreationDate()`; otherwise `timeOrNow` uses `time.Now()` (`fpdf.go`) | Has `SetXmpMetadata`; no PDF/A claim found in README | Library only | MIT (pkg.go.dev) | Latest v0.9.0, published 2023-09-13 (proxy): no release for over three years. Requires `gofpdi`, `barcode`, `pdf417`, `x/image`. Archive status UNVERIFIED |
| (b2) `github.com/jung-kurt/gofpdf` | As (b1), its ancestor | — | Library only | MIT (pkg.go.dev) | v1.16.2 of 2019-11-19; README badge "No Maintenance Intended". Rejected |
| (b3) `github.com/signintech/gopdf` | Creation date is optional (`pdf_info_obj.go`); `/ID [()()]` is written only with encryption (`gopdf.go`); `math/rand` seeded with the clock for encryption only (`pdf_protection.go`) | No PDF/A support found (no OutputIntent or PDF/A code) | Library only | MIT (pkg.go.dev) | Active: v0.39.1 of 2026-12-12. One dependency (`gofpdi`). About 130,000 lines in the module (including font test data) |
| (b4) `github.com/johnfercher/maroto/v2` | Built on `phpdave11/gofpdf`; requires `google/uuid` | — | Library only | MIT (pkg.go.dev) | v2.4.4 of 2026-10-22, but its `go.mod` needs **Go 1.26.1** (we build with 1.24) and pulls 7 direct and 11 indirect modules. Rejected |
| (b5) `github.com/unidoc/unipdf/v3` | — | Advertises PDF/A | Library only | **Commercial EULA; needs a licence key** (README, LICENSE.md); pkg.go.dev marks it not redistributable | Rejected on licence |
| (c) Headless Chromium "print to PDF" | **Fails**: tested here on 2026-12-15 with Chromium 158 through Playwright. The same page printed twice, 1.5 s apart, gave files of equal length that differ in 4 bytes: `/CreationDate` and `/ModDate` carry the wall-clock time (`Producer (Skia/PDF m158)`) | No PDF/A output | **Needs a browser binary** in production | Embeds subsets of whatever fonts the host has, so the licence depends on the machine | Large external runtime; updates outside our control |

`github.com/pdfcpu/pdfcpu` (Apache-2.0, v0.16.4 of 2026-10-27) processes existing PDFs (validate,
merge, stamp); it has no text layout engine, so it is not an option for writing reports.

## Decision
**(a): a small deterministic writer in `internal/report/pdf`, standard library only.**

- **Format.** PDF 1.4 header; one cross-reference table; uncompressed content streams; objects in
  a fixed order (catalog, page tree, three fonts, Info, then page/content pairs). The file stays
  ASCII after the binary-marker comment line: string bytes outside printable ASCII are written as
  octal escapes. Literal strings escape `(`, `)` and `\` (ISO 32000-1 §7.3.4.2). Info values that are
  not printable ASCII are written as UTF-16BE with a byte order mark, in hex.
- **Determinism.** No clock and no randomness in the package. `/CreationDate` is written only when
  the caller passes a time from the report data: the run and period reports pass their "Date of
  report"; the weekly report has none, so its PDF has no date. No `/ModDate`. The trailer `/ID` is
  the first 16 bytes of the SHA-256 of everything before the cross-reference table, used for both
  halves. ISO 32000-1 §14.4 says the identifier "should" be computed with a message digest over
  values including the current time, and its NOTE says "the calculation of the file identifier need
  not be reproducible; all that matters is that the identifier is likely to be unique"; a content
  hash meets that. `emctl report --pdf` prints the PDF's SHA-256.
- **Fonts and text.** The standard 14 fonts Helvetica, Helvetica-Bold and Courier, not embedded,
  with `/Encoding /WinAnsiEncoding` (ISO 32000-1 §9.6.2.2 says these fonts "or their font metrics
  and suitable substitution fonts, shall be available to the conforming reader"). Characters are
  mapped to WinAnsiEncoding using the WIN column of ISO 32000-1 Annex D.2. Characters outside it
  get an explicit ASCII spelling where the reports use them (`→` is written `->`, `≥` `>=`, `€`
  `EUR`, non-breaking and thin spaces become spaces); any other character is written `[U+XXXX]`,
  so nothing is dropped or replaced by a look-alike. When the data needed a `[U+XXXX]`, the report
  ends with a rendering note saying so and pointing to the JSON/HTML for the original text.
  The Euro sign is not in the 1997 AFM files below, so it is not used from the font.
- **Metrics.** Word wrap needs glyph widths. `internal/report/pdf/metrics.go` holds the advance
  widths of the WinAnsi glyphs, extracted from `Helvetica.afm` and `Helvetica-Bold.afm` of "Adobe
  Core 35 AFM Files with 314 Glyph Entries" (CTAN `fonts/adobe/afm/Adobe-Core35_AFMs-314.tar.gz`,
  SHA-256 `6e6c5306…bf030b`, from `https://mirrors.ctan.org/fonts/adobe/afm/`, accessed
  2026-12-15). Their ReadMe says the files "may be used, copied, and distributed for any purpose and
  without charge, with or without modification, provided that all copyright notices are retained;
  that the AFM files are not distributed without this file; that all modifications ... are
  prominently noted in the modified file(s); and that this paragraph is not modified." We do not
  distribute the AFM files; `metrics.go` keeps the copyright notice and that paragraph verbatim and
  states that it is a modification (widths only). Courier needs no table: every glyph is 600 units.
  No font program is embedded, so no font-embedding licence is needed for v1.
- **Layout.** A4 (595.28 × 841.89 pt) with margins; title, sub-title, section headings, paragraphs
  with word wrap (long identifiers break after `/ - _ . :` where possible, otherwise between
  characters), lists, notice/warning/to-do boxes, figure boxes, a status badge, key-value lists,
  and tables whose header row repeats after a page break (a row taller than a page is split across
  pages). Column widths are shared in proportion, but never narrower than the longest word in a
  proportional font. Every page has a running header, "Page N of M" and a footer with the report's
  scope note. **Clause tags** are drawn in a right-hand margin column next to their section and
  repeated as "CLAUSE MAP (CONT.)" on every page the section spans (FR-EVD-06).
- **Content.** The three PDFs carry the same wording, scope and limitation statements, clause maps
  and tables as the HTML templates. The HTML verdict bar of the period report becomes text
  ("33% pass, 67% fail"); in the weekly report, an "own configuration changed" note that the HTML
  shows as a row spanning the table is listed under the table.
- **Checks built in.** Like the HTML, a PDF whose text fails `LintText` is refused (FR-EVD-12).
  `pdf.Validate` (header, every xref entry 20 bytes and pointing to `N 0 obj`, stream lengths,
  trailer `/Size`, `/Root` to a catalog, `/Info`, a two-part `/ID`, the page tree) runs on every
  file before it is returned. `pdf.ExtractText` reads the text back for tests.
- **Output.** `emctl weekly` (and `emctl schedule --weekly-out`) writes `weekly-<week>.pdf` after
  the `.html` and `.json`; if the PDF is missing while the JSON exists, the scheduler renders it
  from that JSON (the PDF is a function of the JSON, tested byte for byte). `emctl report --pdf`
  writes `<name>.pdf` next to the HTML. The API serves the run report and the weekly report as PDF
  (`/api/v1/runs/{runId}/report.pdf`, `/api/v1/weekly/report.pdf`, `docs/architecture/API.md`).

## PDF/A: not claimed, not feasible in this step
*Superseded by ADR-0019 (2026-12-16): the files now embed subsets of the Go fonts, carry XMP
metadata and an sRGB output intent, and pass veraPDF's PDF/A-2b profile. The text below records
the state when this ADR was written.*

PDF/A is ISO 19005; the ISO text is not freely available and was **not** read for this ADR. The
Library of Congress format descriptions (PDF/A-1 `fdd000125`, PDF/A-1b `fdd000252`, PDF/A family
`fdd000318`, `https://www.loc.gov/preservation/digital/formats/fdd/`, accessed 2026-12-15) summarise
the constraints, among them: "All fonts must be embedded and also must be legally embeddable for
unlimited, universal rendering"; "Colorspaces specified in a device-independent manner";
"Encryption is disallowed"; "Use of XMP is mandatory for basic descriptive and identifying
metadata"; and the version and conformance level are declared with the PDF/A identification schema
(`pdfaid:part`, `pdfaid:conformance`). Against that summary, our files today:

| Requirement (per LoC summary) | Status |
|---|---|
| All fonts embedded, with a licence that allows it | **Missing**: the standard 14 fonts are referenced, not embedded |
| Device-independent colour | **Missing**: we use DeviceRGB. Whether an output intent with an ICC profile is the required fix, and which profile licence applies, is **UNVERIFIED** |
| XMP metadata with `pdfaid:part` / `pdfaid:conformance` | **Missing** |
| No encryption | Met |
| No JavaScript, launch actions, audio or video | Met (none used) |
| Validation by a conformance checker | **Not done**: no validator (e.g. veraPDF) is available here |

So neither PDF/A-1b nor PDF/A-2b is claimed, and the files must not be described as PDF/A. Any
further clause-level requirement (for example on the trailer `/ID`, or on Info/XMP consistency) is
**UNVERIFIED** until checked against ISO 19005 itself.

## Consequences
- Same data, same bytes: tests render every report twice and compare; the demo renders the weekly
  PDF twice and compares with `cmp`. The PDF's SHA-256 can be recorded.
- No new module dependency, no browser, no network. Readers must supply Helvetica/Courier or
  metric-compatible substitutes (ISO 32000-1 §9.6.2.2); glyph shapes may differ slightly between
  readers, the text and layout do not.
- Text outside the WinAnsi Latin set (CJK, emoji, zero-width characters in Unicode test data) is
  shown as `[U+XXXX]`, not as the character. The JSON and HTML keep the original.
- Uncompressed streams make files larger (in the demo: a 4-page run report is 40 KB, a 4-page period
  report 46 KB, a 2-page weekly report 16 KB); acceptable.
- We own about 2,250 lines of PDF code (writer and renderers). It is covered by structural, determinism, escaping,
  page-break, extraction and lint tests, and by `qpdf --check` and `pdftotext` when they are
  installed (development tools only).

## Follow-ups
1. ~~**PDF/A-2b** (or -1b)~~: done (2026-12-16, ADR-0019). Original text: embed a font whose licence is verified from its primary source to permit
   embedding and redistribution (not chosen or verified here: no font may be embedded until it is),
   with a `ToUnicode` map so that non-Latin text can be shown; add XMP metadata with the PDF/A
   identification; resolve the colour requirement from ISO 19005 itself; validate with veraPDF in
   CI. Only then may a report say "PDF/A".
2. ~~Serve PDFs from the API~~: done (2026-12-16, `docs/architecture/API.md` "Downloads").
3. ~~Email delivery of the weekly PDF + JSON (FR-ALR-04)~~: done (2026-12-16, `WEEKLY_REPORT.md` §6).
4. Optional: link annotations for URLs (the weekly report prints the URL as text today).
