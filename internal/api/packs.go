package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/limits"
)

// GET /api/v1/packs/preview: what a period Validation Evidence Pack for a period and a set of
// streams would contain (PRD UJ-4 step 3, F-WEB-04, FR-EVD-05/07; ADR-0012 slice 1). Read-only:
// the server builds and signs nothing. The run set comes from bundle.Select, the function that
// `emctl bundle` uses to write the pack's index and `emverify` uses to check it (P05, P06), applied
// to the ledger that verified on this request. There is deliberately no parameter that removes a
// run: the only ways to change the content are the period and the streams.

// Fixed texts of the preview. They are part of the response, so a client shows them verbatim.
const (
	PackCompletenessStatement = "Every run the ledger records for the selected streams inside the period is in the pack, " +
		"whatever its result: failing (FAIL), INCONCLUSIVE and flaky runs cannot be excluded (PRD FR-EVD-07). " +
		"The same holds for recorded gaps. emverify checks it (P05): a pack whose signed index leaves out a recorded " +
		"run or gap of its period and streams does not verify."
	PackNarrowingStatement = "The only way to change what is in the pack is to narrow the period or the streams. " +
		"The narrowing is recorded: the signed index states the period and the streams covered, and the pack ships " +
		"the whole ledger, so a reader can see every stream, run and gap the selection leaves out. With no streams " +
		"chosen, the pack covers every stream the ledger records up to the period end, including a stream with no " +
		"run in the period (shown with zero runs)."
	PackCommandsNote = "To build the pack yourself instead, run the commands on a machine that holds the publisher's signing key. " +
		"emctl bundle includes every run the ledger records for the period when the command runs: if more runs of " +
		"the period are recorded after this preview, they are included too. emctl bundle refuses an output directory " +
		"that exists, a period without runs, and a run whose pack is missing from the store."
	// noExclusion is added to the 400 answer for any parameter the preview does not know.
	noExclusion = "There is no parameter that excludes a run: every recorded run of the period and streams is in " +
		"the pack (FR-EVD-07). Narrow the period (from, to) or the streams instead; the narrowing is recorded in the pack."
)

// Placeholders of the commands: environment variables the operator sets on the machine that runs
// them, so the commands can be pasted into a POSIX shell as they are.
var packVariables = []PackVariable{
	{Name: "EM_STORE", Meaning: "The run store on the machine that holds the signing key: the store this server reads, or a copy of it. " +
		"Without --key, emctl bundle signs with <store>/keys/signing-key.pem."},
	{Name: "EM_PACK_DIR", Meaning: "A new directory for the period pack. It must not exist."},
	{Name: "EM_PUBLISHER_KEY", Meaning: "The publisher's root public key (PEM), obtained independently of the pack."},
	{Name: "EM_TSA_ROOT", Meaning: "The time-stamping authority's root certificate (PEM), obtained independently of the pack."},
}

// maxStreamsParamLen caps the preview's comma-separated stream list (several full stream names).
const maxStreamsParamLen = 8192

// PackPeriod is the period of a pack: both ends inclusive, as `emctl bundle --from --to` defines
// it, in UTC with whole seconds.
type PackPeriod struct {
	From         string `json:"from"`
	To           string `json:"to"`
	EndInclusive bool   `json:"endInclusive"` // always true
}

// PackSelection says which streams the pack covers and which the selection leaves out.
type PackSelection struct {
	// StreamsRequested is true when the request named streams (`--streams`); false means every
	// stream the ledger records up to the period end.
	StreamsRequested bool     `json:"streamsRequested"`
	Streams          []string `json:"streams"`
	// LeftOut are the streams the ledger records up to the period end that the pack does not cover.
	LeftOut []string `json:"leftOut"`
}

// PackPlan is the part of a run's signed manifest that names its pre-registered plan and versions.
type PackPlan struct {
	PlanPayloadSHA256 string         `json:"planPayloadSha256"`
	Fixture           FixtureSummary `json:"fixture"`
	Recipe            string         `json:"recipe"`
	RuleSet           string         `json:"ruleSet"`
	EngineVersion     string         `json:"engineVersion"`
	CollectorVersion  string         `json:"collectorVersion"`
}

