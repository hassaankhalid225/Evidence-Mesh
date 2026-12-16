package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/packzip"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

func TestProofCommand(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	if code, _, e := runCLI("demo", "--fixtures", oneFixtureDir(t, dir), "--out", out); code != 0 {
		t.Fatalf("demo: %s", e)
	}
	pack := filepath.Join(out, "sim-chat-core")
	trust := []string{"--key", filepath.Join(out, "keys", "signing-key.pub.pem"), "--tsa-root", filepath.Join(out, "dev-tsa-root.pem")}
	var gt provider.GroundTruth
	b, err := os.ReadFile(filepath.Join(pack, evidence.FileGroundTruth)) // #nosec G304 -- test temp dir
	if err != nil || json.Unmarshal(b, &gt) != nil || len(gt.Items) < 2 {
		t.Fatalf("ground truth: %v", err)
	}
	key := gt.Items[1].Key

	// By fixture key, written next to the pack by default; deterministic.
	code, stdout, e := runCLI(append([]string{"proof", "--pack", pack, "--item", key}, trust...)...)
	if code != 0 || !strings.Contains(stdout, "of the collection tree of run run_") || !strings.Contains(stdout, "emverify --proof") {
		t.Fatalf("proof: %d %q %q", code, stdout, e)
	}
	matches, _ := filepath.Glob(pack + ".collection-*.proof.json")
	if len(matches) != 1 {
		t.Fatalf("default output: %v", matches)
	}
	first, _ := os.ReadFile(matches[0]) // #nosec G304 -- test temp dir
	again := filepath.Join(dir, "again.json")
	if code, _, e := runCLI(append([]string{"proof", "--pack", pack, "--item", key, "--out", again}, trust...)...); code != 0 {
		t.Fatalf("second export: %s", e)
	}
	second, _ := os.ReadFile(again) // #nosec G304 -- test temp dir
	if !bytes.Equal(first, second) {
		t.Fatal("two exports of the same item differ")
	}
	if rep := evidence.VerifyItemProof(first, evidence.VerifyOptions{}, evidence.ProofExpect{Key: key}); !rep.OK {
		t.Fatalf("exported proof does not verify: %s", rep.Text())
	}
	if strings.Contains(string(first), "captures/") {
		t.Fatal("proof carries raw captures")
	}

	// Ground-truth tree, and a ZIP archive of the pack as input.
	gtOut := filepath.Join(dir, "gt.json")
	if code, _, e := runCLI(append([]string{"proof", "--pack", pack, "--tree", "ground-truth", "--item", key, "--out", gtOut}, trust...)...); code != 0 {
		t.Fatalf("ground-truth proof: %s", e)
	}
	var files []packzip.File
	_ = fs.WalkDir(os.DirFS(pack), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && evidence.PackPathAllowed(p) {
			data, _ := os.ReadFile(filepath.Join(pack, p)) // #nosec G304 -- test temp dir
			files = append(files, packzip.File{Name: p, Data: data})
		}
		return err
	})
	z, err := packzip.Write("run_x", files)
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(dir, "pack.zip")
	if err := os.WriteFile(zipPath, z, 0o600); err != nil {
		t.Fatal(err)
	}
	zipOut := filepath.Join(dir, "zip.json")
	if code, _, e := runCLI(append([]string{"proof", "--pack", zipPath, "--item", key, "--out", zipOut}, trust...)...); code != 0 {
		t.Fatalf("proof from ZIP: %s", e)
	}
	fromZip, _ := os.ReadFile(zipOut) // #nosec G304 -- test temp dir
	if !bytes.Equal(fromZip, first) {
		t.Fatal("proof from the ZIP differs from the proof from the directory")
	}

	// Refusals: unknown item, out-of-range index, a tampered pack, a wrong key.
	if code, _, e := runCLI(append([]string{"proof", "--pack", pack, "--item", "no-such-item", "--out", filepath.Join(dir, "x.json")}, trust...)...); code != 1 || !strings.Contains(e, "no item") {
		t.Errorf("unknown item: %d %q", code, e)
	}
	if code, _, _ := runCLI(append([]string{"proof", "--pack", pack, "--index", "100000", "--out", filepath.Join(dir, "x.json")}, trust...)...); code != 1 {
		t.Errorf("index out of range: %d", code)
	}
	tampered := filepath.Join(dir, "tampered")
	if err := os.CopyFS(tampered, os.DirFS(pack)); err != nil {
		t.Fatal(err)
	}
	col := filepath.Join(tampered, evidence.FileCollection)
	_ = os.Chmod(col, 0o600)
	cb, _ := os.ReadFile(col) // #nosec G304 -- test temp dir
	if err := os.WriteFile(col, bytes.Replace(cb, []byte(`"kind":"`), []byte(`"kind":"x`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI(append([]string{"proof", "--pack", tampered, "--item", key, "--out", filepath.Join(dir, "x.json")}, trust...)...); code != 1 || !strings.Contains(e, "does not verify") {
		t.Errorf("tampered pack: %d %q", code, e)
	}
	if _, err := os.Stat(filepath.Join(dir, "x.json")); err == nil {
		t.Error("a proof was written for a refused export")
	}
	// Usage errors.
	for _, args := range [][]string{
		{"proof"},
		{"proof", "--pack", pack},
		{"proof", "--pack", pack, "--item", key, "--tree", "captures"},
	} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}
