package evidence

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

func sha256Bytes(b []byte) []byte {
	s := sha256.Sum256(b)
	return s[:]
}

// Check is one verification step.
type Check struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	// Warning marks a check that passed with a caveat (e.g. key not independently pinned).
	Warning bool `json:"warning,omitempty"`
}

// VerifyOptions configures offline verification.
type VerifyOptions struct {
	// TrustedKeys are publisher keys obtained independently. If empty, keys shipped in the pack
	// are used and the result carries a warning.
	TrustedKeys []ed25519.PublicKey
	// TSARoots are trusted TSA roots. If nil, the pack's development root (if any) is used with a
	// warning; timestamps are still checked for integrity.
	TSARoots *x509.CertPool
	// KeyHistory is the publisher's key history (keys/history.jsonl) obtained independently. It
	// takes precedence over the copy shipped in the pack, so a stripped or outdated shipped copy
	// cannot hide a revocation.
	KeyHistory []byte
	// Now is the time of verification. It is used only by the archive timestamp check (V21, P12,
	// ADR-0022) to warn when the newest renewal's TSA certificate has expired; zero skips that
	// warning, so library callers get reports that depend on the files and trust inputs alone.
	Now time.Time
}

// Report is the verification outcome.
type Report struct {
	OK           bool              `json:"ok"`
	Checks       []Check           `json:"checks"`
	Manifest     *Manifest         `json:"manifest,omitempty"`
	PlanTime     time.Time         `json:"planTime"`
	ManifestTime time.Time         `json:"manifestTime"`
	Recomputed   *reconcile.Result `json:"-"`
	// PreRegistration is the pack's pre-registration as read by V23 (rule sets with
	// PlanBeforeSeed, ADR-0026), and PreRegistrationTime the RFC 3161 time of its token; nil when
	// the pack has none or it cannot be read.
	PreRegistration     *PreRegistration `json:"preRegistration,omitempty"`
	PreRegistrationTime *time.Time       `json:"preRegistrationTime,omitempty"`
	// SeedRecord is plan.seedRecord (ADR-0026), nil when absent.
	SeedRecord *SeedRecord `json:"seedRecord,omitempty"`
}

func (r *Report) add(id, title string, ok bool, detail string) {
	r.Checks = append(r.Checks, Check{ID: id, Title: title, OK: ok, Detail: detail})
}

func (r *Report) hasWarning(id string) bool {
	for _, c := range r.Checks {
		if c.ID == id && c.Warning {
			return true
		}
	}
	return false
}

func (r *Report) warn(id, title, detail string) {
	r.Checks = append(r.Checks, Check{ID: id, Title: title, OK: true, Warning: true, Detail: detail})
}

// Verify checks a pack directory completely and offline. It never stops at the first failure: the
// report lists every check so an examiner can see exactly what holds and what does not.
func Verify(dir string, opts VerifyOptions) *Report { return VerifyFS(os.DirFS(dir), opts) }

