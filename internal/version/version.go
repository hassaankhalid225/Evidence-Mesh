// Package version exposes the build version (set with -ldflags at build time).
package version

// Version is overridden by `make build` via -ldflags "-X …/internal/version.Version=<git describe>".
var Version = "dev"
