package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// fixtureStores returns copies of ts's store: one whose fixture registry holds the two sets its
// runs used (registered as emctl does before a run), and one whose registry file is corrupt.
func fixtureStores(t *testing.T, ts *testStore) (registered, corrupt string) {
	t.Helper()
	registered = copyStore(t, ts.root)
	reg := registry.InStore(registered)
	for _, name := range []string{"sim-mail-core", "sim-chat-core"} {
		x, err := fixture.Expand(bundletest.LoadSet(t, name), sim.Catalogue())
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := reg.Register(context.Background(), registry.For(x)); err != nil {
			t.Fatal(err)
		}
	}
	corrupt = copyStore(t, registered)
	flipByte(t, filepath.Join(corrupt, registry.FileName), `"sourceHash":"`)
	return registered, corrupt
}

func TestFixturesEndpoint(t *testing.T) {
	ts := newTestStore(t)
	registered, corrupt := fixtureStores(t, ts)

	// No registry file: an empty list, not an error.
	none := decode[FixturesResponse](t, get(t, newServer(t, ts.root, Options{}), "/api/v1/fixtures"))
	if none.Fixtures == nil || len(none.Fixtures) != 0 {
		t.Fatalf("no registry: %+v", none)
	}

	// The registered sets, sorted by name, with the hashes their runs' manifests commit to.
	got := decode[FixturesResponse](t, get(t, newServer(t, registered, Options{}), "/api/v1/fixtures"))
	if len(got.Fixtures) != 2 || got.Fixtures[0].Name != "sim-chat-core" || got.Fixtures[1].Name != "sim-mail-core" {
		t.Fatalf("registered: %+v", got)
	}
	for _, f := range got.Fixtures {
		x, err := fixture.Expand(bundletest.LoadSet(t, f.Name), sim.Catalogue())
		if err != nil {
			t.Fatal(err)
		}
		if f.Version != x.Metadata.Version || f.Provider != "sim" || f.SourceHash != x.SourceHash || f.ExpectedHash != x.ExpectedHash {
			t.Errorf("%s: %+v, want the hashes of the set", f.Name, f)
		}
	}
	// The registry does not depend on the ledger: a store whose ledger does not verify still
	// lists it (the ledger-backed endpoints answer 503 there).
	badLedger := copyStore(t, registered)
	flipByte(t, filepath.Join(badLedger, "ledger.jsonl"), `"verdict":"P`)
	problem(t, get(t, newServer(t, badLedger, Options{}), "/api/v1/streams"), http.StatusServiceUnavailable, ProblemLedgerUnverified)
	if again := decode[FixturesResponse](t, get(t, newServer(t, badLedger, Options{}), "/api/v1/fixtures")); len(again.Fixtures) != 2 {
		t.Fatalf("bad ledger: %+v", again)
	}

	// A registry that does not verify is refused, and nothing of it is served.
	p := problem(t, get(t, newServer(t, corrupt, Options{}), "/api/v1/fixtures"), http.StatusServiceUnavailable, ProblemFixtureRegistryUnverified)
	if p.Detail == "" || strings.Contains(p.Detail, corrupt) || strings.Contains(p.Detail, "sim-chat-core") {
		t.Errorf("detail %q names the path or an entry", p.Detail)
	}
	// Unknown query parameters are refused, as everywhere.
	problem(t, get(t, newServer(t, registered, Options{}), "/api/v1/fixtures?name=x"), http.StatusBadRequest, ProblemBadRequest)
	// A registry that cannot be read (a directory in its place) is an internal error.
	dir := copyStore(t, ts.root)
	if err := os.Mkdir(filepath.Join(dir, registry.FileName), 0o700); err != nil {
		t.Fatal(err)
	}
	problem(t, get(t, newServer(t, dir, Options{}), "/api/v1/fixtures"), http.StatusInternalServerError, ProblemInternal)
}
