package watch

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// Source failure episodes (PRD FR-WAT-01: "source fetch failures alert ops").
//
// When a source that was healthy (or never polled) fails, one "failing" event is appended to the
// hash-chained source-event log; when it next succeeds, one "recovered" event. Retries in between
// add nothing, so an outage is one alert, not one per poll. The log is the outbox of these ops
// alerts in the way the drift ledger is the outbox of drift alerts: `emctl alerts` (and
// `emctl schedule --watch-sources` with alerts on) turns each event into one alert with an ID
// derived from the event's hash, and delivers it through the configured sinks with the same
// cursor, retry and delivery-history rules (docs/architecture/ALERTS.md).
//
// Whether a source is failing is read from the log itself (the source's last event), so a crash
// between appending the event and saving the source state never records an episode twice.

// Source event states.
const (
	SourceFailing   = "failing"
	SourceRecovered = "recovered"
)

// maxSourceError caps the error text kept in a source event.
const maxSourceError = 300

// SourceEvent is the start or the end of a source failure episode.
type SourceEvent struct {
	Source    string   `json:"source"`
	Providers []string `json:"providers"`
	// URL is the public documentation URL polled (sources carry no credentials, see checkURL).
	URL   string `json:"url"`
	State string `json:"state"` // failing | recovered
	At    string `json:"at"`    // the poll that started or ended the episode
	// FailingSince is when the episode started (equal to At for a failing event).
	FailingSince string `json:"failingSince"`
	// Error is the first error of the episode (failing events), control characters removed.
	Error string `json:"error,omitempty"`
	// Failures is the number of failed polls in the episode (recovered events).
	Failures int `json:"failures,omitempty"`
}

// SourceEventRecord is a source event with its position and hash in the log.
type SourceEventRecord struct {
	Seq   int
	Hash  string
	Event SourceEvent
}

// SourceEventLogPath is the source-event log inside a watch directory.
func SourceEventLogPath(dir string) string { return filepath.Join(dir, "source-events.jsonl") }

// LoadSourceEvents reads and verifies the source-event log (a missing log is empty).
func LoadSourceEvents(dir string) ([]SourceEventRecord, error) {
	c, err := LoadChain(SourceEventLogPath(dir))
	if err != nil {
		return nil, err
	}
	out := make([]SourceEventRecord, 0, len(c.Records))
	for _, r := range c.Records {
		var e SourceEvent
		if err := json.Unmarshal(r.Body, &e); err != nil {
			return nil, fmt.Errorf("watch: source event %d: %w", r.Seq, err)
		}
		out = append(out, SourceEventRecord{Seq: r.Seq, Hash: r.Hash, Event: e})
	}
	return out, nil
}

// lastSourceEvent returns the newest event of a source in the log, if any.
func lastSourceEvent(c *Chain, source string) (SourceEvent, bool) {
	for i := len(c.Records) - 1; i >= 0; i-- {
		var e SourceEvent
		if err := json.Unmarshal(c.Records[i].Body, &e); err == nil && e.Source == source {
			return e, true
		}
	}
	return SourceEvent{}, false
}

// recordEpisode appends a failing event when a source fails and its last event is not failing,
// and a recovered event when it succeeds and its last event is failing. failures is the number
// of failed polls so far in the episode.
func recordEpisode(c *Chain, dir string, s Source, now time.Time, pollErr string, failures int) error {
	last, ok := lastSourceEvent(c, s.ID)
	failing := ok && last.State == SourceFailing
	var ev SourceEvent
	switch {
	case pollErr != "" && !failing:
		ev = SourceEvent{Source: s.ID, Providers: s.Providers, URL: s.URL, State: SourceFailing, At: stamp(now),
			FailingSince: stamp(now), Error: cleanError(pollErr)}
	case pollErr == "" && failing:
		ev = SourceEvent{Source: s.ID, Providers: s.Providers, URL: s.URL, State: SourceRecovered, At: stamp(now),
			FailingSince: last.FailingSince, Failures: failures}
	default:
		return nil
	}
	if ev.Providers == nil {
		ev.Providers = []string{}
	}
	if _, err := c.Append(ev); err != nil {
		return err
	}
	return c.Save(SourceEventLogPath(dir))
}

// cleanError removes control characters and caps the length, so an error text (which may quote
// a server's answer) cannot break a log line or an alert.
func cleanError(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > maxSourceError {
		s = string(r[:maxSourceError-1]) + "…"
	}
	return s
}
