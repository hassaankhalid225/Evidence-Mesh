// Package alert turns drift-ledger entries into alerts and delivers them (PRD M4 "alerts").
//
// The ledger is the outbox. Every drift transition and every gap entry yields one alert whose ID
// is derived from the ledger entry's hash, so alerts can be recomputed from the ledger at any time
// and receivers can drop duplicates. Delivery is at least once: a cursor (State) records the next
// ledger entry to process and the hash of the last one processed, and it moves only after every
// sink accepted every alert of an entry. A ledger that no longer extends the cursor is refused,
// because that means the history the alerts were sent from was replaced.
//
// Alerts never decide anything: severity is a fixed mapping from the drift state machine's
// transitions and the gap reasons (ground rule 5).
package alert

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Schema identifies the alert payload format.
const Schema = "https://evidencemesh.io/schemas/alert/v1"

// Note is the fixed scope statement carried by every alert.
const Note = "Test results from EvidenceMesh known-answer testing of evidence collection. Drift detected means a " +
	"collection result differs from the seeded ground truth; it is not a statement about any case or about the " +
	"fitness of any tool for a particular purpose."

// Kinds of alert.
const (
	KindDrift = "drift"
	KindGap   = "gap"
	// KindSeed is a SEED_INCOMPLETE run: seed verification could not prove the seeded ground
	// truth intact, so the run gave no PASS/FAIL and changed no drift state (PRD FR-SEED-02).
	KindSeed = "seed-incomplete"
	// KindTest is a delivery test (emctl alerts --test). It comes from no ledger entry and
	// carries no test result.
	KindTest = "test"
)

// Severity orders alerts for filtering.
type Severity int

// Severities, lowest first.
const (
	Info Severity = iota
	Low
	Medium
	High
)

var severityNames = []string{"info", "low", "medium", "high"}

func (s Severity) String() string {
	if s < Info || s > High {
		return fmt.Sprintf("severity(%d)", int(s))
	}
	return severityNames[s]
}

// ParseSeverity parses info, low, medium or high.
func ParseSeverity(s string) (Severity, error) {
	for i, n := range severityNames {
		if s == n {
			return Severity(i), nil
		}
	}
	return Info, fmt.Errorf("alert: unknown severity %q (use info, low, medium or high)", s)
}

// Alert is one notification. Its JSON form (canonical, RFC 8785) is what webhooks receive.
type Alert struct {
	Schema    string       `json:"schema"`
	ID        string       `json:"id"`
	Kind      string       `json:"kind"`
	Severity  string       `json:"severity"`
	Stream    string       `json:"stream"`
	Summary   string       `json:"summary"`
	LedgerSeq int          `json:"ledgerSeq"`
	EntryHash string       `json:"entryHash"`
	At        string       `json:"at"` // the ledger entry's time
	Drift     *drift.Event `json:"drift,omitempty"`
	Gap       *drift.Gap   `json:"gap,omitempty"`
	Seed      *SeedAlert   `json:"seed,omitempty"`
	Note      string       `json:"note"`

	sev Severity
}

// Level returns the alert's severity.
func (a Alert) Level() Severity { return a.sev }

// SeedAlert details a seed-incomplete alert.
type SeedAlert struct {
	RunID string `json:"runId"`
	// Items are the keys of the seeded items not proven present as planted, sorted.
	Items []string `json:"items"`
}

// FromEntry returns the alerts of one ledger entry: one per drift transition, in the entry's
// order, one for a gap entry, and one for a SEED_INCOMPLETE run. Other runs without transitions
// yield none.
func FromEntry(e drift.Entry) []Alert {
	var out []Alert
	mk := func(i int, kind string, sev Severity, summary string) Alert {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", e.Hash, i)))
		return Alert{Schema: Schema, ID: hex.EncodeToString(sum[:16]), Kind: kind, Severity: sev.String(), sev: sev,
			Stream: e.Observation.Stream, Summary: summary, LedgerSeq: e.Seq, EntryHash: e.Hash, At: e.Observation.At, Note: Note}
	}
	if g := e.Observation.Gap; g != nil {
		a := mk(0, KindGap, gapSeverity(g.Reason), gapSummary(g))
		gc := *g
		a.Gap = &gc
		return append(out, a)
	}
	if o := e.Observation; o.Verdict == reconcile.SeedIncomplete {
		a := mk(len(e.Events), KindSeed, Medium, seedSummary(o))
		a.Seed = &SeedAlert{RunID: o.RunID, Items: append([]string{}, o.SeedIncomplete...)}
		out = append(out, a)
	}
	for i, ev := range e.Events {
		a := mk(i, KindDrift, driftSeverity(ev.To), driftSummary(ev))
		ec := ev
		ec.ConfigChanged = append([]string(nil), ev.ConfigChanged...)
		a.Drift = &ec
		out = append(out, a)
	}
	return out
}

// TestAlert returns a delivery-test alert for the time now. Its ID is derived from the time, so
// each test is a new alert for receivers that deduplicate by ID. LedgerSeq is -1: it comes from
// no ledger entry.
func TestAlert(now time.Time) Alert {
	at := now.UTC().Format(time.RFC3339Nano)
	sum := sha256.Sum256([]byte("test:" + at))
	return Alert{Schema: Schema, ID: hex.EncodeToString(sum[:16]), Kind: KindTest, Severity: Info.String(), sev: Info,
		Stream: "(delivery test)", LedgerSeq: -1, At: at, Note: Note,
		Summary: "Delivery test from EvidenceMesh: this message checks that alerts reach this destination. It carries no test result."}
}

