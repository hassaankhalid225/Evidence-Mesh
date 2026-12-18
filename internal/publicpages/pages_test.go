package publicpages

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"flag"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path) // #nosec G304 -- test inputs
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if want := read(t, path); !bytes.Equal(got, want) {
		t.Errorf("%s differs from the golden file (go test ./internal/publicpages -update rewrites it):\n%s", name, got)
	}
}

// sampleRegistry is a fixed registry, so the golden page does not change when the real one does.
func sampleRegistry() *Registry {
	return &Registry{
		Version: "lr-0.0.1", Hash: "sha256:" + strings.Repeat("ab", 32), Markdown: "GENERATED\n",
		Limitations: []Limitation{{Limitation: reconcile.Limitation{ID: "example-mail-archive-id", Provider: "example", Rule: "ID-001",
			Kind: "mail.message", Reason: "IDs change on archive & re-import", Source: "https://example.com/docs/ids?x=1&y=2"}, AccessDate: "2026-12-15"}},
		Caps: []model.CountCap{
			{ID: "example-list-top", Provider: "example", Kind: "mail.message", ContainerKind: "mail.folder", API: "GET /messages?$top=1000",
				Items: 1000, Behaviour: model.CapPage, Recipe: "list", Description: `"within the range of 1 and 1000"`,
				Source: "https://example.com/docs/list", AccessDate: "2026-12-15", Unverified: "Behaviour above 1000 is not documented.",
				Probe: "fixtures/probes/example/cap.yaml"},
			{ID: "sim-listing-cap", Provider: "sim", Kind: "chat.message", ContainerKind: "chat.channel", API: "GET /api/items",
				Items: 25, Behaviour: model.CapListing, Description: "Simulated silent cap.", Source: "internal/provider/sim/server.go",
				Probe: "fixtures/probes/sim/cap.yaml"},
		},
		Providers: []ProviderSummary{{Name: "example", Limitations: 1, Caveats: "docs/providers/example.md"}},
	}
}

// Golden pages from fixed inputs: the whole HTML, so any change to markup, styles or wording shows
// up in review.
func TestGoldenPages(t *testing.T) {
	m, err := Methodology(read(t, "testdata/methodology-sample.md"))
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "methodology-sample.golden.html", m.HTML)
	l, err := Limitations(read(t, "testdata/limitations-sample.md"), sampleRegistry())
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "limitations-sample.golden.html", l.HTML)
}

// The repository's own documents and the registry of this build render; the same inputs give the
// same bytes; every limitation and cap is on the page with its source link and access date.
func TestRepositoryPages(t *testing.T) {
	mdoc := read(t, filepath.Join("..", "..", MethodologySource))
	ldoc := read(t, filepath.Join("..", "..", LimitationsSource))
	reg, err := CurrentRegistry()
	if err != nil {
		t.Fatal(err)
	}
	pages, err := Build(mdoc, ldoc, reg, nil)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Build(mdoc, ldoc, reg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].File != LimitationsFile || pages[1].File != MethodologyFile {
		t.Fatalf("pages: %v", pages)
	}
	for i := range pages {
		if !bytes.Equal(pages[i].HTML, again[i].HTML) {
			t.Errorf("%s is not deterministic", pages[i].File)
		}
		checkHTML(t, pages[i].File, string(pages[i].HTML))
	}
	lim := string(pages[0].HTML)
	if len(reg.Limitations) == 0 {
		t.Fatal("the registry has no limitations: this test would prove nothing")
	}
	for _, l := range reg.Limitations {
		want := `<a href="` + l.Source + `" rel="noopener noreferrer">` + l.Source + `</a><br><span class="date">(accessed ` + l.AccessDate + `)</span>`
		if !strings.Contains(lim, `id="limitation-`+l.ID+`"`) || !strings.Contains(lim, want) {
			t.Errorf("limitation %s: no row with source link and access date", l.ID)
		}
	}
	for _, c := range reg.Caps {
		if !strings.Contains(lim, `id="cap-`+c.ID+`"`) {
			t.Errorf("cap %s missing", c.ID)
		}
		if c.AccessDate != "" && !strings.Contains(lim, `<a href="`+escapeAttr(c.Source)+`" rel="noopener noreferrer">`+escapeAttr(c.Source)+`</a> <span class="date">(accessed `+c.AccessDate+`)</span>`) {
			t.Errorf("cap %s: no source link with access date", c.ID)
		}
	}
	for _, want := range []string{reg.Version, reg.Hash, "Not covered by this registry"} {
		if !strings.Contains(lim, want) {
			t.Errorf("limitations page lacks %q", want)
		}
	}
	meth := string(pages[1].HTML)
	for _, want := range []string{"<h1>EvidenceMesh test methodology (v1)</h1>", `<a href="#5-what-a-pass-does-not-show">`, "<strong>SEED_INCOMPLETE</strong>",
		"(SHA-256 <code>" + sha256Hex(mdoc) + "</code>)"} {
		if !strings.Contains(meth, want) {
			t.Errorf("methodology page lacks %q", want)
		}
	}
}

