package evidence

// Archive timestamps: long-term renewal of a pack's timestamps (PRD F-EVD-13, NFR-LTV-02,
// ADR-0022, EVIDENCE_PACK_SPEC.md §15).
//
// A sealed pack is never changed. To keep it verifiable after a TSA certificate expires or an
// algorithm weakens, a renewal adds two files under archive-timestamps/: a canonical JSON
// statement and an RFC 3161 token over it. The statement commits to every file of the pack
// (the pack digest) and to every earlier timestamp token, so each renewal covers the original
// timestamps and all earlier renewals: the Evidence Record idea of RFC 4998 (§1.2, §5), not its
// ASN.1 syntax. Packs without renewals are unaffected.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/digitorus/pkcs7"
	"github.com/digitorus/timestamp"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
)

const (
	// DirArchiveTimestamps holds the renewals: NNNN.json (statement) and NNNN.tsr (token), NNNN
	// from 0001, contiguous. It is the only part of a pack that is ever added to after sealing,
	// and nothing in it is rewritten.
	DirArchiveTimestamps = "archive-timestamps"
	// ArchiveTimestampSchema identifies the statement format.
	ArchiveTimestampSchema = "https://evidencemesh.io/schemas/archive-timestamp/v1"
	// ArchiveHashAlgorithm is the only hash algorithm this verifier knows for statements. A later
	// renewal under a stronger algorithm (an RFC 4998 hash-tree renewal) needs a verifier release
	// that knows it; this one fails such a statement rather than guessing.
	ArchiveHashAlgorithm = "SHA-256"
	maxArchiveTimestamps = 9999
)

// ArchiveTimestamp is the statement one renewal time-stamps. Its canonical JSON (RFC 8785
// profile, §3) is the file archive-timestamps/NNNN.json; the RFC 3161 token in NNNN.tsr has the
// message imprint SHA-256(that file).
type ArchiveTimestamp struct {
	Schema        string `json:"schema"`
	Seq           int    `json:"seq"`
	HashAlgorithm string `json:"hashAlgorithm"`
	// PackDigest is SHA-256 of the pack listing: one line "<sha256 hex>  <path>\n" per file of
	// the pack outside archive-timestamps/, sorted by path (byte order). It is the output of
	// `sha256sum` over the sorted file list, hashed once more.
	PackDigest string `json:"packDigest"`
	PackFiles  int    `json:"packFiles"`
	// CoveredTokens are every earlier timestamp token: each *.tsr file of the pack outside
	// archive-timestamps/ (sorted by path), then archive-timestamps/0001.tsr … NNNN-1.
	CoveredTokens []CoveredToken `json:"coveredTokens"`
}

// CoveredToken names an earlier timestamp token and its SHA-256.
type CoveredToken struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// ArchiveTrust is what the archive check needs: the TSA roots to chain tokens to (nil: tokens are
// checked but not chained), whether they were supplied independently, and optionally the time of
// verification (zero: the newest renewal's currency is not evaluated).
type ArchiveTrust struct {
	Roots       *x509.CertPool
	Independent bool
	Now         time.Time
}

// TokenValidity is one timestamp token of the chain as the archive check saw it.
type TokenValidity struct {
	Path          string    `json:"path"`
	Time          time.Time `json:"time"`
	SignerSubject string    `json:"signerSubject"`
	// ValidUntil is the earliest notAfter of the signer certificate and the certificates the
	// token carries. Supplied roots may expire earlier; the chain check uses them, this field
	// does not.
	ValidUntil time.Time `json:"validUntil"`
}

