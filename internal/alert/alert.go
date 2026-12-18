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
	// KindWatch is an ops alert of the change watcher: a source started failing or recovered
	// (PRD FR-WAT-01). It comes from the watcher's source-event log, not the ledger.
	KindWatch = "watch-source"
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
	// Watch details a watch-source alert (added 2026-12-18, optional: see ALERTS.md §4.1).
	Watch *WatchAlert `json:"watch,omitempty"`
	// Link is the web app page of the alert's drift issue, run, gaps or source (PRD FR-ALR-02),
	// present only when the sender is configured with the web app's base URL (LinkBase; added
	// 2026-12-18, optional: see ALERTS.md §4.1). It is not part of the alert's identity.
	Link string `json:"link,omitempty"`
	Note string `json:"note"`

	sev Severity
}

// Level returns the alert's severity.
func (a Alert) Level() Severity { return a.sev }

// SeedAlert details a seed-incomplete alert.
type SeedAlert struct {
	RunID string `json:"runId"`
	// Items are the keys of the seeded items not proven present as planted, sorted.
	Items []string `json:"items"`
	// TenantInstability are those of Items the collection missed that were also absent on the
	// stability re-read after collection (PRD FR-SEED-05, tenant-instability-suspected), sorted.
	TenantInstability []string `json:"tenantInstability,omitempty"`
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
		if len(o.TenantInstability) > 0 {
			a.Seed.TenantInstability = append([]string{}, o.TenantInstability...)
		}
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
	if ev.StabilityVerified {
		s += "; the item was still present on a direct read by ID after collection (stability re-read), so the tenant held it"
	}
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
	s := fmt.Sprintf("run %s is SEED_INCOMPLETE: %d seeded item(s) not proven present as planted (%s); "+
		"no PASS/FAIL was given and drift state did not change; re-seed the fixture", o.RunID, len(keys), list)
	if n := len(o.TenantInstability); n > 0 {
		s += fmt.Sprintf("; %d of them the collection missed and a direct read after collection did not find either (%s), "+
			"so they are not confirmed as provider drift", n, reconcile.TenantInstabilitySuspected)
	}
	return s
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
	Sent     int // alerts that every destination accepted (or terminally refused, see Failed)
	Filtered int // alerts below the minimum severity
	Attempts int // delivery attempts to destinations (local sinks not counted)
	// Failed are the deliveries that became terminally failed in this dispatch: they are not
	// retried again and no longer hold back the cursor (see the delivery history).
	Failed []Delivery
}

// Dispatch sends the alerts of every ledger entry after the cursor to every sink, entry by entry,
// with one attempt per delivery and the delivery history kept in memory only. See
// Dispatcher.Dispatch.
func Dispatch(ctx context.Context, l *drift.Ledger, st *State, min Severity, sinks []Sink) (Result, error) {
	d := &Dispatcher{Min: min, Sinks: sinks, Policy: NoRetry}
	return d.Dispatch(ctx, l, st)
}

// localSink marks sinks that write locally (standard output, a file). They are not destinations:
// they get no retries, no delivery ID and no history, and their failure stops the dispatch.
type localSink interface{ local() }

// Dispatcher delivers alerts with bounded retries and records every attempt.
type Dispatcher struct {
	Min   Severity
	Sinks []Sink
	// Policy bounds retries; the zero value is NoRetry.
	Policy RetryPolicy
	// History records attempts (nil: in memory, for this Dispatcher only).
	History *History
	// Clock and Rand (jitter in [0, 1)) default to the wall clock and math/rand.
	Clock Clock
	Rand  func() float64
	// OnAttempt, when set, sees every recorded attempt (progress output).
	OnAttempt func(Attempt)
	// Links, when its Base is set, adds the web app deep link to every alert sent (FR-ALR-02).
	Links LinkBase
	// WatchEvents are the change watcher's source events, for Redeliver of a watch-source alert.
	WatchEvents []WatchEvent
}

func (d *Dispatcher) init() {
	if d.Policy.MaxAttempts < 1 {
		d.Policy.MaxAttempts = 1
	}
	if d.History == nil {
		d.History = NewHistory("")
	}
	if d.Clock == nil {
		d.Clock = RealClock
	}
	if d.Rand == nil {
		d.Rand = defaultRand
	}
}

