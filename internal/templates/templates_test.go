package templates

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/report"
)

// fullInputs has every kind of fact, including third-party text with XML special characters and
// a forbidden word (allowed because it is quoted verbatim). report.LintText splits sentences at
// ". " even inside quotation marks, so the whole-document check below would misread verbatim text
// such as "A. Analyst"; the per-string Lint, which the renderers use, does not depend on that.
func fullInputs() Inputs {
	sum := func(c string) string { return strings.Repeat(c, 64) }
	run := func(id, at, verdict string) RunFacts {
		return RunFacts{RunID: id, PlanID: "plan_" + id[4:], Stream: "sim/chat/sim-chat-core/sim-list-all", Provider: "sim", EvidenceType: "chat",
			Fixture: "sim-chat-core@1.0.0", Recipe: "sim-list-all", RuleSet: "rs-1.0.0", Verdict: verdict, Findings: 1, FindingRules: []string{"COMP-004"},
			Limitations: []string{"LIM-SIM-001"}, PlanTime: at, ManifestTime: at, ManifestSHA256: sum("a"), FingerprintSHA256: sum("b"),
			TrustWarnings: []string{`V01 "Publisher key"`, `V17 "Signing key valid at signing time (key history)"`}}
	}
	return Inputs{
		Runs: []RunFacts{run("run_00000000000000000000000000000002", "2026-12-01T10:00:00Z", "FAIL"),
			run("run_00000000000000000000000000000001", "2026-12-01T09:00:00Z", "PASS")},
		Period: &PeriodFacts{BundleID: "bundle_0123", From: "2026-11-01T00:00:00Z", To: "2026-12-01T00:00:00Z",
			Streams: []string{"sim/chat/sim-chat-core/sim-list-all"}, Runs: 4, Pass: 2, Fail: 2, GapSlots: 1, DriftEvents: 3, OpenIssues: 0,
			IndexSHA256: sum("c"), LedgerHead: sum("d"), SealedAt: "2026-12-02T00:00:00Z"},
		Issue: &IssueFacts{Stream: "sim/chat/sim-chat-core/sim-list-all", Signature: "COMP-004|general|m-reacted|r-thumbs|", Rule: "COMP-004",
			RuleName: "Missing child", Class: "completeness", Severity: "critical", Category: "incompleteness", Status: "confirmed",
			Source: "drift ledger, 3 entries", Events: []EventFacts{
				{At: "2026-12-01T10:00:00Z", From: "none", To: "suspected", RunID: "run_00000000000000000000000000000002", ManifestSHA256: sum("a")},
				{At: "2026-12-01T11:00:00Z", From: "suspected", To: "confirmed", RunID: "run_00000000000000000000000000000003", ConfigChanged: []string{"collector"}},
			}},
		Changes: []ChangeFacts{{ID: "c1", Source: "sim-notes", Providers: []string{"sim"}, Kind: "feed",
			Title: `Reactions <b> & "validated" schema`, Link: "https://example.test/1?a=1&b=2", ObservedAt: "2026-12-01T08:00:00Z",
			Candidate: []string{`mentions "deprecated"`}}},
		Links: []LinkFacts{{ChangeID: "c1", Type: "candidate", Linker: "Ann Analyst", Rationale: "Same provider, same day; certified by nobody.", At: "2026-12-01T12:00:00Z"}},
	}
}

func allDocs() map[string][]*Document {
	return map[string][]*Document{"empty": Build(Inputs{}), "full": Build(fullInputs())}
}

func TestTemplatesPassValidationAndWordingRules(t *testing.T) {
	for name, docs := range allDocs() {
		if len(docs) != 4 {
			t.Fatalf("%s: %d templates", name, len(docs))
		}
		for _, d := range docs {
			if err := Validate(d); err != nil {
				t.Errorf("%s/%s: %v", name, d.ID, err)
			}
			if ps := Lint(d); len(ps) > 0 {
				t.Errorf("%s/%s: %+v", name, d.ID, ps)
			}
			md, err := RenderMarkdown(d)
			if err != nil {
				t.Fatalf("%s/%s: %v", name, d.ID, err)
			}
			// The whole rendered text, as a reader sees it, passes both lints.
			if v := report.LintText(string(md)); len(v) > 0 {
				t.Errorf("%s/%s: report.LintText: %+v", name, d.ID, v)
			}
			if v := LintValidity(string(md)); len(v) > 0 {
				t.Errorf("%s/%s: LintValidity: %+v", name, d.ID, v)
			}
			if !strings.Contains(string(md), "**"+Notice+"**") || !strings.Contains(string(md), `"`+ThirdPartyQuote.Text+`"`) {
				t.Errorf("%s/%s: notice or FSR-G-218 §8.2.1 quotation missing", name, d.ID)
			}
		}
	}
}

