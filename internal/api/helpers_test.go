package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// fixedNow is the report generation time used in tests.
var fixedNow = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)

// testStore is a run store built through the same code paths as `emctl demo --store`
// (bundletest: real campaigns against the simulated provider, a signing key with a key history,
// a development TSA), plus the store's keys/ directory as emctl lays it out.
//
// Stream sim-chat-core: baseline, drift, drift (confirmed), baseline (resolved), one hour apart.
// Stream sim-mail-core: one baseline run four hours after the first.
type testStore struct {
	env  *bundletest.Env
	root string
	chat []string // run IDs of the chat stream, oldest first
	mail string
}

func newTestStore(t *testing.T) *testStore {
	t.Helper()
	e := bundletest.Standard(t)
	ts := &testStore{env: e, root: e.Store.Root, chat: append([]string(nil), e.Runs...)}
	e.Set = bundletest.LoadSet(t, "sim-mail-core")
	e.Run(t, bundletest.T0.Add(4*time.Hour), sim.DefaultProfile())
	ts.mail = e.Runs[len(e.Runs)-1]
	pub, err := evidence.PublicKeyPEM(e.Signer.Public())
	if err != nil {
		t.Fatal(err)
	}
	keys := filepath.Join(ts.root, DirStoreKeys)
	if err := os.MkdirAll(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{FileStoreRootKey: pub, FileStoreTSARoot: e.TSA.RootPEM, FileStoreHistory: e.History} {
		if err := os.WriteFile(filepath.Join(keys, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return ts
}

// addRun records one more baseline run of the chat stream at time at.
func (ts *testStore) addRun(t *testing.T, at time.Time) string {
	t.Helper()
	ts.env.Set = bundletest.LoadSet(t, "sim-chat-core")
	ts.env.Run(t, at, sim.DefaultProfile())
	return ts.env.Runs[len(ts.env.Runs)-1]
}

// copyStore copies a store directory tree so a test can tamper with the copy.
func copyStore(t *testing.T, src string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "store")
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func newServer(t *testing.T, root string, opts Options) *Server {
	t.Helper()
	if opts.Now == nil {
		opts.Now = func() time.Time { return fixedNow }
	}
	s, err := New(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	// Stop pack jobs and release the store's jobs lock (ADR-0024) when the test ends.
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	return s
}

// do sends one request to the handler. target may contain percent-escapes; it is used verbatim.
func do(t *testing.T, s *Server, method, target string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
		if strings.EqualFold(hdr[i], "Host") {
			req.Host = hdr[i+1]
		}
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func get(t *testing.T, s *Server, target string) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, s, http.MethodGet, target)
}

// decode unmarshals a 200 JSON response strictly (unknown fields are an error).
func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != mediaJSON {
		t.Fatalf("Content-Type %q", ct)
	}
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode: %v\n%s", err, rec.Body.String())
	}
	if _, err := dec.Token(); err != io.EOF { //nolint:errorlint // io.EOF is returned unwrapped by the decoder
		t.Fatalf("trailing data after JSON value: %v", err)
	}
	return v
}

// problem asserts a problem+json response with the given status and type.
func problem(t *testing.T, rec *httptest.ResponseRecorder, status int, typ string) Problem {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d; body %s", rec.Code, status, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("Content-Type %q, want application/problem+json", ct)
	}
	var p Problem
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		t.Fatal(err)
	}
	if p.Status != status || p.Type != typ || p.Title != http.StatusText(status) || p.Detail == "" {
		t.Fatalf("problem %+v, want status %d type %s", p, status, typ)
	}
	// Every problem names its request: the same ID as the response's X-Request-Id header. (Both
	// are empty only when a test calls an organisation's mux directly, without Server.Handler.)
	rid := rec.Header().Get(headerRequestID)
	if p.RequestID != rid || (rid != "" && !requestIDRE.MatchString(rid)) {
		t.Fatalf("problem requestId %q, X-Request-Id %q: want the same 32 hex digits", p.RequestID, rid)
	}
	return p
}

// flipByte changes one byte of a file in place (keeping its size).
func flipByte(t *testing.T, path string, needle string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(b, []byte(needle))
	if i < 0 {
		t.Fatalf("%q not found in %s", needle, path)
	}
	b[i+len(needle)-1] ^= 0x01
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// getFrom is get with the request's TCP peer address set (sign-in start limits count per client).
func getFrom(t *testing.T, s *Server, target, remoteAddr string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.RemoteAddr = remoteAddr
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Add(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}