// Dispatch sends the alerts of every ledger entry after the cursor, entry by entry, and advances
// st after each entry whose deliveries are all settled.
//
// Each alert goes to each destination whose route matches it, as one delivery
// (DeliveryKey). A delivery the history shows as delivered or failed is not sent again, so a
// destination that accepted an alert does not get it again because another destination was
// down. A failing delivery is retried within the dispatch per the RetryPolicy. If it is still
// failing it is "deferred": that destination is skipped for the rest of the dispatch, the other
// destinations still get the entry's alerts, and the dispatch stops after the entry, leaving the
// cursor on it so the next dispatch retries. A terminally failed delivery does not hold back the
// cursor; it is reported in Result.Failed. Once one delivery to a destination has failed for
// GiveUpAfter, that destination's further pending deliveries in the same dispatch get a single
// attempt each and fail terminally if it fails.
//
// Delivery is at least once: an alert accepted by a receiver whose acceptance was not recorded
// (a crash between the two) is sent again by the next dispatch, with the same alert ID and
// delivery ID.
func (d *Dispatcher) Dispatch(ctx context.Context, l *drift.Ledger, st *State) (Result, error) {
	if st.Next < 0 || st.Next > len(l.Entries) {
		return Result{}, ErrLedgerReplaced
	}
	if st.Next > 0 && l.Entries[st.Next-1].Hash != st.HeadHash {
		return Result{}, ErrLedgerReplaced
	}
	var units []outboxEntry
	for _, e := range l.Entries[st.Next:] {
		units = append(units, outboxEntry{seq: e.Seq, hash: e.Hash, what: "ledger entry", alerts: FromEntry(e)})
	}
	return d.dispatch(ctx, units, st)
}

// outboxEntry is one entry of an outbox (a ledger entry, or a source event of the change
// watcher) with the alerts it yields.
type outboxEntry struct {
	seq    int
	hash   string
	what   string // "ledger entry" or "source event", for messages
	alerts []Alert
}

// dispatch delivers the alerts of the entries in order, as Dispatch describes, and moves st past
// each entry whose deliveries are all settled.
func (d *Dispatcher) dispatch(ctx context.Context, pending []outboxEntry, st *State) (Result, error) {
	d.init()
	var res Result
	for i := range pending {
		for j := range pending[i].alerts {
			pending[i].alerts[j] = d.Links.Apply(pending[i].alerts[j])
		}
	}
	ids := map[string]bool{}
	for _, e := range pending {
		for _, a := range e.alerts {
			ids[a.ID] = true
		}
	}
	idx := map[string]Delivery{}
	if len(ids) > 0 {
		prior, _, err := d.History.Read(func(a Attempt) bool { return ids[a.AlertID] })
		if err != nil {
			return res, err
		}
		for _, s := range Summarize(prior) {
			idx[s.DeliveryID] = s
		}
	}
	down := map[string]bool{} // destinations still failing after their retries in this dispatch
	// expired: destinations that have been failing for GiveUpAfter. Their other pending
	// deliveries get one attempt each and fail terminally if it fails too, so a long outage does
	// not make every queued alert wait GiveUpAfter in turn.
	expired := map[string]bool{}
	once := RetryPolicy{MaxAttempts: 1, GiveUpAfter: time.Nanosecond}
	for _, e := range pending {
		var blocked error
		sent := 0
		for _, a := range e.alerts {
			if a.sev < d.Min {
				res.Filtered++
				continue
			}
			settled := true
			for _, s := range d.Sinks {
				if r, ok := s.(*Routed); ok && !r.Matches(a) {
					continue
				}
				if _, ok := s.(localSink); ok {
					if err := s.Send(ctx, a); err != nil {
						return res, fmt.Errorf("alert: %s: alert %s (%s %d): %w", s.Name(), a.ID, e.what, e.seq, err)
					}
					continue
				}
				name := s.Name()
				key := DeliveryKey(a.ID, name)
				prev, seen := idx[key]
				if seen && prev.State != StatePending {
					continue // delivered, or terminally failed
				}
				if down[name] {
					settled = false
					continue
				}
				now := d.Clock.Now()
				if nb, err := time.Parse(HistoryTimeFormat, prev.Last.NotBefore); seen && err == nil && now.Before(nb) {
					settled, down[name] = false, true
					blocked = fmt.Errorf("alert: %s: alert %s (%s %d): the receiver asked not to retry before %s (Retry-After)",
						name, a.ID, e.what, e.seq, prev.Last.NotBefore)
					continue
				}
				first := now
				if seen {
					if t, err := time.Parse(HistoryTimeFormat, prev.FirstAt); err == nil {
						first = t
					}
				}
				var p *Delivery
				if seen {
					p = &prev
				}
				pol := d.Policy
				if expired[name] {
					pol, first = once, time.Time{}
				}
				sum, err := d.deliver(ctx, pol, a, s, s, key, p, first, &res)
				idx[key] = sum
				switch sum.State {
				case StateDelivered:
					delete(expired, name)
				case StateFailed:
					res.Failed = append(res.Failed, sum)
					if g := d.Policy.GiveUpAfter; g > 0 && d.Clock.Now().Sub(first) >= g {
						expired[name] = true
					}
				default:
					settled, down[name] = false, true
					blocked = fmt.Errorf("alert: %s: alert %s (%s %d): %w", name, a.ID, e.what, e.seq, err)
				}
				if cerr := ctx.Err(); cerr != nil {
					return res, cerr
				}
			}
			if settled {
				sent++
			}
		}
		if blocked != nil {
			return res, blocked
		}
		res.Sent += sent
		st.Version, st.Next, st.HeadHash = 1, e.seq+1, e.hash
		res.Entries++
	}
	return res, nil
}

