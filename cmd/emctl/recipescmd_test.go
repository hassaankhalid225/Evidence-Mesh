package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/recipe"
)

func TestRecipesCommand(t *testing.T) {
	code, out, e := runCLI("recipes", "list")
	if code != 0 || strings.Count(out, "\n") != 10 || !strings.Contains(out, "m365-mail-list.yaml") || !strings.Contains(out, "2c88785a133fa2f76d54c013bdae48f664cefb4d132ef3288b55c76552eaea3c") {
		t.Fatalf("list: %d %q %q", code, out, e)
	}
	code, out, _ = runCLI("recipes", "show", "sim-list-all", "chat")
	if code != 0 || !strings.Contains(out, `"endpoint": "GET /api/containers/{containerId}/items"`) || !strings.Contains(out, `"settleMillis": 2000`) {
		t.Fatalf("show: %d %q", code, out)
	}
	if code, _, _ := runCLI("recipes", "show", "sim-list-all", "video"); code != 1 {
		t.Errorf("show unknown: code %d", code)
	}
	code, out, _ = runCLI("recipes", "schema")
	var schema map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &schema) != nil || schema["$id"] != recipe.SchemaURI {
		t.Fatalf("schema: %d %.200q", code, out)
	}
	dir := t.TempDir()
	good, err := recipe.BuiltinFileBytes("slack-history.yaml")
	if err != nil {
		t.Fatal(err)
	}
	gp, bp := filepath.Join(dir, "good.yaml"), filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(gp, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bp, []byte(strings.Replace(string(good), "pageSize: 100", "pageSize: 5000", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runCLI("recipes", "validate", gp)
	if code != 0 || !strings.HasPrefix(out, "ok    ") {
		t.Fatalf("validate good: %d %q", code, out)
	}
	code, out, _ = runCLI("recipes", "validate", gp, bp)
	if code != 1 || !strings.Contains(out, "FAIL  "+bp) || !strings.Contains(out, "pageSize must be 1..999") {
		t.Fatalf("validate bad: %d %q", code, out)
	}
	for _, args := range [][]string{{"recipes"}, {"recipes", "nope"}, {"recipes", "list", "x"}, {"recipes", "validate"}, {"recipes", "show", "x"}} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: code %d", args, code)
		}
	}
}

// emctl demo --recipe collects with a recipe document: the plan records it (and its hash in the
// manifest), and a recipe for another evidence type or provider is refused before anything runs.
func TestDemoWithRecipeFile(t *testing.T) {
	dir := t.TempDir()
	fx := filepath.Join(dir, "fixtures")
	copyFixture(t, fx, "sim/sim-files-core.yaml")
	b, err := recipe.BuiltinFileBytes("sim-list-all-files.yaml")
	if err != nil {
		t.Fatal(err)
	}
	custom := strings.Replace(strings.Replace(string(b), "name: sim-list-all", "name: sim-list-small-pages", 1), "pageSize: 10", "pageSize: 1", 1)
	rp := filepath.Join(dir, "r.yaml")
	if err := os.WriteFile(rp, []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if code, o, e := runCLI("demo", "--fixtures", fx, "--out", out, "--recipe", rp); code != 0 {
		t.Fatalf("demo: %d %s\n%s", code, e, o)
	}
	raw, err := os.ReadFile(filepath.Join(out, "sim-files-core", evidence.FilePlan))
	if err != nil {
		t.Fatal(err)
	}
	var p evidence.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if p.Recipe.Name != "sim-list-small-pages" || p.Recipe.PageSize != 1 || p.Recipe.SettleMillis != 2000 || p.LimitationsRegistry == nil {
		t.Errorf("plan recipe %+v registry %v", p.Recipe, p.LimitationsRegistry)
	}
	other := filepath.Join(dir, "chat.yaml")
	cb, _ := recipe.BuiltinFileBytes("sim-list-all-chat.yaml")
	if err := os.WriteFile(other, cb, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("demo", "--fixtures", fx, "--out", out, "--recipe", other); code != 1 || !strings.Contains(e, `collects evidence type "chat"`) {
		t.Errorf("other evidence type: %d %q", code, e)
	}
	slack := filepath.Join(dir, "slack.yaml")
	sb, _ := recipe.BuiltinFileBytes("slack-history.yaml")
	if err := os.WriteFile(slack, sb, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("demo", "--fixtures", fx, "--out", out, "--recipe", slack); code != 1 || !strings.Contains(e, "runs against the simulator") {
		t.Errorf("other provider: %d %q", code, e)
	}
}
