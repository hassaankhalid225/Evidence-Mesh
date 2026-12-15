package reconcile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// RULES.md must embed exactly the generated catalogue. Regenerate with `emctl rules --write`.
func TestRulesDocInSync(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "architecture", "RULES.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i, j := strings.Index(s, DocBegin), strings.Index(s, DocEnd)
	if i < 0 || j < i {
		t.Fatal("RULES.md lacks generated-table markers")
	}
	got := strings.TrimSpace(s[i+len(DocBegin) : j])
	if got != strings.TrimSpace(CatalogueMarkdown()) {
		t.Fatal("docs/architecture/RULES.md rule table is out of date; run `emctl rules --write`")
	}
}
