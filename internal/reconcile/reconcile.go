package reconcile

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/normalize"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// Finding is one rule firing on one subject. It links to the evidence behind it (PRD FR-ENG-06,
// NFR-AUD-01): the rule ID, the rule's error-taxonomy category, the fixture key (Key, ChildKey),
// the request rows of the collection (Requests: collection.telemetry.requests[].seq) and the raw
// capture (RawRef). Which rows a finding links is fixed per rule (linkRequests).
type Finding struct {
	Rule     string   `json:"rule"`
	Class    Class    `json:"class"`
	Severity Severity `json:"severity"`
	// Category is the error-taxonomy category of the rule (Rule.Category), stored with the
	// finding so each finding carries its own tag (rule sets with FindingTrace; empty before).
	Category   ErrorCategory `json:"category,omitempty"` // from rs-1.3.0
	Container  string        `json:"container,omitempty"`
	Key        string        `json:"key,omitempty"`      // fixture item key
	ChildKey   string        `json:"childKey,omitempty"` // fixture child key
	Field      string        `json:"field,omitempty"`
	ProviderID string        `json:"providerId,omitempty"`
	Expected   string        `json:"expected,omitempty"`
	Observed   string        `json:"observed,omitempty"`
	RawRef     string        `json:"rawRef,omitempty"` // capture digest of the raw response
	// Requests are the sequence numbers of the request rows (provider.RequestRecord.Seq) whose
	// responses are the evidence for the finding, ascending; omitted when no request row applies
	// (linkRequests says when).
	Requests    []int    `json:"requests,omitempty"`
	Explanation string   `json:"explanation"`
	Annotations []string `json:"annotations,omitempty"`
	Limitation  string   `json:"limitation,omitempty"` // known-limitation ID when Class==Expected
	// Path is the official path whose collection the finding is about in a dual-path run
	// (PathA or PathB; rule sets with DualPath, from rs-1.5.0). Empty in single-path runs and for
	// cross-path findings (XPATH-*), which compare both paths.
	Path string `json:"path,omitempty"`
}

// The two paths of a dual-path run (ADR-0017): A is the plan's recipe, B is plan.pathB.
const (
	PathA = "A"
	PathB = "B"
)

// Signature identifies "the same problem" across runs (used for drift tracking):
// rule|container|key|childKey|field, followed by |path for a finding of one path of a dual-path
// run, so the same problem on the two paths is tracked separately.
func (f Finding) Signature() string {
	parts := []string{f.Rule, f.Container, f.Key, f.ChildKey, f.Field}
	if f.Path != "" {
		parts = append(parts, f.Path)
	}
	return strings.Join(parts, "|")
}

// SignatureParts splits a signature into rule, container, key, child key, field and path (empty
// for a single-path or cross-path finding). ok is false when sig is not in that form.
func SignatureParts(sig string) (rule, container, key, childKey, field, path string, ok bool) {
	p := strings.Split(sig, "|")
	switch {
	case len(p) == 5:
		return p[0], p[1], p[2], p[3], p[4], "", true
	case len(p) == 6 && (p[5] == PathA || p[5] == PathB):
		return p[0], p[1], p[2], p[3], p[4], p[5], true
	}
	return "", "", "", "", "", "", false
}

// Verdict of a run.
type Verdict string

const (
	Pass         Verdict = "PASS"
	Warn         Verdict = "WARN"
	Fail         Verdict = "FAIL"
	Inconclusive Verdict = "INCONCLUSIVE"
	// SeedIncomplete: seed verification could not prove that every seeded item still exists as
	// planted (PRD FR-SEED-02), so the ground truth is not proven intact and no PASS, WARN or FAIL
	// is given. It takes precedence over every other verdict.
	SeedIncomplete Verdict = "SEED_INCOMPLETE"
)

// Verdicts lists every verdict, in the order reports show them.
var Verdicts = []Verdict{Pass, Warn, Fail, Inconclusive, SeedIncomplete}

// Conclusive reports whether the verdict is a test result about the collection (PASS, WARN or
// FAIL). INCONCLUSIVE and SEED_INCOMPLETE runs are not: they neither advance nor reset drift
// state (PRD FR-DRF-03) and are counted as inconclusive in summaries.
func (v Verdict) Conclusive() bool {
	return v == Pass || v == Warn || v == Fail
}

// Stats summarises a reconciliation.
type Stats struct {
	ExpectedItems    int            `json:"expectedItems"`  // in scope and expected to be present
	CollectedItems   int            `json:"collectedItems"` // top-level items collected
	MatchedItems     int            `json:"matchedItems"`
	ExpectedChildren int            `json:"expectedChildren"`
	MatchedChildren  int            `json:"matchedChildren"`
	FieldsCompared   int            `json:"fieldsCompared"`
	FindingsByRule   map[string]int `json:"findingsByRule"`
}

// Result is the full, deterministic reconciliation output.
type Result struct {
	RuleSet  string    `json:"ruleSet"`
	Verdict  Verdict   `json:"verdict"`
	Stats    Stats     `json:"stats"`
	Findings []Finding `json:"findings"`
	// SeedCheck is the seed verification outcome; absent when none was performed. When it is
	// not complete the verdict is SEED_INCOMPLETE. Findings are still listed, never dropped.
	SeedCheck *SeedCheck `json:"seedCheck,omitempty"`
	// StabilityCheck is the stability re-read outcome (PRD FR-SEED-05): whether the items the
	// collection missed (COMP-001) still read back as planted after collection. Absent when no
	// re-read was pre-registered or recorded, or when it was pre-registered and the collection
	// missed nothing. When it is not complete the verdict is SEED_INCOMPLETE and the items are
	// labelled tenant-instability-suspected.
	StabilityCheck *StabilityCheck `json:"stabilityCheck,omitempty"`
	// Paths holds, in a dual-path run (rule sets with DualPath, from rs-1.5.0), each path's own
	// result against the ground truth: path A (the plan's recipe), then path B (plan.pathB).
	// Absent in single-path runs.
	Paths []PathResult `json:"paths,omitempty"`
	// CrossPath summarises the comparison of the two paths with each other (XPATH-001, XPATH-002)
	// in a dual-path run. Absent in single-path runs.
	CrossPath *CrossPathSummary `json:"crossPath,omitempty"`
}

