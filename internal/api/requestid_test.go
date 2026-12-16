package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

// requestLines returns the request log lines (JSON handler) in the order they were written.
func requestLines(t *testing.T, log string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if m["msg"] == "request" {
			out = append(out, m)
		}
	}
	return out
}

// Every response carries a fresh X-Request-Id: data, 304, problem documents (whose requestId
// repeats it), the Host check's 403, the web app's files; and the request log line names it.
func TestRequestIDOnEveryResponse(t *testing.T) {
	ts := newTestStore(t)
	logs := &syncBuffer{}
	spa := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>app</title>")}}
	s := newServer(t, ts.root, Options{Logger: slog.New(slog.NewJSONHandler(logs, nil)), SPA: spa,
		AllowedHosts: []string{"example.com"}})
	runs := do(t, s, http.MethodGet, "/api/v1/runs", "Host", "example.com")
	cases := []struct {
		name   string
		method string
		target string
		hdr    []string
		status int
	}{
		{"success", http.MethodGet, "/api/v1/runs?limit=1", nil, http.StatusOK},
		{"health", http.MethodGet, "/api/v1/health", nil, http.StatusOK},
		{"not modified", http.MethodGet, "/api/v1/runs", []string{"If-None-Match", runs.Header().Get(headerETag)}, http.StatusNotModified},
		{"bad request", http.MethodGet, "/api/v1/runs?limit=0", nil, http.StatusBadRequest},
		{"not found", http.MethodGet, "/api/v1/nope", nil, http.StatusNotFound},
		{"read-only", http.MethodPost, "/api/v1/runs", nil, http.StatusMethodNotAllowed},
		{"web app", http.MethodGet, "/runs", nil, http.StatusOK},
		{"web app file missing", http.MethodGet, "/assets/missing.js", nil, http.StatusNotFound},
	}
	seen := map[string]string{}
	for _, c := range cases {
		rec := do(t, s, c.method, c.target, append([]string{"Host", "example.com"}, c.hdr...)...)
		if rec.Code != c.status {
			t.Fatalf("%s: status %d, want %d: %s", c.name, rec.Code, c.status, rec.Body.String())
		}
		rid := rec.Header().Get(headerRequestID)
		if !requestIDRE.MatchString(rid) {
			t.Fatalf("%s: X-Request-Id %q is not 32 lowercase hex digits", c.name, rid)
		}
		if prev, dup := seen[rid]; dup {
			t.Fatalf("%s: request ID %s already used by %s", c.name, rid, prev)
		}
		seen[rid] = c.name
		if strings.HasPrefix(rec.Header().Get("Content-Type"), "application/problem+json") {
			var p Problem
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.RequestID != rid {
				t.Fatalf("%s: problem requestId %q, want %q (%v)", c.name, p.RequestID, rid, err)
			}
		}
	}
	// The Host check answers before anything else, and still names the request.
	bad := do(t, s, http.MethodGet, "/api/v1/health", "Host", "evil.example")
	if p := problem(t, bad, http.StatusForbidden, ProblemHostNotAllowed); p.RequestID == "" {
		t.Fatal("Host check: problem without requestId")
	}

	// One request log line per request, in order, with the ID the client saw.
	lines := requestLines(t, logs.String())
	if want := 1 + len(cases) + 1; len(lines) != want {
		t.Fatalf("%d request log lines, want %d:\n%s", len(lines), want, logs.String())
	}
	for i, c := range cases {
		l := lines[i+1]
		rid, _ := l["request_id"].(string)
		if seen[rid] != c.name {
			t.Errorf("%s: log line %v names request %q (%s)", c.name, l, rid, seen[rid])
		}
		if l["method"] != c.method || l["status"] != float64(c.status) {
			t.Errorf("%s: log line %v, want method %s status %d", c.name, l, c.method, c.status)
		}
		if p, _ := l["path"].(string); strings.Contains(p, "?") {
			t.Errorf("%s: logged path %q holds the query string", c.name, p)
		}
	}
	if l := lines[len(lines)-1]; l["status"] != float64(http.StatusForbidden) || l["request_id"] != bad.Header().Get(headerRequestID) {
		t.Errorf("Host check: log line %v", l)
	}
}

// Request IDs are unique across many requests, also concurrent ones.
func TestRequestIDUnique(t *testing.T) {
	s := newServer(t, newTestStore(t).root, Options{})
	const n = 200
	ids := make(chan string, n)
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids <- get(t, s, "/api/v1/health").Header().Get(headerRequestID)
		}()
	}
	wg.Wait()
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		if !requestIDRE.MatchString(id) || seen[id] {
			t.Fatalf("request ID %q is malformed or repeated", id)
		}
		seen[id] = true
	}
}

// A client-supplied X-Request-Id is neither echoed nor logged, and the request log line holds
// no header, token, cookie or query string.
func TestRequestIDIgnoresClientAndLogsNoSecrets(t *testing.T) {
	logs := &syncBuffer{}
	s := newServer(t, newTestStore(t).root, Options{Logger: slog.New(slog.NewTextHandler(logs, nil))})
	const (
		clientID = "client-chosen-id\nlevel=ERROR msg=forged"
		token    = "emt_SECRETSECRETSECRETSECRETSECRETSECRETSECRE"
		cookie   = "__Host-em_session=SESSIONSECRET"
		query    = "code=AUTHCODESECRET&state=STATESECRET"
	)
	rec := do(t, s, http.MethodGet, "/api/v1/runs?"+query, "X-Request-Id", clientID, "Authorization", "Bearer "+token, "Cookie", cookie)
	if rid := rec.Header().Get(headerRequestID); rid == clientID || !requestIDRE.MatchString(rid) {
		t.Fatalf("X-Request-Id %q: the client's ID was echoed or the server's is malformed", rid)
	}
	out := logs.String()
	for _, secret := range []string{"client-chosen-id", "forged", "SECRET", "Bearer", "em_session", "code=", "state="} {
		if strings.Contains(out, secret) {
			t.Errorf("the log holds %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "request_id="+rec.Header().Get(headerRequestID)) || !strings.Contains(out, "path=/api/v1/runs ") {
		t.Errorf("request log line missing or incomplete:\n%s", out)
	}
}

// A recovered panic's 500 names its request, and the panic's log line and the request line carry
// the same ID, so the operator can find the panic from the ID the user quotes.
func TestRequestIDOnPanic(t *testing.T) {
	logs := &syncBuffer{}
	s := newServer(t, t.TempDir(), Options{Logger: slog.New(slog.NewJSONHandler(logs, nil))})
	s.orgs[0].mux.HandleFunc("GET /api/v1/panic", func(http.ResponseWriter, *http.Request) { panic("boom") })
	rec := get(t, s, "/api/v1/panic")
	p := problem(t, rec, http.StatusInternalServerError, ProblemInternal)
	var panicLine, requestLine map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		switch m["msg"] {
		case "panic serving request":
			panicLine = m
		case "request":
			requestLine = m
		}
	}
	if panicLine["request_id"] != p.RequestID || requestLine["request_id"] != p.RequestID || requestLine["status"] != float64(500) {
		t.Fatalf("problem %s; panic log %v; request log %v", p.RequestID, panicLine, requestLine)
	}
}
