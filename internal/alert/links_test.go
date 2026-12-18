package alert

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
)

func TestNewLinkBase(t *testing.T) {
	for _, ok := range []string{"", "https://em.lab.example", "https://em.lab.example/app/", "http://127.0.0.1:8080"} {
		if _, err := NewLinkBase(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"em.lab.example", "ftp://x.example", "https://u:p@x.example", "https://x.example/?a=1", "https://x.example/#f", "/relative"} {
		if _, err := NewLinkBase(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if l, _ := NewLinkBase("https://em.lab.example/app/"); l.Base != "https://em.lab.example/app" {
		t.Errorf("trailing slash kept: %q", l.Base)
	}
}

// FR-ALR-02: every alert kind links to its page in the web app when a base URL is configured,
// and no alert has a link without one.
func TestDeepLinkPerKind(t *testing.T) {
	l := history(t)
	lb, _ := NewLinkBase("https://em.lab.example/")
	var got []string
	for _, e := range l.Entries {
		for _, a := range FromEntry(e) {
			if a.Link != "" {
				t.Fatalf("FromEntry set a link: %q", a.Link)
			}
			got = append(got, a.Kind+" "+lb.For(a))
		}
	}
	want := []string{
		"drift https://em.lab.example/drift/issue?stream=sim%2Fchat%2Fsim-chat-core%2Fsim-list-all&signature=COMP-004%7Cmsg-7",
		"drift https://em.lab.example/drift/issue?stream=sim%2Fchat%2Fsim-chat-core%2Fsim-list-all&signature=COMP-004%7Cmsg-7",
		"gap https://em.lab.example/gaps?stream=sim%2Fchat%2Fsim-chat-core%2Fsim-list-all",
		"drift https://em.lab.example/drift/issue?stream=sim%2Fchat%2Fsim-chat-core%2Fsim-list-all&signature=COMP-004%7Cmsg-7",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("links\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	seed := Alert{Kind: KindSeed, Seed: &SeedAlert{RunID: "run 1/x"}}
	if s := lb.For(seed); s != "https://em.lab.example/runs/run%201%2Fx" {
		t.Errorf("seed link %q", s)
	}
	w := FromWatchEvent(WatchEvent{Hash: "h", Source: "admin-reports-discovery", State: WatchFailing})
	if s := lb.For(w); s != "https://em.lab.example/changes?source=admin-reports-discovery" {
		t.Errorf("watch link %q", s)
	}
	if s := lb.For(TestAlert(time.Unix(0, 0))); s != "https://em.lab.example/alerts" {
		t.Errorf("test link %q", s)
	}
	// A signature with a space is encoded as %20, as encodeURIComponent does.
	if s := lb.For(Alert{Kind: KindDrift, Drift: &drift.Event{Stream: "a/b/c/d", Signature: "X 1+2"}}); !strings.HasSuffix(s, "signature=X%201%2B2") {
		t.Errorf("encoding %q", s)
	}
	if s := (LinkBase{}).For(FromEntry(l.Entries[1])[0]); s != "" {
		t.Errorf("link without base %q", s)
	}
}

// The dispatcher adds the link to what every sink sends; the alert ID, the delivery ID and the
// signature check do not change, and without a base the payload is exactly as before.
func TestDispatchAddsLinkToSignedWebhook(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := VerifySignature(secret, r.Header.Get(HeaderTimestamp), r.Header.Get(HeaderSignature), b, now, 5*time.Minute); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		bodies = append(bodies, m)
	}))
	defer srv.Close()
	wh, err := NewWebhook(srv.URL+"/hook", secret, srv.Client(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	lb, _ := NewLinkBase("https://em.lab.example")
	d := &Dispatcher{Min: Info, Sinks: []Sink{wh}, Links: lb}
	if res, err := d.Dispatch(ctx, history(t), &State{Version: 1}); err != nil || res.Sent != 4 {
		t.Fatalf("%+v %v", res, err)
	}
	ids := map[string]bool{}
	for _, a := range func() []Alert {
		var out []Alert
		for _, e := range history(t).Entries {
			out = append(out, FromEntry(e)...)
		}
		return out
	}() {
		ids[a.ID] = true
	}
	for i, b := range bodies {
		link, _ := b["link"].(string)
		if !strings.HasPrefix(link, "https://em.lab.example/") || b["schema"] != Schema || !ids[b["id"].(string)] {
			t.Errorf("body %d: link %q schema %v id %v", i, link, b["schema"], b["id"])
		}
	}
	bodies = nil
	if _, err := (&Dispatcher{Min: Info, Sinks: []Sink{wh}}).Dispatch(ctx, history(t), &State{Version: 1}); err != nil {
		t.Fatal(err)
	}
	for _, b := range bodies {
		if _, ok := b["link"]; ok {
			t.Errorf("link without a base URL: %v", b)
		}
	}
}

func TestLinkInChatAndEmail(t *testing.T) {
	lb, _ := NewLinkBase("https://em.lab.example")
	a := lb.Apply(FromEntry(history(t).Entries[2])[0])
	if txt := SlackMessage(a)["text"]; !strings.Contains(txt, "• Open in EvidenceMesh: https://em.lab.example/drift/issue?stream=") ||
		!strings.Contains(txt, "&amp;signature=") {
		t.Errorf("slack text %q", txt)
	}
	card := TeamsMessage(a)["attachments"].([]any)[0].(map[string]any)["content"].(map[string]any)
	acts, _ := card["actions"].([]any)
	if len(acts) != 1 || acts[0].(map[string]any)["url"] != a.Link || acts[0].(map[string]any)["type"] != "Action.OpenUrl" {
		t.Errorf("teams actions %v", card["actions"])
	}
	if _, body := emailText(a); !strings.Contains(body, "Open in EvidenceMesh: "+a.Link) {
		t.Errorf("email body %q", body)
	}
	if line := textLine(a); !strings.Contains(line, ", "+a.Link+"]") {
		t.Errorf("text line %q", line)
	}
	for _, ch := range Channels {
		if v, err := Lint(a, ch); err != nil || len(v) != 0 {
			t.Errorf("%s: %v %v", ch, v, err)
		}
	}
	plain := FromEntry(history(t).Entries[2])[0]
	if _, ok := TeamsMessage(plain)["attachments"].([]any)[0].(map[string]any)["content"].(map[string]any)["actions"]; ok {
		t.Error("teams action without a link")
	}
}

func watchEvents() []WatchEvent {
	return []WatchEvent{
		{Seq: 0, Hash: strings.Repeat("a", 64), Source: "admin-reports-discovery", Providers: []string{"gmail", "gdrive"},
			URL: "https://www.googleapis.com/discovery/v1/apis/admin/reports_v1/rest", State: WatchFailing,
			At: "2026-12-18T07:00:00Z", FailingSince: "2026-12-18T07:00:00Z", Error: "fetch: HTTP 503"},
		{Seq: 1, Hash: strings.Repeat("b", 64), Source: "admin-reports-discovery", Providers: []string{"gmail", "gdrive"},
			URL: "https://www.googleapis.com/discovery/v1/apis/admin/reports_v1/rest", State: WatchRecovered,
			At: "2026-12-18T10:00:00Z", FailingSince: "2026-12-18T07:00:00Z", Failures: 3},
	}
}

// FR-WAT-01: each source event is one ops alert, delivered once through the sinks with its own
// cursor; a later dispatch sends nothing again, and a rewritten event log is refused.
func TestDispatchWatchOncePerEvent(t *testing.T) {
	clk := newFakeClock()
	m := &memSink{fails: 1} // the first attempt fails, the retry within the dispatch delivers
	d, _ := newDispatcher(t, clk, m)
	evs := watchEvents()
	st := &State{Version: 1}
	if res, err := d.DispatchWatch(ctx, evs[:1], st); err != nil || res.Sent != 1 || res.Attempts != 2 || st.Next != 1 || len(m.got) != 1 {
		t.Fatalf("retried dispatch %+v %v %+v", res, err, st)
	}
	st = &State{Version: 1}
	m2 := &memSink{}
	d2, _ := newDispatcher(t, clk, m2)
	res, err := d2.DispatchWatch(ctx, evs, st)
	if err != nil || res.Sent != 2 || st.Next != 2 || st.HeadHash != evs[1].Hash {
		t.Fatalf("dispatch %+v %v %+v", res, err, st)
	}
	f, r := m2.got[0], m2.got[1]
	if f.Kind != KindWatch || f.Severity != "medium" || f.Stream != WatchStream || f.LedgerSeq != -1 || f.EntryHash != evs[0].Hash ||
		f.Watch == nil || f.Watch.Source != "admin-reports-discovery" || !strings.Contains(f.Summary, "failing since 2026-12-18T07:00:00Z: fetch: HTTP 503") {
		t.Errorf("failing alert %+v %+v", f, f.Watch)
	}
	if r.Severity != "info" || !strings.Contains(r.Summary, "recovered after 3 failed poll(s)") || r.ID == f.ID {
		t.Errorf("recovered alert %+v", r)
	}
	if res, _ := d2.DispatchWatch(ctx, evs, st); res.Sent != 0 || len(m2.got) != 2 {
		t.Errorf("second dispatch sent again: %+v", res)
	}
	// The same event gives the same alert ID (receivers deduplicate on it).
	if FromWatchEvent(evs[0]).ID != f.ID {
		t.Error("alert ID not deterministic")
	}
	bad := watchEvents()
	bad[1].Hash = strings.Repeat("c", 64)
	if _, err := d2.DispatchWatch(ctx, bad, st); !errors.Is(err, ErrSourceEventsReplaced) {
		t.Errorf("rewritten event log: %v", err)
	}
	if _, err := d2.DispatchWatch(ctx, evs[:1], st); !errors.Is(err, ErrSourceEventsReplaced) {
		t.Errorf("shortened event log: %v", err)
	}
}

func TestWatchAlertChannelsAndRoutes(t *testing.T) {
	a := FromWatchEvent(watchEvents()[0])
	for _, ch := range Channels {
		if v, err := Lint(a, ch); err != nil || len(v) != 0 {
			t.Errorf("%s: %v %v", ch, v, err)
		}
	}
	txt := SlackMessage(a)["text"]
	for _, want := range []string{"• Source: admin-reports-discovery", "• Failing since: 2026-12-18T07:00:00Z", "• Error: fetch: HTTP 503", "• Source URL: https://www.googleapis.com/"} {
		if !strings.Contains(txt, want) {
			t.Errorf("slack text lacks %q: %s", want, txt)
		}
	}
	if strings.Contains(txt, "Ledger entry") {
		t.Error("a watch alert names a ledger entry")
	}
	if line := textLine(a); !strings.Contains(line, "[id "+a.ID+", source event 0]") {
		t.Errorf("text line %q", line)
	}
	mk := func(m Match) *Routed {
		r, err := NewRouted("r", m, &memSink{})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if !mk(Match{Kinds: []string{KindWatch}}).Matches(a) || !mk(Match{Providers: []string{"gdrive"}}).Matches(a) {
		t.Error("watch alert not matched by kind or provider")
	}
	if mk(Match{Providers: []string{"m365"}}).Matches(a) || mk(Match{EvidenceTypes: []string{"mail"}}).Matches(a) ||
		mk(Match{Streams: []string{"*/*/*/*"}}).Matches(a) || mk(Match{Kinds: []string{KindDrift}}).Matches(a) {
		t.Error("watch alert matched a filter it does not meet")
	}
	// The error text is verbatim: a forbidden term in it does not stop the alert, one in
	// EvidenceMesh's own text would.
	ev := watchEvents()[0]
	ev.Error = "HTTP 410: this API is no longer validated"
	if v, _ := Lint(FromWatchEvent(ev), ChannelJSON); len(v) != 0 {
		t.Errorf("verbatim error linted: %v", v)
	}
}

// Redeliver finds a failed watch-source delivery in the source events.
func TestRedeliverWatchAlert(t *testing.T) {
	clk := newFakeClock()
	m := &memSink{fails: 100}
	d, _ := newDispatcher(t, clk, &permanentSink{memSink: m})
	evs := watchEvents()
	res, err := d.DispatchWatch(ctx, evs[:1], &State{Version: 1})
	if err != nil || len(res.Failed) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	m.fails = 0
	d.WatchEvents = evs
	lb, _ := NewLinkBase("https://em.lab.example")
	d.Links = lb
	l, _ := drift.NewLedger(drift.DefaultPolicy)
	sum, err := d.Redeliver(ctx, l, res.Failed[0].DeliveryID)
	if err != nil || sum.State != StateDelivered || len(m.got) != 1 || m.got[0].Link != "https://em.lab.example/changes?source=admin-reports-discovery" {
		t.Fatalf("redeliver %+v %v %+v", sum, err, m.got)
	}
}

// permanentSink fails with a non-retryable error while its memSink fails.
type permanentSink struct{ *memSink }

func (p *permanentSink) Send(c context.Context, a Alert) error {
	if err := p.memSink.Send(c, a); err != nil {
		return Permanent(err)
	}
	return nil
}