// PathResult is one official path's result against the ground truth in a dual-path run: its
// verdict under the rule set's verdict policy over the findings of that path only (Finding.Path),
// and its own stats (findingsByRule counts that path's findings).
type PathResult struct {
	Path    string  `json:"path"`   // PathA or PathB
	Recipe  string  `json:"recipe"` // recipe name
	Method  string  `json:"method"` // collection method
	Verdict Verdict `json:"verdict"`
	Stats   Stats   `json:"stats"`
}

// CrossPathSummary counts the comparison of the two paths of a dual-path run with each other.
type CrossPathSummary struct {
	// ItemsCompared is the number of ground-truth items in scope (both paths have the same scope).
	ItemsCompared int `json:"itemsCompared"`
	// InBoth, OnlyA, OnlyB: items in scope returned by both paths, only by path A, only by path B.
	InBoth int `json:"inBoth"`
	OnlyA  int `json:"onlyA"`
	OnlyB  int `json:"onlyB"`
	// ChildrenCompared is the number of expected child objects of items returned by both paths.
	ChildrenCompared int `json:"childrenCompared"`
	// ValuesCompared is the number of field values compared between the two paths (a field set
	// on at least one path, of an item or child returned by both).
	ValuesCompared int `json:"valuesCompared"`
	// Disagreements is the number of cross-path findings not covered by a documented limitation.
	Disagreements int `json:"disagreements"`
	// Verdict is the verdict policy applied to the cross-path findings alone (degraded transport
	// on either path counts as degraded).
	Verdict Verdict `json:"verdict"`
}

// Limitation is a documented provider behaviour that would otherwise fire a rule. Matching
// findings are reclassified as Expected (never dropped), with the limitation ID and source.
type Limitation struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Rule     string `json:"rule"`
	Kind     string `json:"kind,omitempty"`  // empty = any kind
	Field    string `json:"field,omitempty"` // empty = any field
	Reason   string `json:"reason"`
	Source   string `json:"source"` // URL of the provider documentation
	// AccessDate is when Source was read (YYYY-MM-DD); empty when not recorded. From rs-1.4.0.
	AccessDate string `json:"accessDate,omitempty"`
	// BeyondListingPosition > 0 makes the limitation a documented listing cap (rule sets with
	// ListingCaps, from rs-1.4.0; PRD FR-ENG-04): one listing of a container returns at most this
	// many items. It covers a COMP-001 finding only for an item the cap documents as not returned
	// (coveredByCap): one at 0-based position BeyondListingPosition or later in the kind's
	// documented listing order of its container. An item missing before that position is never
	// covered. Under an earlier rule set a listing-cap limitation covers nothing.
	BeyondListingPosition int `json:"beyondListingPosition,omitempty"`
	// APIPath is the documented request the limitation is about (HTTP method and path, with the
	// relevant parameter), and FirstObserved when EvidenceMesh first observed the behaviour in a
	// live test tenant (YYYY-MM-DD) or model.NotObserved (PRD FR-ENG-05). Registry metadata only:
	// no rule reads them, so they change no finding. From rs-1.7.0 (RunRecord); empty before.
	APIPath       string `json:"apiPath,omitempty"`
	FirstObserved string `json:"firstObserved,omitempty"`
}

// ListingCap reports whether l is a listing-cap limitation (BeyondListingPosition set).
func (l Limitation) ListingCap() bool { return l.BeyondListingPosition != 0 }

// Scope describes what the limitation covers, for reports: the kind and field, and for a listing
// cap the items beyond it.
func (l Limitation) Scope() string {
	s := strings.TrimSpace(l.Kind + " " + l.Field)
	if s == "" {
		s = "any kind"
	}
	if l.ListingCap() {
		s += fmt.Sprintf(", items after the first %d of one container listing", l.BeyondListingPosition)
	}
	return s
}

// Cite is the source with its access date when recorded.
func (l Limitation) Cite() string {
	if l.AccessDate == "" {
		return l.Source
	}
	return l.Source + " (accessed " + l.AccessDate + ")"
}

// Options tunes reconciliation.
type Options struct {
	Limitations []Limitation
	// BaselineSchema / CurrentSchema are raw-response fingerprints (see Fingerprint). When both are
	// set, differences produce STRUCT-001 findings.
	BaselineSchema []string
	CurrentSchema  []string
	// CurrentSchemaSources maps each path of CurrentSchema to the sequence number of the first
	// request whose response shows it (FingerprintSources). A STRUCT-001 finding for a new path
	// links to that request and its capture. Optional: without it the finding links no request.
	CurrentSchemaSources map[string]int
	// SeedVerification is set when the plan pre-registered seed verification: a collection
	// without a read-back then leaves every seeded item unproven (SEED_INCOMPLETE). A recorded
	// read-back is checked whether or not this is set.
	SeedVerification bool
	// SeedSettle is the settle window the plan pre-registered for seed verification (nil: none).
	SeedSettle *provider.SeedSettle
	// StabilityReRead is set when the plan pre-registered the stability re-read: then every
	// COMP-001 item must have been re-read after collection, or it counts as not proven. A
	// recorded re-read is checked whether or not this is set.
	StabilityReRead bool
}

type engine struct {
	rs       RuleSet // the rule set whose catalogue and verdict semantics apply
	gt       *provider.GroundTruth
	col      *provider.Collection
	opts     Options
	findings []Finding
	stats    Stats
	// creation order index per item key, from the seed log
	createSeq map[string]int
	keyByPID  map[string]string
	// request rows by capture digest and by container key, and the degraded ones (429/5xx)
	reqByCapture   map[string][]int
	reqByContainer map[string][]int
	reqDegraded    []int
	captureBySeq   map[int]string
	// missing lists, per container, the expected items the collection did not return (COMP-001)
	missing map[string][]model.Item
	// listing caches the expected listing order of each container (listingOrder)
	listing map[string][]string
	// matched maps each ground-truth item in scope that the collection returned to its first
	// matching collected item, and matchedChild each compared child (item key → child key → the
	// matching collected child). The cross-path comparison of a dual-path run reads them.
	matched      map[string]model.Item
	matchedChild map[string]map[string]model.Item
}

