package api

import (
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed" // openapi.yaml is served by GET /api/v1/openapi.yaml
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
	"github.com/hassaankhalid225/evidence-mesh/internal/version"
)

//go:embed openapi.yaml
var openAPISpec []byte

// OpenAPI returns the OpenAPI 3.1 document this server implements.
func OpenAPI() []byte { return append([]byte(nil), openAPISpec...) }

// runIDRE is the run ID format written by evidence.Seal (evidence.NewID("run_")). Path segments
// are only joined into a file path after matching it.
var runIDRE = regexp.MustCompile(`^run_[0-9a-f]{32}$`)

var verdicts = map[string]bool{
	string(reconcile.Pass): true, string(reconcile.Warn): true, string(reconcile.Fail): true, string(reconcile.Inconclusive): true,
	string(reconcile.SeedIncomplete): true,
}

// query validates the query string: only the named parameters, each at most once.
func query(r *http.Request, allowed ...string) (url.Values, *Problem) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, badRequest("malformed query string")
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ok := false
		for _, a := range allowed {
			ok = ok || k == a
		}
		if !ok {
			return nil, badRequest(fmt.Sprintf("unknown query parameter %q (allowed: %s)", k, strings.Join(allowed, ", ")))
		}
		if len(q[k]) > 1 {
			return nil, badRequest(fmt.Sprintf("query parameter %q given more than once", k))
		}
		limit := maxFilterLen
		if k == "streams" { // the pack preview's comma-separated list of full stream names
			limit = maxStreamsParamLen
		}
		if len(q[k][0]) > limit {
			return nil, badRequest(fmt.Sprintf("query parameter %q is too long", k))
		}
	}
	return q, nil
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	return writeJSON(w, HealthResponse{Status: "ok", Version: version.Version, API: "v1"})
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	w.Header().Set("Content-Type", mediaYAML)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(openAPISpec)
	return nil
}

func (s *orgServer) handleStreams(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return p
	}
	return writeJSONTagged(w, r, StreamsResponse{Ledger: snap.state, Streams: snap.streams})
}

// cursor is the position after the last run of a page: runs are ordered by (time, run ID)
// descending, and the next page starts strictly after it. Inserting newer runs therefore never
// shifts or repeats later pages.
type cursor struct {
	at    time.Time
	runID string
}

func encodeCursor(at, runID string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at + "|" + runID))
}

func decodeCursor(s string) (cursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursor{}, errors.New("cursor is not base64url")
	}
	at, id, ok := strings.Cut(string(b), "|")
	if !ok || !runIDRE.MatchString(id) {
		return cursor{}, errors.New("cursor is malformed")
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return cursor{}, errors.New("cursor time is malformed")
	}
	return cursor{t, id}, nil
}

func parseTime(q url.Values, name string) (time.Time, *Problem) {
	v := q.Get(name)
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}, badRequest(fmt.Sprintf("%s must be an RFC 3339 date-time such as 2026-12-01T00:00:00Z", name))
	}
	return t, nil
}

// maxRunsQueryLen bounds the runs list's text search (q), in bytes. It matches the web app's
// search field (maxLength 200).
const maxRunsQueryLen = 200

// runSearchWords splits a runs search into lower-case words; nil for no search.
func runSearchWords(q string) []string {
	return strings.Fields(strings.ToLower(q))
}

