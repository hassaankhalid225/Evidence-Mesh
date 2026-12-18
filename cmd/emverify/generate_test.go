package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/api"
	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/kmssign"
	"github.com/hassaankhalid225/evidence-mesh/internal/kmssign/kmsfake"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// migratedEnv is a store whose file root key signed the first run, then added a KMS key (kmsfake,
// no real AWS); the KMS key retired the file key (`emctl keys retire-file-key`) and signed the
// second run. It returns the env (its Signer is the KMS key), the file key and the history path.
func migratedEnv(t *testing.T) (*bundletest.Env, evidence.Signer, *kmssign.Signer, string) {
	t.Helper()
	e := bundletest.New(t)
	file := e.Signer
	e.Run(t, bundletest.T0, sim.DefaultProfile())
	f := kmsfake.New(t)
	ks, err := kmssign.Open(context.Background(), f.Client(), kmsfake.AliasRef)
	if err != nil {
		t.Fatal(err)
	}
	hp := filepath.Join(t.TempDir(), "history.jsonl")
	if err := os.WriteFile(hp, e.History, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	e.Clock.T = bundletest.T0.Add(20 * time.Minute)
	if err := evidence.AppendKeyEvent(ctx, hp, evidence.AddKeyEvent(ks.Public(), "AWS KMS signing key"), file, e.TSA, nil); err != nil {
		t.Fatal(err)
	}
	e.Clock.T = bundletest.T0.Add(30 * time.Minute)
	retire := evidence.KeyEvent{Type: evidence.KeyRetire, KeyID: file.KeyID(), Reason: "signing moved to AWS KMS"}
	if err := evidence.AppendKeyEvent(ctx, hp, retire, ks, e.TSA, nil); err != nil {
		t.Fatal(err)
	}
	if e.History, err = os.ReadFile(hp); err != nil { // #nosec G304 -- test temp dir
		t.Fatal(err)
	}
	e.Signer, e.Root = ks, file.Public()
	e.Run(t, bundletest.T0.Add(time.Hour), sim.DefaultProfile())
	return e, file, ks, hp
}

// rootTrust writes the root (file) key, the TSA root and a key history as a verifier obtains
// them, and returns emverify's flags.
func rootTrust(t *testing.T, e *bundletest.Env, root evidence.Signer, history []byte) []string {
	t.Helper()
	dir := t.TempDir()
	pub, err := evidence.PublicKeyPEM(root.Public())
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"root.pub.pem": pub, "tsa-root.pem": e.TSA.RootPEM, "history.jsonl": history} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"--key", filepath.Join(dir, "root.pub.pem"), "--tsa-root", filepath.Join(dir, "tsa-root.pem"),
		"--key-history", filepath.Join(dir, "history.jsonl")}
}

func emverify(flags []string, target string) (int, string) {
	var out, errb bytes.Buffer
	code := run(append(append([]string{}, flags...), target), &out, &errb)
	return code, out.String() + errb.String()
}

// The verifier accepts a history in which a KMS key retired the file root key (ADR-0024 §8): the
// run the file key signed before, the run the KMS key signed after, and a period pack over both
// verify against the root key alone. A run the file key signs after the retirement fails V17,
// and an edited retire event fails every pack checked with that history.
func TestRetiredFileKeyHistoryVerifies(t *testing.T) {
	e, file, _, _ := migratedEnv(t)
	flags := rootTrust(t, e, file, e.History)
	period, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(2*time.Hour))
	for _, pack := range []string{e.Store.RunDir(e.Runs[0]), e.Store.RunDir(e.Runs[1]), period} {
		if code, out := emverify(flags, pack); code != 0 || !strings.Contains(out, "[PASS] V17") && !strings.Contains(out, "[PASS] P02") {
			t.Fatalf("%s: exit %d\n%s", pack, code, out)
		}
	}
	// The retired file key signs once more (as a stolen copy would): a period pack whose index it
	// signs after the retirement fails.
	e.Signer = file
	late, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(2*time.Hour))
	if code, out := emverify(flags, late); code != 1 || !strings.Contains(out, "after it was retired") {
		t.Fatalf("a period pack signed by the retired file key: exit %d\n%s", code, out)
	}
	// The retire event edited (its key ID and its reason), the KMS signature left as it was.
	lines := bytes.Split(bytes.TrimSpace(e.History), []byte("\n"))
	for name, edit := range map[string][2]string{"reason": {"signing moved to AWS KMS", "signing moved to AWS KMX"},
		"retired key": {file.KeyID(), strings.Repeat("0", 64)}} {
		edited := append([][]byte{}, lines...)
		edited[len(edited)-1] = editPayload(t, lines[len(lines)-1], edit[0], edit[1])
		bad := rootTrust(t, e, file, append(bytes.Join(edited, []byte("\n")), '\n'))
		if code, out := emverify(bad, e.Store.RunDir(e.Runs[0])); code != 1 || !strings.Contains(out, "[FAIL] V17") {
			t.Errorf("%s edited: exit %d\n%s", name, code, out)
		}
	}
}