func (e *engine) add(f Finding) {
	r, ok := e.rs.Rule(f.Rule)
	if !ok {
		if _, current := RuleByID(f.Rule); current {
			return // a rule added after e.rs: it cannot fire under that rule set
		}
		panic("reconcile: unknown rule " + f.Rule)
	}
	f.Class, f.Severity = r.Class, r.Severity
	if e.rs.FindingTrace {
		f.Category = r.Category
	} else {
		// Before rs-1.3.0 findings carried no evidence links (EVIDENCE_PACK_SPEC.md §10).
		f.Category, f.Requests = "", nil
	}
	e.findings = append(e.findings, f)
}

// Reconcile runs every rule of the current rule set (RuleSetVersion). It is a pure function of
// its inputs.
func Reconcile(gt *provider.GroundTruth, col *provider.Collection, opts Options) *Result {
	return ReconcileUnder(CurrentRuleSet(), gt, col, opts)
}

// ReconcileUnder runs every rule of the released rule set rs with that rule set's verdict
// semantics, as the engine that sealed a pack under rs did. The verifier uses it to recompute a
// pack's results under the rule set the pack names. It is a pure function of its inputs.
//
// Under a rule set with DualPath (rs-1.5.0), a collection that carries a second path's collection
// (col.PathB) is reconciled as a dual-path run (reconcileDual). Under an earlier rule set PathB is
// ignored (and the verifier's V10 rejects a pack that carries one).
func ReconcileUnder(rs RuleSet, gt *provider.GroundTruth, col *provider.Collection, opts Options) *Result {
	if rs.DualPath && col != nil && col.PathB != nil {
		return reconcileDual(rs, gt, col, opts)
	}
	e := newEngine(rs, gt, col, opts)
	e.run()
	return e.result()
}

// newEngine prepares an engine for one collection (col may be nil for cross-path findings).
func newEngine(rs RuleSet, gt *provider.GroundTruth, col *provider.Collection, opts Options) *engine {
	e := &engine{rs: rs, gt: gt, col: col, opts: opts, createSeq: map[string]int{}, keyByPID: map[string]string{},
		reqByCapture: map[string][]int{}, reqByContainer: map[string][]int{}, captureBySeq: map[int]string{},
		missing: map[string][]model.Item{}, listing: map[string][]string{},
		matched: map[string]model.Item{}, matchedChild: map[string]map[string]model.Item{}}
	if col != nil {
		for _, r := range col.Telemetry.Requests {
			if r.CaptureRef != "" {
				e.reqByCapture[r.CaptureRef] = append(e.reqByCapture[r.CaptureRef], r.Seq)
				e.captureBySeq[r.Seq] = r.CaptureRef
			}
			if r.Container != "" {
				e.reqByContainer[r.Container] = append(e.reqByContainer[r.Container], r.Seq)
			}
			if r.Status == 429 || r.Status >= 500 {
				e.reqDegraded = append(e.reqDegraded, r.Seq)
			}
		}
	}
	for _, l := range gt.Log {
		if l.Action == "create" {
			e.createSeq[l.Key] = l.Seq
		}
	}
	for _, it := range gt.Items {
		if it.ProviderID != "" {
			e.keyByPID[it.ProviderID] = it.Key
		}
	}
	return e
}

func (e *engine) inScope(container string) bool {
	if len(e.col.Recipe.Containers) == 0 {
		return true
	}
	for _, c := range e.col.Recipe.Containers {
		if c == container {
			return true
		}
	}
	return false
}

// expectPresent reports whether an expected item should appear in this collection.
func (e *engine) expectPresent(it model.Item) bool {
	if !it.Deleted {
		return true
	}
	spec := e.gt.Cat[it.Kind]
	return spec.Observability.DeletedVisible && e.col.Recipe.IncludeDeleted
}

func (e *engine) run() {
	byPID := map[string][]int{}
	byMarker := map[string][]int{}
	for i, c := range e.col.Items {
		if c.ProviderID != "" {
			byPID[c.ProviderID] = append(byPID[c.ProviderID], i)
		}
		if c.Marker != "" {
			byMarker[c.Marker] = append(byMarker[c.Marker], i)
		}
	}
	e.stats.CollectedItems = len(e.col.Items)
	used := make([]bool, len(e.col.Items))
	missingByContainer := e.missing

	for _, exp := range e.gt.Items {
		// An item is in scope if its final container is collected.
		if !e.inScope(exp.Container) {
			continue
		}
		present := e.expectPresent(exp)
		cands := uniqueSorted(append(append([]int(nil), byPID[exp.ProviderID]...), byMarker[exp.Marker]...))
		if exp.ProviderID == "" {
			cands = uniqueSorted(byMarker[exp.Marker])
		}
		for _, ci := range cands {
			used[ci] = true
		}
		if len(cands) > 0 {
			e.matched[exp.Key] = e.col.Items[cands[0]]
		}
		if present {
			e.stats.ExpectedItems++
		}
		switch {
		case len(cands) == 0 && present:
			e.add(Finding{Rule: "COMP-001", Container: exp.Container, Key: exp.Key, ProviderID: exp.ProviderID,
				Explanation: fmt.Sprintf("Expected %s %q was not returned by the collection.", exp.Kind, exp.Key)})
			missingByContainer[exp.Container] = append(missingByContainer[exp.Container], exp)
			continue
		case len(cands) == 0:
			continue // correctly absent
		case !present:
			c := e.col.Items[cands[0]]
			why := "the item was deleted and deleted items were not requested or are not exposed for this kind"
			e.add(Finding{Rule: "MEAN-003", Container: exp.Container, Key: exp.Key, ProviderID: c.ProviderID, RawRef: c.RawRef,
				Expected: "absent", Observed: liveOrDeleted(c.Deleted),
				Explanation: "Item returned although " + why + "."})
			continue
		}
		e.stats.MatchedItems++
		if len(cands) > 1 {
			f := Finding{Rule: "COMP-003", Container: exp.Container, Key: exp.Key, ProviderID: exp.ProviderID,
				Observed:    strconv.Itoa(len(cands)),
				Explanation: fmt.Sprintf("Item %q was returned %d times.", exp.Key, len(cands))}
			if e.rs.FindingTrace { // every duplicate's response is evidence
				refs := make([]string, 0, len(cands))
				for _, ci := range cands {
					refs = append(refs, e.col.Items[ci].RawRef)
				}
				f.RawRef, f.Requests = e.col.Items[cands[0]].RawRef, e.requestsOf(refs...)
			}
			e.add(f)
		}
		got := e.col.Items[cands[0]]
		if got.ProviderID != exp.ProviderID {
			e.add(Finding{Rule: "ID-001", Container: exp.Container, Key: exp.Key, Expected: exp.ProviderID, Observed: got.ProviderID, RawRef: got.RawRef,
				Explanation: "Item matched by its EvidenceMesh marker, but its provider ID differs from the one recorded at seed time."})
		}
		e.compareItem(exp, got)
	}

	// Unmatched collected items.
	for i, c := range e.col.Items {
		if used[i] || !e.inScope(c.Container) {
			continue
		}
		e.add(Finding{Rule: "COMP-002", Container: c.Container, ProviderID: c.ProviderID, RawRef: c.RawRef, Observed: c.Marker,
			Explanation: fmt.Sprintf("Collected %s %s matches no expected item.", c.Kind, c.ProviderID)})
	}

	e.pageBoundaries(missingByContainer)
	e.counts()
	e.order()
	e.transport()
	e.schema()
}

