package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/hassaankhalid225/evidence-mesh/internal/alert"
)

// GET /api/v1/alerts/deliveries: the alert delivery history (PRD FR-ALR-03, "delivery history
// visible"), read from <store>/alerts.deliveries.jsonl as written by emctl alerts and emctl
// schedule. Read only. It needs alerts:admin (ADR-0013 "Manage subscriptions"): it names the
// configured destinations (host names) and how they answer, which is subscription management,
// not the test results that "read" covers.

const (
	defaultDeliveriesLimit = 100
	maxDeliveriesLimit     = 500
)

var deliveryIDRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

// AlertDeliveriesResponse is the delivery history.
type AlertDeliveriesResponse struct {
	// Recorded is false when the store has no delivery history (no alert was ever sent to a
	// destination).
	Recorded bool                 `json:"recorded"`
	Totals   AlertDeliveryTotals  `json:"totals"`
	Items    []AlertDeliveryEntry `json:"deliveries"`
	// Truncated: more deliveries match than limit.
	Truncated bool `json:"truncated"`
	// UnreadableLines counts history lines that could not be read (a write cut short by a crash).
	UnreadableLines int `json:"unreadableLines"`
	// Attempts are every attempt of the one delivery asked for with deliveryId, oldest first.
	Attempts []AlertDeliveryAttempt `json:"attempts,omitempty"`
}

// AlertDeliveryTotals counts deliveries by state over the whole history.
type AlertDeliveryTotals struct {
	Delivered int `json:"delivered"`
	Pending   int `json:"pending"`
	Failed    int `json:"failed"`
}

// AlertDeliveryEntry is one delivery: one alert to one destination.
type AlertDeliveryEntry struct {
	DeliveryID  string               `json:"deliveryId"`
	AlertID     string               `json:"alertId"`
	Kind        string               `json:"kind"`
	LedgerSeq   int                  `json:"ledgerSeq"`
	Destination string               `json:"destination"`
	State       string               `json:"state"`
	Attempts    int                  `json:"attempts"`
	FirstAt     string               `json:"firstAt"`
	LastAt      string               `json:"lastAt"`
	LastAttempt AlertDeliveryAttempt `json:"lastAttempt"`
}

// AlertDeliveryAttempt is one attempt. Error is redacted by the deliverer (no URL, no secret).
type AlertDeliveryAttempt struct {
	At         string `json:"at"`
	Attempt    int    `json:"attempt"`
	Outcome    string `json:"outcome"`
	HTTPStatus int    `json:"httpStatus,omitempty"`
	ErrorClass string `json:"errorClass,omitempty"`
	Error      string `json:"error,omitempty"`
	RetryInMs  int64  `json:"retryInMs,omitempty"`
	NotBefore  string `json:"notBefore,omitempty"`
}

func apiAttempt(a alert.Attempt) AlertDeliveryAttempt {
	return AlertDeliveryAttempt{At: a.At, Attempt: a.Attempt, Outcome: a.Outcome, HTTPStatus: a.HTTPStatus,
		ErrorClass: a.ErrorClass, Error: alert.Redact(a.Error), RetryInMs: a.RetryInMs, NotBefore: a.NotBefore}
}

func (s *orgServer) handleAlertDeliveries(w http.ResponseWriter, r *http.Request) *Problem {
	q, p := query(r, "state", "deliveryId", "limit")
	if p != nil {
		return p
	}
	state := q.Get("state")
	switch state {
	case "", alert.StateDelivered, alert.StatePending, alert.StateFailed:
	default:
		return badRequest("state must be delivered, pending or failed")
	}
	id := q.Get("deliveryId")
	if id != "" && !deliveryIDRE.MatchString(id) {
		return badRequest("deliveryId must be 32 lower-case hex digits")
	}
	limit := defaultDeliveriesLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxDeliveriesLimit {
			return badRequest(fmt.Sprintf("limit must be an integer from 1 to %d", maxDeliveriesLimit))
		}
		limit = n
	}
	resp := AlertDeliveriesResponse{Items: []AlertDeliveryEntry{}}
	f, err := os.Open(filepath.Join(s.store.Root, alert.FileHistory))
	if errors.Is(err, os.ErrNotExist) {
		return writeJSON(w, resp)
	}
	if err != nil {
		s.log.Error("reading the alert delivery history", "err", err)
		return internalError()
	}
	defer func() { _ = f.Close() }()
	lr := &io.LimitedReader{R: f, N: s.opts.MaxLedgerBytes + 1}
	all, bad, err := alert.ReadHistory(lr, nil)
	if err == nil && lr.N <= 0 {
		err = fmt.Errorf("larger than the server's limit of %d bytes", s.opts.MaxLedgerBytes)
	}
	if err != nil {
		s.log.Error("reading the alert delivery history", "err", err)
		return internalError()
	}
	resp.Recorded, resp.UnreadableLines = true, bad
	for _, d := range alert.Summarize(all) {
		switch d.State {
		case alert.StateDelivered:
			resp.Totals.Delivered++
		case alert.StatePending:
			resp.Totals.Pending++
		case alert.StateFailed:
			resp.Totals.Failed++
		}
		if (state != "" && d.State != state) || (id != "" && d.DeliveryID != id) {
			continue
		}
		if len(resp.Items) == limit {
			resp.Truncated = true
			continue
		}
		resp.Items = append(resp.Items, AlertDeliveryEntry{DeliveryID: d.DeliveryID, AlertID: d.AlertID, Kind: d.Kind,
			LedgerSeq: d.LedgerSeq, Destination: alert.Redact(d.Destination), State: d.State, Attempts: d.Attempts,
			FirstAt: d.FirstAt, LastAt: d.LastAt, LastAttempt: apiAttempt(d.Last)})
	}
	if id != "" {
		if len(resp.Items) == 0 {
			return notFound("no delivery " + id + " in the delivery history")
		}
		for _, a := range all {
			if a.DeliveryID == id {
				resp.Attempts = append(resp.Attempts, apiAttempt(a))
			}
		}
	}
	return writeJSON(w, resp)
}
