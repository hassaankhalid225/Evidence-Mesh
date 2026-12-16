package alert

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

// everyAlertKind returns one alert of each kind and drift state the code can produce: drift
// transitions to every state (with and without our own configuration change), every gap reason
// (with a verbatim detail that uses a forbidden word), a seed-incomplete run and a delivery test.
func everyAlertKind(t *testing.T) []Alert {
	t.Helper()
	var out []Alert
	h := strings.Repeat("ab", 32)
	seq := 0
	add := func(o drift.Observation, evs ...drift.Event) {
		seq++
		out = append(out, FromEntry(drift.Entry{Seq: seq, Hash: h, Observation: o, Events: evs})...)
	}
	for _, to := range []drift.Status{drift.Suspected, drift.Confirmed, drift.Flaky, drift.Resolved, drift.Status("odd")} {
		for _, cfg := range [][]string{nil, {"collector", "recipe"}} {
			o := run(1, "COMP-004|msg-7")
			add(o, drift.Event{Stream: stream, Signature: "COMP-004|msg-7", Rule: "COMP-004", From: drift.Suspected, To: to,
				RunID: o.RunID, At: o.At, ConfigChanged: cfg})
		}
	}
	for _, reason := range []string{drift.GapMissed, drift.GapSkipped, drift.GapFailed} {
		// The detail is recorded verbatim (here: a provider's error text); it may quote any word.
		add(drift.GapObservation(stream, at(3), drift.Gap{From: at(3), To: at(4), Slots: 2, Reason: reason,
			Detail: "provider said: tenant is not certified for this API; token guaranteed until 10:00"}))
	}
	o := run(2, "COMP-001|inbox|m2||")
	o.Verdict = reconcile.SeedIncomplete
	o.SeedIncomplete = []string{"a1", "a2", "a3", "a4", "a5", "m2"}
	add(o)
	out = append(out, TestAlert(time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)))
	if len(out) != 10+3+1+1 {
		t.Fatalf("%d alerts", len(out))
	}
	return out
}

// The real alert texts pass the wording lint in every channel.
func TestAlertWordingPassesInEveryChannel(t *testing.T) {
	for _, a := range everyAlertKind(t) {
		for _, ch := range Channels {
			v, err := Lint(a, ch)
			if err != nil || len(v) != 0 {
				t.Errorf("%s %s (%s): %v %+v", a.Kind, a.Summary, ch, err, v)
			}
		}
	}
	if _, err := Lint(TestAlert(time.Now()), "pager"); err == nil {
		t.Error("unknown channel accepted")
	}
}

// A forbidden term in EvidenceMesh's own alert text is found in every channel's rendering, also
// when an earlier fact holds a negation word, and a verbatim gap detail is not.
func TestAlertWordingFlagsForbiddenTerms(t *testing.T) {
	mutations := map[string]func(a *Alert){
		"summary": func(a *Alert) { a.Summary = "The collection method is validated." },
		"note":    func(a *Alert) { a.Note = "These test results are court-approved." },
		"stream":  func(a *Alert) { a.Stream = "certified stream" },
	}
	for name, mutate := range mutations {
		for _, base := range everyAlertKind(t) {
			a := base
			mutate(&a)
			for _, ch := range Channels {
				if name == "note" && ch == ChannelText {
					continue // the text sink's one line does not carry the note
				}
				v, err := Lint(a, ch)
				if err != nil || len(v) == 0 {
					t.Errorf("%s in a %s alert not flagged in %s: %v", name, a.Kind, ch, err)
				}
			}
		}
	}
	// The seed alert's facts say "not proven present": that negation must not excuse a term in a
	// later fact.
	for _, a := range everyAlertKind(t) {
		if a.Kind != KindSeed {
			continue
		}
		a.ID = "court-approved"
		for _, ch := range []string{ChatSlack, ChannelEmail} {
			if v, _ := Lint(a, ch); len(v) == 0 {
				t.Errorf("%s: a negation on one line excused a term on another", ch)
			}
		}
	}
}

