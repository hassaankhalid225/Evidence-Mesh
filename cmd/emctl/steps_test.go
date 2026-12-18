package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

var simFixtures = filepath.Join("..", "..", "fixtures", "sim")

func readSummary(t *testing.T, dir string) demoSummary {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s demoSummary
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func readRunState(t *testing.T, dir string) runState {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, fileRunState))
	if err != nil {
		t.Fatal(err)
	}
	var s runState
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func mustCLI(t *testing.T, args ...string) string {
	t.Helper()
	code, out, e := runCLI(args...)
	if code != 0 {
		t.Fatalf("emctl %s: code %d\n%s\n%s", strings.Join(args, " "), code, out, e)
	}
	return out
}

// Positive (FR-CLI-01): seed, collect and reconcile as three commands give, for every fixture set,
// the verdict and findings `emctl demo` gives under the same provider change, in packs that
// verify; the run directory records the steps in order. `emctl run` gives the same again.
func TestStepsMatchDemo(t *testing.T) {
	demo := filepath.Join(t.TempDir(), "demo")
	mustCLI(t, "demo", "--fixtures", simFixtures, "--out", demo, "--drift", "page-off-by-one")
	want := readSummary(t, demo)

	out := filepath.Join(t.TempDir(), "run")
	seedOut := mustCLI(t, "seed", "--fixtures", simFixtures, "--out", out, "--drift", "page-off-by-one")
	if !strings.Contains(seedOut, "next: emctl collect --out "+out) || strings.Count(seedOut, "signed and time-stamped plan_") != 3 {
		t.Errorf("seed output:\n%s", seedOut)
	}
	// After seed: plans signed, nothing collected, no manifest.
	for _, s := range []string{"sim-chat-core", "sim-files-core", "sim-mail-core"} {
		if _, err := os.Stat(filepath.Join(out, s, evidence.FilePlanEnvelope)); err != nil {
			t.Errorf("%s: no signed plan after seed: %v", s, err)
		}
		if _, err := os.Stat(filepath.Join(out, s, evidence.FileManifest)); err == nil {
			t.Errorf("%s: manifest exists after seed", s)
		}
	}
	if co := mustCLI(t, "collect", "--out", out); !strings.Contains(co, "provider behaviour changed after seeding: page-off-by-one") {
		t.Errorf("collect output:\n%s", co)
	}
	for _, s := range []string{"sim-chat-core", "sim-files-core", "sim-mail-core"} {
		if _, err := os.Stat(filepath.Join(out, dirWork, s, fileCollected)); err != nil {
			t.Errorf("%s: no collection after collect: %v", s, err)
		}
		if _, err := os.Stat(filepath.Join(out, s, evidence.FileManifest)); err == nil {
			t.Errorf("%s: manifest exists before reconcile", s)
		}
	}
	mustCLI(t, "reconcile", "--out", out)
	got := readSummary(t, out)
	compareSummaries(t, got, want)
	for _, p := range got.Packs {
		if rep := evidence.Verify(p.Dir, evidence.VerifyOptions{}); !rep.OK {
			t.Errorf("%s does not verify:\n%s", p.Dir, rep.Text())
		}
		// Negative: without a ledger there is nothing to preview, so no drift record is sealed.
		if m := readManifest(t, p.Dir); m.Drift != nil {
			t.Errorf("%s: drift record without a ledger: %+v", p.Dir, m.Drift)
		}
	}
	st := readRunState(t, out)
	var steps []string
	for _, s := range st.Steps {
		steps = append(steps, s.Step)
	}
	if !reflect.DeepEqual(steps, []string{"seed", "collect", "reconcile"}) || st.Verdict != want.Verdict {
		t.Errorf("run state steps %v verdict %s", steps, st.Verdict)
	}

	runOut := filepath.Join(t.TempDir(), "run2")
	mustCLI(t, "run", "--fixtures", simFixtures, "--out", runOut, "--drift", "page-off-by-one")
	compareSummaries(t, readSummary(t, runOut), want)
}

