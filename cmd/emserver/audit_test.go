package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
)

// get sends GET path with a bearer token (none when tok is "") and returns the status and body.
func get(t *testing.T, addr, path, tok string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+path, nil)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// fileEntries reads an audit log file back through its store.
func fileEntries(t *testing.T, path, org string) []auditlog.Entry {
	t.Helper()
	f, err := auditlog.OpenFile(path, org)
	if err != nil {
		t.Fatal(err)
	}
	es, err := f.Entries(context.Background(), 0, auditlog.MaxMemoryEntries)
	if err != nil {
		t.Fatal(err)
	}
	return es
}

// --audit-log and --audit-key (ADR-0021): the log survives a restart, the export verifies offline
// and a later export (after the restart) is consistent with the earlier one.
func TestServeWithAuditLog(t *testing.T) {
	dir := t.TempDir()
	tokens := filepath.Join(dir, "tokens.jsonl")
	tok, err := apitoken.Add(tokens, "ci", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	grants := filepath.Join(dir, "grants.jsonl")
	now := time.Now()
	_, auditTok, err := grant.Add(grants, grant.Request{Name: "audit-firm", Token: true, AuditLog: true, Now: now, Expires: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	keyDir := filepath.Join(dir, "audit-key")
	signer, err := evidence.GenerateKey(keyDir)
	if err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(dir, "audit", "audit.jsonl")
	args := []string{"--store", dir, "--addr", "127.0.0.1:0", "--api-tokens", tokens, "--auditor-grants", grants,
		"--audit-log", logFile, "--audit-key", filepath.Join(keyDir, "signing-key.pem")}
	export := func() []byte {
		addr, stop, logs := start(t, args...)
		if code, _ := get(t, addr, "/api/v1/streams", tok); code != 200 {
			t.Fatalf("streams: %d", code)
		}
		if code, _ := get(t, addr, "/api/v1/streams?token="+tok, ""); code != 401 {
			t.Fatalf("no credential: %d", code)
		}
		code, body := get(t, addr, "/api/v1/audit/export", auditTok)
		if code != 200 {
			t.Fatalf("export: %d %s", code, body)
		}
		if code := stop(); code != 0 {
			t.Fatalf("exit %d", code)
		}
		l := logs.String()
		if !strings.Contains(l, "auditLog=file") || !strings.Contains(l, "auditKey="+signer.KeyID()) || strings.Contains(l, "kept in memory") ||
			strings.Contains(l, tok) || strings.Contains(l, auditTok) {
			t.Fatalf("log: %s", l)
		}
		return body
	}
	first := export()
	second := export()
	trust := auditlog.TrustKeys(signer.Public())
	if rep, v := auditlog.Verify(first, trust, nil); !rep.OK || len(v.Entries) != 3 {
		t.Fatalf("first export: %+v", rep)
	}
	if rep, v := auditlog.Verify(second, trust, first); !rep.OK || len(v.Entries) != 7 { // the first export's own final entry, then three more
		t.Fatalf("second export, after a restart: %+v", rep)
	}
	es := fileEntries(t, logFile, "default")
	if len(es) != 8 || es[1].Status != 401 || es[0].Subject != "token:ci" {
		t.Fatalf("log file: %+v", es)
	}
	b, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte(tok)) || bytes.Contains(b, []byte(auditTok)) || bytes.Contains(b, []byte("token=")) {
		t.Fatal("a credential or query string in the audit log file")
	}
	// An entry edited in the file (still well formed) is caught by the next export: it no longer
	// extends the tree head the earlier export signed.
	if err := os.WriteFile(logFile, bytes.Replace(b, []byte(`"status":401`), []byte(`"status":200`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	third := export()
	if rep, _ := auditlog.Verify(third, trust, second); rep.OK {
		t.Fatal("an edited log file extends the earlier export")
	}
	if rep, _ := auditlog.Verify(third, trust, nil); !rep.OK { // alone, it is a validly signed (new) history
		t.Fatalf("third export: %+v", rep)
	}
	// A file that does not read back as a log (a torn last line) stops the start: fail closed.
	if err := os.WriteFile(logFile, b[:len(b)-5], 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if code := run(ctx, args, io.Discard, &stderr, nil); code != 2 || !strings.Contains(stderr.String(), "audit log") {
		t.Fatalf("started over a damaged audit log: exit %d %s", code, stderr.String())
	}
}

// Without --audit-log the log is in memory, and emserver says so, as it does when there is no key.
func TestServeAuditInMemory(t *testing.T) {
	dir := t.TempDir()
	addr, stop, logs := start(t, "--store", dir, "--addr", "127.0.0.1:0")
	if code, _ := get(t, addr, "/api/v1/audit", ""); code != http.StatusForbidden { // no authentication: read only
		t.Fatalf("audit without authentication: %d", code)
	}
	if code := stop(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if l := logs.String(); !strings.Contains(l, "the audit log is kept in memory") || !strings.Contains(l, "no audit tree head signing key") || !strings.Contains(l, "auditLog=memory") {
		t.Fatalf("log: %s", l)
	}
}

// --orgs: each organisation's log in its auditLog file, the server's own log in --audit-log.
func TestServeWithOrgsAuditLogs(t *testing.T) {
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
	orgsFile := filepath.Join(dir, "orgs.json")
	if err := os.WriteFile(orgsFile, []byte(`{"version":1,"organisations":[
	  {"id":"acme","name":"Acme","store":"acme/store","apiTokens":"acme/tokens.jsonl","auditLog":"acme/audit.jsonl"},
	  {"id":"beta","name":"Beta","store":"beta/store","apiTokens":"beta/tokens.jsonl"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	server := filepath.Join(dir, "server-audit.jsonl")
	addr, stop, logs := start(t, "--orgs", orgsFile, "--addr", "127.0.0.1:0", "--audit-log", server)
	get(t, addr, "/api/v1/me", tok["acme"])
	get(t, addr, "/api/v1/me", tok["beta"])
	get(t, addr, "/api/v1/me", "")
	if code := stop(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if es := fileEntries(t, filepath.Join(dir, "acme", "audit.jsonl"), "acme"); len(es) != 1 || es[0].Subject != "token:acme-ci" {
		t.Fatalf("acme's log: %+v", es)
	}
	if es := fileEntries(t, server, auditlog.ServerOrg); len(es) != 1 || es[0].Status != 401 {
		t.Fatalf("server log: %+v", es)
	}
	if l := logs.String(); !strings.Contains(l, "org=beta") || !strings.Contains(l, "its audit log is kept in memory") {
		t.Fatalf("log: %s", l)
	}
	// The server's log may not be an organisation's.
	var stderr bytes.Buffer
	if code := run(context.Background(), []string{"--orgs", orgsFile, "--addr", "127.0.0.1:0", "--audit-log", filepath.Join(dir, "acme", "x", "..", "audit.jsonl")},
		io.Discard, &stderr, nil); code != 2 || !strings.Contains(stderr.String(), "needs its own file") {
		t.Fatalf("server log is acme's: exit %d %s", code, stderr.String())
	}
}

func TestAuditFlagErrors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("EM_TEST_AUDIT_EMPTY", "")
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"two keys":         {[]string{"--audit-key", "k.pem", "--audit-kms-key", "alias/x"}, "not both"},
		"dsn and file":     {[]string{"--audit-dsn-env", "EM_X", "--audit-log", filepath.Join(dir, "a.jsonl")}, "cannot be combined"},
		"dsn not a name":   {[]string{"--audit-dsn-env", "postgres://user:pw@host/db"}, "NAME of an environment variable"},
		"dsn env empty":    {[]string{"--audit-dsn-env", "EM_TEST_AUDIT_EMPTY"}, "empty or not set"},
		"missing key":      {[]string{"--audit-key", filepath.Join(dir, "nope.pem")}, "--audit-key"},
		"log is directory": {[]string{"--audit-log", dir}, "audit log"},
	} {
		var stderr bytes.Buffer
		code := run(context.Background(), append([]string{"--store", dir, "--addr", "127.0.0.1:0"}, c.args...), io.Discard, &stderr, nil)
		if code != 2 || !strings.Contains(stderr.String(), c.want) || strings.Contains(stderr.String(), "pw@") {
			t.Errorf("%s: exit %d: %s", name, code, stderr.String())
		}
	}
}
