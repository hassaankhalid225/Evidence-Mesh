package api

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
)

// checkDownload asserts the headers every download carries and returns the body.
func checkDownload(t *testing.T, rec interface {
	Result() *http.Response
}, media, filename string) []byte {
	t.Helper()
	resp := rec.Result()
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	h := resp.Header
	sum := sha256.Sum256(body)
	for name, want := range map[string]string{
		"Content-Type":            media,
		"Content-Disposition":     `attachment; filename="` + filename + `"`,
		headerETag:                `"` + hex.EncodeToString(sum[:]) + `"`,
		headerReprDigest:          "sha-256=:" + base64.StdEncoding.EncodeToString(sum[:]) + ":",
		"X-Content-Type-Options":  "nosniff",
		"Cache-Control":           "no-store",
		"Content-Security-Policy": cspJSON,
	} {
		if got := h.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	return body
}

// storeTrust is the publisher key, TSA root and key history of the test store, as a verifier
// that obtained them independently would use them.
func storeTrust(t *testing.T, ts *testStore) evidence.VerifyOptions {
	t.Helper()
	pool, err := evidence.PoolFromPEM(ts.env.TSA.RootPEM)
	if err != nil {
		t.Fatal(err)
	}
	return evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{ts.env.Signer.Public()}, TSARoots: pool, KeyHistory: ts.env.History}
}

// packFiles lists the regular files of a pack directory, slash-separated and sorted.
func packFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPackDownload(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	for _, run := range []string{ts.chat[0], ts.chat[1], ts.mail} {
		target := "/api/v1/runs/" + run + "/pack"
		body := checkDownload(t, get(t, s, target), mediaZip, run+".zip")

		// Deterministic: a second request (and a fresh server) gives the same bytes.
		if again := get(t, newServer(t, ts.root, Options{}), target).Body.Bytes(); !bytes.Equal(again, body) {
			t.Fatalf("%s: the archive differs between two requests", run)
		}

		zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			t.Fatal(err)
		}
		if zr.Comment != "" {
			t.Errorf("archive comment %q", zr.Comment)
		}
		// Exactly the pack's files, in path order, under <runId>/, stored, at the fixed time,
		// with no extra fields in the central directory or the local headers.
		want := packFiles(t, ts.env.Store.RunDir(run))
		var names []string
		for _, f := range zr.File {
			names = append(names, f.Name)
			rel, ok := strings.CutPrefix(f.Name, run+"/")
			if !ok || strings.HasSuffix(f.Name, "/") || strings.Contains(rel, "..") {
				t.Errorf("entry %q is not a file under %s/", f.Name, run)
			}
			if f.Method != zip.Store || len(f.Extra) != 0 || f.Comment != "" || f.Flags != 0 {
				t.Errorf("%s: method %d, extra %x, comment %q, flags %x", f.Name, f.Method, f.Extra, f.Comment, f.Flags)
			}
			if !f.Modified.Equal(time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)) {
				t.Errorf("%s: modified %s", f.Name, f.Modified)
			}
			off, err := f.DataOffset()
			if err != nil {
				t.Fatal(err)
			}
			local := off - int64(30+len(f.Name))
			if local < 0 || binary.LittleEndian.Uint32(body[local:]) != 0x04034b50 || binary.LittleEndian.Uint16(body[local+28:]) != 0 {
				t.Errorf("%s: local header has an extra field or is not where expected", f.Name)
			}
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(b, want[rel]) {
				t.Errorf("%s: content differs from the store", f.Name)
			}
			delete(want, rel)
		}
		if len(want) != 0 {
			t.Errorf("files missing from the archive: %v", want)
		}
		if !sort.StringsAreSorted(names) {
			t.Errorf("entries not sorted: %v", names)
		}

		// The unzipped archive verifies with the verifier emverify runs, with trust obtained
		// independently of the archive.
		out := t.TempDir()
		for _, f := range zr.File {
			p := filepath.Join(out, filepath.FromSlash(f.Name))
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				t.Fatal(err)
			}
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			if err := os.WriteFile(p, b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if rep := evidence.Verify(filepath.Join(out, run), storeTrust(t, ts)); !rep.OK {
			t.Fatalf("%s: unzipped pack does not verify:\n%s", run, rep.Text())
		}

		// If-None-Match with the tag: 304, no body; HEAD: the same headers, no body.
		tag := get(t, s, target).Header().Get(headerETag)
		rec := do(t, s, http.MethodGet, target, "If-None-Match", tag)
		if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 || rec.Header().Get(headerETag) != tag {
			t.Fatalf("304: %d %q", rec.Code, rec.Body.String())
		}
		if rec := do(t, s, http.MethodHead, target); rec.Code != http.StatusOK || rec.Header().Get(headerETag) != tag {
			t.Fatalf("HEAD: %d %v", rec.Code, rec.Header())
		}
	}
}

