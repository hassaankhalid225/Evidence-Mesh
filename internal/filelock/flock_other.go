//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly)

package filelock

import "os"

// Supported reports whether this platform has flock(2).
const Supported = false

func lockFile(*os.File, bool) error { return ErrUnsupported }

func unlockFile(*os.File) error { return nil }
