package campaign

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/recipe"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// runProfile seeds fixtures/sim/<set>.yaml into a simulator, switches it to the named behaviour
// profile and runs a dual-path campaign with the built-in recipes sim-list-all (path A) and
// sim-export-all (path B).
func runProfile(t *testing.T, set, profile string) *Outcome {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	fs, err := fixture.LoadFile(filepath.Join(filepath.Dir(file), "..", "..", "fixtures", "sim", set+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{now: t0}
	srv := sim.NewServer("tenant-links", sim.DefaultProfile(), t0)
	srv.SetVisibilityClock(clk.Now)
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	prov := &sim.Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: "tenant-links", MaxRetries: 3}
	store := capture.NewMemory()
	_, gt, err := Seed(context.Background(), prov, fs, store, clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetProfile(sim.NamedProfiles()[profile])
	a, err := recipe.Lookup("sim", "sim-list-all", fs.Metadata.EvidenceType)
	if err != nil {
		t.Fatal(err)
	}
	b, err := recipe.Lookup("sim", "sim-export-all", fs.Metadata.EvidenceType)
	if err != nil {
		t.Fatal(err)
	}
	seed := sha256.Sum256([]byte("campaign-links-test"))
	signer, err := evidence.NewFileSignerFromSeed(seed[:])
	if err != nil {
		t.Fatal(err)
	}
	tsa, err := evidence.NewLocalTSA(clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Run(context.Background(), Config{
		Provider: prov, GroundTruth: gt, Store: store, Signer: signer, TSA: tsa, PackDir: t.TempDir(),
		Now: clk.Now, Sleep: clk.Sleep, Recipe: a, PathB: &b,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Exceptions to the five links of PRD FR-ENG-06 (rule, category, fixture key, request rows, raw
// capture), each with the reason the link cannot exist. EVIDENCE_PACK_SPEC.md §6.1 documents them.
var (
	// No fixture key: the finding is about something that is not a fixture item.
	noKey = map[string]string{
		"COMP-002":   "an item the collection returned that the fixture never planted",
		"COMP-005":   "a whole container (its key is the container)",
		"COMP-006":   "a whole container (its key is the container)",
		"XPORT-001":  "transport telemetry (throttling and server errors) of the run",
		"STRUCT-001": "a raw-schema path of the responses, not an item",
		"XPATH-002":  "an item one path returned that the other did not and the fixture never planted",
	}
	// No raw capture: the evidence is an absence, or rows rather than one response.
	noRaw = map[string]string{
		"COMP-001":  "the item is absent: no response holds it (the request rows of its container are linked)",
		"COMP-005":  "the container is absent from the responses (its request rows are linked)",
		"COMP-006":  "the container is absent from the responses (its request rows are linked)",
		"XPORT-001": "the evidence is the 429/5xx request rows themselves",
		"XPATH-001": "the item is absent from one path's responses",
	}
	// No request rows: no single collection's rows are the evidence.
	noRequests = map[string]string{
		"STRUCT-001": "a path absent from every response (a new path links the first row that shows it)",
		"XPATH-001":  "compares both paths; cites the returning path's capture in rawRef",
		"XPATH-002":  "compares both paths; cites path B's capture in rawRef",
	}
)

// Every finding of every simulated behaviour profile, on every built-in sim recipe and both paths,
// carries its rule and category; its fixture key, request rows and raw capture are present unless
// a documented exception explains why they cannot be (PRD FR-ENG-06 contract test). Rules the
// profiles do not fire (COMP-002, COMP-003, ORDER-001, XPORT-001, STRUCT-001, ...) are covered
// link by link by reconcile.TestFindingTraceability.
func TestEveryFindingHasItsFiveLinks(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every behaviour profile")
	}
	seen := map[string]bool{}
	for _, set := range []string{"sim-chat-core", "sim-files-core", "sim-mail-core"} {
		for _, profile := range sim.ProfileNames() {
			out := runProfile(t, set, profile)
			rows := map[string]map[int]bool{reconcile.PathA: {}, reconcile.PathB: {}}
			for _, r := range out.Collection.Telemetry.Requests {
				rows[reconcile.PathA][r.Seq] = true
			}
			for _, r := range out.Collection.PathB.Telemetry.Requests {
				rows[reconcile.PathB][r.Seq] = true
			}
			for _, f := range out.Result.Findings {
				seen[f.Rule] = true
				where := fmt.Sprintf("%s/%s: %s", set, profile, f.Signature())
				rule, ok := reconcile.RuleByID(f.Rule)
				if !ok || f.Category == "" || f.Category != rule.Category {
					t.Errorf("%s: rule %q known %v, category %q", where, f.Rule, ok, f.Category)
				}
				if f.Key == "" && noKey[f.Rule] == "" {
					t.Errorf("%s: no fixture key and no documented exception", where)
				}
				if (f.Rule == "COMP-005" || f.Rule == "COMP-006") && f.Container == "" {
					t.Errorf("%s: a container finding names no container", where)
				}
				if f.RawRef == "" && noRaw[f.Rule] == "" && f.Rule != "STRUCT-001" {
					t.Errorf("%s: no raw capture and no documented exception", where)
				}
				if len(f.Requests) == 0 && noRequests[f.Rule] == "" {
					t.Errorf("%s: no request row linked and no documented exception", where)
				}
				if len(f.Requests) > 0 && (f.Rule == "XPATH-001" || f.Rule == "XPATH-002") {
					t.Errorf("%s: a cross-path finding links request rows", where)
				}
				path := f.Path
				if path == "" {
					path = reconcile.PathA
				}
				for _, s := range f.Requests {
					if !rows[path][s] {
						t.Errorf("%s: request %d is not a row of path %s", where, s, path)
					}
				}
			}
		}
	}
	rules := make([]string, 0, len(seen))
	for r := range seen {
		rules = append(rules, r)
	}
	sort.Strings(rules)
	t.Logf("rules exercised: %s", strings.Join(rules, ", "))
	if len(rules) < 5 {
		t.Errorf("only %d rules fired across the profiles: %v", len(rules), rules)
	}
}

// A recipe whose declared parameters its provider's method does not support is refused before
// anything is committed (PRD FR-REC-01).
func TestRecipeCheckedBeforeRun(t *testing.T) {
	r, err := recipe.Lookup("sim", "sim-list-all", "chat")
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(r *provider.Recipe){
		"page size over the maximum": func(r *provider.Recipe) { r.PageSize = 1000 },
		"wrong endpoint":             func(r *provider.Recipe) { r.Endpoint = "GET /api/other" },
		"wrong id type":              func(r *provider.Recipe) { r.IDType = "ImmutableId" },
		"query":                      func(r *provider.Recipe) { r.Query = "from:a" },
		"date range":                 func(r *provider.Recipe) { r.DateRange = &provider.DateRange{From: "2026-01-01T00:00:00Z"} },
		"settle window":              func(r *provider.Recipe) { r.SettleMillis = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			bad := r
			mutate(&bad)
			dir := t.TempDir()
			_, err := Run(context.Background(), Config{Provider: &sim.Provider{}, GroundTruth: &provider.GroundTruth{}, Recipe: bad, PackDir: dir})
			if err == nil || !strings.Contains(err.Error(), "campaign: recipe sim-list-all") {
				t.Errorf("err %v", err)
			}
		})
	}
}
