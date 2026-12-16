package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLoopserve(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "feed.json"), []byte(`{"x":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- run([]string{dir}, &out, stop) }()
	var port string
	for i := 0; i < 200 && port == ""; i++ {
		if s := out.String(); strings.HasPrefix(s, "loopserve listening on port ") {
			port = strings.TrimSpace(strings.TrimPrefix(s, "loopserve listening on port "))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if port == "" {
		t.Fatal("no port printed")
	}
	get := func(path string) (int, string, string) {
		t.Helper()
		resp, err := http.Get("http://127.0.0.1:" + port + path) // #nosec G107 -- loopback test server
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
	}
	if code, ct, body := get("/feed.json"); code != 200 || body != `{"x":1}` || ct != "application/feed+json" {
		t.Errorf("feed.json: %d %q %q", code, ct, body)
	}
	for _, p := range []string{"/missing.json", "/sub/", "/"} {
		if code, _, _ := get(p); code != 404 {
			t.Errorf("%s: %d, want 404", p, code)
		}
	}
	close(stop)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if run(nil, io.Discard, nil) == nil || run([]string{filepath.Join(dir, "feed.json")}, io.Discard, nil) == nil {
		t.Error("bad arguments accepted")
	}
}

// syncBuffer is a bytes.Buffer safe for one writer and one reader goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
