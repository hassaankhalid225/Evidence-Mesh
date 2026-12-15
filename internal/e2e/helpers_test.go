// Package e2e holds offline end-to-end tests: fixture → seed → collect → reconcile.
package e2e

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..")
}

type env struct {
	hs    *httptest.Server
	srv   *sim.Server
	prov  *sim.Provider
	store *capture.Memory
	gt    map[string]*provider.GroundTruth
	exp   map[string]*fixture.Expanded
}

var start = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func seedAll(t *testing.T, p sim.Profile) *env {
	t.Helper()
	sets, err := fixture.LoadDir(filepath.Join(repoRoot(t), "fixtures", "sim"))
	if err != nil {
		t.Fatal(err)
	}
	srv := sim.NewServer("tenant-test", p, start)
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	e := &env{hs: hs, srv: srv, prov: &sim.Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: "tenant-test", MaxRetries: 3},
		store: capture.NewMemory(), gt: map[string]*provider.GroundTruth{}, exp: map[string]*fixture.Expanded{}}
	for _, s := range sets {
		x, err := fixture.Expand(s, sim.Catalogue())
		if err != nil {
			t.Fatalf("%s: %v", s.Metadata.Name, err)
		}
		gt, err := e.prov.Seed(context.Background(), x, e.store)
		if err != nil {
			t.Fatalf("%s: %v", s.Metadata.Name, err)
		}
		e.gt[s.Metadata.Name], e.exp[s.Metadata.Name] = gt, x
	}
	return e
}

// providerWith returns a sim client whose transport is wrapped (fault injection).
func (e *env) providerWith(wrap provider.TransportWrapper) *sim.Provider {
	p := *e.prov
	c := *e.hs.Client()
	c.Transport = wrap(e.hs.Client().Transport)
	p.Client = &c
	return &p
}

func recipe(set string) provider.Recipe {
	return provider.Recipe{Name: "sim-list-all", Provider: "sim", EvidenceType: set, Method: "list",
		PageSize: 10, IncludeDeleted: true, IncludeHistory: true, DownloadContent: true}
}
