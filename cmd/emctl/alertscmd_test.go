package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
	code, out, e := runCLI("alerts", "--store", store, "--webhook", down.URL, "--retries", "2", "--retry-base", "1ms")
	if code != 1 || !strings.Contains(e, "503") || strings.Count(out, "http-5xx 503") != 3 || !strings.Contains(out, "attempt 3 deferred") {
		t.Fatalf("receiver down: %d %q\n%s", code, e, out)
	}
	down.Close()
	code, out, _ = runCLI("alerts", "--store", store, "--min-severity", "info")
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
		{"alerts", "--store", store, "--retries", "-1"},
		{"alerts", "--store", store, "--retry-base", "0s"},
		{"alerts", "--store", store, "--webhook", "http://example.com/h"},
		{"alerts", "--store", store, "--webhook", "https://example.com/h", "--secret-env", "EM_UNSET_SECRET_VAR"},
		{"schedule", "--spec", spec, "--store", store, "--once", "--alerts", "--alert-min-severity", "urgent"},
		{"alerts", "--store", store, "--chat", "slack", "--chat-url-env", "EM_UNSET_CHAT_URL"},
		{"alerts", "--store", store, "--chat", "discord"},
		{"alerts", "--store", store, "--email-to", "b@lab.example", "--email-from", "a@lab.example"},
		{"alerts", "--store", store, "--email-to", "b@lab.example", "--email-from", "a@lab.example", "--smtp-addr", "127.0.0.1:1", "--smtp-user", "u", "--smtp-password-env", "EM_UNSET_SMTP_PW"},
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

// `emctl alerts --email-to` sends one message per alert to every recipient through the SMTP
// server (here a plain-text loopback responder, which the sink allows only on loopback).
// plainSMTP is a loopback SMTP responder without TLS (allowed to loopback only). It records the
// messages and the number of RCPT commands.
type plainSMTP struct {
	addr  string
	mu    sync.Mutex
	rcpts int
	msgs  []string
}

func (s *plainSMTP) received() (msgs []string, rcpts int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.msgs...), s.rcpts
}

func startPlainSMTP(t *testing.T) *plainSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s := &plainSMTP{addr: ln.Addr().String()}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				_, _ = io.WriteString(c, "220 test\r\n")
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					switch strings.ToUpper(strings.Fields(l + " x")[0]) {
					case "DATA":
						_, _ = io.WriteString(c, "354 send\r\n")
						var b strings.Builder
						for {
							if l, err = r.ReadString('\n'); err != nil {
								return
							}
							if l == ".\r\n" {
								break
							}
							b.WriteString(l)
						}
						s.mu.Lock()
						s.msgs = append(s.msgs, b.String())
						s.mu.Unlock()
						_, _ = io.WriteString(c, "250 queued\r\n")
					case "RCPT":
						s.mu.Lock()
						s.rcpts++
						s.mu.Unlock()
						_, _ = io.WriteString(c, "250 ok\r\n")
					case "QUIT":
						_, _ = io.WriteString(c, "221 bye\r\n")
						return
					default:
						_, _ = io.WriteString(c, "250 ok\r\n")
					}
				}
			}(c)
		}
	}()
	return s
}

func TestAlertsEmail(t *testing.T) {
	srv := startPlainSMTP(t)
	dir := t.TempDir()
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	store := filepath.Join(dir, "store")
	if code, _, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z"); code != 0 {
		t.Fatal(e)
	}
	code, out, e := runCLI("alerts", "--store", store, "--email-to", "dfir@lab.example, qa@lab.example", "--email-from", "alerts@lab.example", "--smtp-addr", srv.addr)
	if code != 0 || !strings.Contains(out, "ALERT") {
		t.Fatalf("alerts: %d %s\n%s", code, e, out)
	}
	if msgs, rcpts := srv.received(); len(msgs) == 0 || rcpts != 2*len(msgs) {
		t.Errorf("%d messages, %d recipients", len(msgs), rcpts)
	}
}