func escapeAttr(s string) string { return strings.ReplaceAll(s, "&", "&amp;") }

// Every limitation of this build's registry has an access date: a provider added to the registry
// without DocsAccessDate fails here rather than on the public page.
func TestCurrentRegistryAccessDates(t *testing.T) {
	reg, err := CurrentRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.check(); err != nil {
		t.Fatal(err)
	}
	for _, p := range reg.Providers {
		if !isDate(docsAccessDate[p.Name]) {
			t.Errorf("provider %s has no documentation access date", p.Name)
		}
	}
}

var (
	idAttrRE = regexp.MustCompile(` id="([^"]+)"`)
	hrefRE   = regexp.MustCompile(`<a href="([^"]*)"([^>]*)>`)
	styleRE  = regexp.MustCompile(`(?s)<style>(.*?)</style>`)
	cspRE    = regexp.MustCompile(`http-equiv="Content-Security-Policy" content="([^"]*)"`)
	styleSrc = regexp.MustCompile(`^default-src 'none'; style-src 'sha256-([^']+)'; img-src 'none'; base-uri 'none'; form-action 'none'$`)
)

// checkHTML applies the structural checks every public page must pass: language, one h1, unique
// ids, in-page links that resolve, links to the other public files (pages and the published key
// history) by name, external links only https with rel=noopener noreferrer, no
// script, a CSP whose style hash matches the page's only style element, column headers with
// scope, a skip link to main.
func checkHTML(t *testing.T, name, doc string) {
	t.Helper()
	bad := func(format string, a ...any) { t.Errorf(name+": "+format, a...) }
	if !strings.HasPrefix(doc, "<!DOCTYPE html>\n<html lang=\"en\">") {
		bad("no doctype or lang")
	}
	if n := strings.Count(doc, "<h1"); n != 1 {
		bad("%d h1 elements", n)
	}
	ids := map[string]bool{}
	for _, m := range idAttrRE.FindAllStringSubmatch(doc, -1) {
		if ids[m[1]] {
			bad("duplicate id %q", m[1])
		}
		ids[m[1]] = true
	}
	for _, m := range hrefRE.FindAllStringSubmatch(doc, -1) {
		href := m[1]
		switch {
		case strings.HasPrefix(href, "#"):
			if !ids[href[1:]] {
				bad("in-page link %q has no target", href)
			}
		case href == MethodologyFile || href == LimitationsFile || href == KeysFile || href == KeyHistoryFile:
		case strings.HasPrefix(href, "https://"):
			if !strings.Contains(m[2], `rel="noopener noreferrer"`) {
				bad("external link %q without rel", href)
			}
		default:
			bad("link %q is neither in-page, a public page nor https", href)
		}
	}
	if strings.Contains(strings.ToLower(doc), "<script") || strings.Contains(doc, " on") && regexp.MustCompile(`\son[a-z]+=`).MatchString(doc) {
		bad("script or event handler")
	}
	styles := styleRE.FindAllStringSubmatch(doc, -1)
	var csp []string
	if m := cspRE.FindStringSubmatch(doc); m != nil {
		csp = styleSrc.FindStringSubmatch(html.UnescapeString(m[1]))
	}
	if len(styles) != 1 || csp == nil {
		bad("want one style element and a CSP with a style hash")
	} else if sum := sha256.Sum256([]byte(styles[0][1])); base64.StdEncoding.EncodeToString(sum[:]) != csp[1] {
		bad("CSP style hash does not match the style element")
	}
	if strings.Count(doc, "<th>") > 0 {
		bad("column header without scope")
	}
	if !strings.Contains(doc, `<a class="skip" href="#main">`) || !strings.Contains(doc, `<main id="main"`) {
		bad("no skip link to main")
	}
	if vs := wording.LintHTML(doc); len(vs) > 0 {
		bad("wording: %v", vs)
	}
}

