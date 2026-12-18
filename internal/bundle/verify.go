package bundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// RunResult is the verification outcome of one run pack inside a bundle.
type RunResult struct {
	RunID  string           `json:"runId"`
	OK     bool             `json:"ok"`
	Report *evidence.Report `json:"report"`
}

// Report is the outcome of verifying a bundle.
type Report struct {
	OK     bool             `json:"ok"`
	Checks []evidence.Check `json:"checks"`
	Index  *Index           `json:"index,omitempty"`
	Runs   []RunResult      `json:"runs"`
	Time   time.Time        `json:"time"`

	ledger *drift.Ledger // the verified ledger, kept for P10
}

func (r *Report) add(id, title string, ok bool, detail string) {
	r.Checks = append(r.Checks, evidence.Check{ID: id, Title: title, OK: ok, Detail: detail})
}

func (r *Report) warn(id, title, detail string) {
	r.Checks = append(r.Checks, evidence.Check{ID: id, Title: title, OK: true, Warning: true, Detail: detail})
}

// Verify checks a bundle completely and offline. Checks P01–P09 cover the bundle (with P12 for a
// renewed pack and P13 for the run records' drift transitions); each run pack is verified with
// evidence.Verify (V01–V22) using the same trust options.
func Verify(dir string, opts evidence.VerifyOptions) *Report { return VerifyFS(os.DirFS(dir), opts) }

