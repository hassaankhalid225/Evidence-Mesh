# Third-party notices

Material written by others that EvidenceMesh binaries contain and that EvidenceMesh writes into its
output files. Each entry says where it came from, where it is used and the terms it carries. This is
a record, not legal advice; open points are in `OPEN_QUESTIONS.md`.

## Go fonts (Go Regular, Go Bold, Go Mono)

- **Source:** module `golang.org/x/image` v0.36.0, packages `font/gofont/goregular`,
  `font/gofont/gobold`, `font/gofont/gomono` (TrueType data as Go byte slices). Licence text from
  `font/gofont/ttfs/README` of that module, read on 2026-12-16; background:
  https://go.dev/blog/go-fonts (accessed 2026-12-16).
- **Used in:** `internal/report/pdf` (ADR-0019). Linked into every binary that renders PDF reports;
  a subset of each font is embedded in every PDF report. The subset keeps the font's `name` table,
  whose entries 0 and 13 carry the copyright notice and the licence below, so every PDF carries
  them too.
- **Modification:** in each PDF, glyph outlines the document does not show are removed (the
  `glyf` and `loca` tables are rebuilt); nothing else is changed.

The README says: "These fonts were created by the Bigelow & Holmes foundry specifically for the Go
project. See https://blog.golang.org/go-fonts for details. They are licensed under the same open
source license as the rest of the Go project's software:"

```
Copyright (c) 2016 Bigelow & Holmes Inc.. All rights reserved.

Distribution of this font is governed by the following license. If you do not
agree to this license, including the disclaimer, do not distribute or modify
this font.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

	* Redistributions of source code must retain the above copyright notice,
	  this list of conditions and the following disclaimer.

	* Redistributions in binary form must reproduce the above copyright notice,
	  this list of conditions and the following disclaimer in the documentation
	  and/or other materials provided with the distribution.

	* Neither the name of Google Inc. nor the names of its contributors may be
	  used to endorse or promote products derived from this software without
	  specific prior written permission.

DISCLAIMER: THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO,
THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

The fonts' OS/2 `fsType` is 0 (installable embedding, no restriction), checked by
`internal/report/pdf` `TestFontTables`.

## sRGB ICC profile (sRGB2014.icc)

- **Source:** https://registry.color.org/rgb-registry/profiles/sRGB2014.icc, downloaded on
  2026-12-16 from the ICC's sRGB profiles page (https://registry.color.org/rgb-registry/srgbprofiles;
  www.color.org redirects there). 3,024 bytes, SHA-256
  `384b832de3412066743b52a75ee906b6fb9fb8d9e09e936fc2c43223815c6e0a`.
- **Used in:** `internal/report/pdf/sRGB2014.icc`, embedded unchanged in every PDF report as the
  PDF/A output intent profile (ADR-0019).
- **Terms:** the profile's copyright tag reads "Copyright International Color Consortium, 2015".
  The sRGB profiles page says the v2 profile "is subject to the general licensing terms for ICC
  profiles"; those terms, on https://registry.color.org/profile-library/ ("Licensing", accessed
  2026-12-16), read: "Where ICC is the copyright owner, the following license terms apply: 'This
  profile is made available by the International Color Consortium, and may be copied, distributed,
  embedded, made, used, and sold without restriction. Altered versions of this profile shall have
  the original identification and copyright information removed and shall not be misrepresented as
  the original profile.'"