// ArchiveChain is the outcome of checking a pack's archive timestamps.
type ArchiveChain struct {
	// Sealed are the timestamp tokens of the sealed pack (*.tsr outside archive-timestamps/).
	Sealed []TokenValidity `json:"sealed"`
	// Renewals are the archive timestamps, in order.
	Renewals []TokenValidity `json:"renewals"`
	// RenewBy is when the next renewal is due at the latest: the earliest ValidUntil among the
	// tokens the next renewal must find valid (the sealed tokens when there is no renewal yet,
	// else the newest renewal).
	RenewBy    time.Time `json:"renewBy"`
	PackDigest string    `json:"packDigest"`
	PackFiles  int       `json:"packFiles"`
	Problems   []string  `json:"problems,omitempty"`
	Warnings   []string  `json:"warnings,omitempty"`
}

// fileDigest is one line of the pack listing.
type fileDigest struct {
	path, sha256 string
}

// packListing hashes every regular file of fsys outside archive-timestamps/, sorted by path.
func packListing(fsys fs.FS) ([]fileDigest, error) {
	var out []fileDigest
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p == DirArchiveTimestamps {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		out = append(out, fileDigest{path: p, sha256: sha256Hex(b)})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out, err
}

// listingDigest is the pack digest of a listing (see ArchiveTimestamp.PackDigest).
func listingDigest(files []fileDigest) string {
	var b strings.Builder
	for _, f := range files {
		b.WriteString(f.sha256 + "  " + f.path + "\n")
	}
	return sha256Hex([]byte(b.String()))
}

// PackDigest returns the pack digest of fsys and the number of files it covers.
func PackDigest(fsys fs.FS) (string, int, error) {
	files, err := packListing(fsys)
	if err != nil {
		return "", 0, err
	}
	return listingDigest(files), len(files), nil
}

// archivePath is the file of renewal seq with extension ext (".json" or ".tsr").
func archivePath(seq int, ext string) string {
	return fmt.Sprintf("%s/%04d%s", DirArchiveTimestamps, seq, ext)
}

// archiveSeq parses the renewal number of a file name inside archive-timestamps/ ("0001.json").
func archiveSeq(name string) (seq int, ext string, ok bool) {
	ext = path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if (ext != ".json" && ext != ".tsr") || len(base) != 4 {
		return 0, "", false
	}
	for _, c := range base {
		if c < '0' || c > '9' {
			return 0, "", false
		}
	}
	n, _ := strconv.Atoi(base)
	return n, ext, n >= 1 && n <= maxArchiveTimestamps
}

// IsArchiveTimestampPath reports whether rel is a file name of the archive-timestamps/ layout.
// Contiguity and pairing are checked by CheckArchiveChain.
func IsArchiveTimestampPath(rel string) bool {
	dir, name, ok := strings.Cut(rel, "/")
	if !ok || dir != DirArchiveTimestamps || strings.Contains(name, "/") {
		return false
	}
	_, _, ok = archiveSeq(name)
	return ok
}

// HasArchiveTimestamps reports whether the pack holds an archive-timestamps/ directory.
func HasArchiveTimestamps(fsys fs.FS) bool {
	st, err := fs.Stat(fsys, DirArchiveTimestamps)
	return err == nil && st.IsDir()
}

// archiveCount checks the layout of archive-timestamps/ and returns the number of renewals.
func archiveCount(fsys fs.FS) (int, []string) {
	entries, err := fs.ReadDir(fsys, DirArchiveTimestamps)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, []string{"archive-timestamps/ unreadable: " + err.Error()}
	}
	var problems []string
	have := map[string]bool{}
	maxSeq := 0
	for _, e := range entries {
		seq, ext, ok := archiveSeq(e.Name())
		if !ok || !e.Type().IsRegular() {
			problems = append(problems, "unexpected entry archive-timestamps/"+e.Name())
			continue
		}
		have[fmt.Sprintf("%04d%s", seq, ext)] = true
		if seq > maxSeq {
			maxSeq = seq
		}
	}
	for i := 1; i <= maxSeq; i++ {
		for _, ext := range []string{".json", ".tsr"} {
			if !have[fmt.Sprintf("%04d%s", i, ext)] {
				problems = append(problems, "missing "+archivePath(i, ext)+" (renewals are numbered 0001, 0002, … without gaps, each a .json and a .tsr)")
			}
		}
	}
	if maxSeq == 0 && len(problems) == 0 {
		problems = append(problems, "archive-timestamps/ is empty")
	}
	return maxSeq, problems
}

