package drift

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// Entry is one append-only ledger record. Entries are hash-chained: Hash = SHA-256 of the
// canonical JSON of the entry with Hash empty, and PrevHash is the previous entry's Hash. Each
// observation also names the signed, RFC 3161 time-stamped manifest it came from, so history
// cannot be backfilled without the time-stamps showing it.
type Entry struct {
	Seq         int         `json:"seq"`
	PrevHash    string      `json:"prevHash"`
	Policy      Policy      `json:"policy"`
	Observation Observation `json:"observation"`
	Events      []Event     `json:"events"`
	Hash        string      `json:"hash"`
}

func (e Entry) computeHash() (string, error) {
	e.Hash = ""
	if e.Events == nil {
		e.Events = []Event{}
	}
	b, err := canon.Marshal(e)
	if err != nil {
		return "", err
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:]), nil
}

// Ledger is an in-memory ledger plus the tracker state derived from it.
type Ledger struct {
	Entries []Entry
	Tracker *Tracker
}

// NewLedger creates an empty ledger.
func NewLedger(p Policy) (*Ledger, error) {
	t, err := NewTracker(p)
	if err != nil {
		return nil, err
	}
	return &Ledger{Tracker: t}, nil
}

// ErrOutOfOrder is returned when an observation is older than the stream's latest one.
var ErrOutOfOrder = errors.New("drift: observation is older than the latest recorded run of its stream (backfilling is not allowed)")

// Append records an observation, applies it to the tracker and returns the new entry.
func (l *Ledger) Append(o Observation) (Entry, error) {
	at, err := time.Parse(time.RFC3339Nano, o.At)
	if err != nil {
		return Entry{}, fmt.Errorf("drift: observation time: %w", err)
	}
	if o.Gap != nil {
		if err := validGap(o); err != nil {
			return Entry{}, err
		}
	} else if o.RunID == "" {
		return Entry{}, errors.New("drift: observation has no run ID")
	}
	for k := len(l.Entries) - 1; k >= 0; k-- {
		prev := l.Entries[k].Observation
		if prev.Stream != o.Stream {
			continue
		}
		pt, _ := time.Parse(time.RFC3339Nano, prev.At)
		if at.Before(pt) {
			return Entry{}, ErrOutOfOrder
		}
		if o.Gap == nil && prev.RunID == o.RunID {
			return Entry{}, fmt.Errorf("drift: run %s already recorded", o.RunID)
		}
		break
	}
	if o.Gap == nil && o.Plan != nil {
		// The plan version chain (ADR-0026): a run's plan is its stream's previous plan, or the
		// next version that supersedes it. Replaying a ledger checks every link again, so a
		// supersedes link edited, dropped or pointing elsewhere is rejected.
		if o.Plan.Stream != o.Stream {
			return Entry{}, fmt.Errorf("drift: run %s: plan version names stream %q, the run is in %q", o.RunID, o.Plan.Stream, o.Stream)
		}
		if err := evidence.CheckPlanSuccession(l.lastPlan(o.Stream), o.Plan); err != nil {
			return Entry{}, fmt.Errorf("drift: run %s: %w", o.RunID, err)
		}
	}
	if o.Gap != nil {
		// A slot is recorded as missing at most once. Gaps need not arrive in slot order (a run
		// can fail for good after the next slot was already skipped), so check them all.
		for _, prev := range l.Gaps(o.Stream) {
			if overlaps(*o.Gap, prev) {
				return Entry{}, fmt.Errorf("drift: gap %s..%s overlaps the stream's gap %s..%s", o.Gap.From, o.Gap.To, prev.From, prev.To)
			}
		}
	}
	if o.Signatures == nil {
		o.Signatures = []string{}
	}
	if o.Rules == nil {
		o.Rules = map[string]string{}
	}
	e := Entry{Seq: len(l.Entries), Policy: l.Tracker.Policy, Observation: o}
	if n := len(l.Entries); n > 0 {
		e.PrevHash = l.Entries[n-1].Hash
	}
	e.Events = l.Tracker.Observe(o)
	if e.Events == nil {
		e.Events = []Event{}
	}
	if e.Hash, err = e.computeHash(); err != nil {
		return Entry{}, err
	}
	l.Entries = append(l.Entries, e)
	return e, nil
}

// lastPlan returns the plan version of the stream's latest run that records one, nil when none
// does.
func (l *Ledger) lastPlan(stream string) *evidence.PlanVersion {
	for k := len(l.Entries) - 1; k >= 0; k-- {
		o := l.Entries[k].Observation
		if o.Stream == stream && o.Gap == nil && o.Plan != nil {
			return o.Plan
		}
	}
	return nil
}

// LatestPlan returns the plan version of the stream's latest run that records one (ADR-0026),
// nil when none does: the previous plan a new run's pre-registration versions against.
func (l *Ledger) LatestPlan(stream string) *evidence.PlanVersion {
	if p := l.lastPlan(stream); p != nil {
		cp := *p
		return &cp
	}
	return nil
}

// PlanChanges returns, by sequence number, the runs whose plan version differs from that of the
// previous run of the same stream (gaps skipped; ADR-0026), including a change to or from a run
// with no plan version. A stream's first run is no change. This is what a period pack lists
// (bundle.Index.PlanChanges) and what the API shows on a run.
func (l *Ledger) PlanChanges() map[int]*PlanChange {
	out := map[int]*PlanChange{}
	last := map[string]*evidence.PlanVersion{}
	seen := map[string]bool{}
	for _, e := range l.Entries {
		o := e.Observation
		if o.Gap != nil {
			continue
		}
		if seen[o.Stream] {
			if c := ChangeOf(last[o.Stream], o.Plan); c != nil {
				out[e.Seq] = c
			}
		}
		seen[o.Stream], last[o.Stream] = true, o.Plan
	}
	return out
}

