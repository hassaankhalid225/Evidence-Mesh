// Command emserver serves the read-only EvidenceMesh HTTP API over one run store.
//
//	emserver --store DIR [--addr 127.0.0.1:8080] [--key root.pub.pem]... [--tsa-root root.pem]...
//	         [--key-history history.jsonl] [--allowed-host host:port]...
//
// There is no authentication yet: keep the default loopback address, or put the server behind a
// reverse proxy that authenticates every request (then name the proxy's Host with --allowed-host).
// The API contract is internal/api/openapi.yaml, also served at /api/v1/openapi.yaml.
// SIGINT or SIGTERM shuts the server down gracefully.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/api"
	"github.com/hassaankhalid225/evidence-mesh/internal/version"
)

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, nil))
}

// shutdownTimeout bounds how long in-flight requests may take after a shutdown signal.
const shutdownTimeout = 30 * time.Second

// run parses flags and serves until ctx is cancelled. ready, if not nil, receives the bound
// address once the listener is open (used by tests). Exit status: 0 clean shutdown, 1 server
// error, 2 usage error.
func run(ctx context.Context, args []string, stdout, stderr io.Writer, ready chan<- string) int {
	fs := flag.NewFlagSet("emserver", flag.ContinueOnError)
	fs.SetOutput(stderr)
	store := fs.String("store", "", "run store directory (<store>/ledger.jsonl, <store>/runs/, <store>/keys/)")
	addr := fs.String("addr", api.DefaultAddr, "listen address; keep it on loopback unless an authenticating proxy is in front")
	var keys, roots, hosts multi
	fs.Var(&keys, "key", "independently obtained publisher root public key (PEM); repeatable. Default: <store>/keys/root-key.pub.pem")
	fs.Var(&roots, "tsa-root", "trusted RFC 3161 TSA root certificate (PEM); repeatable. Default: <store>/keys/dev-tsa-root.pem if present")
	keyHistory := fs.String("key-history", "", "independently obtained key history (history.jsonl). Default: <store>/keys/history.jsonl if present")
	fs.Var(&hosts, "allowed-host", "Host header value to accept (host:port); repeatable. Default for a loopback --addr: localhost, 127.0.0.1 and [::1] with its port")
	watchDir := fs.String("watch-dir", "", "change watcher directory (emctl watch --dir); serves /api/v1/changes and adds provider changes to the drift feed")
	showVersion := fs.Bool("version", false, "print version and exit")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: emserver --store DIR [--addr 127.0.0.1:8080] [--key PUB.pem]... [--tsa-root ROOT.pem]... [--key-history FILE] [--allowed-host HOST:PORT]... [--watch-dir DIR]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, "emserver", version.Version)
		return 0
	}
	if *store == "" || fs.NArg() != 0 {
		fs.Usage()
		return 2
	}
	logger := slog.New(slog.NewTextHandler(stderr, nil))
	opts := api.Options{Logger: logger, AllowedHosts: hosts, WatchDir: *watchDir}
	readAll := func(paths []string) ([][]byte, error) {
		var out [][]byte
		for _, p := range paths {
			b, err := os.ReadFile(filepath.Clean(p))
			if err != nil {
				return nil, err
			}
			out = append(out, b)
		}
		return out, nil
	}
	var err error
	if opts.TrustedKeysPEM, err = readAll(keys); err != nil {
		fmt.Fprintln(stderr, "emserver:", err)
		return 2
	}
	if opts.TSARootsPEM, err = readAll(roots); err != nil {
		fmt.Fprintln(stderr, "emserver:", err)
		return 2
	}
	if *keyHistory != "" {
		if opts.KeyHistory, err = os.ReadFile(filepath.Clean(*keyHistory)); err != nil {
			fmt.Fprintln(stderr, "emserver:", err)
			return 2
		}
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(stderr, "emserver:", err)
		return 1
	}
	bound := ln.Addr().String()
	if len(hosts) == 0 {
		// Allow-list the Host values a browser sends for the address actually bound (this also
		// resolves port 0). A non-loopback address with no --allowed-host gets no Host check.
		if opts.AllowedHosts = api.LoopbackHosts(bound); opts.AllowedHosts == nil {
			logger.Warn("listening on a non-loopback address with no authentication and no --allowed-host; put an authenticating proxy in front", "addr", bound)
		}
	}
	srv, err := api.New(*store, opts)
	if err != nil {
		_ = ln.Close()
		fmt.Fprintln(stderr, "emserver:", err)
		return 2
	}
	hs := srv.HTTPServer(bound)
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	logger.Info("emserver listening (read-only, no authentication)", "addr", "http://"+bound, "store", *store, "version", version.Version)
	if ready != nil {
		ready <- bound
	}
	select {
	case err := <-errc:
		fmt.Fprintln(stderr, "emserver:", err)
		return 1
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := hs.Shutdown(sctx); err != nil {
		fmt.Fprintln(stderr, "emserver: shutdown:", err)
		return 1
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(stderr, "emserver:", err)
		return 1
	}
	return 0
}
