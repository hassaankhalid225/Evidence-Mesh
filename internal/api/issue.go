package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// Drift issue detail (PRD F-WEB-02, journey UJ-2): GET /api/v1/drift/issues/detail?stream=&signature=.
//
// Everything comes from data the store already holds: the issue, its events and the runs' configuration
// fingerprints from the verified ledger; the findings and the canonical item records from the run
// packs, each verified on this request exactly as GET /api/v1/runs/{runId} does. A pack that is
// missing, does not match the ledger or does not verify contributes nothing, and the response says
// why (IssuePack). Nothing is inferred and there are no raw response bodies. The recommended action
// is in the Change Event (handleChangeEvent), not here.

// Pack states of IssuePack.
const (
	packVerified   = "verified"
	packMissing    = "missing"
	packMismatch   = "mismatch"
	packUnverified = "unverified"
	packUnreadable = "unreadable"
)

// maxIssueItems caps the affected items listed for one issue (an issue without a fixture key, such
// as unexpected items in a container, can name many collected items).
const maxIssueItems = 25

// maxPackFileBytes caps ground-truth.json and collection.json read for the issue detail.
const maxPackFileBytes = 256 << 20

// issuePack is one run pack as read for the issue detail.
type issuePack struct {
	state IssuePack
	man   *evidence.Manifest
	gt    *provider.GroundTruth
	col   *provider.Collection
}

func (p *issuePack) ok() bool { return p.state.State == packVerified }

