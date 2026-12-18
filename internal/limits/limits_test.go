package limits

import (
	"os"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

func TestRegistryIsValid(t *testing.T) {
	if err := Check(); err != nil {
		t.Fatal(err)
	}
	if len(All()) == 0 {
		t.Fatal("empty registry")
	}
	for _, p := range Providers() {
		if _, err := os.Stat("../../" + p.Caveats); err != nil {
			t.Errorf("%s caveats document: %v", p.Name, err)
		}
	}
}

// The hash is pinned with the version: changing an entry without bumping Version fails here.
func TestVersionPinsContent(t *testing.T) {
	h, err := Hash()
	if err != nil {
		t.Fatal(err)
	}
	const want = "sha256:34ac8b9c54d39aa52e806e5f626e234da0b600ee82365831c81c1ec86365d279"
	if Version != "lr-1.2.0" || h != want {
		t.Fatalf("registry %s has hash %s; if the entries changed on purpose, bump Version and update this pin", Version, h)
	}
}

func TestDocumentIsGenerated(t *testing.T) {
	b, err := os.ReadFile("../../docs/methodology/LIMITATIONS.md")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i, j := strings.Index(s, DocBegin), strings.Index(s, DocEnd)
	if i < 0 || j < i {
		t.Fatal("markers missing")
	}
	md, err := Markdown()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(s[i+len(DocBegin) : j]); got != strings.TrimSpace(md) {
		t.Fatalf("docs/methodology/LIMITATIONS.md is out of date; run: emctl limitations --write docs/methodology/LIMITATIONS.md\n--- generated:\n%s", md)
	}
}

func TestEveryEntryReclassifiesItsRule(t *testing.T) {
	// The engine applies an entry by provider, rule, kind and field; each entry must name a rule
	// that can fire on items (container-only rules would need a container kind).
	for _, l := range All() {
		r, ok := reconcile.RuleByID(l.Rule)
		if !ok || r.ID != l.Rule {
			t.Errorf("%s: rule %s", l.ID, l.Rule)
		}
	}
}

func TestCheckRefusesBadEntries(t *testing.T) {
	base := Providers()
	var m Provider
	for _, p := range base {
		if p.Name == "m365" {
			m = p
		}
	}
	good := m.Limitations[0]
	for name, mut := range map[string]func(*reconcile.Limitation){
		"id prefix":     func(l *reconcile.Limitation) { l.ID = "gmail-x-y" },
		"id format":     func(l *reconcile.Limitation) { l.ID = "m365 Bad" },
		"provider":      func(l *reconcile.Limitation) { l.Provider = "slack" },
		"unknown rule":  func(l *reconcile.Limitation) { l.Rule = "NOPE-001" },
		"no kind":       func(l *reconcile.Limitation) { l.Kind = "" },
		"unknown kind":  func(l *reconcile.Limitation) { l.Kind = "mail.nothing" },
		"unknown field": func(l *reconcile.Limitation) { l.Field = "nothing" },
		"no reason":     func(l *reconcile.Limitation) { l.Reason = " " },
		"http source":   func(l *reconcile.Limitation) { l.Source = "http://learn.microsoft.com/x" },
		"our source":    func(l *reconcile.Limitation) { l.Source = "https://docs.evidencemesh.io/x" },
		// PRD FR-ENG-05: API path, access date and first-observed date are required.
		"no api path":        func(l *reconcile.Limitation) { l.APIPath = " " },
		"no access date":     func(l *reconcile.Limitation) { l.AccessDate = "" },
		"bad access date":    func(l *reconcile.Limitation) { l.AccessDate = "15 Dec 2026" },
		"no first observed":  func(l *reconcile.Limitation) { l.FirstObserved = "" },
		"bad first observed": func(l *reconcile.Limitation) { l.FirstObserved = "soon" },
	} {
		l := good
		mut(&l)
		p := m
		p.Limitations = []reconcile.Limitation{l}
		if err := check([]Provider{p}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	p := m
	p.Limitations = []reconcile.Limitation{good, good}
	if err := check([]Provider{p}); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("duplicate: %v", err)
	}
	observed := good
	observed.FirstObserved = "2026-12-01"
	p.Limitations = []reconcile.Limitation{observed}
	if err := check([]Provider{p}); err != nil {
		t.Errorf("a first-observed date refused: %v", err)
	}
	withField := good
	withField.Field = m.Catalogue[good.Kind].Fields[0].Name
	p.Limitations = []reconcile.Limitation{withField}
	if err := check([]Provider{p}); err != nil {
		t.Errorf("declared field refused: %v", err)
	}
}
