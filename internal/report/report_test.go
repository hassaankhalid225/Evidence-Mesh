package report

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"net/http/httptest"

	"github.com/hassaankhalid225/evidence-mesh/internal/campaign"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

func makePack(t *testing.T, p sim.Profile) string {
	t.Helper()
	return makeDualPack(t, p, nil)
}

// makeDualPack is makePack with a second official path (ADR-0017) when pathB is not nil.
func makeDualPack(t *testing.T, p sim.Profile, pathB *provider.Recipe) string {
	t.Helper()
	set, err := fixture.LoadFile(filepath.Join("..", "..", "fixtures", "sim", "sim-chat-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	srv := sim.NewServer("tenant-r", sim.DefaultProfile(), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	prov := &sim.Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: "tenant-r", MaxRetries: 2}
	store := capture.NewMemory()
	_, gt, err := campaign.Seed(context.Background(), prov, set, store, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetProfile(p)
	tsa, _ := evidence.NewLocalTSA(nil)
	signer, _ := evidence.NewFileSignerFromSeed(make([]byte, 32))
	dir := t.TempDir()
	_, err = campaign.Run(context.Background(), campaign.Config{Provider: prov, GroundTruth: gt, Store: store, Signer: signer,
		TSA: tsa, TSARootPEM: tsa.RootPEM, PackDir: dir,
		Recipe: provider.Recipe{Name: "sim-list-all", Provider: "sim", EvidenceType: "sim-chat-core", Method: "list", PageSize: 10,
			IncludeDeleted: true, IncludeHistory: true, DownloadContent: true}, PathB: pathB})
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestReportForFailingRun(t *testing.T) {
	p := sim.DefaultProfile()
	p.ReactionsDropped = true
	dir := makePack(t, p)
	d, err := Build(dir, evidence.VerifyOptions{}, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	html, err := RenderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{"Validation Evidence Report", ">FAIL<", "COMP-004", "Missing child", "FSR Code 24.8.1",
		"To be completed by the recipient", "Trust warnings", "V14 Results recomputed independently"} {
		if !strings.Contains(s, want) {
			t.Errorf("report lacks %q", want)
		}
	}
	// Each finding shows the evidence it links (FR-ENG-06): request rows and the raw capture.
	if !strings.Contains(s, "<th>Evidence</th>") {
		t.Error("findings table has no Evidence column")
	}
	for _, f := range d.Findings {
		if len(f.Requests) == 0 || f.RawRef == "" || !strings.Contains(s, evidenceLinks(f)) {
			t.Errorf("finding %s: evidence %q not shown", f.Signature(), evidenceLinks(f))
		}
	}
	if os.Getenv("EM_REPORT_OUT") != "" {
		_ = os.WriteFile(os.Getenv("EM_REPORT_OUT"), html, 0o600)
	}
}

func TestEvidenceLinks(t *testing.T) {
	raw := strings.Repeat("ab", 32)
	for _, tc := range []struct {
		f    reconcile.Finding
		want string
	}{
		{reconcile.Finding{}, "none recorded"},
		{reconcile.Finding{Requests: []int{7}}, "request 7"},
		{reconcile.Finding{Requests: []int{3, 4}, RawRef: raw}, "requests 3, 4; capture abababababab…"},
		{reconcile.Finding{Requests: []int{1, 2, 3, 4, 5, 6, 7, 8}}, "requests 1, 2, 3, 4, 5, 6 … (8 in all)"},
	} {
		if got := evidenceLinks(tc.f); got != tc.want {
			t.Errorf("evidenceLinks(%+v) = %q, want %q", tc.f, got, tc.want)
		}
	}
	if category(reconcile.Finding{Rule: "COMP-001"}) != "incompleteness" || category(reconcile.Finding{Rule: "COMP-001", Category: reconcile.Misinterpretation}) != "misinterpretation" {
		t.Error("category fallback")
	}
}

func TestReportRefusesUnverifiedPack(t *testing.T) {
	dir := makePack(t, sim.DefaultProfile())
	p := filepath.Join(dir, evidence.FileCollection)
	_ = os.Chmod(p, 0o600)
	b, _ := os.ReadFile(p)
	if err := os.WriteFile(p, []byte(strings.Replace(string(b), "general", "generaL", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(dir, evidence.VerifyOptions{}, time.Now()); !errors.Is(err, ErrNotVerified) {
		t.Errorf("expected ErrNotVerified, got %v", err)
	}
}

func TestRenderRefusesForbiddenWording(t *testing.T) {
	dir := makePack(t, sim.DefaultProfile())
	d, err := Build(dir, evidence.VerifyOptions{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	d.Manifest.Wording = "This method is validated and court-approved."
	if _, err := RenderHTML(d); err == nil || !strings.Contains(err.Error(), "FR-EVD-12") {
		t.Errorf("forbidden wording rendered: %v", err)
	}
}

// FR-SEED-04: the pack shows the scope manifest table and a SCOPE_EXCESS warning (section B and
// the trust warnings from V19); the verdict is unaffected.
func TestReportShowsScopeExcess(t *testing.T) {
	dir := makePack(t, sim.NamedProfiles()["scope-excess"])
	d, err := Build(dir, evidence.VerifyOptions{}, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if d.Manifest.Results.Verdict != reconcile.Pass {
		t.Errorf("verdict %s, want PASS", d.Manifest.Results.Verdict)
	}
	html, err := RenderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{"Provider identities and scopes", "SCOPE_EXCESS: sim.containers.write, sim.items.write",
		"V19 Scope manifest and SCOPE_EXCESS warnings", sim.ScopeManifestVersion} {
		if !strings.Contains(s, want) {
			t.Errorf("report lacks %q", want)
		}
	}
	if _, err := RenderPDF(d); err != nil {
		t.Fatal(err)
	}
}

// PRD FR-EVD-04: section B shows the build that sealed the run (module, Go version, executable
// SHA-256, dependency modules) and the time-stamp authority read from plan.tsr, in HTML and PDF.
func TestReportShowsBuildAndTSA(t *testing.T) {
	dir := makePack(t, sim.DefaultProfile())
	d, err := Build(dir, evidence.VerifyOptions{}, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	b, id := d.Manifest.Configuration.Build, d.Manifest.Configuration.TSAIdentity
	if b == nil || id == nil || len(d.BuildRows) == 0 || len(d.TSARows) == 0 {
		t.Fatalf("build %+v, TSA %+v", b, id)
	}
	html, err := RenderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	wants := []string{"Build: executable SHA-256", b.ExecutableSHA256, b.GoVersion, "Dependency modules", "TSA certificate SHA-256",
		id.CertSHA256, id.Policy, "recomputed offline by check V16"}
	for _, w := range wants {
		if !strings.Contains(string(html), w) {
			t.Errorf("HTML report lacks %q", w)
		}
	}
	_, text := renderTwice(t, "run-build", func() ([]byte, error) { return RenderPDF(d) })
	wantAll(t, text, wants...)
}

// simExport is the simulator's second official path, with the same scope as makePack's recipe.
func simExport() *provider.Recipe {
	return &provider.Recipe{Name: "sim-export-all", Provider: "sim", EvidenceType: "sim-chat-core", Method: sim.MethodExport,
		IncludeDeleted: true, IncludeHistory: true, DownloadContent: true}
}

// A dual-path run's report shows each path's verdict and counts, the comparison of the two paths,
// and the path of every finding (PRD FR-REC-05); a single-path report shows none of it.
func TestReportShowsDualPathResults(t *testing.T) {
	dir := makeDualPack(t, sim.NamedProfiles()[sim.ExportDropsProfile], simExport())
	d, err := Build(dir, evidence.VerifyOptions{}, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Paths) != 2 || d.Paths[0].Verdict != "PASS" || d.Paths[1].Verdict != "FAIL" || d.Paths[0].Findings != 0 || d.Paths[1].Findings == 0 {
		t.Fatalf("paths %+v", d.Paths)
	}
	html, err := RenderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{"Dual official-path results", "Recipe (path A)", "Recipe (path B)", "sim-export-all (export)",
		"only by path A", "XPATH-001", d.Rules["XPATH-001"].Name, "<small>path B</small>", "<small>both paths</small>",
		"A second official path of the same containers"} {
		if !strings.Contains(s, want) {
			t.Errorf("report lacks %q", want)
		}
	}
	_, text := renderTwice(t, "dual-path", func() ([]byte, error) { return RenderPDF(d) })
	wantAll(t, text, "Dual official-path results", "Recipe (path B)", "sim-export-all (export)", "XPATH-001", "path B", "both paths",
		d.CrossPath)

	single, err := Build(makePack(t, sim.DefaultProfile()), evidence.VerifyOptions{}, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	html, err = RenderHTML(single)
	if err != nil {
		t.Fatal(err)
	}
	if single.Paths != nil || strings.Contains(string(html), "Dual official-path") || strings.Contains(string(html), "(path A)") {
		t.Error("a single-path report shows dual-path results")
	}
}
