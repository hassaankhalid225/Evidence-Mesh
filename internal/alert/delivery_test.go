package alert

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClock advances only when slept on, and records every wait.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}
func (c *fakeClock) advance(d time.Duration) { c.mu.Lock(); c.now = c.now.Add(d); c.mu.Unlock() }

// receiver answers with the scripted statuses in turn (then 200) and records each request.
type receiver struct {
	mu      sync.Mutex
	script  []func(w http.ResponseWriter, r *http.Request)
	keys    []string // Idempotency-Key per request
	alerts  []string // X-EvidenceMesh-Alert-Id per request
	srv     *httptest.Server
	request int
}

func newReceiver(t *testing.T, script ...func(w http.ResponseWriter, r *http.Request)) *receiver {
	rc := &receiver{script: script}
	rc.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		rc.mu.Lock()
		rc.keys = append(rc.keys, r.Header.Get(HeaderIdempotencyKey))
		rc.alerts = append(rc.alerts, r.Header.Get(HeaderID))
		var f func(http.ResponseWriter, *http.Request)
		if rc.request < len(rc.script) {
			f = rc.script[rc.request]
		}
		rc.request++
		rc.mu.Unlock()
		if f != nil {
			f(w, r)
		}
	}))
	t.Cleanup(rc.srv.Close)
	return rc
}

func (rc *receiver) count() int { rc.mu.Lock(); defer rc.mu.Unlock(); return rc.request }

func status(code int, header ...string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i+1 < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		w.WriteHeader(code)
	}
}

func repeat(n int, f func(http.ResponseWriter, *http.Request)) []func(http.ResponseWriter, *http.Request) {
	out := make([]func(http.ResponseWriter, *http.Request), n)
	for i := range out {
		out[i] = f
	}
	return out
}

func testPolicy() RetryPolicy {
	return RetryPolicy{MaxAttempts: 4, BaseDelay: 100 * time.Millisecond, MaxDelay: time.Second,
		MaxRetryAfter: time.Minute, GiveUpAfter: 24 * time.Hour}
}

func newDispatcher(t *testing.T, clk *fakeClock, sinks ...Sink) (*Dispatcher, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), FileHistory)
	return &Dispatcher{Min: Info, Sinks: sinks, Policy: testPolicy(), History: NewHistory(p), Clock: clk,
		Rand: func() float64 { return 0.5 }}, p
}