// runMatches reports whether every search word is a substring of the run ID or of the stream,
// ignoring case: the same rule as the web app's table search (every word appears in one of the
// texts). The two texts are joined with a NUL byte, so no word matches across them. The check is
// a scan of the runs the handler already walks: no index is needed and the order is unchanged.
func runMatches(run RunSummary, words []string) bool {
	if len(words) == 0 {
		return true
	}
	hay := strings.ToLower(run.RunID + "\x00" + run.Stream)
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

func (s *orgServer) handleRuns(w http.ResponseWriter, r *http.Request) *Problem {
	q, p := query(r, "stream", "verdict", "from", "to", "q", "limit", "cursor")
	if p != nil {
		return p
	}
	if len(q.Get("q")) > maxRunsQueryLen {
		return badRequest(fmt.Sprintf("q must be at most %d bytes", maxRunsQueryLen))
	}
	words := runSearchWords(q.Get("q"))
	verdict := q.Get("verdict")
	if verdict != "" && !verdicts[verdict] {
		return badRequest("verdict must be one of PASS, WARN, FAIL, INCONCLUSIVE, SEED_INCOMPLETE")
	}
	from, p := parseTime(q, "from")
	if p != nil {
		return p
	}
	to, p := parseTime(q, "to")
	if p != nil {
		return p
	}
	if !from.IsZero() && !to.IsZero() && to.Before(from) {
		return badRequest("to must not be before from")
	}
	limit := defaultRunsLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxRunsLimit {
			return badRequest(fmt.Sprintf("limit must be an integer from 1 to %d", maxRunsLimit))
		}
		limit = n
	}
	var after *cursor
	if v := q.Get("cursor"); v != "" {
		c, err := decodeCursor(v)
		if err != nil {
			return badRequest(err.Error())
		}
		after = &c
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return p
	}
	stream := q.Get("stream")
	resp := RunsResponse{Ledger: snap.state, Runs: []RunSummary{}}
	for i, run := range snap.runs {
		t := snap.times[i]
		if after != nil && (t.After(after.at) || (t.Equal(after.at) && run.RunID >= after.runID)) {
			continue
		}
		if (stream != "" && run.Stream != stream) || (verdict != "" && run.Verdict != verdict) ||
			(!from.IsZero() && t.Before(from)) || (!to.IsZero() && t.After(to)) || !runMatches(run, words) {
			continue
		}
		if len(resp.Runs) == limit {
			last := resp.Runs[len(resp.Runs)-1]
			c := encodeCursor(last.At, last.RunID)
			resp.NextCursor = &c
			break
		}
		resp.Runs = append(resp.Runs, run)
	}
	return writeJSONTagged(w, r, resp)
}

// runFromPath validates the run ID path segment and finds the run in the verified ledger.
func (s *orgServer) runFromPath(r *http.Request) (*snapshot, RunSummary, *Problem) {
	id := r.PathValue("runId")
	if !runIDRE.MatchString(id) {
		return nil, RunSummary{}, badRequest("run IDs have the form run_ followed by 32 lowercase hex digits")
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return nil, RunSummary{}, p
	}
	run, ok := snap.byRun[id]
	if !ok {
		return nil, RunSummary{}, notFound("the ledger has no run " + id)
	}
	return snap, run, nil
}

