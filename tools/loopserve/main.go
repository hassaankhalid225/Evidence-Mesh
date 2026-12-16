// Command loopserve serves the files of one directory over plain HTTP on the loopback interface,
// on a free port, until it is stopped. Scripts use it as a stand-in web server that needs no
// network access:
//
//   - scripts/demo.sh serves a simulated provider changelog to `emctl watch poll` (which accepts
//     plain http only to a loopback host);
//   - scripts/feedvalidate.sh serves the demo's feeds to the JSON Feed validator, which fetches a
//     feed by URL.
//
// It prints "loopserve listening on port N" once it accepts connections. Content types follow the
// file extension: .json application/feed+json (JSON Feed 1.1, "Suggested usage"), .rss
// application/rss+xml, .atom and .xml application/atom+xml; anything else is left to net/http.
//
//	go run ./tools/loopserve DIR
package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, nil); err != nil {
		fmt.Fprintln(os.Stderr, "loopserve:", err)
		os.Exit(1)
	}
}

// contentTypes maps a file extension to the Content-Type served for it.
var contentTypes = map[string]string{
	".json": "application/feed+json",
	".rss":  "application/rss+xml",
	".atom": "application/atom+xml",
	".xml":  "application/atom+xml",
}

// handler serves dir with the content types above. Directory listings are not served.
func handler(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ct, ok := contentTypes[filepath.Ext(r.URL.Path)]; ok {
			w.Header().Set("Content-Type", ct)
		}
		if fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(filepath.Clean("/"+r.URL.Path)))); err != nil || fi.IsDir() {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})
}

// run serves until stop is closed (never, when stop is nil).
func run(args []string, stdout io.Writer, stop <-chan struct{}) error {
	if len(args) != 1 {
		return errors.New("usage: loopserve DIR")
	}
	if fi, err := os.Stat(args[0]); err != nil || !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", args[0])
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: handler(args[0]), ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(stdout, "loopserve listening on port %d\n", ln.Addr().(*net.TCPAddr).Port)
	if stop != nil {
		go func() { <-stop; _ = srv.Close() }()
	}
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
