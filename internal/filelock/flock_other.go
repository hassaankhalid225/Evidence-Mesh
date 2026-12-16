//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package filelock

// Platforms with neither syscall.Flock (flock_unix.go) nor LockFileEx (flock_windows.go), for
// example solaris, illumos, aix, plan9, js/wasm and wasip1: no lock is taken and every Acquire
// returns ErrUnsupported, so callers refuse to write shared state instead of writing it unlocked.

import "os"

// Supported reports whether this platform has an exclusive file lock. It has not.
const Supported = false

func lockFile(*os.File, bool) error { return ErrUnsupported }

func unlockFile(*os.File) error { return nil }
