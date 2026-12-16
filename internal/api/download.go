package api

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
)

// Downloads (PRD UJ-3 "download the proof"): a run's sealed evidence pack as a ZIP, and the run
// and weekly reports as PDF (ADR-0011). Every body is computed on this request and only from
// material that verified on this request; the bytes are deterministic, so the ETag (the SHA-256
// of the body) and the Repr-Digest header can be written down and compared later.

const (
	mediaZip         = "application/zip"
	mediaPDF         = "application/pdf"
	headerReprDigest = "Repr-Digest"

	// DefaultMaxPackBytes caps the total size of the pack files read for one ZIP download. It is
	// the same 256 MiB as the per-file limit used when the issue detail reads pack files.
	DefaultMaxPackBytes = maxPackFileBytes
	// maxPackEntries keeps the archive within the classic ZIP format (no ZIP64 records).
	maxPackEntries = 65535

	// zipDOSDate is 1980-01-01 in MS-DOS date format ((year-1980)<<9 | month<<5 | day), the
	// earliest date a ZIP entry can carry; the time of day is 00:00:00 (0). This is the same fixed
	// time as internal/templates/docx.go, but written into the MS-DOS fields directly: setting
	// FileHeader.Modified would add an "extended timestamp" extra field to every entry.
	zipDOSDate = 0<<9 | 1<<5 | 1
	// zipVersion20 is "version 2.0" (deflate/store, no ZIP64) with host system MS-DOS (0).
	zipVersion20 = 20
)

// writeDownload writes a binary body as an attachment with a strong ETag (the SHA-256 of the
// body) and an RFC 9530 Repr-Digest. A matching If-None-Match gives 304 with the ETag and no body.
// The body is complete before anything is written, so an error is never answered with 304.
func writeDownload(w http.ResponseWriter, r *http.Request, media, filename string, body []byte) *Problem {
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	h := w.Header()
	h.Set(headerETag, etag)
	if noneMatchHits(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	h.Set("Content-Type", media)
	h.Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	// RFC 9530 §3: a Dictionary whose key is the algorithm ("sha-256", registered in §7.2) and
	// whose value is a Structured Fields Byte Sequence (RFC 8941 §3.3.5: base64 between colons).
	h.Set(headerReprDigest, "sha-256=:"+base64.StdEncoding.EncodeToString(sum[:])+":")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	return nil
}

// packFile is one file of a pack, read once from the store.
type packFile struct {
	name string // slash-separated path relative to the pack directory
	data []byte
}

// errPackTooLarge: the pack is over the download limit.
var errPackTooLarge = errors.New("pack is larger than the download limit")

// packPathAllowed reports whether rel is a file name of the evidence pack layout
// (EVIDENCE_PACK_SPEC.md §2, the same rules as the verifier's check V13).
func packPathAllowed(rel string) bool {
	switch rel {
	case evidence.FilePlan, evidence.FilePlanEnvelope, evidence.FilePlanTimestamp, evidence.FileManifest,
		evidence.FileManifestEnvelope, evidence.FileManifestTS, evidence.FileGroundTruth, evidence.FileCollection,
		evidence.FileTSARoot, evidence.FileVerifyGuide, evidence.FileKeyHistory:
		return true
	}
	parts := strings.Split(rel, "/")
	switch {
	case len(parts) == 2 && parts[0] == evidence.DirKeys:
		return strings.HasSuffix(parts[1], ".pub.pem")
	case len(parts) == 3 && parts[0] == evidence.DirCaptures:
		return isLowerHex64(parts[2]) && parts[1] == parts[2][:2]
	}
	return false
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// packRefusal is a reason the pack is not served; the detail is safe to send to the client.
type packRefusal struct{ detail string }

func (e *packRefusal) Error() string { return e.detail }

// readPack reads every file of the pack directory once, through an os.Root so that nothing outside
// the directory can be opened. Only regular files at paths of the pack layout are accepted: a
// symbolic link, a device, a socket or any other file is a refusal, not something to skip, because
// the archive must hold exactly the pack. The result is sorted by path.
func readPack(dir string, maxBytes int64) ([]packFile, error) {
	st, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, &packRefusal{"the ledger records this run but its pack is missing from the store"}
	}
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, &packRefusal{"the run's pack is not a plain directory in the store (a symbolic link is not followed)"}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	var (
		files []packFile
		total int64
	)
	err = fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return &packRefusal{fmt.Sprintf("the pack holds %s, which is not a regular file; it is not served", rel)}
		}
		if !packPathAllowed(rel) {
			return &packRefusal{fmt.Sprintf("the pack holds %s, which is not part of the evidence pack layout; it is not served", rel)}
		}
		if len(files) == maxPackEntries {
			return errPackTooLarge
		}
		f, err := root.Open(filepath.FromSlash(rel))
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		if fi, err := f.Stat(); err != nil {
			return err
		} else if !fi.Mode().IsRegular() {
			return &packRefusal{fmt.Sprintf("the pack holds %s, which is not a regular file; it is not served", rel)}
		}
		b, err := io.ReadAll(io.LimitReader(f, maxBytes-total+1))
		if err != nil {
			return err
		}
		if total += int64(len(b)); total > maxBytes {
			return errPackTooLarge
		}
		files = append(files, packFile{name: rel, data: b})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	return files, nil
}