// deliver makes the attempts of one delivery within a dispatch and records each. via is the sink
// that sends; name gives the destination's name (they differ only for a redelivery through a
// route, which bypasses the route's filter). The error is the last attempt's.
func (d *Dispatcher) deliver(ctx context.Context, pol RetryPolicy, a Alert, named, via Sink, key string, prev *Delivery, first time.Time, res *Result) (Delivery, error) {
	sum := Delivery{DeliveryID: key, AlertID: a.ID, Kind: a.Kind, LedgerSeq: a.LedgerSeq, Destination: named.Name()}
	if prev != nil {
		sum = *prev
	}
	for i := 1; ; i++ {
		err := via.Send(WithDeliveryKey(ctx, key), a)
		res.Attempts++
		now := d.Clock.Now().UTC()
		at := Attempt{V: HistoryVersion, At: now.Format(HistoryTimeFormat), DeliveryID: key, AlertID: a.ID, Kind: a.Kind,
			LedgerSeq: a.LedgerSeq, Destination: sum.Destination, Attempt: sum.Attempts + 1}
		var wait time.Duration
		if err == nil {
			at.Outcome = OutcomeDelivered
		} else {
			class, status, retryable, ra := Classify(err)
			at.HTTPStatus, at.ErrorClass, at.Error = status, class, Redact(err.Error())
			raWait, hasRA := ParseRetryAfter(ra, now)
			switch {
			case ctx.Err() != nil:
				at.Outcome = OutcomeDeferred // stopped by the caller, not refused by the receiver
			case !retryable:
				at.Outcome = OutcomeFailed
			case pol.GiveUpAfter > 0 && now.Sub(first) >= pol.GiveUpAfter:
				at.Outcome = OutcomeFailed
				at.Error = Redact(fmt.Sprintf("gave up %s after the first attempt: %v", pol.GiveUpAfter, err))
			case hasRA && raWait > pol.MaxRetryAfter, hasRA && i >= pol.MaxAttempts:
				at.Outcome = OutcomeDeferred
				at.NotBefore = now.Add(raWait).Format(HistoryTimeFormat)
			case i >= pol.MaxAttempts:
				at.Outcome = OutcomeDeferred
			default:
				at.Outcome = OutcomeRetrying
				wait = max(pol.Backoff(i, d.Rand()), raWait)
				at.RetryInMs = wait.Milliseconds()
			}
		}
		if sum.Attempts == 0 {
			sum.FirstAt = at.At
		}
		sum.Attempts++
		sum.LastAt, sum.Last, sum.State = at.At, at, stateOf(at.Outcome)
		if herr := d.History.Append(at); herr != nil {
			return sum, herr
		}
		if d.OnAttempt != nil {
			d.OnAttempt(at)
		}
		if at.Outcome != OutcomeRetrying {
			return sum, err
		}
		if serr := d.Clock.Sleep(ctx, wait); serr != nil {
			return sum, serr
		}
	}
}

