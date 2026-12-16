package alert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoutedFilters(t *testing.T) {
	// history: suspected (low), confirmed (high), gap missed (medium), resolved (info).
	all := func(m Match) []string {
		t.Helper()
		sink := &memSink{}
		r, err := NewRouted("r", m, sink)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Dispatch(ctx, history(t), &State{Version: 1}, Info, []Sink{r}); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, a := range sink.got {
			s := a.Kind
			if a.Drift != nil {
				s += ":" + string(a.Drift.To)
			}
			got = append(got, s)
			if !r.Matches(a) {
				t.Errorf("delivered alert does not match: %+v", a)
			}
		}
		return got
	}
	for name, tc := range map[string]struct {
		m    Match
		want string
	}{
		"everything":         {Match{}, "drift:suspected drift:confirmed gap drift:resolved"},
		"confirmed only":     {Match{States: []string{"confirmed"}, Kinds: []string{"drift"}}, "drift:confirmed"},
		"states keep gaps":   {Match{States: []string{"confirmed"}}, "drift:confirmed gap"},
		"gaps":               {Match{Kinds: []string{"gap"}}, "gap"},
		"min medium":         {Match{MinSeverity: "medium"}, "drift:confirmed gap"},
		"provider":           {Match{Providers: []string{"sim"}}, "drift:suspected drift:confirmed gap drift:resolved"},
		"other provider":     {Match{Providers: []string{"m365"}}, ""},
		"evidence type":      {Match{EvidenceTypes: []string{"chat"}, MinSeverity: "high"}, "drift:confirmed"},
		"other type":         {Match{EvidenceTypes: []string{"mail"}}, ""},
		"stream glob":        {Match{Streams: []string{"sim/chat/*/*"}, Kinds: []string{"gap"}}, "gap"},
		"glob stops at a /":  {Match{Streams: []string{"sim/*"}}, ""},
		"one of two globs":   {Match{Streams: []string{"m365/*/*/*", "sim/chat/sim-chat-core/sim-list-all"}, States: []string{"resolved"}, Kinds: []string{"drift"}}, "drift:resolved"},
		"AND across filters": {Match{Providers: []string{"sim"}, Kinds: []string{"gap"}, MinSeverity: "high"}, ""},
	} {
		if got := strings.Join(all(tc.m), " "); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	r, _ := NewRouted("ops", Match{}, &memSink{})
	if r.Name() != "route ops (mem)" {
		t.Errorf("name %q", r.Name())
	}
	for _, bad := range []Match{
		{Kinds: []string{"run"}}, {States: []string{"open"}}, {MinSeverity: "urgent"},
		{Providers: []string{"M365"}}, {EvidenceTypes: []string{"a/b"}}, {Streams: []string{"["}}, {Streams: []string{""}},
	} {
		if _, err := NewRouted("x", bad, &memSink{}); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestRoutedFailureHoldsCursor(t *testing.T) {
	// A matching route that fails stops delivery like any sink; a route that does not match the
	// alert never holds the cursor back.
	down := &memSink{fails: 100}
	gapsOnly, _ := NewRouted("gaps", Match{Kinds: []string{"gap"}}, down)
	st := &State{Version: 1}
	res, err := Dispatch(ctx, history(t), st, Info, []Sink{gapsOnly})
	if err == nil || !strings.Contains(err.Error(), "route gaps (mem)") || st.Next != 3 || res.Sent != 2 {
		t.Fatalf("res %+v next %d err %v", res, st.Next, err)
	}
}

func TestLoadRoutes(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) string {
		p := filepath.Join(dir, "routes.yaml")
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := `version: 1
routes:
  - name: dfir-email
    match: {providers: [m365], evidenceTypes: [mail], states: [confirmed, flaky], minSeverity: medium}
    email: {to: [dfir@lab.example]}
  - name: ops-slack
    match: {kinds: [gap]}
    chat: {format: slack, urlEnv: EVIDENCEMESH_OPS_SLACK_URL}
  - name: siem
    webhook: {url: "https://siem.lab.example/hook", secretEnv: EVIDENCEMESH_SIEM_SECRET}
`
	r, err := LoadRoutes(write(good))
	if err != nil || len(r.Routes) != 3 || r.Routes[0].Email.To[0] != "dfir@lab.example" || r.Routes[1].Chat.URLEnv != "EVIDENCEMESH_OPS_SLACK_URL" {
		t.Fatalf("%+v %v", r, err)
	}
	for name, bad := range map[string]string{
		"version":        "version: 2\nroutes: [{name: a, email: {to: [a@b.example]}}]\n",
		"no routes":      "version: 1\nroutes: []\n",
		"unknown field":  "version: 1\nroutes: [{name: a, email: {to: [a@b.example]}, secret: x}]\n",
		"bad name":       "version: 1\nroutes: [{name: A b, email: {to: [a@b.example]}}]\n",
		"duplicate":      "version: 1\nroutes: [{name: a, email: {to: [a@b.example]}}, {name: a, email: {to: [a@b.example]}}]\n",
		"no destination": "version: 1\nroutes: [{name: a}]\n",
		"two dests":      "version: 1\nroutes: [{name: a, email: {to: [a@b.example]}, chat: {format: slack, urlEnv: X}}]\n",
		"bad address":    "version: 1\nroutes: [{name: a, email: {to: ['A <a@b.example>']}}]\n",
		"no address":     "version: 1\nroutes: [{name: a, email: {to: []}}]\n",
		"chat format":    "version: 1\nroutes: [{name: a, chat: {format: irc, urlEnv: X}}]\n",
		"chat env":       "version: 1\nroutes: [{name: a, chat: {format: slack, urlEnv: 'https://hooks.slack.com/x'}}]\n",
		"webhook url":    "version: 1\nroutes: [{name: a, webhook: {secretEnv: X}}]\n",
		"secret env":     "version: 1\nroutes: [{name: a, webhook: {url: 'https://x.example', secretEnv: 'not-a-name'}}]\n",
		"bad match":      "version: 1\nroutes: [{name: a, match: {kinds: [run]}, email: {to: [a@b.example]}}]\n",
		"not yaml":       "version: [\n",
	} {
		if _, err := LoadRoutes(write(bad)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := LoadRoutes(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Error("missing file accepted")
	}
}

func TestTestAlert(t *testing.T) {
	now := mailNow
	a := TestAlert(now)
	if a.Kind != KindTest || a.Level() != Info || a.LedgerSeq != -1 || a.ID == TestAlert(now.Add(1)).ID || a.ID != TestAlert(now).ID {
		t.Fatalf("%+v", a)
	}
	for _, f := range facts(a) {
		if f[0] == "Ledger entry" {
			t.Error("a delivery test names a ledger entry")
		}
	}
	// A route filter would drop it; the destination takes it.
	sink := &memSink{}
	r, _ := NewRouted("r", Match{Kinds: []string{KindDrift}}, sink)
	if r.Matches(a) || r.Destination() != sink {
		t.Error("route and destination")
	}
}