// PackRun is one run the pack would contain, in ledger order.
type PackRun struct {
	RunID          string `json:"runId"`
	Seq            int    `json:"seq"`
	Stream         string `json:"stream"`
	At             string `json:"at"`
	Verdict        string `json:"verdict"`
	ManifestSHA256 string `json:"manifestSha256"`
	// Flaky is true when, right after this run was recorded, its stream had a drift issue in
	// status flaky (from the ledger's recorded transitions).
	Flaky bool      `json:"flaky"`
	Pack  PackState `json:"pack"`
	// ConfigurationFingerprint is the SHA-256 of the configuration fingerprint the ledger recorded
	// for the run; null for entries written before fingerprints existed.
	ConfigurationFingerprint *string `json:"configurationFingerprint"`
	// Plan is read from the run's manifest.json when its SHA-256 equals the hash the ledger
	// recorded; null otherwise (see pack).
	Plan *PackPlan `json:"plan"`
}

// PackStreamSummary counts the runs of one covered stream (the pack index's summary, plus flaky).
type PackStreamSummary struct {
	Stream       string  `json:"stream"`
	Runs         int     `json:"runs"`
	Pass         int     `json:"pass"`
	Warn         int     `json:"warn"`
	Fail         int     `json:"fail"`
	Inconclusive int     `json:"inconclusive"`
	Flaky        int     `json:"flaky"`
	FirstRun     *string `json:"firstRun"` // null when the stream has no run in the period
	LastRun      *string `json:"lastRun"`
	GapSlots     int     `json:"gapSlots"`
}

// PackPlanVersion is one distinct set of plan versions among the runs, with the runs that used it.
type PackPlanVersion struct {
	Fixture          FixtureSummary `json:"fixture"`
	Recipe           string         `json:"recipe"`
	RuleSet          string         `json:"ruleSet"`
	EngineVersion    string         `json:"engineVersion"`
	CollectorVersion string         `json:"collectorVersion"`
	Streams          []string       `json:"streams"`
	Runs             []string       `json:"runs"`
}

// PackConfiguration is one distinct configuration fingerprint among the runs.
type PackConfiguration struct {
	Recorded   bool              `json:"recorded"`   // false: runs whose ledger entry has no fingerprint
	SHA256     string            `json:"sha256"`     // "" when not recorded
	Components map[string]string `json:"components"` // {} when not recorded
	Runs       []string          `json:"runs"`
}

// LimitationsRegistry identifies this server's known-limitations registry (internal/limits).
type LimitationsRegistry struct {
	Version string `json:"version"`
	Hash    string `json:"hash"`
}

// PackCompleteness states what cannot be left out, with the totals that are included.
type PackCompleteness struct {
	RunsCanBeExcluded bool   `json:"runsCanBeExcluded"` // always false
	Statement         string `json:"statement"`
	Narrowing         string `json:"narrowing"`
	Runs              int    `json:"runs"`
	Pass              int    `json:"pass"`
	Warn              int    `json:"warn"`
	Fail              int    `json:"fail"`
	Inconclusive      int    `json:"inconclusive"`
	Flaky             int    `json:"flaky"`
	GapSlots          int    `json:"gapSlots"`
}

// PackVariable is a placeholder used in the commands.
type PackVariable struct {
	Name    string `json:"name"`
	Meaning string `json:"meaning"`
}

// PackCommands are the commands that build and check this pack.
type PackCommands struct {
	Bundle    string         `json:"bundle"`
	Verify    string         `json:"verify"`
	Variables []PackVariable `json:"variables"`
	Note      string         `json:"note"`
}

// PackPreview is GET /api/v1/packs/preview.
type PackPreview struct {
	Ledger         LedgerState         `json:"ledger"`
	Period         PackPeriod          `json:"period"`
	Selection      PackSelection       `json:"selection"`
	Completeness   PackCompleteness    `json:"completeness"`
	Runs           []PackRun           `json:"runs"`
	Summary        []PackStreamSummary `json:"summary"`
	Gaps           []GapEntry          `json:"gaps"`
	DriftEvents    []DriftEvent        `json:"driftEvents"`
	OpenIssues     []DriftIssue        `json:"openIssuesAtPeriodEnd"`
	PlanVersions   []PackPlanVersion   `json:"planVersions"`
	Configurations []PackConfiguration `json:"configurations"`
	Limitations    LimitationsRegistry `json:"limitationsRegistry"`
	// Blockers are reasons why `emctl bundle` would refuse this selection, or why the pack it
	// builds would fail emverify; empty when the server sees none.
	Blockers []string     `json:"blockers"`
	Commands PackCommands `json:"commands"`
	Wording  string       `json:"wording"`
}

