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
// cap+1 returns the cap, the item not returned being one COMP-001 finding classed expected under
// the cap (rs-1.4.0, PRD FR-ENG-04): as documented, and the run is PASS.
func TestProbeCapsSimAsDocumented(t *testing.T) {
	code, out, e := runCLI("probe", "caps", "--root", repoRoot)
	if code != 0 {
		t.Fatalf("code %d: %s %s", code, out, e)
	}
	for _, want := range []string{
		"probe    sim-chat-listing-cap (listing cap of 25; simulated behaviour silent-listing-cap): run verdict PASS",
		"cap-n24      seeded    24  expected    24  collected    24  as documented: all 24 returned",
		"cap-n25      seeded    25  expected    25  collected    25  as documented: all 25 returned",
		"cap-n26      seeded    26  expected    25  collected    25  as documented: 25 of 26 returned, 1 not returned (COMP-001 classed expected)",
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
	// The item at position 25 (the 25th) is before the documented cap: never covered, so the run
	// FAILs; the 26th is beyond it and covered.
	if res.Verdict != "FAIL" || res.Containers[1].Covered != 0 || res.Containers[2].Covered != 1 {
		t.Errorf("verdict %s, covered %d / %d", res.Verdict, res.Containers[1].Covered, res.Containers[2].Covered)
	}
	if !strings.Contains(res.Containers[1].Outcome, "missing below the documented cap") {
		t.Errorf("outcome %q", res.Containers[1].Outcome)
	}
}

// Negative: the cap holds its number but drops the wrong item. The count is as documented, yet
// the item missing before the cap is not covered: drift detected, the run FAILs.
func TestProbeCapsSimWrongItemMissing(t *testing.T) {
	c, _ := limits.CapByID(sim.SilentCapID)
	p := sim.NamedProfiles()["seed-item-lost"]
	p.Name, p.SilentListingCap = "cap-and-lost", sim.SilentCapItems
	res, err := runSimCapProbe(context.Background(), repoRoot, c, p)
	if err != nil {
		t.Fatal(err)
	}
	if res.AsDocumented || res.Verdict != "FAIL" {
		t.Fatalf("lost item accepted as the cap: %+v", res)
	}
	// The cap+1 channel lost its oldest message, so the cap let the newest through: 25 returned,
	// exactly the documented count, but the one missing is not beyond the cap.
	n26 := res.Containers[2]
	if n26.Collected != 25 || n26.Expected != 25 || n26.Covered != 0 || n26.AsDocumented ||
		!strings.Contains(n26.Outcome, "1 of the 1 items not returned are not beyond the documented cap") {
		t.Errorf("cap+1 container %+v", n26)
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
// demo` registers the cap in the plan and seals a signed PASS pack whose one finding, the item
// beyond the cap, is classed expected (PRD FR-ENG-04), and it verifies. Under the baseline the
// plan registers no cap.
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
	if len(sum.Packs) != 1 || sum.Packs[0].Verdict != "PASS" || sum.Packs[0].ByRule["COMP-001"] != 1 || sum.Packs[0].Findings != 1 || !sum.Packs[0].Verified {
		t.Fatalf("summary %+v", sum)
	}
	rep := evidence.Verify(sum.Packs[0].Dir, evidence.VerifyOptions{})
	if !rep.OK {
		t.Fatal(rep.Text())
	}
	if l := planOf(t, sum.Packs[0].Dir).Limitations; len(l) != 1 || l[0].ID != sim.SilentCapID || l[0].BeyondListingPosition != sim.SilentCapItems {
		t.Fatalf("plan limitations %+v", l)
	}
	if f := rep.Recomputed.Findings[0]; f.Class != "expected" || f.Limitation != sim.SilentCapID || f.Key != "cap-n26-0025" {
		t.Errorf("finding %+v", f)
	}
	if !strings.Contains(stdout, "plan registers the documented listing cap "+sim.SilentCapID) {
		t.Errorf("stdout %s", stdout)
	}

	// Baseline: nothing is capped, and the plan registers no cap of the simulator.
	base := t.TempDir()
	if code, stdout, e := runCLI("demo", "--fixtures", filepath.Join(repoRoot, "fixtures", "probes", "sim"), "--out", base); code != 0 ||
		strings.Contains(stdout, "listing cap") {
		t.Fatalf("baseline demo: %d %s %s", code, stdout, e)
	}
	dir := filepath.Join(base, "sim-chat-listing-cap")
	if rep := evidence.Verify(dir, evidence.VerifyOptions{}); !rep.OK || len(planOf(t, dir).Limitations) != 0 || rep.Recomputed.Verdict != "PASS" {
		t.Fatalf("baseline: %s, plan limitations %+v", rep.Text(), planOf(t, dir).Limitations)
	}
}

func planOf(t *testing.T, dir string) evidence.Plan {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, evidence.FilePlan)) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	var p evidence.Plan
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	return p
}