func liveOrDeleted(deleted bool) string {
	if deleted {
		return "deleted"
	}
	return "live"
}

func (e *engine) mode(exp model.Item, fs model.FieldSpec) model.ExpectMode {
	if m, ok := exp.Expect[fs.Name]; ok {
		return m
	}
	return fs.Mode
}

func (e *engine) compareItem(exp, got model.Item) {
	spec := e.gt.Cat[exp.Kind]
	base := Finding{Container: exp.Container, Key: exp.Key, ProviderID: got.ProviderID, RawRef: got.RawRef}
	e.compareFields(base, spec, exp, exp.Fields, got.Fields)

	// Lifecycle and structure.
	ob := spec.Observability
	if ob.EditFlag && exp.Edited != got.Edited {
		f := base
		f.Rule, f.Field = "MEAN-002", "edited"
		f.Expected, f.Observed = strconv.FormatBool(exp.Edited), strconv.FormatBool(got.Edited)
		if exp.Edited {
			f.Explanation = "Item was edited after creation, but the collection does not show it as edited."
		} else {
			f.Explanation = "Item was never edited, but the collection marks it as edited."
		}
		e.add(f)
	}
	if ob.EditHistory && e.col.Recipe.IncludeHistory && len(exp.History) > 0 {
		if !historyMatches(spec, exp.History, got.History) {
			f := base
			f.Rule, f.Field = "MEAN-002", "history"
			f.Expected, f.Observed = strconv.Itoa(len(exp.History)), strconv.Itoa(len(got.History))
			f.Explanation = fmt.Sprintf("Edit history flattened or altered: expected %d prior version(s), collection has %d matching.", len(exp.History), len(got.History))
			e.add(f)
		}
	}
	if exp.Deleted != got.Deleted {
		f := base
		f.Rule, f.Field = "MEAN-003", "deleted"
		f.Expected, f.Observed = liveOrDeleted(exp.Deleted), liveOrDeleted(got.Deleted)
		f.Explanation = fmt.Sprintf("Item should be %s but the collection shows it as %s.", f.Expected, f.Observed)
		e.add(f)
	}
	if exp.Container != got.Container {
		f := base
		f.Rule, f.Field, f.Expected, f.Observed = "MEAN-005", "container", exp.Container, got.Container
		f.Explanation = "Item was collected from a different container than ground truth."
		e.add(f)
	}
	if exp.Parent != "" {
		wantPID := ""
		for _, it := range e.gt.Items {
			if it.Key == exp.Parent {
				wantPID = it.ProviderID
			}
		}
		if got.Parent != wantPID {
			f := base
			f.Rule, f.Field, f.Expected, f.Observed = "MEAN-006", "parent", exp.Parent, e.keyOrPID(got.Parent)
			f.Explanation = "Reply is not linked to its expected parent message."
			e.add(f)
		}
	}
	e.compareChildren(base, exp, got)
}

func (e *engine) keyOrPID(pid string) string {
	if k, ok := e.keyByPID[pid]; ok {
		return k
	}
	return pid
}

// compareFields applies each field's expectation mode.
func (e *engine) compareFields(base Finding, spec model.KindSpec, exp model.Item, want, got map[string]string) {
	for _, fs := range spec.Fields {
		mode := e.mode(exp, fs)
		if mode == model.Ignore {
			continue
		}
		w, hasW := want[fs.Name]
		g, hasG := got[fs.Name]
		if mode == model.Presence {
			e.stats.FieldsCompared++
			if !hasG || g == "" {
				f := base
				f.Rule, f.Field = "FIELD-001", fs.Name
				f.Explanation = fmt.Sprintf("Field %q must be present but is missing or empty.", fs.Name)
				e.add(f)
			}
			continue
		}
		if !hasW {
			continue // fixture did not set it; nothing to compare
		}
		e.stats.FieldsCompared++
		if !hasG {
			f := base
			f.Rule, f.Field, f.Expected = "FIELD-001", fs.Name, clip(w)
			f.Explanation = fmt.Sprintf("Field %q is missing from the collected item.", fs.Name)
			e.add(f)
			continue
		}
		switch {
		case fs.Type == model.Time && (mode == model.Tolerance || mode == model.Captured || mode == model.Exact):
			e.compareTime(base, fs, mode, w, g)
		case mode == model.Normalized:
			norm, err := normalize.Get(fs.Normalizer)
			if err != nil {
				panic(err) // catalogue error: caught by catalogue tests
			}
			if norm(w) != norm(g) {
				f := base
				f.Rule, f.Field, f.Expected, f.Observed = "MEAN-001", fs.Name, clip(w), clip(g)
				f.Explanation = fmt.Sprintf("Field %q differs from ground truth after %s normalisation.", fs.Name, fs.Normalizer)
				e.add(f)
			}
		case mode == model.Captured:
			if w != g {
				f := base
				f.Rule, f.Field, f.Expected, f.Observed = "CAPT-001", fs.Name, clip(w), clip(g)
				f.Explanation = fmt.Sprintf("Server-assigned field %q changed since it was captured at seed time.", fs.Name)
				e.add(f)
			}
		default: // exact (and tolerance for non-time types behaves as exact)
			if w != g {
				f := base
				f.Rule, f.Field, f.Expected, f.Observed = "MEAN-001", fs.Name, clip(w), clip(g)
				f.Explanation = fmt.Sprintf("Field %q differs from ground truth.", fs.Name)
				e.add(f)
			}
		}
	}
}

