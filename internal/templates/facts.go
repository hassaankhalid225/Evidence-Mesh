package templates

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// Inputs are the facts a template set is pre-filled with. Every value comes from verified input;
// nothing here is a judgement. The zero value gives templates with no pre-filled facts.
type Inputs struct {
	Runs    []RunFacts    `json:"runs,omitempty"`
	Period  *PeriodFacts  `json:"period,omitempty"`
	Issue   *IssueFacts   `json:"issue,omitempty"`
	Changes []ChangeFacts `json:"changes,omitempty"`
	Links   []LinkFacts   `json:"links,omitempty"`
}

// RunFacts describes one run evidence pack that verified.
type RunFacts struct {
	RunID             string   `json:"runId"`
	PlanID            string   `json:"planId"`
	Stream            string   `json:"stream"`
	Provider          string   `json:"provider"`
	EvidenceType      string   `json:"evidenceType"`
	Fixture           string   `json:"fixture"` // name@version
	Recipe            string   `json:"recipe"`
	RuleSet           string   `json:"ruleSet"`
	Verdict           string   `json:"verdict"`
	Findings          int      `json:"findings"` // findings not covered by a documented limitation
	FindingRules      []string `json:"findingRules,omitempty"`
	Limitations       []string `json:"limitations,omitempty"` // documented known limitations named in the plan
	PlanTime          string   `json:"planTime"`
	ManifestTime      string   `json:"manifestTime"`
	ManifestSHA256    string   `json:"manifestSha256"`
	FingerprintSHA256 string   `json:"fingerprintSha256"`
	TrustWarnings     []string `json:"trustWarnings,omitempty"` // verifier checks that passed with a caveat
}

// PeriodFacts describes one period pack that verified.
type PeriodFacts struct {
	BundleID      string   `json:"bundleId"`
	From          string   `json:"from"`
	To            string   `json:"to"`
	Streams       []string `json:"streams"`
	Runs          int      `json:"runs"`
	Pass          int      `json:"pass"`
	Warn          int      `json:"warn"`
	Fail          int      `json:"fail"`
	Inconclusive  int      `json:"inconclusive"`
	GapSlots      int      `json:"gapSlots"`
	DriftEvents   int      `json:"driftEvents"`
	OpenIssues    int      `json:"openIssues"`
	IndexSHA256   string   `json:"indexSha256"`
	LedgerHead    string   `json:"ledgerHead"`
	SealedAt      string   `json:"sealedAt"`
	TrustWarnings []string `json:"trustWarnings,omitempty"`
}

// IssueFacts describes one drift issue (stream + signature) and its recorded transitions.
type IssueFacts struct {
	Stream    string `json:"stream"`
	Signature string `json:"signature"`
	Rule      string `json:"rule"`
	RuleName  string `json:"ruleName"`
	Class     string `json:"class"`
	Severity  string `json:"severity"`
	Category  string `json:"category"`
	Status    string `json:"status"` // at the end of the source
	// Source names the verified record the facts come from.
	Source string       `json:"source"`
	Events []EventFacts `json:"events"`
	Runs   []RunFacts   `json:"runs,omitempty"` // the run packs of the events, when verified
}

// EventFacts is one recorded status transition.
type EventFacts struct {
	At             string   `json:"at"`
	From           string   `json:"from"`
	To             string   `json:"to"`
	RunID          string   `json:"runId"`
	ManifestSHA256 string   `json:"manifestSha256"`
	ConfigChanged  []string `json:"configChanged"`
}

// ChangeFacts is one entry of the change-watcher log.
type ChangeFacts struct {
	ID         string   `json:"id"`
	Source     string   `json:"source"`
	Providers  []string `json:"providers"`
	Kind       string   `json:"kind"`
	Title      string   `json:"title"`
	Link       string   `json:"link,omitempty"`
	Published  string   `json:"published,omitempty"`
	ObservedAt string   `json:"observedAt"`
	Candidate  []string `json:"candidate,omitempty"`
}

