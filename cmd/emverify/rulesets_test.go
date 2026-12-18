package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// rulesetsDir holds the committed test pack of every released rule set (EVIDENCE_PACK_SPEC.md
// §10, rule 4, step 5).
var rulesetsDir = filepath.Join("..", "..", "internal", "evidence", "testdata", "rulesets")

// committedPacks lists every committed test pack: <rule set>/pack and the extra packs some rule
// sets have (<rule set>/<name>/pack), each with its root-key.pub.pem and tsa-root.pem.
func committedPacks(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, id := range reconcile.ReleasedRuleSetIDs() {
		out = append(out, filepath.Join(rulesetsDir, id))
		entries, err := os.ReadDir(filepath.Join(rulesetsDir, id))
		if err != nil {
			t.Fatalf("released rule set %s has no committed test pack: %v", id, err)
		}
		for _, e := range entries {
			if e.IsDir() && e.Name() != "pack" {
				out = append(out, filepath.Join(rulesetsDir, id, e.Name()))
			}
		}
	}
	return out
}

func copyPack(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		b, err := os.ReadFile(p) // #nosec G304 -- test data
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// PRD F-ENG-07 through the binary's entry point: this one emverify verifies the committed pack of
// every released rule set, recomputed under the pack's own rule set, and fails each of them when a
// collected record, the displayed verdict or a timestamp is changed.
func TestEmverifyVerifiesEveryReleasedRuleSetsPack(t *testing.T) {
	for _, dir := range committedPacks(t) {
		rel, _ := filepath.Rel(rulesetsDir, dir)
		id := strings.Split(filepath.ToSlash(rel), "/")[0]
		t.Run(filepath.ToSlash(rel), func(t *testing.T) {
			trust := []string{"--key", filepath.Join(dir, "root-key.pub.pem"), "--tsa-root", filepath.Join(dir, "tsa-root.pem")}
			var out, errb bytes.Buffer
			code := run(append(trust, filepath.Join(dir, "pack")), &out, &errb)
			if code != 0 || !strings.Contains(out.String(), "recomputed under "+id) || !strings.Contains(out.String(), "pack verified") {
				t.Fatalf("exit %d\n%s%s", code, out.String(), errb.String())
			}
			if strings.Contains(out.String(), "V21") {
				t.Errorf("a pack that was never renewed shows V21:\n%s", out.String())
			}
			tampers := map[string]func(pack string){
				"collected record": func(pack string) { flip(t, filepath.Join(pack, evidence.FileCollection), `"kind"`) },
				"displayed verdict": func(pack string) {
					flip(t, filepath.Join(pack, evidence.FileManifest), `"verdict"`)
				},
				"plan timestamp": func(pack string) { flipByte(t, filepath.Join(pack, evidence.FilePlanTimestamp)) },
			}
			for name, tamper := range tampers {
				pack := copyPack(t, filepath.Join(dir, "pack"))
				tamper(pack)
				out.Reset()
				if code := run(append(trust, pack), &out, &errb); code != 1 || !strings.Contains(out.String(), "VERIFICATION FAILED") {
					t.Errorf("%s changed: exit %d\n%s", name, code, out.String())
				}
			}
		})
	}
}

// flip changes the first character after the first occurrence of marker (a JSON key) in a file.
func flip(t *testing.T, p, marker string) {
	t.Helper()
	b, err := os.ReadFile(p) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(b, []byte(marker))
	if i < 0 {
		t.Fatalf("%s not in %s", marker, p)
	}
	i += len(marker) + 2 // past `": ` or `":"`
	b[i] ^= 0x01
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func flipByte(t *testing.T, p string) {
	t.Helper()
	b, err := os.ReadFile(p) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 0x01
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}
