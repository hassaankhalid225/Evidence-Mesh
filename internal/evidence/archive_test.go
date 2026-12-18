package evidence_test

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Archive timestamps (PRD F-EVD-13, NFR-LTV-02, ADR-0022): a renewal adds an RFC 3161 timestamp
// over the pack digest and every earlier timestamp, without touching the sealed files; V21 checks
// the chain. Every TSA here is a development TSA in the test process; no public TSA is called.

// fixedClock returns a clock that always says t.
func fixedClock(t time.Time) func() time.Time { return func() time.Time { return t } }

// devTSA is a development TSA that answers with time at, whose certificates are valid until
// at+validity, and from one hour before at or before the real time, whichever is earlier: the CMS
// signature of a token carries the real signing time, which must fall inside the certificate's
// validity too (see evidence.NewLocalTSAValidBetween).
func devTSA(t *testing.T, at time.Time, validity time.Duration) *evidence.LocalTSA {
	t.Helper()
	from := at
	if now := time.Now(); now.Before(from) {
		from = now
	}
	if !at.Add(validity).After(time.Now()) {
		t.Fatalf("a TSA certificate valid until %s has expired in real time; choose later times", at.Add(validity))
	}
	tsa, err := evidence.NewLocalTSAValidBetween(fixedClock(at), from.Add(-time.Hour), at.Add(validity))
	if err != nil {
		t.Fatal(err)
	}
	return tsa
}

// withRoots returns opts trusting additionally the roots of the given TSAs.
func withRoots(t *testing.T, opts evidence.VerifyOptions, tsas ...*evidence.LocalTSA) evidence.VerifyOptions {
	t.Helper()
	pool := x509.NewCertPool()
	if opts.TSARoots != nil {
		pool = opts.TSARoots.Clone()
	}
	for _, tsa := range tsas {
		if !pool.AppendCertsFromPEM(tsa.RootPEM) {
			t.Fatal("bad TSA root")
		}
	}
	opts.TSARoots = pool
	return opts
}

