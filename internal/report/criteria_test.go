package report

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// The run report shows every pre-registered criterion (section C) and its met / not-met
// assessment (section E, and one line under the verdict), in HTML and PDF.
func TestRunReportShowsCriteriaAssessment(t *testing.T) {
	p := sim.DefaultProfile()
	p.ReactionsDropped = true
	dir := makePack(t, p)
	d, err := Build(dir, evidence.VerifyOptions{}, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Criteria) == 0 || len(d.Criteria) != len(d.Plan.AssertionCriteria.Criteria) {
		t.Fatalf("%d criterion rows", len(d.Criteria))
	}
	var notMet []CriterionRow
	for _, c := range d.Criteria {
		if c.Status == evidence.CriterionNotMet {
			notMet = append(notMet, c)
		}
	}
	if len(notMet) == 0 || notMet[0].ID != "AC-COMP-004" || len(notMet[0].Subjects) != notMet[0].Findings {
		t.Fatalf("not met %+v", notMet)
	}
	html, err := RenderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	pdfBytes, err := RenderPDF(d)
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{"Assessment of compliance with acceptance criteria", "Per-assertion acceptance criteria",
		"AC-COMP-004", "NOT MET", ">MET<", "FSR-G-218 §7.3.3", "100% criterion: purpose-built dataset", "check V20",
		"V20 Acceptance criteria assessed", d.CriteriaSummary} {
		if !strings.Contains(s, want) {
			t.Errorf("HTML lacks %q", want)
		}
	}
	if !strings.Contains(d.CriteriaSummary, "AC-COMP-004") || !strings.Contains(d.CriteriaSummary, "not met") {
		t.Errorf("summary %q", d.CriteriaSummary)
	}
	if len(pdfBytes) == 0 {
		t.Error("empty PDF")
	}
}

// A pack sealed before criteria existed: the report says explicitly that they do not apply.
func TestRunReportWithoutCriteria(t *testing.T) {
	dir := filepath.Join("..", "evidence", "testdata", "rulesets", "rs-1.3.0", "pack")
	d, err := Build(dir, evidence.VerifyOptions{}, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if d.Criteria != nil || d.CriteriaSummary != NoCriteriaText {
		t.Fatalf("criteria %v, summary %q", d.Criteria, d.CriteriaSummary)
	}
	html, err := RenderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), "Not applicable: this pack") {
		t.Error("HTML does not say the criteria do not apply")
	}
	if _, err := RenderPDF(d); err != nil {
		t.Fatal(err)
	}
}

// A pack with a documented listing cap (rule set rs-1.4.0, PRD FR-ENG-04): the run report lists
// the cap in its limitations section with its scope and source, and the item beyond the cap among
// the findings covered by documented limitations; the PASS stands.
func TestRunReportListsListingCap(t *testing.T) {
	dir := filepath.Join("..", "evidence", "testdata", "rulesets", "rs-1.4.0", "listing-cap", "pack")
	d, err := Build(dir, evidence.VerifyOptions{}, time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Limited) != 1 || d.Limited[0].Limitation != "sim-chat-listing-cap" {
		t.Fatalf("findings covered by limitations: %+v", d.Limited)
	}
	html, err := RenderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<td>sim-chat-listing-cap</td><td>COMP-001</td><td>chat.message, items after the first 25 of one container listing</td>",
		`<td class="mono">internal/provider/sim/server.go</td>`,
		"Findings covered by documented limitations",
	} {
		if !strings.Contains(string(html), want) {
			t.Errorf("HTML lacks %q", want)
		}
	}
	if _, err := RenderPDF(d); err != nil {
		t.Fatal(err)
	}
}