// VerifyFS is Verify for a pack held by fsys: a directory (os.DirFS), or the in-memory copy of a
// ZIP archive (internal/packzip), so that the bytes verified are exactly the archive's bytes.
func VerifyFS(fsys fs.FS, opts VerifyOptions) *Report {
	rep := &Report{}
	read := func(rel string) []byte {
		b, err := fs.ReadFile(fsys, rel)
		if err != nil {
			rep.add("V00", "read "+rel, false, err.Error())
			return nil
		}
		return b
	}

	sc := verifySignedCore(fsys, opts, rep, read)
	planPayload, manPayload := sc.planPayload, sc.manPayload
	// V21: archive timestamps added after sealing (ADR-0022). Only packs that were renewed have
	// the check; the report of every other pack is unchanged.
	if HasArchiveTimestamps(fsys) {
		tr := ArchiveTrustFor(fsys, opts)
		rep.Checks = append(rep.Checks, ArchiveCheck("V21", CheckArchiveChain(fsys, tr), tr))
	}
	var plan Plan
	var man Manifest
	if planPayload != nil {
		_ = json.Unmarshal(planPayload, &plan)
	}
	if manPayload != nil {
		if err := json.Unmarshal(manPayload, &man); err == nil {
			rep.Manifest = &man
		}
	}

	// Plain copies (plan.json, manifest.json) are for human convenience; they must be byte-identical
	// to the signed payloads so nobody reading them is misled.
	copiesOK := planPayload != nil && manPayload != nil &&
		bytes.Equal(read(FilePlan), planPayload) && bytes.Equal(read(FileManifest), manPayload)
	rep.add("V15", "Readable copies match signed payloads", copiesOK, FilePlan+", "+FileManifest)

	if planPayload == nil || manPayload == nil {
		rep.finish()
		return rep
	}

	// 4. Plan ↔ manifest consistency.
	rep.add("V08", "Manifest references this plan", sha256Hex(planPayload) == man.PlanPayloadSHA256, "planPayloadSha256")
	// The ground-truth file hash (not only the items root) is pinned by the plan: it also covers the
	// catalogue (comparison modes, what the provider is declared to expose) and the seed log.
	same := plan.Fixture == man.Fixture && plan.GroundTruthRoot == man.GroundTruthRoot &&
		plan.GroundTruthSHA256 == man.GroundTruthSHA256 &&
		reflect.DeepEqual(plan.Recipe, man.Recipe) && plan.RuleSet == man.Versions.RuleSet
	v09 := "fixture, ground truth (items root and full file hash incl. catalogue and seed log), recipe and rule set match the pre-registered plan"
	// A dual-path run (ADR-0017): the second path is the pre-registered one.
	if plan.PathB != nil || man.PathB != nil {
		same = same && plan.PathB != nil && man.PathB != nil && reflect.DeepEqual(*plan.PathB, man.PathB.Recipe)
		v09 += "; so does the second path (plan.pathB)"
	}
	rep.add("V09", "Method unchanged since plan", same, v09)
	// V16: the fingerprint is recomputed from the manifest; a recorded build record is well
	// formed and a recorded TSA identity is the one plan.tsr shows.
	checkFingerprint(rep, fsys, &man)
	// V19: the scope record (PRD FR-SEED-04) is consistent; configuration-level, so it does not
	// depend on the rule set.
	checkScopes(rep, &man)

	// 5. Ground truth and collection files.
	var gt provider.GroundTruth
	var col provider.Collection
	gtBytes := read(FileGroundTruth)
	colBytes := read(FileCollection)
	gtOK := gtBytes != nil && json.Unmarshal(gtBytes, &gt) == nil
	if gtBytes != nil && !gtOK {
		rep.add("V11", "Ground truth integrity", false, "ground-truth.json is not valid JSON")
	} else if gtBytes != nil {
		root, _ := ItemsRoot(gt.Items)
		rep.add("V11", "Ground truth integrity", sha256Hex(gtBytes) == man.GroundTruthSHA256 && root == man.GroundTruthRoot && len(gt.Items) == plan.GroundTruthItems && isCanonical(gtBytes),
			fmt.Sprintf("sha256 %s, merkle root %s, %d items (plan groundTruthItems %d)", short(sha256Hex(gtBytes)), short(root), len(gt.Items), plan.GroundTruthItems))
	}
	if colBytes != nil && json.Unmarshal(colBytes, &col) != nil {
		rep.add("V12", "Collection integrity", false, "collection.json is not valid JSON")
	} else if colBytes != nil {
		root, _ := ItemsRoot(col.Items)
		ok := sha256Hex(colBytes) == man.Evidence.CollectionSHA256 && root == man.Evidence.CollectionRoot && len(col.Items) == man.Evidence.CollectionItems && isCanonical(colBytes)
		detail := fmt.Sprintf("sha256 %s, merkle root %s, %d items (manifest collectionItems %d)", short(sha256Hex(colBytes)), short(root), len(col.Items), man.Evidence.CollectionItems)
		// The second path of a dual-path run (ADR-0017) is committed separately in manifest.pathB.
		if col.PathB != nil || man.PathB != nil {
			ok2 := col.PathB != nil && man.PathB != nil
			if ok2 {
				rootB, _ := ItemsRoot(col.PathB.Items)
				ok2 = rootB == man.PathB.CollectionRoot && len(col.PathB.Items) == man.PathB.CollectionItems &&
					len(col.PathB.Telemetry.Requests) == man.PathB.Requests && reflect.DeepEqual(col.PathB.Recipe, man.PathB.Recipe)
				detail += fmt.Sprintf("; path B merkle root %s, %d items (manifest pathB.collectionItems %d)", short(rootB), len(col.PathB.Items), man.PathB.CollectionItems)
			} else {
				detail += "; collection.json and the manifest disagree on a second path"
			}
			ok = ok && ok2
		}
		rep.add("V12", "Collection integrity", ok, detail)
	}

	// V10: the rule set the pack names is a released one this verifier has, and nothing in the
	// pack contradicts it. Results are recomputed under it (V14), never under a newer one.
	rs, rsErr := reconcile.LookupRuleSet(plan.RuleSet)
	rep.SeedRecord = plan.SeedRecord
	// V23: the plan was pre-registered before seeding (ADR-0026). Only rule sets with
	// PlanBeforeSeed have the check; V10 rejects any trace of a pre-registration under the others,
	// and their reports are unchanged.
	if rsErr == nil && rs.PlanBeforeSeed {
		pc := checkPlanBeforeSeed(fsys, sc, &plan, &man, &gt, gtOK, rep.PlanTime)
		rep.PreRegistration = pc.pre
		if !pc.preTime.IsZero() {
			t := pc.preTime
			rep.PreRegistrationTime = &t
		}
		rep.add("V23", v23Title, pc.ok, pc.detail)
	}
	if rsErr != nil {
		rep.add("V10", v10Title, false, rsErr.Error())
	} else {
		problems := ruleSetProblems(rs, &plan, &man, &col, hasPreRegistrationFiles(fsys))
		rep.add("V10", v10Title, len(problems) == 0, ruleSetDetail(rs, &plan, problems))
	}

	// 6. Captures: every file hashes to its name; set root matches; every reference resolves.
	var store capture.Store = capture.FS{FS: subFS(fsys, DirCaptures)}
	digests, _ := store.List()
	bad := 0
	for _, d := range digests {
		if _, err := store.Get(d); err != nil {
			bad++
		}
	}
	capRoot, _ := CapturesRoot(digests)
	refs := referencedCaptures(&gt, &col)
	missing := 0
	have := map[string]bool{}
	for _, d := range digests {
		have[d] = true
	}
	for _, d := range refs {
		if !have[d] {
			missing++
		}
	}
	unexpected := unexpectedFiles(fsys)
	rep.add("V13", "Raw captures integrity", bad == 0 && missing == 0 && len(unexpected) == 0 &&
		capRoot == man.Evidence.CapturesRoot && len(digests) == man.Evidence.CaptureCount,
		fmt.Sprintf("%d files, %d corrupt, %d referenced but missing, %d unexpected files %v, root %s",
			len(digests), bad, missing, len(unexpected), unexpected, short(capRoot)))

	// 7. Independent recomputation of results from ground truth + collection, under the rule set
	// the pack names (V10): its catalogue and verdict semantics, not this build's newest ones.
	if rsErr != nil {
		rep.add("V14", "Results recomputed independently", false,
			"not recomputed: the pack's rule set is not known to this verifier (V10); "+rsErr.Error())
		rep.finish()
		return rep
	}
	opt := reconcile.Options{Limitations: plan.Limitations, SeedVerification: plan.SeedVerification != "",
		SeedSettle: plan.SeedSettle, StabilityReRead: plan.StabilityReRead != ""}
	if len(plan.BaselineSchema) > 0 {
		cur, sources, err := reconcile.FingerprintSources(&col, store)
		if err != nil {
			rep.add("V14", "Results recomputed independently", false, "schema fingerprint: "+err.Error())
			rep.finish()
			return rep
		}
		opt.BaselineSchema, opt.CurrentSchema, opt.CurrentSchemaSources = plan.BaselineSchema, cur, sources
	}
	res := reconcile.ReconcileUnder(rs, &gt, &col, opt)
	rep.Recomputed = res
	rh, _ := ResultHash(res)
	// The results shown in the manifest must be the ones the result hash commits to; otherwise a
	// re-signed manifest could display a different verdict than the one recomputed.
	shown, _ := ResultHash(&man.Results)
	v14 := fmt.Sprintf("recomputed under %s: verdict %s with %d findings; manifest shows %s; hashes recomputed %s, shown %s, recorded %s",
		rs.ID, res.Verdict, len(res.Findings), man.Results.Verdict, short(rh), short(shown), short(man.ResultHash))
	if line := reconcile.PathsSummary(res); line != "" {
		// Dual-path run (ADR-0017): both paths and their comparison are recomputed; the result
		// hash commits to them.
		v14 += "; recomputed " + line
	}
	rep.add("V14", "Results recomputed independently", rh == man.ResultHash && shown == man.ResultHash && res.Verdict == man.Results.Verdict, v14)

	// 8. Finding evidence links (PRD FR-ENG-06, NFR-AUD-01), from rs-1.3.0.
	if rs.FindingTrace {
		ok, detail := checkFindingLinks(rs, man.Results.Findings, &col, have)
		rep.add("V18", "Finding evidence links resolve", ok, detail)
	} else {
		rep.add("V18", "Finding evidence links resolve", true,
			"not applicable: findings carry no evidence links under "+rs.ID+" (from rs-1.3.0); V10 rejects any that are present")
	}

	// 9. Per-assertion acceptance criteria (PRD FR-EVD-03): the recorded assessment is the one the
	// explicit rules give for the pre-registered criteria and the recomputed results.
	ok, detail := checkCriteria(&plan, &man, rs, res, &gt)
	rep.add("V20", "Acceptance criteria assessed", ok, detail)

	// 10. The run record of PRD FR-EVD-01 (rs-1.7.0): settle window, counts per container,
	// registry version, request page-token hashes and drift transitions.
	checkRunRecord(rep, rs, &plan, &man, &gt, &col)
	rep.finish()
	return rep
}