func (e *engine) compareTime(base Finding, fs model.FieldSpec, mode model.ExpectMode, w, g string) {
	wt, wp, err1 := model.ParseTime(w)
	gt, gp, err2 := model.ParseTime(g)
	f := base
	f.Field, f.Expected, f.Observed = fs.Name, w, g
	if err1 != nil || err2 != nil {
		f.Rule = "MEAN-001"
		if mode == model.Captured {
			f.Rule = "CAPT-001"
		}
		f.Explanation = fmt.Sprintf("Field %q is not a valid timestamp.", fs.Name)
		e.add(f)
		return
	}
	if wt.Equal(gt) {
		return
	}
	// Precision reduction: observed equals expected truncated to the observed precision.
	if gp > wp && wt.Truncate(time.Duration(gp)*time.Millisecond).Equal(gt) {
		f.Rule = "TIME-002"
		f.Explanation = fmt.Sprintf("Timestamp %q lost precision (%s → %s).", fs.Name, precName(wp), precName(gp))
		e.add(f)
		return
	}
	diff := gt.Sub(wt)
	if diff < 0 {
		diff = -diff
	}
	if mode == model.Tolerance && diff <= time.Duration(fs.ToleranceSeconds)*time.Second {
		return
	}
	if mode == model.Captured {
		f.Rule = "CAPT-001"
		f.Explanation = fmt.Sprintf("Server-assigned timestamp %q changed by %s since seed time.", fs.Name, diff)
		e.add(f)
		return
	}
	f.Rule = "TIME-001"
	if diff%time.Hour == 0 && diff <= 14*time.Hour {
		f.Explanation = fmt.Sprintf("Timestamp %q shifted by exactly %d hour(s): probable time-zone or UTC-offset handling error.", fs.Name, int(diff/time.Hour))
	} else {
		f.Explanation = fmt.Sprintf("Timestamp %q differs by %s (tolerance %ds).", fs.Name, diff, fs.ToleranceSeconds)
	}
	e.add(f)
}

func precName(ms int64) string {
	switch ms {
	case 1000:
		return "seconds"
	case 1:
		return "milliseconds"
	}
	return strconv.FormatInt(ms, 10) + "ms"
}

func historyMatches(spec model.KindSpec, want, got []map[string]string) bool {
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		for _, fs := range spec.Fields {
			if fs.Mode != model.Exact && fs.Mode != model.Normalized {
				continue
			}
			if want[i][fs.Name] != got[i][fs.Name] {
				return false
			}
		}
	}
	return true
}

func (e *engine) compareChildren(base Finding, exp, got model.Item) {
	used := make([]bool, len(got.Children))
	for _, wc := range exp.Children {
		e.stats.ExpectedChildren++
		cs := e.gt.Cat[wc.Kind]
		mf := cs.MarkerField()
		var cands []int
		for i, gc := range got.Children {
			if gc.Kind != wc.Kind {
				continue
			}
			if (wc.ProviderID != "" && gc.ProviderID == wc.ProviderID) || (mf != "" && gc.Fields[mf] == wc.Fields[mf]) {
				cands = append(cands, i)
			}
		}
		cb := base
		cb.ChildKey = wc.Key
		if len(cands) == 0 {
			f := cb
			f.Rule = "COMP-004"
			f.Explanation = fmt.Sprintf("Expected %s %q of item %q is missing.", wc.Kind, wc.Key, exp.Key)
			e.add(f)
			continue
		}
		for _, i := range cands {
			used[i] = true
		}
		e.stats.MatchedChildren++
		if e.matchedChild[exp.Key] == nil {
			e.matchedChild[exp.Key] = map[string]model.Item{}
		}
		e.matchedChild[exp.Key][wc.Key] = got.Children[cands[0]]
		if len(cands) > 1 {
			f := cb
			f.Rule, f.Observed = "COMP-003", strconv.Itoa(len(cands))
			f.Explanation = fmt.Sprintf("Child %q was returned %d times.", wc.Key, len(cands))
			e.add(f)
		}
		gc := got.Children[cands[0]]
		for _, fs := range cs.Fields {
			w, ok := wc.Fields[fs.Name]
			if !ok || fs.Mode == model.Ignore {
				continue
			}
			e.stats.FieldsCompared++
			g, has := gc.Fields[fs.Name]
			if !has {
				f := cb
				f.Rule, f.Field, f.Expected = "FIELD-001", fs.Name, w
				f.Explanation = fmt.Sprintf("Child field %q is missing.", fs.Name)
				e.add(f)
				continue
			}
			if w != g {
				f := cb
				f.Field, f.Expected, f.Observed = fs.Name, clip(w), clip(g)
				if fs.Name == "sha256" || fs.Name == "size" {
					f.Rule = "MEAN-004"
					f.Explanation = fmt.Sprintf("Content of %s %q differs from ground truth (%s).", wc.Kind, wc.Key, fs.Name)
				} else {
					f.Rule = "MEAN-001"
					f.Explanation = fmt.Sprintf("Child field %q differs from ground truth.", fs.Name)
				}
				e.add(f)
			}
		}
	}
	for i, gc := range got.Children {
		if !used[i] {
			f := base
			f.Rule, f.Observed = "COMP-002", gc.Kind+" "+gc.ProviderID
			f.Explanation = fmt.Sprintf("Item %q has an unexpected %s child.", exp.Key, gc.Kind)
			e.add(f)
		}
	}
}

