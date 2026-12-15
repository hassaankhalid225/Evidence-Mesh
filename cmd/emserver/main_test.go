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
	if code := run(context.Background(), []string{"--store", dir, "--addr", "256.0.0.1:99999"}, io.Discard, &stderr, nil); code != 1 {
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

func TestNonLoopbackWarns(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	done := make(chan int, 1)
	var stderr safeBuffer
	go func() {
		done <- run(ctx, []string{"--store", t.TempDir(), "--addr", "0.0.0.0:0"}, io.Discard, &stderr, ready)
	}()
	select {
	case <-ready:
	case code := <-done:
		t.Skipf("cannot listen on 0.0.0.0 here (exit %d)", code)
	}
	cancel()
	<-done
	if !strings.Contains(stderr.String(), "non-loopback") {
		t.Fatalf("no warning: %s", stderr.String())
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