// verifyOptions resolves the verifier's trust inputs for this request (see TrustSources).
// Store files are re-read every time so a key rotation recorded in the store's history is seen.
func (s *orgServer) verifyOptions() (evidence.VerifyOptions, TrustSources, *Problem) {
	opts := evidence.VerifyOptions{}
	src := TrustSources{PublisherKey: "pack", TSARoot: "pack", KeyHistory: "pack"}
	keys := filepath.Join(s.store.Root, DirStoreKeys)
	readOpt := func(name string) ([]byte, *Problem) {
		b, err := os.ReadFile(filepath.Join(keys, name))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			s.log.Error("reading store trust file", "file", name, "err", err)
			return nil, newProblem(http.StatusServiceUnavailable, ProblemTrustUnavailable, "the store's "+name+" could not be read")
		}
		return b, nil
	}
	if len(s.trusted) > 0 {
		opts.TrustedKeys, src.PublisherKey = append([]ed25519.PublicKey(nil), s.trusted...), "operator"
	} else {
		b, p := readOpt(FileStoreRootKey)
		if p != nil {
			return opts, src, p
		}
		if b != nil {
			k, err := evidence.ParsePublicKeyPEM(b)
			if err != nil {
				return opts, src, newProblem(http.StatusServiceUnavailable, ProblemTrustUnavailable, "the store's "+FileStoreRootKey+" is not a valid public key")
			}
			opts.TrustedKeys, src.PublisherKey = []ed25519.PublicKey{k}, "store"
		}
	}
	if s.roots != nil {
		opts.TSARoots, src.TSARoot = s.roots, "operator"
	} else {
		b, p := readOpt(FileStoreTSARoot)
		if p != nil {
			return opts, src, p
		}
		if b != nil {
			pool, err := evidence.PoolFromPEM(b)
			if err != nil {
				return opts, src, newProblem(http.StatusServiceUnavailable, ProblemTrustUnavailable, "the store's "+FileStoreTSARoot+" is not a valid certificate")
			}
			opts.TSARoots, src.TSARoot = pool, "store"
		}
	}
	if s.opts.KeyHistory != nil {
		opts.KeyHistory, src.KeyHistory = s.opts.KeyHistory, "operator"
	} else {
		b, p := readOpt(FileStoreHistory)
		if p != nil {
			return opts, src, p
		}
		if b != nil {
			opts.KeyHistory, src.KeyHistory = b, "store"
		}
	}
	return opts, src, nil
}

// packState hashes manifest.json on disk and compares it with the ledger.
func (s *orgServer) packState(dir string, run RunSummary) PackState {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return PackState{}
	}
	ps := PackState{Present: true}
	if b, err := os.ReadFile(filepath.Join(dir, evidence.FileManifest)); err == nil {
		sum := sha256.Sum256(b)
		ps.ManifestSHA256 = hex.EncodeToString(sum[:])
		ps.MatchesLedger = ps.ManifestSHA256 == run.ManifestSHA256
	}
	return ps
}

func timePtr(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	v := t.UTC().Format(time.RFC3339Nano)
	return &v
}

// redact removes the store's absolute location from verifier details (they can name files).
func (s *orgServer) redact(detail string) string {
	return strings.ReplaceAll(detail, s.store.Root+string(os.PathSeparator), "")
}

func (s *orgServer) handleRun(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	snap, run, p := s.runFromPath(r)
	if p != nil {
		return p
	}
	opts, src, p := s.verifyOptions()
	if p != nil {
		return p
	}
	release, p := s.acquire(r)
	if p != nil {
		return p
	}
	defer release()
	dir := s.store.RunDir(run.RunID)
	out := RunDetail{Ledger: snap.state, Run: run, Pack: s.packState(dir, run), Trust: src, Drift: runDrift(snap.ledger, run.Seq)}
	// The verifier's outcome is data: a pack that fails verification is a 200 response whose
	// verification.ok is false and whose checks say what failed.
	rep := evidence.Verify(dir, opts)
	out.Verification = Verification{OK: rep.OK, PlanTime: timePtr(rep.PlanTime), ManifestTime: timePtr(rep.ManifestTime), Checks: []Check{}}
	if rep.Recomputed != nil {
		v := string(rep.Recomputed.Verdict)
		out.Verification.RecomputedVerdict = &v
	}
	for _, c := range rep.Checks {
		out.Verification.Checks = append(out.Verification.Checks, Check{ID: c.ID, Title: c.Title, OK: c.OK, Warning: c.Warning, Detail: s.redact(c.Detail)})
	}
	if m := rep.Manifest; m != nil {
		out.Manifest = manifestSummary(m)
	}
	out.Plan = s.runPlan(rep)
	out.PlanChanged = apiPlanChange(snap.ledger.PlanChanges()[run.Seq])
	return writeJSON(w, out)
}

