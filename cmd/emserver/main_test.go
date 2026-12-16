package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
	"github.com/hassaankhalid225/evidence-mesh/internal/oidc/oidctest"
)

func TestUsageErrors(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(bad, []byte("not pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.pem")
	for name, args := range map[string][]string{
		"no store":         {},
		"extra args":       {"--store", dir, "extra"},
		"unknown flag":     {"--nope"},
		"missing store":    {"--store", filepath.Join(dir, "nope"), "--addr", "127.0.0.1:0"},
		"bad key":          {"--store", dir, "--key", bad, "--addr", "127.0.0.1:0"},
		"missing key":      {"--store", dir, "--key", missing},
		"missing tsa root": {"--store", dir, "--tsa-root", missing},
		"missing history":  {"--store", dir, "--key-history", missing},
		"bad tsa root":     {"--store", dir, "--tsa-root", bad, "--addr", "127.0.0.1:0"},
	} {
		var stderr bytes.Buffer
		if code := run(context.Background(), args, io.Discard, &stderr, nil); code != 2 {
			t.Errorf("%s: exit %d, want 2 (%s)", name, code, stderr.String())
		}
	}
	var stderr bytes.Buffer
	if code := run(context.Background(), []string{"--store", dir, "--addr", "256.0.0.1:99999", "--no-auth-behind-proxy"}, io.Discard, &stderr, nil); code != 1 {
		t.Errorf("bad address: exit %d", code)
	}
}

func TestVersion(t *testing.T) {
	var out bytes.Buffer
	if code := run(context.Background(), []string{"--version"}, &out, io.Discard, nil); code != 0 || !strings.HasPrefix(out.String(), "emserver ") {
		t.Fatalf("exit %d, output %q", code, out.String())
	}
}

func TestServeAndShutdown(t *testing.T) {
	for _, extra := range [][]string{nil, {"--allowed-host", "api.example:443"}} {
		ctx, cancel := context.WithCancel(context.Background())
		ready := make(chan string, 1)
		done := make(chan int, 1)
		var stderr bytes.Buffer
		args := append([]string{"--store", t.TempDir(), "--addr", "127.0.0.1:0"}, extra...)
		go func() { done <- run(ctx, args, io.Discard, &stderr, ready) }()
		var addr string
		select {
		case addr = <-ready:
		case code := <-done:
			t.Fatalf("exited %d before listening: %s", code, stderr.String())
		case <-time.After(10 * time.Second):
			t.Fatal("server did not start")
		}
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get("http://" + addr + "/api/v1/health")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		// Default (loopback): the Host the client sends is allowed. With --allowed-host only that host is.
		want := http.StatusOK
		if extra != nil {
			want = http.StatusForbidden
		}
		if resp.StatusCode != want {
			t.Fatalf("health with %v: status %d, want %d", extra, resp.StatusCode, want)
		}
		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Fatalf("exit %d after shutdown: %s", code, stderr.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("server did not shut down")
		}
	}
}

// start runs emserver in the background and returns its address, a stop function that returns
// the exit code, and its log.
func start(t *testing.T, args ...string) (string, func() int, *safeBuffer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	done := make(chan int, 1)
	stderr := &safeBuffer{}
	go func() { done <- run(ctx, args, io.Discard, stderr, ready) }()
	select {
	case addr := <-ready:
		return addr, func() int { cancel(); return <-done }, stderr
	case code := <-done:
		cancel()
		t.Fatalf("exited %d before listening: %s", code, stderr.String())
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("server did not start")
	}
	return "", nil, nil
}

func TestNonLoopbackRefusedWithoutAuth(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:0", ":0", "192.0.2.1:8080"} {
		var stderr bytes.Buffer
		if code := run(context.Background(), []string{"--store", t.TempDir(), "--addr", addr}, io.Discard, &stderr, nil); code != 2 ||
			!strings.Contains(stderr.String(), "refusing to listen on non-loopback address") {
			t.Fatalf("%s: exit %d: %s", addr, code, stderr.String())
		}
	}
	// The override starts the server, with a warning.
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	done := make(chan int, 1)
	var stderr safeBuffer
	go func() {
		done <- run(ctx, []string{"--store", t.TempDir(), "--addr", "0.0.0.0:0", "--no-auth-behind-proxy"}, io.Discard, &stderr, ready)
	}()
	select {
	case <-ready:
	case code := <-done:
		t.Skipf("cannot listen on 0.0.0.0 here (exit %d)", code)
	}
	cancel()
	<-done
	if !strings.Contains(stderr.String(), "non-loopback") || !strings.Contains(stderr.String(), "auth=none") {
		t.Fatalf("no warning: %s", stderr.String())
	}
	// With an authentication method, a non-loopback address is accepted without the override.
	tokens := filepath.Join(t.TempDir(), "tokens.jsonl")
	if _, err := apitoken.Add(tokens, "ci", time.Now()); err != nil {
		t.Fatal(err)
	}
	_, stop, logs := start(t, "--store", t.TempDir(), "--addr", "0.0.0.0:0", "--api-tokens", tokens)
	if code := stop(); code != 0 || !strings.Contains(logs.String(), "auth=tokens") || strings.Contains(logs.String(), "non-loopback") {
		t.Fatalf("exit %d: %s", code, logs.String())
	}
}

