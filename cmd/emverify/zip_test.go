package main

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/api"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/packzip"
)

// trustFiles writes the publisher's root key, TSA root and key history as a reader who obtained
// them independently keeps them, and returns the emverify flags that use them.
func trustFiles(t *testing.T, e *bundletest.Env) []string {
	t.Helper()
	dir := t.TempDir()
	pub, err := evidence.PublicKeyPEM(e.Signer.Public())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"root.pub.pem": pub, "tsa-root.pem": e.TSA.RootPEM, "history.jsonl": e.History}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"--key", filepath.Join(dir, "root.pub.pem"), "--tsa-root", filepath.Join(dir, "tsa-root.pem"),
		"--key-history", filepath.Join(dir, "history.jsonl")}
}

// download builds a run store, serves it with emserver's API handler and downloads the run pack
// ZIP of run i through GET /api/v1/runs/{runId}/pack, as the web app's download link does.
func download(t *testing.T, e *bundletest.Env, i int) []byte {
	t.Helper()
	keys := filepath.Join(e.Store.Root, api.DirStoreKeys)
	if err := os.MkdirAll(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	pub, err := evidence.PublicKeyPEM(e.Signer.Public())
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{api.FileStoreRootKey: pub, api.FileStoreTSARoot: e.TSA.RootPEM, api.FileStoreHistory: e.History} {
		if err := os.WriteFile(filepath.Join(keys, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := api.New(e.Store.Root, api.Options{Now: func() time.Time { return bundletest.T0.Add(24 * time.Hour) }})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(s.Handler())
	defer hs.Close()
	resp, err := hs.Client().Get(hs.URL + "/api/v1/runs/" + e.Runs[i] + "/pack")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("download: %d %s: %s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	return body
}

func writeFile(t *testing.T, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// rezip reads a server archive and writes it again with one file changed by f, with correct
// CRC-32 values: what someone who edits a downloaded pack and re-zips it would hand over.
func rezip(t *testing.T, body []byte, change func(name string, b []byte) []byte) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	var prefix string
	var files []packzip.File
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		var rel string
		prefix, rel, _ = strings.Cut(f.Name, "/")
		files = append(files, packzip.File{Name: rel, Data: change(rel, b)})
	}
	out, err := packzip.Write(prefix, files)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// PRD FR-WEB-03 acceptance: download → emverify passes. The archive is verified as downloaded,
// whatever its file name.
func TestServerZipRoundTrip(t *testing.T) {
	e := bundletest.Standard(t)
	trust := trustFiles(t, e)
	for i := range e.Runs {
		body := download(t, e, i)
		for _, name := range []string{e.Runs[i] + ".zip", "downloaded-pack"} {
			var out, errb bytes.Buffer
			code := run(append(trust, writeFile(t, name, body)), &out, &errb)
			if code != 0 || !strings.Contains(out.String(), "RESULT: pack verified") ||
				!strings.Contains(out.String(), "[PASS] Z01") || strings.Contains(out.String(), "[WARN]") {
				t.Fatalf("run %d as %s: exit %d\n%s%s", i, name, code, out.String(), errb.String())
			}
		}
	}

	// --json carries the archive check too.
	var out, errb bytes.Buffer
	if code := run(append(trust, "--json", writeFile(t, "p.zip", download(t, e, 0))), &out, &errb); code != 0 ||
		!strings.Contains(out.String(), `"id": "Z01"`) {
		t.Fatalf("--json: exit %d\n%s%s", code, out.String(), errb.String())
	}
}

// One flipped byte inside a file of the downloaded archive fails verification and names the
// evidence check it breaks, whether or not the archive's CRC-32 was fixed up.
func TestZipTamperNamesFailedCheck(t *testing.T) {
	e := bundletest.Standard(t)
	trust := trustFiles(t, e)
	body := download(t, e, 1)
	flip := func(b []byte) []byte {
		i := bytes.Index(b, []byte(`"items"`))
		if i < 0 {
			t.Fatal(`collection.json has no "items"`)
		}
		c := append([]byte(nil), b...)
		c[i+1] ^= 0x20 // "items" → "Items"
		return c
	}

	t.Run("re-zipped with correct CRC-32", func(t *testing.T) {
		tampered := rezip(t, body, func(name string, b []byte) []byte {
			if name == evidence.FileCollection {
				return flip(b)
			}
			return b
		})
		var out, errb bytes.Buffer
		code := run(append(trust, writeFile(t, "pack.zip", tampered)), &out, &errb)
		if code != 1 || !strings.Contains(out.String(), "[FAIL] V12 Collection integrity") ||
			!strings.Contains(out.String(), "[PASS] Z01") || !strings.Contains(out.String(), "VERIFICATION FAILED") {
			t.Fatalf("exit %d\n%s%s", code, out.String(), errb.String())
		}
	})

	t.Run("byte flipped in the archive", func(t *testing.T) {
		zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			t.Fatal(err)
		}
		tampered := append([]byte(nil), body...)
		for _, f := range zr.File {
			if strings.HasSuffix(f.Name, "/"+evidence.FileCollection) {
				off, err := f.DataOffset()
				if err != nil {
					t.Fatal(err)
				}
				region := tampered[off : off+int64(f.CompressedSize64)]
				copy(region, flip(region)) // stored, so the archive holds the file's bytes as they are
			}
		}
		var out, errb bytes.Buffer
		code := run(append(trust, writeFile(t, "pack.zip", tampered)), &out, &errb)
		if code != 1 || !strings.Contains(out.String(), "[FAIL] V12 Collection integrity") ||
			!strings.Contains(out.String(), "[FAIL] Z01") || !strings.Contains(out.String(), "CRC-32 mismatch in 1 entry") {
			t.Fatalf("exit %d\n%s%s", code, out.String(), errb.String())
		}
	})
}

// Unsafe archives are refused before anything is verified: exit 2 and the reason. The rules are
// tested one by one in internal/packzip; these go through the command.
func TestZipRefused(t *testing.T) {
	e := bundletest.Standard(t)
	body := download(t, e, 0)
	add := func(extra ...func(*zip.Writer)) []byte {
		zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, f := range zr.File {
			if err := zw.Copy(f); err != nil {
				t.Fatal(err)
			}
		}
		for _, x := range extra {
			x(zw)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	file := func(name string, mode fs.FileMode, data []byte) func(*zip.Writer) {
		return func(zw *zip.Writer) {
			fh := &zip.FileHeader{Name: name, Method: zip.Deflate}
			if mode != 0 {
				fh.SetMode(mode)
			}
			w, err := zw.CreateHeader(fh)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write(data)
		}
	}
	// bomb adds 1 MiB of zeros, deflated to about 1 KiB, whose header declares one byte more than
	// the per-file limit (the limit itself is tested with real data in internal/packzip).
	bomb := func(name string) func(*zip.Writer) {
		return func(zw *zip.Writer) {
			var cb bytes.Buffer
			fw, _ := flate.NewWriter(&cb, flate.BestCompression)
			_, _ = fw.Write(make([]byte, 1<<20))
			_ = fw.Close()
			w, err := zw.CreateRaw(&zip.FileHeader{Name: name, Method: zip.Deflate,
				CompressedSize64: uint64(cb.Len()), UncompressedSize64: packzip.MaxFileBytes + 1})
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write(cb.Bytes())
		}
	}
	run0 := e.Runs[0]
	cases := map[string]struct {
		archive []byte
		want    string
	}{
		"zip-slip":       {add(file(run0+"/../../evil.sh", 0, []byte("x"))), `".."`},
		"absolute path":  {add(file("/tmp/evil.sh", 0, []byte("x"))), "absolute path"},
		"symlink":        {add(file(run0+"/keys/x.pub.pem", fs.ModeSymlink|0o777, []byte("/etc/passwd"))), "symbolic link"},
		"duplicate":      {add(file(run0+"/"+evidence.FileManifest, 0, []byte("{}"))), "duplicate entry name"},
		"case collision": {add(file(run0+"/Manifest.json", 0, []byte("{}"))), "letter case"},
		"zip bomb":       {add(bomb(run0 + "/keys/y.pub.pem")), "over the per-file limit"},
		"extra file":     {add(file(run0+"/report.pdf", 0, []byte("%PDF"))), "run pack layout"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var out, errb bytes.Buffer
			code := run([]string{writeFile(t, "pack.zip", c.archive)}, &out, &errb)
			if code != 2 || out.Len() != 0 || !strings.Contains(errb.String(), "archive refused") || !strings.Contains(errb.String(), c.want) {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
			}
		})
	}

	// A file that is not a ZIP archive, whatever its name, is a usage error.
	var out, errb bytes.Buffer
	if code := run([]string{writeFile(t, "pack.zip", []byte("not a zip"))}, &out, &errb); code != 2 ||
		!strings.Contains(errb.String(), "neither a pack directory nor a ZIP archive") {
		t.Fatalf("not a zip: exit %d %q", code, errb.String())
	}
}

// A period pack zipped as VERIFYING_EVIDENCE.md describes (the pack's folder, with `zip -r`)
// verifies from the archive, also as --previous.
func TestPeriodPackZip(t *testing.T) {
	e := bundletest.Standard(t)
	trust := trustFiles(t, e)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(5*time.Hour))

	check := func(t *testing.T, archive string) {
		t.Helper()
		var out, errb bytes.Buffer
		code := run(append(trust, archive), &out, &errb)
		if code != 0 || !strings.Contains(out.String(), "RESULT: period pack verified") || !strings.Contains(out.String(), "[PASS] Z01") ||
			!strings.Contains(out.String(), "period pack under period/") {
			t.Fatalf("exit %d\n%s%s", code, out.String(), errb.String())
		}
		out.Reset()
		code = run(append(trust, "--previous", archive, archive), &out, &errb)
		if code != 0 || !strings.Contains(out.String(), "[PASS] P10") {
			t.Fatalf("--previous archive: exit %d\n%s%s", code, out.String(), errb.String())
		}
		out.Reset()
		code = run(append(trust, "--previous", dir, archive), &out, &errb)
		if code != 0 || !strings.Contains(out.String(), "[PASS] P10") {
			t.Fatalf("--previous directory: exit %d\n%s%s", code, out.String(), errb.String())
		}
	}

	t.Run("archive/zip as zip -r writes it", func(t *testing.T) {
		// Directory entries, Deflate, Unix modes: the shape Info-ZIP's `zip -r` produces.
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(dir, p)
			name := filepath.ToSlash(filepath.Join("period", rel))
			fh := &zip.FileHeader{Name: name, Method: zip.Deflate}
			if d.IsDir() {
				fh.Name += "/"
				fh.SetMode(fs.ModeDir | 0o755)
				_, err := zw.CreateHeader(fh)
				return err
			}
			fh.SetMode(0o644)
			w, err := zw.CreateHeader(fh)
			if err != nil {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			_, err = w.Write(b)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		check(t, writeFile(t, "period.zip", buf.Bytes()))
	})

	t.Run("Info-ZIP zip -r", func(t *testing.T) {
		zipBin, err := exec.LookPath("zip")
		if err != nil {
			t.Skip("zip is not installed")
		}
		work := t.TempDir()
		if err := os.Rename(dir, filepath.Join(work, "period")); err != nil {
			t.Fatal(err)
		}
		dir = filepath.Join(work, "period")
		archive := filepath.Join(t.TempDir(), "period.zip")
		cmd := exec.Command(zipBin, "-q", "-r", "-X", archive, "period") // #nosec G204 -- test
		cmd.Dir = work
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("zip: %v %s", err, b)
		}
		check(t, archive)
	})
}
