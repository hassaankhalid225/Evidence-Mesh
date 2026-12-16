package packzip

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

const prefix = "run_0123456789abcdef0123456789abcdef"

var hex64 = strings.Repeat("ab", 32)

// entry is one archive entry for the test archives; the zero value is a stored regular file
// written by an MS-DOS host, like the server writes.
type entry struct {
	name     string
	data     []byte
	method   uint16
	mode     fs.FileMode // set: Unix host with this mode
	flags    uint16
	declared int64 // set: lie about the uncompressed size (and write the data raw)
}

func (e entry) withName(n string) entry { e.name = n; return e }

// build writes a ZIP of the entries in order.
func build(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		fh := &zip.FileHeader{Name: e.name, Method: e.method, Flags: e.flags}
		if e.mode != 0 {
			fh.SetMode(e.mode)
		}
		if e.declared == 0 && e.flags == 0 && (e.method == zip.Store || e.method == zip.Deflate) {
			w, err := zw.CreateHeader(fh)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(e.data); err != nil {
				t.Fatal(err)
			}
			continue
		}
		// Raw entry: the data is compressed here, and the header says what the test wants.
		body := e.data
		if e.method == zip.Deflate {
			var cb bytes.Buffer
			fw, _ := flate.NewWriter(&cb, flate.BestCompression)
			_, _ = fw.Write(e.data)
			_ = fw.Close()
			body = cb.Bytes()
		}
		fh.CRC32 = crc32.ChecksumIEEE(e.data)
		fh.CompressedSize64 = uint64(len(body))
		fh.UncompressedSize64 = uint64(len(e.data))
		if e.declared != 0 {
			fh.UncompressedSize64 = uint64(e.declared)
		}
		w, err := zw.CreateRaw(fh)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// runFiles is a run pack's layout (contents are placeholders: Read checks the archive, not the
// evidence).
func runFiles() []entry {
	return []entry{
		{name: prefix + "/" + evidence.FilePlan, data: []byte(`{"plan":1}`)},
		{name: prefix + "/" + evidence.FileManifest, data: []byte(`{"manifest":1}`)},
		{name: prefix + "/captures/ab/" + hex64, data: []byte("capture")},
		{name: prefix + "/keys/abc.pub.pem", data: []byte("key")},
	}
}

func read(t *testing.T, b []byte, lim Limits) (*Pack, error) {
	t.Helper()
	return Read(bytes.NewReader(b), int64(len(b)), lim)
}

func mustRefuse(t *testing.T, b []byte, lim Limits, want string) {
	t.Helper()
	_, err := read(t, b, lim)
	var re *RefusedError
	if !errors.As(err, &re) {
		t.Fatalf("not refused (err %v), want %q", err, want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("refused with %q, want it to mention %q", err, want)
	}
}

func TestReadAcceptsRunPack(t *testing.T) {
	pk, err := read(t, build(t, runFiles()...), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if pk.Prefix != prefix || pk.Kind != KindRun || pk.Files != 4 || pk.Entries != 4 || len(pk.ChecksumMismatch) != 0 {
		t.Fatalf("pack %+v", pk)
	}
	if err := fstest.TestFS(pk.FS, evidence.FilePlan, evidence.FileManifest, "captures/ab/"+hex64, "keys/abc.pub.pem"); err != nil {
		t.Fatal(err)
	}
	b, err := fs.ReadFile(pk.FS, evidence.FilePlan)
	if err != nil || string(b) != `{"plan":1}` {
		t.Fatalf("plan.json: %q %v", b, err)
	}
	b[0] = 'X' // a caller cannot change what the next reader sees
	if b2, _ := fs.ReadFile(pk.FS, evidence.FilePlan); string(b2) != `{"plan":1}` {
		t.Fatal("ReadFile returned the stored slice")
	}
}

// Write and Read share the layout: what the server writes, emverify reads back unchanged.
func TestWriteReadRoundTrip(t *testing.T) {
	files := []File{
		{Name: evidence.FileManifest, Data: []byte("m")},
		{Name: evidence.FilePlan, Data: []byte("p")},
		{Name: "captures/ab/" + hex64, Data: bytes.Repeat([]byte("c"), 1000)},
	}
	b, err := Write(prefix, files)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := Write(prefix, []File{files[2], files[0], files[1]})
	if !bytes.Equal(b, again) {
		t.Fatal("Write depends on the order of its input")
	}
	pk, err := read(t, b, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		got, err := fs.ReadFile(pk.FS, f.Name)
		if err != nil || !bytes.Equal(got, f.Data) {
			t.Errorf("%s: %q %v", f.Name, got, err)
		}
	}
	for name, bad := range map[string][]File{
		"outside the layout": {{Name: "notes.txt"}},
		"duplicate":          {{Name: evidence.FilePlan}, {Name: evidence.FilePlan}},
		"traversal":          {{Name: "../plan.json"}},
	} {
		if _, err := Write(prefix, bad); err == nil {
			t.Errorf("%s: written", name)
		}
	}
	for _, p := range []string{"", ".hidden", "a/b", "..", "with space", strings.Repeat("a", MaxPrefixBytes+1)} {
		if _, err := Write(p, files); err == nil {
			t.Errorf("prefix %q: written", p)
		}
	}
}

func TestReadPeriodPackLayout(t *testing.T) {
	run := "runs/run_0123456789abcdef0123456789abcdef/"
	dir := entry{mode: fs.ModeDir | 0o755}
	file := entry{mode: 0o644, method: zip.Deflate}
	b := build(t,
		dir.withName("period/"),
		entry{name: "period/" + bundle.FileIndex, data: []byte("{}"), mode: 0o644, method: zip.Deflate},
		entry{name: "period/" + bundle.FileLedger, data: []byte("{}\n"), mode: 0o644, method: zip.Deflate},
		dir.withName("period/runs/"),
		dir.withName("period/"+run),
		entry{name: "period/" + run + evidence.FilePlan, data: []byte("p"), mode: file.mode, method: file.method},
		entry{name: "period/" + evidence.FileTSARoot, data: []byte("root"), mode: file.mode, method: file.method},
	)
	pk, err := read(t, b, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if pk.Kind != KindPeriod || pk.Prefix != "period" || pk.Files != 4 || pk.Entries != 7 {
		t.Fatalf("pack %+v", pk)
	}
	if err := fstest.TestFS(pk.FS, bundle.FileIndex, bundle.FileLedger, run+evidence.FilePlan, evidence.FileTSARoot); err != nil {
		t.Fatal(err)
	}
	// A run pack's own file at the top of a period pack, or a run directory that is not a run ID,
	// is outside the layout.
	mustRefuse(t, build(t, entry{name: "period/" + bundle.FileIndex}, entry{name: "period/" + evidence.FileManifest}), Limits{}, "period pack layout")
	mustRefuse(t, build(t, entry{name: "period/" + bundle.FileIndex}, entry{name: "period/runs/x/plan.json"}), Limits{}, "period pack layout")
}

func TestReadRefusesUnsafeArchives(t *testing.T) {
	ok := runFiles()
	cases := []struct {
		name    string
		entries []entry
		want    string
	}{
		{"zip-slip", append(ok, entry{name: prefix + "/../../etc/cron.d/evil"}), `".."`},
		{"zip-slip at the start", append(ok, entry{name: "../evil"}), `".."`},
		{"absolute path", append(ok, entry{name: "/etc/passwd"}), "absolute path"},
		{"backslash", append(ok, entry{name: prefix + `\..\evil`}), "backslash"},
		{"drive letter", append(ok, entry{name: "C:/evil"}), "colon"},
		{"empty name", append(ok, entry{name: ""}), "empty entry name"},
		{"empty segment", append(ok, entry{name: prefix + "//plan.json"}), "empty or"},
		{"dot segment", append(ok, entry{name: prefix + "/./plan.json"}), "empty or"},
		{"control character", append(ok, entry{name: prefix + "/plan\n.json"}), "control character"},
		{"invalid UTF-8", append(ok, entry{name: prefix + "/\xff.json"}), "UTF-8"},
		{"too long", append(ok, entry{name: prefix + "/" + strings.Repeat("a", MaxNameBytes)}), "longer than"},
		{"symlink", append(ok, entry{name: prefix + "/" + evidence.FileCollection, data: []byte("/etc/passwd"), mode: fs.ModeSymlink | 0o777}), "symbolic link"},
		{"device", append(ok, entry{name: prefix + "/" + evidence.FileCollection, mode: fs.ModeDevice | 0o644}), "not a regular file"},
		{"named pipe", append(ok, entry{name: prefix + "/" + evidence.FileCollection, mode: fs.ModeNamedPipe | 0o644}), "not a regular file"},
		{"duplicate", append(ok, entry{name: prefix + "/" + evidence.FilePlan, data: []byte("other")}), "duplicate entry name"},
		{"case collision", append(ok, entry{name: prefix + "/PLAN.json"}), "letter case"},
		{"case collision (Kelvin sign)", []entry{{name: "k/" + evidence.FilePlan}, {name: "\u212a/" + evidence.FilePlan}}, "letter case"},
		{"case collision of a directory", append(ok, entry{name: prefix + "/Captures/ab/" + hex64}), "letter case"},
		{"encrypted", append(ok, entry{name: prefix + "/" + evidence.FileCollection, data: []byte("x"), flags: 0x1}), "encrypted"},
		{"strong encryption", append(ok, entry{name: prefix + "/" + evidence.FileCollection, data: []byte("x"), flags: 0x41}), "encrypted"},
		{"bzip2", append(ok, entry{name: prefix + "/" + evidence.FileCollection, data: []byte("x"), method: 12}), "compression method 12"},
		{"outside the layout", append(ok, entry{name: prefix + "/report.pdf"}), "run pack layout"},
		{"second top-level directory", append(ok, entry{name: "other/" + evidence.FileCollection}), "top-level directory"},
		{"file at the top level", []entry{{name: "plan.json"}}, "top level"},
		{"hidden top-level directory", []entry{{name: ".x/plan.json"}}, "not a valid pack directory name"},
		{"stray directory entry", append(ok, entry{name: prefix + "/notes/", mode: fs.ModeDir | 0o755}), "directory entry"},
		{"file that is also a directory", []entry{{name: prefix + "/keys"}}, "run pack layout"},
		{"only directories", []entry{{name: prefix + "/", mode: fs.ModeDir | 0o755}}, "no files"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { mustRefuse(t, build(t, c.entries...), Limits{}, c.want) })
	}
	mustRefuse(t, build(t), Limits{}, "no entries")
	// Go's writer refuses data in a directory entry, so the name is renamed in the bytes.
	withData := bytes.ReplaceAll(build(t, append(ok, entry{name: prefix + "/capturesX", data: []byte("x"), mode: fs.ModeDir | 0o755})...),
		[]byte("/capturesX"), []byte("/captures/"))
	mustRefuse(t, withData, Limits{}, "not an empty directory")
	if _, err := read(t, []byte("PK\x03\x04 not really a zip"), Limits{}); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestReadLimits(t *testing.T) {
	lim := Limits{FileBytes: 64 << 10, TotalBytes: 100 << 10}
	zeros := make([]byte, 1<<20) // 1 MiB of zeros deflates to about 1 KiB
	big := prefix + "/" + evidence.FileCollection

	t.Run("zip bomb with an honest header", func(t *testing.T) {
		b := build(t, append(runFiles(), entry{name: big, data: zeros, method: zip.Deflate})...)
		if len(b) > 8<<10 {
			t.Fatalf("test archive is %d bytes; expected a high compression ratio", len(b))
		}
		mustRefuse(t, b, lim, "over the per-file limit")
	})
	t.Run("zip bomb with a lying header", func(t *testing.T) {
		// The header declares 10 bytes; the data inflates to 1 MiB. Reading stops at the limit.
		b := build(t, append(runFiles(), entry{name: big, data: zeros, method: zip.Deflate, declared: 10})...)
		mustRefuse(t, b, lim, big)
		mustRefuse(t, b, Limits{FileBytes: 100, TotalBytes: 1000}, big)
	})
	t.Run("total over the limit", func(t *testing.T) {
		half := make([]byte, 60<<10)
		b := build(t, append(runFiles(),
			entry{name: big, data: half, method: zip.Deflate},
			entry{name: prefix + "/" + evidence.FileGroundTruth, data: half, method: zip.Deflate})...)
		mustRefuse(t, b, lim, "total limit")
	})
	t.Run("too many entries", func(t *testing.T) {
		b := build(t, runFiles()...)
		mustRefuse(t, b, Limits{Entries: 3}, "more than the limit of 3")
		if _, err := read(t, b, Limits{Entries: 4}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("too many entries in a ZIP64 archive", func(t *testing.T) {
		// Over 65,535 entries Go writes ZIP64 end records; the count is read from them before the
		// directory is parsed.
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for i := 0; i < 70_000; i++ {
			if _, err := zw.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("p/f%05d", i), Method: zip.Store}); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		mustRefuse(t, buf.Bytes(), Limits{Entries: 1000}, "declares 70000 entries")
		mustRefuse(t, buf.Bytes(), Limits{DirectoryBytes: 1 << 20}, "central directory")
	})
	t.Run("central directory over the limit", func(t *testing.T) {
		mustRefuse(t, build(t, runFiles()...), Limits{DirectoryBytes: 64}, "central directory")
	})
	t.Run("limits are inclusive", func(t *testing.T) {
		b := build(t, append(runFiles(), entry{name: big, data: zeros[:64<<10], method: zip.Deflate})...)
		if _, err := read(t, b, lim); err != nil {
			t.Fatal(err)
		}
	})
}

// A stored entry whose bytes no longer match the CRC-32 is read, and listed: the caller fails it
// and the verifier says which evidence check the changed bytes fail.
func TestReadChecksumMismatch(t *testing.T) {
	b := build(t, runFiles()...)
	i := bytes.Index(b, []byte(`{"manifest":1}`))
	b[i+2] ^= 0x01
	pk, err := read(t, b, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(pk.ChecksumMismatch) != 1 || pk.ChecksumMismatch[0] != prefix+"/"+evidence.FileManifest {
		t.Fatalf("mismatch %v", pk.ChecksumMismatch)
	}
	if got, _ := fs.ReadFile(pk.FS, evidence.FileManifest); string(got) != `{"lanifest":1}` {
		t.Fatalf("bytes %q", got)
	}
}

func TestOpen(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "pack-without-extension")
	if err := os.WriteFile(zipPath, build(t, runFiles()...), 0o600); err != nil {
		t.Fatal(err)
	}
	if pk, err := Open(zipPath, Limits{}); err != nil || pk.Kind != KindRun {
		t.Fatalf("archive without .zip extension: %v", err)
	}
	notZip := filepath.Join(dir, "pack.zip")
	if err := os.WriteFile(notZip, []byte("plain text named .zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(notZip, Limits{}); !errors.Is(err, ErrNotZip) {
		t.Fatalf(".zip without ZIP signature: %v", err)
	}
	if _, err := Open(dir, Limits{}); err == nil {
		t.Fatal("directory opened as an archive")
	}
}

func TestFoldKey(t *testing.T) {
	for _, p := range [][2]string{{"Plan.JSON", "plan.json"}, {"\u212a", "k"}, {"STRASSE", "strasse"}, {"Σ", "ς"}} {
		if foldKey(p[0]) != foldKey(p[1]) || !strings.EqualFold(p[0], p[1]) {
			t.Errorf("%q and %q should fold together", p[0], p[1])
		}
	}
	if foldKey("plan.json") == foldKey("plan.jsom") {
		t.Error("different names fold together")
	}
}
