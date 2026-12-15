package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/alert"
)

// testSecret is a fixed, test-only webhook secret (not a credential).
var testSecret = strings.Repeat("test-only-", 4)

// The scheduler sends alerts after each job: suspected on the first pass, confirmed on the
// confirmation run, each exactly once, signed, to the webhook; `emctl alerts` then has nothing new.
func TestScheduleSendsAlerts(t *testing.T) {
	var mu sync.Mutex
	var ids []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := alert.VerifySignature([]byte(testSecret), r.Header.Get(alert.HeaderTimestamp), r.Header.Get(alert.HeaderSignature), b, time.Now(), time.Minute); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		mu.Lock()
		ids = append(ids, r.Header.Get(alert.HeaderID))
		mu.Unlock()
	}))
	defer srv.Close()
	t.Setenv("EM_TEST_SECRET", testSecret)
	dir := t.TempDir()
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	store := filepath.Join(dir, "store")
	flags := []string{"--alert-webhook", srv.URL, "--alert-secret-env", "EM_TEST_SECRET"}
	code, out, e := runCLI(append([]string{"schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z"}, flags...)...)
	if code != 0 || !strings.Contains(out, "ALERT low    drift") || !strings.Contains(out, "drift detected (suspected)") {
		t.Fatalf("first pass: %d %s\n%s", code, e, out)
	}
	code, out, e = runCLI(append([]string{"schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:15:00Z"}, flags...)...)
	if code != 0 || !strings.Contains(out, "ALERT high   drift") || strings.Contains(out, "drift detected (suspected)") {
		t.Fatalf("second pass: %d %s\n%s", code, e, out)
	}
	mu.Lock()
	n := len(ids)
	mu.Unlock()
	if n == 0 || n%2 != 0 { // each MEAN/COMP signature: one suspected, one confirmed
		t.Fatalf("%d webhook deliveries", n)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Errorf("alert %s delivered twice", id)
		}
		seen[id] = true
	}
	if code, out, _ := runCLI("alerts", "--store", store); code != 0 || !strings.Contains(out, "0 alert(s) sent") {
		t.Errorf("alerts after schedule: %d %s", code, out)
	}
}

func TestAlertsCommand(t *testing.T) {
	dir := t.TempDir()
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	store := filepath.Join(dir, "store")
	if code, _, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z"); code != 0 {
		t.Fatal(e)
	}
	// A receiver that is down: nothing is lost, the cursor stays.
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	t.Setenv(defaultSecretEnv, testSecret)
	if code, _, e := runCLI("alerts", "--store", store, "--webhook", down.URL); code != 1 || !strings.Contains(e, "503") {
		t.Fatalf("receiver down: %d %q", code, e)
	}
	down.Close()
	code, out, _ := runCLI("alerts", "--store", store, "--min-severity", "info")
	if code != 0 || !strings.Contains(out, "ALERT") || strings.Contains(out, " 0 alert(s) sent") {
		t.Fatalf("text alerts: %d %s", code, out)
	}
	// The ledger is replaced behind the cursor: refused, with advice.
	if err := os.WriteFile(filepath.Join(store, "ledger.jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("alerts", "--store", store); code != 1 || !strings.Contains(e, "rebuilt") {
		t.Errorf("replaced ledger: %d %q", code, e)
	}
	for _, args := range [][]string{
		{"alerts", "extra"},
	} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: code %d", args, code)
		}
	}
	for _, args := range [][]string{
		{"alerts", "--store", store, "--min-severity", "urgent"},
		{"alerts", "--store", store, "--webhook", "http://example.com/h"},
		{"alerts", "--store", store, "--webhook", "https://example.com/h", "--secret-env", "EM_UNSET_SECRET_VAR"},
		{"schedule", "--spec", spec, "--store", store, "--once", "--alerts", "--alert-min-severity", "urgent"},
		{"alerts", "--store", store, "--chat", "slack", "--chat-url-env", "EM_UNSET_CHAT_URL"},
		{"alerts", "--store", store, "--chat", "discord"},
	} {
		if code, _, _ := runCLI(args...); code != 1 {
			t.Errorf("%v: code %d, want 1", args, code)
		}
	}
}

// `emctl schedule --alert-chat teams` posts an Adaptive Card per alert to the URL taken from the
// environment, and the URL never appears in the output.
func TestScheduleChatAlerts(t *testing.T) {
	var mu sync.Mutex
	var cards int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), `"application/vnd.microsoft.card.adaptive"`) {
			http.Error(w, "not a card", http.StatusBadRequest)
			return
		}
		mu.Lock()
		cards++
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	t.Setenv(defaultChatURLEnv, srv.URL+"/invoke?sig=CHATSECRET")
	dir := t.TempDir()
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	store := filepath.Join(dir, "store")
	code, out, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z", "--alert-chat", "teams")
	if code != 0 || !strings.Contains(out, "ALERT low    drift") {
		t.Fatalf("schedule: %d %s\n%s", code, e, out)
	}
	mu.Lock()
	n := cards
	mu.Unlock()
	if n == 0 || strings.Contains(out+e, "CHATSECRET") {
		t.Errorf("%d cards; output mentions the URL: %v", n, strings.Contains(out+e, "CHATSECRET"))
	}
}