// pageBoundaries detects the signature of pagination defects: missing items that all sit at
// positions k·P−1 or k·P of the expected listing order (the kind's declared ListOrder), where P is
// the page size used.
//
// Under a rule set with ListingCaps (rs-1.4.0), the items a documented listing cap of the plan
// covers (coveredByCap) are left out: the cap, not the paging, explains their absence.
func (e *engine) pageBoundaries(missing map[string][]model.Item) {
	p := e.col.PageSize
	if p <= 1 {
		return
	}
	for _, ck := range sortedKeys(missing) {
		ms := missing[ck]
		if e.rs.ListingCaps {
			ms = e.notCoveredByCaps(ck, ms)
		}
		if len(ms) < 2 {
			continue
		}
		lo, ok := e.listOrder(ms)
		if !ok || lo == model.ListOrderUnspecified {
			continue // no documented order: positions say nothing about page boundaries
		}
		order := e.expectedOrder(ck)
		if lo == model.ListOrderCreationDesc {
			slices.Reverse(order)
		}
		pos := map[string]int{}
		for i, k := range order {
			pos[k] = i
		}
		all := true
		var at []string
		for _, m := range ms {
			i, ok := pos[m.Key]
			if !ok || (i%p != p-1 && i%p != 0) {
				all = false
				break
			}
			at = append(at, strconv.Itoa(i))
		}
		if !all {
			continue
		}
		atBoundary := map[string]bool{}
		for _, m := range ms {
			atBoundary[m.Key] = true
		}
		for i := range e.findings {
			// Every COMP-001 finding of ck is in missing[ck]; only those left in ms are annotated.
			if f := e.findings[i]; f.Rule == "COMP-001" && f.Container == ck && atBoundary[f.Key] {
				e.findings[i].Annotations = append(e.findings[i].Annotations, "page-boundary")
			}
		}
		e.add(Finding{Rule: "COMP-005", Container: ck, Observed: strings.Join(at, ","), Expected: "page size " + strconv.Itoa(p),
			Explanation: fmt.Sprintf("All %d missing items in this container sit at page boundaries (page size %d): probable pagination defect.", len(ms), p)})
	}
}

// listOrder returns the declared listing order shared by the missing items' kind. Missing items of
// different kinds, or an unknown order value, give ok=false (no page-boundary claim is made).
func (e *engine) listOrder(ms []model.Item) (model.ListOrder, bool) {
	kind := ms[0].Kind
	for _, m := range ms[1:] {
		if m.Kind != kind {
			return "", false
		}
	}
	return e.kindListOrder(kind)
}

// kindListOrder returns the declared listing order of a kind; an unknown value gives ok=false.
func (e *engine) kindListOrder(kind string) (model.ListOrder, bool) {
	switch lo := e.gt.Cat[kind].ListOrder; lo {
	case "", model.ListOrderCreation:
		return model.ListOrderCreation, true
	case model.ListOrderCreationDesc, model.ListOrderUnspecified:
		return lo, true
	default:
		return "", false
	}
}

// expectedOrder lists keys of items expected present in container ck, in creation order.
func (e *engine) expectedOrder(ck string) []string {
	var keys []string
	for _, it := range e.gt.Items {
		if it.Container == ck && e.expectPresent(it) {
			keys = append(keys, it.Key)
		}
	}
	sort.SliceStable(keys, func(i, j int) bool { return e.createSeq[keys[i]] < e.createSeq[keys[j]] })
	return keys
}

func (e *engine) counts() {
	got := map[string]int{}
	for _, c := range e.col.Items {
		got[c.Container]++
	}
	for _, ck := range sortedKeysInt(e.col.Telemetry.ReportedTotals) {
		reported := e.col.Telemetry.ReportedTotals[ck]
		if reported != got[ck] {
			e.add(Finding{Rule: "COMP-006", Container: ck, Expected: strconv.Itoa(reported), Observed: strconv.Itoa(got[ck]),
				Explanation: fmt.Sprintf("Provider reports %d items but %d were collected.", reported, got[ck])})
		}
	}
}

func (e *engine) order() {
	byContainer := map[string][]model.Item{}
	for _, c := range e.col.Items {
		if k, ok := e.keyByPID[c.ProviderID]; ok && e.gt.Cat[c.Kind].Ordered {
			c.Key = k
			byContainer[c.Container] = append(byContainer[c.Container], c)
		}
	}
	for _, ck := range sortedKeys(byContainer) {
		items := byContainer[ck]
		sort.SliceStable(items, func(i, j int) bool { return items[i].Position < items[j].Position })
		for i := 1; i < len(items); i++ {
			if e.createSeq[items[i].Key] < e.createSeq[items[i-1].Key] {
				f := Finding{Rule: "ORDER-001", Container: ck, Key: items[i].Key,
					Explanation: fmt.Sprintf("Item %q is returned before %q although it was created later.", items[i-1].Key, items[i].Key)}
				if e.rs.FindingTrace {
					f.RawRef = items[i].RawRef // the later-created item returned too early
				}
				e.add(f)
				break
			}
		}
	}
}

func (e *engine) transport() {
	t := e.col.Telemetry
	if t.Throttled > 0 || t.ServerErrors > 0 {
		e.add(Finding{Rule: "XPORT-001", Observed: fmt.Sprintf("429=%d 5xx=%d retries=%d", t.Throttled, t.ServerErrors, t.Retries),
			Explanation: "Transport was degraded during collection; completeness findings in this run may be transient."})
	}
}

func (e *engine) schema() {
	if e.opts.BaselineSchema == nil || e.opts.CurrentSchema == nil {
		return
	}
	base := toSet(e.opts.BaselineSchema)
	cur := toSet(e.opts.CurrentSchema)
	for _, p := range e.opts.BaselineSchema {
		if !cur[p] {
			e.add(Finding{Rule: "STRUCT-001", Field: p, Expected: "present", Observed: "absent", Explanation: "Raw response path/type no longer present: " + p})
		}
	}
	for _, p := range e.opts.CurrentSchema {
		if !base[p] {
			f := Finding{Rule: "STRUCT-001", Field: p, Expected: "absent", Observed: "present", Explanation: "New raw response path/type: " + p}
			if seq, ok := e.opts.CurrentSchemaSources[p]; ok && e.rs.FindingTrace {
				f.Requests, f.RawRef = []int{seq}, e.captureBySeq[seq]
			}
			e.add(f)
		}
	}
}