const v10Title = "Rule set released and known to this verifier"

// v23Title is the title of check V23 (ADR-0026).
const v23Title = "Plan precedes seed"

// hasPreRegistrationFiles reports whether any pre-registration file is in the pack.
func hasPreRegistrationFiles(fsys fs.FS) bool {
	for _, f := range []string{FilePreRegistration, FilePreRegistrationEnvelope, FilePreRegistrationTimestamp} {
		if _, err := fs.Stat(fsys, f); err == nil {
			return true
		}
	}
	return false
}

// ruleSetProblems lists what in the plan, manifest and collection contradicts the released rule
// set rs: a catalogue hash other than the rule set's frozen one, or a verdict or a
// seed-verification record that an engine using rs cannot produce (for example SEED_INCOMPLETE in
// an rs-1.0.0 pack). Empty when consistent.
func ruleSetProblems(rs reconcile.RuleSet, plan *Plan, man *Manifest, col *provider.Collection, hasPreReg bool) []string {
	var out []string
	// A pre-registration before seeding (ADR-0026) exists only from the rule set with
	// PlanBeforeSeed; V23 checks it there.
	if !rs.PlanBeforeSeed {
		for _, x := range []struct {
			present bool
			what    string
		}{{hasPreReg, FilePreRegistration}, {plan.SeedRecord != nil, "plan.seedRecord"}, {man.PlanVersion != nil, "manifest.planVersion"},
			{man.Drift != nil && man.Drift.PlanChanged != nil, "manifest.drift.planChanged"}} {
			if x.present {
				out = append(out, fmt.Sprintf("%s is present, but a plan pre-registered before seeding is not part of %s", x.what, rs.ID))
			}
		}
	}
	if plan.RuleCatalogueHash != rs.CatalogueSHA256 {
		out = append(out, fmt.Sprintf("plan.ruleCatalogueHash %s is not the catalogue of %s (%s)",
			short(plan.RuleCatalogueHash), rs.ID, short(rs.CatalogueSHA256)))
	}
	if got, err := rs.ComputeCatalogueSHA256(); err != nil || got != rs.CatalogueSHA256 {
		out = append(out, fmt.Sprintf("this verifier's copy of the %s catalogue is damaged", rs.ID))
	}
	if !rs.Gives(man.Results.Verdict) {
		out = append(out, fmt.Sprintf("manifest verdict %q cannot be given under %s (verdicts %v)", man.Results.Verdict, rs.ID, rs.Verdicts()))
	}
	if !rs.SeedCheck && plan.SeedVerification != "" {
		out = append(out, fmt.Sprintf("plan.seedVerification is set, but seed verification is not part of %s", rs.ID))
	}
	if !rs.SeedCheck && man.Results.SeedCheck != nil {
		out = append(out, fmt.Sprintf("results.seedCheck is present, but seed verification is not part of %s", rs.ID))
	}
	if !rs.SeedCheck && col.SeedReadBack != nil {
		out = append(out, fmt.Sprintf("collection.json has a seedReadBack, but seed verification is not part of %s", rs.ID))
	}
	if !rs.SettleWindow {
		if plan.SeedSettle != nil {
			out = append(out, fmt.Sprintf("plan.seedSettle is set, but the settle window is not part of %s", rs.ID))
		}
		if settleRecorded(col.SeedReadBack) {
			out = append(out, fmt.Sprintf("collection.json records a seed settle window or settle rounds, which are not part of %s", rs.ID))
		}
	}
	if !rs.StabilityReRead {
		if plan.StabilityReRead != "" {
			out = append(out, fmt.Sprintf("plan.stabilityReRead is set, but the stability re-read is not part of %s", rs.ID))
		}
		if man.Results.StabilityCheck != nil {
			out = append(out, fmt.Sprintf("results.stabilityCheck is present, but the stability re-read is not part of %s", rs.ID))
		}
		if col.StabilityReadBack != nil {
			out = append(out, fmt.Sprintf("collection.json has a stabilityReadBack, but the stability re-read is not part of %s", rs.ID))
		}
	}
	if !rs.FindingTrace {
		for _, f := range man.Results.Findings {
			if f.Category != "" || f.Requests != nil {
				out = append(out, fmt.Sprintf("results.findings carry evidence links (category, requests), which are not part of %s", rs.ID))
				break
			}
		}
	}
	for i, l := range plan.Limitations {
		switch {
		case !rs.ListingCaps && (l.BeyondListingPosition != 0 || l.AccessDate != ""):
			out = append(out, fmt.Sprintf("plan.limitations[%d] (%s) has beyondListingPosition or accessDate, but listing caps are not part of %s", i, l.ID, rs.ID))
		case l.BeyondListingPosition < 0:
			out = append(out, fmt.Sprintf("plan.limitations[%d] (%s) has a negative beyondListingPosition %d", i, l.ID, l.BeyondListingPosition))
		case l.ListingCap() && (l.Rule != "COMP-001" || l.Field != ""):
			out = append(out, fmt.Sprintf("plan.limitations[%d] (%s) is a listing cap but names rule %s field %q: a listing cap covers only COMP-001", i, l.ID, l.Rule, l.Field))
		}
	}
	// A deleted item that the provider's catalogue declares not visible is listed as not
	// observable only from rs-1.6.0 (DeletedNotObservable); before, it could only be missing.
	if !rs.DeletedNotObservable {
		if sc := man.Results.SeedCheck; sc != nil && len(sc.NotObservable) > 0 {
			out = append(out, fmt.Sprintf("results.seedCheck.notObservable is present, but it is not part of %s", rs.ID))
		}
		if sc := man.Results.StabilityCheck; sc != nil && len(sc.NotObservable) > 0 {
			out = append(out, fmt.Sprintf("results.stabilityCheck.notObservable is present, but it is not part of %s", rs.ID))
		}
	}
	out = append(out, dualPathProblems(rs, plan, man, col)...)
	if !rs.RunRecord {
		out = append(out, runRecordPresence(rs, plan, man)...)
	}
	if man.Results.RuleSet != plan.RuleSet {
		out = append(out, fmt.Sprintf("results.ruleSet %q differs from plan.ruleSet %q", man.Results.RuleSet, plan.RuleSet))
	}
	return out
}