func TestPackDownloadRefused(t *testing.T) {
	ts := newTestStore(t)
	run := ts.chat[0]
	target := "/api/v1/runs/" + run + "/pack"
	refused := func(t *testing.T, s *Server, typ, detail string) {
		t.Helper()
		rec := get(t, s, target)
		p := problem(t, rec, http.StatusConflict, typ)
		if !strings.Contains(p.Detail, detail) {
			t.Fatalf("detail %q does not contain %q", p.Detail, detail)
		}
		if rec.Header().Get(headerETag) != "" || rec.Header().Get("Content-Disposition") != "" || rec.Header().Get(headerReprDigest) != "" {
			t.Fatalf("a refusal carries download headers: %v", rec.Header())
		}
	}
	tamper := func(t *testing.T, change func(dir string)) *Server {
		t.Helper()
		root := copyStore(t, ts.root)
		change(filepath.Join(root, "runs", run))
		return newServer(t, root, Options{})
	}
	t.Run("does not verify", func(t *testing.T) {
		s := tamper(t, func(dir string) { flipByte(t, filepath.Join(dir, evidence.FileCollection), `"items":[{`) })
		refused(t, s, ProblemPackNotVerified, "/api/v1/runs/"+run)
		// The tag of the good archive does not turn the refusal into 304.
		good := get(t, newServer(t, ts.root, Options{}), target).Header().Get(headerETag)
		problem(t, do(t, s, http.MethodGet, target, "If-None-Match", good), http.StatusConflict, ProblemPackNotVerified)
	})
	t.Run("wrong operator key", func(t *testing.T) {
		other, err := evidence.NewFileSignerFromSeed(make([]byte, 32))
		if err != nil {
			t.Fatal(err)
		}
		pem, err := evidence.PublicKeyPEM(other.Public())
		if err != nil {
			t.Fatal(err)
		}
		refused(t, newServer(t, ts.root, Options{TrustedKeysPEM: [][]byte{pem}}), ProblemPackNotVerified, "failing checks")
	})
	t.Run("missing", func(t *testing.T) {
		refused(t, tamper(t, func(dir string) {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
		}), ProblemPackNotVerified, "missing")
	})
	t.Run("swapped", func(t *testing.T) {
		refused(t, tamper(t, func(dir string) {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(filepath.Dir(dir), ts.chat[1]), dir); err != nil {
				t.Fatal(err)
			}
		}), ProblemPackNotVerified, "ledger")
	})
	t.Run("file outside the layout", func(t *testing.T) {
		refused(t, tamper(t, func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}), ProblemPackNotVerified, "notes.txt")
	})
	t.Run("symlink to a file outside the pack", func(t *testing.T) {
		secret := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		refused(t, tamper(t, func(dir string) {
			guide := filepath.Join(dir, evidence.FileVerifyGuide)
			if err := os.Remove(guide); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(secret, guide); err != nil {
				t.Skip("symlinks not supported:", err)
			}
		}), ProblemPackNotVerified, "not a regular file")
	})
	t.Run("symlinked directory", func(t *testing.T) {
		refused(t, tamper(t, func(dir string) {
			caps := filepath.Join(dir, evidence.DirCaptures)
			moved := filepath.Join(t.TempDir(), "captures")
			if err := os.Rename(caps, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, caps); err != nil {
				t.Skip("symlinks not supported:", err)
			}
		}), ProblemPackNotVerified, "not a regular file")
	})
	t.Run("run directory is a symlink", func(t *testing.T) {
		refused(t, tamper(t, func(dir string) {
			moved := filepath.Join(t.TempDir(), "pack")
			if err := os.Rename(dir, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, dir); err != nil {
				t.Skip("symlinks not supported:", err)
			}
		}), ProblemPackNotVerified, "not a plain directory")
	})
	t.Run("too large", func(t *testing.T) {
		s := newServer(t, ts.root, Options{MaxPackBytes: 1024})
		refused(t, s, ProblemPackTooLarge, "download limit")
	})
}

