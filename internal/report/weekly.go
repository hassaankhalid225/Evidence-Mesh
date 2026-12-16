package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

// Weekly Drift Report (PRD FR-ALR-04): for one ISO week, the state of every test stream known to
// the drift ledger: drift detected, under confirmation, pass, inconclusive or not tested. It is
// computed only from a verified ledger (replayed up to the end of the week) and, optionally,
// the change watcher's log, so anyone holding the same ledger recomputes the same report. The
// JSON names the ledger state it was computed from.

// WeeklySchema identifies the weekly report JSON format.
const WeeklySchema = "https://evidencemesh.io/schemas/weekly-drift-report/v1"

// WeeklyNote states what the weekly report is (wording rules, PRD).
const WeeklyNote = "Test results from repeated known-answer testing of evidence collection by EvidenceMesh, for the recipient's " +
	"own method validation or verification. A status describes what our tests observed in the week; it is not a statement " +
	"that any method or tool is fit for purpose, and not a statement about any provider's product quality."

// Weekly stream statuses, decided by fixed rules (see WeeklyStatusRules).
const (
	WeeklyDriftDetected     = "drift-detected"
	WeeklyUnderConfirmation = "under-confirmation"
	WeeklyPass              = "pass"
	WeeklyInconclusive      = "inconclusive"
	WeeklyNotTested         = "not-tested"
)

// WeeklyStatusRules documents the status rules, first match wins. It is printed in the report.
var WeeklyStatusRules = []string{
	WeeklyNotTested + ": the stream had no run in the week (scheduled slots without a run are listed).",
	WeeklyDriftDetected + ": at the end of the week a drift issue was confirmed or flaky, or an issue became confirmed or flaky during the week.",
	WeeklyUnderConfirmation + ": at the end of the week a drift issue was suspected (seen once, waiting for a confirmation run).",
	WeeklyInconclusive + ": every run in the week was inconclusive.",
	WeeklyPass + ": otherwise (runs completed, and no drift issue was open at the end of the week).",
}

// WeeklyRun is one run, as the ledger records it.
type WeeklyRun struct {
	RunID   string `json:"runId"`
	At      string `json:"at"`
	Verdict string `json:"verdict"`
}

// WeeklyIssue is a drift issue open at the end of the week.
type WeeklyIssue struct {
	Signature   string `json:"signature"`
	Rule        string `json:"rule"`
	Status      string `json:"status"`
	FirstSeen   string `json:"firstSeen"`
	ConfirmedIn string `json:"confirmedIn,omitempty"`
}

// WeeklyGap is a ledger gap whose first missed slot is in the week.
type WeeklyGap struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Slots  int    `json:"slots"`
	Reason string `json:"reason"`
}

// WeeklyStream is one stream's week.
type WeeklyStream struct {
	Stream     string         `json:"stream"`
	Provider   string         `json:"provider"`
	Status     string         `json:"status"`
	Runs       int            `json:"runs"`
	Verdicts   map[string]int `json:"verdicts"`
	LastRun    *WeeklyRun     `json:"lastRun"`
	GapSlots   int            `json:"gapSlots"`
	Gaps       []WeeklyGap    `json:"gaps"`
	Events     []drift.Event  `json:"events"`
	OpenIssues []WeeklyIssue  `json:"openIssues"`
}

// WeeklyChange is a provider change flagged as a drift candidate, dated in the week.
type WeeklyChange struct {
	ID        string   `json:"id"`
	Source    string   `json:"source"`
	Providers []string `json:"providers"`
	Title     string   `json:"title"`
	Link      string   `json:"link,omitempty"`
	Date      string   `json:"date"`
	Candidate []string `json:"candidate"`
}

// WeeklySummary counts streams by status.
type WeeklySummary struct {
	Streams           int `json:"streams"`
	DriftDetected     int `json:"driftDetected"`
	UnderConfirmation int `json:"underConfirmation"`
	Pass              int `json:"pass"`
	Inconclusive      int `json:"inconclusive"`
	NotTested         int `json:"notTested"`
}

// WeeklyLedgerState names the ledger the report was computed from.
type WeeklyLedgerState struct {
	Entries  int    `json:"entries"`
	HeadHash string `json:"headHash"`
}

// Weekly is the Weekly Drift Report.
type Weekly struct {
	Schema   string            `json:"schema"`
	Week     string            `json:"week"`
	From     string            `json:"from"`
	To       string            `json:"to"`
	Note     string            `json:"note"`
	Rules    []string          `json:"statusRules"`
	Ledger   WeeklyLedgerState `json:"ledger"`
	Summary  WeeklySummary     `json:"summary"`
	Streams  []WeeklyStream    `json:"streams"`
	Changes  []WeeklyChange    `json:"providerChanges"`
	Watching bool              `json:"changeWatcher"`
}