func compareSummaries(t *testing.T, got, want demoSummary) {
	t.Helper()
	if got.Verdict != want.Verdict || got.Drift != want.Drift || len(got.Packs) != len(want.Packs) {
		t.Fatalf("summary %+v, demo %+v", got, want)
	}
	for i := range got.Packs {
		g, w := got.Packs[i], want.Packs[i]
		if g.Set != w.Set || g.Verdict != w.Verdict || g.Findings != w.Findings || g.Items != w.Items || !reflect.DeepEqual(g.ByRule, w.ByRule) || !g.Verified {
			t.Errorf("%s: steps %+v, demo %+v", g.Set, g, w)
		}
	}
}

// Negative: each step refuses to run out of order, and a seeded directory whose signed plan is
// missing or was edited cannot be collected.
func TestStepsRefuseOutOfOrder(t *testing.T) {
	fx := filepath.Join(simFixtures, "sim-files-core.yaml")
	none := filepath.Join(t.TempDir(), "none")
	for _, step := range []string{"collect", "reconcile"} {
		if code, _, e := runCLI(step, "--out", none); code != 1 || !strings.Contains(e, "is not a seeded run directory") || !strings.Contains(e, "emctl seed --out") {
			t.Errorf("%s before seed: code %d %s", step, code, e)
		}
	}
	out := filepath.Join(t.TempDir(), "run")
	mustCLI(t, "seed", "--fixtures", fx, "--out", out)
	if code, _, e := runCLI("reconcile", "--out", out); code != 1 || !strings.Contains(e, "has not been collected yet") {
		t.Errorf("reconcile before collect: code %d %s", code, e)
	}

	// A signed plan edited after seed.
	planPath := filepath.Join(out, "sim-files-core", evidence.FilePlan)
	orig, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, []byte(strings.Replace(string(orig), `"pageSize":10`, `"pageSize":50`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("collect", "--out", out); code != 1 || !strings.Contains(e, "edited after it was committed") {
		t.Errorf("collect with an edited plan: code %d %s", code, e)
	}
	// No signed plan at all.
	if err := os.Remove(planPath); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("collect", "--out", out); code != 1 || !strings.Contains(e, "no committed plan") {
		t.Errorf("collect without a plan: code %d %s", code, e)
	}
	// Restored, the directory collects: the failed attempts changed nothing.
	if err := os.WriteFile(planPath, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	mustCLI(t, "collect", "--out", out)
	mustCLI(t, "reconcile", "--out", out)
	if s := readSummary(t, out); s.Verdict != "PASS" {
		t.Errorf("verdict %s", s.Verdict)
	}
}

// Negative (documented choice: reruns are refused, not idempotent): a second seed, collect,
// reconcile or run on the same run directory is refused, and so is a non-empty directory that
// is not a run directory.
func TestStepsRefuseRerun(t *testing.T) {
	fx := filepath.Join(simFixtures, "sim-files-core.yaml")
	out := filepath.Join(t.TempDir(), "run")
	mustCLI(t, "run", "--fixtures", fx, "--out", out)
	before := readRunState(t, out)
	for _, args := range [][]string{
		{"seed", "--fixtures", fx, "--out", out},
		{"run", "--fixtures", fx, "--out", out},
	} {
		if code, _, e := runCLI(args...); code != 1 || !strings.Contains(e, "already a run directory") {
			t.Errorf("%v: code %d %s", args, code, e)
		}
	}
	for _, step := range []string{"collect", "reconcile"} {
		if code, _, e := runCLI(step, "--out", out); code != 1 || !strings.Contains(e, step+" already ran at") || !strings.Contains(e, "start a new run directory") {
			t.Errorf("%s again: code %d %s", step, code, e)
		}
	}
	if after := readRunState(t, out); !reflect.DeepEqual(before, after) {
		t.Error("a refused rerun changed the run state")
	}
	busy := t.TempDir()
	if err := os.WriteFile(filepath.Join(busy, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("seed", "--fixtures", fx, "--out", busy); code != 1 || !strings.Contains(e, "is not a run directory") {
		t.Errorf("seed into a non-empty directory: code %d %s", code, e)
	}
	if code, _, _ := runCLI("collect", "--out", out, "extra"); code != 2 {
		t.Errorf("extra argument: code %d", code)
	}
	if code, _, e := runCLI("seed", "--fixtures", filepath.Join("..", "..", "fixtures", "m365"), "--out", filepath.Join(t.TempDir(), "m")); code != 1 || !strings.Contains(e, "simulated provider only") {
		t.Errorf("live fixture: code %d %s", code, e)
	}
}

// Positive: with --store, reconcile moves each pack to the store and
// appends it to the ledger; when reconcile fails part-way, a retry seals only the sets not yet
// sealed (none twice).
func TestReconcileStoreAndRetry(t *testing.T) {
	store := filepath.Join(t.TempDir(), "store")
	out := filepath.Join(t.TempDir(), "run")
	mustCLI(t, "seed", "--fixtures", simFixtures, "--out", out, "--store", store)
	mustCLI(t, "collect", "--out", out)
	// Break the last set's collection: reconcile seals the first two, then fails.
	last := filepath.Join(out, dirWork, "sim-mail-core", fileCollected)
	good, err := os.ReadFile(last)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(last, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("reconcile", "--out", out); code != 1 || !strings.Contains(e, "is not a collection") {
		t.Fatalf("broken collection: code %d %s", code, e)
	}
	if err := os.WriteFile(last, good, 0o600); err != nil {
		t.Fatal(err)
	}
	o := mustCLI(t, "reconcile", "--out", out)
	if strings.Count(o, "run      ") != 1 || !strings.Contains(o, "sim-mail-core") {
		t.Errorf("retry sealed:\n%s", o)
	}
	runs, err := os.ReadDir(filepath.Join(store, "runs"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range runs {
		names = append(names, r.Name())
	}
	if len(runs) != 3 || strings.Contains(strings.Join(names, " "), ".pending") {
		t.Errorf("store runs %v", names)
	}
	if n := countLines(t, filepath.Join(store, "ledger.jsonl")); n != 3 {
		t.Errorf("ledger has %d entries, want 3", n)
	}
	s := readSummary(t, out)
	for _, p := range s.Packs {
		if !strings.HasPrefix(p.Dir, filepath.Join(store, "runs", "run_")) {
			t.Errorf("pack %s not in the store", p.Dir)
		}
		// Rule set rs-1.7.0: reconcile previews the run's drift transitions against the store's
		// ledger and seals them into the manifest's run record, as `emctl demo --store` does.
		if m := readManifest(t, p.Dir); m.Drift == nil || m.Drift.Stream == "" {
			t.Errorf("pack %s has no drift record", p.Dir)
		}
	}
	if _, err := os.Stat(filepath.Join(store, "fixtures.jsonl")); err != nil {
		t.Errorf("fixture sets not registered in the store: %v", err)
	}
}

// readManifest reads the readable copy of a pack's signed manifest.
func readManifest(t *testing.T, dir string) evidence.Manifest {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m evidence.Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func countLines(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		n++
	}
	return n
}

// Positive: a dual-path run (ADR-0017) through the steps keeps the second path from the plan.
func TestStepsDualPath(t *testing.T) {
	out := filepath.Join(t.TempDir(), "run")
	o := mustCLI(t, "run", "--fixtures", filepath.Join(simFixtures, "sim-files-core.yaml"), "--out", out, "--path-b", sim.MethodExport)
	if !strings.Contains(o, "; path B ") {
		t.Errorf("collect did not report path B:\n%s", o)
	}
	s := readSummary(t, out)
	if s.Verdict != "PASS" {
		t.Errorf("verdict %s", s.Verdict)
	}
	if rep := evidence.Verify(s.Packs[0].Dir, evidence.VerifyOptions{}); !rep.OK {
		t.Fatal(rep.Text())
	}
}

// F-SEED-07: runs sharing one simulated tenant seed into their own namespaces; --keep-namespaces
// and `emctl tenant reset` remove old ones but never one with a run not yet reconciled (unless
// --force); evidence already sealed still verifies after its namespace is gone.
func TestSharedTenantRotationAndReset(t *testing.T) {
	fx := filepath.Join(simFixtures, "sim-files-core.yaml")
	tenant := filepath.Join(t.TempDir(), "tenant")
	r1 := filepath.Join(t.TempDir(), "r1")
	mustCLI(t, "run", "--fixtures", fx, "--out", r1, "--tenant", tenant)
	r2 := filepath.Join(t.TempDir(), "r2")
	mustCLI(t, "seed", "--fixtures", fx, "--out", r2, "--tenant", tenant)
	ns1, ns2 := readRunState(t, r1).Namespace, readRunState(t, r2).Namespace
	if ns1 == ns2 || !strings.HasPrefix(ns1, "rd-") {
		t.Fatalf("namespaces %s %s", ns1, ns2)
	}
	list := func() []tenantNamespace {
		t.Helper()
		var v struct {
			Tenant     string            `json:"tenant"`
			Namespaces []tenantNamespace `json:"namespaces"`
		}
		if err := json.Unmarshal([]byte(mustCLI(t, "tenant", "list", "--tenant", tenant, "--json")), &v); err != nil {
			t.Fatal(err)
		}
		if v.Tenant != simTenantName {
			t.Errorf("tenant %q", v.Tenant)
		}
		return v.Namespaces
	}
	ns := list()
	if len(ns) != 2 || ns[0].Name != ns1 || ns[1].Name != ns2 || len(ns[0].OpenRuns) != 0 || !reflect.DeepEqual(ns[1].OpenRuns, []string{readRunState(t, r2).ID}) {
		t.Fatalf("namespaces %+v", ns)
	}
	// r2 is not reconciled: its namespace cannot be removed without --force.
	if code, _, e := runCLI("tenant", "reset", "--tenant", tenant, "--namespace", ns2); code != 1 || !strings.Contains(e, "not reconciled") {
		t.Errorf("reset of an open namespace: code %d %s", code, e)
	}
	if code, _, e := runCLI("tenant", "reset", "--tenant", tenant, "--namespace", "no-such"); code != 1 || !strings.Contains(e, "has no namespace") {
		t.Errorf("unknown namespace: code %d %s", code, e)
	}
	if code, _, _ := runCLI("tenant", "reset", "--tenant", tenant, "--all", "--keep", "1"); code != 2 {
		t.Errorf("two selectors: code %d", code)
	}
	// A third run rotates: keep the newest namespace; r2's stays (open), r1's goes.
	r3 := filepath.Join(t.TempDir(), "r3")
	o := mustCLI(t, "run", "--fixtures", fx, "--out", r3, "--tenant", tenant, "--keep-namespaces", "1")
	if !strings.Contains(o, "rotate   removed namespace(s) "+ns1+":") {
		t.Errorf("rotation output:\n%s", o)
	}
	ns = list()
	if len(ns) != 2 || ns[0].Name != ns2 || ns[1].Name != readRunState(t, r3).Namespace {
		t.Fatalf("after rotation %+v", ns)
	}
	// r1's evidence is untouched by the removal of its tenant data.
	for _, p := range readSummary(t, r1).Packs {
		if rep := evidence.Verify(p.Dir, evidence.VerifyOptions{}); !rep.OK {
			t.Errorf("%s no longer verifies after reset:\n%s", p.Dir, rep.Text())
		}
	}
	// --force removes r2's namespace; its run can then no longer be collected: the containers it
	// seeded are gone from the tenant (a collector error, never a verdict).
	if o := mustCLI(t, "tenant", "reset", "--tenant", tenant, "--namespace", ns2, "--force"); !strings.Contains(o, "removed namespace(s) "+ns2) {
		t.Errorf("forced reset: %s", o)
	}
	if code, _, e := runCLI("collect", "--out", r2); code != 1 || !strings.Contains(e, "HTTP 404") {
		t.Errorf("collect after its namespace was reset: code %d %s", code, e)
	}
	mustCLI(t, "tenant", "reset", "--tenant", tenant, "--all")
	if ns := list(); len(ns) != 0 {
		t.Errorf("after --all: %+v", ns)
	}
	if code, _, e := runCLI("tenant", "list", "--tenant", filepath.Join(t.TempDir(), "none")); code != 1 || !strings.Contains(e, "simulated tenant") {
		t.Errorf("missing tenant: code %d %s", code, e)
	}
}

// The rotation schemes name namespaces per run or per UTC period; a bad scheme or namespace is
// refused.
func TestRotationNamespace(t *testing.T) {
	at := time.Date(2026, 12, 31, 23, 30, 0, 0, time.FixedZone("x", -3*3600)) // 2027-01-01 02:30 UTC
	for scheme, want := range map[string]string{"run": "rd-1", "day": "d-2027-01-01", "week": "w-2026-w53", "month": "m-2027-01"} {
		got, err := rotationNamespace(scheme, "rd-1", at)
		if err != nil || got != want || !sim.NamespacePattern.MatchString(got) {
			t.Errorf("%s: %q %v, want %q", scheme, got, err, want)
		}
	}
	if _, err := rotationNamespace("hourly", "rd-1", at); err == nil {
		t.Error("unknown scheme accepted")
	}
	out := filepath.Join(t.TempDir(), "run")
	if code, _, e := runCLI("seed", "--fixtures", simFixtures, "--out", out, "--namespace", "Bad Name"); code != 1 || !strings.Contains(e, "--namespace") {
		t.Errorf("bad namespace: code %d %s", code, e)
	}
	old := stepsNow
	stepsNow = func() time.Time { return at }
	t.Cleanup(func() { stepsNow = old })
	mustCLI(t, "seed", "--fixtures", filepath.Join(simFixtures, "sim-files-core.yaml"), "--out", out, "--rotate", "month")
	if ns := readRunState(t, out).Namespace; ns != "m-2027-01" {
		t.Errorf("namespace %s", ns)
	}
}

// `emctl fixtures expand` prints the canonical expansion, whose hashes are the ones validate
// prints and the golden tests pin; --out writes it to a file; a directory is refused.
func TestFixturesExpand(t *testing.T) {
	file := filepath.Join(simFixtures, "sim-files-core.yaml")
	code, out, e := runCLI("fixtures", "expand", file)
	if code != 0 {
		t.Fatalf("code %d %s", code, e)
	}
	var x fixture.Expanded
	if err := json.Unmarshal([]byte(out), &x); err != nil {
		t.Fatal(err)
	}
	s, err := fixture.LoadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want, err := expandFor(s)
	if err != nil {
		t.Fatal(err)
	}
	if x.ExpectedHash != want.ExpectedHash || x.SourceHash != want.SourceHash || len(x.Items) != len(want.Items) || len(x.Steps) != len(want.Steps) {
		t.Errorf("expanded %s/%s %d items, want %s/%s %d", x.SourceHash, x.ExpectedHash, len(x.Items), want.SourceHash, want.ExpectedHash, len(want.Items))
	}
	if !strings.Contains(out, `"marker":"EM1-`) {
		t.Error("no markers in the expansion")
	}
	dst := filepath.Join(t.TempDir(), "x.json")
	o := mustCLI(t, "fixtures", "expand", "--out", dst, file)
	b, err := os.ReadFile(dst)
	if err != nil || string(b) != out || !strings.Contains(o, want.ExpectedHash) {
		t.Errorf("--out: %v, line %q", err, o)
	}
	if code, _, e := runCLI("fixtures", "expand", simFixtures); code != 1 || !strings.Contains(e, "not a directory") {
		t.Errorf("directory: code %d %s", code, e)
	}
	if code, _, _ := runCLI("fixtures", "expand"); code != 2 {
		t.Errorf("no path: code %d", code)
	}
}