// The golden pages pass the same structural checks.
func TestGoldenPagesStructure(t *testing.T) {
	m, err := Methodology(read(t, "testdata/methodology-sample.md"))
	if err != nil {
		t.Fatal(err)
	}
	checkHTML(t, m.File, string(m.HTML))
	l, err := Limitations(read(t, "testdata/limitations-sample.md"), sampleRegistry())
	if err != nil {
		t.Fatal(err)
	}
	checkHTML(t, l.File, string(l.HTML))
	for _, want := range []string{
		`<a href="https://example.com/docs/ids?x=1&amp;y=2" rel="noopener noreferrer">https://example.com/docs/ids?x=1&amp;y=2</a><br><span class="date">(accessed 2026-12-15)</span>`,
		`<span class="unverified">UNVERIFIED:</span> Behaviour above 1000 is not documented.`,
		`<code>internal/provider/sim/server.go</code> (a file of the EvidenceMesh repository`,
		`<a href="limitations.html" aria-current="page">Known limitations</a>`,
	} {
		if !strings.Contains(string(l.HTML), want) {
			t.Errorf("limitations page lacks %q", want)
		}
	}
}

// Negative cases: what the generator refuses.
func TestRefusals(t *testing.T) {
	lsrc := read(t, "testdata/limitations-sample.md")
	for name, mutate := range map[string]func(*Registry){
		"no access date":        func(r *Registry) { r.Limitations[0].AccessDate = "" },
		"malformed access date": func(r *Registry) { r.Limitations[0].AccessDate = "15 Dec 2026" },
		"http source":           func(r *Registry) { r.Limitations[0].Source = "http://example.com/docs" },
		"cap without date":      func(r *Registry) { r.Caps[0].AccessDate = "" },
		"repo cap with date":    func(r *Registry) { r.Caps[1].AccessDate = "2026-12-15" },
		"cap source elsewhere":  func(r *Registry) { r.Caps[1].Source = "/etc/passwd" },
		"stale document":        func(r *Registry) { r.Markdown = "OTHER\n" },
		"forbidden wording":     func(r *Registry) { r.Limitations[0].Reason = "The export is certified." },
	} {
		reg := sampleRegistry()
		mutate(reg)
		if _, err := Limitations(lsrc, reg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	var we *wording.Error
	if _, err := Methodology([]byte("# T\n\nThis method is validated by us.\n")); !errors.As(err, &we) {
		t.Errorf("forbidden wording in the methodology: %v", err)
	}
	if _, err := Methodology([]byte("# T\n\nA result is not a statement that a method is validated.\n")); err != nil {
		t.Errorf("negated term refused: %v", err)
	}
	if _, err := Limitations([]byte("# T\n\nno markers\n"), sampleRegistry()); err == nil {
		t.Error("document without markers accepted")
	}
	if _, err := Limitations([]byte("# T\n\nInline <!-- BEGIN GENERATED LIMITATIONS REGISTRY (emctl limitations) -->\nGENERATED\n<!-- END GENERATED LIMITATIONS REGISTRY --> tail\n"), sampleRegistry()); err == nil {
		t.Error("registry section inside a paragraph accepted")
	}
}

// The page's colour tokens are the web app's (web/src/index.css), in both themes, so the public
// pages and the app share one design system and its checked contrast pairs.
func TestTokensMatchWebApp(t *testing.T) {
	app := string(read(t, filepath.Join("..", "..", "web", "src", "index.css")))
	block := func(css, start string) map[string]string {
		i := strings.Index(css, start)
		if i < 0 {
			t.Fatalf("%q not found", start)
		}
		j := strings.Index(css[i:], "}")
		out := map[string]string{}
		for _, m := range regexp.MustCompile(`(--em-[a-z0-9-]+):\s*([^;]+);`).FindAllStringSubmatch(css[i:i+j], -1) {
			out[m[1]] = strings.TrimSpace(m[2])
		}
		return out
	}
	appLight, appDark := block(app, ":root {"), block(app, `:root[data-theme="dark"] {`)
	pageLight, pageDark := block(pageCSS, ":root {"), block(pageCSS, "@media (prefers-color-scheme: dark) {\n  :root {")
	for _, c := range []struct {
		theme     string
		app, page map[string]string
	}{{"light", appLight, pageLight}, {"dark", appDark, pageDark}} {
		if len(c.page) < 10 {
			t.Fatalf("%s: only %d tokens parsed", c.theme, len(c.page))
		}
		for k, v := range c.page {
			if c.app[k] != v {
				t.Errorf("%s token %s: page %q, web app %q", c.theme, k, v, c.app[k])
			}
		}
	}
}