// parsedToken is a timestamp token whose CMS signature checked out (not its imprint).
type parsedToken struct {
	path   string
	time   time.Time
	signer *x509.Certificate
	certs  []*x509.Certificate
}

func (p parsedToken) validity() TokenValidity {
	until := p.signer.NotAfter
	for _, c := range p.certs {
		if c.NotAfter.Before(until) {
			until = c.NotAfter
		}
	}
	return TokenValidity{Path: p.path, Time: p.time.UTC(), SignerSubject: p.signer.Subject.String(), ValidUntil: until.UTC()}
}

// parseToken reads the time and the signer of an RFC 3161 token, checking its CMS signature with
// the embedded signer certificate. The imprint is checked elsewhere (V05/V06, P02, or the
// statement of a renewal).
func parseToken(p string, tok []byte) (parsedToken, error) {
	ts, err := timestamp.Parse(tok)
	if err != nil {
		return parsedToken{}, fmt.Errorf("%s: %w", p, err)
	}
	p7, err := pkcs7.Parse(tok)
	if err != nil {
		return parsedToken{}, fmt.Errorf("%s: %w", p, err)
	}
	signer := p7.GetOnlySigner()
	if signer == nil {
		return parsedToken{}, fmt.Errorf("%s: the token must have exactly one signer whose certificate is embedded", p)
	}
	return parsedToken{path: p, time: ts.Time, signer: signer, certs: ts.Certificates}, nil
}

// validAt checks that token p's TSA certificate was valid at t: chained to roots at t with the
// time-stamping usage when roots are given, else the signer certificate's validity period only.
func (p parsedToken) validAt(t time.Time, roots *x509.CertPool) error {
	if roots == nil {
		if t.Before(p.signer.NotBefore) || t.After(p.signer.NotAfter) {
			return fmt.Errorf("its TSA certificate is valid %s to %s", p.signer.NotBefore.UTC().Format(time.RFC3339), p.signer.NotAfter.UTC().Format(time.RFC3339))
		}
		return nil
	}
	inter := x509.NewCertPool()
	for _, c := range p.certs {
		if !c.Equal(p.signer) {
			inter.AddCert(c)
		}
	}
	_, err := p.signer.Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, CurrentTime: t,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageTimeStamping}})
	if err != nil {
		return fmt.Errorf("its TSA certificate does not chain to a trusted root at that time (valid %s to %s): %w",
			p.signer.NotBefore.UTC().Format(time.RFC3339), p.signer.NotAfter.UTC().Format(time.RFC3339), err)
	}
	return nil
}