func renew(t *testing.T, dir string, tsa evidence.Timestamper) *evidence.ArchiveRenewal {
	t.Helper()
	r, err := evidence.RenewArchive(context.Background(), dir, tsa)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// withoutV21 returns the report's checks other than V21.
func withoutV21(rep *evidence.Report) []evidence.Check {
	var out []evidence.Check
	for _, c := range rep.Checks {
		if c.ID != "V21" {
			out = append(out, c)
		}
	}
	return out
}

// committedPackDirs lists the committed test pack of every released rule set and the extra packs
// some rule sets have (rs-1.4.0/listing-cap, rs-1.5.0/dual-path, rs-1.8.0/plan-change).
func committedPackDirs(t *testing.T) [][]string {
	t.Helper()
	var out [][]string
	for _, rs := range reconcile.ReleasedRuleSets() {
		out = append(out, []string{rs.ID})
		dir, _ := committedPack(t, rs.ID)
		entries, err := os.ReadDir(filepath.Dir(dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() && e.Name() != "pack" {
				out = append(out, []string{rs.ID, e.Name()})
			}
		}
	}
	return out
}

// A pack sealed under every released rule set can be renewed twice, by two other TSAs, and still
// verifies: every earlier check is unchanged and V21 passes. The committed pack itself (never
// renewed) has no V21 at all.
func TestCommittedPacksOfEveryRuleSetCanBeRenewed(t *testing.T) {
	later := time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)
	for _, id := range committedPackDirs(t) {
		t.Run(strings.Join(id, "/"), func(t *testing.T) {
			src, opts := committedPack(t, id[0], id[1:]...)
			orig := evidence.Verify(src, opts)
			if !orig.OK || checkOf(orig, "V21").ID != "" {
				t.Fatalf("committed pack: OK %v, V21 %+v", orig.OK, checkOf(orig, "V21"))
			}
			dir := copyDir(t, src)
			tsa1, tsa2 := devTSA(t, later, 5*365*24*time.Hour), devTSA(t, later.AddDate(3, 0, 0), 5*365*24*time.Hour)
			r1 := renew(t, dir, tsa1)
			r2 := renew(t, dir, tsa2)
			if r1.Seq != 1 || r2.Seq != 2 || len(r2.Statement.CoveredTokens) != len(r1.Statement.CoveredTokens)+1 {
				t.Fatalf("renewals %d %d covering %d and %d tokens", r1.Seq, r2.Seq, len(r1.Statement.CoveredTokens), len(r2.Statement.CoveredTokens))
			}
			rep := evidence.Verify(dir, withRoots(t, opts, tsa1, tsa2))
			v21 := checkOf(rep, "V21")
			if !rep.OK || !v21.OK || v21.Warning || !strings.Contains(v21.Detail, "2 renewal(s)") {
				t.Fatalf("renewed pack: %v; V21 %+v", failed(rep), v21)
			}
			if !reflect.DeepEqual(withoutV21(rep), orig.Checks) {
				t.Errorf("renewal changed the other checks:\n%v\n%v", withoutV21(rep), orig.Checks)
			}
			// Without the renewal TSAs' roots the chain cannot be trusted: V21 fails, nothing else.
			if rep := evidence.Verify(dir, opts); rep.OK || len(failed(rep)) != 1 || !strings.HasPrefix(failed(rep)[0], "V21 ") {
				t.Errorf("renewal roots missing: %v", failed(rep))
			}
		})
	}
}

// renewedPack builds a fresh pack (its development TSA root shipped in it) and renews it twice
// with TSAs whose roots strict() then trusts.
func renewedPack(t *testing.T) (built, evidence.VerifyOptions) {
	t.Helper()
	b := buildPack(t, sim.DefaultProfile(), nil)
	tsa1 := devTSA(t, t0.AddDate(1, 0, 0), 10*365*24*time.Hour)
	tsa2 := devTSA(t, t0.AddDate(2, 0, 0), 10*365*24*time.Hour)
	renew(t, b.dir, tsa1)
	renew(t, b.dir, tsa2)
	opts := withRoots(t, b.strict(), tsa1, tsa2)
	if rep := evidence.Verify(b.dir, opts); !rep.OK || !checkOf(rep, "V21").OK {
		t.Fatalf("renewed pack does not verify: %v %+v", failed(rep), checkOf(rep, "V21"))
	}
	return b, opts
}

// restamp rewrites renewal seq's statement with edit applied, time-stamped again by a trusted TSA:
// what someone who can obtain timestamps, but not change history, could do.
func restamp(t *testing.T, dir string, seq int, tsa evidence.Timestamper, edit func(*evidence.ArchiveTimestamp)) {
	t.Helper()
	p := filepath.Join(dir, evidence.DirArchiveTimestamps, "000"+string(rune('0'+seq)))
	var st evidence.ArchiveTimestamp
	b, err := os.ReadFile(p + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	edit(&st)
	writeRenewal(t, p, st, tsa)
}

// writeRenewal writes statement st and a token over it from tsa to p.json and p.tsr (overwriting).
func writeRenewal(t *testing.T, p string, st evidence.ArchiveTimestamp, tsa evidence.Timestamper) {
	t.Helper()
	stmt, err := canon.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	d := sha256.Sum256(stmt)
	tok, err := tsa.Timestamp(context.Background(), d[:])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p+".json", stmt, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p+".tsr", tok, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Every change to a renewed pack fails V21 (and, for sealed content, the checks that already
// covered it), including files no other check binds (VERIFY.md) and every rule of the chain.
func TestRenewedPackTamperingFailsV21(t *testing.T) {
	b, opts := renewedPack(t)
	trustedTSA := devTSA(t, t0.AddDate(2, 1, 0), 10*365*24*time.Hour)
	opts = withRoots(t, opts, trustedTSA)
	cases := []struct {
		name   string
		tamper func(t *testing.T, dir string)
		want   string // in the V21 detail
		others bool   // other checks fail too
	}{
		{"capture byte changed", func(t *testing.T, dir string) {
			caps, _ := filepath.Glob(filepath.Join(dir, "captures", "*", "*"))
			mutate(t, caps[0])
		}, "the pack changed after this renewal", true},
		{"VERIFY.md changed (bound by no other check)", func(t *testing.T, dir string) {
			mutate(t, filepath.Join(dir, evidence.FileVerifyGuide))
		}, "the pack changed after this renewal", false},
		{"file added to the sealed pack", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "the pack changed after this renewal", true},
		{"statement edited", func(t *testing.T, dir string) {
			mutate(t, filepath.Join(dir, evidence.DirArchiveTimestamps, "0001.json"))
		}, "renewal 0001", false},
		{"renewal token corrupted", func(t *testing.T, dir string) {
			mutate(t, filepath.Join(dir, evidence.DirArchiveTimestamps, "0002.tsr"))
		}, "renewal 0002: token", false},
		{"first renewal removed", func(t *testing.T, dir string) {
			for _, ext := range []string{".json", ".tsr"} {
				if err := os.Remove(filepath.Join(dir, evidence.DirArchiveTimestamps, "0001"+ext)); err != nil {
					t.Fatal(err)
				}
			}
		}, "missing archive-timestamps/0001.json", false},
		{"renewals swapped", func(t *testing.T, dir string) {
			a := filepath.Join(dir, evidence.DirArchiveTimestamps)
			for _, ext := range []string{".json", ".tsr"} {
				if err := os.Rename(filepath.Join(a, "0001"+ext), filepath.Join(a, "x"+ext)); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(a, "0002"+ext), filepath.Join(a, "0001"+ext)); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(a, "x"+ext), filepath.Join(a, "0002"+ext)); err != nil {
					t.Fatal(err)
				}
			}
		}, "seq 2, want 1", false},
		{"stray file in archive-timestamps", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, evidence.DirArchiveTimestamps, "notes.txt"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "unexpected entry archive-timestamps/notes.txt", true},
		{"re-stamped without an earlier token", func(t *testing.T, dir string) {
			restamp(t, dir, 2, trustedTSA, func(st *evidence.ArchiveTimestamp) { st.CoveredTokens = st.CoveredTokens[:len(st.CoveredTokens)-1] })
		}, "coveredTokens do not list exactly the earlier timestamp tokens", false},
		{"re-stamped with a wrong token hash", func(t *testing.T, dir string) {
			restamp(t, dir, 1, trustedTSA, func(st *evidence.ArchiveTimestamp) { st.CoveredTokens[0].SHA256 = strings.Repeat("0", 64) })
		}, "coveredTokens do not list exactly", false},
		{"re-stamped under an unknown hash algorithm", func(t *testing.T, dir string) {
			restamp(t, dir, 2, trustedTSA, func(st *evidence.ArchiveTimestamp) { st.HashAlgorithm = "SHA-512" })
		}, `hash algorithm "SHA-512" is not known to this verifier`, false},
		{"re-stamped under an unknown schema", func(t *testing.T, dir string) {
			restamp(t, dir, 1, trustedTSA, func(st *evidence.ArchiveTimestamp) { st.Schema += "2" })
		}, "is not known to this verifier", false},
		{"re-stamped over another pack digest", func(t *testing.T, dir string) {
			restamp(t, dir, 1, trustedTSA, func(st *evidence.ArchiveTimestamp) { st.PackDigest = strings.Repeat("a", 64) })
		}, "the pack changed after this renewal", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyDir(t, b.dir)
			tc.tamper(t, dir)
			rep := evidence.Verify(dir, opts)
			v21 := checkOf(rep, "V21")
			if rep.OK || v21.OK || !strings.Contains(v21.Detail, tc.want) {
				t.Fatalf("V21 %+v", v21)
			}
			if others := len(failed(rep)) > 1; others != tc.others {
				t.Errorf("other checks failing = %v, want %v: %v", others, tc.others, failed(rep))
			}
		})
	}
}

// mutate changes one byte of a file.
func mutate(t *testing.T, p string) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, flipOne(b), 0o600); err != nil {
		t.Fatal(err)
	}
}

