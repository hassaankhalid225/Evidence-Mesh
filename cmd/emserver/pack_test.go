package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/api"
	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/kmssign/kmsfake"
	"github.com/hassaankhalid225/evidence-mesh/internal/packzip"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// packStore is a run store as `emctl demo --store` leaves it: a file root key (its private key
// outside the store, in keyDir), the development TSA in keys/, a key history and two runs.
type packStore struct {
	env    *bundletest.Env
	root   string // the store
	keyDir string // the root key's directory (signing-key.pem)
	tokens string // API tokens file
	token  string // a token with read and pack:generate
}

func newPackStore(t *testing.T) *packStore {
	t.Helper()
	dir := t.TempDir()
	keyDir := filepath.Join(dir, "publisher")
	signer, err := evidence.GenerateKey(keyDir)
	if err != nil {
		t.Fatal(err)
	}
	e := bundletest.NewWithSigner(t, signer)
	keys := filepath.Join(e.Store.Root, "keys")
	// The store's development TSA (what emserver uses without --pack-tsa-url), and the history
	// time-stamped by it.
	if e.TSA, err = evidence.LoadOrCreateLocalTSA(keys, e.Clock.Now); err != nil {
		t.Fatal(err)
	}
	hp := filepath.Join(keys, "history.jsonl")
	if err := evidence.AppendKeyEvent(context.Background(), hp, evidence.AddKeyEvent(signer.Public(), "root"), signer, e.TSA, nil); err != nil {
		t.Fatal(err)
	}
	if e.History, err = os.ReadFile(hp); err != nil { // #nosec G304 -- test temp dir
		t.Fatal(err)
	}
	pub, err := evidence.PublicKeyPEM(signer.Public())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keys, "root-key.pub.pem"), pub, 0o600); err != nil {
		t.Fatal(err)
	}
	e.Run(t, bundletest.T0, sim.DefaultProfile())
	e.Run(t, bundletest.T0.Add(time.Hour), sim.DefaultProfile())
	ps := &packStore{env: e, root: e.Store.Root, keyDir: keyDir, tokens: filepath.Join(dir, "tokens.jsonl")}
	if ps.token, err = apitoken.AddScoped(ps.tokens, "gen", time.Now(), time.Time{}, []string{"read", "pack:generate"}); err != nil {
		t.Fatal(err)
	}
	return ps
}

// call sends one request with the store's token and returns the status, the Location header and
// the body.
func (ps *packStore) call(t *testing.T, method, addr, path, body string) (int, string, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, "http://"+addr+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+ps.token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Location"), b
}

const periodJob = `{"kind":"period-pack","from":"2026-12-01T00:00:00Z","to":"2026-12-02T00:00:00Z"}`

// generate creates a period pack job, waits for it and returns the job and the ZIP.
func (ps *packStore) generate(t *testing.T, addr string) (api.PackJob, []byte) {
	t.Helper()
	code, loc, body := ps.call(t, http.MethodPost, addr, "/api/v1/packs/jobs", periodJob)
	if code != http.StatusAccepted || !strings.HasPrefix(loc, "/api/v1/packs/jobs/job_") {
		t.Fatalf("create: %d %q %s", code, loc, body)
	}
	var j api.PackJob
	deadline := time.Now().Add(2 * time.Minute)
	for {
		code, _, body = ps.call(t, http.MethodGet, addr, loc, "")
		if code != 200 || json.Unmarshal(body, &j) != nil {
			t.Fatalf("job: %d %s", code, body)
		}
		if j.State != api.JobQueued && j.State != api.JobRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job still %s", j.State)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if j.State != api.JobSucceeded {
		t.Fatalf("job %s: %+v", j.State, j.Error)
	}
	code, _, zip := ps.call(t, http.MethodGet, addr, j.Result.Download, "")
	if code != 200 {
		t.Fatalf("download: %d", code)
	}
	return j, zip
}