// applyLimitations reclassifies findings that match documented limitations.
func (e *engine) applyLimitations() {
	for i := range e.findings {
		f := &e.findings[i]
		for _, l := range e.opts.Limitations {
			if l.Provider != e.gt.Provider || l.Rule != f.Rule || (l.Field != "" && l.Field != f.Field) {
				continue
			}
			if l.Kind != "" && l.Kind != e.kindOf(f) {
				continue
			}
			var capNote string
			if l.ListingCap() {
				// A listing cap covers only the items it documents as not returned, and only under
				// a rule set that has listing caps; before rs-1.4.0 it covers nothing.
				if !e.rs.ListingCaps || f.Rule != "COMP-001" {
					continue
				}
				note, ok := e.coveredByCap(l, f.Container, f.Key)
				if !ok {
					continue
				}
				capNote = note
			}
			src := l.Source
			if e.rs.ListingCaps {
				src = l.Cite()
			}
			f.Class, f.Severity, f.Limitation = Expected, Info, l.ID
			f.Annotations = append(f.Annotations, "known-limitation: "+l.Reason+" ("+src+")")
			if capNote != "" {
				f.Annotations = append(f.Annotations, capNote)
			}
			break
		}
	}
}

// coveredByCap reports whether the listing-cap limitation l documents the expected item key of
// container ck as not returned, with the annotation that says why (PRD FR-ENG-04). Let N be
// l.BeyondListingPosition and n the number of items expected present in ck:
//
//   - the item's kind declares a listing order (creation, creation-desc): covered when its 0-based
//     position in that order of ck's expected items is N or later, so an item missing before the
//     cap is never covered, whatever else is missing;
//   - the order is undocumented (unspecified): which N items one listing returns is not known, so
//     the items not returned are covered only when the collection returned exactly N of the n
//     items (n > N): every expected item of ck that was not returned is then covered, and when it
//     returned fewer, none is.
//
// The key must be an expected item of ck that the collection did not return (a COMP-001 subject).
func (e *engine) coveredByCap(l Limitation, ck, key string) (string, bool) {
	n := l.BeyondListingPosition
	var kind string
	missing := false
	for _, m := range e.missing[ck] {
		if m.Key == key {
			kind, missing = m.Kind, true
			break
		}
	}
	if n <= 0 || key == "" || !missing {
		return "", false
	}
	lo, ok := e.kindListOrder(kind)
	if !ok {
		return "", false
	}
	order := e.listingOrder(ck, lo)
	total := len(order)
	if lo == model.ListOrderUnspecified {
		if total <= n || total-len(e.missing[ck]) != n {
			return "", false
		}
		return fmt.Sprintf("listing-cap: %d of %d expected items returned, exactly the documented cap of %d; "+
			"the listing order is not documented, so every item not returned is beyond the cap", n, total, n), true
	}
	pos := slices.Index(order, key)
	if pos < n {
		return "", false
	}
	return fmt.Sprintf("listing-cap: item %d of %d in the documented listing order (%s) of the container; one listing returns the first %d",
		pos+1, total, lo, n), true
}

// notCoveredByCaps returns the missing items of container ck that no listing-cap limitation of
// the plan covers.
func (e *engine) notCoveredByCaps(ck string, ms []model.Item) []model.Item {
	var out []model.Item
	for _, m := range ms {
		covered := false
		for _, l := range e.opts.Limitations {
			if !l.ListingCap() || l.Rule != "COMP-001" || l.Provider != e.gt.Provider || (l.Kind != "" && l.Kind != m.Kind) || l.Field != "" {
				continue
			}
			if _, ok := e.coveredByCap(l, ck, m.Key); ok {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, m)
		}
	}
	return out
}

// listingOrder returns the keys of the items expected present in container ck in the listing
// order lo (creation order, reversed for creation-desc; creation order for unspecified, where
// only the count is used).
func (e *engine) listingOrder(ck string, lo model.ListOrder) []string {
	cacheKey := ck + "\x00" + string(lo)
	if o, ok := e.listing[cacheKey]; ok {
		return o
	}
	o := e.expectedOrder(ck)
	if lo == model.ListOrderCreationDesc {
		slices.Reverse(o)
	}
	e.listing[cacheKey] = o
	return o
}

// kindOf returns the kind of the finding's subject: the child's kind for child findings, the
// item's kind for item findings, and the container's kind for container-level findings (no item
// key, e.g. COMP-006).
func (e *engine) kindOf(f *Finding) string {
	if f.Key == "" {
		return e.gt.ContainerKinds[f.Container]
	}
	for _, it := range e.gt.Items {
		if it.Key != f.Key {
			continue
		}
		if f.ChildKey == "" {
			return it.Kind
		}
		for _, c := range it.Children {
			if c.Key == f.ChildKey {
				return c.Kind
			}
		}
		return ""
	}
	return ""
}

// requestsOf returns the request rows whose response is one of the given captures, ascending.
func (e *engine) requestsOf(refs ...string) []int {
	var out []int
	for _, r := range refs {
		out = append(out, e.reqByCapture[r]...)
	}
	return uniqueSorted(out)
}

// linkRequests links every finding that has no request rows yet to the rows that are its
// evidence (PRD FR-ENG-06; rule sets with FindingTrace, from rs-1.3.0), by a fixed rule:
//
//   - XPORT-001: every throttled (429) or server-error (5xx) request;
//   - a finding about a collected item (RawRef set): every request whose response is that
//     capture;
//   - a finding about something absent (COMP-001 missing item, COMP-005, COMP-006), with no
//     collected item: every request made for its container, whose responses lack the item;
//   - STRUCT-001 for a new path: the first request whose response shows it (set in schema).
//
// A finding keeps no request rows when none applies: STRUCT-001 for a path absent from every
// response (the evidence is all fingerprinted responses), and an absence in a container for which
// no request was made at all (the missing request row is itself the evidence).
func (e *engine) linkRequests() {
	for i := range e.findings {
		f := &e.findings[i]
		if f.Requests != nil {
			continue
		}
		switch {
		case f.Rule == "XPORT-001":
			f.Requests = uniqueSorted(append([]int(nil), e.reqDegraded...))
		case f.RawRef != "":
			f.Requests = e.requestsOf(f.RawRef)
		case f.Rule != "STRUCT-001" && f.Container != "":
			f.Requests = uniqueSorted(append([]int(nil), e.reqByContainer[f.Container]...))
		}
		if len(f.Requests) == 0 {
			f.Requests = nil
		}
	}
}