// verifySnapshot writes the files read from the store into a private temporary directory and runs
// the offline verifier on that copy, so that the bytes served are exactly the bytes that verified
// (the store can change between two reads; the copy cannot).
func verifySnapshot(files []packFile, opts evidence.VerifyOptions) (*evidence.Report, error) {
	tmp, err := os.MkdirTemp("", "emserver-pack-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	for _, f := range files {
		p := filepath.Join(tmp, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(p, f.data, 0o600); err != nil {
			return nil, err
		}
	}
	return evidence.Verify(tmp, opts), nil
}

// packZip writes the files into a deterministic ZIP: entries in path order under the directory
// prefix/, stored without compression (no dependence on a compressor's output across Go
// versions), the fixed time 1980-01-01 00:00:00, no extra fields, no directory entries, no
// comment, and sizes and CRC-32 in the local headers (no data descriptors). The same files give
// the same bytes.
func packZip(prefix string, files []packFile) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		n := uint64(len(f.data))
		fh := &zip.FileHeader{
			Name: path.Join(prefix, f.name), Method: zip.Store,
			CreatorVersion: zipVersion20, ReaderVersion: zipVersion20,
			CRC32: crc32.ChecksumIEEE(f.data), CompressedSize64: n, UncompressedSize64: n,
		}
		fh.ModifiedDate, fh.ModifiedTime = zipDOSDate, 0 //nolint:staticcheck // the MS-DOS fields avoid the extra field Modified adds
		w, err := zw.CreateRaw(fh)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// handlePack serves GET /api/v1/runs/{runId}/pack: the run's sealed evidence pack as a ZIP. The
// gate is the run detail's: the pack must be present, its manifest.json must hash to the value the
// ledger recorded, and the offline verifier must pass with the same trust inputs. A pack that
// fails any of these is answered with 409 pack-not-verified and no bytes.
func (s *Server) handlePack(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	_, run, p := s.runFromPath(r)
	if p != nil {
		return p
	}
	opts, _, p := s.verifyOptions()
	if p != nil {
		return p
	}
	release, p := s.acquire(r)
	if p != nil {
		return p
	}
	defer release()
	maxBytes := s.opts.MaxPackBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxPackBytes
	}
	files, err := readPack(s.store.RunDir(run.RunID), maxBytes)
	var refusal *packRefusal
	switch {
	case errors.As(err, &refusal):
		return newProblem(http.StatusConflict, ProblemPackNotVerified, refusal.detail)
	case errors.Is(err, errPackTooLarge):
		return newProblem(http.StatusConflict, ProblemPackTooLarge, fmt.Sprintf(
			"the pack is larger than this server's download limit (%d bytes or %d files); copy runs/%s from the store and verify it with emverify",
			maxBytes, maxPackEntries, run.RunID))
	case err != nil:
		s.log.Error("reading pack for download", "run", run.RunID, "err", err)
		return internalError()
	}
	manifestOK := false
	for _, f := range files {
		if f.name == evidence.FileManifest {
			sum := sha256.Sum256(f.data)
			manifestOK = hex.EncodeToString(sum[:]) == run.ManifestSHA256
		}
	}
	if !manifestOK {
		return newProblem(http.StatusConflict, ProblemPackNotVerified, "the pack's manifest.json does not match the manifest hash recorded in the ledger")
	}
	rep, err := verifySnapshot(files, opts)
	if err != nil {
		s.log.Error("verifying pack for download", "run", run.RunID, "err", err)
		return internalError()
	}
	if !rep.OK {
		return newProblem(http.StatusConflict, ProblemPackNotVerified,
			"only a pack that verifies is served; GET /api/v1/runs/"+run.RunID+" lists the failing checks")
	}
	body, err := packZip(run.RunID, files)
	if err != nil {
		s.log.Error("writing pack archive", "run", run.RunID, "err", err)
		return internalError()
	}
	return writeDownload(w, r, mediaZip, run.RunID+".zip", body)
}