// CheckArchiveChain checks the archive timestamps of the pack in fsys (a run pack or a period
// pack). Every check is a rule on the files and the supplied roots; with tr.Now set it also says
// whether the newest renewal is still within its TSA certificate's validity. It reports every
// problem it finds rather than stopping at the first.
//
// For renewal i (from 1):
//   - the statement is canonical JSON, has the known schema, seq i and hash algorithm SHA-256;
//   - its pack digest and file count equal those recomputed from the pack;
//   - its coveredTokens are exactly the sealed tokens and renewals 1…i-1, with their SHA-256;
//   - its token is a valid RFC 3161 token over SHA-256(statement) (VerifyToken; chained to
//     tr.Roots at its own time when roots are given);
//   - its time is not before the time of any token it covers;
//   - every token it must preserve was still valid at its time: for renewal 1 every sealed token,
//     for a later renewal the renewal before it (RFC 4998 §5.3 step 2).
func CheckArchiveChain(fsys fs.FS, tr ArchiveTrust) *ArchiveChain {
	ch := &ArchiveChain{}
	n, problems := archiveCount(fsys)
	ch.Problems = append(ch.Problems, problems...)
	files, err := packListing(fsys)
	if err != nil {
		ch.Problems = append(ch.Problems, "pack listing: "+err.Error())
		return ch
	}
	ch.PackDigest, ch.PackFiles = listingDigest(files), len(files)

	var covered []CoveredToken
	var mustBeValid []parsedToken
	var latest time.Time
	for _, f := range files {
		if path.Ext(f.path) != ".tsr" {
			continue
		}
		covered = append(covered, CoveredToken{Path: f.path, SHA256: f.sha256})
		b, err := fs.ReadFile(fsys, f.path)
		if err != nil {
			ch.Problems = append(ch.Problems, err.Error())
			continue
		}
		pt, err := parseToken(f.path, b)
		if err != nil {
			ch.Problems = append(ch.Problems, "sealed timestamp "+err.Error())
			continue
		}
		mustBeValid = append(mustBeValid, pt)
		ch.Sealed = append(ch.Sealed, pt.validity())
		if pt.time.After(latest) {
			latest = pt.time
		}
	}
	if len(covered) == 0 {
		ch.Problems = append(ch.Problems, "the pack has no timestamp token (*.tsr) to preserve")
	}

	for i := 1; i <= n; i++ {
		stmtPath, tokPath := archivePath(i, ".json"), archivePath(i, ".tsr")
		stmtBytes, err1 := fs.ReadFile(fsys, stmtPath)
		tok, err2 := fs.ReadFile(fsys, tokPath)
		if err1 != nil || err2 != nil {
			// archiveCount already reported the missing file; nothing after it can be checked.
			return ch.finish(mustBeValid, tr)
		}
		p := func(format string, a ...any) {
			ch.Problems = append(ch.Problems, fmt.Sprintf("renewal %04d: ", i)+fmt.Sprintf(format, a...))
		}
		var st ArchiveTimestamp
		dec := json.NewDecoder(bytes.NewReader(stmtBytes))
		dec.DisallowUnknownFields()
		switch {
		case dec.Decode(&st) != nil:
			p("%s is not an archive timestamp statement", stmtPath)
		case !isCanonical(stmtBytes):
			p("%s is not RFC 8785 canonical JSON", stmtPath)
		case st.Schema != ArchiveTimestampSchema:
			p("schema %q is not known to this verifier (want %s)", st.Schema, ArchiveTimestampSchema)
		case st.HashAlgorithm != ArchiveHashAlgorithm:
			p("hash algorithm %q is not known to this verifier (it knows %s); use a verifier release that lists it", st.HashAlgorithm, ArchiveHashAlgorithm)
		default:
			if st.Seq != i {
				p("seq %d, want %d", st.Seq, i)
			}
			if st.PackDigest != ch.PackDigest || st.PackFiles != ch.PackFiles {
				p("pack digest %s over %d files, recomputed %s over %d files: the pack changed after this renewal",
					short(st.PackDigest), st.PackFiles, short(ch.PackDigest), ch.PackFiles)
			}
			if !coveredEqual(st.CoveredTokens, covered) {
				p("coveredTokens do not list exactly the earlier timestamp tokens and their SHA-256 (%d listed, %d expected)", len(st.CoveredTokens), len(covered))
			}
		}
		info, err := VerifyToken(tok, stmtBytes, tr.Roots)
		pt, perr := parseToken(tokPath, tok)
		if err != nil || perr != nil {
			p("token: %v", errors.Join(err, perr))
		} else {
			ch.Renewals = append(ch.Renewals, pt.validity())
			if pt.time.Before(latest) {
				p("time %s is before an earlier timestamp it covers (%s)", info.Time.UTC().Format(time.RFC3339), latest.UTC().Format(time.RFC3339))
			}
			for _, prev := range mustBeValid {
				if err := prev.validAt(pt.time, tr.Roots); err != nil {
					p("made %s, when the timestamp %s it preserves was no longer valid: %v", pt.time.UTC().Format(time.RFC3339), prev.path, err)
				}
			}
			latest = pt.time
			mustBeValid = []parsedToken{pt}
		}
		covered = append(covered, CoveredToken{Path: tokPath, SHA256: sha256Hex(tok)})
	}
	return ch.finish(mustBeValid, tr)
}