var isoWeekRE = regexp.MustCompile(`^(\d{4})-W(\d{2})$`)

// ParseISOWeek returns the Monday 00:00 UTC that starts ISO 8601 week "YYYY-Www".
func ParseISOWeek(s string) (time.Time, error) {
	m := isoWeekRE.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, fmt.Errorf("week %q: want YYYY-Www, e.g. 2026-W50", s)
	}
	year, _ := strconv.Atoi(m[1])
	week, _ := strconv.Atoi(m[2])
	jan4 := time.Date(year, time.January, 4, 0, 0, 0, 0, time.UTC)
	monday1 := jan4.AddDate(0, 0, -((int(jan4.Weekday()) + 6) % 7))
	start := monday1.AddDate(0, 0, 7*(week-1))
	if y, w := start.ISOWeek(); week < 1 || y != year || w != week {
		return time.Time{}, fmt.Errorf("week %q does not exist", s)
	}
	return start, nil
}

// ISOWeek formats the ISO week containing t.
func ISOWeek(t time.Time) string {
	y, w := t.UTC().ISOWeek()
	return fmt.Sprintf("%04d-W%02d", y, w)
}

// LastCompleteWeek is the ISO week before the one containing now.
func LastCompleteWeek(now time.Time) string { return ISOWeek(now.UTC().AddDate(0, 0, -7)) }

// WeeklyChangeInput is what BuildWeekly needs from a provider change entry (watch.Change); it
// keeps this package independent of the watcher.
type WeeklyChangeInput struct {
	ID, Source, Title, Link, Published, ObservedAt string
	Providers, Candidate                           []string
}