// runReport builds the run report data behind GET /api/v1/runs/{runId}/report and its PDF: only
// for a pack that is present, matches the ledger's manifest hash and verifies.
func (s *Server) runReport(r *http.Request) (*report.Data, string, *Problem) {
	if _, p := query(r); p != nil {
		return nil, "", p
	}
	_, run, p := s.runFromPath(r)
	if p != nil {
		return nil, "", p
	}
	opts, _, p := s.verifyOptions()
	if p != nil {
		return nil, "", p
	}
	release, p := s.acquire(r)
	if p != nil {
		return nil, "", p
	}
	defer release()
	dir := s.store.RunDir(run.RunID)
	ps := s.packState(dir, run)
	switch {
	case !ps.Present:
		return nil, "", newProblem(http.StatusConflict, ProblemPackNotVerified, "the ledger records this run but its pack is missing from the store")
	case !ps.MatchesLedger:
		return nil, "", newProblem(http.StatusConflict, ProblemPackNotVerified, "the pack's manifest.json does not match the manifest hash recorded in the ledger")
	}
	d, err := report.Build(dir, opts, s.opts.Now())
	if errors.Is(err, report.ErrNotVerified) {
		return nil, "", newProblem(http.StatusConflict, ProblemPackNotVerified,
			"a report is only produced for a pack that verifies; GET /api/v1/runs/"+run.RunID+" lists the failing checks")
	}
	if err != nil {
		s.log.Error("building report", "run", run.RunID, "err", err)
		return nil, "", internalError()
	}
	return d, run.RunID, nil
}

func (s *Server) handleReportPDF(w http.ResponseWriter, r *http.Request) *Problem {
	d, runID, p := s.runReport(r)
	if p != nil {
		return p
	}
	b, err := report.RenderPDF(d)
	if err != nil {
		s.log.Error("rendering PDF report", "run", runID, "err", err)
		return internalError()
	}
	return writeDownload(w, r, mediaPDF, runID+"-report.pdf", b)
}

func (s *Server) handleWeeklyReportPDF(w http.ResponseWriter, r *http.Request) *Problem {
	wk, p := s.weekly(r)
	if p != nil {
		return p
	}
	b, err := report.RenderWeeklyPDF(wk)
	if err != nil {
		s.log.Error("rendering weekly PDF", "week", wk.Week, "err", err)
		return internalError()
	}
	return writeDownload(w, r, mediaPDF, "weekly-"+wk.Week+".pdf", b)
}
