package alert

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

var ctx = context.Background()

const stream = "sim/chat/sim-chat-core/sim-list-all"

func at(n int) string {
	return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Hour).Format(time.RFC3339)
}

func run(n int, sigs ...string) drift.Observation {
	o := drift.Observation{Stream: stream, RunID: "run-" + string(rune('a'+n)), At: at(n), Verdict: reconcile.Pass,
		ManifestSHA256: strings.Repeat("0", 64), Signatures: []string{}, Rules: map[string]string{}}
	for _, s := range sigs {
		o.Verdict = reconcile.Fail
		o.Signatures = append(o.Signatures, s)
		o.Rules[s] = strings.SplitN(s, "|", 2)[0]
	}
	return o
}

// history: suspected, confirmed, gap, resolved.
func history(t *testing.T) *drift.Ledger {
	t.Helper()
	l, err := drift.NewLedger(drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []drift.Observation{
		run(0),
		run(1, "COMP-004|msg-7"),
		run(2, "COMP-004|msg-7"),
		drift.GapObservation(stream, at(3), drift.Gap{From: at(3), To: at(4), Slots: 2, Reason: drift.GapMissed, Detail: "scheduler down"}),
		run(5),
	} {
		if _, err := l.Append(o); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

type memSink struct {
	mu    sync.Mutex
	got   []Alert
	fails int // fail this many Sends first
}

func (m *memSink) Name() string { return "mem" }
func (m *memSink) Send(_ context.Context, a Alert) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fails > 0 {
		m.fails--
		return errors.New("receiver down")
	}
	m.got = append(m.got, a)
	return nil
}

func TestFromEntryDeterministic(t *testing.T) {
	l := history(t)
	var all []Alert
	for _, e := range l.Entries {
		all = append(all, FromEntry(e)...)
	}
	var got []string
	for _, a := range all {
		got = append(got, a.Kind+":"+a.Severity)
	}
	want := "drift:low drift:high gap:medium drift:info"
	if strings.Join(got, " ") != want {
		t.Fatalf("alerts %v, want %s", got, want)
	}
	if !strings.Contains(all[1].Summary, "drift confirmed: COMP-004 on COMP-004|msg-7") || !strings.Contains(all[1].Summary, "configuration unchanged") {
		t.Errorf("summary %q", all[1].Summary)
	}
	if !strings.Contains(all[2].Summary, "2 scheduled slot(s) without a run (missed)") || all[2].Gap == nil {
		t.Errorf("gap alert %+v", all[2])
	}
	// Same ledger, same alerts and IDs.
	again := FromEntry(l.Entries[2])
	if again[0].ID != all[1].ID || len(all[1].ID) != 32 {
		t.Errorf("IDs not deterministic: %s vs %s", again[0].ID, all[1].ID)
	}
	seen := map[string]bool{}
	for _, a := range all {
		if seen[a.ID] {
			t.Errorf("duplicate ID %s", a.ID)
		}
		seen[a.ID] = true
	}
	if len(FromEntry(l.Entries[0])) != 0 {
		t.Error("a clean run without transitions produced an alert")
	}
}

func TestConfigChangedSummary(t *testing.T) {
	s := driftSummary(drift.Event{Rule: "R", Signature: "R|x", To: drift.Flaky, RunID: "r", ConfigChanged: []string{"rules", "engine"}})
	if !strings.Contains(s, "flaky") || !strings.Contains(s, "our own configuration changed (rules, engine)") {
		t.Errorf("summary %q", s)
	}
	if driftSummary(drift.Event{To: "odd"}) == "" || driftSeverity("odd") != Info {
		t.Error("unknown status")
	}
}

func TestDispatchCursorAndRetry(t *testing.T) {
	l := history(t)
	st := &State{Version: 1}
	sink := &memSink{fails: 1}
	// First attempt fails on the first alert: nothing advances past entry 1.
	res, err := Dispatch(ctx, l, st, Info, []Sink{sink})
	if err == nil || !strings.Contains(err.Error(), "receiver down") || st.Next != 1 || res.Sent != 0 {
		t.Fatalf("first dispatch: %+v %v %+v", res, err, st)
	}
	res, err = Dispatch(ctx, l, st, Info, []Sink{sink})
	if err != nil || res.Sent != 4 || st.Next != 5 || st.HeadHash != l.Entries[4].Hash {
		t.Fatalf("retry: %+v %v %+v", res, err, st)
	}
	// Nothing new: nothing sent.
	if res, err := Dispatch(ctx, l, st, Info, []Sink{sink}); err != nil || res.Sent != 0 || res.Entries != 0 {
		t.Fatalf("idle dispatch: %+v %v", res, err)
	}
	// Minimum severity filters.
	st2 := &State{Version: 1}
	only := &memSink{}
	res, err = Dispatch(ctx, l, st2, Medium, []Sink{only})
	if err != nil || res.Sent != 2 || res.Filtered != 2 || st2.Next != 5 {
		t.Fatalf("filtered: %+v %v", res, err)
	}
}

func TestDispatchRefusesReplacedLedger(t *testing.T) {
	l := history(t)
	st := &State{Version: 1}
	if _, err := Dispatch(ctx, l, st, Info, nil); err != nil {
		t.Fatal(err)
	}
	other, _ := drift.NewLedger(drift.DefaultPolicy)
	for _, e := range l.Entries {
		if e.Observation.Gap == nil {
			if _, err := other.Append(e.Observation); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, lg := range map[string]*drift.Ledger{"rewritten": other, "truncated": {Entries: l.Entries[:2]}} {
		if _, err := Dispatch(ctx, lg, st, Info, nil); !errors.Is(err, ErrLedgerReplaced) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Dispatch(ctx, l, &State{Next: -1}, Info, nil); !errors.Is(err, ErrLedgerReplaced) {
		t.Error("negative cursor accepted")
	}
}

func TestStateFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "alerts.state.json")
	st, err := LoadState(p)
	if err != nil || st.Next != 0 {
		t.Fatalf("missing file: %+v %v", st, err)
	}
	st.Next, st.HeadHash = 3, "abc"
	if err := SaveState(p, st); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadState(p); err != nil || *got != *st {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	for _, bad := range []string{`{`, `{"version":2}`, `{"version":1,"next":2}`, `{"version":1,"next":-1}`} {
		if err := os.WriteFile(p, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadState(p); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestTextAndJSONLSinks(t *testing.T) {
	l := history(t)
	var txt, jl bytes.Buffer
	if _, err := Dispatch(ctx, l, &State{Version: 1}, Info, []Sink{TextSink{&txt}, JSONLSink{&jl}}); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(txt.String(), "ALERT "); n != 4 || !strings.Contains(txt.String(), "ALERT high") {
		t.Errorf("text sink:\n%s", txt.String())
	}
	if n := strings.Count(jl.String(), "\n"); n != 4 || !strings.Contains(jl.String(), `"schema":"`+Schema+`"`) {
		t.Errorf("jsonl sink:\n%s", jl.String())
	}
	if strings.Contains(strings.ToLower(jl.String()), "admissib") || strings.Contains(strings.ToLower(jl.String()), "court") {
		t.Error("forbidden wording in alerts")
	}
}

func TestSeverity(t *testing.T) {
	for _, n := range []string{"info", "low", "medium", "high"} {
		s, err := ParseSeverity(n)
		if err != nil || s.String() != n {
			t.Errorf("%s: %v %v", n, s, err)
		}
	}
	if _, err := ParseSeverity("urgent"); err == nil {
		t.Error("unknown severity accepted")
	}
	if Severity(9).String() == "" {
		t.Error("out of range severity has no name")
	}
}

var secret = []byte("0123456789abcdef0123456789abcdef")

func TestWebhookSignedDelivery(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := VerifySignature(secret, r.Header.Get(HeaderTimestamp), r.Header.Get(HeaderSignature), b, now, 5*time.Minute); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		if r.Header.Get(HeaderID) == "" || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "headers", http.StatusBadRequest)
			return
		}
		bodies = append(bodies, b)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	wh, err := NewWebhook(srv.URL+"/hook", secret, srv.Client(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(wh.Name(), "webhook 127.0.0.1:") {
		t.Errorf("name %q", wh.Name())
	}
	res, err := Dispatch(ctx, history(t), &State{Version: 1}, Info, []Sink{wh})
	if err != nil || res.Sent != 4 || len(bodies) != 4 {
		t.Fatalf("webhook dispatch: %+v %v (%d bodies)", res, err, len(bodies))
	}
	// A wrong secret is refused by the receiver and reported with its status.
	bad, _ := NewWebhook(srv.URL, bytes.Repeat([]byte("x"), 32), srv.Client(), func() time.Time { return now })
	if err := bad.Send(ctx, FromEntry(history(t).Entries[1])[0]); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("wrong secret: %v", err)
	}
	// A clock outside tolerance is refused (replay protection).
	late, _ := NewWebhook(srv.URL, secret, srv.Client(), func() time.Time { return now.Add(time.Hour) })
	if err := late.Send(ctx, FromEntry(history(t).Entries[1])[0]); err == nil {
		t.Error("stale timestamp accepted")
	}
}

func TestWebhookDoesNotFollowRedirectsOrLeakURL(t *testing.T) {
	var hit bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer target.Close()
	redir := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusTemporaryRedirect))
	defer redir.Close()
	wh, _ := NewWebhook(redir.URL, secret, nil, nil)
	a := FromEntry(history(t).Entries[1])[0]
	if err := wh.Send(ctx, a); err == nil || hit {
		t.Errorf("redirect followed (hit %v, err %v)", hit, err)
	}
	gone, _ := NewWebhook("http://127.0.0.1:1/hook?token=SECRETTOKEN", secret, &http.Client{Timeout: time.Second}, nil)
	if err := gone.Send(ctx, a); err == nil || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Errorf("unreachable receiver: %v", err)
	}
}

func TestNewWebhookValidation(t *testing.T) {
	for _, u := range []string{"http://example.com/h", "ftp://x/y", "/relative", "https://user:pw@example.com/h", "https://example.com/h#f", "::"} {
		if _, err := NewWebhook(u, secret, nil, nil); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
	if _, err := NewWebhook("https://example.com/h", []byte("short"), nil, nil); err == nil {
		t.Error("short secret accepted")
	}
	for _, u := range []string{"https://example.com/h", "http://localhost:9/h", "http://[::1]:9/h"} {
		if _, err := NewWebhook(u, secret, nil, nil); err != nil {
			t.Errorf("%s refused: %v", u, err)
		}
	}
	if err := VerifySignature(secret, "x", "v1=", nil, time.Now(), time.Minute); err == nil {
		t.Error("malformed timestamp accepted")
	}
	if sanitize([]byte("ok\x00\n")) != "ok" {
		t.Error("sanitize")
	}
}

// A SEED_INCOMPLETE run fires one ops alert naming the seeded items not proven present.
func TestSeedIncompleteAlert(t *testing.T) {
	l, err := drift.NewLedger(drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	o := run(1, "COMP-001|inbox|m2||")
	o.Verdict = reconcile.SeedIncomplete
	o.SeedIncomplete = []string{"a1", "a2", "a3", "a4", "a5", "m2"}
	e, err := l.Append(o)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Events) != 0 {
		t.Fatalf("SEED_INCOMPLETE run changed drift state: %v", e.Events)
	}
	as := FromEntry(e)
	if len(as) != 1 {
		t.Fatalf("%d alerts, want 1", len(as))
	}
	a := as[0]
	if a.Kind != KindSeed || a.Level() != Medium || a.Seed == nil || a.Seed.RunID != o.RunID || len(a.Seed.Items) != 6 {
		t.Fatalf("alert %+v", a)
	}
	for _, want := range []string{"SEED_INCOMPLETE", "6 seeded item(s)", "a1, a2, a3, a4, a5 and 1 more", "re-seed"} {
		if !strings.Contains(a.Summary, want) {
			t.Errorf("summary %q lacks %q", a.Summary, want)
		}
	}
	if again := FromEntry(e); again[0].ID != a.ID {
		t.Error("alert ID is not derived from the ledger entry")
	}
	m, err := Match{Kinds: []string{KindSeed}}.compile()
	if err != nil || !m.matches(a) {
		t.Errorf("seed-incomplete kind not routable: %v", err)
	}
	var vals []string
	for _, f := range facts(a) {
		vals = append(vals, f[0]+"="+f[1])
	}
	if got := strings.Join(vals, ";"); !strings.Contains(got, "Run="+o.RunID) || !strings.Contains(got, "a1, a2, a3, a4, a5, m2") {
		t.Errorf("facts lack the run or the items: %s", got)
	}
}