// verify checks a period pack ZIP as emverify does, with the root key, the TSA root and the key
// history supplied independently, and returns the key that signed its index.
func (ps *packStore) verify(t *testing.T, zip []byte, history []byte) string {
	t.Helper()
	zp, err := packzip.Read(bytes.NewReader(zip), int64(len(zip)), packzip.Limits{})
	if err != nil || zp.Kind != packzip.KindPeriod {
		t.Fatalf("not a period pack ZIP: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ps.env.TSA.RootPEM)
	rep := bundle.VerifyFS(zp.FS, evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{ps.env.Signer.Public()}, TSARoots: pool, KeyHistory: history})
	if !rep.OK {
		t.Fatalf("generated pack does not verify:\n%s", rep.Text())
	}
	env, err := indexEnvelope(zp)
	if err != nil {
		t.Fatal(err)
	}
	return env.Signatures[0].KeyID
}

// indexEnvelope reads the period pack's signed index envelope from the archive.
func indexEnvelope(zp *packzip.Pack) (*evidence.Envelope, error) {
	b, err := fs.ReadFile(zp.FS, bundle.FileIndexEnvelope)
	if err != nil {
		return nil, err
	}
	return evidence.UnmarshalEnvelope(b)
}

// --pack-key: emserver generates a period pack signed by the file key it was given, which verifies
// offline; the start log names the key; after a restart the finished job is still there.
func TestServePackGenerationFileKey(t *testing.T) {
	ps := newPackStore(t)
	key := filepath.Join(ps.keyDir, "signing-key.pem")
	args := []string{"--store", ps.root, "--addr", "127.0.0.1:0", "--api-tokens", ps.tokens, "--pack-key", key, "--pack-workers", "1"}
	addr, stop, logs := start(t, args...)
	j, zip := ps.generate(t, addr)
	if got := ps.verify(t, zip, ps.env.History); got != ps.env.Signer.KeyID() || *j.Result.SigningKeyID != got {
		t.Errorf("index signed by %s, job says %v, want %s", got, *j.Result.SigningKeyID, ps.env.Signer.KeyID())
	}
	if code := stop(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if l := logs.String(); !strings.Contains(l, "packKey="+ps.env.Signer.KeyID()) || strings.Contains(l, ps.token) {
		t.Fatalf("log: %s", l)
	}
	addr, stop, _ = start(t, args...)
	defer stop()
	if code, _, body := ps.call(t, http.MethodGet, addr, j.Result.Download, ""); code != 200 || !bytes.Equal(body, zip) {
		t.Errorf("download after a restart: %d", code)
	}
}

// --kms-key: the same through an AWS KMS key (kmsfake; no real AWS), once the key history holds it.
func TestServePackGenerationKMS(t *testing.T) {
	f := kmsEnv(t)
	ps := newPackStore(t)
	hp := filepath.Join(ps.root, "keys", "history.jsonl")
	if err := evidence.AppendKeyEvent(context.Background(), hp, evidence.AddKeyEvent(f.Public(), "kms"), ps.env.Signer, ps.env.TSA, nil); err != nil {
		t.Fatal(err)
	}
	history, err := os.ReadFile(hp) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	addr, stop, logs := start(t, "--store", ps.root, "--addr", "127.0.0.1:0", "--api-tokens", ps.tokens, "--kms-key", kmsfake.AliasRef)
	_, zip := ps.generate(t, addr)
	if got := ps.verify(t, zip, history); got != evidence.KeyID(f.Public()) {
		t.Errorf("index signed by %s, want the KMS key", got)
	}
	if f.Count("Sign") == 0 {
		t.Error("KMS was never asked to sign")
	}
	if code := stop(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if l := logs.String(); !strings.Contains(l, "packKey="+evidence.KeyID(f.Public())) || strings.Contains(l, kmsfake.TestSecretAccessKey) {
		t.Fatalf("log: %s", l)
	}
}

// Without a pack key emserver starts, warns, and answers 503 signing-unavailable; the preview works.
func TestServePackGenerationNoKey(t *testing.T) {
	ps := newPackStore(t)
	addr, stop, logs := start(t, "--store", ps.root, "--addr", "127.0.0.1:0", "--api-tokens", ps.tokens)
	defer stop()
	code, _, body := ps.call(t, http.MethodPost, addr, "/api/v1/packs/jobs", periodJob)
	if code != http.StatusServiceUnavailable || !bytes.Contains(body, []byte("signing-unavailable")) {
		t.Errorf("create without a key: %d %s", code, body)
	}
	if code, _, _ := ps.call(t, http.MethodGet, addr, "/api/v1/packs/preview?from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z", ""); code != 200 {
		t.Errorf("preview: %d", code)
	}
	if !strings.Contains(logs.String(), "no pack signing key") || !strings.Contains(logs.String(), "packKey=none") {
		t.Errorf("log: %s", logs.String())
	}
}

func TestPackFlagErrors(t *testing.T) {
	dir := t.TempDir()
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"two keys":         {[]string{"--pack-key", "k.pem", "--kms-key", "alias/x"}, "not both"},
		"missing key":      {[]string{"--pack-key", filepath.Join(dir, "nope.pem")}, "--pack-key"},
		"negative workers": {[]string{"--pack-workers", "-1"}, "negative"},
		"many workers":     {[]string{"--pack-workers", "65"}, "at most 64"},
		"negative bytes":   {[]string{"--pack-max-bytes", "-5"}, "negative"},
		"bad TSA URL":      {[]string{"--pack-tsa-url", "ftp://tsa.example"}, "http(s) URL"},
	} {
		var stderr bytes.Buffer
		code := run(context.Background(), append([]string{"--store", dir, "--addr", "127.0.0.1:0"}, c.args...), io.Discard, &stderr, nil)
		if code != 2 || !strings.Contains(stderr.String(), c.want) {
			t.Errorf("%s: exit %d: %s", name, code, stderr.String())
		}
	}
}

// kmsEnv points the AWS SDK at a kmsfake server with test credentials only (as cmd/emctl's
// kmsEnvironment): no real AWS, no shared config.
func kmsEnv(t *testing.T) *kmsfake.Fake {
	t.Helper()
	f := kmsfake.New(t)
	dir := t.TempDir()
	for k, v := range map[string]string{
		"AWS_CONFIG_FILE": filepath.Join(dir, "config"), "AWS_SHARED_CREDENTIALS_FILE": filepath.Join(dir, "credentials"),
		"AWS_PROFILE": "", "AWS_DEFAULT_REGION": "", "AWS_SESSION_TOKEN": "", "AWS_ENDPOINT_URL": "",
		"AWS_EC2_METADATA_DISABLED": "true", "AWS_WEB_IDENTITY_TOKEN_FILE": "", "AWS_ROLE_ARN": "", "AWS_MAX_ATTEMPTS": "",
		"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI": "", "AWS_CONTAINER_CREDENTIALS_FULL_URI": "",
		"AWS_REGION": kmsfake.Region, "AWS_ACCESS_KEY_ID": kmsfake.TestAccessKeyID, "AWS_SECRET_ACCESS_KEY": kmsfake.TestSecretAccessKey,
		"AWS_ENDPOINT_URL_KMS": f.URL,
	} {
		t.Setenv(k, v)
	}
	return f
}