// dualPathProblems lists what contradicts rs about a second official path (ADR-0017): any trace
// of one under a rule set without DualPath (before rs-1.5.0); under one with it, a second path
// recorded in some places and not in others, a pair of recipes that are not two comparable paths,
// a listing cap in a dual-path plan, or a path-B collection carrying a seed read-back, a stability
// re-read or a further path.
func dualPathProblems(rs reconcile.RuleSet, plan *Plan, man *Manifest, col *provider.Collection) []string {
	var out []string
	tagged := false
	for _, f := range man.Results.Findings {
		if f.Path != "" {
			tagged = true
			break
		}
	}
	if !rs.DualPath {
		for _, x := range []struct {
			present bool
			what    string
		}{
			{plan.PathB != nil, "plan.pathB"}, {man.PathB != nil, "manifest.pathB"}, {col.PathB != nil, "collection.json pathB"},
			{man.Results.Paths != nil, "results.paths"}, {man.Results.CrossPath != nil, "results.crossPath"}, {tagged, "results.findings[].path"},
		} {
			if x.present {
				out = append(out, fmt.Sprintf("%s is present, but dual-path reconciliation is not part of %s", x.what, rs.ID))
			}
		}
		return out
	}
	dual := plan.PathB != nil
	if (man.PathB != nil) != dual || (col.PathB != nil) != dual || (man.Results.Paths != nil) != dual || (man.Results.CrossPath != nil) != dual {
		out = append(out, fmt.Sprintf("a second path is recorded inconsistently (plan.pathB %v, manifest.pathB %v, collection.json pathB %v, results.paths %v, results.crossPath %v)",
			dual, man.PathB != nil, col.PathB != nil, man.Results.Paths != nil, man.Results.CrossPath != nil))
	}
	if !dual {
		if tagged {
			out = append(out, "results.findings carry a path, but the plan registers no second path")
		}
		return out
	}
	if err := provider.CheckPathPair(plan.Recipe, *plan.PathB); err != nil {
		out = append(out, err.Error())
	}
	for i, l := range plan.Limitations {
		if l.ListingCap() {
			out = append(out, fmt.Sprintf("plan.limitations[%d] (%s) is a listing cap, which a dual-path plan cannot carry (a limitation names no collection method)", i, l.ID))
		}
	}
	if b := col.PathB; b != nil && (b.SeedReadBack != nil || b.StabilityReadBack != nil || b.PathB != nil) {
		out = append(out, "collection.json pathB carries a seed read-back, a stability re-read or a further path; those are recorded once, on the top-level collection")
	}
	for _, f := range man.Results.Findings {
		cross := strings.HasPrefix(f.Rule, "XPATH-")
		if (cross && f.Path != "") || (!cross && f.Path != reconcile.PathA && f.Path != reconcile.PathB) {
			out = append(out, fmt.Sprintf("finding %s has path %q: in a dual-path run a path finding names path A or B and a cross-path finding none", f.Rule, f.Path))
			break
		}
	}
	return out
}