func (s *orgServer) handleDriftIssueDetail(w http.ResponseWriter, r *http.Request) *Problem {
	q, p := query(r, "stream", "signature")
	if p != nil {
		return p
	}
	stream, sig := q.Get("stream"), q.Get("signature")
	if stream == "" || sig == "" {
		return badRequest("stream and signature are both required (as in GET /api/v1/drift/issues)")
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return p
	}
	issue, found := findIssue(snap, stream, sig)
	if !found {
		known := false
		for _, st := range snap.streams {
			known = known || st.Stream == stream
		}
		if !known {
			return notFound("the ledger has no stream " + stream)
		}
		return notFound("the ledger tracks no drift issue with this signature in stream " + stream)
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
	out, ok := s.issueDetail(snap, issue, s.packLoader(opts))
	if !ok {
		return internalError()
	}
	return writeJSONTagged(w, r, out)
}

// packLoader returns a function that reads a run's pack for an issue detail once per request
// (readIssuePack), so runs shared by several issues are verified only once.
func (s *orgServer) packLoader(opts evidence.VerifyOptions) func(RunSummary) *issuePack {
	packs := map[string]*issuePack{}
	return func(run RunSummary) *issuePack {
		if pk, ok := packs[run.RunID]; ok {
			return pk
		}
		pk := s.readIssuePack(run, opts)
		packs[run.RunID] = pk
		return pk
	}
}

// issueDetail builds the detail of one issue the snapshot tracks, reading packs with load. The
// caller holds a verification slot (acquire). false: the ledger names a run it does not hold
// (logged; an internal error).
func (s *orgServer) issueDetail(snap *snapshot, issue DriftIssue, load func(RunSummary) *issuePack) (DriftIssueDetail, bool) {
	stream, sig := issue.Stream, issue.Signature
	first, ok1 := snap.byRun[issue.FirstSeen]
	last, ok2 := snap.byRun[issue.LastSeen]
	if !ok1 || !ok2 {
		s.log.Error("drift issue names a run the ledger does not hold", "stream", stream, "signature", sig)
		return DriftIssueDetail{}, false
	}
	out := DriftIssueDetail{Ledger: snap.state, Issue: issue, FirstSeenAt: first.At, Events: []DriftEvent{}, Items: []AffectedItem{}}
	if rule, ok := reconcile.RuleByID(issue.Rule); ok {
		out.Rule = &RuleInfo{ID: rule.ID, Name: rule.Name, FiresWhen: rule.FiresWhen, Class: string(rule.Class),
			Severity: string(rule.Severity), Category: string(rule.Category), RuleSet: reconcile.RuleSetVersion}
	}
	for _, e := range snap.events {
		if e.Stream != stream || e.Signature != sig {
			continue
		}
		out.Events = append(out.Events, e)
		if e.From == "" || e.From == string(drift.Resolved) {
			at := e.At
			out.OpenSince = &at
		}
		if e.To == string(drift.Resolved) {
			at := e.At
			out.ResolvedAt = &at
		}
	}
	if issue.Status == string(drift.Resolved) {
		out.OpenSince = nil
	} else {
		out.ResolvedAt = nil
	}
	baseline, configs := baselineOf(snap.ledger, stream, issue.FirstSeen)

	issueRun := func(run RunSummary) IssueRun {
		pk := load(run)
		ir := IssueRun{RunID: run.RunID, Seq: run.Seq, At: run.At, Verdict: run.Verdict, Pack: pk.state, Findings: []IssueFinding{}}
		if pk.ok() {
			for _, f := range pk.man.Results.Findings {
				if f.Signature() == sig {
					ir.Findings = append(ir.Findings, toIssueFinding(f))
				}
			}
		}
		return ir
	}
	var basePack *issuePack
	if baseline != "" {
		b := issueRun(snap.byRun[baseline])
		out.Baseline = &b
		basePack = load(snap.byRun[baseline])
	}
	out.FirstSeenRun = issueRun(first)
	out.LastSeenRun = issueRun(last)
	out.Items, out.ItemsOmitted = affectedItems(sig, out.Baseline, basePack, first.RunID, load(first), out.FirstSeenRun.Findings)
	out.Config = compareConfig(baseline, issue.FirstSeen, configs)
	out.ChangeLinks = s.issueChangeLinks(stream, sig)
	return out, true
}

// issueChangeLinks reads the links recorded for one issue from the change watcher. Links are a
// person's statements, shown with their name and rationale; they decide nothing. If either log
// does not verify, no link is shown (the issue itself is still served).
func (s *orgServer) issueChangeLinks(stream, sig string) IssueChangeLinks {
	out := IssueChangeLinks{State: ChangeLinksNotConfigured, Links: []IssueChangeLink{}}
	if s.opts.WatchDir == "" {
		return out
	}
	unverified := func(what string, err error) IssueChangeLinks {
		s.log.Warn(what+" does not verify", "err", err)
		return IssueChangeLinks{State: ChangeLinksUnverified, Detail: "the change watcher's " + what + " does not verify", Links: []IssueChangeLink{}}
	}
	links, err := watch.LoadLinks(s.opts.WatchDir)
	if err != nil {
		return unverified("link log", err)
	}
	chain, err := watch.LoadChain(watch.ChangeLogPath(s.opts.WatchDir))
	if err != nil {
		return unverified("change log", err)
	}
	byID := map[string]ChangeEntry{}
	for _, rec := range chain.Records {
		var c watch.Change
		if err := json.Unmarshal(rec.Body, &c); err != nil {
			return unverified("change log", err)
		}
		byID[c.ID] = toChangeEntry(rec.Seq, c)
	}
	out.State = ChangeLinksVerified
	for _, l := range links {
		if l.Stream != stream || l.Signature != sig {
			continue
		}
		il := IssueChangeLink{Type: l.Type, Linker: l.Linker, Rationale: l.Rationale, At: l.At, FromSuggestion: l.FromSuggestion, ChangeID: l.ChangeID}
		if c, ok := byID[l.ChangeID]; ok {
			il.Change = &c
		}
		out.Links = append(out.Links, il)
	}
	return out
}

// findIssue looks the issue up in the snapshot (issues are sorted by stream, then signature).
func findIssue(snap *snapshot, stream, sig string) (DriftIssue, bool) {
	i := sort.Search(len(snap.issues), func(i int) bool {
		is := snap.issues[i]
		return is.Stream > stream || (is.Stream == stream && is.Signature >= sig)
	})
	if i < len(snap.issues) && snap.issues[i].Stream == stream && snap.issues[i].Signature == sig {
		return snap.issues[i], true
	}
	return DriftIssue{}, false
}

// baselineOf returns the stream's last PASS run recorded before firstSeen ("" when there is none)
// and the configuration fingerprints of the stream's runs up to firstSeen, by run ID. Within a
// stream, ledger order is time order (the ledger refuses backfilled runs).
func baselineOf(l *drift.Ledger, stream, firstSeen string) (string, map[string]map[string]string) {
	baseline := ""
	configs := map[string]map[string]string{}
	for _, e := range l.Entries {
		o := e.Observation
		if o.Stream != stream || o.Gap != nil {
			continue
		}
		configs[o.RunID] = o.Config
		if o.RunID == firstSeen {
			break
		}
		if o.Verdict == reconcile.Pass {
			baseline = o.RunID
		}
	}
	return baseline, configs
}

func configSide(runID string, components map[string]string) ConfigSide {
	side := ConfigSide{RunID: runID, Components: map[string]string{}}
	if components == nil {
		return side
	}
	side.Recorded = true
	for k, v := range components {
		side.Components[k] = v
	}
	// The same hash as the manifest's configurationFingerprint (evidence.ComputeFingerprint).
	if _, h, err := evidence.CanonicalSHA256(side.Components); err == nil {
		side.SHA256 = h
	}
	return side
}

func compareConfig(baseline, firstSeen string, configs map[string]map[string]string) IssueConfiguration {
	c := IssueConfiguration{FirstSeen: configSide(firstSeen, configs[firstSeen]), Changed: []string{}}
	if baseline == "" {
		return c
	}
	b := configSide(baseline, configs[baseline])
	c.Baseline = &b
	if b.Recorded && c.FirstSeen.Recorded {
		c.Compared = true
		c.Changed = nonNilStrings(evidence.AttributableChanges(b.Components, c.FirstSeen.Components))
	}
	return c
}

func toIssueFinding(f reconcile.Finding) IssueFinding {
	cat := string(f.Category)
	if cat == "" { // a pack of a rule set before rs-1.3.0: its findings carry none; the rule's
		r, _ := reconcile.RuleByID(f.Rule)
		cat = string(r.Category)
	}
	reqs := append([]int{}, f.Requests...)
	return IssueFinding{Rule: f.Rule, Class: string(f.Class), Severity: string(f.Severity), Category: cat, Container: f.Container, Key: f.Key,
		ChildKey: f.ChildKey, Field: f.Field, ProviderID: f.ProviderID, Expected: f.Expected, Observed: f.Observed, RawRef: f.RawRef,
		Requests: reqs, Explanation: f.Explanation, Annotations: nonNilStrings(f.Annotations), Limitation: f.Limitation}
}

// readIssuePack verifies a run's pack and, when it verifies, reads its manifest, ground truth and
// collection. The two data files are hashed as read and must equal the hashes in the verified
// manifest, so a file replaced after verification is never used.
func (s *orgServer) readIssuePack(run RunSummary, opts evidence.VerifyOptions) *issuePack {
	dir := s.store.RunDir(run.RunID)
	ps := s.packState(dir, run)
	switch {
	case !ps.Present:
		return &issuePack{state: IssuePack{State: packMissing, Detail: "the ledger records this run but its pack is missing from the store"}}
	case !ps.MatchesLedger:
		return &issuePack{state: IssuePack{State: packMismatch, Detail: "the pack's manifest.json does not match the manifest hash recorded in the ledger"}}
	}
	rep := evidence.Verify(dir, opts)
	if !rep.OK || rep.Manifest == nil {
		var failed []string
		for _, c := range rep.Checks {
			if !c.OK {
				failed = append(failed, c.ID+" "+c.Title)
			}
		}
		return &issuePack{state: IssuePack{State: packUnverified,
			Detail: "the pack does not verify (failed: " + strings.Join(failed, "; ") + "); GET /api/v1/runs/" + run.RunID + " lists the checks"}}
	}
	unreadable := func(what string, err error) *issuePack {
		s.log.Error("reading verified pack", "run", run.RunID, "file", what, "err", err)
		return &issuePack{state: IssuePack{State: packUnreadable, Detail: what + " could not be read as verified; it may have changed after verification"}}
	}
	var gt provider.GroundTruth
	if err := readPinned(filepath.Join(dir, evidence.FileGroundTruth), rep.Manifest.GroundTruthSHA256, &gt); err != nil {
		return unreadable(evidence.FileGroundTruth, err)
	}
	var col provider.Collection
	if err := readPinned(filepath.Join(dir, evidence.FileCollection), rep.Manifest.Evidence.CollectionSHA256, &col); err != nil {
		return unreadable(evidence.FileCollection, err)
	}
	return &issuePack{state: IssuePack{State: packVerified, Detail: "all checks of the offline verifier passed on this request"},
		man: rep.Manifest, gt: &gt, col: &col}
}

// readPinned reads a file, checks its SHA-256 against want and decodes it into v.
func readPinned(path, want string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxPackFileBytes+1))
	if err != nil {
		return err
	}
	if len(b) > maxPackFileBytes {
		return errors.New("file is larger than the server's limit")
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != want {
		return errors.New("file does not match the hash in the verified manifest")
	}
	return json.NewDecoder(bytes.NewReader(b)).Decode(v)
}