// Redeliver sends a terminally failed delivery again with a fresh retry budget, through the sink
// of the same name (a route's filter is bypassed: the alert matched it when it was first sent).
// The alert is recomputed from the ledger (or from WatchEvents), so it is byte-for-byte the alert
// first sent when the same LinkBase is configured. Delivery tests cannot be redelivered.
func (d *Dispatcher) Redeliver(ctx context.Context, l *drift.Ledger, deliveryID string) (Delivery, error) {
	d.init()
	prior, _, err := d.History.Read(func(a Attempt) bool { return a.DeliveryID == deliveryID })
	if err != nil {
		return Delivery{}, err
	}
	sums := Summarize(prior)
	if len(sums) == 0 {
		return Delivery{}, fmt.Errorf("alert: no delivery %s in the delivery history", deliveryID)
	}
	prev := sums[0]
	if prev.State != StateFailed {
		return prev, fmt.Errorf("alert: delivery %s is %s; only a failed delivery can be redelivered", deliveryID, prev.State)
	}
	var al *Alert
	var all []Alert
	if l != nil {
		for _, e := range l.Entries {
			all = append(all, FromEntry(e)...)
		}
	}
	for _, ev := range d.WatchEvents {
		all = append(all, FromWatchEvent(ev))
	}
	for _, a := range all {
		if a.ID == prev.AlertID {
			a := d.Links.Apply(a)
			al = &a
		}
	}
	if al == nil {
		return prev, fmt.Errorf("alert: alert %s of delivery %s is not in the ledger or the watcher's source-event log (delivery tests cannot be redelivered)", prev.AlertID, deliveryID)
	}
	for _, s := range d.Sinks {
		if s.Name() != prev.Destination {
			continue
		}
		via := s
		if r, ok := s.(*Routed); ok {
			via = r.Destination()
		}
		var res Result
		return d.deliver(ctx, d.Policy, *al, s, via, deliveryID, &prev, d.Clock.Now(), &res)
	}
	return prev, fmt.Errorf("alert: the destination %q of delivery %s is not configured", prev.Destination, deliveryID)
}

// SendTest makes one attempt to deliver a delivery-test alert to s (a route's filter bypassed)
// and records it: "delivered", or "failed" (a test is not retried).
func (d *Dispatcher) SendTest(ctx context.Context, a Alert, s Sink) error {
	d.init()
	a = d.Links.Apply(a)
	via := s
	if r, ok := s.(*Routed); ok {
		via = r.Destination()
	}
	once := RetryPolicy{MaxAttempts: 1, GiveUpAfter: time.Nanosecond} // one attempt, then terminal
	var res Result
	_, err := d.deliver(ctx, once, a, s, via, DeliveryKey(a.ID, s.Name()), nil, time.Time{}, &res)
	return err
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

func (TextSink) local() {}

// Send implements Sink. It refuses an alert whose text breaks the wording rules (Lint).
func (t TextSink) Send(_ context.Context, a Alert) error {
	if err := checkWording(a, ChannelText); err != nil {
		return err
	}
	_, err := io.WriteString(t.W, textLine(a))
	return err
}

// textLine is the TextSink's line for an alert.
func textLine(a Alert) string {
	ref := fmt.Sprintf("ledger entry %d", a.LedgerSeq)
	if a.Watch != nil {
		ref = fmt.Sprintf("source event %d", a.Watch.Seq)
	}
	if a.Link != "" {
		ref += ", " + a.Link
	}
	return fmt.Sprintf("ALERT %-6s %-5s %s  %s  [id %s, %s]\n", a.Severity, a.Kind, a.Stream, a.Summary, a.ID, ref)
}

// JSONLSink writes each alert as one canonical JSON line (for example to an append-only file).
type JSONLSink struct{ W io.Writer }

// Name implements Sink.
func (JSONLSink) Name() string { return "jsonl" }

func (JSONLSink) local() {}

// Send implements Sink. It refuses an alert whose text breaks the wording rules (Lint).
func (j JSONLSink) Send(_ context.Context, a Alert) error {
	if err := checkWording(a, ChannelJSON); err != nil {
		return err
	}
	b, err := canon.Marshal(a)
	if err != nil {
		return err
	}
	_, err = j.W.Write(append(b, '\n'))
	return err
}