// Each sink refuses an alert with forbidden wording before anything leaves the system, as a
// permanent failure (class "rejected").
func TestSinksRefuseForbiddenWording(t *testing.T) {
	bad := TestAlert(time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC))
	bad.Summary = "Delivery test: your collection is admissible."
	refused := func(name string, err error) {
		t.Helper()
		var we *wording.Error
		if err == nil || !errors.As(err, &we) || we.Violations[0].Term != "admissible" {
			t.Errorf("%s: not refused for wording: %v", name, err)
			return
		}
		if class, _, retry, _ := Classify(err); class != ClassRejected || retry {
			t.Errorf("%s: class %s retry %v", name, class, retry)
		}
	}

	rc := newReceiver(t)
	refused("webhook", webhookTo(t, rc, "/h").Send(ctx, bad))
	if rc.count() != 0 {
		t.Error("webhook: a refused alert reached the receiver")
	}
	for _, format := range []string{ChatSlack, ChatTeams} {
		srv, got := chatReceiver(t, http.StatusOK)
		c, err := NewChat(format, srv.URL, srv.Client())
		if err != nil {
			t.Fatal(err)
		}
		refused(format, c.Send(ctx, bad))
		if len(got()) != 0 {
			t.Errorf("%s: a refused alert reached the receiver", format)
		}
	}
	_, err := EmailMessage(bad, "alerts@lab.example", []string{"dfir@lab.example"}, time.Now())
	refused("email", err)
	em, err := NewEmail(EmailConfig{Addr: "127.0.0.1:1", From: "alerts@lab.example", To: []string{"dfir@lab.example"}})
	if err != nil {
		t.Fatal(err)
	}
	refused("email sink", em.Send(ctx, bad)) // refused before any connection is made
	var txt, jl bytes.Buffer
	refused("text", TextSink{&txt}.Send(ctx, bad))
	refused("jsonl", JSONLSink{&jl}.Send(ctx, bad))
	if txt.Len() != 0 || jl.Len() != 0 {
		t.Error("local sink wrote a refused alert")
	}

	// Through the dispatcher the refusal is a terminally failed delivery in the history.
	d, _ := newDispatcher(t, newFakeClock(), webhookTo(t, rc, "/h"))
	refused("dispatcher", d.SendTest(ctx, bad, d.Sinks[0]))
	as := readAll(t, d)
	if len(as) != 1 || as[0].Outcome != OutcomeFailed || as[0].ErrorClass != ClassRejected || !strings.Contains(as[0].Error, "admissible") {
		t.Errorf("history %+v", as)
	}
	if rc.count() != 0 {
		t.Error("dispatcher: a refused alert reached the receiver")
	}

	// The same alert with its own wording sends.
	good := TestAlert(time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC))
	if err := webhookTo(t, rc, "/h").Send(ctx, good); err != nil || rc.count() != 1 {
		t.Errorf("good alert: %v (%d requests)", err, rc.count())
	}
}

// The weekly report email (Email.SendMail, MailMessage) refuses a subject or text with forbidden
// wording.
func TestMailMessageRefusesForbiddenWording(t *testing.T) {
	for _, mutate := range []func(m *Mail){
		func(m *Mail) { m.Subject = "Weekly report: every stream certified" },
		func(m *Mail) { m.Text += "\nThe collection methods are validated.\n" },
	} {
		m := testMail()
		mutate(&m)
		var we *wording.Error
		if _, err := MailMessage(m, "r@lab.example", []string{"d@lab.example"}, mailNow); !errors.As(err, &we) {
			t.Errorf("not refused: %v", err)
		}
	}
	if _, err := MailMessage(testMail(), "r@lab.example", []string{"d@lab.example"}, mailNow); err != nil {
		t.Errorf("the test mail is refused: %v", err)
	}
}