// settleRecorded reports whether a seed read-back carries settle-window data (rs-1.2.0 and later).
func settleRecorded(rb *provider.SeedReadBack) bool {
	if rb == nil {
		return false
	}
	if rb.Settle != nil {
		return true
	}
	for _, r := range rb.Items {
		if r.Round != 0 || r.ReadAt != "" || len(r.EarlierCaptureRefs) > 0 {
			return true
		}
	}
	return false
}

func ruleSetDetail(rs reconcile.RuleSet, plan *Plan, problems []string) string {
	if len(problems) > 0 {
		return plan.RuleSet + ": " + strings.Join(problems, "; ")
	}
	return fmt.Sprintf("%s, catalogue %s; results are recomputed under %s (this verifier knows %s)",
		rs.ID, short(rs.CatalogueSHA256), rs.ID, strings.Join(reconcile.ReleasedRuleSetIDs(), ", "))
}

// checkFindingLinks checks that every finding shown in the manifest carries its rule's
// error-taxonomy category in rule set rs, and that every request row it links is a row of collection.json whose
// capture (if any) is shipped in the pack, as is the finding's own raw capture. have is the set of
// capture digests in the pack.
//
// In a dual-path run (ADR-0017) a finding of path B links rows of collection.json → pathB; a
// finding of path A, a cross-path finding or a single-path finding links rows of collection.json.
func checkFindingLinks(rs reconcile.RuleSet, findings []reconcile.Finding, col *provider.Collection, have map[string]bool) (bool, string) {
	rowsOf := func(c *provider.Collection) map[int]provider.RequestRecord {
		m := map[int]provider.RequestRecord{}
		if c != nil {
			for _, r := range c.Telemetry.Requests {
				m[r.Seq] = r
			}
		}
		return m
	}
	rowsA, rowsB := rowsOf(col), rowsOf(col.PathB)
	var bad []string
	links := 0
	for i, f := range findings {
		where := fmt.Sprintf("finding %d (%s)", i, f.Rule)
		rows, file := rowsA, FileCollection
		if f.Path == reconcile.PathB {
			rows, file = rowsB, FileCollection+" pathB"
		}
		if r, ok := rs.Rule(f.Rule); !ok || f.Category != r.Category {
			bad = append(bad, where+": category does not match the rule")
		}
		if f.RawRef != "" {
			links++
			if !have[f.RawRef] {
				bad = append(bad, where+": raw capture "+short(f.RawRef)+" not in the pack")
			}
		}
		for _, s := range f.Requests {
			links++
			row, ok := rows[s]
			switch {
			case !ok:
				bad = append(bad, fmt.Sprintf("%s: request %d is not a row of %s", where, s, file))
			case row.CaptureRef != "" && !have[row.CaptureRef]:
				bad = append(bad, fmt.Sprintf("%s: capture of request %d not in the pack", where, s))
			}
		}
	}
	detail := fmt.Sprintf("%d findings, %d request and capture links resolved", len(findings), links)
	if len(bad) > 0 {
		const maxShown = 5
		shown := bad
		if len(shown) > maxShown {
			shown = shown[:maxShown]
		}
		detail = fmt.Sprintf("%d of %d links or categories do not resolve: %s", len(bad), links, strings.Join(shown, "; "))
	}
	return len(bad) == 0, detail
}

