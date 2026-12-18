// Package publicpages renders the public, read-only pages of PRD F-WEB-08: the test methodology
// and the known-limitations registry, as self-contained static HTML files (ADR-0016).
//
// The pages are generated, never written by hand: the methodology page from
// docs/methodology/METHODOLOGY.md, the limitations page from docs/methodology/LIMITATIONS.md
// with its registry section built from the registry in code (package limits), including the source
// link and access date of every entry. The same inputs always give the same bytes (no clock, no
// randomness), and every page passes the wording lint (PRD FR-EVD-12) or is refused.
//
// Publishing the files on a web site is the founder's decision; this package only renders them.
package publicpages

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/limits"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/gmail"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/m365"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/slack"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

// File names of the generated pages. The pages link to each other by these names, so they are
// published side by side in one directory.
const (
	MethodologyFile = "methodology.html"
	LimitationsFile = "limitations.html"
)

// Source paths of the Markdown documents, relative to the repository root. They are shown on the
// pages next to the SHA-256 of the bytes that were rendered.
const (
	MethodologySource = "docs/methodology/METHODOLOGY.md"
	LimitationsSource = "docs/methodology/LIMITATIONS.md"
)

// ScopeNote is shown at the top of every public page (wording rules, PRD §"Wording rules").
const ScopeNote = "EvidenceMesh supplies validation evidence: objective test results from known-answer testing of " +
	"cloud evidence collection, for use in your own method validation or verification. This page describes how the " +
	"tests work and where they stop. It is not a statement that any method or tool is fit for purpose, and not legal advice."

//go:embed page.css
var pageCSS string

//go:embed page.html.tmpl
var pageTemplate string

// Limitation is a registry limitation with the date its source was read.
type Limitation struct {
	reconcile.Limitation
	AccessDate string
}

// ProviderSummary is one provider's row of the registry summary.
type ProviderSummary struct {
	Name        string
	Limitations int
	Caveats     string // repository path of the provider document with the caveats that are not limitations
}

// Registry is the known-limitations registry as the limitations page shows it.
type Registry struct {
	Version     string
	Hash        string
	Limitations []Limitation
	Caps        []model.CountCap
	Providers   []ProviderSummary
	// Markdown is the registry as generated for LIMITATIONS.md (limits.Markdown). The page is
	// refused when the document's generated section differs, so the page and the document can
	// never describe two different registry states.
	Markdown string
}

// docsAccessDate is when each provider's documentation (its Doc* constants, the sources of its
// limitations) was read.
var docsAccessDate = map[string]string{
	gmail.Name: gmail.DocsAccessDate,
	m365.Name:  m365.DocsAccessDate,
	slack.Name: slack.DocsAccessDate,
}

// CurrentRegistry reads the registry of this build through package limits, after its checks.
func CurrentRegistry() (*Registry, error) {
	if err := limits.Check(); err != nil {
		return nil, fmt.Errorf("publicpages: the registry does not pass its checks: %w", err)
	}
	h, err := limits.Hash()
	if err != nil {
		return nil, err
	}
	md, err := limits.Markdown()
	if err != nil {
		return nil, err
	}
	reg := &Registry{Version: limits.Version, Hash: h, Caps: limits.Caps(), Markdown: md}
	for _, l := range limits.All() {
		reg.Limitations = append(reg.Limitations, Limitation{Limitation: l, AccessDate: docsAccessDate[l.Provider]})
	}
	for _, p := range limits.Providers() {
		reg.Providers = append(reg.Providers, ProviderSummary{Name: p.Name, Limitations: len(p.Limitations), Caveats: p.Caveats})
	}
	return reg, nil
}

// check refuses a registry the page could not show completely: every limitation needs an https
// source and an access date; every cap a source, and an access date unless its source is a file
// of this repository (the simulator's own behaviour, which has no provider documentation).
func (reg *Registry) check() error {
	var errs []error
	for _, l := range reg.Limitations {
		if !strings.HasPrefix(l.Source, "https://") {
			errs = append(errs, fmt.Errorf("limitation %s: source %q is not an https link", l.ID, l.Source))
		}
		if !isDate(l.AccessDate) {
			errs = append(errs, fmt.Errorf("limitation %s: no access date for its source (provider %q)", l.ID, l.Provider))
		}
	}
	for _, c := range reg.Caps {
		switch {
		case strings.HasPrefix(c.Source, "https://"):
			if !isDate(c.AccessDate) {
				errs = append(errs, fmt.Errorf("cap %s: no access date for its source", c.ID))
			}
		case repoSource(c.Source):
			if c.AccessDate != "" {
				errs = append(errs, fmt.Errorf("cap %s: a repository source has no access date", c.ID))
			}
		default:
			errs = append(errs, fmt.Errorf("cap %s: source %q is neither an https link nor a repository file", c.ID, c.Source))
		}
	}
	return errors.Join(errs...)
}

