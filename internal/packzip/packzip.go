// Package packzip writes and reads Validation Evidence Packs as ZIP archives.
//
// The server writes a run's pack as a ZIP (GET /api/v1/runs/{runId}/pack) with Write; emverify
// reads a downloaded archive with Open. Both use the same layout rules: every entry is
// "<prefix>/<path>", where prefix is one directory name (ValidPrefix; the server uses the run ID)
// and path is a file of the run pack layout (evidence.PackPathAllowed) or, for an archive holding
// bundle.json, of the period pack layout (bundle.PathAllowed). The rules live here and in those
// two functions only, so the writer and the reader cannot drift apart.
//
// The reader treats the archive as hostile. Before anything is verified it refuses (RefusedError):
//   - an archive whose central directory is larger than Limits.DirectoryBytes, or that lists more
//     than Limits.Entries entries (checked from the end-of-central-directory record before Go's
//     reader parses the directory, and again after);
//   - empty names, absolute paths, "..", ".", empty path segments, backslashes, colons, control
//     characters, invalid UTF-8, names longer than MaxNameBytes;
//   - duplicate names, and names that are equal when case-folded (they would overwrite each
//     other when unzipped on Windows or macOS);
//   - symbolic links and every other non-regular entry (a directory entry is accepted only if it
//     is empty and is the prefix or an ancestor of a file in the archive, as `zip -r` writes);
//   - encrypted entries, and any compression method other than Store or Deflate;
//   - a file larger than Limits.FileBytes or a total larger than Limits.TotalBytes, whether the
//     header says so or the data decompresses to more (a zip bomb);
//   - an entry outside the pack layout, or entries under more than one top-level directory.
//
// Each file is decompressed once into memory, and the result is an fs.FS over those bytes, so the
// verifier checks exactly the bytes read from the archive and nothing is written to disk. A
// CRC-32 mismatch does not stop verification: the bytes are kept and the entry is listed in
// Pack.ChecksumMismatch, so the reader sees both the archive fault and which evidence check fails.
package packzip

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// Default caps for reading an archive (DefaultLimits). They are documented in
// docs/methodology/VERIFYING_EVIDENCE.md; a pack over them is verified from its unzipped directory.
const (
	// MaxEntries caps the number of entries (files and directory entries). The server writes at
	// most 65,535 files per run pack (classic ZIP, no ZIP64); a period pack holds many run packs.
	MaxEntries = 100_000
	// MaxFileBytes caps one file's uncompressed size: 256 MiB, the server's per-file read limit
	// for pack files and its download limit for a whole run pack.
	MaxFileBytes = 256 << 20
	// MaxTotalBytes caps the total uncompressed size of all files: 1 GiB, held in memory.
	MaxTotalBytes = 1 << 30
	// MaxDirectoryBytes caps the central directory (the archive's list of entries) before it is
	// parsed: 64 MiB, room for MaxEntries entries with names of a few hundred bytes.
	MaxDirectoryBytes = 64 << 20
	// MaxNameBytes caps the length of one entry name. Layout names are under 150 bytes.
	MaxNameBytes = 512
	// MaxPrefixBytes caps the length of the top-level directory name.
	MaxPrefixBytes = 128

	// maxWriteEntries keeps a written archive within the classic ZIP format (no ZIP64 records).
	maxWriteEntries = 65535
)

// Limits are the caps applied by Read. Zero fields take the defaults above.
type Limits struct {
	Entries        int
	FileBytes      int64
	TotalBytes     int64
	DirectoryBytes int64
}

func (l Limits) withDefaults() Limits {
	if l.Entries <= 0 {
		l.Entries = MaxEntries
	}
	if l.FileBytes <= 0 {
		l.FileBytes = MaxFileBytes
	}
	if l.TotalBytes <= 0 {
		l.TotalBytes = MaxTotalBytes
	}
	if l.DirectoryBytes <= 0 {
		l.DirectoryBytes = MaxDirectoryBytes
	}
	return l
}

// Kind says which pack an archive holds.
type Kind int

const (
	// KindRun is one run's evidence pack (VERIFYING_EVIDENCE.md, V01–V19).
	KindRun Kind = iota + 1
	// KindPeriod is a period Validation Evidence Pack (bundle.json at the root, P01–P11).
	KindPeriod
)

func (k Kind) String() string {
	switch k {
	case KindRun:
		return "run pack"
	case KindPeriod:
		return "period pack"
	}
	return "unknown"
}