// signedCore is what verifySignedCore establishes: the verified plan and manifest payloads (nil
// when their signature check failed), their envelopes, and the trust the checks used (the
// publisher keys, with those of the key history, and the TSA roots; V23 verifies the
// pre-registration with the same trust).
type signedCore struct {
	planPayload, manPayload []byte
	planEnv, manEnv         *Envelope
	trusted                 map[string]ed25519.PublicKey
	roots                   *x509.CertPool
}

// verifySignedCore runs the checks on the plan and manifest signatures and time-stamps that a run
// pack and an item proof share: V01 (publisher key), V02/V03 (signatures, canonical payloads), V04
// (TSA trust), V05/V06 (time-stamps), V07 (order) and V17 (key history). fsys holds the files
// under their pack names; read reports V00 for a file that cannot be read.
func verifySignedCore(fsys fs.FS, opts VerifyOptions, rep *Report, read func(string) []byte) signedCore {
	// 1. Keys.
	trusted := map[string]ed25519.PublicKey{}
	for _, k := range opts.TrustedKeys {
		trusted[KeyID(k)] = k
	}
	// Shipped keys are always checked for consistency (file name = key ID), even when not trusted.
	shipped := map[string]ed25519.PublicKey{}
	badKeys := []string{}
	entries, _ := fs.ReadDir(fsys, DirKeys)
	for _, e := range entries {
		if DirKeys+"/"+e.Name() == FileKeyHistory {
			continue
		}
		pub, err := ParsePublicKeyPEM(read(DirKeys + "/" + e.Name()))
		if err != nil || e.Name() != KeyID(pub)+".pub.pem" {
			badKeys = append(badKeys, e.Name())
			continue
		}
		shipped[KeyID(pub)] = pub
	}
	switch {
	case len(badKeys) > 0:
		rep.add("V01", "Publisher key", false, fmt.Sprintf("shipped key file(s) corrupt or misnamed: %v", badKeys))
	case len(trusted) == 0:
		trusted = shipped
		rep.warn("V01", "Publisher key", "No independently obtained key supplied; using the key shipped inside the pack. This proves integrity, not authorship.")
	default:
		rep.add("V01", "Publisher key", true, fmt.Sprintf("%d independently supplied key(s)", len(trusted)))
	}

	// Key history (V17): it may add rotated keys to the trusted set; validity is checked below once
	// the signing times are known.
	anchors := trusted
	if len(opts.TrustedKeys) == 0 {
		anchors = nil // shipped trust: the history's root is accepted as is (V01 already warns)
	}
	hist, histSrc, histErr := resolveKeyHistory(fsys, opts, anchors, earlyRoots(fsys, opts))
	if hist != nil {
		merged := map[string]ed25519.PublicKey{}
		for id, k := range trusted {
			merged[id] = k
		}
		for id, k := range hist.PublicKeys() {
			merged[id] = k
		}
		trusted = merged
	}

	// 2. Plan and manifest signatures + canonical payloads.
	planPayload, planEnv := verifyEnvelopeFile(rep, "V02", "Plan signature", read(FilePlanEnvelope), PayloadTypePlan, trusted, FSResolver(fsys))
	manPayload, manEnv := verifyEnvelopeFile(rep, "V03", "Manifest signature", read(FileManifestEnvelope), PayloadTypeManifest, trusted, FSResolver(fsys))

	// 3. Timestamps.
	roots := opts.TSARoots
	shippedRoot, rootErr := fs.ReadFile(fsys, FileTSARoot)
	var shippedPool *x509.CertPool
	if rootErr == nil {
		var err error
		if shippedPool, err = PoolFromPEM(shippedRoot); err != nil {
			rep.add("V04", "TSA trust", false, "shipped TSA root is corrupt: "+err.Error())
		}
	}
	switch {
	case rootErr == nil && shippedPool == nil:
		// failure already recorded
	case roots != nil:
		rep.add("V04", "TSA trust", true, "Independently supplied TSA root(s)")
	case shippedPool != nil:
		roots = shippedPool
		rep.warn("V04", "TSA trust", "Using the development TSA root shipped in the pack. Timestamps are internally consistent but do not prove time to a third party.")
	default:
		rep.warn("V04", "TSA trust", "No TSA root available; timestamp signatures and imprints are checked but not chained to a trusted authority.")
	}
	rep.PlanTime = verifyStamp(rep, "V05", "Plan timestamp", read(FilePlanTimestamp), planEnv, roots)
	rep.ManifestTime = verifyStamp(rep, "V06", "Manifest timestamp", read(FileManifestTS), manEnv, roots)
	if !rep.PlanTime.IsZero() && !rep.ManifestTime.IsZero() {
		rep.add("V07", "Plan registered before results", !rep.PlanTime.After(rep.ManifestTime),
			fmt.Sprintf("plan %s, manifest %s", rep.PlanTime.UTC().Format(time.RFC3339), rep.ManifestTime.UTC().Format(time.RFC3339)))
	}
	checkSignerValidity(rep, hist, histSrc, histErr, planEnv, manEnv)
	return signedCore{planPayload: planPayload, manPayload: manPayload, planEnv: planEnv, manEnv: manEnv, trusted: trusted, roots: roots}
}