// parsePeriodBound parses from or to: RFC 3339 in whole seconds (the pack index records its period
// to the second, so a fraction would make the index and the selection disagree).
func parsePeriodBound(v, name string) (time.Time, *Problem) {
	if v == "" {
		return time.Time{}, badRequest("from and to are required: the period's start and end, RFC 3339 date-times in whole seconds, " +
			"both inclusive, for example from=2026-12-01T00:00:00Z&to=2027-01-01T00:00:00Z")
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, badRequest(fmt.Sprintf("%s must be an RFC 3339 date-time such as 2026-12-01T00:00:00Z", name))
	}
	if t.Nanosecond() != 0 {
		return time.Time{}, badRequest(fmt.Sprintf("%s must be in whole seconds: a period pack records its period to the second", name))
	}
	return t.UTC(), nil
}

func (s *orgServer) handlePackPreview(w http.ResponseWriter, r *http.Request) *Problem {
	q, p := query(r, "from", "to", "streams")
	if p != nil {
		if strings.HasPrefix(p.Detail, "unknown query parameter") {
			p.Detail += ". " + noExclusion
		}
		return p
	}
	from, p := parsePeriodBound(q.Get("from"), "from")
	if p != nil {
		return p
	}
	to, p := parsePeriodBound(q.Get("to"), "to")
	if p != nil {
		return p
	}
	if !to.After(from) {
		return badRequest("to must be after from (both are inclusive)")
	}
	var streams []string
	if v, ok := q["streams"]; ok {
		seen := map[string]bool{}
		for _, st := range strings.Split(v[0], ",") {
			if st == "" || seen[st] {
				return badRequest("streams is a comma-separated list of distinct, non-empty stream names, as emctl bundle --streams takes it")
			}
			seen[st] = true
			streams = append(streams, st)
		}
		sort.Strings(streams)
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return p
	}
	sel, err := bundle.Select(snap.ledger, from, to, streams)
	if errors.Is(err, bundle.ErrUnknownStream) {
		return badRequest(strings.TrimPrefix(err.Error(), "bundle: ") + " (" + to.Format(time.RFC3339) + ")")
	}
	if err != nil {
		s.log.Error("selecting period pack runs", "err", err)
		return internalError()
	}
	all, err := bundle.Select(snap.ledger, from, to, nil)
	if err != nil {
		s.log.Error("selecting period pack streams", "err", err)
		return internalError()
	}
	release, p := s.acquire(r)
	if p != nil {
		return p
	}
	defer release()
	return writeJSONTagged(w, r, s.packPreview(snap, sel, all.Streams, streams != nil))
}

