package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/alert"
	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
)

const (
	histFailedID    = "5146c448dcaa85096b075e855d10dfb6"
	histDeliveredID = "0f1e2d3c4b5a69788796a5b4c3d2e1f0"
)

// withDeliveryHistory copies the store and gives it a delivery history: one delivery retried and
// then delivered, one refused for good, one pending with a Retry-After, and one unreadable line.
func withDeliveryHistory(t *testing.T, root string) string {
	t.Helper()
	dst := copyStore(t, root)
	h := alert.NewHistory(filepath.Join(dst, alert.FileHistory))
	at := func(m int) string {
		return time.Date(2026, 12, 16, 9, m, 0, 0, time.UTC).Format(alert.HistoryTimeFormat)
	}
	for _, a := range []alert.Attempt{
		{At: at(0), DeliveryID: histDeliveredID, Outcome: alert.OutcomeRetrying, HTTPStatus: 503, ErrorClass: alert.ClassHTTP5xx, Error: "receiver answered 503", RetryInMs: 750},
		{At: at(1), DeliveryID: histDeliveredID, Outcome: alert.OutcomeDelivered},
		{At: at(2), DeliveryID: histFailedID, Outcome: alert.OutcomeFailed, HTTPStatus: 404, ErrorClass: alert.ClassHTTP4xx, Error: "receiver answered 404 unknown hook [redacted]"},
		{At: at(3), DeliveryID: strings.Repeat("ab", 16), Outcome: alert.OutcomeDeferred, HTTPStatus: 429, ErrorClass: alert.ClassRateLimited, Error: "receiver answered 429", NotBefore: at(13)},
	} {
		a.V, a.AlertID, a.Kind, a.LedgerSeq, a.Destination = 1, strings.Repeat("cd", 16), alert.KindDrift, 1, "webhook siem.lab.example"
		a.Attempt = 1
		if a.Outcome == alert.OutcomeDelivered {
			a.Attempt = 2
		}
		if err := h.Append(a); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.OpenFile(h.Path(), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{not json\n")
	_ = f.Close()
	return dst
}

// The delivery history needs alerts:admin: a reader (loopback, a read token, a Viewer) gets 403,
// a Quality Reviewer and a token with the scope get it.
func TestAlertDeliveries(t *testing.T) {
	ts := newTestStore(t)
	root := withDeliveryHistory(t, ts.root)

	loopback := newServer(t, root, Options{})
	if p := problem(t, get(t, loopback, "/api/v1/alerts/deliveries"), http.StatusForbidden, ProblemForbidden); !strings.Contains(p.Detail, "alerts:admin") {
		t.Errorf("loopback: %s", p.Detail)
	}

	authed, readTok := tokenServer(t, root)
	adminTok, err := apitoken.AddScoped(authed.orgs[0].creds.tokens.Path(), "alerts", fixedNow, time.Time{}, []string{"alerts:admin"})
	if err != nil {
		t.Fatal(err)
	}
	if rec := do(t, authed, http.MethodGet, "/api/v1/alerts/deliveries", "Authorization", "Bearer "+readTok); rec.Code != http.StatusForbidden ||
		rec.Header().Get("WWW-Authenticate") != `Bearer error="insufficient_scope", scope="alerts:admin"` {
		t.Errorf("read token: %d %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
	bearer := []string{"Authorization", "Bearer " + adminTok}
	got := decode[AlertDeliveriesResponse](t, do(t, authed, http.MethodGet, "/api/v1/alerts/deliveries", bearer...))
	if !got.Recorded || got.Totals != (AlertDeliveryTotals{Delivered: 1, Pending: 1, Failed: 1}) || len(got.Items) != 3 ||
		got.UnreadableLines != 1 || got.Items[0].State != alert.StatePending || got.Items[2].DeliveryID != histDeliveredID ||
		got.Items[2].Attempts != 2 || got.Attempts != nil || got.Truncated {
		t.Errorf("history: %+v", got)
	}
	got = decode[AlertDeliveriesResponse](t, do(t, authed, http.MethodGet, "/api/v1/alerts/deliveries?state=failed", bearer...))
	if len(got.Items) != 1 || got.Items[0].DeliveryID != histFailedID || got.Items[0].LastAttempt.HTTPStatus != 404 || got.Totals.Delivered != 1 {
		t.Errorf("failed only: %+v", got)
	}
	got = decode[AlertDeliveriesResponse](t, do(t, authed, http.MethodGet, "/api/v1/alerts/deliveries?limit=1", bearer...))
	if len(got.Items) != 1 || !got.Truncated {
		t.Errorf("limit: %+v", got)
	}
	got = decode[AlertDeliveriesResponse](t, do(t, authed, http.MethodGet, "/api/v1/alerts/deliveries?deliveryId="+histDeliveredID, bearer...))
	if len(got.Attempts) != 2 || got.Attempts[0].Outcome != alert.OutcomeRetrying || got.Attempts[0].RetryInMs != 750 {
		t.Errorf("one delivery: %+v", got)
	}
	for q, code := range map[string]int{"?deliveryId=" + strings.Repeat("0", 32): 404, "?deliveryId=x": 400, "?state=lost": 400,
		"?limit=0": 400, "?limit=501": 400, "?x=1": 400, "?deliveryId=" + histDeliveredID + "&state=failed": 404} {
		if rec := do(t, authed, http.MethodGet, "/api/v1/alerts/deliveries"+q, bearer...); rec.Code != code {
			t.Errorf("%s: %d, want %d", q, rec.Code, code)
		}
	}
	// A store without a delivery history.
	empty, _ := tokenServer(t, ts.root)
	tok, _ := apitoken.AddScoped(empty.orgs[0].creds.tokens.Path(), "alerts", fixedNow, time.Time{}, []string{"alerts:admin"})
	got = decode[AlertDeliveriesResponse](t, do(t, empty, http.MethodGet, "/api/v1/alerts/deliveries", "Authorization", "Bearer "+tok))
	if got.Recorded || len(got.Items) != 0 {
		t.Errorf("no history: %+v", got)
	}
	// A history larger than the server reads is an error, not a partial answer.
	small, _ := tokenServer(t, root)
	small.orgs[0].opts.MaxLedgerBytes = 100
	tok, _ = apitoken.AddScoped(small.orgs[0].creds.tokens.Path(), "alerts", fixedNow, time.Time{}, []string{"alerts:admin"})
	if rec := do(t, small, http.MethodGet, "/api/v1/alerts/deliveries", "Authorization", "Bearer "+tok); rec.Code != http.StatusInternalServerError {
		t.Errorf("too large: %d", rec.Code)
	}
}
