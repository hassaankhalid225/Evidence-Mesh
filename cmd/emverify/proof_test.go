package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// writeProof exports the proof of one leaf of run i and returns its path and the item's key.
func writeProof(t *testing.T, e *bundletest.Env, i int, tree string, leaf int) (string, string) {
	t.Helper()
	dir := e.Store.RunDir(e.Runs[i])
	p, err := evidence.BuildItemProofFS(os.DirFS(dir), evidence.ItemSelector{Tree: tree, Index: leaf})
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "item.proof.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	var it model.Item
	if err := json.Unmarshal(p.Item, &it); err != nil {
		t.Fatal(err)
	}
	var man evidence.Manifest
	mb, err := os.ReadFile(filepath.Join(dir, evidence.FileManifest)) // #nosec G304 -- test temp dir
	if err != nil || json.Unmarshal(mb, &man) != nil {
		t.Fatal(err)
	}
	return path, evidence.ItemKey(it, man.Fixture.SourceHash)
}

func TestProofExitCodes(t *testing.T) {
	e := bundletest.New(t)
	e.Run(t, bundletest.T0, sim.DefaultProfile())
	e.Run(t, bundletest.T0.Add(time.Hour), sim.DefaultProfile())
	trust := trustFiles(t, e)
	proof, key := writeProof(t, e, 0, evidence.TreeCollection, 3)
	if key == "" {
		t.Fatal("collected item without a fixture key")
	}
	call := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(append(append([]string{}, trust...), args...), &out, &errb)
		return code, out.String(), errb.String()
	}

	if code, out, errOut := call("--proof", proof, "--item", key, "--run", e.Runs[0]); code != 0 ||
		!strings.Contains(out, "RESULT: item inclusion proven") || !strings.Contains(out, "[PASS] I11") || !strings.Contains(out, "[PASS] I12") {
		t.Fatalf("valid proof: %d %s %s", code, out, errOut)
	}
	gtProof, gtKey := writeProof(t, e, 0, evidence.TreeGroundTruth, 0)
	if code, out, _ := call("--proof", gtProof, "--item", gtKey); code != 0 || !strings.Contains(out, "ground-truth") {
		t.Fatalf("ground-truth proof: %d %s", code, out)
	}
	if code, out, _ := call("--json", "--proof", proof); code != 0 || !strings.Contains(out, `"id": "I11"`) || !strings.Contains(out, `"ok": true`) {
		t.Fatalf("--json: %d %s", code, out)
	}
	// The proof is valid, but not about what the recipient was told.
	if code, out, _ := call("--proof", proof, "--item", "another-item"); code != 1 || !strings.Contains(out, "[FAIL] I12") {
		t.Errorf("other item expected: %d %s", code, out)
	}
	if code, out, _ := call("--proof", proof, "--run", e.Runs[1]); code != 1 || !strings.Contains(out, "[FAIL] I12") {
		t.Errorf("other run expected: %d %s", code, out)
	}
	// Tampered proof: one byte of the item changed.
	b, _ := os.ReadFile(proof) // #nosec G304 -- test temp dir
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, bytes.Replace(b, []byte(`"kind": "`), []byte(`"kind": "x`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := call("--proof", bad); code != 1 || !strings.Contains(out, "[FAIL] I11") || !strings.Contains(out, "ITEM PROOF VERIFICATION FAILED") {
		t.Errorf("tampered proof: %d %s", code, out)
	}
	// Usage and I/O errors.
	for _, args := range [][]string{
		{"--item", key, e.Store.RunDir(e.Runs[0])},
		{"--run", e.Runs[0], e.Store.RunDir(e.Runs[0])},
		{"--proof", proof, e.Store.RunDir(e.Runs[0])},
		{"--proof", proof, "--heads", proof},
		{"--proof", filepath.Join(t.TempDir(), "missing.json")},
	} {
		if code, _, _ := call(args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}