// finish links evidence, applies documented limitations, sorts the findings and counts them per
// rule. It runs once, after run().
func (e *engine) finish() {
	if e.rs.FindingTrace {
		e.linkRequests()
	}
	e.applyLimitations()
	sortFindings(e.findings)
	e.stats.FindingsByRule = countByRule(e.findings)
	if e.findings == nil {
		e.findings = []Finding{}
	}
}

// sortFindings orders findings by severity rank (critical first), then by signature.
func sortFindings(fs []Finding) {
	sort.SliceStable(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if a.Severity.Rank() != b.Severity.Rank() {
			return a.Severity.Rank() > b.Severity.Rank()
		}
		return a.Signature() < b.Signature()
	})
}

func countByRule(fs []Finding) map[string]int {
	m := map[string]int{}
	for _, f := range fs {
		m[f.Rule]++
	}
	return m
}

func (e *engine) result() *Result {
	e.finish()
	res := &Result{RuleSet: e.rs.ID, Verdict: verdictOf(e.findings, false), Stats: e.stats, Findings: e.findings}
	e.checkSeedAndStability(res)
	return res
}

// checkSeedAndStability adds the seed check and the stability check to res (rule sets with
// SeedCheck and StabilityReRead) from the read-backs of e's collection, the top-level one; the
// stability keys come from res.Findings. Either check not complete makes the verdict
// SEED_INCOMPLETE.
func (e *engine) checkSeedAndStability(res *Result) {
	var rb *provider.SeedReadBack
	if e.col != nil {
		rb = e.col.SeedReadBack
	}
	// Seed verification is part of the rule set since rs-1.1.0; under an earlier rule set a
	// read-back is not part of the method, so it changes nothing. The settle window is part of it
	// since rs-1.2.0; under rs-1.1.0 a read-back is checked without one, as that engine did.
	if e.rs.SeedCheck && (e.opts.SeedVerification || rb != nil) {
		settle := e.opts.SeedSettle
		if !e.rs.SettleWindow {
			settle, rb = nil, withoutSettle(rb)
		}
		// From rs-1.6.0 a deleted item of a kind that does not show deleted items is not required.
		res.SeedCheck = checkSeed(e.gt, rb, settle, e.rs.DeletedNotObservable)
		if !res.SeedCheck.Complete() {
			res.Verdict = SeedIncomplete
		}
	}
	var srb *provider.SeedReadBack
	if e.col != nil {
		srb = e.col.StabilityReadBack
	}
	// The stability re-read is part of the rule set since rs-1.2.0.
	if keys := StabilityKeys(res.Findings); e.rs.StabilityReRead && ((e.opts.StabilityReRead && len(keys) > 0) || srb != nil) {
		res.StabilityCheck = checkStability(e.gt, keys, srb, e.rs.DeletedNotObservable)
		if !res.StabilityCheck.Complete() {
			res.Verdict = SeedIncomplete
		}
	}
}

// withoutSettle returns rb as an engine before rs-1.2.0 read it: without the settle record and the
// per-read settle rounds, which did not exist then.
func withoutSettle(rb *provider.SeedReadBack) *provider.SeedReadBack {
	if rb == nil {
		return nil
	}
	c := *rb
	c.Settle = nil
	c.Items = make([]provider.SeedRead, len(rb.Items))
	for i, r := range rb.Items {
		r.Round, r.ReadAt, r.EarlierCaptureRefs = 0, "", nil
		c.Items[i] = r
	}
	return &c
}

// StabilityKeys returns the sorted, unique item keys of the COMP-001 findings that are not
// documented limitations: the items the stability re-read (PRD FR-SEED-05) must read back.
func StabilityKeys(findings []Finding) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, f := range findings {
		if f.Rule == "COMP-001" && f.Class != Expected && f.Key != "" && !seen[f.Key] {
			seen[f.Key] = true
			out = append(out, f.Key)
		}
	}
	sort.Strings(out)
	return out
}

// verdictOf applies the verdict policy to findings: FAIL for a completeness or meaning finding of
// severity >= major, INCONCLUSIVE when that coincides with degraded transport (a transport finding,
// or degraded set by the caller), WARN for any other structure, identity, completeness, meaning or
// minor cosmetic finding, PASS otherwise. Findings classed expected never count.
func verdictOf(findings []Finding, degraded bool) Verdict {
	failing, warning := false, false
	for _, f := range findings {
		switch {
		case f.Class == Transport:
			degraded = true
		case (f.Class == Completeness || f.Class == Meaning) && f.Severity.Rank() >= Major.Rank():
			failing = true
		case f.Class == Structure || f.Class == Identity || f.Class == Completeness || f.Class == Meaning:
			warning = true
		case f.Class == Cosmetic && f.Severity.Rank() >= Minor.Rank():
			warning = true
		}
	}
	switch {
	case failing && degraded:
		return Inconclusive
	case failing:
		return Fail
	case warning:
		return Warn
	}
	return Pass
}

func clip(s string) string {
	const limit = 512
	if len(s) <= limit {
		return s
	}
	return s[:limit] + fmt.Sprintf("…(+%d bytes)", len(s)-limit)
}

func uniqueSorted(xs []int) []int {
	sort.Ints(xs)
	out := xs[:0]
	for i, x := range xs {
		if i == 0 || x != xs[i-1] {
			out = append(out, x)
		}
	}
	return out
}

func toSet(xs []string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func sortedKeysInt(m map[string]int) []string { return sortedKeys(m) }