// VerifyFS is Verify for a period pack held by fsys: a directory (os.DirFS), or the in-memory copy
// of a ZIP archive (internal/packzip), so that the bytes verified are exactly the archive's bytes.
func VerifyFS(fsys fs.FS, opts evidence.VerifyOptions) *Report {
	rep := &Report{}
	defer rep.finish()
	trust := evidence.ResolveTrustFS(fsys, opts)
	switch {
	case len(trust.ShippedKeyErr) > 0:
		rep.add("P01", "Publisher key", false, fmt.Sprintf("shipped key file(s) corrupt or misnamed: %v", trust.ShippedKeyErr))
	case trust.KeysShipped:
		rep.warn("P01", "Publisher key", "No independently obtained key supplied; using the key shipped inside the bundle. This proves integrity, not authorship.")
	default:
		rep.add("P01", "Publisher key", true, fmt.Sprintf("%d independently supplied key(s)", len(trust.Keys)))
	}
	if trust.RootErr != nil {
		rep.add("P01b", "TSA trust", false, "shipped TSA root is corrupt: "+trust.RootErr.Error())
	} else if trust.RootsShipped {
		rep.warn("P01b", "TSA trust", "Using the development TSA root shipped in the bundle. Times are internally consistent but do not prove time to a third party.")
	}
	// P12: archive timestamps added after sealing (ADR-0022), only when the pack was renewed.
	if evidence.HasArchiveTimestamps(fsys) {
		tr := evidence.ArchiveTrustFor(fsys, opts)
		rep.Checks = append(rep.Checks, evidence.ArchiveCheck("P12", evidence.CheckArchiveChain(fsys, tr), tr))
	}
	read := func(name string) []byte {
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			rep.add("P00", "read "+name, false, err.Error())
			return nil
		}
		return b
	}
	envJSON, tok := read(FileIndexEnvelope), read(FileIndexTS)
	if envJSON == nil || tok == nil {
		return rep
	}
	payload, stamp, err := evidence.VerifySigned(envJSON, tok, PayloadType, trust.Keys, trust.Roots, evidence.FSResolver(fsys))
	if err != nil {
		rep.add("P02", "Bundle index signature and time-stamp", false, err.Error())
		return rep
	}
	rep.Time = stamp
	signer := ""
	if env, err := evidence.UnmarshalEnvelope(envJSON); err == nil && len(env.Signatures) > 0 {
		signer = env.Signatures[0].KeyID
	}
	if err := trust.SignerValidAt(signer, stamp); err != nil {
		rep.add("P02", "Bundle index signature and time-stamp", false, "signing key not valid at signing time: "+err.Error())
		return rep
	}
	keyNote := ""
	if trust.History != nil {
		keyNote = fmt.Sprintf("; signing key valid at that time per the %s key history (%d events)", trust.HistorySource, trust.History.Events)
	}
	rep.add("P02", "Bundle index signature and time-stamp", true, "Ed25519 + RFC 3161, time "+stamp.UTC().Format(time.RFC3339)+keyNote)
	var idx Index
	if err := json.Unmarshal(payload, &idx); err != nil || idx.Schema != Schema {
		rep.add("P03", "Bundle index format", false, fmt.Sprintf("schema %q, err %v", idx.Schema, err))
		return rep
	}
	rep.Index = &idx
	from, err1 := time.Parse(time.RFC3339, idx.PeriodFrom)
	to, err2 := time.Parse(time.RFC3339, idx.PeriodTo)
	rep.add("P03", "Bundle index format", err1 == nil && err2 == nil && to.After(from) && bytes.Equal(read(FileIndex), payload),
		fmt.Sprintf("period %s → %s; bundle.json identical to the signed payload", idx.PeriodFrom, idx.PeriodTo))

	// P04 ledger integrity.
	lb := read(FileLedger)
	if lb == nil {
		return rep
	}
	l, lerr := drift.ReadJSONL(bytes.NewReader(lb))
	sum := sha256.Sum256(lb)
	ledgerOK := lerr == nil && hex.EncodeToString(sum[:]) == idx.Ledger.SHA256 && len(l.Entries) == idx.Ledger.Entries &&
		len(l.Entries) > 0 && l.Entries[len(l.Entries)-1].Hash == idx.Ledger.HeadHash
	detail := fmt.Sprintf("%d entries, head %s", idx.Ledger.Entries, short(idx.Ledger.HeadHash))
	if lerr != nil {
		detail = lerr.Error()
	}
	rep.add("P04", "Drift ledger integrity (hash chain, replay, pinned head)", ledgerOK, detail)
	if !ledgerOK {
		return rep
	}
	rep.ledger = l

	// P05 completeness and P06 derived content: recompute from the ledger, compare with the index.
	d, err := derive(l, from, to, idx.Streams)
	if err != nil {
		rep.add("P05", "Every recorded run and gap in the period is included", false, err.Error())
		return rep
	}
	gapSlots := 0
	for _, g := range d.Gaps {
		gapSlots += g.Slots
	}
	rep.add("P05", "Every recorded run and gap in the period is included",
		reflect.DeepEqual(d.Runs, idx.Runs) && reflect.DeepEqual(d.Streams, idx.Streams) && reflect.DeepEqual(d.Gaps, idx.Gaps),
		fmt.Sprintf("ledger has %d runs and %d gap(s) (%d slot(s) without a run) for %d stream(s) in the period; index lists %d runs and %d gap(s)",
			len(d.Runs), len(d.Gaps), gapSlots, len(d.Streams), len(idx.Runs), len(idx.Gaps)))
	p06 := fmt.Sprintf("%d drift events, %d open issues at period end", len(d.Events), len(d.Open))
	if len(d.PlanChanges) > 0 || len(idx.PlanChanges) > 0 {
		// Test plan changes (ADR-0026): runs of different plan versions are flagged, never
		// compared silently.
		p06 += fmt.Sprintf(", %d test plan change(s) (ledger), %d (index)", len(d.PlanChanges), len(idx.PlanChanges))
	}
	rep.add("P06", "Summary, drift events and open issues recomputed from the ledger",
		reflect.DeepEqual(d.Summary, idx.Summary) && reflect.DeepEqual(d.Events, idx.DriftEvents) && reflect.DeepEqual(d.Open, idx.OpenIssues) &&
			reflect.DeepEqual(d.PlanChanges, idx.PlanChanges), p06)
	var last time.Time
	for _, r := range idx.Runs {
		if t, err := time.Parse(time.RFC3339Nano, r.At); err == nil && t.After(last) {
			last = t
		}
	}
	rep.add("P07", "Bundle sealed after its last run", !stamp.Before(last),
		fmt.Sprintf("last run %s, bundle %s", last.UTC().Format(time.RFC3339), stamp.UTC().Format(time.RFC3339)))

	// P08 every run pack verifies and matches its ledger entry.
	bad := []string{}
	for _, r := range idx.Runs {
		if !runIDRE.MatchString(r.RunID) {
			bad = append(bad, r.RunID+": bad id")
			continue
		}
		rd, err := fs.Sub(fsys, DirRuns+"/"+r.RunID)
		if err != nil {
			bad = append(bad, r.RunID+": bad id")
			continue
		}
		vr := evidence.VerifyFS(rd, opts)
		ok := vr.OK
		mb, err := fs.ReadFile(rd, evidence.FileManifest)
		ms := sha256.Sum256(mb)
		at, perr := time.Parse(time.RFC3339Nano, r.At)
		if err != nil || hex.EncodeToString(ms[:]) != r.ManifestSHA256 || perr != nil || !at.Equal(vr.ManifestTime) ||
			vr.Manifest == nil || vr.Manifest.RunID != r.RunID || vr.Manifest.Results.Verdict != r.Verdict ||
			!reflect.DeepEqual(vr.Manifest.PlanVersion, r.Plan) {
			ok = false
		}
		if !ok {
			bad = append(bad, r.RunID)
		}
		rep.Runs = append(rep.Runs, RunResult{RunID: r.RunID, OK: ok, Report: vr})
	}
	rep.add("P08", "Every run pack verifies and matches the ledger", len(bad) == 0,
		fmt.Sprintf("%d run packs, %d failed%s", len(idx.Runs), len(bad), listOrNone(bad)))
	checkDriftRecords(rep, l)

	unexpected := unexpectedTop(fsys, idx)
	rep.add("P09", "No unlisted files or runs", len(unexpected) == 0, "unexpected:"+orNone(unexpected))
	return rep
}