// runPlan is the run's pre-registered plan and V23's outcome (ADR-0026); nil when the pack
// records no plan version and its rule set has no V23.
func (s *orgServer) runPlan(rep *evidence.Report) *RunPlan {
	var v23 *evidence.Check
	for i := range rep.Checks {
		if rep.Checks[i].ID == "V23" {
			v23 = &rep.Checks[i]
		}
	}
	var pv *evidence.PlanVersion
	switch {
	case rep.PreRegistration != nil:
		pv = &rep.PreRegistration.PlanVersion
	case rep.Manifest != nil && rep.Manifest.PlanVersion != nil:
		pv = rep.Manifest.PlanVersion
	}
	if v23 == nil && pv == nil {
		return nil
	}
	out := &RunPlan{PlanPrecedesSeed: PlanCheck{Status: "not-checked", Detail: "this report has no check V23"}}
	if pv != nil {
		ref := &PlanVersionRef{Version: pv.Version, Stream: pv.Stream, DefinitionSHA256: pv.DefinitionSHA256, SubjectSHA256: pv.SubjectSHA256}
		if pv.Supersedes != "" {
			sup := pv.Supersedes
			ref.Supersedes = &sup
		}
		out.Version = ref
	}
	if rep.PreRegistrationTime != nil {
		out.PreRegisteredAt = timePtr(*rep.PreRegistrationTime)
	}
	if rec := rep.SeedRecord; rec != nil && rec.FirstRequestAt != "" {
		first := rec.FirstRequestAt
		out.FirstSeedRequestAt = &first
	}
	if v23 != nil {
		out.PlanPrecedesSeed = PlanCheck{Status: "fail", Detail: s.redact(v23.Detail)}
		if v23.OK {
			out.PlanPrecedesSeed.Status = "pass"
		}
	}
	return out
}

// apiPlanChange converts a ledger plan change.
func apiPlanChange(c *drift.PlanChange) *PlanChange {
	if c == nil {
		return nil
	}
	return &PlanChange{From: c.From, To: c.To}
}

// runDrift lists the signatures of the ledger entry with this sequence number: those its run
// observed and those its events changed, sorted by signature.
func runDrift(l *drift.Ledger, seq int) []RunDrift {
	out := []RunDrift{}
	for _, e := range l.Entries {
		if e.Seq != seq {
			continue
		}
		by := map[string]*RunDrift{}
		for _, sig := range e.Observation.Signatures {
			by[sig] = &RunDrift{Signature: sig, Rule: e.Observation.Rules[sig], Seen: true}
		}
		for _, ev := range e.Events {
			d := by[ev.Signature]
			if d == nil {
				d = &RunDrift{Signature: ev.Signature, Rule: ev.Rule}
				by[ev.Signature] = d
			}
			d.Transition = &RunTransition{From: string(ev.From), To: string(ev.To)}
		}
		for _, d := range by {
			out = append(out, *d)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Signature < out[j].Signature })
		break
	}
	return out
}

