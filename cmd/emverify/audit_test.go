package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog/audittest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// auditExports writes two exports of one log (n, then n+3 entries) and returns them with the
// signing key's public key file.
func auditExports(t *testing.T, n int) (first, second, pub string) {
	t.Helper()
	dir := t.TempDir()
	s, err := evidence.GenerateKey(filepath.Join(dir, "k"))
	if err != nil {
		t.Fatal(err)
	}
	mem, err := auditlog.NewMemory("default")
	if err != nil {
		t.Fatal(err)
	}
	l := auditlog.New(mem)
	write := func(name string, upTo int) string {
		for i := int(must(l.Size(context.Background()))); i < upTo; i++ {
			if _, err := l.Append(context.Background(), audittest.Entry(i)); err != nil {
				t.Fatal(err)
			}
		}
		x, _, err := l.Export(context.Background(), s, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		b, err := auditlog.MarshalExport(x)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	return write("first.json", n), write("second.json", n+3), filepath.Join(dir, "k", "signing-key.pub.pem")
}

func must(n int64, err error) int64 {
	if err != nil {
		panic(err)
	}
	return n
}

func TestAudit(t *testing.T) {
	first, second, pub := auditExports(t, 4)
	var out, errb bytes.Buffer
	if code := run([]string{"audit", "--key", pub, first}, &out, &errb); code != 0 || !strings.Contains(out.String(), "RESULT: audit export verified") {
		t.Fatalf("verify: %d %s %s", code, out.String(), errb.String())
	}
	out.Reset()
	if code := run([]string{"audit", "--key", pub, "--previous", first, "--json", second}, &out, &errb); code != 0 {
		t.Fatalf("verify with previous: %d %s", code, out.String())
	}
	var rep auditlog.Report
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil || !rep.OK || rep.TreeSize != 7 || rep.Checks[len(rep.Checks)-1].ID != "A07" {
		t.Fatalf("json report: %v %+v", err, rep)
	}
	// Reordered entries: swap two entries of the export.
	var x map[string]any
	if err := json.Unmarshal(mustRead(t, second), &x); err != nil {
		t.Fatal(err)
	}
	es := x["entries"].([]any)
	es[1], es[2] = es[2], es[1]
	reordered := writeJSON(t, x)
	// Truncated: the last entry removed (the signed head still says 7).
	if err := json.Unmarshal(mustRead(t, second), &x); err != nil {
		t.Fatal(err)
	}
	x["entries"] = x["entries"].([]any)[:6]
	truncated := writeJSON(t, x)
	_, _, otherPub := auditExports(t, 0)
	for name, args := range map[string][]string{
		"reordered":        {"--key", pub, reordered},
		"truncated":        {"--key", pub, truncated},
		"wrong key":        {"--key", otherPub, first},
		"earlier is later": {"--key", pub, "--previous", second, first},
	} {
		out.Reset()
		if code := run(append([]string{"audit"}, args...), &out, &errb); code != 1 || !strings.Contains(out.String(), "VERIFICATION FAILED") {
			t.Errorf("%s: %d %s", name, code, out.String())
		}
	}
	for name, args := range map[string][]string{
		"no file":       {"--key", pub},
		"no key":        {first},
		"missing file":  {"--key", pub, filepath.Join(t.TempDir(), "nope.json")},
		"missing key":   {"--key", filepath.Join(t.TempDir(), "nope.pem"), first},
		"bad previous":  {"--key", pub, "--previous", filepath.Join(t.TempDir(), "nope.json"), first},
		"bad history":   {"--key", pub, "--key-history", first, first},
		"two arguments": {"--key", pub, first, second},
	} {
		errb.Reset()
		if code := run(append([]string{"audit"}, args...), &out, &errb); code != 2 {
			t.Errorf("%s: %d %s", name, code, errb.String())
		}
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

func writeJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "x.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