// VerifyAfter verifies the period pack in dir (P01–P09) and also that its ledger continues the
// ledger of an earlier period pack from the same publisher (P10): every entry of the earlier
// ledger must appear, unchanged and in the same position, at the start of the later one.
//
// Within one pack, P05 proves that no run the ledger records was left out. P10 extends that across
// packs: a key holder who rebuilt the ledger without an awkward run, after the earlier pack was
// handed over, cannot produce a later pack that passes P10 against the earlier one.
func VerifyAfter(dir, previous string, opts evidence.VerifyOptions) *Report {
	return VerifyAfterFS(os.DirFS(dir), os.DirFS(previous), opts)
}

// VerifyAfterFS is VerifyAfter for period packs held by file systems (directories or the
// in-memory copies of ZIP archives).
func VerifyAfterFS(fsys, previous fs.FS, opts evidence.VerifyOptions) *Report {
	rep := VerifyFS(fsys, opts)
	ok, detail := continuity(VerifyFS(previous, opts), rep)
	rep.add("P10", "Ledger continues the earlier period pack's ledger", ok, detail)
	rep.finish()
	return rep
}

func continuity(prev, cur *Report) (bool, string) {
	switch {
	case !prev.OK || prev.ledger == nil:
		return false, "the earlier period pack does not verify: " + firstFailure(prev)
	case cur.ledger == nil:
		return false, "this period pack's ledger did not verify"
	}
	pe, ce := prev.ledger.Entries, cur.ledger.Entries
	if len(ce) < len(pe) {
		return false, fmt.Sprintf("ledger has %d entries, fewer than the %d in the earlier pack", len(ce), len(pe))
	}
	for i := range pe {
		if ce[i].Hash != pe[i].Hash {
			return false, fmt.Sprintf("ledger diverges from the earlier pack at entry %d (run %s)", i+1, pe[i].Observation.RunID)
		}
	}
	return true, fmt.Sprintf("earlier ledger (%d entries, head %s, period %s → %s) is an unchanged prefix; %d entries added since",
		len(pe), short(pe[len(pe)-1].Hash), prev.Index.PeriodFrom, prev.Index.PeriodTo, len(ce)-len(pe))
}