// TestNoPrefilledConclusionFields is the FR-EVD-10 acceptance test: no template has a pre-filled
// assessment, conclusion, decision or authorisation field. It checks the model structurally and
// the rendered Markdown independently.
func TestNoPrefilledConclusionFields(t *testing.T) {
	for name, docs := range allDocs() {
		for _, d := range docs {
			kinds := map[Kind]int{}
			for _, s := range d.Sections {
				kinds[s.Kind]++
				entries := 0
				for _, b := range s.Blocks {
					switch b := b.(type) {
					case Fields:
						for _, f := range b.Rows {
							if f.Origin == Entry {
								entries++
								if f.Value != "" {
									t.Errorf("%s/%s/%s: customer field %q pre-filled with %q", name, d.ID, s.Heading, f.Label, f.Value)
								}
							}
							if s.Kind.Restricted() && f.Origin != Entry {
								t.Errorf("%s/%s/%s: %s field %q in a %s section", name, d.ID, s.Heading, f.Origin, f.Label, s.Kind)
							}
						}
					case Table:
						for j, c := range b.Columns {
							if c.Origin == Entry {
								entries++
							}
							if s.Kind.Restricted() && c.Origin == Fact {
								t.Errorf("%s/%s/%s: fact column %q", name, d.ID, s.Heading, c.Header)
							}
							for _, r := range b.Rows {
								if c.Origin == Entry && r.Cells[j] != "" && (!r.Example || s.Kind != KindEntry) {
									t.Errorf("%s/%s/%s: customer cell pre-filled with %q", name, d.ID, s.Heading, r.Cells[j])
								}
							}
						}
					}
				}
				if s.Kind.Restricted() && entries == 0 {
					t.Errorf("%s/%s/%s: restricted section without customer fields", name, d.ID, s.Heading)
				}
			}
			if kinds[KindAuthorisation] == 0 || kinds[KindFacts] == 0 {
				t.Errorf("%s/%s: needs a facts section and an authorisation section, has %v", name, d.ID, kinds)
			}
			md, err := RenderMarkdown(d)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range d.Sections {
				if s.Kind.Restricted() {
					checkRenderedEmpty(t, name+"/"+d.ID, string(md), s.Heading)
				}
			}
		}
	}
}

// checkRenderedEmpty asserts that in the rendered section every table row has text only in its
// first (label or check) cell.
func checkRenderedEmpty(t *testing.T, where, md, heading string) {
	t.Helper()
	_, rest, ok := strings.Cut(md, "## "+mdText(heading)+"\n")
	if !ok {
		t.Fatalf("%s: section %q not rendered", where, heading)
	}
	body, _, _ := strings.Cut(rest, "\n## ")
	rows := 0
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "| ---") || strings.HasPrefix(line, "|---") {
			continue
		}
		cells := strings.Split(strings.ReplaceAll(line, `\|`, "\x00"), "|")
		cells = cells[1 : len(cells)-1]
		if strings.Contains(cells[0], "Field") || strings.Contains(cells[0], "Check") {
			continue // header row
		}
		rows++
		for _, c := range cells[1:] {
			if strings.TrimSpace(c) != "" {
				t.Errorf("%s: %s: rendered entry cell has text %q", where, heading, c)
			}
		}
	}
	if rows == 0 {
		t.Errorf("%s: %s: no rows rendered", where, heading)
	}
}

func section(d *Document, k Kind) *Section {
	for i := range d.Sections {
		if d.Sections[i].Kind == k {
			return &d.Sections[i]
		}
	}
	return nil
}

