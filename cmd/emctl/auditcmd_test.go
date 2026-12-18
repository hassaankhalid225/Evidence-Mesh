package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog/audittest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// auditFiles is a file audit log of organisation "default" with n entries and a signing key.
func auditFiles(t *testing.T, n int) (logFile, key, pub string, l *auditlog.Log) {
	t.Helper()
	dir := t.TempDir()
	if _, err := evidence.GenerateKey(filepath.Join(dir, "k")); err != nil {
		t.Fatal(err)
	}
	logFile = filepath.Join(dir, "audit.jsonl")
	f, err := auditlog.OpenFile(logFile, "default")
	if err != nil {
		t.Fatal(err)
	}
	l = auditlog.New(f)
	for i := 0; i < n; i++ {
		if _, err := l.Append(context.Background(), audittest.Entry(i)); err != nil {
			t.Fatal(err)
		}
	}
	return logFile, filepath.Join(dir, "k", "signing-key.pem"), filepath.Join(dir, "k", "signing-key.pub.pem"), l
}

func TestAuditHeadExportVerifyConsistency(t *testing.T) {
	logFile, key, pub, l := auditFiles(t, 5)
	dir := t.TempDir()
	head, first, second := filepath.Join(dir, "head.json"), filepath.Join(dir, "first.json"), filepath.Join(dir, "second.json")
	if code, out, e := runCLI("audit", "head", "--log", logFile, "--key", key, "--out", head); code != 0 || !strings.Contains(out, "5 entries") {
		t.Fatalf("head: %d %s %s", code, out, e)
	}
	if code, _, e := runCLI("audit", "export", "--log", logFile, "--key", key, "--out", first); code != 0 {
		t.Fatalf("export: %d %s", code, e)
	}
	for i := 5; i < 9; i++ {
		if _, err := l.Append(context.Background(), audittest.Entry(i)); err != nil {
			t.Fatal(err)
		}
	}
	// To standard output.
	code, out, e := runCLI("audit", "export", "--log", logFile, "--key", key)
	if code != 0 {
		t.Fatalf("export to stdout: %d %s", code, e)
	}
	if err := os.WriteFile(second, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"head":           {head},
		"export":         {first},
		"after head":     {"--previous", head, second},
		"after export":   {"--previous", first, second},
		"json":           {"--json", second},
		"same as itself": {"--previous", second, second},
	} {
		if code, out, e := runCLI(append([]string{"audit", "verify", "--key", pub}, args...)...); code != 0 || !strings.Contains(out+e, "verified") && name != "json" {
			t.Errorf("%s: %d %s %s", name, code, out, e)
		}
	}
	if code, out, _ := runCLI("audit", "consistency", "--key", pub, head, second); code != 0 || !strings.Contains(out, `"firstSize": 5`) || !strings.Contains(out, `"secondSize": 9`) {
		t.Fatalf("consistency: %d %s", code, out)
	}
	proof := filepath.Join(dir, "proof.json")
	if code, out, _ := runCLI("audit", "consistency", "--key", pub, "--out", proof, first, second); code != 0 || !strings.Contains(out, "consistent") {
		t.Fatalf("consistency to file: %d %s", code, out)
	}
	// Failures: the later log does not extend the earlier (reversed), an edited export, a wrong key.
	if code, _, e := runCLI("audit", "consistency", "--key", pub, second, first); code != 1 || !strings.Contains(e, "removed") {
		t.Fatalf("reversed consistency: %d %s", code, e)
	}
	if code, out, _ := runCLI("audit", "verify", "--key", pub, "--previous", second, first); code != 1 || !strings.Contains(out, "FAIL") {
		t.Fatalf("reversed verify: %d %s", code, out)
	}
	b, _ := os.ReadFile(second)
	edited := filepath.Join(dir, "edited.json")
	if err := os.WriteFile(edited, bytes.Replace(b, []byte(`"status": 200`), []byte(`"status": 201`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(b, mustRead(t, edited)) {
		t.Fatal("edit target not found")
	}
	if code, out, _ := runCLI("audit", "verify", "--key", pub, edited); code != 1 || !strings.Contains(out, "VERIFICATION FAILED") {
		t.Fatalf("edited export: %d %s", code, out)
	}
	if code, _, _ := runCLI("audit", "consistency", "--key", pub, first, edited); code != 1 {
		t.Fatalf("consistency with an edited export: %d", code)
	}
	_, _, otherPub, _ := auditFiles(t, 0)
	if code, out, _ := runCLI("audit", "verify", "--key", otherPub, first); code != 1 || !strings.Contains(out, "A03") {
		t.Fatalf("wrong key: %d %s", code, out)
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAuditCmdErrors(t *testing.T) {
	logFile, key, pub, _ := auditFiles(t, 2)
	t.Setenv("EM_TEST_AUDIT_DSN_EMPTY", "")
	missing := filepath.Join(t.TempDir(), "nope.jsonl")
	for name, c := range map[string]struct {
		args []string
		code int
		want string
	}{
		"no subcommand":   {[]string{"audit"}, 2, "usage"},
		"unknown":         {[]string{"audit", "nope"}, 2, "usage"},
		"no source":       {[]string{"audit", "head", "--key", key}, 2, "usage"},
		"two sources":     {[]string{"audit", "head", "--log", logFile, "--dsn-env", "X", "--key", key}, 2, "usage"},
		"no key":          {[]string{"audit", "head", "--log", logFile}, 2, "usage"},
		"two keys":        {[]string{"audit", "head", "--log", logFile, "--key", key, "--kms-key", "alias/x"}, 2, "usage"},
		"missing log":     {[]string{"audit", "head", "--log", missing, "--key", key}, 1, "--log"},
		"other org":       {[]string{"audit", "export", "--log", logFile, "--org", "acme", "--key", key}, 1, "acme"},
		"bad org":         {[]string{"audit", "export", "--log", logFile, "--org", "Not An Org", "--key", key}, 1, "organisation ID"},
		"dsn is a dsn":    {[]string{"audit", "head", "--dsn-env", "postgres://u:pw@h/db", "--key", key}, 1, "NAME"},
		"dsn env empty":   {[]string{"audit", "head", "--dsn-env", "EM_TEST_AUDIT_DSN_EMPTY", "--key", key}, 1, "empty"},
		"verify no key":   {[]string{"audit", "verify", logFile}, 1, "no public key"},
		"verify no file":  {[]string{"audit", "verify", "--key", pub}, 2, "usage"},
		"verify not json": {[]string{"audit", "verify", "--key", pub, logFile}, 1, "FAIL"},
		"consistency one": {[]string{"audit", "consistency", "--key", pub, logFile}, 2, "usage"},
	} {
		code, out, e := runCLI(c.args...)
		if code != c.code || !strings.Contains(out+e, c.want) || strings.Contains(out+e, "pw@") {
			t.Errorf("%s: exit %d (want %d): %s %s", name, code, c.code, out, e)
		}
	}
	// The reader never creates a log.
	if _, err := os.Stat(missing); err == nil {
		t.Fatal("a missing log was created")
	}
}