func firstFailure(r *Report) string {
	for _, c := range r.Checks {
		if !c.OK {
			return c.ID + " " + c.Detail
		}
	}
	return "no checks ran"
}

func unexpectedTop(fsys fs.FS, idx Index) []string {
	listed := map[string]bool{}
	for _, r := range idx.Runs {
		listed[r.RunID] = true
	}
	var out []string
	entries, _ := fs.ReadDir(fsys, ".")
	for _, e := range entries {
		switch n := e.Name(); {
		case !e.IsDir() && (n == FileIndex || n == FileIndexEnvelope || n == FileIndexTS || n == FileLedger || n == FileGuide):
		case e.IsDir() && (n == evidence.DirKeys || n == "tsa"):
			sub, _ := fs.ReadDir(fsys, n)
			for _, s := range sub {
				ok := (n == evidence.DirKeys && (strings.HasSuffix(s.Name(), ".pub.pem") || n+"/"+s.Name() == evidence.FileKeyHistory)) ||
					(n == "tsa" && s.Name() == "tsa-root.pem")
				if !ok || s.IsDir() {
					out = append(out, n+"/"+s.Name())
				}
			}
		case e.IsDir() && n == evidence.DirArchiveTimestamps:
			// Archive timestamps (ADR-0022): only NNNN.json / NNNN.tsr; P12 checks the rest.
			sub, _ := fs.ReadDir(fsys, n)
			for _, s := range sub {
				if s.IsDir() || !evidence.IsArchiveTimestampPath(n+"/"+s.Name()) {
					out = append(out, n+"/"+s.Name())
				}
			}
		case e.IsDir() && n == DirRuns:
			sub, _ := fs.ReadDir(fsys, n)
			for _, s := range sub {
				if !s.IsDir() || !listed[s.Name()] {
					out = append(out, n+"/"+s.Name())
				}
			}
		default:
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func (r *Report) finish() {
	r.OK = len(r.Checks) > 0
	for _, c := range r.Checks {
		if !c.OK {
			r.OK = false
		}
	}
	if r.Index == nil {
		r.OK = false
	}
}

// Text renders the report for people.
func (r *Report) Text() string {
	var b strings.Builder
	for _, c := range r.Checks {
		mark := "PASS"
		if !c.OK {
			mark = "FAIL"
		} else if c.Warning {
			mark = "WARN"
		}
		fmt.Fprintf(&b, "[%s] %s %s — %s\n", mark, c.ID, c.Title, c.Detail)
	}
	for _, rr := range r.Runs {
		if !rr.OK {
			fmt.Fprintf(&b, "\nRun %s failed verification:\n%s", rr.RunID, rr.Report.Text())
		}
	}
	if r.OK {
		b.WriteString("\nRESULT: period pack verified.")
	} else {
		b.WriteString("\nRESULT: VERIFICATION FAILED.")
	}
	if r.Index != nil {
		fmt.Fprintf(&b, " Period %s → %s, %d runs:", r.Index.PeriodFrom, r.Index.PeriodTo, len(r.Index.Runs))
		for _, s := range r.Index.Summary {
			fmt.Fprintf(&b, " [%s: %d PASS, %d WARN, %d FAIL, %d INCONCLUSIVE]", s.Stream, s.Pass, s.Warn, s.Fail, s.Inconclusive)
		}
	}
	b.WriteString("\n")
	return b.String()
}

func short(h string) string {
	if len(h) > 16 {
		return h[:16] + "…"
	}
	return h
}

func listOrNone(xs []string) string {
	if len(xs) == 0 {
		return ""
	}
	return " " + strings.Join(xs, ", ")
}

func orNone(xs []string) string {
	if len(xs) == 0 {
		return " none"
	}
	return listOrNone(xs)
}