func manifestSummary(m *evidence.Manifest) *ManifestSummary {
	ms := &ManifestSummary{Schema: m.Schema, RunID: m.RunID, Provider: m.Provider, EvidenceType: m.EvidenceType, Tenant: m.Tenant,
		Fixture: FixtureSummary{Name: m.Fixture.Name, Version: m.Fixture.Version}, Recipe: m.Recipe.Name, RuleSet: m.Versions.RuleSet,
		EngineVersion: m.Versions.Engine, CollectorVersion: m.Versions.Collector,
		CollectionStarted: m.CollectionStarted, CollectionEnded: m.CollectionEnded,
		Counts: CountsSummary{ExpectedItems: m.Counts.ExpectedItems, CollectedItems: m.Counts.CollectedItems,
			MatchedItems: m.Counts.MatchedItems, Requests: m.Counts.Requests, Captures: m.Counts.Captures},
		Verdict: string(m.Results.Verdict), Findings: len(m.Results.Findings), FindingsByRule: []RuleCount{},
		ResultHash: m.ResultHash, FingerprintSHA256: m.Fingerprint.SHA256, FingerprintComponents: fingerprintComponents(m), TSA: m.TSA, Wording: m.Wording}
	for rule, n := range m.Results.Stats.FindingsByRule {
		ms.FindingsByRule = append(ms.FindingsByRule, RuleCount{Rule: rule, Count: n})
	}
	sort.Slice(ms.FindingsByRule, func(i, j int) bool { return ms.FindingsByRule[i].Rule < ms.FindingsByRule[j].Rule })
	if sc := m.Results.SeedCheck; sc != nil {
		ms.SeedCheck = &SeedSummary{Method: sc.Method, Items: sc.Items, Verified: sc.Verified, Complete: sc.Complete(),
			Missing: issueKeys(sc.Missing), Mismatched: issueKeys(sc.Mismatched)}
	}
	if b := m.Configuration.Build; b != nil {
		bs := &BuildSummary{Path: b.Path, Module: b.Module.Path, Version: b.Module.Version, GoVersion: b.GoVersion,
			Settings: []BuildSetting{}, ExecutableSHA256: b.ExecutableSHA256, ExecutableNote: b.ExecutableNote, Dependencies: []BuildDependency{}}
		for _, x := range b.Settings {
			bs.Settings = append(bs.Settings, BuildSetting{Key: x.Key, Value: x.Value})
		}
		for _, d := range b.Dependencies {
			dep := BuildDependency{Path: d.Path, Version: d.Version}
			if d.Replace != nil {
				r := d.Replace.String()
				dep.Replace = &r
			}
			bs.Dependencies = append(bs.Dependencies, dep)
		}
		ms.Build = bs
	}
	if t := m.Configuration.TSAIdentity; t != nil {
		ms.TSAIdentity = &TSAIdentity{Name: t.Name, Subject: t.Subject, Issuer: t.Issuer, Serial: t.Serial, CertSHA256: t.CertSHA256, Policy: t.Policy}
	}
	if a := m.CriteriaAssessment; a != nil {
		cs := &CriteriaSummary{Version: a.Version, Outcome: a.Outcome, Criteria: len(a.Criteria), Met: a.Met, NotMet: a.NotMet,
			NotAssessed: a.NotAssessed, NotMetIDs: []string{}}
		for _, c := range a.Criteria {
			if c.Status == evidence.CriterionNotMet {
				cs.NotMetIDs = append(cs.NotMetIDs, c.ID)
			}
		}
		ms.CriteriaAssessment = cs
	}
	ms.DualPath = dualPathSummary(&m.Results)
	return ms
}

// dualPathSummary returns the per-path and cross-path outcome of a dual-path run, or nil for a
// single-path run. Findings are attributed by their path tag; cross-path findings have none.
func dualPathSummary(r *reconcile.Result) *DualPathSummary {
	if len(r.Paths) == 0 || r.CrossPath == nil {
		return nil
	}
	sigs := func(path string) []string {
		out := []string{}
		seen := map[string]bool{}
		for _, f := range r.Findings {
			if f.Path != path || f.Class == reconcile.Expected || seen[f.Signature()] {
				continue
			}
			seen[f.Signature()] = true
			out = append(out, f.Signature())
		}
		sort.Strings(out)
		return out
	}
	d := &DualPathSummary{Paths: []PathSummary{}}
	for _, p := range r.Paths {
		ps := PathSummary{Path: p.Path, Recipe: p.Recipe, Method: p.Method, Verdict: string(p.Verdict),
			ExpectedItems: p.Stats.ExpectedItems, CollectedItems: p.Stats.CollectedItems, MatchedItems: p.Stats.MatchedItems,
			FindingsByRule: []RuleCount{}, Signatures: sigs(p.Path)}
		for rule, n := range p.Stats.FindingsByRule {
			ps.FindingsByRule = append(ps.FindingsByRule, RuleCount{Rule: rule, Count: n})
			ps.Findings += n
		}
		sort.Slice(ps.FindingsByRule, func(i, j int) bool { return ps.FindingsByRule[i].Rule < ps.FindingsByRule[j].Rule })
		d.Paths = append(d.Paths, ps)
	}
	x := r.CrossPath
	d.CrossPath = CrossPathSummary{ItemsCompared: x.ItemsCompared, InBoth: x.InBoth, OnlyA: x.OnlyA, OnlyB: x.OnlyB,
		ChildrenCompared: x.ChildrenCompared, ValuesCompared: x.ValuesCompared, Disagreements: x.Disagreements,
		Verdict: string(x.Verdict), Signatures: sigs("")}
	return d
}

