//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package filelock

// flock(2) through syscall.Flock, which the standard library offers on exactly the platforms in
// the build constraint above (ADR-0014). The "unix" build tag is not used because it also covers
// solaris, illumos and aix, where syscall.Flock does not exist (flock_other.go covers those).

import (
	"errors"
	"os"
	"syscall"
)

// Supported reports whether this platform has an exclusive file lock (here flock(2)).
const Supported = true

func lockFile(f *os.File, wait bool) error {
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	for {
		err := syscall.Flock(int(f.Fd()), how) // #nosec G115 -- a file descriptor fits in int
		switch {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EINTR):
			continue // interrupted by a signal: try again
		case !wait && errors.Is(err, syscall.EWOULDBLOCK):
			return errBusy
		default:
			return err
		}
	}
}

func unlockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) // #nosec G115 -- a file descriptor fits in int
}
