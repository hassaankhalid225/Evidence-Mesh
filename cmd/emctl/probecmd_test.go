package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/limits"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

const repoRoot = "../.."

// Under the profile whose silent cap the registry documents, cap-1 and cap return everything and
// cap+1 returns the cap, the item not returned being one COMP-001 finding: as documented.
func TestProbeCapsSimAsDocumented(t *testing.T) {
	code, out, e := runCLI("probe", "caps", "--root", repoRoot)
	if code != 0 {
		t.Fatalf("code %d: %s %s", code, out, e)
	}
	for _, want := range []string{
		"probe    sim-chat-listing-cap (listing cap of 25; simulated behaviour silent-listing-cap): run verdict FAIL",
		"cap-n24      seeded    24  expected    24  collected    24  as documented: all 24 returned",
		"cap-n25      seeded    25  expected    25  collected    25  as documented: all 25 returned",
		"cap-n26      seeded    26  expected    25  collected    25  as documented: 25 of 26 returned, 1 not returned (COMP-001)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// Negative: the baseline has no cap, so the cap+1 container returns more than the registry
// documents and the probe reports drift (exit status 1); cap-1 and cap still pass.
func TestProbeCapsSimCapNotObserved(t *testing.T) {
	code, out, e := runCLI("probe", "caps", "--root", repoRoot, "--drift", "baseline", "--json")
	if code != 1 || !strings.Contains(e, "drift detected") {
		t.Fatalf("code %d: %s", code, e)
	}
	var rep probeReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Probes) != 1 || rep.Probes[0].Verdict != "PASS" || rep.Probes[0].AsDocumented {
		t.Fatalf("report %+v", rep)
	}
	pcs := rep.Probes[0].Containers
	if !pcs[0].AsDocumented || !pcs[1].AsDocumented || pcs[2].AsDocumented || pcs[2].Collected != 26 || len(pcs[2].Findings) != 0 {
		t.Fatalf("containers %+v", pcs)
	}
}

// Negative: a silent cap that moved below the documented number shows in the cap container too.
func TestProbeCapsSimCapMoved(t *testing.T) {
	c, _ := limits.CapByID(sim.SilentCapID)
	p := sim.DefaultProfile()
	p.Name, p.SilentListingCap = "cap-moved", sim.SilentCapItems-1
	res, err := runSimCapProbe(context.Background(), repoRoot, c, p)
	if err != nil {
		t.Fatal(err)
	}
	var got []bool
	for _, pc := range res.Containers {
		got = append(got, pc.AsDocumented)
	}
	if res.AsDocumented || !slices.Equal(got, []bool{true, false, false}) {
		t.Fatalf("as documented per container %v: %+v", got, res)
	}
	if res.Containers[1].Findings["COMP-001"] != 1 || res.Containers[2].Findings["COMP-001"] != 2 {
		t.Errorf("findings %+v", res.Containers)
	}
}

// The probe report is deterministic: two runs give byte-identical JSON.
func TestProbeCapsDeterministic(t *testing.T) {
	_, a, _ := runCLI("probe", "caps", "--root", repoRoot, "--json")
	_, b, _ := runCLI("probe", "caps", "--root", repoRoot, "--json")
	if a == "" || a != b {
		t.Fatalf("runs differ:\n%s\n---\n%s", a, b)
	}
}

func TestProbeCapsCoverageAndUsage(t *testing.T) {
	code, out, e := runCLI("probe", "caps", "--coverage", "--root", repoRoot)
	if code != 0 {
		t.Fatalf("coverage: %d %s", code, e)
	}
	for _, c := range limits.Caps() {
		if !strings.Contains(out, "covered  "+c.ID) {
			t.Errorf("coverage report misses %s:\n%s", c.ID, out)
		}
	}
	// Without the probe fixtures the coverage check fails.
	if code, _, e := runCLI("probe", "caps", "--coverage", "--root", t.TempDir()); code != 1 || !strings.Contains(e, "FR-FIX-05") {
		t.Errorf("coverage without fixtures: %d %s", code, e)
	}
	if code, _, e := runCLI("probe", "caps", "--provider", "m365", "--root", repoRoot); code != 1 || !strings.Contains(e, "live test tenant") {
		t.Errorf("m365 offline: %d %s", code, e)
	}
	if code, _, _ := runCLI("probe"); code != 2 {
		t.Error("no subcommand accepted")
	}
	if code, _, _ := runCLI("probe", "caps", "extra"); code != 2 {
		t.Error("extra argument accepted")
	}
	if code, _, _ := runCLI("probe", "caps", "--root", repoRoot, "--drift", "nope"); code != 1 {
		t.Error("unknown profile accepted")
	}
}

// `emctl fixtures validate` refuses a probe whose number differs from the registry cap it names.
func TestFixturesValidateChecksCapProbes(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot, "fixtures", "probes", "sim", "sim-chat-listing-cap.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte(strings.Replace(string(src), "items: 25", "items: 24", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("fixtures", "validate", bad); code != 1 || !strings.Contains(e, "is 25 items, the generator says 24") {
		t.Errorf("code %d: %s", code, e)
	}
	if code, out, e := runCLI("fixtures", "validate", filepath.Join(repoRoot, "fixtures", "probes")+"/sim"); code != 0 || !strings.Contains(out, "sim-chat-listing-cap") {
		t.Errorf("shipped probe: %d %s %s", code, out, e)
	}
}

// The probe fixture runs through the normal pipeline too: under the silent-cap profile `emctl
// demo` seals a signed FAIL pack whose one finding is the item beyond the cap, and it verifies.
func TestDemoOnCapProbeSealsVerifiablePack(t *testing.T) {
	out := t.TempDir()
	code, stdout, e := runCLI("demo", "--fixtures", filepath.Join(repoRoot, "fixtures", "probes", "sim"), "--out", out, "--drift", sim.SilentCapProfile)
	if code != 0 {
		t.Fatalf("demo: %d %s %s", code, stdout, e)
	}
	b, err := os.ReadFile(filepath.Join(out, "summary.json")) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	var sum demoSummary
	if err := json.Unmarshal(b, &sum); err != nil {
		t.Fatal(err)
	}
	if len(sum.Packs) != 1 || sum.Packs[0].Verdict != "FAIL" || sum.Packs[0].ByRule["COMP-001"] != 1 || sum.Packs[0].Findings != 1 || !sum.Packs[0].Verified {
		t.Fatalf("summary %+v", sum)
	}
	if rep := evidence.Verify(sum.Packs[0].Dir, evidence.VerifyOptions{}); !rep.OK {
		t.Fatal(rep.Text())
	}
}
