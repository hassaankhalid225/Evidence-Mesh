package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// copyTree copies a directory (test packs are read-only in parts; copies are writable).
func copyTree(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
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

// httpDevTSA serves a development TSA over HTTP in the test process (never a public TSA).
func httpDevTSA(t *testing.T) (*evidence.LocalTSA, string) {
	t.Helper()
	tsa, err := evidence.NewLocalTSA(nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(tsa)
	t.Cleanup(srv.Close)
	return tsa, srv.URL
}

func writeRoot(t *testing.T, dir string, tsa *evidence.LocalTSA) string {
	t.Helper()
	p := filepath.Join(dir, "renewal-tsa-root.pem")
	if err := os.WriteFile(p, tsa.RootPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// `emctl archive renew PACK --tsa URL` adds an RFC 3161 archive timestamp to a committed rs-1.6.0
// pack through HTTPTSA, the pack then verifies with V21 given both TSA roots, and status reports
// the chain (PRD F-EVD-13, ADR-0022).
func TestArchiveRenewRunPackOverHTTP(t *testing.T) {
	src := filepath.Join("..", "..", "internal", "evidence", "testdata", "rulesets", "rs-1.6.0")
	pack := copyTree(t, filepath.Join(src, "pack"))
	key, root := filepath.Join(src, "root-key.pub.pem"), filepath.Join(src, "tsa-root.pem")
	tsa, url := httpDevTSA(t)
	tsaRoot := writeRoot(t, t.TempDir(), tsa)

	code, out, e := runCLI("archive", "renew", pack, "--tsa", url, "--key", key, "--tsa-root", root)
	if code != 0 || !strings.Contains(out, "archive timestamp 0001 added") || !strings.Contains(out, "renew before") {
		t.Fatalf("renew: %d\n%s%s", code, out, e)
	}
	// The renewal TSA's root was not given: renew says verifiers will need it.
	if !strings.Contains(out, "verifiers need the root of the TSA that made this timestamp") {
		t.Errorf("no note about the renewal TSA's root:\n%s", out)
	}
	// Flags before the pack work too; this time with both roots, so no note.
	code, out, e = runCLI("archive", "renew", "--tsa-url", url, "--key", key, "--tsa-root", root, "--tsa-root", tsaRoot, pack)
	if code != 0 || !strings.Contains(out, "archive timestamp 0002 added") || strings.Contains(out, "note:") {
		t.Fatalf("second renew: %d\n%s%s", code, out, e)
	}

	opts, err := verifyOptions(key, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := rootsOption(&opts, []string{root, tsaRoot}); err != nil {
		t.Fatal(err)
	}
	rep := evidence.Verify(pack, opts)
	check(t, rep, rep.OK, true, "[PASS] V21")

	code, out, e = runCLI("archive", "status", pack, "--tsa-root", root, "--tsa-root", tsaRoot)
	if code != 0 || strings.Count(out, "renewal  archive-timestamps/") != 2 || !strings.Contains(out, "sealed   plan.tsr") {
		t.Fatalf("status: %d\n%s%s", code, out, e)
	}
	code, out, _ = runCLI("archive", "status", "--json", pack, "--tsa-root", root, "--tsa-root", tsaRoot)
	var ch evidence.ArchiveChain
	if err := json.Unmarshal([]byte(out), &ch); code != 0 || err != nil || len(ch.Renewals) != 2 || len(ch.Problems) != 0 {
		t.Fatalf("status --json: %d %v %+v", code, err, ch)
	}
	// Without the renewal TSA's root the chain does not check: status exits 1 and says why.
	if code, out, _ := runCLI("archive", "status", pack, "--tsa-root", root); code != 1 || !strings.Contains(out, "problem: renewal 0001: token") {
		t.Errorf("status without the renewal root: %d\n%s", code, out)
	}
	// A pack changed after renewal: status exits 1.
	mutateFile(t, filepath.Join(pack, evidence.FileVerifyGuide))
	if code, out, _ := runCLI("archive", "status", pack, "--tsa-root", root, "--tsa-root", tsaRoot); code != 1 || !strings.Contains(out, "the pack changed after this renewal") {
		t.Errorf("status of a changed pack: %d\n%s", code, out)
	}
}

func mutateFile(t *testing.T, p string) {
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

// A pack that does not verify is not renewed, and usage errors exit 2.
func TestArchiveRenewRefusals(t *testing.T) {
	src := filepath.Join("..", "..", "internal", "evidence", "testdata", "rulesets", "rs-1.0.0")
	pack := copyTree(t, filepath.Join(src, "pack"))
	_, url := httpDevTSA(t)
	mutateFile(t, filepath.Join(pack, evidence.FileCollection))
	code, _, e := runCLI("archive", "renew", pack, "--tsa-url", url)
	if code != 1 || !strings.Contains(e, "does not verify") || !strings.Contains(e, "V12") {
		t.Errorf("tampered pack: %d %s", code, e)
	}
	if _, err := os.Stat(filepath.Join(pack, evidence.DirArchiveTimestamps)); !os.IsNotExist(err) {
		t.Errorf("tampered pack got archive timestamps: %v", err)
	}
	for _, args := range [][]string{
		{"archive"},
		{"archive", "nope"},
		{"archive", "renew", pack}, // no TSA
		{"archive", "renew", pack, "--tsa-url", url, "--dev-tsa", "x"}, // two TSAs
		{"archive", "renew", "--tsa-url", url},                         // no pack
		{"archive", "renew", pack, pack, "--tsa-url", url},             // two packs
		{"archive", "status"},
	} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	zip := filepath.Join(t.TempDir(), "pack.zip")
	if err := os.WriteFile(zip, []byte("PK\x03\x04"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("archive", "renew", zip, "--tsa-url", url); code != 1 || !strings.Contains(e, "ZIP archive cannot be added to") {
		t.Errorf("zip: %d %s", code, e)
	}
}

// A period pack is renewed as a whole (every run pack inside is covered by the pack digest and
// all of its timestamps by the first renewal); P12 checks it.
func TestArchiveRenewPeriodPack(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	keys := filepath.Join(store, "keys")
	fx := oneFixtureDir(t, dir)
	for i := 0; i < 2; i++ {
		if code, _, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--store", store); code != 0 {
			t.Fatalf("demo: %s", e)
		}
	}
	period := filepath.Join(dir, "period")
	if code, _, e := runCLI("bundle", "--store", store, "--out", period); code != 0 {
		t.Fatalf("bundle: %s", e)
	}
	rootKey, tsaRoot := filepath.Join(keys, fileRootPub), filepath.Join(keys, "dev-tsa-root.pem")
	// The store's own development TSA renews it, so the one --tsa-root covers every timestamp.
	code, out, e := runCLI("archive", "renew", period, "--dev-tsa", keys, "--key", rootKey, "--tsa-root", tsaRoot)
	// bundle.tsr + 2 runs × (preregistration, plan, manifest): every token the pack holds, the
	// pre-registration's included (ADR-0026).
	if code != 0 || !strings.Contains(out, "and 7 earlier timestamp(s)") {
		t.Fatalf("renew: %d\n%s%s", code, out, e)
	}
	pemKey, err := os.ReadFile(rootKey) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	pub, err := evidence.ParsePublicKeyPEM(pemKey)
	if err != nil {
		t.Fatal(err)
	}
	rootPEM, err := os.ReadFile(tsaRoot) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(rootPEM)
	opts := evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{pub}, TSARoots: pool, Now: time.Now()}
	rep := bundle.Verify(period, opts)
	check(t, rep, rep.OK, true, "[PASS] P12")

	// Changing a run's readable guide (bound by nothing else) fails P12 only.
	runs, _ := filepath.Glob(filepath.Join(period, bundle.DirRuns, "run_*"))
	mutateFile(t, filepath.Join(runs[0], evidence.FileVerifyGuide))
	rep = bundle.Verify(period, opts)
	check(t, rep, rep.OK, false, "[FAIL] P12")
	for _, c := range rep.Checks {
		if !c.OK && c.ID != "P12" {
			t.Errorf("%s failed too: %s", c.ID, c.Detail)
		}
	}
}