// editPayload rewrites text in a key history line's signed payload, keeping its signature.
func editPayload(t *testing.T, line []byte, from, to string) []byte {
	t.Helper()
	var l struct {
		Envelope  *evidence.Envelope `json:"envelope"`
		Timestamp []byte             `json:"timestamp"`
	}
	if err := json.Unmarshal(line, &l); err != nil {
		t.Fatal(err)
	}
	p, err := base64.StdEncoding.DecodeString(l.Envelope.Payload)
	if err != nil || !bytes.Contains(p, []byte(from)) {
		t.Fatalf("payload %s: %v", p, err)
	}
	l.Envelope.Payload = base64.StdEncoding.EncodeToString(bytes.Replace(p, []byte(from), []byte(to), 1))
	out, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// lockedTSA serialises the test TSA, whose clock is not safe for concurrent use.
type lockedTSA struct {
	mu  sync.Mutex
	tsa evidence.Timestamper
}

func (l *lockedTSA) Name() string { return l.tsa.Name() }
func (l *lockedTSA) Timestamp(ctx context.Context, d []byte) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.tsa.Timestamp(ctx, d)
}

// A period pack generated by emserver (POST /api/v1/packs/jobs, ADR-0024), signed by the KMS key
// after it retired the file key, downloads as a ZIP that emverify verifies against the root key
// alone; so does a run-pack export.
func TestGeneratedPackVerifies(t *testing.T) {
	e, file, ks, _ := migratedEnv(t)
	keys := filepath.Join(e.Store.Root, api.DirStoreKeys)
	if err := os.MkdirAll(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	pub, err := evidence.PublicKeyPEM(file.Public())
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{api.FileStoreRootKey: pub, api.FileStoreTSARoot: e.TSA.RootPEM, api.FileStoreHistory: e.History} {
		if err := os.WriteFile(filepath.Join(keys, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tokens := filepath.Join(t.TempDir(), "tokens.jsonl")
	now := bundletest.T0.Add(24 * time.Hour)
	tok, err := apitoken.AddScoped(tokens, "gen", now, time.Time{}, []string{"read", "pack:generate"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := api.New(e.Store.Root, api.Options{Now: func() time.Time { return now }, APITokensFile: tokens,
		PackSigner: ks, PackTSA: &lockedTSA{tsa: e.TSA}, PackTSARootPEM: e.TSA.RootPEM})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	hs := httptest.NewServer(s.Handler())
	defer hs.Close()
	call := func(method, path, body string) (int, []byte) {
		req, _ := http.NewRequest(method, hs.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := hs.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	flags := rootTrust(t, e, file, e.History)
	for _, body := range []string{`{"kind":"period-pack","from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z"}`,
		`{"kind":"run-pack","runId":"` + e.Runs[0] + `"}`} {
		code, b := call(http.MethodPost, "/api/v1/packs/jobs", body)
		var j api.PackJob
		if code != http.StatusAccepted || json.Unmarshal(b, &j) != nil {
			t.Fatalf("create: %d %s", code, b)
		}
		for deadline := time.Now().Add(2 * time.Minute); j.State == api.JobQueued || j.State == api.JobRunning; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("job did not finish")
			}
			_, b = call(http.MethodGet, j.Links.Self, "")
			j = api.PackJob{}
			if err := json.Unmarshal(b, &j); err != nil {
				t.Fatal(err)
			}
		}
		if j.State != api.JobSucceeded {
			t.Fatalf("job %s: %+v", j.State, j.Error)
		}
		code, zipBytes := call(http.MethodGet, j.Result.Download, "")
		if code != 200 {
			t.Fatalf("download: %d", code)
		}
		zipPath := filepath.Join(t.TempDir(), j.Result.Filename)
		if err := os.WriteFile(zipPath, zipBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		if code, out := emverify(flags, zipPath); code != 0 {
			t.Fatalf("emverify %s: exit %d\n%s", j.Result.Filename, code, out)
		}
		if !strings.HasPrefix(j.Result.Verify.Command, "emverify ") || !strings.HasSuffix(j.Result.Verify.Command, " "+j.Result.Filename) {
			t.Errorf("verify command %q", j.Result.Verify.Command)
		}
	}
}