// signatureKey returns the fixture item key of a signature (rule|container|key|childKey|field, with
// |A or |B for one path of a dual-path run), or "" when the signature names no item
// (container-level findings) or is not in that form.
func signatureKey(sig string) string {
	_, _, key, _, _, _, ok := reconcile.SignatureParts(sig)
	if !ok {
		return ""
	}
	return key
}

// affectedItems lists the items the issue names. With a fixture key in the signature that is one
// item: its record in the baseline run (before) and in the first run that saw the issue (after).
// Without one, the first run's findings may name collected items by provider ID (an unexpected
// item matches no fixture item, so it has no "before"). Container-level issues name no item.
//
// For a finding of path B of a dual-path run (signature ending in |B, ADR-0017) the collected
// records come from that path's collection (collection.json → pathB).
func affectedItems(sig string, baseline *IssueRun, basePack *issuePack, firstRun string, firstPack *issuePack, findings []IssueFinding) ([]AffectedItem, int) {
	if _, _, _, _, _, path, ok := reconcile.SignatureParts(sig); ok && path == reconcile.PathB {
		basePack, firstPack = pathBPack(basePack), pathBPack(firstPack)
	}
	items := []AffectedItem{}
	if key := signatureKey(sig); key != "" {
		it := AffectedItem{Key: key}
		for _, pk := range []*issuePack{firstPack, basePack} {
			if pk == nil || !pk.ok() {
				continue
			}
			if exp := expectedItem(pk.gt, key); exp != nil {
				it.Kind, it.Container, it.Marker = exp.Kind, exp.Container, exp.Marker
				break
			}
		}
		if baseline != nil && basePack != nil && basePack.ok() {
			it.Before = snapshotByKey(baseline.RunID, basePack, key)
		}
		if firstPack.ok() {
			it.After = snapshotByKey(firstRun, firstPack, key)
		}
		return append(items, it), 0
	}
	if !firstPack.ok() {
		return items, 0
	}
	seen := map[string]bool{}
	omitted := 0
	for _, f := range findings {
		if f.ProviderID == "" || seen[f.ProviderID] {
			continue
		}
		seen[f.ProviderID] = true
		if len(items) == maxIssueItems {
			omitted++
			continue
		}
		snap := &ItemSnapshot{RunID: firstRun}
		it := AffectedItem{Container: f.Container, After: snap}
		for i := range firstPack.col.Items {
			c := &firstPack.col.Items[i]
			if c.ProviderID != f.ProviderID {
				continue
			}
			snap.Matches++
			if snap.Record == nil {
				snap.Record = c
				snap.Request = requestFor(firstPack.col, c.RawRef)
				it.Kind, it.Container, it.Marker = c.Kind, c.Container, c.Marker
			}
		}
		items = append(items, it)
	}
	return items, omitted
}