func TestAlertRoutes(t *testing.T) {
	var mu sync.Mutex
	var cards int
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		cards++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer chat.Close()
	chatCards := func() int { mu.Lock(); defer mu.Unlock(); return cards }
	smtp := startPlainSMTP(t)
	t.Setenv("EM_TEST_ROUTE_CHAT_URL", chat.URL+"/hook?token=ROUTESECRET")

	dir := t.TempDir()
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	store := filepath.Join(dir, "store")
	routes := filepath.Join(dir, "routes.yaml")
	if err := os.WriteFile(routes, []byte(`version: 1
routes:
  - name: confirmed-mail
    match: {kinds: [drift], states: [confirmed]}
    email: {to: [dfir@lab.example, qa@lab.example]}
  - name: chat-all
    chat: {format: slack, urlEnv: EM_TEST_ROUTE_CHAT_URL}
  - name: m365-only
    match: {providers: [m365]}
    email: {to: [m365@lab.example]}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	mail := []string{"--alert-email-from", "alerts@lab.example", "--alert-smtp-addr", smtp.addr}

	// First run: drift suspected. It goes to the chat route only.
	args := append([]string{"schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z", "--alert-routes", routes}, mail...)
	if code, out, e := runCLI(args...); code != 0 || !strings.Contains(out, "ALERT low    drift") {
		t.Fatalf("schedule: %d %s\n%s", code, e, out)
	}
	if msgs, _ := smtp.received(); chatCards() != 1 || len(msgs) != 0 {
		t.Fatalf("after suspected: %d cards, %d mails", chatCards(), len(msgs))
	}
	// Second run without alerts: the confirmation is pending.
	if code, _, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:15:00Z"); code != 0 {
		t.Fatal(e)
	}
	plain := []string{"alerts", "--store", store, "--routes", routes, "--email-from", "alerts@lab.example", "--smtp-addr", smtp.addr}
	// Dry run: shows the routes, sends nothing, moves nothing.
	for i := 0; i < 2; i++ {
		code, out, e := runCLI(append(plain, "--dry-run")...)
		if code != 0 || !strings.Contains(out, "high   drift sim/chat/sim-chat-core/sim-list-all -> route confirmed-mail (email "+smtp.addr+"), route chat-all (") ||
			!strings.Contains(out, "1 alert(s) pending; nothing sent") || strings.Contains(out, "m365-only") {
			t.Fatalf("dry run: %d %q %q", code, out, e)
		}
	}
	if msgs, _ := smtp.received(); chatCards() != 1 || len(msgs) != 0 {
		t.Fatalf("dry run sent: %d cards, %d mails", chatCards(), len(msgs))
	}
	code, out, e := runCLI(plain...)
	if code != 0 || !strings.Contains(out, "1 alert(s) sent") || strings.Contains(out+e, "ROUTESECRET") {
		t.Fatalf("alerts: %d %q %q", code, out, e)
	}
	if msgs, rcpts := smtp.received(); chatCards() != 2 || len(msgs) != 1 || rcpts != 2 {
		t.Fatalf("after confirmed: %d cards, %d mails, %d recipients", chatCards(), len(msgs), rcpts)
	}

	// Configuration errors are refused before anything is sent.
	t.Setenv("EM_TEST_ROUTE_CHAT_URL", "")
	if code, _, e := runCLI(plain...); code != 1 || !strings.Contains(e, `route "chat-all"`) || !strings.Contains(e, "EM_TEST_ROUTE_CHAT_URL") {
		t.Errorf("missing chat URL: %d %q", code, e)
	}
	if code, _, e := runCLI("alerts", "--store", store, "--routes", filepath.Join(dir, "none.yaml")); code != 1 || e == "" {
		t.Errorf("missing routes file: %d %q", code, e)
	}
	if err := os.WriteFile(routes, []byte("version: 1\nroutes:\n  - name: hook\n    webhook: {url: 'https://siem.lab.example/x', secretEnv: EM_TEST_UNSET_SECRET}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("alerts", "--store", store, "--routes", routes); code != 1 || !strings.Contains(e, "EM_TEST_UNSET_SECRET") {
		t.Errorf("missing webhook secret: %d %q", code, e)
	}
	t.Setenv("EM_TEST_SET_SECRET", testSecret)
	if err := os.WriteFile(routes, []byte("version: 1\nroutes:\n  - name: hook\n    webhook: {url: 'http://siem.lab.example/x', secretEnv: EM_TEST_SET_SECRET}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("alerts", "--store", store, "--routes", routes); code != 1 || !strings.Contains(e, "https") {
		t.Errorf("plain http webhook: %d %q", code, e)
	}
}

func TestAlertsDeliveryTest(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
	}))
	defer hook.Close()
	smtp := startPlainSMTP(t)
	t.Setenv(defaultSecretEnv, testSecret)
	dir := t.TempDir()
	store := filepath.Join(dir, "store") // no ledger needed: a delivery test reads none
	routes := filepath.Join(dir, "routes.yaml")
	// The route only takes confirmed drift; a delivery test reaches it anyway.
	if err := os.WriteFile(routes, []byte("version: 1\nroutes:\n  - name: confirmed-mail\n    match: {kinds: [drift], states: [confirmed]}\n    email: {to: [dfir@lab.example]}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"alerts", "--store", store, "--test", "--webhook", hook.URL + "/hook", "--routes", routes,
		"--email-from", "alerts@lab.example", "--smtp-addr", smtp.addr}
	code, out, e := runCLI(args...)
	if code != 0 || !strings.Contains(out, "route confirmed-mail (email "+smtp.addr+"): ok") || !strings.Contains(out, "sent to 2 destination(s), 0 failed") {
		t.Fatalf("test: %d %q %q", code, out, e)
	}
	mu.Lock()
	if len(bodies) != 1 || !strings.Contains(bodies[0], `"kind":"test"`) || !strings.Contains(bodies[0], `"ledgerSeq":-1`) {
		t.Errorf("webhook bodies: %q", bodies)
	}
	mu.Unlock()
	msgs, _ := smtp.received()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "INFO test alert") || strings.Contains(msgs[0], "Ledger entry") {
		t.Errorf("mail: %q", msgs)
	}
	if _, err := os.Stat(filepath.Join(store, fileAlertState)); err == nil {
		t.Error("a delivery test wrote the alert cursor")
	}
	// A destination that fails is reported, the others are still tried, and the exit code is 1.
	bad := append(args[:len(args)-1:len(args)-1], "127.0.0.1:1")
	if code, out, e := runCLI(bad...); code != 1 || !strings.Contains(out, "FAILED") || !strings.Contains(out, "1 failed") || !strings.Contains(e, "confirmed-mail") {
		t.Errorf("failing destination: %d %q %q", code, out, e)
	}
	if code, _, e := runCLI("alerts", "--store", store, "--test"); code != 1 || !strings.Contains(e, "no destination") {
		t.Errorf("no destination: %d %q", code, e)
	}
	if code, _, e := runCLI("alerts", "--store", store, "--test", "--dry-run"); code != 1 || !strings.Contains(e, "not both") {
		t.Errorf("both: %d %q", code, e)
	}
}

// TestAlertsRoutesFileDestinations: the routes file can be written through the API (ADR-0023), so
// its webhooks reach public addresses only (ADR-0023 §5a): a route to the cloud metadata address
// or a private address is refused at connect time, not retried, and the output names no URL path,
// query or token (each line names the route's host, as every delivery line does). A local
// receiver written as loopback still works; --webhook, which only the operator can give, is not
// restricted this way.
func TestAlertsRoutesFileDestinations(t *testing.T) {
	var hits atomic.Int32
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1) }))
	defer hook.Close()
	t.Setenv(defaultSecretEnv, testSecret)
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	routes := filepath.Join(dir, "routes.yaml")
	body := "version: 1\nroutes:\n" +
		"  - name: metadata\n    webhook: {url: 'https://169.254.169.254/latest/meta-data/iam'}\n" +
		"  - name: private\n    webhook: {url: 'https://10.11.12.13/hook?token=SECRETTOKEN'}\n" +
		"  - name: local\n    webhook: {url: '" + hook.URL + "/hook'}\n"
	if err := os.WriteFile(routes, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, e := runCLI("alerts", "--store", store, "--test", "--routes", routes, "--retries", "3", "--retry-base", "1ms")
	if code != 1 || !strings.Contains(out, "2 failed") || hits.Load() != 1 {
		t.Fatalf("%d %q %q (local hits %d)", code, out, e, hits.Load())
	}
	for _, want := range []string{"route metadata", "route private", "destination refused"} {
		if !strings.Contains(out+e, want) {
			t.Errorf("output lacks %q: %q %q", want, out, e)
		}
	}
	for _, leak := range []string{"SECRETTOKEN", "meta-data", "/hook"} {
		if strings.Contains(out+e, leak) {
			t.Errorf("output names %q: %q %q", leak, out, e)
		}
	}
}

// A receiver that refuses (4xx) is not retried: the delivery fails for good, shows as an ops
// alert and in `emctl alerts history`, and `emctl alerts redeliver` sends it again once the
// receiver is fixed. Neither the output nor the history holds the URL's token or the secret.
func TestAlertsHistoryAndRedeliver(t *testing.T) {
	var mu sync.Mutex
	refuse := true
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		keys = append(keys, r.Header.Get(alert.HeaderIdempotencyKey))
		if refuse {
			http.Error(w, "unknown hook "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()
	t.Setenv(defaultSecretEnv, testSecret)
	dir := t.TempDir()
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	store := filepath.Join(dir, "store")
	if code, _, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z"); code != 0 {
		t.Fatal(e)
	}
	hook := srv.URL + "/hooks/SECRETPATHTOKEN"
	code, out, e := runCLI("alerts", "--store", store, "--webhook", hook, "--retry-base", "1ms")
	if code != 1 || !strings.Contains(out, "ALERT ops    delivery-failed") || !strings.Contains(e, "failed for good") {
		t.Fatalf("refused: %d %q\n%s", code, e, out)
	}
	mu.Lock()
	n := len(keys)
	mu.Unlock()
	if n == 0 || strings.Count(out, "attempt 1 failed (http-4xx 404") != n {
		t.Errorf("%d requests; a 4xx must not be retried:\n%s", n, out)
	}
	// The cursor moved on: nothing pending, nothing sent again.
	if code, out, _ := runCLI("alerts", "--store", store, "--webhook", hook); code != 0 || !strings.Contains(out, "0 delivery attempt(s)") {
		t.Errorf("after failure: %d %s", code, out)
	}
	code, hist, _ := runCLI("alerts", "history", "--store", store, "--state", "failed")
	if code != 0 || strings.Count(hist, "  failed  ") != n || !strings.Contains(hist, fmt.Sprintf("%d failed", n)) {
		t.Fatalf("history: %d\n%s", code, hist)
	}
	raw, _ := os.ReadFile(filepath.Join(store, alert.FileHistory))
	for _, s := range []string{out, hist, e, string(raw)} {
		if strings.Contains(s, "SECRETPATHTOKEN") || strings.Contains(s, testSecret) {
			t.Errorf("secret in output or history: %s", s)
		}
	}
	id := strings.Fields(hist)[0]
	mu.Lock()
	refuse = false
	mu.Unlock()
	if code, out, e := runCLI("alerts", "redeliver", "--store", store, "--delivery", id, "--webhook", hook); code != 0 || !strings.Contains(out, "delivered (attempt 2)") {
		t.Fatalf("redeliver: %d %q %s", code, e, out)
	}
	mu.Lock()
	if keys[len(keys)-1] != `"`+id+`"` {
		t.Errorf("redelivery key %s, want %s", keys[len(keys)-1], id)
	}
	mu.Unlock()
	code, out, _ = runCLI("alerts", "history", "--store", store, "--delivery", id, "--attempts", "--json")
	var got struct{ Attempts []alert.Attempt }
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil || len(got.Attempts) != 2 || got.Attempts[1].Outcome != alert.OutcomeDelivered {
		t.Errorf("attempts json: %d %v %s", code, err, out)
	}
	for _, args := range [][]string{
		{"alerts", "redeliver", "--store", store, "--delivery", id, "--webhook", hook},     // already delivered
		{"alerts", "redeliver", "--store", store, "--delivery", id},                        // destination not configured
		{"alerts", "redeliver", "--store", store, "--delivery", "nope", "--webhook", hook}, // unknown
		{"alerts", "history", "--store", store, "--state", "lost"},
	} {
		if code, _, _ := runCLI(args...); code != 1 {
			t.Errorf("%v: code %d, want 1", args, code)
		}
	}
	for _, args := range [][]string{{"alerts", "history", "x"}, {"alerts", "redeliver", "--store", store}} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: code %d, want 2", args, code)
		}
	}
}

// FR-WAT-01 and FR-ALR-02 through the CLI: a failing change-watcher source becomes one ops alert
// (not one per poll), a recovery one more; with --app-url every alert carries its web app link.
func TestAlertsWatchSourceAndAppURL(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]any
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if err := alert.VerifySignature([]byte(testSecret), r.Header.Get(alert.HeaderTimestamp), r.Header.Get(alert.HeaderSignature), b, time.Now(), time.Minute); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		mu.Lock()
		got = append(got, m)
		mu.Unlock()
	}))
	defer hook.Close()
	var failing atomic.Bool
	failing.Store(true)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if failing.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"revision":"1","resources":{}}`))
	}))
	defer src.Close()
	t.Setenv(defaultSecretEnv, testSecret)
	dir := t.TempDir()
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	store := filepath.Join(dir, "store")
	if code, _, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", "2026-12-15T09:00:00Z"); code != 0 {
		t.Fatal(e)
	}
	sources := filepath.Join(dir, "sources.yaml")
	if err := os.WriteFile(sources, []byte("apiVersion: evidencemesh.io/v1\nkind: WatchSources\nspec:\n  sources:\n"+
		"    - {id: admin-reports-discovery, providers: [gmail], kind: json-spec, url: \""+src.URL+"/reports\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	watchDir := filepath.Join(store, "watch") // the default --watch-dir of emctl alerts
	for i := 0; i < 3; i++ {
		if code, out, _ := runCLI("watch", "poll", "--sources", sources, "--dir", watchDir); code != 1 || !strings.Contains(out, "FAILED") {
			t.Fatalf("poll %d: %d %s", i, code, out)
		}
	}
	alerts := func() (int, string) {
		code, out, e := runCLI("alerts", "--store", store, "--min-severity", "info", "--webhook", hook.URL, "--app-url", "https://em.lab.example/")
		return code, out + e
	}
	if code, out := alerts(); code != 0 || !strings.Contains(out, "watch-source (change watcher)") {
		t.Fatalf("alerts: %d %s", code, out)
	}
	mu.Lock()
	var watchAlerts, drifts int
	for _, m := range got {
		link, _ := m["link"].(string)
		switch m["kind"] {
		case alert.KindWatch:
			watchAlerts++
			if link != "https://em.lab.example/changes?source=admin-reports-discovery" || m["severity"] != "medium" {
				t.Errorf("watch alert %v", m)
			}
		case alert.KindDrift:
			drifts++
			if !strings.HasPrefix(link, "https://em.lab.example/drift/issue?stream=") {
				t.Errorf("drift alert link %q", link)
			}
		}
	}
	mu.Unlock()
	if watchAlerts != 1 || drifts == 0 {
		t.Fatalf("%d watch alerts (want 1 for 3 failed polls), %d drift alerts", watchAlerts, drifts)
	}
	// Nothing again; then the source recovers: one info alert.
	if code, out := alerts(); code != 0 || !strings.Contains(out, " 0 alert(s) sent") {
		t.Fatalf("repeat: %d %s", code, out)
	}
	failing.Store(false)
	if code, out, e := runCLI("watch", "poll", "--sources", sources, "--dir", watchDir); code != 0 {
		t.Fatalf("recovered poll: %d %s %s", code, out, e)
	}
	if code, out := alerts(); code != 0 || !strings.Contains(out, "recovered after 3 failed poll(s)") {
		t.Fatalf("recovery: %d %s", code, out)
	}
	if code, _, _ := runCLI("alerts", "--store", store, "--app-url", "ftp://x"); code != 1 {
		t.Error("bad --app-url accepted")
	}
}