// RFC 4998 §5.3 step 2: each archive timestamp must have been made while the timestamps it
// preserves were still valid. A pack sealed by a TSA whose certificate expires one year from now
// (real time: see devTSA): renewed six months from now it verifies, and a later renewal by a
// longer-lived TSA keeps it verifiable past that year; renewed two years from now it cannot be
// (renew refuses, and a renewal written anyway fails V21).
func TestRenewalMustPrecedeTSACertificateExpiry(t *testing.T) {
	year := 365 * 24 * time.Hour
	base := time.Now().UTC().Truncate(time.Second)
	// The TSA that sealed the pack (at t0+1s… by the test clock); its certificate ends base+1y.
	shortTSA, err := evidence.NewLocalTSAValidBetween(clock(), t0.Add(-time.Hour), base.Add(year))
	if err != nil {
		t.Fatal(err)
	}
	b := buildPackAfterSeed(t, sim.DefaultProfile(), nil, nil, fixedSigner(t), withTSA(shortTSA))

	t.Run("renewed in time", func(t *testing.T) {
		dir := copyDir(t, b.dir)
		mid := devTSA(t, base.AddDate(0, 6, 0), year) // valid to base+1.5y
		renew(t, dir, mid)
		late := devTSA(t, base.AddDate(1, 3, 0), 10*year)
		renew(t, dir, late)
		opts := withRoots(t, b.strict(), mid, late)
		opts.Now = base.AddDate(5, 0, 0)
		rep := evidence.Verify(dir, opts)
		if v21 := checkOf(rep, "V21"); !rep.OK || !v21.OK || v21.Warning {
			t.Fatalf("%v; V21 %+v", failed(rep), v21)
		}
		ch := evidence.CheckArchiveChain(os.DirFS(dir), evidence.ArchiveTrust{Roots: opts.TSARoots})
		if want := base.AddDate(1, 3, 0).Add(10 * year).UTC(); !ch.RenewBy.Equal(want) {
			t.Errorf("renew by %s, want %s", ch.RenewBy, want)
		}
	})

	t.Run("renewal after expiry is refused", func(t *testing.T) {
		dir := copyDir(t, b.dir)
		_, err := evidence.RenewArchive(context.Background(), dir, devTSA(t, base.AddDate(2, 0, 0), year))
		if err == nil || !strings.Contains(err.Error(), "no longer valid") {
			t.Fatalf("err %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, evidence.DirArchiveTimestamps)); !os.IsNotExist(err) {
			t.Errorf("refused renewal left files behind: %v", err)
		}
	})

	t.Run("late renewal written anyway fails V21", func(t *testing.T) {
		dir := copyDir(t, b.dir)
		late := devTSA(t, base.AddDate(2, 0, 0), year)
		writeRenewal(t, filepath.Join(dir, evidence.DirArchiveTimestamps, "0001"), statementFor(t, dir, 1), late)
		rep := evidence.Verify(dir, withRoots(t, b.strict(), late))
		v21 := checkOf(rep, "V21")
		if rep.OK || v21.OK || !strings.Contains(v21.Detail, "no longer valid") || !strings.Contains(v21.Detail, "plan.tsr") {
			t.Fatalf("V21 %+v", v21)
		}
		// Without roots, the signer certificate's own validity period is still compared.
		ch := evidence.CheckArchiveChain(os.DirFS(dir), evidence.ArchiveTrust{})
		if len(ch.Problems) == 0 {
			t.Error("late renewal accepted without roots")
		}
	})

	t.Run("renewal dated before the sealed timestamps fails", func(t *testing.T) {
		dir := copyDir(t, b.dir)
		early := devTSA(t, t0.Add(-30*time.Minute), 30*year)
		writeRenewal(t, filepath.Join(dir, evidence.DirArchiveTimestamps, "0001"), statementFor(t, dir, 1), early)
		rep := evidence.Verify(dir, withRoots(t, b.strict(), early))
		if v21 := checkOf(rep, "V21"); v21.OK || !strings.Contains(v21.Detail, "before an earlier timestamp it covers") {
			t.Fatalf("V21 %+v", v21)
		}
		if _, err := evidence.RenewArchive(context.Background(), copyDir(t, b.dir), early); err == nil {
			t.Error("RenewArchive accepted a TSA time before the sealed timestamps")
		}
	})

	t.Run("newest renewal expired at verification time warns", func(t *testing.T) {
		dir := copyDir(t, b.dir)
		mid := devTSA(t, base.AddDate(0, 6, 0), year)
		renew(t, dir, mid)
		opts := withRoots(t, b.strict(), mid)
		opts.Now = base.AddDate(3, 0, 0)
		rep := evidence.Verify(dir, opts)
		v21 := checkOf(rep, "V21")
		if !rep.OK || !v21.OK || !v21.Warning || !strings.Contains(v21.Detail, "can no longer be extended") {
			t.Fatalf("V21 %+v", v21)
		}
		opts.Now = time.Time{} // library default: no warning that depends on the clock
		if v21 := checkOf(evidence.Verify(dir, opts), "V21"); v21.Warning {
			t.Errorf("V21 warns without Now: %+v", v21)
		}
	})
}

// statementFor is the statement RenewArchive would write as renewal seq of the pack in dir.
func statementFor(t *testing.T, dir string, seq int) evidence.ArchiveTimestamp {
	t.Helper()
	digest, files, err := evidence.PackDigest(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	st := evidence.ArchiveTimestamp{Schema: evidence.ArchiveTimestampSchema, Seq: seq, HashAlgorithm: evidence.ArchiveHashAlgorithm,
		PackDigest: digest, PackFiles: files}
	for _, f := range []string{evidence.FileManifestTS, evidence.FilePlanTimestamp} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		st.CoveredTokens = append(st.CoveredTokens, evidence.CoveredToken{Path: f, SHA256: hexOf(sha256Of(b))})
	}
	return st
}

func sha256Of(b []byte) []byte { s := sha256.Sum256(b); return s[:] }

// Trust of the renewal tokens follows V04: the development root shipped in the pack is used with
// a warning; a renewal by another TSA does not chain to it; with no root at all the tokens are
// checked but not chained, with a warning.
func TestArchiveTrustFollowsV04(t *testing.T) {
	tsa, err := evidence.NewLocalTSA(clock())
	if err != nil {
		t.Fatal(err)
	}
	b := buildPackAfterSeed(t, sim.DefaultProfile(), nil, nil, fixedSigner(t), withTSA(tsa))
	dir := copyDir(t, b.dir)
	renew(t, dir, devTSA(t, t0.AddDate(1, 0, 0), 30*365*24*time.Hour)) // another TSA
	if v21 := checkOf(evidence.Verify(dir, evidence.VerifyOptions{}), "V21"); v21.OK || !strings.Contains(v21.Detail, "not trusted") {
		t.Errorf("other TSA under the shipped root: %+v", v21)
	}

	same := copyDir(t, b.dir)
	renew(t, same, tsa) // the TSA whose root the pack ships
	if v21 := checkOf(evidence.Verify(same, evidence.VerifyOptions{}), "V21"); !v21.OK || !v21.Warning || !strings.Contains(v21.Detail, "not supplied independently") {
		t.Errorf("shipped root: %+v", v21)
	}
	// No root at all (a pack without a shipped root, verified without --tsa-root): removing the
	// shipped root here would change the pack, so the check is called directly.
	none := evidence.ArchiveTrust{}
	if c := evidence.ArchiveCheck("V21", evidence.CheckArchiveChain(os.DirFS(same), none), none); !c.OK || !c.Warning || !strings.Contains(c.Detail, "no TSA root available") {
		t.Errorf("no root: %+v", c)
	}
}

// The pack digest is the SHA-256 of `sha256sum` output over the sorted file list, so it can be
// recomputed with standard tools (VERIFYING_EVIDENCE.md, V21).
func TestPackDigestIsSHA256OfSortedSha256sumListing(t *testing.T) {
	src, _ := committedPack(t, "rs-1.0.0")
	dir := copyDir(t, src)
	renew(t, dir, devTSA(t, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), 30*365*24*time.Hour))
	var listing strings.Builder
	var paths []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel = filepath.ToSlash(rel); !strings.HasPrefix(rel, evidence.DirArchiveTimestamps+"/") {
			paths = append(paths, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// filepath.WalkDir visits in lexical order per directory, which is not a global byte order
	// ("keys/x" vs "keys-") in general; sort explicitly, as `LC_ALL=C sort` does.
	sort.Strings(paths)
	for _, rel := range paths {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		listing.WriteString(hexOf(sha256Of(b)) + "  " + rel + "\n")
	}
	want := hexOf(sha256Of([]byte(listing.String())))
	got, n, err := evidence.PackDigest(os.DirFS(dir))
	if err != nil || got != want || n != len(paths) {
		t.Fatalf("PackDigest %s over %d files, want %s over %d (%v)", got, n, want, len(paths), err)
	}
}

// RenewArchive only adds files: every sealed file is byte-identical afterwards.
func TestRenewalDoesNotChangeSealedFiles(t *testing.T) {
	src, _ := committedPack(t, "rs-1.6.0")
	dir := copyDir(t, src)
	before, n, err := evidence.PackDigest(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	r := renew(t, dir, devTSA(t, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), 30*365*24*time.Hour))
	after, n2, err := evidence.PackDigest(os.DirFS(dir))
	if err != nil || before != after || n != n2 || r.Statement.PackDigest != before {
		t.Fatalf("digest %s/%d before, %s/%d after, statement %s (%v)", before, n, after, n2, r.Statement.PackDigest, err)
	}
	stmt, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(r.StatementPath)))
	if err != nil {
		t.Fatal(err)
	}
	if c, err := canon.Canonicalize(stmt); err != nil || string(c) != string(stmt) {
		t.Errorf("statement is not canonical JSON: %s", stmt)
	}
}

// The development TSA's HTTP endpoint answers RFC 3161 requests through HTTPTSA (nonce echoed,
// imprint checked) and refuses anything else.
func TestLocalTSAOverHTTP(t *testing.T) {
	tsa, err := evidence.NewLocalTSA(nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(tsa)
	defer srv.Close()
	d := sha256.Sum256([]byte("statement"))
	tok, err := (&evidence.HTTPTSA{URL: srv.URL, Client: srv.Client()}).Timestamp(context.Background(), d[:])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := evidence.VerifyToken(tok, []byte("statement"), withRoots(t, evidence.VerifyOptions{}, tsa).TSARoots); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method string
		body   string
		want   int
	}{{http.MethodGet, "", http.StatusMethodNotAllowed}, {http.MethodPost, "not DER", http.StatusBadRequest}} {
		req, _ := http.NewRequest(tc.method, srv.URL, strings.NewReader(tc.body))
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s %q: %d, want %d", tc.method, tc.body, resp.StatusCode, tc.want)
		}
	}
}
