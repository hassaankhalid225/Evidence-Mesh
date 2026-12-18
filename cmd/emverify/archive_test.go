package main

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/packzip"
)

// A renewed pack (ADR-0022) verifies as a directory and as a ZIP archive, with V21, when the root
// of every TSA used is given with --tsa-root; without the renewal TSA's root it fails V21.
func TestRenewedPackVerifiesAsDirectoryAndZip(t *testing.T) {
	dir := filepath.Join(rulesetsDir, "rs-1.6.0")
	pack := copyPack(t, filepath.Join(dir, "pack"))
	tsa, err := evidence.NewLocalTSA(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := evidence.RenewArchive(context.Background(), pack, tsa); err != nil {
		t.Fatal(err)
	}
	renewalRoot := filepath.Join(t.TempDir(), "renewal-root.pem")
	if err := os.WriteFile(renewalRoot, tsa.RootPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	trust := []string{"--key", filepath.Join(dir, "root-key.pub.pem"), "--tsa-root", filepath.Join(dir, "tsa-root.pem")}
	all := append(append([]string(nil), trust...), "--tsa-root", renewalRoot)

	var files []packzip.File
	err = filepath.WalkDir(pack, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p) // #nosec G304 -- test temp dir
		rel, _ := filepath.Rel(pack, p)
		files = append(files, packzip.File{Name: filepath.ToSlash(rel), Data: b})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	zb, err := packzip.Write("run_renewed", files)
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "renewed.zip")
	if err := os.WriteFile(zipPath, zb, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{pack, zipPath} {
		var out, errb bytes.Buffer
		if code := run(append(append([]string(nil), all...), target), &out, &errb); code != 0 || !strings.Contains(out.String(), "[PASS] V21") {
			t.Errorf("%s: exit %d\n%s%s", target, code, out.String(), errb.String())
		}
		out.Reset()
		if code := run(append(append([]string(nil), trust...), target), &out, &errb); code != 1 || !strings.Contains(out.String(), "[FAIL] V21") {
			t.Errorf("%s without the renewal root: exit %d\n%s", target, code, out.String())
		}
	}
}