// Pack is an archive read by Read: the pack's files, rooted at the pack directory (the prefix is
// removed), in an in-memory read-only file system.
type Pack struct {
	Prefix  string // the top-level directory of every entry
	Kind    Kind
	FS      fs.FS
	Files   int   // regular files
	Entries int   // all entries, directory entries included
	Bytes   int64 // total uncompressed size of the files
	// ChecksumMismatch lists the entries (full archive names) whose data does not match the
	// CRC-32 recorded in the archive. Their bytes are kept, so the verifier can say which evidence
	// check they fail; the caller must still treat the archive as failed.
	ChecksumMismatch []string
}

// RefusedError is an archive that is not read: it is unsafe, malformed, over a limit, or not a
// pack laid out as the server writes it. Nothing in it has been verified.
type RefusedError struct {
	Entry  string // the entry concerned, if any
	Reason string
}

func (e *RefusedError) Error() string {
	if e.Entry != "" {
		return fmt.Sprintf("archive refused: entry %q: %s", e.Entry, e.Reason)
	}
	return "archive refused: " + e.Reason
}

func refuse(entry, format string, args ...any) error {
	return &RefusedError{Entry: entry, Reason: fmt.Sprintf(format, args...)}
}

// ErrNotZip is returned by Open for a file that does not start with a ZIP signature.
var ErrNotZip = errors.New("not a ZIP archive (no ZIP signature at the start of the file)")

// IsZip reports whether b starts with a ZIP signature: a local file header ("PK\x03\x04") or the
// end-of-central-directory record of an empty archive ("PK\x05\x06"). The file name's extension
// is not consulted.
func IsZip(b []byte) bool {
	return bytes.HasPrefix(b, []byte("PK\x03\x04")) || bytes.HasPrefix(b, []byte("PK\x05\x06"))
}

// Open reads the archive at name, which must be a regular file starting with a ZIP signature.
func Open(name string, lim Limits) (*Pack, error) {
	f, err := os.Open(name) // #nosec G304 -- the archive the user asked to verify
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	head := make([]byte, 4)
	if n, _ := io.ReadFull(f, head); !IsZip(head[:n]) {
		return nil, ErrNotZip
	}
	return Read(f, st.Size(), lim)
}