// BuildWeekly computes the report for week from a verified ledger. changes may be nil (no change
// watcher); when given, watching should be true.
func BuildWeekly(l *drift.Ledger, week string, changes []WeeklyChangeInput, watching bool) (*Weekly, error) {
	if l == nil {
		return nil, errors.New("report: no ledger")
	}
	from, err := ParseISOWeek(week)
	if err != nil {
		return nil, err
	}
	to := from.AddDate(0, 0, 7)
	w := &Weekly{Schema: WeeklySchema, Week: week, From: from.Format(time.RFC3339), To: to.Format(time.RFC3339),
		Note: WeeklyNote, Rules: WeeklyStatusRules, Streams: []WeeklyStream{}, Changes: []WeeklyChange{}, Watching: watching,
		Ledger: WeeklyLedgerState{Entries: len(l.Entries)}}
	if n := len(l.Entries); n > 0 {
		w.Ledger.HeadHash = l.Entries[n-1].Hash
	}
	policy := drift.DefaultPolicy
	if len(l.Entries) > 0 {
		policy = l.Entries[0].Policy // the policy the ledger was written under (checked on load)
	}
	tr, err := drift.NewTracker(policy)
	if err != nil {
		return nil, err
	}
	streams := map[string]*WeeklyStream{}
	get := func(id string) *WeeklyStream {
		s := streams[id]
		if s == nil {
			s = &WeeklyStream{Stream: id, Provider: providerOf(id), Verdicts: map[string]int{}, Gaps: []WeeklyGap{}, Events: []drift.Event{}, OpenIssues: []WeeklyIssue{}}
			streams[id] = s
		}
		return s
	}
	for _, e := range l.Entries {
		// A gap belongs to the week of its first missed slot, not to the time it was recorded
		// (the scheduler may notice it only after the week ended). The tracker ignores gaps.
		if g := e.Observation.Gap; g != nil {
			gf, err := time.Parse(time.RFC3339Nano, g.From)
			if err != nil {
				return nil, fmt.Errorf("report: ledger entry %d gap: %w", e.Seq, err)
			}
			if !gf.Before(from) && gf.Before(to) {
				s := get(e.Observation.Stream)
				s.Gaps = append(s.Gaps, WeeklyGap{From: g.From, To: g.To, Slots: g.Slots, Reason: g.Reason})
				s.GapSlots += g.Slots
			}
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, e.Observation.At)
		if err != nil {
			return nil, fmt.Errorf("report: ledger entry %d time: %w", e.Seq, err)
		}
		if !at.Before(to) {
			continue // after the week; per-stream order is monotonic, other streams unaffected
		}
		s := get(e.Observation.Stream)
		events := tr.Observe(e.Observation)
		if at.Before(from) {
			continue
		}
		s.Runs++
		s.Verdicts[string(e.Observation.Verdict)]++
		s.LastRun = &WeeklyRun{RunID: e.Observation.RunID, At: e.Observation.At, Verdict: string(e.Observation.Verdict)}
		s.Events = append(s.Events, events...)
	}
	for _, i := range tr.Open() {
		if s := streams[i.Stream]; s != nil {
			s.OpenIssues = append(s.OpenIssues, WeeklyIssue{Signature: i.Signature, Rule: i.Rule, Status: string(i.Status), FirstSeen: i.FirstSeen, ConfirmedIn: i.ConfirmedIn})
		}
	}
	ids := make([]string, 0, len(streams))
	for id := range streams {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	providers := map[string]bool{}
	for _, id := range ids {
		s := streams[id]
		s.Status = weeklyStatus(s)
		providers[s.Provider] = true
		w.Streams = append(w.Streams, *s)
		w.Summary.Streams++
		switch s.Status {
		case WeeklyDriftDetected:
			w.Summary.DriftDetected++
		case WeeklyUnderConfirmation:
			w.Summary.UnderConfirmation++
		case WeeklyPass:
			w.Summary.Pass++
		case WeeklyInconclusive:
			w.Summary.Inconclusive++
		case WeeklyNotTested:
			w.Summary.NotTested++
		}
	}
	for _, c := range changes {
		if len(c.Candidate) == 0 {
			continue
		}
		date := c.Published
		if date == "" {
			date = c.ObservedAt
		}
		t, err := time.Parse(time.RFC3339Nano, date)
		if err != nil || t.Before(from) || !t.Before(to) {
			continue
		}
		relevant := false
		for _, p := range c.Providers {
			relevant = relevant || providers[p]
		}
		if !relevant {
			continue
		}
		w.Changes = append(w.Changes, WeeklyChange{ID: c.ID, Source: c.Source, Providers: c.Providers, Title: c.Title, Link: c.Link,
			Date: t.UTC().Format(time.RFC3339), Candidate: c.Candidate})
	}
	sort.SliceStable(w.Changes, func(i, j int) bool {
		if w.Changes[i].Date != w.Changes[j].Date {
			return w.Changes[i].Date < w.Changes[j].Date
		}
		return w.Changes[i].ID < w.Changes[j].ID
	})
	return w, nil
}

func weeklyStatus(s *WeeklyStream) string {
	if s.Runs == 0 {
		return WeeklyNotTested
	}
	suspected := false
	for _, i := range s.OpenIssues {
		switch drift.Status(i.Status) {
		case drift.Confirmed, drift.Flaky:
			return WeeklyDriftDetected
		case drift.Suspected:
			suspected = true
		}
	}
	for _, e := range s.Events {
		if e.To == drift.Confirmed || e.To == drift.Flaky {
			return WeeklyDriftDetected
		}
	}
	if suspected {
		return WeeklyUnderConfirmation
	}
	if s.Verdicts[string(reconcile.Inconclusive)]+s.Verdicts[string(reconcile.SeedIncomplete)] == s.Runs {
		return WeeklyInconclusive
	}
	return WeeklyPass
}

func providerOf(stream string) string {
	p, _, _ := strings.Cut(stream, "/")
	return p
}

// WeeklyJSON is the canonical JSON of the report (indented, trailing newline). Like the HTML and
// the PDF, it refuses output that breaks the wording rules (FR-EVD-12): every string value is
// linted except bare URLs.
func WeeklyJSON(w *Weekly) ([]byte, error) {
	b, err := json.MarshalIndent(w, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := wording.Check("report: weekly report JSON", wording.LintJSON(b)); err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// RenderWeeklyHTML renders the report and refuses output that breaks the wording rules.
func RenderWeeklyHTML(w *Weekly) ([]byte, error) {
	t, err := template.New("weekly.html.tmpl").Funcs(template.FuncMap{
		"day":         utcDay,
		"statusLabel": weeklyStatusLabel,
		"join":        strings.Join,
	}).ParseFS(templates, "templates/weekly.html.tmpl", "templates/style.tmpl")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, w); err != nil {
		return nil, err
	}
	if v := LintHTML(buf.String()); len(v) > 0 {
		return nil, fmt.Errorf("report: forbidden wording in weekly report: %v", v)
	}
	return buf.Bytes(), nil
}

// weeklyStatusLabel is the display label of a weekly stream status.
func weeklyStatusLabel(s string) string {
	return map[string]string{WeeklyDriftDetected: "Drift detected", WeeklyUnderConfirmation: "Under confirmation",
		WeeklyPass: "Pass", WeeklyInconclusive: "Inconclusive", WeeklyNotTested: "Not tested"}[s]
}