func TestValidateRefusesPrefilledFields(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(d *Document)
		prefill  bool
		template func(Inputs) *Document
	}{
		{"conclusion field with text", func(d *Document) {
			s := section(d, KindConclusion)
			f := s.Blocks[0].(Fields)
			f.Rows[0].Value = "No weaknesses found."
			s.Blocks[0] = f
		}, true, Statement},
		{"decision field with text", func(d *Document) {
			s := section(d, KindDecision)
			f := s.Blocks[0].(Fields)
			f.Rows[0].Value = "No potential to influence the results."
			s.Blocks[0] = f
		}, true, Impact},
		{"fact in a decision section", func(d *Document) {
			s := section(d, KindDecision)
			s.Blocks = append(s.Blocks, Fields{[]Field{fact("Recommendation", "Continue to use the method.")}})
		}, true, Impact},
		{"fact column in an assessment section", func(d *Document) {
			s := section(d, KindAssessment)
			s.Blocks = append(s.Blocks, Table{Columns: []Column{{"Result", Fact, 1}}, Rows: []Row{{Cells: []string{"met"}}}})
		}, true, Attestation},
		{"example row in an authorisation section", func(d *Document) {
			s := section(d, KindAuthorisation)
			s.Blocks = append(s.Blocks, Table{Columns: []Column{{"Name", Entry, 1}}, Rows: []Row{{Example: true, Cells: []string{ExamplePrefix + " J. Smith"}}}})
		}, true, Requirements},
		{"signature pre-filled", func(d *Document) {
			s := section(d, KindAuthorisation)
			f := s.Blocks[len(s.Blocks)-1].(Fields)
			f.Rows[1].Value = "/signed/"
			s.Blocks[len(s.Blocks)-1] = f
		}, true, Attestation},
		{"guide check answered", func(d *Document) {
			s := section(d, KindAssessment)
			tb := s.Blocks[1].(Table)
			tb.Rows[0].Cells[1] = "yes"
			s.Blocks[1] = tb
		}, true, Attestation},
		{"customer entry outside a restricted section", func(d *Document) {
			s := section(d, KindEntry)
			f := s.Blocks[0].(Fields)
			f.Rows[0].Value = "ACME Forensics"
			s.Blocks[0] = f
		}, true, Impact},
		{"requirement row not marked as an example", func(d *Document) {
			for i := range d.Sections {
				for j, b := range d.Sections[i].Blocks {
					if tb, ok := b.(Table); ok && d.Sections[i].Kind == KindEntry && len(tb.Rows) > 3 {
						tb.Rows[3].Cells[1] = "The collection returns everything."
						d.Sections[i].Blocks[j] = tb
					}
				}
			}
		}, true, Requirements},
		{"example row without the EXAMPLE marker", func(d *Document) {
			for i := range d.Sections {
				for j, b := range d.Sections[i].Blocks {
					if tb, ok := b.(Table); ok && tb.Rows[0].Example {
						tb.Rows[0].Cells[0] = "R1"
						d.Sections[i].Blocks[j] = tb
					}
				}
			}
		}, false, Requirements},
		{"notice changed", func(d *Document) { d.Notice = "Draft." }, false, Statement},
		{"FSR-G-218 quotation removed", func(d *Document) { d.ThirdParty = Quote{} }, false, Statement},
		{"fact without a value", func(d *Document) {
			s := section(d, KindFacts)
			s.Blocks = append(s.Blocks, Fields{[]Field{{Label: "Run ID", Origin: Fact}}})
		}, false, Statement},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := c.template(fullInputs())
			c.mutate(d)
			err := Validate(d)
			if err == nil {
				t.Fatal("accepted")
			}
			if errors.Is(err, ErrPrefilled) != c.prefill {
				t.Errorf("ErrPrefilled = %v, want %v: %v", errors.Is(err, ErrPrefilled), c.prefill, err)
			}
			if _, err := RenderDOCX(d); err == nil {
				t.Error("RenderDOCX rendered an invalid template")
			}
			if _, err := RenderMarkdown(d); err == nil {
				t.Error("RenderMarkdown rendered an invalid template")
			}
		})
	}
}

func TestLintValidity(t *testing.T) {
	bad := []string{
		"The method is valid.",
		"This collection method is fit for purpose.",
		"Results show the tool is reliable and accurate.",
		"The method meets the requirements of the unit.",
		"The approved method may be used.",
		"Validity of the method: confirmed.",
	}
	for _, s := range bad {
		if len(LintValidity(s)) == 0 {
			t.Errorf("not flagged: %q", s)
		}
	}
	good := []string{
		"EvidenceMesh does not state that any method is valid or fit for purpose.",
		`FSR-G-218 says "A statement from a third party that the method is valid is not an acceptable alternative".`,
		"Validation and verification are the unit's own work.",
		"The collection was invalidated.", // a different word
		"Record the `valid` flag.",
	}
	for _, s := range good {
		if v := LintValidity(s); len(v) > 0 {
			t.Errorf("flagged %q: %+v", s, v)
		}
	}
}