func (s *orgServer) packPreview(snap *snapshot, sel *bundle.Selection, allStreams []string, requested bool) PackPreview {
	out := PackPreview{Ledger: snap.state,
		Period:    PackPeriod{From: sel.From.Format(time.RFC3339), To: sel.To.Format(time.RFC3339), EndInclusive: true},
		Selection: PackSelection{StreamsRequested: requested, Streams: nonNilStrings(sel.Streams), LeftOut: []string{}},
		Runs:      []PackRun{}, Gaps: []GapEntry{}, DriftEvents: []DriftEvent{}, OpenIssues: []DriftIssue{},
		PlanVersions: []PackPlanVersion{}, Configurations: []PackConfiguration{}, Blockers: []string{}, Wording: bundle.Wording,
	}
	covered := map[string]bool{}
	for _, st := range sel.Streams {
		covered[st] = true
	}
	for _, st := range allStreams {
		if !covered[st] {
			out.Selection.LeftOut = append(out.Selection.LeftOut, st)
		}
	}
	flakyRuns := map[string]int{}
	plans := map[string]int{}   // plan versions key → index in out.PlanVersions
	configs := map[string]int{} // fingerprint SHA-256 ("" = not recorded) → index in out.Configurations
	for _, e := range sel.Entries {
		o := e.Observation
		if o.Gap != nil {
			g := o.Gap
			out.Gaps = append(out.Gaps, GapEntry{Seq: e.Seq, Stream: o.Stream, RecordedAt: o.At, From: g.From, To: g.To,
				Slots: g.Slots, Reason: g.Reason, Detail: g.Detail})
			continue
		}
		run := PackRun{RunID: o.RunID, Seq: e.Seq, Stream: o.Stream, At: o.At, Verdict: string(o.Verdict),
			ManifestSHA256: o.ManifestSHA256, Flaky: snap.flakyAfter[o.RunID]}
		if run.Flaky {
			flakyRuns[o.Stream]++
		}
		var m *evidence.Manifest
		run.Pack, m = s.readManifest(o.RunID, o.ManifestSHA256)
		switch {
		case !run.Pack.Present:
			out.Blockers = append(out.Blockers, fmt.Sprintf("The pack of run %s is not in the store: emctl bundle needs every run's pack and refuses to build without it.", o.RunID))
		case !run.Pack.MatchesLedger:
			out.Blockers = append(out.Blockers, fmt.Sprintf("The manifest.json of run %s does not match the hash the ledger recorded: a pack built now would fail emverify check P08.", o.RunID))
		}
		if m != nil {
			run.Plan = &PackPlan{PlanPayloadSHA256: m.PlanPayloadSHA256, Fixture: FixtureSummary{Name: m.Fixture.Name, Version: m.Fixture.Version},
				Recipe: m.Recipe.Name, RuleSet: m.Versions.RuleSet, EngineVersion: m.Versions.Engine, CollectorVersion: m.Versions.Collector}
			pv := PackPlanVersion{Fixture: run.Plan.Fixture, Recipe: run.Plan.Recipe, RuleSet: run.Plan.RuleSet,
				EngineVersion: run.Plan.EngineVersion, CollectorVersion: run.Plan.CollectorVersion}
			key := strings.Join([]string{pv.Fixture.Name, pv.Fixture.Version, pv.Recipe, pv.RuleSet, pv.EngineVersion, pv.CollectorVersion}, "\x00")
			i, ok := plans[key]
			if !ok {
				i = len(out.PlanVersions)
				plans[key] = i
				pv.Streams, pv.Runs = []string{}, []string{}
				out.PlanVersions = append(out.PlanVersions, pv)
			}
			addUnique(&out.PlanVersions[i].Streams, o.Stream)
			out.PlanVersions[i].Runs = append(out.PlanVersions[i].Runs, o.RunID)
		}
		side := configSide(o.RunID, o.Config)
		if side.Recorded {
			h := side.SHA256
			run.ConfigurationFingerprint = &h
		}
		i, ok := configs[side.SHA256]
		if !ok {
			i = len(out.Configurations)
			configs[side.SHA256] = i
			out.Configurations = append(out.Configurations, PackConfiguration{Recorded: side.Recorded, SHA256: side.SHA256,
				Components: side.Components, Runs: []string{}})
		}
		out.Configurations[i].Runs = append(out.Configurations[i].Runs, o.RunID)
		for _, ev := range e.Events {
			out.DriftEvents = append(out.DriftEvents, DriftEvent{Seq: e.Seq, Stream: ev.Stream, Signature: ev.Signature, Rule: ev.Rule,
				From: string(ev.From), To: string(ev.To), RunID: ev.RunID, At: ev.At, ConfigChanged: nonNilStrings(ev.ConfigChanged), PlanChanged: apiPlanChange(ev.PlanChanged)})
		}
		out.Runs = append(out.Runs, run)
	}
	c := PackCompleteness{RunsCanBeExcluded: false, Statement: PackCompletenessStatement, Narrowing: PackNarrowingStatement}
	for _, ss := range sel.Summary {
		ps := PackStreamSummary{Stream: ss.Stream, Runs: ss.Runs, Pass: ss.Pass, Warn: ss.Warn, Fail: ss.Fail,
			Inconclusive: ss.Inconclusive, Flaky: flakyRuns[ss.Stream], FirstRun: strPtr(ss.FirstRun), LastRun: strPtr(ss.LastRun), GapSlots: ss.GapSlots}
		out.Summary = append(out.Summary, ps)
		c.Runs += ps.Runs
		c.Pass += ps.Pass
		c.Warn += ps.Warn
		c.Fail += ps.Fail
		c.Inconclusive += ps.Inconclusive
		c.Flaky += ps.Flaky
		c.GapSlots += ps.GapSlots
	}
	if out.Summary == nil {
		out.Summary = []PackStreamSummary{}
	}
	out.Completeness = c
	for _, i := range sel.Open {
		out.OpenIssues = append(out.OpenIssues, DriftIssue{Stream: i.Stream, Signature: i.Signature, Rule: i.Rule, Status: string(i.Status),
			FirstSeen: i.FirstSeen, LastSeen: i.LastSeen, ConfirmedIn: i.ConfirmedIn, Consecutive: i.Consecutive, Window: append([]bool{}, i.Window...)})
	}
	if len(sel.Runs) == 0 {
		reason := "emctl bundle refuses this selection: there are no runs in the selected period and streams."
		if len(snap.ledger.Entries) == 0 {
			reason = "emctl bundle refuses this selection: the ledger is empty."
		}
		out.Blockers = append([]string{reason}, out.Blockers...)
	}
	if h, err := limits.Hash(); err == nil {
		out.Limitations = LimitationsRegistry{Version: limits.Version, Hash: h}
	} else {
		s.log.Error("hashing the limitations registry", "err", err)
		out.Limitations = LimitationsRegistry{Version: limits.Version}
	}
	out.Commands = packCommands(out.Period, sel.Streams, requested)
	return out
}

