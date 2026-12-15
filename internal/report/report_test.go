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
)

func makePack(t *testing.T, p sim.Profile) string {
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
			IncludeDeleted: true, IncludeHistory: true, DownloadContent: true}})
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
	if os.Getenv("EM_REPORT_OUT") != "" {
		_ = os.WriteFile(os.Getenv("EM_REPORT_OUT"), html, 0o600)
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