// ComparisonPlanChanges returns, by sequence number, the plan change the drift tracker treated
// each run as when it was recorded (Tracker.PlanChangeFor): only conclusive runs, compared with
// the stream's previous conclusive run. This is what a run's sealed drift record states
// (manifest.drift.planChanged) and what a period pack's P13 checks it against.
func (l *Ledger) ComparisonPlanChanges() map[int]*PlanChange {
	out := map[int]*PlanChange{}
	t := &Tracker{LastPlan: map[string]*evidence.PlanVersion{}}
	for _, e := range l.Entries {
		o := e.Observation
		if c := t.PlanChangeFor(o); c != nil {
			out[e.Seq] = c
		}
		if o.Gap == nil && o.Verdict.Conclusive() {
			t.LastPlan[o.Stream] = o.Plan
		}
	}
	return out
}

// Gaps returns the gaps recorded for a stream, in ledger order.
func (l *Ledger) Gaps(stream string) []Gap {
	var out []Gap
	for _, e := range l.Entries {
		if e.Observation.Stream == stream && e.Observation.Gap != nil {
			out = append(out, *e.Observation.Gap)
		}
	}
	return out
}

// overlaps reports whether two well-formed gaps share a slot time.
func overlaps(a, b Gap) bool {
	af, _ := time.Parse(time.RFC3339, a.From)
	at, _ := time.Parse(time.RFC3339, a.To)
	bf, _ := time.Parse(time.RFC3339, b.From)
	bt, _ := time.Parse(time.RFC3339, b.To)
	return !af.After(bt) && !bf.After(at)
}

// WriteJSONL writes the ledger as one canonical JSON entry per line.
func (l *Ledger) WriteJSONL(w io.Writer) error {
	for _, e := range l.Entries {
		b, err := canon.Marshal(e)
		if err != nil {
			return err
		}
		if _, err := w.Write(append(b, '\n')); err != nil {
			return err
		}
	}
	return nil
}

// ReadJSONL reads a ledger and verifies it completely: hash chain, sequence numbers, policy,
// and that replaying the observations reproduces exactly the recorded events.
func ReadJSONL(r io.Reader) (*Ledger, error) {
	l, err := readEntries(nil, r, 0)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return NewLedger(DefaultPolicy)
	}
	return l, nil
}

// readEntries verifies the ledger lines in r as the continuation of l and appends them to l; l nil
// means r starts the ledger (its first entry's policy creates it, and nil is returned for no
// entries). line is the number of lines before r, for messages. ReadJSONL is readEntries from
// nil, and the lines are checked one at a time in order, each only against the state the lines
// before it left. So for a prefix that ends with a newline, reading the prefix and then the rest
// into the same ledger is exactly ReadJSONL of the whole: LedgerFile's incremental verification
// relies on this. On an error l may hold some of r's entries and must be discarded.
func readEntries(l *Ledger, r io.Reader, line int) (*Ledger, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		line++
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(raw, &e); err != nil {
			return nil, fmt.Errorf("drift: ledger line %d: %w", line, err)
		}
		if l == nil {
			var err error
			if l, err = NewLedger(e.Policy); err != nil {
				return nil, err
			}
		}
		if e.Policy != l.Tracker.Policy {
			return nil, fmt.Errorf("drift: ledger line %d: policy changed mid-ledger", line)
		}
		// The entry as written must hash to its recorded Hash (detects edited events), and
		// replaying its observation must reproduce it exactly (detects edited observations,
		// removed or reordered entries, and events inconsistent with the policy).
		if h, err := e.computeHash(); err != nil || h != e.Hash {
			return nil, fmt.Errorf("drift: ledger line %d: entry content does not match its hash", line)
		}
		got, err := l.Append(e.Observation)
		if err != nil {
			return nil, fmt.Errorf("drift: ledger line %d: %w", line, err)
		}
		if got.Seq != e.Seq || got.PrevHash != e.PrevHash || got.Hash != e.Hash {
			return nil, fmt.Errorf("drift: ledger line %d: hash chain broken (entry altered, removed or reordered)", line)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return l, nil
}

// LoadFile reads a ledger file; a missing file is an empty ledger.
func LoadFile(path string, p Policy) (*Ledger, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return NewLedger(p)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return ReadJSONL(f)
}

// SaveFile writes the ledger atomically: a new temporary file in the same directory (a unique
// name, so concurrent writers never share one), synced, then renamed over path. Readers see the
// old or the new ledger, never a partial one. Writers that share a ledger use LedgerFile, which
// also serialises them.
func (l *Ledger) SaveFile(path string) error {
	var buf bytes.Buffer
	if err := l.WriteJSONL(&buf); err != nil {
		return err
	}
	return writeFileAtomic(path, buf.Bytes())
}

// writeFileAtomic writes the concatenation of parts to a new temporary file next to path (a
// unique name), syncs it and renames it over path.
func writeFileAtomic(path string, parts ...[]byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // no-op after a successful rename
	for _, p := range parts {
		if _, err := f.Write(p); err != nil {
			_ = f.Close()
			return err
		}
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