// unexpectedFiles lists files that are not part of the documented pack layout (PackPathAllowed).
// A pack must contain nothing a reader could mistake for evidence that the manifest does not
// commit to.
func unexpectedFiles(fsys fs.FS) []string {
	var out []string
	_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			out = append(out, "unreadable:"+p)
			return nil //nolint:nilerr // reported as unexpected; keep walking to list everything
		}
		if d.IsDir() {
			return nil
		}
		if !PackPathAllowed(p) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// subFS returns the subtree dir of fsys. fs.Sub fails only for an invalid dir, which the
// constant callers never pass; an empty filesystem is returned then, so every read fails visibly.
func subFS(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		return emptyFS{}
	}
	return sub
}

type emptyFS struct{}

func (emptyFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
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

func (r *Report) finish() {
	r.OK = true
	for _, c := range r.Checks {
		if !c.OK {
			r.OK = false
		}
	}
	sort.SliceStable(r.Checks, func(i, j int) bool { return r.Checks[i].ID < r.Checks[j].ID })
}

func verifyEnvelopeFile(rep *Report, id, title string, b []byte, typ string, trusted map[string]ed25519.PublicKey, resolve PayloadResolver) ([]byte, *Envelope) {
	if b == nil {
		return nil, nil
	}
	env, err := UnmarshalEnvelope(b)
	if err != nil {
		rep.add(id, title, false, err.Error())
		return nil, nil
	}
	payload, kid, err := VerifyEnvelopeResolved(env, typ, trusted, resolve)
	if err != nil {
		rep.add(id, title, false, err.Error())
		return nil, env
	}
	if !isCanonical(payload) {
		rep.add(id, title, false, "payload is not RFC 8785 canonical JSON")
		return nil, env
	}
	form := ""
	if env.PayloadType == PayloadTypeDigestStatement {
		form = " (over a digest statement; file size and SHA-256 match, ADR-0008)"
	}
	rep.add(id, title, true, "Ed25519 signature valid, key "+short(kid)+form)
	return payload, env
}

func verifyStamp(rep *Report, id, title string, tok []byte, env *Envelope, roots *x509.CertPool) time.Time {
	if tok == nil || env == nil {
		return time.Time{}
	}
	sig, err := SignatureBytes(env)
	if err != nil {
		rep.add(id, title, false, err.Error())
		return time.Time{}
	}
	info, err := VerifyToken(tok, sig, roots)
	if err != nil {
		rep.add(id, title, false, err.Error())
		return time.Time{}
	}
	rep.add(id, title, true, fmt.Sprintf("RFC 3161 time %s by %q (trusted=%v)", info.Time.UTC().Format(time.RFC3339), info.SignerSubject, info.Trusted))
	return info.Time
}

func isCanonical(b []byte) bool {
	c, err := canon.Canonicalize(b)
	return err == nil && string(c) == string(b)
}

func short(h string) string {
	if len(h) > 16 {
		return h[:16] + "…"
	}
	return h
}

// Text renders the report for terminals.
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
	if r.OK {
		b.WriteString("\nRESULT: pack verified. ")
	} else {
		b.WriteString("\nRESULT: VERIFICATION FAILED. ")
	}
	if r.Manifest != nil {
		if r.Recomputed != nil && r.Recomputed.Verdict != r.Manifest.Results.Verdict {
			fmt.Fprintf(&b, "Manifest SHOWS verdict %s but the recomputed verdict is %s. ", r.Manifest.Results.Verdict, r.Recomputed.Verdict)
		}
		fmt.Fprintf(&b, "Recorded test verdict: %s (%d findings) for %s/%s fixture %s@%s.\n",
			r.Manifest.Results.Verdict, len(r.Manifest.Results.Findings), r.Manifest.Provider, r.Manifest.EvidenceType,
			r.Manifest.Fixture.Name, r.Manifest.Fixture.Version)
		if line := reconcile.PathsSummary(&r.Manifest.Results); line != "" {
			// Dual-path run (ADR-0017): each path's verdict and the comparison (PRD FR-REC-05).
			fmt.Fprintf(&b, "Dual-path run: %s.\n", line)
		}
		if a := r.Manifest.CriteriaAssessment; a != nil {
			fmt.Fprintf(&b, "Acceptance criteria (%s): %s\n", a.Version, a.Summary())
		}
		if sc := r.Manifest.Results.SeedCheck; sc != nil && !sc.Complete() {
			fmt.Fprintf(&b, "Seed verification: %d of %d seeded items not proven present as planted (%s); "+
				"the ground truth is not proven intact, so the run gives no PASS or FAIL.\n",
				sc.Items-sc.Verified, sc.Items, strings.Join(sc.IncompleteKeys(), ", "))
		}
		if st := r.Manifest.Results.StabilityCheck; st != nil {
			if st.Complete() {
				fmt.Fprintf(&b, "Stability re-read: all %d item(s) the collection missed still read back by their recorded provider ID after collection, so the tenant still held them.\n", st.Items)
			} else {
				fmt.Fprintf(&b, "Stability re-read: %d of %d item(s) the collection missed were also absent or changed on a direct read after collection (%s): %s, not provider drift.\n",
					st.Items-st.Verified, st.Items, strings.Join(st.IncompleteKeys(), ", "), reconcile.TenantInstabilitySuspected)
			}
		}
		if sc := r.Manifest.Configuration.Scopes; sc != nil && len(sc.Warnings) > 0 {
			fmt.Fprintf(&b, "Scope check: %s. The identities held more than the declared least-privilege scopes; "+
				"this is a configuration warning, the findings and the verdict do not depend on it.\n", warningsText(sc.Warnings))
		}
		if bd := r.Manifest.Configuration.Build; bd != nil {
			deps := make([]string, len(bd.Dependencies))
			for i, d := range bd.Dependencies {
				deps[i] = d.String()
			}
			fmt.Fprintf(&b, "Sealed by build: %s. Dependency modules: %s.\n", bd.Summary(), orNone(strings.Join(deps, ", ")))
		}
		if t := r.Manifest.Configuration.TSAIdentity; t != nil {
			fmt.Fprintf(&b, "Time-stamp authority (as in plan.tsr): %s.\n", t.Summary())
		}
		if pv := r.Manifest.PlanVersion; pv != nil {
			line := fmt.Sprintf("Test plan %s of %s, pre-registered before seeding (ADR-0026)", pv.Version, pv.Stream)
			if pv.Supersedes != "" {
				line += "; it supersedes plan definition " + short(pv.Supersedes)
			}
			fmt.Fprintf(&b, "%s.\n", line)
		}
	} else {
		b.WriteString("\n")
	}
	return b.String()
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
