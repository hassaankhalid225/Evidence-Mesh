package alert

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"
)

// The delivery history: one JSON line per delivery attempt, appended to
// <store>/alerts.deliveries.jsonl. It is the record that FR-ALR-03's "delivery history visible"
// asks for, and the dispatcher reads it back to know which destinations already accepted an
// alert, how often a delivery was tried and when it was first tried.
//
// It records the attempt time, the alert, the destination's name (host only, never a URL path or
// query), the outcome, the HTTP status and an error class with a redacted error text. It never
// holds a webhook URL, a secret, a signature or the payload. It is operational data, not
// evidence: it is not signed or hash-chained.

// FileHistory is the delivery history's file name inside a run store.
const FileHistory = "alerts.deliveries.jsonl"

// HistoryTimeFormat is the fixed-width UTC time format of Attempt.At and NotBefore, so the text
// sorts in time order.
const HistoryTimeFormat = "2006-01-02T15:04:05.000Z"

// HistoryVersion is the version of an Attempt line.
const HistoryVersion = 1

// Attempt outcomes.
const (
	OutcomeDelivered = "delivered" // the destination accepted the alert
	OutcomeRetrying  = "retrying"  // failed; retried in this dispatch after RetryInMs
	OutcomeDeferred  = "deferred"  // failed; retried by a later dispatch (not before NotBefore, if set)
	OutcomeFailed    = "failed"    // terminal: not retried again (dead letter)
)

// Delivery states (the outcome of a delivery's last attempt).
const (
	StateDelivered = "delivered"
	StatePending   = "pending"
	StateFailed    = "failed"
)

// Attempt is one line of the delivery history.
type Attempt struct {
	V           int    `json:"v"`
	At          string `json:"at"` // HistoryTimeFormat (RFC 3339, UTC, milliseconds)
	DeliveryID  string `json:"deliveryId"`
	AlertID     string `json:"alertId"`
	Kind        string `json:"kind"`
	LedgerSeq   int    `json:"ledgerSeq"` // -1 for a delivery test
	Destination string `json:"destination"`
	Attempt     int    `json:"attempt"` // 1-based, across dispatches
	Outcome     string `json:"outcome"`
	HTTPStatus  int    `json:"httpStatus,omitempty"`
	ErrorClass  string `json:"errorClass,omitempty"`
	Error       string `json:"error,omitempty"` // redacted
	RetryInMs   int64  `json:"retryInMs,omitempty"`
	NotBefore   string `json:"notBefore,omitempty"`
}

// History appends attempts to a file, or keeps them in memory when the path is empty.
type History struct {
	path string
	mu   sync.Mutex
	mem  []Attempt
}

// NewHistory returns the history kept in path ("" keeps attempts in memory only).
func NewHistory(path string) *History { return &History{path: path} }

// Path returns the file, or "".
func (h *History) Path() string { return h.path }

// Append records one attempt. A line left incomplete by a crash is closed first, so it reads as
// one unreadable line instead of spoiling the new one.
func (h *History) Append(a Attempt) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.path == "" {
		h.mem = append(h.mem, a)
		return nil
	}
	line, err := json.Marshal(a)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(h.path, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("alert: delivery history: %w", err)
	}
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, fi.Size()-1); err == nil && last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	_, err = f.Write(append(line, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("alert: delivery history: %w", err)
	}
	return nil
}

// Read returns the attempts that keep accepts (nil: all), in file order, and the number of
// lines that could not be read (a line cut short by a crash). A missing file is empty.
func (h *History) Read(keep func(Attempt) bool) ([]Attempt, int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.path == "" {
		var out []Attempt
		for _, a := range h.mem {
			if keep == nil || keep(a) {
				out = append(out, a)
			}
		}
		return out, 0, nil
	}
	f, err := os.Open(h.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("alert: delivery history: %w", err)
	}
	defer func() { _ = f.Close() }()
	return ReadHistory(f, keep)
}

// ReadHistory reads attempts from r; see History.Read. A final line without a newline (a write
// in progress) is ignored without being counted.
func ReadHistory(r io.Reader, keep func(Attempt) bool) ([]Attempt, int, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	var out []Attempt
	bad := 0
	for {
		line, err := br.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return out, bad, nil // an unterminated last line is still being written
		}
		if err != nil {
			return nil, 0, fmt.Errorf("alert: delivery history: %w", err)
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var a Attempt
		if json.Unmarshal(line, &a) != nil || a.V != HistoryVersion || a.DeliveryID == "" {
			bad++
			continue
		}
		if keep == nil || keep(a) {
			out = append(out, a)
		}
	}
}

// Delivery summarises the attempts of one delivery.
type Delivery struct {
	DeliveryID  string  `json:"deliveryId"`
	AlertID     string  `json:"alertId"`
	Kind        string  `json:"kind"`
	LedgerSeq   int     `json:"ledgerSeq"`
	Destination string  `json:"destination"`
	State       string  `json:"state"` // delivered, pending or failed
	Attempts    int     `json:"attempts"`
	FirstAt     string  `json:"firstAt"`
	LastAt      string  `json:"lastAt"`
	Last        Attempt `json:"lastAttempt"`
}

func stateOf(outcome string) string {
	switch outcome {
	case OutcomeDelivered:
		return StateDelivered
	case OutcomeFailed:
		return StateFailed
	}
	return StatePending
}

// Summarize groups attempts (in file order) by delivery. The state is that of the last
// attempt. Deliveries are sorted by last attempt, newest first, then by delivery ID.
func Summarize(attempts []Attempt) []Delivery {
	idx := map[string]int{}
	var out []Delivery
	for _, a := range attempts {
		i, ok := idx[a.DeliveryID]
		if !ok {
			i = len(out)
			idx[a.DeliveryID] = i
			out = append(out, Delivery{DeliveryID: a.DeliveryID, AlertID: a.AlertID, Kind: a.Kind, LedgerSeq: a.LedgerSeq,
				Destination: a.Destination, FirstAt: a.At})
		}
		d := &out[i]
		d.Attempts++
		d.LastAt, d.Last, d.State = a.At, a, stateOf(a.Outcome)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].LastAt != out[j].LastAt {
			return out[i].LastAt > out[j].LastAt
		}
		return out[i].DeliveryID < out[j].DeliveryID
	})
	return out
}