func TestPackPathAllowed(t *testing.T) {
	hex64 := strings.Repeat("ab", 32)
	for _, p := range []string{evidence.FilePlan, evidence.FileManifestTS, evidence.FileTSARoot, evidence.FileKeyHistory,
		evidence.FileVerifyGuide, "keys/abc.pub.pem", "captures/ab/" + hex64} {
		if !packPathAllowed(p) {
			t.Errorf("%s refused", p)
		}
	}
	for _, p := range []string{"", ".", "../plan.json", "plan.json/x", "notes.txt", "keys/abc.pem", "keys/x/abc.pub.pem",
		"captures/" + hex64, "captures/cd/" + hex64, "captures/ab/" + strings.ToUpper(hex64), "captures/ab/" + hex64 + "/x",
		"tsa/other.pem", "keys/../plan.json"} {
		if packPathAllowed(p) {
			t.Errorf("%s allowed", p)
		}
	}
}

func TestReportPDF(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	run := ts.chat[0]
	target := "/api/v1/runs/" + run + "/report.pdf"
	body := checkDownload(t, get(t, s, target), mediaPDF, run+"-report.pdf")
	// The same data as the HTML report: report.Build with the server's trust inputs and clock.
	opts, _, p := s.verifyOptions()
	if p != nil {
		t.Fatal(p)
	}
	d, err := report.Build(ts.env.Store.RunDir(run), opts, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	want, err := report.RenderPDF(d)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, want) {
		t.Fatal("the PDF differs from report.RenderPDF of the same data")
	}
	if !bytes.HasPrefix(body, []byte("%PDF-")) {
		t.Fatal("not a PDF")
	}
	tag := get(t, s, target).Header().Get(headerETag)
	if rec := do(t, s, http.MethodGet, target, "If-None-Match", "W/"+tag); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("304: %d", rec.Code)
	}
	// The same gate as the HTML report.
	root := copyStore(t, ts.root)
	flipByte(t, filepath.Join(root, "runs", run, evidence.FileCollection), `"items":[{`)
	problem(t, get(t, newServer(t, root, Options{}), target), http.StatusConflict, ProblemPackNotVerified)
	problem(t, get(t, s, "/api/v1/runs/run_0123456789abcdef0123456789abcdef/report.pdf"), http.StatusNotFound, ProblemNotFound)
}

func TestWeeklyReportPDF(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	target := "/api/v1/weekly/report.pdf?week=2026-W49"
	body := checkDownload(t, get(t, s, target), mediaPDF, "weekly-2026-W49.pdf")
	l, err := drift.LoadFile(filepath.Join(ts.root, "ledger.jsonl"), drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	wk, err := report.BuildWeekly(l, "2026-W49", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	want, err := report.RenderWeeklyPDF(wk)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, want) {
		t.Fatal("the PDF differs from report.RenderWeeklyPDF of the same week")
	}
	// The default week is the server's last complete week, named in the file name.
	checkDownload(t, get(t, s, "/api/v1/weekly/report.pdf"), mediaPDF, "weekly-2026-W48.pdf")
	tag := get(t, s, target).Header().Get(headerETag)
	if rec := do(t, s, http.MethodGet, target, "If-None-Match", tag); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("304: %d", rec.Code)
	}
	problem(t, get(t, s, "/api/v1/weekly/report.pdf?week=2026-W99"), http.StatusBadRequest, ProblemBadRequest)
}