func driftSeverity(to drift.Status) Severity {
	switch to {
	case drift.Confirmed:
		return High
	case drift.Flaky:
		return Medium
	case drift.Suspected:
		return Low
	}
	return Info // resolved
}

func driftSummary(ev drift.Event) string {
	var verb string
	switch ev.To {
	case drift.Suspected:
		verb = "drift detected (suspected)"
	case drift.Confirmed:
		verb = "drift confirmed"
	case drift.Flaky:
		verb = "drift is flaky (comes and goes)"
	case drift.Resolved:
		verb = "drift resolved"
	default:
		verb = "drift state " + string(ev.To)
	}
	s := fmt.Sprintf("%s: %s on %s in run %s", verb, ev.Rule, ev.Signature, ev.RunID)
	if len(ev.ConfigChanged) > 0 {
		s += "; our own configuration changed (" + strings.Join(ev.ConfigChanged, ", ") + "), check that first"
	} else {
		s += "; our configuration unchanged"
	}
	return s
}

func gapSeverity(reason string) Severity {
	if reason == drift.GapSkipped {
		return Low
	}
	return Medium
}

func seedSummary(o drift.Observation) string {
	keys := o.SeedIncomplete
	const show = 5
	list := strings.Join(keys[:min(len(keys), show)], ", ")
	if len(keys) > show {
		list += fmt.Sprintf(" and %d more", len(keys)-show)
	}
	return fmt.Sprintf("run %s is SEED_INCOMPLETE: %d seeded item(s) not proven present as planted (%s); "+
		"no PASS/FAIL was given and drift state did not change; re-seed the fixture", o.RunID, len(keys), list)
}

func gapSummary(g *drift.Gap) string {
	when := g.From
	if g.To != g.From {
		when += " to " + g.To
	}
	s := fmt.Sprintf("%d scheduled slot(s) without a run (%s): %s", g.Slots, g.Reason, when)
	if g.Detail != "" {
		s += "; " + g.Detail
	}
	return s
}

// Sink delivers alerts. Send must be safe to repeat with the same alert (at-least-once delivery).
type Sink interface {
	Name() string
	Send(ctx context.Context, a Alert) error
}

// State is the delivery cursor.
type State struct {
	Version int `json:"version"`
	// Next is the sequence number of the next ledger entry to process.
	Next int `json:"next"`
	// HeadHash is the hash of entry Next-1 (empty when Next is 0).
	HeadHash string `json:"headHash"`
}

// ErrLedgerReplaced is returned when the ledger does not extend the cursor.
var ErrLedgerReplaced = errors.New("alert: the ledger does not extend the alert cursor (entries were removed or rewritten)")

// Result summarises one Dispatch.
type Result struct {
	Entries  int // ledger entries processed
	Sent     int // alerts accepted by every sink
	Filtered int // alerts below the minimum severity
}

// Dispatch sends the alerts of every ledger entry after the cursor to every sink, entry by entry,
// and advances st after each entry. It stops at the first delivery error, leaving the cursor on
// the failed entry so the next Dispatch retries it (alerts of that entry already accepted by a
// sink are sent again: receivers deduplicate by ID).
func Dispatch(ctx context.Context, l *drift.Ledger, st *State, min Severity, sinks []Sink) (Result, error) {
	var res Result
	if st.Next < 0 || st.Next > len(l.Entries) {
		return res, ErrLedgerReplaced
	}
	if st.Next > 0 && l.Entries[st.Next-1].Hash != st.HeadHash {
		return res, ErrLedgerReplaced
	}
	for _, e := range l.Entries[st.Next:] {
		for _, a := range FromEntry(e) {
			if a.sev < min {
				res.Filtered++
				continue
			}
			for _, s := range sinks {
				if err := s.Send(ctx, a); err != nil {
					return res, fmt.Errorf("alert: %s: alert %s (ledger entry %d): %w", s.Name(), a.ID, e.Seq, err)
				}
			}
			res.Sent++
		}
		st.Version, st.Next, st.HeadHash = 1, e.Seq+1, e.Hash
		res.Entries++
	}
	return res, nil
}

// LoadState reads a cursor file; a missing file is a zero cursor.
func LoadState(path string) (*State, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- operator-chosen store
	if errors.Is(err, os.ErrNotExist) {
		return &State{Version: 1}, nil
	}
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil || st.Version != 1 || st.Next < 0 || (st.Next > 0) != (st.HeadHash != "") {
		return nil, fmt.Errorf("alert: %s is not a valid alert cursor", path)
	}
	return &st, nil
}

// SaveState writes the cursor atomically.
func SaveState(path string, st *State) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// TextSink writes one human-readable line per alert.
type TextSink struct{ W io.Writer }

// Name implements Sink.
func (TextSink) Name() string { return "text" }

// Send implements Sink.
func (t TextSink) Send(_ context.Context, a Alert) error {
	_, err := fmt.Fprintf(t.W, "ALERT %-6s %-5s %s  %s  [id %s, ledger entry %d]\n", a.Severity, a.Kind, a.Stream, a.Summary, a.ID, a.LedgerSeq)
	return err
}

// JSONLSink writes each alert as one canonical JSON line (for example to an append-only file).
type JSONLSink struct{ W io.Writer }

// Name implements Sink.
func (JSONLSink) Name() string { return "jsonl" }

// Send implements Sink.
func (j JSONLSink) Send(_ context.Context, a Alert) error {
	b, err := canon.Marshal(a)
	if err != nil {
		return err
	}
	_, err = j.W.Write(append(b, '\n'))
	return err
}
