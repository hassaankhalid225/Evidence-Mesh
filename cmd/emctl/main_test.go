package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

func runCLI(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestUsageAndUnknownCommand(t *testing.T) {
	if code, _, e := runCLI(); code != 2 || !strings.Contains(e, "commands:") {
		t.Errorf("no args: code %d stderr %q", code, e)
	}
	if code, _, _ := runCLI("nope"); code != 2 {
		t.Errorf("unknown command: code %d", code)
	}
	if code, _, _ := runCLI("demo", "--drift", "no-such-profile", "--out", t.TempDir()); code != 1 {
		t.Errorf("bad drift profile: code %d", code)
	}
}

func TestFixturesValidate(t *testing.T) {
	code, out, e := runCLI("fixtures", "validate", filepath.Join("..", "..", "fixtures", "sim"))
	if code != 0 {
		t.Fatalf("code %d: %s", code, e)
	}
	if strings.Count(out, "ok  ") != 3 {
		t.Errorf("expected 3 valid sets, got:\n%s", out)
	}
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(bad, []byte("apiVersion: evidencemesh.io/v1\nkind: FixtureSet\nmetadata: {name: x}\nunknownKey: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runCLI("fixtures", "validate", bad); code != 1 {
		t.Errorf("invalid fixture accepted: code %d", code)
	}

	// Synthetic content (FR-FIX-06): an address on a test tenant domain is refused unless the
	// domain is passed explicitly. The domain is invented for the test.
	src, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "sim", "sim-mail-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	tenant := filepath.Join(t.TempDir(), "tenant.yaml")
	if err := os.WriteFile(tenant, []byte(strings.Replace(string(src), "from: alice@example.test", "from: alice@em-test-tenant.zz", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("fixtures", "validate", tenant); code != 1 || !strings.Contains(e, "FDL-EMAIL-DOMAIN") {
		t.Errorf("tenant address without --tenant-domain: code %d, %s", code, e)
	}
	if code, _, e := runCLI("fixtures", "validate", "--tenant-domain", "em-test-tenant.zz", tenant); code != 0 {
		t.Errorf("tenant address with --tenant-domain: code %d, %s", code, e)
	}
	if code, _, _ := runCLI("fixtures", "validate", "--tenant-domain", "NOT A DOMAIN", tenant); code != 1 {
		t.Errorf("bad --tenant-domain: code %d", code)
	}
	if code, _, _ := runCLI("fixtures", "validate", "--tenant-domain", "em-test-tenant.zz"); code != 2 {
		t.Errorf("no path: code %d", code)
	}
}

func TestKeygenRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	if code, _, e := runCLI("keygen", "--out", dir); code != 0 {
		t.Fatalf("keygen: %s", e)
	}
	if code, _, _ := runCLI("keygen", "--out", dir); code != 1 {
		t.Errorf("second keygen should fail, code %d", code)
	}
}

func TestDemoDriftDetected(t *testing.T) {
	out := t.TempDir()
	code, _, e := runCLI("demo", "--fixtures", filepath.Join("..", "..", "fixtures", "sim"), "--out", out, "--drift", "reactions-dropped")
	if code != 0 {
		t.Fatalf("demo: %s", e)
	}
	b, err := os.ReadFile(filepath.Join(out, "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s demoSummary
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s.Verdict != "FAIL" {
		t.Errorf("overall verdict %s, want FAIL", s.Verdict)
	}
	for _, p := range s.Packs {
		if !p.Verified {
			t.Errorf("%s pack did not verify", p.Set)
		}
		if p.Set == "sim-chat-core" && p.ByRule["COMP-004"] == 0 {
			t.Errorf("COMP-004 expected for reactions-dropped, got %v", p.ByRule)
		}
	}
}

func TestDriftLedgerAcrossRuns(t *testing.T) {
	dir := t.TempDir()
	ledger := filepath.Join(dir, "ledger.jsonl")
	fx := filepath.Join("..", "..", "fixtures", "sim")
	var outs []string
	for _, p := range []string{"reactions-dropped", "reactions-dropped", "baseline"} {
		code, out, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "runs"), "--ledger", ledger, "--drift", p)
		if code != 0 {
			t.Fatalf("demo %s: %s", p, e)
		}
		outs = append(outs, out)
	}
	for i, want := range []string{"new        -> suspected", "suspected  -> confirmed", "confirmed  -> resolved"} {
		if !strings.Contains(outs[i], want) || !strings.Contains(outs[i], "COMP-004") {
			t.Errorf("run %d: want %q for COMP-004 in:\n%s", i+1, want, outs[i])
		}
	}
	code, out, e := runCLI("drift", "--ledger", ledger)
	if code != 0 || !strings.Contains(out, "no open drift issues") {
		t.Errorf("drift: code %d out %q err %q", code, out, e)
	}
}

func TestStoreAndBundle(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	fx := filepath.Join(dir, "fixtures") // one fixture set keeps the test fast
	src, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "sim", "sim-chat-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fx, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx, "sim-chat-core.yaml"), src, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"baseline", "edit-flag-removed"} {
		if code, _, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--store", store, "--drift", p); code != 0 {
			t.Fatalf("demo %s: %s", p, e)
		}
	}
	runs, err := os.ReadDir(filepath.Join(store, "runs"))
	if err != nil || len(runs) != 2 {
		t.Fatalf("store runs = %v (%v), want 2 run packs and no pending dirs", runs, err)
	}
	for _, f := range []string{"ledger.jsonl", "keys/signing-key.pem", "keys/dev-tsa-root.pem"} {
		if _, err := os.Stat(filepath.Join(store, f)); err != nil {
			t.Errorf("store lacks %s: %v", f, err)
		}
	}
	if code, _, _ := runCLI("demo", "--fixtures", fx, "--out", dir, "--store", store, "--ledger", "x"); code == 0 {
		t.Error("--store with --ledger accepted")
	}
	if code, _, _ := runCLI("bundle", "--store", store); code != 2 {
		t.Errorf("bundle without --out: code %d, want 2", code)
	}
	out := filepath.Join(dir, "period")
	code, o, e := runCLI("bundle", "--store", store, "--out", out)
	if code != 0 || !strings.Contains(o, "2 runs") || !strings.Contains(o, "FAIL 1") {
		t.Fatalf("bundle: code %d out %q err %q", code, o, e)
	}
	if code, _, _ := runCLI("bundle", "--store", store, "--out", out); code == 0 {
		t.Error("bundle overwrote an existing output directory")
	}
	if code, _, e := runCLI("bundle", "--store", store, "--out", filepath.Join(dir, "p3"), "--to", "2026-12-02T00:00:00.5Z"); code == 0 || !strings.Contains(e, "whole seconds") {
		t.Errorf("fractional --to accepted: %d %q", code, e)
	}
	if code, _, _ := runCLI("bundle", "--store", store, "--out", filepath.Join(dir, "p2"), "--to", "not-a-time"); code == 0 {
		t.Error("bad --to accepted")
	}
	if _, err := os.Stat(filepath.Join(out, "bundle.json")); err != nil {
		t.Fatal(err)
	}
	var idx struct {
		Runs []struct{ RunID string } `json:"runs"`
	}
	b, err := os.ReadFile(filepath.Join(out, "bundle.json")) // #nosec G304 -- test temp dir
	if err != nil || json.Unmarshal(b, &idx) != nil || len(idx.Runs) != 2 {
		t.Fatalf("bundle.json runs = %+v (%v)", idx.Runs, err)
	}
}

// Each fixture is validated against the catalogue of the provider it names.
func TestFixturesValidateUsesProviderCatalogue(t *testing.T) {
	code, out, e := runCLI("fixtures", "validate", filepath.Join("..", "..", "fixtures", "m365"))
	if code != 0 || !strings.Contains(out, "m365-mail-core") {
		t.Fatalf("m365 fixtures: code %d out %q err %q", code, out, e)
	}
	code, out, e = runCLI("fixtures", "validate", filepath.Join("..", "..", "fixtures", "slack"))
	if code != 0 || !strings.Contains(out, "slack-messages-core") {
		t.Fatalf("slack fixtures: code %d out %q err %q", code, out, e)
	}
	code, out, e = runCLI("fixtures", "validate", filepath.Join("..", "..", "fixtures", "gmail"))
	if code != 0 || !strings.Contains(out, "gmail-messages-core") {
		t.Fatalf("gmail fixtures: code %d out %q err %q", code, out, e)
	}
	dir := t.TempDir()
	src, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "sim", "sim-mail-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	bad := strings.Replace(string(src), "provider: sim", "provider: nowhere", 1)
	if err := os.WriteFile(filepath.Join(dir, "x.yaml"), []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("fixtures", "validate", dir); code == 0 || !strings.Contains(e, "unknown provider") {
		t.Fatalf("unknown provider accepted: code %d err %q", code, e)
	}
}

func TestLimitationsCommand(t *testing.T) {
	code, out, e := runCLI("limitations")
	if code != 0 || !strings.Contains(out, "Registry **`lr-") || !strings.Contains(out, "m365-mail-immutable-id-archive") {
		t.Fatalf("markdown: %d %q %q", code, out, e)
	}
	code, out, _ = runCLI("limitations", "--json")
	if code != 0 || !strings.Contains(out, `"hash": "sha256:`) || !strings.Contains(out, `"rule": "ID-001"`) {
		t.Fatalf("json: %d %q", code, out)
	}
	dir := t.TempDir()
	doc := filepath.Join(dir, "L.md")
	if err := os.WriteFile(doc, []byte("# x\n<!-- BEGIN GENERATED LIMITATIONS REGISTRY (emctl limitations) -->\nOLD-GENERATED-TABLE\n<!-- END GENERATED LIMITATIONS REGISTRY -->\ntail\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("limitations", "--write", doc); code != 0 {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(doc) // #nosec G304 -- test temp dir
	if strings.Contains(string(b), "OLD-GENERATED-TABLE") || !strings.HasSuffix(string(b), "tail\n") || !strings.Contains(string(b), "ID-001") {
		t.Errorf("written: %s", b)
	}
	if err := os.WriteFile(doc, []byte("no markers"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runCLI("limitations", "--write", doc); code != 1 {
		t.Error("no markers accepted")
	}
	if code, _, _ := runCLI("limitations", "--json", "--write", doc); code != 2 {
		t.Error("both flags accepted")
	}
}

// PRD FR-SEED-05 through emctl: a provider regression that drops items from the listing is
// suspected, then confirmed, and its ledger entries and confirmed alert show the stability
// re-read found the items still present; a run in between that loses seeded items during
// collection is labelled tenant-instability-suspected, is SEED_INCOMPLETE and changes no drift
// state; the alert says so.
func TestDemoStabilityReRead(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	fx := filepath.Join(dir, "fixtures")
	src, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "sim", "sim-chat-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fx, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx, "sim-chat-core.yaml"), src, 0o600); err != nil {
		t.Fatal(err)
	}
	var outs []string
	for _, p := range []string{"page-off-by-one", "seed-item-lost-during-collection", "page-off-by-one"} {
		code, out, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--store", store, "--drift", p)
		if code != 0 {
			t.Fatalf("demo %s: %s", p, e)
		}
		outs = append(outs, out)
	}
	if !strings.Contains(outs[0], "still present") || !strings.Contains(outs[0], "new        -> suspected") {
		t.Errorf("first run:\n%s", outs[0])
	}
	if !strings.Contains(outs[1], "verdict SEED_INCOMPLETE") || !strings.Contains(outs[1], "tenant-instability-suspected") ||
		strings.Contains(outs[1], "drift ") {
		t.Errorf("tenant-instability run:\n%s", outs[1])
	}
	if !strings.Contains(outs[2], "suspected  -> confirmed") {
		t.Errorf("third run should confirm:\n%s", outs[2])
	}
	raw, err := os.ReadFile(filepath.Join(store, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], `"stabilityVerified":[`) || !strings.Contains(lines[1], `"tenantInstability":[`) ||
		!strings.Contains(lines[2], `"stabilityVerified":true`) {
		t.Errorf("ledger lacks the stability re-read evidence:\n%s", raw)
	}
	code, out, e := runCLI("alerts", "--store", store, "--min-severity", "medium")
	if code != 0 || !strings.Contains(out, "tenant-instability-suspected") || !strings.Contains(out, "stability re-read") {
		t.Errorf("alerts: %d %s %s", code, out, e)
	}
}

// A seeded item lost from the tenant after seeding: the run is SEED_INCOMPLETE (never FAIL), its
// pack verifies, the drift state is neither advanced nor reset (FR-DRF-03), an ops alert names
// the lost items, and the period pack counts the run as inconclusive.
func TestDemoSeedItemLost(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	fx := filepath.Join(dir, "fixtures")
	src, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "sim", "sim-chat-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fx, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx, "sim-chat-core.yaml"), src, 0o600); err != nil {
		t.Fatal(err)
	}
	var outs []string
	for _, p := range []string{"reactions-dropped", "seed-item-lost", "reactions-dropped"} {
		code, out, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--store", store, "--drift", p)
		if code != 0 {
			t.Fatalf("demo %s: %s", p, e)
		}
		outs = append(outs, out)
	}
	b, err := os.ReadFile(filepath.Join(dir, "out", "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(outs[1], "verdict SEED_INCOMPLETE") || strings.Contains(outs[1], "drift ") {
		t.Errorf("seed-item-lost run:\n%s", outs[1])
	}
	// Without FR-DRF-03 the lost-seed run would have resolved COMP-004 and the third run would be
	// "suspected" again.
	if !strings.Contains(outs[2], "suspected  -> confirmed") {
		t.Errorf("third run should confirm the drift seen before the SEED_INCOMPLETE run:\n%s", outs[2])
	}
	var s demoSummary
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s.Verdict != "FAIL" { // the last run (reactions-dropped)
		t.Errorf("last summary %s", s.Verdict)
	}

	code, out, e := runCLI("alerts", "--store", store, "--min-severity", "medium")
	if code != 0 || !strings.Contains(out, "SEED_INCOMPLETE") || !strings.Contains(out, "re-seed") {
		t.Errorf("alerts: %d %s %s", code, out, e)
	}
	period := filepath.Join(dir, "period")
	if code, out, e := runCLI("bundle", "--store", store, "--out", period); code != 0 || !strings.Contains(out, "INCONCLUSIVE 1") {
		t.Errorf("bundle: %d %s %s", code, out, e)
	}
}

// A customer requirement profile is applied to the plan's acceptance criteria: its ID and hash
// are pre-registered, and a criterion it names that the plan does not have is refused.
func TestDemoRequirementProfile(t *testing.T) {
	dir := t.TempDir()
	fx := filepath.Join(dir, "fixtures")
	src, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "sim", "sim-chat-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fx, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx, "sim-chat-core.yaml"), src, 0o600); err != nil {
		t.Fatal(err)
	}
	write := func(name, doc string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("good.json", `{"schema":"`+evidence.RequirementProfileSchema+`","profileId":"rp-1","criteria":[{"id":"AC-COMP-004","requirement":"UR-3","maxFindings":5}]}`)
	out := filepath.Join(dir, "out")
	if code, _, e := runCLI("demo", "--fixtures", fx, "--out", out, "--drift", "reactions-dropped", "--requirement-profile", good); code != 0 {
		t.Fatalf("demo: %s", e)
	}
	b, err := os.ReadFile(filepath.Join(out, "sim-chat-core", evidence.FilePlan))
	if err != nil {
		t.Fatal(err)
	}
	var plan evidence.Plan
	if err := json.Unmarshal(b, &plan); err != nil {
		t.Fatal(err)
	}
	if ac := plan.AssertionCriteria; ac == nil || ac.Profile == nil || ac.Profile.ID != "rp-1" {
		t.Fatalf("plan criteria %+v", plan.AssertionCriteria)
	}
	bad := write("bad.json", `{"schema":"`+evidence.RequirementProfileSchema+`","profileId":"rp-2","criteria":[{"id":"AC-NOPE"}]}`)
	if code, _, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out2"), "--requirement-profile", bad); code == 0 || !strings.Contains(e, "AC-NOPE") {
		t.Errorf("unknown criterion accepted: code %d, %s", code, e)
	}
}

// emctl demo --path-b export runs every fixture set through both official paths (ADR-0017): with
// export-drops-item, path A passes, path B and the comparison fail, and the packs verify.
func TestDemoDualPath(t *testing.T) {
	if code, _, e := runCLI("demo", "--path-b", "delta", "--out", t.TempDir()); code != 1 || !strings.Contains(e, "second official path") {
		t.Fatalf("unknown --path-b: code %d err %q", code, e)
	}
	dir := t.TempDir()
	fx := filepath.Join(dir, "fx")
	if err := os.MkdirAll(fx, 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "sim", "sim-files-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx, "sim-files-core.yaml"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--path-b", "export", "--drift", "export-drops-item")
	if code != 0 {
		t.Fatalf("demo: code %d err %s", code, e)
	}
	for _, want := range []string{"path A sim-list-all (list), path B sim-export-all (export)", "verdict FAIL",
		"path A sim-list-all (list): PASS; path B sim-export-all (export): FAIL", "only by A", "self-check: verified"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}