func webhookTo(t *testing.T, rc *receiver, path string) *Webhook {
	t.Helper()
	wh, err := NewWebhook(rc.srv.URL+path, secret, rc.srv.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return wh
}

func readAll(t *testing.T, d *Dispatcher) []Attempt {
	t.Helper()
	as, bad, err := d.History.Read(nil)
	if err != nil || bad != 0 {
		t.Fatalf("history: %v (%d bad lines)", err, bad)
	}
	return as
}

func outcomes(as []Attempt) []string {
	var out []string
	for _, a := range as {
		out = append(out, a.Outcome)
	}
	return out
}

func TestBackoffSchedule(t *testing.T) {
	p := RetryPolicy{BaseDelay: time.Second, MaxDelay: 30 * time.Second}
	for _, c := range []struct {
		n    int
		r    float64
		want time.Duration
	}{
		{1, 0, 500 * time.Millisecond}, {2, 0, time.Second}, {3, 0, 2 * time.Second}, {4, 0, 4 * time.Second},
		{1, 0.5, 750 * time.Millisecond}, {3, 0.5, 3 * time.Second}, {2, 0.999, 1999 * time.Millisecond},
		{6, 0, 15 * time.Second}, {6, 0.5, 22500 * time.Millisecond}, {60, 0, 15 * time.Second}, // capped at 30 s
	} {
		if got := p.Backoff(c.n, c.r); got != c.want {
			t.Errorf("Backoff(%d, %v) = %v, want %v", c.n, c.r, got, c.want)
		}
	}
	// The default policy's waits within one dispatch: 1 s, 2 s and 4 s steps, jittered to half–full.
	d := DefaultRetryPolicy
	if d.MaxAttempts != 4 || d.Backoff(1, 0) != 500*time.Millisecond || d.Backoff(3, 0.999999) >= 4*time.Second {
		t.Errorf("default policy %+v", d)
	}
}

// Two 503s then success: waits of exactly 75 ms and 150 ms (jitter 0.5), one delivery ID on
// every request, three history lines.
func TestRetryScheduleAndIdempotencyKey(t *testing.T) {
	rc := newReceiver(t, status(503), status(503))
	clk := newFakeClock()
	wh := webhookTo(t, rc, "/hook")
	l := history(t)
	d, _ := newDispatcher(t, clk, wh)
	d.Policy.GiveUpAfter = 0
	st := &State{Version: 1}
	res, err := d.Dispatch(ctx, l, st)
	if err != nil || res.Sent != 4 || st.Next != 5 || res.Attempts != 6 {
		t.Fatalf("dispatch: %+v %v", res, err)
	}
	if !reflect.DeepEqual(clk.sleeps, []time.Duration{75 * time.Millisecond, 150 * time.Millisecond}) {
		t.Errorf("waits %v", clk.sleeps)
	}
	a := FromEntry(l.Entries[1])[0]
	key := DeliveryKey(a.ID, wh.Name())
	for i := 0; i < 3; i++ {
		if rc.keys[i] != `"`+key+`"` || rc.alerts[i] != a.ID {
			t.Errorf("request %d: key %s alert %s", i, rc.keys[i], rc.alerts[i])
		}
	}
	if rc.keys[3] == rc.keys[0] {
		t.Error("another alert got the same delivery ID")
	}
	as := readAll(t, d)
	if got := outcomes(as[:3]); !reflect.DeepEqual(got, []string{OutcomeRetrying, OutcomeRetrying, OutcomeDelivered}) {
		t.Errorf("outcomes %v", got)
	}
	if as[0].HTTPStatus != 503 || as[0].ErrorClass != ClassHTTP5xx || as[0].RetryInMs != 75 || as[1].RetryInMs != 150 ||
		as[2].Attempt != 3 || as[2].DeliveryID != key || as[2].Destination != wh.Name() || as[2].LedgerSeq != 1 {
		t.Errorf("attempts %+v", as[:3])
	}
	if len(as) != 6 {
		t.Errorf("%d history lines", len(as))
	}
	// The key is stable: derived from the alert and the destination only.
	if DeliveryKey(a.ID, wh.Name()) != key || DeliveryKey(a.ID, "webhook other") == key || len(key) != 32 {
		t.Error("delivery key not stable or not distinct")
	}
}

func TestRetryAfterHonoured(t *testing.T) {
	// 429 with Retry-After 7 s: the wait is 7 s, not the 75 ms backoff.
	rc := newReceiver(t, status(429, "Retry-After", "7"))
	clk := newFakeClock()
	d, _ := newDispatcher(t, clk, webhookTo(t, rc, "/h"))
	if _, err := d.Dispatch(ctx, history(t), &State{Version: 1}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(clk.sleeps, []time.Duration{7 * time.Second}) {
		t.Errorf("waits %v", clk.sleeps)
	}
	if as := readAll(t, d); as[0].ErrorClass != ClassRateLimited || as[0].RetryInMs != 7000 {
		t.Errorf("first attempt %+v", as[0])
	}

	// 503 with a Retry-After longer than MaxRetryAfter: deferred, no wait; the next dispatch does
	// not call the receiver before the time it gave; after it, it does.
	rc = newReceiver(t, status(503, "Retry-After", "600"))
	clk = newFakeClock()
	d, _ = newDispatcher(t, clk, webhookTo(t, rc, "/h"))
	st := &State{Version: 1}
	l := history(t)
	_, err := d.Dispatch(ctx, l, st)
	if err == nil || st.Next != 1 || len(clk.sleeps) != 0 || rc.count() != 1 {
		t.Fatalf("deferred: %v next %d sleeps %v requests %d", err, st.Next, clk.sleeps, rc.count())
	}
	as := readAll(t, d)
	if as[0].Outcome != OutcomeDeferred || as[0].NotBefore != clk.Now().Add(600*time.Second).Format(HistoryTimeFormat) {
		t.Errorf("deferred attempt %+v", as[0])
	}
	clk.advance(5 * time.Minute)
	if _, err := d.Dispatch(ctx, l, st); err == nil || !strings.Contains(err.Error(), "Retry-After") || rc.count() != 1 {
		t.Errorf("early dispatch: %v (%d requests)", err, rc.count())
	}
	clk.advance(5 * time.Minute)
	if res, err := d.Dispatch(ctx, l, st); err != nil || rc.count() != 5 || st.Next != 5 || res.Sent != 4 {
		t.Errorf("after Retry-After: %+v %v (%d requests)", res, err, rc.count())
	}

	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	for v, want := range map[string]time.Duration{
		"0": 0, "120": 2 * time.Minute, "Wed, 16 Dec 2026 09:00:30 GMT": 30 * time.Second,
		"Wed, 16 Dec 2026 08:00:00 GMT": 0, "99999999999": 24 * time.Hour,
	} {
		if got, ok := ParseRetryAfter(v, now); !ok || got != want {
			t.Errorf("Retry-After %q = %v %v, want %v", v, got, ok, want)
		}
	}
	for _, v := range []string{"", "-1", "soon", "1.5"} {
		if _, ok := ParseRetryAfter(v, now); ok {
			t.Errorf("Retry-After %q accepted", v)
		}
	}
}

// 4xx (other than 408 and 429) is not retried: one request, terminal "failed", the cursor moves
// on, the next dispatch does not send it again. 408 is retried.
func TestNoRetryOn4xx(t *testing.T) {
	rc := newReceiver(t, status(http.StatusUnauthorized))
	clk := newFakeClock()
	wh := webhookTo(t, rc, "/h")
	d, _ := newDispatcher(t, clk, wh)
	st := &State{Version: 1}
	l := history(t)
	res, err := d.Dispatch(ctx, l, st)
	if err != nil || st.Next != 5 || rc.count() != 4 || len(res.Failed) != 1 || len(clk.sleeps) != 0 {
		t.Fatalf("dispatch: %+v %v requests %d", res, err, rc.count())
	}
	f := res.Failed[0]
	if f.State != StateFailed || f.Last.HTTPStatus != 401 || f.Last.ErrorClass != ClassHTTP4xx || f.Attempts != 1 {
		t.Errorf("failed delivery %+v", f)
	}
	if _, err := d.Dispatch(ctx, l, &State{Version: 1}); err != nil || rc.count() != 4 {
		t.Errorf("failed delivery sent again (%d requests): %v", rc.count(), err)
	}

	rc = newReceiver(t, status(http.StatusRequestTimeout), status(http.StatusNotFound))
	d, _ = newDispatcher(t, newFakeClock(), webhookTo(t, rc, "/h"))
	if _, err := d.Dispatch(ctx, l, &State{Version: 1}); err != nil {
		t.Fatal(err)
	}
	if got := outcomes(readAll(t, d)[:2]); !reflect.DeepEqual(got, []string{OutcomeRetrying, OutcomeFailed}) {
		t.Errorf("408 then 404: %v", got)
	}
}

// A receiver that stays down: MaxAttempts requests per dispatch, then "deferred" (the cursor
// stays); once GiveUpAfter has passed since the first attempt, the delivery fails terminally and
// the cursor moves on.
func TestGiveUpAfterMaxAttempts(t *testing.T) {
	rc := newReceiver(t, repeat(100, status(500))...)
	clk := newFakeClock()
	d, _ := newDispatcher(t, clk, webhookTo(t, rc, "/h"))
	d.Policy.MaxAttempts = 3
	st := &State{Version: 1}
	l := history(t)
	_, err := d.Dispatch(ctx, l, st)
	if err == nil || !strings.Contains(err.Error(), "500") || st.Next != 1 || rc.count() != 3 {
		t.Fatalf("first dispatch: %v next %d requests %d", err, st.Next, rc.count())
	}
	if got := outcomes(readAll(t, d)); !reflect.DeepEqual(got, []string{OutcomeRetrying, OutcomeRetrying, OutcomeDeferred}) {
		t.Errorf("outcomes %v", got)
	}
	clk.advance(time.Hour)
	if _, err := d.Dispatch(ctx, l, st); err == nil || rc.count() != 6 || st.Next != 1 {
		t.Fatalf("second dispatch: %v requests %d", err, rc.count())
	}
	if as := readAll(t, d); as[5].Attempt != 6 {
		t.Errorf("attempts are not numbered across dispatches: %+v", as[5])
	}
	// 24 hours after its first attempt the first delivery fails for good and stops holding back
	// the cursor. The destination has been failing for 24 hours, so the queued alerts behind it
	// get one attempt each and fail too, instead of waiting 24 hours each.
	clk.advance(24 * time.Hour)
	res, err := d.Dispatch(ctx, l, st)
	if err != nil || st.Next != 5 || len(res.Failed) != 4 || rc.count() != 10 {
		t.Fatalf("after 24 h: %+v %v next %d requests %d", res, err, st.Next, rc.count())
	}
	if f := res.Failed[3]; f.Attempts != 1 || f.LedgerSeq != 4 {
		t.Errorf("queued delivery %+v", f)
	}
	if f := res.Failed[0]; f.Attempts != 7 || !strings.Contains(f.Last.Error, "gave up 24h0m0s after the first attempt") {
		t.Errorf("terminal delivery %+v", f)
	}
}

// Nothing secret reaches the history or the progress lines: not the URL's path or query (which
// carry tokens), not the receiver echoing them back, not the signing secret, not the payload.
func TestHistoryRedaction(t *testing.T) {
	echo := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		fmt.Fprintf(w, "bad request to http://%s%s (token in %s)", r.Host, r.URL.RequestURI(), r.URL.RawQuery)
	}
	rc := newReceiver(t, repeat(10, echo)...)
	var lines []string
	d, path := newDispatcher(t, newFakeClock(), webhookTo(t, rc, "/hooks/TOKENPATH123?sig=QUERYSECRET"))
	d.Policy.MaxAttempts = 2
	d.OnAttempt = func(a Attempt) { lines = append(lines, fmt.Sprintf("%+v", a)) }
	if _, err := d.Dispatch(ctx, history(t), &State{Version: 1}); err == nil || strings.Contains(err.Error(), "TOKENPATH123") {
		t.Fatalf("dispatch error: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	all := string(b) + strings.Join(lines, "\n")
	for _, s := range []string{"TOKENPATH123", "QUERYSECRET", string(secret), "COMP-004", Note[:30], "v1="} {
		if strings.Contains(all, s) {
			t.Errorf("history or log contains %q:\n%s", s, all)
		}
	}
	if !strings.Contains(string(b), `"httpStatus":500`) || !strings.Contains(string(b), "[redacted]") {
		t.Errorf("history:\n%s", b)
	}
	if got := Redact("dial https://hooks.slack.com/services/T0/B0/XYZ failed\n" + strings.Repeat("x", 400)); strings.Contains(got, "XYZ") ||
		!strings.Contains(got, "[url]") || strings.Contains(got, "\n") || len(got) > maxErrorText+3 {
		t.Errorf("Redact: %q", got)
	}
}

// A restart (a new Dispatcher over the same history file and cursor) resumes from the outbox:
// a destination that accepted an alert does not get it again because another one was down, and
// the one that was down gets every alert with the same delivery IDs.
func TestRestartResumesFromOutbox(t *testing.T) {
	ok := newReceiver(t)
	down := newReceiver(t, repeat(8, status(502))...)
	l := history(t)
	p := filepath.Join(t.TempDir(), FileHistory)
	mk := func() *Dispatcher {
		return &Dispatcher{Min: Info, Sinks: []Sink{webhookTo(t, ok, "/a"), webhookTo(t, down, "/b")},
			Policy: RetryPolicy{MaxAttempts: 2, BaseDelay: time.Millisecond}, History: NewHistory(p), Clock: newFakeClock(),
			Rand: func() float64 { return 0 }}
	}
	st := &State{Version: 1}
	if _, err := mk().Dispatch(ctx, l, st); err == nil || st.Next != 1 || ok.count() != 1 || down.count() != 2 {
		t.Fatalf("first: %v next %d ok %d down %d", err, st.Next, ok.count(), down.count())
	}
	// Restart while the second receiver is still down: the first gets nothing again.
	if _, err := mk().Dispatch(ctx, l, st); err == nil || ok.count() != 1 || down.count() != 4 {
		t.Fatalf("second: %v ok %d down %d", err, ok.count(), down.count())
	}
	down.mu.Lock()
	down.script = nil // back up
	down.mu.Unlock()
	res, err := mk().Dispatch(ctx, l, st)
	if err != nil || st.Next != 5 || ok.count() != 4 || down.count() != 8 || res.Sent != 4 {
		t.Fatalf("third: %+v %v ok %d down %d", res, err, ok.count(), down.count())
	}
	if down.keys[0] != down.keys[3] || down.keys[0] == ok.keys[0] {
		t.Error("delivery ID not stable across restart, or shared between destinations")
	}

	// Crash after the receiver accepted but before the history recorded it: the alert is sent
	// again with the same IDs (at least once), and nothing else is.
	b, _ := os.ReadFile(p)
	lines := strings.SplitAfter(strings.TrimSuffix(string(b), "\n"), "\n")
	last := lines[len(lines)-1]
	cut := strings.Join(lines[:len(lines)-1], "") + last[:len(last)/2] // the last line half written
	if err := os.WriteFile(p, []byte(cut), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, bad, err := NewHistory(p).Read(nil); err != nil || bad != 0 {
		t.Fatalf("half-written last line: %d bad, %v", bad, err)
	}
	st = &State{Version: 1, Next: 4, HeadHash: l.Entries[3].Hash} // the cursor was not saved either
	before := down.count()
	if _, err := mk().Dispatch(ctx, l, st); err != nil || down.count() != before+1 || ok.count() != 4 || st.Next != 5 {
		t.Fatalf("after crash: %v down %d->%d ok %d", err, before, down.count(), ok.count())
	}
	if down.keys[len(down.keys)-1] != down.keys[len(down.keys)-2] {
		t.Error("the resent alert has a new delivery ID")
	}
	if _, bad, _ := NewHistory(p).Read(nil); bad != 1 {
		t.Errorf("the cut line should read as one unreadable line, got %d", bad)
	}
}

func TestRedeliverAndTest(t *testing.T) {
	rc := newReceiver(t, status(http.StatusGone))
	wh := webhookTo(t, rc, "/h")
	d, _ := newDispatcher(t, newFakeClock(), wh)
	l := history(t)
	res, err := d.Dispatch(ctx, l, &State{Version: 1})
	if err != nil || len(res.Failed) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	id := res.Failed[0].DeliveryID
	got, err := d.Redeliver(ctx, l, id)
	if err != nil || got.State != StateDelivered || got.Attempts != 2 || rc.keys[4] != rc.keys[0] {
		t.Fatalf("redeliver: %+v %v", got, err)
	}
	if _, err := d.Redeliver(ctx, l, id); err == nil || !strings.Contains(err.Error(), "delivered") {
		t.Errorf("redelivered a delivered alert: %v", err)
	}
	if _, err := d.Redeliver(ctx, l, "0123"); err == nil {
		t.Error("unknown delivery accepted")
	}
	// A delivery test is recorded once, and cannot be redelivered.
	ta := TestAlert(time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC))
	if err := d.SendTest(ctx, ta, wh); err != nil {
		t.Fatal(err)
	}
	gone := newReceiver(t, repeat(5, status(503))...)
	gw := webhookTo(t, gone, "/g")
	if err := d.SendTest(ctx, ta, gw); err == nil || gone.count() != 1 {
		t.Fatalf("test to a down receiver: %v (%d requests)", err, gone.count())
	}
	d.Sinks = append(d.Sinks, gw)
	if _, err := d.Redeliver(ctx, l, DeliveryKey(ta.ID, gw.Name())); err == nil || !strings.Contains(err.Error(), "not in the ledger") {
		t.Errorf("redelivered a test: %v", err)
	}
	// Removed destination.
	d.Sinks = nil
	d2, _ := newDispatcher(t, newFakeClock(), webhookTo(t, newReceiver(t, status(400)), "/x"))
	r2, _ := d2.Dispatch(ctx, l, &State{Version: 1})
	d2.Sinks = nil
	if _, err := d2.Redeliver(ctx, l, r2.Failed[0].DeliveryID); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("redeliver without the destination: %v", err)
	}
}

// Routes: an alert that a route does not match is no delivery and leaves no history line; local
// sinks leave none either.
func TestRoutedAndLocalSinksHistory(t *testing.T) {
	rc := newReceiver(t)
	r, err := NewRouted("gaps", Match{Kinds: []string{KindGap}}, webhookTo(t, rc, "/h"))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	d, _ := newDispatcher(t, newFakeClock(), TextSink{W: &out}, r)
	if res, err := d.Dispatch(ctx, history(t), &State{Version: 1}); err != nil || res.Sent != 4 {
		t.Fatal(res, err)
	}
	as := readAll(t, d)
	if len(as) != 1 || as[0].Kind != KindGap || as[0].Destination != r.Name() || rc.count() != 1 {
		t.Errorf("history %+v", as)
	}
}

func TestClassify(t *testing.T) {
	var opErr error = &net.OpError{Op: "dial", Err: errors.New("connection refused")}
	for _, c := range []struct {
		err       error
		class     string
		status    int
		retryable bool
	}{
		{&HTTPError{Status: 500}, ClassHTTP5xx, 500, true},
		{&HTTPError{Status: 503, RetryAfter: "5"}, ClassHTTP5xx, 503, true},
		{&HTTPError{Status: 429}, ClassRateLimited, 429, true},
		{&HTTPError{Status: 408}, ClassHTTP408, 408, true},
		{&HTTPError{Status: 400}, ClassHTTP4xx, 400, false},
		{&HTTPError{Status: 404}, ClassHTTP4xx, 404, false},
		{&HTTPError{Status: 307}, ClassHTTPOther, 307, false},
		{fmt.Errorf("delivery failed: %w", &textproto.Error{Code: 451, Msg: "try later"}), ClassSMTPTemp, 0, true},
		{fmt.Errorf("delivery failed: %w", &textproto.Error{Code: 550, Msg: "no such user"}), ClassSMTPPerm, 0, false},
		{fmt.Errorf("delivery failed: %w", opErr), ClassNetwork, 0, true},
		{context.DeadlineExceeded, ClassTimeout, 0, true},
		{Permanent(errors.New("too big")), ClassRejected, 0, false},
		{errors.New("odd"), ClassOther, 0, true},
	} {
		class, st, retry, _ := Classify(c.err)
		if class != c.class || st != c.status || retry != c.retryable {
			t.Errorf("%v: %s %d %v", c.err, class, st, retry)
		}
	}
	if _, _, _, ra := Classify(&HTTPError{Status: 503, RetryAfter: "5"}); ra != "5" {
		t.Error("Retry-After lost")
	}
}

func TestSummarize(t *testing.T) {
	as := []Attempt{
		{V: 1, At: "2026-12-16T09:00:00.000Z", DeliveryID: "a", Outcome: OutcomeRetrying},
		{V: 1, At: "2026-12-16T09:00:01.000Z", DeliveryID: "b", Outcome: OutcomeFailed},
		{V: 1, At: "2026-12-16T09:00:02.000Z", DeliveryID: "a", Outcome: OutcomeDelivered},
		{V: 1, At: "2026-12-16T09:00:03.000Z", DeliveryID: "c", Outcome: OutcomeDeferred},
	}
	got := Summarize(as)
	if len(got) != 3 || got[0].DeliveryID != "c" || got[0].State != StatePending || got[1].DeliveryID != "a" ||
		got[1].State != StateDelivered || got[1].Attempts != 2 || got[1].FirstAt != as[0].At || got[2].State != StateFailed {
		t.Errorf("%+v", got)
	}
	// Unreadable lines are counted and skipped; an unterminated last line is ignored.
	in := `{"v":1,"deliveryId":"a","outcome":"delivered"}` + "\nnot json\n" + `{"v":2,"deliveryId":"x"}` + "\n" + `{"v":1,"deliv`
	out, bad, err := ReadHistory(strings.NewReader(in), nil)
	if err != nil || len(out) != 1 || bad != 2 {
		t.Errorf("%+v %d %v", out, bad, err)
	}
}
