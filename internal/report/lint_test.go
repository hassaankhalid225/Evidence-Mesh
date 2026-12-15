package report

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLintText(t *testing.T) {
	bad := []string{
		"This method is validated.",
		"Our packs are court-approved evidence.",
		"Results are guaranteed to be ADMISSIBLE.",
		"EvidenceMesh is FSR compliant",
		"Certified by EvidenceMesh.",
	}
	for _, s := range bad {
		if len(LintText(s)) == 0 {
			t.Errorf("not flagged: %q", s)
		}
	}
	ok := []string{
		"This is not a statement that any method is validated.",
		"We make no claim that results are admissible.",
		`FSR Code 97.4.10: methods "are validated to a specific configuration".`,
		"The TSA certificate chains to a trusted root.",
		"Use `validated` only in quotes.",
		"Never say court-approved.",
	}
	for _, s := range ok {
		if v := LintText(s); len(v) != 0 {
			t.Errorf("false positive on %q: %v", s, v)
		}
	}
	// Negation must be in the same sentence and before the term.
	if len(LintText("This is not a test. The method is validated.")) != 1 {
		t.Error("negation leaked across sentences")
	}
}

func TestLintHTML(t *testing.T) {
	if len(LintHTML(`<p>Nothing here is <b>not</b></p><p>The method is <em>validated</em>.</p>`)) != 1 {
		t.Error("HTML block boundary should end a sentence")
	}
	if len(LintHTML(`<p>The method is &quot;validated&quot; per quote.</p>`)) != 0 {
		t.Error("entity-quoted term should be treated as a quotation")
	}
}

// Public documents must follow the wording rules themselves.
func TestPublicDocsFollowWordingRules(t *testing.T) {
	root := filepath.Join("..", "..")
	files := []string{"README.md", "docs/methodology/METHODOLOGY.md", "docs/methodology/VERIFYING_EVIDENCE.md"}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range LintText(string(b)) {
			t.Errorf("%s: forbidden term %q in: %s", f, v.Term, v.Sentence)
		}
	}
}
