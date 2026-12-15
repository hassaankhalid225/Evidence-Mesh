package alert

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// chatReceiver records the JSON bodies posted to it and answers with status.
func chatReceiver(t *testing.T, status int) (*httptest.Server, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			http.Error(w, "invalid_payload", http.StatusBadRequest)
			return
		}
		mu.Lock()
		got = append(got, m)
		mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []map[string]any { mu.Lock(); defer mu.Unlock(); return append([]map[string]any(nil), got...) }
}

func TestSlackChat(t *testing.T) {
	srv, got := chatReceiver(t, http.StatusOK)
	c, err := NewChat(ChatSlack, srv.URL+"/services/T0/B0/XXXX", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	c.interval = 0
	if c.Name() != "slack "+strings.TrimPrefix(srv.URL, "http://") {
		t.Errorf("name %q", c.Name())
	}
	res, err := Dispatch(ctx, history(t), &State{Version: 1}, Info, []Sink{c})
	if err != nil || res.Sent != 4 || len(got()) != 4 {
		t.Fatalf("dispatch: %+v %v (%d messages)", res, err, len(got()))
	}
	first := got()[0]
	if len(first) != 1 {
		t.Errorf("slack body has keys beyond text: %v", first)
	}
	text, _ := first["text"].(string)
	for _, want := range []string{"*EvidenceMesh LOW drift alert*", "• Rule: ", "• Signature: COMP-004|msg-7", "• Change: ", "• Alert ID: ", "_Test results"} {
		if !strings.Contains(text, want) {
			t.Errorf("slack text lacks %q:\n%s", want, text)
		}
	}
	gap, _ := got()[2]["text"].(string)
	if !strings.Contains(gap, "*EvidenceMesh MEDIUM gap alert*") || !strings.Contains(gap, "• Detail: scheduler down") {
		t.Errorf("gap text:\n%s", gap)
	}
}

func TestSlackEscapesControlCharacters(t *testing.T) {
	a := FromEntry(history(t).Entries[1])[0]
	a.Summary = "a <b> & <!channel>"
	text := SlackMessage(a)["text"]
	if strings.Contains(text, "<!channel>") || !strings.Contains(text, "a &lt;b&gt; &amp; &lt;!channel&gt;") {
		t.Errorf("not escaped:\n%s", text)
	}
	a.Summary = strings.Repeat("é", 3000)
	if n := len([]rune(SlackMessage(a)["text"])); n > 3000 {
		t.Errorf("long summary not clipped: %d runes", n)
	}
}

func TestTeamsChat(t *testing.T) {
	srv, got := chatReceiver(t, http.StatusAccepted)
	c, err := NewChat(ChatTeams, srv.URL+"/workflows/abc/triggers/manual/paths/invoke?sig=SECRET", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	c.interval = 0
	if _, err := Dispatch(ctx, history(t), &State{Version: 1}, Info, []Sink{c}); err != nil || len(got()) != 4 {
		t.Fatalf("dispatch: %v (%d messages)", err, len(got()))
	}
	m := got()[1] // the high (confirmed) drift alert
	if m["type"] != "message" {
		t.Fatalf("type %v", m["type"])
	}
	att := m["attachments"].([]any)[0].(map[string]any)
	if att["contentType"] != "application/vnd.microsoft.card.adaptive" || att["contentUrl"] != nil {
		t.Errorf("attachment %v", att)
	}
	card := att["content"].(map[string]any)
	if card["type"] != "AdaptiveCard" || card["version"] != "1.2" {
		t.Errorf("card %v", card)
	}
	body := card["body"].([]any)
	title := body[0].(map[string]any)
	if title["text"] != "EvidenceMesh HIGH drift alert" || title["color"] != "attention" {
		t.Errorf("title %v", title)
	}
	facts := body[2].(map[string]any)["facts"].([]any)
	if f := facts[0].(map[string]any); f["title"] != "Stream" || f["value"] != stream {
		t.Errorf("first fact %v", f)
	}
	if !strings.HasPrefix(body[3].(map[string]any)["text"].(string), "Test results") {
		t.Error("note missing")
	}
}

func TestChatFailuresAndValidation(t *testing.T) {
	a := FromEntry(history(t).Entries[1])[0]
	// Throttled: the status is reported, the URL (a credential) is not.
	srv, _ := chatReceiver(t, http.StatusTooManyRequests)
	c, _ := NewChat(ChatSlack, srv.URL+"/services/SECRETPATH", srv.Client())
	if err := c.Send(ctx, a); err == nil || !strings.Contains(err.Error(), "429") || strings.Contains(err.Error(), "SECRETPATH") {
		t.Errorf("throttled: %v", err)
	}
	gone, _ := NewChat(ChatTeams, "http://127.0.0.1:1/x?sig=SECRETSIG", &http.Client{Timeout: time.Second})
	if err := gone.Send(ctx, a); err == nil || strings.Contains(err.Error(), "SECRETSIG") {
		t.Errorf("unreachable: %v", err)
	}
	// Redirects are not followed.
	var hit bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer target.Close()
	redir := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusTemporaryRedirect))
	defer redir.Close()
	rc, _ := NewChat(ChatSlack, redir.URL, nil)
	if err := rc.Send(ctx, a); err == nil || hit {
		t.Errorf("redirect followed (hit %v, err %v)", hit, err)
	}
	if _, err := NewChat("discord", "https://example.com/x", nil); err == nil {
		t.Error("unknown format accepted")
	}
	for _, u := range []string{"http://hooks.slack.com/services/x", "https://u:p@example.com/x", "relative"} {
		if _, err := NewChat(ChatSlack, u, nil); err == nil || strings.Contains(err.Error(), u) {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func TestChatPacing(t *testing.T) {
	srv, got := chatReceiver(t, http.StatusOK)
	c, _ := NewChat(ChatTeams, srv.URL, srv.Client())
	c.interval = 50 * time.Millisecond
	a := FromEntry(history(t).Entries[1])[0]
	start := time.Now()
	for i := 0; i < 3; i++ {
		if err := c.Send(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 100*time.Millisecond || len(got()) != 3 {
		t.Errorf("3 messages in %v (%d received): not paced", d, len(got()))
	}
	// A cancelled context stops the wait.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	c.interval = time.Hour
	if err := c.Send(cctx, a); err == nil {
		t.Error("cancelled send succeeded")
	}
}