func TestLintCatchesAuthoredValidityLanguage(t *testing.T) {
	cases := map[string]func(d *Document){
		"guidance": func(d *Document) {
			d.Sections[0].Blocks = append(d.Sections[0].Blocks, Para{"The data shows the method is fit for purpose."})
		},
		"hint with a forbidden term": func(d *Document) {
			s := section(d, KindConclusion)
			f := s.Blocks[0].(Fields)
			f.Rows[0].Hint = "The method was validated by EvidenceMesh."
			s.Blocks[0] = f
		},
		"non-verbatim fact": func(d *Document) {
			s := section(d, KindFacts)
			s.Blocks = append(s.Blocks, Fields{[]Field{fact("Summary", "The method is valid for this stream.")}})
		},
		"example row": func(d *Document) {
			for i := range d.Sections {
				for j, b := range d.Sections[i].Blocks {
					if tb, ok := b.(Table); ok && len(tb.Rows) > 0 && tb.Rows[0].Example {
						tb.Rows[0].Cells[3] = "Guaranteed complete."
						d.Sections[i].Blocks[j] = tb
					}
				}
			}
		},
	}
	for name, mutate := range cases {
		d := Requirements(fullInputs())
		if name != "example row" {
			d = Statement(fullInputs())
		}
		mutate(d)
		if len(Lint(d)) == 0 {
			t.Errorf("%s: not flagged", name)
		}
		if _, err := RenderDOCX(d); err == nil {
			t.Errorf("%s: rendered", name)
		}
	}
	// Quotations of standards and verbatim third-party facts are not EvidenceMesh-authored.
	d := Statement(fullInputs())
	s := section(d, KindFacts)
	s.Blocks = append(s.Blocks, Quote{"Methods are validated to a specific configuration", "FSR Code of Practice v2, 97.4.10"},
		Fields{[]Field{verbatim("Title (as published)", "Endpoint validated and fit for purpose")}})
	if ps := Lint(d); len(ps) > 0 {
		t.Errorf("quotation or verbatim fact flagged: %+v", ps)
	}
}

func TestHeadings(t *testing.T) {
	want := map[string][]string{
		IDRequirements: {"1. How to use this template", "2. Document control", "3. EvidenceMesh test streams (facts)", "4. Requirements",
			"5. Review and agreement of the requirements", "6. Sources"},
		IDStatement: {"1. How to use this template", "2. Document control", "3. Validation data supplied by EvidenceMesh (facts)",
			"4. Other data reviewed", "5. Summary of the work", "6. Strengths", "7. Weaknesses", "8. Limitations",
			"9. Caveats and conditions of use", "10. Statement and decision by the unit", "11. Authorisation", "12. Sources"},
		IDImpact: {"1. How to use this template", "2. Document control", "3. The change: facts recorded by EvidenceMesh",
			"4. Provider change entries (facts from the change watcher)", "5. Description of the change", "6. Risk assessment",
			"7. Decision", "8. Authorisation", "9. Sources"},
		IDAttestation: {"1. How to use this template", "2. Document control", "3. Reviewer", "4. EvidenceMesh packs in the record (facts)",
			"5. Other material reviewed", "6. Checks performed", "7. Findings of the review", "8. Attestation", "9. Sources"},
	}
	for _, d := range Build(fullInputs()) {
		var got []string
		for _, s := range d.Sections {
			got = append(got, s.Heading)
		}
		if !reflect.DeepEqual(got, want[d.ID]) {
			t.Errorf("%s headings:\n got %q\nwant %q", d.ID, got, want[d.ID])
		}
		md, _ := RenderMarkdown(d)
		for _, h := range want[d.ID] {
			if !strings.Contains(string(md), "\n## "+mdText(h)+"\n") {
				t.Errorf("%s: heading %q not rendered", d.ID, h)
			}
		}
	}
}

