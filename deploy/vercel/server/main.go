// Command server is the public, read-only EvidenceMesh demo for Vercel's Go runtime (framework
// mode: Vercel builds cmd/server/main.go and runs it with $PORT). See deploy/vercel/README.md.
//
// It serves the real API (internal/api) and the web app over a run store embedded at deploy time
// by scripts/vercel-demo.sh. It is NOT a way to host customer data:
//   - it refuses to start unless every ledger entry belongs to a simulated stream ("sim/...") and
//     the store holds no private key;
//   - it has no authentication (the data is simulated and public on purpose), so it must never be
//     given a real store;
//   - every page of the web app shows a "simulated demo data" banner.
//
// The store is copied once per instance into a private temporary directory, because the API
// reads a directory; nothing is ever written back.
package main

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing/fstest"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/api"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
)

//go:embed all:demo
var demo embed.FS

// banner is inserted after <body> in the web app's index.html.
const banner = `<div role="note" style="background:#7c2d12;color:#fff;padding:8px 16px;font:14px/1.4 system-ui,sans-serif;text-align:center">` +
	`Demo: simulated data from a simulated provider. No real tenant, no customer data. ` +
	`Test results and validation evidence for illustration only.</div>`

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("demo server stopped", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	storeFS, err := fs.Sub(demo, "demo/store")
	if err != nil {
		return err
	}
	if err := checkSimulatedOnly(storeFS); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "emdemo-store-")
	if err != nil {
		return err
	}
	if err := copyFS(dir, storeFS); err != nil {
		return err
	}
	webFS, err := fs.Sub(demo, "demo/web")
	if err != nil {
		return err
	}
	spa, err := withBanner(webFS)
	if err != nil {
		return err
	}
	opts := api.Options{Logger: logger, SPA: spa}
	if u := os.Getenv("VERCEL_PROJECT_PRODUCTION_URL"); u != "" && !strings.ContainsAny(u, "/?#@") {
		opts.PublicURL = "https://" + u // set by Vercel (a host name); enables the RSS feed
	}
	srv, err := api.New(dir, opts)
	if err != nil {
		return err
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}
	addr := net.JoinHostPort("", port)
	logger.Info("EvidenceMesh demo listening (read-only, simulated data)", "addr", addr)
	return srv.HTTPServer(addr).ListenAndServe()
}

// checkSimulatedOnly refuses a store that is not demo data: a ledger that does not verify, any
// entry or drift event outside a simulated stream ("sim/..."), or a private key anywhere in it.
func checkSimulatedOnly(store fs.FS) error {
	f, err := store.Open("ledger.jsonl")
	if err != nil {
		return fmt.Errorf("demo store: %w", err)
	}
	defer func() { _ = f.Close() }()
	l, err := drift.ReadJSONL(f) // verifies the hash chain and replays it
	if err != nil {
		return fmt.Errorf("demo store: %w", err)
	}
	if len(l.Entries) == 0 {
		return errors.New("demo store: empty ledger")
	}
	sim := func(stream string) bool { return strings.HasPrefix(stream, "sim/") }
	for _, e := range l.Entries {
		if !sim(e.Observation.Stream) {
			return fmt.Errorf("demo store: ledger entry %d is for stream %q, not a simulated one; refusing to serve it without authentication", e.Seq, e.Observation.Stream)
		}
		for _, ev := range e.Events {
			if !sim(ev.Stream) {
				return fmt.Errorf("demo store: ledger entry %d has an event for stream %q, not a simulated one", e.Seq, ev.Stream)
			}
		}
	}
	return fs.WalkDir(store, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(store, p)
		if err != nil {
			return err
		}
		if bytes.Contains(b, []byte("PRIVATE KEY")) {
			return fmt.Errorf("demo store: %s holds a private key; the demo store must hold public keys only", p)
		}
		return nil
	})
}

func copyFS(dst string, src fs.FS) error {
	return fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		in, err := src.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

// withBanner returns the web app with the demo banner inserted into index.html.
func withBanner(web fs.FS) (fs.FS, error) {
	idx, err := fs.ReadFile(web, "index.html")
	if err != nil {
		return nil, fmt.Errorf("demo web app: %w", err)
	}
	i := bytes.Index(idx, []byte("<body>"))
	if i < 0 {
		return nil, errors.New("demo web app: index.html has no <body>")
	}
	out := append(append(append([]byte{}, idx[:i+len("<body>")]...), banner...), idx[i+len("<body>"):]...)
	m := fstest.MapFS{"index.html": {Data: out, Mode: 0o444, ModTime: time.Unix(0, 0)}}
	err = fs.WalkDir(web, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || p == "index.html" {
			return err
		}
		b, err := fs.ReadFile(web, p)
		if err != nil {
			return err
		}
		m[path.Clean(p)] = &fstest.MapFile{Data: b, Mode: 0o444, ModTime: time.Unix(0, 0)}
		return nil
	})
	return m, err
}