func (ch *ArchiveChain) finish(current []parsedToken, tr ArchiveTrust) *ArchiveChain {
	for _, t := range current {
		v := t.validity()
		if ch.RenewBy.IsZero() || v.ValidUntil.Before(ch.RenewBy) {
			ch.RenewBy = v.ValidUntil
		}
	}
	if !tr.Now.IsZero() && !ch.RenewBy.IsZero() && tr.Now.After(ch.RenewBy) && len(ch.Renewals) > 0 {
		ch.Warnings = append(ch.Warnings, fmt.Sprintf("the newest archive timestamp's TSA certificate expired on %s (checked at %s): the chain can no longer be extended; it shows the pack existed by %s",
			ch.RenewBy.Format(time.RFC3339), tr.Now.UTC().Format(time.RFC3339), ch.Renewals[len(ch.Renewals)-1].Time.Format(time.RFC3339)))
	}
	return ch
}

func coveredEqual(a, b []CoveredToken) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ArchiveCheck turns the chain into the verifier check id (V21 for run packs, P12 for period
// packs). It passes with a warning when the TSA roots were not supplied independently or the
// newest renewal is past its certificate's validity.
func ArchiveCheck(id string, ch *ArchiveChain, tr ArchiveTrust) Check {
	c := Check{ID: id, Title: "Archive timestamp chain (long-term renewal)", OK: len(ch.Problems) == 0}
	if !c.OK {
		c.Detail = strings.Join(ch.Problems, "; ")
		return c
	}
	var parts []string
	for i, r := range ch.Renewals {
		parts = append(parts, fmt.Sprintf("renewal %04d at %s by %q", i+1, r.Time.Format(time.RFC3339), r.SignerSubject))
	}
	c.Detail = fmt.Sprintf("%d renewal(s) over pack digest %s (%d files) and every earlier timestamp; each made while the timestamps it preserves were valid: %s; renew before %s. Not checked: revocation of TSA certificates, and whether an algorithm was already weak when a renewal was made (ADR-0022)",
		len(ch.Renewals), short(ch.PackDigest), ch.PackFiles, strings.Join(parts, ", "), ch.RenewBy.Format(time.RFC3339))
	var notes []string
	switch {
	case tr.Roots == nil:
		notes = append(notes, "no TSA root available: renewal tokens are checked but not chained to a trusted authority")
	case !tr.Independent:
		notes = append(notes, "TSA roots not supplied independently (development root shipped in the pack): supply the roots of every TSA used, with --tsa-root")
	}
	notes = append(notes, ch.Warnings...)
	if len(notes) > 0 {
		c.Warning = true
		c.Detail += ". " + strings.Join(notes, "; ")
	}
	return c
}

// ArchiveRenewal is what RenewArchive added.
type ArchiveRenewal struct {
	Seq           int
	StatementPath string
	TokenPath     string
	Statement     ArchiveTimestamp
	Chain         *ArchiveChain // the chain as checked after the renewal (without roots)
}

// RenewArchive adds the next archive timestamp to the pack directory dir: a statement over the
// pack digest and every earlier timestamp token, time-stamped by tsa. Sealed files are only read.
// It refuses a pack whose existing chain does not check (without roots), and removes the new files
// again when the renewal itself does not check: for example when a timestamp it must preserve has
// already expired, which no renewal can repair (RFC 4998 §5.2: renew before).
func RenewArchive(ctx context.Context, dir string, tsa Timestamper) (*ArchiveRenewal, error) {
	fsys := os.DirFS(dir)
	before := CheckArchiveChain(fsys, ArchiveTrust{})
	if len(before.Problems) > 0 {
		return nil, fmt.Errorf("evidence: the pack's archive timestamps do not check; not renewing: %s", strings.Join(before.Problems, "; "))
	}
	n, _ := archiveCount(fsys)
	if n >= maxArchiveTimestamps {
		return nil, fmt.Errorf("evidence: the pack already has %d archive timestamps", n)
	}
	files, err := packListing(fsys)
	if err != nil {
		return nil, err
	}
	var covered []CoveredToken
	for _, f := range files {
		if path.Ext(f.path) == ".tsr" {
			covered = append(covered, CoveredToken{Path: f.path, SHA256: f.sha256})
		}
	}
	for i := 1; i <= n; i++ {
		b, err := fs.ReadFile(fsys, archivePath(i, ".tsr"))
		if err != nil {
			return nil, err
		}
		covered = append(covered, CoveredToken{Path: archivePath(i, ".tsr"), SHA256: sha256Hex(b)})
	}
	st := ArchiveTimestamp{Schema: ArchiveTimestampSchema, Seq: n + 1, HashAlgorithm: ArchiveHashAlgorithm,
		PackDigest: listingDigest(files), PackFiles: len(files), CoveredTokens: covered}
	stmt, err := canon.Marshal(st)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(stmt)
	tok, err := tsa.Timestamp(ctx, digest[:])
	if err != nil {
		return nil, fmt.Errorf("evidence: archive timestamp: %w", err)
	}
	if _, err := VerifyToken(tok, stmt, nil); err != nil {
		return nil, fmt.Errorf("evidence: the TSA's token does not cover the statement: %w", err)
	}
	r := &ArchiveRenewal{Seq: st.Seq, StatementPath: archivePath(st.Seq, ".json"), TokenPath: archivePath(st.Seq, ".tsr"), Statement: st}
	if err := os.MkdirAll(filepath.Join(dir, DirArchiveTimestamps), 0o750); err != nil {
		return nil, err
	}
	written := []string{}
	undo := func() {
		for _, p := range written {
			_ = os.Remove(p)
		}
		if n == 0 {
			_ = os.Remove(filepath.Join(dir, DirArchiveTimestamps))
		}
	}
	for _, f := range []struct {
		rel  string
		data []byte
	}{{r.StatementPath, stmt}, {r.TokenPath, tok}} {
		p := filepath.Join(dir, filepath.FromSlash(f.rel))
		if err := writeNew(p, f.data); err != nil {
			undo()
			return nil, err
		}
		written = append(written, p)
	}
	r.Chain = CheckArchiveChain(fsys, ArchiveTrust{})
	if len(r.Chain.Problems) > 0 {
		undo()
		return nil, fmt.Errorf("evidence: renewal not kept: %s", strings.Join(r.Chain.Problems, "; "))
	}
	return r, nil
}

// writeNew creates path with data, refusing to overwrite (O_EXCL), mode 0600 like the pack writer.
func writeNew(p string, data []byte) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- inside the operator's pack
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// ArchiveTrustFor returns the archive-check trust of a verification: the independently supplied
// roots, else the development root shipped in the pack (FileTSARoot), else none, as V04 does.
func ArchiveTrustFor(fsys fs.FS, opts VerifyOptions) ArchiveTrust {
	if opts.TSARoots != nil {
		return ArchiveTrust{Roots: opts.TSARoots, Independent: true, Now: opts.Now}
	}
	if b, err := fs.ReadFile(fsys, FileTSARoot); err == nil {
		if pool, err := PoolFromPEM(b); err == nil {
			return ArchiveTrust{Roots: pool, Now: opts.Now}
		}
	}
	return ArchiveTrust{Now: opts.Now}
}