// ValidPrefix reports whether p may be the top-level directory of an archive: 1 to MaxPrefixBytes
// ASCII letters, digits, '.', '_' or '-', not starting with '.'. Run IDs (run_<32 hex>) qualify.
func ValidPrefix(p string) bool {
	if p == "" || len(p) > MaxPrefixBytes || p[0] == '.' {
		return false
	}
	for _, c := range p {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// layoutFor returns the layout rule of the pack kind.
func layoutFor(k Kind) func(string) bool {
	if k == KindPeriod {
		return bundle.PathAllowed
	}
	return evidence.PackPathAllowed
}

// kindOf decides the pack kind from its relative file names: a period pack has bundle.json at
// its root.
func kindOf(rels []string) Kind {
	for _, r := range rels {
		if r == bundle.FileIndex {
			return KindPeriod
		}
	}
	return KindRun
}

// File is one file of a pack to write: its slash-separated path inside the pack and its bytes.
type File struct {
	Name string
	Data []byte
}

const (
	// zipDOSDate is 1980-01-01 in MS-DOS date format ((year-1980)<<9 | month<<5 | day), the
	// earliest date a ZIP entry can carry; the time of day is 00:00:00 (0). Setting
	// FileHeader.Modified instead would add an "extended timestamp" extra field to every entry.
	zipDOSDate = 0<<9 | 1<<5 | 1
	// zipVersion20 is "version 2.0" (deflate/store, no ZIP64) with host system MS-DOS (0).
	zipVersion20 = 20
)

// Write returns a deterministic ZIP of the pack's files under the directory prefix/: entries in
// path order, stored without compression (no dependence on a compressor's output across Go
// versions), the fixed time 1980-01-01 00:00:00, no extra fields, no directory entries, no
// comment, and sizes and CRC-32 in the local headers (no data descriptors). The same files give
// the same bytes. The prefix must satisfy ValidPrefix and every name the pack layout (the kind is
// decided as Read decides it), so that Read accepts every archive Write produces.
func Write(prefix string, files []File) ([]byte, error) {
	if !ValidPrefix(prefix) {
		return nil, fmt.Errorf("packzip: invalid archive prefix %q", prefix)
	}
	if len(files) > maxWriteEntries {
		return nil, fmt.Errorf("packzip: %d files is more than a classic ZIP holds (%d)", len(files), maxWriteEntries)
	}
	sorted := append([]File(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	rels := make([]string, len(sorted))
	for i, f := range sorted {
		rels[i] = f.Name
	}
	allowed := layoutFor(kindOf(rels))
	for i, f := range sorted {
		if !allowed(f.Name) {
			return nil, fmt.Errorf("packzip: %q is not part of the pack layout", f.Name)
		}
		if i > 0 && sorted[i-1].Name == f.Name {
			return nil, fmt.Errorf("packzip: duplicate file %q", f.Name)
		}
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range sorted {
		n := uint64(len(f.Data))
		fh := &zip.FileHeader{
			Name: prefix + "/" + f.Name, Method: zip.Store,
			CreatorVersion: zipVersion20, ReaderVersion: zipVersion20,
			CRC32: crc32.ChecksumIEEE(f.Data), CompressedSize64: n, UncompressedSize64: n,
		}
		fh.ModifiedDate, fh.ModifiedTime = zipDOSDate, 0 //nolint:staticcheck // the MS-DOS fields avoid the extra field Modified adds
		w, err := zw.CreateRaw(fh)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.Data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Read reads a pack archive of size bytes from r under the rules in the package documentation.
func Read(r io.ReaderAt, size int64, lim Limits) (*Pack, error) {
	lim = lim.withDefaults()
	if err := checkDirectoryEnd(r, size, lim); err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(r, size)
	// ErrInsecurePath (only with GODEBUG=zipinsecurepath=0) still returns the reader; the names
	// are checked below in any case.
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, refuse("", "not a readable ZIP archive: %v", err)
	}
	if len(zr.File) == 0 {
		return nil, refuse("", "the archive has no entries")
	}
	if len(zr.File) > lim.Entries {
		return nil, refuse("", "%d entries, more than the limit of %d", len(zr.File), lim.Entries)
	}

	// Pass 1: headers only. Nothing is decompressed until every entry passed.
	var (
		prefix   string
		exact    = map[string]bool{}
		folded   = map[string]string{}
		fileRels []string
		files    []*zip.File
		dirs     []string // directory entries, relative to the prefix, without the trailing slash
		declared uint64
	)
	for _, f := range zr.File {
		name := f.Name
		if err := checkName(name); err != nil {
			return nil, err
		}
		if exact[name] {
			return nil, refuse(name, "duplicate entry name")
		}
		exact[name] = true
		key := foldKey(strings.TrimSuffix(name, "/"))
		if other, ok := folded[key]; ok {
			return nil, refuse(name, "name collides with %q when letter case is ignored", other)
		}
		folded[key] = name
		if f.Flags&(flagEncrypted|flagStrongEncryption|flagEncryptedDirectory) != 0 {
			return nil, refuse(name, "entry is encrypted")
		}
		if f.Method != zip.Store && f.Method != zip.Deflate {
			return nil, refuse(name, "compression method %d (only Store and Deflate are accepted)", f.Method)
		}
		top, rel, _ := strings.Cut(strings.TrimSuffix(name, "/"), "/")
		if prefix == "" {
			if !ValidPrefix(top) {
				return nil, refuse(name, "top-level directory %q is not a valid pack directory name", top)
			}
			prefix = top
		} else if top != prefix {
			return nil, refuse(name, "entry is not under the archive's top-level directory %q/", prefix)
		}
		isDir := strings.HasSuffix(name, "/")
		switch mode := f.Mode(); {
		case isDir:
			if mode.Type() != fs.ModeDir || f.UncompressedSize64 != 0 {
				return nil, refuse(name, "directory entry is not an empty directory (mode %v, %d bytes)", mode, f.UncompressedSize64)
			}
			dirs = append(dirs, rel)
		case mode.Type()&fs.ModeSymlink != 0:
			return nil, refuse(name, "entry is a symbolic link")
		case mode.Type() != 0:
			return nil, refuse(name, "entry is not a regular file (mode %v)", mode)
		case rel == "":
			return nil, refuse(name, "file at the top level of the archive; the pack's files must be under one directory")
		default:
			if f.UncompressedSize64 > nonNeg(lim.FileBytes) {
				return nil, refuse(name, "declared size %d bytes is over the per-file limit of %d bytes", f.UncompressedSize64, lim.FileBytes)
			}
			if declared += f.UncompressedSize64; declared > nonNeg(lim.TotalBytes) {
				return nil, refuse(name, "the declared sizes add up to more than the total limit of %d bytes", lim.TotalBytes)
			}
			fileRels = append(fileRels, rel)
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return nil, refuse("", "the archive holds no files")
	}
	kind := kindOf(fileRels)
	allowed := layoutFor(kind)
	ancestors := map[string]bool{"": true}
	for i, rel := range fileRels {
		if !allowed(rel) {
			return nil, refuse(files[i].Name, "not part of the %s layout", kind)
		}
		for d := path.Dir(rel); d != "."; d = path.Dir(d) {
			ancestors[d] = true
		}
	}
	for _, d := range dirs {
		if !ancestors[d] {
			return nil, refuse(prefix+"/"+d+"/", "directory entry is not a directory of the %s layout", kind)
		}
	}

	// Pass 2: decompress each file once, within the limits whatever the headers say.
	pk := &Pack{Prefix: prefix, Kind: kind, Files: len(files), Entries: len(zr.File)}
	contents := make(map[string][]byte, len(files))
	for i, f := range files {
		room := lim.TotalBytes - pk.Bytes
		if room > lim.FileBytes {
			room = lim.FileBytes
		}
		b, crcBad, err := readEntry(f, room)
		if err != nil {
			return nil, err
		}
		if crcBad {
			pk.ChecksumMismatch = append(pk.ChecksumMismatch, f.Name)
		}
		pk.Bytes += int64(len(b))
		contents[fileRels[i]] = b
	}
	mfs, err := newMemFS(contents)
	if err != nil {
		return nil, refuse("", "%v", err)
	}
	pk.FS = mfs
	return pk, nil
}

// General-purpose flag bits (APPNOTE.TXT 4.4.4): 0 encrypted, 6 strong encryption, 13 central
// directory encrypted.
const (
	flagEncrypted          = 1 << 0
	flagStrongEncryption   = 1 << 6
	flagEncryptedDirectory = 1 << 13
)

// readEntry decompresses one file, reading at most limit+1 bytes so that data that decompresses
// beyond the limit is refused without being held. crcBad reports a CRC-32 mismatch; the bytes are
// returned with it.
func readEntry(f *zip.File, limit int64) (b []byte, crcBad bool, err error) {
	rc, err := f.Open()
	if err != nil {
		return nil, false, refuse(f.Name, "cannot be read: %v", err)
	}
	defer func() { _ = rc.Close() }()
	b, err = io.ReadAll(io.LimitReader(rc, limit+1))
	switch {
	case int64(len(b)) > limit:
		return nil, false, refuse(f.Name, "decompresses to more than the limit of %d bytes", limit)
	case errors.Is(err, zip.ErrChecksum):
		return b, true, nil
	case errors.Is(err, zip.ErrFormat):
		return nil, false, refuse(f.Name, "data does not match the entry's declared size, or the archive is corrupt: %v", err)
	case err != nil:
		return nil, false, refuse(f.Name, "cannot be read: %v", err)
	case uint64(len(b)) != f.UncompressedSize64:
		return nil, false, refuse(f.Name, "decompressed to %d bytes, not the declared %d", len(b), f.UncompressedSize64)
	}
	return b, false, nil
}

// checkName refuses entry names that are unsafe to unzip or ambiguous: empty, too long, invalid
// UTF-8, control characters, backslashes, colons (Windows drives and alternate data streams),
// absolute, or with "", "." or ".." segments. A trailing slash (a directory entry) is allowed.
func checkName(name string) error {
	switch {
	case name == "":
		return refuse(name, "empty entry name")
	case len(name) > MaxNameBytes:
		return refuse(name, "entry name longer than %d bytes", MaxNameBytes)
	case !utf8.ValidString(name):
		return refuse(name, "entry name is not valid UTF-8")
	case strings.HasPrefix(name, "/"):
		return refuse(name, "absolute path")
	case strings.ContainsRune(name, '\\'):
		return refuse(name, "backslash in entry name")
	case strings.ContainsRune(name, ':'):
		return refuse(name, "colon in entry name")
	}
	for _, c := range name {
		if unicode.IsControl(c) {
			return refuse(name, "control character in entry name")
		}
	}
	for _, seg := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		switch seg {
		case "..":
			return refuse(name, "path escapes the archive (\"..\")")
		case ".", "":
			return refuse(name, "empty or \".\" path segment")
		}
	}
	return nil
}

// foldKey maps every rune to the smallest rune of its Unicode simple case-folding orbit, so two
// names have the same key exactly when strings.EqualFold says they are equal.
func foldKey(s string) string {
	var b strings.Builder
	for _, r := range s {
		m := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < m {
				m = f
			}
		}
		b.WriteRune(m)
	}
	return b.String()
}

// End-of-central-directory records (APPNOTE.TXT 4.3.14-4.3.16), parsed as archive/zip parses
// them (readDirectoryEnd) so that the limits apply to the directory Go's reader will read.
const (
	eocdLen         = 22
	eocdSig         = 0x06054b50
	eocd64LocLen    = 20
	eocd64LocSig    = 0x07064b50
	eocd64Len       = 56
	eocd64Sig       = 0x06064b50
	maxCommentBytes = 65535 // the comment length is a 16-bit field
)

// checkDirectoryEnd bounds the central directory before archive/zip parses it. Go's reader reads
// directory headers from the directory start to the end of the file, whatever the record count
// says, so the region from the directory start to the end of the file is what is capped.
func checkDirectoryEnd(r io.ReaderAt, size int64, lim Limits) error {
	if size < eocdLen {
		return refuse("", "not a ZIP archive (shorter than an end-of-central-directory record)")
	}
	// The same search as archive/zip: the last signature in the final 1 KiB, else in the final
	// 65 KiB; a record whose comment runs past the end of the block is not accepted.
	var (
		buf []byte
		n   int64
		p   = -1
	)
	for _, block := range []int64{1024, 65 * 1024} {
		n = min(block, size)
		buf = make([]byte, n)
		if _, err := r.ReadAt(buf, size-n); err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		for i := len(buf) - eocdLen; i >= 0; i-- {
			if binary.LittleEndian.Uint32(buf[i:]) == eocdSig {
				if int(binary.LittleEndian.Uint16(buf[i+20:]))+eocdLen+i <= len(buf) {
					p = i
				}
				break
			}
		}
		if p >= 0 || n == size {
			break
		}
	}
	if p < 0 {
		return refuse("", "not a ZIP archive (no end-of-central-directory record)")
	}
	end := size - n + int64(p)
	e := buf[p:]
	records := uint64(binary.LittleEndian.Uint16(e[10:]))
	dirSize := uint64(binary.LittleEndian.Uint32(e[12:]))
	dirOff := uint64(binary.LittleEndian.Uint32(e[16:]))
	if records == 0xffff || dirSize == 0xffff || dirOff == 0xffffffff {
		// ZIP64: the locator sits just before the record and points at the ZIP64 record.
		if loc := end - eocd64LocLen; loc >= 0 {
			lb := make([]byte, eocd64LocLen)
			if _, err := r.ReadAt(lb, loc); err == nil && binary.LittleEndian.Uint32(lb) == eocd64LocSig {
				at := binary.LittleEndian.Uint64(lb[8:])
				if size < eocd64Len || at > nonNeg(size-eocd64Len) {
					return refuse("", "ZIP64 end-of-central-directory record is outside the file")
				}
				off := int64(at) // #nosec G115 -- at <= size-eocd64Len, an int64
				zb := make([]byte, eocd64Len)
				if _, err := r.ReadAt(zb, off); err != nil || binary.LittleEndian.Uint32(zb) != eocd64Sig {
					return refuse("", "ZIP64 end-of-central-directory record is missing or corrupt")
				}
				records = binary.LittleEndian.Uint64(zb[32:])
				dirSize = binary.LittleEndian.Uint64(zb[40:])
				dirOff = binary.LittleEndian.Uint64(zb[48:])
				end = off
			}
		}
	}
	if records > nonNeg(int64(lim.Entries)) {
		return refuse("", "the archive declares %d entries, more than the limit of %d", records, lim.Entries)
	}
	if dirSize > nonNeg(lim.DirectoryBytes) {
		return refuse("", "central directory of %d bytes is over the limit of %d bytes", dirSize, lim.DirectoryBytes)
	}
	// archive/zip reads directory headers from end-dirSize, or from dirOff when it finds a header
	// there, up to the end of the file. Cap that region (plus the end records and a comment).
	start := end - int64(dirSize) // #nosec G115 -- dirSize <= lim.DirectoryBytes, an int64
	if dirOff < nonNeg(size) {
		off := int64(dirOff) // #nosec G115 -- dirOff < size, an int64
		start = min(start, off)
	}
	if start < 0 {
		start = 0
	}
	if size-start > lim.DirectoryBytes+eocd64Len+eocd64LocLen+eocdLen+maxCommentBytes {
		return refuse("", "central directory region of %d bytes is over the limit of %d bytes", size-start, lim.DirectoryBytes)
	}
	return nil
}

// nonNeg converts a non-negative int64 to uint64; a negative value gives 0.
func nonNeg(n int64) uint64 {
	if n < 0 {
		return 0
	}
	return uint64(n)
}
