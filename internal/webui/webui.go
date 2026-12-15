// Package webui holds the built web app (web/, ADR-0005) for emserver to serve.
//
// The app is embedded only when emserver is built with the webui build tag after the web build
// (`make build` does both); a plain `go build` or `go test` needs no Node toolchain and serves
// the API alone. The build writes web/'s output into internal/webui/dist (vite outDir), which is
// not committed.
package webui

import "io/fs"

// FS is the built web app (index.html, assets/ …), or nil when emserver was built without it.
var FS fs.FS