// readManifest reads a run's manifest.json and parses it only when its SHA-256 is the one the
// verified ledger recorded, so every value taken from it is pinned by the ledger. The pack itself
// is verified by emverify (P08) once the period pack is built.
func (s *orgServer) readManifest(runID, want string) (PackState, *evidence.Manifest) {
	dir := s.store.RunDir(runID)
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() || !runIDRE.MatchString(runID) {
		return PackState{}, nil
	}
	ps := PackState{Present: true}
	b, err := os.ReadFile(filepath.Join(dir, evidence.FileManifest))
	if err != nil {
		return ps, nil
	}
	sum := sha256.Sum256(b)
	ps.ManifestSHA256 = hex.EncodeToString(sum[:])
	ps.MatchesLedger = ps.ManifestSHA256 == want
	if !ps.MatchesLedger {
		return ps, nil
	}
	var m evidence.Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		s.log.Error("parsing a manifest that matches the ledger", "run", runID, "err", err)
		return ps, nil
	}
	return ps, &m
}

// safeShellRE matches arguments that need no quoting in a POSIX shell.
var safeShellRE = regexp.MustCompile(`^[A-Za-z0-9_./:,@%+=-]+$`)

// shellArg quotes s for a POSIX shell (single quotes; a ' inside becomes '\”).
func shellArg(s string) string {
	if safeShellRE.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func packCommands(p PackPeriod, streams []string, requested bool) PackCommands {
	b := []string{"emctl", "bundle", `--store "$EM_STORE"`, `--out "$EM_PACK_DIR"`, "--from", shellArg(p.From), "--to", shellArg(p.To)}
	if requested {
		b = append(b, "--streams", shellArg(strings.Join(streams, ",")))
	}
	return PackCommands{
		Bundle:    strings.Join(b, " "),
		Verify:    `emverify --key "$EM_PUBLISHER_KEY" --tsa-root "$EM_TSA_ROOT" "$EM_PACK_DIR"`,
		Variables: append([]PackVariable(nil), packVariables...),
		Note:      PackCommandsNote,
	}
}

func strPtr(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func addUnique(list *[]string, v string) {
	for _, x := range *list {
		if x == v {
			return
		}
	}
	*list = append(*list, v)
}

// flakyAfterRuns maps each run to whether its stream had a drift issue in status flaky right after
// the run was recorded. Statuses change only through recorded transitions, so replaying the
// entries' events in ledger order gives each stream's state after every entry.
func flakyAfterRuns(l *drift.Ledger) map[string]bool {
	status := map[string]map[string]drift.Status{}
	out := map[string]bool{}
	for _, e := range l.Entries {
		for _, ev := range e.Events {
			if status[ev.Stream] == nil {
				status[ev.Stream] = map[string]drift.Status{}
			}
			status[ev.Stream][ev.Signature] = ev.To
		}
		o := e.Observation
		if o.Gap != nil {
			continue
		}
		for _, st := range status[o.Stream] {
			if st == drift.Flaky {
				out[o.RunID] = true
				break
			}
		}
	}
	return out
}
