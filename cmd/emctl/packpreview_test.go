package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/api"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// shellWords splits a command as a POSIX shell would for the forms the preview writes: words
// separated by spaces, '...' quoting (a quote inside is written '\”) and "$VAR" references, expanded from vars.
func shellWords(t *testing.T, cmd string, vars map[string]string) []string {
	t.Helper()
	var out []string
	var cur strings.Builder
	inWord := false
	for i := 0; i < len(cmd); i++ {
		switch c := cmd[i]; {
		case c == ' ':
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
				inWord = false
			}
		case c == '\'':
			end := strings.IndexByte(cmd[i+1:], '\'')
			if end < 0 {
				t.Fatalf("unterminated quote in %q", cmd)
			}
			cur.WriteString(cmd[i+1 : i+1+end])
			i += end + 1
			inWord = true
		case c == '\\' && i+1 < len(cmd):
			cur.WriteByte(cmd[i+1])
			i++
			inWord = true
		case c == '"':
			end := strings.IndexByte(cmd[i+1:], '"')
			if end < 0 {
				t.Fatalf("unterminated quote in %q", cmd)
			}
			word := cmd[i+1 : i+1+end]
			if !strings.HasPrefix(word, "$") {
				t.Fatalf("unexpected double-quoted text %q", word)
			}
			v, ok := vars[word[1:]]
			if !ok {
				t.Fatalf("command uses undeclared variable %s", word)
			}
			cur.WriteString(v)
			i += end + 1
			inWord = true
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		out = append(out, cur.String())
	}
	return out
}

// The command the pack preview shows, run as it is (with its variables set), builds a period pack
// whose signed index lists exactly the preview's runs, and the verify command's pack verifies.
func TestPackPreviewCommandBuildsThePreviewedPack(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	fx := filepath.Join(dir, "fixtures")
	src, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "sim", "sim-chat-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fx, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx, "sim-chat-core.yaml"), src, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"baseline", "edit-flag-removed", "baseline"} {
		if code, _, e := runCLI("demo", "--fixtures", fx, "--out", filepath.Join(dir, "out"), "--store", store, "--drift", p); code != 0 {
			t.Fatalf("demo %s: %s", p, e)
		}
	}
	l, err := drift.LoadFile(filepath.Join(store, bundle.FileLedger), drift.DefaultPolicy)
	if err != nil || len(l.Entries) != 3 {
		t.Fatalf("ledger: %v", err)
	}
	first, err := time.Parse(time.RFC3339Nano, l.Entries[0].Observation.At)
	if err != nil {
		t.Fatal(err)
	}
	from, to := first.Truncate(time.Second).Add(-time.Minute).UTC(), time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	srv, err := api.New(store, api.Options{})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/packs/preview?from="+url.QueryEscape(from.Format(time.RFC3339))+
		"&to="+url.QueryEscape(to.Format(time.RFC3339))+"&streams="+url.QueryEscape(l.Entries[0].Observation.Stream), nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	var pv api.PackPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &pv); err != nil {
		t.Fatal(err)
	}
	if len(pv.Runs) != 3 || pv.Completeness.Fail+pv.Completeness.Warn == 0 || len(pv.Blockers) != 0 {
		t.Fatalf("preview runs %d, completeness %+v, blockers %v", len(pv.Runs), pv.Completeness, pv.Blockers)
	}
	out := filepath.Join(dir, "period")
	vars := map[string]string{"EM_STORE": store, "EM_PACK_DIR": out,
		"EM_PUBLISHER_KEY": filepath.Join(store, "keys", "root-key.pub.pem"), "EM_TSA_ROOT": filepath.Join(store, "keys", "dev-tsa-root.pem")}
	for _, v := range pv.Commands.Variables {
		if _, ok := vars[v.Name]; !ok {
			t.Errorf("variable %s is not set by this test", v.Name)
		}
	}
	args := shellWords(t, pv.Commands.Bundle, vars)
	if args[0] != "emctl" || args[1] != "bundle" {
		t.Fatalf("bundle command %q", pv.Commands.Bundle)
	}
	if code, o, e := runCLI(args[1:]...); code != 0 {
		t.Fatalf("%s: code %d out %q err %q", pv.Commands.Bundle, code, o, e)
	}
	b, err := os.ReadFile(filepath.Join(out, bundle.FileIndex)) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	var idx bundle.Index
	if err := json.Unmarshal(b, &idx); err != nil {
		t.Fatal(err)
	}
	if idx.PeriodFrom != pv.Period.From || idx.PeriodTo != pv.Period.To || strings.Join(idx.Streams, ",") != strings.Join(pv.Selection.Streams, ",") ||
		len(idx.Runs) != len(pv.Runs) {
		t.Fatalf("index period %s → %s streams %v runs %d; preview %+v %+v runs %d",
			idx.PeriodFrom, idx.PeriodTo, idx.Streams, len(idx.Runs), pv.Period, pv.Selection, len(pv.Runs))
	}
	for i, r := range idx.Runs {
		if r.RunID != pv.Runs[i].RunID || string(r.Verdict) != pv.Runs[i].Verdict {
			t.Errorf("run %d: index %s %s, preview %s %s", i, r.RunID, r.Verdict, pv.Runs[i].RunID, pv.Runs[i].Verdict)
		}
	}
	vargs := shellWords(t, pv.Commands.Verify, vars)
	if vargs[0] != "emverify" || vargs[len(vargs)-1] != out {
		t.Fatalf("verify command %q", pv.Commands.Verify)
	}
	key, err := os.ReadFile(vars["EM_PUBLISHER_KEY"]) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	pk, err := evidence.ParsePublicKeyPEM(key)
	if err != nil {
		t.Fatal(err)
	}
	roots, err := os.ReadFile(vars["EM_TSA_ROOT"]) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	pool, err := evidence.PoolFromPEM(roots)
	if err != nil {
		t.Fatal(err)
	}
	if rep := bundle.Verify(out, evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{pk}, TSARoots: pool}); !rep.OK {
		t.Fatalf("the previewed pack does not verify:\n%s", rep.Text())
	}
	if !bytes.Contains(b, []byte(pv.Runs[0].RunID)) {
		t.Error("index does not name the first run")
	}
}
