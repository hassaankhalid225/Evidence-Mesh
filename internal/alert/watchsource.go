package alert

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Ops alerts of the change watcher (PRD FR-WAT-01: "source fetch failures alert ops").
//
// The watcher records the start ("failing") and the end ("recovered") of each source failure
// episode once in its hash-chained source-event log (internal/watch). That log is the outbox of
// these alerts, as the drift ledger is the outbox of drift alerts: each event yields one alert
// whose ID is derived from the event's hash, delivered with the same cursor, retry and history
// rules by DispatchWatch. So a source that fails on every poll for a week raises one alert, and
// one more when it works again.

// WatchEvent is one record of the watcher's source-event log (watch.SourceEventRecord), passed
// as plain fields so this package stays independent of the watcher.
type WatchEvent struct {
	Seq          int
	Hash         string
	Source       string
	Providers    []string
	URL          string
	State        string // failing | recovered
	At           string
	FailingSince string
	Error        string
	Failures     int
}

// Watch event states (watch.SourceFailing, watch.SourceRecovered).
const (
	WatchFailing   = "failing"
	WatchRecovered = "recovered"
)

// WatchStream is the stream field of watch-source alerts: they belong to no test stream.
const WatchStream = "(change watcher)"

// WatchAlert details a watch-source alert.
type WatchAlert struct {
	Seq          int      `json:"seq"` // the source event's position in the log
	Source       string   `json:"source"`
	Providers    []string `json:"providers"`
	URL          string   `json:"url"` // the public documentation URL polled
	State        string   `json:"state"`
	FailingSince string   `json:"failingSince"`
	Error        string   `json:"error,omitempty"` // verbatim (redacted) first error of the episode
	Failures     int      `json:"failures,omitempty"`
}

// FromWatchEvent returns the alert of one source event: medium severity when a source starts
// failing, info when it recovers.
func FromWatchEvent(e WatchEvent) Alert {
	sum := sha256.Sum256([]byte(fmt.Sprintf("watch:%s:0", e.Hash)))
	sev, summary := Medium, ""
	switch e.State {
	case WatchRecovered:
		sev = Info
		summary = fmt.Sprintf("change watcher source %s recovered after %d failed poll(s) since %s; provider changes it publishes are recorded again",
			e.Source, e.Failures, e.FailingSince)
	default:
		summary = fmt.Sprintf("change watcher source %s is failing since %s: %s; provider changes it publishes are not recorded until it recovers "+
			"(test collection is not affected)", e.Source, e.FailingSince, e.Error)
	}
	providers := append([]string{}, e.Providers...)
	return Alert{Schema: Schema, ID: hex.EncodeToString(sum[:16]), Kind: KindWatch, Severity: sev.String(), sev: sev,
		Stream: WatchStream, Summary: summary, LedgerSeq: -1, EntryHash: e.Hash, At: e.At, Note: Note,
		Watch: &WatchAlert{Seq: e.Seq, Source: e.Source, Providers: providers, URL: e.URL, State: e.State,
			FailingSince: e.FailingSince, Error: e.Error, Failures: e.Failures}}
}

// ErrSourceEventsReplaced is returned when the source-event log does not extend the cursor.
var ErrSourceEventsReplaced = errors.New("alert: the change watcher's source-event log does not extend the alert cursor (events were removed or rewritten)")

// DispatchWatch delivers the alerts of the source events after the cursor st, exactly as
// Dispatch does for ledger entries (same sinks, minimum severity, routes, retries and delivery
// history); st is a separate cursor over the source-event log.
func (d *Dispatcher) DispatchWatch(ctx context.Context, events []WatchEvent, st *State) (Result, error) {
	if st.Next < 0 || st.Next > len(events) {
		return Result{}, ErrSourceEventsReplaced
	}
	if st.Next > 0 && events[st.Next-1].Hash != st.HeadHash {
		return Result{}, ErrSourceEventsReplaced
	}
	for i, e := range events {
		if e.Seq != i {
			return Result{}, ErrSourceEventsReplaced
		}
	}
	var units []outboxEntry
	for _, e := range events[st.Next:] {
		units = append(units, outboxEntry{seq: e.Seq, hash: e.Hash, what: "source event", alerts: []Alert{FromWatchEvent(e)}})
	}
	return d.dispatch(ctx, units, st)
}

// watchFacts are the facts of a watch-source alert for chat and email.
func watchFacts(w *WatchAlert) [][2]string {
	out := [][2]string{{"Source", w.Source}, {"State", w.State}, {"Providers", strings.Join(w.Providers, ", ")},
		{"Failing since", w.FailingSince}, {"Source URL", clip(w.URL)}}
	if w.Error != "" {
		out = append(out, [2]string{"Error", clip(w.Error)})
	}
	if w.Failures > 0 {
		out = append(out, [2]string{"Failed polls", fmt.Sprint(w.Failures)})
	}
	return out
}
