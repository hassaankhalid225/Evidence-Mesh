package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry"
)

func TestFixturesSchema(t *testing.T) {
	code, out, e := runCLI("fixtures", "schema")
	if code != 0 {
		t.Fatalf("code %d: %s", code, e)
	}
	if !bytes.Equal([]byte(out), fixture.Schema()) {
		t.Error("emctl fixtures schema does not print the embedded schema")
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc["$id"] != fixture.SchemaURI {
		t.Errorf("not the FDL schema: %v %v", err, doc["$id"])
	}
	for _, args := range [][]string{{"fixtures"}, {"fixtures", "schema", "extra"}, {"fixtures", "nope"}} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: code %d, want 2", args, code)
		}
	}
}

// copyFixture copies a shipped fixture file into dir, applying replacements (old, new pairs).
func copyFixture(t *testing.T, dir, rel string, replace ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "fixtures", rel))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for i := 0; i+1 < len(replace); i += 2 {
		if !strings.Contains(s, replace[i]) {
			t.Fatalf("%s has no %q", rel, replace[i])
		}
		s = strings.Replace(s, replace[i], replace[i+1], 1)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, filepath.Base(rel))
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFixturesRegisterAndList(t *testing.T) {
	store := t.TempDir()
	sim := filepath.Join("..", "..", "fixtures", "sim")
	code, out, e := runCLI("fixtures", "register", "--store", store, sim)
	if code != 0 || strings.Count(out, "registered  ") != 3 {
		t.Fatalf("code %d: %s\n%s", code, e, out)
	}
	// The same content again: unchanged, exit 0 (idempotent).
	code, out, e = runCLI("fixtures", "register", "--store", store, sim)
	if code != 0 || strings.Count(out, "unchanged   ") != 3 || strings.Contains(out, "registered  ") {
		t.Fatalf("again: code %d: %s\n%s", code, e, out)
	}
	// A comment changes nothing.
	tmp := t.TempDir()
	commented := copyFixture(t, tmp, "sim/sim-files-core.yaml", "apiVersion:", "# a new comment\napiVersion:")
	if code, out, e := runCLI("fixtures", "register", "--store", store, commented); code != 0 || !strings.Contains(out, "unchanged   sim-files-core@1.0.0") {
		t.Fatalf("comment: code %d: %s\n%s", code, e, out)
	}
	// Changed content under the registered version: refused as immutable, nothing written.
	before, err := os.ReadFile(filepath.Join(store, "fixtures.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	changed := copyFixture(t, filepath.Join(tmp, "changed"), "sim/sim-files-core.yaml", "seed: 3", "seed: 4")
	code, _, e = runCLI("fixtures", "register", "--store", store, changed)
	if code != 1 || !strings.Contains(e, "immutable: fixture set sim-files-core@1.0.0 is already registered with other content") ||
		!strings.Contains(e, "new metadata.version") {
		t.Fatalf("changed content: code %d: %s", code, e)
	}
	if after, _ := os.ReadFile(filepath.Join(store, "fixtures.jsonl")); string(after) != string(before) {
		t.Error("a refused registration changed the registry file")
	}
	// The same change with a new version registers.
	bumped := copyFixture(t, filepath.Join(tmp, "bumped"), "sim/sim-files-core.yaml", "seed: 3", "seed: 4", "version: 1.0.0", "version: 1.0.1")
	if code, out, e := runCLI("fixtures", "register", "--store", store, bumped); code != 0 || !strings.Contains(out, "registered  sim-files-core@1.0.1") {
		t.Fatalf("bumped: code %d: %s\n%s", code, e, out)
	}
	// An invalid fixture is not registered.
	bad := copyFixture(t, filepath.Join(tmp, "bad"), "sim/sim-files-core.yaml", "version: 1.0.0", "version: 2.0.0", "kind: file.document", "kind: file.nothing")
	if code, _, e := runCLI("fixtures", "register", "--store", store, bad); code != 1 || !strings.Contains(e, "sim-files-core@2.0.0") {
		t.Fatalf("invalid: code %d: %s", code, e)
	}

	code, out, e = runCLI("fixtures", "list", "--store", store)
	if code != 0 {
		t.Fatal(e)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	want := []string{"sim-chat-core@1.0.0", "sim-files-core@1.0.0", "sim-files-core@1.0.1", "sim-mail-core@1.0.0"}
	if len(lines) != len(want) {
		t.Fatalf("list:\n%s", out)
	}
	for i, w := range want {
		if !strings.HasPrefix(lines[i], w+" ") {
			t.Errorf("line %d %q, want %s", i, lines[i], w)
		}
	}
	code, out, _ = runCLI("fixtures", "list", "--store", store, "--json")
	var es []registry.Entry
	if code != 0 || json.Unmarshal([]byte(out), &es) != nil || len(es) != 4 || es[0].ID() != "sim-chat-core@1.0.0" {
		t.Fatalf("list --json: %d %s", code, out)
	}
	if code, out, _ := runCLI("fixtures", "list", "--store", t.TempDir(), "--json"); code != 0 || strings.TrimSpace(out) != "[]" {
		t.Errorf("empty registry: %d %q", code, out)
	}
}

func TestFixturesRegisterUsage(t *testing.T) {
	store := t.TempDir()
	sim := filepath.Join("..", "..", "fixtures", "sim")
	for _, args := range [][]string{
		{"fixtures", "register", sim},                                              // no registry
		{"fixtures", "register", "--store", store},                                 // no paths
		{"fixtures", "register", "--store", store, "--registry-dsn-env", "X", sim}, // both
		{"fixtures", "list"},
		{"fixtures", "list", "--store", store, "extra"},
	} {
		if code, _, e := runCLI(args...); code != 2 {
			t.Errorf("%v: code %d (%s), want 2", args, code, e)
		}
	}
	t.Setenv("EM_TEST_REGISTRY_DSN", "")
	for _, c := range []struct{ flag, want string }{
		{"postgres://u:pw@127.0.0.1:1/db", "NAME of an environment variable"},
		{"EM_TEST_REGISTRY_DSN", "EM_TEST_REGISTRY_DSN is empty or not set"},
	} {
		code, out, e := runCLI("fixtures", "list", "--registry-dsn-env", c.flag)
		if code != 1 || !strings.Contains(e, c.want) || strings.Contains(out+e, "pw@") {
			t.Errorf("%s: code %d stderr %q", c.flag, code, e)
		}
	}
	if code, _, _ := runCLI("fixtures", "list", "--store", filepath.Join(store, "missing")); code != 1 {
		t.Errorf("missing store: code %d", code)
	}
}

// emctl demo --store registers its sets before seeding: a set changed under a registered version
// stops the run, and nothing is added to the ledger or the run store (PRD FR-FIX-04).
func TestDemoRefusesChangedFixtureVersion(t *testing.T) {
	dir := t.TempDir()
	fx := filepath.Join(dir, "fixtures")
	copyFixture(t, fx, "sim/sim-files-core.yaml")
	store := filepath.Join(dir, "store")
	if code, out, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--store", store); code != 0 || !strings.Contains(out, "registered  sim-files-core@1.0.0") {
		t.Fatalf("first run: %d %s\n%s", code, e, out)
	}
	ledger, err := os.ReadFile(filepath.Join(store, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	runs, _ := os.ReadDir(filepath.Join(store, "runs"))
	copyFixture(t, fx, "sim/sim-files-core.yaml", "seed: 3", "seed: 9")
	code, out, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--store", store)
	if code != 1 || !strings.Contains(e, "immutable: fixture set sim-files-core@1.0.0") || strings.Contains(out, "seeded") {
		t.Fatalf("changed set: code %d\nstderr %s\nstdout %s", code, e, out)
	}
	if after, _ := os.ReadFile(filepath.Join(store, "ledger.jsonl")); string(after) != string(ledger) {
		t.Error("the refused run changed the ledger")
	}
	if after, _ := os.ReadDir(filepath.Join(store, "runs")); len(after) != len(runs) {
		t.Errorf("runs %d → %d", len(runs), len(after))
	}
	// Unchanged content runs again; the registry is not rewritten.
	copyFixture(t, fx, "sim/sim-files-core.yaml")
	if code, out, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--store", store); code != 0 || strings.Contains(out, "registered  ") {
		t.Fatalf("same content again: %d %s\n%s", code, e, out)
	}
}

// emctl schedule registers the sets of its streams at start-up and refuses to start when one
// changed under a registered version.
func TestScheduleRefusesChangedFixtureVersion(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	fx := copyFixture(t, filepath.Join(dir, "fx"), "sim/sim-files-core.yaml")
	spec := writeSpec(t, dir, "files", "{name: files, fixture: "+fx+", provider: sim, interval: 24h, lockKey: t1}")
	if code, out, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z"); code != 0 || !strings.Contains(out, "registered  sim-files-core@1.0.0") {
		t.Fatalf("first pass: %d %s\n%s", code, e, out)
	}
	copyFixture(t, filepath.Join(dir, "fx"), "sim/sim-files-core.yaml", "seed: 3", "seed: 5")
	code, out, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-16T09:00:00Z")
	if code != 1 || !strings.Contains(e, "immutable: fixture set sim-files-core@1.0.0") || strings.Contains(out, "start    run") {
		t.Fatalf("changed set: code %d\nstderr %s\nstdout %s", code, e, out)
	}
}

// TestPostgresFixturesRegister: the same registration rules with the PostgreSQL registry, whose
// DSN is never echoed. Skipped unless EVIDENCEMESH_TEST_POSTGRES_DSN is set
// (scripts/test-postgres.sh).
func TestPostgresFixturesRegister(t *testing.T) {
	_, _ = postgresSchema(t, "emctl_registry")
	pg := []string{"--registry-dsn-env", "EM_TEST_QUEUE_DSN"}
	sim := filepath.Join("..", "..", "fixtures", "sim")
	code, out, e := runCLI(append(append([]string{"fixtures", "register"}, pg...), sim)...)
	if code != 0 || strings.Count(out, "registered  ") != 3 {
		t.Fatalf("code %d: %s\n%s", code, e, out)
	}
	if code, out, e := runCLI(append(append([]string{"fixtures", "register"}, pg...), sim)...); code != 0 || strings.Count(out, "unchanged   ") != 3 {
		t.Fatalf("again: code %d: %s\n%s", code, e, out)
	}
	changed := copyFixture(t, t.TempDir(), "sim/sim-files-core.yaml", "seed: 3", "seed: 4")
	code, out, e = runCLI(append(append([]string{"fixtures", "register"}, pg...), changed)...)
	if code != 1 || !strings.Contains(e, "immutable: fixture set sim-files-core@1.0.0") {
		t.Fatalf("changed: code %d: %s", code, e)
	}
	dsn := os.Getenv("EM_TEST_QUEUE_DSN")
	if strings.Contains(out+e, dsn) {
		t.Error("output contains the DSN")
	}
	code, out, _ = runCLI(append([]string{"fixtures", "list", "--json"}, pg...)...)
	var es []registry.Entry
	if code != 0 || json.Unmarshal([]byte(out), &es) != nil || len(es) != 3 || es[1].ID() != "sim-files-core@1.0.0" {
		t.Fatalf("list: %d %s", code, out)
	}
	// The file registry of a store and the database agree entry for entry.
	store := t.TempDir()
	if code, _, e := runCLI("fixtures", "register", "--store", store, sim); code != 0 {
		t.Fatal(e)
	}
	_, fileOut, _ := runCLI("fixtures", "list", "--store", store, "--json")
	if fileOut != out {
		t.Errorf("file and PostgreSQL registries differ:\n%s\n%s", fileOut, out)
	}
}