// pathBPack returns pk reading path B's collection when the run has one (a dual-path run), else pk.
func pathBPack(pk *issuePack) *issuePack {
	if pk == nil || pk.col == nil || pk.col.PathB == nil {
		return pk
	}
	cp := *pk
	cp.col = pk.col.PathB
	return &cp
}

func expectedItem(gt *provider.GroundTruth, key string) *model.Item {
	for i := range gt.Items {
		if gt.Items[i].Key == key {
			return &gt.Items[i]
		}
	}
	return nil
}

// snapshotByKey finds the collected item matching the expected item with this key, the way the
// reconciliation engine matches (provider ID recorded at seed time, or the EvidenceMesh marker;
// the first match in collection order is the one compared). Nil when ground truth has no such key.
func snapshotByKey(runID string, pk *issuePack, key string) *ItemSnapshot {
	exp := expectedItem(pk.gt, key)
	if exp == nil {
		return nil
	}
	snap := &ItemSnapshot{RunID: runID}
	for i := range pk.col.Items {
		c := &pk.col.Items[i]
		if (exp.ProviderID != "" && c.ProviderID == exp.ProviderID) || (exp.Marker != "" && c.Marker == exp.Marker) {
			snap.Matches++
			if snap.Record == nil {
				snap.Record = c
				snap.Request = requestFor(pk.col, c.RawRef)
			}
		}
	}
	return snap
}

// requestFor returns the first recorded request whose raw capture is ref.
func requestFor(col *provider.Collection, ref string) *ItemRequest {
	if ref == "" {
		return nil
	}
	for _, rr := range col.Telemetry.Requests {
		if rr.CaptureRef != ref {
			continue
		}
		h := map[string]string{}
		for k, v := range rr.Headers {
			h[k] = v
		}
		return &ItemRequest{Seq: rr.Seq, Method: rr.Method, Endpoint: rr.Endpoint, Status: rr.Status, Page: rr.Page,
			StartedAt: rr.StartedAt, DurationMillis: rr.DurationMillis, Headers: h}
	}
	return nil
}