func isDate(s string) bool {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return false
	}
	for i, c := range s {
		if i != 4 && i != 7 && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// repoSource reports whether s is a relative path of a file in this repository.
func repoSource(s string) bool {
	return s != "" && !strings.Contains(s, "://") && !strings.HasPrefix(s, "/") && !strings.Contains(s, "..")
}

// Page is a rendered page.
type Page struct {
	File string
	HTML []byte
}

type navLink struct {
	File, Label string
	Current     bool
}

type sourceRef struct {
	Path, SHA256 string
}

type pageData struct {
	Title, CSP string
	CSS        template.CSS
	Nav        []navLink
	Scope      string
	TOC        []mdHeading
	Body       template.HTML
	Sources    []sourceRef
	Registry   *Registry
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// csp is the page's Content-Security-Policy: nothing may load, and only the page's own style
// element (by its hash) applies. No scripts at all.
func csp() string {
	s := sha256.Sum256([]byte(pageCSS))
	return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(s[:]) +
		"'; img-src 'none'; base-uri 'none'; form-action 'none'"
}

// nav links the pages generated together; the key history page only when it is one of them.
func nav(current string, withKeys bool) []navLink {
	n := []navLink{
		{File: MethodologyFile, Label: "Test methodology", Current: current == MethodologyFile},
		{File: LimitationsFile, Label: "Known limitations", Current: current == LimitationsFile},
	}
	if withKeys {
		n = append(n, navLink{File: KeysFile, Label: "Publisher key history", Current: current == KeysFile})
	}
	return n
}

func render(file string, d pageData, withKeys bool) (*Page, error) {
	t, err := parseTemplate()
	if err != nil {
		return nil, err
	}
	d.CSS = template.CSS(pageCSS) // #nosec G203 -- pageCSS is this package's embedded style sheet, not input
	d.CSP, d.Nav, d.Scope = csp(), nav(file, withKeys), ScopeNote
	var buf bytes.Buffer
	if err := t.Execute(&buf, d); err != nil {
		return nil, err
	}
	if err := wording.Check("publicpages: "+file, wording.LintHTML(buf.String())); err != nil {
		return nil, err
	}
	return &Page{File: file, HTML: buf.Bytes()}, nil
}

func parseTemplate() (*template.Template, error) {
	return template.New("page").Funcs(template.FuncMap{"accessed": accessedText, "repoSource": repoSource}).Parse(pageTemplate)
}

func accessedText(date string) string { return "accessed " + date }

// Methodology renders the methodology page from the Markdown of METHODOLOGY.md.
func Methodology(src []byte) (*Page, error) { return methodology(src, false) }

func methodology(src []byte, withKeys bool) (*Page, error) {
	doc, err := renderMarkdown(string(src))
	if err != nil {
		return nil, fmt.Errorf("publicpages: %s: %w", MethodologySource, err)
	}
	var toc []mdHeading
	for _, h := range doc.Headings {
		if h.Level == 2 {
			toc = append(toc, h)
		}
	}
	return render(MethodologyFile, pageData{Title: doc.Title, TOC: toc, Body: template.HTML(doc.Body), //nolint:gosec // rendered and escaped by renderMarkdown
		Sources: []sourceRef{{MethodologySource, sha256Hex(src)}}}, withKeys)
}

// Limitations renders the limitations page from the Markdown of LIMITATIONS.md and the registry.
// The document's generated section (between limits.DocBegin and limits.DocEnd) must equal
// reg.Markdown; it is replaced on the page by the registry with every source and access date.
func Limitations(src []byte, reg *Registry) (*Page, error) { return limitations(src, reg, false) }

func limitations(src []byte, reg *Registry, withKeys bool) (*Page, error) {
	if err := reg.check(); err != nil {
		return nil, fmt.Errorf("publicpages: %w", err)
	}
	s := string(src)
	i, j := strings.Index(s, limits.DocBegin), strings.Index(s, limits.DocEnd)
	if i < 0 || j < i {
		return nil, fmt.Errorf("publicpages: %s: generated registry markers not found", LimitationsSource)
	}
	if got := strings.TrimPrefix(s[i+len(limits.DocBegin):j], "\n"); got != reg.Markdown {
		return nil, fmt.Errorf("publicpages: %s does not match registry %s: run `emctl limitations --write %s`",
			LimitationsSource, reg.Version, LimitationsSource)
	}
	const slot = "REGISTRYSLOTPLACEHOLDER"
	doc, err := renderMarkdown(s[:i] + slot + "\n" + s[j+len(limits.DocEnd):])
	if err != nil {
		return nil, fmt.Errorf("publicpages: %s: %w", LimitationsSource, err)
	}
	slotHTML := "<p>" + slot + "</p>\n"
	if strings.Count(doc.Body, slotHTML) != 1 {
		return nil, fmt.Errorf("publicpages: %s: the generated registry section must stand on its own lines", LimitationsSource)
	}
	t, err := parseTemplate()
	if err != nil {
		return nil, err
	}
	var reghtml bytes.Buffer
	if err := t.ExecuteTemplate(&reghtml, "registry", reg); err != nil {
		return nil, err
	}
	body := strings.Replace(doc.Body, slotHTML, reghtml.String(), 1)
	return render(LimitationsFile, pageData{Title: doc.Title, Body: template.HTML(body), //nolint:gosec // rendered and escaped by renderMarkdown and html/template
		Sources: []sourceRef{{LimitationsSource, sha256Hex(src)}}, Registry: reg}, withKeys)
}

// Build renders both pages from the two documents and the registry, and the key history page when
// keys is not nil (every page then links to it), sorted by file name.
func Build(methodologyMD, limitationsMD []byte, reg *Registry, keys *KeyHistoryInput) ([]*Page, error) {
	withKeys := keys != nil
	m, err := methodology(methodologyMD, withKeys)
	if err != nil {
		return nil, err
	}
	l, err := limitations(limitationsMD, reg, withKeys)
	if err != nil {
		return nil, err
	}
	ps := []*Page{m, l}
	if withKeys {
		k, err := keysPage(*keys, true)
		if err != nil {
			return nil, err
		}
		ps = append(ps, k)
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].File < ps[j].File })
	return ps, nil
}