// LinkFacts is one recorded link between a change entry and the drift issue.
type LinkFacts struct {
	ChangeID       string `json:"changeId"`
	Type           string `json:"type"`
	Linker         string `json:"linker"`
	Rationale      string `json:"rationale"`
	At             string `json:"at"`
	FromSuggestion bool   `json:"fromSuggestion"`
}

// timeFmt formats verified time-stamps (UTC, seconds).
const timeFmt = "2006-01-02T15:04:05Z"

// ErrNotVerified is returned for a pack, ledger or change log that does not verify. Templates are
// pre-filled only from verified input.
var ErrNotVerified = errors.New("templates: the input does not verify; templates are pre-filled only from verified input")

func sha256File(path string) (string, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- operator-supplied pack path
	if err != nil {
		return "", err
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:]), nil
}

func warnings(cs []evidence.Check) []string {
	var out []string
	for _, c := range cs {
		if c.Warning {
			out = append(out, c.ID+` "`+c.Title+`"`) // the verifier's check title, quoted verbatim
		}
	}
	return out
}

// RunFromPack verifies a run evidence pack (evidence.Verify, checks V01–V22) and returns its
// facts. A pack that does not verify is refused.
func RunFromPack(dir string, opts evidence.VerifyOptions) (RunFacts, error) {
	rep := evidence.Verify(dir, opts)
	if !rep.OK || rep.Manifest == nil {
		return RunFacts{}, fmt.Errorf("%w: run pack %s:\n%s", ErrNotVerified, dir, rep.Text())
	}
	return runFacts(dir, rep)
}