func TestAuthFlagErrors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("EVIDENCEMESH_OIDC_CLIENT_SECRET", "")
	t.Setenv("EM_TEST_SECRET", "s3cret")
	badTokens := filepath.Join(dir, "tokens.jsonl")
	if err := os.WriteFile(badTokens, []byte("nope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	badRoles := filepath.Join(dir, "roles.json")
	if err := os.WriteFile(badRoles, []byte(`{"version":1,"people":[{"subject":"u","role":"Viewer","team":"qa"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	unknownRole := filepath.Join(dir, "roles-unknown.json")
	if err := os.WriteFile(unknownRole, []byte(`{"version":1,"people":[{"subject":"u","role":"Superuser"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	oidcArgs := []string{"--store", dir, "--addr", "127.0.0.1:0", "--oidc-issuer", "https://idp.example", "--oidc-client-id", "c",
		"--oidc-redirect-url", "http://127.0.0.1:8080/auth/callback", "--oidc-client-secret-env", "EM_TEST_SECRET"}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no allow rule":      {oidcArgs, "at least one --oidc-allow"},
		"secret env empty":   {append(oidcArgs[:len(oidcArgs)-2:len(oidcArgs)-2], "--oidc-allow-subject", "u"), "EVIDENCEMESH_OIDC_CLIENT_SECRET"},
		"secret env missing": {append(oidcArgs[:len(oidcArgs)-1:len(oidcArgs)-1], "EM_NOT_SET", "--oidc-allow-subject", "u"), "EM_NOT_SET"},
		"no client id":       {[]string{"--store", dir, "--oidc-issuer", "https://idp.example", "--oidc-redirect-url", "https://x/auth/callback"}, "--oidc-client-id"},
		"redirect path":      {[]string{"--store", dir, "--oidc-issuer", "https://idp.example", "--oidc-client-id", "c", "--oidc-redirect-url", "https://x/callback"}, "must end in /auth/callback"},
		"stray oidc flag":    {[]string{"--store", dir, "--oidc-allow-email", "a@example.com"}, "without --oidc-issuer"},
		"http issuer": {[]string{"--store", dir, "--addr", "127.0.0.1:0", "--oidc-issuer", "http://idp.example", "--oidc-client-id", "c",
			"--oidc-redirect-url", "http://127.0.0.1:8080/auth/callback", "--oidc-client-secret-env", "EM_TEST_SECRET", "--oidc-allow-subject", "u"}, "https"},
		"bad allow email":       {append(append([]string(nil), oidcArgs...), "--oidc-allow-email", "nobody"), "not an email address"},
		"malformed tokens":      {[]string{"--store", dir, "--addr", "127.0.0.1:0", "--api-tokens", badTokens}, "line 1"},
		"proxy flag and auth":   {[]string{"--store", dir, "--api-tokens", badTokens, "--no-auth-behind-proxy"}, "cannot be combined"},
		"bad public url":        {[]string{"--store", dir, "--addr", "127.0.0.1:0", "--public-url", "ftp://em.example.test"}, "public URL"},
		"roles without oidc":    {[]string{"--store", dir, "--addr", "127.0.0.1:0", "--roles", badRoles}, "--roles needs --oidc-issuer"},
		"roles unknown field":   {append(append([]string(nil), oidcArgs...), "--oidc-allow-subject", "u", "--roles", badRoles), "unknown field"},
		"roles unknown role":    {append(append([]string(nil), oidcArgs...), "--oidc-allow-subject", "u", "--roles", unknownRole), "Superuser"},
		"roles missing":         {append(append([]string(nil), oidcArgs...), "--oidc-allow-subject", "u", "--roles", filepath.Join(dir, "nope.json")), "roles"},
		"grants malformed":      {[]string{"--store", dir, "--addr", "127.0.0.1:0", "--auditor-grants", badTokens}, "auditor grants"},
		"grants missing":        {[]string{"--store", dir, "--addr", "127.0.0.1:0", "--auditor-grants", filepath.Join(dir, "nope.jsonl")}, "auditor grants"},
		"proxy flag and grants": {[]string{"--store", dir, "--auditor-grants", badTokens, "--no-auth-behind-proxy"}, "cannot be combined"},
	} {
		var stderr bytes.Buffer
		code := run(context.Background(), c.args, io.Discard, &stderr, nil)
		if code != 2 || !strings.Contains(stderr.String(), c.want) {
			t.Errorf("%s: exit %d, stderr %q (want %q)", name, code, stderr.String(), c.want)
		}
		if strings.Contains(stderr.String(), "s3cret") {
			t.Errorf("%s: secret printed", name)
		}
	}
}

func TestServeWithAuth(t *testing.T) {
	dir := t.TempDir()
	tokens := filepath.Join(dir, "tokens.jsonl")
	tok, err := apitoken.Add(tokens, "ci", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	idp := oidctest.New(t)
	t.Setenv("EM_TEST_SECRET", idp.ClientSecret)
	// Tokens and OIDC together.
	roles := filepath.Join(dir, "roles.json")
	if err := os.WriteFile(roles, []byte(`{"version":1,"people":[{"email":"qa@example.com","role":"Quality Reviewer"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--store", dir, "--addr", "127.0.0.1:0", "--api-tokens", tokens,
		"--oidc-issuer", idp.Issuer, "--oidc-client-id", idp.ClientID, "--oidc-redirect-url", "http://127.0.0.1:8080/auth/callback",
		"--oidc-client-secret-env", "EM_TEST_SECRET", "--oidc-allow-domain", "example.com", "--roles", roles}
	addr, stop, logs := start(t, args...)
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	status := func(path, authz string) int {
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+path, nil)
		if authz != "" {
			req.Header.Set("Authorization", authz)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	for path, want := range map[string]int{"/api/v1/health": 200, "/api/v1/streams": 401, "/auth/login": 302} {
		if got := status(path, ""); got != want {
			t.Errorf("%s: %d, want %d", path, got, want)
		}
	}
	if got := status("/api/v1/streams", "Bearer "+tok); got != 200 {
		t.Errorf("with token: %d", got)
	}
	if code := stop(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	l := logs.String()
	if !strings.Contains(l, "auth=oidc,tokens") || !strings.Contains(l, "roles="+roles) || strings.Contains(l, idp.ClientSecret) || strings.Contains(l, tok) || strings.Contains(l, "discovery failed") {
		t.Fatalf("log: %s", l)
	}
	// An unreachable issuer is reported at start, but does not stop the server.
	idp.Server.Close()
	_, stop, logs = start(t, args...)
	if code := stop(); code != 0 || !strings.Contains(logs.String(), "OIDC discovery failed at start") {
		t.Fatalf("exit %d: %s", code, logs.String())
	}
}

// A grants file alone enables authentication: a grant token reads its run only, and nothing else.
func TestServeWithAuditorGrants(t *testing.T) {
	dir := t.TempDir()
	grants := filepath.Join(dir, "grants.jsonl")
	const run = "run_0123456789abcdef0123456789abcdef"
	now := time.Now()
	_, tok, err := grant.Add(grants, grant.Request{Name: "firm-x", Token: true, Runs: []string{run}, Now: now, Expires: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	addr, stop, logs := start(t, "--store", dir, "--addr", "127.0.0.1:0", "--auditor-grants", grants)
	client := &http.Client{Timeout: 5 * time.Second}
	status := func(path string) int {
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	// The empty store records no run: the granted run is 404, anything else 403.
	for path, want := range map[string]int{"/api/v1/me": 200, "/api/v1/runs/" + run: 404,
		"/api/v1/runs/run_ffffffffffffffffffffffffffffffff": 403, "/api/v1/streams": 403} {
		if got := status(path); got != want {
			t.Errorf("%s: %d, want %d", path, got, want)
		}
	}
	if code := stop(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	l := logs.String()
	if !strings.Contains(l, "auth=auditor-grants") || !strings.Contains(l, "auditorGrants="+grants) ||
		!strings.Contains(l, "--auditor-grants without --roles") || strings.Contains(l, tok) {
		t.Fatalf("log: %s", l)
	}
}

// safeBuffer is a bytes.Buffer safe for the server's logger and the test to share.
type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// --orgs (ADR-0018): each organisation's token reads that organisation only; the per-store flags
// and running without authentication are refused.
func TestServeWithOrgs(t *testing.T) {
	dir := t.TempDir()
	tok := map[string]string{}
	for _, id := range []string{"acme", "beta"} {
		if err := os.MkdirAll(filepath.Join(dir, id, "store"), 0o700); err != nil {
			t.Fatal(err)
		}
		var err error
		if tok[id], err = apitoken.Add(filepath.Join(dir, id, "tokens.jsonl"), id+"-ci", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	orgsFile := write("orgs.json", `{"version":1,"organisations":[
	  {"id":"acme","name":"Acme","store":"acme/store","apiTokens":"acme/tokens.jsonl"},
	  {"id":"beta","name":"Beta","store":"beta/store","apiTokens":"beta/tokens.jsonl"}]}`)
	addr, stop, logs := start(t, "--orgs", orgsFile, "--addr", "127.0.0.1:0")
	client := &http.Client{Timeout: 5 * time.Second}
	me := func(authz string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/v1/me", nil)
		if authz != "" {
			req.Header.Set("Authorization", authz)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	for id, want := range map[string]string{"acme": `"organisation":{"id":"acme","name":"Acme"}`, "beta": `"organisation":{"id":"beta","name":"Beta"}`} {
		if code, body := me("Bearer " + tok[id]); code != 200 || !strings.Contains(body, want) {
			t.Errorf("%s: %d %s", id, code, body)
		}
	}
	if code, _ := me(""); code != http.StatusUnauthorized {
		t.Errorf("no credential: %d", code)
	}
	if code := stop(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if l := logs.String(); !strings.Contains(l, "orgs=acme,beta") || !strings.Contains(l, "auth=tokens") || strings.Contains(l, tok["acme"]) {
		t.Fatalf("log: %s", l)
	}

	rolesOnly := write("roles-only.json", `{"version":1,"organisations":[{"id":"acme","name":"Acme","store":"acme/store","roles":"acme/roles.json"}]}`)
	shared := write("shared.json", `{"version":1,"organisations":[
	  {"id":"acme","name":"Acme","store":"acme/store","apiTokens":"acme/tokens.jsonl"},
	  {"id":"beta","name":"Beta","store":"acme/store","apiTokens":"beta/tokens.jsonl"}]}`)
	for name, args := range map[string][]string{
		"orgs and store":    {"--orgs", orgsFile, "--store", dir},
		"orgs and tokens":   {"--orgs", orgsFile, "--api-tokens", filepath.Join(dir, "acme", "tokens.jsonl")},
		"orgs and watch":    {"--orgs", orgsFile, "--watch-dir", dir},
		"orgs and key":      {"--orgs", orgsFile, "--key", orgsFile},
		"orgs behind proxy": {"--orgs", orgsFile, "--no-auth-behind-proxy"},
		"missing file":      {"--orgs", filepath.Join(dir, "nope.json")},
		"shared store":      {"--orgs", shared},
		"no authentication": {"--orgs", rolesOnly},
	} {
		var stderr bytes.Buffer
		if code := run(context.Background(), append(args, "--addr", "127.0.0.1:0"), io.Discard, &stderr, nil); code != 2 {
			t.Errorf("%s: exit %d, want 2 (%s)", name, code, stderr.String())
		}
	}
}