func TestFactsArePrefilled(t *testing.T) {
	in := fullInputs()
	files, _, err := Render(in)
	if err != nil {
		t.Fatal(err)
	}
	md := map[string]string{}
	for _, f := range files {
		md[f.Name] = string(f.Data)
	}
	impact := md[IDImpact+".md"]
	for _, s := range []string{
		"sim/chat/sim-chat-core/sim-list-all", `COMP-004\|general\|m-reacted\|r-thumbs\|`, "COMP-004 Missing child",
		"completeness, critical, incompleteness", "| confirmed |", "run\\_00000000000000000000000000000003", "collector",
		"none recorded", "bundle\\_0123", "Change entry c1", `"Reactions &lt;b&gt; & 'validated' schema"`, `"Ann Analyst"`,
		"2026-12-01T10:00:00Z: none to suspected in run",
	} {
		if !strings.Contains(impact, s) {
			t.Errorf("impact assessment lacks %q", s)
		}
	}
	stmt := md[IDStatement+".md"]
	for _, s := range []string{"bundle\\_0123", "4: 2 PASS, 0 WARN, 2 FAIL, 0 INCONCLUSIVE", "LIM-SIM-001", "1 (rules: COMP-004)",
		`V17 "Signing key valid at signing time (key history)"`, "Check it again with independently obtained keys"} {
		if !strings.Contains(stmt, s) {
			t.Errorf("statement lacks %q", s)
		}
	}
	// Runs are listed in time order whatever order they were given in.
	if strings.Index(stmt, "Run pack run\\_00000000000000000000000000000001") > strings.Index(stmt, "Run pack run\\_00000000000000000000000000000002") {
		t.Error("runs not in time order")
	}
	// Without input, facts say so instead of being empty.
	files, _, err = Render(Inputs{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Format == "md" && !strings.Contains(string(f.Data), notSupplied) {
			t.Errorf("%s: no %q", f.Name, notSupplied)
		}
	}
}

func TestRenderIsDeterministic(t *testing.T) {
	a, ia, err := Render(fullInputs())
	if err != nil {
		t.Fatal(err)
	}
	in := fullInputs()
	in.Runs[0], in.Runs[1] = in.Runs[1], in.Runs[0]
	b, ib, err := Render(in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ia, ib) || len(a) != len(b) || len(a) != 9 {
		t.Fatalf("index differs or wrong file count: %d %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Name != b[i].Name || !bytes.Equal(a[i].Data, b[i].Data) {
			t.Errorf("%s differs between runs", a[i].Name)
		}
	}
	// The index pins each file by SHA-256.
	var idx Index
	if err := json.Unmarshal(a[len(a)-1].Data, &idx); err != nil || a[len(a)-1].Name != IndexFileName {
		t.Fatalf("index: %v", err)
	}
	for i, f := range idx.Files {
		s := sha256.Sum256(a[i].Data)
		if f.Name != a[i].Name || f.SHA256 != hex.EncodeToString(s[:]) || f.Bytes != len(a[i].Data) {
			t.Errorf("index entry %+v does not match %s", f, a[i].Name)
		}
	}
}

// xmlText parses an XML part fully and returns the text of its w:t elements, one string per
// paragraph.
func xmlText(t *testing.T, name string, b []byte) []string {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(b))
	var paras []string
	var cur strings.Builder
	inT := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("%s: not well-formed XML: %v", name, err)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			inT = tok.Name.Local == "t"
		case xml.EndElement:
			inT = false
			if tok.Name.Local == "p" {
				paras = append(paras, cur.String())
				cur.Reset()
			}
		case xml.CharData:
			if inT {
				cur.Write(tok)
			}
		}
	}
	return paras
}

func TestDOCXStructure(t *testing.T) {
	files, _, err := Render(fullInputs())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range files {
		if f.Format != "docx" {
			continue
		}
		n++
		zr, err := zip.NewReader(bytes.NewReader(f.Data), int64(len(f.Data)))
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		var names []string
		parts := map[string][]byte{}
		for _, zf := range zr.File {
			names = append(names, zf.Name)
			if !zf.Modified.Equal(zipTime) {
				t.Errorf("%s/%s: time %v", f.Name, zf.Name, zf.Modified)
			}
			rc, err := zf.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatal(err)
			}
			parts[zf.Name] = b
			xmlText(t, f.Name+"/"+zf.Name, b) // every part is well-formed XML
		}
		if !reflect.DeepEqual(names, DOCXParts) {
			t.Errorf("%s: parts %v", f.Name, names)
		}
		for _, s := range []string{"wordprocessingml.document.main+xml", "/word/styles.xml", "/word/header1.xml", "/docProps/core.xml"} {
			if !bytes.Contains(parts["[Content_Types].xml"], []byte(s)) {
				t.Errorf("%s: content types lack %s", f.Name, s)
			}
		}
		for _, s := range []string{`w:styleId="Heading1"`, `w:styleId="Heading2"`, `w:type="table"`, `w:styleId="TemplateTable"`} {
			if !bytes.Contains(parts["word/styles.xml"], []byte(s)) {
				t.Errorf("%s: styles lack %s", f.Name, s)
			}
		}
		if bytes.Contains(parts["docProps/core.xml"], []byte("dcterms:created")) || bytes.Contains(parts["docProps/core.xml"], []byte("dcterms:modified")) {
			t.Errorf("%s: core properties carry a date", f.Name)
		}
		text := strings.Join(xmlText(t, f.Name, parts["word/document.xml"]), "\n")
		for _, s := range []string{Notice, `"` + ThirdPartyQuote.Text + `"`, ThirdPartyQuote.Cite, "1. How to use this template"} {
			if !strings.Contains(text, s) {
				t.Errorf("%s: document text lacks %q", f.Name, s)
			}
		}
		if f.Name == IDImpact+".docx" && !strings.Contains(text, `"Reactions <b> & 'validated' schema"`) {
			t.Errorf("%s: escaped third-party text not round-tripped", f.Name)
		}
		if h := strings.Join(xmlText(t, f.Name, parts["word/header1.xml"]), ""); !strings.HasPrefix(h, HeaderNotice) {
			t.Errorf("%s: header %q", f.Name, h)
		}
	}
	if n != 4 {
		t.Errorf("%d DOCX files", n)
	}
}

func TestWriteRefusesOverwrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	idx, err := Write(dir, fullInputs())
	if err != nil || len(idx.Files) != 8 {
		t.Fatalf("write: %v", err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, IDImpact+".md")) // #nosec G304 -- test temp dir
	if err := os.WriteFile(filepath.Join(dir, IDImpact+".md"), []byte("completed by the customer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(dir, Inputs{}); !errors.Is(err, ErrExists) {
		t.Fatalf("overwrite: %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, IDImpact+".md")) // #nosec G304 -- test temp dir
	if string(after) != "completed by the customer" || len(before) == 0 {
		t.Error("a completed template was overwritten")
	}
}

// convertTool converts each sample DOCX with an external tool, if installed, and checks that the
// notice and the headings survive. It is skipped when the tool is absent: such tools are used to
// check the output, never at run time.
func convertTool(t *testing.T, tool string, convert func(ctx context.Context, in, dir string) (string, error)) {
	t.Helper()
	if _, err := exec.LookPath(tool); err != nil {
		t.Skipf("%s not installed", tool)
	}
	dir := t.TempDir()
	if _, err := Write(dir, fullInputs()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{IDRequirements, IDStatement, IDImpact, IDAttestation} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		s, err := convert(ctx, filepath.Join(dir, id+".docx"), dir)
		cancel()
		if err != nil {
			t.Fatalf("%s %s: %v", tool, id, err)
		}
		s = strings.Join(strings.Fields(s), " ")
		if !strings.Contains(s, Notice) || !strings.Contains(s, "1. How to use this template") || !strings.Contains(s, "Sources") {
			t.Errorf("%s %s: converted text lacks the notice or headings:\n%.600s", tool, id, s)
		}
	}
}

func TestDOCXOpensInPandoc(t *testing.T) {
	convertTool(t, "pandoc", func(ctx context.Context, in, _ string) (string, error) {
		b, err := exec.CommandContext(ctx, "pandoc", "-f", "docx", "-t", "plain", "--wrap=none", in).Output() // #nosec G204 -- test paths
		return string(b), err
	})
}

func TestDOCXOpensInLibreOffice(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	profile := t.TempDir()
	convertTool(t, "soffice", func(ctx context.Context, in, dir string) (string, error) {
		out := filepath.Join(dir, "txt")
		if b, err := exec.CommandContext(ctx, "soffice", "-env:UserInstallation=file://"+profile, "--headless", // #nosec G204 -- test paths
			"--convert-to", "txt:Text (encoded):UTF8", "--outdir", out, in).CombinedOutput(); err != nil {
			return string(b), err
		}
		b, err := os.ReadFile(filepath.Join(out, strings.TrimSuffix(filepath.Base(in), ".docx")+".txt")) // #nosec G304 -- test temp dir
		return string(b), err
	})
}

// The user guide follows the wording rules it describes.
func TestUserGuideFollowsWordingRules(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "user-guide", "TEMPLATES.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range report.LintText(string(b)) {
		t.Errorf("forbidden term %q in: %s", v.Term, v.Sentence)
	}
	if !strings.Contains(strings.Join(strings.Fields(strings.ReplaceAll(string(b), "\n>", "\n")), " "), Notice) {
		t.Error("the guide does not show the notice")
	}
}