// issueKeys returns the sorted, unique item keys of seed issues.
func issueKeys(xs []reconcile.SeedIssue) []string {
	out := []string{}
	for _, x := range xs {
		if len(out) == 0 || out[len(out)-1] != x.Key {
			out = append(out, x.Key)
		}
	}
	return out
}

func (s *orgServer) handleReport(w http.ResponseWriter, r *http.Request) *Problem {
	d, runID, p := s.runReport(r)
	if p != nil {
		return p
	}
	html, err := report.RenderHTML(d)
	if err != nil {
		s.log.Error("rendering report", "run", runID, "err", err)
		return internalError()
	}
	h := w.Header()
	h.Set("Content-Type", mediaHTML)
	// The report uses inline <style> and style attributes and no scripts, images, fonts or forms.
	h.Set(headerContentSecurityPolicy, cspReport)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(html)
	return nil
}

func (s *orgServer) handleDriftEvents(w http.ResponseWriter, r *http.Request) *Problem {
	q, p := query(r, "stream", "limit", "cursor")
	if p != nil {
		return p
	}
	stream := q.Get("stream")
	pr, p := parsePage(q, listEvents, stream)
	if p != nil {
		return p
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return p
	}
	resp := DriftEventsResponse{Ledger: snap.state}
	resp.Events, resp.NextCursor, p = pageEvents(snap, pr, func(e DriftEvent) bool { return stream == "" || e.Stream == stream })
	if p != nil {
		return p
	}
	return writeJSONTagged(w, r, resp)
}

var issueStatuses = map[string]bool{"open": true, "all": true, "suspected": true, "confirmed": true, "flaky": true, "resolved": true}

func (s *orgServer) handleDriftIssues(w http.ResponseWriter, r *http.Request) *Problem {
	q, p := query(r, "stream", "status", "limit", "cursor")
	if p != nil {
		return p
	}
	status := q.Get("status")
	if status == "" {
		status = "open"
	}
	if !issueStatuses[status] {
		return badRequest("status must be one of open, all, suspected, confirmed, flaky, resolved")
	}
	stream := q.Get("stream")
	pr, p := parsePage(q, listIssues, stream, status)
	if p != nil {
		return p
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return p
	}
	resp := DriftIssuesResponse{Ledger: snap.state}
	resp.Issues, resp.NextCursor, p = pageIssues(snap, pr, func(i DriftIssue) bool {
		if stream != "" && i.Stream != stream {
			return false
		}
		return status == "all" || i.Status == status || (status == "open" && i.Status != "resolved")
	})
	if p != nil {
		return p
	}
	return writeJSONTagged(w, r, resp)
}

func (s *orgServer) handleGaps(w http.ResponseWriter, r *http.Request) *Problem {
	q, p := query(r, "stream", "limit", "cursor")
	if p != nil {
		return p
	}
	stream := q.Get("stream")
	pr, p := parsePage(q, listGaps, stream)
	if p != nil {
		return p
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return p
	}
	resp := GapsResponse{Ledger: snap.state}
	resp.Gaps, resp.NextCursor, p = pageGaps(snap, pr, func(g GapEntry) bool { return stream == "" || g.Stream == stream })
	if p != nil {
		return p
	}
	return writeJSONTagged(w, r, resp)
}