func runFacts(dir string, rep *evidence.Report) (RunFacts, error) {
	m := rep.Manifest
	// plan.json is the readable copy of the signed plan payload (V15 checked they are equal).
	b, err := os.ReadFile(filepath.Join(dir, evidence.FilePlan)) // #nosec G304 -- operator-supplied pack path
	if err != nil {
		return RunFacts{}, err
	}
	var plan evidence.Plan
	if err := json.Unmarshal(b, &plan); err != nil {
		return RunFacts{}, fmt.Errorf("templates: %s: %w", evidence.FilePlan, err)
	}
	sum, err := sha256File(filepath.Join(dir, evidence.FileManifest))
	if err != nil {
		return RunFacts{}, err
	}
	f := RunFacts{
		RunID: m.RunID, PlanID: plan.PlanID, Stream: bundle.StreamOf(m), Provider: m.Provider, EvidenceType: m.EvidenceType,
		Fixture: m.Fixture.Name + "@" + m.Fixture.Version, Recipe: m.Recipe.Name, RuleSet: plan.RuleSet,
		Verdict: string(m.Results.Verdict), PlanTime: rep.PlanTime.UTC().Format(timeFmt),
		ManifestTime: rep.ManifestTime.UTC().Format(timeFmt), ManifestSHA256: sum,
		FingerprintSHA256: m.Fingerprint.SHA256, TrustWarnings: warnings(rep.Checks),
	}
	rules := map[string]bool{}
	for _, x := range m.Results.Findings {
		if x.Class == reconcile.Expected {
			continue
		}
		f.Findings++
		rules[x.Rule] = true
	}
	f.FindingRules = sortedKeys(rules)
	for _, l := range plan.Limitations {
		f.Limitations = append(f.Limitations, l.ID)
	}
	sort.Strings(f.Limitations)
	return f, nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// PeriodFromPack verifies a period pack (bundle.Verify, checks P01–P09 and P13, which include every run
// pack in it) and returns its facts and its verified index. A pack that does not verify is refused.
func PeriodFromPack(dir string, opts evidence.VerifyOptions) (PeriodFacts, *bundle.Index, error) {
	rep := bundle.Verify(dir, opts)
	if !rep.OK || rep.Index == nil {
		return PeriodFacts{}, nil, fmt.Errorf("%w: period pack %s:\n%s", ErrNotVerified, dir, rep.Text())
	}
	idx := rep.Index
	sum, err := sha256File(filepath.Join(dir, bundle.FileIndex))
	if err != nil {
		return PeriodFacts{}, nil, err
	}
	f := PeriodFacts{BundleID: idx.BundleID, From: idx.PeriodFrom, To: idx.PeriodTo, Streams: append([]string(nil), idx.Streams...),
		DriftEvents: len(idx.DriftEvents), OpenIssues: len(idx.OpenIssues), IndexSHA256: sum, LedgerHead: idx.Ledger.HeadHash,
		SealedAt: rep.Time.UTC().Format(timeFmt), TrustWarnings: warnings(rep.Checks)}
	sort.Strings(f.Streams)
	for _, s := range idx.Summary {
		f.Runs += s.Runs
		f.Pass += s.Pass
		f.Warn += s.Warn
		f.Fail += s.Fail
		f.Inconclusive += s.Inconclusive
		f.GapSlots += s.GapSlots
	}
	return f, idx, nil
}

// newIssue starts the facts of an issue from the rule catalogue.
func newIssue(stream, sig, source string) *IssueFacts {
	return &IssueFacts{Stream: stream, Signature: sig, Source: source}
}

func (i *IssueFacts) setRule(id string) {
	i.Rule = id
	for _, r := range reconcile.Rules() {
		if r.ID == id {
			i.RuleName, i.Class, i.Severity, i.Category = r.Name, string(r.Class), string(r.Severity), string(r.Category)
		}
	}
}

// IssueFromLedger collects the recorded transitions of one drift issue from a verified ledger
// (drift.LoadFile verifies the hash chain and replays every entry).
func IssueFromLedger(l *drift.Ledger, source, stream, sig string) (*IssueFacts, error) {
	is := newIssue(stream, sig, source)
	for _, e := range l.Entries {
		for _, ev := range e.Events {
			if ev.Stream != stream || ev.Signature != sig {
				continue
			}
			sum := ""
			if e.Observation.RunID == ev.RunID {
				sum = e.Observation.ManifestSHA256
			}
			is.Events = append(is.Events, eventFacts(ev, sum))
			is.setRule(ev.Rule)
		}
	}
	if len(is.Events) == 0 {
		return nil, fmt.Errorf("templates: no drift events for stream %q and signature %q in %s", stream, sig, source)
	}
	is.Status = is.Events[len(is.Events)-1].To
	if iss := l.Tracker.Issues[stream]; iss != nil && iss[sig] != nil {
		is.Status = string(iss[sig].Status)
	}
	return is, nil
}

// IssueFromStore loads and verifies a run store's ledger, collects the issue's transitions and
// verifies the run pack of every run that recorded one. Any pack that does not verify is refused.
func IssueFromStore(root, stream, sig string, opts evidence.VerifyOptions) (*IssueFacts, error) {
	st := bundle.Store{Root: root}
	l, err := drift.LoadFile(st.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		return nil, fmt.Errorf("%w: ledger: %w", ErrNotVerified, err)
	}
	is, err := IssueFromLedger(l, ledgerSource(l), stream, sig)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, ev := range is.Events {
		if seen[ev.RunID] {
			continue
		}
		seen[ev.RunID] = true
		rf, err := RunFromPack(st.RunDir(ev.RunID), opts)
		if err != nil {
			return nil, err
		}
		if ev.ManifestSHA256 != "" && rf.ManifestSHA256 != ev.ManifestSHA256 {
			return nil, fmt.Errorf("%w: run pack %s does not match its ledger entry (manifest SHA-256)", ErrNotVerified, ev.RunID)
		}
		is.Runs = append(is.Runs, rf)
	}
	return is, nil
}

// IssueFromLedgerFile loads and verifies a ledger file and collects the issue's transitions.
func IssueFromLedgerFile(path, stream, sig string) (*IssueFacts, error) {
	l, err := drift.LoadFile(path, drift.DefaultPolicy)
	if err != nil {
		return nil, fmt.Errorf("%w: ledger: %w", ErrNotVerified, err)
	}
	return IssueFromLedger(l, ledgerSource(l), stream, sig)
}

func ledgerSource(l *drift.Ledger) string {
	head := ""
	if n := len(l.Entries); n > 0 {
		head = l.Entries[n-1].Hash
	}
	return fmt.Sprintf("drift ledger, %d entries, head hash %s (hash chain and replay verified)", len(l.Entries), head)
}

// IssueFromPeriod collects the issue's transitions from a verified period pack index. The run
// packs inside the period pack were verified with it (P08).
func IssueFromPeriod(idx *bundle.Index, stream, sig string) (*IssueFacts, error) {
	is := newIssue(stream, sig, fmt.Sprintf("period pack %s, %s to %s (verified)", idx.BundleID, idx.PeriodFrom, idx.PeriodTo))
	sums := map[string]string{}
	for _, r := range idx.Runs {
		sums[r.RunID] = r.ManifestSHA256
	}
	for _, ev := range idx.DriftEvents {
		if ev.Stream == stream && ev.Signature == sig {
			is.Events = append(is.Events, eventFacts(ev, sums[ev.RunID]))
			is.setRule(ev.Rule)
		}
	}
	if len(is.Events) == 0 {
		return nil, fmt.Errorf("templates: no drift events for stream %q and signature %q in period pack %s", stream, sig, idx.BundleID)
	}
	is.Status = is.Events[len(is.Events)-1].To
	for _, o := range idx.OpenIssues {
		if o.Stream == stream && o.Signature == sig {
			is.Status = string(o.Status)
		}
	}
	return is, nil
}

func eventFacts(ev drift.Event, manifestSHA string) EventFacts {
	return EventFacts{At: ev.At, From: statusName(ev.From), To: statusName(ev.To), RunID: ev.RunID, ManifestSHA256: manifestSHA,
		ConfigChanged: append([]string{}, ev.ConfigChanged...)}
}

func statusName(s drift.Status) string {
	if s == drift.None {
		return "none"
	}
	return string(s)
}

// FromWatch reads the verified change log and link log of a watch directory. It returns the
// change entries named in ids plus those linked to the issue (when issue is not nil), and the
// issue's recorded links. An unknown change ID is refused.
func FromWatch(dir string, ids []string, issue *IssueFacts) ([]ChangeFacts, []LinkFacts, error) {
	changes, err := watch.LoadChanges(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: change log: %w", ErrNotVerified, err)
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[strings.TrimSpace(id)] = true
	}
	var links []LinkFacts
	if issue != nil {
		ls, err := watch.LoadLinks(dir)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: link log: %w", ErrNotVerified, err)
		}
		for _, l := range ls {
			if l.Stream == issue.Stream && l.Signature == issue.Signature {
				links = append(links, LinkFacts{ChangeID: l.ChangeID, Type: l.Type, Linker: l.Linker, Rationale: l.Rationale, At: l.At, FromSuggestion: l.FromSuggestion})
				want[l.ChangeID] = true
			}
		}
	}
	sort.SliceStable(links, func(i, j int) bool {
		if links[i].At != links[j].At {
			return links[i].At < links[j].At
		}
		return links[i].ChangeID < links[j].ChangeID
	})
	var out []ChangeFacts
	found := map[string]bool{}
	for _, c := range changes {
		if want[c.ID] && !found[c.ID] {
			found[c.ID] = true
			out = append(out, ChangeFacts{ID: c.ID, Source: c.Source, Providers: append([]string(nil), c.Providers...), Kind: c.Kind,
				Title: c.Title, Link: c.Link, Published: c.Published, ObservedAt: c.ObservedAt, Candidate: append([]string(nil), c.Candidate...)})
		}
	}
	for _, id := range sortedKeys(want) {
		if !found[id] {
			return nil, nil, fmt.Errorf("templates: no change entry %q in %s", id, watch.ChangeLogPath(dir))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, links, nil
}
